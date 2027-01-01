// Package app is the editor shell: it owns the window's signals and wires services to the native UI views.
package app

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/gitsvc"
	"vsgo/internal/locales"
	"vsgo/internal/lsp"
	"vsgo/internal/transport"
	"vsgo/internal/workspace"
)

type jumpEntry struct {
	rel string
	pos editor.Pos
}

// isMarkdownPath reports whether rel is a Markdown document.
func isMarkdownPath(rel string) bool {
	switch strings.ToLower(path.Ext(rel)) {
	case ".md", ".markdown", ".mdx":
		return true
	}
	return false
}

// remote session is open (local project or welcome page).
const (
	remoteStateConnecting   = "connecting"
	remoteStateConnected    = "connected"
	remoteStateDisconnected = "disconnected"
	remoteStateReconnecting = "reconnecting"

	sshKeepAliveSeconds = 30
)

// App is the whole editor model. All fields that the view shows are
// signals; plain fields below are main-thread-only bookkeeping.
type App struct {
	postMu      sync.RWMutex
	post        func(func())
	pendingPost []func()
	toast       func(string)
	toastAction func(message, label string, action func())
	// Headless teardown gate (post == nil only): keeps postRun callbacks from
	// racing destroyAllBundles during t.Cleanup.
	headlessMu     sync.Mutex
	headlessClosed bool
	headlessWG     sync.WaitGroup

	proj        *workspace.Project
	bufs        *buffers.Manager
	lspm        *lsp.Manager
	git         *gitsvc.Service
	lspCtx      context.Context
	lspCancel   context.CancelFunc
	rootMu      sync.Mutex
	rootCtx     context.Context
	rootCancel  context.CancelFunc
	rootDone    bool
	watcher     *localWatcher
	warnedLarge map[string]bool

	bundles          []*projectBundle
	activeBundle     *projectBundle
	bundleSeq        int
	bundlesVer       *ui.Signal[int]
	projectsOpen     *ui.Signal[bool]
	seedStubsDone    bool
	startupFrontDone bool

	pendingRoot       transport.Transport
	pendingRootIntent trustIntent
	// editorOnly marks a shell-less editor window (file-only launch):
	// the parent dir roots a synthetic bundle (editorRoot) for
	// save/LSP, but no workbench chrome and no Windows[] entry.
	editorOnly          *ui.Signal[bool]
	pendingEditorRoot   bool
	pendingSkippedFiles []string
	// activeEditorWindow is the satellite editor window with native
	// focus; user-facing notices and editor commands route to it.
	activeEditorWindow *editorWindow
	// pickerOwner/renameOwner are the windows rendering the picker and
	// rename overlays (nil = host window).
	pickerOwner *editorWindow
	renameOwner *editorWindow

	pendingFiles []string
	// pendingFilePos maps absolute launch file paths to 0-based
	// landings from file:line[:col] launches, consumed by
	// openLaunchFiles (or the external-open branch) once.
	pendingFilePos map[string]editor.Pos

	pendingCrashLog string

	hasProject        *ui.Signal[bool]
	projectName       *ui.Signal[string]
	treeSel           *ui.Signal[string]
	treeMulti         *ui.Set[string]
	treeAnchor        string
	treeMouseActivate bool // a mouse press is waiting on the row's activate (second click)
	treeClipRels      []string
	treeRenameRel     *ui.Signal[string]
	treeRenameInput   *ui.Signal[string]
	treeOpen          *ui.Set[string]
	treeViewOpen      *ui.Set[string]
	treeCollapsing    map[string]time.Time
	treeCollapseVer   *ui.Signal[int]
	treeCollapseLoop  *ui.FrameLoop
	rootsVersion      *ui.Signal[int]
	tabs              *ui.Signal[[]*buffers.Doc]
	activeRel         *ui.Signal[string]
	editorGroupsState
	// Project shortcut chip drag: cached chip elements by session
	// key and the drag state signal driving the insertion line.
	capsuleChipEls    map[string]ui.Element
	capsuleDrag       *capsuleDragState
	capsuleDragVer    *ui.Signal[int]
	capsuleDragLayer  ui.Element
	winSize           ui.Reader[ui.Size]
	diagCount         *ui.Signal[int]
	showProblems      *ui.Signal[bool]
	bottomTab         *ui.Signal[string] // "problems" | "errors" | "blame"
	problemsVer       *ui.Signal[int]
	problemSel        *ui.Signal[string]
	problemRowsMemo   *ui.Memo[[]problemRow]
	problemFilter     *ui.Signal[string]
	problemFilterMemo *ui.Memo[[]problemRow]
	docSyms           map[string][]lsp.Symbol
	docSymsRequested  map[string]bool
	docSymsVer        *ui.Signal[int]
	langOverrides     map[string]string
	langTargetRel     string
	showErrors        *ui.Signal[bool]
	errorEntries      *ui.Signal[[]errorEntry]
	errorSeq          int
	opDiag            opDiagState
	serverText        *ui.Signal[string]
	// lspStates tracks the last OnServerState per spec ("running"/"failed").
	lspStates *ui.Signal[map[string]string]
	// remoteHost keeps "user@host" separate from serverText.
	remoteHost         *ui.Signal[string]
	remoteState        *ui.Signal[string]
	remoteDialTarget   *ui.Signal[string]
	remoteDialSeq      int
	treeLoading        *ui.Signal[bool]
	dirPrefetching     map[string]bool
	remoteCfg          remoteProfile
	remoteLabel        string
	remoteHadPassword  bool
	dialTransport      func(transport.SSHConfig) (transport.Transport, error)
	dialTransportCtx   func(context.Context, transport.SSHConfig) (transport.Transport, error)
	dialWSL            func(context.Context, transport.WSLConfig) (transport.Transport, error)
	listWSLDistros     func(context.Context) ([]string, error)
	reconnectBackoff   func(attempt int) time.Duration
	pickIdentityFile   func() (string, bool)
	saveAsDialog       func(initialAbs string) (string, bool)
	confirmDialog      func(message, okLabel string) bool
	closeDialog        func(*buffers.Doc) closeChoice
	saveConflictDialog func(message string) int
	quitWired          bool // window OnClose quit-confirm registration done (View)
	resizeDragState

	wired       map[string]bool
	wiredStates map[*editor.State]bool
	lspSeq      map[*editor.State]uint64
	lspCancels  map[*editor.State]context.CancelFunc
	// pendingGoto is keyed by the group that asked for the landing, so
	// a same-file view in another group never steals it.
	pendingGoto   map[string]pendingJumpPos
	pendingScroll map[string]int
	searchJumps   map[*editor.State]*searchJumpAnim
	diffState     *editor.DiffState
	backStack     []jumpEntry
	fwdStack      []jumpEntry
	inJumpHistory bool
	closedStack   []string

	activity *ui.Signal[string]

	themeMode *ui.Signal[string]

	uiDensity *ui.Signal[string]
	minimapOn *ui.Signal[bool]

	search   *searchState
	gitState *gitState

	treeRootOpen *ui.Signal[bool]
	sshUIState
	wslUIState
	promptOverlayState
	pickerUIState
	kbPageState
	refsPanelState
	docHighlightState
	symbolSource      func(context.Context, string) ([]lsp.Symbol, error)
	codeActionSource  func(context.Context, string, int, int) ([]lsp.CodeAction, error)
	rangeFormatSource func(context.Context, string, int, int, int, bool) ([]lsp.Edit, error)
	wsSymbolSource    func(context.Context, string) ([]lsp.WorkspaceSymbol, error)
	openFileDialog    func() ([]string, error)
	editorEl          ui.Element
	editorEl2         ui.Element

	settingsOpen    *ui.Signal[bool]
	settingsQuery   *ui.Signal[string]
	settingsInputEl ui.Element
	sidebarVisible  *ui.Signal[bool]
	// sidebarAutoHidden is transient and never persisted to SidebarHidden.
	sidebarAutoHidden bool
	sidebarWasNarrow  bool

	toastLastMsg string
	toastLastAt  time.Time
	// Command registry cache built once per App.
	cmdCache          []Command
	cmdByID           map[string]Command
	saveChainInFlight map[*buffers.Doc]bool
	pendingSaves      map[*buffers.Doc]*pendingSave
	pendingQuit       bool
	quitTriggerFn     func() // test seam; nil closes the owning native window
	saveRevs          map[*buffers.Doc]*ui.Signal[int]

	settings        Settings
	settingsFile    string
	settingsMod     time.Time // mtime recorded at load/save (external-change check)
	hub             *runtimeHub
	registrySyncing bool
	autoSaveTimer   *bg.Timer
	autoSaveDoc     *buffers.Doc
	autoSaveRel     string
	autoSaveBundle  *projectBundle
	// LSP configuration snapshot (lsp_configuration.go): background
	settingsUserRawMu sync.RWMutex
	settingsUserRaw   map[string]json.RawMessage
	lspUserConfig     map[string]any
	lspLastPrefsHash  [32]byte
	lspBundleSnaps    map[*projectBundle]*lspBundleSnapshot
	restoredLast      bool
	windowID          int    // orchestrator slot number; 1 is "main"
	slot              string // stable window slot: "main", "main-2", ...
	projectKey        string // project identity (bundles, recents, git)
	sessionKey        string // session key of the active project (plain projectKey; single-window ownership)
	previewRel        string // rel of the transient (preview) tab, "" for none
	previewDiffID     string // tab ID of the transient preview diff tab, "" for none
	lastPressRel      string
	lastPressAt       time.Time
	lastPressPoint    ui.Point
	lastPressButton   int
	folder            folderPrefs
	viewCtx           *ui.Context

	previewMediaState
	folderSettingsInFlight bool
	baseFlightMu           sync.Mutex
	baseInFlight           map[baseFlightKey]bool
	treeEl                 *ui.TreeElement[workspace.Node, string]
	treeDrag               *treeDragState
	treeDragVer            *ui.Signal[int]
	treeRowEls             map[string]ui.Element
	treeDragLayer          ui.Element
	revealGuard            bool
	revealSkipRel          string
	appIconSig             *ui.Signal[string]
	panelSt                *settingsPanelState
	updaterState
	orchestrator *windowOrchestrator
}

