package services

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
	"github.com/stretchr/testify/require"
)

// The life of an escrow account on real signed blocks: its policy, a transfer
// held and settled (across a restart and a rewind), a cancellation (across a
// rewind), and what such an account may not do.

type txn = transactionsDefinition.Transaction

const lifeDelay = int64(4)

var lifeNonce int64 = 5000

func lifeChain(t *testing.T) *wiredchain.Chain {
	logger.InitLogger()
	t.Cleanup(logger.CloseLogger)
	withTempDB(t)
	h, s := common.GetHeight(), common.IsSyncing.Load()
	t.Cleanup(func() { common.SetHeight(h); common.IsSyncing.Store(s) })
	return wiredchain.New(t)
}

func lifeTx(t *testing.T, c *wiredchain.Chain, k *wiredchain.Key, to common.Address, amount int64, data []byte, mod func(*txn)) txn {
	lifeNonce++
	x := txn{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.Addr, SendingTime: 1, Nonce: lifeNonce},
		TxData:  transactionsDefinition.TxData{Recipient: to, Amount: amount, OptData: data},
		Height:  c.Tip.GetHeader().Height, GasPrice: 1, GasUsage: 100000,
	}
	if mod != nil {
		mod(&x)
	}
	if g := x.MinGasUsage(); g > x.GasUsage {
		x.GasUsage = g
	}
	k.SignTx(t, &x)
	return x
}
func paid(t *testing.T) func(*txn) {
	return func(x *txn) {
		require.NoError(t, transactionsDefinition.ApplyHoldFee(x, common.HoldFee(lifeDelay)))
	}
}
func dest(b byte) common.Address { return common.Address{ByteValue: [20]byte{0: 0xE5, 19: b}} }
func bal(a common.Address) int64 { return account.GetAccount(a.ByteValue, common.GetHeight()).Balance }
func fee(t *testing.T, x txn) int64 {
	f, err := x.CalcFee()
	require.NoError(t, err)
	return f
}
func held(x txn) bool { return transactionsPool.PoolTxEscrow.HasTransaction(x.Hash.GetBytes()) }
func void(x txn) string {
	b, _ := database.MainDB.Get(append(common.VoidedTxDBPrefix[:], x.Hash.GetBytes()...))
	return common.VoidedReason(b)
}
func verifies(x txn) bool { return x.Verify(common.SigName(), common.SigName2(), false, false) }

// refused: the block carrying x is refused; the node resets to the tip.
func refused(t *testing.T, c *wiredchain.Chain, what string, x txn) error {
	t.Helper()
	keep := *c
	root, err := blocks.ComputeStateRoot()
	require.NoError(t, err)
	_, refusal := wiredchain.ApplyLive(t, c.Seal(t, c.Tip, x), c.Tip)
	require.Error(t, refusal, what)
	t.Logf("refused %-28s: %v", what, refusal)
	ResetAccountsAndBlocksSync(keep.Tip.GetHeader().Height)
	transactionsPool.PoolsTx.RemoveTransactionByHash(x.Hash.GetBytes())
	*c = keep
	after, err := blocks.ComputeStateRoot()
	require.NoError(t, err)
	require.Equal(t, root, after, what)
	return refusal
}

// maturePolicy puts the policy recorded at height p in force. The week it
// waits (RecoveryCommitMaturityBlocks, a consensus constant) is not sealed
// block by block: the end-of-block step itself is run for the last waiting
// block and the one before it.
func maturePolicy(t *testing.T, p int64) {
	t.Helper()
	defer account.TakeWriterForTest()()
	last := p + common.RecoveryCommitMaturityBlocks - 1
	require.Zero(t, account.PromoteDuePolicies(last-1), "in force too early")
	require.Equal(t, 1, account.PromoteDuePolicies(last))
}

