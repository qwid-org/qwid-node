package main

import (
	"bufio"
	"errors"
	"strings"
	"testing"
)

// S10-04: a local registration makes this node accept signatures the rest
// of the network rejects, and no rewind undoes it. The operator has to type
// an explicit confirmation naming the identity.
func TestLocalRegistrationNeedsTypedConfirmation(t *testing.T) {
	addr := "265b58a9f02dd71108e3a81e9312bb982db84426"
	want := "register locally 265b58a9"
	for _, answer := range []string{"\n", "y\n", "yes\n", "register locally\n", "register locally 00000000\n", ""} {
		if confirmLocalRegistration(bufio.NewReader(strings.NewReader(answer)), addr) {
			t.Fatalf("answer %q accepted", answer)
		}
	}
	if !confirmLocalRegistration(bufio.NewReader(strings.NewReader(want+"\n")), addr) {
		t.Fatal("the exact confirmation was refused")
	}
}

// Stage 2B: the tool writes keys outside the registration records, so it
// refuses once the local chain has a block above genesis.
func TestRegistrationRefusedOnARunningChain(t *testing.T) {
	running := func(h int64) ([]byte, error) { return []byte{1}, nil }
	if runningChainRefusal(running) == "" {
		t.Fatal("a key write was allowed on a chain above genesis")
	}
	fresh := func(h int64) ([]byte, error) {
		if h == 0 {
			return []byte{1}, nil
		}
		return nil, errors.New("not found")
	}
	if r := runningChainRefusal(fresh); r != "" {
		t.Fatalf("refused on a fresh database: %s", r)
	}
}

// Fix round 1, Minor 5: a fresh database of a node configured for a running
// network is refused too, unless -dev.
func TestRegistrationRefusedOnANetworkNode(t *testing.T) {
	if networkNodeRefusal("1200", false) == "" {
		t.Fatal("allowed on a node with HEIGHT_OF_NETWORK > 0")
	}
	if networkNodeRefusal("1200", true) != "" {
		t.Fatal("refused with -dev")
	}
	for _, h := range []string{"", "0", "junk"} {
		if r := networkNodeRefusal(h, false); r != "" {
			t.Fatalf("HEIGHT_OF_NETWORK %q refused: %s", h, r)
		}
	}
}
