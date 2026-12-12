package transactionServices

import (
	"testing"

	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// answerSink captures what st and bt answer: every frame sent to the
// transaction topic's channel, with a requester that reads fast enough never
// to look congested.
func answerSink(t *testing.T) chan []byte {
	t.Helper()
	services.SendMutexTx.Lock()
	saved := services.SendChanTx
	ch := make(chan []byte, 4096)
	services.SendChanTx = ch
	services.SendMutexTx.Unlock()
	savedCongested := requesterCongested
	requesterCongested = func([4]byte) bool { return false }
	t.Cleanup(func() {
		requesterCongested = savedCongested
		services.SendMutexTx.Lock()
		services.SendChanTx = saved
		services.SendMutexTx.Unlock()
	})
	return ch
}

// servingEveryHash makes st and bt find body for every hash asked.
func servingEveryHash(t *testing.T, body transactionsDefinition.Transaction) {
	t.Helper()
	savedSt, savedBt := loadStBody, loadBtBody
	serve := func([]byte) (transactionsDefinition.Transaction, bool) { return body, true }
	loadStBody, loadBtBody = serve, serve
	t.Cleanup(func() { loadStBody, loadBtBody = savedSt, savedBt })
}

func withRunBatchBytes(t *testing.T, n int) {
	t.Helper()
	saved := transactionsPool.RunPayerBytes
	transactionsPool.RunPayerBytes = func() int { return n }
	t.Cleanup(func() { transactionsPool.RunPayerBytes = saved })
}

// R2-NETWORK-05: st and bt answers are bounded per request, and nothing
// bounds what one source is answered over time. A requester that reads fast
// enough to keep its send queue uncongested, within the sync class's message
// rate (100 per 10 s), is answered every request. One source is answered at
// most two batches' bodies (2 x RunPayerBytes) per minute.
func TestBodyAnswersBoundedPerSource(t *testing.T) {
	ch := answerSink(t)
	body := budgetTxs(t, 200_000, 1)[0]
	size := len(body.GetBytes()) + 4
	withRunBatchBytes(t, 10*size)
	servingEveryHash(t, body)

	src := [4]byte{203, 0, 113, 40}
	const requests = 60 // in one minute: well within the sync class's rate
	for i := 0; i < requests; i++ {
		head := "bt"
		if i%2 == 0 {
			head = "st"
		}
		req, err := GenerateTransactionMsgGT(distinctHashes(1), []byte(head), tcpip.TransactionTopic)
		if err != nil {
			t.Fatal(err)
		}
		OnMessage(src, req.GetBytes())
	}
	answers := len(ch)
	allowance := 2 * transactionsPool.RunPayerBytes()
	// One answer may cross the allowance: it is checked before an answer is
	// built and charged after.
	if answers*size > allowance+size {
		t.Fatalf("one source was answered %d bodies (%d bytes) in a minute, want at most %d bytes and one answer",
			answers, answers*size, allowance)
	}
}
