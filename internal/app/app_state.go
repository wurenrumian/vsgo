package app

import (
	"context"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/lsp"
	"vsgo/internal/transport"
)

// editorTopBarLayout tracks the find bar's visibility and replacement row
// so the go-to-line bar can sit below it instead of overlapping.
type editorTopBarLayout struct {
	findOpen      *ui.Signal[bool]
	findReplacing *ui.Signal[bool]
}

// editorGroupsState holds the split-tree layout, per-group DOM handles,
// and tab-drag state.
type editorGroupsState struct {
	layout               *splitNode
	layoutVer            *ui.Signal[int]
	focusedGroupID       *ui.Signal[int]
	searchPreviewGroupID int // dedicated search preview group, 0 for none
	groupSeq             int
	primaryGroup         map[string]int
	editorEls            map[int]ui.Element
	stickyControllers    map[int]*stickyController
	editorTopBars        map[*editor.State]int
	openFindBars         map[*editor.State]*editor.FindBar
	openGoToBars         map[*editor.State]*editor.GoToLineBar
	findBarAnims         map[*editor.FindBar]*editorTopBarAnim
	goToBarStates        map[*editor.GoToLineBar]*editorGoToBarState
	jumpScrolls          map[*editor.State]*editorJumpScroll
	groupTabBars         map[int]ui.Element
	groupContents        map[int]ui.Element
	tabChips             map[int]map[string]ui.Element
	tabTitles            map[int]map[string]ui.Element
	tabScrolls           map[int]*ui.ScrollState
	tabDrag              *tabDragState
	tabDragVer           *ui.Signal[int]
	tabDragLayer         ui.Element
	tabDragGhost         ui.Element
}

// sshUIState holds the SSH connect panel, host-key trust prompts,
// in-flight dial deduplication, and remote directory browser state.
type sshUIState struct {
	sshOpen            *ui.Signal[bool]
	sshHost            *ui.Signal[string]
	sshUser            *ui.Signal[string]
	sshPort            *ui.Signal[string]
	sshKey             *ui.Signal[string]
	sshPass            *ui.Signal[string]
	sshRoot            *ui.Signal[string]
	sshImportedHosts   *ui.Signal[[]transport.SSHConfigHostEntry]
	sshPanelForm       *ui.Signal[bool]
	sshTrustUnknown    *ui.Signal[*transport.UnknownHostKeyError]
	sshTrustMismatch   *ui.Signal[*transport.HostKeyMismatchError]
	sshPendingCfg      transport.SSHConfig
	sshPendingHost     string // user-typed host/alias, kept for the recent-project profile
	sshConnecting      *ui.Signal[bool]
	sshDialCancel      context.CancelFunc
	sshDialGen         int
	dialSeq            int
	dialInflight       map[string]*sshDialCall
	remoteBaseBudget   time.Duration // 0 = defaultRemoteBaseSyncBudget; test seam
	remoteOpenGen      bg.Gen
	sshBrowse          *dirBrowserState
	sshBrowseTransport transport.Transport
	remoteBrowse       *dirBrowserState
	remoteBrowseAbs    *ui.Signal[string]
	sshConfigPath      string
	sshKnownHostsPath  string
}

// wslUIState holds the WSL connect panel: the distro list loaded from
// wsl.exe, the list/form switch, the folder browser and the panel dial.
type wslUIState struct {
	wslOpen       *ui.Signal[bool]
	wslForm       *ui.Signal[bool]
	wslDistros    *ui.Signal[[]string]
	wslDistro     *ui.Signal[string]
	wslUser       *ui.Signal[string]
	wslRoot       *ui.Signal[string]
	wslErr        *ui.Signal[string]
	wslLoading    *ui.Signal[bool]
	wslConnecting *ui.Signal[bool]
	wslBrowse     *dirBrowserState
	wslBrowseT    transport.Transport
	wslDialCancel context.CancelFunc
	wslDialGen    int
}

