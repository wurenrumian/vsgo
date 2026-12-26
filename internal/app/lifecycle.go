package app

import (
	"slices"

	"vsgo/internal/buffers"
	"vsgo/internal/locales"
	"vsgo/internal/transport"
)

// recordOpenProjects folds the current bundle list into this
// window's persisted snapshot and saves. Top-level OpenProjects is
// the "main" slot's mirror only; other slots live in Windows[] via
// the orchestrator capture.
func (a *App) recordOpenProjects() {
	if a.slotID() == "main" && !a.isEditorOnly() {
		out := make([]RecentProject, 0, len(a.bundles))
		for _, b := range a.bundles {
			if b == nil || b.destroyed || b.editorRoot {
				continue
			}
			out = append(out, b.desc)
		}
		a.settings.OpenProjects = out
		if a.activeBundle != nil && !a.activeBundle.editorRoot {
			a.settings.ActiveProject = a.activeBundle.key
		} else {
			a.settings.ActiveProject = ""
		}
	}
	a.bumpBundlesVer()
	if a.orchestrator != nil {
		if e := a.orchestrator.entryForApp(a); e != nil {
			a.orchestrator.captureAllWindows()
		}
	}
	a.saveSettings()
}

// stopSearchAndWSTimers stops debounced search/preview/workspace-symbol
// timers and cancels any in-flight ripgrep search.
func (a *App) stopSearchAndWSTimers() {
	if a.search != nil {
		if a.search.timer != nil {
			a.search.timer.Stop()
			a.search.timer = nil
		}
		if a.search.previewTimer != nil {
			a.search.previewTimer.Stop()
			a.search.previewTimer = nil
		}
		if a.search.cancel != nil {
			a.search.cancel()
			a.search.cancel = nil
		}
		a.search.headerClick.cancel()
		a.CancelReplaceAll()
	}
	if a.wsSymTimer != nil {
		a.wsSymTimer.Stop()
		a.wsSymTimer = nil
	}
	a.stopDocHighlights()
}

// parkBundle snapshots the active bundle and runs the active-only
func (a *App) parkBundle(b *projectBundle) {
	if b == nil || a.activeBundle != b {
		return
	}
	a.returnAllEditorWindows()
	a.saveSessionSoon()
	b.snap = a.captureSnapshot()
	a.plainToBundle(b)
	// Parked bundles never dial in the background.
	a.cancelAutoReconnect(b, false)
	if sshT, ok := b.t.(*transport.SSH); ok {
		sshT.PauseKeepAlive()
	}
	if a.gitState.timer != nil {
		a.gitState.timer.Stop()
		a.gitState.timer = nil
	}
	a.stopSearchAndWSTimers()
	a.search.gen++
	a.search.running.Set(false)
	a.gitState.busy.Set("")
	a.pickerOpen.Set(false)
	a.pickerOwner = nil
	a.closeTransientPrompts()
	a.closedStack = nil
	// Picker caches are active-only: never leak the parked
	a.fileCands = nil
	if a.fileCandsVer != nil {
		a.fileCandsVer.Update(func(v int) int { return v + 1 })
	}
	a.locItems = nil
	a.symItems = nil
	if a.gitState != nil {
		a.gitState.stashItems = nil
	}
	a.pickerLoadGen.Bump()
	a.pickerLoading.Set(false)
	a.closeCommitStat()
	if a.showRefs != nil {
		a.showRefs.Set(false)
		a.refsItems.Set(nil)
		a.refsSel.Set("")
	}
	a.closeRemoteFolderBrowser()
	a.closeSSHBrowser()
	a.mermaidCache = nil
}

