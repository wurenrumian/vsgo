package lsp

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui/editor"
)

func TestParseCompletionTriggersAndMatch(t *testing.T) {
	raw := json.RawMessage(`{"capabilities":{"completionProvider":{"triggerCharacters":["::",".",":"]}}}`)
	trigs := parseCompletionTriggers(raw)
	if len(trigs) != 3 {
		t.Fatalf("triggers = %v, want 3 entries", trigs)
	}
	if ch, ok := matchCompletionTrigger("std::", 5, trigs); !ok || ch != "::" {
		t.Fatalf("match(::) = (%q, %v), want (::, true)", ch, ok)
	}
	if ch, ok := matchCompletionTrigger("x:", 2, trigs); !ok || ch != ":" {
		t.Fatalf("match(:) = (%q, %v), want (:, true)", ch, ok)
	}
	if _, ok := matchCompletionTrigger("foo(", 4, trigs); ok {
		t.Fatal("match('(') unexpectedly matched when server advertised custom triggers")
	}
	// Fallback when server advertised no triggers.
	if ch, ok := matchCompletionTrigger("foo(", 4, nil); !ok || ch != "(" {
		t.Fatalf("fallback match('(') = (%q, %v), want ((, true)", ch, ok)
	}
}

func TestCompletionWithExtrasParsesAdditionalTextEdits(t *testing.T) {
	tr := newS2Transport(s2Script{
		syncKindRaw:       `1`,
		completionCapsRaw: `{"triggerCharacters":["::"]}`,
		completionReply: `{"items":[{` +
			`"label":"Println","insertText":"Println",` +
			`"additionalTextEdits":[{"range":{"start":{"line":1,"character":0},"end":{"line":1,"character":0}},"newText":"import \"fmt\"\n"}]` +
			`}]}`,
	})
	mgr := NewManager(tr)
	defer mgr.Close()

	doc := &s2Doc{uri: tr.RelURI("main.go"), lang: "go", buf: editor.NewBuffer("package main\n\nfunc main() { fmt:: }\n")}
	mgr.Track(doc)
	mgr.syncOnce()

	res, err := mgr.CompletionWithExtras(context.Background(), doc.uri, len("package main\n\nfunc main() { fmt::"), false)
	if err != nil {
		t.Fatal(err)
	}
	rec, ok := tr.last.find("textDocument/completion")
	if !ok {
		t.Fatal("completion request not recorded")
	}
	var p struct {
		Context map[string]any `json:"context"`
	}
	_ = json.Unmarshal(rec.Params, &p)
	if p.Context == nil || p.Context["triggerCharacter"] != "::" {
		t.Fatalf("completion context = %#v, want triggerCharacter ::", p.Context)
	}
	if len(res) != 1 || len(res[0].AdditionalEdits) != 1 {
		t.Fatalf("res = %+v, want 1 item with 1 additional edit", res)
	}
	if res[0].AdditionalEdits[0].NewText != "import \"fmt\"\n" {
		t.Fatalf("additional edit = %+v", res[0].AdditionalEdits[0])
	}
}

func TestUnexpectedServerCrashClearsStaleDiagnostics(t *testing.T) {
	tr := newS2Transport(s2Script{syncKindRaw: `1`})
	mgr := NewManager(tr)
	defer mgr.Close()

	var mu sync.Mutex
	var diagEvents [][]editor.Diagnostic
	cleared := make(chan struct{}, 1)
	mgr.OnDiagnostics = func(uri string, diags []editor.Diagnostic, _ []string) {
		mu.Lock()
		diagEvents = append(diagEvents, diags)
		mu.Unlock()
		if len(diags) == 0 {
			select {
			case cleared <- struct{}{}:
			default:
			}
		}
	}

	doc := &s2Doc{uri: tr.RelURI("main.go"), lang: "go", buf: editor.NewBuffer("package main\n")}
	mgr.Track(doc)
	mgr.syncOnce()

	tr.last.kill()
	select {
	case <-cleared:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for OnDiagnostics clear after server crash")
	}
	mu.Lock()
	n := len(diagEvents)
	mu.Unlock()
	if n == 0 || len(diagEvents[n-1]) != 0 {
		t.Fatalf("last diag event = %+v, want empty slice", diagEvents)
	}
}