// pickerUIState holds the quick-pick overlay, candidate caches, and
// background load generations.
type pickerUIState struct {
	pickerOpen        *ui.Signal[bool]
	pickerQuery       *ui.Signal[string]
	pickerMode        *ui.Signal[string] // "files" | "commands" | "locations" | "symbols" | "line" | "recent"
	pickerFromFiles   bool               // true when >/@/: switched out of files mode
	pickerSel         *ui.Signal[string] // chosen row's ID (List Select)
	pickerItems       *ui.Memo[[]pickItem]
	moveTabGroupID    int
	moveTabID         string
	fileCands         []string
	fileCandsVer      *ui.Signal[int]
	locItems          []pickItem
	mru               []string
	mruVer            *ui.Signal[int]
	cmdRecentVer      *ui.Signal[int]
	symItems          []pickItem
	symVer            *ui.Signal[int]
	codeActionItems   []pickItem
	codeActions       []lsp.CodeAction
	codeActionDoc     *buffers.Doc
	codeActionVer     uint64
	wsSymItems        []pickItem
	wsSymGen          bg.Gen
	wsSymTimer        *bg.Timer
	outlineGen        bg.Gen
	quickFixGen       bg.Gen
	pickerLoading     *ui.Signal[bool]
	pickerLoadGen     bg.Gen
	pickerFilesCancel context.CancelFunc
	pickerInputEl     ui.Element
}

// kbPageState holds resolved keybindings and the Keyboard Shortcuts overlay.
type kbPageState struct {
	keybinds                    []resolvedKeybinding
	kbModel                     keybindingModel
	kbRegistered                []resolvedKeybinding
	keybindingUnrecognizedCount int
	keybindingAppTwoCount       int
	keybindingEditorCount       int
	kbReloadVer                 *ui.Signal[int]
	kbDataVer                   *ui.Signal[int]
	kbWatchWired                bool
	kbPageOpen                  *ui.Signal[bool]
	kbPageQuery                 *ui.Signal[string]
	kbPageInputEl               ui.Element
	kbRecordingID               *ui.Signal[string]
	kbPageView                  *ui.Signal[int] // 0 = By Command, 1 = By Key
	kbOnlyConflicts             *ui.Signal[bool]
	kbSelID                     *ui.Signal[string]
	kbRecErr                    *ui.Signal[string]
	kbRecEls                    map[string]*ui.ShortcutRecorderElement
	kbRecSigs                   map[string]*ui.Signal[ui.KeyShortcut]
	kbAllMemo                   *ui.Memo[[]kbUnifiedRow]
	kbFilteredMemo              *ui.Memo[[]kbUnifiedRow]
	kbCountsMemo                *ui.Memo[kbPageCounts]
	kbRowsMemo                  *ui.Memo[[]kbDisplayRow]
	kbListEl                    *ui.ListElement[kbDisplayRow, string]
	kbWriteTail                 chan struct{}
}

// promptOverlayState holds the shared text-input and symbol-rename overlays.
type promptOverlayState struct {
	promptOpen  *ui.Signal[bool]
	promptTitle *ui.Signal[string]
	promptInput *ui.Signal[string]
	promptDone  func(string)

	renameOpen  *ui.Signal[bool]
	renameInput *ui.Signal[string]
	renameDoc   *buffers.Doc
	renameOff   int
}

// resizeDragState holds sidebar and bottom-panel sash drag bookkeeping.
type resizeDragState struct {
	sidebarW        *ui.Signal[float32]
	bottomPanelH    *ui.Signal[float32]
	gripDragOn      bool
	gripStartY      float32
	gripStartH      float32
	gripSideOn      bool
	gripSideStartX  float32
	gripSideStartW  float32
	gripSideHovered bool
	gripBottomHover bool
	gripSideHot     *ui.Signal[bool]
	gripBottomHot   *ui.Signal[bool]
}

// previewMediaState holds Markdown preview, image cache, and Mermaid cache state.
type previewMediaState struct {
	mdPreview      *ui.Signal[bool]
	mdPreviewGroup int
	imageVer       *ui.Signal[int]
	imageCache     map[imageCacheKey]imageCacheEntry
	mermaidCache   map[string]mermaidCacheEntry
	mermaidPending map[string]bool
	previewVer     *ui.Signal[int]
}

// updaterState holds app version and auto-updater UI state.
type updaterState struct {
	appVersion       string
	updateAvailable  *ui.Signal[string]
	updateChecking   *ui.Signal[bool]
	updateInstalled  *ui.Signal[bool]
	updateCheckTimer *bg.Timer
	updateCheckGen   bg.Gen
	updaterInit      bool
	updaterOffs      []func()
	updateNoticeDone bool
}
