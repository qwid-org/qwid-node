package handlers

import "testing"

// M2: a stop between Faucet.reserve and ClaimWelcome, or between a claim's
// release and its refund, leaves the lifetime total out of step with the
// durable claims and strands that much of the budget. At start the total is
// set from users.json; the claims themselves are never changed, so nothing
// is paid twice.
func TestFaucetTotalFollowsClaimsAtStart(t *testing.T) {
	newM2Env(t)
	m2Verified(t, "ann")
	m2Verified(t, "bob")
	tryPayWelcome("ann")
	restart := func() {
		t.Helper()
		if err := InitFaucetLedger(WebsiteBasePath); err != nil {
			t.Fatal(err)
		}
		if err := Faucet.MatchClaims(Users); err != nil {
			t.Fatal(err)
		}
	}

	// Stopped after a reservation, before its claim: stranded.
	Faucet.reserve(welcomeAmountQWD)
	restart()
	if got := faucetPaid(); got != welcomeAmountQWD {
		t.Fatalf("stranded reservation kept: total %d, want %d", got, welcomeAmountQWD)
	}
	if e := Users.GetEntry("ann"); !e.WelcomePaid || e.WelcomeTxHash == "" {
		t.Fatalf("the claim changed: %+v", e)
	}

	// The refund persisted, the release did not: the claim stands, so does
	// its amount.
	Faucet.refund(welcomeAmountQWD)
	restart()
	if got := faucetPaid(); got != welcomeAmountQWD {
		t.Fatalf("a claim's amount was not counted: total %d, want %d", got, welcomeAmountQWD)
	}

	// A claim from before transaction hashes were stored may have paid
	// another amount: the total is never lowered past what it could be.
	Users.mu.Lock()
	Users.users["bob"].WelcomePaid = true
	err := Users.save("bob")
	Users.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	Faucet.reserve(5000)
	restart()
	if got := faucetPaid(); got != welcomeAmountQWD+5000 {
		t.Fatalf("total lowered beside a claim of unknown amount: %d", got)
	}
	Faucet.refund(welcomeAmountQWD + 5000)
	restart()
	if got := faucetPaid(); got != 2*welcomeAmountQWD {
		t.Fatalf("total below the claims beside a legacy claim: %d, want %d", got, 2*welcomeAmountQWD)
	}
}
