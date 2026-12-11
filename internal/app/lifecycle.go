package app

import (
	"fmt"
	"slices"
	"vsgo/internal/buffers"
	"vsgo/internal/transport"

	"github.com/egoist/mygo/ui/editor"
)

// recordOpenProjects folds the current bundle list into the
// persisted OpenProjects/ActiveProject pair and saves. Order is
// first-open order; activation never reorders.
func (a *App) recordOpenProjects() {
	if a.skeletonWindow {
		// Skeleton windows never persist OpenProjects/ActiveProject:
		// the main window owns that pair (see session.go
		// recordRecent / saveSessionSoon guards).
		return
	}
	out := make([]RecentProject, 0, len(a.bundles))
	for _, b := range a.bundles {
		out = append(out, b.desc)
	}
	a.settings.OpenProjects = out
	if a.activeBundle != nil {
		a.settings.ActiveProject = a.activeBundle.key
	} else {
		a.settings.ActiveProject = ""
	}
	a.bumpBundlesVer()
	a.saveSettings()
}

// parkBundle snapshots the active bundle and runs the active-only
// cleanup: session snapshot first (projectKey still outgoing),
// then timer/search/picker/commit-card/browser teardown. The
// bundle's services, watcher and poller keep running; their
// completions are bundle-guarded from here on.
func (a *App) parkBundle(b *projectBundle) {
	if b == nil || a.activeBundle != b {
		return
	}
	a.saveSessionSoon()
	b.snap = a.captureSnapshot()
	a.plainToBundle(b)
	// Parked bundles never dial in the background: cancel the
	// chain (generation bump), keep autoLost so activate restarts
	// a fresh chain with a reset budget.
	a.cancelAutoReconnect(b, false)
	// Parked bundles stop keepalive probing: the connection is
	// not touched while parked, and a death during park is
	// detected on activate by the git probe (the single
	// detection path that feeds the reconnect chain).
	if sshT, ok := b.t.(*transport.SSH); ok {
		sshT.PauseKeepAlive()
	}
	if a.gitState.timer != nil {
		a.gitState.timer.Stop()
		a.gitState.timer = nil
	}
	if a.search.timer != nil {
		a.search.timer.Stop()
		a.search.timer = nil
	}
	a.search.gen++
	a.search.running.Set(false)
	a.gitState.busy.Set("")
	a.pickerOpen.Set(false)
	// Transient input panels belong to the outgoing project: a
	// prompt/rename left open across a switch would execute
	// against the incoming bundle's transport/LSP on Enter.
	a.closeTransientPrompts()
	// Switching bundles clears the reopen stack with the picker
	// teardown (T-0040: the stack follows the App, not a bundle).
	a.closedStack = nil
	// Picker caches are active-only: never leak the parked
	// project's candidates/symbols/stash rows into the incoming
	// project (hot activation repopulates on demand).
	a.fileCands = nil
	if a.fileCandsVer != nil {
		a.fileCandsVer.Update(func(v int) int { return v + 1 })
	}
	a.locItems = nil
	a.symItems = nil
	if a.gitState != nil {
		a.gitState.stashItems = nil
	}
	a.pickerLoadGen++
	a.pickerLoading.Set(false)
	a.closeCommitStat()
	a.closeRemoteFolderBrowser()
	a.closeSSHBrowser()
}

