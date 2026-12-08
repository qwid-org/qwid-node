package handlers

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
)

// The website reads a user's account with DETS - public, unsigned - not with
// ACCT: ACCT must be signed by the account's own registered key, and the
// website signs with its faucet wallet, so the node refused every user's
// ACCT and the wallet page showed "Failed to unmarshal account".
func TestFetchAccountUsesThePublicLookup(t *testing.T) {
	logger.InitLogger()
	addr := common.Address{}
	addr.ByteValue[0] = 0xAB
	want := account.Account{Address: addr.ByteValue, Balance: 1_500_000_000}

	done := make(chan []byte, 1)
	go func() {
		msg := <-clientrpc.InRPC
		done <- msg
		line, _, _ := common.BytesWithLenToBytes(msg)
		if bytes.HasPrefix(line, []byte("DETS")) {
			clientrpc.OutRPC <- append([]byte("AC"), want.ReplyBytes()...)
		} else {
			clientrpc.OutRPC <- []byte("Invalid signature")
		}
	}()

	got, raw, err := fetchAccount(addr)
	if err != nil {
		t.Fatalf("fetchAccount: %v (request %q)", err, <-done)
	}
	if got.Balance != want.Balance || got.Address != want.Address {
		t.Fatalf("fetchAccount = %+v, want %+v", got, want)
	}
	var again account.Account
	if err := again.ReadReply(raw); err != nil || again.Balance != want.Balance {
		t.Fatalf("the raw reply is not the bare account encoding: %v", err)
	}
}
