package qwid

import (
	"errors"
	"fmt"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
)

// Stage 2A fix round 1: every request of the bot's QWID client - reads
// included - is used only while the node is confirmed to serve the store's
// network, checked before the call and again after it (a reconnection during
// the call may reach a node of another network).
func TestRPCClientReadsRefusedOffNetwork(t *testing.T) {
	st, _ := common.Marshal(struct {
		Height int64 `json:"height"`
	}{77}, common.StatDBPrefix)
	acc := account.Account{Address: [20]byte{1, 2}, Balance: 5000}
	moved := fmt.Errorf("%w (test)", clientrpc.ErrNodeOnAnotherNetwork)
	replies := map[string][]byte{"STAT": st, "DETS": append([]byte("AC"), acc.ReplyBytes()...)}

	// Refused before the call: nothing is even asked.
	f := &fakeCall{replies: replies}
	c := &RPCClient{call: f.call, guard: func() error { return moved }}
	if _, err := c.Height(); !errors.Is(err, clientrpc.ErrNodeOnAnotherNetwork) {
		t.Fatalf("Height: %v", err)
	}
	if _, err := c.Location([32]byte{1}); !errors.Is(err, clientrpc.ErrNodeOnAnotherNetwork) {
		t.Fatalf("Location: %v", err)
	}
	if _, _, err := c.SentHistory(addr(t, acc.Address[:])); !errors.Is(err, clientrpc.ErrNodeOnAnotherNetwork) {
		t.Fatalf("SentHistory: %v", err)
	}
	if len(f.sent) != 0 {
		t.Fatalf("%d requests sent while refused", len(f.sent))
	}

	// Confirmed before the call, refused after it: the answer is discarded.
	calls := 0
	f = &fakeCall{replies: replies}
	c = &RPCClient{call: f.call, guard: func() error {
		calls++
		if calls%2 == 0 {
			return moved
		}
		return nil
	}}
	if h, err := c.Height(); !errors.Is(err, clientrpc.ErrNodeOnAnotherNetwork) {
		t.Fatalf("Height = %d, %v: an answer from another network was used", h, err)
	}
	if b, err := c.Balance(addr(t, acc.Address[:])); !errors.Is(err, clientrpc.ErrNodeOnAnotherNetwork) {
		t.Fatalf("Balance = %d, %v: an answer from another network was used", b, err)
	}
}