// makeEscrow: X's policy transaction in a real block, pending at first, then
// in force.
func makeEscrow(t *testing.T, c *wiredchain.Chain) {
	t.Helper()
	pol := lifeTx(t, c, c.X, c.X.Addr, 0, nil, func(x *txn) { x.TxData.EscrowTransactionsDelay = lifeDelay })
	require.True(t, verifies(pol))
	p := c.Next(t, pol).GetHeader().Height
	a := account.GetAccount(c.X.Addr.ByteValue, p)
	require.Zero(t, a.TransactionDelay)
	require.Equal(t, lifeDelay, a.PendingTransactionDelay)
	plain := lifeTx(t, c, c.X, dest(1), 111, nil, nil)
	c.Next(t, plain)
	require.EqualValues(t, 111, bal(dest(1)), "a transfer under a pending policy settles at once")
	require.False(t, held(plain))
	maturePolicy(t, p)
	c.Next(t)
	a = account.GetAccount(c.X.Addr.ByteValue, common.GetHeight())
	require.Equal(t, lifeDelay, a.TransactionDelay)
	require.False(t, a.HasPendingPolicy())
}

func TestEscrowLifeHoldAndSettle(t *testing.T) {
	c := lifeChain(t)
	makeEscrow(t, c)
	refused(t, c, "no hold fee", lifeTx(t, c, c.X, dest(2), 500, nil, func(x *txn) { x.GasUsage = 0 }))
	b0 := bal(c.X.Addr)
	x := lifeTx(t, c, c.X, dest(2), 5000, nil, paid(t))
	i := c.Next(t, x).GetHeader().Height
	require.True(t, held(x))
	require.Equal(t, b0-fee(t, x), bal(c.X.Addr), "only the fee leaves at inclusion")
	for common.GetHeight() < i+lifeDelay-1 {
		c.Next(t)
		require.Zero(t, bal(dest(2)))
		require.True(t, held(x))
	}
	// restart with the transfer pending
	require.Equal(t, i+lifeDelay-1, restart(t))
	transactionsPool.PoolTxEscrow = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 1)
	require.False(t, held(x))
	require.NoError(t, transactionsPool.LoadEscrowPoolFromDB())
	require.True(t, held(x), "held transfer lost at restart")
	before := *c
	b := c.Next(t)
	require.Equal(t, i+lifeDelay, b.GetHeader().Height)
	require.EqualValues(t, 5000, bal(dest(2)))
	require.Equal(t, b0-fee(t, x)-5000, bal(c.X.Addr))
	require.False(t, held(x))
	root, _ := blocks.ComputeStateRoot()
	// rewind over the settlement and apply the same block again
	ResetAccountsAndBlocksSync(i + lifeDelay - 1)
	require.True(t, held(x), "rewind did not restore the held transfer")
	require.Zero(t, bal(dest(2)))
	_, err := wiredchain.ApplyLive(t, b, before.Tip)
	require.NoError(t, err)
	again, _ := blocks.ComputeStateRoot()
	require.Equal(t, root, again)
	c.Next(t)
	require.EqualValues(t, 5000, bal(dest(2)), "settled twice")
	wiredchain.RequireNativeInvariants(t)
}

