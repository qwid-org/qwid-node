package handlers

import (
	"bytes"
	"encoding/hex"
	"net/http"
	"regexp"
	"strconv"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

var hexPattern = regexp.MustCompile(`^[0-9a-fA-F]+$`)

func Search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	if q == "" {
		jsonError(w, "q parameter required", http.StatusBadRequest)
		return
	}

	// Try as block height (numeric)
	if height, err := strconv.ParseInt(q, 10, 64); err == nil {
		b := common.GetByteInt64(height)
		reply := clientrpc.Call(SignMessage(append([]byte("DETS"), b...)))
		if !bytes.Equal(reply, []byte("Timeout")) && len(reply) > 2 && string(reply[:2]) == "BL" {
			bb := blocks.Block{}
			bb, err = bb.GetFromBytes(reply[2:])
			if err == nil {
				jsonResponse(w, map[string]interface{}{
					"type":   "block",
					"result": blockToJSON(bb),
				})
				return
			}
		}
	}

	// An address in a prefixed form (qwd2…, 0x…): looked up as its 20 bytes
	// below; a mistake in it is told, not answered "not found".
	if looksLikeAddress(q) {
		a, err := common.ParseAddressAny(q)
		if err != nil {
			jsonError(w, "Invalid address: "+err.Error(), http.StatusBadRequest)
			return
		}
		q = hex.EncodeToString(a[:])
	}

	// Try as hex
	if hexPattern.MatchString(q) {
		b, err := hex.DecodeString(q)
		if err == nil {
			switch len(b) {
			case common.AddressLength:
				// Account lookup
				reply := clientrpc.Call(SignMessage(append([]byte("DETS"), b...)))
				if !bytes.Equal(reply, []byte("Timeout")) && len(reply) > 2 && string(reply[:2]) == "AC" {
					var acc account.Account
					if err := acc.ReadReply(reply[2:]); err != nil {
						jsonError(w, "Invalid account reply: "+err.Error(), http.StatusBadGateway)
						return
					} else {
						addr := common.Address{}
						addr.Init(acc.Address[:])
						jsonResponse(w, map[string]interface{}{
							"type": "account",
							"result": map[string]interface{}{
								"address":    addr.Text(),
								"addressHex": addr.GetHex(),
								"balance":    acc.GetBalanceConfirmedFloat(),
							},
						})
						return
					}
				}
			case common.HashLength:
				// Transaction lookup
				reply := clientrpc.Call(SignMessage(append([]byte("DETS"), b...)))
				if txLookupUnanswered(reply) {
					jsonError(w, txLookupRetry, http.StatusServiceUnavailable)
					return
				}
				if len(reply) > 2 {
					if string(reply[:2]) == "TX" && len(reply) > 3 {
						locLen := int(reply[2])
						if len(reply) > 3+locLen {
							location := string(reply[3 : 3+locLen])
							tx := transactionsDefinition.Transaction{}
							tx, _, err := tx.GetFromBytes(reply[3+locLen:])
							if err == nil {
								jsonResponse(w, map[string]interface{}{
									"type":   "transaction",
									"result": txToJSON(tx, location),
								})
								return
							}
						}
					}
				}
			}
		}
	}

	jsonError(w, "Not found", http.StatusNotFound)
}
