package handlers

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
)

// fetchAccount reads addr's account from the node with DETS, which needs no
// signature: account state is public on chain, and the reply carries the same
// as ACCT's (balance, counters, the last 50 transactions each way). ACCT must
// be signed by the account's own registered key, while the website signs its
// RPC with the faucet wallet - and a new user has no registered key yet - so
// the node refused every user's ACCT. raw is the bare account encoding, as
// ACCT answered.
// errAccountTimeout: the node did not answer, so nothing is known about the
// account (unlike a reply without an account record: nothing was paid to it).
var errAccountTimeout = errors.New("timeout")

func fetchAccount(addr common.Address) (acc account.Account, raw []byte, err error) {
	reply := clientrpc.Call(common.BytesToLenAndBytes(common.AccountDetailsRequest(addr.GetBytes())))
	if bytes.Equal(reply, []byte("Timeout")) {
		return acc, nil, errAccountTimeout
	}
	if len(reply) < 2 || string(reply[:2]) != "AC" {
		return acc, nil, fmt.Errorf("unexpected account reply: %.40q", reply)
	}
	raw = reply[2:]
	if err := acc.ReadReply(raw); err != nil {
		return acc, nil, err
	}
	return acc, raw, nil
}
