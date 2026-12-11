package app

import (
	"context"
	"fmt"
	"path"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"vsgo/internal/bg"
	"vsgo/internal/transport"
)

// sshpanel_view.go: SSH overlay rendering (sshPanel card, saved-hosts
// list rows and their form-fill handlers, host-key trust prompts,
// remote folder browser sub-view and its dial/list orchestration).
// Split from sshpanel.go (panel state, ~/.ssh/config refresh, form
// validation, connect/dial/trust orchestration); same package, no
// behavior change.
// sshPanel is the Connect SSH form (VS Code's remote-wired counterpart:
// pick the host, everything else then runs on that machine).
//
// It renders as an absolutely positioned overlay (the pickerPanel
// pattern), NOT as an in-flow strip: in-flow, this panel sat above the
// Fill-height editor pane in the main column, the editor pane was
// allocated over the panel's lower half, and Connect (rect y≈316 at
// 1280×800) was painted over and unclickable even though it was inside
// the window. Absolute + ZIndex takes the panel out of the column
// flow so neither the editor nor anything else can cover it.
func (a *App) sshPanel() {
	ui.Row().Style(s.Position(s.Absolute), s.Top(36), s.Left(0), s.Right(0), s.ZIndex(50),
		s.Padding(14, 24, 0), s.Justify(s.Center)).Children(func() {
		ui.Column().Style(s.Width(500), s.Padding(10), s.Gap(8), s.Background(colOverlayBG), s.Radius(radiusCard), s.Overflow(s.Clip), s.Cursor(s.CursorDefault), s.Shadow(s.BoxShadow{Y: 12, Blur: 32, Color: s.RGBA(0, 0, 0, 0.35)})).OverlayShortcut(0, ui.KeyEscape, func() {
			// Esc outside a text field (list state, or focus on a
			// button): same semantics as the fields' OnKey below —
			// cancel an in-flight dial, else close the panel. The
			// picker panel's pattern (picker.go).
			if a.sshConnecting.Peek() {
				a.cancelSSHConnect()
			} else {
				a.closeSSHPanel()
			}
		}).Children(func() {
			ui.Text("Connect to SSH host").Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colChromeText))
			// Enter submits the form from any field (the prompt
			// panel's OnSubmit pattern); Esc closes the panel (or
			// cancels an in-flight dial) like the prompt panels.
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
			row := func(label string, sig *ui.Signal[string], password bool) {
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Text(label).Style(s.Width(110))
					input := ui.TextInput(sig)
					if password {
						input.Password(true)
					}
					submitOnEnter(input)
					input.Style(s.Width(320), s.Height(26), s.Radius(radiusControl), s.BorderWidth(0), s.Background(colInputBG))
				})
			}
			rowWithButton := func(label string, sig *ui.Signal[string], button string, onClick func()) {
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Text(label).Style(s.Width(110))
					input := ui.TextInput(sig)
					submitOnEnter(input)
					input.Style(s.Width(236), s.Height(26), s.Radius(radiusControl), s.BorderWidth(0), s.Background(colInputBG))
					ui.Button(button).Style(styleBoxButton, s.Height(26)).OnClick(onClick)
				})
			}
			// hostRow is one saved-host entry in the list state: a
			// 32px card row (icon + label + trailing chevron) with a
			// hover wash, so entries read as clickable rows that open
			// the pre-filled detail form — not plain text lines
			// (user feedback: the old transparent 26px rows looked
			// like static text and the detail page felt hidden).
			hostRow := func(icon *ui.SVG, label string, tip string, onClick func()) {
				el := ui.Button("").Style(s.Height(32), s.Padding(0, 12), s.Radius(9), s.BorderWidth(0),
					s.Cursor(s.CursorPointer), s.Background(s.Transparent),
					s.Hover(s.Background(colChromeHover)), s.Pressed(s.Background(colChromePressed)),
					s.Width(s.Fill), s.Justify(s.Start))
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
			// Two states (T-0052): the saved-hosts list is the
			// default when Recent hosts or OpenSSH config entries
			// exist; the manual form is entered on purpose (Custom…
			// entry, or picking a saved host, which pre-fills it).
			// With no saved hosts the open-time reset lands here in
			// form state directly (refreshSSHImportedHosts).
			ui.Show(func() bool { return !a.sshFormMode() }, func() {
				// Recent SSH hosts (T-0024): click fills the form
				// and switches to it; it never connects by itself.
				ui.Show(func() bool { return len(a.sshRecentHosts()) > 0 }, func() {
					ui.Column().Style(s.Gap(4)).Children(func() {
						ui.Text("Recent hosts").Style(mutedText)
						for _, r := range a.sshRecentHosts() {
							r := r
							hostRow(iconTerminal, sshRecentLabel(r), "", func() { a.fillSSHFromRecent(r) })
						}
					})
				})
				// OpenSSH config hosts (live ~/.ssh/config list,
				// refreshed on panel open): click fills the form
				// and switches to it; it never connects by itself.
				ui.Show(func() bool { return len(a.sshImportedHosts.Get()) > 0 }, func() {
					entries := a.sshImportedHosts.Peek()
					ui.Column().Style(s.Gap(4)).Children(func() {
						ui.Text("OpenSSH config").Style(mutedText)
						shown := len(entries)
						if shown > sshImportedPanelMax {
							shown = sshImportedPanelMax
						}
						for _, e := range entries[:shown] {
							e := e
							hostRow(iconGlobe, sshImportedLabel(e), sshImportedTooltip(e), func() { a.fillSSHFromImported(e) })
						}
						if len(entries) > sshImportedPanelMax {
							ui.Text(fmt.Sprintf("+%d more in ~/.ssh/config", len(entries)-sshImportedPanelMax)).Style(mutedText)
						}
					})
				})
				// Manual entry point: always present in list state.
				// Manual/detail configuration entry: filled box-button
				// face so it reads as the way into the detail form,
				// distinct from the saved-host rows above.
				// Manual/detail configuration entry: the same transparent
				// host-row face as the saved entries (user feedback: the
				// filled gray bar read as a second Cancel and stole the
				// eye). The sliders icon + trailing chevron + position
				// after the saved hosts still mark it as the way into
				// the detail form.
				hostRow(iconSliders, "Custom…", "Type host, user, port and password manually", func() { a.showSSHForm() })
				ui.Row().Style(s.Gap(8)).Children(func() {
					ui.Button("Cancel").Style(styleBoxButton, s.Height(28)).OnClick(func() { a.closeSSHPanel() })
				})
			})
			ui.Show(func() bool { return a.sshFormMode() }, func() {
				// Back to the saved-hosts list, only when there is
				// one to go back to.
				ui.Show(func() bool { return a.sshHasSavedHosts() }, func() {
					ui.Button("← Back to hosts").Style(styleFlatButton, s.Justify(s.Start)).FocusRing(false).OnClick(func() { a.showSSHList() })
				})
				row("Host", a.sshHost, false)
				row("User", a.sshUser, false)
				row("Port", a.sshPort, false)
				rowWithButton("Identity file", a.sshKey, "Browse…", func() { a.browseIdentityFile() })
				row("Password", a.sshPass, true)
				rowWithButton("Remote folder", a.sshRoot, "Browse…", func() { a.openSSHBrowser() })
				ui.Show(func() bool { return a.sshBrowse.open.Get() }, func() {
					a.sshBrowserView()
				})
				ui.Text("Leave user empty for the current account; identity file optional when using an agent or default keys. Password is never saved.").Style(mutedText)
				// Host-key trust prompts (T-0026 MVP): the dial already
				// failed closed; trusting writes known_hosts and retries.
				ui.Show(func() bool { return a.sshTrustUnknown.Get() != nil }, func() {
					unk := a.sshTrustUnknown.Peek()
					if unk == nil {
						return
					}
					ui.Column().Style(s.Gap(4), s.Padding(8), s.Radius(radiusControl), s.Background(colInputBG)).Children(func() {
						ui.Text("Unknown host key for "+unk.Addr).Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colChromeText))
						ui.Text("Fingerprint: " + unk.Fingerprint).Style(mutedText)
						ui.Row().Style(s.Gap(8)).Children(func() {
							ui.PrimaryButton("Trust & Remember").Style(s.Height(28), s.Radius(radiusControl), s.Padding(0, 12), s.Cursor(s.CursorPointer)).OnClick(func() { a.trustSSHHostKey(false) })
						})
					})
				})
				ui.Show(func() bool { return a.sshTrustMismatch.Get() != nil }, func() {
					mism := a.sshTrustMismatch.Peek()
					if mism == nil {
						return
					}
					ui.Column().Style(s.Gap(4), s.Padding(8), s.Radius(radiusControl), s.Background(colInputBG)).Children(func() {
						ui.Text("Host key changed for "+mism.Addr).Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colChromeText))
						ui.Text("Trusted: " + strings.Join(mism.WantFingerprints, ", ")).Style(mutedText)
						ui.Text("New: " + mism.GotFingerprint).Style(mutedText)
						ui.Row().Style(s.Gap(8)).Children(func() {
							ui.PrimaryButton("Replace & Trust").Style(s.Height(28), s.Radius(radiusControl), s.Padding(0, 12), s.Cursor(s.CursorPointer)).OnClick(func() { a.trustSSHHostKey(true) })
						})
					})
				})
				ui.Row().Style(s.Gap(8)).Children(func() {
					ui.Show(func() bool { return a.sshConnecting.Get() }, func() {
						ui.PrimaryButton("Connecting…").Style(s.Height(28), s.Radius(radiusControl), s.Padding(0, 12), s.Cursor(s.CursorPointer)).Disabled(true)
						ui.Button("Cancel").Style(styleBoxButton, s.Height(28)).OnClick(func() { a.cancelSSHConnect() })
					}, func() {
						ui.PrimaryButton("Connect").Style(s.Height(28), s.Radius(radiusControl), s.Padding(0, 12), s.Cursor(s.CursorPointer)).OnClick(func() { a.connectSSH() })
						ui.Button("Cancel").Style(styleBoxButton, s.Height(28)).OnClick(func() { a.closeSSHPanel() })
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
// fields (never connects, never touches the password field).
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
	a.showSSHForm() // picking a saved host lands in the form, pre-filled (T-0052)
}

// sshImportedLabel is one imported-host row: the alias, plus a muted
// " — user@hostname(:port)" suffix when the resolution differs from
// the bare alias or carries a user/non-default port. Port 0 and 22
// never print.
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
// field that is set, after the alias.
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
// auto-fill in buildSSHFormConfig — which only fills EMPTY fields
// at connect time — an explicit click adopts the entry's resolved
// values entire: empty User/Port/IdentityFile clear stale fields.
// sshRoot and sshPass are left untouched.
func (a *App) fillSSHFromImported(e transport.SSHConfigHostEntry) {
	a.sshHost.Set(e.Alias)
	a.sshUser.Set(e.Host.User)
	if e.Host.Port > 0 {
		a.sshPort.Set(strconv.Itoa(e.Host.Port))
	} else {
		a.sshPort.Set("")
	}
	a.sshKey.Set(e.Host.IdentityFile)
	a.showSSHForm() // picking a saved host lands in the form, pre-filled (T-0052)
}

// openSSHBrowser dials a temporary connection from the current form
// (password peeked, never retained on the App) and lists the typed
// root's subdirectories inside the panel. Re-browsing closes the
// previous temporary connection first. Dial failures land inline
// in the browser area, not as a toast.
func (a *App) openSSHBrowser() {
	a.closeSSHBrowser()
	cfg, _, ok := a.buildSSHFormConfig()
	if !ok {
		return
	}
	a.sshBrowse.open.Set(true)
	a.sshBrowse.err.Set("")
	a.sshBrowse.entries.Set(nil)
	a.sshBrowse.path.Set(".")
	a.sshBrowse.loading.Set(true)
	a.sshBrowse.gen++
	gen := a.sshBrowse.gen
	// Cancellable dial: closing the panel (closeSSHBrowser) or
	// re-browsing cancels it instead of hanging up to the dial
	// timeout after the panel is gone.
	ctx, cancel := context.WithCancel(context.Background())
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
			a.loadSSHBrowserDir(".")
		})
	})
}