// coldActivate is the pre-bundle openProject reset half: residual
func (a *App) coldActivate(b *projectBundle) {
	if b.desc.Kind == "local" && !b.editorRoot {
		a.recordRecent(RecentProject{Kind: "local", Path: b.t.RootAbs()})
	}
	a.tabs.Set(nil)
	a.closeCommitStat()
	a.treeSel.Set("")
	a.clearTreeMulti()
	a.previewRel = ""
	a.previewDiffID = ""
	a.setMarkdownPreview(false)
	a.diffState = nil
	a.gitState.commitDiff.Set("")
	a.diagCount.Set(0)
	a.problemSel.Set("")
	a.search.query.Set("")
	a.search.results.Set(nil)
	a.search.sel.Set("")
	a.search.gen++
	a.search.capped.Set(false)
	a.search.ran.Set(false)
	a.search.running.Set(false)
	a.search.collapsed = map[string]bool{}
	a.gitState.status.Set(gitsvcEmpty())
	a.gitState.sel.Set("")
	a.gitState.busy.Set("")
	a.gitState.branches.Set(nil)
	a.gitState.branchPanel.Set(false)
	a.gitState.branchSel.Set("")
	a.gitState.commits.Set(nil)
	a.gitState.commitsLimit = 0
	if a.gitState.commitsHasMore != nil {
		a.gitState.commitsHasMore.Set(false)
	}
	a.resetGitGraphState()
	a.gitState.hunks.Set(nil)
	a.gitState.blameRel.Set("")
	a.gitState.blameLines.Set(nil)
	a.gitState.blameErr.Set("")
	a.gitState.blameDirty.Set(false)
	a.gitState.blameSel.Set("")
	a.gitState.blameOpen.Set(false)
	a.clearBlameInlays()
	a.resetLayout()
	a.gitState.diffRel.Set("")
	a.gitState.commitDiff.Set("")
	a.serverText.Set("")
	a.lspStates.Set(nil)
	a.mru = nil
	a.warnedLarge = nil
	a.treeRowEls = nil
	a.treeOpen.Clear()
	a.mruVer.Update(func(v int) int { return v + 1 })
	a.backStack, a.fwdStack = nil, nil
	if a.showRefs != nil {
		a.showRefs.Set(false)
		a.refsItems.Set(nil)
		a.refsSel.Set("")
	}
	a.wired = map[string]bool{}
	a.pendingGoto = map[string]pendingJumpPos{}
	a.docSyms = nil
	a.docSymsRequested = map[string]bool{}
	a.langOverrides = nil // restoreSession repopulates from the session
	a.dirPrefetching = nil
	a.rootsVersion.Update(func(v int) int { return v + 1 })
	a.restoreSession()
	a.syncWatches()
	a.prefetchTree(b.ctx, b.proj)
	if a.gitState != nil && a.gitState.loading != nil {
		a.gitState.loading.Set(true)
	}
	a.refreshGit()
	if a.activity.Peek() == "git" {
		a.refreshCommits()
	}
	a.resetRemoteSession()
}

// activateBundle makes b the active bundle: stub resolution first
func (a *App) activateBundle(b *projectBundle) bool {
	if b == nil || b.destroyed {
		return false
	}
	// Any activation is the newest user intent: supersede handled
	a.dialSeq++
	a.endRemoteDial(0)
	if a.activeBundle == b {
		a.bundleSeq++
		b.lastUsed = a.bundleSeq
		a.recordOpenProjects()
		return true
	}
	if !b.built {
		if b.desc.Kind == "ssh" {
			a.activateSSHStub(b, nil)
			return false
		}
		lt, err := transport.NewLocal(b.desc.Path)
		if err != nil {
			a.toastError(err.Error())
			return false
		}
		a.materializeBundle(b, lt)
	}
	if a.activeBundle != nil && a.activeBundle != b {
		a.parkBundle(a.activeBundle)
	}
	cold := !b.everActivated
	a.swapInBundle(b)
	if sshT, ok := b.t.(*transport.SSH); ok {
		sshT.ResumeKeepAlive()
	}
	if b.bufs != nil {
		if _, isLocal := b.t.(*transport.Local); !isLocal {
			var rels []string
			for _, d := range b.bufs.Docs() {
				rels = append(rels, d.Rel)
			}
			a.prewarmBundleBase(b, rels)
		}
	}
	if cold {
		a.coldActivate(b)
		a.plainToBundle(b)
	} else {
		a.applySnapshot(b)
		a.plainFromBundle(b)
		a.tabs.Set(b.bufs.Docs())
		a.rootsVersion.Update(func(v int) int { return v + 1 })
		a.mruVer.Update(func(v int) int { return v + 1 })
		a.syncWatches()
		b.attachMissingOnly = true
		a.refreshGitSoon()
		a.applyBlameInlays() // restored panel: re-tail the active doc
	}
	// A bundle parked with a detected loss restarts its reconnect
	a.startAutoReconnect(b)
	a.recountDiagnostics()
	b.everActivated = true
	a.bundleSeq++
	b.lastUsed = a.bundleSeq
	a.bumpBundlesVer()
	a.recordOpenProjects()
	return true
}

