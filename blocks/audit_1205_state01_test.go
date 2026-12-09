package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
	"github.com/qwid-org/qwid-node/wallet"
)

// Audit 2026-12-05 STATE-01 / COORD-01: an address reveal is verified against
// the parent, where its account is unopened. An opening registration of the
// same account applied before it, or a reveal of an account opened since it
// was pooled, makes the reveal fail when its block is applied. The producer
// filter leaves such reveals out; the block check is unchanged (a block
// ordered reveal first, registration second applies today).

// openingPair is an unopened identity-address account with a matured bind,
// its address reveal and its opening registration: the address's other key,
// the in-force partner, naming the revealed key as its partner, signed by
// itself.
func openingPair(t *testing.T) (addressOpening, transactionsDefinition.Transaction, transactionsDefinition.Transaction) {
	t.Helper()
	o := newAddressOpening(t)
	if !o.bind(t, o.old.pub, o.newKey.addr, common.RecoveryBindDelayBlocks) {
		t.Fatal("setup: bind not stored")
	}
	reveal := o.reveal(t, o.old, o.oldSignature(t, o.old), o.newKey)
	id := openingIdentity{k1: o.old, k2: o.partner, id: o.id}
	// Opened by the address's in-force key (stage 2C I-2): the retired key
	// signs only the reveal. A Falcon-512 key used to sign both, verified
	// under Falcon-padded-512 through the trimmed encoding stage 3E section 5
	// refuses. The partner key is a spare-slot key: the opening carries P only.
	reg := id.opening(t, o.partner, false, o.old.addr, nil, 31)
	return o, reveal, reg
}

func freshMainPool(t *testing.T, txs ...transactionsDefinition.Transaction) {
	t.Helper()
	saved := transactionsPool.PoolsTx
	t.Cleanup(func() { transactionsPool.PoolsTx = saved })
	transactionsPool.PoolsTx = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 0)
	for _, tx := range txs {
		if !transactionsPool.PoolsTx.AddTransaction(tx, tx.Hash) {
			t.Fatal("setup: not pooled")
		}
	}
}

func TestFilterDropsRevealWhenSenderRegistersInSameCandidate(t *testing.T) {
	_, reveal, reg := openingPair(t)
	freshMainPool(t, reveal, reg)
	height := common.GetHeight() + 1
	for _, order := range [][]transactionsDefinition.Transaction{{reg, reveal}, {reveal, reg}} {
		kept := FilterUnbuildableTransactions(order, height)
		if len(kept) != 1 || kept[0].Hash != reg.Hash {
			t.Fatalf("the producer filter kept %d transactions, want only the opening registration", len(kept))
		}
	}
	// Held back, not evicted: without the registration it may apply.
	if !transactionsPool.PoolsTx.TransactionExists(reveal.Hash.GetBytes()) {
		t.Fatal("the reveal was evicted; it is only unbuildable next to the registration")
	}
	if kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{reveal}, height); len(kept) != 1 {
		t.Fatal("an address reveal of an unopened account was left out on its own")
	}
}

func TestFilterDropsStaleAddressReveal(t *testing.T) {
	opened := map[string]func(t *testing.T, o addressOpening){
		"registered key": func(t *testing.T, o addressOpening) {
			registerKey(t, enclosed(t, o.partner, o.id, false))
		},
		"commitments": func(t *testing.T, o addressOpening) {
			acc := account.GetAccount(o.id.ByteValue, 0)
			acc.RecoveryCommit = o.next.ByteValue
			account.SetAccountForTest(acc)
		},
	}
	for name, open := range opened {
		t.Run(name, func(t *testing.T) {
			o, reveal, _ := openingPair(t)
			freshMainPool(t, reveal)
			open(t, o)
			if kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{reveal}, common.GetHeight()+1); len(kept) != 0 {
				t.Fatal("a reveal of an account opened since it was pooled was put in the candidate")
			}
			if transactionsPool.PoolsTx.TransactionExists(reveal.Hash.GetBytes()) {
				t.Fatal("the stale reveal stayed pooled; it costs every later candidate")
			}
		})
	}
}

// The order a validator applies today: the reveal opens the account, the
// registration then sets the commitments again. Such a block stays valid.
func TestRevealFirstBlockStillValid(t *testing.T) {
	defer account.TakeWriterForTest()()

	_, reveal, reg := openingPair(t)
	freshMainPool(t)
	last := parentAt(t, common.GetHeight())
	if _, _, err := CheckBlockTransfers(childOf(last, pooled(t, reveal, reg)...), last, nil, true, NoAttestationSettlement(last)); err != nil {
		t.Fatalf("a block ordered reveal, then registration was refused: %v", err)
	}
	for _, tx := range []transactionsDefinition.Transaction{reveal, reg} {
		if err := ProcessTransaction(tx, last.GetHeader().Height+1, 0); err != nil {
			t.Fatalf("applying the reveal-first block failed: %v", err)
		}
	}
}

// A transaction that fails the application of this node's own block is
// blocked at once; in another producer's block it is only ban-counted, since
// that producer chose the order.
func TestFailingCandidateTransactionDroppedAtOnce(t *testing.T) {
	defer account.TakeWriterForTest()()

	op := testAddress(0x9A)
	saved := wallet.GetActiveWallet()
	t.Cleanup(func() { wallet.SetActiveWallet(saved) })
	wallet.SetActiveWallet(&wallet.Wallet{MainAddress: op})

	for _, own := range []bool{true, false} {
		_, reveal, reg := openingPair(t)
		freshMainPool(t)
		last := parentAt(t, common.GetHeight())
		bl := childOf(last, pooled(t, reg, reveal)...)
		bl.BaseBlock.BaseHeader.DelegatedAccount = common.GetDelegatedAccount()
		bl.BaseBlock.BaseHeader.OperatorAccount = testAddress(0x9B)
		if own {
			bl.BaseBlock.BaseHeader.OperatorAccount = op
		}
		if err := processBlockTransfers(bl, last, AttestationSettlement{}, nil); err == nil {
			t.Fatal("setup: the registration-first block applied")
		}
		readmitted := transactionsPool.PoolsTx.AddTransaction(reveal, reveal.Hash)
		if own && readmitted {
			t.Fatal("the transaction that broke this node's own block was re-admitted; it would break the next candidate too")
		}
		if !own && !readmitted {
			t.Fatal("a transaction that failed in another producer's block was blocked outright")
		}
	}
}
