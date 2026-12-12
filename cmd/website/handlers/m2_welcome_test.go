package handlers

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// AUD-M2: the welcome payment must neither be stranded (claimed, never sent)
// nor paid twice (an ambiguous node reply treated as a refusal).

type m2Env struct {
	*emailTestEnv
	submits    int
	submitErr  error
	known      bool
	loc        string
	lookupGate func()
	nodeHeight int64
	lookupErr  error
	lookups    int
	builds     int
}

const m2TxHeight = 1000

func newM2Env(t *testing.T) *m2Env {
	t.Helper()
	e := &m2Env{emailTestEnv: newEmailTestEnv(t)}
	savedB, savedS, savedL, savedP := buildWelcomeTxFunc, submitWelcomeFunc, welcomeLookupFunc, payWelcomeFunc
	t.Cleanup(func() {
		buildWelcomeTxFunc, submitWelcomeFunc, welcomeLookupFunc, payWelcomeFunc = savedB, savedS, savedL, savedP
	})
	buildWelcomeTxFunc = func(recipient common.Address) (transactionsDefinition.Transaction, error) {
		e.builds++
		tx := transactionsDefinition.Transaction{Height: m2TxHeight}
		tx.Hash[0] = byte(e.builds)
		tx.Hash[31] = 0xAB
		tx.TxData.Recipient = recipient
		return tx, nil
	}
	submitWelcomeFunc = func(tx transactionsDefinition.Transaction) error {
		e.submits++
		return e.submitErr
	}
	welcomeReconcileLimiter = newRateLimiter()
	welcomeLookupFunc = func(h common.Hash) (string, int64, error) {
		e.mu.Lock()
		e.lookups++
		gate := e.lookupGate
		known, loc := e.known, e.loc
		e.mu.Unlock()
		if gate != nil {
			gate()
		}
		if h[0] != 1 { // only the first transaction is ever unknown
			loc = "confirmed_db"
		}
		if known && loc == "" {
			loc = "confirmed_db"
		}
		return loc, e.nodeHeight, e.lookupErr
	}
	// synchronous submission through the real path
	payWelcomeFunc = func(username string, tx transactionsDefinition.Transaction) {
		submitWelcomeTransaction(username, tx)
	}
	return e
}

func m2Verified(t *testing.T, name string) {
	t.Helper()
	if err := Users.Create(name, "password123", "wd-"+name, strings.Repeat("ab", 20), name+"@example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := Users.MarkEmailVerifiedIfGen(name, Users.GetEntry(name).CreatedAt); err != nil {
		t.Fatal(err)
	}
}

func faucetPaid() int64 {
	Faucet.mu.Lock()
	defer Faucet.mu.Unlock()
	return Faucet.totalPaid
}

func TestM2TimeoutKeepsClaimAndReservation(t *testing.T) {
	e := newM2Env(t)
	m2Verified(t, "eve")
	e.submitErr = errors.New("Timeout")
	tryPayWelcome("eve")
	en := Users.GetEntry("eve")
	if !en.WelcomePaid || en.WelcomeTxHash == "" {
		t.Fatalf("claim lost on Timeout: %+v", en)
	}
	if faucetPaid() != welcomeAmountQWD {
		t.Fatalf("reservation refunded on Timeout: %d", faucetPaid())
	}
}

func TestM2EmptyReplyKeepsClaim(t *testing.T) {
	e := newM2Env(t)
	m2Verified(t, "eve")
	e.submitErr = errors.New("node gave no answer")
	tryPayWelcome("eve")
	if !Users.GetEntry("eve").WelcomePaid {
		t.Fatal("claim released on an empty reply")
	}
}

func TestM2ExplicitRejectionReleases(t *testing.T) {
	e := newM2Env(t)
	m2Verified(t, "eve")
	e.submitErr = errors.New("transaction rejected: insufficient funds")
	tryPayWelcome("eve")
	en := Users.GetEntry("eve")
	if en.WelcomePaid || en.WelcomeTxHash != "" {
		t.Fatalf("claim kept after an explicit rejection: %+v", en)
	}
	if faucetPaid() != 0 {
		t.Fatalf("reservation kept after a rejection: %d", faucetPaid())
	}
}

func TestM2ResendKnownHashDoesNotPayAgain(t *testing.T) {
	e := newM2Env(t)
	m2Verified(t, "eve")
	e.submitErr = errors.New("Timeout")
	tryPayWelcome("eve")
	e.known = true
	e.nodeHeight = m2TxHeight + common.MaxTransactionAgeBlocks + 500 // even past the window
	msg := tryPayWelcome("eve")
	if e.submits != 1 || e.builds != 1 {
		t.Fatalf("paid again: submits=%d builds=%d", e.submits, e.builds)
	}
	if !strings.Contains(msg, "already") {
		t.Fatalf("message: %q", msg)
	}
	if !Users.GetEntry("eve").WelcomePaid {
		t.Fatal("claim dropped for a known transaction")
	}
}

