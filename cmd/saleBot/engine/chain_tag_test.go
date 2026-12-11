package engine

import (
	"errors"
	"fmt"
	"testing"

	"github.com/qwid-org/qwid-node/cmd/saleBot/qwid"
	"github.com/qwid-org/qwid-node/cmd/saleBot/store"
	"github.com/qwid-org/qwid-node/common"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
)

// Stage 2A fix round 1: the node restarts on another network between two
// reads of one pass (Location answered on ours, the height read refused by
// the client's guard). Nothing is persisted from that pass - in particular no
// "expired unincluded - safe to ownerRefund" from another chain's height -
// and the pass fails with the guard's error, which stops the bot.
func TestPassPersistsNothingWhenNodeChangesNetwork(t *testing.T) {
	h := newHarness(t)
	h.purchase(1, 500*1e8)
	h.step()
	h.step()
	h.step()
	signed := h.rec(1)
	if signed.State != store.StateSigned {
		t.Fatalf("not signed: %+v", signed)
	}
	h.q.loc[signed.QwidTxHash] = qwid.LocUnknown
	// Another network's height would expire the delivery at once.
	h.q.height += common.MaxTransactionAgeBlocks + common.MaxForkRewindDepth + 1000
	h.q.heightErr = fmt.Errorf("STAT: %w (test)", clientrpc.ErrNodeOnAnotherNetwork)
	broadcasts := len(h.q.broadcasts)

	err := h.e.Step()
	if !errors.Is(err, clientrpc.ErrNodeOnAnotherNetwork) {
		t.Fatalf("pass ended with %v", err)
	}
	h.reopen()
	if r := h.rec(1); r.State != store.StateSigned || r.Note != signed.Note {
		t.Fatalf("state persisted from a refused pass: %+v", r)
	}
	if len(h.q.broadcasts) != broadcasts {
		t.Fatal("re-broadcast in a refused pass")
	}
	if n := h.al.count("expired"); n != 0 {
		t.Fatalf("expiry alert from a refused pass: %q", h.al.msgs)
	}
}
