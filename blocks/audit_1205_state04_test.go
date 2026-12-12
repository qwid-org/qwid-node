package blocks

import (
	"bytes"
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// AUD5-STATE-04: escrow settlement order is consensus. A continuous node
// builds the escrow pool in block-application order, a restarted node in
// DB-key order (LoadEscrowPoolFromDB), and the pool hands out its entries in
// heap-array order, which depends on insertion order. When the batch holds an
// entry that cannot be paid, the order decides which entries settle, so the
// two nodes reached different state roots on the same chain: a permanent
// split. Settlement now runs in an order taken from chain data only (the
// transaction's Height, then its hash), and a failed entry is skipped instead
// of ending the batch.

// state04Pair returns two escrow transfers of one sender to two recipients,
// equal heights (so they mature together and the heap cannot tell them
// apart), ordered so that the first has the smaller hash.
func state04Pair(t *testing.T, sender common.Address, amount int64) (lo, hi transactionsDefinition.Transaction) {
	t.Helper()
	a := transferTx(t, sender, testAddress(41), amount, common.EmptyHash(), 41)
	b := transferTx(t, sender, testAddress(42), amount, common.EmptyHash(), 42)
	if bytes.Compare(a.Hash.GetBytes(), b.Hash.GetBytes()) > 0 {
		a, b = b, a
	}
	return a, b
}

func state04Setup(t *testing.T) {
	t.Helper()
	resetConsensusState()
	transactionsPool.PoolTxEscrow = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 1)
}

// TestEscrowSettlementOrderIndependentOfInsertion: two co-maturing transfers
// of one escrow sender holding funds for one of them. Pooled in order A,B (a
// continuous node) and B,A (a reloaded node), they must settle the same way.
func TestEscrowSettlementOrderIndependentOfInsertion(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	withBalanceTestDB(t)

	sender := testAddress(40)
	const amount = int64(100_000_000)
	lo, hi := state04Pair(t, sender, amount)

	run := func(order ...transactionsDefinition.Transaction) []byte {
		defer account.TakeWriterForTest()()

		state04Setup(t)
		account.SetAccountForTest(account.Account{
			Address: sender.ByteValue, Balance: amount, TransactionDelay: 20,
		})
		for _, tx := range order {
			if !transactionsPool.AddEscrowTransaction(tx) {
				t.Fatalf("could not pool escrow transfer %x", tx.Hash.GetBytes()[:8])
			}
		}
		_ = ProcessTransactionsEscrow(120, 0, nil)
		return canonicalState()
	}

	continuous := run(lo, hi)
	settledContinuous := balanceOf(t, lo.TxData.Recipient)
	reloaded := run(hi, lo)
	settledReloaded := balanceOf(t, lo.TxData.Recipient)

	if !bytes.Equal(continuous, reloaded) {
		t.Fatalf("escrow settlement depends on pool insertion order: the transfer with the "+
			"smaller hash paid %d when pooled first and %d when pooled second - a restarted "+
			"node and a continuous node reach different state roots", settledContinuous, settledReloaded)
	}
	// Height ties, so the smaller hash settles first and takes the funds.
	if settledContinuous != amount {
		t.Errorf("the transfer first in height-then-hash order paid %d, want %d", settledContinuous, amount)
	}
}

// TestEscrowSettlementSkipsUnpayableAndContinues: the first due entry cannot
// be paid, the second can. The second settles in the same block.
func TestEscrowSettlementSkipsUnpayableAndContinues(t *testing.T) {
	defer account.TakeWriterForTest()()

	logger.InitLogger()
	defer logger.CloseLogger()
	withBalanceTestDB(t)
	state04Setup(t)

	poor, rich := testAddress(43), testAddress(44)
	const amount = int64(100_000_000)
	account.SetAccountForTest(account.Account{
		Address: poor.ByteValue, Balance: amount - 1, TransactionDelay: 20,
	})
	account.SetAccountForTest(account.Account{
		Address: rich.ByteValue, Balance: amount, TransactionDelay: 20,
	})
	// Equal heights, and the unpayable entry has the smaller hash: first in
	// height-then-hash order, and, pooled first at equal priority, first in
	// the heap array too.
	payable := transferTx(t, rich, testAddress(46), amount, common.EmptyHash(), 46)
	var unpayable transactionsDefinition.Transaction
	for marker := byte(47); ; marker++ {
		unpayable = transferTx(t, poor, testAddress(45), amount, common.EmptyHash(), marker)
		if bytes.Compare(unpayable.Hash.GetBytes(), payable.Hash.GetBytes()) < 0 {
			break
		}
	}
	for _, tx := range []transactionsDefinition.Transaction{unpayable, payable} {
		if !transactionsPool.AddEscrowTransaction(tx) {
			t.Fatalf("could not pool escrow transfer %x", tx.Hash.GetBytes()[:8])
		}
	}

	_ = ProcessTransactionsEscrow(120, 0, nil)

	if got := balanceOf(t, payable.TxData.Recipient); got != amount {
		t.Errorf("a payable transfer after an unpayable one did not settle: recipient = %d, want %d - "+
			"the unpayable entry ended the batch", got, amount)
	}
	if got := balanceOf(t, unpayable.TxData.Recipient); got != 0 {
		t.Errorf("the unpayable transfer paid %d", got)
	}
	// Today's outcome for a failed settlement is kept: the entry leaves the
	// escrow pool (RemoveBadTransactionByHash).
	if _, ok := transactionsPool.PoolTxEscrow.GetTransactionByHash(unpayable.Hash.GetBytes()); ok {
		t.Errorf("the unpayable transfer is still in the escrow pool")
	}
}

