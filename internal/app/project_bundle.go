package app

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"sync"
	"sync/atomic"
	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/gitsvc"
	"vsgo/internal/lsp"
	"vsgo/internal/transport"
	"vsgo/internal/workspace"

	"github.com/egoist/mygo/ui/editor"
)

// Project bundles (T-0061): one resident bundle object per open
// project. Switching projects parks the outgoing bundle (its signal
// values are copied into its snapshot, its services keep running)
// and activates the incoming one by swapping its object pointers
// into the App fields the views already read — no teardown, no
// rebuild. At most maxBundles bundles stay resident (LRU, see
// enforceBundleLimit); bundles rebuilt at startup beyond the active
// one exist only as stubs (desc + key, no transport/processes).
const maxBundles = 4

// projectBundle is one project's resident state. The service
// objects (proj/bufs/git/lspm/watcher/ctx) belong to the bundle for
// its whole life (remoteReconnect swaps them in place); the plain
// mirror fields below are swapped with the matching App fields on
// park/activate so signal objects and view bindings never change
// identity.
type projectBundle struct {
	key  string // session key (projectKeyFor result; stubs: desc-derived)
	desc RecentProject
	name string // RootAbs of the (last) transport; "" while stub

	t       transport.Transport
	proj    *workspace.Project
	bufs    *buffers.Manager
	git     *gitsvc.Service
	lspm    *lsp.Manager
	ctx     context.Context
	cancel  context.CancelFunc
	watcher *localWatcher
	folder  folderPrefs

	// Remote plain state mirrored with App.remoteCfg etc. at
	// park/activate; disconnected marks a transport closed by
	// remoteDisconnect (t is nil then; proj.T still points at the
	// closed transport, exactly as before bundles).
	remoteCfg         transport.SSHConfig
	remoteLabel       string
	remoteHadPassword bool
	disconnected      bool
	// Automatic reconnect chain (remote_reconnect.go): gen bumps
	// invalidate stale timer callbacks/dial landings; timer is the
	// pending backoff pause; running is the single-flight flag
	// (timer pending or dial in flight); autoLost marks a DETECTED
	// loss (never a manual disconnect) eligible to restart on
	// activate. Plain fields, UI-thread only except the timer
	// callback's postRun hop.
	reconnectGen     int
	reconnectTimer   *bg.Timer
	reconnectRunning bool
	autoLost         bool
	// Trust state (T-0065): intent classifies the first open;
	// trusted/trustDecided are resolved once at first
	// materialization (decideBundleTrust) and then flipped only by
	// trustBundle/restrictBundle.
	intent       trustIntent
	trusted      bool
	trustDecided bool

	built         bool // services exist (false for stubs)
	everActivated bool // cold activation already ran once
	destroyed     bool
	lastUsed      int
	// attachMissingOnly makes the next refreshGit completion attach
	// HEAD bases only to docs that do not have one yet (hot
	// activation). It is consumed by that refreshGit call.
	attachMissingOnly bool

	// DiffBase cache (T-0074): per-bundle HEAD texts keyed by rel,
	// versioned by baseHeadRev so a HEAD move invalidates them.
	// baseGen is the async-install generation: bumped whenever the
	// bundle's services are (re)materialized or it is destroyed, so
	// a late BaseText/prewarm landing for superseded services is
	// dropped instead of installing into an orphaned doc. Atomic:
	// prewarm reads it off the UI thread. Park does NOT bump it —
	// installing into a parked bundle's own docs is safe and keeps
	// its bases warm for reactivation.
	baseMu       sync.Mutex
	baseCache    map[string]remoteBaseEntry
	baseHeadRev  string
	baseRevKnown bool
	baseSyncSlow atomic.Bool
	baseGen      atomic.Int32

	snap *bundleSnapshot

	// Plain per-project mirrors swapped with App fields.
	wired            map[string]bool
	pendingGoto      map[string]editor.Pos
	pendingScroll    map[string]int
	backStack        []jumpEntry
	fwdStack         []jumpEntry
	previewRel       string
	diffState        *editor.DiffState
	mru              []string
	warnedLarge      map[string]bool
	searchCollapsed  map[string]bool
	docSyms          map[string][]lsp.Symbol
	docSymsRequested map[string]bool
	langOverrides    map[string]string
}

