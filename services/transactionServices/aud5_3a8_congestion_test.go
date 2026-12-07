package transactionServices

import (
	"bytes"
	"net"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/tcpip"
)

// productionRequesterCongested is the package's own default congestion
// check, taken at package initialisation, before any test replaces it.
var productionRequesterCongested = requesterCongested

func droppedSendTotal() int64 {
	sendDropMutex.Lock()
	defer sendDropMutex.Unlock()
	return sendDropTotal
}

// TestSendChannelCongestedReadsRequesterQueue (AUD5-3A-8, NETWORK-03): st and
// bt answers are skipped for a requester whose OWN send queue is above half
// its bound; another requester is answered. The global send channel no longer
// fills - the queues are per connection - so reading it would never skip.
func TestSendChannelCongestedReadsRequesterQueue(t *testing.T) {
	withBxTestDB(t)
	ch := withSendChan(t)
	requesterCongested = productionRequesterCongested

	slow := [4]byte{10, 93, 1, 1}
	fast := [4]byte{10, 93, 1, 2}
	senders := tcpip.SenderCountForTest()
	slowConn, slowPeer := net.Pipe() // the slow requester never reads
	fastConn, fastPeer := net.Pipe()
	removeSlow := tcpip.ConnectForTest(tcpip.TransactionTopic, slow, slowConn)
	removeFast := tcpip.ConnectForTest(tcpip.TransactionTopic, fast, fastConn)
	t.Cleanup(func() {
		removeSlow()
		removeFast()
		slowPeer.Close()
		fastPeer.Close()
		deadline := time.Now().Add(5 * time.Second)
		for tcpip.SenderCountForTest() > senders && time.Now().Before(deadline) {
			time.Sleep(5 * time.Millisecond)
		}
	})
	if n := tcpip.QueueFramesForTest(tcpip.TransactionTopic, slow, 40, []byte("tx-queued")); n != 40 {
		t.Fatalf("queued %d frames for the slow requester", n)
	}

	h := storedBodies(t, common.TransactionPoolHashesDBPrefix[:], 1, 100)[0]
	for _, kind := range []string{"st", "bt"} {
		req, err := GenerateTransactionMsgGT([][]byte{h}, []byte(kind), tcpip.TransactionTopic)
		if err != nil {
			t.Fatal(err)
		}
		before := droppedSendTotal()
		OnMessage(slow, req.GetBytes())
		if n := countItems(sentAnswers(t, ch)); n != 0 {
			t.Fatalf("%s from the congested requester was answered (%d item(s))", kind, n)
		}
		if droppedSendTotal() != before+1 {
			t.Fatalf("%s from the congested requester: the skip was not counted", kind)
		}
		// A requester with no send path is not answered either: the answer
		// could not leave.
		before = droppedSendTotal()
		OnMessage([4]byte{10, 93, 1, 9}, req.GetBytes())
		if n := countItems(sentAnswers(t, ch)); n != 0 {
			t.Fatalf("%s from a requester with no send path was answered (%d item(s))", kind, n)
		}
		if droppedSendTotal() != before+1 {
			t.Fatalf("%s from a requester with no send path: the skip was not counted", kind)
		}
		OnMessage(fast, req.GetBytes())
		answers := sentAnswers(t, ch)
		if countItems(answers) != 1 || !bytes.Equal(answers[0][0], h) {
			t.Fatalf("%s from another requester: %d item(s), want its body", kind, countItems(answers))
		}
	}
}
