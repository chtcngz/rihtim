//go:build !windows

package docker

import (
	"net"
	"os"
	"path/filepath"
)

// socketFolder makes the listener's folder go with it.
type socketFolder struct {
	net.Listener
	dir string
}

func (s socketFolder) Close() error {
	err := s.Listener.Close()
	_ = os.Remove(s.dir)
	return err
}

// listenLocal listens on a socket that only this user can open: whoever speaks to Docker can do
// anything on its computer. The folder's mode sees to that.
func listenLocal() (net.Listener, string, error) {
	dir, err := os.MkdirTemp("", "rihtim-docker-")
	if err != nil {
		return nil, "", err
	}
	file := filepath.Join(dir, "docker.sock")
	l, err := net.Listen("unix", file)
	if err != nil {
		_ = os.Remove(dir)
		return nil, "", err
	}
	return socketFolder{l, dir}, "unix://" + file, nil
}
