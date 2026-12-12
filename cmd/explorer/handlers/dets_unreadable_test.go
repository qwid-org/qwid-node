package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
)

// answerNext answers the explorer's next node call with reply.
func answerNext(reply string) {
	go func() {
		<-clientrpc.InRPC
		clientrpc.OutRPC <- []byte(reply)
	}()
}

// R2-SALE-01: a node that cannot read its transaction index answers DETS of a
// hash with its "try again" text, never "TX". The explorer must not call that
// transaction unknown (404): it is a 503 the visitor can retry. A bare "TX"
// (the node does not know the hash) stays a 404.
func TestTransactionLookupOnUnreadableIndexIsRetryable(t *testing.T) {
	hash := strings.Repeat("ab", 32)
	for _, c := range []struct {
		name  string
		route string
		h     http.HandlerFunc
	}{
		{"tx", "/api/tx?hash=" + hash, GetTransaction},
		{"search", "/api/search?q=" + hash, Search},
	} {
		answerNext("the node could not read its transaction index - try again")
		rr := httptest.NewRecorder()
		c.h(rr, httptest.NewRequest(http.MethodGet, c.route, nil))
		if rr.Code != http.StatusServiceUnavailable || !strings.Contains(rr.Body.String(), "try again") {
			t.Errorf("%s on an unreadable index: %d %s, want 503 with a try-again message", c.name, rr.Code, rr.Body.String())
		}
		answerNext("TX")
		rr = httptest.NewRecorder()
		c.h(rr, httptest.NewRequest(http.MethodGet, c.route, nil))
		if rr.Code != http.StatusNotFound {
			t.Errorf("%s of an unknown hash: %d %s, want 404", c.name, rr.Code, rr.Body.String())
		}
	}
}
