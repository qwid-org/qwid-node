package handlers

// Authenticated reads (audit 2026-12-09 plan 07 step 4): WEB-06, R2-WEB-03,
// WEB-13. Adopted from research_r3_web_run1_test.go (TestResearchWeb05_*) and
// research_r3_web_r2_test.go (TestResearchR2Web03_*).

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/wallet"
)

// viewNode answers the website's node calls and counts them by operation:
// DETS of an address with acct, PEND with pend, LTKN with ltkn (when set,
// before the first call), anything else "NO".
type viewNode struct {
	mu    sync.Mutex
	calls map[string]int
	stop  chan struct{}
	once  sync.Once
	ltkn  func(payload []byte) []byte
}

func newViewNode(t *testing.T, acc account.Account, pend []byte) *viewNode {
	t.Helper()
	acct := append([]byte("AC"), account.EncodeAccountReply(acc.Address, acc, int64(len(acc.TransactionsSender)), int64(len(acc.TransactionsRecipient)))...)
	n := &viewNode{calls: map[string]int{}, stop: make(chan struct{})}
	go func() {
		for {
			select {
			case <-n.stop:
				return
			case msg := <-clientrpc.InRPC:
				line := msg
				if l, _, err := common.BytesWithLenToBytes(msg); err == nil && len(l) >= 4 {
					line = l
				}
				op := string(line[:4])
				n.mu.Lock()
				n.calls[op]++
				n.mu.Unlock()
				switch {
				case op == "DETS" && len(line) == 4+common.AddressLength:
					clientrpc.OutRPC <- acct
				case op == "PEND" && pend != nil:
					clientrpc.OutRPC <- pend
				case op == "LTKN" && n.ltkn != nil:
					clientrpc.OutRPC <- n.ltkn(line[4:])
				default:
					clientrpc.OutRPC <- []byte("NO")
				}
			}
		}
	}()
	t.Cleanup(func() { n.once.Do(func() { n.stop <- struct{}{} }) })
	return n
}

func (n *viewNode) count(op string) int {
	n.mu.Lock()
	defer n.mu.Unlock()
	if op == "" {
		s := 0
		for _, c := range n.calls {
			s += c
		}
		return s
	}
	return n.calls[op]
}

// viewSession registers name (confirmed or not) and returns a session token.
func viewSession(t *testing.T, name string, confirmed bool, addr byte) string {
	t.Helper()
	Users.mu.Lock()
	Users.users[name] = &UserEntry{PasswordHash: "x", Email: name, EmailVerified: confirmed,
		CreatedAt: time.Now().UTC().Format(time.RFC3339)}
	Users.mu.Unlock()
	wl := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	var a common.Address
	a.ByteValue[0] = addr
	_ = wl.MainAddress.Init(a.GetBytes())
	token, err := Sessions.Create(name, &wl)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { Sessions.Delete(token) })
	return token
}

func freshViewLimits(t *testing.T) {
	t.Helper()
	savedH, savedA, savedD := historyLimiter, accountViewLimiter, dexViewLimiter
	t.Cleanup(func() {
		historyLimiter, accountViewLimiter, dexViewLimiter = savedH, savedA, savedD
		pendingView.Reset()
		tokenList.Reset()
	})
	historyLimiter, accountViewLimiter, dexViewLimiter = newRateLimiter(), newRateLimiter(), newRateLimiter()
	pendingView.Reset()
	tokenList.Reset()
}

func viewGet(h http.HandlerFunc, path, token string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, "http://wallet.example.test"+path, nil)
	r.Host = "wallet.example.test"
	r.RemoteAddr = "198.51.100.9:40000"
	r.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token})
	w := httptest.NewRecorder()
	h(w, r)
	return w
}

