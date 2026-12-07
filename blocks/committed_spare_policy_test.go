package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Stage 2B final fix wave N3: the committed spare's own pure registration from
// an escrow or multisig account is never held. Like a reveal, its authority is
// the commitment match and it moves nothing; held, it cost a hold fee and kept
// a pool slot for the escrow delay (and from a multisig account needed
// approvals), while a saleBot-like hot account waited after a pause. It
// registers when its block applies and pays no hold fee.
func TestCommittedSpareFromAPolicyAccountIsNotHeld(t *testing.T) {
	for _, policy := range []string{"escrow", "multisig"} {
		owner := primaryOnlyStageBKey(t)
		signer := testAddress(0x61)
		fund(owner.addr, signer)
		freshPolicyPools(t)
		if policy == "escrow" {
			withAccountPolicy(t, owner.addr, 10)
		} else {
			withAccountPolicy(t, owner.addr, 0, signer)
		}
		spare := secondaryKey(t)
		acc := account.Accounts.AllAccounts[owner.addr.ByteValue]
		acc.SpareCommit = spare.addr.ByteValue
		account.Accounts.AllAccounts[owner.addr.ByteValue] = acc

		reg := pureRegistration(t, owner.addr, enclosed(t, spare, owner.addr, false), spare, false)
		if !reg.Verify(common.SigName(), common.SigName2(), primaryPaused, secondaryLive) {
			t.Fatalf("%s: the committed spare could not register itself while the primary is paused", policy)
		}
		if heldPoolOf(reg) != heldNone {
			t.Fatalf("%s: the committed spare's registration is classed as held", policy)
		}
		if hold := transactionsDefinition.RequiredHoldFee(reg, acc, true); hold != 0 {
			t.Fatalf("%s: the committed spare's registration owes a hold fee of %d", policy, hold)
		}
		if err := HeldTxRefusal(reg, nil); err != nil {
			t.Fatalf("%s: refused as a held transaction: %v", policy, err)
		}
		if kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{reg}, common.GetHeight()+1); len(kept) != 1 {
			t.Fatalf("%s: the producer filter left the committed spare's registration out", policy)
		}
		h := common.GetHeight() + 1
		applyAt(t, reg, h)
		if transactionsPool.PoolTxEscrow.HasTransaction(reg.Hash.GetBytes()) || transactionsPool.PoolTxMultiSign.HasTransaction(reg.Hash.GetBytes()) {
			t.Fatalf("%s: the committed spare's registration was held in a pending pool", policy)
		}
		rec, err := pubkeys.LoadPubKey(spare.addr.GetBytes())
		if err != nil || rec.MainAddress.ByteValue != owner.addr.ByteValue {
			t.Fatalf("%s: the committed spare was not registered when its block applied: %v", policy, err)
		}
	}
}
