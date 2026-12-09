//go:build !windows

package procutil

import "os/exec"

func noWindow(*exec.Cmd) {}
