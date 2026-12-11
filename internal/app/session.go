package app

import (
	"fmt"
	"maps"

	"github.com/egoist/mygo/ui/editor"
	"vsgo/internal/buffers"

	"vsgo/internal/transport"
)

// projectKeyFor is the settings-session key of a transport's project.
func projectKeyFor(t transport.Transport) string {
	if ssh, ok := t.(*transport.SSH); ok {
		return sshSessionKey(ssh.Host(), ssh.Port(), ssh.User(), t.RootAbs())
	}
	return localSessionKey(t.RootAbs())
}

// sshSessionKey builds the SSH session key; port 0 normalizes to
// the dial default 22 (transport.NewSSHContext does the same)
func sshSessionKey(host string, port int, user, root string) string {
	if port == 0 {
		port = 22
	}
	return fmt.Sprintf("ssh|%s|%d|%s|%s", host, port, user, root)
}

// localSessionKey builds the local session key through the same
func localSessionKey(root string) string {
	return "local|" + normalizeLocalRootKey(root)
}

// recordRecent folds r into the persisted recents (and Last) and saves.
func (a *App) recordRecent(r RecentProject) {
	if a.skeletonWindow {
		return
	}
	a.settings.RecordRecent(r)
	a.saveSettings()
}

// restoreLastProject reopens the project left open at quit (locally
func (a *App) restoreLastProject() {
	if a.restoredLast {
		return
	}
	a.restoredLast = true
	a.consumeCrashNotice()
	if a.skeletonWindow {
		return
	}
	a.seedStubsFromSettings()
	if a.pendingRoot != nil || len(a.pendingFiles) > 0 {
		return
	}
	if !a.restoreLastEnabled() {
		return // welcome page only; stubs stay clickable in the capsule list
	}
	if len(a.bundles) > 0 {
		target := a.bundleByKey(a.settings.ActiveProject)
		if target == nil {
			target = a.bundles[0]
		}
		a.activateBundle(target)
		return
	}
	last := a.settings.Last
	if last == nil {
		return
	}
	switch last.Kind {
	case "local":
		if lt, err := transport.NewLocal(last.Path); err == nil {
			a.pendingRoot = lt
			a.pendingRootIntent = trustIntentRestore
		}
	case "ssh":
		cfg := transport.SSHConfig{
			Host: last.Host, User: last.User, Port: last.Port,
			IdentityFile: last.Key, Root: last.Root,
			Logf: a.sshLogf,
		}
		dialSeq := a.beginRemoteDial(remoteHostLabel(last.User, last.Host))
		a.postRun(func() {
			a.serverText.Set("connecting to " + last.Host + "…")
			a.remoteState.Set(remoteStateConnecting)
		})
		a.dialSSHHandled(cfg, func(t transport.Transport) {
			a.endRemoteDial(dialSeq)
			a.openProjectIntent(t, trustIntentRestore)
			a.markRemoteConnected(cfg, last.Host, t)
			a.serverText.Set("SSH " + a.remoteHost.Peek())
		}, func(err error) {
			a.endRemoteDial(dialSeq)
			a.remoteState.Set(remoteStateDisconnected)
			a.toastError(err.Error())
		})
	}
}

