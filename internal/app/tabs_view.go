package app

import (
	"crypto/sha256"
	"fmt"
	"net/url"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"vsgo/internal/bg"
	"vsgo/internal/buffers"
	"vsgo/internal/locales"
	"vsgo/internal/transport"
)

// tabTooltip is the tab hover text; truncated previews name the cap.
func tabTooltip(d *buffers.Doc, isPreview bool) string {
	tip := d.DisplayPath()
	if isPreview {
		tip += " (preview)"
	} else if d.Transient {
		tip += " — double-click tab to pin"
	} else {
		tip += " — double-click tab to make it a preview"
	}
	if d.Truncated {
		tip += fmt.Sprintf(" — large file, read-only preview (first 2 MiB of %d MiB)", d.DiskSize>>20)
	}
	return tip
}

// imageCacheEntry is one decoded picture-preview source.
type imageCacheEntry struct {
	src ui.ImageSource
}

// imageCacheKey scopes a decoded image to one project and one exact
type imageCacheKey struct {
	projKey string
	rel     string
	hash    [32]byte
}

// maxDecodedImages bounds decoded preview bitmaps kept alive for the
// session; past it an arbitrary entry is evicted.
const maxDecodedImages = 32

// imageSourceFor decodes (once per imported bytes version) the picture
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

// remoteBannerVisible reports whether the disconnect banner belongs
func (a *App) remoteBannerVisible() bool {
	if a.remoteHost.Get() == "" {
		return false
	}
	st := a.remoteState.Get()
	return st == remoteStateDisconnected || st == remoteStateReconnecting
}

// remotePreparingState describes an in-flight SSH connection or initial
// remote workspace warm-up (file tree / git status). Empty when ready.
func (a *App) remotePreparingState() (title, detail string) {
	if a.remoteBannerVisible() {
		return "", ""
	}
	if a.remoteDialTarget != nil {
		if target := a.remoteDialTarget.Get(); target != "" {
			return locales.RemoteConnectingTo(target), locales.RemotePreparingDetail()
		}
	}
	host := a.remoteHost.Get()
	if host == "" {
		return "", ""
	}
	files := a.treeLoading != nil && a.treeLoading.Get()
	git := a.gitState != nil && a.gitState.loading != nil && a.gitState.loading.Get()
	switch {
	case files && git:
		return locales.RemotePreparingWorkspace(host), locales.RemoteLoadingFilesGit()
	case files:
		return locales.RemotePreparingWorkspace(host), locales.RemoteLoadingFiles()
	case git:
		return locales.RemotePreparingWorkspace(host), locales.RemoteLoadingGit()
	default:
		return "", ""
	}
}

// remotePreparingVisible reports whether the non-error preparing strip is active.
func (a *App) remotePreparingVisible() bool {
	title, _ := a.remotePreparingState()
	return title != ""
}

