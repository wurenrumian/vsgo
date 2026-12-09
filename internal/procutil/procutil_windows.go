//go:build windows

package procutil

import (
	"os/exec"
	"syscall"
)

// CREATE_NO_WINDOW: the child gets no console of its own (and none is
// created for it), so gopls/git/rg never flash a window. HideWindow
// covers the GUI-subsystem side of the same request.
const createNoWindow = 0x08000000

func noWindow(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags |= createNoWindow
}