// coldActivate is the pre-bundle openProject reset half: residual
// per-project signals cleared BEFORE restoreSession repopulates
// (previewRel exception rides restoreSession), then watches
// synced, tree prefetched, git kicked. The caller has already
// swapped pointers, set projectKey/Name, folder + theme.
func (a *App) coldActivate(b *projectBundle) {
	if b.desc.Kind == "local" {
		a.recordRecent(RecentProject{Kind: "local", Path: b.t.RootAbs()})
	}
	a.tabs.Set(nil)
	a.closeCommitStat()
	a.treeSel.Set("")
	a.previewRel = ""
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
	a.gitState.hunks.Set(nil)
	a.gitState.blameRel.Set("")
	a.gitState.blameLines.Set(nil)
	a.gitState.blameErr.Set("")
	a.gitState.blameDirty.Set(false)
	a.gitState.blameSel.Set("")
	a.gitState.blameOpen.Set(false)
	a.clearBlameInlays()
	a.activeRel.Set("")
	a.pane2Rel.Set("")
	a.paneFocus.Set(0)
	a.splitOpen.Set(false)
	a.splitPct.Set(50)
	a.leftPreviewRel.Set("")
	a.rightPreviewRel.Set("")
	a.mdPreviewTabs.Set(nil)
	a.gitState.diffRel.Set("")
	a.serverText.Set("")
	a.lspStates.Set(nil)
	a.mru = nil
	a.warnedLarge = nil
	a.treeOpen.Clear()
	a.mruVer.Update(func(v int) int { return v + 1 })
	a.backStack, a.fwdStack = nil, nil
	a.wired = map[string]bool{}
	a.pendingGoto = map[string]editor.Pos{}
	a.pendingScroll = map[string]int{}
	a.docSyms = nil
	a.docSymsRequested = map[string]bool{}
	a.langOverrides = nil // restoreSession repopulates from the session
	a.rootsVersion.Update(func(v int) int { return v + 1 })
	a.restoreSession()
	a.syncWatches()
	a.prefetchTree(b.ctx, b.proj)
	a.refreshGit()
	if a.activity.Peek() == "git" {
		a.refreshCommits()
	}
	a.resetRemoteSession()
}

