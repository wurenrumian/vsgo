//go:build windows

package transport

import (
	"io"

	"github.com/Microsoft/go-winio"
)

// Windows OpenSSH Agent listens on the openssh-ssh-agent named pipe.
func dialAgent() (io.ReadWriteCloser, error) {
	return winio.DialPipe(`\\.\pipe\openssh-ssh-agent`, nil)
}

func dialAgentAt(addr string) (io.ReadWriteCloser, error) {
	return winio.DialPipe(addr, nil)
}
