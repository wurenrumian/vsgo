package app

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func accessByRole(t *testing.T, tt *ui.Tester, role ui.AccessRole, name string) ui.AccessInfo {
	t.Helper()
	a, ok := tt.AccessByRole(role, name)
	if !ok {
		t.Fatalf("no access node role=%v name=%q; all=%v", role, name, tt.AccessAll())
	}
	return a
}

// Activity bar buttons are named toggle buttons; the bar itself is a
// navigation landmark.
func TestA11yActivityBar(t *testing.T) {
	_, tt := openTreeApp(t)

	accessByRole(t, tt, ui.RoleNavigation, "Activity Bar")
	explorer := accessByRole(t, tt, ui.RoleButton, "Explorer")
	if !explorer.Checked {
		t.Errorf("Explorer should start checked: %+v", explorer)
	}
	search := accessByRole(t, tt, ui.RoleButton, "Search")
	if search.Checked {
		t.Errorf("Search should start unchecked: %+v", search)
	}
	accessByRole(t, tt, ui.RoleButton, "Source Control")

	if err := tt.Click("Search"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if got := accessByRole(t, tt, ui.RoleButton, "Search"); !got.Checked {
		t.Errorf("Search should be checked after click: %+v", got)
	}
	accessByRole(t, tt, ui.RoleRegion, "Search")
	if _, ok := tt.AccessByRole(ui.RoleRegion, "Explorer"); ok {
		t.Error("Explorer region should be gone after switching to Search")
	}
}

// File-tree rows are tree items; clicking selects the row.
func TestA11yExplorerTreeItemSelected(t *testing.T) {
	_, tt := openTreeApp(t)

	accessByRole(t, tt, ui.RoleRegion, "Explorer")
	before := accessByRole(t, tt, ui.RoleTreeItem, "README.md")
	if before.Selected {
		t.Fatalf("README.md should not start selected: %+v", before)
	}
	if err := tt.Click("README.md"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	after := accessByRole(t, tt, ui.RoleTreeItem, "README.md")
	if !after.Selected {
		t.Errorf("README.md should be selected after click: %+v", after)
	}
}

// Open editors are tabs in a tab list; each close button is named
// after its file and actually closes the tab.
func TestA11yTabsNamedAndClose(t *testing.T) {
	a, tt := openTreeApp(t)
	if a.openRel("README.md", nil, false) == nil {
		t.Fatal("openRel README.md returned nil")
	}
	if a.openRel("src/top.go", nil, false) == nil {
		t.Fatal("openRel src/top.go returned nil")
	}
	tt.Advance(100 * time.Millisecond)

	accessByRole(t, tt, ui.RoleTabList, "Open Editors")
	active := accessByRole(t, tt, ui.RoleTab, "top.go")
	if !active.Selected {
		t.Errorf("top.go is the last opened tab and should be selected: %+v", active)
	}
	if inactive := accessByRole(t, tt, ui.RoleTab, "README.md"); inactive.Selected {
		t.Errorf("README.md should not be selected: %+v", inactive)
	}
	accessByRole(t, tt, ui.RoleButton, "Close README.md")

	if err := tt.Click("Close README.md"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	if _, ok := tt.AccessByRole(ui.RoleTab, "README.md"); ok {
		t.Error("README.md tab should be gone after clicking its close button")
	}
	if _, ok := a.bufs.Get("README.md"); ok {
		t.Error("README.md doc should be closed with its tab")
	}
}

// Exactly one main landmark per window; sidebar and its view are
// named landmarks.
func TestA11yLandmarksUniqueMain(t *testing.T) {
	_, tt := openTreeApp(t)

	mains := 0
	for _, info := range tt.AccessAll() {
		if info.Role == ui.RoleMain {
			mains++
			if info.Name == "" {
				t.Errorf("RoleMain should be named: %+v", info)
			}
		}
	}
	if mains != 1 {
		t.Errorf("want exactly 1 RoleMain, got %d; all=%v", mains, tt.AccessAll())
	}
	accessByRole(t, tt, ui.RoleComplementary, "Sidebar")
	accessByRole(t, tt, ui.RoleRegion, "Explorer")
}

// Toasts announce their text to a screen reader (framework behavior,
// locked here so a regression is visible).
func TestA11yToastAnnounced(t *testing.T) {
	a, tt := openTreeApp(t)
	tt.UseScreenReader()
	_ = tt.Announcements() // drain startup announcements

	a.toastMsg("Saved")
	tt.Advance(50 * time.Millisecond)
	if got := tt.Announcements(); !slices.Contains(got, "Saved") {
		t.Errorf("toast should be announced; got %q", got)
	}
}

// Search option toggles carry their meaning as the accessible name
// (not just the glyph), stay findable by that glyph, and report
// their checked state.
func TestA11ySearchTogglesNamed(t *testing.T) {
	_, tt := openTreeApp(t)
	if err := tt.Click("Search"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)

	before := accessByRole(t, tt, ui.RoleButton, "Match Case")
	if before.Checked {
		t.Fatalf("Match Case should start unchecked: %+v", before)
	}
	if err := tt.Click("Aa"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	after := accessByRole(t, tt, ui.RoleButton, "Match Case")
	if !after.Checked {
		t.Errorf("Match Case should be checked after clicking Aa: %+v", after)
	}
}
