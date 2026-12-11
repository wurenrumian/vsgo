// Package procutil launches local subprocesses; NoWindow suppresses
// the console window on Windows and is a no-op elsewhere.
package procutil

import (
	"os/exec"
	"time"
)

// waitDelay bounds I/O drain after a cancelled command's process exits.
// Windows git wrappers can leave a child holding the pipes; without it
// Cmd.Output can block forever after the context deadline.
const waitDelay = 2 * time.Second

// NoWindow marks cmd to run without a console window and returns cmd.
func NoWindow(cmd *exec.Cmd) *exec.Cmd {
	noWindow(cmd)
	cmd.WaitDelay = waitDelay
	return cmd
}
