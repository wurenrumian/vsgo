// Package app is the editor shell: it owns the window's signals and wires
// the services (transport, buffers, LSP, git) to the native UI views.
package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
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

// imageCacheEntry is one decoded picture-preview source.
type imageCacheEntry struct {
	src ui.ImageSource
}

// imageCacheKey scopes a decoded image to one project and one exact
// byte version: two projects serving the same rel (logo.png) never
// collide, and an external edit (new bytes) decodes afresh.
type imageCacheKey struct {
	projKey string
	rel     string
	hash    [32]byte
}

// maxDecodedImages bounds decoded preview bitmaps kept alive for the
// session; past it an arbitrary entry is evicted.
const maxDecodedImages = 32

// imageSourceFor decodes (once per imported bytes version) the picture
// in d.ImageData: ui.DecodeImage covers PNG/JPEG/GIF bitmaps and SVG
// from bytes — the same Transport path for local and remote projects.
// nil means the framework cannot decode this format (e.g. WebP/BMP);
// the view then shows an unsupported placeholder instead of failing.
func (a *App) imageSourceFor(d *buffers.Doc) ui.ImageSource {
	if d == nil || !d.IsImage {
		return nil
	}
	pk := a.projectKey
	if pk == "" && a.activeBundle != nil {
		pk = a.activeBundle.key
	}
	key := imageCacheKey{projKey: pk, rel: d.Rel, hash: sha256.Sum256(d.ImageData)}
	if a.imageCache == nil {
		a.imageCache = map[imageCacheKey]imageCacheEntry{}
	}
	if e, ok := a.imageCache[key]; ok {
		return e.src
	}
	src, _ := ui.DecodeImage(d.ImageData)
	if len(a.imageCache) >= maxDecodedImages {
		for k := range a.imageCache {
			delete(a.imageCache, k)
			break
		}
	}
	a.imageCache[key] = imageCacheEntry{src: src}
	return src
}

// evictImageCacheRel drops every decoded variant of rel (doc close):
// preview bitmaps must not outlive their tab or leak across projects.
func (a *App) evictImageCacheRel(rel string) {
	for k := range a.imageCache {
		if k.rel == rel {
			delete(a.imageCache, k)
		}
	}
}

// notifyTabs repaints tab chips after an in-place doc mutation
// (Transient pin, Conflict flip). tabs.Set with an equal slice is
// suppressed by the signal equality, so in-place changes go through
// Notify, which wakes exactly the readers of the same value.
func (a *App) notifyTabs() {
	if a.tabs != nil {
		a.tabs.Notify()
	}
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

// searchState is the Search view's state (T-0064①): query/options,
// results and its selection, the request generation that drops
// stale results, the debounce timer, and the results-list fold
// state. Constructed once in New alongside the signal literals it
// replaced on App.
type searchState struct {
	query     *ui.Signal[string]
	results   *ui.Signal[[]searchHit]
	sel       *ui.Signal[string]
	ran       *ui.Signal[bool]
	running   *ui.Signal[bool]
	matchCase *ui.Signal[bool]
	word      *ui.Signal[bool]
	regex     *ui.Signal[bool]
	replace   *ui.Signal[string]
	// gen bumps on every scheduled/new search; a result whose
	// generation is no longer current is dropped.
	gen int
	// include/exclude glob filters (comma-separated, rg -g semantics).
	include *ui.Signal[string]
	exclude *ui.Signal[string]
	capped  *ui.Signal[bool]
	timer   *bg.Timer
	focus   bool // plain: consume on next searchView build
	inputEl ui.Element
	// listEl is the results list, focused by Down from the query.
	listEl    ui.Element
	collapsed map[string]bool
	// cancel cancels the in-flight rg subprocess (runSearch); set on
	// the UI thread, called from the UI thread when superseded.
	cancel   context.CancelFunc
	foldVer  *ui.Signal[int]
	rowsMemo *ui.Memo[[]searchRow]
}

// gitState is the Source Control (git view) state (T-0064①): repo
// status, change/branch/commit selections, the commit summary card
// and standalone commit diff, per-file hunks, the commit-message
// input, the HEAD-diff view rel, the Blame panel (including its
// trailing-inlay mirror), and the stash picker's rows/action. The
// gitsvc.Service itself stays App.git; this holds only UI state.
// Conflict groups are not stored: gitview.go derives them from
// status on every render.
type gitState struct {
	status      *ui.Signal[*gitsvc.Status]
	sel         *ui.Signal[string]
	busy        *ui.Signal[string]
	branches    *ui.Signal[[]gitsvc.Branch]
	branchPanel *ui.Signal[bool]
	branchSel   *ui.Signal[string]
	commits     *ui.Signal[[]gitsvc.LogCommit]
	commitSel   *ui.Signal[string]
	commitStat  *ui.Signal[string]
	// commitStatProject is the projectKey the open commitStat card
	// belongs to ("" = none); commitStatGen invalidates an in-flight
	// showCommitStat fetch when the card is closed, the activity
	// view leaves git, or the project switches. UI-thread only.
	commitStatProject string
	commitStatGen     int
	commitFiles       *ui.Signal[[]gitsvc.CommitFile]
	commitDiff        *ui.Signal[string]
	// hunks is the selected SCM file's unstaged hunks (nil/empty
	// hides the Hunks section).
	hunks *ui.Signal[[]gitsvc.Hunk]
	// msg is the Source Control commit-message input.
	msg *ui.Signal[string]
	// timer is the periodic git-status refresh heartbeat.
	timer *bg.Timer
	// diffRel is the rel shown in the HEAD DiffView ("" = closed).
	diffRel *ui.Signal[string]
	// Blame panel: visibility, the file whose committed lines are
	// shown, its blame rows (nil while loading or on error), the
	// fetch error text ("" = none), whether the file had unsaved
	// changes when blame ran, and the list selection.
	blameOpen  *ui.Signal[bool]
	blameRel   *ui.Signal[string]
	blameLines *ui.Signal[[]gitsvc.BlameLine]
	blameErr   *ui.Signal[string]
	blameDirty *ui.Signal[bool]
	blameSel   *ui.Signal[string]
	// Blame trailing inlays (T-0063): the rel they were set on and a
	// mirror of the last SetInlays argument. The framework's State
	// exposes no inlay getter, so lifecycle decisions (edit-clear,
	// panel-close clear) and tests read this mirror; the State copy
	// itself rides the Doc, so it survives a bundle park.
	blameInlayRel string
	blameInlays   []editor.Inlay
	// blameGen invalidates an in-flight blame fetch when a newer
	// blameFile supersedes it (UI-thread only), so a slower older
	// response can never overwrite the newer target's rows.
	blameGen int
	// dirtyDirs cache (dirty-dir index): dir -> highest-priority
	// badge byte for the status snapshot dirtySt, built once per
	// snapshot so Explorer rows are O(1) lookups instead of a scan
	// of every dirty file per row.
	dirtySt   *gitsvc.Status
	dirtyDirs map[string]byte
	// Stash picker ("stash" mode): rows and entries in
	// `git stash list` order, plus the action the chosen entry runs.
	stashItems   []pickItem
	stashEntries []gitsvc.StashEntry
	stashPick    func(gitsvc.StashEntry)
}

// App is the whole editor model. All fields that the view shows are
// signals; plain fields below are main-thread-only bookkeeping.
type App struct {
	post  func(func())
	toast func(string)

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
	showProblems    *ui.Signal[bool]
	problemsVer     *ui.Signal[int]
	problemSel      *ui.Signal[string]
	problemRowsMemo *ui.Memo[[]problemRow]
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
	pickerLoading *ui.Signal[bool]
	pickerLoadGen int
	symbolSource  func(context.Context, string) ([]lsp.Symbol, error)
	pickerInputEl ui.Element
	editorEl      ui.Element
	editorEl2     ui.Element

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
		a.toastMsg("vsgo crashed last run; crash log: " + p)
		_ = os.Rename(p, p+".seen")
	})
}

