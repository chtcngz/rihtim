package port

import (
	"os"
	"syscall"
)

func bind(fd uintptr, addr string, port int) error {
	return os.NewSyscallError("bind", syscall.Bind(syscall.Handle(fd), sockaddr(addr, port)))
}
