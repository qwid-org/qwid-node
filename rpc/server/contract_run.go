package serverrpc

import (
	"errors"
	"fmt"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/params"
	"github.com/qwid-org/qwid-node/rpc/contractreply"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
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

// handleSIMU simulates a contract call or deployment without a wallet:
// sender(20) ‖ recipient(20, zero: a deployment) ‖ amount ‖ nonce (8 bytes
// little-endian each) ‖ data.
func handleSIMU(line []byte, reply *[]byte) {
	const head = 2*common.AddressLength + 16
	if len(line) < head {
		*reply = []byte("SIMU: the request is a sender, a recipient, an amount, a nonce and data")
		return
	}
	var tx transactionsDefinition.Transaction
	tx.TxParam.Sender.Init(line[:common.AddressLength])
	tx.TxData.Recipient.Init(line[common.AddressLength : 2*common.AddressLength])
	tx.TxParam.ChainID = common.GetChainID()
	tx.TxData.Amount = common.GetInt64FromByte(line[head-16 : head-8])
	tx.TxParam.Nonce = common.GetInt64FromByte(line[head-8 : head])
	tx.TxData.OptData = line[head:]
	limit := contractreply.MaxCallData
	if tx.TxData.Recipient == common.EmptyAddress() {
		limit = params.MaxInitCodeSize
	}
	if len(tx.TxData.OptData) > limit {
		*reply = []byte(fmt.Sprintf("SIMU: the data is %d bytes, at most %d are allowed", len(tx.TxData.OptData), limit))
		return
	}
	if tx.TxData.Amount < 0 {
		*reply = []byte("SIMU: the amount is negative")
		return
	}
	r, err := blocks.SimulateTransaction(tx)
	contractAnswer("SIMU", contractreply.SIMU, r, err, reply)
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
