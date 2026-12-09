// Package procutil holds the local-subprocess launching shared by the
// transports: on Windows a console program (gopls, git, rg) otherwise
// pops a console window to the foreground every time it starts — the
// flashing boxes users see when a project opens. NoWindow suppresses
// it; elsewhere it is a no-op.
package procutil

import "os/exec"

// NoWindow marks cmd so it runs without a console window, returning
// cmd for chaining into exec.CommandContext call sites.
func NoWindow(cmd *exec.Cmd) *exec.Cmd {
	noWindow(cmd)
	return cmd
}
