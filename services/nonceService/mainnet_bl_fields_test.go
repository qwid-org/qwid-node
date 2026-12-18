package nonceServices

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/services"
)

// Review 2026-12-18 K1: one `bl` message carrying the same valid block under
// two fields used to apply the block and then, judging the second copy on the
// old parent, find the state root changed and rewind the block just applied.
// Any peer on the nonce topic could do it at every height, uncharged.
func TestBlockMessageWithTwoBlockFieldsIsRefusedWithoutRewind(t *testing.T) {
	c, charges := wiredNode(t)
	h := c.Tip.GetHeader().Height
	bl := liveNext(t, c)
	n := countLive(t)

	m := services.GenerateBlockMessage(bl)
	m.TransactionsBytes[[2]byte{'N', 1}] = [][]byte{bl.GetBytes()}
	OnMessage(faultPeer, m.GetBytes())

	if n.resets != 0 {
		t.Fatalf("the handler rewound %d time(s) (height %d, start %d)", n.resets, common.GetHeight(), h)
	}
	if n.funds != 0 || common.GetHeight() != h {
		t.Fatalf("a message with two blocks was applied (funds %d, height %d, start %d)", n.funds, common.GetHeight(), h)
	}
	if *charges != 1 {
		t.Fatalf("sender charged %d time(s), want once: no honest node sends two blocks in one message", *charges)
	}
	// The block itself is fine: alone in a message it is applied.
	OnMessage(faultPeer, services.GenerateBlockMessage(bl).GetBytes())
	if common.GetHeight() != h+1 || n.resets != 0 {
		t.Fatalf("the block alone: height %d, resets %d", common.GetHeight(), n.resets)
	}
}

// The same block twice in one field's item list is refused alike (the
// handler used to read only the first item; it now refuses the message).
func TestBlockMessageWithTwoItemsIsRefusedWithoutRewind(t *testing.T) {
	c, _ := wiredNode(t)
	h := c.Tip.GetHeader().Height
	bl := liveNext(t, c)
	n := countLive(t)

	m := services.GenerateBlockMessage(bl)
	for k := range m.TransactionsBytes {
		m.TransactionsBytes[k] = append(m.TransactionsBytes[k], bl.GetBytes())
	}
	OnMessage(faultPeer, m.GetBytes())

	if n.resets != 0 || common.GetHeight() > h+1 {
		t.Fatalf("resets %d, height %d (start %d)", n.resets, common.GetHeight(), h)
	}
}
