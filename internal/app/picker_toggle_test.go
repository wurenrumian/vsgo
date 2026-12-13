package app

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// The same picker command pressed twice opens the panel and closes it
// again instead of reopening it.
func TestPickerSameCommandTwiceToggles(t *testing.T) {
	a, tt := openTreeApp(t)
	tt.Key(ui.Cmd, ui.KeyP)
	if !pollUntil(tt, func() bool {
		return a.pickerOpen.Peek() && a.pickerMode.Peek() == "files"
	}) {
		t.Fatalf("Ctrl+P did not open the files picker; open=%v", a.pickerOpen.Peek())
	}
	tt.Advance(100 * time.Millisecond)
	tt.Key(ui.Cmd, ui.KeyP)
	tt.Advance(150 * time.Millisecond)
	if a.pickerOpen.Peek() {
		t.Fatalf("second Ctrl+P should close the files picker; mode=%q", a.pickerMode.Peek())
	}
}

func TestCommandPaletteSameCommandTwiceToggles(t *testing.T) {
	a, tt := openTreeApp(t)
	tt.Key(ui.Cmd|ui.Shift, ui.KeyP)
	if !pollUntil(tt, func() bool {
		return a.pickerOpen.Peek() && a.pickerMode.Peek() == "commands"
	}) {
		t.Fatal("Ctrl+Shift+P did not open the command palette")
	}
	tt.Advance(100 * time.Millisecond)
	tt.Key(ui.Cmd|ui.Shift, ui.KeyP)
	tt.Advance(150 * time.Millisecond)
	if a.pickerOpen.Peek() {
		t.Fatalf("second Ctrl+Shift+P should close the command palette; mode=%q", a.pickerMode.Peek())
	}
}

// A different picker command switches the open picker instead of
// closing it.
func TestPickerOtherCommandSwitchesMode(t *testing.T) {
	a, tt := openTreeApp(t)
	tt.Key(ui.Cmd, ui.KeyP)
	if !pollUntil(tt, func() bool {
		return a.pickerOpen.Peek() && a.pickerMode.Peek() == "files"
	}) {
		t.Fatal("Ctrl+P did not open the files picker")
	}
	tt.Advance(100 * time.Millisecond)
	tt.Key(ui.Cmd|ui.Shift, ui.KeyP)
	if !pollUntil(tt, func() bool {
		return a.pickerOpen.Peek() && a.pickerMode.Peek() == "commands"
	}) {
		t.Fatalf("Ctrl+Shift+P over the files picker should switch to commands; open=%v mode=%q",
			a.pickerOpen.Peek(), a.pickerMode.Peek())
	}
}
