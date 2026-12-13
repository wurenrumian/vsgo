package app

import (
	"fmt"
	"maps"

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
	a.settings.RecordRecent(r)
	a.saveSettings()
}

// sessionKeyFor is the plain project key: single-window ownership
// means a project lives in exactly one window at a time, so its
// session needs no per-window scoping.
func (a *App) sessionKeyFor(projectKey string) string {
	return projectKey
}

// currentSessionKey falls back to projectKey for Apps created before
// the orchestrator assigned a window id (tests, headless fixtures).
func (a *App) currentSessionKey() string {
	if a.sessionKey != "" {
		return a.sessionKey
	}
	return a.projectKey
}

// restoreLastProject reopens the project left open at quit (locally
func (a *App) restoreLastProject() {
	if a.restoredLast {
		return
	}
	a.restoredLast = true
	a.consumeCrashNotice()
	a.consumeUpdateNotice()
	if !(a.isEditorOnly() && a.pendingRoot != nil) {
		a.seedStubsFromSettings()
	}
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
	if a.activeBundle != nil && a.activeBundle.editorRoot {
		return // synthetic root: never replay a real project's session
	}
	ses, ok := a.settings.Sessions[a.currentSessionKey()]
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
	seen := map[string]bool{}
	open := func(rel string) {
		if rel == "" || seen[rel] || buffers.IsUntitledKey(rel) || buffers.IsExternalKey(rel) {
			return
		}
		seen[rel] = true
		d := a.openRelMode(rel, nil, false, true)
		if d == nil || d.IsImage {
			return // images have no editor State to restore into
		}
	}
	for _, rel := range ses.OpenFiles {
		open(rel)
	}
	// Layout-only tabs and a legacy SplitSecond may not be listed in
	// OpenFiles; open them before rebuilding the tree so no tab is
	// dropped by the doc gate.
	for _, rel := range sessionLayoutRels(ses.Layout) {
		open(rel)
	}
	open(ses.SplitSecond)
	for _, rel := range ses.Transient {
		if d, ok := a.bufs.Get(rel); ok {
			d.Transient = true
			a.previewRel = rel
		}
	}
	a.applySessionLayout(ses)
}

// saveSessionSoon snapshots the current session (open files, active
func (a *App) saveSessionSoon() {
	if a.activeBundle != nil && a.activeBundle.editorRoot {
		return // synthetic root has no persisted session
	}
	key := a.currentSessionKey()
	if key == "" || a.bufs == nil {
		return
	}
	var files, transient []string
	var cursors map[string]FileCursor
	var scrolls map[string]int
	for _, d := range a.bufs.Docs() {
		if d.External() || d.Untitled() {
			continue // external and untitled docs are never session-persisted
		}
		inLayout := false
		walkGroups(a.layout, func(g *editorGroup) {
			if _, ok := g.fileTab(d.Rel); ok {
				inLayout = true
			}
		})
		if !inLayout && a.editorWindowFor(d.Rel) != nil {
			continue // detached into an editor window: excluded from the session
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
	layout := a.captureLayoutSnapshot()
	active := ""
	if g := a.focusedGroupPeek(); g != nil {
		active = g.activeRel()
	}
	if d, ok := a.bufs.Get(active); ok && (d.External() || d.Untitled()) {
		active = "" // never persist an external/untitled key as the session's active file
	}
	splitOpen, splitSecond, splitRatio := sessionLegacySplit(layout)
	langs := maps.Clone(a.langOverrides)
	for rel := range langs {
		if buffers.IsUntitledKey(rel) {
			delete(langs, rel)
		}
	}
	a.settings.Sessions[key] = Session{
		OpenFiles:   files,
		Transient:   transient,
		Active:      active,
		Expanded:    a.treeOpen.PeekKeys(),
		Activity:    a.activity.Peek(),
		Cursors:     cursors,
		Scrolls:     scrolls,
		Languages:   langs,
		SplitOpen:   splitOpen,
		SplitSecond: splitSecond,
		SplitRatio:  splitRatio,
		Layout:      layout,
	}
	a.saveSettingsSoon()
}

// flushSessionAndSettings synchronously snapshots the active
func (a *App) flushSessionAndSettings() {
	a.saveSessionSoon()
	if a.ensureHub().cancelPendingSave(a) {
		a.saveSettings()
	}
}
