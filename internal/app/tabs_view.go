package app

import (
	"crypto/sha256"
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"vsgo/internal/buffers"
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
			return "Connecting to " + target + "…", "Preparing SSH connection and remote workspace, please wait."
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
		return "Preparing remote workspace on " + host + "…", "Loading files and Git status."
	case files:
		return "Preparing remote workspace on " + host + "…", "Loading files."
	case git:
		return "Preparing remote workspace on " + host + "…", "Loading Git status."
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
		s.Overflow(s.Clip)).Children(func() {
		ui.Icon(iconGlobe).Style(s.Width(15), s.Height(15), s.TextColor(s.Palette.Accent), s.NoShrink(true))
		ui.Text(func() string {
			title, _ := a.remotePreparingState()
			return title
		}).Style(s.FontSize(12), s.FontWeight(s.Bold), s.TextColor(colChromeText), s.SingleLine(true))
		ui.Text(func() string {
			_, detail := a.remotePreparingState()
			return detail
		}).Style(s.FontSize(11), s.TextColor(colChromeMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
		ui.Show(func() bool { return a.sshConnecting != nil && a.sshConnecting.Get() && !a.sshOpen.Get() }, func() {
			ui.Button("Cancel").Style(styleBoxButton, s.Height(24), s.Padding(0, 10)).OnClick(func() { a.cancelSSHConnect() })
		})
	})
}

// remoteBanner is the in-flow strip above the editor: state + target
func (a *App) remoteBanner() {
	ui.Row().Style(s.Width(s.Fill), s.Height(34), s.MarginBottom(4), s.Padding(0, 12), s.Gap(10),
		s.Align(s.Center), s.Background(colInputBG), s.Radius(radiusControl), s.Cursor(s.CursorDefault),
		s.Overflow(s.Clip)).Children(func() {
		ui.Text("⚠").Style(s.FontSize(13), s.TextColor(colError))
		ui.Text(func() string {
			host := a.remoteHost.Get()
			if a.remoteState.Get() == remoteStateReconnecting {
				return "Reconnecting to " + host + "…"
			}
			return "Disconnected from " + host
		}).Style(s.FontSize(12), s.TextColor(colChromeText))
		ui.Show(func() bool { return a.remoteState.Get() == remoteStateDisconnected }, func() {
			ui.PrimaryButton("Reconnect").Style(s.Height(24), s.Padding(0, 12), s.Radius(radiusControl), s.Cursor(s.CursorPointer)).OnClick(func() { a.remoteReconnect() })
		})
		ui.Text("Unsaved changes are kept; saving will fail until reconnected.").Style(s.FontSize(11), s.TextColor(colChromeMuted))
	})
}

func (a *App) tabBar() {
	ui.Row().Style(s.Background(colFrameBG), s.Padding(4, 8, 4, 12), s.Gap(6), s.Align(s.Center)).Children(func() {
		ui.ScrollView().Style(s.Overflow(s.ScrollX), s.Grow(1), s.MinWidth(0), s.Height(28)).Children(func() {
			ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
				ui.Dynamic(func() {
					docs := a.tabs.Get()
					previews := a.mdPreviewTabs.Get()
					for _, d := range docs {
						a.tabChip(d, "")
						if idx := indexOfString(previews, d.Rel); idx >= 0 {
							a.tabChip(d, d.Rel)
						}
					}
				})
			})
		})
	})
}

func indexOfString(list []string, s string) int {
	for i, v := range list {
		if v == s {
			return i
		}
	}
	return -1
}