func New() *App { return newApp(nil) }

// NewWithHub creates an App sharing hub (nil behaves like New).
func NewWithHub(hub *runtimeHub) *App { return newApp(hub) }

// rootContext returns the App lifecycle root (lazily created for bare test Apps); bundle and dial contexts derive from it.
func (a *App) rootContext() context.Context {
	a.rootMu.Lock()
	defer a.rootMu.Unlock()
	if a.rootCtx == nil {
		a.rootCtx, a.rootCancel = context.WithCancel(context.Background())
		if a.rootDone {
			a.rootCancel()
		}
	}
	return a.rootCtx
}

// cancelRoot cancels the root once; later calls are no-ops and rootContext stays cancelled.
func (a *App) cancelRoot() {
	a.rootMu.Lock()
	if a.rootDone {
		a.rootMu.Unlock()
		return
	}
	a.rootDone = true
	cancel := a.rootCancel
	if a.rootCtx == nil {
		a.rootCtx, cancel = context.WithCancel(context.Background())
		a.rootCancel = cancel
	}
	a.rootMu.Unlock()
	cancel()
}

func newApp(hub *runtimeHub) *App {
	if hub == nil {
		if runningUnderTest() {
			hub = newRuntimeHub(settingsPath())
		} else {
			hub = processHubFor(settingsPath())
		}
	}
	settingsFile := hub.file
	st := loadSettings(settingsFile)
	themeMode := st.ThemeMode
	switch strings.ToLower(strings.TrimSpace(os.Getenv("VSGO_THEME"))) {
	case "dark", "light", "system":
		themeMode = strings.ToLower(strings.TrimSpace(os.Getenv("VSGO_THEME")))
	}
	a := &App{
		settings:         st,
		settingsFile:     settingsFile,
		hub:              hub,
		themeMode:        ui.NewSignal(themeMode),
		uiDensity:        ui.NewSignal(normalizeUIDensity(st.UiDensity)),
		minimapOn:        ui.NewSignal(st.EditorMinimap != nil && *st.EditorMinimap),
		hasProject:       ui.NewSignal(false),
		treeSel:          ui.NewSignal(""),
		treeMulti:        ui.NewSet[string](),
		treeRenameRel:    ui.NewSignal(""),
		treeRenameInput:  ui.NewSignal(""),
		treeOpen:         ui.NewSet[string](),
		treeViewOpen:     ui.NewSet[string](),
		treeCollapsing:   map[string]time.Time{},
		treeCollapseVer:  ui.NewSignal(0),
		projectName:      ui.NewSignal(""),
		rootsVersion:     ui.NewSignal(0),
		tabs:             ui.NewSignalFunc([]*buffers.Doc(nil), func(a, b []*buffers.Doc) bool { return slices.Equal(a, b) }),
		activeRel:        ui.NewSignal(""),
		diagCount:        ui.NewSignal(0),
		showProblems:     ui.NewSignal(false),
		showRefs:         ui.NewSignal(false),
		refsTitle:        ui.NewSignal("References"),
		refsItems:        ui.NewSignalFunc([]refItem(nil), func(a, b []refItem) bool { return false }),
		refsSel:          ui.NewSignal(""),
		bottomTab:        ui.NewSignal(""),
		problemsVer:      ui.NewSignal(0),
		problemSel:       ui.NewSignal(""),
		showErrors:       ui.NewSignal(false),
		errorEntries:     ui.NewSignalFunc([]errorEntry(nil), func(x, y []errorEntry) bool { return slices.Equal(x, y) }),
		serverText:       ui.NewSignal(""),
		lspStates:        ui.NewSignalFunc[map[string]string](nil, maps.Equal),
		remoteHost:       ui.NewSignal(""),
		remoteState:      ui.NewSignal(""),
		remoteDialTarget: ui.NewSignal(""),
		treeLoading:      ui.NewSignal(false),
		sidebarW:         ui.NewSignal[float32](sidebarDefaultWidth),
		bottomPanelH:     ui.NewSignal[float32](bottomPanelDefaultHeight),
		gripSideHot:      ui.NewSignal(false),
		gripBottomHot:    ui.NewSignal(false),
		wired:            map[string]bool{},
		wiredStates:      map[*editor.State]bool{},
		lspSeq:           map[*editor.State]uint64{},
		lspCancels:       map[*editor.State]context.CancelFunc{},
		pendingGoto:      map[string]pendingJumpPos{},
		pendingScroll:    map[string]int{},
		activity:         ui.NewSignal("explorer"),
		sshOpen:          ui.NewSignal(false),
		sshHost:          ui.NewSignal(""),
		sshUser:          ui.NewSignal(""),
		sshPort:          ui.NewSignal(""), // empty = unset so an ssh_config Port can fill it; transport defaults 0 to 22
		sshKey:           ui.NewSignal(""),
		sshPass:          ui.NewSignal(""),
		sshRoot:          ui.NewSignal("."),
		wslOpen:          ui.NewSignal(false),
		wslForm:          ui.NewSignal(false),
		wslDistros:       ui.NewSignalFunc([]string(nil), slices.Equal),
		wslDistro:        ui.NewSignal(""),
		wslUser:          ui.NewSignal(""),
		wslRoot:          ui.NewSignal(""),
		wslErr:           ui.NewSignal(""),
		wslLoading:       ui.NewSignal(false),
		wslConnecting:    ui.NewSignal(false),
		treeRootOpen:     ui.NewSignal(true),
		promptOpen:       ui.NewSignal(false),
		promptTitle:      ui.NewSignal(""),
		promptInput:      ui.NewSignal(""),
		renameOpen:       ui.NewSignal(false),
		renameInput:      ui.NewSignal(""),
		pickerOpen:       ui.NewSignal(false),
		pickerQuery:      ui.NewSignal(""),
		pickerMode:       ui.NewSignal("files"),
		pickerSel:        ui.NewSignal(""),
		fileCandsVer:     ui.NewSignal(0),
		mruVer:           ui.NewSignal(0),
		cmdRecentVer:     ui.NewSignal(0),
		symVer:           ui.NewSignal(0),
		pickerLoading:    ui.NewSignal(false),
		bundlesVer:       ui.NewSignal(0),
		projectsOpen:     ui.NewSignal(false),
		settingsOpen:     ui.NewSignal(false),
		settingsQuery:    ui.NewSignal(""),
		kbReloadVer:      ui.NewSignal(0),
		kbDataVer:        ui.NewSignal(0),
		kbPageOpen:       ui.NewSignal(false),
		kbPageQuery:      ui.NewSignal(""),
		kbRecordingID:    ui.NewSignal(""),
		kbPageView:       ui.NewSignal(0),
		kbOnlyConflicts:  ui.NewSignal(false),
		kbSelID:          ui.NewSignal(""),
		kbRecErr:         ui.NewSignal(""),
		kbRecEls:         map[string]*ui.ShortcutRecorderElement{},
		kbRecSigs:        map[string]*ui.Signal[ui.KeyShortcut]{},
		sidebarVisible:   ui.NewSignal(!st.SidebarHidden),
		editorOnly:       ui.NewSignal(false),
		docSymsVer:       ui.NewSignal(0),
		mdPreview:        ui.NewSignal(false),
		imageVer:         ui.NewSignal(0),
		imageCache:       map[imageCacheKey]imageCacheEntry{},
		mermaidPending:   map[string]bool{},
		previewVer:       ui.NewSignal(0),
	}
	a.initKBCaches()
	a.rootCtx, a.rootCancel = context.WithCancel(context.Background())
	a.search = &searchState{
		query:     ui.NewSignal(""),
		results:   ui.NewSignalFunc([]searchHit(nil), func(a, b []searchHit) bool { return slices.Equal(a, b) }),
		sel:       ui.NewSignal(""),
		ran:       ui.NewSignal(false),
		running:   ui.NewSignal(false),
		matchCase: ui.NewSignal(false),
		word:      ui.NewSignal(false),
		regex:     ui.NewSignal(false),
		replace:   ui.NewSignal(""),
		include:   ui.NewSignal(""),
		exclude:   ui.NewSignal(""),
		capped:    ui.NewSignal(false),
		collapsed: map[string]bool{},
		foldVer:   ui.NewSignal(0),
		errSig:    ui.NewSignal(""),
		preview:   ui.NewSignal(replacePreviewPlan{}),
		histIdx:   -1,
	}
	a.gitState = &gitState{
		status:            ui.NewSignal(gitsvcEmpty()),
		loading:           ui.NewSignal(false),
		sel:               ui.NewSignal(""),
		busy:              ui.NewSignal(""),
		branchPanel:       ui.NewSignal(false),
		branchSel:         ui.NewSignal(""),
		commitStat:        ui.NewSignal(""),
		commitStatLoading: ui.NewSignal(false),
		commitDiff:        ui.NewSignal(""),
		commitSel:         ui.NewSignal(""),
		msg:               ui.NewSignal(""),
		amend:             ui.NewSignal(false),
		diffRel:           ui.NewSignal(""),
		blameOpen:         ui.NewSignal(false),
		blameRel:          ui.NewSignal(""),
		blameLines:        ui.NewSignalFunc([]gitsvc.BlameLine(nil), func(x, y []gitsvc.BlameLine) bool { return slices.Equal(x, y) }),
		blameErr:          ui.NewSignal(""),
		blameDirty:        ui.NewSignal(false),
		blameSel:          ui.NewSignal(""),
	}
	a.layoutVer = ui.NewSignal(0)
	a.focusedGroupID = ui.NewSignal(0)
	a.editorEls = map[int]ui.Element{}
	a.groupTabBars = map[int]ui.Element{}
	a.groupContents = map[int]ui.Element{}
	a.tabChips = map[int]map[string]ui.Element{}
	a.tabTitles = map[int]map[string]ui.Element{}
	a.tabScrolls = map[int]*ui.ScrollState{}
	a.tabDragVer = ui.NewSignal(0)
	a.capsuleChipEls = map[string]ui.Element{}
	a.capsuleDragVer = ui.NewSignal(0)
	a.resetLayout()
	a.settingsMod = settingsFileModTime(settingsFile)
	a.refreshLSPUserSnapshot()
	a.orchestrator = newWindowOrchestratorWithHub(hub)
	a.sshTrustUnknown = ui.NewSignal[*transport.UnknownHostKeyError](nil)
	a.sshTrustMismatch = ui.NewSignal[*transport.HostKeyMismatchError](nil)
	a.sshConnecting = ui.NewSignal(false)
	a.sshPanelForm = ui.NewSignal(true) // show form until open-time reset finds saved hosts
	a.sshBrowse = newDirBrowserState()
	a.wslBrowse = newDirBrowserState()
	a.remoteBrowse = newDirBrowserState()
	a.remoteBrowseAbs = ui.NewSignal("")
	a.sshImportedHosts = ui.NewSignalFunc([]transport.SSHConfigHostEntry(nil), func(a, b []transport.SSHConfigHostEntry) bool { return slices.Equal(a, b) })
	a.gitState.branches = ui.NewSignalFunc([]gitsvc.Branch(nil), func(x, y []gitsvc.Branch) bool { return slices.Equal(x, y) })
	a.gitState.commits = ui.NewSignalFunc([]gitsvc.LogCommit(nil), sameLogCommits)
	a.gitState.commitMemo = ui.NewMemoFunc(func() commitListModel {
		return buildCommitListModel(a.gitState.commits.Get())
	}, func(x, y commitListModel) bool { return sameLogCommits(x.commits, y.commits) })
	a.gitState.commitsHasMore = ui.NewSignal(false)
	a.gitState.commitFiles = ui.NewSignalFunc([]gitsvc.CommitFile(nil), func(x, y []gitsvc.CommitFile) bool { return slices.Equal(x, y) })
	a.gitState.commitNumstat = ui.NewSignalFunc[map[string]gitsvc.DiffStat](nil, maps.Equal)
	a.gitState.stagedNumstat = ui.NewSignalFunc[map[string]gitsvc.DiffStat](nil, maps.Equal)
	a.gitState.graphCommits = ui.NewSignalFunc([]gitsvc.LogCommit(nil), sameLogCommits)
	a.gitState.graphHasMore = ui.NewSignal(false)
	a.gitState.graphLoading = ui.NewSignal(false)
	a.gitState.graphAllBranches = ui.NewSignal(true)
	a.gitState.graphQuery = ui.NewSignal("")
	a.gitState.graphSel = ui.NewSignal("")
	a.gitState.graphDetail = ui.NewSignal("")
	a.gitState.graphDetailFiles = ui.NewSignalFunc([]gitsvc.CommitFile(nil), func(x, y []gitsvc.CommitFile) bool { return slices.Equal(x, y) })
	a.gitState.graphDetailNumstat = ui.NewSignalFunc[map[string]gitsvc.DiffStat](nil, maps.Equal)
	a.gitState.graphDetailLoading = ui.NewSignal(false)
	a.gitState.graphDetailErr = ui.NewSignal("")
	a.gitState.graphErr = ui.NewSignal("")
	a.gitState.graphSourceMemo = ui.NewMemoFunc(func() commitListModel {
		return buildCommitListModel(a.gitState.graphCommits.Get())
	}, func(x, y commitListModel) bool { return sameLogCommits(x.commits, y.commits) })
	a.gitState.graphMemo = ui.NewMemoFunc(func() commitListModel {
		return filterCommitListModel(a.gitState.graphSourceMemo.Get(), a.gitState.graphQuery.Get())
	}, func(x, y commitListModel) bool { return sameLogCommits(x.commits, y.commits) })
	a.gitState.unstagedNumstat = ui.NewSignalFunc[map[string]gitsvc.DiffStat](nil, maps.Equal)
	a.gitState.hunks = ui.NewSignalFunc([]gitsvc.Hunk(nil), func(x, y []gitsvc.Hunk) bool { return slices.Equal(x, y) })
	a.gitState.submodules = ui.NewSignalFunc([]gitsvc.Submodule(nil), func(x, y []gitsvc.Submodule) bool { return slices.Equal(x, y) })
	a.gitState.submoduleSel = ui.NewSignal("")
	a.gitState.worktrees = ui.NewSignalFunc([]gitsvc.Worktree(nil), func(x, y []gitsvc.Worktree) bool { return slices.Equal(x, y) })
	a.gitState.worktreeSel = ui.NewSignal("")
	a.setSidebarWidth(st.SidebarWidth)
	a.setBottomPanelHeight(st.BottomPanelHeight)
	a.search.rowsMemo = ui.NewMemoFunc(func() []searchRow {
		_ = a.search.foldVer.Get()
		return buildSearchRows(a.search.results.Get(), a.search.collapsed)
	}, func(x, y []searchRow) bool { return slices.Equal(x, y) })
	a.problemRowsMemo = ui.NewMemoFunc(func() []problemRow {
		_ = a.problemsVer.Get() // diagnostics arrived/cleared: recompute
		_ = a.diagCount.Get()
		return buildProblemRows(a.problemGroups())
	}, func(x, y []problemRow) bool { return slices.Equal(x, y) })
	_ = a.problemFilterState() // eagerly init problemFilter/problemFilterMemo on App (lazy fallback covers bare test literals)
	filePickBaseMemo := ui.NewMemoFunc(func() []pickItem {
		_ = a.fileCandsVer.Get()
		_ = a.mruVer.Get()
		return pickItemsFromFiles(a.fileCands, a.mru)
	}, func(a, b []pickItem) bool { return false })
	a.pickerItems = ui.NewMemoFunc(func() []pickItem {
		if a.cmdRecentVer != nil {
			_ = a.cmdRecentVer.Get() // command recents changed: recompute
		}
		_ = a.symVer.Get() // symbols loaded: recompute
		mode, query := pickerModeAndQuery(a.pickerMode.Get(), a.pickerQuery.Get())
		switch mode {
		case "locations":
			return filterPickItems(a.locItems, query)
		case "stash":
			return filterPickItems(a.gitState.stashItems, query)
		case "commands":
			if strings.TrimSpace(query) == "" {
				return pickItemsFromCommandsRecent(a.pickerCommands(), a.settings.CommandRecents)
			}
			return filterPickItems(pickItemsFromCommands(a.pickerCommands()), query)
		case "recent":
			return filterPickItems(pickItemsFromRecents(a.settings.Recent), query)
		case "addproject":
			return filterPickItems(addProjectPickItems(), query)
		case "moveTab":
			g := findEditorGroup(a.layout, a.moveTabGroupID)
			if g == nil {
				return nil
			}
			t, ok := g.findTab(a.moveTabID)
			if !ok {
				return nil
			}
			return filterPickItems(a.moveTabWindowItems(g, t), query)
		case "symbols":
			return filterPickItems(a.symItems, query)
		case "wsSymbols":
			return filterPickItems(a.wsSymItems, query)
		case "codeactions":
			return filterPickItems(a.codeActionItems, query)
		case "line":
			return a.linePickItems(query)
		case "language":
			return filterPickItems(a.languagePickItems(), query)
		default:
			fq, line, col := splitFileQueryLocation(query)
			var items []pickItem
			if strings.TrimSpace(fq) == "" {
				_ = a.fileCandsVer.Get()
				_ = a.mruVer.Get()
				items = pickItemsFromFilesRecent(a.fileCands, a.mru)
			} else {
				items = filterPickItems(filePickBaseMemo.Get(), fq)
			}
			if line > 0 {
				items = slices.Clone(items)
				for i := range items {
					items[i].Line = line
					items[i].Col = col
				}
			}
			return items
		}
	}, func(a, b []pickItem) bool { return slices.Equal(a, b) })
	hub.register(a)
	return a
}

