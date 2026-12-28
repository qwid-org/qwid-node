package services

import (
	"errors"
	"math/rand"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
	"github.com/stretchr/testify/require"
)

// The fee limits of escrow and multisig accounts as a consensus rule, on real
// signed blocks of a producer that ignores them (Seal runs no producer filter).

type policyChain struct {
	*wiredchain.Chain
	t *testing.T
}

func newPolicyChain(t *testing.T, activation int64) policyChain {
	t.Helper()
	logger.InitLogger()
	t.Cleanup(logger.CloseLogger)
	withTempDB(t)
	savedHeight := common.GetHeight()
	t.Cleanup(func() { common.SetHeight(savedHeight) })
	t.Cleanup(blocks.SetPolicyFeeActivationForTest(activation))
	c := policyChain{wiredchain.New(t), t}
	acc := account.GetAccount(c.X.Addr.ByteValue, 0)
	acc.TransactionDelay = 5000
	account.SetAccountForTest(acc)
	return c
}

func (c policyChain) tx(price, gas int64, change func(*transactionsDefinition.Transaction)) transactionsDefinition.Transaction {
	c.t.Helper()
	tx := c.Tx(c.t, c.Op.Addr, nil)
	tx.TxData.Amount, tx.GasPrice, tx.GasUsage = 1, price, gas
	if change != nil {
		change(&tx)
	}
	c.X.SignTx(c.t, &tx)
	return tx
}

// dear is a transfer paying 100 QWD.
func (c policyChain) dear() transactionsDefinition.Transaction { return c.tx(100_000, 100_000, nil) }

// refused offers a block with txs that every node must refuse, changing nothing.
func (c policyChain) refused(why string, txs ...transactionsDefinition.Transaction) {
	c.t.Helper()
	before, err := blocks.ComputeStateRoot()
	require.NoError(c.t, err)
	_, err = wiredchain.ApplyLive(c.t, c.SealSibling(c.t, c.Tip, txs...), c.Tip)
	if !errors.Is(err, blocks.ErrPolicyFee) {
		c.t.Fatalf("%s: the block was answered %v", why, err)
	}
	after, err := blocks.ComputeStateRoot()
	require.NoError(c.t, err)
	require.Equal(c.t, before, after, why)
}

// reserve is what a transfer held in escrow counts beside its fee: 0.1 QWD.
const reserve = int64(10_000_000)

func (c policyChain) fees(ordinary, rescue int64) {
	c.t.Helper()
	acc := account.GetAccount(c.X.Addr.ByteValue, 0)
	require.Equal(c.t, []int64{ordinary, rescue}, []int64{acc.PolicyFees, acc.PolicyRescueFees})
}

func TestPolicyFeeRuleBindsBlocksFromItsHeight(t *testing.T) {
	const qwd = int64(100_000_000)
	activation := wiredchain.Base + 4
	c := newPolicyChain(t, activation)
	c.Next(t)

	// Below the height the attack stays valid and leaves no trace in the
	// record - 1,370 QWD of fees at the last block before it included.
	c.Next(t)
	c.Next(t, c.tx(10_000, common.MaxGasUsage, nil))
	require.Equal(t, activation-1, c.Tip.GetHeader().Height)
	c.fees(0, 0)
	belowTip := c.Tip

	dex := func(tx *transactionsDefinition.Transaction) {
		tx.TxData.Recipient, tx.TxData.Amount = common.GetDelegatedAccountAddress(512+3), 0
		tx.TxData.OptData, tx.ContractAddress = common.GetByteInt64(10), c.Op.Addr
	}
	c.refused("13.7 million gas", c.tx(1, common.MaxGasUsage, nil))
	c.refused("one gas over the cap", c.tx(5000, 100_001, nil))
	c.refused("a DEX order", c.tx(1, 500_000, dex))
	c.refused("five fees of 100 QWD and their reserves in one block", c.dear(), c.dear(), c.dear(), c.dear(), c.dear())

	held := c.dear()
	first := c.Next(t, held, c.dear(), c.dear())
	c.fees(300*qwd+3*reserve, 0)
	c.refused("two more in the next block", c.dear(), c.dear())
	over := c.dear()
	c.refused("the same, one of them pooled for later", c.dear(), over)
	if !transactionsPool.PoolsTx.TransactionExists(over.Hash.GetBytes()) {
		t.Fatal("another producer's bad block took an honest payment out of the pool")
	}
	second := c.Next(t, c.dear(), c.tx(99_500, 100_000, nil))
	c.fees(499*qwd+qwd/2+5*reserve, 0)
	c.refused("the smallest fee once the limit is spent", c.tx(100, 30_000, nil))

	// The owner still cancels; a dear cancellation counts apart.
	cancel := c.tx(10, 0, func(tx *transactionsDefinition.Transaction) {
		tx.TxData.Recipient, tx.TxData.Amount = c.X.Addr, 0
		tx.TxData.OptData = transactionsDefinition.CancellationOptData(held.Hash)
		tx.GasUsage = tx.GasUsageEstimate()
	})
	third := c.Next(t, cancel)
	c.fees(499*qwd+qwd/2+5*reserve, 0)
	require.Equal(t, activation, account.GetAccount(c.X.Addr.ByteValue, 0).PolicyFeeStart)

	// The other account of the chain pays fees too and has no such record.
	op := account.GetAccount(c.Op.Addr.ByteValue, 0)
	require.Zero(t, op.PolicyFeeStart+op.PolicyFees+op.PolicyRescueFees)

	// A rewind across the height takes the sums back; the same blocks give
	// the same state again.
	want := wiredchain.StateDump(t)
	for _, target := range []blocks.Block{belowTip, first, second} {
		ResetAccountsAndBlocksSync(target.GetHeader().Height)
		require.Equal(t, target.GetHeader().Height, common.GetHeight())
		switch target.GetHeader().Height {
		case activation - 1:
			c.fees(0, 0)
		case activation:
			c.fees(300*qwd+3*reserve, 0)
		}
		parent := target
		for _, bl := range []blocks.Block{first, second, third} {
			if bl.GetHeader().Height <= target.GetHeader().Height {
				continue
			}
			c.Repool(t, bl)
			applied, err := wiredchain.ApplyLive(t, bl, parent)
			require.NoError(t, err)
			parent = applied
		}
		wiredchain.RequireSameStateDump(t, want, wiredchain.StateDump(t), "after a rewind and the same blocks")
	}
}

