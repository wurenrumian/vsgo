package transport_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vsgo/internal/transport"
)

// Benchmark scales (T-0023): the synthetic ssh_config below.
const (
	benchSSHMainHosts    = 60 // Host blocks in the top-level config
	benchSSHIncludeHosts = 20 // Host blocks in the Include'd file
)

// writeBenchSSHConfig builds the benchmark fixture once: a global
// defaults block, a wildcard block, 60 hosts in the main file, an
// `Include conf.d/*.conf` line, and 20 more hosts in the included
// file (80 listable entries, under the 100-host list cap). It
// exercises the real surface end to end — file read, Include
// expansion/glob, parse, per-alias resolution — not a shortcut.
func writeBenchSSHConfig(b *testing.B) string {
	b.Helper()
	dir := b.TempDir()
	confDir := filepath.Join(dir, "conf.d")
	if err := os.MkdirAll(confDir, 0o755); err != nil {
		b.Fatal(err)
	}
	var mainCfg strings.Builder
	mainCfg.WriteString("User globaluser\nIdentityFile ~/.ssh/id_global\n\nHost *\n  Port 2222\n\n")
	for i := range benchSSHMainHosts {
		fmt.Fprintf(&mainCfg, "Host host%02d\n  HostName host%02d.corp.example\n  User user%02d\n  Port %d\n  IdentityFile ~/.ssh/id_%02d\n\n",
			i, i, i, 2200+i, i)
	}
	mainCfg.WriteString("Include conf.d/*.conf\n")
	mainPath := filepath.Join(dir, "config")
	if err := os.WriteFile(mainPath, []byte(mainCfg.String()), 0o644); err != nil {
		b.Fatal(err)
	}
	var incCfg strings.Builder
	for i := range benchSSHIncludeHosts {
		fmt.Fprintf(&incCfg, "Host extra%02d\n  HostName extra%02d.corp.example\n\n", i, i)
	}
	if err := os.WriteFile(filepath.Join(confDir, "extra.conf"), []byte(incCfg.String()), 0o644); err != nil {
		b.Fatal(err)
	}
	return mainPath
}

// BenchmarkSSHConfigListHosts measures ListSSHConfigHosts over the
// fixture above: parse (with Include expansion) plus resolving
// every listed alias. Expected: benchSSHMainHosts+benchSSHInclude-
// Hosts = 80 entries per call.
func BenchmarkSSHConfigListHosts(b *testing.B) {
	path := writeBenchSSHConfig(b)
	var sink []transport.SSHConfigHostEntry
	b.ReportAllocs()
	for b.Loop() {
		entries, err := transport.ListSSHConfigHosts(path)
		if err != nil {
			b.Fatal(err)
		}
		sink = entries
	}
	if len(sink) != benchSSHMainHosts+benchSSHIncludeHosts {
		b.Fatalf("listed %d hosts, want %d", len(sink), benchSSHMainHosts+benchSSHIncludeHosts)
	}
}

// BenchmarkSSHConfigResolve measures single-alias resolution
// (parse + Include + one resolveFromBlocks pass) for an alias that
// only exists in the included file, so the Include path is paid.
func BenchmarkSSHConfigResolve(b *testing.B) {
	path := writeBenchSSHConfig(b)
	var sink transport.SSHConfigHost
	b.ReportAllocs()
	for b.Loop() {
		host, found, err := transport.ResolveSSHConfig(path, "extra07")
		if err != nil || !found {
			b.Fatalf("resolve extra07: found=%v err=%v", found, err)
		}
		sink = host
	}
	if sink.HostName != "extra07.corp.example" {
		b.Fatalf("HostName = %q, want extra07.corp.example", sink.HostName)
	}
}