// activateBundleByKey activates the bundle with this session key
func (a *App) activateBundleByKey(key string) {
	b := a.bundleByKey(key)
	if b == nil || b == a.activeBundle {
		return
	}
	a.activateBundle(b)
}

// activateByIndex is the Ctrl+Alt+1..4 command body: the i-th
// title-bar shortcut (sharedProjectCapsules order), routed like a
// chip click — activate here, focus its owner window, or open it.
func (a *App) activateByIndex(i int) {
	caps := a.sharedProjectCapsules()
	if i < 0 || i >= len(caps) {
		return
	}
	a.activateShortcut(caps[i])
}

// activateSSHStub dials a stub bundle's saved SSH config and invokes after on success.
func (a *App) activateSSHStub(b *projectBundle, after func(*projectBundle)) {
	cfg := transport.SSHConfig{
		Host: b.desc.Host, User: b.desc.User, Port: b.desc.Port,
		IdentityFile: b.desc.Key, Root: b.desc.Root,
		Logf:           a.sshLogf,
		KnownHostsPath: a.sshKnownHostsPath,
	}
	cfg = a.applySSHConfigAlias(cfg)
	quiet := a.activeBundle != nil && a.activeBundle != b
	dialSeq := a.beginRemoteDial(remoteHostLabel(cfg.User, b.desc.Host))
	if !quiet {
		a.serverText.Set("connecting to " + b.desc.Host + "…")
		a.remoteState.Set(remoteStateConnecting)
	}
	a.dialSSHHandled(cfg, func(t transport.Transport) {
		a.endRemoteDial(dialSeq)
		if b.destroyed {
			// Destroyed/evicted while dialing: never resurrect
			_ = t.Close()
			return
		}
		a.materializeBundle(b, t)
		if !a.activateBundle(b) {
			return
		}
		rec := b.desc
		rec.Root = t.RootAbs()
		a.recordRecent(rec)
		a.markRemoteConnected(cfg, b.desc.Host, t)
		a.serverText.Set("SSH " + a.remoteHost.Peek())
		if after != nil {
			after(b)
		}
	}, func(err error) {
		a.endRemoteDial(dialSeq)
		if b.destroyed {
			return
		}
		if !quiet {
			a.remoteState.Set(remoteStateDisconnected)
			a.serverText.Set("")
		}
		a.toastError(err.Error())
	})
}

// destroyBundle tears down a bundle and releases its resources.
func (a *App) destroyBundle(b *projectBundle) bool {
	return a.destroyBundleMode(b, true)
}

// destroyBundleMode is destroyBundle with the persistence step
func (a *App) destroyBundleMode(b *projectBundle, persist bool) bool {
	if b == nil || b.destroyed {
		return false
	}
	if a.activeBundle == b {
		return false
	}
	a.returnEditorWindowsForBundle(b)
	a.releaseBuffersDocs(b.bufs)
	// Generation bump + timer stop: a destroyed bundle never
	a.cancelAutoReconnect(b, false)
	b.baseGen.Add(1)
	b.resetBaseCache()
	if b.cancel != nil {
		b.cancel()
	}
	if b.watcher != nil {
		closeLocalWatcher(b.watcher)
		b.watcher = nil
	}
	if b.lspm != nil {
		closeLSPDetached(b.lspm)
		b.lspm = nil
	}
	if b.t != nil {
		_ = b.t.Close()
	}
	b.active.Store(false)
	b.destroyed = true
	b.destroyedAtomic.Store(true)
	b.built = false
	for i, x := range a.bundles {
		if x == b {
			a.bundles = slices.Delete(a.bundles, i, i+1)
			break
		}
	}
	a.bumpBundlesVer()
	// Drop per-bundle LSP snapshots: they hold the bundle pointer and
	// would keep every closed project alive for the app's lifetime.
	a.settingsUserRawMu.Lock()
	delete(a.lspBundleSnaps, b)
	a.settingsUserRawMu.Unlock()
	if h := a.ensureHub(); h != nil {
		h.releaseProject(a.slotID(), b.key)
	}
	if persist {
		a.recordOpenProjects()
	}
	return true
}

