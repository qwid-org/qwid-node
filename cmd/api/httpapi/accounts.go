package httpapi

import (
	"encoding/hex"
	"net/http"
	"strconv"

	"github.com/qwid-org/qwid-node/cmd/api/index"
	"github.com/qwid-org/qwid-node/common"
)

const (
	maxKeyIDs      = 32
	historyDefault = 50
	historyMax     = 100
	accountTries   = 3
)

func amountText(v int64) string { return strconv.FormatInt(v, 10) }

// parseAddress reads exactly 40 hex characters.
func parseAddress(s string) (a [20]byte, ok bool) {
	if len(s) != 40 {
		return a, false
	}
	_, err := hex.Decode(a[:], []byte(s))
	return a, err == nil
}

// addressOf reads the route's address and answers 400 itself.
func addressOf(w http.ResponseWriter, r *http.Request) ([20]byte, bool) {
	a, ok := parseAddress(r.PathValue("address"))
	if !ok {
		writeError(w, http.StatusBadRequest, "bad_request", "an address is 40 hexadecimal characters")
	}
	return a, ok
}

// zeroIsEmpty prints an address, the zero address as "".
func zeroIsEmpty(a [20]byte) string {
	if a == ([20]byte{}) {
		return ""
	}
	return hexOf(a[:])
}

func addressList(as [][20]byte) []string {
	out := make([]string, len(as))
	for i := range as {
		out[i] = hexOf(as[i][:])
	}
	return out
}

func policyJSON(delay int64, threshold uint8, signers [][20]byte) map[string]any {
	return map[string]any{"escrowDelay": delay, "multisigThreshold": threshold, "multisigSigners": addressList(signers)}
}

func (sv *server) account(w http.ResponseWriter, r *http.Request) {
	a, ok := addressOf(w, r)
	if !ok {
		return
	}
	// The balance is the node's at "height" only if the node stood still
	// around the read.
	for try := 0; try < accountTries; try++ {
		before, err := sv.n.Tip()
		if err != nil {
			break
		}
		acc, sent, received, err := sv.n.Account(a)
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
		body := map[string]any{"address": hexOf(a[:]), "balance": amountText(acc.Balance),
			"sentCount": sent, "receivedCount": received, "height": after.Height,
			"policy": policyJSON(acc.TransactionDelay, acc.MultiSignNumber, acc.MultiSignAddresses)}
		if acc.PolicyPendingHeight > 0 || acc.PendingTransactionDelay > 0 || acc.PendingMultiSignNumber > 0 {
			p := policyJSON(acc.PendingTransactionDelay, acc.PendingMultiSignNumber, acc.PendingMultiSignAddresses)
			p["takesForceAt"] = acc.PolicyPendingHeight + common.RecoveryCommitMaturityBlocks - 1
			body["pendingPolicy"] = p
		}
		writeJSON(w, body)
		return
	}
	nodeDown(w)
}

func (sv *server) keys(w http.ResponseWriter, r *http.Request) {
	a, ok := addressOf(w, r)
	if !ok {
		return
	}
	asked := r.URL.Query()["keyId"]
	if len(asked) > maxKeyIDs {
		writeError(w, http.StatusBadRequest, "bad_request", "at most 32 keyId values")
		return
	}
	ids := make([][20]byte, len(asked))
	for i, v := range asked {
		if ids[i], ok = parseAddress(v); !ok {
			writeError(w, http.StatusBadRequest, "bad_request", "a keyId is 40 hexadecimal characters")
			return
		}
	}
	k, err := sv.n.Keys(a, ids)
	if err != nil {
		// Also the node's "could not read its key registry": never
		// answered as "no keys".
		nodeDown(w)
		return
	}
	keys := make([]map[string]any, len(k.Keys))
	for i, rk := range k.Keys {
		// scheme: the key's signature scheme, part of its id (protocol 3G-1).
		keys[i] = map[string]any{"keyId": hexOf(rk.Address[:]), "primary": rk.Primary, "scheme": rk.Scheme}
	}
	writeJSON(w, map[string]any{"address": hexOf(a[:]),
		"hasPrimary": k.HasPrimary, "hasSecondary": k.HasSecondary, "anyPrimary": k.AnyPrimary, "anySecondary": k.AnySecondary,
		"recoveryCommit": zeroIsEmpty(k.RecoveryCommit.ByteValue), "recoveryPending": zeroIsEmpty(k.RecoveryPending.ByteValue),
		"spareCommit": zeroIsEmpty(k.SpareCommit.ByteValue), "sparePending": zeroIsEmpty(k.SparePending.ByteValue),
		"keys": keys, "boundElsewhere": addressList(k.BoundElsewhere)})
}

// txJSON is a transaction as the index holds it. With a viewer it adds the
// direction and the counterparty as that address sees them.
func txJSON(r index.TxRow, indexed int64, viewer *[20]byte) map[string]any {
	// Confirmations count from the block that decided it: the credit, the
	// void, or - for a transaction that credits nobody - its own block. A
	// held transfer has none.
	decided := r.Height
	switch {
	case r.CreditHeight >= 0:
		decided = r.CreditHeight
	case r.State == index.StateHeld:
		decided = -1
	case r.DecidedAt >= 0:
		decided = r.DecidedAt
	}
	n, final := confirmations(indexed, decided)
	out := map[string]any{"hash": hexOf(r.Hash[:]), "kind": string(r.Kind), "state": string(r.State),
		"sender": hexOf(r.Sender[:]), "recipient": hexOf(r.Recipient[:]),
		"amount": amountText(r.Amount), "fee": amountText(r.Fee),
		"height": r.Height, "confirmations": n, "final": final}
	if r.CreditHeight >= 0 {
		out["creditHeight"] = r.CreditHeight
	}
	if r.Names != ([32]byte{}) {
		out["refersTo"] = hexOf(r.Names[:])
	}
	if viewer != nil {
		switch {
		case r.Sender == *viewer && r.Recipient == *viewer:
			out["direction"], out["counterparty"] = "self", hexOf(viewer[:])
		case r.Sender == *viewer:
			out["direction"], out["counterparty"] = "sent", hexOf(r.Recipient[:])
		default:
			out["direction"], out["counterparty"] = "received", hexOf(r.Sender[:])
		}
	}
	return out
}

func (sv *server) history(w http.ResponseWriter, r *http.Request) {
	a, ok := addressOf(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	limit, before := historyDefault, int64(0)
	var err error
	if v := q.Get("limit"); v != "" {
		if limit, err = strconv.Atoi(v); err != nil || limit < 1 || limit > historyMax {
			writeError(w, http.StatusBadRequest, "bad_request", "limit is a number from 1 to 100")
			return
		}
	}
	if v := q.Get("cursor"); v != "" {
		if before, err = strconv.ParseInt(v, 10, 64); err != nil || before < 1 {
			writeError(w, http.StatusBadRequest, "bad_request", "cursor is the \"next\" value of an earlier page")
			return
		}
	}
	_, _, indexed, err := sv.s.Meta()
	if err != nil {
		storeFailed(w, err)
		return
	}
	rows, next, err := sv.s.History(a, before, limit)
	if err != nil {
		storeFailed(w, err)
		return
	}
	txs := make([]map[string]any, len(rows))
	for i := range rows {
		txs[i] = txJSON(rows[i], indexed, &a)
	}
	cursor := ""
	if next > 0 {
		cursor = strconv.FormatInt(next, 10)
	}
	writeJSON(w, map[string]any{"transactions": txs, "next": cursor, "indexedHeight": indexed})
}