// activeDoc returns the focused pane's effective doc (its Markdown
// preview source when a preview tab is shown there), or nil. For
// handlers. Single-pane behavior is unchanged (left pane).
func (a *App) activeDoc() *buffers.Doc {
	return a.docForPanePeek(a.focusedPanePeek())
}

// postRun runs fn on the UI thread when a post func is known.
func (a *App) postRun(fn func()) {
	if a.post != nil {
		a.post(fn)
	} else {
		fn()
	}
}

func (a *App) toastMsg(msg string) {
	if a.toast != nil {
		a.toast(msg)
	}
}

// toastRateLimited shows msg at most once per 30 seconds: failure
// paths that can repeat (a crashing language server, a search while
// typing) must not stack toasts at the bottom of the window. Every
// call site is a failure, so a shown (non-suppressed) message is also
// recorded in the error history; suppressed repeats are not.
func (a *App) toastRateLimited(msg string) {
	now := time.Now()
	if msg == a.toastLastMsg && now.Sub(a.toastLastAt) < 30*time.Second {
		return
	}
	a.toastLastMsg, a.toastLastAt = msg, now
	a.toastError(msg)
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

func (a *App) recountDiagnostics() {
	n := 0
	for _, d := range a.bufs.Docs() {
		n += len(d.Diagnostics())
	}
	a.diagCount.Set(n)
	a.problemsVer.Update(func(v int) int { return v + 1 })
}

// pollExternal watches open files for changes made outside the
// editor. The 2s ticker and this goroutine run off the UI thread
// (started from openProject on the project ctx, so a project switch
// cancels it); bufs is captured so a dying poller can never touch
// the next project's manager.
func (a *App) pollExternal(ctx context.Context, bufs *buffers.Manager, bundle *projectBundle) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.pollExternalRound(ctx, bufs, bundle)
		}
	}
}

// pollExternalOnce is one background round: for each open doc,
// FetchExternal does the round's single Stat (plus the Read when
// changed) on this goroutine — the old code Stat-ed here to detect
// and then Stat-ed again inside CheckExternal on the UI thread.
// Only the reload/conflict application is posted to the UI thread,
// via the same postRun mechanism the LSP diagnostics callback uses.
// It also re-syncs watcher coverage once per round (UI thread,
// where treeOpen reads are safe) so expansion paths that never
// touch a watcher hook still get watched within one tick.
func (a *App) pollExternalOnce(bufs *buffers.Manager, bundle *projectBundle) {
	a.pollExternalRound(context.Background(), bufs, bundle)
}

// pollExternalRound is pollExternalOnce with the project ctx: the
// active-bundle check below waits on the UI thread, so a cancelled
// ctx (teardown) or a wedged UI queue abandons the round instead of
// blocking the poller forever. Parked bundles return before any
// Stat/Read, so a parked remote bundle never touches its paused SSH
// connection every 2s.
func (a *App) pollExternalRound(ctx context.Context, bufs *buffers.Manager, bundle *projectBundle) {
	if bufs == nil {
		return
	}
	active := false
	if a.post != nil {
		activeCh := make(chan bool, 1)
		a.postRun(func() {
			isActive := a.bundleIsActive(bundle)
			if isActive {
				a.syncWatches()
			}
			activeCh <- isActive
		})
		select {
		case active = <-activeCh:
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
			return // UI thread not draining: skip this round, next tick retries
		}
	} else {
		active = a.bundleIsActive(bundle)
		if active {
			a.syncWatches()
		}
	}
	if !active {
		return // parked bundle: zero SFTP/disk traffic this round
	}
	for _, d := range bufs.Docs() {
		if d.External() {
			continue // read-only outside-project docs are never polled (T-0032③)
		}
		snap, changed := bufs.FetchExternal(d)
		if !changed {
			continue
		}
		doc := d
		a.postRun(func() {
			if bundle != nil && bundle.destroyed {
				return
			}
			if !a.bundleIsActive(bundle) {
				return // parked: the next poll round after activation catches up
			}
			switch bufs.ApplyExternal(doc, snap) {
			case buffers.Reloaded, buffers.ReloadConflict:
				a.rootsVersion.Update(func(v int) int { return v + 1 })
				a.notifyTabs()
				if doc.IsImage {
					a.imageVer.Update(func(v int) int { return v + 1 })
				}
				a.refreshGitSoon()
			}
		})
	}
}

// gitCtx is the context for background git subprocesses: the
// project lifecycle ctx (cancelled on project switch/teardown),
// so a status refresh in flight at teardown is killed instead of
// outliving its project — with Background it kept writing .git
// (index refresh) after the app had moved on, which also raced
// test TempDir cleanup on macOS CI. Falls back to Background
// when no project ctx exists yet (pre-open calls).
func (a *App) gitCtx() context.Context {
	if a.lspCtx != nil {
		return a.lspCtx
	}
	return context.Background()
}

// gitNetworkCtx bounds one fetch/pull/push to 60s on top of the
// project ctx: a hung network git otherwise holds gitsvc's cmd lock
// forever, deadlocking every later git op. Project close cancels
// it sooner via gitCtx.
func (a *App) gitNetworkCtx() (context.Context, context.CancelFunc) {
	return context.WithTimeout(a.gitCtx(), 60*time.Second)
}

