package blocks

import (
	"runtime"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
	"github.com/stretchr/testify/require"
)

// REV5-10, REV5-11: what block application does with the escrow and
// multisig pools grows with what is due in them, not with what they hold.
// A full pool of entries nothing in the block touches costs a block next to
// nothing, and an approval reads its own group, not the pool.

// allocatedBy is the heap bytes f allocates.
func allocatedBy(f func()) uint64 {
	runtime.GC()
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	f()
	runtime.ReadMemStats(&b)
	return b.TotalAlloc - a.TotalAlloc
}

// fullEscrowPool pools entries escrow transfers of senders accounts with a
// delay of 1000 blocks, pooled at rf12Height: none is due before
// rf12Height+1000.
func fullEscrowPool(tb testing.TB, entries, senders int) {
	tb.Helper()
	for i := 0; i < senders; i++ {
		account.SetAccountForTest(account.Account{Address: rf12Address(i).ByteValue, Balance: 1_000_000_000, TransactionDelay: 1000})
	}
	for i := 0; i < entries; i++ {
		tx := rf12Tx(rf12Address(i%senders), rf12Address(entries+i), 1, rf12Height, int64(i))
		if err := tx.CalcHashAndSet(); err != nil {
			tb.Fatal(err)
		}
		if !transactionsPool.PoolTxEscrow.AddTransaction(tx, tx.GetHash()) {
			tb.Fatal("could not pool an escrow entry")
		}
	}
}

func TestEscrowSettlementWithNothingDueAllocatesLittle(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	defer account.TakeWriterForTest()()
	withFreshHeldPools(t)
	account.ResetStateForTest()
	fullEscrowPool(t, int(common.MaxTransactionInPool), 100)

	require.NoError(t, ProcessTransactionsEscrow(rf12Height+1, 0, nil))
	got := allocatedBy(func() { require.NoError(t, ProcessTransactionsEscrow(rf12Height+2, 0, nil)) })
	require.Less(t, got, uint64(1<<20), "a block with nothing due allocated %d bytes over a full escrow pool", got)
	require.Equal(t, int(common.MaxTransactionInPool), transactionsPool.PoolTxEscrow.NumberOfTransactions())
}

// multisigBacklog pools, under an owner whose transfers need 3 of 3
// approvals, backlog transfers nobody approves and approved transfers with
// one approval each. It returns the approvals, not pooled.
func multisigBacklog(tb testing.TB, backlog, approved int, height int64) []transactionsDefinition.Transaction {
	tb.Helper()
	owner := rf12Address(0x9000)
	signers := [][common.AddressLength]byte{rf12Address(0x9001).ByteValue, rf12Address(0x9002).ByteValue, rf12Address(0x9003).ByteValue}
	account.SetAccountForTest(account.Account{Address: owner.ByteValue, Balance: 1_000_000_000, MultiSignNumber: 3, MultiSignAddresses: signers})
	pool := func(tx transactionsDefinition.Transaction) {
		if !transactionsPool.PoolTxMultiSign.AddTransaction(tx, transactionsPool.MultiSignPoolKeyFor(tx)) {
			tb.Fatal("could not pool a multisig entry")
		}
	}
	approvals := make([]transactionsDefinition.Transaction, 0, approved)
	for i := 0; i < backlog+approved; i++ {
		recipient := rf12Address(0xa0000 + i)
		main := rf12Tx(owner, recipient, 1, height-10, int64(i))
		if err := main.CalcHashAndSet(); err != nil {
			tb.Fatal(err)
		}
		pool(main)
		if i < backlog {
			continue
		}
		ap := rf12Tx(common.Address{ByteValue: signers[0]}, recipient, 0, height, int64(i))
		ap.TxParam.MultiSignTx = main.Hash
		if err := ap.CalcHashAndSet(); err != nil {
			tb.Fatal(err)
		}
		approvals = append(approvals, ap)
	}
	return approvals
}

func TestMultisigApprovalsDoNotScanTheBacklog(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	defer account.TakeWriterForTest()()
	withFreshHeldPools(t)
	account.ResetStateForTest()
	const approvals = 5000
	height := common.MaxTransactionInMultiSigPool + 1000
	aps := multisigBacklog(t, int(common.MaxTransactionInPool)-2*approvals, approvals, height)

	// Generous: an approval that reads only its group takes microseconds.
	const budget = 3 * time.Second
	start := time.Now()
	for i, ap := range aps {
		require.True(t, transactionsPool.PoolTxMultiSign.AddTransaction(ap, transactionsPool.MultiSignPoolKeyFor(ap)))
		require.NoError(t, ProcessTransactionsMultiSign(ap, height, nil))
		if took := time.Since(start); took > budget {
			t.Fatalf("%d of %d approvals against a %d-entry multisig pool took %v", i+1, approvals,
				transactionsPool.PoolTxMultiSign.NumberOfTransactions(), took)
		}
	}
	require.Equal(t, int(common.MaxTransactionInPool), transactionsPool.PoolTxMultiSign.NumberOfTransactions())
}

// The end-of-block expiry of absent owners' transfers, with nothing to
// expire, over a full multisig pool: transfers inside their window, then
// the same transfers past it, whose owner is stored (they leave with an
// approval).
func TestMultisigExpiryWithNothingDueAllocatesLittle(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	defer account.TakeWriterForTest()()
	withFreshHeldPools(t)
	account.ResetStateForTest()
	height := common.MaxTransactionInMultiSigPool + 1000
	multisigBacklog(t, int(common.MaxTransactionInPool), 0, height)

	for i, h := range []int64{height, height + common.MaxTransactionInMultiSigPool} {
		expireAbsentMultisigSenders(h)
		got := allocatedBy(func() { expireAbsentMultisigSenders(h + 1) })
		// Inside the window the walk copies nothing. Past it, with every
		// owner stored, it copies the hash and sender of each main
		// transaction (52 bytes; 2,605,272 B measured on a full pool) and
		// reads each distinct owner once. Still far under the 126,252,608 B
		// a copy of every transaction cost.
		bound := uint64(1 << 20)
		if i == 1 {
			bound = 3 << 20
		}
		require.Less(t, got, bound, "a block at %d expiring nothing allocated %d bytes over a full multisig pool", h+1, got)
		require.Equal(t, int(common.MaxTransactionInPool), transactionsPool.PoolTxMultiSign.NumberOfTransactions())
	}
}

// BenchmarkMultisigApprovalsAgainstBacklog: one op is 5,000 approvals
// processed against a multisig pool of 45,000 other entries.
func BenchmarkMultisigApprovalsAgainstBacklog(b *testing.B) {
	logger.InitLogger()
	defer logger.CloseLogger()
	defer account.TakeWriterForTest()()
	se, sm := transactionsPool.PoolTxEscrow, transactionsPool.PoolTxMultiSign
	defer func() { transactionsPool.PoolTxEscrow, transactionsPool.PoolTxMultiSign = se, sm }()
	transactionsPool.PoolTxMultiSign = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 2)
	account.ResetStateForTest()
	const approvals = 5000
	height := common.MaxTransactionInMultiSigPool + 1000
	aps := multisigBacklog(b, int(common.MaxTransactionInPool)-2*approvals, approvals, height)
	for _, ap := range aps {
		if !transactionsPool.PoolTxMultiSign.AddTransaction(ap, transactionsPool.MultiSignPoolKeyFor(ap)) {
			b.Fatal("could not pool an approval")
		}
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, ap := range aps {
			if err := ProcessTransactionsMultiSign(ap, height, nil); err != nil {
				b.Fatal(err)
			}
		}
	}
}
