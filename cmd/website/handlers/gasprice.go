package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/qwid-org/qwid-node/keyactions"
)

// requestGasPrice reads a form's "Gas price" through keyactions.GasPrice
// (empty: the default; COORD-04). false: the request is answered.
func requestGasPrice(w http.ResponseWriter, text string) (int64, bool) {
	p, err := keyactions.GasPrice(text)
	if err != nil {
		JsonError(w, "Gas price: "+err.Error(), http.StatusBadRequest)
		return 0, false
	}
	return p, true
}

// bodyGasPrice is requestGasPrice for an action whose body is only the
// optional {"gasPrice": "..."}; an empty body is the default price.
func bodyGasPrice(w http.ResponseWriter, r *http.Request) (int64, bool) {
	var req struct {
		GasPrice string `json:"gasPrice"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		JsonError(w, "Invalid request body", http.StatusBadRequest)
		return 0, false
	}
	return requestGasPrice(w, req.GasPrice)
}

// submitFailed answers a TRAN that did not succeed: "resend" is true only
// when the node definitely did not take the transaction (COORD-04).
func submitFailed(w http.ResponseWriter, err error) {
	text, resend := keyactions.SubmitFailure(err)
	w.WriteHeader(http.StatusBadGateway)
	json.NewEncoder(w).Encode(map[string]interface{}{"error": text, "resend": resend})
}

// welcomeGasPrice is the gas price of every welcome payment
// (WELCOME_GAS_PRICE, SetWelcomeGasPrice); the paying wallet check counts
// the fee at it (welcomeMaxFee).
var welcomeGasPrice = keyactions.DefaultGasPrice

// SetWelcomeGasPrice sets welcomeGasPrice from WELCOME_GAS_PRICE's text
// (empty: the default); an invalid value is refused and changes nothing.
func SetWelcomeGasPrice(text string) error {
	p, err := keyactions.GasPrice(text)
	if err != nil {
		return fmt.Errorf("WELCOME_GAS_PRICE: %w", err)
	}
	welcomeGasPrice = p
	return nil
}