// WEB-06 (adopted from TestResearchWeb05_AuthenticatedFanOutIsUnlimited): the
// fourth history view of an account in a minute gets 429 with Retry-After
// and makes no node call.
func TestResearchWeb05_AuthenticatedFanOutIsUnlimited(t *testing.T) {
	newEmailTestEnv(t)
	freshViewLimits(t)
	acc := account.Account{}
	acc.Address[0] = 0x42
	for i := 0; i < 50; i++ {
		var h common.Hash
		h[0], h[1] = byte(i), 1
		acc.TransactionsSender = append(acc.TransactionsSender, h)
		h[1] = 2
		acc.TransactionsRecipient = append(acc.TransactionsRecipient, h)
	}
	node := newViewNode(t, acc, nil)
	token := viewSession(t, "fanout@example.com", true, 0x42)
	route := NodeViewRoutes()["/api/history"]
	for i := 0; i < historyPerMinute; i++ {
		if w := viewGet(route, "/api/history", token); w.Code == http.StatusTooManyRequests {
			t.Fatalf("history view %d refused", i+1)
		}
	}
	before := node.count("")
	w := viewGet(route, "/api/history", token)
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" || node.count("") != before {
		t.Fatalf("WEB-06: history view %d of a minute: %d (Retry-After %q), node calls %d -> %d",
			historyPerMinute+1, w.Code, w.Header().Get("Retry-After"), before, node.count(""))
	}
}

// WEB-06 (adopted from TestResearchWeb05_PendingDecodesTheWholePool): 100
// pending views in one block interval make one PEND; each still sees only its
// own transactions.
func TestResearchWeb05_PendingDecodesTheWholePool(t *testing.T) {
	newEmailTestEnv(t)
	freshViewLimits(t)
	me := strings.Repeat("ab", 20)
	pend := []byte(`[{"hash":"` + strings.Repeat("cd", 32) + `","sender":"` + me + `","recipient":"` + strings.Repeat("ef", 20) +
		`","amount":1.5,"height":1000,"pool":"main"},{"hash":"` + strings.Repeat("ce", 32) + `","sender":"` + strings.Repeat("11", 20) +
		`","recipient":"` + strings.Repeat("22", 20) + `","amount":2,"height":1000,"pool":"main"}]`)
	node := newViewNode(t, account.Account{}, pend)
	for i := 0; i < 100; i++ {
		wl := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
		var a common.Address
		if i%2 == 0 {
			a.ByteValue[0] = 0xab
			for j := range a.ByteValue {
				a.ByteValue[j] = 0xab
			}
		}
		_ = wl.MainAddress.Init(a.GetBytes())
		sess := &Session{Username: "p@example.com", Wallet: &wl, LastAccess: time.Now()}
		r := httptest.NewRequest(http.MethodGet, "/api/pending", nil)
		w := httptest.NewRecorder()
		GetPending(w, r.WithContext(contextWithSession(r.Context(), sess)))
		want := `"count":0`
		if i%2 == 0 {
			want = `"count":1`
		}
		if !strings.Contains(w.Body.String(), want) {
			t.Fatalf("request %d: %s, want %s", i, w.Body.String(), want)
		}
	}
	if n := node.count("PEND"); n != 1 {
		t.Fatalf("WEB-06: 100 pending views in one block interval made %d PEND calls", n)
	}
}

// R2-WEB-03 (adopted from TestResearchR2Web03_UnconfirmedAccountsMultiplyDexViews):
// unconfirmed accounts get no node-costly view at all.
func TestResearchR2Web03_UnconfirmedAccountsMultiplyDexViews(t *testing.T) {
	newEmailTestEnv(t)
	freshViewLimits(t)
	node := newViewNode(t, account.Account{}, nil)
	route := NodeViewRoutes()["/api/dex/info"]
	for i := 0; i < 3; i++ {
		token := viewSession(t, "farm"+string(rune('a'+i))+"@unread.example", false, byte(i+1))
		for j := 0; j <= dexViewsPerMinute; j++ {
			if w := viewGet(route, "/api/dex/info?token=0x"+strings.Repeat("ee", 20), token); w.Code != http.StatusForbidden {
				t.Fatalf("R2-WEB-03: an unconfirmed account's DEX view: %d %s", w.Code, w.Body.String())
			}
		}
	}
	if n := node.count(""); n != 0 {
		t.Fatalf("R2-WEB-03: unconfirmed accounts made %d node calls", n)
	}
}

