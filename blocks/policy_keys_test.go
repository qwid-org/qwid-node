package blocks

import (
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// GHSA-cx8j-22c5-582f: with one stolen key a thief vouches for keys of its own
// in one block, past the delay and the approvals.

func setPolicy(t *testing.T, a common.Address, kind string) {
	t.Helper()
	switch kind {
	case "multisig":
		withAccountPolicy(t, a, 0, testAddress(0x71), testAddress(0x72))
	case "escrow":
		withAccountPolicy(t, a, 720)
	}
}

// oneKeyAccount holds its primary key alone.
func oneKeyAccount(t *testing.T, kind string) stageBKey {
	t.Helper()
	t.Cleanup(account.TakeWriterForTest())
	owner := primaryOnlyStageBKey(t)
	fund(owner.addr)
	freshPolicyPools(t)
	setPolicy(t, owner.addr, kind)
	return owner
}

// kept is what the producer takes of txs, all pooled.
func keptOf(t *testing.T, txs ...transactionsDefinition.Transaction) []transactionsDefinition.Transaction {
	t.Helper()
	freshMainPool(t, txs...)
	return FilterUnbuildableTransactions(append([]transactionsDefinition.Transaction{}, txs...), common.GetHeight()+1)
}

func TestStolenKeyCannotReplaceAPolicyAccountsKeys(t *testing.T) {
	for kind, refuses := range map[string]bool{"multisig": true, "escrow": true, "plain": false} {
		t.Run(kind, func(t *testing.T) {
			c := newPolicyFeeCase(t, kind)
			attack := []transactionsDefinition.Transaction{
				vouchedBy(t, c.owner.addr, freshPrimaryKey(t), true, *c.owner.spare, false),
				vouch(t, c.owner, secondaryKey(t), false),
				vouch(t, c.owner, secondaryKey(t), false),
			}
			for _, tx := range attack {
				if err := PolicyKeyRefusal(tx, c.h); errors.Is(err, ErrPolicyKey) != refuses {
					t.Fatalf("pool admission: %v", err)
				}
			}
			want := len(attack)
			if refuses {
				want = 0
			}
			if n := len(keptOf(t, attack...)); n != want {
				t.Fatalf("the producer takes %d of %d, want %d", n, len(attack), want)
			}
			for _, tx := range attack {
				if pooledNow(tx) == refuses {
					t.Fatal("pooled after the filter:", !refuses)
				}
			}
			// A node that does not produce drops them after a block.
			freshMainPool(t, attack...)
			afterBlockPoolCleanup(c.h - 1)
			for _, tx := range attack {
				if pooledNow(tx) == refuses {
					t.Fatal("pooled after the cleanup:", !refuses)
				}
			}
			// The owner's keys sign on.
			for scheme, id := range map[string]common.Address{common.SigName(): c.owner.addr, common.SigName2(): c.owner.spare.addr} {
				if pk := mustRead(pubkeys.LoadPubKeyOfSchemeAsOf(c.owner.addr, scheme, c.h)); pk.Address.ByteValue != id.ByteValue {
					t.Fatalf("the newest %s key is not the owner's", scheme)
				}
			}
		})
	}
}

// The first key of a scheme joins, one a block: the rest of a flood waits and
// is refused once the first is registered.
func TestPolicyAccountRegistersOneNewKeyABlock(t *testing.T) {
	for kind, want := range map[string]int{"multisig": 1, "escrow": 1, "plain": 3} {
		t.Run(kind, func(t *testing.T) {
			owner := oneKeyAccount(t, kind)
			first, second := secondaryKey(t), secondaryKey(t)
			txs := []transactionsDefinition.Transaction{vouch(t, owner, first, false), vouch(t, owner, second, false), vouch(t, owner, secondaryKey(t), false)}
			for _, tx := range txs {
				if !verifyNow(tx) {
					t.Fatal("setup: a registration does not verify")
				}
				if err := PolicyKeyRefusal(tx, common.GetHeight()+1); err != nil {
					t.Fatalf("the first key of the scheme is refused: %v", err)
				}
			}
			if n := len(keptOf(t, txs...)); n != want {
				t.Fatalf("the producer takes %d, want %d", n, want)
			}
			if !pooledNow(txs[1]) {
				t.Fatal("the second key is dropped, not held back")
			}
			registerKey(t, enclosed(t, first, owner.addr, false))
			afterBlockPoolCleanup(common.GetHeight())
			if pooledNow(txs[1]) != (kind == "plain") {
				t.Fatal("after the first key is registered the second is pooled:", pooledNow(txs[1]))
			}
		})
	}
}

// The committed spare registers itself, and becomes the newest key, even when
// the thief's came first; in one block the two never meet.
func TestCommittedSpareOfAPolicyAccountStillRegisters(t *testing.T) {
	for _, kind := range []string{"multisig", "escrow"} {
		t.Run(kind, func(t *testing.T) {
			owner := oneKeyAccount(t, kind)
			spare, thief := secondaryKey(t), secondaryKey(t)
			acc := account.GetAccount(owner.addr.ByteValue, 0)
			acc.SpareCommit = spare.addr.ByteValue
			account.SetAccountForTest(acc)
			pure := pureRegistration(t, owner.addr, enclosed(t, spare, owner.addr, false), spare, false)
			stolen := vouch(t, owner, thief, false)
			for _, order := range [][]transactionsDefinition.Transaction{{pure, stolen}, {stolen, pure}} {
				if kept := keptOf(t, order...); len(kept) != 1 || kept[0].Hash != order[0].Hash {
					t.Fatalf("the producer takes %d keys of the account, want the first alone", len(kept))
				}
			}
			registerKey(t, enclosed(t, thief, owner.addr, false))
			if !verifyNow(pure) || PolicyKeyRefusal(pure, common.GetHeight()+1) != nil || len(keptOf(t, pure)) != 1 {
				t.Fatal("the committed spare cannot follow the thief's key")
			}
			registerKey(t, enclosed(t, spare, owner.addr, false))
			if pk := mustRead(pubkeys.LoadPubKeyOfSchemeAsOf(owner.addr, common.SigName2(), common.GetHeight())); pk.Address.ByteValue != spare.addr.ByteValue {
				t.Fatal("the owner's spare is not the newest key")
			}
			if again := vouch(t, owner, secondaryKey(t), false); PolicyKeyRefusal(again, common.GetHeight()+1) == nil {
				t.Fatal("the thief replaces the spare")
			}
		})
	}
}

// Recovery by the phrase works under a policy, and goes before a registration
// signed with the stolen key.
func TestRecoveryOfAPolicyAccountGoesFirst(t *testing.T) {
	for _, kind := range []string{"multisig", "escrow"} {
		t.Run(kind, func(t *testing.T) {
			defer account.TakeWriterForTest()()
			f := newRecoveryFixture(t)
			freshPolicyPools(t)
			if !f.bindFor(t, f.secret, f.newKey.addr, common.RecoveryBindDelayBlocks) {
				t.Fatal("setup: bind not stored")
			}
			setPolicy(t, f.owner.addr, kind)
			h := common.GetHeight()
			reveal := f.revealVariant(t, f.newKey, true, common.RecoveryRevealGasPrice, h)
			stolen := vouch(t, f.owner, secondaryKey(t), false)
			if err := PolicyKeyRefusal(reveal, h+1); err != nil {
				t.Fatal(err)
			}
			freshMainPool(t, stolen, reveal)
			got := AssembleCandidate([]transactionsDefinition.Transaction{stolen, reveal}, h+1)
			if !containsTx(got, reveal.Hash) || containsTx(got, stolen.Hash) {
				t.Fatal("the candidate does not carry the reveal alone")
			}
		})
	}
}

// A key a scheme break voided verifies nothing, so it does not stand in the
// way of a new one.
func TestVoidedKeyOfAPolicyAccountCanBeReplaced(t *testing.T) {
	owner := oneKeyAccount(t, "escrow")
	voided := secondaryKey(t)
	h := common.GetHeight()
	registerKey(t, enclosed(t, voided, owner.addr, false))
	if err := pubkeys.StoreRegistration(voided.addr, h-1, pubkeys.Slot1); err != nil {
		t.Fatal(err)
	}
	next := vouch(t, owner, secondaryKey(t), false)
	if PolicyKeyRefusal(next, h+1) == nil {
		t.Fatal("a second key of the scheme is let in before the break")
	}
	if err := pubkeys.RecordSchemeBreak(h, pubkeys.Slot1); err != nil {
		t.Fatal(err)
	}
	if err := PolicyKeyRefusal(next, h+1); err != nil {
		t.Fatalf("after the break: %v", err)
	}
}

// A policy still waiting its week binds nothing.
func TestPendingPolicyBindsNoKeys(t *testing.T) {
	c := newPolicyFeeCase(t, "plain")
	acc := account.GetAccount(c.owner.addr.ByteValue, 0)
	acc.PendingTransactionDelay, acc.PolicyPendingHeight = 720, c.h-1
	account.SetAccountForTest(acc)
	if err := PolicyKeyRefusal(vouch(t, c.owner, secondaryKey(t), false), c.h); err != nil {
		t.Fatal(err)
	}
}

// From policyFeeActivation a block breaking either rule is invalid; below it,
// and for an ordinary account, it stays valid.
func TestPolicyKeyRulesBindFromActivation(t *testing.T) {
	check := func(t *testing.T, txs ...transactionsDefinition.Transaction) error {
		t.Helper()
		last := parentAt(t, common.GetHeight())
		_, _, err := CheckBlockTransfers(childOf(last, pooled(t, txs...)...), last, nil, true, NoAttestationSettlement(last))
		return err
	}
	for _, kind := range []string{"multisig", "escrow", "plain"} {
		for name, past := range map[string]int64{"last block below": -1, "activation": 0, "block after": 1} {
			t.Run(kind+", "+name, func(t *testing.T) {
				binds := past >= 0 && kind != "plain"
				verdict := func(t *testing.T, what string, refused bool, txs ...transactionsDefinition.Transaction) {
					t.Helper()
					if err := check(t, txs...); errors.Is(err, ErrPolicyKey) != refused || (err != nil) != refused {
						t.Fatalf("%s: %v, want refused %v", what, err, refused)
					}
				}
				c := newPolicyFeeCase(t, kind)
				t.Cleanup(SetPolicyFeeActivationForTest(c.h - past))
				replace := vouch(t, c.owner, secondaryKey(t), false)
				verdict(t, "a key replaced", binds, replace)

				owner := oneKeyAccount(t, kind)
				spare := secondaryKey(t)
				acc := account.GetAccount(owner.addr.ByteValue, 0)
				acc.SpareCommit = spare.addr.ByteValue
				account.SetAccountForTest(acc)
				t.Cleanup(SetPolicyFeeActivationForTest(common.GetHeight() + 1 - past))
				pure := pureRegistration(t, owner.addr, enclosed(t, spare, owner.addr, false), spare, false)
				first, second := vouch(t, owner, secondaryKey(t), false), vouch(t, owner, secondaryKey(t), false)
				verdict(t, "the first key", false, first)
				verdict(t, "the committed spare", false, pure)
				verdict(t, "two keys", binds, first, second)
				verdict(t, "the spare, then a key", binds, pure, first)
				verdict(t, "a key, then the spare", binds, first, pure)
			})
		}
	}
}

// A failed read of the key registry gives no verdict on the block.
func TestPolicyKeyRegistryFaultIsNoVerdict(t *testing.T) {
	c := newPolicyFeeCase(t, "escrow")
	t.Cleanup(SetPolicyFeeActivationForTest(1))
	tx := vouch(t, c.owner, secondaryKey(t), false)
	acc := account.GetAccount(c.owner.addr.ByteValue, c.h-1)
	if err := database.MainDB.Put(append(common.PubKeyRegistrationHeightDBPrefix[:], c.owner.spare.addr.GetBytes()...), []byte{1, 2, 3}); err != nil {
		t.Fatal(err)
	}
	var verdict error
	if err := GuardLocalFault(func() { verdict = policyKeys{}.checkPolicyKey(&tx, acc, c.h) }); !errors.Is(err, ErrLocalStorage) {
		t.Fatalf("fault %v, verdict %v", err, verdict)
	}
}
