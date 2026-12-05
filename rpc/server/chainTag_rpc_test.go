package serverrpc

import (
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/wallet"
)

// Stage 2A: a signed RPC request signs SigningMessage(KindRPC, H(request ||
// guard)), so a request signed for one network's node is refused by
// another's, and a wallet process without the tag signs nothing.

func sendRaw(t *testing.T, req []byte) string {
	t.Helper()
	l := &Listener{remoteIP: "127.0.0.1"}
	var reply []byte
	if err := l.Send(req, &reply); err != nil {
		t.Fatalf("Send returned an error: %v", err)
	}
	return string(reply)
}

func TestRPCRequestBoundToTag(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	withEmptyPools(t)
	_, user := withNodeAndUserWallets(t)
	line := append([]byte("PEND"), user.MainAddress.GetBytes()...)
	tagA, tagB := [32]byte{0xA1, 0xDD}, [32]byte{0xB1, 0xDD}

	common.SetChainTagForTest(t, tagA)
	req := wallet.SignRPCRequest(user, line)
	common.SetChainTagForTest(t, tagB)
	if reply := sendRaw(t, req); !strings.Contains(reply, "Invalid signature") {
		t.Fatalf("a request signed under tag A was accepted by a node under tag B: %q", reply)
	}
	common.SetChainTagForTest(t, tagA)
	if reply := sendRaw(t, req); strings.Contains(reply, "Invalid signature") {
		t.Fatalf("a request signed under the node's own tag was refused: %q", reply)
	}

	// No tag in the wallet process: nothing is signed, and what it sends is
	// refused.
	common.ClearChainTagForTest(t)
	unsigned := wallet.SignRPCRequest(user, line)
	common.SetChainTagForTest(t, tagA)
	if reply := sendRaw(t, unsigned); strings.HasPrefix(reply, "[") {
		t.Fatalf("a request built without a tag was accepted: %q", reply)
	}
}
