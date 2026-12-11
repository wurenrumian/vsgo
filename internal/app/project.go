package app

import (
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"vsgo/internal/transport"
)

// openProject is the transport entry point (T-0061 bundle model):
// it keeps its signature and its forced outgoing-session snapshot
// (T-0059 fallback for missed entries), but the project it opens
// is now a resident bundle. A transport whose session key already
// has a live bundle closes the duplicate and activates that bundle
// (no rebuild, no re-dial); a new key cold-builds a bundle and
// activates it, then runs the LRU limit check. Test scaffolding
// calling openProject directly keeps the old no-settle semantics.
func (a *App) openProject(t transport.Transport) {
	a.openProjectIntent(t, intentForTransport(t))
}

// openProjectIntent is openProject with the T-0065 open
// classification: explicit local trusts (and persists the mark,
// including re-opening an already-resident restricted bundle),
// restore/remote restrict unless previously marked.
func (a *App) openProjectIntent(t transport.Transport, intent trustIntent) {
	a.saveSessionSoon()
	a.closedStack = nil
	key := projectKeyFor(t)
	if existing := a.bundleByKey(key); existing != nil {
		_ = t.Close()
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
	a.syncRemotePlainToActiveBundle()
	if a.activeBundle != nil {
		a.activeBundle.disconnected = false
		// A live session ends any detected-loss chain.
		a.cancelAutoReconnect(a.activeBundle, true)
	}
}

// remoteDisconnect closes the SSH transport but keeps the project and
// every open document (including unsaved edits) in place. Saves then
// fail through the dead transport and surface the usual save toast;
// the banner offers Reconnect.
// Manual disconnect: cancels any automatic-reconnect chain and
// clears the detected-loss flag, so it never auto-redials.
func (a *App) remoteDisconnect() {
	if a.remoteHost.Peek() == "" {
		a.toastMsg("No remote SSH session to disconnect.")
		return
	}
	if a.proj != nil && a.proj.T != nil {
		_ = a.proj.T.Close()
	}
	if a.activeBundle != nil {
		// The bundle keeps its documents and snapshot; only the
		// transport reference dies (t=nil marks the disconnect for
		// the capsule; proj.T still points at the closed transport,
		// as before bundles).
		a.activeBundle.disconnected = true
		a.activeBundle.t = nil
		a.cancelAutoReconnect(a.activeBundle, true)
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

// settleBeforeProjectSwitch is the settlement for the one switch
// path that DESTROYS the outgoing project (T-0061 ruling): snapshot
// its session, then ask the per-document discard confirm
// (confirmDiscardDoc, the same flow as CloseDoc and window quit)
// for each modified buffer. Any refusal returns false and the
// caller must abort untouched. Its sole caller is redialRemote's
// preserveDirty=false landing (switchRemoteFolder adopting a new
// root destroys the old bundle). Ordinary switches — openProjectLocal,
// launch paths, panel/recent SSH dials, capsule clicks — only park
// the outgoing bundle and deliberately do NOT settle here: the
// park snapshot (plus openProject's forced snapshot) preserves
// everything, and asking "Close without saving" for a switch that
// closes nothing was the T-0059-era contradiction this ruling ends.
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
// session (Close Remote, T-0061 narrowed semantics): dirty buffers
// confirm first (the historical single confirm), then the bundle
// is destroyed. With no other bundle resident this is exactly the
// pre-bundle behaviour (welcome page via resetToWelcome, SSH
// settings.Last cleared, Recent and per-project Sessions survive,
// no session snapshot for the welcome state). With other bundles
// resident the MRU one activates instead of the welcome page.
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
		// Defensive: every open creates a bundle, so this is the
		// pre-bundle teardown shape only.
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
		if d.External() {
			continue // read-only outside-project docs are not snapshot/restored (T-0032③)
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
// transport (openProject already restored the session's clean files)
// and re-applies unsaved text as an edit so it stays modified.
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
				// NEVER silently drop unsaved work. Recreate
				// the file with the captured text through the
				// transport and reopen it (buffers has no
				// in-memory unsaved constructor, so the
				// transport write is the only saveable
				// preservation). The reopened doc then holds
				// exactly the captured text — clean against
				// the recreated file, still saveable, and the
				// toast below says what happened loudly.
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
	a.redialRemoteVariant(cfg, label, docs, active, preserveDirty, successToast, errPrefix, nil, nil)
}

// redialRemoteVariant is redialRemote plus the automatic-reconnect
// chain's landing guards: guard (when non-nil) is re-checked at
// landing — a stale generation (park, manual takeover, destroy)
// closes a late success transport and leaves the app untouched; a
// failure with guard failing is silent. onFailure (when non-nil)
// replaces the default panel-opening failure tail so intermediate
// attempts stay silent (the chain schedules the next step or stops
// with one rate-limited toast).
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
				// thread immediately before the rebuild: edits
				// typed while redialing must survive (the old
				// pre-dial snapshot silently overwrote them).
				// docs==nil + preserveDirty is the capture-at-
				// landing contract (manual + auto reconnect).
				docs, active = a.captureRemoteDocs(), a.activeRel.Peek()
			}
			if b := a.activeBundle; b != nil {
				// Same bundle, new transport (T-0061): services
				// swap in place, documents/snapshots survive.
				// Never openProject here — its key dedup would
				// close the fresh transport and activate the
				// bundle still bound to the dead connection.
				a.rebuildBundleTransport(b, t)
				a.restoreRemoteDocs(docs, active)
				// Warm DiffBase for the restored docs (the
				// materialize prewarm used session files, which
				// may lag the captured dirty set).
				var rels []string
				for _, s := range docs {
					rels = append(rels, s.Rel)
				}
				a.prewarmBundleBase(b, rels)
				a.recountDiagnostics()
				a.prefetchTree(b.ctx, b.proj)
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
		// Root switch (or no active bundle): the settled old
		// bundle is destroyed after the new one activates —
		// parking it would resurrect the discarded root in the
		// capsule list.
		oldB := a.activeBundle
		var nb *projectBundle
		if existing := a.bundleByKey(projectKeyFor(t)); existing != nil {
			// Target root already resident (switch to "." or a
			// previously opened root): activate it and swap in
			// the fresh transport instead of building a duplicate
			// bundle for the same key. Activate BEFORE the swap
			// so parking the outgoing bundle still reads its own
			// projectKey/services.
			if !existing.built {
				a.materializeBundle(existing, t)
			}
			nb = existing
			a.activateBundle(nb)
			if existing.t != t {
				a.rebuildBundleTransport(existing, t)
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
		a.markRemoteConnected(cfg, label, t)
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

// notePasswordPromptState publishes disconnected for a password
// re-entry prompt ONLY when the session is not live-connected:
// opening the panel over a live password session (folder switch)
// must not falsely mark it disconnected when the user cancels.
func (a *App) notePasswordPromptState() {
	if a.remoteState.Peek() != remoteStateConnected {
		a.remoteState.Set(remoteStateDisconnected)
	}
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
		a.notePasswordPromptState()
		a.prefillSSHPanel(cfg, label)
		a.sshRoot.Set(target) // prefill already wrote cfg.Root; keep the target explicit
		a.sshOpen.Set(true)
		a.toastMsg("open remote folder: this session used a password that is not saved; enter it in the SSH panel to open " + target + ".")
		return
	}
	// Manual takeover: the folder switch owns reconnection now, so
	// any detected-loss chain for the old root is cancelled.
	a.cancelAutoReconnect(a.activeBundle, true)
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
		a.notePasswordPromptState()
		a.prefillSSHPanel(cfg, label)
		a.sshOpen.Set(true)
		a.toastMsg("reconnect: this session used a password that is not saved; enter it in the SSH panel.")
		return
	}
	// Manual takeover (generation bump): an automatic chain never
	// dials alongside or after this manual reconnect.
	a.cancelAutoReconnect(a.activeBundle, true)
	a.saveSessionSoon() // snapshot tabs before openProject rebuilds the stack
	// docs=nil + preserveDirty: captured at landing after the dial
	// (edits made while redialing survive).
	a.redialRemote(cfg, label, nil, "", true, func(host string) string {
		return "Reconnected to " + host
	}, "reconnect: ")
}
