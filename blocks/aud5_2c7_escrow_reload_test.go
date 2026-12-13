package blocks

import (
	"bytes"
	"math"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Stage 2C, Task 7 (spec section 2): the escrow and multisig pools are chain
// state. A node that restarts rebuilds them from the database
// (LoadEscrowPoolFromDB, LoadMultiSignPoolFromDB) without re-running the
// blocks; it must hold exactly what a node that ran on holds, and settle the
// next maturity block the same way.

// A second cancellation of one escrow transfer, in a later block than the
// first: the target is no longer pending. Application refuses it without any
// effect (no fee, the void marker of the first kept), the block check refuses
// a block carrying it, and the producer filter holds it back.
func TestSecondCancellationInALaterBlock(t *testing.T) {
	defer account.TakeWriterForTest()()

	k := registeredStageBKey(t)
	target, _ := escrowCancellationFixture(t, k)
	first := signedCancellation(t, k, target, 1)
	second := signedCancellation(t, k, target, 2)

	if err := ProcessTransaction(first, 100, 1); err != nil {
		t.Fatalf("the first cancellation failed: %v", err)
	}
	balance := balanceOf(t, k.addr)
	voidKey := append(append([]byte{}, common.VoidedTxDBPrefix[:]...), target.GetBytes()...)
	marker, err := database.MainDB.Get(voidKey)
	if err != nil || !bytes.Equal(marker, common.VoidedRecord(100, common.VoidedCancelled)) {
		t.Fatalf("the first cancellation left void marker %x (%v)", marker, err)
	}

	if err := ProcessTransaction(second, 101, 1); err == nil {
		t.Fatal("a second cancellation of a transfer already cancelled applied")
	}
	if got := balanceOf(t, k.addr); got != balance {
		t.Errorf("the refused second cancellation moved the balance: %d, want %d", got, balance)
	}
	if after, _ := database.MainDB.Get(voidKey); !bytes.Equal(after, marker) {
		t.Errorf("the refused second cancellation rewrote the void marker: %x, want %x", after, marker)
	}

	last := parentAt(t, 100)
	if _, _, err := CheckBlockTransfers(childOf(last, pooled(t, second)...), last, nil, true, NoAttestationSettlement(last)); err == nil {
		t.Fatal("a block carrying a cancellation of a transfer no longer pending passed the check")
	}
	if kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{second}, 101); len(kept) != 0 {
		t.Fatal("the producer filter kept a cancellation of a transfer no longer pending")
	}
}

// poolContents is every entry of an escrow (type 1) or multisig (type 2)
// pool, by hash, as its serialized body.
func poolContents(pool *transactionsPool.TransactionPool, multisigKeys []int64) map[[common.HashLength]byte][]byte {
	out := map[[common.HashLength]byte][]byte{}
	add := func(txs []transactionsDefinition.Transaction) {
		for _, tx := range txs {
			var h [common.HashLength]byte
			copy(h[:], tx.Hash.GetBytes())
			out[h] = tx.GetBytes()
		}
	}
	if multisigKeys == nil {
		add(pool.PeekTransactions(common.MaxTransactionInPool, math.MaxInt64))
		return out
	}
	for _, key := range multisigKeys {
		add(pool.PeekTransactions(common.MaxTransactionInPool, key))
	}
	return out
}

func samePool(a, b map[[common.HashLength]byte][]byte) bool {
	if len(a) != len(b) {
		return false
	}
	for h, body := range a {
		if !bytes.Equal(b[h], body) {
			return false
		}
	}
	return true
}

// heldTransfer is an escrow or multisig transfer signed at signedHeight and
// included in the block at includedAt: its signed original is stored where
// the block commit puts it (TT, and the block's IX mark: its block is on our
// chain, R2-COORD-01), then it is applied, which holds it with its Height
// reset to includedAt.
type heldTransfer struct {
	tx         transactionsDefinition.Transaction
	includedAt int64
}

func holdAll(t *testing.T, held []heldTransfer) {
	defer account.TakeWriterForTest()()

	t.Helper()
	for _, h := range held {
		if err := h.tx.StoreToDBPoolTx(common.TransactionDBPrefix[:]); err != nil {
			t.Fatal(err)
		}
		transactionsPool.MarkTxIncluded(h.tx.Hash.GetBytes(), h.includedAt)
		if err := ProcessTransaction(h.tx, h.includedAt, h.includedAt*10); err != nil {
			t.Fatalf("holding %x at %d: %v", h.tx.Hash.GetBytes()[:8], h.includedAt, err)
		}
	}
}

