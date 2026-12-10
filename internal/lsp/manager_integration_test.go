package lsp

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"

	"vsgo/internal/transport"
)

type fakeDoc struct {
	uri string
	buf *editor.Buffer
}

func (d *fakeDoc) URI() string               { return d.uri }
func (d *fakeDoc) LanguageID() string        { return "go" }
func (d *fakeDoc) Snapshot() editor.Snapshot { return d.buf.Snapshot() }

// TestGoplsIntegration is the EXP-0001 spike core: a real gopls through
// the real client — diagnostics, hover, completion, and definition from
// a line whose byte columns and UTF-16 columns differ (Chinese + emoji
// before the call). Skipped when gopls is not installed.
func TestGoplsIntegration(t *testing.T) {
	if _, err := exec.LookPath("gopls"); err != nil {
		t.Skip("gopls not on PATH")
	}
	dir := t.TempDir()
	src := "package main\n" +
		"\n" +
		"// 中文注释 😀\n" +
		"func helper() int { return 42 }\n" +
		"\n" +
		"func main() {\n" +
		"\ts := \"中文😀字符串\"\n" +
		"\t_ = s\n" +
		"\t_ = helper()\n" +
		"\t_ = undefinedThing\n" +
		"}\n"
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module spike\n\ngo 1.27\n"), 0o644); err != nil {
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
	mgr.Logf = t.Logf
	mgr.OnServerState = func(spec string, running bool, err error) {
		t.Logf("server %s running=%v err=%v", spec, running, err)
	}
	diagCh := make(chan []editor.Diagnostic, 4)
	mgr.OnDiagnostics = func(u string, diags []editor.Diagnostic, codes []string) {
		select {
		case diagCh <- diags:
		default:
		}
	}
	defer mgr.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mgr.Track(doc)
	go mgr.SyncLoop(ctx)

	// Diagnostics: undefinedThing must produce at least one error.
	deadline := time.After(30 * time.Second)
	found := false
	for !found {
		select {
		case diags := <-diagCh:
			if len(diags) > 0 {
				found = true
				t.Logf("diagnostics: %+v", diags)
			}
		case <-deadline:
			t.Fatal("no diagnostics from gopls within 30s")
		}
	}

	callOff := strings.Index(src, "helper()") // definition site
	useOff := strings.LastIndex(src, "helper()")
	if callOff < 0 || useOff <= callOff {
		t.Fatalf("offsets call=%d use=%d", callOff, useOff)
	}

	reqCtx, cancelReq := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancelReq()

	// Hover on the use of helper.
	text, _, _, ok := mgr.Hover(reqCtx, uri, useOff+2)
	if !ok || !strings.Contains(text, "helper") {
		t.Errorf("hover ok=%v text=%q", ok, text)
	} else {
		t.Logf("hover: %s", strings.Split(text, "\n")[0])
	}

	// Definition from the use site: line 3 (0-based), "func helper" —
	// Character is the UTF-16 column of "helper" in that ASCII line.
	locs, err := mgr.Definition(reqCtx, uri, useOff+2)
	if err != nil {
		t.Fatal(err)
	}
	if len(locs) == 0 {
		t.Fatal("definition returned no locations")
	}
	if locs[0].Line != 3 {
		t.Errorf("definition line = %d, want 3 (loc %+v)", locs[0].Line, locs[0])
	}
	wantChar := strings.Index("func helper() int { return 42 }", "helper")
	if locs[0].Character != wantChar {
		t.Errorf("definition character = %d, want %d", locs[0].Character, wantChar)
	}
	// gopls currently negotiates utf-16 even when offered utf-8 first;
	// either negotiated encoding is acceptable, both paths are covered
	// by the conversion unit tests.
	if locs[0].Encoding != "utf-8" && locs[0].Encoding != "utf-16" {
		t.Errorf("definition encoding = %q, want a negotiated encoding", locs[0].Encoding)
	}
	t.Logf("negotiated encoding: %s", locs[0].Encoding)

	// Incremental sync: append a new function referencing an undefined
	// name; gopls must report it, proving didChange ranges landed right.
	extra := "\nfunc extra() { _ = helper(); _ = missingNameXYZ }\n"
	buf.Edit(editor.Edit{Start: buf.Snapshot().Len(), End: buf.Snapshot().Len(), Text: extra})
	foundNew := false
	deadline2 := time.After(20 * time.Second)
	for !foundNew {
		select {
		case diags := <-diagCh:
			for _, d := range diags {
				if strings.Contains(d.Message, "missingNameXYZ") {
					foundNew = true
				}
			}
		case <-deadline2:
			t.Fatal("no diagnostics for incremental edit within 20s")
		}
	}

	// Completion inside "helper" use: place caret after "hel".
	items, err := mgr.Completion(reqCtx, uri, useOff+3, false)
	if err != nil {
		t.Fatal(err)
	}
	hasHelper := false
	for _, it := range items {
		if it.Label == "helper" {
			hasHelper = true
		}
	}
	if !hasHelper {
		labels := []string{}
		for _, it := range items {
			labels = append(labels, it.Label)
		}
		t.Errorf("completion missing helper; got %v", labels[:min(len(labels), 20)])
	}
}
