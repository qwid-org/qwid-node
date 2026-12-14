package services

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
	"github.com/stretchr/testify/require"
)

// RF-1, RF-13 (protocol 3F-4), on the live block path: a multisig
// transaction settles once and its whole group - the transaction and every
// approval naming it - leaves the multisig pool then, through the
// pending-pool journal. A further approval finds nothing pending: its fee is
// paid and it does nothing. Before, the transaction was reloaded from the
// archive (TT) and settled again on the approvals left in the pool.

const (
	msAmount      = int64(7_000_000)
	msSignerFunds = int64(10_000_000_000)
)

var msRecipient = common.Address{ByteValue: [common.AddressLength]byte{0: 0x4D, 19: 0x51}}

type msFixture struct {
	c       *wiredchain.Chain
	signers [3]*wiredchain.Key
	main    transactionsDefinition.Transaction
	owner   account.Account // X's account when the transaction was made
	held    int64           // the height the transaction was included and held at
}

// msWired is the wired chain with X a 2-of-3 multisig account (signers
// funded, each with a spare commitment) and X's transfer of msAmount to
// msRecipient included live in the next block: pending in the multisig pool.
func msWired(t *testing.T) *msFixture {
	t.Helper()
	logger.InitLogger()
	t.Cleanup(logger.CloseLogger)
	withTempDB(t)
	savedHeight, savedSyncing := common.GetHeight(), common.IsSyncing.Load()
	t.Cleanup(func() {
		common.SetHeight(savedHeight)
		common.IsSyncing.Store(savedSyncing)
	})
	f := &msFixture{c: wiredchain.New(t)}
	func() {
		defer account.TakeWriterForTest()()
		acc := account.GetAccount(f.c.X.Addr.ByteValue, 0)
		acc.MultiSignNumber = 2
		for i := range f.signers {
			f.signers[i] = wiredchain.NewKey(t)
			acc.MultiSignAddresses = append(acc.MultiSignAddresses, f.signers[i].Addr.ByteValue)
			// Paid out of X's balance: the supply stays the chain's.
			acc.Balance -= msSignerFunds
			account.SetAccountForTest(account.Account{Address: f.signers[i].Addr.ByteValue, Balance: msSignerFunds,
				SpareCommit: [common.AddressLength]byte{0x5A, 0x5B, byte(i)}})
		}
		account.SetAccountForTest(acc)
		f.owner = acc
	}()
	f.main = msTx(t, f.c.X, f.c.Tip.GetHeader().Height, 9_001, msRecipient, msAmount, common.Hash{})
	if err := transactionsDefinition.ApplyHoldFee(&f.main, transactionsDefinition.RequiredHoldFee(f.main, f.owner)); err != nil {
		t.Fatal(err)
	}
	f.c.X.SignTx(t, &f.main)
	f.held = f.c.Next(t, f.main).GetHeader().Height
	require.True(t, msPooled(t, f.main.Hash), "setup: the multisig transaction is not pending")
	return f
}

// msTx is k's transaction to `to` at height, naming named (zero: none).
func msTx(t *testing.T, k *wiredchain.Key, height, nonce int64, to common.Address, amount int64, named common.Hash) transactionsDefinition.Transaction {
	t.Helper()
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.Addr, SendingTime: 1, Nonce: nonce, MultiSignTx: named},
		TxData:  transactionsDefinition.TxData{Recipient: to, Amount: amount},
		Height:  height, GasPrice: 1,
	}
	tx.GasUsage = tx.MinGasUsage()
	k.SignTx(t, &tx)
	return tx
}

// approvals are the three signers' approvals of the transaction, at the tip.
func (f *msFixture) approvals(t *testing.T) []transactionsDefinition.Transaction {
	t.Helper()
	out := make([]transactionsDefinition.Transaction, len(f.signers))
	for i, s := range f.signers {
		out[i] = msTx(t, s, f.c.Tip.GetHeader().Height, int64(100+i), msRecipient, 0, f.main.Hash)
	}
	return out
}

// msPooled: in the multisig pool, in memory and in the database alike.
func msPooled(t *testing.T, h common.Hash) bool {
	t.Helper()
	mem := transactionsPool.PoolTxMultiSign.HasTransaction(h.GetBytes())
	db, err := database.MainDB.IsKey(append(append([]byte{}, common.MultiSignPoolDBPrefix[:]...), h.GetBytes()...))
	require.NoError(t, err)
	require.Equal(t, mem, db, "%x: pooled in memory and in the database differ", h.GetBytes()[:8])
	return mem
}

func msVoid(t *testing.T, h common.Hash) []byte {
	t.Helper()
	v, _, err := database.MainDB.GetOptional(append(append([]byte{}, common.VoidedTxDBPrefix[:]...), h.GetBytes()...))
	require.NoError(t, err)
	return v
}

func msBalance(a common.Address) int64 { return account.GetAccount(a.ByteValue, 0).Balance }