// pickItemsFromFiles builds the files-mode rows: the session's MRU
func pickItemsFromFiles(files, mru []string) []pickItem {
	all := make([]pickItem, 0, len(files)+len(mru))
	seen := make(map[string]bool, len(files))
	add := func(rel string) {
		if rel == "" || seen[rel] {
			return
		}
		seen[rel] = true
		all = append(all, pickItem{ID: rel, Title: rel, Rel: rel, File: true})
	}
	for _, rel := range mru {
		add(rel)
	}
	for _, rel := range files {
		add(rel)
	}
	return all
}

// pickItemsFromFilesRecent is the empty-query order: session MRU files still in the project first (labelled, MRU order), then the rest once.
func pickItemsFromFilesRecent(files, mru []string) []pickItem {
	inProject := make(map[string]bool, len(files))
	for _, rel := range files {
		if rel != "" {
			inProject[rel] = true
		}
	}
	seen := make(map[string]bool, len(files))
	out := make([]pickItem, 0, len(files))
	for _, rel := range mru {
		if rel == "" || seen[rel] || !inProject[rel] {
			continue
		}
		seen[rel] = true
		out = append(out, pickItem{ID: rel, Title: rel, Sub: locales.PickerRecent(), Rel: rel, File: true, RecentGroup: true})
	}
	for _, rel := range files {
		if rel == "" || seen[rel] {
			continue
		}
		seen[rel] = true
		out = append(out, pickItem{ID: rel, Title: rel, Rel: rel, File: true})
	}
	return out
}

