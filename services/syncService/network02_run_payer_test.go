package syncServices

import (
	"testing"

	"github.com/qwid-org/qwid-node/services/transactionServices"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// NETWORK-02: the bodies a verified run header lists are charged, when bx
// stores them, to the delegated account that produced the header (1 here),
// never to the bucket of unlisted expectations (0).
func TestRunBodiesChargedToTheHeadersProducer(t *testing.T) {
	chain, k, _ := withBodyFetch(t)
	batch, bodies := bodyBatch(t, k, chain[60], 2, 0xD5)
	before1, before0 := transactionsPool.PoolsTx.RunCharged(1), transactionsPool.PoolsTx.RunCharged(0)
	recordHeaderRequest(requestedPeer, 60, 70)
	OnMessage(requestedPeer, shMessage(heightsFrom(61, 5), batch))
	transactionServices.OnMessage(bodyServer, n01Bx(bodies...))
	want := 0
	for _, b := range bodies {
		want += len(b.GetBytes())
	}
	if got := transactionsPool.PoolsTx.RunCharged(1) - before1; got != want {
		t.Fatalf("the producer's account is charged %d bytes for the run's bodies, want %d", got, want)
	}
	if got := transactionsPool.PoolsTx.RunCharged(0) - before0; got != 0 {
		t.Fatalf("%d bytes of listed run bodies were charged to no producer", got)
	}
}
