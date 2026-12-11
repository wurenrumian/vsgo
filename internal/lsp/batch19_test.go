package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/transport"
)

// T-0036: initialize-result capability parsing, both shapes.
func TestParseInitCapabilitiesBatch19(t *testing.T) {
	enc, _, hasType, hasImpl := parseInitCapabilities(json.RawMessage(
		`{"capabilities":{"positionEncoding":"utf-8","typeDefinitionProvider":true,"implementationProvider":{"resolveSupport":true}}}`))
	if enc != "utf-8" || !hasType || !hasImpl {
		t.Fatalf("got enc=%q type=%v impl=%v, want utf-8/true/true", enc, hasType, hasImpl)
	}
	enc, _, hasType, hasImpl = parseInitCapabilities(json.RawMessage(
		`{"capabilities":{"positionEncoding":"utf-16","typeDefinitionProvider":false,"implementationProvider":null}}`))
	if enc != "utf-16" || hasType || hasImpl {
		t.Fatalf("got enc=%q type=%v impl=%v, want utf-16/false/false", enc, hasType, hasImpl)
	}
	enc, _, hasType, hasImpl = parseInitCapabilities(json.RawMessage(`{"capabilities":{}}`))
	if enc != "" || hasType || hasImpl {
		t.Fatalf("absent providers: got enc=%q type=%v impl=%v, want empty/false/false", enc, hasType, hasImpl)
	}
	if enc, _, _, _ = parseInitCapabilities(json.RawMessage(`not json`)); enc != "" {
		t.Fatalf("garbage result enc=%q, want empty", enc)
	}
}

// T-0036: navigate gates unadvertised providers before any RPC.
func TestNavigateUnsupportedBatch19(t *testing.T) {
	mgr := NewManager(nil)
	uri := "file:///x/main.go"
	buf := editor.NewBuffer("package x\n")
	doc := &fakeDoc{uri: uri, buf: buf}
	srv := &server{encoding: "utf-16"} // no providers, no client: gate must fire first
	mgr.docs[uri] = &trackedDoc{src: doc, server: srv}
	ctx := context.Background()
	if _, err := mgr.TypeDefinition(ctx, uri, 0); !errors.Is(err, ErrUnsupportedNavigation) {
		t.Fatalf("TypeDefinition err = %v, want ErrUnsupportedNavigation", err)
	}
	if _, err := mgr.Implementation(ctx, uri, 0); !errors.Is(err, ErrUnsupportedNavigation) {
		t.Fatalf("Implementation err = %v, want ErrUnsupportedNavigation", err)
	}
}

// T-0036: workspace/configuration answering (injected func per
// section, nil -> {}, no func -> historical nulls).
func TestHandleServerRequestConfigurationBatch19(t *testing.T) {
	params := json.RawMessage(`{"items":[{"section":""},{"section":"gopls"},{"section":"missing"},{"section":"nilsec"}]}`)
	mgr := &Manager{ConfigurationFunc: func(section string) any {
		switch section {
		case "":
			return map[string]any{"all": true}
		case "gopls":
			return map[string]any{"staticcheck": true}
		default:
			return nil
		}
	}}
	got, err := mgr.handleServerRequest("workspace/configuration", params)
	if err != nil {
		t.Fatal(err)
	}
	items, ok := got.([]any)
	if !ok || len(items) != 4 {
		t.Fatalf("answers = %#v, want 4 items", got)
	}
	if all, ok := items[0].(map[string]any); !ok || all["all"] != true {
		t.Fatalf("empty section = %#v, want full object", items[0])
	}
	if gp, ok := items[1].(map[string]any); !ok || gp["staticcheck"] != true {
		t.Fatalf("gopls section = %#v, want the injected object", items[1])
	}
	for _, i := range []int{2, 3} {
		if obj, ok := items[i].(map[string]any); !ok || len(obj) != 0 {
			t.Fatalf("items[%d] = %#v, want {} (never null)", i, items[i])
		}
	}
	// No ConfigurationFunc: the historical null array.
	bare := &Manager{}
	got, _ = bare.handleServerRequest("workspace/configuration", params)
	items = got.([]any)
	if len(items) != 4 || items[0] != nil || items[3] != nil {
		t.Fatalf("no-func answers = %#v, want 4 nulls", got)
	}
	// registerCapability still acks null (gopls depends on it).
	got, _ = mgr.handleServerRequest("client/registerCapability", json.RawMessage(`{}`))
	if got != nil {
		t.Fatalf("registerCapability = %#v, want nil", got)
	}
}

