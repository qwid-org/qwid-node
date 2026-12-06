package handlers

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/wallet"
)

// Final review client I4: the paying wallet's readiness.
func TestPayerMissingNamesEachLack(t *testing.T) {
	var own1, own2, spare [common.AddressLength]byte
	own1[0], own2[0], spare[0] = 1, 2, 3
	enough := int64(welcomeAmountQWD)*100_000_000 + welcomeMaxFee()
	ready := wallet.RegisteredKeys{AnyPrimary: true, Keys: []wallet.RegisteredKey{{Address: own1, Primary: true}}}
	ready.SpareCommit.ByteValue = spare
	if m := payerMissing(ready, own1, own2, true, enough); len(m) != 0 {
		t.Fatalf("a funded, opened wallet with its primary key: %v", m)
	}
	unopened := wallet.RegisteredKeys{}
	if m := payerMissing(unopened, own1, own2, true, 0); len(m) != 3 {
		t.Fatalf("an unopened, unfunded wallet: %v, want three lacks", m)
	}
	if m := payerMissing(ready, own1, own2, false, enough); len(m) != 1 || !strings.Contains(m[0], "secondary") {
		t.Fatalf("primary paused, no own secondary key: %v", m)
	}
	if m := payerMissing(ready, own1, own2, true, enough-1); len(m) != 1 || !strings.Contains(m[0], "balance") {
		t.Fatalf("one base unit short: %v", m)
	}
}

// A paying wallet that cannot pay defers the welcome payment with that
// reason, before the hourly cap, the budget or the claim are touched.
func TestWelcomeDeferredWhileThePayerIsNotReady(t *testing.T) {
	e := newM2Env(t)
	saved := payerMissingFunc
	t.Cleanup(func() { payerMissingFunc = saved })
	payerMissingFunc = func() []string { return []string{"an opening registration"} }
	m2Verified(t, "dora")
	paidBefore := faucetPaid()
	if msg := tryPayWelcome("dora"); msg != welcomeDeferredMessage {
		t.Fatalf("message %q, want the deferral", msg)
	}
	if en := Users.GetEntry("dora"); en.WelcomePaid || e.builds != 0 || faucetPaid() != paidBefore {
		t.Fatal("a deferred payment claimed, built or reserved")
	}
	payerMissingFunc = func() []string { return nil }
	if msg := tryPayWelcome("dora"); !strings.Contains(msg, "on their way") {
		t.Fatalf("once ready: %q", msg)
	}
}

// Stage 2C task 1, M-5: the paying wallet needs the welcome amount AND the
// payment's fee; with the amount alone the node refuses the payment.
func TestPayerBalanceCountsTheFee(t *testing.T) {
	var own1, spare [common.AddressLength]byte
	own1[0], spare[0] = 1, 3
	ready := wallet.RegisteredKeys{AnyPrimary: true, Keys: []wallet.RegisteredKey{{Address: own1, Primary: true}}}
	ready.SpareCommit.ByteValue = spare
	amount := int64(welcomeAmountQWD) * 100_000_000
	if m := payerMissing(ready, own1, own1, true, amount); len(m) != 1 || !strings.Contains(m[0], "balance") {
		t.Fatalf("the welcome amount without its fee counted as enough: %v", m)
	}
	if m := payerMissing(ready, own1, own1, true, amount+welcomeMaxFee()); len(m) != 0 {
		t.Fatalf("the amount and the fee: %v", m)
	}
}

// M-6: a node that does not answer says nothing about the balance - not
// zero - and such a check is not cached.
func TestPayerStateUnknownOnTimeoutIsNotCached(t *testing.T) {
	if _, known := payerBalance(account.Account{}, errAccountTimeout); known {
		t.Fatal("a timeout was read as a known balance")
	}
	if b, known := payerBalance(account.Account{}, errors.New("unexpected account reply")); !known || b != 0 {
		t.Fatal("an address without an account record must read as balance 0")
	}
	savedCheck := checkPayerFunc
	payerMu.Lock()
	savedAt, savedLast := payerCheckedAt, payerLast
	payerCheckedAt = time.Time{}
	payerMu.Unlock()
	t.Cleanup(func() {
		checkPayerFunc = savedCheck
		payerMu.Lock()
		payerCheckedAt, payerLast = savedAt, savedLast
		payerMu.Unlock()
	})
	calls := 0
	checkPayerFunc = func() ([]string, bool) { calls++; return nil, false }
	cachedPayerMissing()
	cachedPayerMissing()
	if calls != 2 {
		t.Fatalf("an unknown payer state was cached (%d checks for 2 asks)", calls)
	}
	checkPayerFunc = func() ([]string, bool) { calls++; return []string{"x"}, true }
	cachedPayerMissing()
	if m := cachedPayerMissing(); calls != 3 || len(m) != 1 {
		t.Fatalf("a known payer state was not cached (%d checks)", calls)
	}
}
