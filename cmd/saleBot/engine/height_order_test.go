package engine

import (
	"testing"

	"github.com/qwid-org/qwid-node/cmd/saleBot/qwid"
	"github.com/qwid-org/qwid-node/cmd/saleBot/store"
)

// callQwid records Height and Location calls. Other methods use the embedded client.
type callQwid struct {
	*fakeQwid
	ops []string
}

var _ qwid.Client = (*callQwid)(nil)

func (q *callQwid) Height() (int64, error) {
	q.ops = append(q.ops, "height")
	return q.fakeQwid.Height()
}

func (q *callQwid) Tip() (int64, uint64, error) {
	q.ops = append(q.ops, "height")
	return q.fakeQwid.Tip()
}

func (q *callQwid) Location(h [32]byte) (qwid.Location, error) {
	q.ops = append(q.ops, "location")
	return q.fakeQwid.Location(h)
}

// A pass that reads a delivery's status reads the QWID height first, so the
// height the status is judged with is not from a later chain.
func TestSignedPassReadsHeightBeforeStatus(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 500*1e8)
	h.step()
	h.step()
	signed := h.rec(1)
	if signed.State != store.StateSigned {
		t.Fatalf("not signed: %+v", signed)
	}
	h.q.loc[signed.QwidTxHash] = qwid.LocUnknown
	rec := &callQwid{fakeQwid: h.q}
	h.e.q = rec

	h.step()
	heightAt, statusAt := -1, -1
	for i, op := range rec.ops {
		if op == "height" && heightAt < 0 {
			heightAt = i
		}
		if op == "location" && statusAt < 0 {
			statusAt = i
		}
	}
	if statusAt < 0 {
		t.Fatal("pass read no delivery status")
	}
	if heightAt < 0 || heightAt > statusAt {
		t.Fatalf("height at %d, status at %d, calls %v", heightAt, statusAt, rec.ops)
	}
}

// A pass that reads no delivery status does not ask the node for its height.
func TestPassWithNoStatusDoesNotReadHeight(t *testing.T) {
	h := newHarness(t)
	rec := &callQwid{fakeQwid: h.q}
	h.e.q = rec
	h.step()
	for _, op := range rec.ops {
		if op == "height" || op == "location" {
			t.Fatalf("node call %q with nothing to judge: %v", op, rec.ops)
		}
	}
}
