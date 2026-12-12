package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"vsgo/internal/transport"
)

var errRemoteTrashUnavailable = errors.New("remote trash unavailable")

// remoteTrash moves rel into the remote user's trash via gio, then
// trash-put. It reports errRemoteTrashUnavailable when neither tool
// exists on the hosting machine; LookPath issues a remote command on
// SSH, so callers must not invoke it on the UI thread. isDir is
// accepted for parity with recycleBin; both tools handle dirs.
func remoteTrash(ctx context.Context, t transport.Transport, rel string, isDir bool) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if t == nil {
		return fmt.Errorf("no project transport")
	}
	tools := []struct {
		name  string
		fixed []string
	}{
		{"gio", []string{"trash", "--"}},
		{"trash-put", []string{"--"}},
	}
	abs := t.RelToAbs(rel)
	var errs []error
	attempted := false
	for _, tool := range tools {
		if !t.LookPath(tool.name) {
			continue
		}
		if err := ctx.Err(); err != nil {
			if len(errs) > 0 {
				return errors.Join(errs...)
			}
			return err
		}
		attempted = true
		args := append(append([]string{}, tool.fixed...), abs)
		out, err := t.Run(ctx, ".", tool.name, args...)
		if err == nil {
			return nil
		}
		errs = append(errs, fmt.Errorf("%s: %w%s", tool.name, err, trashOutputSuffix(out)))
	}
	if !attempted {
		return errRemoteTrashUnavailable
	}
	return errors.Join(errs...)
}

func trashOutputSuffix(out []byte) string {
	msg := strings.TrimSpace(string(out))
	if msg == "" {
		return ""
	}
	if r := []rune(msg); len(r) > 256 {
		msg = string(r[:256])
	}
	return ": " + msg
}