// tabChip is one tab-bar chip: a source doc tab (previewOf "") or
// its Markdown preview tab (previewOf = source rel). Clicking
func (a *App) tabChip(d *buffers.Doc, previewOf string) {
	isPreview := previewOf != ""
	active := func() bool {
		if isPreview {
			return a.leftPreviewRel.Get() == previewOf || a.rightPreviewRel.Get() == previewOf
		}
		if a.activeRel.Get() == d.Rel && a.leftPreviewRel.Get() == "" {
			return true
		}
		return a.splitOpen.Get() && a.pane2Rel.Get() == d.Rel && a.rightPreviewRel.Get() == ""
	}
	closeEntry := func() {
		if isPreview {
			a.closeMarkdownPreviewTab(previewOf)
		} else {
			a.CloseDoc(d.Rel)
		}
	}
	ui.Row().Style(s.Height(28), s.Padding(0, 6, 0, 12), s.Gap(4), s.Align(s.Center), s.Radius(radiusTab), s.Cursor(s.CursorPointer), s.Background(func() s.Color {
		if active() {
			return colEditorBG
		}
		return s.Transparent
	})).OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Button == 2 {
			closeEntry()
		}
	}).ContextMenu(func(m *ui.Menu) {
		if isPreview {
			m.Item("Close Preview").OnClick(closeEntry)
			return
		}
		if d.Transient {
			m.Item("Keep Open").OnClick(func() { a.toggleTabPreview(d.Rel) })
			m.Separator()
		} else if !d.Buffer.Modified() {
			m.Item("Make Preview").OnClick(func() { a.toggleTabPreview(d.Rel) })
			m.Separator()
		}
		m.Item("Close").OnClick(func() { a.CloseDoc(d.Rel) })
		m.Item("Close Others").OnClick(func() { a.closeOthers(d.Rel) })
		m.Item("Close to the Right").OnClick(func() { a.closeEditorsToTheRight(d.Rel) })
		m.Item("Close Saved").OnClick(func() { a.closeSavedEditors() })
		m.Item("Close All").OnClick(func() { a.closeAllDocs() })
		m.Separator()
		saveCmd, _ := a.commandByID("workbench.action.files.save")
		m.Item("Save").Shortcut(saveCmd.DefaultMods, saveCmd.DefaultKey).OnClick(func() { a.saveDoc(d) })
	}).Children(func() {
		a.fileIcon(d.Name())
		tooltip := func() string {
			_ = a.tabs.Get()
			_ = d.State.Version()
			return tabTooltip(d, isPreview)
		}
		ui.Button(func() string {
			name := d.Name()
			_ = a.tabs.Get()      // pin/conflict bumps rebuild the label
			_ = d.State.Version() // follow edits
			if d.Conflict {
				name += " ⚠"
			}
			if isPreview {
				name += " (Preview)"
			}
			return name
		}).Style(s.Height(28), s.Padding(0, 2), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
			s.Justify(s.Center), s.Align(s.Center),
			s.Background(s.Transparent), s.Hover(s.Background(s.Transparent)),
			s.Pressed(s.Background(s.Transparent)),
			s.Italic(func() bool {
				_ = a.tabs.Get()
				_ = a.activeRel.Get()
				_ = d.State.Version()
				return isPreview || (d.Transient && !d.Buffer.Modified())
			}),
			s.FontSize(13), s.TextColor(func() s.Color {
				if active() {
					return colTabActiveText
				}
				return colTabInactive
			})).FocusRing(false).Tooltip(tooltip).OnClick(func() {
			if isPreview {
				a.activateMarkdownPreviewTab(previewOf)
			} else {
				a.activateTab(d.Rel)
			}
		}).OnPointer(func(ev ui.PointerEvent) {
			if ev.Kind == ui.PointerPress && ev.Button == 2 {
				closeEntry()
			}
			if ev.Kind == ui.PointerPress && ev.Button == 0 && !isPreview {
				a.noteTabPress(d.Rel, ev)
			}
		})
		if !isPreview {
			ui.Show(func() bool {
				_ = d.State.Version() // follow edits
				return d.Buffer.Modified()
			}, func() {
				ui.Box().Style(s.Width(8), s.Height(8), s.Radius(4), s.Background(colChromeMuted))
			})
		}
		ui.Button("×").Style(s.Width(22), s.Height(22), s.Padding(0), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer),
			s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
			s.FontSize(13), s.TextColor(colChromeMuted)).OnClick(closeEntry)
	})
}

// renamePanel is the F2 inline rename input (VS Code style).
func (a *App) renamePanel() {
	ui.Row().Style(s.Padding(6, 10), s.Gap(8), s.Align(s.Center), s.Background(colOverlayBG), s.Radius(radiusControl), s.Overflow(s.Clip), s.Cursor(s.CursorDefault)).Children(func() {
		ui.Text("Rename to:").Style(s.FontSize(13), s.TextColor(colChromeText))
		input := ui.TextInput(a.renameInput)
		input.Placeholder("new name").Style(s.Width(280), s.Height(26), s.Radius(radiusControl), s.BorderWidth(0), s.Background(colInputBG))
		input.Focus()
		input.OnSubmit(func() { a.ApplyRenamePanel() })
		input.OnKey(func(k ui.KeyEvent) bool {
			if k.Key == ui.KeyEscape {
				a.renameOpen.Set(false)
				return true
			}
			return false
		})
		ui.Button("OK").Style(styleBoxButton).OnClick(func() { a.ApplyRenamePanel() })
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
		ui.Row().Style(s.Height(22), s.Padding(0, 12), s.Gap(6), s.Align(s.Center), s.Background(colEditorBG), s.Cursor(s.CursorDefault)).Children(func() {
			for i, p := range parts {
				if i > 0 {
					ui.Text("›").Style(s.FontSize(13), s.TextColor(colChromeMuted))
				}
				ink := colChromeMuted
				if i == len(parts)-1 {
					ink = colChromeText
				}
				ui.Text(p).Style(s.FontSize(13), s.TextColor(ink), s.Padding(0, 4))
			}
		})
		return
	}
	parts := strings.Split(rel, "/")
	ui.Row().Style(s.Height(22), s.Padding(0, 12), s.Gap(6), s.Align(s.Center), s.Background(colEditorBG), s.Cursor(s.CursorDefault)).Children(func() {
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
			ui.Button(seg).Style(s.Height(20), s.Padding(0, 4), s.Radius(radiusControl), s.BorderWidth(0),
				s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
				s.FontSize(13), s.TextColor(ink), s.Cursor(s.CursorPointer),
				s.Justify(s.Center), s.Align(s.Center)).FocusRing(false).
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
				for _, sy := range a.breadcrumbSymbolChain(rel) {
					ui.Text("›").Style(s.FontSize(13), s.TextColor(colChromeMuted))
					seg := sy
					ui.Button(seg.Name).Style(s.Height(20), s.Padding(0, 4), s.Radius(radiusControl), s.BorderWidth(0),
						s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
						s.FontSize(13), s.TextColor(colChromeText), s.Cursor(s.CursorPointer),
						s.Justify(s.Center), s.Align(s.Center)).FocusRing(false).
						Label("crumbsym:" + seg.Name).
						OnClick(func() { a.jumpToSymbolSeg(d, seg) })
				}
				return struct{}{}
			})
		})
	})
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