func signedAt(t *testing.T, tx transactionsDefinition.Transaction, height int64) transactionsDefinition.Transaction {
	t.Helper()
	tx.Height = height
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	return tx
}

// escrowRun is what one node sees: the pool once every transfer is held,
// then state and pool after each settlement height.
type escrowRun struct {
	held    map[[common.HashLength]byte][]byte
	states  [][]byte
	pools   []map[[common.HashLength]byte][]byte
	payouts []int64
	results []string // ProcessTransactionsEscrow's error per settlement, "" for none
}

// Escrow transfers of two senders at several heights, two of them sharing a
// height (order by hash) and one sender able to pay only two of its three
// co-maturing transfers, so the settlement order decides who is paid. A
// continuous node and one restarted after the holds must agree on the pool
// and on every settlement.
func TestEscrowPoolAfterRestartEqualsContinuousNode(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	const amount, delay = int64(100_000_000), int64(20)
	poor, rich := testAddress(70), testAddress(71)
	recipients := []common.Address{testAddress(72), testAddress(73), testAddress(74), testAddress(75), testAddress(76)}

	run := func(t *testing.T, restart bool) escrowRun {
		defer account.TakeWriterForTest()()

		withBalanceTestDB(t)
		resetConsensusState()
		held := []heldTransfer{
			{signedAt(t, transferTx(t, poor, recipients[0], amount, common.EmptyHash(), 70), 100), 101},
			{signedAt(t, transferTx(t, poor, recipients[1], amount, common.EmptyHash(), 71), 101), 103},
			{signedAt(t, transferTx(t, poor, recipients[2], amount, common.EmptyHash(), 72), 103), 103},
			{signedAt(t, transferTx(t, poor, recipients[3], amount, common.EmptyHash(), 73), 104), 105},
			{signedAt(t, transferTx(t, rich, recipients[4], amount, common.EmptyHash(), 74), 102), 103},
		}
		fees := int64(0)
		for _, h := range held[:4] {
			fees += feeOf(t, h.tx)
		}
		account.SetAccountForTest(account.Account{
			Address: poor.ByteValue, Balance: fees + 2*amount, TransactionDelay: delay,
		})
		account.SetAccountForTest(account.Account{
			Address: rich.ByteValue, Balance: 10 * amount, TransactionDelay: delay,
		})
		holdAll(t, held)
		if restart {
			// The record is not the authority for a main transfer's height.
			// One is stored at its signed height, another at a height neither
			// the signature nor the including block carried.
			if err := held[1].tx.StoreToDBPoolTx(common.EscrowPoolDBPrefix[:]); err != nil {
				t.Fatal(err)
			}
			other := held[0].tx
			other.Height = 1000
			if err := other.StoreToDBPoolTx(common.EscrowPoolDBPrefix[:]); err != nil {
				t.Fatal(err)
			}
			transactionsPool.PoolTxEscrow = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 1)
			if err := transactionsPool.LoadEscrowPoolFromDB(); err != nil {
				t.Fatal(err)
			}
			for _, h := range held {
				got, ok := transactionsPool.PoolTxEscrow.GetTransactionByHash(h.tx.Hash.GetBytes())
				if !ok || got.Height != h.includedAt {
					t.Fatalf("reloaded escrow height %d, want the inclusion height %d", got.Height, h.includedAt)
				}
			}
		}
		r := escrowRun{held: poolContents(transactionsPool.PoolTxEscrow, nil)}
		for _, height := range []int64{121, 123, 125} {
			res := ""
			if err := ProcessTransactionsEscrow(height, 0, nil); err != nil {
				res = err.Error()
			}
			r.results = append(r.results, res)
			r.states = append(r.states, canonicalState())
			r.pools = append(r.pools, poolContents(transactionsPool.PoolTxEscrow, nil))
		}
		for _, a := range recipients {
			r.payouts = append(r.payouts, balanceOf(t, a))
		}
		return r
	}

	var continuous, restarted escrowRun
	t.Run("continuous", func(t *testing.T) { continuous = run(t, false) })
	t.Run("restarted", func(t *testing.T) { restarted = run(t, true) })

	if len(continuous.held) != 5 {
		t.Fatalf("the continuous node holds %d escrow transfers, want 5", len(continuous.held))
	}
	if !samePool(continuous.held, restarted.held) {
		t.Fatalf("the escrow pool after a restart (%d entries) differs from the continuous node's (%d)",
			len(restarted.held), len(continuous.held))
	}
	for i, height := range []int64{121, 123, 125} {
		if continuous.results[i] != restarted.results[i] {
			t.Errorf("the escrow settlement at %d returned %q on the continuous node, %q on the restarted one",
				height, continuous.results[i], restarted.results[i])
		}
		if !bytes.Equal(continuous.states[i], restarted.states[i]) {
			t.Errorf("state after the escrow settlement at %d differs: continuous paid %v, restarted %v",
				height, continuous.payouts, restarted.payouts)
		}
		if !samePool(continuous.pools[i], restarted.pools[i]) {
			t.Errorf("escrow pool after %d differs between the continuous and the restarted node", height)
		}
	}
	// The poor sender pays two of its three transfers due at 123: the one
	// held first (height 101), then the smaller hash of the two held at 103.
	paid := 0
	for _, p := range continuous.payouts[:4] {
		if p == amount {
			paid++
		}
	}
	if paid != 2 || continuous.payouts[0] != amount || continuous.payouts[4] != amount {
		t.Errorf("payouts %v: want the first transfer, one of the two at height 103 and the rich sender's paid", continuous.payouts)
	}
}

