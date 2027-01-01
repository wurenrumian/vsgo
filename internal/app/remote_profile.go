package app

import (
	"context"
	"strings"

	"vsgo/internal/transport"
)

// remote kinds stored in RecentProject.Kind and bundle descriptors.
const (
	remoteKindSSH = "ssh"
	remoteKindWSL = "wsl"
)

func isRemoteKind(kind string) bool {
	return kind == remoteKindSSH || kind == remoteKindWSL
}

// remoteProfile is one remote connection profile (SSH or WSL) kept for
// reconnect and session restore; SSH passwords stay memory-only.
type remoteProfile struct {
	Kind string // remoteKindSSH | remoteKindWSL
	SSH  transport.SSHConfig
	WSL  transport.WSLConfig
}

func sshRemoteProfile(cfg transport.SSHConfig) remoteProfile {
	return remoteProfile{Kind: remoteKindSSH, SSH: cfg}
}

func wslRemoteProfile(cfg transport.WSLConfig) remoteProfile {
	return remoteProfile{Kind: remoteKindWSL, WSL: cfg}
}

func (p remoteProfile) isWSL() bool { return p.Kind == remoteKindWSL }

// hasProfile reports whether p carries a reconnectable target.
func (p remoteProfile) hasProfile() bool {
	if p.isWSL() {
		return strings.TrimSpace(p.WSL.Distro) != ""
	}
	return strings.TrimSpace(p.SSH.Host) != ""
}

// label is the saved profile name (SSH host/alias, or WSL distro).
func (p remoteProfile) label() string {
	if p.isWSL() {
		return strings.TrimSpace(p.WSL.Distro)
	}
	return strings.TrimSpace(p.SSH.Host)
}

// hostLabel is the chip/status name of the connected session.
func (p remoteProfile) hostLabel() string {
	if p.isWSL() {
		return remoteHostLabel(p.WSL.User, p.WSL.Distro)
	}
	return remoteHostLabel(p.SSH.User, p.SSH.Host)
}

// serverPrefix prefixes the status-bar server text ("SSH " / "WSL ").
func (p remoteProfile) serverPrefix() string {
	if p.isWSL() {
		return "WSL "
	}
	return "SSH "
}

// withRoot returns a copy whose project root is root.
func (p remoteProfile) withRoot(root string) remoteProfile {
	if p.isWSL() {
		p.WSL.Root = root
	} else {
		p.SSH.Root = root
	}
	return p
}

// hadPassword reports a memory-only SSH password session (never redialed).
func (p remoteProfile) hadPassword() bool { return !p.isWSL() && p.SSH.Password != "" }

// dropSecret clears the memory-only password before the profile is kept.
func (p remoteProfile) dropSecret() remoteProfile {
	p.SSH.Password = ""
	return p
}

// recent builds the persisted recent-project record for p.
func (p remoteProfile) recent() RecentProject {
	if p.isWSL() {
		return RecentProject{Kind: remoteKindWSL, Distro: p.WSL.Distro, User: p.WSL.User, Root: p.WSL.Root}
	}
	return RecentProject{Kind: remoteKindSSH, Host: p.SSH.Host, User: p.SSH.User, Port: p.SSH.Port, Key: p.SSH.IdentityFile, Root: p.SSH.Root}
}

// profileForRecent rebuilds a dialable profile from a stored record or
// stub bundle descriptor, resolving SSH ssh_config aliases.
func (a *App) profileForRecent(r RecentProject) remoteProfile {
	if r.Kind == remoteKindWSL {
		return wslRemoteProfile(transport.WSLConfig{Distro: r.Distro, User: r.User, Root: r.Root})
	}
	cfg := transport.SSHConfig{
		Host: r.Host, User: r.User, Port: r.Port,
		IdentityFile: r.Key, Root: r.Root,
		Logf:           a.sshLogf,
		KnownHostsPath: a.sshKnownHostsPath,
	}
	return sshRemoteProfile(a.applySSHConfigAlias(cfg))
}

// dialRemoteCtx dials p off the UI thread.
func (a *App) dialRemoteCtx(ctx context.Context, p remoteProfile) (transport.Transport, error) {
	if p.isWSL() {
		if a.dialWSL != nil {
			return a.dialWSL(ctx, p.WSL)
		}
		return transport.NewWSLContext(ctx, p.WSL)
	}
	return a.dialNewTransportCtx(ctx, p.SSH)
}

// remoteDialIdentity keys in-flight dial dedup across both kinds.
func remoteDialIdentity(p remoteProfile) string {
	if p.isWSL() {
		return "wsl|" + strings.ToLower(p.WSL.Distro) + "|" + p.WSL.User + "|" + p.WSL.Root
	}
	return sshDialIdentity(p.SSH)
}

// openRecentProject opens a recents entry of any kind.
func (a *App) openRecentProject(r RecentProject) {
	switch r.Kind {
	case remoteKindSSH:
		a.openRecentSSH(r)
	case remoteKindWSL:
		a.openRecentWSL(r)
	default:
		a.openProjectLocal(r.Path)
	}
}