// remotePreparingBanner is a gentle in-flow strip shown while connecting to
// a remote host or waiting for its initial file tree / git status.
func (a *App) remotePreparingBanner() {
	ui.Row().Style(s.Width(s.Fill), s.Height(34), s.MarginBottom(4), s.Padding(0, 12), s.Gap(10),
		s.Align(s.Center), s.Background(colInputBG), s.Radius(radiusControl), s.Cursor(s.CursorDefault),
		s.Overflow(s.Clip), styleCollapseVertMotion).Children(func() {
		ui.Icon(iconGlobe).Style(s.Width(15), s.Height(15), s.TextColor(s.Palette.Accent), s.NoShrink(true))
		ui.Text(func() string {
			title, _ := a.remotePreparingState()
			return title
		}).Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(colChromeText), s.SingleLine(true)).Role(ui.RoleStatus)
		ui.Text(func() string {
			_, detail := a.remotePreparingState()
			return detail
		}).Style(s.FontSize(11), s.TextColor(colChromeMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
		ui.Show(func() bool { return a.sshConnecting != nil && a.sshConnecting.Get() && !a.sshOpen.Get() }, func() {
			ui.Button(locales.DialogCancel()).Style(styleBoxButton, s.Height(24), s.Padding(0, 10)).OnClick(func() { a.cancelSSHConnect() })
		})
	})
}

// remoteBanner is the in-flow strip above the editor: state + target
func (a *App) remoteBanner() {
	ui.Row().Style(s.Width(s.Fill), s.Height(34), s.MarginBottom(4), s.Padding(0, 12), s.Gap(10),
		s.Align(s.Center), s.Background(colInputBG), s.Radius(radiusControl), s.Cursor(s.CursorDefault),
		s.Overflow(s.Clip), styleCollapseVertMotion).Children(func() {
		ui.Text("⚠").Style(s.FontSize(13), s.TextColor(colError))
		ui.Text(func() string {
			host := a.remoteHost.Get()
			if a.remoteState.Get() == remoteStateReconnecting {
				return locales.RemoteReconnectingTo(host)
			}
			return locales.ToastDisconnectedFrom(host)
		}).Style(s.FontSize(12), s.TextColor(colChromeText)).Role(ui.RoleAlert)
		ui.Show(func() bool { return a.remoteState.Get() == remoteStateDisconnected }, func() {
			ui.PrimaryButton(locales.RemoteReconnect()).Style(s.Height(24), s.Padding(0, 12), s.Radius(radiusControl), s.Cursor(s.CursorPointer)).OnClick(func() { a.remoteReconnect() })
		})
		ui.Text(locales.RemoteUnsavedKeptNote()).Style(s.FontSize(11), s.TextColor(colChromeMuted))
	})
}

// cancelRenamePanel closes the rename panel and returns focus to its
// owning editor window when it is not the host.
func (a *App) cancelRenamePanel() {
	owner := a.renameOwner
	a.renameOwner = nil
	a.renameOpen.Set(false)
	if owner != nil {
		owner.focusEditor()
	} else {
		a.focusActiveEditor()
	}
}

// renamePanel is the F2 inline rename input (VS Code style).
func (a *App) renamePanel() {
	ui.Row().Style(s.Padding(6, 10), s.Gap(8), s.Align(s.Center), s.Background(colOverlayBG), s.Radius(radiusControl), s.Overflow(s.Clip), s.Cursor(s.CursorDefault), styleCollapseVertMotion).Children(func() {
		ui.Text(locales.FileRenameTo()).Style(s.FontSize(13), s.TextColor(colChromeText))
		input := ui.TextInput(a.renameInput)
		input.Placeholder(locales.FileRenamePlaceholder()).Label(locales.FileRenameLabel()).Style(s.Width(280), s.Height(26), s.Radius(radiusControl), s.BorderWidth(0), s.Background(colInputBG), ui.Animate(motionTheme))
		wasFocused := input.Focused()
		input.Focus()
		if !wasFocused {
			input.SetTextSelection(0, utf8.RuneCountInString(a.renameInput.Peek()))
		}
		input.OnSubmit(func() { a.ApplyRenamePanel() })
		input.OnKey(func(k ui.KeyEvent) bool {
			if k.Key == ui.KeyEscape {
				a.cancelRenamePanel()
				return true
			}
			return false
		})
		ui.Button(locales.DialogOk()).Style(styleBoxButton).OnClick(func() { a.ApplyRenamePanel() })
	})
}

// breadcrumbs is the classic path strip under the tabs
func (a *App) breadcrumbs(rel string) {
	if buffers.IsExternalKey(rel) {
		abs := strings.TrimPrefix(rel, buffers.ExtKeyPrefix)
		if d, ok := a.bufs.Get(rel); ok && d.Abs != "" {
			abs = d.Abs
		}
		parts := strings.FieldsFunc(abs, func(r rune) bool { return r == '/' || r == '\\' })
		ui.Row().Style(s.Height(22), s.Padding(0, 12), s.Gap(6), s.Align(s.Center), s.Background(colEditorBG), ui.Animate(motionTheme), s.Cursor(s.CursorDefault)).Children(func() {
			for i, p := range parts {
				if i > 0 {
					ui.Text("›").Style(s.FontSize(13), s.TextColor(colChromeMuted))
				}
				ink := colChromeMuted
				if i == len(parts)-1 {
					ink = colChromeText
				}
				ui.Text(p).Style(s.FontSize(13), s.TextColor(ink), s.Padding(0, 4), s.MinWidth(0), s.SingleLine(true))
			}
			if isMarkdownPath(abs) {
				ui.Box().Style(s.Grow(1), s.MinWidth(0))
				a.markdownPreviewButtons(rel)
			}
		})
		return
	}
	parts := strings.Split(rel, "/")
	ui.Row().Style(s.Height(22), s.Padding(0, 12), s.Gap(6), s.Align(s.Center), s.Background(colEditorBG), ui.Animate(motionTheme), s.Cursor(s.CursorDefault)).Children(func() {
		for i, p := range parts {
			if i > 0 {
				ui.Text("›").Style(s.FontSize(13), s.TextColor(colChromeMuted))
			}
			ink := colChromeMuted
			if i == len(parts)-1 {
				ink = colChromeText
			}
			last := i == len(parts)-1
			seg := p
			ui.Button(seg).Style(s.Height(20), s.MinWidth(0), s.Padding(0, 4), s.Radius(radiusControl), s.BorderWidth(0),
				s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
				s.FontSize(13), s.TextColor(ink), s.Cursor(s.CursorPointer),
				s.Justify(s.Center), s.Align(s.Center), ui.Animate(motionMicro)).FocusRing(false).
				Label("crumb:" + strings.Join(parts[:i+1], "/")).
				Tooltip(func() string {
					if last {
						return rel
					}
					return strings.Join(parts[:i+1], "/") + "/"
				}).
				OnClick(func() {
					if last {
						a.openSymbolsPicker()
						return
					}
					a.openFilesPickerAt(strings.Join(parts[:i+1], "/") + "/")
				})
		}
		ui.DynamicOn(func() string {
			sig := rel + "|"
			if a.docSymsVer != nil {
				_ = a.docSymsVer.Get()
			}
			if a.bufs == nil {
				return sig
			}
			d, ok := a.bufs.Get(rel)
			if !ok || d.State == nil {
				return sig
			}
			_ = d.State.Version() // edits/caret moves re-evaluate the key
			chain := a.breadcrumbSymbolChain(rel)
			parts := make([]string, len(chain))
			for i, sy := range chain {
				parts[i] = fmt.Sprintf("%s@%d", sy.Name, sy.Line)
			}
			return sig + strings.Join(parts, ",")
		}, func(string) {
			// DynamicOn's fn runs untracked; the key func already tracked the caret read.
			ui.Untrack(func() struct{} {
				if a.bufs == nil {
					return struct{}{}
				}
				d, ok := a.bufs.Get(rel)
				if !ok {
					return struct{}{}
				}
				chain := a.breadcrumbSymbolChain(rel)
				for _, sy := range chain {
					ui.Text("›").Style(s.FontSize(13), s.TextColor(colChromeMuted))
					seg := sy
					ui.Button(seg.Name).Style(s.Height(20), s.Padding(0, 4), s.Radius(radiusControl), s.BorderWidth(0),
						s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
						s.FontSize(13), s.TextColor(colChromeText), s.Cursor(s.CursorPointer),
						s.Justify(s.Center), s.Align(s.Center), ui.Animate(motionMicro)).FocusRing(false).
						Label("crumbsym:" + seg.Name).
						OnClick(func() { a.jumpToSymbolSeg(d, seg) })
				}
				if len(chain) > 0 {
					if sibs := symbolSiblings(a.docSyms[rel], chain, len(chain)-1); len(sibs) > 1 {
						ui.Button("▾").Style(s.Height(20), s.Padding(0, 4), s.Radius(radiusControl), s.BorderWidth(0),
							s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
							s.FontSize(13), s.TextColor(colChromeText), s.Cursor(s.CursorPointer),
							s.Justify(s.Center), s.Align(s.Center), ui.Animate(motionMicro)).FocusRing(false).
							Label("crumbsym:siblings").
							Menu(func(m *ui.Menu) {
								styleMenu(m)
								curChain := a.breadcrumbSymbolChain(rel)
								if len(curChain) == 0 {
									return
								}
								cur := curChain[len(curChain)-1]
								m.MaxWidth(480)
								m.ItemStyle(s.Padding(5, 8))
								for _, sy := range symbolSiblings(a.docSyms[rel], curChain, len(curChain)-1) {
									seg := sy
									isCur := seg == cur
									m.Item(seg.Name).
										Trailing(locales.PickerLn(strconv.Itoa(seg.Line + 1))).
										Checked(isCur).
										OnClick(func() {
											if !isCur {
												a.jumpToSymbolSeg(d, seg)
											}
										})
								}
							})
					}
				}
				return struct{}{}
			})
		})
		if isMarkdownPath(rel) {
			ui.Box().Style(s.Grow(1), s.MinWidth(0))
			a.markdownPreviewButtons(rel)
		}
	})
}

// markdownPreviewButtons are the breadcrumb row's Markdown controls:
// the eye (toggle per markdownPreviewMode) with its compact mode
// menu, and a plain split-editor button. Fixed-size so narrow windows
// keep them clickable while the path truncates.
func (a *App) markdownPreviewButtons(rel string) {
	open := a.markdownPreviewOpenMode(displayRelForMarkdown(rel, a.bufsDoc(rel)))
	eyeInk := colChromeMuted
	if open != "" {
		eyeInk = s.Palette.Accent
	}
	btnStyle := func(ink s.Color) s.Attr {
		return s.Of(s.Width(24), s.Height(20), s.Padding(0), s.NoShrink(true), s.Radius(radiusControl), s.BorderWidth(0),
			s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
			s.TextColor(ink), s.Cursor(s.CursorPointer), s.Justify(s.Center), s.Align(s.Center),
			ui.Animate(motionMicro))
	}
	ui.Button("").Style(btnStyle(eyeInk)).FocusRing(false).
		Label("md-eye").
		Tooltip(locales.MarkdownPreviewTooltip()).
		Children(func() {
			ui.Icon(iconEye).Style(s.Width(15), s.Height(15)).Label("md-eye-icon")
		}).
		OnClick(func() { a.toggleMarkdownPreviewBySetting() })
	// The mode menu is drawn in the window, not by the platform: it
	// lines up with this button's end and takes the app's compact
	// rows, where a system menu lands elsewhere in its own look.
	ui.Button("").Style(btnStyle(eyeInk)).FocusRing(false).
		Label("md-eye-menu").
		Tooltip(locales.MarkdownPreviewTooltip()).
		Children(func() {
			ui.Icon(iconChevronDown).Style(s.Width(12), s.Height(12)).Label("md-eye-menu-icon")
		}).
		PopoverMenuButton(func(m *ui.Menu) {
			checked := a.markdownPreviewOpenMode(displayRelForMarkdown(rel, a.bufsDoc(rel)))
			if checked == "" {
				checked = a.effectiveMarkdownPreviewMode()
			}
			m.Item(locales.MarkdownPreviewInEditor()).Checked(checked == "pane").
				OnClick(func() { a.applyMarkdownPreviewModeChoice("pane") })
			m.Item(locales.MarkdownPreviewInNewTab()).Checked(checked == "tab").
				OnClick(func() { a.applyMarkdownPreviewModeChoice("tab") })
			m.Item(locales.MarkdownPreviewToSide()).Checked(checked == "side").
				OnClick(func() { a.applyMarkdownPreviewModeChoice("side") })
			if a.markdownPreviewOpenMode(displayRelForMarkdown(rel, a.bufsDoc(rel))) != "" {
				m.Separator()
				m.Item(locales.MarkdownPreviewClose()).
					OnClick(func() { a.closeMarkdownPreviewFor(a.focusedEffectiveRelPeek()) })
			}
		}, ui.PopoverMenuButtonOptions{
			Placement: ui.Placement{Align: s.End},
			Panel: s.Of(s.Padding(4), s.Radius(radiusControl), s.Background(colOverlayBG), s.BorderWidth(0),
				s.Shadow(s.BoxShadow{Y: 10, Blur: 24, Color: s.RGBA(0, 0, 0, 0.22)}), stylePopoverMotion),
			Item:      s.Of(s.Padding(0, 10), s.MinHeight(26), s.FontSize(13), s.Radius(radiusControl)),
			Separator: s.Margin(3, 4),
		})
	ui.Button("").Style(btnStyle(colChromeMuted)).FocusRing(false).
		Label("md-split").
		Tooltip(locales.CommandWorkbenchActionSplitEditorRight()).
		Children(func() {
			ui.Icon(iconSplit).Style(s.Width(15), s.Height(15)).Label("md-split-icon")
		}).
		OnClick(func() { a.splitEditorRight() })
}

// formatBytes is the short size label for binary previews
func formatBytes(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KiB", float64(n)/1024)
	default:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1024*1024))
	}
}

