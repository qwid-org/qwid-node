package qwid

import (
	"bytes"
	"math"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

func credReply(vals ...int64) []byte {
	r := []byte("CR")
	for _, v := range vals {
		r = append(r, common.GetByteInt64(v)...)
	}
	return r
}

// TestParseCRED: only "CR" (no credit) and the 34-byte record are answers;
// the node's fault texts - which start "CR" too - and every other length are
// errors, never "not credited" and never a credit.
func TestParseCRED(t *testing.T) {
	if _, ok, err := ParseCRED([]byte("CR")); ok || err != nil {
		t.Fatalf("bare CR: %v %v", ok, err)
	}
	c, ok, err := ParseCRED(credReply(1760, 1_700_007_300, 1040, 1_700_000_100))
	if want := (Credit{1760, 1_700_007_300, 1040, 1_700_000_100}); !ok || err != nil || c != want {
		t.Fatalf("record: %+v %v %v", c, ok, err)
	}
	for name, reply := range map[string][]byte{
		"malformed request": []byte("CRED: needs a 32-byte transaction hash"),
		"read fault":        []byte("CRED: cannot read the escrow record: disk"),
		"older node":        []byte("Invalid operation"),
		"empty":             nil,
		"short":             credReply(1760, 1_700_007_300, 1040, 1_700_000_100)[:33],
		"long":              append(credReply(1760, 1_700_007_300, 1040, 1_700_000_100), 0),
		"other prefix":      append([]byte("CX"), credReply(1760, 1_700_007_300, 1040, 1_700_000_100)[2:]...),
		"settled at I":      credReply(1040, 1_700_007_300, 1040, 1_700_000_100),
		"no inclusion":      credReply(1760, 1_700_007_300, 0, 1_700_000_100),
		"negative time":     credReply(1760, -1, 1040, 1_700_000_100),
		"zero I time":       credReply(1760, 1_700_007_300, 1040, 0),
	} {
		if c, ok, err := ParseCRED(reply); ok || err == nil {
			t.Errorf("%s: %+v %v %v", name, c, ok, err)
		}
	}
}

func TestParseBHAT(t *testing.T) {
	h := bytes.Repeat([]byte{7}, 32)
	if got, err := ParseBHAT(h); err != nil || !bytes.Equal(got[:], h) {
		t.Fatalf("hash: %x %v", got, err)
	}
	for _, reply := range [][]byte{[]byte("BHAT: no block is stored at height 5"), h[:31], append(h, 0), nil} {
		if _, err := ParseBHAT(reply); err == nil {
			t.Errorf("reply %q accepted", reply)
		}
	}
}

// delivery is a signed-shape delivery of purchase 42 (no real signature:
// nothing here verifies one).
func delivery(t *testing.T, edit func(*transactionsDefinition.Transaction)) ([32]byte, transactionsDefinition.Transaction) {
	t.Helper()
	tx := transactionsDefinition.Transaction{
		TxData:  transactionsDefinition.TxData{Recipient: addr(t, bytes.Repeat([]byte{0x51}, 20)), Amount: 15e8, DelegatedAccountForLocking: common.GetDelegatedAccountAddress(1)},
		TxParam: transactionsDefinition.TxParam{ChainID: 23, Sender: addr(t, bytes.Repeat([]byte{0x40}, 20)), SendingTime: 1_700_000_000, Nonce: 42},
		Height:  1000, GasPrice: 1, GasUsage: 21000,
	}
	if edit != nil {
		edit(&tx)
	}
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	sig, err := common.GetSignatureFromBytes([]byte{0, 1, 2, 3}, tx.TxParam.Sender)
	if err != nil {
		t.Fatal(err)
	}
	tx.Signature = sig
	return [32]byte(tx.Hash.GetBytes()), tx
}

// TestDeliveryRefusal: each transaction clause of the statement, one at a
// time, on a body that hashes to the hash asked; and a body that does not.
func TestDeliveryRefusal(t *testing.T) {
	account := [20]byte(bytes.Repeat([]byte{0x40}, 20))
	recipient := [20]byte(bytes.Repeat([]byte{0x51}, 20))
	refusal := func(h [32]byte, tx transactionsDefinition.Transaction) string {
		return DeliveryRefusal(tx, h, account, 42, recipient, 15e8)
	}
	h, tx := delivery(t, nil)
	if r := refusal(h, tx); r != "" {
		t.Fatalf("the delivery refused: %s", r)
	}
	loc, got, err := ParseDETSTx(detsReply("confirmed_db", tx.GetBytes()))
	if err != nil || loc != LocSettled || refusal(h, got) != "" {
		t.Fatalf("DETS round trip: %v %v %q", loc, err, refusal(h, got))
	}
	if _, _, err := ParseDETSTx(detsReply("confirmed_db", append(tx.GetBytes(), 0))); err == nil {
		t.Error("bytes after the transaction accepted")
	}
	if _, _, err := ParseDETSTx(detsReply("confirmed_db", tx.GetBytes()[:40])); err == nil {
		t.Error("a truncated transaction accepted")
	}
	if loc, _, err := ParseDETSTx([]byte("TX")); loc != LocUnknown || err != nil {
		t.Errorf("bare TX: %v %v", loc, err)
	}
	if _, _, err := ParseDETSTx([]byte("the node could not read its transaction index - try again")); err == nil {
		t.Error("an index fault accepted")
	}

	other := h
	other[0] ^= 1
	if r := refusal(other, tx); !strings.Contains(r, "does not hash") {
		t.Errorf("another hash: %q", r)
	}
	edited := tx
	edited.TxData.Amount++
	if r := refusal(h, edited); !strings.Contains(r, "does not hash") {
		t.Errorf("an edited body under the old hash: %q", r)
	}
	for want, edit := range map[string]func(*transactionsDefinition.Transaction){
		"delivery account": func(x *transactionsDefinition.Transaction) {
			x.TxParam.Sender = addr(t, bytes.Repeat([]byte{0x41}, 20))
		},
		"purchase id": func(x *transactionsDefinition.Transaction) { x.TxParam.Nonce = 43 },
		"recipient": func(x *transactionsDefinition.Transaction) {
			x.TxData.Recipient = addr(t, bytes.Repeat([]byte{0x52}, 20))
		},
		"base units":       func(x *transactionsDefinition.Transaction) { x.TxData.Amount = 15e8 - 1 },
		"ordinary":         func(x *transactionsDefinition.Transaction) { x.TxData.OptData = []byte{1} },
		"ordinary:lock":    func(x *transactionsDefinition.Transaction) { x.TxData.LockedAmount = 15e8 },
		"ordinary:release": func(x *transactionsDefinition.Transaction) { x.TxData.ReleasePerBlock = 1 },
		"ordinary:key":     func(x *transactionsDefinition.Transaction) { x.TxData.Pubkey = common.PubKey{ByteValue: []byte{1, 2}} },
		"ordinary:policy":  func(x *transactionsDefinition.Transaction) { x.TxData.EscrowTransactionsDelay = 720 },
		"ordinary:signers": func(x *transactionsDefinition.Transaction) { x.TxData.MultiSignNumber = 1 },
		"ordinary:signer addresses": func(x *transactionsDefinition.Transaction) {
			x.TxData.MultiSignAddresses = [][20]byte{{1}}
		},
		"ordinary:multisig tx": func(x *transactionsDefinition.Transaction) { x.TxParam.MultiSignTx = common.Hash{1} },
	} {
		h, tx := delivery(t, edit)
		r := refusal(h, tx)
		if !strings.Contains(r, strings.Split(want, ":")[0]) {
			t.Errorf("%s: refusal %q", want, r)
		}
	}
	// The purchase's uint64 id and amount never wrap onto a negative field.
	h, tx = delivery(t, func(x *transactionsDefinition.Transaction) { x.TxParam.Nonce = -1 })
	if r := DeliveryRefusal(tx, h, account, math.MaxUint64, recipient, 15e8); r == "" {
		t.Error("an id beyond int64 matched nonce -1")
	}
	h, tx = delivery(t, func(x *transactionsDefinition.Transaction) { x.TxData.Amount = -1 })
	if r := DeliveryRefusal(tx, h, account, 42, recipient, math.MaxUint64); r == "" {
		t.Error("an amount beyond int64 matched amount -1")
	}
}

// TestRPCClientAttestReads: the three reads ask the right op with the right
// payload.
func TestRPCClientAttestReads(t *testing.T) {
	h, tx := delivery(t, nil)
	stored := bytes.Repeat([]byte{9}, 32)
	f := &fakeCall{replies: map[string][]byte{
		"CRED": credReply(1760, 1_700_007_300, 1040, 1_700_000_100),
		"BHAT": stored,
		"DETS": detsReply("confirmed_db", tx.GetBytes()),
	}}
	c := &RPCClient{call: f.call, guard: func() error { return nil }}
	if cr, ok, err := c.Credit(h); err != nil || !ok || cr.Settled != 1760 {
		t.Errorf("Credit: %+v %v %v", cr, ok, err)
	}
	if !bytes.Contains(f.sent[len(f.sent)-1], append([]byte("CRED"), h[:]...)) {
		t.Errorf("CRED payload: %x", f.sent[len(f.sent)-1])
	}
	if got, err := c.BlockHash(1760); err != nil || !bytes.Equal(got[:], stored) {
		t.Errorf("BlockHash: %x %v", got, err)
	}
	if !bytes.Contains(f.sent[len(f.sent)-1], append([]byte("BHAT"), common.GetByteInt64(1760)...)) {
		t.Errorf("BHAT payload: %x", f.sent[len(f.sent)-1])
	}
	if loc, got, err := c.Delivery(h); err != nil || loc != LocSettled || !bytes.Equal(got.Hash.GetBytes(), h[:]) {
		t.Errorf("Delivery: %v %v", loc, err)
	}
}
