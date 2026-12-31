package handlers

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
)

// The node answers HELO with "Hi0" (primary live) or "Hi1" (primary paused).
// The digit was compared with the number 0, so a live primary was taken for a
// paused one: until the next ENCR every request was signed with the second
// key, which the node refuses while the spare scheme is paused.
func TestHELOTellsWhetherThePrimaryIsPaused(t *testing.T) {
	name, pub, priv, sig, was := common.SigName(), common.PubKeyLength(), common.PrivateKeyLength(), common.SignatureLength(), common.IsPaused()
	set := func(paused bool) { common.SetEncryption(name, pub, priv, sig, paused, true) }
	t.Cleanup(func() { set(was) })

	for _, c := range []struct {
		reply        string
		before, want bool
	}{
		{"Hi0", true, false},
		{"Hi0", false, false},
		{"Hi1", false, true},
		{"Hi1", true, true},
		// No answer to the question: the state stays as it was.
		{"Hi", true, true},
		{"Hi?", true, true},
		{"Hi?", false, false},
		{"Timeout", false, false},
	} {
		set(c.before)
		done := make(chan struct{})
		go func() {
			defer close(done)
			<-clientrpc.InRPC
			clientrpc.OutRPC <- []byte(c.reply)
		}()
		TestAndSetEncryption()
		<-done
		if got := common.IsPaused(); got != c.want {
			t.Errorf("answer %q with paused=%v before: paused=%v, want %v", c.reply, c.before, got, c.want)
		}
	}
}
