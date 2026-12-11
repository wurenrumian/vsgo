// Package app is the editor shell: it owns the window's signals and wires
// the services (transport, buffers, LSP, git) to the native UI views.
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
	case ".md", ".markdown":
		return true
	}
	return false
}

// Remote session lifecycle states (T-0025). The empty state means no
// remote session is open (local project or welcome page).
const (
	remoteStateConnecting   = "connecting"
	remoteStateConnected    = "connected"
	remoteStateDisconnected = "disconnected"
	remoteStateReconnecting = "reconnecting"

	// sshKeepAliveSeconds is what the app asks the transport for on
	// real dials. transport.SSHConfig 0 still means "disabled"; only
	// this app layer supplies the production default.
	sshKeepAliveSeconds = 30
)

// App is the whole editor model. All fields that the view shows are
// signals; plain fields below are main-thread-only bookkeeping.
type App struct {
	post        func(func())
	toast       func(string)
	toastAction func(message, label string, action func())
	// Headless bare-test teardown gate (used ONLY when post == nil):
	// prevents bg.Go postRun callbacks from running concurrently with
	// destroyAllBundles during t.Cleanup without deadlocking on nested
	// postRun calls. Production and ui.NewTester always have post != nil.
	headlessMu     sync.Mutex
	headlessClosed bool
	headlessWG     sync.WaitGroup

	proj      *workspace.Project
	bufs      *buffers.Manager
	lspm      *lsp.Manager
	git       *gitsvc.Service
	lspCtx    context.Context
	lspCancel context.CancelFunc
	// watcher is the local-project fsnotify watcher (nil for remote
	// projects and before the first open); warnedLarge remembers
	// which rels already got the large-file toast in this project.
	watcher     *localWatcher
	warnedLarge map[string]bool

	// Project bundles (T-0061, project_bundle.go): every open
	// project is a resident *projectBundle; activeBundle is the one
	// whose services the proj/bufs/git/lspm fields above currently
	// mirror. bundlesVer bumps on create/destroy/activate so the
	// title-bar capsules re-render; projectsOpen is the narrow
	// window's project-list card.
	bundles          []*projectBundle
	activeBundle     *projectBundle
	bundleSeq        int
	bundlesVer       *ui.Signal[int]
	projectsOpen     *ui.Signal[bool]
	seedStubsDone    bool
	startupFrontDone bool

	// pendingRoot is a project transport to open on the first view run
	// (when ui.Current() is available for posting).
	pendingRoot transport.Transport
	// pendingRootIntent classifies pendingRoot (T-0065): explicit
	// launches trust, the Last-restore path restricts. Zero value
	// (restore) is the safe default.
	pendingRootIntent trustIntent

	// pendingFiles are absolute local file paths handed to
	// OpenLaunchPaths before the first View; consumed right after
	// pendingRoot there (instance.go). Nil once consumed.
	pendingFiles []string

	// pendingCrashLog is a crash-log path main found at startup
	// (main.go scans app.CrashLogDir before New); restoreLastProject
	// toasts it once on the first View and renames it ".seen".
	pendingCrashLog string

	hasProject   *ui.Signal[bool]
	projectName  *ui.Signal[string]
	treeSel      *ui.Signal[string]
	treeOpen     *ui.Set[string]
	rootsVersion *ui.Signal[int]
	tabs         *ui.Signal[[]*buffers.Doc]
	activeRel    *ui.Signal[string]
	// Split panes (T-0022, batch25 W1): left pane keeps activeRel,
	// right pane is pane2Rel; paneFocus (0 left / 1 right) routes
	// tab clicks, opens and jumps. splitPct is ui.SplitPercent's
	// unit (first pane percent). Invariant: activeRel != pane2Rel
	// when both non-empty (one Doc.State cannot mount twice — the
	// framework State embeds a single editor; see split.go).
	pane2Rel        *ui.Signal[string]
	paneFocus       *ui.Signal[int]
	splitOpen       *ui.Signal[bool]
	splitPct        *ui.Signal[float32]
	leftPreviewRel  *ui.Signal[string]
	rightPreviewRel *ui.Signal[string]
	mdPreviewTabs   *ui.Signal[[]string]
	winSize         ui.Reader[ui.Size]
	diagCount       *ui.Signal[int]
	// Problems panel (problems.go): visibility, a version bumped on
	// every diagnostics recount (so the panel re-reads buffer docs),
	// the list selection, and the flattened grouped rows memo.
	showProblems      *ui.Signal[bool]
	problemsVer       *ui.Signal[int]
	problemSel        *ui.Signal[string]
	problemRowsMemo   *ui.Memo[[]problemRow]
	problemFilter     *ui.Signal[string]
	problemFilterMemo *ui.Memo[[]problemRow]
	// Document-symbol cache for the breadcrumb symbol segments
	// (T-0063): rel -> flattened outline (Depth carries the nesting),
	// fetched once per doc activation via bg and mirrored per bundle
	// like wired/pendingGoto. docSymsVer bumps on every load so the
	// breadcrumb strip re-renders.
	docSyms          map[string][]lsp.Symbol
	docSymsRequested map[string]bool
	docSymsVer       *ui.Signal[int]
	// langOverrides is rel -> LSP languageID picked by the user
	// (T-0037 余项), mirrored per bundle and persisted in the
	// session's Languages. Absent rel = auto-detect by extension.
	langOverrides map[string]string
	// langTargetRel is the file the "language" picker mode acts on.
	langTargetRel string
	// Errors panel (errors.go): visibility and the recorded-failure
	// history (capped at maxErrorEntries, oldest dropped).
	showErrors   *ui.Signal[bool]
	errorEntries *ui.Signal[[]errorEntry]
	errorSeq     int
	serverText   *ui.Signal[string]
	// lspStates is the last OnServerState per spec name ("running" /
	// "failed"), fed by the manager's own callbacks; the status bar
	// derives the active document's language-server state from it.
	// Separate from serverText, which SSH status also writes, so a
	// per-language reading can never be a leftover SSH line.
	lspStates *ui.Signal[map[string]string]
	// Remote SSH session (T-0025). remoteHost is the persistent
	// "user@host" identity (user-typed alias/host), deliberately
	// separate from serverText so LSP status can never hide it;
	// remoteState drives the status-bar chip and the disconnect
	// banner. remoteCfg is the passwordless reconnect profile
	// (password never leaves the SSH panel signal / the in-flight
	// dial), remoteLabel the host as originally typed.
	remoteHost        *ui.Signal[string]
	remoteState       *ui.Signal[string]
	remoteCfg         transport.SSHConfig
	remoteLabel       string
	remoteHadPassword bool
	// dialTransport is the SSH dial seam: tests inject a fake,
	// production leaves it nil so transport.NewSSH is used.
	dialTransport func(transport.SSHConfig) (transport.Transport, error)
	// dialTransportCtx, when set, replaces dialTransport for
	// cancellable dials (the SSH panel's Connect/Cancel): it receives
	// the attempt context so a fake (or the real dial) can abort.
	dialTransportCtx func(context.Context, transport.SSHConfig) (transport.Transport, error)
	// reconnectBackoff, when set, replaces the automatic-reconnect
	// ladder (tests shrink the delays); nil uses
	// autoReconnectDelayForAttempt.
	reconnectBackoff func(attempt int) time.Duration
	// pickIdentityFile, when set, replaces the native file dialog in
	// the SSH panel (tests); nil uses mygo.Dialog.Open (files).
	pickIdentityFile func() (string, bool)
	// saveAsDialog, when set, replaces the native save dialog in
	// saveAs (tests); it receives the initial absolute path hint
	// and returns the chosen absolute path ("" = canceled).
	saveAsDialog func(initialAbs string) (string, bool)
	// confirmDialog, when set, replaces confirmAction's native
	// message dialog (tests drive Close Remote's dirty confirm).
	confirmDialog func(message, okLabel string) bool
	// saveConflictDialog, when set, replaces the save-time
	// external-change confirm (A3/T-0080, tests); it receives the
	// message and returns a saveConflict* button index
	// (saveConflictCancel for anything else).
	saveConflictDialog func(message string) int
	quitWired          bool // window OnClose quit-confirm registration done (View)
	sidebarW           *ui.Signal[float32]
	bottomPanelH       *ui.Signal[float32]
	// Bottom-panel grip pill drag state (view.go): on the
	// App so it survives re-renders mid-drag.
	gripDragOn     bool
	gripStartY     float32
	gripStartH     float32
	gripSideOn     bool
	gripSideStartX float32
	gripSideStartW float32

	wired         map[string]bool
	pendingGoto   map[string]editor.Pos
	pendingScroll map[string]int // first visible line (0-based) pending editor mount, restored with pendingGoto
	diffState     *editor.DiffState
	backStack     []jumpEntry
	fwdStack      []jumpEntry
	// closedStack is the reopen-closed-editor stack (T-0040):
	// plain App-level state (no signal — nothing renders it, no
	// bundle mirror, not persisted). CloseDoc pushes user-closed
	// rels; openProject/parkBundle clear it on switch.
	closedStack []string

	// VS Code-style activity bar view: "explorer" | "search" | "git".
	activity *ui.Signal[string]

	// themeMode selects the classic theme: "system" (default, follows
	// the OS appearance live) | "dark" | "light" forced. VSGO_THEME
	// seeds it; the activity-bar button cycles it.
	themeMode *ui.Signal[string]

	// Search and Source Control view state (T-0064①, types above).
	search   *searchState
	gitState *gitState

	// treeRootOpen folds the Explorer's whole project subtree (the
	// chevron beside the project name).
	treeRootOpen *ui.Signal[bool]

	// SSH connect panel state (password lives only in this signal and is
	// cleared after a connect attempt; it is never persisted).
	sshOpen *ui.Signal[bool]
	sshHost *ui.Signal[string]
	sshUser *ui.Signal[string]
	sshPort *ui.Signal[string]
	sshKey  *ui.Signal[string]
	sshPass *ui.Signal[string]
	sshRoot *ui.Signal[string]
	// sshImportedHosts is the live ~/.ssh/config alias list shown in
	// the panel (sshpanel.go): refreshed every time the panel opens,
	// never persisted.
	sshImportedHosts *ui.Signal[[]transport.SSHConfigHostEntry]
	// sshPanelForm selects the two panel states (T-0052): true =
	// manual form, false = saved-hosts list (Recent hosts + OpenSSH
	// config). Reset on every panel open in refreshSSHImportedHosts:
	// list when saved hosts exist, form otherwise. Defaults to form
	// so a panel opened without the watch firing still lands usable.
	sshPanelForm *ui.Signal[bool]
	// Host-key trust prompt state (sshpanel.go): at most one is set.
	sshTrustUnknown  *ui.Signal[*transport.UnknownHostKeyError]
	sshTrustMismatch *ui.Signal[*transport.HostKeyMismatchError]
	// sshPendingCfg/Host retain the last panel dial (including the
	// password copy, after the password signal itself is cleared) so
	// Trust & Remember / Replace & Trust can retry it verbatim.
	sshPendingCfg  transport.SSHConfig
	sshPendingHost string // user-typed host/alias, kept for the recent-project profile
	// Connecting/cancel state (sshpanel.go): sshConnecting disables
	// Connect and shows Cancel; sshDialCancel aborts the in-flight
	// dial; sshDialGen invalidates a stale completion.
	sshConnecting *ui.Signal[bool]
	sshDialCancel context.CancelFunc
	sshDialGen    int
	// dialSeq/dialInflight: single-flight handled dials (T-0072).
	// Every dialSSHHandled call takes the next seq (the newest user
	// intent) and joins the in-flight dial for its connection
	// identity instead of dialing again. At landing only the
	// seq == dialSeq waiter runs its callback; the others are
	// superseded intents and are dropped (their transport is
	// closed when no current waiter claims it). dialPanelSSH and
	// clearRemoteProject bump dialSeq so a panel connect / Close
	// Remote supersedes handled dials too. UI thread only.
	dialSeq          int
	dialInflight     map[string]*sshDialCall
	remoteBaseBudget time.Duration // 0 = defaultRemoteBaseSyncBudget; test seam
	// Remote-folder browser (sshpanel.go): sshBrowse is the shared
	// browser state (dirBrowserState, remote_open.go); the transport
	// is host-specific — a temporary dial kept only while browsing,
	// closed on panel close / formal connect / re-browse.
	sshBrowse          *dirBrowserState
	sshBrowseTransport transport.Transport
	// Remote folder browser (remote_open.go): remoteBrowse is the
	// same shared browser state over the LIVE project transport (no
	// temporary connection, unlike sshBrowse above). Selecting a
	// folder switches the single window to that root by redialing.
	// remoteBrowseAbs is the optional absolute-path override input,
	// remote-only, so it stays on App.
	remoteBrowse    *dirBrowserState
	remoteBrowseAbs *ui.Signal[string]
	// Test seams: empty means the real ~/.ssh paths.
	sshConfigPath     string
	sshKnownHostsPath string

	// Generic prompt panel (fileops.go): new file/folder, rename.
	promptOpen  *ui.Signal[bool]
	promptTitle *ui.Signal[string]
	promptInput *ui.Signal[string]
	promptDone  func(string)

	// Rename (F2) inline panel state.
	renameOpen  *ui.Signal[bool]
	renameInput *ui.Signal[string]
	renameDoc   *buffers.Doc
	renameOff   int

	// Picker (Ctrl+P files, Ctrl+Shift+P commands, locations).
	pickerOpen  *ui.Signal[bool]
	pickerQuery *ui.Signal[string]
	pickerMode  *ui.Signal[string] // "files" | "commands" | "locations" | "symbols" | "line" | "recent"
	pickerSel   *ui.Signal[string] // chosen row's ID (List Select)
	pickerItems *ui.Memo[[]pickItem]
	keybinds    []resolvedKeybinding // keybindings.json rows applied in View
	// B2 keybinding model snapshot (last successfully parsed
	// keybindings.json) and its counters for the B3 settings UI.
	// kbRegistered is the previous round's app single-chord rows,
	// kept so reloadKeybindings can tombstone every old chord.
	kbModel                     keybindingModel
	kbRegistered                []resolvedKeybinding
	keybindingUnrecognizedCount int
	keybindingAppTwoCount       int
	keybindingEditorCount       int
	kbReloadVer                 *ui.Signal[int]
	kbWatchWired                bool
	fileCands                   []string
	fileCandsVer                *ui.Signal[int]
	locItems                    []pickItem
	// File MRU (most recently opened first), in memory for this
	// session: the files picker lists them before the rest.
	mru    []string
	mruVer *ui.Signal[int]
	// Symbols mode ("@") of the picker: the active document's outline,
	// loaded on demand. symbolSource is a test seam over the LSP.
	symItems []pickItem
	symVer   *ui.Signal[int]
	// Picker loading state: set while file/symbol candidates are in
	// flight, so "no candidates yet" reads as Loading… not empty.
	pickerLoading     *ui.Signal[bool]
	pickerLoadGen     int
	pickerFilesCancel context.CancelFunc
	symbolSource      func(context.Context, string) ([]lsp.Symbol, error)
	pickerInputEl     ui.Element
	editorEl          ui.Element
	editorEl2         ui.Element

	// Settings panel (settings_ui.go): Ctrl+, overlay with a search
	// field and reset rows.
	settingsOpen    *ui.Signal[bool]
	settingsQuery   *ui.Signal[string]
	settingsInputEl ui.Element
	// Keyboard Shortcuts page (keybindings_ui.go, B3): overlay state,
	// search query, and the per-command recorder signals. Recorder
	// signals are invariant-zero between recordings: the field shows
	// the effective chord as its Placeholder, and a captured chord
	// appears as a non-zero value exactly once, at recording stop.
	kbPageOpen    *ui.Signal[bool]
	kbPageQuery   *ui.Signal[string]
	kbPageInputEl ui.Element
	kbRecordingID *ui.Signal[string]
	kbRecSigs     map[string]*ui.Signal[ui.KeyShortcut]
	// sidebarVisible folds the sidebar away (activity bar stays), a
	// window-level user preference persisted as SidebarHidden.
	sidebarVisible *ui.Signal[bool]
	// Narrow-window runtime bookkeeping (T-0030): sidebarAutoHidden
	// marks a sidebar the narrow rule hid; it is never persisted to
	// settings.SidebarHidden. sidebarWasNarrow records that the last
	// width evaluation was inside the narrow band, so staying narrow
	// after a manual toggle does not re-hide until the next entry.
	sidebarAutoHidden bool
	sidebarWasNarrow  bool

	// Toast rate limiting: the same message at most once per 30s.
	toastLastMsg string
	toastLastAt  time.Time
	// Command registry cache (commands.go): built once per App on
	// first commandList() call; definitions capture a and never change.
	cmdCache []Command
	cmdByID  map[string]Command
	// saveChainInFlight marks docs with an async save chain running
	// (organize-imports/fix-all/format on save); a second saveDoc for
	// such a doc merges into the running chain (its final plain save
	// snapshots the then-current buffer). UI-thread only.
	saveChainInFlight map[*buffers.Doc]bool

	// Persistence (settings.go): loaded in New, saved on changes.
	settings     Settings
	settingsFile string
	settingsMod  time.Time // mtime recorded at load/save (external-change check)
	saveTimer    *bg.Timer
	// settingsMergeMu serializes merge saves (settings_merge.go)
	// against snapshot updates; it is held across the whole
	// read-splice-write cycle of one save.
	settingsMergeMu   sync.Mutex
	settingsSnapPrefs map[string]json.RawMessage
	settingsSnapState map[string]json.RawMessage
	// settingsWatchStop stops the fsnotify watcher on the user
	// settings file (settings_watch.go); nil when not watching.
	settingsWatchStop func()
	// settingsHash is the self-write suppression record for the
	// settings watcher (settings_watch.go); nil until it starts.
	settingsHash *settingsHashState
	// LSP configuration snapshot (lsp_configuration.go): background
	// LSP goroutines answer workspace/configuration off-UI-thread, so
	// they must never read a.settings (UI-thread maps) directly. The
	// UI thread refreshes this immutable decoded snapshot (and
	// settingsUserRaw, its raw twin) under settingsUserRawMu whenever
	// settings change; lspLastPrefsHash is the last Prefs hash servers
	// were notified about (same lock), so State-only saves stay quiet.
	settingsUserRawMu sync.RWMutex
	settingsUserRaw   map[string]json.RawMessage
	lspUserConfig     map[string]any
	lspLastPrefsHash  [32]byte
	lspBundleSnaps    map[*projectBundle]*lspBundleSnapshot
	restoredLast      bool
	projectKey        string // settings session key of the current project
	previewRel        string // rel of the transient (preview) tab, "" for none
	// lastPressRel/lastPressAt record the previous file-row/tab press
	// for the app-layer double-press pin gesture (presspin.go,
	// batch30 W1): a second press inside pressPinWindow pins the
	// pressed row's file at that press, independent of the
	// framework's Clicks count.
	lastPressRel string
	lastPressAt  time.Time
	// folder is the current project's .vsgo/settings.json subset (read
	// through the project Transport on open); reset per project.
	folder folderPrefs
	// viewCtx is the window context, captured by View so project
	// changes can re-apply the theme outside a View build (folders can
	// override the theme mode).
	viewCtx *ui.Context

	// Editor views (T-0022/T-0017): Markdown preview toggle, the
	// decoded-image cache (keyed by rel+size+modtime), a version bump
	// when an image reloads externally, the live tree element (for
	// Reveal scrolling), and the guard that stops Reveal's tree
	// selection from re-opening the active file as a preview.
	mdPreview    *ui.Signal[bool]
	imageVer     *ui.Signal[int]
	imageCache   map[imageCacheKey]imageCacheEntry
	mermaidCache map[string]mermaidCacheEntry
	baseFlightMu sync.Mutex
	baseInFlight map[baseFlightKey]bool
	treeEl       *ui.TreeElement[workspace.Node, string]
	revealGuard  bool
	// Per-instance registries formerly keyed by *App in package-level
	// sync.Maps (appicon.go / settings_ui.go, T-0050 A4 tranche 1):
	// fields now, so a second App in the same process shares no
	// mutable state and a closed window's App is not retained by a
	// global registry forever. Lazy-initialized by their accessors
	// (App literals in tests bypass New).
	appIconSig     *ui.Signal[string]
	panelSt        *settingsPanelState
	orchestrator   *windowOrchestrator
	skeletonWindow bool
}

