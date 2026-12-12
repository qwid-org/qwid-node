package handlers

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

// (c): a registration answers a new address and one held by an unconfirmed
// earlier sign-up with the same 200 body, whether its mail went out or not:
// the reply tells nothing about the address's state; the mail does. A
// confirmed account keeps the generic 400 (WH-H3).
func TestSignupReplyDisclosesNothing(t *testing.T) {
	env := newEmailTestEnv(t)
	for _, mailFails := range []bool{false, true} {
		addr := "fresh@example.com"
		if mailFails {
			addr = "failing@example.com"
			sendMailFunc = func(to, subject, body string) error { return errors.New("smtp down") }
			publicURLFunc = func() string { return "" }
		}
		first := postRegister(t, `{"email":"`+addr+`","password":"first-pw-0001"}`)
		registerLimiter, verificationMailLimiter = newRateLimiter(), newRateLimiter()
		second := postRegister(t, `{"email":"`+addr+`","password":"second-pw-002"}`)
		if first.Code != http.StatusOK || second.Code != http.StatusOK {
			t.Fatalf("mail fails %v: codes %d and %d", mailFails, first.Code, second.Code)
		}
		if first.Body.String() != second.Body.String() {
			t.Errorf("mail fails %v: a new address and an unconfirmed sign-up get different replies:\n%s\n%s",
				mailFails, first.Body.String(), second.Body.String())
		}
		if !strings.Contains(first.Body.String(), "NO 24-word recovery phrase") {
			t.Errorf("the reply lost the recovery-phrase warning: %s", first.Body.String())
		}
	}
	env.mu.Lock()
	defer env.mu.Unlock()
	if len(env.mails) == 0 || env.mails[0].subject != "Confirm your email for QWID" ||
		!strings.Contains(env.mails[0].body, "NO 24-word recovery phrase") {
		t.Error("the confirmation mail does not carry the recovery-phrase warning")
	}
}
