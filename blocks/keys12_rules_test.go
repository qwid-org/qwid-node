package blocks

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
)

// KEYS-12 is a consensus_rules v2 rule. On a legacy chain the copier's race
// is what it was before: a bind made with S read from the owner's reveal is
// stored like any, writes nothing to the identity's account, and its reveal
// applies once the bind matured - the block check accepts it - unless the
// owner's reveal consumed the commitment first. Under v2 the same bind lies
// in the epoch's tail: it is not stored, the account records the epoch, and
// the copier's reveal is refused everywhere.
func TestKeys12FollowsConsensusRules(t *testing.T) {
	for _, rules := range []string{"", common.ConsensusRulesV2} {
		t.Run("rules="+rules, func(t *testing.T) {
			common.SetConsensusRulesForTest(t, rules)
			defer account.TakeWriterForTest()()

			f := newRecoveryFixture(t)
			tip := common.GetHeight()
			o := tip + 1 - 2*epochD
			before := account.EncodeAccount(account.GetAccount(f.owner.addr.ByteValue, 0))
			if !f.bindAt(t, f.secret, f.newKey.addr, o) {
				t.Fatal("the owner's bind was not stored")
			}
			copier := freshPrimaryKey(t)
			stored := f.bindAt(t, f.secret, copier.addr, o+epochD)
			untouched := bytes.Equal(before, account.EncodeAccount(account.GetAccount(f.owner.addr.ByteValue, 0)))
			theft := f.reveal(t, f.secret, copier, copier)
			verdict := revealVerdict(t, theft)
			freshMainPool(t)
			last := parentAt(t, tip)
			_, _, checkErr := CheckBlockTransfers(childOf(last, pooled(t, theft)...), last, nil, true, NoAttestationSettlement(last))
			if rules == "" {
				if !stored || !untouched || verdict != nil || checkErr != nil {
					t.Fatalf("legacy: copier's bind stored %v, account untouched %v, its reveal %v, block check %v - want the rules before KEYS-12",
						stored, untouched, verdict, checkErr)
				}
			} else {
				if stored || untouched || checkErr == nil {
					t.Fatalf("v2: copier's bind stored %v, account untouched %v, block check %v", stored, untouched, checkErr)
				}
				mustFindNoBind(t, verdict, "v2: the copier's reveal")
			}
			if err := revealVerdict(t, f.reveal(t, f.secret, f.newKey, f.newKey)); err != nil {
				t.Fatalf("the owner's reveal was refused: %v", err)
			}
		})
	}
}

// A legacy chain's owner may commit to any 20 bytes - also to the v2
// commitment of its tag. Its binds still follow the legacy rules: each is
// stored and none writes a bind epoch, whatever the tag opens.
func TestLegacyBindIgnoresATagMatchingTheCommitment(t *testing.T) {
	common.SetConsensusRulesForTest(t, "")
	defer account.TakeWriterForTest()()

	f := newRecoveryFixture(t)
	tag, _ := common.RecoveryTag(f.secret)
	acc := account.GetAccount(f.owner.addr.ByteValue, 0)
	acc.RecoveryCommit = common.RecoveryCommitmentOfTag(tag).ByteValue
	account.SetAccountForTest(acc)
	before := account.EncodeAccount(account.GetAccount(f.owner.addr.ByteValue, 0))
	o := common.GetHeight() + 1 - 2*epochD
	for i, h := range []int64{o, o + epochW, o + epochD} {
		if !f.bindAt(t, f.secret, freshPrimaryKey(t).addr, h) {
			t.Fatalf("legacy bind %d at %d was not stored", i, h)
		}
	}
	if !bytes.Equal(before, account.EncodeAccount(account.GetAccount(f.owner.addr.ByteValue, 0))) {
		t.Fatal("a legacy bind wrote to the identity's account")
	}
}