// bundleSnapshot is the signal-value copy taken at park time and
// poured back into the same signal objects at hot activation.
// diagCount is deliberately absent: activate recounts it.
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

	diffRel         string
	commitDiff      string
	msg             string
	treeSel         string
	treeOpenList    []string
	treeRootOpen    bool
	activeRel       string
	pane2Rel        string
	paneFocus       int
	splitOpen       bool
	splitPct        float32
	leftPreviewRel  string
	rightPreviewRel string
	mdPreviewTabs   []string

	remoteHost  string
	remoteState string
	serverText  string
	lspStates   map[string]string
}

// bundleIsActive reports whether b is the bundle whose state the App
// signals currently mirror. A nil b (an operation started before any
// project existed) counts as active: there is no other bundle it
// could belong to.
func (a *App) bundleIsActive(b *projectBundle) bool {
	return b == nil || a.activeBundle == b
}

// sessionKeyForDesc derives a bundle key from a persisted
// RecentProject shape (stubs before any transport exists). It must
// agree with projectKeyFor for descriptors this build persisted:
// built bundles store the transport-resolved host/port/user/root,
// so the two derivations coincide on the next startup.
func sessionKeyForDesc(r RecentProject) string {
	if r.Kind == "ssh" {
		return sshSessionKey(r.Host, r.Port, r.User, r.Root)
	}
	return localSessionKey(r.Path)
}

func descRoot(r RecentProject) string {
	if r.Kind == "ssh" {
		return r.Root
	}
	return r.Path
}