func New() *App {
	settingsFile := settingsPath()
	st := loadSettings(settingsFile)
	themeMode := st.ThemeMode
	switch strings.ToLower(strings.TrimSpace(os.Getenv("VSGO_THEME"))) {
	case "dark", "light", "system":
		themeMode = strings.ToLower(strings.TrimSpace(os.Getenv("VSGO_THEME")))
	}
	a := &App{
		settings:        st,
		settingsFile:    settingsFile,
		themeMode:       ui.NewSignal(themeMode),
		hasProject:      ui.NewSignal(false),
		treeSel:         ui.NewSignal(""),
		treeOpen:        ui.NewSet[string](),
		projectName:     ui.NewSignal(""),
		rootsVersion:    ui.NewSignal(0),
		tabs:            ui.NewSignalFunc([]*buffers.Doc(nil), func(a, b []*buffers.Doc) bool { return slices.Equal(a, b) }),
		activeRel:       ui.NewSignal(""),
		pane2Rel:        ui.NewSignal(""),
		paneFocus:       ui.NewSignal(0),
		splitOpen:       ui.NewSignal(false),
		splitPct:        ui.NewSignal[float32](50),
		leftPreviewRel:  ui.NewSignal(""),
		rightPreviewRel: ui.NewSignal(""),
		mdPreviewTabs:   ui.NewSignalFunc([]string(nil), func(a, b []string) bool { return slices.Equal(a, b) }),
		diagCount:       ui.NewSignal(0),
		showProblems:    ui.NewSignal(false),
		problemsVer:     ui.NewSignal(0),
		problemSel:      ui.NewSignal(""),
		showErrors:      ui.NewSignal(false),
		errorEntries:    ui.NewSignalFunc([]errorEntry(nil), func(x, y []errorEntry) bool { return slices.Equal(x, y) }),
		serverText:      ui.NewSignal(""),
		lspStates:       ui.NewSignalFunc[map[string]string](nil, maps.Equal),
		remoteHost:      ui.NewSignal(""),
		remoteState:     ui.NewSignal(""),
		sidebarW:        ui.NewSignal[float32](sidebarDefaultWidth),
		bottomPanelH:    ui.NewSignal[float32](bottomPanelDefaultHeight),
		wired:           map[string]bool{},
		pendingGoto:     map[string]editor.Pos{},
		pendingScroll:   map[string]int{},
		activity:        ui.NewSignal("explorer"),
		sshOpen:         ui.NewSignal(false),
		sshHost:         ui.NewSignal(""),
		sshUser:         ui.NewSignal(""),
		sshPort:         ui.NewSignal(""), // empty = unset so an ssh_config Port can fill it; transport defaults 0 to 22
		sshKey:          ui.NewSignal(""),
		sshPass:         ui.NewSignal(""),
		sshRoot:         ui.NewSignal("."),
		treeRootOpen:    ui.NewSignal(true),
		promptOpen:      ui.NewSignal(false),
		promptTitle:     ui.NewSignal(""),
		promptInput:     ui.NewSignal(""),
		renameOpen:      ui.NewSignal(false),
		renameInput:     ui.NewSignal(""),
		pickerOpen:      ui.NewSignal(false),
		pickerQuery:     ui.NewSignal(""),
		pickerMode:      ui.NewSignal("files"),
		pickerSel:       ui.NewSignal(""),
		bundlesVer:      ui.NewSignal(0),
		projectsOpen:    ui.NewSignal(false),
		fileCandsVer:    ui.NewSignal(0),
		kbReloadVer:     ui.NewSignal(0),
		settingsOpen:    ui.NewSignal(false),
		settingsQuery:   ui.NewSignal(""),
		kbPageOpen:      ui.NewSignal(false),
		kbPageQuery:     ui.NewSignal(""),
		kbRecordingID:   ui.NewSignal(""),
		kbRecSigs:       map[string]*ui.Signal[ui.KeyShortcut]{},
		sidebarVisible:  ui.NewSignal(!st.SidebarHidden),
		mruVer:          ui.NewSignal(0),
		symVer:          ui.NewSignal(0),
		docSymsVer:      ui.NewSignal(0),
		mdPreview:       ui.NewSignal(false),
		imageVer:        ui.NewSignal(0),
		imageCache:      map[imageCacheKey]imageCacheEntry{},
		pickerLoading:   ui.NewSignal(false),
	}
	// Search/SCM sub-state (T-0064①): constructed here, with the
	// other post-literal signals, from the same constructors the
	// App literal carried before the move.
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
	}
	a.gitState = &gitState{
		status:      ui.NewSignal(gitsvcEmpty()),
		sel:         ui.NewSignal(""),
		busy:        ui.NewSignal(""),
		branchPanel: ui.NewSignal(false),
		branchSel:   ui.NewSignal(""),
		commitStat:  ui.NewSignal(""),
		commitDiff:  ui.NewSignal(""),
		commitSel:   ui.NewSignal(""),
		msg:         ui.NewSignal(""),
		diffRel:     ui.NewSignal(""),
		blameOpen:   ui.NewSignal(false),
		blameRel:    ui.NewSignal(""),
		blameLines:  ui.NewSignalFunc([]gitsvc.BlameLine(nil), func(x, y []gitsvc.BlameLine) bool { return slices.Equal(x, y) }),
		blameErr:    ui.NewSignal(""),
		blameDirty:  ui.NewSignal(false),
		blameSel:    ui.NewSignal(""),
	}
	a.settingsMod = settingsFileModTime(settingsFile)
	a.captureSyncSnapshot(st)  // merge-layer sync point 1: initial load (settings_merge.go)
	a.refreshLSPUserSnapshot() // LSP config snapshot + initial Prefs hash (lsp_configuration.go)
	a.startSettingsWatch()
	// Multi-window orchestrator (T-0050 A4 tranche 1,
	// window_orchestrator.go): one per App, created here so every
	// View's wireQuitConfirm takes the orchestrator path and the
	// wired-window set stays the single registration point.
	// Entries register lazily (AttachWindow / openNewWindow).
	a.orchestrator = newWindowOrchestrator()
	// Host-key trust prompt signals (assigned here, not in the literal
	// above, to keep its alignment group untouched): nil until a
	// panel dial fails closed with an unknown/changed host key.
	a.sshTrustUnknown = ui.NewSignal[*transport.UnknownHostKeyError](nil)
	a.sshTrustMismatch = ui.NewSignal[*transport.HostKeyMismatchError](nil)
	a.sshConnecting = ui.NewSignal(false)
	a.sshPanelForm = ui.NewSignal(true) // T-0052: form until the open-time reset proves saved hosts exist
	a.sshBrowse = newDirBrowserState()
	a.remoteBrowse = newDirBrowserState()
	a.remoteBrowseAbs = ui.NewSignal("")
	a.sshImportedHosts = ui.NewSignalFunc([]transport.SSHConfigHostEntry(nil), func(a, b []transport.SSHConfigHostEntry) bool { return slices.Equal(a, b) })
	a.gitState.branches = ui.NewSignalFunc([]gitsvc.Branch(nil), func(x, y []gitsvc.Branch) bool { return slices.Equal(x, y) })
	a.gitState.commits = ui.NewSignalFunc([]gitsvc.LogCommit(nil), func(x, y []gitsvc.LogCommit) bool { return slices.Equal(x, y) })
	a.gitState.commitFiles = ui.NewSignalFunc([]gitsvc.CommitFile(nil), func(x, y []gitsvc.CommitFile) bool { return slices.Equal(x, y) })
	a.gitState.hunks = ui.NewSignalFunc([]gitsvc.Hunk(nil), func(x, y []gitsvc.Hunk) bool { return slices.Equal(x, y) })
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
	a.pickerItems = ui.NewMemoFunc(func() []pickItem {
		_ = a.fileCandsVer.Get() // candidates arrived: recompute
		_ = a.mruVer.Get()       // recent files reordered: recompute
		_ = a.symVer.Get()       // symbols loaded: recompute
		mode, query := pickerModeAndQuery(a.pickerMode.Get(), a.pickerQuery.Get())
		switch mode {
		case "locations":
			return filterPickItems(a.locItems, query)
		case "stash":
			return filterPickItems(a.gitState.stashItems, query)
		case "commands":
			return filterPickItems(pickItemsFromCommands(a.commandList()), query)
		case "recent":
			return filterPickItems(pickItemsFromRecents(a.settings.Recent), query)
		case "addproject":
			return filterPickItems(addProjectPickItems(), query)
		case "symbols":
			return filterPickItems(a.symItems, query)
		case "line":
			return a.linePickItems(query)
		case "language":
			return filterPickItems(a.languagePickItems(), query)
		default:
			return filterPickItems(pickItemsFromFiles(a.fileCands, a.mru), query)
		}
	}, func(a, b []pickItem) bool { return slices.Equal(a, b) })
	return a
}

