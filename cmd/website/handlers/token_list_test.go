package handlers

// R4-STATE-02, website half (audit 2026-12-09 plan 07): the token list view
// and every token-scale lookup share one LTKN walk per block interval.

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/keyactions"
)

func TestTokenListOneWalkPerInterval(t *testing.T) {
	newEmailTestEnv(t)
	freshViewLimits(t)
	listed := strings.Repeat("aa", 20)
	var pages, singles atomic.Int32
	var failing atomic.Bool
	node := newViewNode(t, account.Account{}, nil)
	node.ltkn = func(p []byte) []byte {
		if len(p) != common.AddressLength {
			if pages.Add(1); failing.Load() {
				return []byte("cannot read the token registry: test")
			}
		} else if singles.Add(1); hex.EncodeToString(p) != listed {
			return []byte(`{"` + hex.EncodeToString(p) + `":{"decimals":3,"symbols":"ONE"}}`)
		}
		return []byte(`{"` + listed + `":{"decimals":2,"symbols":"TKN"}}`)
	}
	var tok common.Address
	for i := range tok.ByteValue {
		tok.ByteValue[i] = 0xaa
	}
	for i := 0; i < 100; i++ {
		w := httptest.NewRecorder()
		GetTokens(w, httptest.NewRequest(http.MethodGet, "/api/dex/tokens", nil))
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"TKN"`) {
			t.Fatalf("token list view %d: %d %s", i+1, w.Code, w.Body.String())
		}
		if d, s, err := tokenDisplayFunc(tok); err != nil || d != 2 || s != "TKN" {
			t.Fatalf("token lookup %d: %d %q %v", i+1, d, s, err)
		}
		GetDexInfo(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/dex/info?token=0x"+listed, nil))
	}
	if pages.Load() != 1 || singles.Load() != 0 {
		t.Fatalf("R4-STATE-02: 100 token list views, DEX views and token lookups in one block interval made %d LTKN pages and %d single lookups, want 1 and 0",
			pages.Load(), singles.Load())
	}

	// A token the cached list lacks is asked for alone; the list is not walked again.
	var other common.Address
	other.ByteValue[0] = 0x01
	if d, sym, err := tokenDisplayFunc(other); err != nil || d != 3 || sym != "ONE" || pages.Load() != 1 || singles.Load() != 1 {
		t.Fatalf("unlisted token: %d %q %v, pages %d, single lookups %d", d, sym, err, pages.Load(), singles.Load())
	}

	saved := tokenList
	t.Cleanup(func() { tokenList = saved })
	tokenList = keyactions.NewTokenList(50 * time.Millisecond)
	view := func() string {
		w := httptest.NewRecorder()
		GetTokens(w, httptest.NewRequest(http.MethodGet, "/api/dex/tokens", nil))
		return w.Body.String()
	}
	// A failed walk is answered as no tokens and never cached.
	failing.Store(true)
	for i := 0; i < 2; i++ {
		if b := view(); !strings.Contains(b, `"tokens":{}`) {
			t.Fatalf("failed walk answered %s", b)
		}
	}
	if pages.Load() != 3 {
		t.Fatalf("two views after a failed walk made %d pages in all, want 3", pages.Load())
	}
	// The cached list expires after its window.
	failing.Store(false)
	view()
	view()
	if pages.Load() != 4 {
		t.Fatalf("two views in one window made %d pages in all, want 4", pages.Load())
	}
	time.Sleep(60 * time.Millisecond)
	if b := view(); !strings.Contains(b, `"TKN"`) || pages.Load() != 5 {
		t.Fatalf("a view after the window: %s, %d pages in all, want 5", b, pages.Load())
	}
}

// The public wallet's "Next tokens" link uses an exclusive cursor. The
// extra row used to detect a next page must appear on that next page.
func TestWebsiteTokenCursor(t *testing.T) {
	newEmailTestEnv(t)
	keys := make([]string, 129)
	for i := range keys {
		keys[i] = fmt.Sprintf("%040x", i+1)
	}
	node := newViewNode(t, account.Account{}, nil)
	node.ltkn = func(p []byte) []byte {
		if len(p) < 3 || p[0] != 'P' || binary.BigEndian.Uint16(p[1:3]) != 129 {
			return []byte("invalid page request")
		}
		records := map[string]string{}
		for _, key := range keys {
			if key > hex.EncodeToString(p[3:]) {
				records[key] = "token"
			}
		}
		b, _ := json.Marshal(records)
		return b
	}
	get := func(after string) (map[string]string, string) {
		w := httptest.NewRecorder()
		GetTokens(w, httptest.NewRequest(http.MethodGet, "/api/dex/tokens?after="+after, nil))
		var page struct {
			Tokens map[string]string
			Next   string
		}
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &page) != nil {
			t.Fatalf("page: %d %s", w.Code, w.Body)
		}
		return page.Tokens, page.Next
	}
	first, next := get("")
	if len(first) != 128 || next != keys[127] || first[keys[128]] != "" {
		t.Fatalf("first page: %d tokens, next %q", len(first), next)
	}
	last, next := get(next)
	if len(last) != 1 || last[keys[128]] != "token" || next != "" {
		t.Fatalf("last page: %v, next %q", last, next)
	}
}
