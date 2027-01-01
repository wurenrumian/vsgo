package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"vsgo/internal/bg"
	"vsgo/internal/locales"
	"vsgo/internal/transport"
)

// clearTrustPrompt hides both host-key prompts and drops the retained
func (a *App) clearTrustPrompt() {
	a.sshTrustUnknown.Set(nil)
	a.sshTrustMismatch.Set(nil)
	a.sshPendingCfg = transport.SSHConfig{}
	a.sshPendingHost = ""
}

// closeSSHPanel closes the connect form and every sub-state
func (a *App) closeSSHPanel() {
	a.sshOpen.Set(false)
	a.clearTrustPrompt()
	a.closeSSHBrowser()
}

// sshFormMode reports the panel state: true = manual form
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

// sshHasSavedHosts reports whether either saved-host source
func (a *App) sshHasSavedHosts() bool {
	if a.sshImportedHosts != nil && len(a.sshImportedHosts.Get()) > 0 {
		return true
	}
	return len(a.sshRecentHosts()) > 0
}

// resetSSHPanelMode picks the state for a fresh panel open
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

// sshRecentHosts is the panel's recent-host list: SSH profiles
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

// sshImportedPanelMax caps the OpenSSH config rows in the panel
const sshImportedPanelMax = 6

// refreshSSHImportedHosts re-reads the ssh_config alias list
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