// closeSSHBrowser hides the browser and closes its temporary
// transport (SSH Close is safe to call again: keepalive stop is
// once-guarded and the remaining closes are nil/error-tolerant,
// and callers ignore the error). Stale listings are gen-dropped.
func (a *App) closeSSHBrowser() {
	// Cancel any in-flight browser dial first (even when no
	// transport landed yet): its landing is gen-dropped/closed.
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

// loadSSHBrowserDir lists rel (relative to the browsed root) off
// the UI thread and publishes only directories.
func (a *App) loadSSHBrowserDir(rel string) {
	t := a.sshBrowseTransport
	if t == nil {
		return
	}
	rel = cleanSSHRel(rel)
	a.sshBrowse.gen++
	gen := a.sshBrowse.gen
	a.sshBrowse.path.Set(rel)
	a.sshBrowse.err.Set("")
	a.sshBrowse.loading.Set(true)
	a.sshBrowse.entries.Set(nil)
	bg.Go(func() {
		entries, err := t.List(rel)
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
			a.sshBrowse.entries.Set(dirs)
		})
	})
}

// navigateSSHBrowser moves within the browsed root (rel is already
// root-relative; ".." is resolved by the caller, never escaping).
func (a *App) navigateSSHBrowser(rel string) {
	a.loadSSHBrowserDir(rel)
}