// narrowBand bucketizes a window width for the narrow-sidebar Watch:
// 0 = narrow (<900), 1 = hysteresis (900..959), 2 = wide (>=960).
func narrowBand(width int) int {
	switch {
	case width < 900:
		return 0
	case width < 960:
		return 1
	default:
		return 2
	}
}

// narrowSidebarDecision applies the narrow-window auto-hide/restore rule.
func narrowSidebarDecision(width int, wasNarrow, autoHidden, visible bool) (nextVisible, nextAutoHidden bool) {
	switch {
	case width < 900 && !wasNarrow:
		if visible {
			return false, true
		}
		return visible, autoHidden
	case width >= 960 && autoHidden:
		return true, false
	default:
		return visible, autoHidden
	}
}

// applyNarrowSidebar applies narrowSidebarDecision to sidebarVisible without persisting it.
func (a *App) applyNarrowSidebar(width int) {
	visible := a.sidebarVisible.Peek()
	nextVisible, nextAutoHidden := narrowSidebarDecision(width, a.sidebarWasNarrow, a.sidebarAutoHidden, visible)
	a.sidebarWasNarrow = width < 900
	a.sidebarAutoHidden = nextAutoHidden
	if nextVisible != visible {
		a.sidebarVisible.Set(nextVisible)
	}
}