// browseIdentityFile picks a local identity file with the native
func (a *App) browseIdentityFile() {
	var path string
	var ok bool
	if a.pickIdentityFile != nil {
		path, ok = a.pickIdentityFile()
	} else {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: locales.SshPickIdentityTitle()})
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
// ssh_config alias fields visibly fill the empty form fields
func (a *App) buildSSHFormConfig() (cfg transport.SSHConfig, typedHost string, ok bool) {
	host := strings.TrimSpace(a.sshHost.Peek())
	if host == "" {
		a.toastMsg(locales.ToastSshHostRequired())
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
			a.toastMsg(locales.ToastSshInvalidPort(p))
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
func (a *App) cancelSSHConnect() {
	if a.sshDialCancel != nil {
		a.sshDialCancel()
	}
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

// resolveSSHHostAlias resolves host against ssh_config.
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

// applySSHConfigAlias fills cfg from the ssh_config resolution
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
	if len(cfg.IdentityFiles) == 0 {
		if files := res.IdentityFileList(); len(files) > 0 {
			cfg.IdentityFiles = files
		}
	}
	if !cfg.IdentitiesOnly && res.IdentitiesOnly {
		cfg.IdentitiesOnly = true
	}
	if cfg.IdentityAgent == "" && res.IdentityAgent != "" {
		cfg.IdentityAgent = res.IdentityAgent
	}
	if cfg.ProxyJump == "" && res.ProxyJump != "" {
		cfg.ProxyJump = res.ProxyJump
	}
	if cfg.SSHConfigPath == "" {
		cfg.SSHConfigPath = a.sshConfigFile()
	}
	return cfg
}

// connectSSH dials in a background goroutine and opens the project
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

// dialPanelSSH dials cfg for the SSH connect/trust flow.
func (a *App) dialPanelSSH(cfg transport.SSHConfig, originalHost string) {
	a.showSSHForm()
	prevState := a.remoteState.Peek()
	a.closeSSHBrowser()
	a.dialSeq++
	ctx, cancel := context.WithCancel(a.rootContext())
	a.sshDialGen++
	gen := a.sshDialGen
	a.sshDialCancel = cancel
	a.sshConnecting.Set(true)
	a.serverText.Set("connecting to " + originalHost + "…")
	a.remoteState.Set(remoteStateConnecting)
	dialSeq := a.beginRemoteDial(remoteHostLabel(cfg.User, originalHost))
	start := time.Now()
	bg.Go(func() {
		t, err := a.dialNewTransportCtx(ctx, cfg)
		a.postRun(func() {
			if gen != a.sshDialGen {
				if t != nil {
					_ = t.Close()
				}
				return
			}
			a.endRemoteDial(dialSeq)
			wasCancelled := errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled)
			diagErr := err
			if diagErr == nil {
				diagErr = ctx.Err()
			}
			a.sshConnecting.Set(false)
			a.sshDialCancel = nil
			cancel()
			if err != nil {
				if diagErr != nil {
					a.recordOpError("ssh dial", classifySSHError(diagErr), start, diagErr)
				}
				if wasCancelled {
					a.remoteState.Set(prevState)
					a.serverText.Set("")
					a.clearTrustPrompt()
					a.sshOpen.Set(true)
					a.toastMsg(locales.ToastSshConnectionCancelled())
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
			a.recordOpSuccess("ssh dial", start)
			a.sshOpen.Set(false)
			a.clearTrustPrompt()
			if !a.openProjectIntent(t, trustIntentExplicitRemote) {
				a.remoteState.Set(prevState)
				return
			}
			a.recordRecent(RecentProject{
				Kind: "ssh", Host: originalHost, User: cfg.User, Port: cfg.Port,
				Key: cfg.IdentityFile, Root: t.RootAbs(),
			})
			a.markRemoteConnected(sshRemoteProfile(cfg), originalHost, t)
			a.serverText.Set("SSH " + a.remoteHost.Peek())
		})
	})
}

// handlePanelDialError runs on the UI thread after a panel dial
func (a *App) handlePanelDialError(cfg transport.SSHConfig, originalHost string, err error) {
	a.serverText.Set("")
	a.sshOpen.Set(true)
	a.showSSHForm() // trust prompts (below) render in the form state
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

// trustSSHHostKey records (or replaces) the pending SSH host key.
func (a *App) trustSSHHostKey(replace bool) {
	cfg := a.sshPendingCfg
	originalHost := a.sshPendingHost
	path, err := a.knownHostsFileFor(cfg)
	if err != nil || path == "" {
		a.toastMsg(locales.ToastSshCannotLocateKnownHosts())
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

// dialNewTransportCtx is the SSH dial seam: the ctx seam wins, then
// the legacy seam (which cannot abort mid-dial, pre-checked only).
func (a *App) dialNewTransportCtx(ctx context.Context, cfg transport.SSHConfig) (transport.Transport, error) {
	if ctx == nil {
		ctx = a.rootContext()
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
// dialSeq intent taken at call time; only the waiter whose seq
type sshDialWaiter struct {
	seq       int
	onSuccess func(transport.Transport)
	onError   func(error)
}

// sshDialCall is the single in-flight dial for one connection
type sshDialCall struct {
	waiters []sshDialWaiter
}

// sshDialIdentity keys the single flight: the connection-defining
func sshDialIdentity(cfg transport.SSHConfig) string {
	port := cfg.Port
	if port == 0 {
		port = 22
	}
	pw := sha256.Sum256([]byte(cfg.Password))
	return strings.ToLower(cfg.Host) + "|" + cfg.User + "|" + strconv.Itoa(port) +
		"|" + cfg.IdentityFile + "|" + cfg.Root + "|" + hex.EncodeToString(pw[:])[:12]
}

// dialSSHHandled dials an SSH config; see dialRemoteHandled.
func (a *App) dialSSHHandled(cfg transport.SSHConfig, onSuccess func(transport.Transport), onError func(error)) {
	a.dialRemoteHandled(sshRemoteProfile(cfg), onSuccess, onError)
}

// dialRemoteHandled dials p (SSH or WSL) in the background and invokes
// callbacks on the UI thread; identical targets share one in-flight dial.
func (a *App) dialRemoteHandled(p remoteProfile, onSuccess func(transport.Transport), onError func(error)) {
	a.dialSeq++
	seq := a.dialSeq
	if a.dialInflight == nil {
		a.dialInflight = map[string]*sshDialCall{}
	}
	key := remoteDialIdentity(p)
	if call, ok := a.dialInflight[key]; ok {
		call.waiters = append(call.waiters, sshDialWaiter{seq: seq, onSuccess: onSuccess, onError: onError})
		return
	}
	call := &sshDialCall{waiters: []sshDialWaiter{{seq: seq, onSuccess: onSuccess, onError: onError}}}
	a.dialInflight[key] = call
	op := "ssh dial"
	if p.isWSL() {
		op = "wsl dial"
	}
	start := time.Now()
	bg.Go(func() {
		ctx, cancel := context.WithCancel(a.rootContext())
		defer cancel()
		t, err := a.dialRemoteCtx(ctx, p)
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
				a.recordOpError(op, classifySSHError(err), start, err)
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
			a.recordOpSuccess(op, start)
			latest.onSuccess(t)
		})
	})
}

// openRecentSSH dials a saved SSH recent entry. The profile stores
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
	dialSeq := a.beginRemoteDial(remoteHostLabel(cfg.User, r.Host))
	a.dialSSHHandled(cfg, func(t transport.Transport) {
		a.endRemoteDial(dialSeq)
		if !a.openProjectIntent(t, trustIntentExplicitRemote) {
			a.remoteState.Set(prevState)
			return
		}
		a.recordRecent(r)
		a.markRemoteConnected(sshRemoteProfile(cfg), r.Host, t)
		a.serverText.Set("SSH " + a.remoteHost.Peek())
	}, func(err error) {
		a.endRemoteDial(dialSeq)
		// Host-key failures join the panel trust flow:
		// handlePanelDialError opens the panel in form state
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
