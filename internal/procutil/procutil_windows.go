//go:build windows

package procutil

import (
	"os/exec"
	"syscall"
)

// CREATE_NO_WINDOW + HideWindow: gopls/git/rg never flash a console.
const createNoWindow = 0x08000000

func noWindow(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.HideWindow = true
	cmd.SysProcAttr.CreationFlags |= createNoWindow
}
