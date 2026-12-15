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
func TestParseInitCapabilities(t *testing.T) {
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
func TestNavigateUnsupported(t *testing.T) {
	mgr := NewManager(nil)
	uri := "file:///x/main.go"
	buf := editor.NewBuffer("package x\n")
	doc := &fakeDoc{uri: uri, buf: buf}
	srv := &server{encoding: "utf-16"} // no providers, no client: gate must fire first
	mgr.docs[uri] = &trackedDoc{src: doc, uri: uri, lang: "go", server: srv, opened: true}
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
func TestHandleServerRequestConfiguration(t *testing.T) {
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
func TestDiagCodeString(t *testing.T) {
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

// T-0036 real gopls (skipped off PATH): Implementation from an
// interface method call lands on the concrete method.
func TestGoplsImplementation(t *testing.T) {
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

func TestParseExtraCapabilities(t *testing.T) {
	rf, ws, _ := parseExtraCapabilities(json.RawMessage(
		`{"capabilities":{"documentRangeFormattingProvider":true,"workspaceSymbolProvider":{"resolveProvider":true}}}`))
	if !rf || !ws {
		t.Fatalf("got rf=%v ws=%v, want true/true", rf, ws)
	}
	rf, ws, _ = parseExtraCapabilities(json.RawMessage(
		`{"capabilities":{"documentRangeFormattingProvider":false,"workspaceSymbolProvider":null}}`))
	if rf || ws {
		t.Fatalf("got rf=%v ws=%v, want false/false", rf, ws)
	}
	rf, ws, _ = parseExtraCapabilities(json.RawMessage(`not json`))
	if rf || ws {
		t.Fatalf("garbage got rf=%v ws=%v, want false/false", rf, ws)
	}
}

func TestRangeFormatAndWorkspaceSymbolsUnsupported(t *testing.T) {
	mgr := NewManager(nil)
	uri := "file:///x/main.go"
	buf := editor.NewBuffer("package x\n")
	doc := &fakeDoc{uri: uri, buf: buf}
	srv := &server{encoding: "utf-8", client: &rpcClient{}}
	mgr.docs[uri] = &trackedDoc{src: doc, uri: uri, lang: "go", server: srv, opened: true}
	mgr.servers["gopls|file:///x"] = srv
	ctx := context.Background()
	if _, err := mgr.RangeFormat(ctx, uri, 0, 5, 4, true); !errors.Is(err, ErrUnsupportedRangeFormat) {
		t.Fatalf("RangeFormat err = %v, want ErrUnsupportedRangeFormat", err)
	}
	if _, err := mgr.WorkspaceSymbols(ctx, uri, "Foo"); !errors.Is(err, ErrUnsupportedWorkspaceSymbol) {
		t.Fatalf("WorkspaceSymbols err = %v, want ErrUnsupportedWorkspaceSymbol", err)
	}
}

func TestParseWorkspaceSymbols(t *testing.T) {
	raw := json.RawMessage(`[
		{"name":"HandleReq","kind":12,"containerName":"srv","location":{"uri":"file:///x/a.go","range":{"start":{"line":10,"character":5},"end":{"line":10,"character":14}}}},
		{"name":"OnlyURI","kind":5,"location":{"uri":"file:///x/b.go"}},
		{"name":"","kind":5,"location":{"uri":"file:///x/c.go"}}
	]`)
	syms, err := parseWorkspaceSymbols(raw, "utf-8")
	if err != nil {
		t.Fatal(err)
	}
	if len(syms) != 2 {
		t.Fatalf("len = %d, want 2: %+v", len(syms), syms)
	}
	if syms[0].Name != "HandleReq" || syms[0].Container != "srv" || syms[0].Location.Line != 10 || syms[0].Location.Character != 5 {
		t.Fatalf("syms[0] = %+v", syms[0])
	}
	if syms[1].Name != "OnlyURI" || syms[1].Location.URI != "file:///x/b.go" || syms[1].Location.Line != 0 {
		t.Fatalf("syms[1] = %+v", syms[1])
	}
}
