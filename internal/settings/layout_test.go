package settings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func layoutTestLeaf(active string, focused bool, rels ...string) *LayoutSnapshot {
	tabs := make([]TabSnapshot, 0, len(rels))
	for _, rel := range rels {
		tabs = append(tabs, TabSnapshot{Kind: "file", Rel: rel})
	}
	return &LayoutSnapshot{Group: &GroupSnapshot{Tabs: tabs, Active: active, Focused: focused}}
}

func layoutTestLeaves(root *LayoutSnapshot) []*LayoutSnapshot {
	var leaves []*LayoutSnapshot
	collectLayoutLeaves(root, &leaves)
	return leaves
}

func layoutTestLeafRels(root *LayoutSnapshot) []string {
	var rels []string
	for _, leaf := range layoutTestLeaves(root) {
		for _, tab := range leaf.Group.Tabs {
			rels = append(rels, tab.Rel)
		}
	}
	return rels
}

func writeLayoutPair(t *testing.T, prefsBody, stateBody string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "settings.json")
	if prefsBody != "" {
		if err := os.WriteFile(path, []byte(prefsBody), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if stateBody != "" {
		if err := os.WriteFile(StatePathFor(path), []byte(stateBody), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func TestLayoutMigrationV3SplitSession(t *testing.T) {
	path := writeLayoutPair(t,
		`{"schemaVersion":3,"themeMode":"dark"}`,
		`{"sidebarWidth":300,"zoom":1.5,"openProjects":[{"kind":"local","path":"/p"}],`+
			`"activeProject":"local|/p","sessions":{`+
			`"k":{"openFiles":["a.go","b.go"],"active":"b.go","transient":["a.go"],`+
			`"cursors":{"b.go":{"line":3,"col":2}},"scrolls":{"b.go":7},`+
			`"splitOpen":true,"splitSecond":"c.go","splitRatio":0.35},`+
			`"k2":{"openFiles":["d.go"],"active":"d.go","splitOpen":true,"splitSecond":"e.go"}`+
			`}}`)
	out := Load(path, testPrefsKeys, testStateKeys)
	if out.SchemaVersion != SchemaVersion {
		t.Fatalf("schemaVersion = %d, want %d", out.SchemaVersion, SchemaVersion)
	}
	ses := out.Sessions["k"]
	if ses.Layout == nil || ses.Layout.Axis != "row" || ses.Layout.Ratio != 0.35 {
		t.Fatalf("split layout = %+v, want row/0.35", ses.Layout)
	}
	if ses.Layout.First == nil || ses.Layout.First.Group == nil || ses.Layout.Second == nil || ses.Layout.Second.Group == nil {
		t.Fatalf("split leaves missing: %+v", ses.Layout)
	}
	left, right := ses.Layout.First.Group, ses.Layout.Second.Group
	if left.Active != "b.go" || !left.Focused || len(left.Tabs) != 2 {
		t.Fatalf("left group = %+v", left)
	}
	if left.Tabs[0].Rel != "a.go" || left.Tabs[0].Kind != "file" || !left.Tabs[0].Transient {
		t.Fatalf("left tab0 = %+v", left.Tabs[0])
	}
	if left.Tabs[1].Cursor == nil || *left.Tabs[1].Cursor != (FileCursor{Line: 3, Col: 2}) || left.Tabs[1].Scroll != 7 {
		t.Fatalf("left tab1 cursor/scroll = %+v", left.Tabs[1])
	}
	if right.Active != "c.go" || right.Focused || len(right.Tabs) != 1 || right.Tabs[0].Rel != "c.go" {
		t.Fatalf("right group = %+v", right)
	}
	// Compatibility fields survive migration untouched.
	if len(ses.OpenFiles) != 2 || ses.Active != "b.go" || ses.Cursors["b.go"].Line != 3 {
		t.Fatalf("legacy fields changed: %+v", ses)
	}
	// Missing SplitRatio defaults to 0.5.
	if got := out.Sessions["k2"].Layout; got == nil || got.Ratio != 0.5 {
		t.Fatalf("k2 ratio = %+v, want 0.5 default", got)
	}
	// v3 top-level window fields become the "main" v4 window.
	if len(out.Windows) != 1 || out.Windows[0].ID != "main" || out.Windows[0].SidebarWidth != 300 ||
		out.Windows[0].Zoom != 1.5 || out.Windows[0].ActiveProject != "local|/p" || len(out.Windows[0].OpenProjects) != 1 {
		t.Fatalf("windows = %+v", out.Windows)
	}
}

func TestLayoutMigrationV3SplitSecondDeduplicated(t *testing.T) {
	path := writeLayoutPair(t, `{"schemaVersion":3}`,
		`{"sessions":{"k":{"openFiles":["a.go","b.go"],"active":"a.go",`+
			`"splitOpen":true,"splitSecond":"b.go","splitRatio":0.5}}}`)
	out := Load(path, testPrefsKeys, testStateKeys)
	ses := out.Sessions["k"]
	if ses.Layout == nil || ses.Layout.First == nil || ses.Layout.Second == nil {
		t.Fatalf("layout = %+v", ses.Layout)
	}
	left, right := ses.Layout.First.Group, ses.Layout.Second.Group
	if len(left.Tabs) != 1 || left.Tabs[0].Rel != "a.go" {
		t.Fatalf("left tabs = %+v, want only a.go", left.Tabs)
	}
	if len(right.Tabs) != 1 || right.Tabs[0].Rel != "b.go" {
		t.Fatalf("right tabs = %+v, want only b.go", right.Tabs)
	}
}

func TestLayoutMigrationV3NonSplitSession(t *testing.T) {
	path := writeLayoutPair(t, `{"schemaVersion":3}`,
		`{"sessions":{"k":{"openFiles":["x.go"],"active":"x.go"}}}`)
	out := Load(path, testPrefsKeys, testStateKeys)
	ses := out.Sessions["k"]
	if ses.Layout == nil || ses.Layout.Axis != "" || ses.Layout.Group == nil {
		t.Fatalf("layout = %+v, want single leaf", ses.Layout)
	}
	g := ses.Layout.Group
	if !g.Focused || g.Active != "x.go" || len(g.Tabs) != 1 || g.Tabs[0].Rel != "x.go" || g.Tabs[0].Kind != "file" {
		t.Fatalf("group = %+v", g)
	}
}

func TestLayoutNestedV4RoundTrip(t *testing.T) {
	path := writeLayoutPair(t, "", "")
	nested := &LayoutSnapshot{
		Axis: "column", Ratio: 0.3,
		First: layoutTestLeaf("a.go", false, "a.go"),
		Second: &LayoutSnapshot{Axis: "row", Ratio: 0.6,
			First: layoutTestLeaf("b.go", true, "b.go"),
			Second: &LayoutSnapshot{Group: &GroupSnapshot{Active: "c.go", Tabs: []TabSnapshot{
				{Kind: "commitDiff", Rel: "c.go", Commit: "abc123", Cursor: &FileCursor{Line: 1, Col: 4}, Scroll: 9},
			}}},
		},
	}
	in := Settings{
		ThemeMode: "dark", SidebarWidth: 300,
		Windows:  []WindowState{{ID: "main", SidebarWidth: 300}},
		Sessions: map[string]Session{"k": {OpenFiles: []string{"a.go", "b.go", "c.go"}, Active: "b.go", Layout: nested}},
	}
	if err := SaveFile(path, in, testPrefsKeys, testStateKeys); err != nil {
		t.Fatalf("SaveFile: %v", err)
	}
	stateRaw, err := os.ReadFile(StatePathFor(path))
	if err != nil {
		t.Fatal(err)
	}
	compact := strings.ReplaceAll(string(stateRaw), " ", "")
	if !strings.Contains(compact, `"axis":"column"`) || !strings.Contains(compact, `"ratio":0.3`) {
		t.Fatalf("state lacks quoted axis/ratio: %s", stateRaw)
	}
	prefs := readFileMap(t, path)
	if _, ok := prefs["windows"]; ok {
		t.Fatalf("windows leaked into prefs: %v", prefs)
	}
	if _, ok := readFileMap(t, StatePathFor(path))["windows"]; !ok {
		t.Fatalf("windows missing from state: %s", stateRaw)
	}

	out := Load(path, testPrefsKeys, testStateKeys)
	ses := out.Sessions["k"]
	if ses.Layout == nil || ses.Layout.Axis != "column" || ses.Layout.Ratio != 0.3 {
		t.Fatalf("round-trip root = %+v", ses.Layout)
	}
	if ses.Layout.Second == nil || ses.Layout.Second.Axis != "row" || ses.Layout.Second.Ratio != 0.6 {
		t.Fatalf("round-trip second = %+v", ses.Layout.Second)
	}
	if rels := layoutTestLeafRels(ses.Layout); len(rels) != 3 || rels[0] != "a.go" || rels[1] != "b.go" || rels[2] != "c.go" {
		t.Fatalf("round-trip leaf rels = %v", rels)
	}
	leaves := layoutTestLeaves(ses.Layout)
	focused := 0
	for _, leaf := range leaves {
		if leaf.Group.Focused {
			focused++
		}
	}
	if focused != 1 || !leaves[1].Group.Focused {
		t.Fatalf("round-trip focused = %d, leaves %+v", focused, leaves)
	}
	tab := leaves[2].Group.Tabs[0]
	if tab.Kind != "commitDiff" || tab.Commit != "abc123" || tab.Scroll != 9 || tab.Cursor == nil || *tab.Cursor != (FileCursor{Line: 1, Col: 4}) {
		t.Fatalf("round-trip commit tab = %+v", tab)
	}
}

func TestLayoutNormalization(t *testing.T) {
	t.Run("ratio clamp", func(t *testing.T) {
		for in, want := range map[float64]float64{2: 0.95, 0.01: 0.05, 0: 0.5} {
			ses := normalizeSessionLayout(Session{Layout: &LayoutSnapshot{
				Axis: "row", Ratio: in,
				First: layoutTestLeaf("a", true, "a"), Second: layoutTestLeaf("b", false, "b"),
			}})
			if ses.Layout.Ratio != want {
				t.Fatalf("ratio %v -> %v, want %v", in, ses.Layout.Ratio, want)
			}
		}
	})
	t.Run("one-child collapse", func(t *testing.T) {
		ses := normalizeSessionLayout(Session{Layout: &LayoutSnapshot{
			Axis: "row", Ratio: 0.4, First: layoutTestLeaf("a", true, "a"),
		}})
		if ses.Layout == nil || !isLayoutLeaf(ses.Layout) || ses.Layout.Group.Tabs[0].Rel != "a" {
			t.Fatalf("collapsed = %+v, want leaf a", ses.Layout)
		}
	})
	t.Run("invalid axis defaults row", func(t *testing.T) {
		ses := normalizeSessionLayout(Session{Layout: &LayoutSnapshot{
			Axis: "diagonal", Ratio: 0.4,
			First: layoutTestLeaf("a", true, "a"), Second: layoutTestLeaf("b", false, "b"),
		}})
		if ses.Layout.Axis != "row" {
			t.Fatalf("axis = %q, want row", ses.Layout.Axis)
		}
	})
	t.Run("leaf requires group", func(t *testing.T) {
		ses := normalizeSessionLayout(Session{
			OpenFiles: []string{"legacy.go"}, Active: "legacy.go",
			Layout: &LayoutSnapshot{Axis: "", First: nil},
		})
		if ses.Layout == nil || ses.Layout.Group == nil || ses.Layout.Group.Tabs[0].Rel != "legacy.go" {
			t.Fatalf("groupless leaf fell back to %+v, want legacy leaf", ses.Layout)
		}
	})
	t.Run("more than four leaves capped in order", func(t *testing.T) {
		row := func(first, second *LayoutSnapshot) *LayoutSnapshot {
			return &LayoutSnapshot{Axis: "row", Ratio: 0.5, First: first, Second: second}
		}
		root := row(layoutTestLeaf("1", true, "1"),
			row(layoutTestLeaf("2", false, "2"),
				row(layoutTestLeaf("3", false, "3"),
					row(layoutTestLeaf("4", false, "4"), layoutTestLeaf("5", false, "5")))))
		ses := normalizeSessionLayout(Session{Layout: root})
		if rels := layoutTestLeafRels(ses.Layout); len(rels) != 4 || rels[3] != "4" {
			t.Fatalf("capped rels = %v, want first four [1 2 3 4]", rels)
		}
	})
	t.Run("focused normalization", func(t *testing.T) {
		none := normalizeSessionLayout(Session{Layout: &LayoutSnapshot{
			Axis: "row", Ratio: 0.5,
			First: layoutTestLeaf("a", false, "a"), Second: layoutTestLeaf("b", false, "b"),
		}})
		if !none.Layout.First.Group.Focused || none.Layout.Second.Group.Focused {
			t.Fatalf("none focused -> %+v/%+v, want first only", none.Layout.First.Group, none.Layout.Second.Group)
		}
		both := normalizeSessionLayout(Session{Layout: &LayoutSnapshot{
			Axis: "row", Ratio: 0.5,
			First: layoutTestLeaf("a", true, "a"), Second: layoutTestLeaf("b", true, "b"),
		}})
		if !both.Layout.First.Group.Focused || both.Layout.Second.Group.Focused {
			t.Fatalf("both focused -> %+v/%+v, want first only", both.Layout.First.Group, both.Layout.Second.Group)
		}
	})
}

func TestLayoutLegacyMirroringOnSave(t *testing.T) {
	saveAndReadSessions := func(t *testing.T, ses Session) map[string]Session {
		t.Helper()
		path := writeLayoutPair(t, "", "")
		in := Settings{SidebarWidth: 300, Sessions: map[string]Session{"k": ses}}
		if err := SaveFile(path, in, testPrefsKeys, testStateKeys); err != nil {
			t.Fatalf("SaveFile: %v", err)
		}
		raw, ok := readFileMap(t, StatePathFor(path))["sessions"]
		if !ok {
			t.Fatalf("state has no sessions")
		}
		var sessions map[string]Session
		if err := json.Unmarshal(raw, &sessions); err != nil {
			t.Fatalf("unmarshal sessions: %v", err)
		}
		return sessions
	}

	t.Run("two-leaf row mirrors", func(t *testing.T) {
		ses := Session{
			OpenFiles: []string{"a.go"}, Active: "a.go",
			Layout: &LayoutSnapshot{Axis: "row", Ratio: 0.4,
				First: layoutTestLeaf("a.go", true, "a.go"), Second: layoutTestLeaf("c.go", false, "b.go", "c.go")},
		}
		got := saveAndReadSessions(t, ses)["k"]
		if !got.SplitOpen || got.SplitSecond != "c.go" || got.SplitRatio != 0.4 {
			t.Fatalf("mirrored = open:%v second:%q ratio:%v", got.SplitOpen, got.SplitSecond, got.SplitRatio)
		}
		if ses.SplitOpen || ses.SplitSecond != "" || ses.SplitRatio != 0 {
			t.Fatalf("caller session mutated by save: %+v", ses)
		}
	})
	t.Run("nested clears", func(t *testing.T) {
		ses := Session{
			SplitOpen: true, SplitSecond: "z.go", SplitRatio: 0.9,
			Layout: &LayoutSnapshot{Axis: "column", Ratio: 0.5,
				First: layoutTestLeaf("a", true, "a"),
				Second: &LayoutSnapshot{Axis: "row", Ratio: 0.5,
					First: layoutTestLeaf("b", false, "b"), Second: layoutTestLeaf("c", false, "c")}},
		}
		got := saveAndReadSessions(t, ses)["k"]
		if got.SplitOpen || got.SplitSecond != "" || got.SplitRatio != 0 {
			t.Fatalf("nested legacy = %v/%q/%v, want cleared", got.SplitOpen, got.SplitSecond, got.SplitRatio)
		}
	})
	t.Run("single leaf clears", func(t *testing.T) {
		ses := Session{
			SplitOpen: true, SplitSecond: "z.go", SplitRatio: 0.9,
			Layout: layoutTestLeaf("a", true, "a"),
		}
		got := saveAndReadSessions(t, ses)["k"]
		if got.SplitOpen || got.SplitSecond != "" || got.SplitRatio != 0 {
			t.Fatalf("single-leaf legacy = %v/%q/%v, want cleared", got.SplitOpen, got.SplitSecond, got.SplitRatio)
		}
	})
	t.Run("nil layout preserves legacy", func(t *testing.T) {
		ses := Session{OpenFiles: []string{"a.go"}, SplitOpen: true, SplitSecond: "b.go", SplitRatio: 0.35}
		got := saveAndReadSessions(t, ses)["k"]
		if !got.SplitOpen || got.SplitSecond != "b.go" || got.SplitRatio != 0.35 {
			t.Fatalf("nil-layout legacy = %v/%q/%v, want preserved", got.SplitOpen, got.SplitSecond, got.SplitRatio)
		}
	})
}

func TestLayoutLoadCorruptAndFutureSchema(t *testing.T) {
	t.Run("future schema loads and stamps current", func(t *testing.T) {
		path := writeLayoutPair(t,
			`{"schemaVersion":99,"themeMode":"dark"}`,
			`{"zoom":2,"sessions":{"k":{"openFiles":["a.go"],"active":"a.go"}}}`)
		out := Load(path, testPrefsKeys, testStateKeys)
		if out.ThemeMode != "dark" || out.Zoom != 2 || out.SchemaVersion != SchemaVersion {
			t.Fatalf("future load = %+v", out)
		}
		if out.Sessions["k"].Layout == nil || out.Sessions["k"].Layout.Group == nil {
			t.Fatalf("future session layout = %+v", out.Sessions["k"].Layout)
		}
	})
	t.Run("corrupt state keeps prefs", func(t *testing.T) {
		path := writeLayoutPair(t, `{"schemaVersion":3,"themeMode":"dark"}`, `{not json`)
		out := Load(path, testPrefsKeys, testStateKeys)
		if out.ThemeMode != "dark" || out.Zoom != 0 || len(out.Sessions) != 0 {
			t.Fatalf("corrupt-state load = %+v", out)
		}
		if len(out.Windows) != 1 || out.Windows[0].ID != "main" {
			t.Fatalf("windows = %+v, want generated main", out.Windows)
		}
	})
	t.Run("corrupt prefs falls back to defaults", func(t *testing.T) {
		path := writeLayoutPair(t, `{bad`, "")
		out := Load(path, testPrefsKeys, testStateKeys)
		if out.SidebarWidth != defaultSidebarWidth {
			t.Fatalf("corrupt load = %+v", out)
		}
		if len(out.Windows) != 1 || out.Windows[0].SidebarWidth != defaultSidebarWidth {
			t.Fatalf("windows = %+v, want default main", out.Windows)
		}
	})
}
