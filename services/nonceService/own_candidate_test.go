package nonceServices

import (
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/oracles"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// ownCandidate builds the producer's candidate on p's tip carrying txs.
func ownCandidate(t *testing.T, p *r4Producer, txs ...transactionsDefinition.Transaction) (blocks.Block, blocks.AttestationSettlement, *transactionsPool.MerkleTree) {
	t.Helper()
	h := p.tip.GetHeader().Height + 1
	hashes := make([]common.Hash, 0, len(txs))
	leaves := make([][]byte, 0, len(txs))
	for _, tx := range txs {
		hashes = append(hashes, tx.Hash)
		leaves = append(leaves, tx.Hash.GetBytes())
	}
	tree, err := transactionsPool.BuildMerkleTree(h, leaves, transactionsPool.GlobalMerkleTree.DB)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tree.Destroy)
	var s blocks.AttestationSettlement
	bl, err := untilWinning(t, func() (blocks.Block, error) {
		if p.beforeTry != nil {
			p.beforeTry()
		}
		var bl blocks.Block
		var err error
		bl, s, err = services.CreateBlockFromNonceMessage([]transactionsDefinition.Transaction{p.nonce}, p.tip, tree, hashes)
		return bl, err
	})
	if err != nil {
		t.Fatalf("no candidate was built: %v", err)
	}
	return bl, s, tree
}

// application is the validator's verdict on bl at p's tip: CheckBaseBlock,
// then block application (the live handler's order). The block's
// transactions are pooled again first: the own check purged what it refused.
func application(t *testing.T, p *r4Producer, bl blocks.Block, txs ...transactionsDefinition.Transaction) error {
	t.Helper()
	poolDirect(txs)
	common.BlockMutex.Lock()
	defer common.BlockMutex.Unlock()
	tree, err := blocks.CheckBaseBlock(bl, p.tip, true)
	defer tree.Destroy()
	if err != nil {
		return err
	}
	return blocks.CheckBlockAndTransferFunds(&bl, p.tip, tree, true)
}

// withAttester makes a registered key the attester of delegated account 2.
func withAttester(t *testing.T, p *r4Producer) *attesterKey {
	t.Helper()
	att := newAttesterKey(t)
	var op [common.AddressLength]byte
	copy(op[:], att.addr.GetBytes())
	account.SetStakingEntryForTest(2, account.StakingEntry{Stake: common.MinStakingForNode - 1, Staker: op, Operational: true})
	account.WithWriterForTest(func() {
		defer account.TakeWriterForTest()()
		account.RecordOperatorCandidate(2, 0)
	})
	if !account.LiveView(p.tip.GetHeader().Height+1).IsAttester(2, att.addr) {
		t.Fatal("setup: the key is not the attester of account 2")
	}
	oracles.DropAttestationsAbove(0)
	t.Cleanup(func() { oracles.DropAttestationsAbove(0) })
	return att
}

// resign re-signs bl's header with the node's key after a header change.
func resign(t *testing.T, bl blocks.Block) blocks.Block {
	t.Helper()
	bh := bl.BaseBlock.BaseHeader
	bh.Signature = common.Signature{}
	sig, _, err := bh.Sign(true)
	if err != nil {
		t.Fatal(err)
	}
	bh.Signature = sig
	if bl.BaseBlock.BlockHeaderHash, err = bh.CalcHash(); err != nil {
		t.Fatal(err)
	}
	bl.BaseBlock.BaseHeader = bh
	if bl.BlockHash, err = bl.CalcBlockHash(); err != nil {
		t.Fatal(err)
	}
	return bl
}

