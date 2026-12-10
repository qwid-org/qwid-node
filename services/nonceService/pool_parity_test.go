package nonceServices

// Fix plan 01: one table of transactions through pool admission, the
// producer filter, the block check and the producer's own check. Admitted
// => kept => accepted by the check => accepted by CheckOwnCandidate; what the
// check refuses is refused at admission and evicted (or, an in-block
// conflict, held back) by the filter.

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/services/transactionServices"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// custom is a signed transaction of k to recipient, edited before its gas
// floor is set and it is signed.
func (k *r4Key) custom(t *testing.T, recipient common.Address, amount, nonce int64, edit func(*transactionsDefinition.Transaction)) transactionsDefinition.Transaction {
	t.Helper()
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.addr, SendingTime: 1, Nonce: nonce},
		TxData:  transactionsDefinition.TxData{Recipient: recipient, Amount: amount},
		Height:  common.GetHeight(), GasPrice: 16,
	}
	if edit != nil {
		edit(&tx)
	}
	tx.GasUsage = tx.MinGasUsage()
	return k.signed(t, tx)
}

// checkBlockOf is the block check (CheckBlockTransfers) of a block on p's tip
// listing txs, pooled where the pool takes them and their bodies stored
// (a second operation on one position reaches a candidate past the pool).
func checkBlockOf(t *testing.T, p *r4Producer, txs ...transactionsDefinition.Transaction) error {
	t.Helper()
	poolDirect(txs)
	hashes := make([]common.Hash, 0, len(txs))
	for _, tx := range txs {
		if err := tx.StoreToDBPoolTx(common.TransactionPoolHashesDBPrefix[:]); err != nil {
			t.Fatal(err)
		}
		hashes = append(hashes, tx.Hash)
	}
	supply := p.tip.GetBlockSupply()
	bl := blocks.Block{BaseBlock: blocks.BaseBlock{BaseHeader: blocks.BaseHeader{Height: p.tip.GetHeader().Height + 1}, Supply: supply + account.GetReward(supply)}, TransactionsHashes: hashes}
	_, _, err := blocks.CheckBlockTransfers(bl, p.tip, nil, true, blocks.NoAttestationSettlement(p.tip))
	return err
}

func freshPool(t *testing.T) {
	t.Helper()
	transactionsPool.PoolsTx = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 0)
}

