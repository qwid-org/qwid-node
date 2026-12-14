package handlers

import (
	"bytes"
	"encoding/hex"
	"net/http"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

func txToJSON(tx transactionsDefinition.Transaction, location string) map[string]interface{} {
	resp := map[string]interface{}{
		"hash":         tx.Hash.GetHex(),
		"sender":       tx.TxParam.Sender.Text(),
		"senderHex":    tx.TxParam.Sender.GetHex(),
		"recipient":    tx.TxData.Recipient.Text(),
		"recipientHex": tx.TxData.Recipient.GetHex(),
		"amount":       account.Int64toFloat64(tx.TxData.Amount),
		"height":       tx.Height,
		"gasPrice":     tx.GasPrice,
		"gasUsage":     tx.GasUsage,
		"timestamp":    tx.TxParam.SendingTime,
		"nonce":        tx.TxParam.Nonce,
		"chainId":      tx.TxParam.ChainID,
		"location":     location,
	}

	if len(tx.TxData.OptData) > 0 {
		resp["optData"] = hex.EncodeToString(tx.TxData.OptData)
	}
	if tx.TxData.LockedAmount != 0 {
		resp["lockedAmount"] = account.Int64toFloat64(tx.TxData.LockedAmount)
		resp["releasePerBlock"] = account.Int64toFloat64(tx.TxData.ReleasePerBlock)
		putAddress(resp, "delegatedAccountForLocking", tx.TxData.DelegatedAccountForLocking)
	}
	if tx.TxData.EscrowTransactionsDelay != 0 {
		resp["escrowDelay"] = tx.TxData.EscrowTransactionsDelay
	}
	if tx.TxData.MultiSignNumber > 0 {
		resp["multiSignNumber"] = tx.TxData.MultiSignNumber
	}
	emptyAddr := common.EmptyAddress()
	if !bytes.Equal(tx.ContractAddress.GetBytes(), emptyAddr.GetBytes()) {
		// A contract's page shows both forms: EVM tools use the hex.
		putAddress(resp, "contractAddress", tx.ContractAddress)
	}

	return resp
}

// txLookupUnanswered reports a DETS reply for a hash that is no answer: not
// "TX" (unknown) and not a "TX" record, but the node's "try again" text when
// it cannot read its transaction index (R2-SALE-01), or another error text.
// The transaction may well exist: never "not found".
func txLookupUnanswered(reply []byte) bool {
	return !bytes.HasPrefix(reply, []byte("TX"))
}

const txLookupRetry = "The node could not look this transaction up now - try again"

func GetTransaction(w http.ResponseWriter, r *http.Request) {
	hashStr := r.URL.Query().Get("hash")
	if hashStr == "" {
		jsonError(w, "hash parameter required", http.StatusBadRequest)
		return
	}

	b, err := hex.DecodeString(hashStr)
	if err != nil || len(b) != common.HashLength {
		jsonError(w, "Invalid hash format (expected 64 hex characters)", http.StatusBadRequest)
		return
	}

	reply := clientrpc.Call(SignMessage(append([]byte("DETS"), b...)))
	if bytes.Equal(reply, []byte("Timeout")) {
		jsonError(w, "Timeout", http.StatusGatewayTimeout)
		return
	}

	if txLookupUnanswered(reply) {
		jsonError(w, txLookupRetry, http.StatusServiceUnavailable)
		return
	}
	if len(reply) < 3 {
		jsonError(w, "Transaction not found", http.StatusNotFound)
		return
	}

	locLen := int(reply[2])
	if len(reply) < 3+locLen {
		jsonError(w, "Invalid response format", http.StatusInternalServerError)
		return
	}
	location := string(reply[3 : 3+locLen])

	tx := transactionsDefinition.Transaction{}
	tx, _, err = tx.GetFromBytes(reply[3+locLen:])
	if err != nil {
		jsonError(w, "Failed to parse transaction", http.StatusInternalServerError)
		return
	}

	jsonResponse(w, txToJSON(tx, location))
}
