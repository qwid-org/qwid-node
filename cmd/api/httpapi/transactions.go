package httpapi

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/qwid-org/qwid-node/cmd/api/index"
	"github.com/qwid-org/qwid-node/cmd/api/node"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/keyactions"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// A submission's JSON body: the hex of at most common.MaxMsgSizeRPC bytes.
const maxSubmitBody = 2<<20 + 64

// refusals maps a part of the node's refusal to the reason and the sentence
// this API answers. The node's own text never leaves the service: it may
// name the operator's configuration.
var refusals = []struct{ part, reason, message string }{
	{"pool is full", "pool_full", "The transaction pool is full and this gas price does not outbid its cheapest entry. Sign it again at a higher gas price, or send it later."},
	{"insufficient funds", "insufficient_funds", "The sender's balance does not cover the fee and amount, counting its transactions already pending."},
	{"admission window", "height_window", "The transaction's height is outside the admission window. Sign it again stamped with the current height."},
	{"does not verify", "not_verified", "The transaction does not verify: a bad signature, a key that is not registered, or a transaction this account may not send yet (an account opens with a key registration first)."},
	{"banned", "banned", "The node does not take this transaction: it was refused too often or made a block fail."},
	{"hold fee", "hold_fee", "The transaction would be held (escrow or multisig) and does not pay its hold fee, or is an approval its sender may not make."},
	{"does not allow this stake change", "stake_rule", "The chain does not allow this staking operation now: a stake or unstake must wait 36 blocks after the position's last change, a stake is at least the minimum and an unstake leaves nothing or at least the minimum, a withdrawal is at most the rewards, and one operation per position is pending at a time."},
	{"try again later", "busy", "The node could not check the transaction just now. Send it again later."},
	{"send it again later", "busy", "The node could not check the transaction just now. Send it again later."},
}

// refusalOf is the reason and sentence for the node's refusal text.
func refusalOf(text string) (reason, message string) {
	for _, c := range refusals {
		if strings.Contains(text, c.part) {
			return c.reason, c.message
		}
	}
	return "refused", refusedOther
}

const (
	refusedOther   = "The node refused the transaction. It was not taken."
	outcomeUnknown = "The node did not confirm the transaction. Read its status before signing another: a second transaction would pay twice."
)

func submitError(w http.ResponseWriter, status int, code, reason, message string, resend bool) {
	e := map[string]any{"code": code, "message": message, "resend": resend}
	if reason != "" {
		e["reason"] = reason
	}
	writeStatus(w, status, map[string]any{"error": e})
}

// readBody reads exactly one JSON value of at most limit bytes into v. A
// longer body is a *http.MaxBytesError.
func readBody(w http.ResponseWriter, r *http.Request, limit int64, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	err := dec.Decode(v)
	if err == nil {
		if _, e := dec.Token(); e != io.EOF {
			err = errors.New("trailing data")
			var tooBig *http.MaxBytesError
			if errors.As(e, &tooBig) {
				err = e
			}
		}
	}
	return err
}

func (sv *server) submit(w http.ResponseWriter, r *http.Request) {
	bad := func(msg string) { writeError(w, http.StatusBadRequest, "bad_request", msg) }
	var body struct {
		Raw *string `json:"raw"`
	}
	err := readBody(w, r, maxSubmitBody, &body)
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", "the request body is larger than a transaction can be")
		return
	}
	if err != nil || body.Raw == nil || *body.Raw == "" {
		bad(`the body is {"raw":"<hex of one signed transaction>"}`)
		return
	}
	raw, err := hex.DecodeString(*body.Raw)
	if err != nil {
		bad("raw is not hexadecimal")
		return
	}
	if len(raw) > int(common.MaxMsgSizeRPC) {
		writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", "the transaction is larger than a transaction can be")
		return
	}
	var tx transactionsDefinition.Transaction
	tx, rest, err := tx.GetFromBytes(raw)
	if err != nil || len(rest) != 0 || !tx.HashMatchesBody() {
		bad("raw is not exactly one transaction whose hash matches its body")
		return
	}
	// One attempt, never a retry: a TRAN whose answer is lost may have been
	// taken.
	err = sv.n.Submit(raw)
	switch {
	case err == nil:
		writeStatus(w, http.StatusAccepted, map[string]any{"hash": hexOf(tx.Hash[:]), "state": string(index.StatePending), "executionStatus": "unknown"})
	case errors.Is(err, node.ErrMalformed):
		bad("raw is not exactly one transaction whose hash matches its body")
	case keyactions.DefiniteRefusal(err):
		reason, message := refusalOf(err.Error())
		logger.GetLogger().Printf("api: transaction %x refused: %v", tx.Hash[:8], err)
		submitError(w, http.StatusUnprocessableEntity, "tx_rejected", reason, message, true)
	default:
		logger.GetLogger().Printf("api: transaction %x: outcome unknown: %v", tx.Hash[:8], err)
		submitError(w, http.StatusGatewayTimeout, "outcome_unknown", "", outcomeUnknown, false)
	}
}

