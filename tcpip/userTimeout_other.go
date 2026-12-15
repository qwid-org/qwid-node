//go:build !linux

package tcpip

import "net"

// setUserTimeout: TCP_USER_TIMEOUT is Linux only; elsewhere a dead link is
// closed by the kernel's retransmission limit, as before.
func setUserTimeout(*net.TCPConn) error { return nil }
