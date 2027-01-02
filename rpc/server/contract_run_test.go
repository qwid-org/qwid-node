package serverrpc

import (
	"bytes"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/rpc/contractreply"
)

func codeAt(b byte, code string) common.Address {
	var a common.Address
	a.ByteValue[19] = b
	blocks.State.SetCode(a, common.Hex2Bytes(code))
	return a
}

func cvew(contract common.Address, data []byte) []byte {
	var reply []byte
	safeDispatch("CVEW", &reply, func() { dispatch("CVEW", append(contract.GetBytes(), data...), &reply) })
	return reply
}

func TestCVEW(t *testing.T) {
	viewTestTip(t, 5)
	listed := false
	for _, op := range common.ConnectionsWithoutVerification {
		listed = listed || string(op) == "CVEW"
	}
	if !listed {
		t.Fatal("CVEW is not in ConnectionsWithoutVerification")
	}
	panicData := append([]byte{0x4e, 0x48, 0x7b, 0x71}, append(make([]byte, 31), 0x11)...)
	for name, c := range map[string]struct {
		code, data string
		status     byte
		want       []byte
	}{
		"echo":       {"366000600037366000f3", "a1b2c3", contractreply.OK, []byte{0xa1, 0xb2, 0xc3}},
		"no code":    {"", "01", contractreply.OK, nil},
		"revert":     {"634e487b7160e01b600052601160045260246000fd", "", contractreply.Reverted, panicData},
		"write":      {"600160005500", "", contractreply.Failed, []byte("write protection")},
		"out of gas": {"5b600056", "", contractreply.Failed, []byte("out of gas")},
	} {
		r, err := contractreply.Parse(contractreply.CVEW, cvew(codeAt(0x70, c.code), common.Hex2Bytes(c.data)))
		if err != nil || r.Status != c.status || !bytes.Equal(r.Data, c.want) || r.Height != 5 {
			t.Errorf("%s: %+v %v, want status %d, data %q", name, r, err, c.status, c.want)
		}
		if name == "out of gas" && r.Gas != common.RPCViewGasLimit || name == "echo" && (r.Gas <= 0 || r.Gas > 1000) {
			t.Errorf("%s: gas used %d", name, r.Gas)
		}
	}
}

// A request that is no request, a busy node and a node fault are never read
// as a contract's answer.
func TestCVEWNonAnswers(t *testing.T) {
	viewTestTip(t, 5)
	a := codeAt(0x71, "00")
	for _, payload := range [][]byte{nil, a.GetBytes()[:19], append(a.GetBytes(), make([]byte, contractreply.MaxCallData+1)...)} {
		var reply []byte
		handleCVEW(payload, &reply)
		if !strings.HasPrefix(string(reply), "CVEW: ") {
			t.Fatalf("%d bytes: %q", len(payload), reply)
		}
	}
	if _, err := contractreply.Parse(contractreply.CVEW, cvew(a, make([]byte, contractreply.MaxCallData))); err != nil {
		t.Fatalf("the most calldata allowed: %v", err)
	}
	// A precompile is found by the address as the EVM writes it.
	sha256 := common.BytesToVMAddress([]byte{2})
	if r, err := contractreply.Parse(contractreply.CVEW, cvew(sha256, nil)); err != nil || len(r.Data) != 32 {
		t.Fatalf("the SHA256 precompile: %+v %v", r, err)
	}
	common.BlockMutex.Lock()
	reply := cvew(a, nil)
	common.BlockMutex.Unlock()
	if string(reply) != common.RPCViewBusyReply {
		t.Fatalf("during a block: %q", reply)
	}
	common.SetHeight(6) // no such block stored: this node's fault
	if reply := cvew(a, nil); !strings.HasPrefix(string(reply), "CVEW: ") {
		t.Fatalf("without a tip block: %q", reply)
	}
}
