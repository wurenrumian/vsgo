package app

import (
	"errors"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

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
		ui.Column().Style(s.Width(500), s.Padding(10), s.Gap(8), s.Background(colOverlayBG), s.Radius(radiusControl), s.Overflow(s.Clip), s.Cursor(s.CursorDefault), s.Shadow(s.BoxShadow{Y: 12, Blur: 32, Color: s.RGBA(0, 0, 0, 0.35)})).Children(func() {
			ui.Text("Connect to SSH host").Style(s.FontWeight(s.Bold), s.FontSize(13), s.TextColor(colChromeText))
			row := func(label string, sig *ui.Signal[string], password bool) {
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.Text(label).Style(s.Width(110))
					input := ui.TextInput(sig)
					if password {
						input.Password(true)
					}
					input.Style(s.Width(320), s.Height(26), s.Radius(radiusControl), s.BorderWidth(0), s.Background(colInputBG))
				})
			}
			row("Host", a.sshHost, false)
			row("User", a.sshUser, false)
			row("Port", a.sshPort, false)
			row("Identity file", a.sshKey, false)
			row("Password", a.sshPass, true)
			row("Remote folder", a.sshRoot, false)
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
				ui.PrimaryButton("Connect").Style(s.Height(28), s.Radius(radiusControl), s.Padding(0, 12), s.Cursor(s.CursorPointer)).OnClick(func() { a.connectSSH() })
				ui.Button("Cancel").Style(styleBoxButton, s.Height(28)).OnClick(func() {
					a.sshOpen.Set(false)
					a.clearTrustPrompt()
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
	host := strings.TrimSpace(a.sshHost.Peek())
	if host == "" {
		a.toastMsg("ssh: host is required")
		return
	}
	// ssh_config alias (T-0024 transport side): a matching Host block
	// supplies the dial HostName, and User/Port/IdentityFile visibly
	// fill only the form fields the user left empty. The recent-
	// project profile below still records the alias as typed.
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
			return
		}
		port = n
	}
	if port == 0 {
		port = 22
	}
	cfg := transport.SSHConfig{
		Host:           dialHost,
		User:           strings.TrimSpace(a.sshUser.Peek()),
		Port:           port,
		IdentityFile:   strings.TrimSpace(a.sshKey.Peek()),
		Password:       a.sshPass.Peek(),
		Root:           strings.TrimSpace(a.sshRoot.Peek()),
		Logf:           a.sshLogf,
		KnownHostsPath: a.sshKnownHostsPath,
	}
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
	// A failed dial while an existing remote project is still live
	// must not mark that session disconnected (the panel is an
	// overlay over the current project).
	prevState := a.remoteState.Peek()
	a.serverText.Set("connecting to " + originalHost + "…")
	a.remoteState.Set(remoteStateConnecting)
	a.dialSSHHandled(cfg, func(t transport.Transport) {
		a.sshOpen.Set(false)
		a.clearTrustPrompt()
		a.openProject(t)
		a.recordRecent(RecentProject{
			Kind: "ssh", Host: originalHost, User: cfg.User, Port: cfg.Port,
			Key: cfg.IdentityFile, Root: t.RootAbs(),
		})
		a.markRemoteConnected(cfg, originalHost, t)
		a.serverText.Set("SSH " + a.remoteHost.Peek())
	}, func(err error) {
		if prevState == remoteStateConnected {
			a.remoteState.Set(remoteStateConnected)
		} else {
			a.remoteState.Set(remoteStateDisconnected)
		}
		a.handlePanelDialError(cfg, originalHost, err)
	})
}

// handlePanelDialError runs on the UI thread after a panel dial
// failure. Form fields are never cleared here (only the password
// signal, at attempt time, per existing policy); host-key failures
// become trust prompts and everything keeps the panel open for retry.
func (a *App) handlePanelDialError(cfg transport.SSHConfig, originalHost string, err error) {
	a.serverText.Set("")
	a.sshOpen.Set(true)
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
	if cfg.KeepAliveSeconds == 0 {
		cfg.KeepAliveSeconds = sshKeepAliveSeconds
	}
	if a.dialTransport != nil {
		return a.dialTransport(cfg)
	}
	return transport.NewSSH(cfg)
}

// dialSSHHandled connects in the background and runs onSuccess on the
// UI thread with the opened transport (shared by the connect panel,
// the recent-projects list, and startup restore); nil onError keeps
// the original behavior (clear the connecting text, toast the error).
func (a *App) dialSSHHandled(cfg transport.SSHConfig, onSuccess func(transport.Transport), onError func(error)) {
	go func() {
		t, err := a.dialNewTransport(cfg)
		a.postRun(func() {
			if err != nil {
				if onError != nil {
					onError(err)
					return
				}
				a.serverText.Set("")
				a.toastMsg(err.Error())
				return
			}
			onSuccess(t)
		})
	}()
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
	a.serverText.Set("connecting to " + r.Host + "…")
	a.remoteState.Set(remoteStateConnecting)
	a.dialSSHHandled(cfg, func(t transport.Transport) {
		a.openProject(t)
		a.recordRecent(r)
		a.markRemoteConnected(cfg, r.Host, t)
		a.serverText.Set("SSH " + a.remoteHost.Peek())
	}, func(err error) {
		a.remoteState.Set(remoteStateDisconnected)
		a.serverText.Set("")
		a.toastMsg(err.Error())
	})
}