// Random blocks of a policy account: the nodes' verdict and the sums in the
// record against a model written from the rule's text alone.
func TestPolicyFeeRuleMatchesTheModel(t *testing.T) {
	const qwd, limit = int64(100_000_000), int64(500) * 100_000_000
	c := newPolicyChain(t, 1)
	c.Next(t)
	rng := rand.New(rand.NewSource(20261228))
	var ordinary, rescue int64
	var pending []common.Hash
	accepted, refused := 0, 0
	for round := 0; round < 60; round++ {
		o, r, ok := ordinary, rescue, true
		var txs []transactionsDefinition.Transaction
		var cancelled []common.Hash
		var held []common.Hash
		for i := 1 + rng.Intn(3); i > 0; i-- {
			if len(pending) > len(cancelled) && rng.Intn(3) == 0 {
				target := pending[len(cancelled)]
				cancelled = append(cancelled, target)
				tx := c.tx([]int64{10, 1000, 30_000}[rng.Intn(3)], 0, func(tx *transactionsDefinition.Transaction) {
					tx.TxData.Recipient, tx.TxData.Amount = c.X.Addr, 0
					tx.TxData.OptData = transactionsDefinition.CancellationOptData(target)
					tx.GasUsage = tx.GasUsageEstimate()
				})
				if fee := tx.GasPrice * tx.GasUsage; fee > qwd/10 {
					r += fee
				}
				txs = append(txs, tx)
				continue
			}
			gas := []int64{30_000, 60_000, 100_000, 100_000, 100_001}[rng.Intn(5)]
			tx := c.tx([]int64{5000, 20_000, 60_000, 100_000}[rng.Intn(4)], gas, nil)
			ok = ok && gas <= 100_000
			o += tx.GasPrice*tx.GasUsage + reserve
			held = append(held, tx.Hash)
			txs = append(txs, tx)
		}
		if !ok || o > limit || r > limit {
			c.refused("the model refuses it", txs...)
			refused++
		} else {
			c.Next(t, txs...)
			ordinary, rescue = o, r
			pending = append(pending[len(cancelled):], held...)
			accepted++
		}
		c.fees(ordinary, rescue)
	}
	t.Logf("%d blocks accepted, %d refused; %d ordinary, %d rescue", accepted, refused, ordinary, rescue)
	if accepted < 8 || refused < 8 {
		t.Fatal("the rounds are one-sided")
	}
}

// Sending and cancelling in turn: a cancellation of 0.0999 QWD is counted
// nowhere, so the transfer it cancels has to pay for it. All the sender loses
// stays within what is counted.
func TestSendAndCancelStaysWithinTheBudget(t *testing.T) {
	c := newPolicyChain(t, 1)
	c.Next(t)
	start := account.GetBalance(c.X.Addr.ByteValue)
	for round := 0; round < 5; round++ {
		var sends, cancels []transactionsDefinition.Transaction
		for i := 0; i < 10; i++ {
			sends = append(sends, c.tx(5000, 30_000, nil))
		}
		c.Next(t, sends...)
		for _, s := range sends {
			cancels = append(cancels, c.tx(1, 0, func(tx *transactionsDefinition.Transaction) {
				tx.TxData.Recipient, tx.TxData.Amount = c.X.Addr, 0
				tx.TxData.OptData = transactionsDefinition.CancellationOptData(s.Hash)
				tx.GasUsage = tx.GasUsageEstimate()
				tx.GasPrice = reserve / tx.GasUsage
			}))
		}
		c.Next(t, cancels...)
	}
	burned := start - account.GetBalance(c.X.Addr.ByteValue)
	acc := account.GetAccount(c.X.Addr.ByteValue, 0)
	if counted := acc.PolicyFees + acc.PolicyRescueFees; burned > counted || burned < counted*9/10 {
		t.Fatalf("burned %d, counted %d", burned, counted)
	}
}
