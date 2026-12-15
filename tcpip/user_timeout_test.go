//go:build linux

package tcpip

import (
	"testing"

	"golang.org/x/sys/unix"
)

// A peer socket gets TCP_USER_TIMEOUT, so a link whose peer stopped
// acknowledging is closed after peerUserTimeout instead of the kernel's
// ~15 min of retransmissions; the self-nonce link (loopback) is left alone.
func TestUserTimeoutOnPeerSocketsOnly(t *testing.T) {
	want := int(peerUserTimeout.Milliseconds())
	for _, topic := range [][2]byte{SyncTopic, NonceTopic, TransactionTopic} {
		d, a := loopbackPair(t)
		tuneTCPConn(d, topic)
		tuneTCPConn(a, topic)
		if got := sockoptInt(t, d, unix.IPPROTO_TCP, unix.TCP_USER_TIMEOUT); got != want {
			t.Fatalf("topic %c%c dialled end: TCP_USER_TIMEOUT %d ms, want %d", topic[0], topic[1], got, want)
		}
		if got := sockoptInt(t, a, unix.IPPROTO_TCP, unix.TCP_USER_TIMEOUT); got != want {
			t.Fatalf("topic %c%c accepted end: TCP_USER_TIMEOUT %d ms, want %d", topic[0], topic[1], got, want)
		}
	}
	d, _ := loopbackPair(t)
	tuneTCPConn(d, SelfNonceTopic)
	if got := sockoptInt(t, d, unix.IPPROTO_TCP, unix.TCP_USER_TIMEOUT); got != 0 {
		t.Fatalf("self-nonce link: TCP_USER_TIMEOUT %d ms, want 0 (kernel default)", got)
	}
}