// noteManualSidebar records a manual sidebar toggle: the user's
func (a *App) noteManualSidebar() {
	a.sidebarAutoHidden = false
}

// activateActivityFromBar applies classic activity-bar semantics:
// showing via setSidebarVisible keeps persistence and clears the
// narrow auto-hide mark; re-clicking the active view hides the bar
// but keeps the activity for the next show.
func (a *App) activateActivityFromBar(id string) {
	if !a.sidebarVisible.Peek() {
		a.setSidebarVisible(true)
		a.setActivity(id)
		return
	}
	if a.activity.Peek() == id {
		a.setSidebarVisible(false)
		return
	}
	a.setActivity(id)
}

// gitsvcEmpty builds the initial (no project) git status.
func gitsvcEmpty() *gitsvc.Status {
	return &gitsvc.Status{Files: map[string]gitsvc.FileStatus{}, NotRepo: true}
}

// OpenProjectSoon arranges for t to be opened when the view first runs.
func (a *App) OpenProjectSoon(t transport.Transport) {
	a.pendingRoot = t
	a.pendingRootIntent = intentForTransport(t)
}

// NotifyCrashLogSoon arranges for a leftover crash log (found by main
// before startup) to be toasted once when the first View runs.
func (a *App) NotifyCrashLogSoon(path string) { a.pendingCrashLog = path }

