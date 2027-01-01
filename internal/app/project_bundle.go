package app

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/gitsvc"
	"vsgo/internal/locales"
	"vsgo/internal/lsp"
	"vsgo/internal/settings"
	"vsgo/internal/transport"
	"vsgo/internal/workspace"

	"github.com/egoist/mygo/ui/editor"
)

// maxBundles caps how many projects one window holds: the window is
// the project's home, so opening another project retires this one.
const maxBundles = 1

// projectBundle is one project's resident state. The service
type projectBundle struct {
	key  string // session key (projectKeyFor result; stubs: desc-derived)
	desc RecentProject
	name string // RootAbs of the (last) transport; "" while stub

	t              transport.Transport
	proj           *workspace.Project
	bufs           *buffers.Manager
	git            *gitsvc.Service
	lspm           *lsp.Manager
	ctx            context.Context
	cancel         context.CancelFunc
	watcher        *localWatcher
	folder         folderPrefs
	folderPrefTail chan struct{}

	remote            remoteProfile
	remoteLabel       string
	remoteHadPassword bool
	disconnected      bool
	// Automatic reconnect chain (remote_reconnect.go): gen bumps
	reconnectGen     int
	reconnectTimer   *bg.Timer
	reconnectRunning bool
	autoLost         bool
	intent           trustIntent
	trusted          bool
	trustDecided     bool

	built             bool        // services exist (false for stubs)
	everActivated     bool        // cold activation already ran once
	active            atomic.Bool // watcher reads this instead of a.activeBundle
	destroyed         bool
	destroyedAtomic   atomic.Bool // off-UI workers read this without racing destroyed
	lastUsed          int
	attachMissingOnly bool
	editorRoot        bool // synthetic file-parent root of an editor-only window; never persisted as a project

	// baseCache is invalidated by baseHeadRev; park leaves it intact.
	baseMu       sync.Mutex
	baseCache    map[string]remoteBaseEntry
	baseHeadRev  string
	baseRevKnown bool
	baseSyncSlow atomic.Bool
	baseGen      atomic.Int32

	fileListMu    sync.Mutex
	fileList      []string
	fileListValid bool

	snap *bundleSnapshot

	wired            map[string]bool
	pendingGoto      map[string]pendingJumpPos
	backStack        []jumpEntry
	fwdStack         []jumpEntry
	previewRel       string
	previewDiffID    string
	mru              []string
	warnedLarge      map[string]bool
	searchCollapsed  map[string]bool
	docSyms          map[string][]lsp.Symbol
	docSymsRequested map[string]bool
	langOverrides    map[string]string
}

// bundleSnapshot is the signal-value copy taken at park time and
// poured back into the same signal objects at hot activation.
type bundleSnapshot struct {
	status      *gitsvc.Status
	branches    []gitsvc.Branch
	branchPanel bool
	branchSel   string
	commits     []gitsvc.LogCommit
	sel         string
	hunks       []gitsvc.Hunk

	query     string
	results   []searchHit
	searchSel string
	capped    bool
	ran       bool
	matchCase bool
	word      bool
	regex     bool
	include   string
	exclude   string
	replace   string

	blameRel   string
	blameLines []gitsvc.BlameLine
	blameErr   string
	blameDirty bool
	blameSel   string
	blameOpen  bool

	showProblems bool
	showErrors   bool
	problemSel   string

	msg          string
	treeSel      string
	treeMulti    []string
	treeAnchor   string
	treeOpenList []string
	treeRootOpen bool
	layout       *settings.LayoutSnapshot
	diffStates   []groupDiffState
	mdPreview    bool

	remoteHost  string
	remoteState string
	treeLoading bool
	gitLoading  bool
	serverText  string
	lspStates   map[string]string
}

