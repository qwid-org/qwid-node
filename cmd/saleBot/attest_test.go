package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/cmd/saleBot/eth"
	"github.com/qwid-org/qwid-node/cmd/saleBot/qwid"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// fakeAttestNode answers saleBot attest's reads; credit and block take the
// call's number (0 first), so an answer can change between two reads.
type fakeAttestNode struct {
	credit        func(n int) (qwid.Credit, bool, error)
	block         func(n int, h int64) ([32]byte, error)
	loc           qwid.Location
	tx            transactionsDefinition.Transaction
	detsErr       error
	voided        bool
	voidErr       error
	tip           int64
	tipErr        error
	nCred, nBlock int
}

func (f *fakeAttestNode) Credit([32]byte) (qwid.Credit, bool, error) {
	f.nCred++
	return f.credit(f.nCred - 1)
}

func (f *fakeAttestNode) BlockHash(h int64) ([32]byte, error) {
	f.nBlock++
	return f.block(f.nBlock-1, h)
}

func (f *fakeAttestNode) Delivery([32]byte) (qwid.Location, transactionsDefinition.Transaction, error) {
	return f.loc, f.tx, f.detsErr
}

func (f *fakeAttestNode) VoidHeight([32]byte) (int64, bool, error) {
	if f.voided {
		return 1800, true, f.voidErr
	}
	return 0, false, f.voidErr
}

func (f *fakeAttestNode) Height() (int64, error) { return f.tip, f.tipErr }

var (
	attestAccount   = [20]byte(bytes.Repeat([]byte{0x40}, 20))
	attestRecipient = [20]byte(bytes.Repeat([]byte{0x51}, 20))
	attestTag       = [32]byte{0x7a, 0x67}
	attestOrder     = eth.AttestedOrder{ID: 42, Recipient: attestRecipient, Amount: 15e8,
		EarliestDelivery: 1_701_209_600, SettleDeadline: 1_701_296_000, DeliveryAccount: attestAccount, ChainTag: attestTag}
	attestCredit = qwid.Credit{Settled: 1760, SettledTime: 1_701_296_000 - 1, Included: 1040, IncludedTime: 1_701_209_600}
)

// attestDelivery is purchase 42's delivery with edit applied, hashed (no real
// signature: the attester verifies none).
func attestDelivery(t *testing.T, edit func(*transactionsDefinition.TxData, *transactionsDefinition.TxParam)) ([32]byte, transactionsDefinition.Transaction) {
	t.Helper()
	address := func(b [20]byte) common.Address {
		var a common.Address
		if err := a.Init(b[:]); err != nil {
			t.Fatal(err)
		}
		return a
	}
	tx := transactionsDefinition.Transaction{
		TxData:  transactionsDefinition.TxData{Recipient: address(attestRecipient), Amount: 15e8},
		TxParam: transactionsDefinition.TxParam{ChainID: 23, Sender: address(attestAccount), SendingTime: 1_701_209_000, Nonce: 42},
		Height:  1030, GasPrice: 1, GasUsage: 21000,
	}
	if edit != nil {
		edit(&tx.TxData, &tx.TxParam)
	}
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	return [32]byte(tx.Hash.GetBytes()), tx
}

