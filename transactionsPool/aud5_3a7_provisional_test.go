package transactionsPool

import (
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// AUD5-3A-7 (design section 6, CRYPTOIMPL-03): a requested sync body that
// failed Verify when it arrived is PROVISIONAL. The marks are bounded by the
// caller's limit and leave with the body's solicited record - at inclusion
// (ForgetSolicitedBodies) or at the sweep of an expired record - or when a
// verifying copy replaces the body (ClearProvisional, StoreVerifiedBody).

func provisionalHash(marker byte) []byte { return pricedTx(marker, 1).Hash.GetBytes() }

func TestProvisionalBound(t *testing.T) {
	withBodiesDB(t)
	withMainPool(t)
	a, b, c, d := provisionalHash(0x71), provisionalHash(0x72), provisionalHash(0x73), provisionalHash(0x74)
	for _, h := range [][]byte{a, b, c} {
		if !PoolsTx.MarkProvisional(h, 3) {
			t.Fatalf("mark %x refused below the limit", h[:2])
		}
	}
	if !PoolsTx.MarkProvisional(a, 3) {
		t.Fatal("a hash already marked was refused at the limit")
	}
	if PoolsTx.MarkProvisional(d, 3) {
		t.Fatal("a fourth mark was taken past the limit 3")
	}
	if PoolsTx.IsProvisional(d) || PoolsTx.ProvisionalCount() != 3 {
		t.Fatalf("after the refusal: %d marks, refused one provisional %v", PoolsTx.ProvisionalCount(), PoolsTx.IsProvisional(d))
	}
	PoolsTx.ClearProvisional(a)
	if PoolsTx.IsProvisional(a) || !PoolsTx.MarkProvisional(d, 3) {
		t.Fatal("ClearProvisional did not free a place")
	}

	// Inclusion: the solicited record and the mark go together.
	now := time.Now()
	saved := SweepNow
	SweepNow = func() time.Time { return now }
	t.Cleanup(func() { SweepNow = saved })
	PoolsTx.KeepSolicitedBody(b, now)
	PoolsTx.ForgetSolicitedBodies([]common.Hash{common.GetHashFromBytes(b)})
	if PoolsTx.IsProvisional(b) {
		t.Fatal("ForgetSolicitedBodies left the provisional mark")
	}

	// The sweep of an expired solicited record: mark and body go.
	putD0(t, c)
	PoolsTx.KeepSolicitedBody(c, now)
	now = now.Add(common.SolicitedBodyWindow - time.Second)
	PoolsTx.SweepReleasedBodies()
	if !PoolsTx.IsProvisional(c) || !hasD0(c) {
		t.Fatal("the sweep took a provisional body inside its window")
	}
	now = now.Add(2 * time.Second)
	PoolsTx.SweepReleasedBodies()
	if PoolsTx.IsProvisional(c) || hasD0(c) {
		t.Fatalf("after the window: mark %v, body %v", PoolsTx.IsProvisional(c), hasD0(c))
	}
	if n := PoolsTx.ProvisionalCount(); n != 1 { // d, never solicited here
		t.Fatalf("%d marks left, want 1", n)
	}
	// The other pools keep none.
	if PoolTxEscrow.MarkProvisional(a, 3) {
		t.Fatal("the escrow pool took a provisional mark")
	}
}

func TestDropProvisionalBodyNoBanNoBT(t *testing.T) {
	withBodiesDB(t)
	withMainPool(t)
	h := provisionalHash(0x75)
	putD0(t, h)
	PoolsTx.KeepSolicitedBody(h, time.Now())
	if !PoolsTx.MarkProvisional(h, 10) {
		t.Fatal("mark refused")
	}
	DropProvisionalBody(h)
	if hasD0(h) {
		t.Fatal("the provisional body is still in D0")
	}
	if transactionsDefinition.CheckFromDBPoolTx(common.BadTransactionDBPrefix[:], h) {
		t.Fatal("the dropped provisional body was copied to the bad-transaction DB")
	}
	for name, p := range map[string]*TransactionPool{"main": PoolsTx, "escrow": PoolTxEscrow, "multisig": PoolTxMultiSign} {
		if n := p.BanCount(h); n != 0 {
			t.Fatalf("the %s pool ban-counted the hash %d time(s)", name, n)
		}
	}
	// The mark stays until its solicited record goes: the bad-DB fallback
	// and the sync re-request still know the hash.
	if !PoolsTx.IsProvisional(h) {
		t.Fatal("dropping the body ended the provisional mark")
	}

	// A body that is not (or no longer) provisional is not the drop's.
	g := provisionalHash(0x76)
	putD0(t, g)
	DropProvisionalBody(g)
	if !hasD0(g) {
		t.Fatal("DropProvisionalBody deleted a body that is not provisional")
	}
}
