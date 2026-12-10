package transactionServices

// R4-SWEEP-01 (adopted from run 2's TestResearchR2GossipRefusalsLogPerTransaction):
// one gossip frame of 5,000 transactions with gas price 0, whose senders have
// no key here, is refused uncharged, and every refusal used to write a log
// line - 5,000 lines a frame, a remote peer's way to fill the disk and rotate
// away the lines before a stop. Refusal lines go through one process-wide
// limiter: at most 61 lines a minute, whatever the frame or the senders.

import (
	"bytes"
	"fmt"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func TestGossipRefusalsLogBounded(t *testing.T) {
	withBxTestDB(t)
	peer := [4]byte{203, 0, 113, 123}
	txs := make([]transactionsDefinition.Transaction, 0, common.MaxTransactionsPerBlock)
	for i := 0; i < int(common.MaxTransactionsPerBlock); i++ {
		tx := bigTx(byte(i), 4)
		tx.TxData.OptData[0], tx.TxData.OptData[1] = byte(i), byte(i>>8)
		tx.GasPrice = 0
		_ = tx.CalcHashAndSet()
		txs = append(txs, tx)
	}
	m, _ := GenerateTransactionMsg(txs, []byte("tx"), tcpip.TransactionTopic)
	var out lockedBuffer
	end := logger.CaptureForTest(&out)
	OnMessage(peer, m.GetBytes())
	end()
	lines := strings.Split(strings.TrimSuffix(out.buf.String(), "\n"), "\n")
	if len(lines) > 61 {
		kinds := map[string]int{}
		for _, l := range lines {
			if len(l) > 40 {
				l = l[:40]
			}
			kinds[l]++
		}
		var hist []string
		for k, n := range kinds {
			hist = append(hist, fmt.Sprintf("%5d x %s", n, k))
		}
		sort.Strings(hist)
		t.Fatalf("one frame of %d refused transactions wrote %d log lines, want at most 61:\n%s", len(txs), len(lines), strings.Join(hist, "\n"))
	}
}