// The multisig pool reloads through the same check: a main transaction held
// at inclusion (Height reset) and one approval before the restart; the second
// approval after it settles the transfer as on the continuous node.
func TestMultisigPoolAfterRestartEqualsContinuousNode(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	const amount = int64(100_000_000)
	owner, recipient := testAddress(80), testAddress(81)
	signerA, signerB := testAddress(82), testAddress(83)

	t.Run("approval record with a changed height", func(t *testing.T) {
		defer account.TakeWriterForTest()()
		withBalanceTestDB(t)
		resetConsensusState()
		transactionsPool.PoolTxMultiSign = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 2)
		account.SetAccountForTest(account.Account{
			Address: owner.ByteValue, Balance: 10 * amount, MultiSignNumber: 2,
			MultiSignAddresses: [][common.AddressLength]byte{signerA.ByteValue, signerB.ByteValue},
		})
		for _, s := range []common.Address{signerA, signerB} {
			account.SetAccountForTest(account.Account{Address: s.ByteValue, Balance: amount})
		}
		mainTx := signedAt(t, transferTx(t, owner, recipient, amount, common.EmptyHash(), 80), 99)
		approvalA := signedAt(t, transferTx(t, signerA, recipient, 0, mainTx.Hash, 82), 101)
		holdAll(t, []heldTransfer{{mainTx, 100}})
		if err := approvalA.StoreToDBPoolTx(common.TransactionDBPrefix[:]); err != nil {
			t.Fatal(err)
		}
		transactionsPool.MarkTxIncluded(approvalA.Hash.GetBytes(), 101)
		if err := ProcessTransaction(approvalA, 101, 1010); err != nil {
			t.Fatal(err)
		}
		altered := approvalA
		altered.Height = approvalA.Height + 1
		if err := altered.StoreToDBPoolTx(common.MultiSignPoolDBPrefix[:]); err != nil {
			t.Fatal(err)
		}
		transactionsPool.PoolTxMultiSign = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 2)
		if err := transactionsPool.LoadMultiSignPoolFromDB(); err != nil {
			t.Fatal(err)
		}
		if transactionsPool.PoolTxMultiSign.HasTransaction(approvalA.Hash.GetBytes()) {
			t.Fatal("an approval whose stored height is not its signed height was loaded")
		}
		rec := append(common.MultiSignPoolDBPrefix[:], approvalA.Hash.GetBytes()...)
		if _, found, err := database.MainDB.GetOptional(rec); err != nil || !found {
			t.Fatalf("the altered approval record was not kept (found %v, %v)", found, err)
		}
	})

	type msRun struct {
		held  map[[common.HashLength]byte][]byte
		state []byte
	}
	run := func(t *testing.T, restart bool) msRun {
		defer account.TakeWriterForTest()()

		withBalanceTestDB(t)
		resetConsensusState()
		transactionsPool.PoolTxMultiSign = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 2)
		account.SetAccountForTest(account.Account{
			Address: owner.ByteValue, Balance: 10 * amount, MultiSignNumber: 2,
			MultiSignAddresses: [][common.AddressLength]byte{signerA.ByteValue, signerB.ByteValue},
		})
		for _, s := range []common.Address{signerA, signerB} {
			account.SetAccountForTest(account.Account{Address: s.ByteValue, Balance: amount})
		}
		mainTx := signedAt(t, transferTx(t, owner, recipient, amount, common.EmptyHash(), 80), 99)
		approvalA := signedAt(t, transferTx(t, signerA, recipient, 0, mainTx.Hash, 82), 101)
		holdAll(t, []heldTransfer{{mainTx, 100}})
		if err := approvalA.StoreToDBPoolTx(common.TransactionDBPrefix[:]); err != nil {
			t.Fatal(err)
		}
		transactionsPool.MarkTxIncluded(approvalA.Hash.GetBytes(), 101)
		if err := ProcessTransaction(approvalA, 101, 1010); err != nil {
			t.Fatal(err)
		}
		if err := ProcessTransactionsMultiSign(approvalA, 101, nil); err != nil {
			t.Fatal(err)
		}
		key := []int64{common.GetInt64FromByte(transactionsPool.MultiSignPoolKeyFor(mainTx).GetBytes())}
		if restart {
			// This height expires the transfer at block 102. The block that
			// carried the main transfer does not.
			stored := mainTx
			stored.Height = 102 - common.MaxTransactionInMultiSigPool - 1
			if err := stored.StoreToDBPoolTx(common.MultiSignPoolDBPrefix[:]); err != nil {
				t.Fatal(err)
			}
			transactionsPool.PoolTxMultiSign = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 2)
			if err := transactionsPool.LoadMultiSignPoolFromDB(); err != nil {
				t.Fatal(err)
			}
			got, ok := transactionsPool.PoolTxMultiSign.GetTransactionByHash(mainTx.Hash.GetBytes())
			if !ok || got.Height != 100 {
				t.Fatalf("reloaded multisig main present=%v height=%d, want inclusion height 100", ok, got.Height)
			}
		}
		r := msRun{held: poolContents(transactionsPool.PoolTxMultiSign, key)}
		approvalB := signedAt(t, transferTx(t, signerB, recipient, 0, mainTx.Hash, 83), 102)
		if err := ProcessTransaction(approvalB, 102, 1020); err != nil {
			t.Fatal(err)
		}
		if err := ProcessTransactionsMultiSign(approvalB, 102, nil); err != nil {
			t.Fatal(err)
		}
		if got := balanceOf(t, recipient); got != amount {
			t.Errorf("restart=%v: the recipient holds %d after both approvals, want %d", restart, got, amount)
		}
		r.state = canonicalState()
		return r
	}

	var continuous, restarted msRun
	t.Run("continuous", func(t *testing.T) { continuous = run(t, false) })
	t.Run("restarted", func(t *testing.T) { restarted = run(t, true) })
	if len(continuous.held) != 2 {
		t.Fatalf("the continuous node's multisig pool holds %d entries for the transfer, want 2", len(continuous.held))
	}
	if !samePool(continuous.held, restarted.held) {
		t.Fatalf("the multisig pool after a restart (%d entries) differs from the continuous node's (%d)",
			len(restarted.held), len(continuous.held))
	}
	if !bytes.Equal(continuous.state, restarted.state) {
		t.Error("state after the settling approval differs between the continuous and the restarted node")
	}
}

