package transactionServices

import (
	"testing"
	"time"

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
	answerAllowanceMutex.Lock()
	savedAllowances := answerAllowances
	answerAllowances = map[[4]byte]*verifyWindow{}
	answerAllowanceMutex.Unlock()
	t.Cleanup(func() {
		requesterCongested = savedCongested
		answerAllowanceMutex.Lock()
		answerAllowances = savedAllowances
		answerAllowanceMutex.Unlock()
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

// answerClock moves the allowance's clock by hand.
func answerClock(t *testing.T) *time.Time {
	t.Helper()
	now := time.Unix(1_800_000_000, 0)
	saved := answerAllowanceNow
	answerAllowanceNow = func() time.Time { return now }
	t.Cleanup(func() { answerAllowanceNow = saved })
	return &now
}

func askBodies(t *testing.T, src [4]byte, head string, n int) {
	t.Helper()
	req, err := GenerateTransactionMsgGT(distinctHashes(n), []byte(head), tcpip.TransactionTopic)
	if err != nil {
		t.Fatal(err)
	}
	OnMessage(src, req.GetBytes())
}

// An honest requester fetching a full batch's bodies at its pacer's pace
// (one request per 200 ms) is answered every request, and so is a second
// batch in the same minute; a third is skipped, nobody charged, and the next
// window answers again.
func TestHonestBatchWithinAnswerAllowance(t *testing.T) {
	ch := answerSink(t)
	now := answerClock(t)
	body := budgetTxs(t, 210_000, 1)[0]
	const perRequest, requestsPerBatch = 4, 10
	withRunBatchBytes(t, perRequest*requestsPerBatch*(len(body.GetBytes())+4))
	servingEveryHash(t, body)
	charges := 0
	savedCharge := penalizeSource
	penalizeSource = func([4]byte) { charges++ }
	t.Cleanup(func() { penalizeSource = savedCharge })

	src := [4]byte{203, 0, 113, 41}
	for i := 0; i < 2*requestsPerBatch; i++ {
		askBodies(t, src, "bt", perRequest)
		*now = now.Add(200 * time.Millisecond)
	}
	if got := len(ch); got != 2*requestsPerBatch {
		t.Fatalf("two batches in one minute: %d of %d requests answered", got, 2*requestsPerBatch)
	}
	for i := 0; i < requestsPerBatch; i++ {
		askBodies(t, src, "st", perRequest)
		*now = now.Add(200 * time.Millisecond)
	}
	if got := len(ch); got != 2*requestsPerBatch {
		t.Fatalf("a third batch in the same minute had %d request(s) answered, want none", got-2*requestsPerBatch)
	}
	if charges != 0 {
		t.Fatalf("charged %d time(s)", charges)
	}
	*now = now.Add(answerAllowanceWindow)
	askBodies(t, src, "bt", perRequest)
	if got := len(ch); got != 2*requestsPerBatch+1 {
		t.Fatal("the next window did not answer")
	}
	// Another source has its own allowance.
	askBodies(t, [4]byte{203, 0, 113, 42}, "st", perRequest)
	if got := len(ch); got != 2*requestsPerBatch+2 {
		t.Fatal("another source was not answered")
	}
}

func TestAnswerAllowanceSourcesBound(t *testing.T) {
	answerSink(t)
	now := answerClock(t)
	start := *now
	for i := 0; i <= maxAnswerAllowanceSources; i++ {
		chargeAnswer([4]byte{100, 64, byte(i >> 8), byte(i)}, 1)
		*now = now.Add(time.Millisecond)
	}
	answerAllowanceMutex.Lock()
	n := len(answerAllowances)
	_, oldest := answerAllowances[[4]byte{100, 64, 0, 0}]
	answerAllowanceMutex.Unlock()
	if n != maxAnswerAllowanceSources || oldest {
		t.Fatalf("%d windows held, oldest kept %v; want the bound %d and the oldest evicted", n, oldest, maxAnswerAllowanceSources)
	}
	// Expired windows go first.
	answerAllowanceMutex.Lock()
	answerAllowances[[4]byte{100, 64, 0, 5}].start = start.Add(-answerAllowanceWindow)
	answerAllowanceMutex.Unlock()
	chargeAnswer([4]byte{100, 65, 0, 0}, 1)
	answerAllowanceMutex.Lock()
	_, expired := answerAllowances[[4]byte{100, 64, 0, 5}]
	_, live := answerAllowances[[4]byte{100, 64, 0, 1}]
	n = len(answerAllowances)
	answerAllowanceMutex.Unlock()
	if expired || !live || n != maxAnswerAllowanceSources {
		t.Fatalf("expired kept %v, oldest live kept %v, %d windows", expired, live, n)
	}
}
