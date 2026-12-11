package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"strconv"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"vsgo/internal/bg"
	"vsgo/internal/transport"
)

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

// clearTrustPrompt hides both host-key prompts and drops the retained
// dial copy (which may hold the password).
func (a *App) clearTrustPrompt() {
	a.sshTrustUnknown.Set(nil)
	a.sshTrustMismatch.Set(nil)
	a.sshPendingCfg = transport.SSHConfig{}
	a.sshPendingHost = ""
}

// closeSSHPanel closes the connect form and every sub-state that
// holds a dial copy (trust prompts, the folder browser's temporary
// connection). The password signal is left as typed; it is dropped
// at the next connect attempt per existing policy.
func (a *App) closeSSHPanel() {
	a.sshOpen.Set(false)
	a.clearTrustPrompt()
	a.closeSSHBrowser()
}

// sshFormMode reports the panel state: true = manual form,
// false = saved-hosts list (T-0052). A nil signal (hand-built
// Apps in tests) reads as form, the pre-T-0052 behavior.
func (a *App) sshFormMode() bool {
	return a.sshPanelForm == nil || a.sshPanelForm.Get()
}

// showSSHForm switches the panel to the manual form.
func (a *App) showSSHForm() {
	if a.sshPanelForm != nil {
		a.sshPanelForm.Set(true)
	}
}

// showSSHList switches the panel back to the saved-hosts list.
func (a *App) showSSHList() {
	if a.sshPanelForm != nil {
		a.sshPanelForm.Set(false)
	}
}

// sshHasSavedHosts reports whether either saved-host source has
// entries (OpenSSH config signal tracked for rendering).
func (a *App) sshHasSavedHosts() bool {
	if a.sshImportedHosts != nil && len(a.sshImportedHosts.Get()) > 0 {
		return true
	}
	return len(a.sshRecentHosts()) > 0
}

// resetSSHPanelMode picks the state for a fresh panel open
// (T-0052): saved hosts -> list, none -> straight to the form.
// Peek-based: it runs inside the sshOpen watch apply, where a
// tracked read would subscribe the wrong watcher.
func (a *App) resetSSHPanelMode() {
	if a.sshPanelForm == nil {
		return
	}
	imported := 0
	if a.sshImportedHosts != nil {
		imported = len(a.sshImportedHosts.Peek())
	}
	a.sshPanelForm.Set(imported == 0 && len(a.sshRecentHosts()) == 0)
}

// sshRecentHosts is the panel's recent-host list: SSH profiles from
// settings.Recent (most recent first), capped at 5.
func (a *App) sshRecentHosts() []RecentProject {
	var out []RecentProject
	for _, r := range a.settings.Recent {
		if r.Kind != "ssh" {
			continue
		}
		out = append(out, r)
		if len(out) == 5 {
			break
		}
	}
	return out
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

// sshImportedPanelMax caps the OpenSSH config rows in the panel;
// the rest collapse into one muted "+N more" line (the panel has
// limited height — batch 1 already had to fix clipping there).
const sshImportedPanelMax = 6

// refreshSSHImportedHosts re-reads the ssh_config alias list into
// its signal. Called from the sshOpen watch in View (view.go), never
// from rendering. Any read error just empties the list: the section
// hides and the rest of the panel is unaffected.
func (a *App) refreshSSHImportedHosts() {
	if a.sshImportedHosts == nil {
		return
	}
	path := a.sshConfigFile()
	if path == "" {
		a.sshImportedHosts.Set(nil)
		a.resetSSHPanelMode()
		return
	}
	entries, err := transport.ListSSHConfigHosts(path)
	if err != nil {
		entries = nil
	}
	a.sshImportedHosts.Set(entries)
	a.resetSSHPanelMode()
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

// browseIdentityFile picks a local identity file with the native
// dialog. mygo's OpenDialogOptions.Directory=false (the default)
// selects files, unlike openFolder's Directory=true; the seam
// replaces it in tests.
func (a *App) browseIdentityFile() {
	var path string
	var ok bool
	if a.pickIdentityFile != nil {
		path, ok = a.pickIdentityFile()
	} else {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: "Select identity file"})
		if err != nil || len(paths) == 0 {
			return
		}
		path, ok = paths[0], true
	}
	if ok && path != "" {
		a.sshKey.Set(path)
	}
}