// descForTransport builds the bundle descriptor of a live
// transport: local Path = RootAbs; SSH carries the resolved
// host/user/port/key/root (the RecentProject shape, password never).
func descForTransport(t transport.Transport) RecentProject {
	if ssh, ok := t.(*transport.SSH); ok {
		return RecentProject{
			Kind: "ssh", Host: ssh.Host(), User: ssh.User(), Port: ssh.Port(),
			Key: ssh.IdentityFile(), Root: t.RootAbs(),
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

// bundleIsRemote reports whether the bundle is an SSH session: by
// descriptor, by its saved reconnect profile, or (for the active
// bundle) by the live remote signals.
func (a *App) bundleIsRemote(b *projectBundle) bool {
	if b.desc.Kind == "ssh" || b.remoteCfg.Host != "" {
		return true
	}
	if a.activeBundle == b {
		return a.remoteHost.Peek() != "" || a.remoteCfg.Host != ""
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
		return "Not connected yet"
	case a.bundleDisconnected(b):
		return "Disconnected"
	default:
		return "Connected"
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
// path (SSH: user@host:port + root) / status (+ unsaved count).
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

// bundleByKey finds a live-or-stub bundle by session key. The
// desc-derived key is tried too: a stub persisted before its host
// was resolved must still match the project it stands for.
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
}

// buildBundle cold-creates a bundle's services around transport t
// (project/buffers/git/LSP manager + callbacks bound to the bundle,
// lifecycle ctx with SyncLoop + external poller, local watcher,
// folder prefs) and appends it to the resident list. It does not
// touch App signals: activation (coldActivate) owns the reset and
// session restore.
func (a *App) buildBundle(t transport.Transport, desc RecentProject) *projectBundle {
	return a.buildBundleIntent(t, desc, trustIntentRestore)
}

// buildBundleIntent is buildBundle with the open classification
// (T-0065) recorded before first materialization decides trust.
func (a *App) buildBundleIntent(t transport.Transport, desc RecentProject, intent trustIntent) *projectBundle {
	b := &projectBundle{desc: desc, intent: intent}
	a.materializeBundle(b, t)
	// A startup pendingRoot (explicit --project handoff) joins at
	// the front of the stub list it precedes; every later creation
	// appends in first-open order.
	if a.seedStubsDone && a.activeBundle == nil && !a.startupFrontDone && len(a.bundles) > 0 {
		a.startupFrontDone = true
		a.bundles = append([]*projectBundle{b}, a.bundles...)
	} else {
		a.bundles = append(a.bundles, b)
	}
	a.bumpBundlesVer()
	return b
}

// materializeBundle (re)builds b's service objects around t. Used
// for cold builds, stub materialization (same object, order kept),
// and remoteReconnect's in-bundle transport swap. Async callbacks
// capture b itself and re-check residency when they land.
func (a *App) materializeBundle(b *projectBundle, t transport.Transport) {
	// New services invalidate every in-flight base fetch and any
	// cached HEAD text from the previous transport (T-0074).
	b.baseGen.Add(1)
	b.resetBaseCache()
	b.t = t
	// Keepalive-death notification: an idle-dropped SSH connection
	// (sleep/wake, Wi-Fi flap, NAT timeout) closes the transport
	// in the keepalive loop; without this hook the UI would stay
	// "connected" forever while every save failed. Intentional
	// closes never fire it; parked bundles pause keepalive probes
	// (parkBundle) so they cannot spuriously fire either.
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
	if len(a.settings.ServerOverrides) > 0 {
		b.lspm.CommandOverride = a.settings.ServerOverrides
	}
	// Deliberately no lspm.Logf (see the pre-bundle comment in
	// git history): routine server logs must not toast.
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
				a.toastRateLimited(spec + ": " + err.Error())
			}
		})
	}
	b.lspm.OnDiagnostics = func(uri string, diags []editor.Diagnostic, codes []string) {
		a.postRun(func() {
			if b.destroyed || b.bufs == nil {
				return
			}
			// The doc object belongs to this bundle, so writing its
			// diagnostics is safe while parked; only the global
			// recount is active-only (activation recounts).
			doc, ok := b.bufs.ByURI(uri)
			if !ok {
				return
			}
			doc.SetDiagnostics(diags)
			doc.SetDiagnosticCodes(codes)
			doc.State.SetDiagnostics(doc.Buffer.Version(), diags)
			if a.bundleIsActive(b) {
				a.recountDiagnostics()
			}
		})
	}
	b.lspm.ConfigurationFunc = a.lspConfigurationFunc(b)
	ctx, cancel := context.WithCancel(context.Background())
	b.ctx, b.cancel = ctx, cancel
	go b.lspm.SyncLoop(ctx)
	go a.pollExternal(ctx, b.bufs, b)
	if lt, isLocal := t.(*transport.Local); isLocal {
		b.watcher = a.startLocalWatcher(ctx, lt, b.proj, b.bufs, b)
	} else {
		b.watcher = nil
	}
	b.folder = loadFolderPrefs(t)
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
		// A non-SSH transport under an SSH descriptor (test fakes)
		// keeps the stub descriptor and key verbatim.
		if _, isSSH := t.(*transport.SSH); !isSSH {
			// keep b.key as the stub key
		} else {
			b.key = projectKeyFor(t)
		}
	} else {
		b.desc = descForTransport(t)
		b.key = projectKeyFor(t)
	}
	if b.key == "" {
		b.key = sessionKeyForDesc(b.desc)
	}
	b.built = true
	b.disconnected = false
	// Trust (T-0065): decide once (first materialize), then arm the
	// new LSP manager's gate. Rebuilds keep the earlier decision.
	a.decideBundleTrust(b)
	// Remote materialization kicks the DiffBase prewarm for the
	// files session restore is about to open, so attachBase can
	// install synchronously at first frame (T-0074). Local keeps
	// its synchronous git show; no prewarm needed.
	if _, isLocal := t.(*transport.Local); !isLocal {
		a.prewarmBundleBase(b, a.sessionOpenFiles(b.key))
	}
}

// rebuildBundleTransport swaps a remote bundle's transport and
// services in place (remoteReconnect): the old transport/LSP/
// watcher/ctx die with the bundle object kept, snapshots and
// signals untouched. Documents are restored by the caller
// (restoreRemoteDocs) on the fresh buffers.
func (a *App) rebuildBundleTransport(b *projectBundle, t transport.Transport) {
	if b.watcher != nil {
		_ = b.watcher.w.Close()
		b.watcher = nil
	}
	if b.cancel != nil {
		b.cancel()
	}
	if b.lspm != nil {
		b.lspm.Close()
	}
	if b.t != nil {
		_ = b.t.Close()
	}
	a.materializeBundle(b, t)
	a.proj, a.bufs, a.git, a.lspm = b.proj, b.bufs, b.git, b.lspm
	a.lspCtx, a.lspCancel = b.ctx, b.cancel
	a.watcher = b.watcher
	a.projectKey = b.key
	a.projectName.Set(b.name)
	a.folder = b.folder
	a.applyThemeNow()
	// Editor wiring is per-Doc-object: the fresh buffers' docs must
	// re-wire, so the wired/pending half of the pre-bundle reset
	// block runs here (signals and snapshots stay).
	a.wired = map[string]bool{}
	b.wired = a.wired
	a.pendingGoto = map[string]editor.Pos{}
	b.pendingGoto = a.pendingGoto
	a.pendingScroll = map[string]int{}
	b.pendingScroll = a.pendingScroll
	a.backStack, a.fwdStack = nil, nil
	b.backStack, b.fwdStack = nil, nil
	a.mru, b.mru = nil, nil
	a.mruVer.Update(func(v int) int { return v + 1 })
	a.warnedLarge, b.warnedLarge = nil, nil
	a.tabs.Set(nil)
}