// Route table (WEB-06, R2-WEB-03): every node-costly read route refuses an
// unconfirmed account without a node call, and refuses an established one
// past its per-minute limit.
func TestNodeViewRoutesAreGatedAndLimited(t *testing.T) {
	newEmailTestEnv(t)
	freshViewLimits(t)
	node := newViewNode(t, account.Account{}, nil)
	limits := map[string]int{
		"/api/history":    historyPerMinute,
		"/api/pending":    accountViewsPerMinute,
		"/api/dex/tokens": accountViewsPerMinute,
		"/api/dex/info":   dexViewsPerMinute,
	}
	routes := NodeViewRoutes()
	if len(routes) != len(limits) {
		t.Fatalf("route table has %d routes, the test knows %d", len(routes), len(limits))
	}
	unconfirmed := viewSession(t, "new@example.com", false, 1)
	legacy := "legacy_user" // an account from before email registration
	Users.mu.Lock()
	Users.users[legacy] = &UserEntry{PasswordHash: "x"}
	Users.mu.Unlock()
	if !accountEstablished(Users.GetEntry(legacy)) || accountEstablished(Users.GetEntry("new@example.com")) ||
		accountEstablished(&UserEntry{ReleasedEmail: "x@example.com"}) || accountEstablished(nil) {
		t.Fatal("accountEstablished")
	}
	for path, limit := range limits {
		h := routes[path]
		if h == nil {
			t.Fatalf("%s is not in the route table", path)
		}
		accountViewLimiter = newRateLimiter() // each route alone against the shared view limit
		q := path + "?token=bad"
		before := node.count("")
		if w := viewGet(h, q, unconfirmed); w.Code != http.StatusForbidden || node.count("") != before {
			t.Fatalf("%s for an unconfirmed account: %d, node calls %d -> %d", path, w.Code, before, node.count(""))
		}
		token := viewSession(t, "est-"+strings.Trim(strings.ReplaceAll(path, "/", "-"), "-")+"@example.com", true, 2)
		for i := 0; i < limit; i++ {
			if w := viewGet(h, q, token); w.Code == http.StatusTooManyRequests || w.Code == http.StatusForbidden {
				t.Fatalf("%s request %d of %d: %d", path, i+1, limit, w.Code)
			}
		}
		if w := viewGet(h, q, token); w.Code != http.StatusTooManyRequests {
			t.Fatalf("%s request %d: %d, want 429", path, limit+1, w.Code)
		}
	}
}

// WEB-13: the opening mutex covers only the in-flight map. One identity's
// opening stuck in its node calls does not hold another's, and a second
// request of the same identity sends nothing while the first is in flight.
func TestOpeningLockCoversOnlyTheMap(t *testing.T) {
	var a, b [common.AddressLength]byte
	a[0], b[0] = 0xa1, 0xb2
	t.Cleanup(func() {
		openingMu.Lock()
		delete(openingInFlight, a)
		delete(openingInFlight, b)
		openingMu.Unlock()
	})
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	go openOnce(a, func() (string, error) {
		close(entered)
		<-release
		return "hash-a", nil
	})
	<-entered
	done := make(chan string, 1)
	go func() {
		h, _ := openOnce(b, func() (string, error) { return "hash-b", nil })
		done <- h
	}()
	select {
	case h := <-done:
		if h != "hash-b" {
			t.Fatalf("second identity: %q", h)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("WEB-13: the second identity's opening waited for the first's node calls")
	}
	sent := false
	if _, err := openOnce(a, func() (string, error) { sent = true; return "again", nil }); !errors.Is(err, errOpeningInFlight) || sent {
		t.Fatalf("a second opening of an identity in flight: %v, sent %v", err, sent)
	}
	unblock()
	for i := 0; i < 100; i++ {
		if h, err := openOnce(a, func() (string, error) { return "", errors.New("must not run") }); err == nil && h == "hash-a" {
			break
		} else if i == 99 {
			t.Fatalf("after the first opening: %q %v", h, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	// A failed send leaves no record: the next request sends again.
	var c [common.AddressLength]byte
	c[0] = 0xc3
	t.Cleanup(func() { openingMu.Lock(); delete(openingInFlight, c); openingMu.Unlock() })
	if _, err := openOnce(c, func() (string, error) { return "", errors.New("node refused") }); err == nil {
		t.Fatal("failed send reported success")
	}
	if h, err := openOnce(c, func() (string, error) { return "hash-c", nil }); err != nil || h != "hash-c" {
		t.Fatalf("after a failed send: %q %v", h, err)
	}
}