// TestAttestRefusals (R3-WEB-02): an attester approves only a credit its
// node shows as the statement says; one change at a time from a delivery it
// approves, each a refusal - and the boundaries: included exactly at the
// earliest delivery and credited one second before the deadline approve,
// credited at the deadline does not; 129 blocks deep approves, 128 does not.
// Test (ii): CRED answering for a block the node does not store (BHAT has
// none, or another one on the second read) approves nothing.
func TestAttestRefusals(t *testing.T) {
	hash, tx := attestDelivery(t, nil)
	stored := [32]byte{0xb1}
	base := func() *fakeAttestNode {
		return &fakeAttestNode{
			credit: func(int) (qwid.Credit, bool, error) { return attestCredit, true, nil },
			block: func(_ int, h int64) ([32]byte, error) {
				if h != attestCredit.Settled {
					return [32]byte{}, errors.New("BHAT asked for another height")
				}
				return stored, nil
			},
			loc: qwid.LocSettled, tx: tx, tip: attestCredit.Settled + 129,
		}
	}
	creditWith := func(edit func(*qwid.Credit)) func(int) (qwid.Credit, bool, error) {
		c := attestCredit
		edit(&c)
		return func(int) (qwid.Credit, bool, error) { return c, true, nil }
	}
	if err := attestRefusal(attestTag, base(), attestOrder, hash); err != nil {
		t.Fatalf("the delivery as the statement says refused: %v", err)
	}
	if n := base(); attestRefusal(attestTag, n, attestOrder, hash) != nil || n.nCred != 2 || n.nBlock != 2 {
		t.Fatalf("CRED read %d times, BHAT %d: want 2 each", n.nCred, n.nBlock)
	}
	fault := errors.New("node fault")
	for _, c := range []struct {
		name, want string
		edit       func(*fakeAttestNode)
		tag        [32]byte
		// delivered: another transaction, which the node shows under its own hash
		delivered func(*transactionsDefinition.TxData, *transactionsDefinition.TxParam)
	}{
		{name: "another network", want: "network", tag: [32]byte{1}},
		{name: "not credited", want: "not credited", edit: func(n *fakeAttestNode) {
			n.credit = func(int) (qwid.Credit, bool, error) { return qwid.Credit{}, false, nil }
		}},
		{name: "CRED fault", want: "node fault", edit: func(n *fakeAttestNode) {
			n.credit = func(int) (qwid.Credit, bool, error) { return qwid.Credit{}, false, fault }
		}},
		{name: "included before the earliest delivery", want: "before the earliest delivery", edit: func(n *fakeAttestNode) {
			n.credit = creditWith(func(c *qwid.Credit) { c.IncludedTime-- })
		}},
		{name: "credited at the deadline", want: "not before the settlement deadline", edit: func(n *fakeAttestNode) {
			n.credit = creditWith(func(c *qwid.Credit) { c.SettledTime++ })
		}},
		{name: "too shallow", want: "only 128 below", edit: func(n *fakeAttestNode) { n.tip-- }},
		{name: "height fault", want: "node fault", edit: func(n *fakeAttestNode) { n.tipErr = fault }},
		{name: "crediting block not stored", want: "the crediting block", edit: func(n *fakeAttestNode) {
			n.block = func(int, int64) ([32]byte, error) { return [32]byte{}, errors.New("no stored block") }
		}},
		{name: "crediting block replaced", want: "changed", edit: func(n *fakeAttestNode) {
			n.block = func(i int, _ int64) ([32]byte, error) { return [32]byte{byte(i)}, nil }
		}},
		{name: "crediting block gone on the second read", want: "changed", edit: func(n *fakeAttestNode) {
			n.block = func(i int, _ int64) ([32]byte, error) {
				if i > 0 {
					return [32]byte{}, errors.New("no stored block")
				}
				return stored, nil
			}
		}},
		{name: "second BHAT fault", want: "changed", edit: func(n *fakeAttestNode) {
			n.block = func(i int, _ int64) ([32]byte, error) {
				if i > 0 {
					return stored, fault
				}
				return stored, nil
			}
		}},
		{name: "credit moved", want: "credit changed", edit: func(n *fakeAttestNode) {
			n.credit = func(i int) (qwid.Credit, bool, error) {
				c := attestCredit
				c.Settled += int64(i)
				return c, true, nil
			}
		}},
		{name: "credit gone", want: "credit changed", edit: func(n *fakeAttestNode) {
			n.credit = func(i int) (qwid.Credit, bool, error) { return attestCredit, i == 0, nil }
		}},
		{name: "second CRED fault", want: "credit changed", edit: func(n *fakeAttestNode) {
			n.credit = func(i int) (qwid.Credit, bool, error) {
				if i > 0 {
					return qwid.Credit{}, false, fault
				}
				return attestCredit, true, nil
			}
		}},
		{name: "still in escrow", want: "not confirmed_db", edit: func(n *fakeAttestNode) { n.loc = qwid.LocInEscrow }},
		{name: "voided location", want: "not confirmed_db", edit: func(n *fakeAttestNode) { n.loc = qwid.LocVoided }},
		{name: "unknown", want: "not confirmed_db", edit: func(n *fakeAttestNode) { n.loc = qwid.LocUnknown }},
		{name: "DETS fault", want: "node fault", edit: func(n *fakeAttestNode) { n.detsErr = fault }},
		{name: "another body under the hash", want: "does not hash", edit: func(n *fakeAttestNode) { n.tx.TxData.Amount++ }},
		{name: "voided", want: "void record", edit: func(n *fakeAttestNode) { n.voided = true }},
		{name: "VOID fault", want: "void record", edit: func(n *fakeAttestNode) { n.voidErr = fault }},
		{name: "wrong recipient", want: "not the purchase's recipient", delivered: (func(d *transactionsDefinition.TxData, _ *transactionsDefinition.TxParam) {
			_ = d.Recipient.Init(bytes.Repeat([]byte{0x52}, 20))
		})},
		{name: "wrong amount", want: "not the purchase's", delivered: (func(d *transactionsDefinition.TxData, _ *transactionsDefinition.TxParam) { d.Amount-- })},
		{name: "wrong account", want: "delivery account", delivered: (func(_ *transactionsDefinition.TxData, p *transactionsDefinition.TxParam) {
			_ = p.Sender.Init(bytes.Repeat([]byte{0x41}, 20))
		})},
		{name: "another order", want: "purchase id", delivered: (func(_ *transactionsDefinition.TxData, p *transactionsDefinition.TxParam) { p.Nonce = 43 })},
	} {
		n, h := base(), hash
		if c.edit != nil {
			c.edit(n)
		}
		if c.delivered != nil {
			h, n.tx = attestDelivery(t, c.delivered)
		}
		tag := attestTag
		if c.tag != ([32]byte{}) {
			tag = c.tag
		}
		err := attestRefusal(tag, n, attestOrder, h)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v (want %q)", c.name, err, c.want)
		}
	}
}
