package nonceServices

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/message"
	"github.com/qwid-org/qwid-node/oracles"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// forgedAttestation is k's attestation for delegated account id above
// parent, signed over another message: the attester and its account are
// right (A4 holds, the settlement counts it), the signature fails
// AuthenticateAttestations.
func (k *attesterKey) forgedAttestation(t *testing.T, id int16, parent blocks.Block) []byte {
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
	raw, err := k.s.Sign([]byte("not the nonce's signing message"))
	if err != nil {
		t.Fatal(err)
	}
	if tx.Signature, err = common.GetSignatureFromBytes(append([]byte{0}, raw...), k.addr); err != nil {
		t.Fatal(err)
	}
	return tx.GetBytes()
}

// G16 (fix plan 01 C5, review F6): a candidate carrying an attestation
// AuthenticateAttestations refuses is never broadcast. The attestation
// reaches the candidate through the seam after AuthorizedAttestations (at
// 731543a the selection already leaves out a signature that fails under the
// parent's names); only the own-candidate check, which now runs the
// validator's CheckBaseBlock, stands between it and the network.
func TestRefusedAttestationNeverBroadcast(t *testing.T) {
	saved := common.AttestationSlots
	common.AttestationSlots = 254 // before the chain is stored: the encoding depends on it
	t.Cleanup(func() { common.AttestationSlots = saved })
	p := newR4Producer(t)
	h := p.tip.GetHeader().Height + 1

	att := newAttesterKey(t)
	var op [common.AddressLength]byte
	copy(op[:], att.addr.GetBytes())
	account.SetStakingEntryForTest(2, account.StakingEntry{Stake: common.MinStakingForNode - 1, Staker: op, Operational: true})
	account.WithWriterForTest(func() {
		defer account.TakeWriterForTest()()
		account.RecordOperatorCandidate(2, 0)
	})
	if !account.LiveView(h).IsAttester(2, att.addr) {
		t.Fatal("setup: the key is not the attester of account 2")
	}
	oracles.DropAttestationsAbove(0)
	t.Cleanup(func() { oracles.DropAttestationsAbove(0) })
	forged := att.forgedAttestation(t, 2, p.tip)
	authenticate := func(a []byte) error {
		return blocks.AuthenticateAttestations(blocks.Block{BaseBlock: blocks.BaseBlock{
			BaseHeader:   blocks.BaseHeader{Height: h, PreviousHash: p.tip.GetBlockHash(), DelegatedAccount: common.GetDelegatedAccount(), Encryption1: p.tip.GetHeader().Encryption1, Encryption2: p.tip.GetHeader().Encryption2},
			Attestations: [][]byte{a},
		}}, p.tip, p.tip.GetHeader().Height)
	}
	if err := authenticate(att.attestation(t, 2, p.tip)); err != nil {
		t.Fatalf("setup: the honest attestation is refused: %v", err)
	}
	if err := authenticate(forged); err == nil {
		t.Fatal("setup: AuthenticateAttestations accepts the forged attestation")
	}
	t.Cleanup(services.SetAttestationsSelectedForTest(func(a [][]byte) [][]byte {
		return append(a, forged)
	}))

	p.slot(t)
	for i, raw := range p.self.blocks() {
		_, m := message.CheckValidMessage(raw)
		for _, item := range m.(message.TransactionsMessage).GetTransactionsBytes()[[2]byte{'N', 0}] {
			bl, err := (blocks.Block{}).GetFromBytes(item)
			if err != nil {
				t.Fatal(err)
			}
			for _, a := range bl.BaseBlock.Attestations {
				if bytes.Equal(a, forged) {
					t.Fatalf("broadcast block %d at height %d carries the attestation AuthenticateAttestations refuses", i, bl.GetHeader().Height)
				}
			}
		}
	}
}
