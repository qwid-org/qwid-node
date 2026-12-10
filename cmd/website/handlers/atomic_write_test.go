package handlers

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteFileAtomicInterruptedKeepsOld(t *testing.T) {
	p := filepath.Join(t.TempDir(), "x.json")
	if err := writeFileAtomic(p, []byte(`{"a":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	atomicBeforeRename = func() error { return errors.New("crash") }
	defer func() { atomicBeforeRename = nil }()
	if err := writeFileAtomic(p, []byte(`{"a":2`), 0600); err == nil {
		t.Fatal("expected error")
	}
	b, _ := os.ReadFile(p)
	if string(b) != `{"a":1}` {
		t.Fatalf("old file damaged: %q", b)
	}
	ents, _ := os.ReadDir(filepath.Dir(p))
	if len(ents) != 1 {
		t.Fatalf("temp file left behind: %v", ents)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0600 {
		t.Fatalf("mode %v", fi.Mode())
	}
}

func TestUsersSaveFailureReportedAndOldFileLoads(t *testing.T) {
	dir := t.TempDir()
	if err := InitUserRegistry(dir); err != nil {
		t.Fatal(err)
	}
	if err := Users.Create("bob", "password1", "wd", "aa", ""); err != nil {
		t.Fatal(err)
	}
	atomicBeforeRename = func() error { return errors.New("disk full") }
	defer func() { atomicBeforeRename = nil }()
	if err := Users.Create("carol", "password1", "wd", "bb", ""); err == nil {
		t.Fatal("save error not reported")
	}
	if Users.Exists("carol") {
		t.Fatal("unsaved user kept in memory")
	}
	atomicBeforeRename = nil
	if err := InitUserRegistry(dir); err != nil {
		t.Fatalf("old file not loadable: %v", err)
	}
	if !Users.Exists("bob") || Users.Exists("carol") {
		t.Fatal("wrong registry content")
	}
}

func TestUsersExistingFormatLoads(t *testing.T) {
	dir := t.TempDir()
	fixture := `{"old":{"password_hash":"h","wallet_dir":"w","address":"ab","created_at":"2026-01-01T00:00:00Z"},
"new":{"password_hash":"h","wallet_dir":"w","address":"cd","created_at":"x","email":"a@b.co","email_verified":true,"welcome_paid":true,"kyc_approved":true}}`
	if err := os.WriteFile(filepath.Join(dir, "users.json"), []byte(fixture), 0600); err != nil {
		t.Fatal(err)
	}
	if err := InitUserRegistry(dir); err != nil {
		t.Fatal(err)
	}
	e := Users.GetEntry("new")
	if e == nil || !e.KycApproved || !e.WelcomePaid || e.Email != "a@b.co" {
		t.Fatalf("%+v", e)
	}
	if !Users.IsKycApproved("new") || Users.IsKycApproved("old") {
		t.Fatal("kyc")
	}
}

func TestGetEntryReturnsCopy(t *testing.T) {
	if err := InitUserRegistry(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if err := Users.Create("dan", "password1", "wd", "aa", ""); err != nil {
		t.Fatal(err)
	}
	e := Users.GetEntry("dan")
	e.KycApproved = true
	e.Address = "evil"
	if Users.IsKycApproved("dan") || Users.GetEntry("dan").Address != "aa" {
		t.Fatal("mutation of the copy reached the registry")
	}
}

func TestReleaseWelcomeReportsSaveError(t *testing.T) {
	if err := InitUserRegistry(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if err := Users.Create("eve", "password1", "wd", "aa", "eve@example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := Users.MarkEmailVerifiedIfGen("eve", Users.GetEntry("eve").CreatedAt); err != nil {
		t.Fatal(err)
	}
	if ok, err := Users.ClaimWelcome("eve", "ab", 0); !ok || err != nil {
		t.Fatal(ok, err)
	}
	atomicBeforeRename = func() error { return errors.New("io") }
	defer func() { atomicBeforeRename = nil }()
	if released, err := Users.ReleaseWelcomeIf("eve", "ab"); !released || err == nil {
		t.Fatal("release save error swallowed", released, err)
	}
}

func TestVerificationsTakeSaveFailure(t *testing.T) {
	dir := t.TempDir()
	if err := InitEmailVerifications(dir); err != nil {
		t.Fatal(err)
	}
	tok, err := Verifications.issue(tokenConfirm, "u", "u@example.com", "g")
	if err != nil {
		t.Fatal(err)
	}
	atomicBeforeRename = func() error { return errors.New("io") }
	_, ok, err := Verifications.takeToken(tokenConfirm, tok)
	atomicBeforeRename = nil
	if err == nil || ok {
		t.Fatalf("take must fail on save error: ok=%v err=%v", ok, err)
	}
	// The token was not consumed, so a retry works.
	if p, ok, err := Verifications.takeToken(tokenConfirm, tok); !ok || err != nil || p.Username != "u" {
		t.Fatalf("retry: %v %v", ok, err)
	}
	// Reload: old file loadable.
	if err := InitEmailVerifications(dir); err != nil {
		t.Fatal(err)
	}
	_ = strings.TrimSpace
}

func TestFaucetSaveFailureAtomic(t *testing.T) {
	dir := t.TempDir()
	f := &FaucetLedger{filePath: filepath.Join(dir, "faucet.json"), budgetQWD: 100}
	if !f.reserve(10) {
		t.Fatal("reserve")
	}
	atomicBeforeRename = func() error { return errors.New("io") }
	defer func() { atomicBeforeRename = nil }()
	if f.reserve(10) {
		t.Fatal("reserve must refuse when the total cannot be persisted")
	}
	g := &FaucetLedger{filePath: f.filePath}
	if err := g.load(); err != nil || g.totalPaid != 10 {
		t.Fatalf("%v %d", err, g.totalPaid)
	}
}
