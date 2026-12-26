package transport

import (
	"context"
	"fmt"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

type proxyJumpHop struct {
	User string
	Host string
	Port int
}

// parseProxyJumpSpecs splits a comma-separated ProxyJump directive into hops
// of the form [user@]host[:port] (supporting bracketed IPv6 literals).
func parseProxyJumpSpecs(raw string) ([]proxyJumpHop, error) {
	var hops []proxyJumpHop
	for part := range strings.SplitSeq(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		var hop proxyJumpHop
		rest := part
		if at := strings.LastIndexByte(rest, '@'); at >= 0 {
			hop.User = strings.TrimSpace(rest[:at])
			rest = strings.TrimSpace(rest[at+1:])
		}
		if strings.HasPrefix(rest, "[") {
			if closeIdx := strings.IndexByte(rest, ']'); closeIdx > 0 {
				hop.Host = rest[1:closeIdx]
				tail := rest[closeIdx+1:]
				if strings.HasPrefix(tail, ":") {
					p, err := strconv.Atoi(tail[1:])
					if err != nil || p < 1 || p > 65535 {
						return nil, fmt.Errorf("ssh: invalid ProxyJump port in %q", part)
					}
					hop.Port = p
				}
			} else {
				return nil, fmt.Errorf("ssh: malformed ProxyJump host %q", part)
			}
		} else if colon := strings.LastIndexByte(rest, ':'); colon > 0 && strings.IndexByte(rest, ':') == colon {
			hop.Host = rest[:colon]
			p, err := strconv.Atoi(rest[colon+1:])
			if err != nil || p < 1 || p > 65535 {
				return nil, fmt.Errorf("ssh: invalid ProxyJump port in %q", part)
			}
			hop.Port = p
		} else {
			hop.Host = rest
		}
		if hop.Host == "" {
			return nil, fmt.Errorf("ssh: empty ProxyJump host in %q", part)
		}
		hops = append(hops, hop)
	}
	return hops, nil
}

func resolveJumpHopConfig(base SSHConfig, hop proxyJumpHop) SSHConfig {
	jcfg := SSHConfig{
		Host:                  hop.Host,
		User:                  hop.User,
		Port:                  hop.Port,
		Password:              base.Password,
		Logf:                  base.Logf,
		HostKeyCallback:       base.HostKeyCallback,
		InsecureIgnoreHostKey: base.InsecureIgnoreHostKey,
		KnownHostsPath:        base.KnownHostsPath,
		SSHConfigPath:         base.SSHConfigPath,
	}
	cfgPath := base.SSHConfigPath
	if cfgPath == "" {
		cfgPath, _ = DefaultSSHConfigPath()
	}
	if cfgPath != "" {
		if res, found, err := ResolveSSHConfig(cfgPath, hop.Host); err == nil && found {
			if res.HostName != "" {
				jcfg.Host = res.HostName
			}
			if jcfg.User == "" && res.User != "" {
				jcfg.User = res.User
			}
			if jcfg.Port == 0 && res.Port > 0 {
				jcfg.Port = res.Port
			}
			if res.IdentityFile != "" {
				jcfg.IdentityFile = res.IdentityFile
			}
			if files := res.IdentityFileList(); len(files) > 0 {
				jcfg.IdentityFiles = files
			}
			jcfg.IdentitiesOnly = res.IdentitiesOnly
			if res.IdentityAgent != "" {
				jcfg.IdentityAgent = res.IdentityAgent
			}
		}
	}
	if jcfg.User == "" {
		jcfg.User = base.User
	}
	if jcfg.Port == 0 {
		jcfg.Port = 22
	}
	return jcfg
}

func dialViaProxyJump(ctx context.Context, cfg SSHConfig, targetAddr string, timeout time.Duration) (net.Conn, []*ssh.Client, []io.Closer, error) {
	hops, err := parseProxyJumpSpecs(cfg.ProxyJump)
	if err != nil {
		return nil, nil, nil, err
	}
	if len(hops) == 0 {
		dialer := net.Dialer{Timeout: timeout}
		conn, derr := dialer.DialContext(ctx, "tcp", targetAddr)
		return conn, nil, nil, derr
	}
	var (
		clients    []*ssh.Client
		agentConns []io.Closer
	)
	cleanup := func() {
		for _, client := range slices.Backward(clients) {
			_ = client.Close()
		}
		for _, ac := range agentConns {
			_ = ac.Close()
		}
	}
	for _, hop := range hops {
		jcfg := resolveJumpHopConfig(cfg, hop)
		hopAddr := net.JoinHostPort(jcfg.Host, strconv.Itoa(jcfg.Port))
		methods, ac, _, merr := sshAuthMethods(jcfg)
		if merr != nil {
			cleanup()
			return nil, nil, nil, fmt.Errorf("proxyjump %s: %w", hopAddr, merr)
		}
		if ac != nil {
			agentConns = append(agentConns, ac)
		}
		hkcb := jcfg.HostKeyCallback
		var hkRec *hostKeyRecorder
		if hkcb == nil {
			var herr error
			hkcb, hkRec, herr = hostKeyCallback(jcfg)
			if herr != nil {
				cleanup()
				return nil, nil, nil, fmt.Errorf("proxyjump %s: %w", hopAddr, herr)
			}
		}
		jClientCfg := &ssh.ClientConfig{
			User:            jcfg.User,
			Auth:            methods,
			HostKeyCallback: hkcb,
			Timeout:         timeout,
		}
		var raw net.Conn
		var derr error
		if len(clients) == 0 {
			dialer := net.Dialer{Timeout: timeout}
			raw, derr = dialer.DialContext(ctx, "tcp", hopAddr)
		} else {
			raw, derr = dialThroughSSHClient(ctx, clients[len(clients)-1], hopAddr, timeout)
		}
		if derr != nil {
			cleanup()
			return nil, nil, nil, fmt.Errorf("proxyjump dial %s: %w", hopAddr, derr)
		}
		stopCtx := context.AfterFunc(ctx, func() { _ = raw.Close() })
		stopTimer := closeOnTimeout(raw, timeout)
		sc, chans, reqs, serr := ssh.NewClientConn(raw, hopAddr, jClientCfg)
		timedOut := stopTimer()
		stopCtx()
		if serr != nil {
			_ = raw.Close()
			cleanup()
			if ctx.Err() != nil {
				return nil, nil, nil, fmt.Errorf("proxyjump %s: %w", hopAddr, ctx.Err())
			}
			if timedOut {
				return nil, nil, nil, fmt.Errorf("proxyjump handshake %s: %w", hopAddr, context.DeadlineExceeded)
			}
			if typed := hkRec.recorded(); typed != nil {
				return nil, nil, nil, fmt.Errorf("proxyjump %s: %w", hopAddr, typed)
			}
			return nil, nil, nil, fmt.Errorf("proxyjump handshake %s: %w", hopAddr, serr)
		}
		clients = append(clients, ssh.NewClient(sc, chans, reqs))
	}
	targetConn, err := dialThroughSSHClient(ctx, clients[len(clients)-1], targetAddr, timeout)
	if err != nil {
		cleanup()
		return nil, nil, nil, fmt.Errorf("proxyjump forward to %s: %w", targetAddr, err)
	}
	return targetConn, clients, agentConns, nil
}

func dialThroughSSHClient(ctx context.Context, client *ssh.Client, addr string, timeout time.Duration) (net.Conn, error) {
	type res struct {
		c   net.Conn
		err error
	}
	ch := make(chan res, 1)
	go func() {
		c, err := client.Dial("tcp", addr)
		ch <- res{c: c, err: err}
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case r := <-ch:
		return r.c, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		return nil, fmt.Errorf("timed out dialing %s through jump host", addr)
	}
}
