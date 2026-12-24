package httpapi

import (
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

// Addresses in the /v1 contract (crypto-agility part B). A client GIVES an
// address as the text form "qwd2…" or as 0x and 40 hex digits; bare hex has
// no checksum and is refused with what to do. A reply SHOWS every address as
// the text form under its field's name, with the 40 hex digits beside it
// under "<name>Hex"; a key id likewise as "qwdkey2…". No reply builder
// formats an address by hand: they go through the put* helpers.

// parseAddress reads an address a client sent.
func parseAddress(s string) (a [20]byte, err error) { return common.ParseAddressInput(s) }

// addressOf reads the route's address and answers 400 itself.
func addressOf(w http.ResponseWriter, r *http.Request) ([20]byte, bool) {
	a, err := parseAddress(r.PathValue("address"))
	if err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", err.Error())
	}
	return a, err == nil
}

// putAddress sets m[name] to a's text form and m[name+"Hex"] to its hex.
func putAddress(m map[string]any, name string, a [20]byte) {
	m[name], m[name+"Hex"] = common.AddressText(a), hexOf(a[:])
}

// putAddressOrEmpty is putAddress with the zero address as "" in both.
func putAddressOrEmpty(m map[string]any, name string, a [20]byte) {
	if a == ([20]byte{}) {
		m[name], m[name+"Hex"] = "", ""
		return
	}
	putAddress(m, name, a)
}

// putKeyID sets m[name] to the key id's text form and m[name+"Hex"] to its hex.
func putKeyID(m map[string]any, name string, id [20]byte) {
	m[name], m[name+"Hex"] = common.KeyIDText(id), hexOf(id[:])
}

// putList sets m[name] to the text forms and m[name+"Hex"] to the hex of as.
func putList(m map[string]any, name string, as [][20]byte, text func([20]byte) string) {
	t, h := make([]string, len(as)), make([]string, len(as))
	for i := range as {
		t[i], h[i] = text(as[i]), hexOf(as[i][:])
	}
	m[name], m[name+"Hex"] = t, h
}

// zeroIsEmpty prints 20 bytes as hex, all zeros as "".
func zeroIsEmpty(a [20]byte) string {
	if a == ([20]byte{}) {
		return ""
	}
	return hexOf(a[:])
}

func policyJSON(delay int64, threshold uint8, signers [][20]byte) map[string]any {
	m := map[string]any{"escrowDelay": delay, "multisigThreshold": threshold}
	putList(m, "multisigSigners", signers, common.AddressText)
	return m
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
		body := map[string]any{"balance": amountText(acc.Balance),
			"sentCount": sent, "receivedCount": received, "height": after.Height,
			"policy": policyJSON(acc.TransactionDelay, acc.MultiSignNumber, acc.MultiSignAddresses)}
		if acc.PolicyPendingHeight > 0 || acc.PendingTransactionDelay > 0 || acc.PendingMultiSignNumber > 0 {
			p := policyJSON(acc.PendingTransactionDelay, acc.PendingMultiSignNumber, acc.PendingMultiSignAddresses)
			p["takesForceAt"] = acc.PolicyPendingHeight + common.RecoveryCommitMaturityBlocks - 1
			body["pendingPolicy"] = p
		}
		putAddress(body, "address", a)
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
		id, err := common.ParseKeyIDInput(v)
		if err != nil {
			writeError(w, http.StatusBadRequest, "bad_request", "keyId: "+err.Error())
			return
		}
		ids[i] = id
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
		keys[i] = map[string]any{"primary": rk.Primary, "scheme": rk.Scheme}
		putKeyID(keys[i], "keyId", rk.Address)
	}
	// recoveryCommit / recoveryPending are commitment hashes, not addresses:
	// plain hex. spareCommit / sparePending are the spare key's id.
	body := map[string]any{
		"hasPrimary": k.HasPrimary, "hasSecondary": k.HasSecondary, "anyPrimary": k.AnyPrimary, "anySecondary": k.AnySecondary,
		"recoveryCommit": zeroIsEmpty(k.RecoveryCommit.ByteValue), "recoveryPending": zeroIsEmpty(k.RecoveryPending.ByteValue),
		"keys": keys}
	putAddress(body, "address", a)
	for name, id := range map[string][20]byte{"spareCommit": k.SpareCommit.ByteValue, "sparePending": k.SparePending.ByteValue} {
		if id == ([20]byte{}) {
			body[name], body[name+"Hex"] = "", ""
		} else {
			putKeyID(body, name, id)
		}
	}
	putList(body, "boundElsewhere", k.BoundElsewhere, common.KeyIDText)
	writeJSON(w, body)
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
		"executionStatus": executionStatus(r),
		"amount":          amountText(r.Amount), "fee": amountText(r.Fee),
		"height": r.Height, "confirmations": n, "final": final}
	putAddress(out, "sender", r.Sender)
	putAddress(out, "recipient", r.Recipient)
	if r.CreditHeight >= 0 {
		out["creditHeight"] = r.CreditHeight
	}
	if r.Names != ([32]byte{}) {
		out["refersTo"] = hexOf(r.Names[:])
	}
	if viewer != nil {
		switch {
		case r.Sender == *viewer && r.Recipient == *viewer:
			out["direction"] = "self"
			putAddress(out, "counterparty", *viewer)
		case r.Sender == *viewer:
			out["direction"] = "sent"
			putAddress(out, "counterparty", r.Recipient)
		default:
			out["direction"] = "received"
			putAddress(out, "counterparty", r.Sender)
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
