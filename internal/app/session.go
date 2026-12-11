package app

import (
	"fmt"
	"maps"

	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/transport"
)

// projectKeyFor is the settings-session key of a transport's project.
// SSH keys carry host/port/user (T-0060) so two machines serving the
// same remote path never share a session; the format mirrors
// RecentProject.key (ssh|Host|Port|User|Root). One deliberate
// difference: Host/User here are the transport's stored dial
// identity — applySSHConfigAlias resolved them before dialing
// (HostName, alias-filled User), and NewSSHContext normalized an
// empty User and Port 0->22 into the stored cfg — whereas a
// RecentProject keeps the alias as typed and the raw port. Session
// identity wants the machine actually dialed; same machine via two
// aliases therefore shares one session (by design).
func projectKeyFor(t transport.Transport) string {
	if ssh, ok := t.(*transport.SSH); ok {
		return sshSessionKey(ssh.Host(), ssh.Port(), ssh.User(), t.RootAbs())
	}
	return localSessionKey(t.RootAbs())
}

// sshSessionKey builds the SSH session key; port 0 normalizes to
// the dial default 22 (transport.NewSSHContext does the same), so
// "no port" and "port 22" never split one machine into two keys.
func sshSessionKey(host string, port int, user, root string) string {
	if port == 0 {
		port = 22
	}
	return fmt.Sprintf("ssh|%s|%d|%s|%s", host, port, user, root)
}

// localSessionKey builds the local session key through the same
// normalization as sameLocalRootPath (Clean; Windows-lowercased).
func localSessionKey(root string) string {
	return "local|" + normalizeLocalRootKey(root)
}

// recordRecent folds r into the persisted recents (and Last) and saves.
// Skeleton windows never write recents/Last: the main window owns
// persisted project state (see recordOpenProjects in
// project_bundle.go and saveSessionSoon below).
func (a *App) recordRecent(r RecentProject) {
	if a.skeletonWindow {
		return
	}
	a.settings.RecordRecent(r)
	a.saveSettings()
}

// restoreLastProject reopens the project left open at quit (locally
// at once; over SSH by redialing with the saved, passwordless-target).
// Runs once, at the first View, before the pending-root handling.
//
// Startup recovery matrix (T-0061): OpenProjects stubs are always
// seeded first (desc+key only, no processes). An explicit startup
// hand-off (pendingRoot/pendingFiles) still wins over everything —
// the stubs stay resident and View's pendingRoot lands in front of
// them. Otherwise, with restoreLastProject enabled, the
// ActiveProject stub (or the first stub when the key is missing or
// unknown) cold-activates; SSH stubs dial through the same async
// path as a capsule click and a dial failure leaves the welcome
// page up. With no OpenProjects at all the historical Last-based
// restore below runs unchanged.
func (a *App) restoreLastProject() {
	if a.restoredLast {
		return
	}
	a.restoredLast = true
	a.consumeCrashNotice()
	if a.skeletonWindow {
		// A4 tranche 1 定版 (window_orchestrator.go): a skeleton
		// window starts on the empty welcome face — it must not
		// restore Last/OpenProjects (that would spawn a second
		// set of project services for the same project) nor write
		// Sessions (saveSessionSoon guards on skeletonWindow too).
		// The (projectKey, windowID) session-key split lands in a
		// later tranche; until then the main window owns the
		// persisted session exactly as today.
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
		a.postRun(func() {
			a.serverText.Set("connecting to " + last.Host + "…")
			a.remoteState.Set(remoteStateConnecting)
		})
		a.dialSSHHandled(cfg, func(t transport.Transport) {
			a.openProjectIntent(t, trustIntentRestore)
			a.markRemoteConnected(cfg, last.Host, t)
			a.serverText.Set("SSH " + a.remoteHost.Peek())
		}, func(err error) {
			a.remoteState.Set(remoteStateDisconnected)
			a.toastError(err.Error())
		})
	}
}

// restoreSession gives a reopened project its files back: expanded
// folders, the sidebar view, and the tabs that were open. Saved
// carets and first-visible lines ride the same pending path as a
// jump: pendingGoto/pendingScroll are consumed when the editor View
// for the file first mounts (see view.go), so restoration lands even
// though the editor does not exist yet here.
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
		// No pre-Stat: bufs.Open inside openRel stats+reads anyway,
		// so a pre-check doubled every SFTP round trip at startup.
		// Quiet mode: a file deleted since last session is skipped
		// silently (best-effort restore), never an error toast.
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

	// Split restore (batch25 W1): only when both panes' docs actually
	// reopened and differ (one-State invariant); Markdown preview
	// tabs are deliberately not session-restored.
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

// saveSessionSoon snapshots the current session (open files, active,
// expanded folders, sidebar view, and each wired editor's caret and
// first visible line) into the settings for the next open. Docs
// without an editor State (images, binaries, never-wired previews)
// contribute no cursor/scroll entry.
func (a *App) saveSessionSoon() {
	if a.skeletonWindow || a.projectKey == "" || a.bufs == nil {
		// skeletonWindow: A4 tranche 1 skeleton windows never
		// persist a session (see restoreLastProject) — the main
		// window's Sessions[projectKey] stays the only writer.
		return
	}
	var files, transient []string
	var cursors map[string]FileCursor
	var scrolls map[string]int
	for _, d := range a.bufs.Docs() {
		if d.External() {
			continue // external docs are never session-persisted (T-0032③)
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
	if d, ok := a.bufs.Get(active); ok && d.External() {
		active = "" // never persist an external key as the session's active file (T-0032③)
	}
	splitSecond := a.pane2Rel.Peek()
	if d, ok := a.bufs.Get(splitSecond); !ok || d.External() || splitSecond == active {
		splitSecond = ""
	}
	a.settings.Sessions[a.projectKey] = Session{
		OpenFiles:   files,
		Transient:   transient,
		Active:      active,
		Expanded:    a.treeOpen.PeekKeys(),
		Activity:    a.activity.Peek(),
		Cursors:     cursors,
		Scrolls:     scrolls,
		Languages:   maps.Clone(a.langOverrides),
		SplitOpen:   a.splitOpen.Peek() && splitSecond != "",
		SplitSecond: splitSecond,
		SplitRatio:  float64(a.splitPct.Peek()) / 100,
	}
	a.saveSettingsSoon()
}

// flushSessionAndSettings synchronously snapshots the active
// session (unless this is a skeleton window, which never owns
// Sessions) and flushes any pending debounced settings save, so a
// window close cannot lose the last 400ms of session/pref writes
// when stopSettingsWatch stops the timer. Idempotent: a second
// call after teardown (bufs nil, timer nil) writes nothing new —
// saveSessionSoon early-returns and there is no timer to flush.
func (a *App) flushSessionAndSettings() {
	if !a.skeletonWindow {
		a.saveSessionSoon()
	}
	if a.saveTimer != nil {
		// Stop first so the debounced callback cannot race the
		// synchronous write; save unconditionally (the merge
		// layer serializes it) so even a timer whose callback
		// already fired cannot leave the newest snapshot unwritten.
		a.saveTimer.Stop()
		a.saveTimer = nil
		a.saveSettings()
	}
	// saveSessionSoon snapshotted but scheduled no timer only when
	// it early-returned (nothing to write); if it did snapshot, a
	// timer exists and the branch above flushed it. Nothing else
	// pending means nothing to do.
}
