//go:build windows

package procutil

import (
	"os/exec"
	"testing"
)

func TestNoWindowSetsSysProcAttr(t *testing.T) {
	cmd := NoWindow(exec.Command("gopls", "serve"))
	if cmd.SysProcAttr == nil {
		t.Fatal("SysProcAttr nil after NoWindow")
	}
	if !cmd.SysProcAttr.HideWindow {
		t.Error("HideWindow not set")
	}
	if cmd.SysProcAttr.CreationFlags&createNoWindow == 0 {
		t.Errorf("CREATE_NO_WINDOW missing, flags=%#x", cmd.SysProcAttr.CreationFlags)
	}
}
