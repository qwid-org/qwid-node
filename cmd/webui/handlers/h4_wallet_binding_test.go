package handlers

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/wallet"
)

// AUD-H4 / WH-M9: a request is bound to the wallet its session authorised.
// A wallet swap, logout or idle expiry while it is in flight must either let it
// finish with that wallet or make it fail - never let it sign with another -
// and a wallet whose session ended is wiped.

func newTestWallet(t *testing.T, num uint8) *wallet.Wallet {
	t.Helper()
	w := wallet.EmptyWallet(num, common.SigName(), common.SigName2())
	w.SetPassword("h4-test-password")
	acc, err := wallet.GenerateNewAccount(w, common.SigName())
	if err != nil {
		t.Skipf("cannot build wallet: %v", err)
	}
	w.Account1 = acc
	w.MainAddress = acc.Address
	acc2, err := wallet.GenerateNewAccount(w, common.SigName2())
	if err != nil {
		t.Skipf("cannot build wallet: %v", err)
	}
	w.Account2 = acc2
	if !w.Check() || !w.Check2() {
		t.Skip("test wallet not usable")
	}
	return &w
}

// resetWalletState ends any session and unpublishes the wallet around a test.
func resetWalletState(t *testing.T) {
	t.Helper()
	saved := testCurrentWallet()
	endSession()
	t.Cleanup(func() {
		endSession()
		testInstallWallet(saved)
	})
}

// rpcStub answers the node RPC over the InRPC/OutRPC pair. CNCL is held until
// release is closed; every message is recorded.
type rpcStub struct {
	mu       sync.Mutex
	msgs     [][]byte
	tran     [][]byte
	cnclSeen chan struct{}
	release  chan struct{}
	stop     chan struct{}
	once     sync.Once
}

func startRPCStub(t *testing.T) *rpcStub {
	t.Helper()
	if statistics.GetStatsManager() == nil {
		statistics.InitStatsManager()
	}
	s := &rpcStub{cnclSeen: make(chan struct{}), release: make(chan struct{}), stop: make(chan struct{})}
	st := *statistics.GetStatsManager().Stats
	st.Height = 10
	statBytes, err := common.Marshal(st, common.StatDBPrefix)
	if err != nil {
		t.Fatalf("marshal stats: %v", err)
	}
	go func() {
		for {
			select {
			case msg := <-clientrpc.InRPC:
				line, _, _ := common.BytesWithLenToBytes(msg)
				s.mu.Lock()
				s.msgs = append(s.msgs, append([]byte(nil), msg...))
				s.mu.Unlock()
				op := ""
				if len(line) >= 4 {
					op = string(line[:4])
				}
				var reply []byte
				switch op {
				case "CNCL":
					s.once.Do(func() { close(s.cnclSeen) })
					select {
					case <-s.release:
					case <-s.stop:
						return
					}
					reply = []byte("escrow cancellation transaction required")
				case "DETS":
					// The cancelled transfer waits in the escrow pool.
					reply = append([]byte("TX\x0dmemory_escrow"), 1, 2, 3)
				case "STAT":
					reply = statBytes
				case "TRAN":
					s.mu.Lock()
					s.tran = append(s.tran, append([]byte(nil), line...))
					s.mu.Unlock()
					reply = []byte("transaction sent")
				default:
					reply = []byte("x")
				}
				select {
				case clientrpc.OutRPC <- reply:
				case <-s.stop:
					return
				}
			case <-s.stop:
				return
			}
		}
	}()
	t.Cleanup(func() { s.stop <- struct{}{} })
	return s
}

func (s *rpcStub) snapshot() (msgs, tran [][]byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([][]byte(nil), s.msgs...), append([][]byte(nil), s.tran...)
}

func cancelRequest(cookies []*http.Cookie) *http.Request {
	body := `{"txHash":"` + strings.Repeat("ab", common.HashLength) + `"}`
	r := httptest.NewRequest("POST", "/api/cancel", bytes.NewBufferString(body))
	for _, c := range cookies {
		r.AddCookie(c)
	}
	return r
}

func sessionCookies() []*http.Cookie {
	rec := httptest.NewRecorder()
	startSession(rec)
	return rec.Result().Cookies()
}

// assertOnlySignedBy fails if anything the handler sent names wallet other, and
// if a transaction was submitted that is not wallet own's.
func assertOnlySignedBy(t *testing.T, s *rpcStub, own, other *wallet.Wallet) {
	t.Helper()
	msgs, tran := s.snapshot()
	for _, m := range msgs {
		if bytes.Contains(m, other.MainAddress.GetBytes()) {
			t.Fatalf("an in-flight request used the replacement wallet %s", other.MainAddress.GetHex())
		}
	}
	for _, tx := range tran {
		if !bytes.Contains(tx, own.MainAddress.GetBytes()) {
			t.Fatal("submitted transaction is not from the wallet that authorised the request")
		}
	}
}

