package services

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
	"github.com/stretchr/testify/require"
)

// The life of a multisig account on real signed blocks: its 2-of-3 policy,
// a transfer whose approvals arrive in different blocks (across a restart and
// a rewind), the approvals that are refused, the approval window, and what
// such an account may not do. Every approval in one block is
// rf1_multisig_settle_once_test.go.

// multisigChain is the wired chain with X a 2-of-3 multisig account, made one
// by its own policy transaction, and three funded signers.
func multisigChain(t *testing.T) (*wiredchain.Chain, [3]*wiredchain.Key) {
	t.Helper()
	c := lifeChain(t)
	var signers [3]*wiredchain.Key
	func() {
		defer account.TakeWriterForTest()()
		x := account.GetAccount(c.X.Addr.ByteValue, 0)
		for i := range signers {
			signers[i] = wiredchain.NewKey(t)
			x.Balance -= msSignerFunds // the supply stays the chain's
			account.SetAccountForTest(account.Account{Address: signers[i].Addr.ByteValue, Balance: msSignerFunds,
				SpareCommit: [common.AddressLength]byte{0x5A, 0x5C, byte(i)}})
		}
		account.SetAccountForTest(x)
		op := account.GetAccount(c.Op.Addr.ByteValue, 0)
		op.SpareCommit = [common.AddressLength]byte{0x5B}
		account.SetAccountForTest(op)
	}()
	policy := func(number uint8, of ...*wiredchain.Key) txn {
		return lifeTx(t, c, c.X, c.X.Addr, 0, nil, func(x *txn) {
			x.TxData.MultiSignNumber = number
			for _, k := range of {
				x.TxData.MultiSignAddresses = append(x.TxData.MultiSignAddresses, k.Addr.ByteValue)
			}
		})
	}
	require.False(t, verifies(policy(3, signers[0], signers[1])), "3 approvals of 2 signers")
	require.False(t, verifies(policy(2, signers[0], signers[0], signers[1])), "a signer named twice")
	pol := policy(2, signers[0], signers[1], signers[2])
	require.True(t, verifies(pol))
	p := c.Next(t, pol).GetHeader().Height
	require.Zero(t, account.GetAccount(c.X.Addr.ByteValue, p).MultiSignNumber)
	plain := lifeTx(t, c, c.X, dest(0x11), 111, nil, nil)
	c.Next(t, plain)
	require.EqualValues(t, 111, bal(dest(0x11)), "a transfer under a pending policy settles at once")
	maturePolicy(t, p)
	c.Next(t)
	acc := account.GetAccount(c.X.Addr.ByteValue, common.GetHeight())
	require.EqualValues(t, 2, acc.MultiSignNumber)
	require.Len(t, acc.MultiSignAddresses, 3)
	return c, signers
}

// msHold pays the hold fee X owes for a multisig transaction.
func msHold(t *testing.T, c *wiredchain.Chain) func(*txn) {
	return func(x *txn) {
		acc := account.GetAccount(c.X.Addr.ByteValue, common.GetHeight())
		require.NoError(t, transactionsDefinition.ApplyHoldFee(x, transactionsDefinition.RequiredHoldFee(*x, acc)))
	}
}

func approve(t *testing.T, c *wiredchain.Chain, k *wiredchain.Key, main txn) txn {
	t.Helper()
	return lifeTx(t, c, k, main.TxData.Recipient, 0, nil, func(x *txn) { x.TxParam.MultiSignTx = main.Hash })
}

// msRefund is the hold fee returned after elapsed blocks in the pool (three
// signers: four slots).
func msRefund(elapsed int64) int64 {
	return 4 * (common.HoldFee(common.MaxTransactionInMultiSigPool) - common.HoldFee(elapsed))
}