// activateBundle makes b the active bundle: stub resolution first
// (local stubs materialize synchronously; SSH stubs dial in the
// background and activate on landing), park of the outgoing
// bundle, pointer swap, then cold reset (first activation) or
// snapshot pour + recount + git refresh (hot). It returns false
// when resolution failed or is in flight (SSH), leaving the
// current active bundle untouched.
func (a *App) activateBundle(b *projectBundle) bool {
	if b == nil || b.destroyed {
		return false
	}
	// Any activation is the newest user intent: supersede handled
	// dials still in flight (their landings close the transport
	// and drop the callback instead of hijacking the switch).
	// The stub-activation landing called us after its own seq
	// check, so this bump lands harmlessly there.
	a.dialSeq++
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
	// Warm the DiffBase cache for the docs this bundle already
	// has open (hot reactivation); cold bundles were prewarmed
	// at materialize time for their session files.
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
	// chain fresh (budget reset); hot activation above has no
	// competing auto-reconnect, and cold bundles never carry
	// autoLost. startAutoReconnect re-validates everything.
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
// (capsule click). Active-or-missing keys are no-ops.
func (a *App) activateBundleByKey(key string) {
	b := a.bundleByKey(key)
	if b == nil || b == a.activeBundle {
		return
	}
	a.activateBundle(b)
}

// activateByIndex is the Ctrl+Alt+1..4 command body: bundles in
// first-open order.
func (a *App) activateByIndex(i int) {
	if i < 0 || i >= len(a.bundles) {
		return
	}
	b := a.bundles[i]
	if b == a.activeBundle {
		return
	}
	a.activateBundle(b)
}

// activateSSHStub dials a stub's saved SSH descriptor and, on
// success, materializes and activates it (reconnect-profile tail
// included), then runs after. Failure toasts and leaves the
// current active bundle untouched; when another project is active
// the dial stays quiet (no connecting text in its signals).
func (a *App) activateSSHStub(b *projectBundle, after func(*projectBundle)) {
	cfg := transport.SSHConfig{
		Host: b.desc.Host, User: b.desc.User, Port: b.desc.Port,
		IdentityFile: b.desc.Key, Root: b.desc.Root,
		Logf:           a.sshLogf,
		KnownHostsPath: a.sshKnownHostsPath,
	}
	cfg = a.applySSHConfigAlias(cfg)
	quiet := a.activeBundle != nil && a.activeBundle != b
	if !quiet {
		a.serverText.Set("connecting to " + b.desc.Host + "…")
		a.remoteState.Set(remoteStateConnecting)
	}
	a.dialSSHHandled(cfg, func(t transport.Transport) {
		if b.destroyed {
			// Destroyed/evicted while dialing: never resurrect
			// services for a dead bundle; close the late transport.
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

// destroyBundle tears a bundle down completely: ctx cancel,
// watcher close, LSP close, transport close, list removal and
// persistence. The active bundle refuses: callers must complete
// the activation handoff (or resetToWelcome) first. Explicit user
// closes (closeBundle) persist OpenProjects via recordOpenProjects.
func (a *App) destroyBundle(b *projectBundle) bool {
	return a.destroyBundleMode(b, true)
}

// destroyBundleMode is destroyBundle with the persistence step
// switchable: window-close / whole-App teardown passes
// persist=false so tearing every bundle down does not rewrite
// OpenProjects/ActiveProject to empty on an ordinary window close
// (the next launch must restore the projects that were open).
func (a *App) destroyBundleMode(b *projectBundle, persist bool) bool {
	if b == nil || b.destroyed {
		return false
	}
	if a.activeBundle == b {
		return false
	}
	// Generation bump + timer stop: a destroyed bundle never
	// dials back (callbacks also re-check destroyed).
	a.cancelAutoReconnect(b, false)
	b.baseGen.Add(1)
	b.resetBaseCache()
	if b.cancel != nil {
		b.cancel()
	}
	if b.watcher != nil {
		_ = b.watcher.w.Close()
		b.watcher = nil
	}
	if b.lspm != nil {
		b.lspm.Close()
	}
	if b.t != nil {
		_ = b.t.Close()
	}
	b.destroyed = true
	b.built = false
	for i, x := range a.bundles {
		if x == b {
			a.bundles = slices.Delete(a.bundles, i, i+1)
			break
		}
	}
	a.bumpBundlesVer()
	if persist {
		a.recordOpenProjects()
	}
	return true
}

// destroyAllBundles tears every bundle down without persisting an
// empty OpenProjects: the test-cleanup teardown
// (closeAppOnCleanup), active first by clearing the pointer. App
// service pointers mirror nothing afterwards.
func (a *App) destroyAllBundles() {
	if a.post == nil {
		a.headlessMu.Lock()
		a.headlessClosed = true
		a.headlessMu.Unlock()
		a.headlessWG.Wait()
	}
	a.activeBundle = nil
	for _, b := range append([]*projectBundle(nil), a.bundles...) {
		a.destroyBundleMode(b, false)
	}
	a.proj, a.bufs, a.git, a.lspm, a.watcher = nil, nil, nil, nil, nil
}

// disposeForClose is the window-close teardown for this App
// (windowOrchestrator.removeEntry): snapshot+flush session/settings
// synchronously BEFORE any bundle dies, stop the debounce timers,
// cancel an in-flight SSH dial, close the SSH browser transport,
// destroy every bundle WITHOUT rewriting OpenProjects/ActiveProject
// to empty, and stop the settings watch last (its stop drops the
// save timer, which flushSessionAndSettings has already drained).
// Explicit project closes still persist via closeBundle ->
// destroyBundle.
func (a *App) disposeForClose() {
	// flushSessionAndSettings skips the session snapshot for
	// skeleton windows internally, but still drains a pending
	// debounced pref save before stopSettingsWatch drops the timer.
	a.flushSessionAndSettings()
	if a.gitState != nil && a.gitState.timer != nil {
		a.gitState.timer.Stop()
		a.gitState.timer = nil
	}
	if a.search != nil && a.search.timer != nil {
		a.search.timer.Stop()
		a.search.timer = nil
	}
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
	a.destroyAllBundles()
	a.stopSettingsWatch()
}

// settleDocs asks the per-document discard confirm for every
// modified doc in bufs (the T-0059 flow, parameterized).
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
// hands over to the most-recently-used remaining bundle first
// (cold-building a stub; build failure aborts with the active
// bundle untouched), or resets to the welcome page when none
// remains.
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
// has already settled b's dirty docs (settleBundle, or
// clearRemoteProject's single confirm).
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
		// SSH stub: dial first; destroy only lands after the
		// handoff succeeds, so a dial failure keeps b active.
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

// closeOtherBundles closes every bundle except keep, settling each;
// a refusal keeps that bundle (earlier closes stand) and toasts.
func (a *App) closeOtherBundles(keep *projectBundle) {
	kept := 0
	for _, o := range append([]*projectBundle(nil), a.bundles...) {
		if o == keep {
			continue
		}
		if a.settleBundle(o) {
			if a.activeBundle == o {
				a.closeActiveBundle(o, nil)
			} else {
				a.destroyBundle(o)
			}
		} else {
			kept++
		}
	}
	if kept > 0 {
		a.toastMsg(fmt.Sprintf("Kept %d project(s) with unsaved changes.", kept))
	}
}

// enforceBundleLimit is the LRU checkpoint after a NEW bundle's
// activation: while over maxBundles, destroy the least-recently
// used clean inactive bundle (stubs first-class: no session to
// lose). Only when every candidate is dirty does it settle-confirm
// the LRU one; a refusal keeps it and allows temporarily exceeding
// the cap.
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
		a.toastMsg("Kept the least recently used project with unsaved changes; too many projects are open.")
		return
	}
}

// resetToWelcome resets the App signals to the no-project welcome
// state — the clearRemoteProject teardown list (T-0059 mirror),
// shared by Close Remote (single-bundle case) and closing the last
// bundle. It does not destroy any bundle; the caller destroys the
// (now inactive) outgoing bundle right after.
func (a *App) resetToWelcome() {
	if a.gitState.timer != nil {
		a.gitState.timer.Stop()
		a.gitState.timer = nil
	}
	a.search.gen++
	if a.lspCancel != nil {
		a.lspCancel()
		a.lspCancel = nil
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
	a.treeSel.Set("")
	a.treeOpen.Clear()
	a.rootsVersion.Update(func(v int) int { return v + 1 })
	a.tabs.Set(nil)
	a.activeRel.Set("")
	a.pane2Rel.Set("")
	a.paneFocus.Set(0)
	a.splitOpen.Set(false)
	a.splitPct.Set(50)
	a.leftPreviewRel.Set("")
	a.rightPreviewRel.Set("")
	a.mdPreviewTabs.Set(nil)
	if a.mdPreview != nil {
		a.mdPreview.Set(false)
	}
	a.closeTransientPrompts()
	a.gitState.diffRel.Set("")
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
	// No stale Project A residual may leak into the welcome
	// state (mirrors coldActivate's per-project clears).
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
	a.gitState.sel.Set("")
	a.gitState.busy.Set("")
	a.gitState.branches.Set(nil)
	a.gitState.branchPanel.Set(false)
	a.gitState.branchSel.Set("")
	a.gitState.commits.Set(nil)
	a.gitState.hunks.Set(nil)
	a.closeCommitStat()
	a.activeBundle = nil
	a.resetRemoteSession()
	a.bumpBundlesVer()
}

// openProjectLocal opens a local directory (used by the folder dialog and
// the VSGO_PROJECT env var for smoke runs). Switching only parks the
// outgoing bundle (T-0061): no discard confirm — the outgoing
// session snapshot is park's (and openProject's forced snapshot's)
// job. Confirmations live only on the paths that destroy documents
// (closeBundle, LRU eviction, Close Remote, remote root switch).
func (a *App) openProjectLocal(dir string) {
	// Re-selecting the current folder is a no-op (T-0060): do not
	// destroy the project or ask the dirty-discard confirm. In a
	// remote session proj.T is not Local, so atLocalRoot is false
	// and the return-to-local path below is unchanged.
	if a.atLocalRoot(dir) {
		// An explicit re-select of the current local folder is a
		// policy-A trusted open (T-0065): trust a restricted active
		// project in place, tabs/dirty buffers untouched.
		if a.activeBundle != nil && !a.activeBundle.trusted {
			a.trustBundle(a.activeBundle)
		}
		return
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		a.toastError(err.Error())
		return
	}
	a.openProjectIntent(lt, trustIntentExplicitLocal)
}
