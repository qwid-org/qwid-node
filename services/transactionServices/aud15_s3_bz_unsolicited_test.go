package transactionServices

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Audit 2026-12-15 S3: a compressed answer (bz) is inflated only for a source
// this node asked for bodies a short while ago. An unsolicited one is dropped
// before any decompression, uncharged.

func bzOfOneTx(t *testing.T) []byte {
	t.Helper()
	sigBytes := make([]byte, 700)
	sigBytes[0] = 1
	sig, err := common.GetSignatureFromBytes(sigBytes, common.EmptyAddress())
	if err != nil {
		t.Fatal(err)
	}
	tx := transactionsDefinition.Transaction{
		TxParam:   transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: common.EmptyAddress(), Nonce: 7},
		TxData:    transactionsDefinition.TxData{Recipient: common.EmptyAddress(), Amount: 1},
		Height:    1,
		Signature: sig,
	}
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	bx, err := GenerateTransactionMsg([]transactionsDefinition.Transaction{tx}, []byte("bx"), tcpip.TransactionTopic)
	if err != nil {
		t.Fatal(err)
	}
	bz, err := compressToBz(bx.GetBytes(), tcpip.TransactionTopic)
	if err != nil {
		t.Fatal(err)
	}
	return bz
}

func TestUnsolicitedBzIsNotInflated(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	var inflations atomic.Int64
	saved, savedNow := inflateBz, bodyAskNow
	inflateBz = func(items map[[2]byte][][]byte) ([]byte, error) {
		inflations.Add(1)
		return saved(items)
	}
	now := time.Now()
	bodyAskNow = func() time.Time { return now }
	resetBodyAsksForTest()
	t.Cleanup(func() {
		inflateBz, bodyAskNow = saved, savedNow
		resetBodyAsksForTest()
	})
	stranger, asked := [4]byte{203, 0, 113, 61}, [4]byte{203, 0, 113, 62}
	bz := bzOfOneTx(t)

	before := atomic.LoadUint64(&unsolicitedBodies)
	OnMessage(stranger, bz)
	if n := inflations.Load(); n != 0 {
		t.Fatalf("a bz from a source we asked nothing was inflated %d time(s)", n)
	}
	if atomic.LoadUint64(&unsolicitedBodies) == before {
		t.Fatal("the dropped bz was not counted as unsolicited")
	}

	noteBodyAsk(asked)
	OnMessage(asked, bz)
	if n := inflations.Load(); n != 1 {
		t.Fatalf("a bz from a source we asked for bodies was inflated %d time(s), want 1", n)
	}
	OnMessage(stranger, bz)
	if n := inflations.Load(); n != 1 {
		t.Fatal("another source's request let a stranger's bz through")
	}

	// The request is remembered for bodyAskWindow, no longer.
	now = now.Add(bodyAskWindow + time.Second)
	OnMessage(asked, bz)
	if n := inflations.Load(); n != 1 {
		t.Fatal("a bz was inflated after the request's window")
	}
}

func TestBodyAskTableIsBounded(t *testing.T) {
	resetBodyAsksForTest()
	t.Cleanup(resetBodyAsksForTest)
	for i := 0; i < maxBodyAsks+100; i++ {
		noteBodyAsk([4]byte{11, byte(i >> 16), byte(i >> 8), byte(i)})
	}
	bodyAsks.Lock()
	n := len(bodyAsks.at)
	bodyAsks.Unlock()
	if n > maxBodyAsks {
		t.Fatalf("%d sources remembered, bound %d", n, maxBodyAsks)
	}
}