// effectiveServerOverrides merges global user serverOverrides with a
// trusted project folder's .vsgo/settings.json serverOverrides.
func (a *App) effectiveServerOverrides(b *projectBundle) map[string]string {
	var out map[string]string
	if len(a.settings.ServerOverrides) > 0 {
		out = maps.Clone(a.settings.ServerOverrides)
	}
	if b != nil && bundleTrustedOf(b) && b.folder.HasServerOverrides && len(b.folder.ServerOverrides) > 0 {
		if out == nil {
			out = make(map[string]string, len(b.folder.ServerOverrides))
		}
		maps.Copy(out, b.folder.ServerOverrides)
	}
	return out
}

func (a *App) syncBundleLSPCommandOverride(b *projectBundle) {
	if b == nil || b.lspm == nil {
		return
	}
	b.lspm.SetCommandOverride(a.effectiveServerOverrides(b))
}

// bundleIsActive reports whether b is the bundle whose state the App
func (a *App) bundleIsActive(b *projectBundle) bool {
	return b == nil || a.activeBundle == b
}

// bundleTransportActive reports whether b is still active and its live
// project still uses transport t (guards async file ops against switches).
func (a *App) bundleTransportActive(b *projectBundle, t transport.Transport) bool {
	return a.bundleIsActive(b) && a.proj != nil && a.proj.T == t
}

// sessionKeyForDesc derives a bundle key from a persisted
func sessionKeyForDesc(r RecentProject) string {
	switch r.Kind {
	case "ssh":
		return sshSessionKey(r.Host, r.Port, r.User, r.Root)
	case "wsl":
		return wslSessionKey(r.Distro, r.User, r.Root)
	}
	return localSessionKey(r.Path)
}

func descRoot(r RecentProject) string {
	if isRemoteKind(r.Kind) {
		return r.Root
	}
	return r.Path
}

// descForTransport builds the bundle descriptor of a live
func descForTransport(t transport.Transport) RecentProject {
	switch tt := t.(type) {
	case *transport.SSH:
		return RecentProject{
			Kind: "ssh", Host: tt.Host(), User: tt.User(), Port: tt.Port(),
			Key: tt.IdentityFile(), Root: t.RootAbs(),
		}
	case *transport.WSL:
		return RecentProject{
			Kind: "wsl", Distro: tt.Distro(), User: tt.User(), Root: t.RootAbs(),
		}
	}
	return RecentProject{Kind: "local", Path: t.RootAbs()}
}

func bundleDisplayName(b *projectBundle) string {
	root := b.name
	if root == "" {
		root = descRoot(b.desc)
	}
	root = strings.TrimRight(root, "/\\")
	if i := strings.LastIndexAny(root, "/\\"); i >= 0 {
		base := root[i+1:]
		if base != "" {
			return base
		}
	}
	if root != "" {
		return root
	}
	return b.desc.Label()
}

// bundleIsRemote reports whether b represents an SSH or WSL session.
func (a *App) bundleIsRemote(b *projectBundle) bool {
	if isRemoteKind(b.desc.Kind) || b.remote.hasProfile() {
		return true
	}
	if a.activeBundle == b {
		return a.remoteHost.Peek() != "" || a.remoteCfg.hasProfile()
	}
	return b.snap != nil && b.snap.remoteHost != ""
}

func (a *App) bundleDisconnected(b *projectBundle) bool {
	if b.disconnected {
		return true
	}
	if a.activeBundle == b {
		return a.remoteState.Peek() == remoteStateDisconnected
	}
	return b.snap != nil && b.snap.remoteState == remoteStateDisconnected
}

func bundleDirtyCount(b *projectBundle) int {
	if b.bufs == nil {
		return 0
	}
	n := 0
	for _, d := range b.bufs.Docs() {
		if d.Buffer.Modified() {
			n++
		}
	}
	return n
}

func (a *App) bundleStatusText(b *projectBundle) string {
	switch {
	case !b.built:
		return locales.ProjectStatusNotConnected()
	case a.bundleDisconnected(b):
		return locales.ProjectStatusDisconnected()
	default:
		return locales.ProjectStatusConnected()
	}
}