// useSSHBrowserFolder writes the browsed folder back into the
// Remote folder field and closes the browser (and its transport).
// A "."/empty typed root takes the browsed relative path; an
// absolute or ~ typed root keeps its base (Join), so the written
// path still names the folder that was browsed.
func (a *App) useSSHBrowserFolder() {
	if a.sshBrowseTransport == nil {
		return
	}
	rel := a.sshBrowse.path.Peek()
	a.sshRoot.Set(sshBrowseWrittenPath(strings.TrimSpace(a.sshRoot.Peek()), rel))
	a.closeSSHBrowser()
}

func sshBrowseWrittenPath(base, rel string) string {
	rel = cleanSSHRel(rel)
	if rel == "." {
		if base == "" {
			return "."
		}
		return base
	}
	if base == "" || base == "." {
		return rel
	}
	return path.Join(base, rel)
}

// sshBrowserView is the in-panel folder browser: directories of the
// current browsed path, ".." to go up, inline loading/error lines.
func (a *App) sshBrowserView() {
	ui.Column().Style(s.Gap(4), s.Padding(8), s.Radius(radiusControl), s.Background(colInputBG)).Children(func() {
		ui.Text(func() string { return "Folder: " + a.sshBrowse.path.Get() }).Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colChromeText))
		ui.Show(func() bool { return a.sshBrowse.loading.Get() }, func() {
			ui.Text("Loading…").Style(mutedText)
		})
		ui.Show(func() bool { return a.sshBrowse.err.Get() != "" }, func() {
			ui.Text(a.sshBrowse.err).Style(s.FontSize(12), s.TextColor(colError))
		})
		// Dynamic: the entries/path signals change long after the
		// panel first built; a plain loop here would freeze at the
		// initial (empty) listing.
		ui.ScrollView().Style(s.Height(168), s.Width(s.Fill)).Children(func() {
			ui.Dynamic(func() {
				ui.Show(func() bool { return a.sshBrowse.path.Get() != "." }, func() {
					parent := path.Dir(a.sshBrowse.path.Peek())
					a.browseDirRow(parent, "..", "..", false, func() {
						a.navigateSSHBrowser(parent)
					})
				})
				for _, e := range a.sshBrowse.entries.Get() {
					e := e
					cur := a.sshBrowse.path.Peek()
					rel := e.Name
					if cur != "." {
						rel = path.Join(cur, e.Name)
					}
					a.browseDirRow(rel, e.Name, e.Name, true, func() {
						a.navigateSSHBrowser(rel)
					})
				}
			})
		})
		ui.Row().Style(s.Gap(8)).Children(func() {
			ui.PrimaryButton("Use this folder").Style(s.Height(28), s.Radius(radiusControl), s.Padding(0, 12), s.Cursor(s.CursorPointer)).OnClick(func() { a.useSSHBrowserFolder() })
		})
	})
}

// cleanSSHRel normalizes a browser-relative path, "." on any error.
func cleanSSHRel(rel string) string {
	cleaned, err := transport.CleanRel(rel)
	if err != nil {
		return "."
	}
	return cleaned
}
