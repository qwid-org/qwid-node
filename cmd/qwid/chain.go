package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/abi"
	"github.com/qwid-org/qwid-node/keyactions"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

// chain is where a command reads the chain and sends to it: a node's RPC, or
// the public HTTP API (api.go), which the wallet does not trust.
type chain interface {
	// connect sets the network a signature is for and installs the two
	// signature schemes in force, whose names it returns.
	connect() (primary, secondary string, err error)
	height() (int64, error)
	account(addr common.Address) (account.Account, error)
	keys(w *wallet.Wallet) (wallet.RegisteredKeys, error)
	positions(addr common.Address, height int64) ([]keyactions.StakePosition, error)
	// submit sends tx once. Its error is an unknownOutcome unless tx was
	// refused for certain.
	submit(tx transactionsDefinition.Transaction) error
	status(hash common.Hash) (executionStatus, error)
	// read and simulate run a contract without a transaction. The error is
	// errNotOffered when the other side has no such operation.
	read(contract common.Address, data []byte) (callResult, error)
	simulate(tx transactionsDefinition.Transaction) (callResult, error)
}

var errBusy = errors.New(common.RPCViewBusyReply)

var errNotOffered = errors.New("contracts cannot be run without a transaction there")

// callResult is one run of a contract without a transaction.
type callResult struct {
	status string // ok, reverted or failed
	output []byte
	reason string // when not ok; the contract may have written it
	gas    int64  // simulate: the gas to declare
}

func (c callResult) refusal() error {
	if c.status == "ok" {
		return nil
	}
	return fmt.Errorf("%s: %q", c.status, c.reason)
}

// node is the RPC of a node, the user's own.
type node struct{ ip string }

func (n node) connect() (string, string, error) {
	go clientrpc.ConnectRPC(n.ip)
	if err := chainTag(); err != nil {
		return "", "", fmt.Errorf("nothing sent: %w", err)
	}
	sig1, sig2, err := installSchemes()
	if err != nil {
		err = fmt.Errorf("cannot read the node's signature schemes: %w", err)
	}
	return sig1, sig2, err
}

func (n node) height() (int64, error) { return height() }

func (n node) account(addr common.Address) (acc account.Account, err error) {
	reply, err := accountReply(addr)
	if err != nil {
		return acc, err
	}
	if err := acc.ReadReply(reply); err != nil {
		return acc, fmt.Errorf("cannot read the account: %w", err)
	}
	return acc, nil
}

func (n node) keys(w *wallet.Wallet) (wallet.RegisteredKeys, error) {
	return wallet.ParsePUBA(query(keyactions.PUBARequest(w)))
}

func (n node) positions(addr common.Address, height int64) ([]keyactions.StakePosition, error) {
	ops, _ := keyactions.ParseVALS(query([]byte("VALS")))
	return keyactions.ReadStakePositions(query(append([]byte("ACCS"), addr.GetBytes()...)), addr.ByteValue, height, ops)
}

func (n node) submit(tx transactionsDefinition.Transaction) error { return submitToNode(tx) }

func (n node) status(hash common.Hash) (executionStatus, error) { return nodeStatus(hash) }

func (n node) read(contract common.Address, data []byte) (callResult, error) {
	return runReply("CV", query(append(append([]byte("CVEW"), contract.GetBytes()...), data...)))
}

func (n node) simulate(tx transactionsDefinition.Transaction) (callResult, error) {
	line := append([]byte("SIMU"), tx.TxParam.Sender.GetBytes()...)
	line = append(line, tx.TxData.Recipient.GetBytes()...)
	line = append(line, common.GetByteInt64(tx.TxData.Amount)...)
	line = append(line, common.GetByteInt64(tx.TxParam.Nonce)...)
	return runReply("SM", query(append(line, tx.TxData.OptData...)))
}

// A node runs one read or simulation at a time and none beside a block: it is
// busy for moments, and asked again.
var busyPause = 500 * time.Millisecond // replaced in tests

const busyTries = 6

func whileBusy(run func() (callResult, error)) (r callResult, err error) {
	for i := range busyTries {
		if i > 0 {
			time.Sleep(busyPause)
		}
		var e *apiError
		if r, err = run(); !errors.Is(err, errBusy) && !(errors.As(err, &e) && e.Code == "busy") {
			break
		}
	}
	return r, err
}

// runReply reads the answer to CVEW or SIMU: tag, a status byte, the height
// and the gas (8 bytes each, little-endian), then what the contract returned
// or, for a failure other than a revert, a text.
func runReply(tag string, reply []byte) (callResult, error) {
	const head = 2 + 1 + 8 + 8
	if !bytes.HasPrefix(reply, []byte(tag)) || len(reply) < head || reply[2] > 2 {
		text := string(reply)
		if text == common.RPCViewBusyReply {
			return callResult{}, errBusy
		}
		// A node from before these operations takes them for a signed
		// request, which has no signature here.
		if strings.HasPrefix(text, "Invalid operation") || strings.HasPrefix(text, "Invalid signature") || strings.HasPrefix(text, "Private operations") {
			return callResult{}, errNotOffered
		}
		return callResult{}, fmt.Errorf("the node did not run the contract: %q", text)
	}
	r := callResult{status: []string{"ok", "reverted", "failed"}[reply[2]], gas: common.GetInt64FromByte(reply[11:head]), output: reply[head:]}
	switch r.status {
	case "reverted":
		r.reason = "execution reverted"
		if message, err := abi.UnpackRevert(r.output); err == nil {
			r.reason += ": " + message
		}
	case "failed":
		r.reason, r.output = string(r.output), nil
	}
	return r, nil
}

// signedRead is read on a node without CVEW: VIEW, a signed request it takes
// from its own machine only.
func signedRead(w *wallet.Wallet, contract common.Address, data []byte) (callResult, error) {
	h, err := height()
	if err != nil {
		return callResult{}, err
	}
	b, err := json.Marshal(blocks.PasiveFunction{Address: contract, OptData: data, Height: h})
	if err != nil {
		return callResult{}, err
	}
	out, err := viewOutput(signedCall(w, append([]byte("VIEW"), b...)))
	return callResult{status: "ok", output: out}, err
}