// A wallet swap while an authorised request is in flight: the request keeps
// its wallet (or fails), never signs with the new one, and the replaced
// wallet ends up wiped.
func TestInFlightRequestKeepsItsWalletAcrossSwap(t *testing.T) {
	resetWalletState(t)
	a := newTestWallet(t, 1)
	b := newTestWallet(t, 2)
	s := startRPCStub(t)

	testInstallWallet(a)
	cookies := sessionCookies()

	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		RequireAuth(CancelTransaction)(rec, cancelRequest(cookies))
		close(done)
	}()
	select {
	case <-s.cnclSeen:
	case <-time.After(5 * time.Second):
		t.Fatal("request never reached the node")
	}

	swapped := make(chan struct{})
	go func() {
		testReplaceWallet(b)
		close(swapped)
	}()
	// Give the swap every chance to happen mid-request.
	select {
	case <-swapped:
	case <-time.After(100 * time.Millisecond):
	}
	close(s.release)

	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("in-flight request deadlocked")
	}
	select {
	case <-swapped:
	case <-time.After(10 * time.Second):
		t.Fatal("wallet swap deadlocked")
	}
	assertOnlySignedBy(t, s, a, b)
	_, tran := s.snapshot()
	t.Logf("in-flight request: HTTP %d, %d transaction(s) submitted", rec.Code, len(tran))
	if len(tran) == 0 && rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), "success") {
		t.Fatal("request reported success without submitting")
	}
	if testKeysPresent(a) {
		t.Fatal("the replaced wallet's keys are still in memory")
	}
	if testCurrentWallet() != b {
		t.Fatal("the new wallet was not published")
	}
}

// Logout while a request is in flight: the request finishes with its wallet or
// fails; afterwards the wallet is wiped and unpublished.
func TestLogoutDuringInFlightRequestWipesAfterwards(t *testing.T) {
	resetWalletState(t)
	a := newTestWallet(t, 1)
	s := startRPCStub(t)

	testInstallWallet(a)
	cookies := sessionCookies()

	done := make(chan struct{})
	go func() {
		RequireAuth(CancelTransaction)(httptest.NewRecorder(), cancelRequest(cookies))
		close(done)
	}()
	<-s.cnclSeen

	loggedOut := make(chan struct{})
	go func() {
		r := httptest.NewRequest("POST", "/api/logout", nil)
		for _, c := range cookies {
			r.AddCookie(c)
		}
		Logout(httptest.NewRecorder(), r)
		close(loggedOut)
	}()
	select {
	case <-loggedOut:
	case <-time.After(100 * time.Millisecond):
	}
	close(s.release)
	for _, ch := range []chan struct{}{done, loggedOut} {
		select {
		case <-ch:
		case <-time.After(10 * time.Second):
			t.Fatal("deadlock between logout and an in-flight request")
		}
	}
	_, tran := s.snapshot()
	for _, tx := range tran {
		if !bytes.Contains(tx, a.MainAddress.GetBytes()) {
			t.Fatal("submitted transaction is not from the session's wallet")
		}
	}
	if testKeysPresent(a) {
		t.Fatal("logout left the wallet's keys in memory")
	}
	if w := testCurrentWallet(); w == a {
		t.Fatal("logout left the ended wallet published")
	}
}

// WH-M9: logout wipes the decrypted keys.
func TestLogoutWipesWallet(t *testing.T) {
	resetWalletState(t)
	a := newTestWallet(t, 1)
	testInstallWallet(a)
	cookies := sessionCookies()
	r := httptest.NewRequest("POST", "/api/logout", nil)
	for _, c := range cookies {
		r.AddCookie(c)
	}
	Logout(httptest.NewRecorder(), r)
	if testKeysPresent(a) {
		t.Fatal("logout left the wallet's keys in memory")
	}
	if testCurrentWallet() == a {
		t.Fatal("logout left the ended wallet published")
	}
}

// Logout without the session's cookie does not touch the session's wallet.
func TestForeignLogoutDoesNotWipe(t *testing.T) {
	resetWalletState(t)
	a := newTestWallet(t, 1)
	testInstallWallet(a)
	_ = sessionCookies()
	Logout(httptest.NewRecorder(), httptest.NewRequest("POST", "/api/logout", nil))
	if !testKeysPresent(a) {
		t.Fatal("an unauthenticated logout wiped the session's wallet")
	}
}

// WH-M9: idle expiry wipes the decrypted keys, without any request arriving.
func TestIdleExpiryWipesWallet(t *testing.T) {
	resetWalletState(t)
	saved := sessionIdleTimeout
	sessionIdleTimeout = 50 * time.Millisecond
	t.Cleanup(func() { sessionIdleTimeout = saved })
	a := newTestWallet(t, 1)
	testInstallWallet(a)
	_ = sessionCookies()
	deadline := time.Now().Add(3 * time.Second)
	for testCurrentWallet() == a && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if testKeysPresent(a) {
		t.Fatal("idle expiry left the wallet's keys in memory")
	}
	if testCurrentWallet() == a {
		t.Fatal("idle expiry left the ended wallet published")
	}
}

// A revoked token (logged out, or superseded by a new session) cannot start an
// operation, and nothing reaches the node.
func TestRevokedTokenCannotStartOperation(t *testing.T) {
	resetWalletState(t)
	a := newTestWallet(t, 1)
	s := startRPCStub(t)
	close(s.release)

	testInstallWallet(a)
	old := sessionCookies()
	_ = sessionCookies() // a new session supersedes the old token
	rec := httptest.NewRecorder()
	RequireAuth(CancelTransaction)(rec, cancelRequest(old))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("superseded token: got %d, want 401", rec.Code)
	}

	cur := sessionCookies()
	r := httptest.NewRequest("POST", "/api/logout", nil)
	for _, c := range cur {
		r.AddCookie(c)
	}
	Logout(httptest.NewRecorder(), r)
	rec = httptest.NewRecorder()
	RequireAuth(CancelTransaction)(rec, cancelRequest(cur))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("logged-out token: got %d, want 401", rec.Code)
	}
	if msgs, _ := s.snapshot(); len(msgs) != 0 {
		t.Fatalf("a revoked token reached the node (%d messages)", len(msgs))
	}
}
