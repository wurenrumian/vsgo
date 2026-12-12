package app

import (
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"vsgo/internal/settings"
	"vsgo/internal/transport"
)

// it keeps its signature and its forced outgoing-session snapshot
func (a *App) openProject(t transport.Transport) {
	a.openProjectIntent(t, intentForTransport(t))
}

// openProjectIntent is openProject with the T-0065 open
func (a *App) openProjectIntent(t transport.Transport, intent trustIntent) {
	key := projectKeyFor(t)
	if a.focusProjectOwner(key) {
		_ = t.Close()
		return
	}
	if owner := a.ensureHub().claimProject(a.slotID(), key); owner != a.slotID() {
		if app := a.ownerAppForKey(key); app != nil && app != a {
			a.Orchestrator().activateSlot(app.slotID())
			app.activateBundleByKey(key)
			_ = t.Close()
			return
		}
		// Stale owner (window vanished without releasing): take it.
		a.ensureHub().releaseProject(owner, key)
		a.ensureHub().claimProject(a.slotID(), key)
	}
	a.saveSessionSoon()
	a.closedStack = nil
	if existing := a.bundleByKey(key); existing != nil {
		_ = t.Close()
		a.pendingEditorRoot = false
		if intent == trustIntentExplicitLocal && !existing.trusted {
			a.trustBundle(existing)
		}
		a.activateBundle(existing)
		return
	}
	b := a.buildBundleIntent(t, descForTransport(t), intent)
	a.activateBundle(b)
	a.enforceBundleLimit()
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

// beginRemoteDial publishes an in-flight SSH dial target for UI progress hints.
func (a *App) beginRemoteDial(target string) int {
	a.remoteDialSeq++
	if a.remoteDialTarget != nil {
		a.remoteDialTarget.Set(strings.TrimSpace(target))
	}
	return a.remoteDialSeq
}

// endRemoteDial clears the dial target if seq is 0 (unconditional) or matches the latest dial.
func (a *App) endRemoteDial(seq int) {
	if seq != 0 && seq != a.remoteDialSeq {
		return
	}
	if a.remoteDialTarget != nil {
		a.remoteDialTarget.Set("")
	}
}

// resetRemoteSession clears the remote chip/banner state and the saved
// folder, must not leave a stale host behind).
func (a *App) resetRemoteSession() {
	a.remoteHost.Set("")
	a.remoteState.Set("")
	a.remoteCfg = transport.SSHConfig{}
	a.remoteLabel = ""
	a.remoteHadPassword = false
	a.closeRemoteFolderBrowser()
}

// markRemoteConnected publishes a successful SSH session: the label is
// the host as the user typed it (alias or literal), the user comes from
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
	a.syncRemotePlainToActiveBundle()
	if a.activeBundle != nil {
		a.activeBundle.disconnected = false
		a.cancelAutoReconnect(a.activeBundle, true)
	}
}

// remoteDisconnect closes the SSH transport but keeps the project and
// every open document (including unsaved edits) in place. Saves then
func (a *App) remoteDisconnect() {
	if a.remoteHost.Peek() == "" {
		a.toastMsg("No remote SSH session to disconnect.")
		return
	}
	if a.proj != nil && a.proj.T != nil {
		_ = a.proj.T.Close()
	}
	if a.activeBundle != nil {
		a.activeBundle.disconnected = true
		a.activeBundle.t = nil
		a.cancelAutoReconnect(a.activeBundle, true)
	}
	a.remoteState.Set(remoteStateDisconnected)
	if a.treeLoading != nil {
		a.treeLoading.Set(false)
	}
	if a.gitState != nil && a.gitState.loading != nil {
		a.gitState.loading.Set(false)
	}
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

// settleBeforeProjectSwitch is the settlement for the one switch
func (a *App) settleBeforeProjectSwitch() bool {
	a.saveSessionSoon()
	return a.settleDocs(a.bufs)
}

// confirmCloseRemote asks the destructive-action question (native
// dialog in production; confirmDialog seam in tests).
func (a *App) confirmCloseRemote(message, okLabel string) bool {
	if a.confirmDialog != nil {
		return a.confirmDialog(message, okLabel)
	}
	return confirmAction(a, message, okLabel)
}

// clearRemoteProject closes the ACTIVE bundle when it is a remote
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
	a.cancelAutoReconnect(a.activeBundle, true)
	// Close Remote supersedes handled dials still in flight: a
	// late landing must not resurrect the session being closed.
	a.dialSeq++
	a.endRemoteDial(0)
	a.closeSSHBrowser()
	if a.sshDialCancel != nil {
		a.sshDialCancel()
		a.sshDialCancel = nil
	}
	a.sshConnecting.Set(false)
	clearLastAndToast := func() {
		if a.settings.Last != nil && a.settings.Last.Kind == "ssh" {
			a.settings.Last = nil
			a.saveSettings()
		}
		a.toastMsg("Remote project closed.")
	}
	b := a.activeBundle
	if b == nil {
		a.closeWatcher()
		if a.lspCancel != nil {
			a.lspCancel()
			a.lspCancel = nil
		}
		if a.lspm != nil {
			a.lspm.Close()
		}
		if a.proj != nil && a.proj.T != nil {
			_ = a.proj.T.Close()
		}
		a.resetToWelcome()
		clearLastAndToast()
		return
	}
	a.closeActiveBundle(b, clearLastAndToast)
}

