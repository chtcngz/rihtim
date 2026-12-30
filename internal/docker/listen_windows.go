package docker

import (
	"crypto/rand"
	"encoding/hex"
	"net"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

// listenLocal listens on a pipe that only this user (and Windows itself) can open: whoever speaks to
// Docker can do anything on its computer. Message mode carries the end of one direction.
func listenLocal() (net.Listener, string, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, "", err
	}
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return nil, "", err
	}
	name := "rihtim_docker_" + hex.EncodeToString(b[:])
	l, err := winio.ListenPipe(`\\.\pipe\`+name, &winio.PipeConfig{
		SecurityDescriptor: "D:P(A;;GA;;;" + user.User.Sid.String() + ")(A;;GA;;;SY)",
		MessageMode:        true, InputBufferSize: 64 << 10, OutputBufferSize: 64 << 10,
	})
	return l, "npipe:////./pipe/" + name, err
}
