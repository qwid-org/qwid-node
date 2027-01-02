package serverrpc

import (
	"bytes"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/params"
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

func simu(sender, recipient common.Address, amount, nonce int64, data []byte) []byte {
	line := append([]byte("SIMU"), sender.GetBytes()...)
	line = append(line, recipient.GetBytes()...)
	line = append(line, common.GetByteInt64(amount)...)
	line = append(line, common.GetByteInt64(nonce)...)
	line = append(line, data...)
	var reply []byte
	safeDispatch("SIMU", &reply, func() { dispatch("SIMU", line[4:], &reply) })
	return reply
}

func TestSIMU(t *testing.T) {
	viewTestTip(t, 5)
	listed := false
	for _, op := range common.ConnectionsWithoutVerification {
		listed = listed || string(op) == "SIMU"
	}
	if !listed {
		t.Fatal("SIMU is not in ConnectionsWithoutVerification")
	}
	var sender common.Address
	sender.ByteValue[0] = 0x72
	account.SetAccountForTest(account.Account{Address: sender.ByteValue, Balance: 500})
	// CALLER, CALLVALUE and a stored slot: the real sender and value, and a write.
	who := codeAt(0x73, "6001600055336000523460205260406000f3")
	want := append(append(make([]byte, 12), sender.GetBytes()...), make([]byte, 32)...)
	want[63] = 7
	r, err := contractreply.Parse(contractreply.SIMU, simu(sender, who, 7, 1, []byte{1}))
	if err != nil || r.Status != contractreply.OK || r.Height != 5 || r.Gas < 30_100 || !bytes.Equal(r.Data, want) {
		t.Fatalf("call: %+v %v", r, err)
	}
	r, err = contractreply.Parse(contractreply.SIMU, simu(sender, common.EmptyAddress(), 0, 1, common.Hex2Bytes("60016000f3")))
	if err != nil || r.Status != contractreply.OK || r.Gas < 30_500 || len(r.Data) != 1 {
		t.Fatalf("deployment: %+v %v", r, err)
	}
	r, err = contractreply.Parse(contractreply.SIMU, simu(sender, who, 501, 1, []byte{1}))
	if err != nil || r.Status != contractreply.Failed || r.Gas != 0 || !strings.Contains(string(r.Data), "insufficient balance") {
		t.Fatalf("more than the balance: %+v %v", r, err)
	}
	if got := account.GetBalance(sender.ByteValue); got != 500 {
		t.Fatalf("the sender holds %d after simulations", got)
	}

	for name, reply := range map[string][]byte{
		"negative amount": simu(sender, who, -1, 1, []byte{1}),
		"long calldata":   simu(sender, who, 0, 1, make([]byte, contractreply.MaxCallData+1)),
		"long initcode":   simu(sender, common.EmptyAddress(), 0, 1, make([]byte, params.MaxInitCodeSize+1)),
	} {
		if !strings.HasPrefix(string(reply), "SIMU: ") {
			t.Errorf("%s: %q", name, reply)
		}
	}
	var reply []byte
	if handleSIMU(make([]byte, 55), &reply); !strings.HasPrefix(string(reply), "SIMU: ") {
		t.Errorf("a short request: %q", reply)
	}
	common.BlockMutex.Lock()
	reply = simu(sender, who, 0, 1, []byte{1})
	common.BlockMutex.Unlock()
	if string(reply) != common.RPCViewBusyReply {
		t.Fatalf("during a block: %q", reply)
	}
}
