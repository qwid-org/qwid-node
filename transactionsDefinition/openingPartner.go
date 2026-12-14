package transactionsDefinition

import (
	"fmt"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/wallet"
)

const openingPartnerDomain = "QWID-opening-partner-v1"

// OpeningPartnerMessage covers every signed field of the transaction except
// the partner witness. The enclosing signature subsequently covers the witness.
func OpeningPartnerMessage(tx Transaction) ([]byte, error) {
	if len(tx.TxData.OptData) < common.AddressLength {
		return nil, fmt.Errorf("opening has no partner")
	}
	tx.TxData.OptData = tx.TxData.OptData[:common.AddressLength]
	if err := tx.CalcHashAndSet(); err != nil {
		return nil, err
	}
	return common.SigningMessage(openingPartnerDomain, tx.Hash[:])
}

func OpeningPartnerData(partner, pub, sig []byte) []byte {
	out := append([]byte(nil), partner...)
	out = append(out, common.BytesToLenAndBytes(pub)...)
	return append(out, sig...)
}

func (tx *Transaction) partnerProofValid(primary bool, s1, s2 string, p1, p2 bool) bool {
	data := tx.TxData.OptData
	if len(data) <= 2*common.AddressLength {
		return false
	}
	pub, sig, err := common.BytesWithLenToBytes(data[common.AddressLength:])
	if err != nil {
		return false
	}
	slot, ok := common.SignatureFlag(sig)
	if !ok || slot == primary {
		return false
	}
	// The partner's key is of the scheme of the slot its signature names.
	scheme := s2
	if slot {
		scheme = s1
	}
	id, err := common.KeyID(scheme, pub)
	if err != nil || [20]byte(data[:20]) != id.ByteValue {
		return false
	}
	msg, err := OpeningPartnerMessage(*tx)
	return err == nil && wallet.Verify(msg, sig, pub, s1, s2, p1, p2)
}