// pickItemsFromFiles builds the files-mode rows: the session's MRU
// files first (in recency order), then the rest in their given order,
// without duplicates.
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

// narrowBand bucketizes a window width for the narrow-sidebar Watch:
// 0 = narrow (<900), 1 = hysteresis (900..959), 2 = wide (>=960).
// Watching the band (not the pixel width) keeps resizes from firing
// the decision on every pixel.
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

// narrowSidebarDecision is the narrow-window rule (hard-coded, T-0030):
//
//   - Entering narrow (<900) with the sidebar visible hides it and
//     marks autoHidden.
//   - Staying narrow never re-hides: a manual toggle (which clears
//     autoHidden) sticks until the next entry into narrow.
//   - Reaching wide (>=960) with autoHidden set restores the sidebar
//     and clears the mark.
//   - The 900..959 hysteresis band changes nothing.
//
// wasNarrow is whether the previous evaluation was already narrow.
// It is a pure function of (width, wasNarrow, autoHidden, visible).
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

// applyNarrowSidebar folds the decision for a new window width into
// sidebarVisible. Runs from the width Watch in View (writing signals
// there is legal); it deliberately does not persist SidebarHidden, so
// a persisted visible preference survives an auto-hide.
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
// choice kills any pending auto-restore, and (via sidebarWasNarrow
// staying set while narrow) suppresses re-hiding until the next
// entry into narrow.
func (a *App) noteManualSidebar() {
	a.sidebarAutoHidden = false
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
// VSGO_THEME (already applied by New). Invalid values are ignored,
// leaving New's env/settings resolution in force. Call before View.
func (a *App) SetThemeMode(mode string) {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "system", "dark", "light":
		a.themeMode.Set(strings.ToLower(strings.TrimSpace(mode)))
	}
}

