package nonceServices

import (
	"bytes"
	"strings"
	"sync"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

type lockedLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedLog) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// NP-C7 (LEDGER-12): a signed nonce whose data is shorter than its 8 + 32 +
// 16-byte head is dropped by the handler without a panic (the handler's
// recover would hide one, so the test reads the log) and takes no replay slot.
func TestShortNonceDataDropped(t *testing.T) {
	c, _ := wiredNode(t)
	for _, n := range []int{0, 1, 8 + common.HashLength + 15} {
		tx := opNonce(t, c, 7)
		tx.TxData.OptData = tx.TxData.OptData[:n]
		c.Op.SignNonce(t, &tx)
		var out lockedLog
		end := logger.CaptureForTest(&out)
		OnMessage(faultPeer, nonceMsg(tx))
		end()
		if strings.Contains(out.buf.String(), "recover (nonce Msg)") {
			t.Fatalf("a nonce with %d data bytes panicked the handler:\n%s", n, out.buf.String())
		}
		if slotTaken(tx) {
			t.Fatalf("a nonce with %d data bytes took a replay slot", n)
		}
	}
}