func TestMultiSigLifeApprovalsAcrossBlocks(t *testing.T) {
	c, s := multisigChain(t)
	require.ErrorContains(t, refused(t, c, "no hold fee", lifeTx(t, c, c.X, dest(0x12), 5000, nil, nil)), "for holding")

	x0 := bal(c.X.Addr)
	main := lifeTx(t, c, c.X, dest(0x12), 5000, nil, msHold(t, c))
	i := c.Next(t, main).GetHeader().Height
	require.True(t, msPooled(t, main.Hash))
	require.Equal(t, x0-fee(t, main), bal(c.X.Addr), "only the fee leaves at inclusion")

	// The approvals that count for nothing are refused in the block.
	require.ErrorContains(t, refused(t, c, "approval by a stranger", approve(t, c, c.Op, main)), "no signer of")
	require.ErrorContains(t, refused(t, c, "approval by the owner", approve(t, c, c.X, main)), "no signer of")
	require.ErrorContains(t, refused(t, c, "approval of nothing", lifeTx(t, c, s[0], dest(0x12), 0, nil, func(x *txn) {
		x.TxParam.MultiSignTx = common.GetHashFromBytes(append(append([]byte{}, main.Hash.GetBytes()[:31]...), main.Hash.GetBytes()[31]^1))
	})), "names no pending multisig transaction")
	require.ErrorContains(t, refused(t, c, "approval, other recipient", lifeTx(t, c, s[0], dest(0x13), 0, nil, func(x *txn) {
		x.TxParam.MultiSignTx = main.Hash
	})), "names another recipient")
	refused(t, c, "approval with an amount", lifeTx(t, c, s[0], dest(0x12), 1, nil, func(x *txn) { x.TxParam.MultiSignTx = main.Hash }))
	refused(t, c, "cancellation of a multisig", lifeTx(t, c, c.X, c.X.Addr, 0, transactionsDefinition.CancellationOptData(main.Hash), nil))

	a1 := approve(t, c, s[0], main)
	b1 := c.Next(t, a1)
	require.True(t, msPooled(t, main.Hash))
	require.True(t, msPooled(t, a1.Hash))
	require.Zero(t, bal(dest(0x12)), "one approval of two moved the coins")
	require.ErrorContains(t, refused(t, c, "second approval, same signer", approve(t, c, s[0], main)), "already approved")
	c.Next(t)
	require.Zero(t, bal(dest(0x12)))

	// A restart with one approval in.
	tip := common.GetHeight()
	require.Equal(t, tip, restart(t))
	transactionsPool.PoolTxMultiSign = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 2)
	require.NoError(t, transactionsPool.LoadMultiSignPoolFromDB())
	require.True(t, msPooled(t, main.Hash), "the restart lost the transfer")
	require.True(t, msPooled(t, a1.Hash), "the restart lost the approval")

	a2 := approve(t, c, s[2], main)
	b3 := c.Next(t, a2)
	settled := func(ctx string) {
		t.Helper()
		require.EqualValues(t, 5000, bal(dest(0x12)), ctx)
		require.Equal(t, x0-fee(t, main)-5000+msRefund(3), bal(c.X.Addr), ctx)
		for _, x := range []txn{main, a1, a2} {
			require.False(t, msPooled(t, x.Hash), ctx)
			require.Empty(t, void(x), ctx)
		}
		for n, k := range map[int]txn{0: a1, 2: a2} {
			require.Equal(t, msSignerFunds-fee(t, k), bal(s[n].Addr), "%s: signer %d", ctx, n)
		}
	}
	settled("second approval")
	require.Equal(t, i+3, common.GetHeight())
	require.ErrorContains(t, refused(t, c, "approval after settlement", approve(t, c, s[1], main)), "names no pending multisig transaction")

	// Rewind over the settlement and the first approval, then the same blocks.
	root := wiredchain.StateRootAt(t, i+3)
	b2, err := blocks.LoadBlock(i + 2)
	require.NoError(t, err)
	parent, err := blocks.LoadBlock(i)
	require.NoError(t, err)
	require.True(t, ResetAccountsAndBlocksSync(i))
	require.True(t, msPooled(t, main.Hash))
	require.False(t, msPooled(t, a1.Hash), "an approval of a removed block still counts")
	require.False(t, msPooled(t, a2.Hash))
	require.Zero(t, bal(dest(0x12)))
	require.Equal(t, x0-fee(t, main), bal(c.X.Addr))
	c.Repool(t, b1, b3)
	for _, bl := range []blocks.Block{b1, b2, b3} {
		parent, err = wiredchain.ApplyLive(t, bl, parent)
		require.NoError(t, err)
	}
	settled("re-applied")
	require.Equal(t, root, wiredchain.StateRootAt(t, i+3))
	c.Next(t)
	settled("one block later")
	wiredchain.RequireNativeInvariants(t)
}

