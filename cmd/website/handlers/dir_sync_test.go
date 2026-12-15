package handlers

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/qwid-org/qwid-node/logger"
)

// RF-9: the directory sync after the rename was ignored, so a save the disk
// had not yet made durable counted as done - and a voucher, a welcome payment
// or an account opening went out on a record a power cut could still lose.
// A failed directory sync is now reported: the file is already visible, so
// nothing is undone, but the callers that record before they act withhold the
// act; every other caller counts the save as written.

func failDirSync(t *testing.T) {
	t.Helper()
	saved := syncDir
	syncDir = func(string) error { return errors.New("directory sync failed") }
	t.Cleanup(func() { syncDir = saved })
}

func TestDirSyncFailureIsReported(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.json")
	failDirSync(t)
	if err := writeFileAtomic(p, []byte("new"), 0600); !errors.Is(err, errNotDurable) {
		t.Fatalf("a failed directory sync answered %v", err)
	}
	if b, _ := os.ReadFile(p); string(b) != "new" {
		t.Fatalf("file holds %q, want the new content", b)
	}
}

func TestDirSyncFailureWithholdsTheVoucherAndKeepsTheCharge(t *testing.T) {
	env := newSaleTestEnv(t)
	env.approve()
	body := signedCheckout(t, env, map[string]string{"buyer": saleTestBuyer, "maxUsd": "100000000000"})
	working := syncDir
	failDirSync(t)
	rec := saleRequest(t, "/api/sale/voucher", "POST", body, env.cookie)
	if rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "\"voucher\"") {
		t.Fatalf("voucher signed on a charge a power cut may lose: %d %s", rec.Code, rec.Body.String())
	}
	if got := Users.GetEntry(env.user).SaleVoucherUsd; got != "100000000000" {
		t.Fatalf("in-memory spend %q, want the charge kept", got)
	}
	syncDir = working // the next fold puts the journal's record into users.json
	if err := Users.Close(); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(Users.filePath); !strings.Contains(string(data), "100000000000") {
		t.Fatalf("users.json lost the visible charge: %s", data)
	}
}

func TestDirSyncFailureWithholdsTheWelcomePayment(t *testing.T) {
	env := newEmailTestEnv(t)
	if rr := postRegister(t, `{"email":"alice@example.com","password":"password123"}`); rr.Code != http.StatusOK {
		t.Fatalf("registration failed: %d %s", rr.Code, rr.Body.String())
	}
	m := tokenInLink.FindStringSubmatch(env.lastMail(t).body)
	if m == nil {
		t.Fatal("no confirmation link")
	}
	if err := Users.Close(); err != nil { // the claim starts a new journal
		t.Fatal(err)
	}
	failDirSync(t)
	if rr := verify(t, m[1]); rr.Code != http.StatusOK {
		t.Fatalf("confirmation failed: %d %s", rr.Code, rr.Body.String())
	}
	if env.paidCount() != 0 {
		t.Fatal("welcome payment sent on a claim a power cut may lose")
	}
	e := Users.GetEntry("alice@example.com")
	if e == nil || !e.EmailVerified || !e.WelcomePaid || e.WelcomeTxHash == "" {
		t.Fatalf("confirmation or claim not kept: %+v", e)
	}
	if Faucet.totalPaid != welcomeAmountQWD {
		t.Fatalf("faucet total %d, want the claim's %d kept", Faucet.totalPaid, welcomeAmountQWD)
	}
}

func TestDirSyncFailureWithholdsTheOpening(t *testing.T) {
	newEmailTestEnv(t)
	wl := newOpeningTestWallet(t)
	useNodeWallet(t, wl)
	node := startKeyNode(t, `{}`)
	failDirSync(t)
	if err := Users.Create("alice", "password123", "wd-alice", wl.MainAddress.GetHex(), "alice@example.com"); err != nil {
		t.Fatalf("registration refused on a visible save: %v", err)
	}
	body := `{"recipient":"0x` + strings.Repeat("ab", 20) + `","amount":"1"}`
	if rec := postAs(wl, "/api/send", body, SendTransaction); rec.Code == http.StatusConflict {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if n := len(node.sent()); n != 0 {
		t.Fatalf("%d transactions sent on an opening record a power cut may lose", n)
	}
	if e := Users.GetEntry("alice"); e.OpeningTxHash == "" {
		t.Fatal("the visible opening record was undone")
	}
}

type syncedLog struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *syncedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *syncedLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func TestDirSyncFailureCountsOtherSavesAsWritten(t *testing.T) {
	newEmailTestEnv(t)
	var out syncedLog
	defer logger.CaptureForTest(&out)()
	failDirSync(t)
	if err := Users.Create("bob", "password123", "wd-bob", strings.Repeat("cd", 20), "bob@example.com"); err != nil {
		t.Fatalf("registration refused on a visible save: %v", err)
	}
	if Users.GetEntry("bob") == nil {
		t.Fatal("the visible registration was undone")
	}
	if !strings.Contains(out.String(), "WARNING: written, but not yet durable") {
		t.Fatalf("no WARNING for a save not yet durable: %q", out.String())
	}
}
