package app

import (
	"fmt"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"vsgo/internal/transport"
)

// sshPanel is the Connect SSH form (VS Code's remote-wired counterpart:
// pick the host, everything else then runs on that machine).
func (a *App) sshPanel() {
	ui.Column().Style(s.Padding(10), s.Gap(8), s.Background(colOverlayBG), s.Radius(radiusControl), s.Overflow(s.Clip), s.Cursor(s.CursorDefault)).Children(func() {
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
		ui.Row().Style(s.Gap(8)).Children(func() {
			ui.PrimaryButton("Connect").Style(s.Height(28), s.Radius(radiusControl), s.Padding(0, 12), s.Cursor(s.CursorPointer)).OnClick(func() { a.connectSSH() })
			ui.Button("Cancel").Style(styleBoxButton, s.Height(28)).OnClick(func() { a.sshOpen.Set(false) })
		})
	})
}

// connectSSH dials in a background goroutine and opens the project on
// success. The password is cleared from the signal either way.
func (a *App) connectSSH() {
	host := strings.TrimSpace(a.sshHost.Peek())
	if host == "" {
		a.toastMsg("ssh: host is required")
		return
	}
	port := 22
	if p := strings.TrimSpace(a.sshPort.Peek()); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			a.toastMsg("ssh: invalid port " + p)
			return
		}
		port = n
	}
	cfg := transport.SSHConfig{
		Host:         host,
		User:         strings.TrimSpace(a.sshUser.Peek()),
		Port:         port,
		IdentityFile: strings.TrimSpace(a.sshKey.Peek()),
		Password:     a.sshPass.Peek(),
		Root:         strings.TrimSpace(a.sshRoot.Peek()),
		Logf:         a.sshLogf,
	}
	a.sshPass.Set("") // in-memory only; drop the signal copy now
	a.serverText.Set("connecting to " + host + "…")
	a.dialSSH(cfg, func(st *transport.SSH) {
		a.sshOpen.Set(false)
		a.openProject(st)
		a.recordRecent(RecentProject{
			Kind: "ssh", Host: cfg.Host, User: cfg.User, Port: cfg.Port,
			Key: cfg.IdentityFile, Root: st.RootAbs(),
		})
		a.serverText.Set(fmt.Sprintf("SSH %s@%s", cfg.User, host))
	})
}

// dialSSH connects in the background and runs onSuccess on the UI
// thread with the opened transport (shared by the connect panel, the
// recent-projects list, and startup restore).
func (a *App) dialSSH(cfg transport.SSHConfig, onSuccess func(*transport.SSH)) {
	go func() {
		st, err := transport.NewSSH(cfg)
		a.postRun(func() {
			if err != nil {
				a.serverText.Set("")
				a.toastMsg(err.Error())
				return
			}
			onSuccess(st)
		})
	}()
}

// openRecentSSH dials a saved SSH recent entry.
func (a *App) openRecentSSH(r RecentProject) {
	cfg := transport.SSHConfig{
		Host: r.Host, User: r.User, Port: r.Port,
		IdentityFile: r.Key, Root: r.Root,
		Logf: a.sshLogf,
	}
	a.serverText.Set("connecting to " + r.Host + "…")
	a.dialSSH(cfg, func(st *transport.SSH) {
		a.openProject(st)
		a.recordRecent(r)
		a.serverText.Set(fmt.Sprintf("SSH %s@%s", cfg.User, cfg.Host))
	})
}
