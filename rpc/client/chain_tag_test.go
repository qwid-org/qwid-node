package clientrpc

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

var fakeChainTag = [32]byte{0x5e, 0x77, 0x01}

// A wallet takes the tag from its node and sets it in its process.
func TestFetchChainTagSetsTheProcessTag(t *testing.T) {
	addr := startFakeServer(t)
	if err := connectDirect(addr); err != nil {
		t.Fatal(err)
	}
	defer disconnectDirect()
	common.ClearChainTagForTest(t)

	got, err := FetchChainTag()
	if err != nil {
		t.Fatal(err)
	}
	if got != fakeChainTag {
		t.Fatalf("fetched %x, want %x", got, fakeChainTag)
	}
	if set, err := common.ChainTag(); err != nil || set != fakeChainTag {
		t.Fatalf("process tag %x, %v; want %x", set, err, fakeChainTag)
	}
	// After a reconnect to the same network: the same tag again is fine.
	if _, err := FetchChainTag(); err != nil {
		t.Fatalf("refetching the same tag: %v", err)
	}
}

// A node now on another network must not hand this process a new tag to sign
// under: the process refuses.
func TestFetchChainTagRefusesAnotherNetwork(t *testing.T) {
	addr := startFakeServer(t)
	if err := connectDirect(addr); err != nil {
		t.Fatal(err)
	}
	defer disconnectDirect()
	common.SetChainTagForTest(t, [32]byte{0x01})

	if _, err := FetchChainTag(); err == nil {
		t.Fatal("a tag differing from the process's was accepted")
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
