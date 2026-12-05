package handlers

import (
	"errors"
	"strings"
	"testing"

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
	welcomeLookupFunc = func(h common.Hash) (bool, int64, error) {
		e.lookups++
		return e.known, e.nodeHeight, e.lookupErr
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
	if err := Users.MarkEmailVerified(name); err != nil {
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
	e.nodeHeight = m2TxHeight + common.MaxTransactionAgeBlocks + 1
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
	e.nodeHeight = m2TxHeight + common.MaxTransactionAgeBlocks // still valid at this height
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
	e.nodeHeight = m2TxHeight + common.MaxTransactionAgeBlocks + 10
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