func (a *App) bundlePathLabel(b *projectBundle) string {
	if b.desc.Kind == "ssh" {
		port := b.desc.Port
		if port == 0 {
			port = 22
		}
		root := b.desc.Root
		if b.name != "" {
			root = b.name
		}
		if b.desc.User != "" {
			return fmt.Sprintf("%s@%s:%d:%s", b.desc.User, b.desc.Host, port, root)
		}
		return fmt.Sprintf("%s:%d:%s", b.desc.Host, port, root)
	}
	if b.name != "" {
		return b.name
	}
	return b.desc.Path
}

// bundleTooltip is the capsule's three-line tooltip: name / full
func (a *App) bundleTooltip(b *projectBundle) string {
	status := a.bundleStatusText(b)
	if n := bundleDirtyCount(b); n > 0 {
		status += fmt.Sprintf(" (+%d unsaved)", n)
	}
	if !bundleTrustedOf(b) {
		status += " (not trusted)"
	}
	return bundleDisplayName(b) + "\n" + a.bundlePathLabel(b) + "\n" + status
}

// bundleByKey returns the live or stub bundle with the given session key.
func (a *App) bundleByKey(key string) *projectBundle {
	for _, b := range a.bundles {
		if b.key == key || sessionKeyForDesc(b.desc) == key {
			return b
		}
	}
	return nil
}

func (a *App) bumpBundlesVer() {
	if a.bundlesVer != nil {
		a.bundlesVer.Update(func(v int) int { return v + 1 })
	}
	a.syncProjectRegistry()
}

// buildBundle cold-creates a bundle's services around transport t
func (a *App) buildBundle(t transport.Transport, desc RecentProject) *projectBundle {
	return a.buildBundleIntent(t, desc, trustIntentRestore)
}

// buildBundleIntent is buildBundle with the open classification
func (a *App) buildBundleIntent(t transport.Transport, desc RecentProject, intent trustIntent) *projectBundle {
	b := &projectBundle{desc: desc, intent: intent, editorRoot: a.pendingEditorRoot}
	a.pendingEditorRoot = false
	a.materializeBundle(b, t)
	if a.seedStubsDone && a.activeBundle == nil && !a.startupFrontDone && len(a.bundles) > 0 {
		a.startupFrontDone = true
		a.bundles = append([]*projectBundle{b}, a.bundles...)
	} else {
		a.bundles = append(a.bundles, b)
	}
	a.bumpBundlesVer()
	if !b.editorRoot {
		// A file-only launch roots its window at the file's parent
		// without claiming it as a project, so it must not add a
		// shortcut chip either.
		a.pinProjectShortcut(desc)
	}
	return b
}