// restoreSession gives a reopened project its files back: expanded
func (a *App) restoreSession() {
	ses, ok := a.settings.Sessions[a.projectKey]
	if !ok || a.bufs == nil {
		return
	}
	for _, rel := range ses.Expanded {
		a.treeOpen.Add(rel)
	}
	if len(ses.Languages) > 0 {
		a.langOverrides = maps.Clone(ses.Languages)
	}
	switch ses.Activity {
	case "explorer", "search", "git":
		a.activity.Set(ses.Activity)
	}
	lastOpened := ""
	for _, rel := range ses.OpenFiles {
		if buffers.IsUntitledKey(rel) {
			continue
		}
		d := a.openRelMode(rel, nil, false, true)
		if d == nil {
			continue
		}
		lastOpened = rel
		if d.IsImage {
			continue // no editor State: nothing to restore into
		}
		if cur, ok := ses.Cursors[rel]; ok {
			if a.pendingGoto == nil {
				a.pendingGoto = map[string]editor.Pos{}
			}
			a.pendingGoto[rel] = editor.Pos{Line: cur.Line, Col: cur.Col}
		}
		if line, ok := ses.Scrolls[rel]; ok {
			if a.pendingScroll == nil {
				a.pendingScroll = map[string]int{}
			}
			a.pendingScroll[rel] = line
		}
	}
	active := ses.Active
	if _, ok := a.bufs.Get(active); !ok {
		active = lastOpened
	}
	if active != "" {
		a.activeRel.Set(active)
		a.gitState.diffRel.Set("")
	}
	for _, rel := range ses.Transient {
		if d, ok := a.bufs.Get(rel); ok {
			d.Transient = true
			a.previewRel = rel
		}
	}

	if ses.SplitOpen && ses.SplitSecond != "" && ses.SplitSecond != active {
		if _, ok := a.bufs.Get(ses.SplitSecond); ok {
			a.pane2Rel.Set(ses.SplitSecond)
			a.splitOpen.Set(true)
			if ses.SplitRatio > 0 && ses.SplitRatio < 1 {
				a.splitPct.Set(float32(ses.SplitRatio * 100))
			}
		}
	}
}

// saveSessionSoon snapshots the current session (open files, active
func (a *App) saveSessionSoon() {
	if a.skeletonWindow || a.projectKey == "" || a.bufs == nil {
		return
	}
	var files, transient []string
	var cursors map[string]FileCursor
	var scrolls map[string]int
	for _, d := range a.bufs.Docs() {
		if d.External() || d.Untitled() {
			continue // external and untitled docs are never session-persisted
		}
		files = append(files, d.Rel)
		if d.Transient {
			transient = append(transient, d.Rel)
		}
		if d.State == nil {
			continue
		}
		if cursors == nil {
			cursors = map[string]FileCursor{}
			scrolls = map[string]int{}
		}
		pos := d.State.CursorPos()
		cursors[d.Rel] = FileCursor{Line: pos.Line, Col: pos.Col}
		first, _ := d.State.VisibleLines()
		scrolls[d.Rel] = first
	}
	if a.settings.Sessions == nil {
		a.settings.Sessions = map[string]Session{}
	}
	active := a.activeRel.Peek()
	if d, ok := a.bufs.Get(active); ok && (d.External() || d.Untitled()) {
		active = "" // never persist an external/untitled key as the session's active file
	}
	splitSecond := a.pane2Rel.Peek()
	if d, ok := a.bufs.Get(splitSecond); !ok || d.External() || d.Untitled() || splitSecond == active {
		splitSecond = ""
	}
	langs := maps.Clone(a.langOverrides)
	for rel := range langs {
		if buffers.IsUntitledKey(rel) {
			delete(langs, rel)
		}
	}
	a.settings.Sessions[a.projectKey] = Session{
		OpenFiles:   files,
		Transient:   transient,
		Active:      active,
		Expanded:    a.treeOpen.PeekKeys(),
		Activity:    a.activity.Peek(),
		Cursors:     cursors,
		Scrolls:     scrolls,
		Languages:   langs,
		SplitOpen:   a.splitOpen.Peek() && splitSecond != "",
		SplitSecond: splitSecond,
		SplitRatio:  float64(a.splitPct.Peek()) / 100,
	}
	a.saveSettingsSoon()
}

// flushSessionAndSettings synchronously snapshots the active
func (a *App) flushSessionAndSettings() {
	if !a.skeletonWindow {
		a.saveSessionSoon()
	}
	if a.saveTimer != nil {
		a.saveTimer.Stop()
		a.saveTimer = nil
		a.saveSettings()
	}
}