// destroyAllBundles tears every bundle down without persisting an
// empty OpenProjects: the test-cleanup teardown
func (a *App) destroyAllBundles() {
	a.cancelAutoSaveTimer()
	a.resetLSPRequests()
	if a.uiPost() == nil {
		a.headlessMu.Lock()
		a.headlessClosed = true
		a.headlessMu.Unlock()
		a.headlessWG.Wait()
	}
	if a.activeBundle != nil {
		a.activeBundle.active.Store(false)
	}
	a.activeBundle = nil
	for _, b := range append([]*projectBundle(nil), a.bundles...) {
		a.destroyBundleMode(b, false)
	}
	a.proj, a.bufs, a.git, a.lspm, a.watcher = nil, nil, nil, nil, nil
	a.cancelRoot()
	a.teardownUpdater()
}

// disposeForClose is the window-close teardown for this App
func (a *App) disposeForClose() {
	a.returnAllEditorWindows()
	a.flushSessionAndSettings()
	a.stopBackgroundTimersAndDialogs()
	a.destroyAllBundles()
	a.stopSettingsWatch()
	a.teardownUpdater()
}

// stopBackgroundTimersAndDialogs cancels pending timers and dialogs so
// no work fires after teardown (shared by window close and test cleanup).
func (a *App) stopBackgroundTimersAndDialogs() {
	a.cancelAutoSaveTimer()
	if a.gitState != nil && a.gitState.timer != nil {
		a.gitState.timer.Stop()
		a.gitState.timer = nil
	}
	if a.gitState != nil && a.gitState.refreshCancel != nil {
		a.gitState.refreshCancel()
		a.gitState.refreshCancel = nil
	}
	if a.treeCollapseLoop != nil {
		a.treeCollapseLoop.Stop()
		a.treeCollapseLoop = nil
	}
	a.stopSearchAndWSTimers()
	if a.sshDialCancel != nil {
		a.sshDialCancel()
		a.sshDialCancel = nil
	}
	a.cancelPickerFilesLoad()
	if a.sshBrowse != nil && a.sshBrowse.dialCancel != nil {
		a.sshBrowse.dialCancel()
		a.sshBrowse.dialCancel = nil
	}
	if a.sshBrowseTransport != nil {
		_ = a.sshBrowseTransport.Close()
		a.sshBrowseTransport = nil
	}
	walkGroups(a.layout, func(g *editorGroup) {
		if g != nil && g.minimap != nil {
			g.minimap.stopThumbMotion()
		}
	})
	for st := range a.searchJumps {
		a.cancelSearchJump(st)
	}
	for st := range a.jumpScrolls {
		a.cancelEditorJumpScroll(st)
	}
}

// settleDocs asks the per-document discard confirm for every
func (a *App) settleDocs(bufs *buffers.Manager) bool {
	if bufs == nil {
		return true
	}
	for _, d := range bufs.Docs() {
		if d.Buffer.Modified() && !a.confirmDiscardDoc(d) {
			return false
		}
	}
	return true
}

// settleBundle settles one bundle's dirty docs (inactive-bundle
// close/eviction confirms ride the same per-document flow).
func (a *App) settleBundle(b *projectBundle) bool {
	if b == nil {
		return true
	}
	return a.settleDocs(b.bufs)
}

func (a *App) mruBundleExcluding(ex *projectBundle) *projectBundle {
	var best *projectBundle
	for _, b := range a.bundles {
		if b == ex {
			continue
		}
		if best == nil || b.lastUsed > best.lastUsed {
			best = b
		}
	}
	return best
}