// refreshGit re-reads git status in the background and publishes it.
// On a remote project a failed status whose transport probe also fails
// is treated as a lost connection (the gitState.timer path is the periodic
// heartbeat the state machine listens to); the previous state must have
// been connected so a not-a-repo folder is not mistaken for a drop.
// refreshGit re-reads git status in the background and publishes it.
// On a remote project a failed status whose transport probe also fails
// is treated as a lost connection (the gitState.timer path is the periodic
// heartbeat the state machine listens to); the previous state must have
// been connected so a not-a-repo folder is not mistaken for a drop.
func (a *App) refreshGit() {
	if a.git == nil {
		return
	}
	bundle := a.activeBundle
	missingOnly := false
	if bundle != nil && bundle.attachMissingOnly {
		missingOnly = true
		bundle.attachMissingOnly = false
	}
	git := a.git
	ctx := a.gitCtx()
	var t transport.Transport
	if a.proj != nil {
		t = a.proj.T
	}
	bg.Go(func() {
		st := git.Refresh(ctx)
		lost := false
		if st.NotRepo && t != nil {
			if _, err := t.Stat("."); err != nil {
				lost = true
			}
		}
		// HEAD version for the DiffBase cache (remote only): one
		// rev-parse per refresh. The completion below invalidates
		// cached bases when HEAD moved — this is the invalidation
		// point for commits (ours reach refreshGit via
		// refreshGitSoon after stage/commit ops) and external moves.
		rev, revOk, checkRev := "", false, false
		if bundle != nil && t != nil {
			if _, isLocal := t.(*transport.Local); !isLocal {
				checkRev = true
				rev, revOk = git.HeadRev(ctx)
			}
		}
		if ctx.Err() != nil {
			return // project switched/torn down mid-refresh: publish nothing
		}
		a.postRun(func() {
			if bundle != nil && bundle.destroyed {
				return
			}
			if !a.bundleIsActive(bundle) {
				return
			}
			if st.Err != nil {
				return // transient refresh failure: keep previous status intact
			}
			a.gitState.status.Set(st)
			if sel := a.gitState.sel.Peek(); sel != "" {
				a.loadFileHunks(sel)
			}
			if lost && a.remoteHost.Peek() != "" && a.remoteState.Peek() == remoteStateConnected {
				// Detected loss only: this entry (not the manual
				// remoteDisconnect) starts the automatic reconnect
				// chain for passwordless profiles.
				a.noteRemoteConnectionLost(bundle)
			}
			if checkRev && bundle != nil {
				bundle.setBaseHeadRev(rev, revOk)
			}
			// bufs is nil after Close Remote / project teardown;
			// this completion may land after that (found by the
			// macOS CI run of TestCloseRemoteReturnsToWelcome).
			if a.bufs != nil {
				for _, d := range a.bufs.Docs() {
					if missingOnly && d.State != nil && d.State.DiffBase != nil {
						continue
					}
					a.attachBaseAsync(d)
				}
			}
		})
	})
}

func (a *App) refreshGitSoon() {
	if a.gitState.timer != nil {
		a.gitState.timer.Stop()
	}
	bundle := a.activeBundle
	a.gitState.timer = bg.AfterFunc(300*time.Millisecond, func() {
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			a.refreshGit()
		})
	})
}

// remoteBaseEntry is one cached HEAD text. ok=false means HEAD has
// no such path (untracked/new file) at rev — a real cache hit, not
// a fabricated empty base.
type remoteBaseEntry struct {
	rev  string
	text string
	ok   bool
}

// defaultRemoteBaseSyncBudget bounds the synchronous remote
// BaseText attempt on a cache miss (T-0074). Measurement basis
// (report, batch25 W2): local `git show` measured 38ms avg and
// `git rev-parse` 36.6ms on this workstation; a remote BaseText is
// one exec session + the remote git show, i.e. one network RTT
// plus the same git cost. 250ms covers LAN/VPN RTTs with margin
// while capping the worst UI stall per episode (after one
// timeout the bundle stops attempting sync until a prewarm
// succeeds — see baseSyncSlow).
const defaultRemoteBaseSyncBudget = 250 * time.Millisecond

func (a *App) remoteBaseSyncBudget() time.Duration {
	if a.remoteBaseBudget > 0 {
		return a.remoteBaseBudget
	}
	return defaultRemoteBaseSyncBudget
}

func (b *projectBundle) resetBaseCache() {
	b.baseMu.Lock()
	b.baseCache = nil
	b.baseHeadRev = ""
	b.baseRevKnown = false
	b.baseMu.Unlock()
	b.baseSyncSlow.Store(false)
}

// setBaseHeadRev records the HEAD rev the cache is keyed by. A rev
// change (commit, checkout, external move seen by refreshGit)
// invalidates every entry and re-arms bounded sync. known=false
// (no repo HEAD / dead transport) clears trust in existing entries.
func (b *projectBundle) setBaseHeadRev(rev string, known bool) {
	b.baseMu.Lock()
	defer b.baseMu.Unlock()
	if known {
		if b.baseRevKnown && b.baseHeadRev == rev {
			return
		}
		b.baseHeadRev = rev
		b.baseRevKnown = true
		b.baseCache = nil
	} else {
		if !b.baseRevKnown {
			return
		}
		b.baseHeadRev = ""
		b.baseRevKnown = false
		b.baseCache = nil
	}
	b.baseSyncSlow.Store(false)
}

// cachedBase returns a HEAD-versioned cache hit. Entries are only
// trusted when the bundle's HEAD rev is known and the entry was
// stored under that same rev.
func (b *projectBundle) cachedBase(rel string) (string, bool, bool) {
	b.baseMu.Lock()
	defer b.baseMu.Unlock()
	if !b.baseRevKnown {
		return "", false, false
	}
	e, ok := b.baseCache[rel]
	if !ok || e.rev != b.baseHeadRev {
		return "", false, false
	}
	return e.text, e.ok, true
}

func (b *projectBundle) storeBase(rel, text string, ok bool) {
	b.baseMu.Lock()
	defer b.baseMu.Unlock()
	if !b.baseRevKnown {
		return
	}
	if b.baseCache == nil {
		b.baseCache = map[string]remoteBaseEntry{}
	}
	b.baseCache[rel] = remoteBaseEntry{rev: b.baseHeadRev, text: text, ok: ok}
}

func (b *projectBundle) baseRevIsKnown() bool {
	b.baseMu.Lock()
	defer b.baseMu.Unlock()
	return b.baseRevKnown
}

// sessionOpenFiles returns the persisted open-file list for a
// session key (the files restoreSession is about to open).
func (a *App) sessionOpenFiles(key string) []string {
	ses, ok := a.settings.Sessions[key]
	if !ok {
		return nil
	}
	return append([]string(nil), ses.OpenFiles...)
}

