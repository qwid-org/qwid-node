package blocks

import (
	"errors"
	"math/rand"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// GHSA-73j6-pm88-3gwm: what a policy account has pooled counts towards its
// day, and what the day has no room left for leaves every node's pool.
func TestPooledFeesCountTowardsTheDay(t *testing.T) {
	inBothModes(t, "multisig", func(t *testing.T, c *policyFeeCase) {
		var txs []transactionsDefinition.Transaction
		for i := 0; i < 8; i++ {
			txs = append(txs, c.tx(t, common.MaxGasPrice, policyMaxGas, nil)) // 100 QWD each
		}
		pool := func(n int) { freshMainPool(t, txs[:n]...) }
		pool(4)
		if err := PolicyFeeRefusal(txs[4], c.h); err != nil {
			t.Fatalf("the fifth of 100 QWD: %v", err)
		}
		pool(5)
		if err := PolicyFeeRefusal(txs[5], c.h); !errors.Is(err, ErrPolicyFee) {
			t.Fatalf("500 QWD are pooled, a further fee: %v", err)
		}
		transactionsPool.PoolsTx.DropTransactionByHash(txs[0].Hash.GetBytes())
		if err := PolicyFeeRefusal(txs[5], c.h); err != nil {
			t.Fatalf("one left the pool: %v", err)
		}
		for _, tx := range txs[1:5] {
			transactionsPool.PoolsTx.DropTransactionByHash(tx.Hash.GetBytes())
		}
		if p := transactionsPool.PoolsTx.PendingFeesOf(c.owner.addr.ByteValue); p != (transactionsPool.PendingFees{}) {
			t.Fatalf("an empty pool counts %+v", p)
		}

		// Pooled before the policy took force: blocks take five, the rest go.
		pool(8)
		afterBlockPoolCleanup(c.h - 1)
		if n := transactionsPool.PoolsTx.NumberOfTransactions(); n != 8 {
			t.Fatalf("%d of 8 pooled while the day has room", n)
		}
		for _, tx := range txs[:5] {
			c.include(t, tx, c.h-1)
			transactionsPool.PoolsTx.RemoveTransactionByHash(tx.Hash.GetBytes())
		}
		afterBlockPoolCleanup(c.h - 1)
		if n := transactionsPool.PoolsTx.NumberOfTransactions(); n != 0 {
			t.Fatalf("the day is spent, %d stay pooled", n)
		}
	})
}

func TestPooledFeesOfAnOrdinaryAccountAreFree(t *testing.T) {
	c := newPolicyFeeCase(t, "plain")
	var txs []transactionsDefinition.Transaction
	for i := 0; i < 8; i++ {
		txs = append(txs, c.tx(t, common.MaxGasPrice, policyMaxGas, nil))
	}
	freshMainPool(t, txs...)
	if err := PolicyFeeRefusal(c.tx(t, common.MaxGasPrice, policyMaxGas, nil), c.h); err != nil {
		t.Fatal(err)
	}
	afterBlockPoolCleanup(c.h - 1)
	if n := transactionsPool.PoolsTx.NumberOfTransactions(); n != 8 {
		t.Fatalf("%d of 8 stay pooled", n)
	}
}

func forgetPolicyDays() {
	policyMemo.Lock()
	clear(policyMemo.m)
	policyMemo.items = 0
	policyMemo.Unlock()
}

// GHSA-76p8-rpvc-vmjc: a body is read once, not at every height.
func TestPolicyDayIsReadOnce(t *testing.T) {
	t.Cleanup(SetPolicyFeeActivationForTest(1 << 40))
	c := newPolicyFeeCase(t, "multisig")
	forgetPolicyDays()
	first := c.tx(t, common.MaxGasPrice, policyMaxGas, nil)
	c.include(t, first, c.h-1)
	sender := c.owner.addr.ByteValue
	want := feesOfDay(sender, c.h)
	if want.fees[feeOrdinary] != 100*qwd {
		t.Fatalf("setup: %+v", want)
	}
	// Its body gone, a second read would miss the fee.
	if err := database.MainDB.Delete(append(common.TransactionDBPrefix[:], first.Hash.GetBytes()...)); err != nil {
		t.Fatal(err)
	}
	for h := c.h; h < c.h+3; h++ {
		if got := feesOfDay(sender, h); got != want {
			t.Fatalf("height %d: %+v, want %+v", h, got, want)
		}
	}
	c.include(t, c.tx(t, common.MaxGasPrice, policyMaxGas, nil), c.h+2)
	if got := feesOfDay(sender, c.h+3); got.fees[feeOrdinary] != 200*qwd || got.count[feeOrdinary] != 2 {
		t.Fatalf("a later fee: %+v", got)
	}
}

// Whatever was asked before, and across rewinds, the remembered day gives what
// reading it whole gives.
func TestRememberedPolicyDayEqualsAFreshRead(t *testing.T) {
	t.Cleanup(SetPolicyFeeActivationForTest(1 << 40))
	c := newPolicyFeeCase(t, "multisig")
	forgetPolicyDays()
	r := rand.New(rand.NewSource(1))
	sender, h := c.owner.addr.ByteValue, c.h
	type inc struct {
		tx transactionsDefinition.Transaction
		at int64
	}
	var on []inc
	for step := 0; step < 400; step++ {
		switch r.Intn(6) {
		case 0, 1:
			h += r.Int63n(policyFeeWindow / 6)
		case 2:
			// The last inclusion is undone; its entry stays, unmarked.
			if n := len(on); n > 0 && on[n-1].at >= h-128 {
				transactionsPool.UnmarkTxIncluded(on[n-1].tx.Hash.GetBytes())
				h = max(on[n-1].at-1, c.h)
				on = on[:n-1]
			}
		default:
			tx := c.tx(t, 1+r.Int63n(1000), 30_000, nil)
			c.include(t, tx, h)
			on = append(on, inc{tx, h})
		}
		next := h + 1 + r.Int63n(3)
		got := feesOfDay(sender, next)
		var want feeTally
		for _, i := range on {
			if i.at >= next-policyFeeWindow {
				fee, _ := i.tx.CalcFee()
				want.add(feeOrdinary, fee)
			}
		}
		if got != want {
			t.Fatalf("step %d, height %d: %+v, want %+v", step, next, got, want)
		}
	}
}

// A day of bodies too large to read spends the ordinary budget until it has
// passed, and leaves the owner's rescue budget.
func TestPolicyDayTooLargeToRead(t *testing.T) {
	t.Cleanup(SetPolicyFeeActivationForTest(1 << 40))
	c := newPolicyFeeCase(t, "multisig")
	forgetPolicyDays()
	logs := string(make([]byte, 64<<10))
	n := policyScanBytes/len(logs) + 20
	for i := 0; i < n; i++ {
		tx := c.tx(t, 1, 30_000, nil)
		tx.OutputLogs = []byte(logs)
		c.include(t, tx, c.h-1)
	}
	sender := c.owner.addr.ByteValue
	for _, h := range []int64{c.h, c.h + 1, c.h - 1 + policyFeeWindow} {
		got := feesOfDay(sender, h)
		if got.count[feeOrdinary] < policyDailyCount || got.count[feeRescue] != 0 {
			t.Fatalf("height %d: %+v", h, got)
		}
	}
	if err := PolicyFeeRefusal(c.tx(t, 1, 30_000, nil), c.h); !errors.Is(err, ErrPolicyFee) {
		t.Fatalf("a payment: %v", err)
	}
	if got := feesOfDay(sender, c.h+policyFeeWindow); got != (feeTally{}) {
		t.Fatalf("a day later: %+v", got)
	}
}