func (sv *server) status(w http.ResponseWriter, r *http.Request) {
	var hash [32]byte
	if v := r.PathValue("hash"); len(v) != 64 {
		writeError(w, http.StatusBadRequest, "bad_request", "a transaction hash is 64 hexadecimal characters")
		return
	} else if _, err := hex.Decode(hash[:], []byte(v)); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "a transaction hash is 64 hexadecimal characters")
		return
	}
	_, _, indexed, err := sv.s.Meta()
	if err != nil {
		storeFailed(w, err)
		return
	}
	row, found, err := sv.s.Tx(hash)
	if err != nil {
		storeFailed(w, err)
		return
	}
	if found {
		writeJSON(w, txJSON(row, indexed, nil))
		return
	}
	// Not indexed: the node's pools, read while the node stood still.
	for try := 0; try < accountTries; try++ {
		before, err := sv.n.Tip()
		if err != nil {
			break
		}
		loc, tx, err := sv.n.Tx(hash)
		if err != nil {
			break
		}
		after, err := sv.n.Tip()
		if err != nil {
			break
		}
		if after != before {
			continue
		}
		if loc == node.LocUnknown {
			writeError(w, http.StatusNotFound, "not_found", "the node knows no transaction with that hash - a pending transaction is lost when the node restarts, and a fork can remove an included one: send the same bytes again")
			return
		}
		fee, err := tx.CalcFee()
		if err != nil || tx.Hash != hash {
			break
		}
		out := map[string]any{"hash": hexOf(hash[:]), "kind": string(index.Classify(tx)),
			"executionStatus": "unknown",
			"amount":          amountText(tx.TxData.Amount), "fee": amountText(fee), "confirmations": 0, "final": false}
		putAddress(out, "sender", tx.TxParam.Sender.ByteValue)
		putAddress(out, "recipient", tx.TxData.Recipient.ByteValue)
		st := index.StateOf(loc)
		if st != index.StatePending {
			// On the chain, not yet in the index - the only source of
			// heights, held state and credits.
			st = index.StatePending
			out["indexing"] = true
		}
		out["state"] = string(st)
		writeJSON(w, out)
		return
	}
	nodeDown(w)
}

// putExecution writes the recorded outcome of r: executionStatus, a failure's
// executionReason and a completed deployment's contractAddress. Only the
// indexed contract body can supply them. Pending submissions may contain
// sender-provided output, and older bodies may lack the header.
func putExecution(out map[string]any, r index.TxRow) {
	out["executionStatus"] = "unknown"
	if r.Kind != index.KindContract || r.State != index.StateConfirmed {
		return
	}
	var decoder transactionsDefinition.Transaction
	tx, rest, err := decoder.GetFromBytes(r.Raw)
	if err != nil || len(rest) != 0 || tx.Hash != r.Hash {
		return
	}
	status, reason := tx.ExecutionResult()
	if status == "" {
		return
	}
	out["executionStatus"] = status
	if reason != "" {
		out["executionReason"] = reason
	}
	if status == "completed" && transactionsDefinition.IsContractDeployment(tx) {
		putAddress(out, "contractAddress", tx.ContractAddress.ByteValue)
	}
}