// welcomeView is the no-doc left pane (pre-split behavior).
func (a *App) welcomeView() {
	ui.Column().Style(editorPane, s.Align(s.Center), s.Justify(s.Center), s.Gap(16)).Children(func() {
		if src := a.appIconSourcePeek(); src != nil {
			img := ui.Image(func() ui.ImageSource { return a.appIconSource() }).Fit(ui.Contain)
			img.Label("vsgo").Style(s.Width(96), s.Height(96))
		} else {
			ui.Text("vsgo").Style(s.FontSize(28), s.FontWeight(s.Bold), s.TextColor(colChromeMuted))
		}
		ui.Text("Open a folder to get started").Style(mutedText)
		ui.Row().Style(s.Gap(8)).Children(func() {
			ui.PrimaryButton("Open Folder…").Style(s.Height(30), s.Padding(0, 14), s.Radius(radiusControl), s.Cursor(s.CursorPointer)).OnClick(func() { a.openFolder() })
			ui.Button("Connect SSH…").Style(styleBoxButton, s.Height(30)).OnClick(func() { a.sshOpen.Set(true) })
		})
		ui.Text(fmt.Sprintf("%s Quick Open  ·  %s Command Palette  ·  %s Settings", a.commandKeyText("workbench.action.quickOpen"), a.commandKeyText("workbench.action.showCommands"), a.commandKeyText("workbench.action.openSettings"))).Style(s.FontSize(12), s.TextColor(colChromeMuted))
		if len(a.settings.Recent) > 0 {
			ui.Text("Recent").Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colChromeText))
			ui.ScrollView().Style(s.MaxWidth(460), s.MaxHeight(220)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
					for _, r := range a.settings.Recent {
						r := r
						ui.Button(r.Label()).Style(s.Width(s.Fill), s.Height(26), s.Padding(0, 10), s.Radius(radiusControl), s.BorderWidth(0), s.Cursor(s.CursorPointer), s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)), s.FontSize(13), s.TextColor(colChromeText), s.Justify(s.Start)).Tooltip(r.Label()).OnClick(func() {
							if r.Kind == "ssh" {
								a.openRecentSSH(r)
							} else {
								a.openProjectLocal(r.Path)
							}
						})
					}
				})
			})
		}
	})
}

// markdownSurface renders doc's Markdown (whole-pane preview and
// preview-tab share it): Mermaid fences as diagrams in place, every
func (a *App) markdownSurface(doc *buffers.Doc, onBack func()) {
	ui.Column().Style(editorPane).Children(func() {
		a.breadcrumbs(doc.Rel)
		ui.Row().Style(s.Padding(2, 8), s.Height(32), s.Align(s.Center), s.Gap(8), s.Background(colEditorBG)).Children(func() {
			flatButton("← Editor", onBack)
			ui.Text(doc.DisplayPath() + " (preview)").Style(mutedText)
		})
		ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(16, 24, 24), s.Gap(14)).Children(func() {
				ui.Dynamic(func() {
					_ = doc.State.Version()
					for _, chunk := range splitMermaidChunksFor(doc.Buffer.String(), a.effectivePreviewMermaid()) {
						chunk := chunk
						if chunk.diagram {
							a.mermaidDiagramView(chunk.text)
							continue
						}
						text := chunk.text
						markdown.View(func() string {
							_ = doc.State.Version()
							return text
						}, nil)
					}
				})
			})
		})
	})
}