// welcomeView is the no-doc left pane (pre-split behavior): the hero
// sits at the top of the editor, as a welcome, rather than floating in
// the middle of an empty window.
func (a *App) welcomeView() {
	ui.Column().Style(editorPane, s.Align(s.Center), s.Justify(s.Start), s.Padding(40, 24, 24), s.Gap(16)).Children(func() {
		if src := a.appIconSourcePeek(); src != nil {
			img := ui.Image(func() ui.ImageSource { return a.appIconSource() }).Fit(ui.Contain)
			img.Label("vsgo").Style(s.Width(96), s.Height(96))
		} else {
			ui.Text("vsgo").Style(s.FontSize(28), s.FontWeight(s.Bold), s.TextColor(colChromeMuted))
		}
		ui.Text(locales.WelcomeTagline()).Style(mutedText)
		ui.Row().Style(s.Gap(8)).Children(func() {
			ui.PrimaryButton(locales.TitlebarOpenFolder()).Style(s.Height(30), s.Padding(0, 14), s.Radius(radiusControl), s.Cursor(s.CursorPointer)).OnClick(func() { a.openFolder() })
			ui.Button(locales.PickerAddprojectSsh()).Style(styleBoxButton, s.Height(30)).OnClick(func() { a.sshOpen.Set(true) })
			ui.Button(locales.PickerAddprojectWsl()).Style(styleBoxButton, s.Height(30)).OnClick(func() { a.openWSLPanel() })
		})
		ui.Text(locales.WelcomeShortcutsHint(
			a.commandKeyText("workbench.action.quickOpen"),
			a.commandKeyText("workbench.action.showCommands"),
			a.commandKeyText("workbench.action.openSettings"),
		)).Style(s.FontSize(12), s.TextColor(colChromeMuted))
		if len(a.settings.Recent) > 0 {
			ui.Text(locales.WelcomeRecent()).Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colChromeText))
			ui.ScrollView().Style(s.MaxWidth(460), s.MaxHeight(220)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
					for _, r := range a.settings.Recent {
						ui.Button(r.Label()).Style(s.Width(s.Fill), s.Height(26), s.Padding(0, 10), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer), s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)), s.FontSize(13), s.TextColor(colChromeText), s.Justify(s.Start), ui.Animate(motionMicro)).Tooltip(r.Label()).OnClick(func() {
							a.openRecentProject(r)
						})
					}
				})
			})
		}
	})
}

