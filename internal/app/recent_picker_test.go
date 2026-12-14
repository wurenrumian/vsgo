package app

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"golang.org/x/crypto/ssh"

	"vsgo/internal/transport"
)

// T-0060: the recent-projects picker (command + "recent" mode).

func TestPickItemsFromRecentsContentAndSearch(t *testing.T) {
	local := RecentProject{Kind: "local", Path: filepath.Join("some", "where", "projx")}
	sshR := RecentProject{Kind: "ssh", Host: "example.com", User: "alice", Port: 2222, Root: "/srv/code"}
	items := pickItemsFromRecents([]RecentProject{local, sshR})
	if len(items) != 2 {
		t.Fatalf("items = %+v, want 2 in storage order", items)
	}
	if items[0].Title != "projx" || items[0].Sub != local.Path {
		t.Errorf("local row = title %q sub %q, want base + full path", items[0].Title, items[0].Sub)
	}
	if items[1].Title != "code" || items[1].Sub != sshRecentLabel(sshR) {
		t.Errorf("ssh row = title %q sub %q, want root base + %q", items[1].Title, items[1].Sub, sshRecentLabel(sshR))
	}
	if items[0].Recent == nil || items[0].Recent.Path != local.Path ||
		items[1].Recent == nil || items[1].Recent.Host != "example.com" {
		t.Fatalf("rows do not carry their RecentProject: %+v", items)
	}
	for query, wantTitle := range map[string]string{
		"projx":       "projx",
		"alice":       "code",
		"example.com": "code",
		"2222":        "code",
		"/srv/code":   "code",
	} {
		got := filterPickItems(items, query)
		if len(got) != 1 || got[0].Title != wantTitle {
			t.Errorf("filter %q = %+v, want single %q row", query, got, wantTitle)
		}
	}
}