// prewarmBundleBase fetches HEAD (rev + per-file BaseText) for rels
// into b's cache off the UI thread, then installs into the docs
// that exist by landing time. Generation-guarded: a landing for
// superseded services (baseGen moved) or a destroyed bundle is
// dropped; a landing for a merely parked bundle installs into
// that bundle's own docs only — it never touches the active
// project's screen.
func (a *App) prewarmBundleBase(b *projectBundle, rels []string) {
	if b == nil || b.destroyed || b.git == nil || b.ctx == nil || len(rels) == 0 {
		return
	}
	seen := map[string]bool{}
	uniq := rels[:0]
	for _, rel := range rels {
		if rel == "" || seen[rel] {
			continue
		}
		seen[rel] = true
		uniq = append(uniq, rel)
	}
	if len(uniq) == 0 {
		return
	}
	gen := b.baseGen.Load()
	git, ctx := b.git, b.ctx
	bg.Go(func() {
		rev, revOk := git.HeadRev(ctx)
		if ctx.Err() != nil {
			return
		}
		if b.baseGen.Load() == gen {
			b.setBaseHeadRev(rev, revOk)
		}
		type fetched struct {
			rel, text string
			ok        bool
		}
		var out []fetched
		for _, rel := range uniq {
			if ctx.Err() != nil {
				return
			}
			text, ok := git.BaseText(ctx, rel)
			if revOk && b.baseGen.Load() == gen {
				b.storeBase(rel, text, ok)
			}
			out = append(out, fetched{rel, text, ok})
		}
		if revOk && b.baseGen.Load() == gen {
			b.baseSyncSlow.Store(false)
		}
		a.postRun(func() {
			if b.destroyed || b.baseGen.Load() != gen || b.bufs == nil {
				return
			}
			for _, f := range out {
				d, ok := b.bufs.Get(f.rel)
				if !ok || d.State == nil {
					continue
				}
				if f.ok {
					if d.State.DiffBase != nil && d.State.DiffBase.String() == f.text {
						continue
					}
					baseBuf := editor.NewBuffer(f.text)
					baseBuf.SetLanguage(editor.LanguageFor(d.Rel))
					d.State.DiffBase = baseBuf
				} else {
					d.State.DiffBase = nil
				}
				d.State.Refresh()
			}
		})
	})
}

// baseFlightKey identifies one in-flight async DiffBase fetch:
// bundle + rel + generation, so a superseded generation never
// suppresses a fresh fetch and repeated refreshGit rounds coalesce.
type baseFlightKey struct {
	bundle *projectBundle
	rel    string
	gen    int32
}

func (a *App) claimBaseFlight(k baseFlightKey) bool {
	a.baseFlightMu.Lock()
	defer a.baseFlightMu.Unlock()
	if a.baseInFlight == nil {
		a.baseInFlight = map[baseFlightKey]bool{}
	}
	if a.baseInFlight[k] {
		return false
	}
	a.baseInFlight[k] = true
	return true
}

func (a *App) releaseBaseFlight(k baseFlightKey) {
	a.baseFlightMu.Lock()
	delete(a.baseInFlight, k)
	a.baseFlightMu.Unlock()
}

// baseInstaller builds the generation-guarded DiffBase install for d.
func (a *App) baseInstaller(bundle *projectBundle, gen int32, d *buffers.Doc) func(string, bool) {
	return func(base string, ok bool) {
		if bundle != nil && (bundle.destroyed || bundle.baseGen.Load() != gen) {
			return
		}
		if d == nil || d.State == nil {
			return
		}
		if !ok {
			d.State.DiffBase = nil
		} else {
			if d.State.DiffBase != nil && d.State.DiffBase.String() == base {
				return // already installed (cache-hit refresh loop)
			}
			baseBuf := editor.NewBuffer(base)
			baseBuf.SetLanguage(editor.LanguageFor(d.Rel))
			d.State.DiffBase = baseBuf
		}
		d.State.Refresh()
	}
}

// attachBase fetches the HEAD text for a doc and installs it as DiffBase.
// First-open fast path (openRel/saveAsToDoc): cache hit installs
// instantly; a local miss installs synchronously ONCE for the newly
// opened doc only — installing before the first frame paints keeps
// the framework editor's gutter slot constant (its gutterWidth grows
// 6px once DiffBase lands, so a late install visibly shifted text).
// Batch refreshes (refreshGit after every save, N open tabs) must NOT
// use this path: they go through attachBaseAsync, which never runs
// git show on the UI thread.
//
// Remote (SSH) projects (T-0074): the per-bundle cache is checked
// first — prewarm at materialize/activate fills it for the files
// session restore is about to open, so the common remote open
// installs synchronously at first frame with zero added latency.
// A miss makes one bounded synchronous attempt
// (defaultRemoteBaseSyncBudget); on timeout it falls back to the
// old background fetch, and the bundle stops attempting sync
// until a prewarm succeeds (one bounded stall per slow episode,
// not one per file). Every install is generation-guarded
// (bundle.baseGen): a landing for superseded services or a
// destroyed bundle is dropped; a parked bundle's own docs may
// still receive their base (invisible, and warm for reactivation).
func (a *App) attachBase(d *buffers.Doc) {
	if d == nil || d.State == nil || d.External() {
		return // no git base outside the project (T-0032③)
	}
	bundle := a.activeBundle
	git := a.git
	if git == nil {
		return
	}
	ctx := a.gitCtx()
	var gen int32
	if bundle != nil {
		gen = bundle.baseGen.Load()
	}
	install := a.baseInstaller(bundle, gen, d)
	if bundle != nil {
		if text, ok, hit := bundle.cachedBase(d.Rel); hit {
			install(text, ok)
			return
		}
	}
	// Local predicate along the existing convention
	// (project_bundle.go, fileops.go): bundle.t, falling back to
	// a.proj.T — after a remote disconnect bundle.t is nil while
	// proj.T still points at the closed SSH transport, which is not
	// Local and correctly stays on the async path.
	var t transport.Transport
	if bundle != nil {
		t = bundle.t
	}
	if t == nil && a.proj != nil {
		t = a.proj.T
	}
	if _, isLocal := t.(*transport.Local); isLocal {
		install(git.BaseText(ctx, d.Rel))
		return
	}
	if bundle != nil && !bundle.baseSyncSlow.Load() {
		cctx, cancel := context.WithTimeout(ctx, a.remoteBaseSyncBudget())
		text, ok := git.BaseText(cctx, d.Rel)
		timedOut := cctx.Err() != nil
		cancel()
		if !timedOut {
			if bundle.baseRevIsKnown() {
				bundle.storeBase(d.Rel, text, ok)
			}
			install(text, ok)
			return
		}
		bundle.baseSyncSlow.Store(true)
	}
	bg.Go(func() {
		base, ok := git.BaseText(ctx, d.Rel)
		if bundle != nil && bundle.baseGen.Load() == gen {
			bundle.storeBase(d.Rel, base, ok)
		}
		a.postRun(func() { install(base, ok) })
	})
}