// SetThemeMode overrides the startup theme mode ("system" | "dark" |
// "light"); main uses it for the -theme flag, which outranks
func (a *App) SetThemeMode(mode string) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "system", "dark", "light":
		a.themeMode.Set(strings.ToLower(strings.TrimSpace(mode)))
	}
}

// consumeCrashNotice toasts a pending crash log once and renames it
func (a *App) consumeCrashNotice() {
	p := a.pendingCrashLog
	if p == "" {
		return
	}
	a.pendingCrashLog = ""
	a.postRun(func() {
		openPath := p
		if err := os.Rename(p, p+".seen"); err == nil {
			openPath = p + ".seen"
		}
		a.toastWithAction(locales.ToastCrashedLastRun(p), locales.ToastOpenCrashLog(), func() { a.openExternalAbs(openPath) })
	})
}

// activeDoc returns the focused editor window's active tab doc when it
// holds native focus, else the focused group's active doc, or nil.
func (a *App) activeDoc() *buffers.Doc {
	if ew := a.activeEditorWindow; ew != nil {
		if t := ew.activeTab(); t != nil {
			if t.doc != nil {
				return t.doc
			}
			if a.bufs != nil {
				d, _ := a.bufs.Get(t.rel)
				return d
			}
		}
	}
	g := a.focusedGroupPeek()
	if g == nil || a.bufs == nil {
		return nil
	}
	if t, ok := g.activeTab(); ok {
		d, _ := a.bufs.Get(t.Rel)
		return d
	}
	return nil
}

