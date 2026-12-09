package transactionServices

import (
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/message"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// AUD-FINAL I2: live missing-transaction recovery under a full pool. A
// non-producer asks for a live block's missing bodies with "st"; the answers
// come back as "tx" and used to go through the gossip admission, whose
// full-pool guard refused a cheaper transaction without storing its body - so
// the block could never be applied.

func withSendChan(t *testing.T) chan []byte {
	t.Helper()
	services.SendMutexTx.Lock()
	saved := services.SendChanTx
	ch := make(chan []byte, 16)
	services.SendChanTx = ch
	services.SendMutexTx.Unlock()
	// These tests read the answers off the channel and hold no connection
	// to the requester, which QueueCongested reads as "no send path".
	savedCongested := requesterCongested
	requesterCongested = func([4]byte) bool { return false }
	t.Cleanup(func() {
		requesterCongested = savedCongested
		services.SendMutexTx.Lock()
		services.SendChanTx = saved
		services.SendMutexTx.Unlock()
		ClearExpectedTxBodies()
		clearLiveExpected()
	})
	return ch
}

func blockHolding(hashes ...[]byte) blocks.Block {
	var bl blocks.Block
	for _, h := range hashes {
		bl.TransactionsHashes = append(bl.TransactionsHashes, common.GetHashFromBytes(h))
	}
	return bl
}

func TestStAnswerStoresCheapBodyUnderFullPool(t *testing.T) {
	k := admitSender(t, 1_000_000_000_000)
	withSendChan(t)
	fillPool(t, 2, 2, 5)
	cheap := k.signed(t, pricedTransfer(k, 1, 1))
	h := cheap.Hash.GetBytes()
	peer := [4]byte{10, 79, 1, 1}

	// Unsolicited: the full pool refuses it and stores nothing.
	OnMessage(peer, m1Gossip(t, tcpip.TransactionTopic, cheap))
	if inD0(h) {
		t.Fatal("an unsolicited cheap transaction was stored under a full pool")
	}
	if len(blocks.IsAllTransactions(blockHolding(h))) != 1 {
		t.Fatal("block should miss the cheap transaction")
	}

	// The block holding it asks for it with st; the answer is stored.
	SendGT(peer, [][]byte{h}, "st")
	OnMessage(peer, m1Gossip(t, tcpip.TransactionTopic, cheap))
	if !inD0(h) {
		t.Fatal("the answer to our st was not stored under a full pool")
	}
	if missing := blocks.IsAllTransactions(blockHolding(h)); len(missing) != 0 {
		t.Fatal("the block still misses the solicited transaction")
	}
	if transactionsPool.PoolsTx.TransactionExists(h) {
		t.Error("a non-outbidding solicited transaction entered the full pool")
	}

	// The expectation is consumed: a second unsolicited copy of another
	// cheap transaction is refused again.
	other := k.signed(t, pricedTransfer(k, 1, 2))
	OnMessage(peer, m1Gossip(t, tcpip.TransactionTopic, other))
	if inD0(other.Hash.GetBytes()) {
		t.Fatal("an unsolicited cheap transaction was stored after an st answer")
	}
}

// A forged answer does not consume the expectation: the honest answer that
// follows is still stored.
func TestStForgedAnswerKeepsExpectation(t *testing.T) {
	victim, forger := m1NewKey(t), m1NewKey(t)
	m1Fund(t, []common.Address{victim.addr})
	victim.register(t)
	withSendChan(t)
	countPenalties(t)
	fillPool(t, 2, 2, 5)
	forged := m1Forged(t, victim, forger)
	SendGT([4]byte{10, 79, 2, 1}, [][]byte{forged.Hash.GetBytes()}, "st")
	OnMessage([4]byte{10, 79, 2, 1}, m1Gossip(t, tcpip.TransactionTopic, forged))
	if inD0(forged.Hash.GetBytes()) {
		t.Fatal("a forged st answer was stored")
	}
	if !liveExpected(forged.Hash.GetBytes()) {
		t.Fatal("a forged answer consumed the expectation")
	}
}

// The sync set's clear (a sync round that found nothing missing) does not
// forget live st requests.
func TestStExpectationSurvivesSyncClear(t *testing.T) {
	k := admitSender(t, 1_000_000_000_000)
	withSendChan(t)
	fillPool(t, 2, 2, 5)
	cheap := k.signed(t, pricedTransfer(k, 1, 1))
	SendGT([4]byte{10, 79, 3, 1}, [][]byte{cheap.Hash.GetBytes()}, "st")
	ClearExpectedTxBodies()
	OnMessage([4]byte{10, 79, 3, 1}, m1Gossip(t, tcpip.TransactionTopic, cheap))
	if !inD0(cheap.Hash.GetBytes()) {
		t.Fatal("a sync clear dropped the live st expectation")
	}
}

// A solicited body is kept by the D0 sweep while its block may still be
// applied (the expectation window), even when the pool released its hash; once
// the window passed and nothing references it, the sweep deletes it.
func TestSolicitedBodySurvivesSweepWithinWindow(t *testing.T) {
	k := admitSender(t, 1_000_000_000_000)
	withSendChan(t)
	fillPool(t, 2, 2, 5)
	cheap := k.signed(t, pricedTransfer(k, 1, 1))
	h := cheap.Hash.GetBytes()
	SendGT([4]byte{10, 79, 4, 1}, [][]byte{h}, "st")
	OnMessage([4]byte{10, 79, 4, 1}, m1Gossip(t, tcpip.TransactionTopic, cheap))
	if !inD0(h) {
		t.Fatal("not stored")
	}
	// The hash was also pooled and evicted elsewhere: released.
	transactionsPool.PoolsTx.ReleaseForTest(h)
	transactionsPool.PoolsTx.SweepReleasedBodies()
	if !inD0(h) {
		t.Fatal("the sweep deleted a solicited body inside its window")
	}
	saved := transactionsPool.SweepNow
	transactionsPool.SweepNow = func() time.Time { return time.Now().Add(expectedBodyForget + time.Minute) }
	t.Cleanup(func() { transactionsPool.SweepNow = saved })
	transactionsPool.PoolsTx.SweepReleasedBodies()
	if inD0(h) {
		t.Fatal("an unreferenced solicited body outlived its window")
	}
}

// The st answer is pinned to the transaction topic: a request under another
// field is answered under TT, the only field the requester's tx handler takes.
func TestStAnsweredUnderTransactionTopic(t *testing.T) {
	k := admitSender(t, 1_000_000_000_000)
	ch := withSendChan(t)
	tx := k.signed(t, pricedTransfer(k, 5, 1))
	if err := tx.StoreToDBPoolTx(common.TransactionPoolHashesDBPrefix[:]); err != nil {
		t.Fatal(err)
	}
	req, _ := GenerateTransactionMsgGT([][]byte{tx.Hash.GetBytes()}, []byte("st"), tcpip.NonceTopic)
	OnMessage([4]byte{10, 79, 5, 1}, req.GetBytes())
	select {
	case out := <-ch:
		isValid, amsg := message.CheckValidMessage(out[4:])
		if !isValid {
			t.Fatal("answer does not decode")
		}
		fields := amsg.(message.TransactionsMessage).GetTransactionsBytes()
		if len(fields) != 1 || len(fields[tcpip.TransactionTopic]) != 1 {
			t.Fatalf("st answered under fields %v, want TT only", keysOf(fields))
		}
	case <-time.After(time.Second):
		t.Fatal("no answer sent")
	}
}

func keysOf(m map[[2]byte][][]byte) []string {
	out := []string{}
	for k := range m {
		out = append(out, string(k[:]))
	}
	return out
}