// attachBaseAsync is the refreshGit batch path: a cache hit installs
// instantly on the UI thread; a miss spawns ONE background git show
// per (bundle, rel, generation) — repeated refreshGit rounds while
// it is in flight coalesce instead of stacking subprocesses — and
// installs in postRun only if the bundle is still active, the
// generation still matches, and the doc is still the open one.
func (a *App) attachBaseAsync(d *buffers.Doc) {
	if d == nil || d.State == nil || d.External() {
		return
	}
	bundle := a.activeBundle
	git := a.git
	if git == nil {
		return
	}
	ctx := a.gitCtx()
	var gen int32
	if bundle != nil {
		gen = bundle.baseGen.Load()
		if text, ok, hit := bundle.cachedBase(d.Rel); hit {
			a.baseInstaller(bundle, gen, d)(text, ok)
			return
		}
	}
	flight := baseFlightKey{bundle: bundle, rel: d.Rel, gen: gen}
	if !a.claimBaseFlight(flight) {
		return
	}
	install := a.baseInstaller(bundle, gen, d)
	rel := d.Rel
	bg.Go(func() {
		defer a.releaseBaseFlight(flight)
		base, ok := git.BaseText(ctx, rel)
		if bundle != nil && bundle.baseGen.Load() == gen {
			bundle.storeBase(rel, base, ok)
		}
		a.postRun(func() {
			if bundle != nil && (bundle.destroyed || bundle.baseGen.Load() != gen) {
				return
			}
			if !a.bundleIsActive(bundle) {
				return
			}
			mgr := a.bufs
			if bundle != nil && bundle.bufs != nil {
				mgr = bundle.bufs
			}
			if mgr != nil {
				if cur, open := mgr.Get(rel); !open || cur != d {
					return
				}
			}
			install(base, ok)
		})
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

// OpenDiff shows the HEAD diff of the active doc in a DiffView.
func (a *App) OpenDiff() {
	if d := a.activeDoc(); d != nil {
		a.openDiff(d.Rel)
	}
}

// openDiff shows the HEAD diff of rel (opening the file first if needed).
func (a *App) openDiff(rel string) {
	d := a.openRel(rel, nil, false)
	if d == nil {
		return
	}
	ctx := a.gitCtx()
	git := a.git
	bundle := a.activeBundle
	bg.Go(func() {
		base, ok := git.BaseText(ctx, d.Rel)
		if !ok {
			// No HEAD version (untracked/new file): diff against the
			// empty base so every line shows as added, as VS Code's
			// "Open Changes" does — instead of doing nothing.
			base = ""
		}
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			baseBuf := editor.NewBuffer(base)
			baseBuf.SetLanguage(editor.LanguageFor(d.Rel))
			ds := &editor.DiffState{Old: baseBuf, New: d.Buffer, Editable: true, Bindings: a.editorBindings()}
			a.applyEditorFontToDiffState(ds)
			a.diffState = ds
			a.gitState.commitDiff.Set("")
			a.gitState.diffRel.Set(d.Rel)
		})
	})
}

// gitStageRel stages (or unstages) one path (the per-row SCM actions).
func (a *App) gitStageRel(rel string, stage bool) {
	if a.gitWriteBlocked() {
		return
	}
	if rel == "" || a.git == nil {
		a.toastMsg("Select a file in Source Control first.")
		return
	}
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	bg.Go(func() {
		var err error
		if stage {
			err = git.Stage(ctx, rel)
		} else {
			err = git.Unstage(ctx, rel)
		}
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if err != nil {
				a.toastError("git: " + err.Error())
				return
			}
			a.refreshGitSoon()
		})
	})
}

// gitDiscardRel discards one path's worktree changes (the per-row
// SCM action); an untracked file is deleted instead, after
// confirmation.
func (a *App) gitDiscardRel(rel string) {
	if a.gitWriteBlocked() {
		return
	}
	if rel == "" || a.git == nil {
		a.toastMsg("Select a file in Source Control first.")
		return
	}
	st := a.gitState.status.Peek()
	fs, ok := st.Files[rel]
	if ok && fs.Untracked {
		if !confirmAction(a, fmt.Sprintf("Delete untracked file %s?", rel), "Delete") {
			return
		}
		t := a.proj.T
		bundle := a.activeBundle
		bg.Go(func() {
			err := t.Remove(rel)
			a.postRun(func() {
				if !a.bundleIsActive(bundle) {
					return
				}
				if err != nil {
					a.toastError("delete: " + err.Error())
					return
				}
				a.gitState.sel.Set("")
				a.refreshGitSoon()
			})
		})
		return
	}
	if !confirmAction(a, fmt.Sprintf("Discard changes to %s?", rel), "Discard") {
		return
	}
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	bg.Go(func() {
		err := git.Discard(ctx, rel)
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if err != nil {
				a.toastError("git: " + err.Error())
				return
			}
			a.refreshGitSoon()
		})
	})
}

// gitCommitMessage commits the index with the Source Control message.
func (a *App) gitCommitMessage() {
	if a.gitWriteBlocked() {
		return
	}
	msg := strings.TrimSpace(a.gitState.msg.Peek())
	if msg == "" {
		a.toastMsg("Enter a commit message first.")
		return
	}
	if a.git == nil {
		return
	}
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	bg.Go(func() {
		err := git.Commit(ctx, msg)
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if err != nil {
				a.toastError("commit: " + err.Error())
				return
			}
			a.gitState.msg.Set("")
			a.refreshGit()
			a.refreshCommits()
			a.toastMsg("Committed")
		})
	})
}

// gitErrorText turns an operation error into a status-bar hint, naming
// the two configuration states gitsvc reports as sentinels.
func gitErrorText(err error) string {
	switch {
	case errors.Is(err, gitsvc.ErrNoRemote):
		return "git: no remote configured"
	case errors.Is(err, gitsvc.ErrNoUpstream):
		return "git: the current branch has no upstream"
	}
	return "git: " + err.Error()
}

// gitOp runs one mutating git operation off the UI thread: busy names
// it (the SCM branch buttons disable and show it), then git status and
// the commit list refresh. Errors surface as toasts; nothing panics
// when the repository is gone.
func (a *App) gitOp(busy string, fn func(context.Context, *gitsvc.Service) error, done func()) {
	if a.gitWriteBlocked() {
		return
	}
	if a.git == nil {
		return
	}
	if a.gitState.busy.Peek() != "" {
		return
	}
	a.gitState.busy.Set(busy)
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	var cancel context.CancelFunc
	switch busy {
	case "Fetching", "Pulling", "Pushing":
		ctx, cancel = a.gitNetworkCtx()
	}
	bg.Go(func() {
		err := fn(ctx, git)
		if cancel != nil {
			cancel()
		}
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			a.gitState.busy.Set("")
			if err != nil {
				a.toastError(gitErrorText(err))
				return
			}
			a.refreshGit()
			a.refreshCommits()
			if a.gitState.branchPanel.Peek() {
				a.loadBranches()
			}
			if done != nil {
				done()
			}
		})
	})
}

func (a *App) gitFetch() {
	a.gitOp("Fetching", func(ctx context.Context, git *gitsvc.Service) error {
		return git.Fetch(ctx)
	}, nil)
}

func (a *App) gitPull() {
	a.gitOp("Pulling", func(ctx context.Context, git *gitsvc.Service) error {
		return git.Pull(ctx)
	}, func() {
		// Pull moves the worktree: cached listings and open diffs are stale.
		a.invalidateTree()
	})
}

func (a *App) gitPush() {
	a.gitOp("Pushing", func(ctx context.Context, git *gitsvc.Service) error {
		return git.Push(ctx)
	}, nil)
}

func (a *App) gitCheckout(branch string) {
	if branch == "" {
		return
	}
	a.gitOp("Switching", func(ctx context.Context, git *gitsvc.Service) error {
		return git.Checkout(ctx, branch)
	}, func() {
		a.gitState.branchPanel.Set(false)
		a.invalidateTree()
		a.toastMsg("Switched to " + branch)
	})
}

