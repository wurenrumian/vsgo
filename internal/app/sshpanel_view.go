package app

import (
	"context"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"vsgo/internal/bg"
	"vsgo/internal/locales"
	"vsgo/internal/transport"
)

// sshPanel renders the SSH connect/trust overlay.
func (a *App) sshPanel() {
	ui.Row().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Right(0), s.ZIndex(50),
		styleBackdropMotion,
		s.Padding(50, 24, 0), s.Justify(s.Center)).Children(func() {
		ui.Column().Style(s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Left(0), s.Right(0),
			styleModalScrim).AccessHidden(true).OnClick(func() {
			if !a.sshConnecting.Peek() {
				a.closeSSHPanel()
			}
		})
		ui.Column().Style(s.Width(500), s.AlignSelf(s.Start), s.Padding(10), s.Gap(8), s.Background(colOverlayBG), s.Radius(radiusCard), s.Overflow(s.Clip), s.Cursor(s.CursorDefault), s.Shadow(s.BoxShadow{Y: 12, Blur: 32, Color: s.RGBA(0, 0, 0, 0.35)}), styleDialogCardHeightMotion).OverlayShortcut(0, ui.KeyEscape, func() {
			if a.sshConnecting.Peek() {
				a.cancelSSHConnect()
			} else {
				a.closeSSHPanel()
			}
		}).Children(func() {
			ui.Text(locales.SshTitle()).Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colChromeText))
			submitOnEnter := func(input *ui.TextInputElement) {
				input.OnSubmit(func() { a.connectSSH() })
				input.OnKey(func(k ui.KeyEvent) bool {
					if k.Key == ui.KeyEscape {
						if a.sshConnecting.Peek() {
							a.cancelSSHConnect()
						} else {
							a.closeSSHPanel()
						}
						return true
					}
					return false
				})
			}
			row := func(label, placeholder string, sig *ui.Signal[string], password bool) {
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Text(label).Style(s.Width(110))
					input := ui.TextInput(sig)
					if placeholder != "" {
						input.Placeholder(placeholder)
					}
					if password {
						input.Password(true)
					}
					submitOnEnter(input)
					input.Style(s.Width(320), s.Height(26), s.Radius(radiusControl), s.BorderWidth(0), s.Background(colInputBG), ui.Animate(motionTheme))
				})
			}
			rowWithButton := func(label, placeholder string, sig *ui.Signal[string], button string, onClick func()) {
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Text(label).Style(s.Width(110))
					input := ui.TextInput(sig)
					if placeholder != "" {
						input.Placeholder(placeholder)
					}
					submitOnEnter(input)
					input.Style(s.Width(236), s.Height(26), s.Radius(radiusControl), s.BorderWidth(0), s.Background(colInputBG), ui.Animate(motionTheme))
					ui.Button(button).Style(styleBoxButton, s.Height(26)).OnClick(onClick)
				})
			}
			hostRow := func(icon *ui.SVG, label string, tip string, onClick func()) {
				el := ui.Button("").Style(s.Height(32), s.Padding(0, 12), s.Radius(9), s.BorderWidth(0),
					s.Cursor(s.CursorPointer), s.Background(s.Transparent),
					s.Hover(s.Background(colChromeHover)), s.Pressed(s.Background(colChromePressed)),
					s.Width(s.Fill), s.Justify(s.Start), ui.Animate(motionMicro))
				el.Children(func() {
					ui.Row().Style(s.Gap(8), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
						if icon != nil {
							ui.Icon(icon).Style(s.Width(16), s.Height(16), s.TextColor(colChromeMuted))
						}
						ui.Text(label).Style(s.FontSize(13), s.TextColor(colChromeText), s.SingleLine(true))
						ui.Box().Style(s.Grow(1))
						ui.Text("›").Style(s.FontSize(14), s.TextColor(colChromeMuted))
					})
				})
				el.Label(label).FocusRing(false)
				if tip != "" {
					el.Tooltip(tip)
				}
				el.OnClick(onClick)
			}
			ui.DynamicOn(func() bool { return a.sshFormMode() }, func(form bool) {
				if form {
					ui.Column().Style(s.Width(s.Fill), s.Gap(8), styleViewSwitchMotion).Children(func() {
						ui.Show(func() bool { return a.sshHasSavedHosts() }, func() {
							ui.Button(locales.SshBackToHosts()).Style(styleFlatButton, s.Justify(s.Start)).FocusRing(false).OnClick(func() { a.showSSHList() })
						})
						row(locales.SshLabelHost(), locales.SshPlaceholderHost(), a.sshHost, false)
						row(locales.SshLabelUser(), locales.SshPlaceholderUser(), a.sshUser, false)
						row(locales.SshLabelPort(), locales.SshPlaceholderPort(), a.sshPort, false)
						rowWithButton(locales.SshLabelIdentity(), locales.SshPlaceholderIdentity(), a.sshKey, locales.SshBrowse(), func() { a.browseIdentityFile() })
						row(locales.SshLabelPassword(), locales.SshPlaceholderPassword(), a.sshPass, true)
						rowWithButton(locales.SshLabelRemoteFolder(), locales.SshPlaceholderRemoteFolder(), a.sshRoot, locales.SshBrowse(), func() { a.openSSHBrowser() })
						ui.Show(func() bool { return a.sshBrowse.open.Get() }, func() {
							a.sshBrowserView()
						})
						ui.Text(locales.SshPasswordsNeverSaved()).Style(mutedText)
						ui.Show(func() bool { return a.sshTrustUnknown.Get() != nil }, func() {
							unk := a.sshTrustUnknown.Peek()
							if unk == nil {
								return
							}
							ui.Column().Style(s.Gap(4), s.Padding(8), s.Radius(radiusControl), s.Background(colInputBG), styleCollapseVertMotion).Children(func() {
								ui.Text(locales.SshUnknownHostTitle(unk.Addr)).Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colChromeText))
								ui.Text(locales.SshFingerprint(unk.Fingerprint)).Style(mutedText)
								ui.Row().Style(s.Gap(8)).Children(func() {
									ui.PrimaryButton(locales.SshTrustRemember()).Style(s.Height(28), s.Radius(radiusControl), s.Padding(0, 12), s.Cursor(s.CursorPointer)).OnClick(func() { a.trustSSHHostKey(false) })
								})
							})
						})
						ui.Show(func() bool { return a.sshTrustMismatch.Get() != nil }, func() {
							mism := a.sshTrustMismatch.Peek()
							if mism == nil {
								return
							}
							ui.Column().Style(s.Gap(4), s.Padding(8), s.Radius(radiusControl), s.Background(colInputBG), styleCollapseVertMotion).Children(func() {
								ui.Text(locales.SshHostChangedTitle(mism.Addr)).Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colChromeText))
								ui.Text(locales.SshTrustedFps(strings.Join(mism.WantFingerprints, ", "))).Style(mutedText)
								ui.Text(locales.SshNewFp(mism.GotFingerprint)).Style(mutedText)
								ui.Row().Style(s.Gap(8)).Children(func() {
									ui.PrimaryButton(locales.SshReplaceTrust()).Style(s.Height(28), s.Radius(radiusControl), s.Padding(0, 12), s.Cursor(s.CursorPointer)).OnClick(func() { a.trustSSHHostKey(true) })
								})
							})
						})
						ui.Row().Style(s.Gap(8)).Children(func() {
							ui.Show(func() bool { return a.sshConnecting.Get() }, func() {
								ui.PrimaryButton(locales.SshConnecting()).Style(s.Height(28), s.Radius(radiusControl), s.Padding(0, 12), s.Cursor(s.CursorPointer)).Disabled(true)
								ui.Button(locales.DialogCancel()).Style(styleBoxButton, s.Height(28)).OnClick(func() { a.cancelSSHConnect() })
							}, func() {
								ui.PrimaryButton(locales.SshConnect()).Style(s.Height(28), s.Radius(radiusControl), s.Padding(0, 12), s.Cursor(s.CursorPointer)).OnClick(func() { a.connectSSH() })
								ui.Button(locales.DialogCancel()).Style(styleBoxButton, s.Height(28)).OnClick(func() { a.closeSSHPanel() })
							})
						})
					})
					return
				}
				ui.Column().Style(s.Width(s.Fill), s.Gap(8), styleViewSwitchMotion).Children(func() {
					ui.Show(func() bool { return len(a.sshRecentHosts()) > 0 }, func() {
						ui.Column().Style(s.Gap(4)).Children(func() {
							ui.Text(locales.SshRecentHosts()).Style(mutedText)
							for _, r := range a.sshRecentHosts() {
								hostRow(iconTerminal, sshRecentLabel(r), "", func() { a.fillSSHFromRecent(r) })
							}
						})
					})
					ui.Show(func() bool { return len(a.sshImportedHosts.Get()) > 0 }, func() {
						entries := a.sshImportedHosts.Peek()
						ui.Column().Style(s.Gap(4)).Children(func() {
							ui.Text(locales.SshOpensshConfig()).Style(mutedText)
							shown := min(len(entries), sshImportedPanelMax)
							for _, e := range entries[:shown] {
								hostRow(iconGlobe, sshImportedLabel(e), sshImportedTooltip(e), func() { a.fillSSHFromImported(e) })
							}
							if len(entries) > sshImportedPanelMax {
								ui.Text(locales.SshMoreInConfig(fmt.Sprint(len(entries) - sshImportedPanelMax))).Style(mutedText)
							}
						})
					})
					hostRow(iconSliders, locales.SshCustom(), locales.SshCustomTooltip(), func() { a.showSSHForm() })
					ui.Row().Style(s.Gap(8)).Children(func() {
						ui.Button(locales.DialogCancel()).Style(styleBoxButton, s.Height(28)).OnClick(func() { a.closeSSHPanel() })
					})
				})
			})
		})
	})
}