// closeBundle settles b and destroys it. Closing the active bundle
func (a *App) closeBundle(b *projectBundle) {
	if b == nil || b.destroyed {
		return
	}
	if !a.settleBundle(b) {
		return
	}
	if a.activeBundle != b {
		a.destroyBundle(b)
		return
	}
	a.closeActiveBundle(b, nil)
}

// closeActiveBundle performs the active close handoff. The caller
func (a *App) closeActiveBundle(b *projectBundle, after func()) {
	next := a.mruBundleExcluding(b)
	if next == nil {
		a.resetToWelcome()
		a.destroyBundle(b)
		if after != nil {
			after()
		}
		return
	}
	if !next.built && next.desc.Kind != "ssh" {
		lt, err := transport.NewLocal(next.desc.Path)
		if err != nil {
			a.toastError(err.Error())
			return
		}
		a.materializeBundle(next, lt)
	}
	if !next.built {
		a.activateSSHStub(next, func(*projectBundle) {
			a.destroyBundle(b)
			if after != nil {
				after()
			}
		})
		return
	}
	a.activateBundle(next)
	a.destroyBundle(b)
	if after != nil {
		after()
	}
}

// enforceBundleLimit is the LRU checkpoint after a NEW bundle's
func (a *App) enforceBundleLimit() {
	for len(a.bundles) > maxBundles {
		var inactive []*projectBundle
		for _, b := range a.bundles {
			if b != a.activeBundle {
				inactive = append(inactive, b)
			}
		}
		if len(inactive) == 0 {
			return
		}
		slices.SortFunc(inactive, func(x, y *projectBundle) int {
			return x.lastUsed - y.lastUsed
		})
		victim := (*projectBundle)(nil)
		for _, b := range inactive {
			if bundleDirtyCount(b) == 0 {
				victim = b
				break
			}
		}
		if victim != nil {
			a.destroyBundle(victim)
			continue
		}
		victim = inactive[0]
		if a.settleBundle(victim) {
			a.destroyBundle(victim)
			continue
		}
		a.toastMsg(locales.ToastKeptLruProject())
		return
	}
}

// resetToWelcome resets the App signals to the no-project welcome
func (a *App) resetToWelcome() {
	if a.gitState.timer != nil {
		a.gitState.timer.Stop()
		a.gitState.timer = nil
	}
	a.stopSearchAndWSTimers()
	a.search.gen++
	if a.lspCancel != nil {
		a.lspCancel()
		a.lspCancel = nil
	}
	if a.activeBundle == nil && a.bufs != nil {
		a.releaseBuffersDocs(a.bufs)
	}
	a.lspCtx = nil
	a.proj = nil
	a.bufs = nil
	a.git = nil
	a.lspm = nil
	a.watcher = nil
	a.folder = folderPrefs{}
	a.applyThemeNow()
	a.hasProject.Set(false)
	a.projectName.Set("")
	a.projectKey = ""
	a.sessionKey = ""
	a.treeSel.Set("")
	a.clearTreeMulti()
	a.treeRowEls = nil
	a.treeOpen.Clear()
	a.rootsVersion.Update(func(v int) int { return v + 1 })
	a.tabs.Set(nil)
	a.resetLayout()
	a.setMarkdownPreview(false)
	a.closeTransientPrompts()
	a.gitState.diffRel.Set("")
	a.gitState.commitDiff.Set("")
	a.diffState = nil
	a.serverText.Set("")
	a.lspStates.Set(nil)
	a.mru = nil
	a.mruVer.Update(func(v int) int { return v + 1 })
	a.backStack, a.fwdStack = nil, nil
	if a.showRefs != nil {
		a.showRefs.Set(false)
		a.refsItems.Set(nil)
		a.refsSel.Set("")
	}
	a.wired = map[string]bool{}
	a.pendingGoto = map[string]pendingJumpPos{}
	a.previewRel = ""
	a.previewDiffID = ""
	// No stale Project A residual may leak into the welcome
	a.docSyms = nil
	a.docSymsRequested = map[string]bool{}
	a.langOverrides = nil
	a.warnedLarge = nil
	a.closedStack = nil
	a.fileCands = nil
	if a.fileCandsVer != nil {
		a.fileCandsVer.Update(func(v int) int { return v + 1 })
	}
	a.locItems = nil
	a.symItems = nil
	if a.gitState != nil {
		a.gitState.stashItems = nil
	}
	a.diagCount.Set(0)
	a.problemsVer.Update(func(v int) int { return v + 1 })
	a.problemSel.Set("")
	a.gitState.status.Set(gitsvcEmpty())
	if a.gitState.loading != nil {
		a.gitState.loading.Set(false)
	}
	a.gitState.sel.Set("")
	a.gitState.busy.Set("")
	a.gitState.branches.Set(nil)
	a.gitState.branchPanel.Set(false)
	a.gitState.branchSel.Set("")
	a.gitState.commits.Set(nil)
	a.gitState.commitsLimit = 0
	if a.gitState.commitsHasMore != nil {
		a.gitState.commitsHasMore.Set(false)
	}
	a.resetGitGraphState()
	a.cancelFileHunks()
	a.gitState.hunksGen.Bump()
	a.gitState.hunksRel = ""
	a.gitState.hunks.Set(nil)
	a.closeCommitStat()
	if a.activeBundle != nil {
		a.activeBundle.active.Store(false)
	}
	a.activeBundle = nil
	a.dirPrefetching = nil
	if a.treeLoading != nil {
		a.treeLoading.Set(false)
	}
	a.endRemoteDial(0)
	a.resetRemoteSession()
	a.bumpBundlesVer()
}