// materializeBundle (re)builds b's service objects around t. Used
func (a *App) materializeBundle(b *projectBundle, t transport.Transport) {
	b.baseGen.Add(1)
	b.resetBaseCache()
	b.t = t
	// Keepalive-death notification: an idle-dropped SSH connection
	if sshT, ok := t.(*transport.SSH); ok {
		sshT.SetOnDisconnect(func(err error) {
			a.postRun(func() {
				if !b.destroyed {
					a.onRemoteTransportDisconnected(b, err)
				}
			})
		})
	}
	b.proj = workspace.NewProject(t)
	b.bufs = buffers.NewManager(t)
	b.git = gitsvc.New(t)
	b.lspm = lsp.NewManager(t)
	// Keep LSP gated until folder prefs and trust state are resolved below.
	b.lspm.SetDisabled(true)
	a.syncBundleLSPCommandOverride(b)
	// Deliberately no lspm.Logf (see the pre-bundle comment in
	// git history): routine server logs must not toast.
	b.lspm.OnServerStarting = func(spec string) {
		a.postRun(func() {
			if b.destroyed || !a.bundleIsActive(b) {
				return
			}
			next := maps.Clone(a.lspStates.Peek())
			if next == nil {
				next = map[string]string{}
			}
			if next[spec] == "running" {
				return
			}
			next[spec] = "starting"
			a.lspStates.Set(next)
		})
	}
	b.lspm.OnServerState = func(spec string, running bool, err error) {
		a.postRun(func() {
			if b.destroyed || !a.bundleIsActive(b) {
				return
			}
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
				a.toastRateLimited(locales.ToastPrefixError(spec, err.Error()))
			}
		})
	}
	b.lspm.OnDiagnostics = func(uri string, diags []editor.Diagnostic, codes []string) {
		a.postRun(func() {
			if b.destroyed || b.bufs == nil {
				return
			}
			doc, ok := b.bufs.ByURI(uri)
			if !ok {
				return
			}
			doc.SetDiagnostics(diags)
			doc.SetDiagnosticCodes(codes)
			a.forEachEditorState(doc, func(st *editor.State) {
				st.SetDiagnostics(doc.Buffer.Version(), diags)
			})
			if a.bundleIsActive(b) {
				a.recountDiagnostics()
			}
		})
	}
	b.lspm.ConfigurationFunc = a.lspConfigurationFunc(b)
	ctx, cancel := context.WithCancel(a.rootContext())
	b.ctx, b.cancel = ctx, cancel
	go b.lspm.SyncLoop(ctx)
	pollInterval := 2 * time.Second
	if _, isLocal := t.(*transport.Local); !isLocal {
		pollInterval = 5 * time.Second
	}
	go a.pollExternal(ctx, b.bufs, b, pollInterval)
	if lt, isLocal := t.(*transport.Local); isLocal {
		b.watcher = a.startLocalWatcher(ctx, lt, b.proj, b.bufs, b)
		b.folder = loadFolderPrefsCtx(ctx, t)
	} else {
		b.watcher = nil
		b.folder = folderPrefs{}
		bg.Go(func() {
			fp := loadFolderPrefsCtx(ctx, t)
			a.postRun(func() {
				if b.destroyed || ctx.Err() != nil {
					return
				}
				changedOverrides := !maps.Equal(b.folder.ServerOverrides, fp.ServerOverrides)
				b.folder = fp
				a.syncBundleLSPCommandOverride(b)
				a.refreshLSPBundleSnapshot(b)
				a.invalidateLSPFolderCache(b)
				if changedOverrides && b.lspm != nil {
					lspm := b.lspm
					bg.Go(func() { lspm.StopServers() })
				}
				if a.activeBundle == b {
					a.folder = fp
					a.applyEditorPrefs()
					a.applyThemeNow()
				}
			})
		})
	}
	b.name = t.RootAbs()
	if b.desc.Kind == "ssh" {
		if sshT, ok := t.(*transport.SSH); ok {
			b.desc.Host = sshT.Host()
			b.desc.Port = sshT.Port()
			if u := sshT.User(); u != "" {
				b.desc.User = u
			}
			b.desc.Key = sshT.IdentityFile()
			b.desc.Root = t.RootAbs()
		}
	} else {
		b.desc = descForTransport(t)
	}
	b.key = projectKeyFor(t)
	if b.key == "" {
		b.key = sessionKeyForDesc(b.desc)
	}
	b.built = true
	b.disconnected = false
	a.decideBundleTrust(b)
	if _, isLocal := t.(*transport.Local); !isLocal {
		a.prewarmBundleBase(b, a.sessionOpenFiles(a.sessionKeyFor(b.key)))
	}
}

// closeLSPDetached tears a manager down off the UI thread: shutdown
// waits on server exit and must never freeze the window. Under test the
// close stays synchronous so fixture cleanup is ordered before TempDir
// removal.
func closeLSPDetached(m *lsp.Manager) {
	if m == nil {
		return
	}
	if runningUnderTest() {
		m.Close()
		return
	}
	bg.Go(m.Close)
}