const mdPreviewDebounceDelay = 150 * time.Millisecond

// markdownSurface renders doc's Markdown (whole-pane preview and
// preview-tab share it): Mermaid fences as diagrams in place, every
func (a *App) markdownSurface(g *editorGroup, doc *buffers.Doc, onBack func()) {
	// Seed from untracked Buffer.Version so groupView's outer Dynamic does not
	// subscribe to every keystroke; ui.Watch below drives the 150ms debounce.
	renderedVer := ui.NewSignal(doc.Buffer.Version())
	var debounceTimer *bg.Timer
	ui.OnCleanup(func() {
		if debounceTimer != nil {
			debounceTimer.Stop()
			debounceTimer = nil
		}
	})
	ui.Column().Style(editorPane, a.editorPaneFocus(g)).Children(func() {
		a.breadcrumbs(doc.Rel)
		ui.Watch(func() uint64 { return doc.State.Version() }, func(ver, prev uint64) {
			if ver == prev {
				return
			}
			if debounceTimer != nil {
				debounceTimer.Stop()
			}
			debounceTimer = bg.AfterFunc(mdPreviewDebounceDelay, func() {
				a.postRun(func() { renderedVer.Set(ver) })
			})
		})
		ui.Row().Style(s.Padding(2, 8), s.Height(32), s.Align(s.Center), s.Gap(8), s.Background(colEditorBG), ui.Animate(motionTheme)).Children(func() {
			if onBack != nil {
				flatButton(locales.BackToEditor(), onBack)
			}
			ui.Text(locales.TabPreviewSuffix(doc.DisplayPath())).Style(mutedText)
		})
		ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(16, 24, 24), s.Gap(14)).Children(func() {
				ui.Dynamic(func() {
					_ = renderedVer.Get()
					var views []*markdown.ViewElement
					scrollAnyAnchor := func(name string) bool {
						for _, v := range views {
							if v != nil && v.ScrollToAnchor(name) {
								return true
							}
						}
						return false
					}
					for _, chunk := range splitMermaidChunksFor(doc.Buffer.String(), a.effectivePreviewMermaid()) {
						if chunk.diagram {
							a.mermaidDiagramView(chunk.text)
							continue
						}
						text := chunk.text
						doc := doc
						opts := a.markdownOptions(doc, scrollAnyAnchor)
						view := markdown.View(func() string {
							return text
						}, opts)
						views = append(views, view)
					}
				})
			})
		})
	})
}