// settledOnce: X paid msAmount once and got its unused hold back once,
// msRecipient received msAmount once, and nothing of the group is pending.
func (f *msFixture) settledOnce(t *testing.T, x0, r0, height int64, approvals []transactionsDefinition.Transaction, ctx string) {
	t.Helper()
	refund := transactionsDefinition.MultiSigHoldSlots(f.owner) *
		(common.HoldFee(common.MaxTransactionInMultiSigPool) - common.HoldFee(height-f.held))
	require.Positive(t, refund, ctx)
	require.Equal(t, x0-msAmount+refund, msBalance(f.c.X.Addr), "%s: X's balance (one debit, one hold refund)", ctx)
	require.Equal(t, r0+msAmount, msBalance(msRecipient), "%s: the recipient's balance (one credit)", ctx)
	require.False(t, msPooled(t, f.main.Hash), "%s: the settled transaction is pending", ctx)
	for i, ap := range approvals {
		require.False(t, msPooled(t, ap.Hash), "%s: approval %d is still in the multisig pool", ctx, i+1)
	}
	require.Empty(t, msVoid(t, f.main.Hash), "%s: the settled transaction carries a void record", ctx)
}

// 2-of-3 with all three approvals in one block: one debit, one credit, one
// hold refund; the third approval pays its fee and does nothing.
func TestMultiSigSettlesOnceWithEveryApprovalInOneBlock(t *testing.T) {
	f := msWired(t)
	x0, r0 := msBalance(f.c.X.Addr), msBalance(msRecipient)
	approvals := f.approvals(t)
	s0 := msBalance(f.signers[2].Addr)
	bl := f.c.Next(t, approvals...)
	f.settledOnce(t, x0, r0, bl.GetHeader().Height, approvals, "one block")
	fee, err := approvals[2].CalcFee()
	require.NoError(t, err)
	require.Equal(t, s0-fee, msBalance(f.signers[2].Addr), "a signer paid other than its approval's fee")
}

// The same with a restart between the transaction's block and the
// approvals' block: the multisig pool comes back from the database.
func TestMultiSigSettlesOnceAcrossARestart(t *testing.T) {
	f := msWired(t)
	p := f.c.Tip.GetHeader().Height
	require.Equal(t, p, restart(t))
	saved := transactionsPool.PoolTxMultiSign
	transactionsPool.PoolTxMultiSign = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 2)
	t.Cleanup(func() { transactionsPool.PoolTxMultiSign = saved })
	require.NoError(t, transactionsPool.LoadMultiSignPoolFromDB())
	require.True(t, msPooled(t, f.main.Hash), "the restart lost the pending transaction")

	x0, r0 := msBalance(f.c.X.Addr), msBalance(msRecipient)
	approvals := f.approvals(t)
	bl := f.c.Next(t, approvals...)
	f.settledOnce(t, x0, r0, bl.GetHeader().Height, approvals, "after a restart")
}

// A rewind across the settling block brings the group back (the journal),
// and the block applied again reaches the balances, pool, void records and
// state root of a node that never rewound.
func TestMultiSigSettlementRewindAndReapply(t *testing.T) {
	f := msWired(t)
	parent := f.c.Tip
	p := parent.GetHeader().Height
	x0, r0 := msBalance(f.c.X.Addr), msBalance(msRecipient)
	approvals := f.approvals(t)
	bl := f.c.Next(t, approvals...)
	f.settledOnce(t, x0, r0, bl.GetHeader().Height, approvals, "before the rewind")
	wantRoot := wiredchain.StateRootAt(t, p+1)
	wantDump := wiredchain.StateDump(t)
	wantVoid := map[common.Hash][]byte{}
	for _, tx := range append([]transactionsDefinition.Transaction{f.main}, approvals...) {
		wantVoid[tx.Hash] = msVoid(t, tx.Hash)
	}

	require.True(t, ResetAccountsAndBlocksSync(p))
	require.Equal(t, p, common.GetHeight())
	require.True(t, msPooled(t, f.main.Hash), "the rewind did not bring the transaction back")
	for i, ap := range approvals {
		require.False(t, msPooled(t, ap.Hash), "approval %d is pooled at the parent", i+1)
		require.Empty(t, msVoid(t, ap.Hash), "approval %d keeps a void record at the parent", i+1)
	}
	require.Equal(t, x0, msBalance(f.c.X.Addr))
	require.Equal(t, r0, msBalance(msRecipient))

	f.c.Repool(t, bl)
	applied, err := wiredchain.ApplyLive(t, bl, parent)
	require.NoError(t, err)
	f.c.Tip = applied
	f.settledOnce(t, x0, r0, bl.GetHeader().Height, approvals, "re-applied")
	require.Equal(t, wantRoot, wiredchain.StateRootAt(t, p+1), "the state root after re-application")
	wiredchain.RequireSameStateDump(t, wantDump, wiredchain.StateDump(t), "re-applied")
	for h, v := range wantVoid {
		require.Equal(t, v, msVoid(t, h), "void record of %x", h.GetBytes()[:8])
	}
}
