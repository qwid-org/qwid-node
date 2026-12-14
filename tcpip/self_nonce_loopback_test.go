package tcpip

import "testing"

// The self-nonce link carries this node's own nonces and blocks back to it.
// It never needs to leave the host: the node always dials 127.0.0.1 and its
// self-nonce listener is bound to 127.0.0.1, so port 17023 is not reachable
// from outside whatever the firewall says, and no hairpin NAT is needed.
// NODE_IP_SELF_NONCE is accepted and ignored.
func TestSelfNonceLinkIsLoopbackOnly(t *testing.T) {
	loopback := [4]byte{127, 0, 0, 1}
	for _, env := range []string{"", "127.0.0.1", "178.182.254.9", "not an address"} {
		if got := selfNonceAddress(env); got != loopback {
			t.Errorf("NODE_IP_SELF_NONCE=%q: the node would dial itself at %v", env, got)
		}
	}
	if got := listenIPOf(SelfNonceTopic); got != loopback {
		t.Errorf("the self-nonce listener binds %v", got)
	}
	for _, topic := range [][2]byte{NonceTopic, TransactionTopic, SyncTopic} {
		if got := listenIPOf(topic); got != [4]byte{} {
			t.Errorf("the %s listener binds %v, want every interface", string(topic[:]), got)
		}
	}
}