// promoteEditorRoot turns a window's synthetic file-parent root into a
// real project: it stops being editor-only and joins the shortcut row,
// which a file-only launch deliberately skipped.
func (a *App) promoteEditorRoot() {
	b := a.activeBundle
	if b == nil || !b.editorRoot {
		return
	}
	b.editorRoot = false
	a.pinProjectShortcut(b.desc)
}

// openProjectLocal opens a local project directory, parking the previous bundle.
func (a *App) openProjectLocal(dir string) {
	if a.isEditorOnly() {
		rootAbs := ""
		if a.activeBundle != nil && a.activeBundle.editorRoot && a.activeBundle.t != nil {
			rootAbs = a.activeBundle.t.RootAbs()
		}
		if rootAbs == "" && a.pendingEditorRoot && a.pendingRoot != nil {
			rootAbs = a.pendingRoot.RootAbs()
		}
		if rootAbs != "" && sameLocalRootPath(rootAbs, dir) {
			// The synthetic root itself is chosen as the project:
			// promote it in place instead of building a second bundle.
			a.promoteEditorRoot()
			a.pendingEditorRoot = false
			if a.atLocalRoot(dir) && a.activeBundle != nil && !a.activeBundle.trusted {
				a.trustBundle(a.activeBundle)
			}
			a.setEditorOnly(false)
			if a.activeBundle != nil {
				a.recordOpenProjects()
			}
			return
		}
	}
	if a.atLocalRoot(dir) {
		if a.activeBundle != nil && !a.activeBundle.trusted {
			a.trustBundle(a.activeBundle)
		}
		if a.isEditorOnly() {
			a.promoteEditorRoot()
			a.setEditorOnly(false)
			a.recordOpenProjects()
		}
		return
	}
	editorBundle := a.activeBundle
	wasEO := a.isEditorOnly() && editorBundle != nil && editorBundle.editorRoot
	if wasEO && !a.settleBundle(editorBundle) {
		return // upgrade canceled: stay editor-only
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		a.toastError(err.Error())
		return
	}
	a.openProjectIntent(lt, trustIntentExplicitLocal)
	if a.isEditorOnly() && !a.atLocalRoot(dir) {
		return // focused another window or failed: stay editor-only
	}
	if wasEO && editorBundle != a.activeBundle {
		a.destroyBundle(editorBundle)
	}
	if a.isEditorOnly() {
		if a.pendingRoot != nil {
			_ = a.pendingRoot.Close()
			a.pendingRoot = nil
			a.pendingRootIntent = trustIntentRestore
		}
		a.pendingEditorRoot = false
		a.promoteEditorRoot()
		a.setEditorOnly(false)
		a.recordOpenProjects()
	}
}
