package app

import (
	"context"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/buffers"
	"vsgo/internal/gitsvc"
	"vsgo/internal/lsp"
	"vsgo/internal/transport"
	"vsgo/internal/workspace"
)

func (a *App) openProject(t transport.Transport) {
	a.saveSessionSoon() // forced snapshot of the outgoing project before teardown (T-0059): entry points settle+confirm first (settleBeforeProjectSwitch); this keeps any missed entry from losing the session layer (tabs/cursor/expansion). Pure snapshot: no-op with no project open.
	a.closeWatcher()    // previous project's watcher dies with its ctx below
	if a.lspCancel != nil {
		a.lspCancel()
	}
	if a.lspm != nil {
		a.lspm.Close()
	}
	if a.proj != nil {
		_ = a.proj.T.Close()
	}
	a.proj = workspace.NewProject(t)
	a.bufs = buffers.NewManager(t)
	a.git = gitsvc.New(t)
	a.lspm = lsp.NewManager(t)
	if len(a.settings.ServerOverrides) > 0 {
		a.lspm.CommandOverride = a.settings.ServerOverrides
	}
	// Deliberately no lspm.Logf: routine server logs (encoding
	// negotiated, server exited…) are not user prompts — showing
	// each as a toast made the bottom of the window flash constantly.
	a.lspm.OnServerState = func(spec string, running bool, err error) {
		a.postRun(func() {
			next := maps.Clone(a.lspStates.Peek())
			if next == nil {
				next = map[string]string{}
			}
			switch {
			case running:
				next[spec] = "running"
			case err != nil:
				next[spec] = "failed"
			default:
				delete(next, spec)
			}
			a.lspStates.Set(next)
			if running {
				a.serverText.Set(spec + " running")
			} else if err != nil {
				a.serverText.Set(spec + " failed")
				a.toastRateLimited(spec + ": " + err.Error())
			}
		})
	}
	a.lspm.OnDiagnostics = func(uri string, diags []editor.Diagnostic) {
		a.postRun(func() {
			doc, ok := a.bufs.ByURI(uri)
			if !ok {
				return
			}
			doc.SetDiagnostics(diags)
			doc.State.SetDiagnostics(doc.Buffer.Version(), diags)
			a.recountDiagnostics()
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.lspCtx, a.lspCancel = ctx, cancel
	go a.lspm.SyncLoop(ctx)
	go a.pollExternal(ctx, a.bufs)
	// Local projects additionally get the fsnotify watcher
	// (watcher.go); remote projects rely on pollExternal above.
	// Both live on this same ctx, cancelled at the next switch.
	if lt, isLocal := t.(*transport.Local); isLocal {
		a.watcher = a.startLocalWatcher(ctx, lt, a.proj, a.bufs)
	}

	a.hasProject.Set(true)
	a.projectName.Set(t.RootAbs())
	a.projectKey = projectKeyFor(t)
	// Folder-level settings (T-0018): .vsgo/settings.json through this
	// project's Transport, so a remote project reads the remote file.
	// Only window-independent fields override user preferences; the
	// theme is re-applied here because it may now differ.
	a.folder = loadFolderPrefs(t)
	a.applyThemeNow()
	if _, isLocal := t.(*transport.Local); isLocal {
		a.recordRecent(RecentProject{Kind: "local", Path: t.RootAbs()})
	}
	a.tabs.Set(nil)
	// The commit card belongs to the previous project; it must not
	// survive a project switch (T-0042).
	a.closeCommitStat()
	// Residual per-project state the session does not restore: clear
	// it all here, BEFORE restoreSession below repopulates the new
	// project's session (previewRel in particular is re-set there for
	// a restored transient tab). Mirrors clearRemoteProject's teardown
	// list (T-0059); refreshGit/refreshCommits below refill git state.
	a.treeSel.Set("")
	a.previewRel = ""
	a.diffState = nil
	a.commitDiff.Set("") // closeCommitStat clears the card, not the standalone commit diff; the main view gates on commitDiff!="" && diffState!=nil, so a leftover pair flashes the old project's diff
	a.diagCount.Set(0)   // recountDiagnostics after restoreSession recomputes from the new project's docs
	a.problemSel.Set("")
	a.searchQuery.Set("")
	a.searchResults.Set(nil)
	a.searchSel.Set("")
	a.searchGen++ // invalidate any in-flight search from the old project (the query watch's scheduleSearch may bump it again; either way stale results lose)
	a.searchCapped.Set(false)
	a.searchRan.Set(false)
	a.searchRunning.Set(false)
	a.gitStatus.Set(gitsvcEmpty())
	a.gitSel.Set("")
	a.gitBusy.Set("")
	a.branches.Set(nil)
	a.branchPanel.Set(false)
	a.branchSel.Set("")
	a.commits.Set(nil)
	a.fileHunks.Set(nil)
	a.blameRel.Set("")
	a.blameLines.Set(nil)
	a.blameErr.Set("")
	a.blameDirty.Set(false)
	a.blameSel.Set("")
	a.showBlame.Set(false)
	a.activeRel.Set("")
	a.diffRel.Set("")
	a.serverText.Set("") // stale LSP/SSH status never survives a project switch
	a.lspStates.Set(nil)
	a.mru = nil         // session-local, but never across projects
	a.warnedLarge = nil // per-project large-file toasts re-arm
	// Expanded folders are per-project state too: restoreSession
	// below repopulates from THIS project's saved session. Left
	// over from the previous project they made syncWatches try to
	// watch nonexistent dirs under the new root (toast spam).
	// The outgoing project's snapshot was taken at the top of this
	// function (and by settleBeforeProjectSwitch at the entry points).
	a.treeOpen.Clear()
	a.mruVer.Update(func(v int) int { return v + 1 })
	a.backStack, a.fwdStack = nil, nil
	a.wired = map[string]bool{}
	a.pendingGoto = map[string]editor.Pos{}
	a.pendingScroll = map[string]int{}
	a.rootsVersion.Update(func(v int) int { return v + 1 })
	a.restoreSession()
	a.recountDiagnostics() // diagCount was zeroed above; recompute from the restored docs (usually 0 until the new LSP reports)
	a.syncWatches()        // root (+ session-expanded dirs) under watch now
	// treeOpen is final for this open: prefetch root + expanded
	// listings off the UI thread so first paint/expand is a cache hit.
	a.prefetchTree(ctx, a.proj)
	a.refreshGit()
	if a.activity.Peek() == "git" {
		a.refreshCommits()
	}
	// Opening any project drops the previous remote session; SSH call
	// sites re-mark the new one after this returns (markRemoteConnected).
	a.resetRemoteSession()
}

// remoteHostLabel is the persistent status identity: "user@host".
func remoteHostLabel(user, host string) string {
	user = strings.TrimSpace(user)
	host = strings.TrimSpace(host)
	if user == "" {
		return host
	}
	return user + "@" + host
}

// resetRemoteSession clears the remote chip/banner state and the saved
// reconnect profile (openProject, and therefore switching to a local
// folder, must not leave a stale host behind).
func (a *App) resetRemoteSession() {
	a.remoteHost.Set("")
	a.remoteState.Set("")
	a.remoteCfg = transport.SSHConfig{}
	a.remoteLabel = ""
	a.remoteHadPassword = false
	// A project switch (local, or the remote redial landing)
	// invalidates any open remote folder browser over the old root.
	a.closeRemoteFolderBrowser()
}

// markRemoteConnected publishes a successful SSH session: the label is
// the host as the user typed it (alias or literal), the user comes from
// the connected transport (which defaults an empty user), and the
// reconnect profile keeps the resolved root but never the password.
// The password flag only drives the explicit "re-enter it" prompt.
func (a *App) markRemoteConnected(cfg transport.SSHConfig, label string, t transport.Transport) {
	user := cfg.User
	if u, ok := t.(interface{ User() string }); ok && u.User() != "" {
		user = u.User()
	}
	a.remoteHadPassword = cfg.Password != ""
	cfg.Password = ""
	cfg.Root = t.RootAbs()
	a.remoteCfg = cfg
	a.remoteLabel = label
	a.remoteHost.Set(remoteHostLabel(user, label))
	a.remoteState.Set(remoteStateConnected)
}

// remoteDisconnect closes the SSH transport but keeps the project and
// every open document (including unsaved edits) in place. Saves then
// fail through the dead transport and surface the usual save toast;
// the banner offers Reconnect.
func (a *App) remoteDisconnect() {
	if a.remoteHost.Peek() == "" {
		a.toastMsg("No remote SSH session to disconnect.")
		return
	}
	if a.proj != nil && a.proj.T != nil {
		_ = a.proj.T.Close()
	}
	a.remoteState.Set(remoteStateDisconnected)
	a.toastMsg("Disconnected from " + a.remoteHost.Peek())
}

// hasDirtyDocs reports whether any open buffer has unsaved edits.
func (a *App) hasDirtyDocs() bool {
	if a.bufs == nil {
		return false
	}
	for _, d := range a.bufs.Docs() {
		if d.Buffer.Modified() {
			return true
		}
	}
	return false
}

// settleBeforeProjectSwitch is the pre-switch settlement every
// project-switch entry point runs before openProject destroys the
// outgoing project (T-0059): snapshot its session, then ask the
// per-document discard confirm (confirmDiscardDoc, the same flow as
// CloseDoc and window quit) for each modified buffer. Any refusal
// returns false and the caller must abort the switch untouched —
// SSH callers also close the already-dialed transport. With no
// project open it is a pass-through (saveSessionSoon no-ops).
//
// Deliberately NOT inside openProject: remoteReconnect carries dirty
// text across its rebuild in memory (captureRemoteDocs) and must not
// be asked to discard it, and the SSH callers have tails after
// openProject (recordRecent/markRemoteConnected) that must not run
// on a refused switch. openProject itself only force-snapshots.
func (a *App) settleBeforeProjectSwitch() bool {
	a.saveSessionSoon()
	if a.bufs == nil {
		return true
	}
	for _, d := range a.bufs.Docs() {
		if d.Buffer.Modified() && !a.confirmDiscardDoc(d) {
			return false
		}
	}
	return true
}

// confirmCloseRemote asks the destructive-action question (native
// dialog in production; confirmDialog seam in tests).
func (a *App) confirmCloseRemote(message, okLabel string) bool {
	if a.confirmDialog != nil {
		return a.confirmDialog(message, okLabel)
	}
	return confirmAction(a, message, okLabel)
}

// clearRemoteProject closes the remote project entirely and returns
// to the welcome page (Close Remote): dirty buffers confirm first,
// then the transport, LSP, buffers, tree and git state are torn
// down — the mirror of openProject's reset segment. The SSH
// settings.Last is cleared so the next launch does not auto-redial
// this host; Recent (including the SSH profile) and per-project
// Sessions intentionally survive, as they do across project switches.
// No saveSessionSoon: closing must not leave a session snapshot
// behind for the welcome state.
func (a *App) clearRemoteProject() {
	if a.remoteHost.Peek() == "" || a.proj == nil {
		a.toastMsg("No remote SSH session to close.")
		return
	}
	if a.hasDirtyDocs() {
		if !a.confirmCloseRemote("Close the remote project? Unsaved changes will be discarded.", "Close Remote") {
			return
		}
	}
	a.closeSSHBrowser()
	a.closeWatcher()
	if a.sshDialCancel != nil {
		a.sshDialCancel()
		a.sshDialCancel = nil
	}
	a.sshConnecting.Set(false)
	if a.lspCancel != nil {
		a.lspCancel()
		a.lspCancel = nil
	}
	a.lspCtx = nil
	if a.lspm != nil {
		a.lspm.Close()
		a.lspm = nil
	}
	_ = a.proj.T.Close()
	a.proj = nil
	a.bufs = nil
	a.git = nil
	a.folder = folderPrefs{}
	a.applyThemeNow() // folder override gone: user theme applies again
	a.hasProject.Set(false)
	a.projectName.Set("")
	a.projectKey = ""
	a.treeSel.Set("")
	a.treeOpen.Clear()
	a.rootsVersion.Update(func(v int) int { return v + 1 })
	a.tabs.Set(nil)
	a.activeRel.Set("")
	a.diffRel.Set("")
	a.diffState = nil
	a.serverText.Set("")
	a.lspStates.Set(nil)
	a.mru = nil
	a.mruVer.Update(func(v int) int { return v + 1 })
	a.backStack, a.fwdStack = nil, nil
	a.wired = map[string]bool{}
	a.pendingGoto = map[string]editor.Pos{}
	a.pendingScroll = map[string]int{}
	a.previewRel = ""
	a.diagCount.Set(0)
	a.problemsVer.Update(func(v int) int { return v + 1 })
	a.problemSel.Set("")
	a.gitStatus.Set(gitsvcEmpty())
	a.gitSel.Set("")
	a.gitBusy.Set("")
	a.branches.Set(nil)
	a.branchPanel.Set(false)
	a.branchSel.Set("")
	a.commits.Set(nil)
	a.closeCommitStat()
	if a.settings.Last != nil && a.settings.Last.Kind == "ssh" {
		a.settings.Last = nil
		a.saveSettings()
	}
	a.resetRemoteSession()
	a.toastMsg("Remote project closed.")
}

// remoteDocSnapshot preserves an open document across the reconnect
// rebuild: text is the buffer snapshot (dirty edits included), and the
// flag tells the restore whether the buffer must stay modified.
type remoteDocSnapshot struct {
	Rel       string
	Text      string
	Modified  bool
	Transient bool
}

func (a *App) captureRemoteDocs() []remoteDocSnapshot {
	if a.bufs == nil {
		return nil
	}
	docs := a.bufs.Docs()
	out := make([]remoteDocSnapshot, 0, len(docs))
	for _, d := range docs {
		out = append(out, remoteDocSnapshot{
			Rel:       d.Rel,
			Text:      d.Buffer.String(),
			Modified:  d.Buffer.Modified(),
			Transient: d.Transient,
		})
	}
	return out
}

// restoreRemoteDocs reopens the captured tabs on the reconnected
// transport (openProject already restored the session's clean files)
// and re-applies unsaved text as an edit so it stays modified.
func (a *App) restoreRemoteDocs(docs []remoteDocSnapshot, active string) {
	if a.bufs == nil {
		return
	}
	for _, s := range docs {
		if _, ok := a.bufs.Get(s.Rel); !ok {
			if _, err := a.bufs.Open(s.Rel); err != nil {
				continue // deleted on the host since: skip quietly
			}
		}
		d, ok := a.bufs.Get(s.Rel)
		if !ok {
			continue
		}
		a.wireEditor(d)
		a.lspm.Track(d)
		if s.Modified {
			d.Buffer.Set(s.Text)
		}
		d.Transient = s.Transient
		if s.Transient {
			a.previewRel = s.Rel
		}
	}
	a.tabs.Set(a.bufs.Docs())
	if _, ok := a.bufs.Get(active); ok {
		a.activeRel.Set(active)
	}
}

// prefillSSHPanel puts a saved profile back into the Connect SSH form
// (never the password) so a failed reconnect has an obvious next step.
func (a *App) prefillSSHPanel(cfg transport.SSHConfig, label string) {
	a.sshHost.Set(label)
	a.sshUser.Set(cfg.User)
	if cfg.Port > 0 {
		a.sshPort.Set(fmt.Sprintf("%d", cfg.Port))
	} else {
		a.sshPort.Set("")
	}
	a.sshKey.Set(cfg.IdentityFile)
	a.sshRoot.Set(cfg.Root)
	a.sshPass.Set("")
}

// openFolder is the context-aware Open Folder entry (title bar,
// welcome page, workbench.action.files.openFolder): a window is
// either local or remote (VS Code's model), so with a remote
// session marker present — connected or disconnected — it opens
// the REMOTE folder browser over the live connection instead of
// the local dialog, which would silently leave the remote
// context. openLocalFolder is the explicit escape hatch.
func (a *App) openFolder() {
	if a.remoteHost != nil && a.remoteHost.Peek() != "" {
		a.showRemoteFolderBrowser()
		return
	}
	a.openLocalFolder()
}

// redialRemote dials cfg in the background and, on success, opens
// the new transport as the project, restores docs (nil for a root
// switch: the old root's documents do not belong under the new
// root), re-marks the remote session and publishes the SSH status
// text — the shared tail of remoteReconnect and
// switchRemoteFolder. On failure the panel opens prefilled with
// cfg (its Root already names the intended folder).
//
// preserveDirty separates the two callers: remoteReconnect carries
// dirty text across in memory (docs non-nil), so no discard confirm
// may run; switchRemoteFolder discards the old root's documents, so
// it settles here — after the dial, before openProject — and a
// refusal closes the new transport and leaves the old project live.
func (a *App) redialRemote(cfg transport.SSHConfig, label string, docs []remoteDocSnapshot, active string, preserveDirty bool, successToast func(host string) string, errPrefix string) {
	a.remoteState.Set(remoteStateReconnecting)
	a.dialSSHHandled(cfg, func(t transport.Transport) {
		if !preserveDirty && !a.settleBeforeProjectSwitch() {
			_ = t.Close()
			a.remoteState.Set(remoteStateConnected) // old session never went away
			return
		}
		a.openProject(t)
		a.restoreRemoteDocs(docs, active)
		a.markRemoteConnected(cfg, label, t)
		a.serverText.Set("SSH " + a.remoteHost.Peek())
		if successToast != nil {
			a.toastMsg(successToast(a.remoteHost.Peek()))
		}
	}, func(err error) {
		a.remoteState.Set(remoteStateDisconnected)
		a.prefillSSHPanel(cfg, label)
		a.sshOpen.Set(true)
		a.toastError(errPrefix + err.Error())
	})
}

// remoteFolderTarget resolves a browser selection to the absolute
// target root on the hosting machine: an absolute input is used
// as-is (slash-cleaned); a relative selection joins the current
// transport's RootAbs (slash semantics via path.Join, so a POSIX
// remote root stays POSIX). "." resolves to the current root,
// making a switch to it a plain reconnect to the same project.
func (a *App) remoteFolderTarget(selected string) (string, bool) {
	selected = strings.TrimSpace(selected)
	if selected == "" {
		a.toastMsg("open remote folder: no folder selected")
		return "", false
	}
	if isAbsoluteRemotePath(selected) {
		return path.Clean(filepath.ToSlash(selected)), true
	}
	if a.proj == nil || a.proj.T == nil {
		a.toastMsg("open remote folder: no remote project is open")
		return "", false
	}
	rel := cleanRemoteBrowseRel(selected)
	root := filepath.ToSlash(a.proj.T.RootAbs())
	if rel == "." {
		return path.Clean(root), true
	}
	return path.Join(root, rel), true
}

// isAbsoluteRemotePath recognizes POSIX absolutes (a real SSH
// root) and host-OS absolutes (a fake transport in tests), plus a
// leading "~" which the SSH transport itself expands.
func isAbsoluteRemotePath(p string) bool {
	return path.IsAbs(p) || filepath.IsAbs(p) || strings.HasPrefix(p, "~/") || p == "~"
}

// switchRemoteFolder switches this single window to another folder
// on the SAME remote host by redialing with a new Root (the
// reconnect-proven path: markRemoteConnected rewrites cfg.Root to
// the connected transport's RootAbs anyway). There is no
// multi-window "keep the old remote project open" semantic — one
// window, one project, as everywhere else in this app;
// openProject's session restore keys off the new root, so the old
// project's tabs stay isolated under its own key.
func (a *App) switchRemoteFolder(selected string) {
	if a.remoteHost.Peek() == "" {
		a.toastMsg("No remote SSH session to switch folders on.")
		return
	}
	cfg, label := a.remoteCfg, a.remoteLabel
	if cfg.Host == "" {
		a.toastMsg("open remote folder: no saved connection profile; use the SSH panel.")
		a.sshOpen.Set(true)
		return
	}
	target, ok := a.remoteFolderTarget(selected)
	if !ok {
		return
	}
	cfg.Root = target
	a.closeRemoteFolderBrowser()
	if a.remoteHadPassword {
		// The password is never persisted, so a password session
		// cannot be redialed silently (remoteReconnect's rule):
		// open the SSH panel prefilled for the new root and let
		// the user re-enter it. The browser selection is not
		// applied until that connect succeeds.
		a.remoteState.Set(remoteStateDisconnected)
		a.prefillSSHPanel(cfg, label)
		a.sshRoot.Set(target) // prefill already wrote cfg.Root; keep the target explicit
		a.sshOpen.Set(true)
		a.toastMsg("open remote folder: this session used a password that is not saved; enter it in the SSH panel to open " + target + ".")
		return
	}
	a.saveSessionSoon() // snapshot the OLD root's session early (also covers a failed dial); the discard confirm runs at landing in redialRemote (settleBeforeProjectSwitch)
	a.redialRemote(cfg, label, nil, "", false, func(host string) string {
		return "Opened " + target + " on " + host
	}, "open remote folder: ")
}

// remoteReconnect redials the saved passwordless profile. A session
// that was authenticated with a password cannot be revived silently
// (the password is never persisted): it opens the SSH panel prefilled
// for the user to re-enter it, instead of pretending to reconnect.
func (a *App) remoteReconnect() {
	if a.remoteHost.Peek() == "" {
		a.toastMsg("No remote SSH session to reconnect.")
		return
	}
	cfg, label := a.remoteCfg, a.remoteLabel
	if cfg.Host == "" {
		a.toastMsg("reconnect: no saved connection profile; use the SSH panel.")
		a.sshOpen.Set(true)
		return
	}
	if a.remoteHadPassword {
		a.remoteState.Set(remoteStateDisconnected)
		a.prefillSSHPanel(cfg, label)
		a.sshOpen.Set(true)
		a.toastMsg("reconnect: this session used a password that is not saved; enter it in the SSH panel.")
		return
	}
	a.saveSessionSoon() // snapshot tabs before openProject rebuilds the stack
	docs := a.captureRemoteDocs()
	active := a.activeRel.Peek()
	a.redialRemote(cfg, label, docs, active, true, func(host string) string {
		return "Reconnected to " + host
	}, "reconnect: ")
}