// sshRecentLabel is one recent-host row: user@hostLabel, then the
// port when non-default, then the remote root when recorded.
func sshRecentLabel(r RecentProject) string {
	label := remoteHostLabel(r.User, r.Host)
	if r.Port != 0 && r.Port != 22 {
		label += fmt.Sprintf(":%d", r.Port)
	}
	if r.Root != "" {
		label += "  " + r.Root
	}
	return label
}

// fillSSHFromRecent copies a recent SSH profile into the form
func (a *App) fillSSHFromRecent(r RecentProject) {
	a.sshHost.Set(r.Host)
	a.sshUser.Set(r.User)
	if r.Port > 0 {
		a.sshPort.Set(strconv.Itoa(r.Port))
	} else {
		a.sshPort.Set("")
	}
	a.sshKey.Set(r.Key)
	if r.Root != "" {
		a.sshRoot.Set(r.Root)
	} else {
		a.sshRoot.Set(".")
	}
	a.showSSHForm() // picking a saved host lands in the form, pre-filled
}

// sshImportedLabel is one imported-host row: the alias, plus a muted
func sshImportedLabel(e transport.SSHConfigHostEntry) string {
	h := e.Host
	if (h.HostName == "" || strings.EqualFold(h.HostName, e.Alias)) && h.User == "" && (h.Port == 0 || h.Port == 22) {
		return e.Alias
	}
	host := h.HostName
	if host == "" {
		host = e.Alias
	}
	dest := host
	if h.User != "" {
		dest = h.User + "@" + host
	}
	if h.Port != 0 && h.Port != 22 {
		dest += fmt.Sprintf(":%d", h.Port)
	}
	return e.Alias + " — " + dest
}