// gitStageAll stages every change under the project root (the SCM
// Changes header "+" action). Trust-gated and busy-guarded by gitOp,
// which also supplies the cancellable project ctx.
func (a *App) gitStageAll() {
	a.gitOp("Staging all", func(ctx context.Context, git *gitsvc.Service) error {
		return git.StageAll(ctx)
	}, nil)
}

// gitUnstageAll unstages every staged change (the SCM Staged header
// "−" action), with the same gating/ctx as gitStageAll.
func (a *App) gitUnstageAll() {
	a.gitOp("Unstaging all", func(ctx context.Context, git *gitsvc.Service) error {
		return git.UnstageAll(ctx)
	}, nil)
}

// gitStash stashes tracked changes (git.stash). Untracked files are
// deliberately left alone (the gitsvc ruling): there is no
// --include-untracked option and no message prompt.
func (a *App) gitStash() {
	a.gitStashOp("Stashing", func(ctx context.Context, git *gitsvc.Service) error {
		return git.StashPush(ctx)
	})
}

// gitStashApply/Pop/Drop run the picked stash entry's action.
func (a *App) gitStashApply(e gitsvc.StashEntry) {
	a.gitStashOp("Applying stash", func(ctx context.Context, git *gitsvc.Service) error {
		return git.StashApply(ctx, e.Ref)
	})
}

func (a *App) gitStashPop(e gitsvc.StashEntry) {
	a.gitStashOp("Popping stash", func(ctx context.Context, git *gitsvc.Service) error {
		return git.StashPop(ctx, e.Ref)
	})
}

func (a *App) gitStashDrop(e gitsvc.StashEntry) {
	a.gitStashOp("Dropping stash", func(ctx context.Context, git *gitsvc.Service) error {
		return git.StashDrop(ctx, e.Ref)
	})
}

// gitStashOp runs one mutating stash operation off the UI thread,
// in gitOp's shape but on the project-lifecycle ctx (gitCtx):
// busy names it, success refreshes git status soon, failure is a
// rate-limited toast carrying gitErrorText's first line.
func (a *App) gitStashOp(busy string, fn func(context.Context, *gitsvc.Service) error) {
	if a.gitWriteBlocked() {
		return
	}
	if a.git == nil || a.gitState.busy.Peek() != "" {
		return
	}
	a.gitState.busy.Set(busy)
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	bg.Go(func() {
		err := fn(ctx, git)
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			a.gitState.busy.Set("")
			if err != nil {
				msg := gitErrorText(err)
				if i := strings.IndexByte(msg, '\n'); i >= 0 {
					msg = msg[:i]
				}
				a.toastRateLimited(msg)
				return
			}
			a.refreshGitSoon()
		})
	})
}

// gitStashPick lists the stashes in the background and opens the
// entry picker for act; an empty stash toasts "No stashes" (the
// chosen presentation for apply/pop/drop with nothing to pick).
// The picker callback re-checks that its bundle is still active,
// like every other git completion.
func (a *App) gitStashPick(act func(gitsvc.StashEntry)) {
	if a.git == nil {
		return
	}
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	bg.Go(func() {
		entries, err := git.StashList(ctx)
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if err != nil {
				a.toastError(gitErrorText(err))
				return
			}
			if len(entries) == 0 {
				a.toastMsg("No stashes")
				return
			}
			a.openStashPicker(entries, act)
		})
	})
}

// refreshCommits reloads the Source Control COMMITS list (Log 20).
func (a *App) refreshCommits() {
	if a.git == nil {
		return
	}
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	allBranches := a.settings.ScmAllBranches
	bg.Go(func() {
		cs, err := git.Log(ctx, 20, allBranches)
		if err != nil {
			return
		}
		a.postRun(func() {
			if a.bundleIsActive(bundle) {
				a.gitState.commits.Set(cs)
			}
		})
	})
}

// toggleBranchPanel opens (loading the list) or closes the inline
// branch picker under the SCM branch row.
func (a *App) toggleBranchPanel() {
	if a.gitState.branchPanel.Peek() {
		a.gitState.branchPanel.Set(false)
		return
	}
	a.gitState.branchPanel.Set(true)
	a.gitState.branchSel.Set("")
	a.loadBranches()
}

// loadBranches reloads the branch list for the inline branch panel.
func (a *App) loadBranches() {
	if a.git == nil {
		return
	}
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	bg.Go(func() {
		bs, err := git.Branches(ctx)
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if err != nil {
				a.toastError("branches: " + err.Error())
				a.gitState.branchPanel.Set(false)
				return
			}
			a.gitState.branches.Set(bs)
		})
	})
}

// commitInfo is the parsed head of `git show --stat` output for
// the summary card. The per-file stat lines are dropped — the card
// lists the same paths as clickable rows, so rendering the raw
// block only duplicated them (user screenshot 2026-12-10).
type commitInfo struct {
	Short   string
	Subject string
	Author  string
	Date    string
	Summary string // totals line verbatim ("N files changed, ..."), "" if absent
}

func parseCommitStat(text string) commitInfo {
	var info commitInfo
	var lines []string
	for _, ln := range strings.Split(text, "\n") {
		if strings.TrimSpace(ln) != "" {
			lines = append(lines, ln)
		}
	}
	if len(lines) == 0 {
		return info
	}
	head := strings.TrimSpace(lines[0])
	if i := strings.Index(head, " "); i > 0 {
		info.Short, info.Subject = head[:i], strings.TrimSpace(head[i+1:])
	} else {
		info.Subject = head
	}
	for _, ln := range lines[1:] {
		trimmed := strings.TrimSpace(ln)
		switch {
		case strings.HasPrefix(trimmed, "Author:"):
			info.Author = strings.TrimSpace(strings.TrimPrefix(trimmed, "Author:"))
		case strings.HasPrefix(trimmed, "Date:"):
			info.Date = strings.TrimSpace(strings.TrimPrefix(trimmed, "Date:"))
		case strings.Contains(trimmed, " changed"):
			// Totals line ("N files changed, ..."): the only
			// post-header line carrying " changed" (a subject
			// containing it sits in lines[0], handled above).
			info.Summary = trimmed
		}
	}
	return info
}

// currentProjectID is the identity the commit card records at open
// time: the session projectKey, falling back to the project root
// name before any key was assigned (both are "" with no project).
func (a *App) currentProjectID() string {
	if a.projectKey != "" {
		return a.projectKey
	}
	return a.projectName.Peek()
}

// commitStatVisible gates the card itself (defense in depth behind
// the clear-on-switch in setActivity/openProject, T-0042): only in
// the git view, and only for the project it was opened from.
func (a *App) commitStatVisible() bool {
	return a.gitState.commitStat.Get() != "" && a.activity.Get() == "git" &&
		a.gitState.commitStatProject == a.currentProjectID()
}