// remoteDocSnapshot preserves an open document across the reconnect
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
		if d.External() || d.Untitled() {
			continue // non-project docs are not snapshot/restored (T-0032③)
		}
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
func (a *App) restoreRemoteDocs(docs []remoteDocSnapshot, active string) {
	if a.bufs == nil {
		return
	}
	for _, s := range docs {
		if _, ok := a.bufs.Get(s.Rel); !ok {
			if _, err := a.bufs.Open(s.Rel); err != nil {
				if !s.Modified {
					continue // clean doc, deleted on host: nothing to lose
				}
				// Dirty doc deleted on the host while offline:
				if werr := a.bufs.Transport().Write(s.Rel, []byte(s.Text)); werr != nil {
					a.toastError(fmt.Sprintf("%s was deleted on the remote host and could not be recreated (%v); its unsaved changes could not be restored.", s.Rel, werr))
					continue
				}
				if _, err := a.bufs.Open(s.Rel); err != nil {
					a.toastError(fmt.Sprintf("%s was deleted on the remote host; recreated with your unsaved changes but reopening failed: %v", s.Rel, err))
					continue
				}
				a.toastMsg(fmt.Sprintf("%s was deleted on the remote host while disconnected; your unsaved changes were recreated on the host.", s.Rel))
			}
		}
		d, ok := a.bufs.Get(s.Rel)
		if !ok {
			continue
		}
		a.applyStoredLanguage(d)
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
func (a *App) openFolder() {
	if a.remoteHost != nil && a.remoteHost.Peek() != "" {
		a.showRemoteFolderBrowser()
		return
	}
	a.openLocalFolder()
}

// redialRemote dials cfg in the background and, on success, opens
func (a *App) redialRemote(cfg transport.SSHConfig, label string, docs []remoteDocSnapshot, active string, preserveDirty bool, successToast func(host string) string, errPrefix string) {
	a.redialRemoteVariant(cfg, label, docs, active, preserveDirty, successToast, errPrefix, nil, nil)
}

// redialRemoteVariant is redialRemote plus the automatic-reconnect
func (a *App) redialRemoteVariant(cfg transport.SSHConfig, label string, docs []remoteDocSnapshot, active string, preserveDirty bool, successToast func(host string) string, errPrefix string, guard func() bool, onFailure func(error)) {
	a.remoteState.Set(remoteStateReconnecting)
	a.dialSSHHandled(cfg, func(t transport.Transport) {
		if guard != nil && !guard() {
			_ = t.Close()
			return
		}
		if !preserveDirty && !a.settleBeforeProjectSwitch() {
			_ = t.Close()
			a.remoteState.Set(remoteStateConnected) // old session never went away
			return
		}
		if preserveDirty {
			if docs == nil {
				// Capture AFTER the dial succeeded, on the UI
				docs, active = a.captureRemoteDocs(), a.activeRel.Peek()
			}
			layout := a.captureLayoutSnapshot()
			if b := a.activeBundle; b != nil {
				// swap in place, documents/snapshots survive.
				a.rebuildBundleTransport(b, t)
				a.restoreRemoteDocs(docs, active)
				if layout != nil {
					a.applySessionLayout(settings.Session{Layout: layout})
				}
				var rels []string
				for _, s := range docs {
					rels = append(rels, s.Rel)
				}
				a.prewarmBundleBase(b, rels)
				a.recountDiagnostics()
				a.prefetchTree(b.ctx, b.proj)
				if a.gitState != nil && a.gitState.loading != nil {
					a.gitState.loading.Set(true)
				}
				a.refreshGit()
				a.markRemoteConnected(cfg, label, t)
				a.serverText.Set("SSH " + a.remoteHost.Peek())
				a.recordOpenProjects()
				if successToast != nil {
					a.toastMsg(successToast(a.remoteHost.Peek()))
				}
				return
			}
		}
		oldB := a.activeBundle
		var nb *projectBundle
		conn := t
		if existing := a.bundleByKey(projectKeyFor(t)); existing != nil {
			// Target root already resident (switch to "." or a
			// subfolder): reuse its services and documents. Rebuilding
			// its transport would discard resident docs, so keep it
			// and close the redundant dialed connection.
			usedDial := false
			if !existing.built {
				a.materializeBundle(existing, t)
				usedDial = true
			}
			nb = existing
			a.activateBundle(nb)
			if !usedDial {
				_ = t.Close()
				conn = existing.t // nil while disconnected: let auto-reconnect run
			}
		} else {
			nb = a.buildBundle(t, descForTransport(t))
			a.activateBundle(nb)
			a.enforceBundleLimit()
		}
		if oldB != nil && oldB != nb {
			a.destroyBundle(oldB)
		}
		a.restoreRemoteDocs(docs, active)
		if conn != nil {
			a.markRemoteConnected(cfg, label, conn)
		}
		a.serverText.Set("SSH " + a.remoteHost.Peek())
		if successToast != nil {
			a.toastMsg(successToast(a.remoteHost.Peek()))
		}
	}, func(err error) {
		if onFailure != nil {
			onFailure(err)
			return
		}
		a.remoteState.Set(remoteStateDisconnected)
		a.prefillSSHPanel(cfg, label)
		a.sshOpen.Set(true)
		a.toastError(errPrefix + err.Error())
	})
}

// remoteFolderTarget resolves a browser selection to the absolute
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
func isAbsoluteRemotePath(p string) bool {
	return path.IsAbs(p) || filepath.IsAbs(p) || strings.HasPrefix(p, "~/") || p == "~"
}

// notePasswordPromptState publishes disconnected for a password
// must not falsely mark it disconnected when the user cancels.
func (a *App) notePasswordPromptState() {
	if a.remoteState.Peek() != remoteStateConnected {
		a.remoteState.Set(remoteStateDisconnected)
	}
}

// switchRemoteFolder switches this single window to another folder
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
		a.notePasswordPromptState()
		a.prefillSSHPanel(cfg, label)
		a.sshRoot.Set(target) // prefill already wrote cfg.Root; keep the target explicit
		a.sshOpen.Set(true)
		a.toastMsg("open remote folder: this session used a password that is not saved; enter it in the SSH panel to open " + target + ".")
		return
	}
	a.cancelAutoReconnect(a.activeBundle, true)
	a.saveSessionSoon() // snapshot the OLD root's session early (also covers a failed dial); the discard confirm runs at landing in redialRemote (settleBeforeProjectSwitch)
	a.redialRemote(cfg, label, nil, "", false, func(host string) string {
		return "Opened " + target + " on " + host
	}, "open remote folder: ")
}

// remoteReconnect redials the saved passwordless profile. A session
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
		a.notePasswordPromptState()
		a.prefillSSHPanel(cfg, label)
		a.sshOpen.Set(true)
		a.toastMsg("reconnect: this session used a password that is not saved; enter it in the SSH panel.")
		return
	}
	// Manual takeover (generation bump): an automatic chain never
	a.cancelAutoReconnect(a.activeBundle, true)
	a.saveSessionSoon() // snapshot tabs before openProject rebuilds the stack
	a.redialRemote(cfg, label, nil, "", true, func(host string) string {
		return "Reconnected to " + host
	}, "reconnect: ")
}