// The approval window: a completing approval in its last block settles, one a
// block later finds the transfer expired - the group is voided, the coins
// stay, the hold fee is spent.
func TestMultiSigLifeApprovalWindow(t *testing.T) {
	saved := common.MaxTransactionInMultiSigPool
	common.MaxTransactionInMultiSigPool = 3 // a genesis parameter
	t.Cleanup(func() { common.MaxTransactionInMultiSigPool = saved })
	c, s := multisigChain(t)
	x0 := bal(c.X.Addr)
	inTime := lifeTx(t, c, c.X, dest(0x14), 6000, nil, msHold(t, c))
	late := lifeTx(t, c, c.X, dest(0x15), 7000, nil, msHold(t, c))
	i := c.Next(t, inTime, late).GetHeader().Height
	a1, l1 := approve(t, c, s[0], inTime), approve(t, c, s[0], late)
	c.Next(t, a1, l1)
	c.Next(t)
	c.Next(t, approve(t, c, s[1], inTime))
	require.Equal(t, i+3, common.GetHeight())
	require.EqualValues(t, 6000, bal(dest(0x14)), "the last block of the window")
	require.True(t, msPooled(t, late.Hash))

	l2 := approve(t, c, s[1], late)
	c.Next(t, l2)
	require.Zero(t, bal(dest(0x15)), "an expired transfer paid out")
	for _, x := range []txn{late, l1, l2} {
		require.False(t, msPooled(t, x.Hash))
		require.Equal(t, "expired", void(x))
	}
	require.Equal(t, x0-fee(t, inTime)-fee(t, late)-6000+msRefund(3), bal(c.X.Addr))
	refused(t, c, "approval after expiry", approve(t, c, s[2], late))

	// A rewind over the expiry brings the group back without its void records.
	require.True(t, ResetAccountsAndBlocksSync(i+3))
	require.True(t, msPooled(t, late.Hash))
	require.True(t, msPooled(t, l1.Hash))
	require.Empty(t, void(late))
	wiredchain.RequireNativeInvariants(t)
}

func TestMultiSigLifeRestrictions(t *testing.T) {
	c, s := multisigChain(t)
	pol := lifeTx(t, c, c.X, c.X.Addr, 0, nil, func(x *txn) {
		x.TxData.MultiSignNumber, x.TxData.MultiSignAddresses = 1, [][common.AddressLength]byte{c.X.Addr.ByteValue}
		msHold(t, c)(x)
	})
	require.False(t, verifies(pol), "a multisig account can lower its own threshold")
	refused(t, c, "policy over one in force", pol)
	lock := lifeTx(t, c, c.X, dest(0x16), common.MinStakingUser, nil, func(x *txn) {
		x.TxData.LockedAmount, x.TxData.ReleasePerBlock = common.MinStakingUser, common.MinStakingUser
		x.TxData.DelegatedAccountForLocking = common.GetDelegatedAccountAddress(1)
	})
	require.ErrorIs(t, blocks.LockRefusal(lock), blocks.ErrLockFromRestrictedAccount)
	refused(t, c, "lock from multisig", lock)
	dep := lifeTx(t, c, c.X, common.EmptyAddress(), 0, wiredchain.StorageInit([2]byte{1, 1}), msHold(t, c))
	require.ErrorContains(t, refused(t, c, "deploy from multisig", dep), "cannot deploy smart contracts")

	// Two transfers, each affordable at inclusion, not both at settlement:
	// the second is void, its unused hold fee returned, the block valid.
	part := bal(c.X.Addr) / 10 * 6
	m1 := lifeTx(t, c, c.X, dest(0x17), part, nil, msHold(t, c))
	c.Next(t, m1)
	m2 := lifeTx(t, c, c.X, dest(0x18), part, nil, msHold(t, c))
	c.Next(t, m2)
	c.Next(t, approve(t, c, s[0], m1), approve(t, c, s[1], m1))
	require.Equal(t, part, bal(dest(0x17)))
	x0 := bal(c.X.Addr)
	c.Next(t, approve(t, c, s[1], m2), approve(t, c, s[2], m2))
	require.Zero(t, bal(dest(0x18)))
	require.Equal(t, x0+msRefund(2), bal(c.X.Addr))
	require.False(t, msPooled(t, m2.Hash))
	require.Equal(t, "expired", void(m2))
	wiredchain.RequireNativeInvariants(t)
}