// buildSSHFormConfig reads the panel fields into a dial config:
// ssh_config alias fields visibly fill the empty form fields, the
// port is validated, and the password is peeked (not cleared, not
// retained by the App). ok=false already toasted the reason.
func (a *App) buildSSHFormConfig() (cfg transport.SSHConfig, typedHost string, ok bool) {
	host := strings.TrimSpace(a.sshHost.Peek())
	if host == "" {
		a.toastMsg("ssh: host is required")
		return transport.SSHConfig{}, "", false
	}
	res, found := a.resolveSSHHostAlias(host)
	if found {
		if strings.TrimSpace(a.sshUser.Peek()) == "" && res.User != "" {
			a.sshUser.Set(res.User)
		}
		if strings.TrimSpace(a.sshPort.Peek()) == "" && res.Port > 0 {
			a.sshPort.Set(strconv.Itoa(res.Port))
		}
		if strings.TrimSpace(a.sshKey.Peek()) == "" && res.IdentityFile != "" {
			a.sshKey.Set(res.IdentityFile)
		}
	}
	dialHost := host
	if found && res.HostName != "" {
		dialHost = res.HostName
	}
	port := 0
	if p := strings.TrimSpace(a.sshPort.Peek()); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			a.toastMsg("ssh: invalid port " + p)
			return transport.SSHConfig{}, "", false
		}
		port = n
	}
	if port == 0 {
		port = 22
	}
	return transport.SSHConfig{
		Host:           dialHost,
		User:           strings.TrimSpace(a.sshUser.Peek()),
		Port:           port,
		IdentityFile:   strings.TrimSpace(a.sshKey.Peek()),
		Password:       a.sshPass.Peek(),
		Root:           strings.TrimSpace(a.sshRoot.Peek()),
		Logf:           a.sshLogf,
		KnownHostsPath: a.sshKnownHostsPath,
	}, host, true
}