// T-0036: diagnostic code rendering, both JSON shapes.
func TestDiagCodeStringBatch19(t *testing.T) {
	cases := map[string]string{
		`"U1000"`: "U1000",
		`1000`:    "1000",
		`0`:       "0",
		`null`:    "",
		``:        "",
		`true`:    "",
	}
	for raw, want := range cases {
		if got := diagCodeString(json.RawMessage(raw)); got != want {
			t.Errorf("diagCodeString(%q) = %q, want %q", raw, got, want)
		}
	}
}

// T-0036: watchedFiles payload shape.
func TestWatchedFilesParamsBatch19(t *testing.T) {
	changes := []WatchedFile{{URI: "file:///x/a.go", Type: WatchedChanged}, {URI: "file:///x/b.go", Type: WatchedDeleted}}
	data, err := json.Marshal(watchedFilesParams(changes))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"changes":[{"uri":"file:///x/a.go","type":2},{"uri":"file:///x/b.go","type":3}]}`
	if string(data) != want {
		t.Fatalf("params = %s, want %s", data, want)
	}
}

// T-0036: NotifyWatchedFiles with no servers still observes via the
// hook and never panics.
func TestNotifyWatchedFilesHookBatch19(t *testing.T) {
	mgr := NewManager(nil)
	var got []WatchedFile
	mgr.OnWatchedFiles = func(changes []WatchedFile) { got = changes }
	mgr.NotifyWatchedFiles([]WatchedFile{{URI: "file:///x/a.go", Type: WatchedCreated}})
	if len(got) != 1 || got[0].Type != 1 {
		t.Fatalf("hook got %#v, want the Created change", got)
	}
	mgr.NotifyWatchedFiles(nil) // empty: no-op, no hook call
	if len(got) != 1 {
		t.Fatalf("empty notify changed hook state: %#v", got)
	}
	mgr.NotifyDidChangeConfiguration() // no servers: must not panic
}

// T-0036 real gopls (skipped off PATH): Implementation from an
// interface method call lands on the concrete method.
func TestGoplsImplementationBatch19(t *testing.T) {
	if _, err := exec.LookPath("gopls"); err != nil {
		t.Skip("gopls not on PATH")
	}
	dir := t.TempDir()
	src := "package main\n" +
		"\n" +
		"type Speaker interface { Speak() string }\n" +
		"\n" +
		"type Dog struct{}\n" +
		"\n" +
		"func (Dog) Speak() string { return \"woof\" }\n" +
		"\n" +
		"func main() {\n" +
		"\tvar s Speaker = Dog{}\n" +
		"\t_ = s.Speak()\n" +
		"}\n"
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module implspike\n\ngo 1.27\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	lt, err := transport.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	uri := lt.RelURI("main.go")
	buf := editor.NewBuffer(src)
	buf.SetLanguage(editor.LanguageFor("main.go"))
	doc := &fakeDoc{uri: uri, buf: buf}
	mgr := NewManager(lt)
	defer mgr.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mgr.Track(doc)
	go mgr.SyncLoop(ctx)

	callOff := strings.LastIndex(src, "s.Speak()")
	implOff := strings.Index(src, "func (Dog) Speak()")
	if callOff < 0 || implOff < 0 {
		t.Fatalf("offsets call=%d impl=%d", callOff, implOff)
	}
	// gopls needs a beat to load the package; retry until it answers.
	deadline := time.Now().Add(30 * time.Second)
	var locs []Location
	for {
		reqCtx, cancelReq := context.WithTimeout(context.Background(), 10*time.Second)
		locs, err = mgr.Implementation(reqCtx, uri, callOff+3)
		cancelReq()
		if err == nil && len(locs) > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("Implementation err=%v locs=%v, want the Dog.Speak location", err, locs)
		}
		time.Sleep(250 * time.Millisecond)
	}
	implLine := strings.Count(src[:implOff], "\n")
	found := false
	for _, loc := range locs {
		if loc.Line == implLine {
			found = true
		}
	}
	if !found {
		t.Fatalf("locs = %+v, want one on line %d (Dog.Speak)", locs, implLine)
	}
}
