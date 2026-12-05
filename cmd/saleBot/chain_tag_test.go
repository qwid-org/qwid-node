package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/cmd/saleBot/store"
	"github.com/qwid-org/qwid-node/common"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
)

// Stage 2A, at start: the store is pinned to the network of the node the bot
// talks to, or the bot does not start.
func TestBindStoreToNode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bot.json")
	netA, netB := [32]byte{0xA1}, [32]byte{0xB2}
	nodeOn := func(tag [32]byte) func() error {
		return func() error { return common.SetChainTag(tag) }
	}

	common.ClearChainTagForTest(t)
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := bindStoreToNode(st, nodeOn(netA)); err != nil {
		t.Fatalf("first run: %v", err)
	}

	// A later run, its node on another network: refused.
	common.ClearChainTagForTest(t)
	st, _ = store.Open(path)
	if err := bindStoreToNode(st, nodeOn(netB)); err == nil {
		t.Fatal("store of network A started against a node of network B")
	}

	// No node answer: refused, nothing pinned.
	common.ClearChainTagForTest(t)
	fresh, _ := store.Open(filepath.Join(t.TempDir(), "fresh.json"))
	err = bindStoreToNode(fresh, func() error { return errors.New("network tag not known yet: node unreachable") })
	if err == nil || !strings.Contains(err.Error(), "node unreachable") {
		t.Fatalf("got %v", err)
	}
}

// Mid-run: a node that now answers another network ends the bot before
// another pass reads its state or delivers.
func TestLoopStopsWhenNodeChangesNetwork(t *testing.T) {
	moved := fmt.Errorf("%w (test)", clientrpc.ErrNodeOnAnotherNetwork)
	done := make(chan error, 1)
	go func() { done <- loop(nil, time.Millisecond, func() error { return moved }) }()
	select {
	case err := <-done:
		if !errors.Is(err, clientrpc.ErrNodeOnAnotherNetwork) {
			t.Fatalf("loop ended with %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("loop kept running against a node of another network")
	}
}