// uiPost returns the current UI post hook, if the view has mounted.
func (a *App) uiPost() func(func()) {
	a.postMu.RLock()
	defer a.postMu.RUnlock()
	return a.post
}

// postRun runs fn on the UI thread when a post func is known. The hook is
// copied and released before invoking fn so nested postRun calls never
// deadlock. A production app queues callbacks until View mounts; tests
// without a view keep the historical inline fallback.
func (a *App) postRun(fn func()) {
	if post := a.uiPost(); post != nil {
		post(fn)
		return
	}
	if !runningUnderTest() {
		a.postMu.Lock()
		if a.post != nil {
			post := a.post
			a.postMu.Unlock()
			post(fn)
			return
		}
		a.pendingPost = append(a.pendingPost, fn)
		a.postMu.Unlock()
		return
	}
	a.headlessMu.Lock()
	if a.headlessClosed {
		a.headlessMu.Unlock()
		return
	}
	a.headlessWG.Add(1)
	a.headlessMu.Unlock()
	defer a.headlessWG.Done()
	fn()
}

// sshLogf is the transport SSH log sink: routine connection chatter
func (a *App) sshLogf(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	a.postRun(func() {
		low := strings.ToLower(msg)
		for _, k := range []string{"fail", "error", "denied", "mismatch", "refused", "timeout", "timed out"} {
			if strings.Contains(low, k) {
				a.toastRateLimited(msg)
				return
			}
		}
	})
}

// setActivity switches the sidebar view, with the classic side
func (a *App) setActivity(id string) {
	a.activity.Set(id)
	if id != "git" {
		// view dismisses it for good; returning never revives it.
		a.closeCommitStat()
	}
	switch id {
	case "search":
		a.showSearch()
	case "git":
		a.refreshGitSoon()
		a.refreshCommits()
	}
	a.saveSessionSoon()
}
