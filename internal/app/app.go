// Package app is the editor shell: it owns the window's signals and wires
// the services (transport, buffers, LSP, git) to the native UI views.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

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

// imageCacheEntry is one decoded picture-preview source, keyed by the
// doc's rel+size+modtime so an external reload decodes afresh.
type imageCacheEntry struct {
	src ui.ImageSource
	key string
}

// imageSourceFor decodes (once per imported bytes version) the picture
// in d.ImageData: ui.DecodeImage covers PNG/JPEG/GIF bitmaps and SVG
// from bytes — the same Transport path for local and remote projects.
// nil means the framework cannot decode this format (e.g. WebP/BMP);
// the view then shows an unsupported placeholder instead of failing.
func (a *App) imageSourceFor(d *buffers.Doc) ui.ImageSource {
	if d == nil || !d.IsImage {
		return nil
	}
	key := fmt.Sprintf("%s|%d|%d", d.Rel, d.DiskSize, d.DiskMod.UnixNano())
	if a.imageCache == nil {
		a.imageCache = map[string]imageCacheEntry{}
	}
	if e, ok := a.imageCache[d.Rel]; ok && e.key == key {
		return e.src
	}
	src, _ := ui.DecodeImage(d.ImageData)
	a.imageCache[d.Rel] = imageCacheEntry{src: src, key: key}
	return src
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

	// pendingRoot is a project transport to open on the first view run
	// (when ui.Current() is available for posting).
	pendingRoot transport.Transport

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
	gitStatus    *ui.Signal[*gitsvc.Status]
	diagCount    *ui.Signal[int]
	// Problems panel (problems.go): visibility, a version bumped on
	// every diagnostics recount (so the panel re-reads buffer docs),
	// the list selection, and the flattened grouped rows memo.
	showProblems    *ui.Signal[bool]
	problemsVer     *ui.Signal[int]
	problemSel      *ui.Signal[string]
	problemRowsMemo *ui.Memo[[]problemRow]
	// Blame panel: visibility, the file whose committed lines are
	// shown, its blame rows (nil while loading or on error), the
	// fetch error text ("" = none), whether the file had unsaved
	// changes when blame ran, and the list selection.
	showBlame  *ui.Signal[bool]
	blameRel   *ui.Signal[string]
	blameLines *ui.Signal[[]gitsvc.BlameLine]
	blameErr   *ui.Signal[string]
	blameDirty *ui.Signal[bool]
	blameSel   *ui.Signal[string]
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
	// pickIdentityFile, when set, replaces the native file dialog in
	// the SSH panel (tests); nil uses mygo.Dialog.Open (files).
	pickIdentityFile func() (string, bool)
	// confirmDialog, when set, replaces confirmAction's native
	// message dialog (tests drive Close Remote's dirty confirm).
	confirmDialog func(message, okLabel string) bool
	quitWired     bool // window OnClose quit-confirm registration done (View)
	sidebarW      *ui.Signal[float32]
	bottomPanelH  *ui.Signal[float32]
	// Bottom-panel grip pill drag state (view.go): on the
	// App so it survives re-renders mid-drag.
	gripDragOn     bool
	gripStartY     float32
	gripStartH     float32
	gripSideOn     bool
	gripSideStartX float32
	gripSideStartW float32
	diffRel        *ui.Signal[string]

	wired         map[string]bool
	pendingGoto   map[string]editor.Pos
	pendingScroll map[string]int // first visible line (0-based) pending editor mount, restored with pendingGoto
	diffState     *editor.DiffState
	backStack     []jumpEntry
	fwdStack      []jumpEntry
	gitTimer      *time.Timer

	// VS Code-style activity bar view: "explorer" | "search" | "git".
	activity *ui.Signal[string]

	// themeMode selects the classic theme: "system" (default, follows
	// the OS appearance live) | "dark" | "light" forced. VSGO_THEME
	// seeds it; the activity-bar button cycles it.
	themeMode *ui.Signal[string]

	// Search view state.
	searchQuery   *ui.Signal[string]
	searchResults *ui.Signal[[]searchHit]
	searchSel     *ui.Signal[string]

	// Source Control selection (single click opens the diff).
	gitSel *ui.Signal[string]
	// Git operation state for the SCM panel: gitBusy names the running
	// operation ("Fetching"…) and disables the branch buttons; the
	// branch panel lists Branches; COMMITS is Log(20); commitStat is
	// the `git show --stat` summary card ("" = hidden).
	gitBusy     *ui.Signal[string]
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
	// commitFiles is the clicked commit's file list (clickable rows
	// in the stat card); commitDiff holds the rel of an open
	// standalone commit diff in DiffView ("" = closed).
	commitFiles *ui.Signal[[]gitsvc.CommitFile]
	commitDiff  *ui.Signal[string]
	// fileHunks is the selected SCM file's unstaged hunks (nil/empty
	// hides the Hunks section).
	fileHunks *ui.Signal[[]gitsvc.Hunk]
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
	// Remote-folder browser (sshpanel.go): a temporary transport
	// kept only while browsing, closed on panel close / formal
	// connect / re-browse.
	sshBrowseOpen      *ui.Signal[bool]
	sshBrowsePath      *ui.Signal[string]
	sshBrowseEntries   *ui.Signal[[]transport.DirEntry]
	sshBrowseErr       *ui.Signal[string]
	sshBrowseLoading   *ui.Signal[bool]
	sshBrowseTransport transport.Transport
	sshBrowseGen       int
	// Remote folder browser (remote_open.go): lists subdirectories
	// of the CURRENT remote project root over the live transport
	// (no temporary connection, unlike sshBrowse* above). Selecting
	// a folder switches the single window to that root by redialing.
	// remoteBrowseAbs is the optional absolute-path override input.
	remoteBrowseOpen    *ui.Signal[bool]
	remoteBrowsePath    *ui.Signal[string]
	remoteBrowseEntries *ui.Signal[[]transport.DirEntry]
	remoteBrowseErr     *ui.Signal[string]
	remoteBrowseLoading *ui.Signal[bool]
	remoteBrowseAbs     *ui.Signal[string]
	remoteBrowseGen     int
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
	pickerMode  *ui.Signal[string] // "files" | "commands" | "locations" | "symbols" | "line"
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

	// Persistence (settings.go): loaded in New, saved on changes.
	settings     Settings
	settingsFile string
	settingsMod  time.Time // mtime recorded at load/save (external-change check)
	saveTimer    *time.Timer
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
	restoredLast bool
	projectKey   string // settings session key of the current project
	previewRel   string // rel of the transient (preview) tab, "" for none
	// folder is the current project's .vsgo/settings.json subset (read
	// through the project Transport on open); reset per project.
	folder folderPrefs
	// viewCtx is the window context, captured by View so project
	// changes can re-apply the theme outside a View build (folders can
	// override the theme mode).
	viewCtx *ui.Context

	// Search polish state.
	searchRan       *ui.Signal[bool]
	searchRunning   *ui.Signal[bool]
	searchMatchCase *ui.Signal[bool]
	searchWord      *ui.Signal[bool]
	searchRegex     *ui.Signal[bool]
	replaceQuery    *ui.Signal[string]
	// Search request generation: every scheduled/new search bumps it,
	// and a result whose generation is no longer current is dropped
	// (a slow, old search must not overwrite a newer one).
	searchGen int
	// include/exclude glob filters (comma-separated, rg -g semantics).
	searchInclude *ui.Signal[string]
	searchExclude *ui.Signal[string]
	searchCapped  *ui.Signal[bool]
	searchTimer   *time.Timer
	searchFocus   bool // plain: consume on next searchView build
	searchInputEl ui.Element
	// searchListEl is the results list, focused by Down from the query
	// (the picker's field-keeps-focus shape is not used here: the
	// search list is a normal focusable list).
	searchListEl    ui.Element
	searchCollapsed map[string]bool
	searchFoldVer   *ui.Signal[int]
	searchRowsMemo  *ui.Memo[[]searchRow]
	commitMsg       *ui.Signal[string]

	// Editor views (T-0022/T-0017): Markdown preview toggle, the
	// decoded-image cache (keyed by rel+size+modtime), a version bump
	// when an image reloads externally, the live tree element (for
	// Reveal scrolling), and the guard that stops Reveal's tree
	// selection from re-opening the active file as a preview.
	mdPreview    *ui.Signal[bool]
	imageVer     *ui.Signal[int]
	imageCache   map[string]imageCacheEntry
	mermaidCache map[string]mermaidCacheEntry
	treeEl       *ui.TreeElement[workspace.Node, string]
	revealGuard  bool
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
		searchRan:       ui.NewSignal(false),
		searchRunning:   ui.NewSignal(false),
		searchMatchCase: ui.NewSignal(false),
		searchWord:      ui.NewSignal(false),
		searchRegex:     ui.NewSignal(false),
		replaceQuery:    ui.NewSignal(""),
		searchInclude:   ui.NewSignal(""),
		searchExclude:   ui.NewSignal(""),
		searchCapped:    ui.NewSignal(false),
		commitMsg:       ui.NewSignal(""),
		searchCollapsed: map[string]bool{},
		searchFoldVer:   ui.NewSignal(0),
		hasProject:      ui.NewSignal(false),
		treeSel:         ui.NewSignal(""),
		treeOpen:        ui.NewSet[string](),
		projectName:     ui.NewSignal(""),
		rootsVersion:    ui.NewSignal(0),
		tabs:            ui.NewSignalFunc([]*buffers.Doc(nil), func(a, b []*buffers.Doc) bool { return slices.Equal(a, b) }),
		activeRel:       ui.NewSignal(""),
		gitStatus:       ui.NewSignal(gitsvcEmpty()),
		diagCount:       ui.NewSignal(0),
		showProblems:    ui.NewSignal(false),
		problemsVer:     ui.NewSignal(0),
		problemSel:      ui.NewSignal(""),
		showErrors:      ui.NewSignal(false),
		showBlame:       ui.NewSignal(false),
		blameRel:        ui.NewSignal(""),
		blameLines:      ui.NewSignalFunc([]gitsvc.BlameLine(nil), func(x, y []gitsvc.BlameLine) bool { return slices.Equal(x, y) }),
		blameErr:        ui.NewSignal(""),
		blameDirty:      ui.NewSignal(false),
		blameSel:        ui.NewSignal(""),
		errorEntries:    ui.NewSignalFunc([]errorEntry(nil), func(x, y []errorEntry) bool { return slices.Equal(x, y) }),
		serverText:      ui.NewSignal(""),
		lspStates:       ui.NewSignalFunc[map[string]string](nil, maps.Equal),
		remoteHost:      ui.NewSignal(""),
		remoteState:     ui.NewSignal(""),
		sidebarW:        ui.NewSignal[float32](sidebarDefaultWidth),
		bottomPanelH:    ui.NewSignal[float32](bottomPanelDefaultHeight),
		diffRel:         ui.NewSignal(""),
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
		searchQuery:     ui.NewSignal(""),
		searchResults:   ui.NewSignalFunc([]searchHit(nil), func(a, b []searchHit) bool { return slices.Equal(a, b) }),
		searchSel:       ui.NewSignal(""),
		gitSel:          ui.NewSignal(""),
		gitBusy:         ui.NewSignal(""),
		branchPanel:     ui.NewSignal(false),
		branchSel:       ui.NewSignal(""),
		commitStat:      ui.NewSignal(""),
		commitDiff:      ui.NewSignal(""),
		commitSel:       ui.NewSignal(""),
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
		mdPreview:       ui.NewSignal(false),
		imageVer:        ui.NewSignal(0),
		imageCache:      map[string]imageCacheEntry{},
		pickerLoading:   ui.NewSignal(false),
	}
	a.settingsMod = settingsFileModTime(settingsFile)
	a.captureSyncSnapshot(st) // merge-layer sync point 1: initial load (settings_merge.go)
	a.startSettingsWatch()
	// Host-key trust prompt signals (assigned here, not in the literal
	// above, to keep its alignment group untouched): nil until a
	// panel dial fails closed with an unknown/changed host key.
	a.sshTrustUnknown = ui.NewSignal[*transport.UnknownHostKeyError](nil)
	a.sshTrustMismatch = ui.NewSignal[*transport.HostKeyMismatchError](nil)
	a.sshConnecting = ui.NewSignal(false)
	a.sshPanelForm = ui.NewSignal(true) // T-0052: form until the open-time reset proves saved hosts exist
	a.sshBrowseOpen = ui.NewSignal(false)
	a.sshBrowsePath = ui.NewSignal(".")
	a.sshBrowseEntries = ui.NewSignalFunc([]transport.DirEntry(nil), func(x, y []transport.DirEntry) bool { return slices.Equal(x, y) })
	a.sshBrowseErr = ui.NewSignal("")
	a.sshBrowseLoading = ui.NewSignal(false)
	a.remoteBrowseOpen = ui.NewSignal(false)
	a.remoteBrowsePath = ui.NewSignal(".")
	a.remoteBrowseEntries = ui.NewSignalFunc([]transport.DirEntry(nil), func(x, y []transport.DirEntry) bool { return slices.Equal(x, y) })
	a.remoteBrowseErr = ui.NewSignal("")
	a.remoteBrowseLoading = ui.NewSignal(false)
	a.remoteBrowseAbs = ui.NewSignal("")
	a.sshImportedHosts = ui.NewSignalFunc([]transport.SSHConfigHostEntry(nil), func(a, b []transport.SSHConfigHostEntry) bool { return slices.Equal(a, b) })
	a.branches = ui.NewSignalFunc([]gitsvc.Branch(nil), func(x, y []gitsvc.Branch) bool { return slices.Equal(x, y) })
	a.commits = ui.NewSignalFunc([]gitsvc.LogCommit(nil), func(x, y []gitsvc.LogCommit) bool { return slices.Equal(x, y) })
	a.commitFiles = ui.NewSignalFunc([]gitsvc.CommitFile(nil), func(x, y []gitsvc.CommitFile) bool { return slices.Equal(x, y) })
	a.fileHunks = ui.NewSignalFunc([]gitsvc.Hunk(nil), func(x, y []gitsvc.Hunk) bool { return slices.Equal(x, y) })
	a.setSidebarWidth(st.SidebarWidth)
	a.setBottomPanelHeight(st.BottomPanelHeight)
	a.searchRowsMemo = ui.NewMemoFunc(func() []searchRow {
		_ = a.searchFoldVer.Get()
		return buildSearchRows(a.searchResults.Get(), a.searchCollapsed)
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
		case "commands":
			return filterPickItems(pickItemsFromCommands(a.commandList()), query)
		case "symbols":
			return filterPickItems(a.symItems, query)
		case "line":
			return a.linePickItems(query)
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
func (a *App) OpenProjectSoon(t transport.Transport) { a.pendingRoot = t }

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

// activeDoc returns the active buffer doc, or nil. For handlers.
func (a *App) activeDoc() *buffers.Doc {
	rel := a.activeRel.Peek()
	if rel == "" || a.bufs == nil {
		return nil
	}
	d, _ := a.bufs.Get(rel)
	return d
}

// activeDocBound is activeDoc for bindings: it reads the signal with Get
// so a Dynamic/binding re-runs when the active tab changes.
func (a *App) activeDocBound() *buffers.Doc {
	rel := a.activeRel.Get()
	if rel == "" || a.bufs == nil {
		return nil
	}
	d, _ := a.bufs.Get(rel)
	return d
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

func (a *App) openProject(t transport.Transport) {
	a.closeWatcher() // previous project's watcher dies with its ctx below
	if a.lspCancel != nil {
		a.lspCancel()
	}
	if a.lspm != nil {
		a.lspm.Close()
	}
	if a.proj != nil {
		_ = a.proj.T.Close()
	}
	a.proj = workspace.NewProject(t)
	a.bufs = buffers.NewManager(t)
	a.git = gitsvc.New(t)
	a.lspm = lsp.NewManager(t)
	if len(a.settings.ServerOverrides) > 0 {
		a.lspm.CommandOverride = a.settings.ServerOverrides
	}
	// Deliberately no lspm.Logf: routine server logs (encoding
	// negotiated, server exited…) are not user prompts — showing
	// each as a toast made the bottom of the window flash constantly.
	a.lspm.OnServerState = func(spec string, running bool, err error) {
		a.postRun(func() {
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
	a.lspm.OnDiagnostics = func(uri string, diags []editor.Diagnostic) {
		a.postRun(func() {
			doc, ok := a.bufs.ByURI(uri)
			if !ok {
				return
			}
			doc.SetDiagnostics(diags)
			doc.State.SetDiagnostics(doc.Buffer.Version(), diags)
			a.recountDiagnostics()
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.lspCtx, a.lspCancel = ctx, cancel
	go a.lspm.SyncLoop(ctx)
	go a.pollExternal(ctx, a.bufs)
	// Local projects additionally get the fsnotify watcher
	// (watcher.go); remote projects rely on pollExternal above.
	// Both live on this same ctx, cancelled at the next switch.
	if lt, isLocal := t.(*transport.Local); isLocal {
		a.watcher = a.startLocalWatcher(ctx, lt, a.proj, a.bufs)
	}

	a.hasProject.Set(true)
	a.projectName.Set(t.RootAbs())
	a.projectKey = projectKeyFor(t)
	// Folder-level settings (T-0018): .vsgo/settings.json through this
	// project's Transport, so a remote project reads the remote file.
	// Only window-independent fields override user preferences; the
	// theme is re-applied here because it may now differ.
	a.folder = loadFolderPrefs(t)
	a.applyThemeNow()
	if _, isLocal := t.(*transport.Local); isLocal {
		a.recordRecent(RecentProject{Kind: "local", Path: t.RootAbs()})
	}
	a.tabs.Set(nil)
	// The commit card belongs to the previous project; it must not
	// survive a project switch (T-0042).
	a.closeCommitStat()
	a.activeRel.Set("")
	a.diffRel.Set("")
	a.serverText.Set("") // stale LSP/SSH status never survives a project switch
	a.lspStates.Set(nil)
	a.mru = nil         // session-local, but never across projects
	a.warnedLarge = nil // per-project large-file toasts re-arm
	a.mruVer.Update(func(v int) int { return v + 1 })
	a.backStack, a.fwdStack = nil, nil
	a.wired = map[string]bool{}
	a.pendingGoto = map[string]editor.Pos{}
	a.pendingScroll = map[string]int{}
	a.rootsVersion.Update(func(v int) int { return v + 1 })
	a.restoreSession()
	a.syncWatches() // root (+ session-expanded dirs) under watch now
	// treeOpen is final for this open: prefetch root + expanded
	// listings off the UI thread so first paint/expand is a cache hit.
	a.prefetchTree(ctx, a.proj)
	a.refreshGit()
	if a.activity.Peek() == "git" {
		a.refreshCommits()
	}
	// Opening any project drops the previous remote session; SSH call
	// sites re-mark the new one after this returns (markRemoteConnected).
	a.resetRemoteSession()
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
}

// remoteDisconnect closes the SSH transport but keeps the project and
// every open document (including unsaved edits) in place. Saves then
// fail through the dead transport and surface the usual save toast;
// the banner offers Reconnect.
func (a *App) remoteDisconnect() {
	if a.remoteHost.Peek() == "" {
		a.toastMsg("No remote SSH session to disconnect.")
		return
	}
	if a.proj != nil && a.proj.T != nil {
		_ = a.proj.T.Close()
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

// confirmCloseRemote asks the destructive-action question (native
// dialog in production; confirmDialog seam in tests).
func (a *App) confirmCloseRemote(message, okLabel string) bool {
	if a.confirmDialog != nil {
		return a.confirmDialog(message, okLabel)
	}
	return confirmAction(a, message, okLabel)
}

// clearRemoteProject closes the remote project entirely and returns
// to the welcome page (Close Remote): dirty buffers confirm first,
// then the transport, LSP, buffers, tree and git state are torn
// down — the mirror of openProject's reset segment. The SSH
// settings.Last is cleared so the next launch does not auto-redial
// this host; Recent (including the SSH profile) and per-project
// Sessions intentionally survive, as they do across project switches.
// No saveSessionSoon: closing must not leave a session snapshot
// behind for the welcome state.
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
	a.closeSSHBrowser()
	a.closeWatcher()
	if a.sshDialCancel != nil {
		a.sshDialCancel()
		a.sshDialCancel = nil
	}
	a.sshConnecting.Set(false)
	if a.lspCancel != nil {
		a.lspCancel()
		a.lspCancel = nil
	}
	a.lspCtx = nil
	if a.lspm != nil {
		a.lspm.Close()
		a.lspm = nil
	}
	_ = a.proj.T.Close()
	a.proj = nil
	a.bufs = nil
	a.git = nil
	a.folder = folderPrefs{}
	a.applyThemeNow() // folder override gone: user theme applies again
	a.hasProject.Set(false)
	a.projectName.Set("")
	a.projectKey = ""
	a.treeSel.Set("")
	a.treeOpen.Clear()
	a.rootsVersion.Update(func(v int) int { return v + 1 })
	a.tabs.Set(nil)
	a.activeRel.Set("")
	a.diffRel.Set("")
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
	a.diagCount.Set(0)
	a.problemsVer.Update(func(v int) int { return v + 1 })
	a.problemSel.Set("")
	a.gitStatus.Set(gitsvcEmpty())
	a.gitSel.Set("")
	a.gitBusy.Set("")
	a.branches.Set(nil)
	a.branchPanel.Set(false)
	a.branchSel.Set("")
	a.commits.Set(nil)
	a.closeCommitStat()
	if a.settings.Last != nil && a.settings.Last.Kind == "ssh" {
		a.settings.Last = nil
		a.saveSettings()
	}
	a.resetRemoteSession()
	a.toastMsg("Remote project closed.")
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
				continue // deleted on the host since: skip quietly
			}
		}
		d, ok := a.bufs.Get(s.Rel)
		if !ok {
			continue
		}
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
func (a *App) redialRemote(cfg transport.SSHConfig, label string, docs []remoteDocSnapshot, active string, successToast func(host string) string, errPrefix string) {
	a.remoteState.Set(remoteStateReconnecting)
	a.dialSSHHandled(cfg, func(t transport.Transport) {
		a.openProject(t)
		a.restoreRemoteDocs(docs, active)
		a.markRemoteConnected(cfg, label, t)
		a.serverText.Set("SSH " + a.remoteHost.Peek())
		if successToast != nil {
			a.toastMsg(successToast(a.remoteHost.Peek()))
		}
	}, func(err error) {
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
		a.remoteState.Set(remoteStateDisconnected)
		a.prefillSSHPanel(cfg, label)
		a.sshRoot.Set(target) // prefill already wrote cfg.Root; keep the target explicit
		a.sshOpen.Set(true)
		a.toastMsg("open remote folder: this session used a password that is not saved; enter it in the SSH panel to open " + target + ".")
		return
	}
	a.saveSessionSoon() // snapshot the OLD root's session before openProject switches keys
	a.redialRemote(cfg, label, nil, "", func(host string) string {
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
		a.remoteState.Set(remoteStateDisconnected)
		a.prefillSSHPanel(cfg, label)
		a.sshOpen.Set(true)
		a.toastMsg("reconnect: this session used a password that is not saved; enter it in the SSH panel.")
		return
	}
	a.saveSessionSoon() // snapshot tabs before openProject rebuilds the stack
	docs := a.captureRemoteDocs()
	active := a.activeRel.Peek()
	a.redialRemote(cfg, label, docs, active, func(host string) string {
		return "Reconnected to " + host
	}, "reconnect: ")
}

// projectKeyFor is the settings-session key of a transport's project.
func projectKeyFor(t transport.Transport) string {
	if _, ok := t.(*transport.SSH); ok {
		return "ssh|" + t.RootAbs()
	}
	return "local|" + t.RootAbs()
}

// recordRecent folds r into the persisted recents (and Last) and saves.
func (a *App) recordRecent(r RecentProject) {
	a.settings.recordRecent(r)
	a.saveSettings()
}

// restoreLastProject reopens the project left open at quit (locally
// at once; over SSH by redialing with the saved, passwordless-target).
// Runs once, at the first View, before the pending-root handling.
func (a *App) restoreLastProject() {
	if a.restoredLast {
		return
	}
	a.restoredLast = true
	a.consumeCrashNotice()
	// An explicit startup hand-off (-project/VSGO_PROJECT or
	// positional paths via OpenLaunchPaths, T-0057/A1) wins over
	// the last session — otherwise a local restore would silently
	// overwrite pendingRoot (and an SSH restore would land later
	// and replace the handed-off project).
	if a.pendingRoot != nil || len(a.pendingFiles) > 0 {
		return
	}
	if !a.restoreLastEnabled() {
		return // welcome page only; Close Remote's nil-ing of Last is unchanged
	}
	last := a.settings.Last
	if last == nil {
		return
	}
	switch last.Kind {
	case "local":
		if lt, err := transport.NewLocal(last.Path); err == nil {
			a.pendingRoot = lt
		}
	case "ssh":
		cfg := transport.SSHConfig{
			Host: last.Host, User: last.User, Port: last.Port,
			IdentityFile: last.Key, Root: last.Root,
			Logf: a.sshLogf,
		}
		a.postRun(func() {
			a.serverText.Set("connecting to " + last.Host + "…")
			a.remoteState.Set(remoteStateConnecting)
		})
		a.dialSSHHandled(cfg, func(t transport.Transport) {
			a.openProject(t)
			a.markRemoteConnected(cfg, last.Host, t)
			a.serverText.Set("SSH " + a.remoteHost.Peek())
		}, func(err error) {
			a.remoteState.Set(remoteStateDisconnected)
			a.toastError(err.Error())
		})
	}
}

// restoreSession gives a reopened project its files back: expanded
// folders, the sidebar view, and the tabs that were open. Saved
// carets and first-visible lines ride the same pending path as a
// jump: pendingGoto/pendingScroll are consumed when the editor View
// for the file first mounts (see view.go), so restoration lands even
// though the editor does not exist yet here.
func (a *App) restoreSession() {
	ses, ok := a.settings.Sessions[a.projectKey]
	if !ok || a.bufs == nil {
		return
	}
	for _, rel := range ses.Expanded {
		a.treeOpen.Add(rel)
	}
	switch ses.Activity {
	case "explorer", "search", "git":
		a.activity.Set(ses.Activity)
	}
	lastOpened := ""
	for _, rel := range ses.OpenFiles {
		if _, err := a.proj.T.Stat(rel); err != nil {
			continue // deleted since: skip quietly
		}
		d := a.openRel(rel, nil, false)
		if d == nil {
			continue
		}
		lastOpened = rel
		if d.IsImage {
			continue // no editor State: nothing to restore into
		}
		if cur, ok := ses.Cursors[rel]; ok {
			if a.pendingGoto == nil {
				a.pendingGoto = map[string]editor.Pos{}
			}
			a.pendingGoto[rel] = editor.Pos{Line: cur.Line, Col: cur.Col}
		}
		if line, ok := ses.Scrolls[rel]; ok {
			if a.pendingScroll == nil {
				a.pendingScroll = map[string]int{}
			}
			a.pendingScroll[rel] = line
		}
	}
	active := ses.Active
	if _, ok := a.bufs.Get(active); !ok {
		active = lastOpened
	}
	if active != "" {
		a.activeRel.Set(active)
		a.diffRel.Set("")
	}
	for _, rel := range ses.Transient {
		if d, ok := a.bufs.Get(rel); ok {
			d.Transient = true
			a.previewRel = rel
		}
	}
}

// saveSessionSoon snapshots the current session (open files, active,
// expanded folders, sidebar view, and each wired editor's caret and
// first visible line) into the settings for the next open. Docs
// without an editor State (images, binaries, never-wired previews)
// contribute no cursor/scroll entry.
func (a *App) saveSessionSoon() {
	if a.projectKey == "" || a.bufs == nil {
		return
	}
	var files, transient []string
	var cursors map[string]FileCursor
	var scrolls map[string]int
	for _, d := range a.bufs.Docs() {
		files = append(files, d.Rel)
		if d.Transient {
			transient = append(transient, d.Rel)
		}
		if d.State == nil {
			continue
		}
		if cursors == nil {
			cursors = map[string]FileCursor{}
			scrolls = map[string]int{}
		}
		pos := d.State.CursorPos()
		cursors[d.Rel] = FileCursor{Line: pos.Line, Col: pos.Col}
		first, _ := d.State.VisibleLines()
		scrolls[d.Rel] = first
	}
	if a.settings.Sessions == nil {
		a.settings.Sessions = map[string]Session{}
	}
	a.settings.Sessions[a.projectKey] = Session{
		OpenFiles: files,
		Transient: transient,
		Active:    a.activeRel.Peek(),
		Expanded:  a.treeOpen.PeekKeys(),
		Activity:  a.activity.Peek(),
		Cursors:   cursors,
		Scrolls:   scrolls,
	}
	a.saveSettingsSoon()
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
func (a *App) pollExternal(ctx context.Context, bufs *buffers.Manager) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.pollExternalOnce(bufs)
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
func (a *App) pollExternalOnce(bufs *buffers.Manager) {
	if bufs == nil {
		return
	}
	a.postRun(func() { a.syncWatches() })
	for _, d := range bufs.Docs() {
		snap, changed := bufs.FetchExternal(d)
		if !changed {
			continue
		}
		doc := d
		a.postRun(func() {
			switch bufs.ApplyExternal(doc, snap) {
			case buffers.Reloaded, buffers.ReloadConflict:
				a.rootsVersion.Update(func(v int) int { return v + 1 })
				if doc.IsImage {
					a.imageVer.Update(func(v int) int { return v + 1 })
				}
				a.refreshGitSoon()
			}
		})
	}
}

// refreshGit re-reads git status in the background and publishes it.
// On a remote project a failed status whose transport probe also fails
// is treated as a lost connection (the gitTimer path is the periodic
// heartbeat the state machine listens to); the previous state must have
// been connected so a not-a-repo folder is not mistaken for a drop.
func (a *App) refreshGit() {
	if a.git == nil {
		return
	}
	git := a.git
	var t transport.Transport
	if a.proj != nil {
		t = a.proj.T
	}
	go func() {
		st := git.Refresh(context.Background())
		lost := false
		if st.NotRepo && t != nil {
			if _, err := t.Stat("."); err != nil {
				lost = true
			}
		}
		a.postRun(func() {
			a.gitStatus.Set(st)
			if sel := a.gitSel.Peek(); sel != "" {
				a.loadFileHunks(sel)
			}
			if lost && a.remoteHost.Peek() != "" && a.remoteState.Peek() == remoteStateConnected {
				a.remoteState.Set(remoteStateDisconnected)
				a.toastRateLimited("SSH connection lost; use Reconnect in the banner.")
			}
			// bufs is nil after Close Remote / project teardown;
			// this completion may land after that (found by the
			// macOS CI run of TestCloseRemoteReturnsToWelcome).
			if a.bufs != nil {
				for _, d := range a.bufs.Docs() {
					a.attachBase(d)
				}
			}
		})
	}()
}

func (a *App) refreshGitSoon() {
	if a.gitTimer != nil {
		a.gitTimer.Stop()
	}
	a.gitTimer = time.AfterFunc(300*time.Millisecond, func() { a.refreshGit() })
}

// attachBase fetches the HEAD text for a doc and installs it as DiffBase.
func (a *App) attachBase(d *buffers.Doc) {
	git := a.git
	go func() {
		base, ok := git.BaseText(context.Background(), d.Rel)
		a.postRun(func() {
			if !ok {
				d.State.DiffBase = nil
			} else {
				baseBuf := editor.NewBuffer(base)
				baseBuf.SetLanguage(editor.LanguageFor(d.Rel))
				d.State.DiffBase = baseBuf
			}
			d.State.Refresh()
		})
	}()
}

// wireEditor attaches LSP callbacks to a doc's editor state, once.
func (a *App) wireEditor(d *buffers.Doc) {
	if a.wired[d.Rel] {
		return
	}
	a.wired[d.Rel] = true
	if d.State.Theme == nil {
		d.State.Theme = classicEditorTheme
	}
	// Effective editor preferences: folder .vsgo/settings.json (when it
	// set the field) over the user settings; nil/0 keep the framework
	// defaults (State.SoftWrap off, TabSize per language).
	if p := a.effectiveSoftWrapPtr(); p != nil {
		d.State.SoftWrap = *p
	}
	if ts := a.effectiveTabSize(); ts > 0 {
		d.State.TabSize = ts
	}
	if fs := a.settings.EditorFontSize; fs > 0 {
		d.State.Font.Size = float32(fs)
	}
	a.applyFontPrefsToState(d.State)
	ctx := a.lspCtx
	mgr := a.lspm
	d.State.OnCompletion = func(r editor.CompletionRequest) {
		uri, offset, explicit := d.URI(), r.Offset, r.Explicit
		prefixLen := len(r.Prefix)
		go func() {
			items, err := mgr.Completion(ctx, uri, offset, explicit)
			if err != nil || len(items) == 0 {
				return
			}
			a.postRun(func() { d.State.ShowCompletions(offset-prefixLen, items) })
		}()
	}
	d.State.OnHover = func(r editor.HoverRequest) {
		uri, offset := d.URI(), r.Offset
		go func() {
			text, start, end, ok := mgr.Hover(ctx, uri, offset)
			if !ok {
				return
			}
			a.postRun(func() { d.State.ShowHover(start, end, text, nil) })
		}()
	}
	d.State.OnDefinition = func(offset int) {
		a.gotoDefinition(d, offset)
	}
	d.State.ContextMenu = func(m *ui.Menu) {
		// Find/Replace have no registry entry: they are framework
		// editor commands (editor.Find/FindReplace via State.Run)
		// whose chords live in the editor's DefaultBindings, so
		// their menu accelerators stay literal here (B4 owns the
		// editor command group). The rest take their chords from
		// the command registry — the single source View registers.
		m.Item("Find").Shortcut(ui.Cmd, ui.KeyF).OnClick(func() { d.State.Run(editor.Find) })
		m.Item("Replace").Shortcut(ui.Cmd, ui.KeyH).OnClick(func() { d.State.Run(editor.FindReplace) })
		m.Separator()
		defCmd, _ := a.commandByID("editor.action.revealDefinition")
		m.Item("Go to Definition").Shortcut(defCmd.DefaultMods, defCmd.DefaultKey).OnClick(func() { a.gotoDefinition(d, d.State.Cursor()) })
		refCmd, _ := a.commandByID("editor.action.referenceSearch")
		m.Item("Find All References").Shortcut(refCmd.DefaultMods, refCmd.DefaultKey).OnClick(func() { a.findReferences(d, d.State.Cursor()) })
		m.Separator()
		fmtCmd, _ := a.commandByID("editor.action.formatDocument")
		m.Item("Format Document").Shortcut(fmtCmd.DefaultMods, fmtCmd.DefaultKey).OnClick(func() { a.FormatActive() })
		wrapCmd, _ := a.commandByID("editor.action.toggleWordWrap")
		m.Item("Toggle Word Wrap").Shortcut(wrapCmd.DefaultMods, wrapCmd.DefaultKey).OnClick(func() { a.toggleSoftWrap(d) })
		saveCmd, _ := a.commandByID("workbench.action.files.save")
		m.Item("Save").Shortcut(saveCmd.DefaultMods, saveCmd.DefaultKey).OnClick(func() { a.saveDoc(d) })
	}
	// Editor overlay: built-in reservations (Cmd+P for the file
	// finder; Alt+Z off macOS so the window toggle is the single
	// wrap flip) plus the keybindings.json editor.* translation.
	// A user editor row on a reserved chord makes the reservation
	// yield (translateEditorModel). See commands.go.
	d.State.Bindings = a.editorBindings()
}

// toggleSoftWrap flips word wrap for an open doc (editor context
// menu). The flip is folder-override aware: when the current folder
// sets wrap, the negated effective value is written to the folder
// file (toggleWordWrapSetting), so menu, Alt+Z and the palette all
// land in the same place.
func (a *App) toggleSoftWrap(d *buffers.Doc) {
	a.toggleWordWrap()
}

// toggleWordWrap is the Alt+Z / menu / palette flip with no doc in
// hand. It delegates to toggleWordWrapSetting (settings_ui.go), the
// single folder-aware writer.
func (a *App) toggleWordWrap() {
	a.toggleWordWrapSetting()
}

// toggleMarkdownPreview flips the read-only Markdown preview of the
// active .md/.markdown document (editor.action.markdownPreview).
// Other files say so instead of going blank.
func (a *App) toggleMarkdownPreview() {
	d := a.activeDoc()
	if d == nil {
		a.toastMsg("No active file to preview.")
		return
	}
	if !isMarkdownPath(d.Rel) {
		a.toastMsg("Not a Markdown file: " + d.Rel)
		return
	}
	a.mdPreview.Set(!a.mdPreview.Peek())
}

// setWordWrapSetting writes the user-level wrap preference (not a
// folder file) and applies the effective value to all open docs.
func (a *App) setWordWrapSetting(on bool) {
	v := on
	a.settings.EditorSoftWrap = &v
	a.applyEditorPrefs()
	a.saveSettingsSoon()
}

// openRel opens (or focuses) a file, optionally landing at pos.
func (a *App) openRel(rel string, pos *editor.Pos, pushJump bool) *buffers.Doc {
	if a.bufs == nil {
		return nil
	}
	d, err := a.bufs.Open(rel)
	if err != nil {
		a.toastError(err.Error())
		return nil
	}
	// Large-file advisory (T-0027): DiskSize came from the Stat
	// buffers.Open already did — no extra Stat here. Warns once
	// per rel per project, then opens normally. There is no
	// progress bar to show instead: Transport.Read is a whole-file
	// read and the framework has no streaming/progress primitive.
	if d.DiskSize > largeFileToastBytes && !a.warnedLarge[d.Rel] {
		if a.warnedLarge == nil {
			a.warnedLarge = map[string]bool{}
		}
		a.warnedLarge[d.Rel] = true
		a.toastMsg(fmt.Sprintf("%s is large (%d MiB) and may open slowly.", rel, d.DiskSize>>20))
	}
	if pushJump {
		a.pushCurrent()
	}
	// Picture previews are not text: no editor wiring, no LSP track,
	// no diff base, no goto landing. The tab/preview semantics are
	// the same as text files.
	if !d.IsImage {
		a.wireEditor(d)
		a.lspm.Track(d)
	}
	a.noteRecentFile(rel)
	a.tabs.Set(a.bufs.Docs())
	a.activeRel.Set(rel)
	a.diffRel.Set("")
	a.mdPreview.Set(false)
	if pos != nil && !d.IsImage {
		a.pendingGoto[rel] = *pos
	}
	// A permanent open pins the tab (preview replacement goes through
	// openPreviewRel, which re-marks it after this).
	d.Transient = false
	if a.previewRel == rel {
		a.previewRel = ""
	}
	if !d.IsImage {
		a.attachBase(d)
	}
	a.saveSessionSoon()
	return d
}

// openPreviewRel opens rel as the transient preview tab: the previous
// preview is closed (replaced) unless it was edited, in which case it
// is pinned permanently. Single clicks in the tree and search results
// preview; Enter/double-click, editing, the picker and jumps pin.
func (a *App) openPreviewRel(rel string, pos *editor.Pos) *buffers.Doc {
	if a.bufs == nil {
		return nil
	}
	if a.previewRel != "" && a.previewRel != rel {
		if pd, ok := a.bufs.Get(a.previewRel); ok {
			if pd.Buffer.Modified() {
				pd.Transient = false // edited previews stick
			} else {
				a.closeDocNow(pd.Rel)
			}
		}
		a.previewRel = ""
	}
	d := a.openRel(rel, pos, false)
	if d != nil {
		d.Transient = true
		a.previewRel = rel
		a.saveSessionSoon()
	}
	return d
}

func (a *App) pushCurrent() {
	cur := a.activeDoc()
	if cur == nil {
		return
	}
	a.backStack = append(a.backStack, jumpEntry{rel: cur.Rel, pos: cur.State.CursorPos()})
	if len(a.backStack) > 50 {
		a.backStack = a.backStack[1:]
	}
	a.fwdStack = nil
}

// gotoDefinition resolves the definition at offset and jumps to it.
func (a *App) gotoDefinition(d *buffers.Doc, offset int) {
	ctx := a.lspCtx
	uri := d.URI()
	go func() {
		locs, err := a.lspm.Definition(ctx, uri, offset)
		a.postRun(func() {
			if err != nil {
				a.toastError("definition: " + err.Error())
				return
			}
			if len(locs) == 0 {
				a.toastMsg("no definition")
				return
			}
			if len(locs) > 1 {
				a.openLocationsPicker(locs)
				return
			}
			a.jumpToLocation(locs[0])
		})
	}()
}

// jumpToLocation opens the target of an LSP location, converting its
// UTF-16 character column through the target file's line text.
func (a *App) jumpToLocation(loc lsp.Location) {
	rel, ok := a.proj.T.URIToRel(loc.URI)
	if !ok {
		a.toastMsg("definition is outside the project: " + loc.URI)
		return
	}
	d := a.openRel(rel, nil, true)
	if d == nil {
		return
	}
	snap := d.Snapshot()
	byteCol := 0
	if loc.Line >= 0 && loc.Line < snap.LineCount() {
		line := lsp.TrimLineEnding(snap.Line(loc.Line))
		if loc.Encoding == "utf-8" {
			byteCol = loc.Character
			if byteCol > len(line) {
				byteCol = len(line)
			}
		} else {
			byteCol = lsp.UTF16ColToByteCol(line, loc.Character)
		}
	}
	pos := editor.Pos{Line: loc.Line, Col: byteCol}
	a.pendingGoto[rel] = pos
	d.State.GoTo(pos)
}

// findReferences resolves references at offset and shows the picker.
func (a *App) findReferences(d *buffers.Doc, offset int) {
	ctx := a.lspCtx
	uri := d.URI()
	go func() {
		locs, err := a.lspm.References(ctx, uri, offset)
		a.postRun(func() {
			if err != nil {
				a.toastError("references: " + err.Error())
				return
			}
			if len(locs) == 0 {
				a.toastMsg("no references")
				return
			}
			if len(locs) == 1 {
				a.jumpToLocation(locs[0])
				return
			}
			a.openReferencesPicker(locs)
		})
	}()
}

// jumpBy moves through the jump stack (delta -1 back, +1 forward).
func (a *App) jumpBy(delta int) {
	var from, to *[]jumpEntry
	if delta < 0 {
		from, to = &a.backStack, &a.fwdStack
	} else {
		from, to = &a.fwdStack, &a.backStack
	}
	if len(*from) == 0 {
		return
	}
	next := (*from)[len(*from)-1]
	*from = (*from)[:len(*from)-1]
	if cur := a.activeDoc(); cur != nil {
		*to = append(*to, jumpEntry{rel: cur.Rel, pos: cur.State.CursorPos()})
	}
	a.openRel(next.rel, &next.pos, false)
}

// SaveActive writes the active doc.
func (a *App) SaveActive() {
	d := a.activeDoc()
	if d == nil {
		return
	}
	a.saveDoc(d)
}

func (a *App) saveDoc(d *buffers.Doc) {
	if d.IsImage {
		a.toastMsg("binary file, read-only preview")
		return
	}
	if err := a.bufs.Save(d); err != nil {
		a.toastError("save: " + err.Error())
		return
	}
	a.lspm.DidSave(d.URI())
	a.refreshGitSoon()
	if a.searchRan.Peek() {
		a.scheduleSearch()
	}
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
	go func() {
		base, ok := a.git.BaseText(context.Background(), d.Rel)
		if !ok {
			// No HEAD version (untracked/new file): diff against the
			// empty base so every line shows as added, as VS Code's
			// "Open Changes" does — instead of doing nothing.
			base = ""
		}
		a.postRun(func() {
			baseBuf := editor.NewBuffer(base)
			baseBuf.SetLanguage(editor.LanguageFor(d.Rel))
			ds := &editor.DiffState{Old: baseBuf, New: d.Buffer, Editable: true, Bindings: a.editorBindings()}
			a.applyEditorFontToDiffState(ds)
			a.diffState = ds
			a.commitDiff.Set("")
			a.diffRel.Set(d.Rel)
		})
	}()
}

// gitStageRel stages (or unstages) one path (the per-row SCM actions).
func (a *App) gitStageRel(rel string, stage bool) {
	if rel == "" || a.git == nil {
		a.toastMsg("Select a file in Source Control first.")
		return
	}
	git := a.git
	go func() {
		var err error
		if stage {
			err = git.Stage(context.Background(), rel)
		} else {
			err = git.Unstage(context.Background(), rel)
		}
		a.postRun(func() {
			if err != nil {
				a.toastError("git: " + err.Error())
				return
			}
			a.refreshGitSoon()
		})
	}()
}

// gitDiscardRel discards one path's worktree changes (the per-row
// SCM action); an untracked file is deleted instead, after
// confirmation.
func (a *App) gitDiscardRel(rel string) {
	if rel == "" || a.git == nil {
		a.toastMsg("Select a file in Source Control first.")
		return
	}
	st := a.gitStatus.Peek()
	fs, ok := st.Files[rel]
	if ok && fs.Untracked {
		if !confirmAction(a, fmt.Sprintf("Delete untracked file %s?", rel), "Delete") {
			return
		}
		t := a.proj.T
		go func() {
			err := t.Remove(rel)
			a.postRun(func() {
				if err != nil {
					a.toastError("delete: " + err.Error())
					return
				}
				a.gitSel.Set("")
				a.refreshGitSoon()
			})
		}()
		return
	}
	if !confirmAction(a, fmt.Sprintf("Discard changes to %s?", rel), "Discard") {
		return
	}
	git := a.git
	go func() {
		err := git.Discard(context.Background(), rel)
		a.postRun(func() {
			if err != nil {
				a.toastError("git: " + err.Error())
				return
			}
			a.refreshGitSoon()
		})
	}()
}

// gitCommitMessage commits the index with the Source Control message.
func (a *App) gitCommitMessage() {
	msg := strings.TrimSpace(a.commitMsg.Peek())
	if msg == "" {
		a.toastMsg("Enter a commit message first.")
		return
	}
	if a.git == nil {
		return
	}
	git := a.git
	go func() {
		err := git.Commit(context.Background(), msg)
		a.postRun(func() {
			if err != nil {
				a.toastError("commit: " + err.Error())
				return
			}
			a.commitMsg.Set("")
			a.refreshGit()
			a.refreshCommits()
			a.toastMsg("Committed")
		})
	}()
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
	if a.git == nil {
		return
	}
	if a.gitBusy.Peek() != "" {
		return
	}
	a.gitBusy.Set(busy)
	git := a.git
	go func() {
		err := fn(context.Background(), git)
		a.postRun(func() {
			a.gitBusy.Set("")
			if err != nil {
				a.toastError(gitErrorText(err))
				return
			}
			a.refreshGit()
			a.refreshCommits()
			if a.branchPanel.Peek() {
				a.loadBranches()
			}
			if done != nil {
				done()
			}
		})
	}()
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
		a.branchPanel.Set(false)
		a.invalidateTree()
		a.toastMsg("Switched to " + branch)
	})
}

// refreshCommits reloads the Source Control COMMITS list (Log 20).
func (a *App) refreshCommits() {
	if a.git == nil {
		return
	}
	git := a.git
	go func() {
		cs, err := git.Log(context.Background(), 20, a.settings.ScmAllBranches)
		if err != nil {
			return
		}
		a.postRun(func() { a.commits.Set(cs) })
	}()
}

// toggleBranchPanel opens (loading the list) or closes the inline
// branch picker under the SCM branch row.
func (a *App) toggleBranchPanel() {
	if a.branchPanel.Peek() {
		a.branchPanel.Set(false)
		return
	}
	a.branchPanel.Set(true)
	a.branchSel.Set("")
	a.loadBranches()
}

// loadBranches reloads the branch list for the inline branch panel.
func (a *App) loadBranches() {
	if a.git == nil {
		return
	}
	git := a.git
	go func() {
		bs, err := git.Branches(context.Background())
		a.postRun(func() {
			if err != nil {
				a.toastError("branches: " + err.Error())
				a.branchPanel.Set(false)
				return
			}
			a.branches.Set(bs)
		})
	}()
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
	return a.commitStat.Get() != "" && a.activity.Get() == "git" &&
		a.commitStatProject == a.currentProjectID()
}

// closeCommitStat dismisses the commit summary card (× button, the
// card's global Esc, leaving the git view, and project switches
// alike) and invalidates any in-flight showCommitStat fetch.
func (a *App) closeCommitStat() {
	a.commitStatGen++
	a.commitStatProject = ""
	a.commitStat.Set("")
	a.commitSel.Set("")
	a.commitFiles.Set(nil)
}

// showCommitStat fetches `git show --stat` for a history row into the
// summary card.
func (a *App) showCommitStat(hash string) {
	if a.git == nil || hash == "" {
		return
	}
	a.commitStatGen++
	gen := a.commitStatGen
	project := a.currentProjectID()
	a.commitStatProject = project
	git := a.git
	go func() {
		text, err := git.ShowStat(context.Background(), hash)
		files, ferr := git.CommitFiles(context.Background(), hash)
		a.postRun(func() {
			// A close, view switch, project switch, or a newer
			// click superseded this fetch while it ran (T-0042).
			if a.commitStatGen != gen || a.currentProjectID() != project {
				return
			}
			if err != nil {
				a.toastError("git show: " + err.Error())
				return
			}
			a.commitStat.Set(text)
			if a.commitSel.Peek() == hash {
				if ferr != nil {
					a.commitFiles.Set(nil)
				} else {
					a.commitFiles.Set(files)
				}
			}
		})
	}()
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
		if st := a.gitStatus.Peek(); st != nil {
			if fs, ok := st.Files[rel]; ok && fs.Dirty() {
				dirty = true
			}
		}
	}
	a.blameRel.Set(rel)
	a.blameLines.Set(nil)
	a.blameErr.Set("")
	a.blameDirty.Set(dirty)
	a.blameSel.Set("")
	a.showBlame.Set(true)
	git := a.git
	go func() {
		lines, err := git.Blame(context.Background(), rel)
		a.postRun(func() {
			if a.blameRel.Peek() != rel {
				return // superseded by a newer blame target
			}
			if err != nil {
				a.blameErr.Set(err.Error())
				return
			}
			a.blameLines.Set(lines)
		})
	}()
}

// blameRowID is the Blame list's row key for one line.
func blameRowID(bl gitsvc.BlameLine) string {
	return fmt.Sprintf("blame-%d", bl.Line)
}

// jumpToBlame permanently opens the blamed file and lands the caret
// on the line — the same landing jumpToProblem uses (openRel plus
// pendingGoto, with an immediate GoTo).
func (a *App) jumpToBlame(bl gitsvc.BlameLine) {
	rel := a.blameRel.Peek()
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
	go func() {
		before, after, err := git.CommitTextPair(context.Background(), hash, rel)
		a.postRun(func() {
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
			a.diffRel.Set("")
			a.closeCommitStat()
			a.commitDiff.Set(rel)
		})
	}()
}

// loadFileHunks refreshes the Hunks section for the SCM selection.
// Only tracked files with a worktree change have hunks: untracked
// files have no diff, and conflicted files are resolved in the
// editor, not by hunk apply.
func (a *App) loadFileHunks(rel string) {
	if a.git == nil || rel == "" {
		if a.fileHunks != nil {
			a.fileHunks.Set(nil)
		}
		return
	}
	if st := a.gitStatus.Peek(); st != nil && !st.NotRepo {
		fs, ok := st.Files[rel]
		if !ok || fs.Untracked || fs.Conflict || fs.Worktree == ' ' || fs.Worktree == '.' || fs.Worktree == 0 {
			a.fileHunks.Set(nil)
			return
		}
	}
	git := a.git
	go func() {
		hs, err := git.FileHunks(context.Background(), rel)
		a.postRun(func() {
			if a.gitSel.Peek() != rel {
				return
			}
			if err != nil {
				a.fileHunks.Set(nil)
				return
			}
			a.fileHunks.Set(hs)
		})
	}()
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
	rel := a.gitSel.Peek()
	if rel == "" || a.git == nil {
		a.toastMsg("Select a file in Source Control first.")
		return
	}
	git := a.git
	go func() {
		err := op(context.Background(), git, rel)
		a.postRun(func() {
			if err != nil {
				a.toastMsg("git: " + err.Error())
				return
			}
			a.refreshGitSoon()
			a.loadFileHunks(rel)
		})
	}()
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
}

func (a *App) closeDocNow(rel string) {
	a.lspm.Untrack(a.bufsPathURI(rel))
	a.bufs.Close(rel)
	delete(a.wired, rel)
	docs := a.bufs.Docs()
	a.tabs.Set(docs)
	if a.activeRel.Peek() == rel {
		next := ""
		if len(docs) > 0 {
			next = docs[len(docs)-1].Rel
		}
		a.activeRel.Set(next)
	}
	if a.diffRel.Peek() == rel {
		a.diffRel.Set("")
	}
	a.recountDiagnostics()
	a.saveSessionSoon()
}

// openProjectLocal opens a local directory (used by the folder dialog and
// the VSGO_PROJECT env var for smoke runs).
func (a *App) openProjectLocal(dir string) {
	lt, err := transport.NewLocal(dir)
	if err != nil {
		a.toastError(err.Error())
		return
	}
	a.openProject(lt)
}

func (a *App) bufsPathURI(rel string) string {
	if d, ok := a.bufs.Get(rel); ok {
		return d.URI()
	}
	return a.proj.T.RelURI(rel)
}
