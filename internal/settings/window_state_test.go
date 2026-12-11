package settings

import "testing"

func TestWindowStateV3ToV4Migration(t *testing.T) {
	path := writeLayoutPair(t, `{"schemaVersion":3,"sidebarHidden":true}`,
		`{"openProjects":[{"kind":"local","path":"/p"}],`+
			`"activeProject":"local|/p","sidebarWidth":310,`+
			`"bottomPanelHeight":220,"zoom":1.25}`)
	out := Load(path, testPrefsKeys, testStateKeys)
	if out.SchemaVersion != SchemaVersion {
		t.Fatalf("schemaVersion = %d, want %d", out.SchemaVersion, SchemaVersion)
	}
	m, ok := out.MainWindow()
	if !ok {
		t.Fatalf("no main window in %+v", out.Windows)
	}
	if m.SidebarWidth != 310 || !m.SidebarHidden || m.BottomPanelHeight != 220 ||
		m.Zoom != 1.25 || m.ActiveProject != "local|/p" || len(m.OpenProjects) != 1 {
		t.Fatalf("main window = %+v", m)
	}
}

func TestWindowStateRoundTripAndNormalize(t *testing.T) {
	path := writeLayoutPair(t, "", "")
	in := Settings{
		ThemeMode: "dark", SidebarWidth: 300,
		Windows: []WindowState{
			{ID: "main", SidebarWidth: 300, BottomPanelHeight: 200, Zoom: 1.5,
				OpenProjects: []RecentProject{{Kind: "local", Path: "/a"}}, ActiveProject: "local|/a"},
			{ID: "main-2", SidebarWidth: 9999, Zoom: 99,
				OpenProjects: []RecentProject{{Kind: "ssh", Host: "h", Root: "/r"}}, ActiveProject: "ssh|h|22||/r"},
			{ID: "main-2", SidebarWidth: 111}, // duplicate dropped
			{ID: "", SidebarWidth: 222},       // becomes "main" duplicate, dropped
		},
	}
	if err := SaveFile(path, in, testPrefsKeys, testStateKeys); err != nil {
		t.Fatal(err)
	}
	out := Load(path, testPrefsKeys, testStateKeys)
	if len(out.Windows) != 2 {
		t.Fatalf("windows = %+v, want 2 normalized", out.Windows)
	}
	second, ok := out.WindowStateByID("main-2")
	if !ok || second.SidebarWidth != 600 || second.Zoom != 0 {
		t.Fatalf("main-2 = %+v ok=%v, want clamped width/out-of-range zoom cleared", second, ok)
	}
	if len(second.OpenProjects) != 1 || second.OpenProjects[0].Kind != "ssh" {
		t.Fatalf("main-2 projects = %+v", second.OpenProjects)
	}
}

func TestWindowStateMainMirror(t *testing.T) {
	s := Settings{
		SidebarWidth: 300, Zoom: 2,
		Windows: []WindowState{
			{ID: "main-2", SidebarWidth: 400},
			{ID: "main", SidebarWidth: 280, SidebarHidden: true, BottomPanelHeight: 210, Zoom: 1.5,
				ActiveProject: "local|/a"},
		},
	}
	s.ApplyMainWindowMirror()
	if s.SidebarWidth != 280 || !s.SidebarHidden || s.BottomPanelHeight != 210 ||
		s.Zoom != 1.5 || s.ActiveProject != "local|/a" {
		t.Fatalf("mirror = width %v hidden %v bottom %v zoom %v active %q",
			s.SidebarWidth, s.SidebarHidden, s.BottomPanelHeight, s.Zoom, s.ActiveProject)
	}
	// No main entry: mirror is a no-op.
	s2 := Settings{SidebarWidth: 300, Windows: []WindowState{{ID: "main-2", SidebarWidth: 400}}}
	s2.ApplyMainWindowMirror()
	if s2.SidebarWidth != 300 {
		t.Fatalf("mirror without main changed width to %v", s2.SidebarWidth)
	}
}
