//go:build linux

package proxyacct

import (
	"net"
	"syscall"
)

// peerProcessTCP resolves pid/uid via SO_PEERCRED and the process name.
func peerProcessTCP(c *net.TCPConn) (string, int, int) {
	raw, err := c.SyscallConn()
	if err != nil {
		return "", 0, 0
	}
	var cred *syscall.Ucred
	var rerr error
	err = raw.Control(func(fd uintptr) {
		cred, rerr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	})
	if err != nil || rerr != nil || cred == nil {
		return "", 0, 0
	}
	return procName(int(cred.Pid)), int(cred.Pid), int(cred.Uid)
}
