package app

import (
	"context"
	"fmt"
	"path"
	"path/filepath"
	"strings"
	"time"

	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/locales"
	"vsgo/internal/settings"
	"vsgo/internal/transport"
)

// it keeps its signature and its forced outgoing-session snapshot
func (a *App) openProject(t transport.Transport) {
	a.openProjectIntent(t, intentForTransport(t))
}

// openProjectIntent opens a transport with an explicit trust intent and
// reports whether the transport's project became active in a.
func (a *App) openProjectIntent(t transport.Transport, intent trustIntent) bool {
	key := projectKeyFor(t)
	if a.focusProjectOwner(key) {
		_ = t.Close()
		return false
	}
	if owner := a.ensureHub().claimProject(a.slotID(), key); owner != a.slotID() {
		if app := a.ownerAppForKey(key); app != nil && app != a {
			a.Orchestrator().activateSlot(app.slotID())
			app.activateBundleByKey(key)
			_ = t.Close()
			return false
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
		return true
	}
	// One project per window: the incoming project takes the window,
	// so the current bundle is settled and retired first.
	if !a.retireBundlesForOpen() {
		a.ensureHub().releaseProject(a.slotID(), key)
		_ = t.Close()
		return false
	}
	b := a.buildBundleIntent(t, descForTransport(t), intent)
	a.activateBundle(b)
	a.enforceBundleLimit()
	return true
}

// retireBundlesForOpen closes the window's current project before a new
// one opens, settling dirty docs. A refused settle keeps the window as
// it is and reports false.
func (a *App) retireBundlesForOpen() bool {
	if a.isEditorOnly() {
		return true
	}
	for _, old := range append([]*projectBundle(nil), a.bundles...) {
		if old == nil || old.destroyed || old.editorRoot {
			continue
		}
		if !a.settleBundle(old) {
			return false
		}
		if a.activeBundle == old {
			a.closeActiveBundle(old, nil)
			continue
		}
		a.destroyBundle(old)
	}
	return true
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
	a.remoteCfg = remoteProfile{}
	a.remoteLabel = ""
	a.remoteHadPassword = false
	a.closeRemoteFolderBrowser()
}

// markRemoteConnected records a connected remote session's host and state.
func (a *App) markRemoteConnected(p remoteProfile, label string, t transport.Transport) {
	user := p.SSH.User
	if p.isWSL() {
		user = p.WSL.User
	}
	if u, ok := t.(interface{ User() string }); ok && u.User() != "" {
		user = u.User()
	}
	a.remoteHadPassword = p.hadPassword()
	a.remoteCfg = p.dropSecret().withRoot(t.RootAbs())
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
		a.toastMsg(locales.ToastNoRemoteSessionDisconnect())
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
	a.toastMsg(locales.ToastDisconnectedFrom(a.remoteHost.Peek()))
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
		a.toastMsg(locales.ToastNoRemoteSessionClose())
		return
	}
	if a.hasDirtyDocs() {
		if !a.confirmCloseRemote(locales.DialogCloseRemoteProject(), locales.DialogCloseRemote()) {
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
		if a.settings.Last != nil && isRemoteKind(a.settings.Last.Kind) {
			a.settings.Last = nil
			a.saveSettings()
		}
		a.toastMsg(locales.ToastRemoteProjectClosed())
	}
	b := a.activeBundle
	if b == nil {
		a.closeWatcher()
		if a.lspCancel != nil {
			a.lspCancel()
			a.lspCancel = nil
		}
		if a.lspm != nil {
			closeLSPDetached(a.lspm)
			a.lspm = nil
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

// remoteDocSnapshot preserves an open document across a reconnect.
type remoteDocSnapshot struct {
	Rel       string
	Text      string
	Modified  bool
	Transient bool
	Untitled  bool
	DiskSize  int64
	DiskMod   time.Time
}

func (a *App) captureRemoteDocs() []remoteDocSnapshot {
	if a.bufs == nil {
		return nil
	}
	docs := a.bufs.Docs()
	out := make([]remoteDocSnapshot, 0, len(docs))
	for _, d := range docs {
		if d.External() {
			continue
		}
		out = append(out, remoteDocSnapshot{
			Rel:       d.Rel,
			Text:      d.Buffer.String(),
			Modified:  d.Buffer.Modified(),
			Transient: d.Transient,
			Untitled:  d.Untitled(),
			DiskSize:  d.DiskSize,
			DiskMod:   d.DiskMod,
		})
	}
	return out
}

type remoteRestoreFetch struct {
	have      bool
	recreated bool
	data      []byte
	info      transport.Info
	errMsg    string
	isErr     bool
}

// prefetchRemoteRestore reads and, when needed, recreates reconnect
// documents off the UI thread; restoreRemoteDocsFrom applies the result.
func prefetchRemoteRestore(ctx context.Context, t transport.Transport, docs []remoteDocSnapshot) []remoteRestoreFetch {
	out := make([]remoteRestoreFetch, len(docs))
	if t == nil || len(docs) == 0 {
		return out
	}
	bufs := buffers.NewManager(t)
	for i, s := range docs {
		if s.Untitled {
			continue
		}
		if ctx.Err() != nil {
			return out
		}
		data, info, err := bufs.FetchFile(ctx, s.Rel)
		if err == nil {
			if ctx.Err() != nil {
				return out
			}
			out[i] = remoteRestoreFetch{have: true, data: data, info: info}
			continue
		}
		if ctx.Err() != nil {
			return out
		}
		if !s.Modified {
			continue // clean doc, deleted on host: nothing to lose
		}
		// Dirty doc deleted on the host while offline: recreate it first.
		if werr := t.Write(ctx, s.Rel, []byte(s.Text)); werr != nil {
			if ctx.Err() != nil {
				return out
			}
			out[i] = remoteRestoreFetch{
				errMsg: locales.ToastRemoteDocDeletedRecreateFailed(s.Rel, werr.Error()),
				isErr:  true,
			}
			continue
		}
		data, info, err = bufs.FetchFile(ctx, s.Rel)
		if err != nil {
			if ctx.Err() != nil {
				return out
			}
			out[i] = remoteRestoreFetch{
				errMsg: locales.ToastRemoteDocDeletedReopenFailed(s.Rel, err.Error()),
				isErr:  true,
			}
			continue
		}
		if ctx.Err() != nil {
			return out
		}
		out[i] = remoteRestoreFetch{have: true, recreated: true, data: data, info: info}
	}
	return out
}

// restoreRemoteDocs reopens the captured tabs on the reconnected transport.
func (a *App) restoreRemoteDocs(docs []remoteDocSnapshot, active string) {
	a.restoreRemoteDocsFrom(docs, active, nil)
}

func (a *App) restoreRemoteDocsFrom(docs []remoteDocSnapshot, active string, fetches []remoteRestoreFetch) {
	if a.bufs == nil {
		return
	}
	activeKey := active
	for i, s := range docs {
		if s.Untitled {
			d := a.bufs.NewUntitled()
			if s.Text != "" {
				d.Buffer.Set(s.Text)
			}
			a.wireEditor(d)
			if s.Rel == active {
				activeKey = d.Rel
			}
			continue
		}
		recreated := false
		if _, ok := a.bufs.Get(s.Rel); !ok {
			if fetches == nil {
				if _, err := a.bufs.Open(s.Rel); err != nil {
					if !s.Modified {
						continue // clean doc, deleted on host: nothing to lose
					}
					if werr := a.bufs.Transport().Write(a.gitCtx(), s.Rel, []byte(s.Text)); werr != nil {
						a.toastError(locales.ToastRemoteDocDeletedRecreateFailed(s.Rel, werr.Error()))
						continue
					}
					if _, err := a.bufs.Open(s.Rel); err != nil {
						a.toastError(locales.ToastRemoteDocDeletedReopenFailed(s.Rel, err.Error()))
						continue
					}
					recreated = true
					a.toastMsg(locales.ToastRemoteDocDeletedRecreated(s.Rel))
				}
			} else {
				var f remoteRestoreFetch
				if i < len(fetches) {
					f = fetches[i]
				}
				if f.errMsg != "" {
					if f.isErr {
						a.toastError(f.errMsg)
					} else {
						a.toastMsg(f.errMsg)
					}
					continue
				}
				if !f.have {
					continue
				}
				if _, err := a.bufs.OpenPreloaded(s.Rel, f.data, f.info); err != nil {
					if f.recreated {
						a.toastError(locales.ToastRemoteDocDeletedReopenFailed(s.Rel, err.Error()))
					}
					continue
				}
				recreated = f.recreated
				if recreated {
					a.toastMsg(locales.ToastRemoteDocDeletedRecreated(s.Rel))
				}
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
			remoteChanged := !recreated && (d.DiskSize != s.DiskSize || (!s.DiskMod.IsZero() && !d.DiskMod.Equal(s.DiskMod)))
			d.Buffer.Set(s.Text)
			if remoteChanged {
				d.Conflict = true
			}
		}
		d.Transient = s.Transient
		if s.Transient {
			a.previewRel = s.Rel
		}
	}
	a.tabs.Set(a.bufs.Docs())
	if _, ok := a.bufs.Get(activeKey); ok {
		a.activeRel.Set(activeKey)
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

// prefillRemotePanel reopens the connect panel for p (SSH form or WSL
// picker) so a failed redial or a saved profile can be retried by hand.
func (a *App) prefillRemotePanel(p remoteProfile, label, root string) {
	if p.isWSL() {
		a.openWSLPanelPrefilled(transport.WSLConfig{Distro: p.WSL.Distro, User: p.WSL.User, Root: root})
		return
	}
	a.prefillSSHPanel(p.SSH, label)
	if root != "" {
		a.sshRoot.Set(root)
	}
	a.sshOpen.Set(true)
}

// openFolder opens the local or remote folder picker for the active context.
func (a *App) openFolder() {
	if a.remoteHost != nil && a.remoteHost.Peek() != "" {
		a.showRemoteFolderBrowser()
		return
	}
	a.openLocalFolder()
}

// redialRemote dials p in the background and, on success, opens
func (a *App) redialRemote(p remoteProfile, label string, docs []remoteDocSnapshot, active string, preserveDirty bool, successToast func(host string) string, errPrefix string) {
	a.redialRemoteVariant(p, label, docs, active, preserveDirty, successToast, errPrefix, nil, nil)
}

// redialRemoteVariant is redialRemote plus the automatic-reconnect
func (a *App) redialRemoteVariant(p remoteProfile, label string, docs []remoteDocSnapshot, active string, preserveDirty bool, successToast func(host string) string, errPrefix string, guard func() bool, onFailure func(error)) {
	prevState := a.remoteState.Peek()
	a.remoteState.Set(remoteStateReconnecting)
	a.dialRemoteHandled(p, func(t transport.Transport) {
		if guard != nil && !guard() {
			_ = t.Close()
			return
		}
		if !preserveDirty && !a.settleBeforeProjectSwitch() {
			_ = t.Close()
			a.remoteState.Set(prevState)
			return
		}
		var layout *settings.LayoutSnapshot
		preserveTarget := (*projectBundle)(nil)
		captureLiveDocs := false
		if preserveDirty {
			if docs == nil {
				// Capture AFTER the dial succeeded, on the UI thread.
				docs, active = a.captureRemoteDocs(), a.activeRel.Peek()
				captureLiveDocs = true
			}
			layout = a.captureLayoutSnapshot()
			preserveTarget = a.activeBundle
		}
		apply := func(fetches []remoteRestoreFetch) {
			if preserveDirty {
				if b := a.activeBundle; b != nil {
					if captureLiveDocs {
						// Re-snapshot live dirty buffers so edits typed during prefetch survive.
						docs, active = a.captureRemoteDocs(), a.activeRel.Peek()
						layout = a.captureLayoutSnapshot()
					}
					// swap in place, documents/snapshots survive.
					a.rebuildBundleTransport(b, t)
					a.restoreRemoteDocsFrom(docs, active, fetches)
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
					a.markRemoteConnected(p, label, t)
					a.serverText.Set(p.serverPrefix() + a.remoteHost.Peek())
					a.recordOpenProjects()
					if successToast != nil {
						a.toastMsg(successToast(a.remoteHost.Peek()))
					}
					return
				}
			}
			targetKey := projectKeyFor(t)
			if a.focusProjectOwner(targetKey) {
				_ = t.Close()
				a.remoteState.Set(prevState)
				return
			}
			if owner := a.ensureHub().claimProject(a.slotID(), targetKey); owner != a.slotID() {
				if app := a.ownerAppForKey(targetKey); app != nil && app != a {
					a.Orchestrator().activateSlot(app.slotID())
					app.activateBundleByKey(targetKey)
					_ = t.Close()
					a.remoteState.Set(prevState)
					return
				}
				a.ensureHub().releaseProject(owner, targetKey)
				a.ensureHub().claimProject(a.slotID(), targetKey)
			}
			oldB := a.activeBundle
			var nb *projectBundle
			conn := t
			if existing := a.bundleByKey(targetKey); existing != nil {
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
			a.restoreRemoteDocsFrom(docs, active, fetches)
			if conn != nil {
				a.markRemoteConnected(p, label, conn)
			}
			a.serverText.Set(p.serverPrefix() + a.remoteHost.Peek())
			if successToast != nil {
				a.toastMsg(successToast(a.remoteHost.Peek()))
			}
		}
		if len(docs) > 0 && !isLocalTransport(t) {
			ctx := a.gitCtx()
			dialSeq := a.dialSeq
			bg.Go(func() {
				fetches := prefetchRemoteRestore(ctx, t, docs)
				a.postRun(func() {
					if ctx.Err() != nil || (guard != nil && !guard()) {
						_ = t.Close()
						return
					}
					if preserveTarget != nil {
						if a.activeBundle != preserveTarget || preserveTarget.destroyed {
							_ = t.Close()
							return
						}
					} else if a.dialSeq != dialSeq {
						_ = t.Close()
						return
					}
					apply(fetches)
				})
			})
			return
		}
		apply(nil)
	}, func(err error) {
		if onFailure != nil {
			onFailure(err)
			return
		}
		a.remoteState.Set(remoteStateDisconnected)
		a.prefillRemotePanel(p, label, "")
		a.toastError(errPrefix + err.Error())
	})
}

// remoteFolderTarget resolves a browser selection to the absolute
func (a *App) remoteFolderTarget(selected string) (string, bool) {
	selected = strings.TrimSpace(selected)
	if selected == "" {
		a.toastMsg(locales.ToastOpenRemoteFolderNoFolder())
		return "", false
	}
	if isAbsoluteRemotePath(selected) {
		return path.Clean(filepath.ToSlash(selected)), true
	}
	if a.proj == nil || a.proj.T == nil {
		a.toastMsg(locales.ToastOpenRemoteFolderNoProject())
		return "", false
	}
	rel := cleanRemoteBrowseRel(selected)
	root := filepath.ToSlash(a.proj.T.RootAbs())
	if rel == "." {
		return path.Clean(root), true
	}
	return path.Join(root, rel), true
}

// isAbsoluteRemotePath reports whether p is a POSIX, host-OS, or home-relative absolute path.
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
		a.toastMsg(locales.ToastNoRemoteSessionSwitchFolders())
		return
	}
	p, label := a.remoteCfg, a.remoteLabel
	if !p.hasProfile() {
		a.toastMsg(locales.ToastOpenRemoteFolderNoProfile())
		a.sshOpen.Set(true)
		return
	}
	target, ok := a.remoteFolderTarget(selected)
	if !ok {
		return
	}
	p = p.withRoot(target)
	a.closeRemoteFolderBrowser()
	if a.remoteHadPassword {
		// The password is never persisted, so a password session
		a.notePasswordPromptState()
		a.prefillSSHPanel(p.SSH, label)
		a.sshRoot.Set(target) // prefill already wrote cfg.Root; keep the target explicit
		a.sshOpen.Set(true)
		a.toastMsg(locales.ToastOpenRemoteFolderPasswordNotSaved(target))
		return
	}
	a.cancelAutoReconnect(a.activeBundle, true)
	a.saveSessionSoon() // snapshot the OLD root's session early (also covers a failed dial); the discard confirm runs at landing in redialRemote (settleBeforeProjectSwitch)
	a.redialRemote(p, label, nil, "", false, func(host string) string {
		return locales.ToastRemoteFolderOpened(target, host)
	}, locales.ToastOpenRemoteFolderPrefix())
}

// remoteReconnect redials the saved passwordless profile. A session
func (a *App) remoteReconnect() {
	if a.remoteHost.Peek() == "" {
		a.toastMsg(locales.ToastNoRemoteSessionReconnect())
		return
	}
	p, label := a.remoteCfg, a.remoteLabel
	if !p.hasProfile() {
		a.toastMsg(locales.ToastReconnectNoProfile())
		a.sshOpen.Set(true)
		return
	}
	if a.remoteHadPassword {
		a.notePasswordPromptState()
		a.prefillSSHPanel(p.SSH, label)
		a.sshOpen.Set(true)
		a.toastMsg(locales.ToastReconnectPasswordNotSaved())
		return
	}
	// Manual takeover (generation bump): an automatic chain never
	a.cancelAutoReconnect(a.activeBundle, true)
	a.saveSessionSoon() // snapshot tabs before openProject rebuilds the stack
	a.redialRemote(p, label, nil, "", true, func(host string) string {
		return locales.ToastReconnectedTo(host)
	}, locales.ToastReconnectPrefix())
}