func TestRewindCancellationMarkerMatchesRemovalHeight(t *testing.T) {
	defer account.TakeWriterForTest()()
	for _, older := range []bool{false, true} {
		k := registeredStageBKey(t)
		escrowCancellationFixture(t, k)
		held := transactionsDefinition.Transaction{TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.addr, Nonce: 8}, TxData: transactionsDefinition.TxData{Recipient: testAddress(9), Amount: 1}, Height: 95, GasPrice: 1, GasUsage: 100000}
		k.sign(t, &held)
		if !transactionsPool.AddEscrowTransaction(held) {
			t.Fatal("failed to hold signed transfer")
		}
		target := held.Hash
		tx := signedCancellation(t, k, target, 1)
		transactionsPool.BeginPendingPoolJournal(100)
		err := ProcessTransaction(tx, 100, 1)
		transactionsPool.EndPendingPoolJournal()
		if err != nil {
			t.Fatal(err)
		}
		key := append(append([]byte(nil), common.VoidedTxDBPrefix[:]...), target.GetBytes()...)
		if older {
			if err := database.MainDB.Put(key, common.VoidedRecord(99, common.VoidedCancelled)); err != nil {
				t.Fatal(err)
			}
		}
		transactionsPool.UndoPendingPoolsAbove(99)
		v, err := database.MainDB.Get(key)
		if older && (err != nil || !bytes.Equal(v, common.VoidedRecord(99, common.VoidedCancelled))) {
			t.Fatal("older marker lost")
		}
		if !older && len(v) != 0 {
			t.Fatal("rolled-back cancellation marker remained")
		}
	}
}