// rebuildBundleTransport replaces a remote bundle's transport and services in place.
func (a *App) rebuildBundleTransport(b *projectBundle, t transport.Transport) {
	if b.watcher != nil {
		closeLocalWatcher(b.watcher)
		b.watcher = nil
	}
	if b.cancel != nil {
		b.cancel()
	}
	if b.lspm != nil {
		closeLSPDetached(b.lspm)
		b.lspm = nil
	}
	if b.t != nil {
		_ = b.t.Close()
	}
	a.releaseBuffersDocs(b.bufs)
	a.materializeBundle(b, t)
	a.proj, a.bufs, a.git, a.lspm = b.proj, b.bufs, b.git, b.lspm
	a.lspCtx, a.lspCancel = b.ctx, b.cancel
	a.watcher = b.watcher
	a.projectKey = b.key
	a.sessionKey = a.sessionKeyFor(b.key)
	a.projectName.Set(b.name)
	a.folder = b.folder
	a.applyThemeNow()
	// Editor wiring is per-Doc-object: the fresh buffers' docs must
	a.wired = map[string]bool{}
	b.wired = a.wired
	a.pendingGoto = map[string]pendingJumpPos{}
	b.pendingGoto = a.pendingGoto
	a.backStack, a.fwdStack = nil, nil
	b.backStack, b.fwdStack = nil, nil
	a.mru, b.mru = nil, nil
	a.mruVer.Update(func(v int) int { return v + 1 })
	a.warnedLarge, b.warnedLarge = nil, nil
	a.tabs.Set(nil)
	a.previewRel = ""
	a.previewDiffID = ""
	a.setMarkdownPreview(false)
	a.resetLayout()
}

// captureSnapshot copies the live per-project signal values.
func (a *App) captureSnapshot() *bundleSnapshot {
	return &bundleSnapshot{
		status:       a.gitState.status.Peek(),
		branches:     a.gitState.branches.Peek(),
		branchPanel:  a.gitState.branchPanel.Peek(),
		branchSel:    a.gitState.branchSel.Peek(),
		commits:      a.gitState.commits.Peek(),
		sel:          a.gitState.sel.Peek(),
		hunks:        a.gitState.hunks.Peek(),
		query:        a.search.query.Peek(),
		results:      a.search.results.Peek(),
		searchSel:    a.search.sel.Peek(),
		capped:       a.search.capped.Peek(),
		ran:          a.search.ran.Peek(),
		matchCase:    a.search.matchCase.Peek(),
		word:         a.search.word.Peek(),
		regex:        a.search.regex.Peek(),
		include:      a.search.include.Peek(),
		exclude:      a.search.exclude.Peek(),
		replace:      a.search.replace.Peek(),
		blameRel:     a.gitState.blameRel.Peek(),
		blameLines:   a.gitState.blameLines.Peek(),
		blameErr:     a.gitState.blameErr.Peek(),
		blameDirty:   a.gitState.blameDirty.Peek(),
		blameSel:     a.gitState.blameSel.Peek(),
		blameOpen:    a.gitState.blameOpen.Peek(),
		showProblems: a.showProblems.Peek(),
		showErrors:   a.showErrors.Peek(),
		problemSel:   a.problemSel.Peek(),
		msg:          a.gitState.msg.Peek(),
		treeSel:      a.treeSel.Peek(),
		treeOpenList: a.treeOpen.PeekKeys(),
		treeMulti:    a.treeMultiPeekKeys(),
		treeAnchor:   a.treeAnchor,
		treeRootOpen: a.treeRootOpen.Peek(),
		layout:       a.captureLayoutSnapshot(),
		diffStates:   a.captureGroupDiffs(),
		mdPreview:    a.mdPreview.Peek(),
		remoteHost:   a.remoteHost.Peek(),
		remoteState:  a.remoteState.Peek(),
		treeLoading:  a.treeLoading != nil && a.treeLoading.Peek(),
		gitLoading:   a.gitState != nil && a.gitState.loading != nil && a.gitState.loading.Peek(),
		serverText:   a.serverText.Peek(),
		lspStates:    maps.Clone(a.lspStates.Peek()),
	}
}

