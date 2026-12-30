//go:build !linux

package proxyacct

import "net"

func peerProcessTCP(*net.TCPConn) (string, int, int) { return "", 0, 0 }