// consumeCrashNotice toasts a pending crash log once and renames it
// "<name>.seen" so the next launch does not repeat the notice. Both
// the toast (initially often nil) and the rename are best-effort: a
// lost rename only re-toasts next launch, never breaks startup.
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
		a.toastWithAction("vsgo crashed last run; crash log: "+p, "Open Crash Log", func() { a.openExternalAbs(openPath) })
	})
}

// activeDoc returns the focused pane's effective doc (its Markdown
// preview source when a preview tab is shown there), or nil. For
// handlers. Single-pane behavior is unchanged (left pane).
func (a *App) activeDoc() *buffers.Doc {
	return a.docForPanePeek(a.focusedPanePeek())
}

// postRun runs fn on the UI thread when a post func is known.
// In bare headless tests (post == nil), headlessMu/headlessWG gate
// inline execution against destroyAllBundles teardown; headlessMu is
// released before invoking fn so nested postRun calls never deadlock.
func (a *App) postRun(fn func()) {
	if a.post != nil {
		a.post(fn)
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
// (auth method picked, fallbacks that succeeded) stays silent; only
// failure-flavored lines become (rate-limited) toasts.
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
// effects: search pops up focused (seeded from the selection), the
// source-control view refreshes, and the session remembers the view.
func (a *App) setActivity(id string) {
	a.activity.Set(id)
	if id != "git" {
		// The commit card is SCM-only (T-0042): leaving the git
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
