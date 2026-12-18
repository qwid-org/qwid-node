package node

import (
	"bytes"
	"errors"
	"os"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

func TestMain(m *testing.M) {
	if err := common.SetChainTag([32]byte{1}); err != nil {
		panic(err)
	}
	os.Exit(m.Run())
}

// testTx is a well-formed transfer whose hash matches its body.
func testTx(t *testing.T, amount int64) transactionsDefinition.Transaction {
	t.Helper()
	tx := transactionsDefinition.EmptyTransaction()
	tx.TxParam.ChainID = common.GetChainID()
	tx.TxData.Amount = amount
	tx.TxData.Recipient.ByteValue[0] = 7
	tx.TxParam.Sender.ByteValue[0] = 9
	tx.Height = 3
	tx.GasPrice = 10
	tx.GasUsage = tx.MinGasUsage()
	tx.Signature = common.Signature{ByteValue: make([]byte, common.SignatureLength()+1)}
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	return tx
}

var nonAnswers = [][]byte{
	[]byte("Timeout"),
	[]byte("the node could not read its transaction index - try again"),
	[]byte("Invalid operation"),
	nil,
}

func TestParseTx(t *testing.T) {
	tx := testTx(t, 5)
	reply := append([]byte("TX"), byte(len(LocConfEscrow)))
	reply = append(reply, LocConfEscrow...)
	reply = append(reply, tx.GetBytes()...)
	loc, got, err := parseTx(reply)
	if err != nil || loc != LocConfEscrow || got.Hash != tx.Hash || got.TxData.Amount != 5 {
		t.Fatalf("full reply: loc %q err %v", loc, err)
	}
	if loc, _, err := parseTx([]byte("TX")); err != nil || loc != LocUnknown {
		t.Fatalf("bare TX: %q %v", loc, err)
	}
	for _, r := range nonAnswers {
		if _, _, err := parseTx(r); !errors.Is(err, ErrNoAnswer) {
			t.Fatalf("%q: want ErrNoAnswer, got %v", r, err)
		}
	}
	if _, _, err := parseTx(append(reply, 0)); !errors.Is(err, ErrNoAnswer) {
		t.Fatalf("trailing byte: %v", err)
	}
	odd := append([]byte("TX"), 5)
	odd = append(odd, "weird"...)
	odd = append(odd, tx.GetBytes()...)
	if _, _, err := parseTx(odd); !errors.Is(err, ErrNoAnswer) {
		t.Fatalf("unknown location must be no answer, got %v", err)
	}
}

func TestParseBlock(t *testing.T) {
	var b blocks.Block
	b.BaseBlock.BaseHeader.Height = 4
	b.BaseBlock.BaseHeader.Signature = common.Signature{ByteValue: make([]byte, common.SignatureLength()+1)}
	b.TransactionsHashes = []common.Hash{{1}, {2}}
	got, found, err := parseBlock(append([]byte("BL"), b.GetBytes()...))
	if err != nil || !found || got.BaseBlock.BaseHeader.Height != 4 || len(got.TransactionsHashes) != 2 {
		t.Fatalf("block: found %v err %v", found, err)
	}
	if _, found, err := parseBlock([]byte("BL")); err != nil || found {
		t.Fatalf("bare BL: %v %v", found, err)
	}
	for _, r := range nonAnswers {
		if _, _, err := parseBlock(r); !errors.Is(err, ErrNoAnswer) {
			t.Fatalf("%q: %v", r, err)
		}
	}
}

func TestParseCredit(t *testing.T) {
	r := []byte("CR")
	for _, v := range []int64{15, 1500, 10, 1000} {
		r = append(r, common.GetByteInt64(v)...)
	}
	c, found, err := parseCredit(r)
	if err != nil || !found || c != (Credit{Settled: 15, SettledTime: 1500, Included: 10, IncludedTime: 1000}) {
		t.Fatalf("%+v %v %v", c, found, err)
	}
	if _, found, err := parseCredit([]byte("CR")); err != nil || found {
		t.Fatal("bare CR must be not found")
	}
	for _, r := range append(nonAnswers, []byte("CRED: cannot read the escrow record: x")) {
		if _, _, err := parseCredit(r); !errors.Is(err, ErrNoAnswer) {
			t.Fatalf("%q: %v", r, err)
		}
	}
}

func TestParseVoid(t *testing.T) {
	if _, found, err := parseVoid([]byte("CX")); found || err != nil {
		t.Fatal(found, err)
	}
	if h, found, err := parseVoid(append([]byte("CX"), common.VoidedRecord(77, 1)...)); !found || err != nil || h != 77 {
		t.Fatal(h, found, err)
	}
	for _, r := range []string{"VOID: cannot read the void record: x", "Timeout", "CX1", ""} {
		if _, _, err := parseVoid([]byte(r)); !errors.Is(err, ErrNoAnswer) {
			t.Fatalf("%q: %v", r, err)
		}
	}
}

func TestParseBlockHash(t *testing.T) {
	h := bytes.Repeat([]byte{3}, 32)
	got, found, err := parseBlockHash(h)
	if err != nil || !found || got != [32]byte(h) {
		t.Fatal(found, err)
	}
	if _, found, err := parseBlockHash([]byte("BHAT: no block is stored at height 9")); err != nil || found {
		t.Fatal("no block must be not found", err)
	}
	for _, r := range append(nonAnswers, []byte("BHAT: cannot read the block hash at height 9: x")) {
		if _, _, err := parseBlockHash(r); !errors.Is(err, ErrNoAnswer) {
			t.Fatalf("%q: %v", r, err)
		}
	}
}

func TestParseTip(t *testing.T) {
	tip, err := parseTip(common.TipReply(4, 77))
	if err != nil || tip != (Tip{Height: 77, Seq: 4}) {
		t.Fatal(tip, err)
	}
	if _, err := parseTip(common.TipReply(5, 77)); !errors.Is(err, ErrNoAnswer) {
		t.Fatal("an odd sequence (rewind running) must be no answer")
	}
	for _, r := range nonAnswers {
		if _, err := parseTip(r); !errors.Is(err, ErrNoAnswer) {
			t.Fatalf("%q: %v", r, err)
		}
	}
}

func TestParseAccount(t *testing.T) {
	var addr [20]byte
	addr[0] = 9
	a := account.Account{Balance: 123, Address: addr}
	reply := append([]byte("AC"), account.EncodeAccountReply(addr, a, 2, 3)...)
	got, sent, recv, err := parseAccount(reply)
	if err != nil || got.Balance != 123 || sent != 2 || recv != 3 {
		t.Fatal(got.Balance, sent, recv, err)
	}
	for _, r := range nonAnswers {
		if _, _, _, err := parseAccount(r); !errors.Is(err, ErrNoAnswer) {
			t.Fatalf("%q: %v", r, err)
		}
	}
}

// rpcWith returns an rpcNode whose transport records what it was sent.
func rpcWith(reply []byte) (*rpcNode, *[][]byte) {
	var sent [][]byte
	n := &rpcNode{
		call:  func(m []byte) []byte { sent = append(sent, m); return reply },
		guard: func() error { return nil },
	}
	return n, &sent
}

func TestSubmitRefusesMalformed(t *testing.T) {
	tx := testTx(t, 5)
	raw := tx.GetBytes()
	// The same transaction with another amount under the old hash.
	altered := tx
	altered.TxData.Amount++
	flipped := altered.GetBytes()
	for name, b := range map[string][]byte{
		"two transactions": append(append([]byte{}, raw...), raw...),
		"trailing byte":    append(append([]byte{}, raw...), 0),
		"hash mismatch":    flipped,
		"empty":            nil,
	} {
		n, sent := rpcWith([]byte("transaction sent"))
		if err := n.Submit(b); !errors.Is(err, ErrMalformed) {
			t.Fatalf("%s: want ErrMalformed, got %v", name, err)
		}
		if len(*sent) != 0 {
			t.Fatalf("%s: %d request(s) sent", name, len(*sent))
		}
	}
}

func TestSubmitSendsOnce(t *testing.T) {
	tx := testTx(t, 5)
	n, sent := rpcWith([]byte("transaction sent"))
	if err := n.Submit(tx.GetBytes()); err != nil {
		t.Fatal(err)
	}
	if len(*sent) != 1 {
		t.Fatalf("%d requests", len(*sent))
	}
	n, sent = rpcWith([]byte("transaction rejected: pool full"))
	err := n.Submit(tx.GetBytes())
	if err == nil || err.Error() != "transaction rejected: pool full" || len(*sent) != 1 {
		t.Fatalf("refusal: %v, %d requests", err, len(*sent))
	}
	n, sent = rpcWith([]byte("Timeout"))
	if err := n.Submit(tx.GetBytes()); err == nil || len(*sent) != 1 {
		t.Fatalf("timeout: %v, %d requests", err, len(*sent))
	}
}

func TestSubmitUsesNetworkIDInTransportAndKeepsSignedBytes(t *testing.T) {
	saved := common.GetChainID()
	t.Cleanup(func() { common.SetChainID(saved) })
	for _, id := range []int16{1, 23, 513} {
		common.SetChainID(id)
		tx := testTx(t, 5)
		raw := tx.GetBytes()
		n, sent := rpcWith([]byte("transaction sent"))
		if err := n.Submit(raw); err != nil || len(*sent) != 1 {
			t.Fatalf("chain %d: submit %v, requests %d", id, err, len(*sent))
		}
		line, rest, err := common.BytesWithLenToBytes((*sent)[0])
		if err != nil || len(rest) != 0 || !bytes.HasPrefix(line, append([]byte("TRANtx"), common.GetByteInt16(id)...)) ||
			!bytes.HasSuffix(line, common.BytesToLenAndBytes(raw)) {
			t.Fatalf("wrong TRAN framing for chain %d", id)
		}
	}
}

func TestGuardRefusalIsNoAnswer(t *testing.T) {
	n, sent := rpcWith(common.TipReply(2, 5))
	n.guard = func() error { return errors.New("the node now answers for another network") }
	if _, err := n.Tip(); !errors.Is(err, ErrNoAnswer) {
		t.Fatal(err)
	}
	if len(*sent) != 0 {
		t.Fatal("a request was sent past a refusing guard")
	}
}

func TestFakeChain(t *testing.T) {
	f := NewFake([32]byte{1})
	tx := testTx(t, 5)
	f.AddBlock(tx)
	f.AddBlock()
	tip, _ := f.Tip()
	if tip.Height != 2 || tip.Seq != 0 {
		t.Fatal(tip)
	}
	b1, found, _ := f.Block(1)
	b2, _, _ := f.Block(2)
	if !found || b2.BaseBlock.BaseHeader.PreviousHash != b1.BlockHash || len(b1.TransactionsHashes) != 1 {
		t.Fatal("blocks do not link")
	}
	if loc, _, _ := f.Tx(tx.Hash); loc != LocConfirmed {
		t.Fatal(loc)
	}
	f.FailNext("Tx", ErrNoAnswer)
	if _, _, err := f.Tx(tx.Hash); !errors.Is(err, ErrNoAnswer) {
		t.Fatal("FailNext not applied")
	}
	if _, _, err := f.Tx(tx.Hash); err != nil {
		t.Fatal("FailNext must apply once")
	}
	f.Rewind(1)
	tip, _ = f.Tip()
	if tip.Height != 1 || tip.Seq != 2 {
		t.Fatal(tip)
	}
	if _, found, _ := f.BlockHash(2); found {
		t.Fatal("block 2 survived the rewind")
	}
}