// TestEscrowSettlementOrderHeightBeforeHash (AUD5-FINAL, review Important 2):
// Height is the primary settlement key. Two co-maturing transfers of one
// escrow sender holding funds for one of them, where the EARLIER transfer has
// the LARGER hash: the earlier one settles, whatever the hash order says.
func TestEscrowSettlementOrderHeightBeforeHash(t *testing.T) {
	defer account.TakeWriterForTest()()

	logger.InitLogger()
	defer logger.CloseLogger()
	withBalanceTestDB(t)
	state04Setup(t)

	sender := testAddress(48)
	const amount = int64(100_000_000)
	account.SetAccountForTest(account.Account{
		Address: sender.ByteValue, Balance: amount, TransactionDelay: 20,
	})
	atHeight := func(recipient, marker byte, height int64) transactionsDefinition.Transaction {
		tx := transferTx(t, sender, testAddress(recipient), amount, common.EmptyHash(), marker)
		tx.Height = height
		if err := tx.CalcHashAndSet(); err != nil {
			t.Fatal(err)
		}
		return tx
	}
	later := atHeight(50, 50, 100)
	var earlier transactionsDefinition.Transaction
	for marker := byte(51); ; marker++ {
		earlier = atHeight(49, marker, 99)
		if bytes.Compare(earlier.Hash.GetBytes(), later.Hash.GetBytes()) > 0 {
			break
		}
	}
	// Both due at 120; the later one pooled first.
	for _, tx := range []transactionsDefinition.Transaction{later, earlier} {
		if !transactionsPool.AddEscrowTransaction(tx) {
			t.Fatalf("could not pool escrow transfer %x", tx.Hash.GetBytes()[:8])
		}
	}

	_ = ProcessTransactionsEscrow(120, 0, nil)

	if got := balanceOf(t, earlier.TxData.Recipient); got != amount {
		t.Errorf("the transfer of the earlier height (larger hash) paid %d, want %d: settlement did not order by Height first", got, amount)
	}
	if got := balanceOf(t, later.TxData.Recipient); got != 0 {
		t.Errorf("the transfer of the later height (smaller hash) paid %d, want 0", got)
	}
}

// Reading a canonical inclusion mark and recovering the persisted queue must
// preserve the outcome of a later escrow settlement.
func TestEscrowSettlementAfterInclusionCheck(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	withBalanceTestDB(t)
	defer account.TakeWriterForTest()()
	sender, recipient := testAddress(49), testAddress(50)
	const amount = int64(100_000_000)
	tx := transferTx(t, sender, recipient, amount, common.EmptyHash(), 49)
	run := func(check bool) []byte {
		state04Setup(t)
		account.SetAccountForTest(account.Account{Address: sender.ByteValue, Balance: amount, TransactionDelay: 20})
		if err := tx.StoreToDBPoolTx(common.TransactionDBPrefix[:]); err != nil {
			t.Fatal(err)
		}
		transactionsPool.MarkTxIncluded(tx.Hash.GetBytes(), 100)
		if !transactionsPool.AddEscrowTransaction(tx) {
			t.Fatal("enqueue escrow")
		}
		if check {
			if err := checkUnincluded(tx.Hash.GetBytes(), nil); err == nil {
				t.Fatal("missing inclusion mark")
			}
			transactionsPool.PoolTxEscrow = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 1)
			if err := transactionsPool.LoadEscrowPoolFromDB(); err != nil {
				t.Fatal(err)
			}
		}
		if err := ProcessTransactionsEscrow(120, 0, nil); err != nil {
			t.Fatal(err)
		}
		if got := balanceOf(t, recipient); got != amount {
			t.Fatalf("recipient balance %d, want %d", got, amount)
		}
		return canonicalState()
	}
	control := run(false)
	if !bytes.Equal(control, run(true)) {
		t.Fatal("escrow settlement differs after inclusion check and reload")
	}
}

func TestInvalidInclusionMarkIsLocalFault(t *testing.T) {
	withBalanceTestDB(t)
	h := common.EmptyHash()
	key := append(append([]byte{}, common.IncludedTxDBPrefix[:]...), h.GetBytes()...)
	if err := database.MainDB.Put(key, []byte{1}); err != nil {
		t.Fatal(err)
	}
	if err := checkUnincluded(h.GetBytes(), nil); !errors.Is(err, ErrLocalStorage) {
		t.Fatalf("invalid inclusion mark: got %v, want local storage fault", err)
	}
}
