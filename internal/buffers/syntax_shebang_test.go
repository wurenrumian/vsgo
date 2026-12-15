package buffers

import "testing"

func TestSyntaxLanguageForTextShebang(t *testing.T) {
	if got := SyntaxLanguageForText("myscript", "#!/usr/bin/env python3\nprint('hi')\n"); got == nil {
		t.Fatal("expected python syntax language from shebang, got nil")
	}
	if got := SyntaxLanguageForText("runme", "#!/bin/bash\necho hi\n"); got == nil {
		t.Fatal("expected bash syntax language from shebang, got nil")
	}
	if got := SyntaxLanguageForText("plain", "just text\n"); got != nil {
		t.Fatalf("unexpected syntax language %q for plain text", got.Name)
	}
}
