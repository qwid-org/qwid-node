package transactionServices

import (
	"bytes"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/message"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Audit 2026-12-05 NETWORK-02: one st request naming a stored 4 MB body 64
// times made the node load and queue 64 copies (2.75 GB). st and bt answers
// are de-duplicated and stop at one message's byte budget; the unsigned
// fields that let a sender inflate its own body are cleared on receipt.

// sentAnswers drains the send channel and returns, per sent message, the
// hashes of the transactions it carries.
func sentAnswers(t *testing.T, ch chan []byte) [][][]byte {
	t.Helper()
	out := [][][]byte{}
	for {
		select {
		case raw := <-ch:
			isValid, amsg := message.CheckValidMessage(raw[4:])
			if !isValid {
				t.Fatal("an answer does not decode")
			}
			hashes := [][]byte{}
			for _, items := range amsg.(message.TransactionsMessage).GetTransactionsBytes() {
				for _, b := range items {
					tx, _, err := (&transactionsDefinition.Transaction{}).GetFromBytes(b)
					if err != nil {
						t.Fatal(err)
					}
					hashes = append(hashes, tx.Hash.GetBytes())
				}
			}
			out = append(out, hashes)
		case <-time.After(200 * time.Millisecond):
			return out
		}
	}
}

func storedBodies(t *testing.T, prefix []byte, n, optData int) [][]byte {
	t.Helper()
	hashes := [][]byte{}
	for i := 0; i < n; i++ {
		tx := bigTx(byte(0x60+i), optData)
		if err := tx.StoreToDBPoolTx(prefix); err != nil {
			t.Fatal(err)
		}
		hashes = append(hashes, tx.Hash.GetBytes())
	}
	return hashes
}

func repeatHash(h []byte, n int) [][]byte {
	out := make([][]byte, n)
	for i := range out {
		out[i] = h
	}
	return out
}

func countItems(answers [][][]byte) int {
	n := 0
	for _, a := range answers {
		n += len(a)
	}
	return n
}

func TestStAnswerDeduplicatesHashes(t *testing.T) {
	withBxTestDB(t)
	ch := withSendChan(t)
	h := storedBodies(t, common.TransactionPoolHashesDBPrefix[:], 1, 4<<20)[0]
	req, _ := GenerateTransactionMsgGT(repeatHash(h, 64), []byte("st"), tcpip.TransactionTopic)
	OnMessage([4]byte{10, 92, 1, 1}, req.GetBytes())
	answers := sentAnswers(t, ch)
	if len(answers) != 1 || countItems(answers) != 1 || !bytes.Equal(answers[0][0], h) {
		t.Fatalf("one body named 64 times was answered with %d message(s), %d item(s); want it once", len(answers), countItems(answers))
	}

	// The body is loaded once, not once per naming.
	loads := 0
	b := newAnswerBudget()
	got := b.collect(repeatHash(h, 64), func(hs []byte) (transactionsDefinition.Transaction, bool) {
		loads++
		return loadForSt(hs)
	})
	if loads != 1 || len(got) != 1 {
		t.Fatalf("one body named 64 times was loaded %d time(s), collected %d time(s)", loads, len(got))
	}
}

func TestStAnswerStopsAtByteBudget(t *testing.T) {
	withBxTestDB(t)
	ch := withSendChan(t)
	// Six distinct 3 MB bodies, 18 MB in all: four fit the 12 MiB budget.
	hashes := storedBodies(t, common.TransactionPoolHashesDBPrefix[:], 6, 3_000_000)
	req, _ := GenerateTransactionMsgGT(hashes, []byte("st"), tcpip.TransactionTopic)
	OnMessage([4]byte{10, 92, 1, 2}, req.GetBytes())
	answers := sentAnswers(t, ch)
	if len(answers) != 1 {
		t.Fatalf("the answer went out in %d messages, want one budget", len(answers))
	}
	if countItems(answers) != 4 {
		t.Fatalf("the answer carries %d bodies, want the 4 that fit %d bytes", countItems(answers), common.MaxTxMessageBytes)
	}
	for i, h := range answers[0] {
		if !bytes.Equal(h, hashes[i]) {
			t.Fatalf("body %d of the answer is not the %d-th requested", i, i)
		}
	}

	// Many small distinct bodies are all answered.
	small := storedBodies(t, common.TransactionDBPrefix[:], 30, 100)
	req, _ = GenerateTransactionMsgGT(small, []byte("st"), tcpip.TransactionTopic)
	OnMessage([4]byte{10, 92, 1, 3}, req.GetBytes())
	if n := countItems(sentAnswers(t, ch)); n != len(small) {
		t.Fatalf("%d of %d small distinct bodies were answered", n, len(small))
	}
}

func TestBtAnswerDeduplicatesAndBudgets(t *testing.T) {
	withBxTestDB(t)
	ch := withSendChan(t)
	big := storedBodies(t, common.TransactionDBPrefix[:], 6, 3_000_000)
	// Every hash named twice: the first four distinct bodies fit.
	request := append(append([][]byte{}, big...), big...)
	req, _ := GenerateTransactionMsgGT(request, []byte("bt"), tcpip.TransactionTopic)
	OnMessage([4]byte{10, 92, 1, 4}, req.GetBytes())
	answers := sentAnswers(t, ch)
	if len(answers) != 1 || countItems(answers) != 4 {
		t.Fatalf("bt answered with %d message(s), %d bodies; want one message of 4 distinct bodies", len(answers), countItems(answers))
	}
	for i, h := range answers[0] {
		if !bytes.Equal(h, big[i]) {
			t.Fatalf("body %d of the answer is not the %d-th requested", i, i)
		}
	}
}

func TestGossipedTransactionStoredWithoutUnsignedFields(t *testing.T) {
	k := admitSender(t, 1_000_000_000_000)
	tx := k.signed(t, m1Transfer(k.addr, 5_000_000, 1))
	h := append([]byte{}, tx.Hash.GetBytes()...)
	tx.OutputLogs = bytes.Repeat([]byte{'x'}, 4<<20)
	tx.ContractAddress = admitAddr(0x77)

	OnMessage([4]byte{10, 92, 1, 5}, m1Gossip(t, tcpip.TransactionTopic, tx))

	stored, err := transactionsDefinition.LoadFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], h)
	if err != nil {
		t.Fatal("the validly signed transaction was not admitted:", err)
	}
	if len(stored.OutputLogs) != 0 || stored.ContractAddress.ByteValue != ([common.AddressLength]byte{}) {
		t.Fatalf("stored with %d bytes of OutputLogs and contract address %x", len(stored.OutputLogs), stored.ContractAddress.GetBytes())
	}
	if !bytes.Equal(stored.Hash.GetBytes(), h) || !stored.HashMatchesBody() {
		t.Fatal("the stored transaction changed its hash")
	}
}

// The sync path (bx) clears them too.
func TestSyncBodyStoredWithoutUnsignedFields(t *testing.T) {
	withBxTestDB(t)
	common.IsSyncing.Store(false)
	ClearExpectedTxBodies()
	t.Cleanup(ClearExpectedTxBodies)
	tx := keylessTx(t, 0xC1)
	tx.OutputLogs = bytes.Repeat([]byte{'x'}, 1<<20)
	ExpectTxBodies([][]byte{tx.Hash.GetBytes()})

	OnMessage([4]byte{10, 92, 1, 6}, bxMessage(tx))

	stored, err := transactionsDefinition.LoadFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], tx.Hash.GetBytes())
	if err != nil {
		t.Fatal("the requested body was not stored:", err)
	}
	if len(stored.OutputLogs) != 0 {
		t.Fatalf("a sync body was stored with %d bytes of OutputLogs", len(stored.OutputLogs))
	}
}
