// Package procutil launches local subprocesses; NoWindow suppresses
// the console window on Windows and is a no-op elsewhere.
package procutil

import "os/exec"

// NoWindow marks cmd to run without a console window and returns cmd.
func NoWindow(cmd *exec.Cmd) *exec.Cmd {
	noWindow(cmd)
	return cmd
}