// cancelSSHConnect aborts the in-flight panel dial; its completion
// (context.Canceled) runs the cancelled cleanup in dialPanelSSH.
func (a *App) cancelSSHConnect() {
	if a.sshDialCancel != nil {
		a.sshDialCancel()
	}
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

func (a *App) sshConfigFile() string {
	if a.sshConfigPath != "" {
		return a.sshConfigPath
	}
	p, err := transport.DefaultSSHConfigPath()
	if err != nil {
		return ""
	}
	return p
}

// resolveSSHHostAlias resolves host (an ssh_config alias or a literal
// “host”) against ~/.ssh/config. found is false when nothing matched.
func (a *App) resolveSSHHostAlias(host string) (transport.SSHConfigHost, bool) {
	path := a.sshConfigFile()
	if path == "" {
		return transport.SSHConfigHost{}, false
	}
	res, found, err := transport.ResolveSSHConfig(path, host)
	if err != nil || !found {
		return transport.SSHConfigHost{}, false
	}
	return res, true
}

// applySSHConfigAlias fills cfg from the ssh_config resolution of
// cfg.Host: HostName becomes the dial address; User/Port/IdentityFile
// only fill fields the caller left empty.
func (a *App) applySSHConfigAlias(cfg transport.SSHConfig) transport.SSHConfig {
	res, found := a.resolveSSHHostAlias(cfg.Host)
	if !found {
		return cfg
	}
	if res.HostName != "" {
		cfg.Host = res.HostName
	}
	if cfg.User == "" {
		cfg.User = res.User
	}
	if cfg.Port == 0 && res.Port > 0 {
		cfg.Port = res.Port
	}
	if cfg.IdentityFile == "" {
		cfg.IdentityFile = res.IdentityFile
	}
	return cfg
}

// connectSSH dials in a background goroutine and opens the project on
// success. The password signal is cleared at attempt time (existing
// policy); the cfg copy is retained only while a trust retry may need
// it. On failure the typed form fields are preserved and the panel
// stays open; unknown/mismatched host keys surface as trust prompts
// instead of a raw toast.
func (a *App) connectSSH() {
	if a.sshConnecting.Peek() {
		return
	}
	cfg, host, ok := a.buildSSHFormConfig()
	if !ok {
		return
	}
	a.closeSSHBrowser()
	a.sshPass.Set("") // in-memory only; drop the signal copy now
	a.clearTrustPrompt()
	a.sshPendingCfg = cfg
	a.sshPendingHost = host
	a.dialPanelSSH(cfg, host)
}

// dialPanelSSH connects for the panel flow (connectSSH and trust
// retries). originalHost is what the user typed (alias or literal):
// it is what the recent-project profile and the status line record,
// even when cfg.Host is the resolved dial address.
func (a *App) dialPanelSSH(cfg transport.SSHConfig, originalHost string) {
	// Connecting… and any trust prompt live in the form state
	// (T-0052): a dial can only be in flight from there, but pin
	// it so no path (retry, programmatic) strands them in list.
	a.showSSHForm()
	// A failed dial while an existing remote project is still live
	// must not mark that session disconnected (the panel is an
	// overlay over the current project).
	prevState := a.remoteState.Peek()
	a.closeSSHBrowser()
	// A panel connect is the newest intent: supersede handled
	// dials (stub activation/recent/restore/reconnect) still in
	// flight so their landings cannot hijack this switch.
	a.dialSeq++
	ctx, cancel := context.WithCancel(context.Background())
	a.sshDialGen++
	gen := a.sshDialGen
	a.sshDialCancel = cancel
	a.sshConnecting.Set(true)
	a.serverText.Set("connecting to " + originalHost + "…")
	a.remoteState.Set(remoteStateConnecting)
	bg.Go(func() {
		t, err := a.dialNewTransportCtx(ctx, cfg)
		a.postRun(func() {
			if gen != a.sshDialGen {
				if t != nil {
					_ = t.Close()
				}
				return
			}
			// Capture cancellation BEFORE cancel() below: after it,
			// ctx.Err() is Canceled for every outcome.
			wasCancelled := errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled)
			a.sshConnecting.Set(false)
			a.sshDialCancel = nil
			cancel()
			if err != nil {
				if wasCancelled {
					// Cancelled dial: fields stay, panel stays, and
					// the pre-dial state is restored — a first
					// connect goes back to "" (no session, hence
					// no disconnect banner), a live session keeps
					// its state. The retained password copy drops.
					a.remoteState.Set(prevState)
					a.serverText.Set("")
					a.clearTrustPrompt()
					a.sshOpen.Set(true)
					a.toastMsg("ssh: connection cancelled")
					return
				}
				if prevState == remoteStateConnected {
					a.remoteState.Set(remoteStateConnected)
				} else if prevState == remoteStateDisconnected || prevState == remoteStateReconnecting {
					a.remoteState.Set(prevState)
				} else {
					a.remoteState.Set(remoteStateDisconnected)
				}
				a.handlePanelDialError(cfg, originalHost, err)
				return
			}
			// Dial succeeded: openProject parks the outgoing bundle
			// (T-0061) — a switch never destroys documents, so no
			// discard confirm runs here; prevState above still
			// serves only the cancelled/failed-dial restores.
			a.sshOpen.Set(false)
			a.clearTrustPrompt()
			a.openProjectIntent(t, trustIntentExplicitRemote)
			a.recordRecent(RecentProject{
				Kind: "ssh", Host: originalHost, User: cfg.User, Port: cfg.Port,
				Key: cfg.IdentityFile, Root: t.RootAbs(),
			})
			a.markRemoteConnected(cfg, originalHost, t)
			a.serverText.Set("SSH " + a.remoteHost.Peek())
		})
	})
}

// handlePanelDialError runs on the UI thread after a panel dial
// failure. Form fields are never cleared here (only the password
// signal, at attempt time, per existing policy); host-key failures
// become trust prompts and everything keeps the panel open for retry.
func (a *App) handlePanelDialError(cfg transport.SSHConfig, originalHost string, err error) {
	a.serverText.Set("")
	a.sshOpen.Set(true)
	a.showSSHForm() // trust prompts (below) render in the form state (T-0052)
	var unk *transport.UnknownHostKeyError
	var mism *transport.HostKeyMismatchError
	switch {
	case errors.As(err, &unk):
		a.sshTrustMismatch.Set(nil)
		a.sshTrustUnknown.Set(unk)
		a.sshPendingCfg = cfg
		a.sshPendingHost = originalHost
	case errors.As(err, &mism):
		a.sshTrustUnknown.Set(nil)
		a.sshTrustMismatch.Set(mism)
		a.sshPendingCfg = cfg
		a.sshPendingHost = originalHost
	default:
		a.clearTrustPrompt()
		a.toastMsg(err.Error())
	}
}

