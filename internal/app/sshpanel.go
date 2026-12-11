package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"strings"

	"github.com/egoist/mygo"

	"vsgo/internal/bg"
	"vsgo/internal/transport"
)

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
