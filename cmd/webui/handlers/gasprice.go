package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/qwid-org/qwid-node/keyactions"
)

// requestGasPrice reads a form's "Gas price" through keyactions.GasPrice
// (empty: the default; COORD-04). false: the request is answered.
func requestGasPrice(w http.ResponseWriter, text string) (int64, bool) {
	p, err := keyactions.GasPrice(text)
	if err != nil {
		jsonError(w, "Gas price: "+err.Error(), http.StatusBadRequest)
		return 0, false
	}
	return p, true
}

// bodyGasPrice is requestGasPrice for an action whose body is only the
// optional {"gasPrice": "...", "quote": bool}; an empty body is the default
// price, no quote.
func bodyGasPrice(w http.ResponseWriter, r *http.Request) (price int64, quote, ok bool) {
	var req struct {
		GasPrice string `json:"gasPrice"`
		Quote    bool   `json:"quote"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		jsonError(w, "Invalid request body", http.StatusBadRequest)
		return 0, false, false
	}
	price, ok = requestGasPrice(w, req.GasPrice)
	return price, req.Quote, ok
}

// submitFailed answers a TRAN that did not succeed: "resend" is true only
// when the node definitely did not take the transaction (COORD-04).
func submitFailed(w http.ResponseWriter, err error) {
	text, resend := keyactions.SubmitFailure(err)
	w.WriteHeader(http.StatusBadGateway)
	json.NewEncoder(w).Encode(map[string]interface{}{"error": text, "resend": resend})
}