func (a *App) knownHostsFileFor(cfg transport.SSHConfig) (string, error) {
	if cfg.KnownHostsPath != "" {
		return cfg.KnownHostsPath, nil
	}
	if a.sshKnownHostsPath != "" {
		return a.sshKnownHostsPath, nil
	}
	return transport.DefaultKnownHostsPath()
}

// trustSSHHostKey handles "Trust & Remember" (replace=false) and
// "Replace & Trust" (replace=true): write (after removing, for a
// changed key) the presented key to known_hosts, then retry the
// retained dial verbatim.
func (a *App) trustSSHHostKey(replace bool) {
	cfg := a.sshPendingCfg
	originalHost := a.sshPendingHost
	path, err := a.knownHostsFileFor(cfg)
	if err != nil || path == "" {
		a.toastMsg("ssh: cannot locate known_hosts")
		return
	}
	if replace {
		mism := a.sshTrustMismatch.Peek()
		if mism == nil || mism.Key == nil {
			return
		}
		if err := transport.RemoveKnownHost(path, mism.Addr); err != nil {
			a.toastMsg(err.Error())
			return
		}
		if err := transport.WriteKnownHost(path, mism.Addr, mism.Key); err != nil {
			a.toastMsg(err.Error())
			return
		}
	} else {
		unk := a.sshTrustUnknown.Peek()
		if unk == nil || unk.Key == nil {
			return
		}
		if err := transport.WriteKnownHost(path, unk.Addr, unk.Key); err != nil {
			a.toastMsg(err.Error())
			return
		}
	}
	a.clearTrustPrompt()
	a.sshPendingCfg = cfg
	a.sshPendingHost = originalHost
	a.dialPanelSSH(cfg, originalHost)
}

// dialNewTransport is the SSH dial seam: tests inject dialTransport,
// production falls through to transport.NewSSH. The app-layer
// keepalive default is applied here (transport 0 means disabled, so
// only this layer knows the production value).
func (a *App) dialNewTransport(cfg transport.SSHConfig) (transport.Transport, error) {
	return a.dialNewTransportCtx(context.Background(), cfg)
}

// dialNewTransportCtx is dialNewTransport with the attempt context:
// the ctx seam wins, then the legacy seam (which cannot abort — the
// panel flow gen-guards its late result instead), then the real
// cancellable transport dial.
func (a *App) dialNewTransportCtx(ctx context.Context, cfg transport.SSHConfig) (transport.Transport, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if cfg.KeepAliveSeconds == 0 {
		cfg.KeepAliveSeconds = sshKeepAliveSeconds
	}
	if a.dialTransportCtx != nil {
		return a.dialTransportCtx(ctx, cfg)
	}
	if a.dialTransport != nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return a.dialTransport(cfg)
	}
	return transport.NewSSHContext(ctx, cfg)
}

// sshDialWaiter is one caller's claim on a shared dial. seq is the
// dialSeq intent taken at call time; only the waiter whose seq is
// still dialSeq at landing is current.
type sshDialWaiter struct {
	seq       int
	onSuccess func(transport.Transport)
	onError   func(error)
}

// sshDialCall is the single in-flight dial for one connection
// identity. Waiters join it instead of dialing again.
type sshDialCall struct {
	waiters []sshDialWaiter
}

// sshDialIdentity keys the single flight: the connection-defining
// parts of cfg, with port 0 normalized to 22 and the password
// represented by a short in-memory hash (two different passwords
// must never share a dial; the hash never leaves this process).
func sshDialIdentity(cfg transport.SSHConfig) string {
	port := cfg.Port
	if port == 0 {
		port = 22
	}
	pw := sha256.Sum256([]byte(cfg.Password))
	return strings.ToLower(cfg.Host) + "|" + cfg.User + "|" + strconv.Itoa(port) +
		"|" + cfg.IdentityFile + "|" + cfg.Root + "|" + hex.EncodeToString(pw[:])[:12]
}

