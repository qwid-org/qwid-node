package httpapi

import (
	"net/http"
	"time"
)

// dayCache: a day's figures hardly change within a minute, and a busy day's
// are a walk over all its transactions.
const dayCache = time.Minute

// daily is what the blocks of the last 24 hours hold.
func (sv *server) daily(w http.ResponseWriter, r *http.Request) {
	sv.dayMu.Lock()
	defer sv.dayMu.Unlock()
	if sv.dayBody == nil || time.Since(sv.dayAt) >= dayCache {
		d, found, err := sv.s.Day()
		if err != nil {
			storeFailed(w, err)
			return
		}
		if !found {
			writeError(w, http.StatusNotFound, "not_found", "no block is indexed yet")
			return
		}
		sv.dayBody = map[string]any{"height": d.Height, "time": d.Time, "blocks": d.Blocks,
			"transactions": d.Transactions, "senders": d.Senders, "fees": amountText(d.Fees)}
		sv.dayAt = time.Now()
	}
	writeJSON(w, sv.dayBody)
}
