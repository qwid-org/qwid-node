package nonceServices

import (
	"github.com/qwid-org/qwid-node/internal/testkeys"
	"reflect"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/oracles"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// AUD5-3E-3 (stage 3E section 1.5-1.6): the producer builds its candidate
// with the settlement block application will compute for it, and checks its
// own candidate with that settlement - the exact lottery and the supply it
// mints - before broadcasting it (services.CheckOwnCandidate, the nonce
// handler's own-candidate path).

// attesterKey is a registered primary-only key (its single-signed
// attestations count) and its attestation for delegated account id above
// parent.
type attesterKey struct {
	s    oqs.Signature
	addr common.Address
}

func newAttesterKey(t *testing.T) *attesterKey {
	t.Helper()
	k := &attesterKey{}
	if err := k.s.Init(common.SigName(), nil); err != nil {
		t.Skipf("liboqs unavailable: %v", err)
	}
	pub, err := k.s.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	if k.addr, err = testkeys.ID(pub, true); err != nil {
		t.Fatal(err)
	}
	var pk common.PubKey
	if err := testkeys.Init(&pk, pub, k.addr); err != nil {
		t.Fatal(err)
	}
	pk.MainAddress = k.addr
	if err := blocks.StorePubKey(pk); err != nil {
		t.Fatal(err)
	}
	if err := blocks.StorePubKeyInPatriciaTrie(pk, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
	return k
}

func (k *attesterKey) attestation(t *testing.T, id int16, parent blocks.Block) []byte {
	t.Helper()
	h := parent.GetHeader().Height
	opt := append(common.GetByteInt64(h), parent.BlockHash.GetBytes()...)
	opt = append(opt, common.GetByteInt64(0)...)
	opt = append(opt, common.GetByteInt64(0)...)
	opt = append(opt, common.BytesToLenAndBytes(nil)...)
	opt = append(opt, common.BytesToLenAndBytes(nil)...)
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: k.addr, SendingTime: common.GetCurrentTimeStampInSecond()},
		TxData:  transactionsDefinition.TxData{Recipient: common.GetDelegatedAccountAddress(id), OptData: opt},
		Height:  h + 1,
	}
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	msg, err := common.SigningMessage(common.KindNonce, tx.Hash.GetBytes())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := k.s.Sign(msg)
	if err != nil {
		t.Fatal(err)
	}
	if tx.Signature, err = common.GetSignatureFromBytes(append([]byte{0}, raw...), k.addr); err != nil {
		t.Fatal(err)
	}
	return tx.GetBytes()
}

func TestOwnCandidateCheckedWithItsSettlement(t *testing.T) {

	saved := common.AttestationSlots
	common.AttestationSlots = 254 // before the chain is stored: the encoding depends on it
	t.Cleanup(func() { common.AttestationSlots = saved })
	c := withOwnNonceChain(t)
	for i := 0; i < 40; i++ { // past MinNumberOfBlocksInStake: the stake matured
		c.store()
	}
	savedTree := transactionsPool.GlobalMerkleTree
	transactionsPool.InitPermanentTrie() // the own-candidate check builds the block's tree
	t.Cleanup(func() { transactionsPool.GlobalMerkleTree = savedTree })
	tip := c.stored[len(c.stored)-1]
	h := tip.GetHeader().Height + 1

	// An attester of delegated account 2, staked at genesis.
	att := newAttesterKey(t)
	var op [common.AddressLength]byte
	copy(op[:], att.addr.GetBytes())
	delAddr := common.GetDelegatedAccountAddress(2)

	stake := common.MinStakingForNode - 1
	account.SetStakingEntryForTest(2, account.StakingEntry{
		Stake:       stake,
		Staker:      op,
		Operational: true,
	})
	account.WithWriterForTest(func() {
		defer account.TakeWriterForTest()()
		account.RecordOperatorCandidate(2, 0)
	})
	if !account.LiveView(h).IsAttester(2, att.addr) {
		t.Fatal("setup: the key is not the attester of account 2")
	}
	oracles.DropAttestationsAbove(0)
	t.Cleanup(func() { oracles.DropAttestationsAbove(0) })
	if err := oracles.SaveAttestation(delAddr, h, att.attestation(t, 2, tip)); err != nil {
		t.Fatal(err)
	}

	nonce, _ := c.ownNonce()
	var s blocks.AttestationSettlement
	bl, err := untilWinning(t, func() (blocks.Block, error) {
		var bl blocks.Block
		var err error
		bl, s, err = services.CreateBlockFromNonceMessage([]transactionsDefinition.Transaction{nonce}, tip, nil, nil)
		return bl, err
	})
	if err != nil {
		t.Fatalf("no candidate was built: %v", err)
	}
	if len(bl.BaseBlock.Attestations) != 1 || len(s.Payees) != 1 || s.Q <= 0 {
		t.Fatalf("the candidate embeds %d attestation(s), settlement %+v: want the stored one counted", len(bl.BaseBlock.Attestations), s)
	}
	if bl.GetBlockSupply() != tip.GetBlockSupply()+s.Minted {
		t.Fatalf("the candidate's supply %d is not the parent's %d plus what its settlement mints %d", bl.GetBlockSupply(), tip.GetBlockSupply(), s.Minted)
	}
	bound, err := blocks.BindAttestations(account.LiveView(h), bl, tip)
	if err != nil || !reflect.DeepEqual(bound, s) {
		t.Fatalf("block application settles %+v (%v), the producer %+v", bound, err, s)
	}
	if err := services.CheckOwnCandidate(bl, tip, nil, s); err != nil {
		t.Fatalf("the own-candidate check refuses the candidate: %v", err)
	}
	// Checked with another settlement - none, as before stage 3E - the
	// candidate's supply line is wrong.
	if err := services.CheckOwnCandidate(bl, tip, nil, blocks.NoAttestationSettlement(tip)); err == nil {
		t.Fatal("the own-candidate check accepted the candidate with a settlement that is not its own")
	}
}