// closeCommitStat dismisses the commit summary card (× button, the
// card's global Esc, leaving the git view, and project switches
// alike) and invalidates any in-flight showCommitStat fetch.
func (a *App) closeCommitStat() {
	a.gitState.commitStatGen++
	a.gitState.commitStatProject = ""
	a.gitState.commitStat.Set("")
	a.gitState.commitSel.Set("")
	a.gitState.commitFiles.Set(nil)
}

// showCommitStat fetches `git show --stat` for a history row into the
// summary card.
func (a *App) showCommitStat(hash string) {
	if a.git == nil || hash == "" {
		return
	}
	a.gitState.commitStatGen++
	gen := a.gitState.commitStatGen
	project := a.currentProjectID()
	a.gitState.commitStatProject = project
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	bg.Go(func() {
		text, err := git.ShowStat(ctx, hash)
		files, ferr := git.CommitFiles(ctx, hash)
		a.postRun(func() {
			// A close, view switch, project switch, or a newer
			// click superseded this fetch while it ran (T-0042).
			if !a.bundleIsActive(bundle) {
				return
			}
			if a.gitState.commitStatGen != gen || a.currentProjectID() != project {
				return
			}
			if err != nil {
				a.toastError("git show: " + err.Error())
				return
			}
			a.gitState.commitStat.Set(text)
			if a.gitState.commitSel.Peek() == hash {
				if ferr != nil {
					a.gitState.commitFiles.Set(nil)
				} else {
					a.gitState.commitFiles.Set(files)
				}
			}
		})
	})
}

// blameCurrentFile is the git.blame command: blame the active file.
// With no active file it toasts and the panel stays closed.
func (a *App) blameCurrentFile() {
	d := a.activeDoc()
	if d == nil {
		a.toastMsg("Git: Blame: no active file")
		return
	}
	a.blameFile(d.Rel)
}

// blameFile opens the Blame panel for rel and fetches its committed
// blame off the UI thread. A fetch failure shows in the panel as an
// error row (not also a toast: the panel stays open with the text,
// where a toast would vanish). blameDirty is the dirty state at
// fetch time: blame covers only the committed version, so a file
// with unsaved changes gets the panel's muted note.
func (a *App) blameFile(rel string) {
	if a.git == nil || rel == "" {
		return
	}
	dirty := false
	if a.bufs != nil {
		if d, ok := a.bufs.Get(rel); ok && d.Buffer.Modified() {
			dirty = true
		}
	}
	if !dirty {
		if st := a.gitState.status.Peek(); st != nil {
			if fs, ok := st.Files[rel]; ok && fs.Dirty() {
				dirty = true
			}
		}
	}
	a.clearBlameInlays() // a new target supersedes the old tail
	a.gitState.blameGen++
	gen := a.gitState.blameGen
	a.gitState.blameRel.Set(rel)
	a.gitState.blameLines.Set(nil)
	a.gitState.blameErr.Set("")
	a.gitState.blameDirty.Set(dirty)
	a.gitState.blameSel.Set("")
	a.gitState.blameOpen.Set(true)
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	bg.Go(func() {
		lines, err := git.Blame(ctx, rel)
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if a.gitState.blameGen != gen {
				return // superseded by a newer blame fetch
			}
			if a.gitState.blameRel.Peek() != rel {
				return // superseded by a newer blame target
			}
			if err != nil {
				a.gitState.blameErr.Set(err.Error())
				return
			}
			a.gitState.blameLines.Set(lines)
			a.applyBlameInlays()
		})
	})
}

// blameRowID is the Blame list's row key for one line.
func blameRowID(bl gitsvc.BlameLine) string {
	return fmt.Sprintf("blame-%d", bl.Line)
}

// jumpToBlame permanently opens the blamed file and lands the caret
// on the line — the same landing jumpToProblem uses (openRel plus
// pendingGoto, with an immediate GoTo).
func (a *App) jumpToBlame(bl gitsvc.BlameLine) {
	rel := a.gitState.blameRel.Peek()
	if rel == "" {
		return
	}
	d := a.openRel(rel, nil, true)
	if d == nil {
		return
	}
	pos := editor.Pos{Line: bl.Line - 1, Col: 0}
	a.pendingGoto[rel] = pos
	d.State.GoTo(pos)
	a.applyBlameInlays()
}

// openCommitDiff shows the parent-vs-commit diff of one file from
// the stat card in the existing DiffView (standalone: no doc is
// opened, both sides are the historical texts). Binary files get a
// named toast, never a fake diff.
func (a *App) openCommitDiff(hash, rel string) {
	if a.git == nil || hash == "" || rel == "" {
		return
	}
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	bg.Go(func() {
		before, after, err := git.CommitTextPair(ctx, hash, rel)
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if err != nil {
				if errors.Is(err, gitsvc.ErrBinaryFile) {
					a.toastMsg("Binary file - diff not supported: " + rel)
					return
				}
				a.toastMsg("commit diff: " + err.Error())
				return
			}
			oldBuf := editor.NewBuffer(before)
			oldBuf.SetLanguage(editor.LanguageFor(rel))
			newBuf := editor.NewBuffer(after)
			newBuf.SetLanguage(editor.LanguageFor(rel))
			ds := &editor.DiffState{Old: oldBuf, New: newBuf, Bindings: a.editorBindings()}
			a.applyEditorFontToDiffState(ds)
			a.diffState = ds
			a.gitState.diffRel.Set("")
			a.closeCommitStat()
			a.gitState.commitDiff.Set(rel)
		})
	})
}

// loadFileHunks refreshes the Hunks section for the SCM selection.
// Only tracked files with a worktree change have hunks: untracked
// files have no diff, and conflicted files are resolved in the
// editor, not by hunk apply.
func (a *App) loadFileHunks(rel string) {
	if a.git == nil || rel == "" {
		if a.gitState.hunks != nil {
			a.gitState.hunks.Set(nil)
		}
		return
	}
	if st := a.gitState.status.Peek(); st != nil && !st.NotRepo {
		fs, ok := st.Files[rel]
		if !ok || fs.Untracked || fs.Conflict || fs.Worktree == ' ' || fs.Worktree == '.' || fs.Worktree == 0 {
			a.gitState.hunks.Set(nil)
			return
		}
	}
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	bg.Go(func() {
		hs, err := git.FileHunks(ctx, rel)
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if a.gitState.sel.Peek() != rel {
				return
			}
			if err != nil {
				a.gitState.hunks.Set(nil)
				return
			}
			a.gitState.hunks.Set(hs)
		})
	})
}

// gitStageHunk stages one unstaged hunk of the selected file; the
// hunk then leaves the list and the file gains a staged part.
func (a *App) gitStageHunk(h gitsvc.Hunk) {
	a.gitHunkOp(func(ctx context.Context, git *gitsvc.Service, rel string) error {
		return git.StageHunk(ctx, rel, h)
	})
}

// gitRevertHunk discards one unstaged hunk from the worktree.
func (a *App) gitRevertHunk(h gitsvc.Hunk) {
	a.gitHunkOp(func(ctx context.Context, git *gitsvc.Service, rel string) error {
		return git.RevertHunk(ctx, rel, h)
	})
}