// dialSSHHandled connects in the background and runs onSuccess on the
// UI thread with the opened transport (shared by the connect panel,
// the recent-projects list, and startup restore); nil onError keeps
// the original behavior (clear the connecting text, toast the error).
//
// Single flight + generation (T-0072): concurrent calls for the
// same connection identity share one dial; every call takes a new
// dialSeq, and at landing only the newest intent's callback runs.
// A superseded success transport is closed (never leaked, never
// activates the wrong bundle); a superseded failure is silent.
// dialPanelSSH (its own cancellable path) and clearRemoteProject
// bump dialSeq so they supersede handled intents as well.
func (a *App) dialSSHHandled(cfg transport.SSHConfig, onSuccess func(transport.Transport), onError func(error)) {
	a.dialSeq++
	seq := a.dialSeq
	if a.dialInflight == nil {
		a.dialInflight = map[string]*sshDialCall{}
	}
	key := sshDialIdentity(cfg)
	if call, ok := a.dialInflight[key]; ok {
		call.waiters = append(call.waiters, sshDialWaiter{seq: seq, onSuccess: onSuccess, onError: onError})
		return
	}
	call := &sshDialCall{waiters: []sshDialWaiter{{seq: seq, onSuccess: onSuccess, onError: onError}}}
	a.dialInflight[key] = call
	bg.Go(func() {
		t, err := a.dialNewTransport(cfg)
		a.postRun(func() {
			if a.dialInflight[key] == call {
				delete(a.dialInflight, key)
			}
			var latest *sshDialWaiter
			for i := range call.waiters {
				if call.waiters[i].seq == a.dialSeq {
					latest = &call.waiters[i]
				}
			}
			if err != nil {
				if latest == nil {
					return // superseded failure: silent
				}
				if latest.onError != nil {
					latest.onError(err)
					return
				}
				a.serverText.Set("")
				a.toastMsg(err.Error())
				return
			}
			if latest == nil {
				_ = t.Close() // superseded intent: never leak, never activate
				return
			}
			latest.onSuccess(t)
		})
	})
}

// openRecentSSH dials a saved SSH recent entry. The profile stores
// the alias as typed, so resolving it again here (and only filling
// empty profile fields) keeps recents dialable by alias.
func (a *App) openRecentSSH(r RecentProject) {
	cfg := transport.SSHConfig{
		Host: r.Host, User: r.User, Port: r.Port,
		IdentityFile: r.Key, Root: r.Root,
		Logf:           a.sshLogf,
		KnownHostsPath: a.sshKnownHostsPath,
	}
	cfg = a.applySSHConfigAlias(cfg)
	prevState := a.remoteState.Peek()
	a.serverText.Set("connecting to " + r.Host + "…")
	a.remoteState.Set(remoteStateConnecting)
	a.dialSSHHandled(cfg, func(t transport.Transport) {
		// Dial succeeded: openProject parks the outgoing bundle
		// (T-0061) — no discard confirm on a switch. prevState
		// remains only for the onError trust-flow restore below.
		a.openProjectIntent(t, trustIntentExplicitRemote)
		a.recordRecent(r)
		a.markRemoteConnected(cfg, r.Host, t)
		a.serverText.Set("SSH " + a.remoteHost.Peek())
	}, func(err error) {
		// Host-key failures join the panel trust flow (T-0060):
		// handlePanelDialError opens the panel in form state,
		// sets the trust prompt, and retains cfg/originalHost so
		// Trust retries through dialPanelSSH (park-only switch).
		// Restore the pre-dial remote state first, exactly as
		// dialPanelSSH's failure path does, so a live session is
		// not mislabeled disconnected under the trust prompt.
		var unk *transport.UnknownHostKeyError
		var mism *transport.HostKeyMismatchError
		if errors.As(err, &unk) || errors.As(err, &mism) {
			switch prevState {
			case remoteStateConnected, remoteStateDisconnected, remoteStateReconnecting:
				a.remoteState.Set(prevState)
			default:
				a.remoteState.Set(remoteStateDisconnected)
			}
			a.handlePanelDialError(cfg, r.Host, err)
			return
		}
		a.remoteState.Set(remoteStateDisconnected)
		a.serverText.Set("")
		a.toastMsg(err.Error())
	})
}