// Fix plan 01 C5: the producer's own check gives the verdict block
// application gives on the same parent - CheckBaseBlock and application's
// prefix up to its mutating part (blocks.CheckCandidate) - for every row; the
// wrong-difficulty row is one only CheckBaseBlock catches.
func TestCheckOwnCandidateEqualsApplication(t *testing.T) {
	saved := common.AttestationSlots
	common.AttestationSlots = 254 // before the chain is stored: the encoding depends on it
	t.Cleanup(func() { common.AttestationSlots = saved })

	type row struct {
		name  string
		valid bool
		run   func(t *testing.T, p *r4Producer) (own, app error)
	}
	rows := []row{
		{"attestation refused as of the parent", false, func(t *testing.T, p *r4Producer) (error, error) {
			att := withAttester(t, p)
			forged := att.forgedAttestation(t, 2, p.tip)
			t.Cleanup(services.SetAttestationsSelectedForTest(func(a [][]byte) [][]byte { return append(a, forged) }))
			bl, s, tree := ownCandidate(t, p)
			if len(bl.BaseBlock.Attestations) != 1 || s.Q == 0 {
				t.Fatalf("setup: the candidate carries %d attestation(s), q = %d", len(bl.BaseBlock.Attestations), s.Q)
			}
			return services.CheckOwnCandidate(bl, p.tip, tree, s), application(t, p, bl)
		}},
		{"stale producer view", false, func(t *testing.T, p *r4Producer) (error, error) {
			// The view the candidate settles on is taken before the state
			// root; the attester's stake changes in between (stage 3E limit
			// (12a)): the root commits the new state, the settlement the old.
			att := withAttester(t, p)
			if err := oracles.SaveAttestation(common.GetDelegatedAccountAddress(2), p.tip.GetHeader().Height+1, att.attestation(t, 2, p.tip)); err != nil {
				t.Fatal(err)
			}
			var op [common.AddressLength]byte
			copy(op[:], att.addr.GetBytes())
			// A try without a winning second is repeated: each one starts
			// from the attester's full stake.
			p.beforeTry = func() {
				account.SetStakingEntryForTest(2, account.StakingEntry{Stake: common.MinStakingForNode - 1, Staker: op, Operational: true})
			}
			t.Cleanup(services.SetAttestationsSelectedForTest(func(a [][]byte) [][]byte {
				account.SetStakingEntryForTest(2, account.StakingEntry{Stake: common.MinStakingForAttester - 1, Staker: op, Operational: true})
				return a
			}))
			bl, s, tree := ownCandidate(t, p)
			if len(s.Payees) != 1 {
				t.Fatalf("setup: the settlement pays %d attestation(s), want the stale one", len(s.Payees))
			}
			return services.CheckOwnCandidate(bl, p.tip, tree, s), application(t, p, bl)
		}},
		{"dust unstake forced into the body", false, func(t *testing.T, p *r4Producer) (error, error) {
			attacker := r4NewSender(t, 0)
			account.SetStakingEntryForTest(3, account.StakingEntry{Staker: attacker.addr.ByteValue, Stake: common.MinStakingUser, LastStakeHeight: 1})
			dust := attacker.unstake(t, 3, -r4FeeAt(t, 16), 1, 16)
			if poolDirect([]transactionsDefinition.Transaction{dust}) != 1 {
				t.Fatal("setup: the pool did not take the unstake")
			}
			bl, s, tree := ownCandidate(t, p, dust)
			own := services.CheckOwnCandidate(bl, p.tip, tree, s)
			if own != nil && !errors.Is(own, services.ErrCandidateTransfers) {
				t.Errorf("the dust unstake is refused as %v, want ErrCandidateTransfers", own)
			}
			return own, application(t, p, bl, dust)
		}},
		{"declared difficulty off by one unit", false, func(t *testing.T, p *r4Producer) (error, error) {
			bl, s, tree := ownCandidate(t, p)
			// Another difficulty with the same lottery threshold (d/10): only
			// CheckBaseBlock's controller check tells them apart.
			d := bl.GetHeader().Difficulty
			if d%10 < 9 {
				d++
			} else {
				d--
			}
			bl.BaseBlock.BaseHeader.Difficulty = d
			bl = resign(t, bl)
			return services.CheckOwnCandidate(bl, p.tip, tree, s), application(t, p, bl)
		}},
		{"valid candidate", true, func(t *testing.T, p *r4Producer) (error, error) {
			// The fixture's stored supply is a constant; application's
			// supply invariant (after the prefix, unseen by the own check)
			// needs the parent's supply to be what the accounts hold.
			totals := account.Totals()
			p.tip.BaseBlock.Supply = totals.Balances + totals.Staked + totals.Rewards - p.tip.BlockFee
			bl, s, tree := ownCandidate(t, p)
			own := services.CheckOwnCandidate(bl, p.tip, tree, s)
			// A settlement that is not the bound one is refused as stale,
			// whatever application says: the producer sends nothing.
			if err := services.CheckOwnCandidate(bl, p.tip, tree, blocks.AttestationSettlement{Minted: s.Minted + 1}); !errors.Is(err, services.ErrCandidateStale) {
				t.Errorf("a settlement that is not the bound one: %v, want ErrCandidateStale", err)
			}
			return own, application(t, p, bl)
		}},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			p := newR4Producer(t)
			t.Cleanup(blocks.InitStateDB)
			own, app := r.run(t, p)
			t.Logf("own check: %v; application: %v", own, app)
			if (own == nil) != (app == nil) {
				t.Fatalf("the own check says %v, application says %v", own, app)
			}
			if (own == nil) != r.valid {
				t.Fatalf("both say %v / %v, want valid = %v", own, app, r.valid)
			}
		})
	}
}
