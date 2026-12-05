package clientrpc

import (
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

var fakeChainTag = [32]byte{0x5e, 0x77, 0x01}

// A wallet takes the tag from its node (EnsureChainTag, the only fetch path)
// and sets it in its process.
func TestEnsureChainTagSetsTheProcessTag(t *testing.T) {
	resetClient(t)
	resetTagGuardForTest(t)
	common.ClearChainTagForTest(t)
	addr := startFakeServer(t)
	if err := connectDirect(addr); err != nil {
		t.Fatal(err)
	}
	defer disconnectDirect()

	if err := EnsureChainTag(); err != nil {
		t.Fatal(err)
	}
	if set, err := common.ChainTag(); err != nil || set != fakeChainTag {
		t.Fatalf("process tag %x, %v; want %x", set, err, fakeChainTag)
	}
	// After a reconnect to the same network: the same tag again is fine.
	if err := connectDirect(addr); err != nil {
		t.Fatal(err)
	}
	if err := EnsureChainTag(); err != nil {
		t.Fatalf("refetching the same tag: %v", err)
	}
}

// A node now on another network must not hand this process a new tag to sign
// under: the process refuses.
func TestEnsureChainTagRefusesAnotherNetwork(t *testing.T) {
	resetClient(t)
	resetTagGuardForTest(t)
	addr := startFakeServer(t)
	common.SetChainTagForTest(t, [32]byte{0x01})
	if err := connectDirect(addr); err != nil { // a (re)connection: asked again
		t.Fatal(err)
	}
	defer disconnectDirect()

	if err := EnsureChainTag(); !errors.Is(err, ErrNodeOnAnotherNetwork) {
		t.Fatalf("a tag differing from the process's: %v", err)
	}
	if set, _ := common.ChainTag(); set != ([32]byte{0x01}) {
		t.Fatalf("process tag replaced by %x", set)
	}
}

// Anything but 32 bytes (Timeout, an error text) is no tag.
func TestChainTagFromReply(t *testing.T) {
	for _, bad := range [][]byte{nil, []byte("Timeout"), make([]byte, 31), make([]byte, 33), make([]byte, 32)} {
		if _, err := chainTagFromReply(bad); err == nil {
			t.Errorf("reply %q taken for a tag", bad)
		}
	}
	if got, err := chainTagFromReply(fakeChainTag[:]); err != nil || got != fakeChainTag {
		t.Fatalf("%x, %v", got, err)
	}
}
