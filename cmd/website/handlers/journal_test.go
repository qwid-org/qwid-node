package handlers

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/logger"
)

// users.json keeps its changes in users.json.journal (internal/journal): a
// change is there before the call that made it returns, so a kill between the
// record and the act it allows keeps the record and the act is not made
// twice; users.json is rewritten at start and stop, so the hand edits made
// while the website is stopped are read.

const jUser = "kim@example.com"

var (
	jHash  = strings.Repeat("ab", 32)
	jHash2 = strings.Repeat("cd", 32)
)

// journalRegistry starts the registry on a users.json holding jUser,
// confirmed and KYC-approved.
func journalRegistry(t *testing.T) string {
	t.Helper()
	logger.InitLogger()
	dir := t.TempDir()
	b, err := json.Marshal(map[string]*UserEntry{jUser: {
		PasswordHash: strings.Repeat("h", 60), Address: strings.Repeat("ab", 20),
		CreatedAt: "2026-12-11T00:00:00Z", Email: jUser, EmailVerified: true, KycApproved: true,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "users.json"), b, 0600); err != nil {
		t.Fatal(err)
	}
	saved := Users
	t.Cleanup(func() { Users = saved })
	restartRegistry(t, dir)
	return dir
}

// restartRegistry starts the registry on dir again, as the next process does
// after a kill: the running one is dropped without Close.
func restartRegistry(t *testing.T, dir string) {
	t.Helper()
	if err := InitUserRegistry(dir); err != nil {
		t.Fatal(err)
	}
}

func usersFileHolds(t *testing.T, dir, s string) bool {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "users.json"))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Contains(string(b), s)
}

func TestKillBetweenWelcomeClaimAndPaymentKeepsTheClaim(t *testing.T) {
	dir := journalRegistry(t)
	if ok, err := Users.ClaimWelcome(jUser, jHash, 10); !ok || err != nil {
		t.Fatalf("claim: %v %v", ok, err)
	}
	// Killed before the payment was sent.
	if usersFileHolds(t, dir, jHash) {
		t.Fatal("users.json already holds the claim: the restart would not read the journal")
	}
	restartRegistry(t, dir)
	if e := Users.GetEntry(jUser); !e.WelcomePaid || e.WelcomeTxHash != jHash {
		t.Fatalf("after the restart: paid %v hash %q", e.WelcomePaid, e.WelcomeTxHash)
	}
	if ok, err := Users.ClaimWelcome(jUser, jHash2, 11); ok || err != nil {
		t.Fatalf("a second welcome payment was claimed after the kill: %v %v", ok, err)
	}
}

func TestKillBetweenVoucherChargeAndVoucherKeepsTheCharge(t *testing.T) {
	dir := journalRegistry(t)
	budget, maxUsd := big.NewInt(150), big.NewInt(100)
	if msg, err := Users.ChargeSaleVoucher(jUser, maxUsd, budget); msg != "" || err != nil {
		t.Fatalf("charge: %q %v", msg, err)
	}
	// Killed before the voucher was returned.
	restartRegistry(t, dir)
	if got := Users.GetEntry(jUser).SaleVoucherUsd; got != "100" {
		t.Fatalf("spend after the restart %q, want 100", got)
	}
	if msg, err := Users.ChargeSaleVoucher(jUser, maxUsd, budget); msg == "" || err != nil {
		t.Fatalf("a second voucher of 100 within a budget of 150 was charged after the kill: %q %v", msg, err)
	}
}

func TestKillBetweenOpeningRecordAndSendKeepsTheRecord(t *testing.T) {
	dir := journalRegistry(t)
	if err := Users.RecordOpening(jUser, jHash, 12); err != nil {
		t.Fatal(err)
	}
	// Killed before the opening was sent.
	restartRegistry(t, dir)
	if e := Users.GetEntry(jUser); e.OpeningTxHash != jHash || e.OpeningTxHeight != 12 {
		t.Fatalf("after the restart: opening %q at %d", e.OpeningTxHash, e.OpeningTxHeight)
	}
}

// A journal append whose fsync fails keeps nothing: no claim in memory or on
// disk, and no payment.
func TestFailedJournalAppendKeepsNoClaim(t *testing.T) {
	dir := journalRegistry(t)
	atomicBeforeRename = func() error { return errors.New("disk full") }
	t.Cleanup(func() { atomicBeforeRename = nil })
	if ok, err := Users.ClaimWelcome(jUser, jHash, 10); ok || err == nil || errors.Is(err, errNotDurable) {
		t.Fatalf("claim with a failing fsync: %v %v", ok, err)
	}
	if Users.GetEntry(jUser).WelcomePaid {
		t.Fatal("the failed claim was kept in memory")
	}
	atomicBeforeRename = nil
	restartRegistry(t, dir)
	if Users.GetEntry(jUser).WelcomePaid {
		t.Fatal("the failed claim was kept on disk")
	}
}

// A journal created without its directory synced may be lost to a power cut:
// the claim is kept (it is written) and the payment withheld (RF-9).
func TestUnsyncedJournalKeepsTheClaimAndWithholdsThePayment(t *testing.T) {
	dir := journalRegistry(t)
	failDirSync(t)
	if ok, err := Users.ClaimWelcome(jUser, jHash, 10); ok || !errors.Is(err, errNotDurable) {
		t.Fatalf("claim on an unsynced journal: %v %v", ok, err)
	}
	if !Users.GetEntry(jUser).WelcomePaid {
		t.Fatal("the written claim was not kept in memory")
	}
	restartRegistry(t, dir)
	if e := Users.GetEntry(jUser); !e.WelcomePaid || e.WelcomeTxHash != jHash {
		t.Fatal("the written claim was not read back")
	}
}

