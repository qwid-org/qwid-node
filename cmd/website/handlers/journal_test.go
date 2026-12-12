package handlers

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"math/big"
	"os"
	"os/exec"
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

// recordOpening records hash for name while the entry is still the current one.
func recordOpening(name, hash string, height int64) error {
	gen, address, prev := "", "", ""
	if e := Users.GetEntry(name); e != nil {
		gen, address, prev = e.CreatedAt, e.Address, e.OpeningTxHash
	}
	return Users.RecordOpening(name, hash, height, gen, address, prev)
}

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
	if err := recordOpening(jUser, jHash, 12); err != nil {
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
	if err := recordOpening(jUser, jHash, 12); err != nil {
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
	if err := recordOpening(jUser, jHash, 12); err != nil {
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
		if err := recordOpening(jUser, h, int64(i)); err != nil {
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

// killedCopy starts a registry on a copy of dir's users.json and its
// journal, as a kill leaves them, and then on that copy again, from the
// users.json its first start folded; it gives back both registries' entries
// and leaves Users as it was.
func killedCopy(t *testing.T, dir string) (replayed, folded []byte) {
	t.Helper()
	cp := t.TempDir()
	for _, name := range []string{"users.json", "users.json.journal"} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cp, name), b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	running := Users
	defer func() { Users = running }()
	restartRegistry(t, cp)
	replayed, _ = json.Marshal(Users.users)
	restartRegistry(t, cp)
	folded, _ = json.Marshal(Users.users)
	return replayed, folded
}

// After every registry write a kill leaves a users.json and journal that
// read back as the registry the killed process held - and so does the
// users.json the next start folded them into.
func TestRegistryAfterAKillEqualsTheRegistryBeforeIt(t *testing.T) {
	dir := journalRegistry(t)
	const n, sq = "new@example.com", "sq@example.com"
	ok := func(_ bool, err error) error { return err }
	steps := []struct {
		name string
		do   func() error
	}{
		{"Create", func() error {
			return Users.Create(n, "password123", filepath.Join(dir, "users", n), strings.Repeat("cd", 20), n)
		}},
		{"MarkEmailVerifiedIfGen", func() error { return ok(Users.MarkEmailVerifiedIfGen(n, Users.GetEntry(n).CreatedAt)) }},
		{"ClaimWelcome", func() error { return ok(Users.ClaimWelcome(n, jHash, 10)) }},
		{"ReleaseWelcomeIf", func() error { return ok(Users.ReleaseWelcomeIf(n, jHash)) }},
		{"RecordOpening", func() error { return recordOpening(jUser, jHash, 12) }},
		{"SetPendingPasswordHash", func() error { return Users.SetPendingPasswordHash(jUser, "p1") }},
		{"CommitPendingPassword", func() error { return Users.CommitPendingPassword(jUser, "p1") }},
		{"SetPendingPasswordHash again", func() error { return Users.SetPendingPasswordHash(jUser, "p2") }},
		{"AbandonPendingPassword", func() error { return Users.AbandonPendingPassword(jUser, "p2") }},
		{"ChargeSaleVoucher", func() error {
			_, err := Users.ChargeSaleVoucher(jUser, big.NewInt(100), big.NewInt(150))
			return err
		}},
		{"SetIdentityAddress", func() error { return Users.SetIdentityAddress(jUser, strings.Repeat("ef", 20)) }},
		{"Create a sign-up", func() error {
			return Users.Create(sq, "password123", filepath.Join(dir, "users", sq), strings.Repeat("12", 20), sq)
		}},
		{"ReleaseUnconfirmed", func() error {
			e := Users.GetEntry(sq)
			released, err := Users.ReleaseUnconfirmed(sq, e.Email, e.CreatedAt)
			if err == nil && !released {
				err = errors.New("not released")
			}
			return err
		}},
	}
	for _, step := range steps {
		if err := step.do(); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		want, _ := json.Marshal(Users.users)
		replayed, folded := killedCopy(t, dir)
		for i, got := range [][]byte{replayed, folded} {
			if string(got) != string(want) {
				t.Fatalf("after %s and a kill, start %d reads\n%s\nwant\n%s", step.name, i+1, got, want)
			}
		}
	}
}

// TestRegistryLockHelperProcess is the second website of
// TestSecondWebsiteOnADirectoryIsRefused.
func TestRegistryLockHelperProcess(t *testing.T) {
	dir := os.Getenv("REGISTRY_LOCK_HELPER")
	if dir == "" {
		t.Skip("run by TestSecondWebsiteOnADirectoryIsRefused")
	}
	logger.InitLogger()
	if err := InitUserRegistry(dir); err != nil {
		os.Stdout.WriteString("refused: " + err.Error() + "\n")
		os.Exit(3)
	}
	os.Stdout.WriteString("opened\n")
}

// A second website on the directory of a running one is refused at once,
// and the running one goes on.
func TestSecondWebsiteOnADirectoryIsRefused(t *testing.T) {
	dir := journalRegistry(t)
	cmd := exec.Command(os.Args[0], "-test.run=^TestRegistryLockHelperProcess$")
	cmd.Env = append(os.Environ(), "REGISTRY_LOCK_HELPER="+dir)
	out, err := cmd.CombinedOutput()
	want := "refused: another process holds " + filepath.Join(dir, "users.json") + " - run one website per directory"
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 3 || !strings.Contains(string(out), want) {
		t.Fatalf("a second website on the directory: %v\n%s", err, out)
	}
	if _, err := Users.ClaimWelcome(jUser, jHash, 10); err != nil {
		t.Fatal(err)
	}
	restartRegistry(t, dir)
	if e := Users.GetEntry(jUser); e.WelcomeTxHash != jHash {
		t.Fatalf("the running website's claim after a restart: %q", e.WelcomeTxHash)
	}
}
