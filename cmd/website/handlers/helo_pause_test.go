package handlers

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
)

// The node answers HELO with the text Hi0 (primary live) or Hi1 (paused). Read
// as the number 0, every answer paused the primary until the next ENCR.
func TestHELOReadsThePauseFlag(t *testing.T) {
	was := common.IsPaused()
	t.Cleanup(func() { common.SetIsPaused(was, true) })
	for _, c := range []struct {
		reply         string
		before, after bool
	}{{"Hi0", true, false}, {"Hi0", false, false}, {"Hi1", false, true}, {"Timeout", false, false}, {"Timeout", true, true}} {
		common.SetIsPaused(c.before, true)
		go func() {
			<-clientrpc.InRPC
			clientrpc.OutRPC <- []byte(c.reply)
		}()
		TestAndSetEncryption()
		if common.IsPaused() != c.after {
			t.Errorf("%s with paused=%v: paused=%v, want %v", c.reply, c.before, common.IsPaused(), c.after)
		}
	}
}
