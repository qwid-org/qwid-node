package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

const idPassword = "identity-test-password"

// legacyUserWallet writes, in a new account directory under the registry's
// base path, a wallet file as the website wrote it before identity addresses:
// no identity_keys, main_address the primary key's id, and - oneKey - no
// secondary key at all. It returns the directory, the stored (old) address
// and the identity address the two keys make.
func legacyUserWallet(t *testing.T, name string, oneKey bool) (dir string, old, identity common.Address) {
	t.Helper()
	dir = UserWalletDir(WebsiteBasePath, name)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	w := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	w.HomePath = dir
	w.SetPassword(idPassword)
	w.Iv = wallet.GenerateNewIv()
	if err := w.GenerateIdentityAccounts(); err != nil {
		t.Fatalf("cannot build wallet: %v", err)
	}
	identity = w.MainAddress
	old = w.Account1.Address
	path := userWalletFile(dir)
	// Of the file format of its time: no version, ciphertexts bound to
	// nothing (the wallet's in-memory form).
	w.Version = 0
	raw, err := json.Marshal(&w)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]interface{}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	delete(doc, "identity_keys")
	oldJSON, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	doc["main_address"] = json.RawMessage(oldJSON)
	if oneKey {
		doc["account_2"] = map[string]interface{}{}
		delete(doc, "accounts")
	}
	raw, err = json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	return dir, old, identity
}

// writeUsers writes users.json with entries name -> (dir, address).
func writeUsers(t *testing.T, entries map[string]*UserEntry) {
	t.Helper()
	raw, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(WebsiteBasePath, "users.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
}

func verifiedEntry(t *testing.T, dir string, addr common.Address, email string) *UserEntry {
	t.Helper()
	hash, err := bcryptHash(idPassword)
	if err != nil {
		t.Fatal(err)
	}
	return &UserEntry{PasswordHash: hash, WalletDir: dir, Address: addr.GetHex(),
		CreatedAt: time.Now().UTC().Format(time.RFC3339), Email: email, EmailVerified: true}
}

// Start-up recomputes every stored address from the public keys of the
// account's wallet file - released accounts included - before any welcome
// payment, without touching the wallet files; a one-key wallet keeps its
// address, is marked, and is paid nothing.
func TestStartupRecomputesStoredAddressesBeforeTheWelcome(t *testing.T) {
	newEmailTestEnv(t)
	dirA, oldA, idA := legacyUserWallet(t, "a@example.com", false)
	dirR, oldR, idR := legacyUserWallet(t, "r@example.com#1700000000", false)
	dirB, oldB, _ := legacyUserWallet(t, "b@example.com", true)
	before := map[string][]byte{}
	for _, d := range []string{dirA, dirR, dirB} {
		before[d], _ = os.ReadFile(userWalletFile(d))
	}
	released := verifiedEntry(t, dirR, oldR, "")
	released.EmailVerified, released.ReleasedName, released.ReleasedEmail = false, "r@example.com", "r@example.com"
	writeUsers(t, map[string]*UserEntry{
		"a@example.com":            verifiedEntry(t, dirA, oldA, "a@example.com"),
		"r@example.com#1700000000": released,
		"b@example.com":            verifiedEntry(t, dirB, oldB, "b@example.com"),
	})

	if err := InitUserRegistry(WebsiteBasePath); err != nil {
		t.Fatal(err)
	}
	if got := Users.GetEntry("a@example.com"); got.Address != idA.GetHex() || got.KeysIncomplete {
		t.Fatalf("address %s (incomplete %v), want the identity %s", got.Address, got.KeysIncomplete, idA.GetHex())
	}
	if got := Users.GetEntry("r@example.com#1700000000"); got.Address != idR.GetHex() {
		t.Fatal("a released account's address was not recomputed")
	}
	if got := Users.GetEntry("b@example.com"); got.Address != oldB.GetHex() || !got.KeysIncomplete {
		t.Fatalf("one-key wallet: address %s incomplete %v", got.Address, got.KeysIncomplete)
	}
	for d, b := range before {
		after, _ := os.ReadFile(userWalletFile(d))
		if !bytes.Equal(after, b) {
			t.Fatalf("start-up rewrote the wallet file in %s", d)
		}
		if m, _ := filepath.Glob(userWalletFile(d) + ".*"); len(m) != 0 {
			t.Fatalf("start-up made wallet copies: %v", m)
		}
	}
	// Persisted: a restart reads the new addresses back.
	raw, _ := os.ReadFile(filepath.Join(WebsiteBasePath, "users.json"))
	if !strings.Contains(string(raw), idA.GetHex()) || !strings.Contains(string(raw), `"keys_incomplete": true`) {
		t.Fatal("users.json does not hold the recomputed addresses")
	}

	var paidTo []common.Address
	buildWelcomeTxFunc = func(r common.Address) (transactionsDefinition.Transaction, error) {
		paidTo = append(paidTo, r)
		tx := transactionsDefinition.Transaction{Height: 1}
		copy(tx.Hash[:], r.GetBytes())
		return tx, nil
	}
	tryPayWelcome("a@example.com")
	if len(paidTo) != 1 || paidTo[0].ByteValue != idA.ByteValue {
		t.Fatalf("welcome paid to %v, want the identity address %s", paidTo, idA.GetHex())
	}
	if msg := tryPayWelcome("b@example.com"); len(paidTo) != 1 || !strings.Contains(msg, "complete your wallet") {
		t.Fatalf("a one-key account was paid (%q)", msg)
	}
}

func loginBody(t *testing.T, email string, complete bool) *httptest.ResponseRecorder {
	t.Helper()
	body := `{"email":"` + email + `","password":"` + idPassword + `"`
	if complete {
		body += `,"completeWallet":true`
	}
	req := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(body+"}"))
	req.RemoteAddr = "203.0.113.11:40000"
	rr := httptest.NewRecorder()
	Login(rr, req)
	return rr
}