func TestM2ResendUnknownExpiredRetries(t *testing.T) {
	e := newM2Env(t)
	m2Verified(t, "eve")
	e.submitErr = errors.New("Timeout")
	tryPayWelcome("eve")
	first := Users.GetEntry("eve").WelcomeTxHash
	e.known = false
	e.nodeHeight = m2TxHeight + common.MaxTransactionAgeBlocks + common.ExpiryMarginBlocks + 1
	e.submitErr = nil
	tryPayWelcome("eve")
	if e.builds != 2 || e.submits != 2 {
		t.Fatalf("no retry: builds=%d submits=%d", e.builds, e.submits)
	}
	en := Users.GetEntry("eve")
	if !en.WelcomePaid || en.WelcomeTxHash == "" || en.WelcomeTxHash == first {
		t.Fatalf("entry after retry: %+v (first %s)", en, first)
	}
	if faucetPaid() != welcomeAmountQWD {
		t.Fatalf("budget after retry: %d (the stale reservation must be refunded)", faucetPaid())
	}
}

func TestM2ResendUnknownInsideWindowDoesNotRetry(t *testing.T) {
	e := newM2Env(t)
	m2Verified(t, "eve")
	e.submitErr = errors.New("Timeout")
	tryPayWelcome("eve")
	e.known = false
	e.nodeHeight = m2TxHeight + common.MaxTransactionAgeBlocks + common.ExpiryMarginBlocks // boundary: still inside
	tryPayWelcome("eve")
	if e.builds != 1 || e.submits != 1 {
		t.Fatalf("retried inside the window: builds=%d submits=%d", e.builds, e.submits)
	}
	if !Users.GetEntry("eve").WelcomePaid {
		t.Fatal("claim released inside the window")
	}
}

func TestM2LookupErrorKeepsClaim(t *testing.T) {
	e := newM2Env(t)
	m2Verified(t, "eve")
	e.submitErr = errors.New("Timeout")
	tryPayWelcome("eve")
	e.lookupErr = errors.New("timeout")
	e.nodeHeight = 1 << 40
	tryPayWelcome("eve")
	if e.builds != 1 {
		t.Fatal("retried although the node could not be asked")
	}
}

// A crash between the claim and the send: the entry is paid with a hash. The
// restart reloads it, and a later resend reconciles it by the hash.
func TestM2CrashAfterClaimIsReconciled(t *testing.T) {
	e := newM2Env(t)
	m2Verified(t, "eve")
	payWelcomeFunc = func(string, transactionsDefinition.Transaction) {} // process dies before the send
	tryPayWelcome("eve")
	if e.submits != 0 {
		t.Fatal("test setup")
	}
	en := Users.GetEntry("eve")
	if !en.WelcomePaid || en.WelcomeTxHash == "" {
		t.Fatalf("hash not stored with the claim: %+v", en)
	}
	// restart
	if err := InitUserRegistry(WebsiteBasePath); err != nil {
		t.Fatal(err)
	}
	if got := Users.GetEntry("eve"); got.WelcomeTxHash != en.WelcomeTxHash {
		t.Fatalf("hash lost on reload: %+v", got)
	}
	// never reached the node, window over: the resend pays
	e.known = false
	e.nodeHeight = m2TxHeight + common.MaxTransactionAgeBlocks + common.ExpiryMarginBlocks + 10
	payWelcomeFunc = func(username string, tx transactionsDefinition.Transaction) { submitWelcomeTransaction(username, tx) }
	tryPayWelcome("eve")
	if e.submits != 1 {
		t.Fatalf("not reconciled: submits=%d", e.submits)
	}
}

func TestM2StrandedWithoutHashIsListed(t *testing.T) {
	newM2Env(t)
	m2Verified(t, "old")
	m2Verified(t, "new")
	Users.mu.Lock()
	Users.users["old"].WelcomePaid = true // a claim from before the hash existed
	Users.users["new"].WelcomePaid = true
	Users.users["new"].WelcomeTxHash = strings.Repeat("cd", 32)
	Users.mu.Unlock()
	got := Users.PaidWithoutHash()
	if len(got) != 1 || got[0] != "old" {
		t.Fatalf("PaidWithoutHash = %v", got)
	}
}

