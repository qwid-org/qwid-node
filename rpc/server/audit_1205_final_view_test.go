package serverrpc

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
)

// AUD5-FINAL (review Minor 1): a view that reverts or runs out of gas used to
// reach the client as success with empty output - the error branch wrote its
// reply and fell through to the output decode. It is answered with a reply
// starting with common.RPCViewErrorPrefix instead; a view that returns is
// answered with its output.
func TestVIEWErrorIsNotEmptySuccess(t *testing.T) {
	viewTestTip(t, 5)
	contracts := map[string]string{
		"revert":     "60006000fd", // PUSH1 0 PUSH1 0 REVERT
		"out of gas": "5b600056",   // JUMPDEST PUSH1 0 JUMP, forever
		"returns 42": "602a60005260206000f3",
	}
	addrs := map[string]common.Address{}
	marker := byte(0x50)
	for name, code := range contracts {
		var a common.Address
		a.ByteValue[19] = marker
		marker++
		blocks.State.SetCode(a, common.Hex2Bytes(code))
		addrs[name] = a
	}
	call := func(name string) []byte {
		req, _ := json.Marshal(blocks.PasiveFunction{Address: addrs[name], OptData: []byte{1}, Height: 5})
		var reply []byte
		handleVIEW(req, &reply)
		return reply
	}
	for _, name := range []string{"revert", "out of gas"} {
		reply := call(name)
		if len(reply) == 0 {
			t.Errorf("%s: answered as success with empty output", name)
			continue
		}
		if !strings.HasPrefix(string(reply), common.RPCViewErrorPrefix) {
			t.Errorf("%s: reply %q does not start with the view error prefix", name, reply)
		}
	}
	if reply := call("returns 42"); len(reply) != 32 || reply[31] != 42 {
		t.Errorf("a returning view answered %x, want its 32-byte output", reply)
	}
}

// A reverted view shows the contract's message beside the returned bytes.
func TestVIEWShowsRevertMessage(t *testing.T) {
	viewTestTip(t, 5)
	// Panic(0x11): MSTORE the selector and the code, REVERT(0, 36).
	var a common.Address
	a.ByteValue[19] = 0x60
	blocks.State.SetCode(a, common.Hex2Bytes("634e487b7160e01b600052601160045260246000fd"))
	req, _ := json.Marshal(blocks.PasiveFunction{Address: a, OptData: []byte{1}, Height: 5})
	var reply []byte
	handleVIEW(req, &reply)
	want := common.RPCViewErrorPrefix + "execution reverted: panic 0x11 (arithmetic overflow or underflow) (returned 0x4e487b71"
	if !strings.HasPrefix(string(reply), want) {
		t.Fatalf("reply %q, want prefix %q", reply, want)
	}
}
