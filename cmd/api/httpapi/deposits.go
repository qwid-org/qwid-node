package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/qwid-org/qwid-node/cmd/api/index"
)

const (
	maxDepositAddresses = 1000
	depositDefault      = 500
	depositMax          = 1000
	maxDepositBody      = 64 << 10
)

var (
	errOtherIndex = errors.New("cursor of another index")
	errBadCursor  = errors.New("malformed cursor")
)

// A cursor names the index it came from: after a rebuilt database or a new
// genesis the sequence numbers mean other events, and a cursor carried over
// would skip or repeat deposits silently.
func encodeCursor(indexID string, seq int64) string {
	return indexID + "." + strconv.FormatInt(seq, 10)
}

func decodeCursor(s, indexID string) (int64, error) {
	if s == "" {
		return 0, nil
	}
	id, num, ok := strings.Cut(s, ".")
	if !ok || id == "" {
		return 0, errBadCursor
	}
	if id != indexID {
		return 0, errOtherIndex
	}
	seq, err := strconv.ParseInt(num, 10, 64)
	if err != nil || seq < 0 || strconv.FormatInt(seq, 10) != num {
		return 0, errBadCursor
	}
	return seq, nil
}

func (sv *server) deposits(w http.ResponseWriter, r *http.Request) {
	bad := func(msg string) { writeError(w, http.StatusBadRequest, "bad_request", msg) }
	var q struct {
		Addresses []string `json:"addresses"`
		Cursor    string   `json:"cursor"`
		Limit     *int     `json:"limit"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxDepositBody))
	err := dec.Decode(&q)
	if err == nil {
		if _, e := dec.Token(); e != io.EOF {
			err = errors.New("trailing data")
		}
	}
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &tooBig), len(q.Addresses) > maxDepositAddresses:
		writeError(w, http.StatusBadRequest, "too_many_addresses", "at most 1000 addresses a query - split the list")
		return
	case err != nil:
		bad(`the body is {"addresses":["<hex>",...],"cursor":"<from the last reply>","limit":n}`)
		return
	case len(q.Addresses) == 0:
		bad("addresses is empty")
		return
	}
	limit := depositDefault
	if q.Limit != nil {
		if limit = *q.Limit; limit < 1 || limit > depositMax {
			bad("limit is a number from 1 to 1000")
			return
		}
	}
	seen := make(map[[20]byte]bool, len(q.Addresses))
	addrs := make([][20]byte, 0, len(q.Addresses))
	for _, s := range q.Addresses {
		a, err := parseAddress(s)
		if err != nil {
			bad(err.Error())
			return
		}
		if !seen[a] {
			seen[a] = true
			addrs = append(addrs, a)
		}
	}
	_, id, indexed, err := sv.s.Meta()
	if err != nil {
		storeFailed(w, err)
		return
	}
	after, err := decodeCursor(q.Cursor, id)
	if err == errOtherIndex {
		writeError(w, http.StatusConflict, "cursor_from_another_index",
			"this cursor is of another index (the index was rebuilt, or the chain restarted): start again from an empty cursor and reconcile")
		return
	}
	if err != nil {
		bad("cursor is the \"cursor\" value of an earlier reply")
		return
	}
	evs, err := sv.s.Events(addrs, after, limit)
	if err != nil {
		storeFailed(w, err)
		return
	}
	out := make([]map[string]any, len(evs))
	for i, e := range evs {
		var n int64
		var final bool
		// A credit a fork undid is no longer on the chain (S4): it has no
		// confirmations and is never final, whatever its height - a reader
		// that sees it before its revert event (another page, a restart
		// from an empty cursor) must not count it.
		if e.Type == index.EventCredit && !e.Reverted {
			n, final = confirmations(indexed, e.Height)
		}
		out[i] = map[string]any{"seq": strconv.FormatInt(e.Seq, 10), "type": e.Type,
			"txHash": hexOf(e.TxHash[:]), "amount": amountText(e.Amount), "creditHeight": e.Height,
			"confirmations": n, "final": final, "reverted": e.Reverted}
		putAddress(out[i], "address", e.Address)
		after = e.Seq
	}
	_, nodeHeight := sv.ix.Lag()
	writeJSON(w, map[string]any{"events": out, "cursor": encodeCursor(id, after),
		"indexedHeight": indexed, "nodeHeight": max(nodeHeight, indexed)})
}
