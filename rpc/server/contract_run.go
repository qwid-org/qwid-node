package serverrpc

import (
	"errors"
	"fmt"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/rpc/contractreply"
)

// handleCVEW answers a contract read without a wallet: contract(20) ‖
// calldata, on the current tip.
func handleCVEW(line []byte, reply *[]byte) {
	if len(line) < common.AddressLength || len(line) > common.AddressLength+contractreply.MaxCallData {
		*reply = []byte(fmt.Sprintf("CVEW: the request is a 20-byte contract address and at most %d bytes of calldata", contractreply.MaxCallData))
		return
	}
	var contract common.Address
	contract.Init(line[:common.AddressLength])
	r, err := blocks.ReadContract(contract, line[common.AddressLength:])
	contractAnswer("CVEW", contractreply.CVEW, r, err, reply)
}

// contractAnswer is the reply of op: the run, busy, or this node's fault.
func contractAnswer(op, tag string, r contractreply.Reply, err error, reply *[]byte) {
	switch {
	case err == nil:
		*reply = r.Encode(tag)
	case errors.Is(err, blocks.ErrRPCViewBusy):
		*reply = []byte(common.RPCViewBusyReply)
	default:
		*reply = []byte(op + ": " + err.Error())
	}
}