// markdownOpenURL opens an external link in the system browser; a
// seam so link handling stays testable headless.
var markdownOpenURL = func(url string) { updaterOpenURLFn(url) }

// markdownImageDir is the local directory relative images resolve
// against: the doc's folder under a local project root (the doc's
// own folder for external docs). Remote projects yield "" (no load).
func (a *App) markdownImageDir(doc *buffers.Doc) string {
	if doc == nil {
		return ""
	}
	if doc.External() {
		return filepath.Dir(doc.Abs)
	}
	if a.proj == nil || a.proj.T == nil {
		return ""
	}
	if _, ok := a.proj.T.(*transport.Local); !ok {
		return ""
	}
	root := a.proj.T.RootAbs()
	if root == "" {
		return ""
	}
	dir := path.Dir(doc.Rel)
	if dir == "." || dir == "" {
		return root
	}
	return filepath.Join(root, filepath.FromSlash(dir))
}

// markdownOptions wires a preview's links and images: relative
// links open project files, anchors scroll via the view element,
// and http/https/mailto go to the system browser.
func (a *App) markdownOptions(doc *buffers.Doc, scrollAnchor func(string) bool) *markdown.Options {
	opts := &markdown.Options{
		OnLink: func(dest string) bool {
			a.handleMarkdownLink(doc, scrollAnchor, dest)
			return true
		},
	}
	if dir := a.markdownImageDir(doc); dir != "" {
		opts.LoadImage = markdown.FileImages(dir)
	}
	return opts
}