// applySnapshot pours a parked bundle's snapshot back into the same
func (a *App) applySnapshot(b *projectBundle) {
	s := b.snap
	if s == nil {
		return
	}
	a.gitState.status.Set(s.status)
	a.gitState.branches.Set(s.branches)
	a.gitState.branchPanel.Set(s.branchPanel)
	a.gitState.branchSel.Set(s.branchSel)
	a.gitState.commits.Set(s.commits)
	a.gitState.sel.Set(s.sel)
	a.gitState.hunks.Set(s.hunks)
	a.search.query.Set(s.query)
	a.search.results.Set(s.results)
	a.search.sel.Set(s.searchSel)
	a.search.capped.Set(s.capped)
	a.search.ran.Set(s.ran)
	a.search.matchCase.Set(s.matchCase)
	a.search.word.Set(s.word)
	a.search.regex.Set(s.regex)
	a.search.include.Set(s.include)
	a.search.exclude.Set(s.exclude)
	a.search.replace.Set(s.replace)
	a.gitState.blameRel.Set(s.blameRel)
	a.gitState.blameLines.Set(s.blameLines)
	a.gitState.blameErr.Set(s.blameErr)
	a.gitState.blameDirty.Set(s.blameDirty)
	a.gitState.blameSel.Set(s.blameSel)
	a.gitState.blameOpen.Set(s.blameOpen)
	a.showProblems.Set(s.showProblems)
	a.showErrors.Set(s.showErrors)
	a.problemSel.Set(s.problemSel)
	a.gitState.msg.Set(s.msg)
	a.treeSel.Set(s.treeSel)
	a.treeRootOpen.Set(s.treeRootOpen)
	if s.layout != nil {
		a.applySessionLayoutKnown(settings.Session{Layout: s.layout}, s.diffStates)
	} else {
		a.resetLayout()
	}
	a.setMarkdownPreview(s.mdPreview)
	a.remoteHost.Set(s.remoteHost)
	a.remoteState.Set(s.remoteState)
	if a.treeLoading != nil {
		a.treeLoading.Set(s.treeLoading)
	}
	if a.gitState != nil && a.gitState.loading != nil {
		a.gitState.loading.Set(s.gitLoading)
	}
	a.serverText.Set(s.serverText)
	a.lspStates.Set(maps.Clone(s.lspStates))
	a.search.running.Set(false)
	a.gitState.busy.Set("")
	a.treeOpen.Clear()
	for _, rel := range s.treeOpenList {
		a.treeOpen.Add(rel)
	}
	a.restoreTreeMulti(s.treeMulti, s.treeAnchor, s.treeSel)
	a.pruneTreeMulti()
}

// plainToBundle copies the App's plain per-project mirrors into b
func (a *App) plainToBundle(b *projectBundle) {
	b.wired = a.wired
	b.pendingGoto = a.pendingGoto
	b.backStack, b.fwdStack = a.backStack, a.fwdStack
	b.previewRel = a.previewRel
	b.previewDiffID = a.previewDiffID
	b.mru = a.mru
	b.warnedLarge = a.warnedLarge
	b.searchCollapsed = a.search.collapsed
	b.docSyms = a.docSyms
	b.docSymsRequested = a.docSymsRequested
	b.langOverrides = a.langOverrides
	b.folder = a.folder
	b.remote = a.remoteCfg
	b.remoteLabel = a.remoteLabel
	b.remoteHadPassword = a.remoteHadPassword
}