func TestPoolFilterCheckParity(t *testing.T) {
	min := common.MinStakingUser
	type row struct {
		name string
		// build sets the state and returns the row's transactions, the
		// subject last, and how the filter's pool receives them (nil:
		// poolDirect).
		build                          func(t *testing.T, p *r4Producer) ([]transactionsDefinition.Transaction, func([]transactionsDefinition.Transaction))
		admitted, kept, evicted, check bool
		checkKnown                     bool   // the block of all the row's transactions has a fixed verdict
		reason                         string // in the check's refusal of the row
	}
	entry := func(n int, k *r4Key, e account.StakingEntry) {
		e.Staker = k.addr.ByteValue
		if e.LastStakeHeight == 0 {
			e.LastStakeHeight = 1
		}
		account.SetStakingEntryForTest(n, e)
	}
	one := func(tx transactionsDefinition.Transaction) ([]transactionsDefinition.Transaction, func([]transactionsDefinition.Transaction)) {
		return []transactionsDefinition.Transaction{tx}, nil
	}
	rows := []row{
		{name: "1 dust-left unstake", reason: "staking transactions checking fails", evicted: true, checkKnown: true, build: func(t *testing.T, p *r4Producer) ([]transactionsDefinition.Transaction, func([]transactionsDefinition.Transaction)) {
			k := r4NewSender(t, 0)
			entry(3, k, account.StakingEntry{Stake: min})
			return one(k.unstake(t, 3, -r4FeeAt(t, 16), 1, 16))
		}},
		{name: "2 full unstake", admitted: true, kept: true, check: true, checkKnown: true, build: func(t *testing.T, p *r4Producer) ([]transactionsDefinition.Transaction, func([]transactionsDefinition.Transaction)) {
			k := r4NewSender(t, 0)
			entry(3, k, account.StakingEntry{Stake: min})
			return one(k.unstake(t, 3, -min, 1, 16))
		}},
		{name: "3 valid partial unstake", admitted: true, kept: true, check: true, checkKnown: true, build: func(t *testing.T, p *r4Producer) ([]transactionsDefinition.Transaction, func([]transactionsDefinition.Transaction)) {
			k := r4NewSender(t, 0)
			entry(3, k, account.StakingEntry{Stake: 3 * min})
			return one(k.unstake(t, 3, -min, 1, 16))
		}},
		{name: "4 stake below MinOwnStake", reason: "staking transactions checking fails", evicted: true, checkKnown: true, build: func(t *testing.T, p *r4Producer) ([]transactionsDefinition.Transaction, func([]transactionsDefinition.Transaction)) {
			k := r4NewSender(t, 10*min)
			return one(k.unstake(t, 3, min/2, 1, 16))
		}},
		{name: "5 own lock below MinStakingUser", reason: "staking transactions checking fails", evicted: true, checkKnown: true, build: func(t *testing.T, p *r4Producer) ([]transactionsDefinition.Transaction, func([]transactionsDefinition.Transaction)) {
			k := r4NewSender(t, 10*min)
			return one(k.lock(t, k.addr, 3, 1, 1, 1, 16))
		}},
		{name: "6 third-party lock below MinStakingUser", reason: "staking transactions checking fails", evicted: true, checkKnown: true, build: func(t *testing.T, p *r4Producer) ([]transactionsDefinition.Transaction, func([]transactionsDefinition.Transaction)) {
			k := r4NewSender(t, 10*min)
			return one(k.lock(t, r4NewSender(t, 0).addr, 3, 1, 1, 1, 16))
		}},
		{name: "7 valid own lock", admitted: true, kept: true, check: true, checkKnown: true, build: func(t *testing.T, p *r4Producer) ([]transactionsDefinition.Transaction, func([]transactionsDefinition.Transaction)) {
			k := r4NewSender(t, 10*min)
			return one(k.lock(t, k.addr, 3, min, min/1000, 1, 16))
		}},
		{name: "8 second op on a pooled position", reason: "second staking operation", checkKnown: true, build: func(t *testing.T, p *r4Producer) ([]transactionsDefinition.Transaction, func([]transactionsDefinition.Transaction)) {
			k := r4NewSender(t, 0)
			entry(3, k, account.StakingEntry{Stake: 3 * min})
			return []transactionsDefinition.Transaction{k.unstake(t, 3, -min, 1, 16), k.unstake(t, 3, -min, 2, 16)}, nil
		}},
		{name: "9 paced op", reason: "staking transactions checking fails", checkKnown: true, build: func(t *testing.T, p *r4Producer) ([]transactionsDefinition.Transaction, func([]transactionsDefinition.Transaction)) {
			// Paced already when pooled: the filter cannot tell it from
			// one paced by a rewind (review F8) and holds it back.
			k := r4NewSender(t, 0)
			entry(3, k, account.StakingEntry{Stake: 3 * min, LastStakeHeight: p.tip.GetHeader().Height})
			return one(k.unstake(t, 3, -min, 1, 16))
		}},
		{name: "10 pooled op paced afterwards by another op landing", reason: "staking transactions checking fails", evicted: true, checkKnown: true, build: func(t *testing.T, p *r4Producer) ([]transactionsDefinition.Transaction, func([]transactionsDefinition.Transaction)) {
			k := r4NewSender(t, 0)
			tip := p.tip.GetHeader().Height
			entry(3, k, account.StakingEntry{Stake: 3 * min, LastStakeHeight: tip})
			return []transactionsDefinition.Transaction{k.unstake(t, 3, -min, 1, 16)}, func(txs []transactionsDefinition.Transaction) {
				// Pooled at the tip below the landed op.
				common.SetHeight(tip - 1)
				defer common.SetHeight(tip)
				poolDirect(txs)
			}
		}},
		// Verify carries the operator-key rule StakingRefusal carries, on the
		// same registry: Verify refuses first, and no shape reaches the
		// staking rule's copy.
		{name: "11 operational stake without operator keys", reason: "fails signature verification", evicted: true, checkKnown: true, build: func(t *testing.T, p *r4Producer) ([]transactionsDefinition.Transaction, func([]transactionsDefinition.Transaction)) {
			k := r4NewSender(t, 10*min)
			return one(k.custom(t, common.GetDelegatedAccountAddress(3), min, 1, func(tx *transactionsDefinition.Transaction) { tx.TxData.OptData = []byte{1} }))
		}},
		{name: "12 withdrawal over rewards", reason: "staking transactions checking fails", evicted: true, checkKnown: true, build: func(t *testing.T, p *r4Producer) ([]transactionsDefinition.Transaction, func([]transactionsDefinition.Transaction)) {
			k := r4NewSender(t, 0)
			fee := r4FeeAt(t, 16)
			entry(4, k, account.StakingEntry{Stake: min, Rewards: fee})
			return one(k.withdrawReward(t, 4, -2*fee, 1, 16))
		}},
		{name: "13 second withdrawal on one reward account", reason: "exceed its rewards in one block", checkKnown: true, build: func(t *testing.T, p *r4Producer) ([]transactionsDefinition.Transaction, func([]transactionsDefinition.Transaction)) {
			k := r4NewSender(t, 0)
			fee := r4FeeAt(t, 16)
			entry(4, k, account.StakingEntry{Stake: min, Rewards: 3 * fee})
			return []transactionsDefinition.Transaction{k.withdrawReward(t, 4, -2*fee, 1, 16), k.withdrawReward(t, 4, -2*fee, 2, 16)}, nil
		}},
		{name: "14 positive amount to a reward account", reason: "staking transactions checking fails", evicted: true, checkKnown: true, build: func(t *testing.T, p *r4Producer) ([]transactionsDefinition.Transaction, func([]transactionsDefinition.Transaction)) {
			k := r4NewSender(t, 10*min)
			return one(k.custom(t, common.GetDelegatedAccountAddress(260), 5, 1, nil))
		}},
		{name: "14b zero amount to a reward account", reason: "staking transactions checking fails", evicted: true, checkKnown: true, build: func(t *testing.T, p *r4Producer) ([]transactionsDefinition.Transaction, func([]transactionsDefinition.Transaction)) {
			k := r4NewSender(t, 10*min)
			return one(k.custom(t, common.GetDelegatedAccountAddress(260), 0, 1, nil))
		}},
		{name: "15 lock naming account 256", reason: "DelegatedAccountForLocking", evicted: true, checkKnown: true, build: func(t *testing.T, p *r4Producer) ([]transactionsDefinition.Transaction, func([]transactionsDefinition.Transaction)) {
			k := r4NewSender(t, 10*min)
			return one(k.lock(t, k.addr, 256, min, min/1000, 1, 16))
		}},
		{name: "16 malformed approval", reason: "should have amount == 0", evicted: true, checkKnown: true, build: func(t *testing.T, p *r4Producer) ([]transactionsDefinition.Transaction, func([]transactionsDefinition.Transaction)) {
			// An approval by a signer of a pending multisig transaction,
			// repeating its recipient - all the hold rule asks - and
			// carrying an amount: only the shape rule refuses it (P01-2).
			signer := r4NewSender(t, 10*min)
			owner := r4NewSender(t, 10*min)
			account.SetAccountForTest(account.Account{Address: owner.addr.ByteValue, Balance: 10 * min, SpareCommit: [common.AddressLength]byte{0xEE, 0x01},
				MultiSignNumber: 1, MultiSignAddresses: [][common.AddressLength]byte{signer.addr.ByteValue}})
			main := owner.transfer(t, 5, 1, 16)
			saved := transactionsPool.PoolTxMultiSign
			transactionsPool.PoolTxMultiSign = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 2)
			t.Cleanup(func() { transactionsPool.PoolTxMultiSign = saved })
			if !transactionsPool.PoolTxMultiSign.AddTransaction(main, main.Hash) {
				t.Fatal("setup: the multisig pool did not take the main transaction")
			}
			return one(signer.custom(t, main.TxData.Recipient, 5, 1, func(tx *transactionsDefinition.Transaction) {
				tx.TxParam.MultiSignTx = main.Hash
			}))
		}},
		{name: "17 pooled spend whose balance then fell", reason: "not enough funds", evicted: true, checkKnown: true, build: func(t *testing.T, p *r4Producer) ([]transactionsDefinition.Transaction, func([]transactionsDefinition.Transaction)) {
			k := r4NewSender(t, 10*min)
			tx := k.transfer(t, 5*min, 1, 16)
			account.SetAccountForTest(account.Account{Address: k.addr.ByteValue, Balance: min, SpareCommit: [common.AddressLength]byte{0xEE, 0x01}})
			return one(tx)
		}},
		{name: "18 third-party lock and an own unstake of the entry, the lock cut", evicted: true, build: func(t *testing.T, p *r4Producer) ([]transactionsDefinition.Transaction, func([]transactionsDefinition.Transaction)) {
			// The unstake leaves dust unless the lock in the same block is
			// counted: the filter judges it alone on the tip, so a cut of
			// the lock (fitCandidate) cannot leave it invalid.
			owner := r4NewSender(t, 0)
			entry(3, owner, account.StakingEntry{Stake: min})
			grantor := r4NewSender(t, 10*min)
			return []transactionsDefinition.Transaction{grantor.lock(t, owner.addr, 3, min, min/1000, 1, 16), owner.unstake(t, 3, -min/2, 1, 16)}, nil
		}},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			p := newR4Producer(t)
			txs, pool := r.build(t, p)
			subject := txs[len(txs)-1]
			h := p.tip.GetHeader().Height + 1

			freshPool(t)
			var admitErr error
			for _, tx := range txs {
				admitErr = transactionServices.AdmitLocalTransactions([]transactionsDefinition.Transaction{tx})
			}
			admitted := admitErr == nil

			freshPool(t)
			if pool == nil {
				poolDirect(txs)
			} else {
				pool(txs)
			}
			// The pool itself holds one own operation per staking
			// position (C2): a second one reaches the filter only as a
			// candidate offered past the pool (the producer's seam).
			pooledBefore := transactionsPool.PoolsTx.TransactionExists(subject.Hash.GetBytes())
			kept := blocks.FilterUnbuildableTransactions(txs, h)
			subjectKept := r4ListsTx(kept, subject.Hash)
			pooled := transactionsPool.PoolsTx.TransactionExists(subject.Hash.GetBytes())
			t.Logf("admission: %v; filter keeps %d of %d, subject kept %v, pooled before %v, after %v", admitErr, len(kept), len(txs), subjectKept, pooledBefore, pooled)

			// The filter's candidate is accepted by the check, every kept
			// transaction alone too (fitCandidate may cut its partners),
			// and by the producer's own check.
			if err := checkBlockOf(t, p, kept...); err != nil {
				t.Errorf("the block check refuses the filter's candidate: %v", err)
			}
			for _, tx := range kept {
				if err := checkBlockOf(t, p, tx); err != nil {
					t.Errorf("the block check refuses kept transaction %x alone: %v", tx.Hash.GetBytes()[:4], err)
				}
			}
			bl, s, tree := ownCandidate(t, p, kept...)
			if err := services.CheckOwnCandidate(bl, p.tip, tree, s); err != nil {
				t.Errorf("CheckOwnCandidate refuses the filter's candidate: %v", err)
			}

			freshPool(t)
			checkErr := checkBlockOf(t, p, txs...)
			t.Logf("block check of the row: %v", checkErr)

			if admitted && !subjectKept {
				t.Error("admitted but not kept by the filter")
			}
			if r.checkKnown && (checkErr == nil) != r.check {
				t.Errorf("block check of the row: %v, want accepted = %v", checkErr, r.check)
			}
			if checkErr != nil && r.checkKnown {
				if !strings.Contains(checkErr.Error(), r.reason) {
					t.Errorf("the check refuses the row for another reason: %v, want %q", checkErr, r.reason)
				}
				// Named for the producer (C4): its next selection leaves
				// the subject out.
				var refusal *blocks.TxRefusal
				if !errors.As(checkErr, &refusal) || !slices.ContainsFunc(refusal.Hashes, func(h []byte) bool { return string(h) == string(subject.Hash.GetBytes()) }) {
					t.Errorf("the check's refusal does not name the subject: %#v", checkErr)
				}
			}
			if checkErr != nil && r.checkKnown && admitted {
				t.Error("the check refuses the row but admission admitted the subject")
			}
			if admitted != r.admitted || subjectKept != r.kept {
				t.Errorf("admitted %v kept %v, want %v %v", admitted, subjectKept, r.admitted, r.kept)
			}
			if !subjectKept && pooledBefore && pooled == r.evicted {
				t.Errorf("subject pooled after the filter = %v, want evicted = %v", pooled, r.evicted)
			}
		})
	}
}

func r4ListsTx(txs []transactionsDefinition.Transaction, h common.Hash) bool {
	for _, tx := range txs {
		if tx.Hash == h {
			return true
		}
	}
	return false
}
