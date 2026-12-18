package serverrpc

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

// CHTG answers the node's ChainTag, 32 bytes, so a wallet signs for the
// network its node is on.
func TestCHTGRepliesTag(t *testing.T) {
	logger.InitLogger()
	tag := [32]byte{0xc4, 0x1a, 0x77}
	common.SetChainTagForTest(t, tag)
	var reply []byte
	dispatch("CHTG", nil, &reply)
	if !bytes.Equal(reply, tag[:]) {
		t.Fatalf("CHTG replied %x, want %x", reply, tag)
	}
}

// A wallet fetches the tag before it can sign anything, so CHTG carries no
// signature and is answered whatever wallet the node has (or none).
func TestCHTGNeedsNoWallet(t *testing.T) {
	logger.InitLogger()
	tag := [32]byte{0x99}
	common.SetChainTagForTest(t, tag)
	// Not loopback either: a signed operation would be refused from here.
	l := &Listener{remoteIP: "10.0.0.5"}
	var reply []byte
	if err := l.Send(common.BytesToLenAndBytes([]byte("CHTG")), &reply); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(reply, tag[:]) {
		t.Fatalf("unsigned CHTG replied %q, want the tag", reply)
	}
}

func TestCHTGWithID(t *testing.T) {
	tag := [32]byte{0x42}
	common.SetChainTagForTest(t, tag)
	saved := common.GetChainID()
	t.Cleanup(func() { common.SetChainID(saved) })
	l := &Listener{remoteIP: "127.0.0.1"}
	for _, id := range []int16{1, 23, 513} {
		common.SetChainID(id)
		var reply []byte
		if err := l.Send(common.BytesToLenAndBytes([]byte("CHTGID")), &reply); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(reply, append(tag[:], byte(id), byte(id>>8))) {
			t.Fatalf("chain %d: unexpected reply %x", id, reply)
		}
	}
}