// captureSnapshot copies the live per-project signal values.
func (a *App) captureSnapshot() *bundleSnapshot {
	return &bundleSnapshot{
		status:          a.gitState.status.Peek(),
		branches:        a.gitState.branches.Peek(),
		branchPanel:     a.gitState.branchPanel.Peek(),
		branchSel:       a.gitState.branchSel.Peek(),
		commits:         a.gitState.commits.Peek(),
		sel:             a.gitState.sel.Peek(),
		hunks:           a.gitState.hunks.Peek(),
		query:           a.search.query.Peek(),
		results:         a.search.results.Peek(),
		searchSel:       a.search.sel.Peek(),
		capped:          a.search.capped.Peek(),
		ran:             a.search.ran.Peek(),
		matchCase:       a.search.matchCase.Peek(),
		word:            a.search.word.Peek(),
		regex:           a.search.regex.Peek(),
		include:         a.search.include.Peek(),
		exclude:         a.search.exclude.Peek(),
		replace:         a.search.replace.Peek(),
		blameRel:        a.gitState.blameRel.Peek(),
		blameLines:      a.gitState.blameLines.Peek(),
		blameErr:        a.gitState.blameErr.Peek(),
		blameDirty:      a.gitState.blameDirty.Peek(),
		blameSel:        a.gitState.blameSel.Peek(),
		blameOpen:       a.gitState.blameOpen.Peek(),
		showProblems:    a.showProblems.Peek(),
		showErrors:      a.showErrors.Peek(),
		problemSel:      a.problemSel.Peek(),
		diffRel:         a.gitState.diffRel.Peek(),
		commitDiff:      a.gitState.commitDiff.Peek(),
		msg:             a.gitState.msg.Peek(),
		treeSel:         a.treeSel.Peek(),
		treeOpenList:    a.treeOpen.PeekKeys(),
		treeRootOpen:    a.treeRootOpen.Peek(),
		activeRel:       a.activeRel.Peek(),
		pane2Rel:        a.pane2Rel.Peek(),
		paneFocus:       a.paneFocus.Peek(),
		splitOpen:       a.splitOpen.Peek(),
		splitPct:        a.splitPct.Peek(),
		leftPreviewRel:  a.leftPreviewRel.Peek(),
		rightPreviewRel: a.rightPreviewRel.Peek(),
		mdPreviewTabs:   append([]string(nil), a.mdPreviewTabs.Peek()...),
		remoteHost:      a.remoteHost.Peek(),
		remoteState:     a.remoteState.Peek(),
		serverText:      a.serverText.Peek(),
		lspStates:       maps.Clone(a.lspStates.Peek()),
	}
}

// applySnapshot pours a parked bundle's snapshot back into the same
// signal objects (bindings and memos keep working).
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
	a.gitState.diffRel.Set(s.diffRel)
	a.gitState.commitDiff.Set(s.commitDiff)
	a.gitState.msg.Set(s.msg)
	a.treeSel.Set(s.treeSel)
	a.treeRootOpen.Set(s.treeRootOpen)
	a.activeRel.Set(s.activeRel)
	a.pane2Rel.Set(s.pane2Rel)
	a.paneFocus.Set(s.paneFocus)
	a.splitOpen.Set(s.splitOpen)
	a.splitPct.Set(s.splitPct)
	a.leftPreviewRel.Set(s.leftPreviewRel)
	a.rightPreviewRel.Set(s.rightPreviewRel)
	a.mdPreviewTabs.Set(append([]string(nil), s.mdPreviewTabs...))
	a.remoteHost.Set(s.remoteHost)
	a.remoteState.Set(s.remoteState)
	a.serverText.Set(s.serverText)
	a.lspStates.Set(maps.Clone(s.lspStates))
	a.search.running.Set(false)
	a.gitState.busy.Set("")
	// treeOpen: ui.Set exports its keys (PeekKeys, the session
	// snapshot's own path) — clear and refill from the list.
	a.treeOpen.Clear()
	for _, rel := range s.treeOpenList {
		a.treeOpen.Add(rel)
	}
}