func (a *App) gitHunkOp(op func(context.Context, *gitsvc.Service, string) error) {
	if a.gitWriteBlocked() {
		return
	}
	rel := a.gitState.sel.Peek()
	if rel == "" || a.git == nil {
		a.toastMsg("Select a file in Source Control first.")
		return
	}
	git := a.git
	bundle := a.activeBundle
	ctx := a.gitCtx()
	bg.Go(func() {
		err := op(ctx, git, rel)
		a.postRun(func() {
			if !a.bundleIsActive(bundle) {
				return
			}
			if err != nil {
				a.toastMsg("git: " + err.Error())
				return
			}
			a.refreshGitSoon()
			a.loadFileHunks(rel)
		})
	})
}

// collapseTree clears every expanded folder (Explorer "Collapse").
func (a *App) collapseTree() {
	a.treeOpen.Clear()
	a.saveSessionSoon()
}

// refreshExplorer re-reads the whole tree from disk and refreshes git
// decoration (the manual stand-in for a file watcher).
func (a *App) refreshExplorer() {
	a.invalidateTree()
	a.refreshGit()
}

// closeOthers closes every tab except keep (tab context menu).
func (a *App) closeOthers(keep string) {
	if a.bufs == nil {
		return
	}
	for _, doc := range a.bufs.Docs() {
		if doc.Rel != keep {
			a.CloseDoc(doc.Rel)
		}
	}
}

// closeAllDocs closes every open tab (tab context menu).
func (a *App) closeAllDocs() {
	if a.bufs == nil {
		return
	}
	for _, doc := range a.bufs.Docs() {
		a.CloseDoc(doc.Rel)
	}
}

// CloseDoc closes a tab, confirming when the buffer is modified.
func (a *App) CloseDoc(rel string) {
	d, ok := a.bufs.Get(rel)
	if !ok {
		return
	}
	if d.Buffer.Modified() {
		res, err := confirmClose(a, d)
		if err != nil || res != 1 {
			return
		}
	}
	a.closeDocNow(rel)
	a.pushClosed(rel)
}

func (a *App) closeDocNow(rel string) {
	a.lspm.Untrack(a.bufsPathURI(rel))
	a.bufs.Close(rel)
	delete(a.wired, rel)
	a.evictImageCacheRel(rel)
	// Closing-path audit (T-0071): closing the preview tab frees
	// the slot here, so no dangling previewRel survives
	// CloseDoc/closeOthers/closeAll (all funnel through here).
	if a.previewRel == rel {
		a.previewRel = ""
	}
	// Markdown preview tabs keyed by this source rel die with it
	// (batch25 W1): no dangling preview entry or pane surface.
	a.closeMarkdownPreviewTab(rel)
	docs := a.bufs.Docs()
	a.tabs.Set(docs)
	// Per-pane fallback (existing last-doc rule, minus the other
	// pane's doc so the one-State invariant holds): a pane whose
	// doc closed falls back to the most recent remaining doc that
	// the other pane does not show, else "" (empty pane).
	fallback := func(other string) string {
		for i := len(docs) - 1; i >= 0; i-- {
			if docs[i].Rel != other {
				return docs[i].Rel
			}
		}
		return ""
	}
	right := a.pane2Rel.Peek()
	left := a.activeRel.Peek()
	if left == rel {
		left = fallback(right)
		a.activeRel.Set(left)
		a.leftPreviewRel.Set("")
	}
	if right == rel {
		a.pane2Rel.Set(fallback(left))
		a.rightPreviewRel.Set("")
	}
	if a.gitState.diffRel.Peek() == rel {
		a.gitState.diffRel.Set("")
	}
	a.recountDiagnostics()
	a.saveSessionSoon()
}

// closedStackCap caps the reopen stack; the oldest entries drop.
const closedStackCap = 20

// pushClosed records a user-closed tab for reopen (T-0040):
// consecutive duplicates collapse. External docs never enter
// (their keys are not project rels and cannot reopen this way).
func (a *App) pushClosed(rel string) {
	if rel == "" || buffers.IsExternalKey(rel) {
		return
	}
	if n := len(a.closedStack); n > 0 && a.closedStack[n-1] == rel {
		return
	}
	a.closedStack = append(a.closedStack, rel)
	if len(a.closedStack) > closedStackCap {
		a.closedStack = a.closedStack[len(a.closedStack)-closedStackCap:]
	}
}

// reopenClosedEditor (workbench.action.reopenClosedEditor, T-0040)
// pops the closed stack until a rel opens again: a file that
// vanished is discarded silently and the next entry tried; an
// empty or exhausted stack is a silent no-op (VS Code parity, no
// toast).
func (a *App) reopenClosedEditor() {
	if a.bufs == nil || a.proj == nil || a.proj.T == nil {
		return
	}
	for len(a.closedStack) > 0 {
		top := a.closedStack[len(a.closedStack)-1]
		a.closedStack = a.closedStack[:len(a.closedStack)-1]
		if _, ok := a.bufs.Get(top); ok {
			a.openRel(top, nil, false)
			return
		}
		if _, err := a.proj.T.Stat(top); err != nil {
			continue
		}
		if a.openRel(top, nil, false) != nil {
			return
		}
	}
}

// activateTab makes rel the shown doc of the FOCUSED pane: the one
// activation path the tab click, Ctrl+Tab cycling and the saveAs
// redirect share. Side effects are the tab click's (pane assignment
// plus clearing the diff/markdown-preview surfaces); editor focus
// and LSP attachment are view-level consequences — LSP tracking
// already happened at open — so nothing else is needed.
func (a *App) activateTab(rel string) {
	a.setFocusedPaneDoc(rel)
	a.gitState.diffRel.Set("")
	a.mdPreview.Set(false)
	a.applyBlameInlays()
}

// stepEditor moves activation by delta tabs in tab-bar order
// (the a.tabs sequence the tab bar renders), wrapping at both
// ends; fewer than two tabs is a no-op. Deliberately not VS
// Code's MRU order (T-0040 ruling): the visible order is the
// predictable one.
func (a *App) stepEditor(delta int) {
	tabs := a.tabs.Peek()
	if len(tabs) < 2 && a.bufs != nil {
		tabs = a.bufs.Docs()
	}
	if len(tabs) < 2 {
		return
	}
	idx := -1
	for i, d := range tabs {
		if d.Rel == a.paneDocRelPeek(a.focusedPanePeek()) {
			idx = i
			break
		}
	}
	var next int
	switch {
	case idx < 0 && delta > 0:
		next = 0
	case idx < 0:
		next = len(tabs) - 1
	default:
		next = ((idx+delta)%len(tabs) + len(tabs)) % len(tabs)
	}
	a.activateTab(tabs[next].Rel)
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

func (a *App) bufsPathURI(rel string) string {
	if d, ok := a.bufs.Get(rel); ok {
		return d.URI()
	}
	return a.proj.T.RelURI(rel)
}