// sshImportedTooltip is the row's full resolution: every resolved
func sshImportedTooltip(e transport.SSHConfigHostEntry) string {
	h := e.Host
	parts := []string{e.Alias}
	if h.HostName != "" {
		parts = append(parts, "HostName "+h.HostName)
	}
	if h.User != "" {
		parts = append(parts, "User "+h.User)
	}
	if h.Port != 0 {
		parts = append(parts, fmt.Sprintf("Port %d", h.Port))
	}
	if h.IdentityFile != "" {
		parts = append(parts, "IdentityFile "+h.IdentityFile)
	}
	return strings.Join(parts, ", ")
}

// fillSSHFromImported copies an imported ssh_config entry into the
// form fields wholesale (never connects). Unlike the alias
func (a *App) fillSSHFromImported(e transport.SSHConfigHostEntry) {
	a.sshHost.Set(e.Alias)
	a.sshUser.Set(e.Host.User)
	if e.Host.Port > 0 {
		a.sshPort.Set(strconv.Itoa(e.Host.Port))
	} else {
		a.sshPort.Set("")
	}
	a.sshKey.Set(e.Host.IdentityFile)
	a.showSSHForm() // picking a saved host lands in the form, pre-filled
}

// openSSHBrowser dials a temporary connection from the current form
func (a *App) openSSHBrowser() {
	a.closeSSHBrowser()
	cfg, _, ok := a.buildSSHFormConfig()
	if !ok {
		return
	}
	formRoot := cfg.Root
	cfg.Root = "/"
	a.sshBrowse.open.Set(true)
	a.sshBrowse.err.Set("")
	a.sshBrowse.entries.Set(nil)
	a.sshBrowse.path.Set(".")
	a.sshBrowse.loading.Set(true)
	a.sshBrowse.gen++
	gen := a.sshBrowse.gen
	ctx, cancel := context.WithCancel(a.rootContext())
	a.sshBrowse.dialCancel = cancel
	bg.Go(func() {
		t, err := a.dialNewTransportCtx(ctx, cfg)
		a.postRun(func() {
			if gen != a.sshBrowse.gen {
				if t != nil {
					_ = t.Close()
				}
				return
			}
			a.sshBrowse.dialCancel = nil
			cancel()
			if err != nil {
				a.sshBrowse.loading.Set(false)
				a.sshBrowse.err.Set(err.Error())
				return
			}
			a.sshBrowseTransport = t
			a.loadSSHBrowserDir(sshBrowseInitialRel(formRoot, t), false)
		})
	})
}

