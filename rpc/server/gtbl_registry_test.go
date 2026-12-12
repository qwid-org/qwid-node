package serverrpc

import (
	"strings"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
)

// WEB-05: GTBL ran balanceOf on any 20-byte contract a caller named. It now
// runs only for a registered token: anything else is refused before the view
// takes a slot - so even while a block holds the state - with a reply longer
// than 32 bytes, which the wallets show as "token balance unavailable".
func TestGTBLRefusesAContractThatIsNotARegisteredToken(t *testing.T) {
	ltknState(t)
	var holder common.Address
	holder.ByteValue[19] = 0x41
	gtbl := func(token common.Address) []byte {
		got := make(chan []byte, 1)
		go func() {
			var reply []byte
			handleGTBL(append(holder.GetBytes(), token.GetBytes()...), &reply)
			got <- reply
		}()
		select {
		case r := <-got:
			return r
		case <-time.After(2 * time.Second):
			t.Fatal("GTBL waited for the state")
			return nil
		}
	}
	common.BlockMutex.Lock()
	defer common.BlockMutex.Unlock()

	reply := gtbl(ltknToken(9))
	if len(reply) == 32 || !strings.Contains(string(reply), "not a registered token") {
		t.Fatalf("GTBL of a contract that is no token answered %q", reply)
	}
	if reply := gtbl(ltknToken(1)); string(reply) != common.RPCViewBusyReply {
		t.Fatalf("GTBL of a registered token answered %q, want the view (busy while a block holds the state)", reply)
	}
}
