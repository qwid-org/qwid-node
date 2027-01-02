package httpapi

import (
	"encoding/hex"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/cmd/api/node"
	"github.com/qwid-org/qwid-node/params"
	"github.com/qwid-org/qwid-node/rpc/contractreply"
)

// maxContractBody: the most bytes a request may carry, in hex, and room for
// its other fields.
const maxContractBody = 2*contractreply.MaxCallData + 1024

// callData reads 0x-prefixed hex; "0x" is no data.
func callData(s string) ([]byte, error) {
	digits, ok := strings.CutPrefix(s, "0x")
	b, err := hex.DecodeString(digits)
	if !ok || err != nil {
		return nil, errors.New("data is 0x and an even number of hexadecimal digits")
	}
	return b, nil
}

// readContract runs a read-only call on the node's tip.
func (sv *server) readContract(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Data *string `json:"data"`
	}
	if !sv.contractBody(w, r, &body, `the body is {"data":"0x<calldata>"}`) {
		return
	}
	contract, ok := addressOf(w, r)
	if !ok {
		return
	}
	if body.Data == nil {
		writeError(w, http.StatusBadRequest, "bad_request", `the body is {"data":"0x<calldata>"}`)
		return
	}
	data, err := callData(*body.Data)
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	if len(data) > contractreply.MaxCallData {
		writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", "data is longer than a contract read may carry")
		return
	}
	sv.answerContract(w, "gasUsed", func() (contractreply.Reply, error) { return sv.n.ReadContract(contract, data) })
}

// simulate runs a call or a deployment as the next block would, for the gas to
// declare. Nothing is sent.
func (sv *server) simulate(w http.ResponseWriter, r *http.Request) {
	const shape = `the body is {"sender":"<address>","recipient":"<address, omitted to deploy>","amount":"<base units>","nonce":"<number>","data":"0x<calldata or initcode>"}`
	bad := func(msg string) { writeError(w, http.StatusBadRequest, "bad_request", msg) }
	body := struct {
		Sender    string  `json:"sender"`
		Recipient *string `json:"recipient"`
		Amount    string  `json:"amount"`
		Nonce     string  `json:"nonce"`
		Data      *string `json:"data"`
	}{Amount: "0", Nonce: "0"}
	if !sv.contractBody(w, r, &body, shape) {
		return
	}
	if body.Data == nil {
		bad(shape)
		return
	}
	sender, err := parseAddress(body.Sender)
	if err != nil {
		bad("sender: " + err.Error())
		return
	}
	var recipient [20]byte
	limit := params.MaxInitCodeSize
	if body.Recipient != nil {
		if recipient, err = parseAddress(*body.Recipient); err != nil {
			bad("recipient: " + err.Error())
			return
		}
		if recipient == ([20]byte{}) {
			bad("recipient is the zero address - omit it to simulate a deployment")
			return
		}
		limit = contractreply.MaxCallData
	}
	amount, err := strconv.ParseInt(body.Amount, 10, 64)
	if err != nil || amount < 0 {
		bad("amount is a whole number of base units, as a string")
		return
	}
	nonce, err := strconv.ParseInt(body.Nonce, 10, 64)
	if err != nil {
		bad("nonce is a whole number, as a string")
		return
	}
	data, err := callData(*body.Data)
	if err != nil {
		bad(err.Error())
		return
	}
	if len(data) > limit {
		writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", "data is longer than a transaction of this kind may carry")
		return
	}
	sv.answerContract(w, "gas", func() (contractreply.Reply, error) {
		return sv.n.Simulate(sender, recipient, amount, nonce, data)
	})
}

// contractBody reads the request's JSON, unless the operator turned the
// contract routes off. It answers an error itself.
func (sv *server) contractBody(w http.ResponseWriter, r *http.Request, v any, shape string) bool {
	if sv.cfg.NoContractReads {
		writeError(w, http.StatusNotFound, "disabled", "this service does not run contracts")
		return false
	}
	err := readBody(w, r, maxContractBody, v)
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &tooBig):
		writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", "the request body is larger than a contract call can be")
	case err != nil:
		writeError(w, http.StatusBadRequest, "bad_request", shape)
	}
	return err == nil
}

// answerContract makes the one contract call the routes may have at the node
// and writes its outcome, the gas under gasField.
func (sv *server) answerContract(w http.ResponseWriter, gasField string, run func() (contractreply.Reply, error)) {
	busy := func() {
		w.Header().Set("Retry-After", "1")
		writeError(w, http.StatusServiceUnavailable, "busy", "the node is busy - try again in a moment")
	}
	if !sv.contractRun.TryLock() {
		busy()
		return
	}
	reply, err := func() (contractreply.Reply, error) {
		defer sv.contractRun.Unlock()
		return run()
	}()
	if errors.Is(err, node.ErrBusy) {
		busy()
		return
	}
	if errors.Is(err, node.ErrTooSlow) {
		writeError(w, http.StatusServiceUnavailable, "too_slow", "the node ran out of time trying this transaction, and most likely will again: choose the gas yourself")
		return
	}
	if err != nil {
		nodeDown(w)
		return
	}
	out := map[string]any{"status": "ok", "output": "0x", "reason": "", gasField: amountText(reply.Gas), "height": reply.Height}
	if reply.Status == contractreply.Failed {
		out["status"], out["reason"] = "failed", string(reply.Data)
	} else {
		out["output"] = "0x" + hexOf(reply.Data)
	}
	if reply.Status == contractreply.Reverted {
		out["status"], out["reason"] = "reverted", "execution reverted"
		if m := blocks.RevertReason(reply.Data); m != "" {
			out["reason"] = "execution reverted: " + m
		}
	}
	writeJSON(w, out)
}
