package blocks

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
)

// KEYS-12 holds under both rule sets: under legacy and v2 alike a bind made
// with S read from the owner's reveal lies in the epoch's tail - it is not
// stored, the account records the epoch, and the copier's reveal is refused
// by Verify and the block check; a reveal of a bind stored outside the window
// is refused; the owner's reveal applies. And the
// rule set still decides what it decided before KEYS-12: here the schemes an
// attestation is verified under (the candidate's on legacy, the parent's on
// v2, AttestationSchemeNames).
func TestKeys12HoldsUnderBothRuleSets(t *testing.T) {
	for _, rules := range []string{"", common.ConsensusRulesV2} {
		t.Run("rules="+rules, func(t *testing.T) {
			saved := common.ConsensusRules
			common.ConsensusRules = rules
			t.Cleanup(func() { common.ConsensusRules = saved })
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
			if stored || untouched || checkErr == nil {
				t.Fatalf("copier's bind stored %v, account untouched %v, block check %v", stored, untouched, checkErr)
			}
			mustFindNoBind(t, verdict, "the copier's reveal")
			// A bind stored outside the window (as a bind made while the
			// commitment was pending ends up) gives a reveal refused too.
			outside := freshPrimaryKey(t)
			tag, _ := common.RecoveryTag(f.secret)
			payload, _ := common.RecoveryPayload(f.owner.addr, outside.addr, f.next, f.secret)
			account.AddRecoveryBind(common.RecoveryBindKey(f.owner.addr, tag, payload),
				account.RecoveryBind{Identity: f.owner.addr.ByteValue, Payload: payload, Height: o + epochW})
			mustOutsideEpoch(t, revealVerdict(t, f.reveal(t, f.secret, outside, outside)), "a bind stored outside the window")
			if err := revealVerdict(t, f.reveal(t, f.secret, f.newKey, f.newKey)); err != nil {
				t.Fatalf("the owner's reveal was refused: %v", err)
			}

			parent := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{
				Encryption1: slotBytes(t, "Falcon-padded-512", false),
				Encryption2: slotBytes(t, "MAYO-2", false),
			}}}
			got1, _, err := AttestationSchemeNames(slotBytes(t, "Falcon-padded-1024", false), parent.GetHeader().Encryption2, parent)
			want := map[string]string{"": "Falcon-padded-1024", common.ConsensusRulesV2: "Falcon-padded-512"}[rules]
			if err != nil || got1 != want {
				t.Fatalf("attestation primary scheme %q (%v), want %q", got1, err, want)
			}
		})
	}
}
