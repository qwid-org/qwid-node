package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// WEB-04 (adopted from TestResearchWeb04_RegistrationStallsEveryLogin): a
// registration's bcrypt runs outside the registry lock, so a concurrent read
// (every login and session lookup) does not wait for it; the mailbox check
// is an index lookup.
func TestRegistrationDoesNotHoldTheRegistry(t *testing.T) {
	newEmailTestEnv(t)
	reg := Users
	reg.mu.Lock()
	for i := 0; i < 1000; i++ {
		e := fmt.Sprintf("user%06d@example.com", i)
		reg.users[e] = &UserEntry{PasswordHash: "x", CreatedAt: "2026-12-01T00:00:00Z", Email: e, EmailVerified: true}
	}
	reg.indexEmailsLocked()
	reg.mu.Unlock()
	if !reg.EmailTaken("user000500+tag@example.com") || reg.EmailTaken("fresh@example.com") {
		t.Fatal("the mailbox index answers wrongly")
	}

	created := make(chan error, 1)
	go func() {
		created <- reg.Create("fresh@example.com", "password123", t.TempDir(), "00", "fresh@example.com")
	}()
	time.Sleep(20 * time.Millisecond) // Create is in bcrypt now
	s := time.Now()
	reg.GetEntry("user000001@example.com")
	blocked := time.Since(s)
	if err := <-created; err != nil {
		t.Fatal(err)
	}
	if blocked > 100*time.Millisecond {
		t.Fatalf("WEB-04: one registration blocked a registry read for %v", blocked.Round(time.Millisecond))
	}
	if !reg.EmailTaken("fresh@example.com") {
		t.Fatal("a created account's mailbox is not indexed")
	}
}

// WEB-10 (adopted from TestResearchWeb10_LongPasswordRegistrationIsATimingOracle):
// a password over 72 bytes is refused before any lookup, directory or KDF,
// for a taken and a free address alike; a login with one is refused without a
// KDF slot.
func TestLongPasswordRefusedBeforeAnyWork(t *testing.T) {
	newEmailTestEnv(t)
	if err := Users.Create("taken@example.com", "correct horse battery", t.TempDir(), "00", "taken@example.com"); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("p", maxPasswordBytes+8)
	probe := func(email, ip string) (int, string, time.Duration) {
		s := time.Now()
		w := limitPost(Register, "/api/register", `{"email":"`+email+`","password":"`+long+`"}`, ip)
		return w.Code, strings.TrimSpace(w.Body.String()), time.Since(s)
	}
	c1, b1, d1 := probe("taken@example.com", "198.51.100.1")
	c2, b2, d2 := probe("free@example.com", "198.51.100.2")
	left := walletDirsOf("free@example.com")
	if c1 != c2 || b1 != b2 || d2 > d1+20*time.Millisecond || len(left) != 0 {
		t.Fatalf("WEB-10: taken %d %s in %v; free %d %s in %v; wallet directories left: %v",
			c1, b1, d1, c2, b2, d2, left)
	}

	var held []func()
	for len(held) < maxConcurrentKDF {
		held = append(held, acquireKDF(context.Background(), true))
	}
	defer func() {
		for _, r := range held {
			r()
		}
	}()
	freshLoginLimiters(t)
	s := time.Now()
	w := limitPost(Login, "/api/login", `{"email":"taken@example.com","password":"`+long+`"}`, "198.51.100.3")
	if w.Code != http.StatusUnauthorized || time.Since(s) > time.Second {
		t.Fatalf("WEB-10: login with a %d-byte password: %d after %v", len(long), w.Code, time.Since(s))
	}
}

// WEB-10: a registration that fails after making its wallet directory
// removes it.
func TestFailedRegistrationRemovesItsDirectory(t *testing.T) {
	newEmailTestEnv(t)
	atomicBeforeRename = func() error { return errors.New("disk full") } // the save fails
	t.Cleanup(func() { atomicBeforeRename = nil })
	w := postRegister(t, `{"email":"new@example.com","password":"password123"}`)
	if w.Code == http.StatusOK {
		t.Fatal("registration succeeded without a registry save")
	}
	if left := walletDirsOf("new@example.com"); len(left) != 0 {
		t.Fatalf("WEB-10: a failed registration left its wallet directory %v", left)
	}
}

// walletDirsOf lists the wallet directories made for name (users/<name>#g...).
func walletDirsOf(name string) []string {
	m, _ := filepath.Glob(UserWalletDir(WebsiteBasePath, name) + "*")
	return m
}
