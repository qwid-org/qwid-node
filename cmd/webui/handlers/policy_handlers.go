package handlers

import (
	"bytes"
	"fmt"
	"net/http"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/keyactions"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/services/transactionServices"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// CancelPendingPolicy sends the transaction that cancels the wallet's
// pending escrow or multisig policy (stage 2C, transactionsDefinition.
// IsPolicyCancel). Only while the node shows a policy pending: with nothing
// pending the cancel would pay its fee for no effect.
func CancelPendingPolicy(w http.ResponseWriter, r *http.Request) {
	wl := currentWallet()
	if r.Method != "POST" {
		jsonError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !walletReady(wl) {
		jsonError(w, "Load wallet first", http.StatusBadRequest)
		return
	}
	price, quote, ok := bodyGasPrice(w, r)
	if !ok {
		return
	}
	if !chainTagReady(w) {
		return
	}

	re := clientrpc.Call(SignMessage(wl, append([]byte("ACCT"), wl.MainAddress.GetBytes()...)))
	if bytes.Equal(re, []byte("Timeout")) {
		jsonError(w, "Timeout", http.StatusGatewayTimeout)
		return
	}
	var acc account.Account
	if err := acc.ReadReply(re); err != nil {
		jsonError(w, "Cannot read the account: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if !acc.HasPendingPolicy() {
		jsonError(w, "This account has no pending policy to cancel", http.StatusBadRequest)
		return
	}

	st := *statistics.GetStatsManager().Stats
	if err := common.Unmarshal(clientrpc.Call(SignMessage(wl, []byte("STAT"))), common.StatDBPrefix, &st); err != nil {
		jsonError(w, "Failed to get network stats", http.StatusInternalServerError)
		return
	}
	tx, err := keyactions.PolicyCancel(wl.MainAddress, st.Height, price)
	if err != nil {
		jsonError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	SetCurrentEncryptions()
	signPrimary := !common.IsPaused()
	if refusal := sendRefusal(wl, &tx, signPrimary); refusal != "" {
		jsonError(w, refusal, http.StatusBadRequest)
		return
	}
	if quote {
		jsonResponse(w, keyactions.Quote(tx))
		return
	}
	if err := tx.SignTx(wl, signPrimary); err != nil {
		jsonError(w, fmt.Sprintf("Failed to sign the cancel: %v", err), http.StatusInternalServerError)
		return
	}
	msg, err := transactionServices.GenerateTransactionMsg([]transactionsDefinition.Transaction{tx}, []byte("tx"), [2]byte{'T', 'T'})
	if err != nil {
		jsonError(w, fmt.Sprintf("Failed to generate message: %v", err), http.StatusInternalServerError)
		return
	}
	if err := clientrpc.SubmitTransaction(SignMessage(wl, append([]byte("TRAN"), msg.GetBytes()...))); err != nil {
		submitFailed(w, err)
		return
	}
	jsonResponse(w, map[string]string{
		"success": "true",
		"txHash":  tx.Hash.GetHex(),
		"message": fmt.Sprintf("Cancel sent: once it is in a block before block %d, the pending policy is gone.",
			account.PolicyTakesForceAt(acc)),
	})
}
