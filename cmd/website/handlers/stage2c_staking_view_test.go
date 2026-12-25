package handlers

import (
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
)

// Stage 2C, task 10: the website's staking view names whose each lock is -
// a lock another address made says it does not count toward operatorship
// and when a scheme break would return it - and the account's recorded
// operator change with its height.
func TestWebsiteStakingViewShowsLocksAndOperatorChange(t *testing.T) {
	resetAccountViewCaches(t)
	wl := newOpeningTestWallet(t)
	useNodeWallet(t, wl)
	node := startKeyNode(t, `{}`)
	var grantor [common.AddressLength]byte
	grantor[0] = 0x33

	position := account.StakingPosition{ID: 2, Locked: 595, Entry: account.StakingEntry{Stake: 1000, Locks: []account.Lock{{Amount: 600, Release: 1, InitBlock: 5, Sender: grantor, Slots: 2}}}}
	pend := strings.Repeat("00", common.AddressLength)
	vals, _ := json.Marshal(map[string]interface{}{"validators": []map[string]interface{}{
		{"id": 2, "operatorAddress": hex.EncodeToString(grantor[:]), "pendingOperatorAddress": pend, "pendingOperatorFrom": 700},
	}})
	node.mu.Lock()
	node.acct = account.Account{Address: wl.MainAddress.ByteValue, Balance: 5}.ReplyBytes()
	node.accs = account.EncodePositions([]account.StakingPosition{position})
	node.vals = vals
	node.mu.Unlock()

	req := httptest.NewRequest("GET", "/api/account", nil)
	req = req.WithContext(contextWithSession(req.Context(), &Session{Username: "alice", Wallet: wl}))
	rec := httptest.NewRecorder()
	GetAccount(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		LockedAmount   float64 `json:"lockedAmount"`
		StakingDetails []struct {
			DelegatedAccount    int     `json:"delegatedAccount"`
			DelegatedAddress    string  `json:"delegatedAddress"`
			Locked              float64 `json:"locked"`
			PendingOperatorFrom int64   `json:"pendingOperatorFrom"`
			OperatorNote        string  `json:"operatorNote"`
			Locks               []struct {
				Sender string `json:"sender"`
				Own    bool   `json:"own"`
				Note   string `json:"note"`
			} `json:"locks"`
		} `json:"stakingDetails"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.StakingDetails) != 1 || resp.LockedAmount != account.Int64toFloat64(595) {
		t.Fatalf("account %s", rec.Body.String())
	}
	d := resp.StakingDetails[0]
	if d.DelegatedAccount < 1 || d.DelegatedAddress != common.AddressText(common.GetDelegatedAccountAddress(int16(d.DelegatedAccount)).ByteValue) {
		t.Fatalf("the position does not name its delegated account by number: %+v", d)
	}
	if d.PendingOperatorFrom != 700 || !strings.Contains(d.OperatorNote, "no operator from block 700") {
		t.Fatalf("operator change %+v", d)
	}
	if len(d.Locks) != 1 || d.Locks[0].Own || d.Locks[0].Sender != common.AddressText(grantor) ||
		!strings.Contains(d.Locks[0].Note, "does not count toward your operatorship") ||
		!strings.Contains(d.Locks[0].Note, "returns to") {
		t.Fatalf("locks %+v", d.Locks)
	}
}

// Fix round 1: every user's /api/account shares one STAT and one VALS reply
// per block interval.
func TestWebsiteAccountViewCachesStatAndVals(t *testing.T) {
	resetAccountViewCaches(t)
	wl := newOpeningTestWallet(t)
	useNodeWallet(t, wl)
	node := startKeyNode(t, `{}`)
	vals, _ := json.Marshal(map[string]interface{}{"validators": []map[string]interface{}{}})
	node.mu.Lock()
	node.acct = account.Account{Address: wl.MainAddress.ByteValue}.ReplyBytes()
	node.accs = account.EncodePositions(nil)
	node.vals = vals
	node.mu.Unlock()
	for i := 0; i < 10; i++ {
		req := httptest.NewRequest("GET", "/api/account", nil)
		req = req.WithContext(contextWithSession(req.Context(), &Session{Username: "alice", Wallet: wl}))
		rec := httptest.NewRecorder()
		GetAccount(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("call %d: status %d", i, rec.Code)
		}
	}
	count := map[string]int{}
	node.mu.Lock()
	for _, op := range node.ops {
		count[op]++
	}
	node.mu.Unlock()
	if count["STAT"] != 1 || count["VALS"] != 1 || count["ACCS"] != 10 {
		t.Fatalf("node calls %v: want one STAT and one VALS for ten views", count)
	}
}

// Fix round 1: /api/account is limited per account (60 a minute; the page
// asks for it only on the dashboard and after a send or stake).
func TestWebsiteAccountViewRateLimited(t *testing.T) {
	ok := func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }
	h := AccountViewRateLimit(ok)
	req := func(user string) *http.Request {
		r := httptest.NewRequest("GET", "/api/account", nil)
		return r.WithContext(contextWithSession(r.Context(), &Session{Username: user}))
	}
	for i := 1; i <= accountViewsPerMinute; i++ {
		rec := httptest.NewRecorder()
		h(rec, req("limit@example.com"))
		if rec.Code != http.StatusOK {
			t.Fatalf("call %d answered %d", i, rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	h(rec, req("limit@example.com"))
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("call %d answered %d, want 429", accountViewsPerMinute+1, rec.Code)
	}
	rec = httptest.NewRecorder()
	h(rec, req("other@example.com"))
	if rec.Code != http.StatusOK {
		t.Fatalf("another account was limited: %d", rec.Code)
	}
	if accountViewsPerMinute != 60 {
		t.Fatalf("limit %d, want 60", accountViewsPerMinute)
	}
}
