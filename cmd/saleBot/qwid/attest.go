package qwid

import (
	"bytes"
	"fmt"
	"math"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// The reads of saleBot attest (R3-WEB-02): an attester approves a delivery
// only from its own node's answers, and any answer it cannot read is a
// refusal, never "credited".

// Credit is a held transfer's credit as the node's CRED answers it
// (rpc/server handleCRED): the height and time of the block that credited the
// recipient, and of the block that included the transfer.
type Credit struct {
	Settled, SettledTime, Included, IncludedTime int64
}

// ParseCRED reads a CRED reply: "CR" alone when the node holds no credit,
// "CR" and four 8-byte little-endian values (34 bytes) when it does. Every
// fault text starts "CRED:" - "CR" too - so only these two exact lengths are
// answers; anything else, "Invalid operation" from an older node included, is
// an error.
func ParseCRED(reply []byte) (Credit, bool, error) {
	if string(reply) == "CR" {
		return Credit{}, false, nil
	}
	if len(reply) == 34 && string(reply[:2]) == "CR" {
		v := func(i int) int64 { return common.GetInt64FromByte(reply[2+8*i : 10+8*i]) }
		c := Credit{Settled: v(0), SettledTime: v(1), Included: v(2), IncludedTime: v(3)}
		if c.Included > 0 && c.IncludedTime > 0 && c.SettledTime > 0 && c.Settled > c.Included {
			return c, true, nil
		}
	}
	return Credit{}, false, fmt.Errorf("unexpected CRED reply %.60q (a node older than this tool does not answer CRED)", reply)
}

// ParseBHAT reads a BHAT reply: the 32-byte hash of the block the node stores
// at the height asked; every other reply is a text longer than 32 bytes.
func ParseBHAT(reply []byte) ([32]byte, error) {
	if len(reply) != 32 {
		return [32]byte{}, fmt.Errorf("no stored block: %.80q", reply)
	}
	return [32]byte(reply), nil
}

// ParseDETSTx reads a DETS reply for a hash as ParseDETSLocation does, and
// the transaction bytes after the location. A bare "TX" is LocUnknown with no
// transaction.
func ParseDETSTx(reply []byte) (Location, transactionsDefinition.Transaction, error) {
	var tx transactionsDefinition.Transaction
	loc, err := ParseDETSLocation(reply)
	if err != nil || len(reply) == 2 {
		return loc, tx, err
	}
	tx, rest, err := tx.GetFromBytes(reply[3+int(reply[2]):])
	if err != nil {
		return loc, tx, fmt.Errorf("DETS transaction: %w", err)
	}
	if len(rest) != 0 {
		return loc, tx, fmt.Errorf("DETS transaction: %d bytes after it", len(rest))
	}
	return loc, tx, nil
}

// DeliveryRefusal says why tx is not purchase id's delivery - amount base
// units from the delivery account to recipient as an ordinary native payment,
// the transaction clauses of the delivery statement
// (docs/qwid-delivery-bridge.md) - or "" when it is. The body must hash to
// hash: that ties the fields read here to the hash an attester approves.
func DeliveryRefusal(tx transactionsDefinition.Transaction, hash [32]byte, account [20]byte, id uint64, recipient [20]byte, amount uint64) string {
	d, p := tx.TxData, tx.TxParam
	switch {
	case !bytes.Equal(tx.Hash.GetBytes(), hash[:]) || !tx.HashMatchesBody():
		return "the node's transaction body does not hash to the delivery hash"
	case !bytes.Equal(p.Sender.ByteValue[:], account[:]):
		return fmt.Sprintf("sent by %x, not the bridge's delivery account %x", p.Sender.ByteValue, account)
	case id > math.MaxInt64 || p.Nonce != int64(id):
		return fmt.Sprintf("nonce %d is not the purchase id %d", p.Nonce, id)
	case !bytes.Equal(d.Recipient.ByteValue[:], recipient[:]):
		return fmt.Sprintf("pays %x, not the purchase's recipient %x", d.Recipient.ByteValue, recipient)
	case amount > math.MaxInt64 || d.Amount != int64(amount):
		return fmt.Sprintf("pays %d base units, not the purchase's %d", d.Amount, amount)
	case len(d.OptData) != 0 || len(d.Pubkey.GetBytes()) != 0 || d.LockedAmount != 0 || d.ReleasePerBlock != 0 ||
		d.EscrowTransactionsDelay != 0 || d.MultiSignNumber != 0 || len(d.MultiSignAddresses) != 0 || !allZero(p.MultiSignTx.GetBytes()):
		return "not an ordinary native payment (data, key, lock, policy or multisig field set)"
	}
	return ""
}

// Credit asks the node's CRED for hash.
func (c *RPCClient) Credit(hash [32]byte) (Credit, bool, error) {
	reply, err := c.request(append([]byte("CRED"), hash[:]...))
	if err != nil {
		return Credit{}, false, fmt.Errorf("CRED: %w", err)
	}
	return ParseCRED(reply)
}

// BlockHash asks the node's BHAT for the block it stores at height.
func (c *RPCClient) BlockHash(height int64) ([32]byte, error) {
	reply, err := c.request(append([]byte("BHAT"), common.GetByteInt64(height)...))
	if err != nil {
		return [32]byte{}, fmt.Errorf("BHAT: %w", err)
	}
	return ParseBHAT(reply)
}

// Delivery asks the node's DETS for hash: where it is and its body.
func (c *RPCClient) Delivery(hash [32]byte) (Location, transactionsDefinition.Transaction, error) {
	reply, err := c.request(append([]byte("DETS"), hash[:]...))
	if err != nil {
		return LocUnknown, transactionsDefinition.Transaction{}, fmt.Errorf("DETS: %w", err)
	}
	return ParseDETSTx(reply)
}
