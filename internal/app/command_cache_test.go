package app

import (
	"context"
	"testing"
)

// commandByID agrees with commandList and the cache is built once.
func TestCommandByIDCacheConsistency(t *testing.T) {
	a := New()
	list := a.commandList()
	if len(list) == 0 {
		t.Fatal("empty command list")
	}
	if a.cmdCache == nil || len(a.cmdByID) != len(list) {
		t.Fatalf("cache not built: cache=%v byID=%d list=%d", a.cmdCache != nil, len(a.cmdByID), len(list))
	}
	again := a.commandList()
	if &list[0] != &again[0] {
		t.Fatal("commandList rebuilt instead of returning the cache")
	}
	for _, want := range list {
		got, ok := a.commandByID(want.ID)
		if !ok || got.ID != want.ID || got.Title != want.Title || got.DefaultKey != want.DefaultKey {
			t.Errorf("commandByID(%q) = %+v, %v; want %+v", want.ID, got, ok, want)
		}
	}
	if _, ok := a.commandByID("workbench.action.doesNotExist"); ok {
		t.Fatal("unknown ID reported found")
	}
}

// Picker cancel and problem filter live on App, not package sync.Maps.
func TestPickerCancelAndProblemFilterOnApp(t *testing.T) {
	a := New()
	cancelled := false
	ctx, cancel := context.WithCancel(context.Background())
	_ = ctx
	a.setPickerFilesCancel(func() { cancelled = true; cancel() })
	if a.pickerFilesCancel == nil {
		t.Fatal("pickerFilesCancel not stored on App")
	}
	a.cancelPickerFilesLoad()
	if !cancelled || a.pickerFilesCancel != nil {
		t.Fatalf("after cancel: cancelled=%v field=%v", cancelled, a.pickerFilesCancel)
	}
	if a.problemFilter == nil || a.problemFilterMemo == nil {
		t.Fatal("New did not init problemFilter/problemFilterMemo on App")
	}

	// Bare literals bypassing New lazy-init on first use.
	bare := &App{}
	st := bare.problemFilterState()
	if st.sig != bare.problemFilter || bare.problemFilter == nil || bare.problemFilterMemo == nil {
		t.Fatal("bare App problem filter not lazily stored on App")
	}
	if got := bare.problemFilter.Peek(); got != problemFilterAll {
		t.Fatalf("bare problemFilter = %q, want %q", got, problemFilterAll)
	}
}