func sessionOf(rr *httptest.ResponseRecorder) *Session {
	for _, c := range rr.Result().Cookies() {
		if c.Name == sessionCookieName {
			return Sessions.Get(c.Value)
		}
	}
	return nil
}

// A one-key wallet logs in and sees its account, but sends nothing; only a
// login with the user's consent completes it, and then its address changes,
// the registry follows and the user is told - without the server path.
func TestOneKeyWalletIsCompletedOnlyWithConsent(t *testing.T) {
	newRotationEnv(t)
	dir, old, _ := legacyUserWallet(t, "c@example.com", true)
	writeUsers(t, map[string]*UserEntry{"c@example.com": verifiedEntry(t, dir, old, "c@example.com")})
	if err := InitUserRegistry(WebsiteBasePath); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { Sessions.DeleteByUsername("c@example.com") })
	before, _ := os.ReadFile(userWalletFile(dir))

	rr := loginBody(t, "c@example.com", false)
	if rr.Code != http.StatusOK {
		t.Fatalf("login without consent: %d %s", rr.Code, rr.Body.String())
	}
	var resp map[string]interface{}
	_ = json.Unmarshal(rr.Body.Bytes(), &resp)
	if resp["keysIncomplete"] != true || !strings.Contains(resp["completionNotice"].(string), "ADDRESS WILL CHANGE") {
		t.Fatalf("no consent request: %v", resp)
	}
	sess := sessionOf(rr)
	if sess == nil || sess.Wallet != nil {
		t.Fatal("the session must exist and hold no wallet")
	}
	if me, ok := sessionAddress(sess); !ok || me.ByteValue != old.ByteValue {
		t.Fatal("the session cannot read its account")
	}
	// After a page reload the session answer carries the same consent step.
	info := httptest.NewRecorder()
	infoReq := httptest.NewRequest(http.MethodGet, "/api/session", nil)
	GetSessionInfo(info, infoReq.WithContext(contextWithSession(infoReq.Context(), sess)))
	var si map[string]interface{}
	_ = json.Unmarshal(info.Body.Bytes(), &si)
	if si["keysIncomplete"] != true || si["completionNotice"] != keyCompletionConsent {
		t.Fatalf("session info after reload: %v", si)
	}
	if send := postAs(nil, "/api/send", `{}`, SendTransaction); send.Code == http.StatusOK {
		t.Fatal("a wallet-less session sent")
	}
	if after, _ := os.ReadFile(userWalletFile(dir)); !bytes.Equal(after, before) {
		t.Fatal("the wallet was changed without consent")
	}

	rr = loginBody(t, "c@example.com", true)
	if rr.Code != http.StatusOK {
		t.Fatalf("login with consent: %d %s", rr.Code, rr.Body.String())
	}
	resp = map[string]interface{}{}
	_ = json.Unmarshal(rr.Body.Bytes(), &resp)
	sess = sessionOf(rr)
	if sess == nil || sess.Wallet == nil {
		t.Fatal("the completed wallet is not in the session")
	}
	newAddr := sess.Wallet.MainAddress
	if newAddr.ByteValue == old.ByteValue || resp["address"] != newAddr.Text() || resp["addressHex"] != newAddr.GetHex() {
		t.Fatalf("address after completion %v, response %v", newAddr.GetHex(), resp["address"])
	}
	e := Users.GetEntry("c@example.com")
	if e.Address != newAddr.GetHex() || e.KeysIncomplete {
		t.Fatal("the registry does not hold the completed wallet's address")
	}
	notice, _ := resp["migrationNotice"].(string)
	if !strings.Contains(notice, newAddr.Text()) || !strings.Contains(notice, "kept on the server") || strings.Contains(notice, dir) {
		t.Fatalf("migration notice %q", notice)
	}
	// Once: the next login reports nothing.
	rr = loginBody(t, "c@example.com", false)
	resp = map[string]interface{}{}
	_ = json.Unmarshal(rr.Body.Bytes(), &resp)
	if _, again := resp["migrationNotice"]; again || rr.Code != http.StatusOK {
		t.Fatalf("second login: %d %v", rr.Code, resp)
	}
}