// plainFromBundle is plainToBundle's reverse (hot activation).
func (a *App) plainFromBundle(b *projectBundle) {
	if b.wired == nil {
		b.wired = map[string]bool{}
	}
	a.wired = b.wired
	if b.pendingGoto == nil {
		b.pendingGoto = map[string]pendingJumpPos{}
	}
	a.pendingGoto = b.pendingGoto

	a.backStack, a.fwdStack = b.backStack, b.fwdStack
	a.previewRel = b.previewRel
	a.previewDiffID = b.previewDiffID
	a.mru = b.mru
	a.warnedLarge = b.warnedLarge
	if b.searchCollapsed == nil {
		b.searchCollapsed = map[string]bool{}
	}
	a.search.collapsed = b.searchCollapsed
	if b.docSymsRequested == nil {
		b.docSymsRequested = map[string]bool{}
	}
	a.docSyms = b.docSyms
	a.docSymsRequested = b.docSymsRequested
	a.langOverrides = b.langOverrides
	a.remoteCfg = b.remote
	a.remoteLabel = b.remoteLabel
	a.remoteHadPassword = b.remoteHadPassword
}

// syncRemotePlainToActiveBundle mirrors the plain remote fields
func (a *App) syncRemotePlainToActiveBundle() {
	if a.activeBundle == nil {
		return
	}
	a.activeBundle.remote = a.remoteCfg
	a.activeBundle.remoteLabel = a.remoteLabel
	a.activeBundle.remoteHadPassword = a.remoteHadPassword
}

// swapInBundle points the App's service fields at b and marks it
func (a *App) swapInBundle(b *projectBundle) {
	a.cancelAutoSaveTimer()
	a.proj, a.bufs, a.git, a.lspm = b.proj, b.bufs, b.git, b.lspm
	a.lspCtx, a.lspCancel = b.ctx, b.cancel
	a.watcher = b.watcher
	a.projectKey = b.key
	a.sessionKey = a.sessionKeyFor(b.key)
	a.projectName.Set(b.name)
	a.hasProject.Set(true)
	a.folder = b.folder
	a.applyThemeNow()
	if a.activeBundle != nil {
		a.activeBundle.active.Store(false)
	}
	b.active.Store(true)
	a.activeBundle = b
}

// closeTransientPrompts closes the transient file-operation input
func (a *App) closeTransientPrompts() {
	if a.promptOpen != nil {
		a.promptOpen.Set(false)
	}
	a.promptDone = nil
	if a.renameOpen != nil {
		a.renameOpen.Set(false)
		a.renameOwner = nil
	}
	a.renameDoc = nil
}

// seedStubsFromSettings creates the stub for the project this window
// had open. A window holds one project, so only the active one returns.
func (a *App) seedStubsFromSettings() {
	a.seedStubsFrom(activeProjectFirst(a.settings.OpenProjects, a.settings.ActiveProject))
}

func (a *App) seedStubsFrom(descs []RecentProject) {
	if a.seedStubsDone {
		return
	}
	a.seedStubsDone = true
	hub := a.ensureHub()
	for _, r := range descs {
		if len(a.bundles) > 0 {
			break // one project per window
		}
		key := sessionKeyForDesc(r)
		if a.bundleByKey(key) != nil {
			continue
		}
		if owner, ok := hub.projectOwnerSlot(key); ok && owner != a.slotID() {
			continue // single-window ownership: another window holds it
		}
		hub.claimProject(a.slotID(), key)
		a.bundles = append(a.bundles, &projectBundle{
			key: key, desc: r, name: descRoot(r),
		})
	}
	if len(a.bundles) > 0 {
		a.bumpBundlesVer()
	}
}

func (b *projectBundle) getFileList() ([]string, bool) {
	if b == nil {
		return nil, false
	}
	b.fileListMu.Lock()
	defer b.fileListMu.Unlock()
	if !b.fileListValid {
		return nil, false
	}
	out := make([]string, len(b.fileList))
	copy(out, b.fileList)
	return out, true
}

func (b *projectBundle) setFileList(files []string) {
	if b == nil {
		return
	}
	cp := make([]string, len(files))
	copy(cp, files)
	b.fileListMu.Lock()
	b.fileList = cp
	b.fileListValid = true
	b.fileListMu.Unlock()
}

func (b *projectBundle) invalidateFileList() {
	if b == nil {
		return
	}
	b.fileListMu.Lock()
	b.fileList = nil
	b.fileListValid = false
	b.fileListMu.Unlock()
}
