//go:build !windows

package transport

import (
	"io"
	"net"
	"os"
)

func dialAgent() (io.ReadWriteCloser, error) {
	sock := os.Getenv("SSH_AUTH_SOCK")
	if sock == "" {
		return nil, nil
	}
	return dialAgentAt(sock)
}

func dialAgentAt(addr string) (io.ReadWriteCloser, error) {
	conn, err := net.Dial("unix", expandHome(addr))
	if err != nil {
		return nil, err
	}
	return conn, nil
}
