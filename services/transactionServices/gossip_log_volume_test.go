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

	"github.com/qwid-org/qwid-node/account"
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

// Final review POOL-3 (adapted from rev-pool's probe): the position and
// approval-shape refusals, added after R4-SWEEP-01, go through the same
// limiter - one frame writes at most 61 lines.
func TestPositionAndApprovalRefusalLinesBounded(t *testing.T) {
	k := m1NewKey(t)
	m1Fund(t, []common.Address{k.addr})
	k.register(t)
	r4AtHeight(t, 100)
	account.ResetStakingForTest()
	account.SetStakingEntryForTest(3, account.StakingEntry{Staker: k.addr.ByteValue, Stake: 10 * common.MinStakingUser, LastStakeHeight: 1})

	var unstakes, approvals []transactionsDefinition.Transaction
	for i := 0; i < 300; i++ {
		unstakes = append(unstakes, r4Unstake(t, k, 3, -common.MinStakingUser, int64(i+1), 16))
		a := m1Transfer(k.addr, 1, int64(1000+i))
		a.TxParam.MultiSignTx = common.Hash{0xAB, byte(i), byte(i >> 8)}
		approvals = append(approvals, k.signed(t, a))
	}
	// The refusals are reached, not skipped for another reason.
	if a := admitToPool(unstakes[0], nil); a != admitted {
		t.Fatalf("setup: the first unstake answered %v", a)
	}
	if a := admitToPool(unstakes[1], nil); a != refusedState {
		t.Fatalf("setup: the second unstake on the position answered %v, want the position refusal", a)
	}
	if a := admitToPool(approvals[0], nil); a != refusedHeld {
		t.Fatalf("setup: an approval with an amount answered %v, want the approval-shape refusal", a)
	}

	for _, c := range []struct {
		name, line string
		txs        []transactionsDefinition.Transaction
		peer       [4]byte
	}{
		{"position", "already has a pooled operation on staking position", unstakes[2:], [4]byte{203, 0, 113, 77}},
		{"approval shape", "transaction which confirms in multi signature account", approvals[1:], [4]byte{203, 0, 113, 78}},
	} {
		m, _ := GenerateTransactionMsg(c.txs, []byte("tx"), tcpip.TransactionTopic)
		var out lockedBuffer
		end := logger.CaptureForTest(&out)
		OnMessage(c.peer, m.GetBytes())
		end()
		if n := strings.Count(out.buf.String(), c.line); n > 61 {
			t.Errorf("POOL-3: one frame of %d %s refusals wrote %d lines, want at most 61", len(c.txs), c.name, n)
		}
	}
}