// A two-key legacy wallet moves at its first login: the notice is shown once
// and the registry (already recomputed at start-up) keeps the address.
func TestLegacyWalletLoginShowsTheMoveOnce(t *testing.T) {
	newRotationEnv(t)
	dir, old, id := legacyUserWallet(t, "d@example.com", false)
	writeUsers(t, map[string]*UserEntry{"d@example.com": verifiedEntry(t, dir, old, "d@example.com")})
	if err := InitUserRegistry(WebsiteBasePath); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { Sessions.DeleteByUsername("d@example.com") })
	rr := loginBody(t, "d@example.com", false)
	var resp map[string]interface{}
	_ = json.Unmarshal(rr.Body.Bytes(), &resp)
	notice, _ := resp["migrationNotice"].(string)
	if rr.Code != http.StatusOK || resp["address"] != id.Text() || resp["addressHex"] != id.GetHex() || !strings.Contains(notice, old.Text()) {
		t.Fatalf("login: %d %v", rr.Code, resp)
	}
	if strings.Contains(notice, dir) {
		t.Fatal("the notice names the server path")
	}
}

// A wallet that cannot be opened or completed answers a generic error: the
// wallet function's text (paths, wallet numbers) stays in the server log.
func TestLoginWalletErrorNamesNoServerDetail(t *testing.T) {
	newRotationEnv(t)
	dir, old, _ := legacyUserWallet(t, "e@example.com", false)
	writeUsers(t, map[string]*UserEntry{"e@example.com": verifiedEntry(t, dir, old, "e@example.com")})
	if err := InitUserRegistry(WebsiteBasePath); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(userWalletFile(dir), []byte("{not json"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, complete := range []bool{false, true} {
		rr := loginBody(t, "e@example.com", complete)
		if rr.Code != http.StatusInternalServerError || strings.Contains(rr.Body.String(), dir) ||
			strings.Contains(rr.Body.String(), "wallet0") || !strings.Contains(rr.Body.String(), "could not be opened") {
			t.Fatalf("complete=%v: %d %s", complete, rr.Code, rr.Body.String())
		}
	}
}

// setWalletFileSchemes rewrites the scheme names a wallet file stores, as a
// file written under other schemes than the chain's carries them.
func setWalletFileSchemes(t *testing.T, dir, sigName, sigName2 string) {
	t.Helper()
	path := userWalletFile(dir)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]interface{}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	doc["sig_name"], doc["sig_name_2"] = sigName, sigName2
	if raw, err = json.MarshalIndent(doc, "", "  "); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
}

// Stage 2C task 1, I-3: a legacy wallet file stored under other schemes than
// the chain's gets, at its first load, the identity of the keys of the
// chain's schemes - not of its stored keys. Start-up cannot know that address
// without the password, so the account keeps its stored address, is marked
// incomplete and is paid nothing before its first login; the file is not
// touched.
func TestStartupKeepsTheAddressOfALegacyWalletUnderOtherSchemes(t *testing.T) {
	newEmailTestEnv(t)
	dir, old, _ := legacyUserWallet(t, "s@example.com", false)
	setWalletFileSchemes(t, dir, "Falcon-512", SigName2)
	before, _ := os.ReadFile(userWalletFile(dir))
	writeUsers(t, map[string]*UserEntry{"s@example.com": verifiedEntry(t, dir, old, "s@example.com")})
	if err := InitUserRegistry(WebsiteBasePath); err != nil {
		t.Fatal(err)
	}
	if got := Users.GetEntry("s@example.com"); got.Address != old.GetHex() || !got.KeysIncomplete {
		t.Fatalf("address %s incomplete %v, want the stored %s, incomplete", got.Address, got.KeysIncomplete, old.GetHex())
	}
	var paidTo []common.Address
	buildWelcomeTxFunc = func(r common.Address) (transactionsDefinition.Transaction, error) {
		paidTo = append(paidTo, r)
		return transactionsDefinition.Transaction{Height: 1}, nil
	}
	if msg := tryPayWelcome("s@example.com"); len(paidTo) != 0 || !strings.Contains(msg, "Log in") {
		t.Fatalf("an account whose address its first load will change was paid (%q)", msg)
	}
	if after, _ := os.ReadFile(userWalletFile(dir)); !bytes.Equal(after, before) {
		t.Fatal("start-up rewrote the wallet file")
	}
}

// What the move of a wallet file to version 2 left out reaches the user
// through the login's notice, without the server path of the kept copy.
func TestWebsiteNoticeSaysWhatTheFileMoveLeftOut(t *testing.T) {
	var a common.Address
	a.ByteValue[0] = 1
	m := &wallet.AddressMigration{Old: a, New: a, LeftOut: []string{"recovery root"}, V2Backup: "/srv/qwid/users/x/wallet0.json.pre-v2-20261212T000000Z"}
	n := websiteMigrationNotice(m)
	if !strings.Contains(n, "recovery root") || !strings.Contains(n, "kept on the server") {
		t.Fatalf("notice does not say what was left out: %q", n)
	}
	if strings.Contains(n, "address changed") || strings.Contains(n, "/srv") {
		t.Fatalf("notice: %q", n)
	}
}