func TestEscrowLifeCancel(t *testing.T) {
	c := lifeChain(t)
	func() {
		defer account.TakeWriterForTest()()
		a := account.GetAccount(c.Op.Addr.ByteValue, 0)
		a.SpareCommit = [20]byte{0x5B}
		account.SetAccountForTest(a)
	}()
	makeEscrow(t, c)
	b0 := bal(c.X.Addr)
	x := lifeTx(t, c, c.X, dest(3), 7000, nil, paid(t))
	late := lifeTx(t, c, c.X, dest(4), 8000, nil, paid(t))
	i := c.Next(t, x, late).GetHeader().Height
	cancel := func(k *wiredchain.Key, target txn) txn {
		return lifeTx(t, c, k, k.Addr, 0, transactionsDefinition.CancellationOptData(target.Hash), nil)
	}
	refused(t, c, "stranger cancels", cancel(c.Op, x))
	k := cancel(c.X, x)
	cb := c.Next(t, k)
	require.False(t, held(x))
	require.True(t, held(late))
	require.Equal(t, "cancelled", void(x))
	refused(t, c, "cancelled twice", cancel(c.X, x))
	// rewind over the cancellation: the transfer is held again, its void gone
	ResetAccountsAndBlocksSync(i)
	require.True(t, held(x))
	require.Empty(t, void(x))
	c.Repool(t, cb)
	// the parent of cb
	parent, err := blocks.LoadBlock(i)
	require.NoError(t, err)
	_, err = wiredchain.ApplyLive(t, cb, parent)
	require.NoError(t, err)
	require.False(t, held(x))
	require.Equal(t, "cancelled", void(x))
	for common.GetHeight() < i+lifeDelay-1 {
		c.Next(t)
	}
	refused(t, c, "cancel at maturity height", cancel(c.X, late))
	c.Next(t)
	c.Next(t)
	require.Zero(t, bal(dest(3)), "a cancelled transfer paid out")
	require.EqualValues(t, 8000, bal(dest(4)))
	require.Equal(t, b0-fee(t, x)-fee(t, late)-fee(t, k)-8000, bal(c.X.Addr))
	wiredchain.RequireNativeInvariants(t)
}

func TestEscrowLifeRestrictions(t *testing.T) {
	c := lifeChain(t)
	mkLock := func() txn {
		return lifeTx(t, c, c.X, dest(5), common.MinStakingUser, nil, func(x *txn) {
			x.TxData.LockedAmount, x.TxData.ReleasePerBlock = common.MinStakingUser, common.MinStakingUser
			x.TxData.DelegatedAccountForLocking = common.GetDelegatedAccountAddress(1)
			paid(t)(x)
		})
	}
	c.Next(t, mkLock()) // control: the same lock is valid before the policy
	makeEscrow(t, c)
	pol := lifeTx(t, c, c.X, c.X.Addr, 0, nil, func(x *txn) { x.TxData.EscrowTransactionsDelay = 1; paid(t)(x) })
	t.Logf("shorter delay over policy in force: Verify=%v", verifies(pol))
	require.False(t, verifies(pol), "delay of an escrow account can be shortened")
	require.Error(t, blocks.PolicyChangeRefusal(pol))
	refused(t, c, "shorter delay", pol)
	lock := mkLock()
	require.True(t, verifies(lock))
	t.Logf("LockRefusal: %v", blocks.LockRefusal(lock))
	refused(t, c, "lock from escrow", lock)
	dep, _ := c.Deploy(t, wiredchain.StorageInit([2]byte{1, 1}))
	refused(t, c, "deploy from escrow", dep)

	// two held transfers, each affordable at inclusion, together not at settlement
	b := bal(c.X.Addr)
	x1 := lifeTx(t, c, c.X, dest(6), b/10*6, nil, paid(t))
	i := c.Next(t, x1).GetHeader().Height
	x2 := lifeTx(t, c, c.X, dest(7), b/10*6, nil, paid(t))
	if _, err := wiredchain.ApplyLive(t, c.Seal(t, c.Tip, x2), c.Tip); err != nil {
		t.Fatalf("the second transfer, affordable at inclusion, was refused: %v", err)
	}
	bl, err := blocks.LoadBlock(i + 1)
	require.NoError(t, err)
	c.Tip = bl
	for common.GetHeight() < i+lifeDelay+2 {
		c.Next(t)
	}
	require.Equal(t, "expired", void(x2))
	t.Logf("overspend: first got %d, second got %d, second held=%v void=%q sender=%d", bal(dest(6)), bal(dest(7)), held(x2), void(x2), bal(c.X.Addr))
	require.Equal(t, b/10*6, bal(dest(6)))
	require.Zero(t, bal(dest(7)))
	require.False(t, held(x2))
	require.GreaterOrEqual(t, bal(c.X.Addr), int64(0))
	wiredchain.RequireNativeInvariants(t)
}