// closeSSHBrowser hides the browser and closes its temporary
func (a *App) closeSSHBrowser() {
	if a.sshBrowse != nil && a.sshBrowse.dialCancel != nil {
		a.sshBrowse.dialCancel()
		a.sshBrowse.dialCancel = nil
	}
	if a.sshBrowseTransport == nil && a.sshBrowse != nil && !a.sshBrowse.open.Peek() {
		return
	}
	if a.sshBrowse != nil {
		a.sshBrowse.gen++
	}
	if a.sshBrowseTransport != nil {
		_ = a.sshBrowseTransport.Close()
		a.sshBrowseTransport = nil
	}
	if a.sshBrowse != nil {
		a.sshBrowse.open.Set(false)
		a.sshBrowse.entries.Set(nil)
		a.sshBrowse.err.Set("")
		a.sshBrowse.loading.Set(false)
		a.sshBrowse.path.Set(".")
	}
}

// loadSSHBrowserDir lists rel (relative to the browser transport root) off
// the UI thread; writeRoot syncs the landed directory into Remote folder.
func (a *App) loadSSHBrowserDir(rel string, writeRoot bool) {
	t := a.sshBrowseTransport
	if t == nil {
		return
	}
	rel = cleanSSHRel(rel)
	abs := t.RelToAbs(rel)
	a.sshBrowse.gen++
	gen := a.sshBrowse.gen
	a.sshBrowse.path.Set(rel)
	a.sshBrowse.err.Set("")
	a.sshBrowse.loading.Set(true)
	a.sshBrowse.entries.Set(nil)
	ctx := a.rootContext()
	bg.Go(func() {
		entries, err := t.List(ctx, rel)
		a.postRun(func() {
			if gen != a.sshBrowse.gen {
				return
			}
			a.sshBrowse.loading.Set(false)
			if err != nil {
				a.sshBrowse.err.Set(err.Error())
				return
			}
			var dirs []transport.DirEntry
			for _, e := range entries {
				if e.IsDir {
					dirs = append(dirs, e)
				}
			}
			sortBrowseDirs(dirs)
			if writeRoot {
				a.sshRoot.Set(abs)
			}
			a.sshBrowse.entries.Set(dirs)
		})
	})
}

// navigateSSHBrowser moves within the browsed root (rel is already
// normalized) and writes the landed folder into Remote folder.
func (a *App) navigateSSHBrowser(rel string) {
	a.loadSSHBrowserDir(rel, true)
}

// sshBrowseStartAbs resolves a form Remote folder value to an absolute
// remote path for the given login directory.
func sshBrowseStartAbs(formRoot, home string) string {
	home = path.Clean(strings.ReplaceAll(home, "\\", "/"))
	root := strings.TrimSpace(formRoot)
	switch {
	case root == "" || root == "." || root == "~":
		return home
	case strings.HasPrefix(root, "~/"):
		return path.Join(home, strings.TrimPrefix(root, "~/"))
	case strings.HasPrefix(root, "/"):
		return path.Clean(root)
	default:
		return path.Join(home, root)
	}
}

// remoteHomeAbs is implemented by remote transports that know the login
// home, so the folder browser can open on ~ or ~/sub.
type remoteHomeAbs interface{ HomeAbs() string }

