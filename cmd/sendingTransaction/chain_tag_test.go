package main

import (
	"errors"
	"fmt"
	"testing"

	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
)

// Stage 2A fix round 1: each cycle checks the node's network. Unreachable:
// skip the cycle and try again. The node now on another network: stop, never
// loop "not signing" forever.
func TestCycleNetworkCheck(t *testing.T) {
	if skip, stop := cycleNetworkCheck(func() error { return nil }); skip || stop != nil {
		t.Fatalf("confirmed network: skip=%v stop=%v", skip, stop)
	}
	if skip, stop := cycleNetworkCheck(func() error { return errors.New("network tag not known yet: node unreachable") }); !skip || stop != nil {
		t.Fatalf("unreachable node: skip=%v stop=%v", skip, stop)
	}
	moved := fmt.Errorf("%w (test)", clientrpc.ErrNodeOnAnotherNetwork)
	if _, stop := cycleNetworkCheck(func() error { return moved }); !errors.Is(stop, clientrpc.ErrNodeOnAnotherNetwork) {
		t.Fatalf("node on another network: stop=%v", stop)
	}
}