// handleMarkdownLink routes one preview link click.
func (a *App) handleMarkdownLink(doc *buffers.Doc, scrollAnchor func(string) bool, dest string) {
	dest = strings.TrimSpace(dest)
	if dest == "" {
		return
	}
	if strings.HasPrefix(dest, "#") {
		if scrollAnchor != nil {
			scrollAnchor(dest)
		}
		return
	}
	if ui.SafeToOpen(dest) {
		markdownOpenURL(dest)
		return
	}
	if doc == nil {
		return
	}
	if doc.External() {
		if abs, ok := markdownRelativeRel(filepath.ToSlash(doc.Abs), dest); ok {
			a.openExternalAbs(filepath.FromSlash(abs))
		}
		return
	}
	if rel, ok := markdownRelativeRel(doc.Rel, dest); ok {
		a.pushCurrent()
		a.openRelAsync(rel, nil, false, false)
	}
}

// markdownRelativeRel resolves dest against fromRel's folder as a
// slash project path; fragments/queries drop, escapes and absolute
// or scheme destinations are refused.
func markdownRelativeRel(fromRel, dest string) (string, bool) {
	if i := strings.IndexAny(dest, "#?"); i >= 0 {
		dest = dest[:i]
	}
	if dest == "" {
		return "", false
	}
	if unesc, err := url.PathUnescape(dest); err == nil {
		dest = unesc
	}
	if strings.Contains(dest, "://") || strings.HasPrefix(dest, "/") || path.IsAbs(dest) {
		return "", false
	}
	if i := strings.Index(dest, ":"); i >= 0 && !strings.Contains(dest[:i], "/") && i > 0 {
		return "", false
	}
	joined := path.Join(path.Dir(fromRel), strings.ReplaceAll(dest, "\\", "/"))
	if joined == "." || joined == ".." || strings.HasPrefix(joined, "../") {
		return "", false
	}
	return joined, true
}