// sshBrowseInitialRel maps the form's Remote folder value to a path
// relative to the temporary browser transport root.
func sshBrowseInitialRel(formRoot string, t transport.Transport) string {
	if t == nil {
		return "."
	}
	rootAbs := t.RootAbs()
	if h, ok := t.(remoteHomeAbs); ok && h.HomeAbs() != "" {
		start := sshBrowseStartAbs(formRoot, h.HomeAbs())
		if path.Clean(rootAbs) == "/" {
			rel := strings.TrimPrefix(path.Clean(start), "/")
			if rel == "" {
				return "."
			}
			return rel
		}
		base := strings.TrimSuffix(path.Clean(rootAbs), "/")
		start = path.Clean(start)
		if base == "" || start == base || strings.HasPrefix(start, base+"/") {
			rel := strings.TrimPrefix(strings.TrimPrefix(start, base), "/")
			if rel == "" || rel == "." {
				return "."
			}
			return rel
		}
		return "."
	}
	root := strings.TrimSpace(formRoot)
	if root == "" || root == "." {
		return "."
	}
	abs := filepath.FromSlash(root)
	if !filepath.IsAbs(abs) {
		abs = filepath.Join(rootAbs, abs)
	}
	rel, err := filepath.Rel(rootAbs, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "."
	}
	rel = filepath.ToSlash(filepath.Clean(rel))
	if rel == "." {
		return "."
	}
	return rel
}

// folderBrowseDisplayPath is the absolute path shown in a panel
// browser's header.
func folderBrowseDisplayPath(st *dirBrowserState, t transport.Transport) string {
	rel := st.path.Get()
	if t != nil {
		return strings.ReplaceAll(t.RelToAbs(rel), "\\", "/")
	}
	return rel
}

// folderBrowserView is the in-panel folder browser used by the SSH and
// WSL connect forms: directories of the current path, ".." to go up,
// inline loading/error lines. Browsing writes the landed folder back
// into the form, so Connect needs no separate confirmation step.
func (a *App) folderBrowserView(st *dirBrowserState, t transport.Transport, closeFn func(), navigate func(string)) {
	ui.Column().Style(s.Gap(4), s.Padding(8), s.Radius(radiusControl), s.Background(colInputBG), styleCollapseVertMotion).Children(func() {
		ui.Row().Style(s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Text(func() string { return locales.FolderLabel(folderBrowseDisplayPath(st, t)) }).
				Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colChromeText), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
			ui.Button("×").Style(s.Width(22), s.Height(22), s.Padding(0), s.Radius(radiusControl), s.BorderWidth(0),
				s.Cursor(s.CursorPointer), s.Background(s.Transparent), s.Hover(s.Background(colChromeHover)),
				s.FontSize(13), s.TextColor(colChromeMuted), ui.Animate(motionMicro)).
				FocusRing(false).Label(locales.SshBrowserClose()).Tooltip(locales.SshBrowserClose()).
				OnClick(closeFn)
		})
		ui.Show(func() bool { return st.loading.Get() }, func() {
			loadingLine(locales.PickerLoading())
		})
		ui.Show(func() bool { return st.err.Get() != "" }, func() {
			ui.Text(st.err).Style(s.FontSize(12), s.TextColor(colError))
		})
		type browseRowItem struct {
			key      string
			rel      string
			name     string
			label    string
			isFolder bool
		}
		browseRows := ui.NewMemoFunc(func() []browseRowItem {
			cur := st.path.Get()
			entries := st.entries.Get()
			out := make([]browseRowItem, 0, len(entries)+1)
			if cur != "." {
				parent := path.Dir(cur)
				out = append(out, browseRowItem{key: "..", rel: parent, name: "..", label: "..", isFolder: false})
			}
			for _, e := range entries {
				rel := e.Name
				if cur != "." {
					rel = path.Join(cur, e.Name)
				}
				out = append(out, browseRowItem{key: rel, rel: rel, name: e.Name, label: e.Name, isFolder: true})
			}
			return out
		}, slices.Equal)
		ui.List(browseRows,
			func(it browseRowItem) string { return it.key },
			func(it browseRowItem, _ ui.ListRow) {
				a.browseDirRow(it.rel, it.name, it.label, it.isFolder, func() {
					navigate(it.rel)
				})
			}).Style(s.Height(168), s.Width(s.Fill)).RowHeight(28)
	})
}

// sshBrowserView renders the SSH connect form's folder browser.
func (a *App) sshBrowserView() {
	a.folderBrowserView(a.sshBrowse, a.sshBrowseTransport, a.closeSSHBrowser, a.navigateSSHBrowser)
}

// cleanSSHRel normalizes a browser-relative path, "." on any error.
func cleanSSHRel(rel string) string {
	cleaned, err := transport.CleanRel(rel)
	if err != nil {
		return "."
	}
	return cleaned
}