func TestIsExplicitRejection(t *testing.T) {
	for msg, want := range map[string]bool{
		"transaction rejected: x": true,
		"transaction rejected: 1 field(s) under a topic other than the transaction topic TT": true,
		"Timeout":             false,
		"node gave no answer": false,
		"":                    false,
		"transaction sent":    false,
	} {
		if got := isExplicitRejection(errors.New(msg)); got != want {
			t.Errorf("%q: %v", msg, got)
		}
	}
}

func TestM2PastWindowWithoutMarginDoesNotRetry(t *testing.T) {
	e := newM2Env(t)
	m2Verified(t, "eve")
	e.submitErr = errors.New("Timeout")
	tryPayWelcome("eve")
	e.nodeHeight = m2TxHeight + common.MaxTransactionAgeBlocks + 1 // past the window, inside the margin
	tryPayWelcome("eve")
	if e.builds != 1 {
		t.Fatal("retried inside the reorg margin")
	}
}

// A voided payment needs support. A pool_db body is pending, then absent once
// it can no longer be included (R2-WEB-02, welcome_pending_test.go).
func TestM2VoidedNeedsSupport(t *testing.T) {
	for _, loc := range []string{"cancelled", "expired"} {
		e := newM2Env(t)
		m2Verified(t, "eve")
		e.submitErr = errors.New("Timeout")
		tryPayWelcome("eve")
		e.loc = loc
		e.nodeHeight = 1 << 40
		msg := tryPayWelcome("eve")
		if e.builds != 1 || !strings.Contains(msg, "support") {
			t.Fatalf("%s: builds=%d msg=%q", loc, e.builds, msg)
		}
	}
}

// Two resends racing on one stale claim: one new payment, one refund.
func TestM2ConcurrentResendsPayOnce(t *testing.T) {
	e := newM2Env(t)
	m2Verified(t, "eve")
	e.submitErr = errors.New("Timeout")
	tryPayWelcome("eve")
	e.nodeHeight = m2TxHeight + common.MaxTransactionAgeBlocks + common.ExpiryMarginBlocks + 1
	e.submitErr = nil
	release := make(chan struct{})
	e.lookupGate = func() { <-release }
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); tryPayWelcome("eve") }()
	}
	time.Sleep(100 * time.Millisecond)
	close(release)
	wg.Wait()
	e.mu.Lock()
	b, s := e.builds, e.submits
	e.mu.Unlock()
	if b != 2 || s != 2 {
		t.Fatalf("builds=%d submits=%d (want 1 original + 1 retry)", b, s)
	}
	if faucetPaid() != welcomeAmountQWD {
		t.Fatalf("budget %d: refunded twice or not at all", faucetPaid())
	}
}

// A late rejection of an old transaction must not clear a newer claim.
func TestM2LateRejectionKeepsNewerClaim(t *testing.T) {
	e := newM2Env(t)
	m2Verified(t, "eve")
	e.submitErr = nil
	tryPayWelcome("eve")
	newer := Users.GetEntry("eve").WelcomeTxHash
	old := transactionsDefinition.Transaction{}
	old.Hash[0] = 0x77
	e.submitErr = errors.New("transaction rejected: late")
	submitWelcomeTransaction("eve", old)
	if got := Users.GetEntry("eve"); !got.WelcomePaid || got.WelcomeTxHash != newer {
		t.Fatalf("newer claim cleared: %+v", got)
	}
	if faucetPaid() != welcomeAmountQWD {
		t.Fatalf("refunded for a stale rejection: %d", faucetPaid())
	}
}

// An unincluded welcome payment is paid again only once no fork rewind can
// bring back a block including it: a block above stamp + 8640 cannot include
// it, and a rewind removes at most MaxForkRewindDepth (128) blocks - blocked
// at stamp + 8768, released at stamp + 8769.
func TestWelcomeRetryWaitsOutAForkRewind(t *testing.T) {
	if common.MaxTransactionAgeBlocks+common.MaxForkRewindDepth != 8768 {
		t.Fatalf("window + rewind = %d, the test expects 8768", common.MaxTransactionAgeBlocks+common.MaxForkRewindDepth)
	}
	e := newM2Env(t)
	m2Verified(t, "eve")
	e.submitErr = errors.New("Timeout")
	tryPayWelcome("eve")
	e.known, e.submitErr = false, nil
	e.nodeHeight = m2TxHeight + 8768
	tryPayWelcome("eve")
	if e.builds != 1 || e.submits != 1 || !Users.GetEntry("eve").WelcomePaid {
		t.Fatalf("paid again at stamp + 8768, where a rewind can still include the first: builds=%d submits=%d", e.builds, e.submits)
	}
	e.nodeHeight = m2TxHeight + 8769
	tryPayWelcome("eve")
	if e.builds != 2 || e.submits != 2 {
		t.Fatalf("not paid again at stamp + 8769: builds=%d submits=%d", e.builds, e.submits)
	}
}