// Close writes the whole registry into users.json and removes the journal; a
// hand edit made while the website is stopped is read at the next start.
func TestStopWritesTheRegistryIntoUsersJSON(t *testing.T) {
	dir := journalRegistry(t)
	if err := Users.RecordOpening(jUser, jHash, 12); err != nil {
		t.Fatal(err)
	}
	if _, err := Users.ChargeSaleVoucher(jUser, big.NewInt(100), big.NewInt(150)); err != nil {
		t.Fatal(err)
	}
	if err := Users.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "users.json.journal")); !os.IsNotExist(err) {
		t.Fatalf("the journal is still there after Close: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "users.json"))
	if err != nil {
		t.Fatal(err)
	}
	var file map[string]*UserEntry
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	got, _ := json.Marshal(file)
	want, _ := json.Marshal(Users.users)
	if string(got) != string(want) {
		t.Fatalf("users.json after Close:\n%s\nthe registry:\n%s", got, want)
	}

	// Stopped: the operator withdraws KYC and resets the spend.
	file[jUser].KycApproved, file[jUser].SaleVoucherUsd = false, "0"
	if raw, err = json.Marshal(file); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "users.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	restartRegistry(t, dir)
	if e := Users.GetEntry(jUser); e.KycApproved || e.SaleVoucherUsd != "0" || e.OpeningTxHash != jHash {
		t.Fatalf("after the hand edit: kyc %v spend %q opening %q", e.KycApproved, e.SaleVoucherUsd, e.OpeningTxHash)
	}
}

// users.json edited while its journal holds changes not in it (an edit after
// a kill, or while the website runs) is refused: start and stop once, then
// edit.
func TestHandEditAfterAKillIsRefused(t *testing.T) {
	dir := journalRegistry(t)
	if err := Users.RecordOpening(jUser, jHash, 12); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "users.json"))
	edited := strings.Replace(string(raw), `"kyc_approved":true`, `"kyc_approved":false`, 1)
	if edited == string(raw) {
		t.Fatalf("no kyc_approved to edit in %s", raw)
	}
	if err := os.WriteFile(filepath.Join(dir, "users.json"), []byte(edited), 0600); err != nil {
		t.Fatal(err)
	}
	if err := InitUserRegistry(dir); err == nil || !strings.Contains(err.Error(), "changed while its journal holds 1 changes") {
		t.Fatalf("an edit made after a kill was accepted: %v", err)
	}
}

// A bit flipped in the length of a record before the journal's last one
// refuses the registry.
func TestDamagedJournalRecordRefusesTheRegistry(t *testing.T) {
	dir := journalRegistry(t)
	for i, h := range []string{jHash, jHash2, jHash} {
		if err := Users.RecordOpening(jUser, h, int64(i)); err != nil {
			t.Fatal(err)
		}
	}
	p := filepath.Join(dir, "users.json.journal")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var offs []int // the base, then the three changes
	for off := 0; off+12 <= len(b); off += 12 + int(binary.BigEndian.Uint32(b[off:])) {
		offs = append(offs, off)
	}
	if len(offs) != 4 {
		t.Fatalf("journal records at %v, want 4", offs)
	}
	b[offs[2]+3] ^= 1
	if err := os.WriteFile(p, b, 0600); err != nil {
		t.Fatal(err)
	}
	if err := InitUserRegistry(dir); err == nil || !strings.Contains(err.Error(), "restore") {
		t.Fatalf("a damaged journal record loaded: %v", err)
	}
}

// Every registry write, then a kill: the registry read back from users.json
// and its journal is the one the killed process held, and so is the one read
// from users.json alone once that start folded it.
func TestRegistryAfterAKillEqualsTheRegistryBeforeIt(t *testing.T) {
	dir := journalRegistry(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	const n, sq = "new@example.com", "sq@example.com"
	must(Users.Create(n, "password123", filepath.Join(dir, "users", n), strings.Repeat("cd", 20), n))
	_, err := Users.MarkEmailVerifiedIfGen(n, Users.GetEntry(n).CreatedAt)
	must(err)
	_, err = Users.ClaimWelcome(n, jHash, 10)
	must(err)
	_, err = Users.ReleaseWelcomeIf(n, jHash)
	must(err)
	must(Users.RecordOpening(jUser, jHash, 12))
	must(Users.SetPendingPasswordHash(jUser, "p1"))
	must(Users.CommitPendingPassword(jUser, "p1"))
	must(Users.SetPendingPasswordHash(jUser, "p2"))
	must(Users.AbandonPendingPassword(jUser, "p2"))
	_, err = Users.ChargeSaleVoucher(jUser, big.NewInt(100), big.NewInt(150))
	must(err)
	must(Users.SetIdentityAddress(jUser, strings.Repeat("ef", 20)))
	must(Users.Create(sq, "password123", filepath.Join(dir, "users", sq), strings.Repeat("12", 20), sq))
	e := Users.GetEntry(sq)
	if ok, err := Users.ReleaseUnconfirmed(sq, e.Email, e.CreatedAt); !ok || err != nil {
		t.Fatalf("release: %v %v", ok, err)
	}
	want, _ := json.Marshal(Users.users)
	for i := 0; i < 2; i++ {
		restartRegistry(t, dir)
		if got, _ := json.Marshal(Users.users); string(got) != string(want) {
			t.Fatalf("registry after the kill (start %d):\n%s\nwant\n%s", i+1, got, want)
		}
	}
}