// plainToBundle copies the App's plain per-project mirrors into b
// (park direction and the end of a cold activation).
func (a *App) plainToBundle(b *projectBundle) {
	b.wired = a.wired
	b.pendingGoto = a.pendingGoto
	b.pendingScroll = a.pendingScroll
	b.backStack, b.fwdStack = a.backStack, a.fwdStack
	b.previewRel = a.previewRel
	b.diffState = a.diffState
	b.mru = a.mru
	b.warnedLarge = a.warnedLarge
	b.searchCollapsed = a.search.collapsed
	b.docSyms = a.docSyms
	b.docSymsRequested = a.docSymsRequested
	b.langOverrides = a.langOverrides
	b.folder = a.folder
	b.remoteCfg = a.remoteCfg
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
		b.pendingGoto = map[string]editor.Pos{}
	}
	a.pendingGoto = b.pendingGoto
	if b.pendingScroll == nil {
		b.pendingScroll = map[string]int{}
	}
	a.pendingScroll = b.pendingScroll
	a.backStack, a.fwdStack = b.backStack, b.fwdStack
	a.previewRel = b.previewRel
	a.diffState = b.diffState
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
	a.remoteCfg = b.remoteCfg
	a.remoteLabel = b.remoteLabel
	a.remoteHadPassword = b.remoteHadPassword
}

// syncRemotePlainToActiveBundle mirrors the plain remote fields
// markRemoteConnected just published into the active bundle, so a
// later park does not lose them even if a signal-only path ran.
func (a *App) syncRemotePlainToActiveBundle() {
	if a.activeBundle == nil {
		return
	}
	a.activeBundle.remoteCfg = a.remoteCfg
	a.activeBundle.remoteLabel = a.remoteLabel
	a.activeBundle.remoteHadPassword = a.remoteHadPassword
}

// swapInBundle points the App's service fields at b and marks it
// active. Folder/theme follow the swap.
func (a *App) swapInBundle(b *projectBundle) {
	a.proj, a.bufs, a.git, a.lspm = b.proj, b.bufs, b.git, b.lspm
	a.lspCtx, a.lspCancel = b.ctx, b.cancel
	a.watcher = b.watcher
	a.projectKey = b.key
	a.projectName.Set(b.name)
	a.hasProject.Set(true)
	a.folder = b.folder
	a.applyThemeNow()
	a.activeBundle = b
}

// closeTransientPrompts closes the transient file-operation input
// panels (New File/Folder prompt, F2 rename). Called on every
// project switch/reset so a panel opened against one bundle can
// never execute against another bundle's transport/LSP. Nil-safe
// for App literals that bypass New.
func (a *App) closeTransientPrompts() {
	if a.promptOpen != nil {
		a.promptOpen.Set(false)
	}
	a.promptDone = nil
	if a.renameOpen != nil {
		a.renameOpen.Set(false)
	}
	a.renameDoc = nil
}

// seedStubsFromSettings creates stub bundles (desc + key only) for
// every persisted OpenProjects entry, in persisted order. Runs
// once from restoreLastProject; activation materializes on demand.
func (a *App) seedStubsFromSettings() {
	if a.seedStubsDone {
		return
	}
	a.seedStubsDone = true
	for _, r := range a.settings.OpenProjects {
		key := sessionKeyForDesc(r)
		if a.bundleByKey(key) != nil {
			continue
		}
		a.bundles = append(a.bundles, &projectBundle{
			key: key, desc: r, name: descRoot(r),
		})
	}
	if len(a.bundles) > 0 {
		a.bumpBundlesVer()
	}
}