func TestRecentPickerViaCommandEnterLocal(t *testing.T) {
	a, tt := openTreeApp(t)
	target := tempDirRetry(t)
	if err := os.WriteFile(filepath.Join(target, "target.txt"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	sshR := RecentProject{Kind: "ssh", Host: "example.com", User: "alice", Port: 2222, Root: "/srv/code"}
	a.settings.Recent = []RecentProject{
		{Kind: "local", Path: target},
		sshR,
	}
	cmd, ok := a.commandByID("workbench.action.openRecentProject")
	if !ok {
		t.Fatal("registry missing workbench.action.openRecentProject")
	}
	if cmd.Title != "Open Recent Project…" || cmd.DefaultMods != ui.Cmd || cmd.DefaultKey != ui.KeyR {
		t.Fatalf("command = %+v, want title Open Recent Project… with Cmd+R default chord", cmd)
	}
	if !a.runCommandByID("workbench.action.openRecentProject") {
		t.Fatal("runCommandByID(openRecentProject) = false")
	}
	tt.Advance(150 * time.Millisecond)
	if got := a.pickerMode.Peek(); got != "recent" {
		t.Fatalf("mode = %q, want recent", got)
	}
	items := a.pickerItems.Peek()
	if len(items) != 2 || items[0].Recent == nil || items[0].Recent.Path != target ||
		items[1].Recent == nil || items[1].Recent.Host != "example.com" {
		t.Fatalf("items = %+v, want [local target, ssh example.com] in storage order", items)
	}
	if items[1].Title != "code" || items[1].Sub != sshRecentLabel(sshR) {
		t.Errorf("ssh row = title %q sub %q", items[1].Title, items[1].Sub)
	}
	// First row is selected on open; Enter switches to the local dir
	// (clean outgoing project: no confirm, synchronous settle path).
	tt.Key(0, ui.KeyEnter)
	tt.Advance(200 * time.Millisecond)
	settle(t, tt)
	if got, want := a.projectName.Peek(), filepath.Clean(target); got != want {
		t.Fatalf("project after Enter = %q, want %q", got, want)
	}
	if a.pickerOpen.Peek() {
		t.Fatal("picker still open after Enter on a recent")
	}
}

func TestRecentPickerEnterSSHUsesDialStub(t *testing.T) {
	a := newPanelTestApp(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var dials atomic.Int32
	var gotCfg transport.SSHConfig
	a.dialTransport = func(cfg transport.SSHConfig) (transport.Transport, error) {
		dials.Add(1)
		gotCfg = cfg
		return transport.NewLocal(dir)
	}
	a.settings.Recent = []RecentProject{
		{Kind: "local", Path: filepath.Join("nope", "localproj")},
		{Kind: "ssh", Host: "example.com", User: "alice", Port: 2222, Root: "/srv/code"},
	}
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)
	a.openRecentPicker()
	tt.Advance(150 * time.Millisecond)
	// Move selection to the SSH row, then Enter.
	tt.Key(0, ui.KeyDown)
	tt.Advance(100 * time.Millisecond)
	tt.Key(0, ui.KeyEnter)
	if !pollUntil(tt, func() bool { return dials.Load() >= 1 && a.remoteState.Peek() == remoteStateConnected }) {
		t.Fatalf("ssh recent never connected: dials=%d state=%q texts=%q", dials.Load(), a.remoteState.Peek(), tt.Texts())
	}
	settle(t, tt)
	if gotCfg.Host != "example.com" || gotCfg.User != "alice" || gotCfg.Port != 2222 || gotCfg.Root != "/srv/code" {
		t.Fatalf("dial cfg = %+v, want the recent ssh profile", gotCfg)
	}
	if a.pickerOpen.Peek() {
		t.Fatal("picker still open after Enter on an ssh recent")
	}
	if got, want := a.projectName.Peek(), filepath.Clean(dir); got != want {
		t.Fatalf("project after ssh recent = %q, want stub transport root %q", got, want)
	}
}

func TestRecentPickerEmptyEscCloses(t *testing.T) {
	a := newPanelTestApp(t)
	a.settings.Recent = nil
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)
	a.openRecentPicker()
	tt.Advance(150 * time.Millisecond)
	if !a.pickerOpen.Peek() {
		t.Fatal("picker did not open with empty recents")
	}
	if items := a.pickerItems.Peek(); len(items) != 0 {
		t.Fatalf("items = %+v, want none", items)
	}
	if !tt.HasText("No recent projects") {
		t.Fatalf("empty text missing; texts=%q", tt.Texts())
	}
	// Enter on an empty list is a no-op, not a panic; Esc still closes.
	tt.Key(0, ui.KeyEnter)
	tt.Advance(100 * time.Millisecond)
	if !a.pickerOpen.Peek() {
		t.Fatal("Enter on empty recent picker closed it")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(100 * time.Millisecond)
	if a.pickerOpen.Peek() {
		t.Fatal("Esc did not close the empty recent picker")
	}
}

// T-0060: re-selecting the current local folder is a no-op — no
// confirm, no buffers rebuild — even with a dirty document open.
func TestOpenProjectLocalSameRootNoOpDirty(t *testing.T) {
	a, _ := openTreeApp(t)
	root := a.projectName.Peek()
	text := dirtyREADME(t, a)
	oldBufs := a.bufs
	var confirmCalls []string
	a.confirmDialog = func(msg, label string) bool {
		confirmCalls = append(confirmCalls, msg+"|"+label)
		return false // must never be asked (same-root no-op; switches park)
	}
	variants := []string{
		root,
		root + string(filepath.Separator),
		filepath.Join(root, "."),
		root + string(filepath.Separator) + "." + string(filepath.Separator),
	}
	if runtime.GOOS == "windows" {
		variants = append(variants, strings.ToUpper(root))
	}
	for _, v := range variants {
		a.openProjectLocal(v)
		if len(confirmCalls) != 0 {
			t.Fatalf("openProjectLocal(%q) asked a confirm: %v", v, confirmCalls)
		}
		if a.bufs != oldBufs {
			t.Fatalf("openProjectLocal(%q) replaced the buffers manager", v)
		}
		if a.projectName.Peek() != root {
			t.Fatalf("openProjectLocal(%q) changed project to %q", v, a.projectName.Peek())
		}
		d, ok := a.bufs.Get("README.md")
		if !ok || d.Buffer.String() != text || !d.Buffer.Modified() {
			t.Fatalf("openProjectLocal(%q) disturbed the dirty doc: ok=%v text=%q", v, ok, d.Buffer.String())
		}
	}
	if !a.atLocalRoot(root + string(filepath.Separator)) {
		t.Fatal("atLocalRoot(trailing separator) = false")
	}
}

// T-0060: session keys. There is no fake *transport.SSH seam (its cfg
// is unexported and only NewSSHContext stores one), so the SSH key
// shape is asserted through sshSessionKey — the exact builder
// projectKeyFor delegates to with the transport's accessors — plus
// the zero-value transport integration below.
func TestProjectKeyForSSHSessionKey(t *testing.T) {
	base := sshSessionKey("h1.example.com", 2222, "alice", "/srv/code")
	if base != "ssh|h1.example.com|2222|alice|/srv/code" {
		t.Fatalf("base key = %q", base)
	}
	variants := map[string]string{
		"host": sshSessionKey("h2.example.com", 2222, "alice", "/srv/code"),
		"user": sshSessionKey("h1.example.com", 2222, "bob", "/srv/code"),
		"port": sshSessionKey("h1.example.com", 22, "alice", "/srv/code"),
		"root": sshSessionKey("h1.example.com", 2222, "alice", "/srv/other"),
	}
	for name, k := range variants {
		if k == base {
			t.Errorf("%s variant key = %q, want different from base", name, k)
		}
	}
	if again := sshSessionKey("h1.example.com", 2222, "alice", "/srv/code"); again != base {
		t.Errorf("repeat key = %q, want %q", again, base)
	}
	if noPort, want := sshSessionKey("h1.example.com", 0, "alice", "/srv/code"),
		sshSessionKey("h1.example.com", 22, "alice", "/srv/code"); noPort != want {
		t.Errorf("port 0 key = %q, want normalized-22 key %q", noPort, want)
	}
	// Integration through projectKeyFor on a zero SSH transport:
	// accessors read zero cfg, port normalizes to 22.
	if got := projectKeyFor(&transport.SSH{}); got != "ssh||22||" {
		t.Errorf("projectKeyFor(zero SSH) = %q, want ssh||22||", got)
	}
}

func TestProjectKeyForLocalSessionKey(t *testing.T) {
	dir := t.TempDir()
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := localSessionKey(dir)
	if got := projectKeyFor(lt); got != want {
		t.Fatalf("projectKeyFor(local) = %q, want %q", got, want)
	}
	if got := localSessionKey(dir + string(filepath.Separator)); got != want {
		t.Errorf("trailing-separator key = %q, want %q", got, want)
	}
	if got := localSessionKey(filepath.Join(dir, ".")); got != want {
		t.Errorf("dot-cleaned key = %q, want %q", got, want)
	}
	if runtime.GOOS == "windows" {
		if got := localSessionKey(strings.ToUpper(dir)); got != want {
			t.Errorf("uppercase windows key = %q, want %q", got, want)
		}
		if !sameLocalRootPath(dir, strings.ToUpper(dir)) {
			t.Error("sameLocalRootPath(case variant) = false on windows")
		}
	}
}

// T-0060: an UnknownHostKeyError from a recent-SSH dial joins the
// panel trust flow; Trust retries through dialPanelSSH to success.
func TestOpenRecentSSHUnknownHostKeyTrustFlow(t *testing.T) {
	a := newPanelTestApp(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pub := genTestPubKey(t)
	unk := &transport.UnknownHostKeyError{
		Addr: "example.com:2222", Host: "example.com",
		Fingerprint: ssh.FingerprintSHA256(pub), Key: pub,
	}
	var dials atomic.Int32
	a.dialTransport = func(cfg transport.SSHConfig) (transport.Transport, error) {
		if dials.Add(1) == 1 {
			return nil, fmt.Errorf("ssh: dial example.com:2222: %w", unk)
		}
		return transport.NewLocal(dir)
	}
	// A live connected session: the trust prompt must not relabel it
	// disconnected (mirror of dialPanelSSH's failure handling).
	a.remoteState.Set(remoteStateConnected)
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)
	a.openRecentSSH(RecentProject{Kind: "ssh", Host: "example.com", User: "alice", Port: 2222, Root: "/srv/code"})
	if !pollUntil(tt, func() bool { return a.sshTrustUnknown.Peek() != nil }) {
		t.Fatalf("trust prompt never appeared; sshOpen=%v state=%q texts=%q", a.sshOpen.Peek(), a.remoteState.Peek(), tt.Texts())
	}
	tt.Advance(150 * time.Millisecond)
	if !a.sshOpen.Peek() {
		t.Error("ssh panel not open during trust prompt")
	}
	if a.remoteState.Peek() != remoteStateConnected {
		t.Errorf("remoteState during trust prompt = %q, want connected (pre-dial restored)", a.remoteState.Peek())
	}
	if a.sshPendingHost != "example.com" || a.sshPendingCfg.Host != "example.com" ||
		a.sshPendingCfg.User != "alice" || a.sshPendingCfg.Port != 2222 || a.sshPendingCfg.Root != "/srv/code" {
		t.Errorf("pending = host %q cfg %+v, want the recent profile", a.sshPendingHost, a.sshPendingCfg)
	}
	if !tt.HasText("Fingerprint: " + ssh.FingerprintSHA256(pub)) {
		t.Fatalf("fingerprint prompt not shown; texts=%q", tt.Texts())
	}
	if err := tt.Click("Trust & Remember"); err != nil {
		t.Fatalf("Trust click: %v texts=%q", err, tt.Texts())
	}
	if !pollUntil(tt, func() bool {
		return dials.Load() >= 2 && a.projectName.Peek() == filepath.Clean(dir)
	}) {
		t.Fatalf("trust retry never landed: dials=%d project=%q state=%q texts=%q",
			dials.Load(), a.projectName.Peek(), a.remoteState.Peek(), tt.Texts())
	}
	settle(t, tt)
	if a.sshTrustUnknown.Peek() != nil {
		t.Error("trust prompt still set after successful retry")
	}
}

// The mismatch branch reaches panel handling through the same
// errors.As delegation in openRecentSSH's onError.
func TestOpenRecentSSHHostKeyMismatchDelegatesToPanel(t *testing.T) {
	a := newPanelTestApp(t)
	oldKey := genTestPubKey(t)
	newKey := genTestPubKey(t)
	mism := &transport.HostKeyMismatchError{
		Addr: "example.com:2222", Host: "example.com",
		WantFingerprints: []string{ssh.FingerprintSHA256(oldKey)},
		GotFingerprint:   ssh.FingerprintSHA256(newKey),
		Key:              newKey,
	}
	a.dialTransport = func(cfg transport.SSHConfig) (transport.Transport, error) {
		return nil, fmt.Errorf("ssh: dial example.com:2222: %w", mism)
	}
	tt := ui.NewTester(a.View, 1280, 800)
	tt.Advance(100 * time.Millisecond)
	a.openRecentSSH(RecentProject{Kind: "ssh", Host: "example.com", User: "alice", Port: 2222, Root: "/srv/code"})
	if !pollUntil(tt, func() bool { return a.sshTrustMismatch.Peek() != nil }) {
		t.Fatalf("mismatch prompt never appeared; sshOpen=%v state=%q texts=%q", a.sshOpen.Peek(), a.remoteState.Peek(), tt.Texts())
	}
	tt.Advance(150 * time.Millisecond)
	if !a.sshOpen.Peek() {
		t.Error("ssh panel not open during mismatch prompt")
	}
	if a.sshPendingHost != "example.com" || a.sshPendingCfg.Host != "example.com" {
		t.Errorf("pending host = %q cfg host %q, want example.com", a.sshPendingHost, a.sshPendingCfg.Host)
	}
	// No live session before the dial: dialPanelSSH parity lands in
	// disconnected (banner still requires an established session).
	if a.remoteState.Peek() != remoteStateDisconnected {
		t.Errorf("remoteState = %q, want disconnected", a.remoteState.Peek())
	}
}
