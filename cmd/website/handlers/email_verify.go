package handlers

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net"
	"net/http"
	"net/mail"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"golang.org/x/net/publicsuffix"
)

// Email verification. Registration takes an email address (one account per
// address) and mails a confirmation link; following the link confirms the
// address and pays the welcome QWD - once per account, so once per address.
// Farming the faucet then takes a fresh mailbox per payout, on top of the
// hourly cap and the lifetime budget (faucet.go).

// verificationTTL is how long a confirmation link stays valid.
const verificationTTL = 24 * time.Hour

const (
	// maxVerificationMailsPerHour bounds the confirmation mails the site
	// sends in all, so registration cannot be used to mail-bomb strangers.
	maxVerificationMailsPerHour = 200
	// maxRegistrationMailsPerHour is the registrations' share of it
	// (DELTA-08): the other 50 an hour stay for resends and release links,
	// so a registration flood never stops those.
	maxRegistrationMailsPerHour = 150
	// maxVerificationMailsPerUser bounds the resends of one account, and the
	// release links of one mailbox, per hour.
	maxVerificationMailsPerUser = 3
	// maxWelcomePerDomainPerHour bounds the welcome payments to the accounts
	// of one registrable domain (WEB-11): a catch-all domain confirms any
	// number of mailboxes.
	maxWelcomePerDomainPerHour = 10
)

// Token kinds: a confirmation link (the default, so the tokens of an older
// email_verifications.json stay confirmations) and a release link (R2-WEB-01).
const (
	tokenConfirm = ""
	tokenRelease = "release"
)

// takeMailBudget charges one confirmation or release mail to the global
// hourly cap, and a registration's mail to the registrations' share too.
func takeMailBudget(registration bool) bool {
	if registration {
		return verificationMailLimiter.take([]string{"register", "global"},
			[]int{maxRegistrationMailsPerHour, maxVerificationMailsPerHour}, time.Hour) == limitOK
	}
	return verificationMailLimiter.allow("global", maxVerificationMailsPerHour, time.Hour)
}

// domainKey is the registrable domain of an address (WEB-11):
// publicsuffix.EffectiveTLDPlusOne of its domain part, so a.x.com and b.x.com
// share one and x.co.uk is one; an IP literal, or a domain it cannot judge,
// is kept whole.
func domainKey(email string) string {
	d := email[strings.LastIndex(email, "@")+1:]
	if net.ParseIP(d) != nil {
		return d
	}
	if k, err := publicsuffix.EffectiveTLDPlusOne(d); err == nil {
		return k
	}
	return d
}

var verificationMailLimiter = newRateLimiter()

// publicURLFunc is the site's public base URL the link points to, from
// WEBSITE_PUBLIC_URL. Never from the request's Host header: a forged one would
// make the site mail a link to someone else's domain from its own address.
var publicURLFunc = func() string {
	return strings.TrimRight(strings.TrimSpace(os.Getenv("WEBSITE_PUBLIC_URL")), "/")
}

// payWelcomeFunc sends the welcome payment; tests replace it.
var payWelcomeFunc = func(username string, tx transactionsDefinition.Transaction) {
	go submitWelcomeTransaction(username, tx)
}

// runAsync runs the slow side of a request (SMTP) off the request; tests run
// it inline.
var runAsync = func(f func()) { go f() }

// normalizeEmail returns the canonical form of a plain address (lower case,
// trimmed), or an error for anything else: display names, several
// addresses, header-breaking characters, a domain without a dot. The address
// is also the account name and its wallet directory (users/<address>), so
// only a-z 0-9 . _ + - @ are accepted: nothing that could leave users/.
func normalizeEmail(s string) (string, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" || len(s) > 254 {
		return "", fmt.Errorf("invalid email address")
	}
	for _, c := range s {
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || strings.ContainsRune("._+-@", c)) {
			return "", fmt.Errorf("invalid email address")
		}
	}
	a, err := mail.ParseAddress(s)
	if err != nil || a.Name != "" || a.Address != s {
		return "", fmt.Errorf("invalid email address")
	}
	at := strings.LastIndex(s, "@")
	if at < 1 || !strings.Contains(s[at+1:], ".") || strings.HasSuffix(s, ".") {
		return "", fmt.Errorf("invalid email address")
	}
	return s, nil
}

// loginKey is the account name a login names: an email address in its
// normalized form (case-insensitive login), anything else - the usernames of
// accounts from before email registration - as typed.
func loginKey(s string) string {
	s = strings.TrimSpace(s)
	if !strings.Contains(s, "@") {
		return s
	}
	if e, err := normalizeEmail(s); err == nil {
		return e
	}
	return strings.ToLower(s)
}

// emailKey is the mailbox a normalized address reaches, for the one-account-
// per-address rule: without a "+tag" (sub-addressing, widely supported), and
// for Gmail without dots and with googlemail.com folded into gmail.com. Each
// alias of one mailbox would otherwise farm another welcome payment. Mail
// still goes to the address as typed.
func emailKey(email string) string {
	email = strings.ToLower(strings.TrimSpace(email))
	at := strings.LastIndex(email, "@")
	if at < 0 {
		return email
	}
	local, domain := email[:at], email[at+1:]
	if i := strings.Index(local, "+"); i >= 0 {
		local = local[:i]
	}
	if domain == "googlemail.com" {
		domain = "gmail.com"
	}
	if domain == "gmail.com" {
		local = strings.ReplaceAll(local, ".", "")
	}
	return local + "@" + domain
}

type pendingVerification struct {
	Username string `json:"username"`
	Email    string `json:"email"`
	// Gen is the CreatedAt of the account the token was issued for: a token
	// of an expired signup never verifies the account that took its name.
	Gen       string `json:"gen"`
	ExpiresAt int64  `json:"expires_at"`
	// Kind is tokenConfirm or tokenRelease; a token works only for its kind.
	Kind string `json:"kind,omitempty"`
}

// EmailVerifications holds the outstanding confirmation tokens - by the
// SHA-256 of the token, so the file does not hold usable links - persisted so
// a restart does not void the mails already sent.
type EmailVerifications struct {
	mu       sync.Mutex
	pending  map[string]pendingVerification
	filePath string
}

var Verifications *EmailVerifications

func InitEmailVerifications(basePath string) error {
	v := &EmailVerifications{
		pending:  map[string]pendingVerification{},
		filePath: filepath.Join(basePath, "email_verifications.json"),
	}
	data, err := os.ReadFile(v.filePath)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err == nil {
		if err := json.Unmarshal(data, &v.pending); err != nil {
			return err
		}
	}
	Verifications = v
	return nil
}

func (v *EmailVerifications) saveLocked() error {
	data, err := json.MarshalIndent(v.pending, "", "  ")
	if err != nil {
		return err
	}
	return written(writeFileAtomic(v.filePath, data, 0600))
}

func tokenKey(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// issue creates a token of kind for username's address, replacing its earlier
// ones of that kind and dropping expired ones.
func (v *EmailVerifications) issue(kind, username, email, gen string) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	token := hex.EncodeToString(b)
	v.mu.Lock()
	defer v.mu.Unlock()
	now := time.Now().Unix()
	for k, p := range v.pending {
		if (p.Username == username && p.Kind == kind) || p.ExpiresAt < now {
			delete(v.pending, k)
		}
	}
	v.pending[tokenKey(token)] = pendingVerification{Username: username, Email: email, Gen: gen,
		ExpiresAt: time.Now().Add(verificationTTL).Unix(), Kind: kind}
	if err := v.saveLocked(); err != nil {
		return "", err
	}
	return token, nil
}

// takeToken consumes a token of kind: its verification if the token is known,
// of that kind and not expired. A token works once, and only for its kind: a
// confirmation link releases nothing and a release link confirms nothing.
// If the consumption cannot be persisted the token is kept (an error is
// returned): otherwise a restart would resurrect an already used link.
func (v *EmailVerifications) takeToken(kind, token string) (pendingVerification, bool, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	k := tokenKey(token)
	p, ok := v.pending[k]
	if !ok || p.Kind != kind {
		return pendingVerification{}, false, nil
	}
	delete(v.pending, k)
	if err := v.saveLocked(); err != nil {
		v.pending[k] = p
		return pendingVerification{}, false, err
	}
	if p.ExpiresAt < time.Now().Unix() {
		return pendingVerification{}, false, nil
	}
	return p, true, nil
}

// peekToken returns a token's verification, of kind, without consuming it.
func (v *EmailVerifications) peekToken(kind, token string) (pendingVerification, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	p, ok := v.pending[tokenKey(token)]
	if !ok || p.Kind != kind || p.ExpiresAt < time.Now().Unix() {
		return pendingVerification{}, false
	}
	return p, true
}

// dropUser removes every outstanding token of username (AUD-M5: an expired
// signup's links must not map to the account that replaces it).
func (v *EmailVerifications) dropUser(username string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	old := v.pending
	next := make(map[string]pendingVerification, len(old))
	for k, p := range old {
		if p.Username != username {
			next[k] = p
		}
	}
	v.pending = next
	if err := v.saveLocked(); err != nil {
		v.pending = old
		return err
	}
	return nil
}

// sendVerificationMail issues a token and mails the link, off the request. A
// registration's mail counts against the registrations' share (DELTA-08).
func sendVerificationMail(username, email string, registration bool) error {
	base := publicURLFunc()
	if base == "" {
		return fmt.Errorf("WEBSITE_PUBLIC_URL is not set; cannot build the confirmation link")
	}
	if !takeMailBudget(registration) {
		return fmt.Errorf("too many confirmation mails this hour")
	}
	ent := Users.GetEntry(username)
	if ent == nil || ent.Email != email {
		return fmt.Errorf("no such account")
	}
	token, err := Verifications.issue(tokenConfirm, username, email, ent.CreatedAt)
	if err != nil {
		return err
	}
	link := base + "/api/verify-email?token=" + token
	body := fmt.Sprintf("Hello %s,\n\n"+
		"please confirm your email address for your QWID wallet by opening this link:\n\n%s\n\n"+
		"Once it is confirmed, %d test QWD are sent to your wallet. The link is valid for 24 hours.\n\n"+
		"This is a custodial testnet demo wallet: test QWD have no monetary value and do not carry over to mainnet. This service holds the demo wallet keys. Use Send to transfer your welcome funds to your own QWID testnet wallet. Leave enough for the network fee.\n\n"+
		"NOTE: this wallet has NO 24-word recovery phrase - recovery phrases are never sent over the network. Your password and this site's encrypted wallet file are the only way to reach its funds.\n\n"+
		"If you did not create a QWID wallet, ignore this message.\n\n-- QWID\n",
		username, link, welcomeAmountQWD)
	runAsync(func() {
		if err := sendMailFunc(email, "Confirm your email for QWID", body); err != nil {
			logger.GetLogger().Println("verification mail to", username, "failed:", err)
		}
	})
	return nil
}

// sendReleaseMail mails to, the address being registered, a link that
// discards the unconfirmed sign-up (name, of address email and generation gen)
// holding its mailbox (R2-WEB-01): a registration of an address that such a
// sign-up holds asks the mailbox, never decides itself. The link goes to the
// address typed, not to the sign-up's (final review WEB-3): both are of one
// mailbox (emailKey), but a provider that drops a +tag would never deliver
// the sign-up's alias. The token stays bound to the sign-up's name, address
// and generation. It counts against the per-mailbox cap (keyed by emailKey)
// and the global cap, outside the registrations' share (DELTA-08).
func sendReleaseMail(name, email, gen, to string) error {
	base := publicURLFunc()
	if base == "" {
		return fmt.Errorf("WEBSITE_PUBLIC_URL is not set; cannot build the release link")
	}
	if !verificationMailLimiter.allow(accountKey("mailbox|"+emailKey(email)), maxVerificationMailsPerUser, time.Hour) {
		return fmt.Errorf("too many release mails to this mailbox this hour")
	}
	if !takeMailBudget(false) {
		return fmt.Errorf("too many mails this hour")
	}
	token, err := Verifications.issue(tokenRelease, name, email, gen)
	if err != nil {
		return err
	}
	date := gen
	if t, err := time.Parse(time.RFC3339, gen); err == nil {
		date = t.Format("2 January 2006, 15:04 UTC")
	}
	link := base + "/api/release-email?token=" + token
	body := fmt.Sprintf("Hello,\n\n"+
		"someone tried to register a QWID wallet with %s. This mailbox is held by an earlier sign-up of %s, under %s, that was never confirmed.\n\n"+
		"If you want to register this address yourself, open this link and press the button. It discards that earlier sign-up of %s (its wallet is kept, under another name) and frees the mailbox; then register again:\n\n%s\n\n"+
		"The link is valid for 24 hours. If the earlier sign-up is yours, confirm it with the link of its own confirmation mail or ask for a new one after logging in.\n\n"+
		"If you did not try to register, ignore this message: nothing changes.\n\n-- QWID\n",
		to, date, email, date, link)
	runAsync(func() {
		if err := sendMailFunc(to, "Release your address on QWID", body); err != nil {
			logger.GetLogger().Println("release mail for", name, "failed:", err)
		}
	})
	return nil
}

// reconcileWelcome handles a resend for an account already marked paid whose
// transaction hash is stored (AUD-M2). It reports whether the account is free
// to be paid again (the claim was released) and the message for the user.
// Only a transaction the node does not know (or holds only as a pool-database
// body, pool_db) AND whose height window has passed (it can no longer be
// included) frees the account.
func reconcileWelcome(username string, e *UserEntry) (retry bool, msg string) {
	if !welcomeReconcileLimiter.allow(accountKey(username), 6, time.Hour) {
		return false, "Too many checks. Try again later."
	}
	raw, err := hex.DecodeString(e.WelcomeTxHash)
	var h common.Hash
	if err != nil || len(raw) != common.HashLength {
		return false, "The welcome QWD has already been sent to this account."
	}
	copy(h[:], raw)
	loc, height, err := welcomeLookupFunc(h)
	if err != nil {
		logger.GetLogger().Println("welcome reconcile for", username, "failed:", err)
		return false, "The welcome payment is being checked. Try again later."
	}
	switch loc {
	case "", "pool_db":
		// Unknown, or a body waiting in the node's pool database for a
		// block (R2-WEB-02): pending inside its window, absent after it, when
		// it can no longer be included.
	case "cancelled", "expired":
		// Voided: the value did not move and may never. Never repaid
		// automatically.
		logger.GetLogger().Println("welcome tx of", username, "is", loc, "- operator check needed")
		return false, "Your welcome payment needs a manual check. Please contact support."
	default:
		return false, "The welcome QWD has already been sent to this account."
	}
	if height <= e.WelcomeTxHeight+common.MaxTransactionAgeBlocks+common.ExpiryMarginBlocks {
		return false, "The welcome payment is still being processed. Try again later."
	}
	// Unknown and out of its window (plus the reorg margin): it never made it.
	// Return the claim, and the reservation only if this call released it.
	if !releaseWelcomeIfLogged(username, e.WelcomeTxHash) {
		return false, "The welcome payment is being processed. Try again later."
	}
	return true, ""
}

// tryPayWelcome pays username its welcome QWD if its address is confirmed and
// it has not been paid, within the hourly cap and the lifetime budget. It
// says what happened, for the user.
//
// The transaction is built and signed BEFORE the claim, and the claim stores
// its hash in the same save (AUD-M2).
func tryPayWelcome(username string) string {
	defer welcomeLock(username)()
	e := Users.GetEntry(username)
	if e != nil && e.EmailVerified && e.WelcomePaid {
		if e.WelcomeTxHash == "" {
			return "The welcome QWD has already been sent to this account."
		}
		retry, msg := reconcileWelcome(username, e)
		if !retry {
			return msg
		}
	}
	e = Users.GetEntry(username)
	if e == nil || !e.EmailVerified || e.WelcomePaid {
		if e != nil && e.WelcomePaid {
			return "The welcome QWD has already been sent to this account."
		}
		return "Confirm your email address first."
	}
	if e.KeysIncomplete {
		// Its stored address is the old one-key address, which no wallet
		// can use once completed (stage 2B), or that of a file stored under
		// other schemes, which its first load changes (stage 2C I-3): pay
		// the address the login sets.
		return "Log in first (and complete your wallet if the site asks); then use \"Claim welcome QWD\"."
	}
	addr := common.Address{}
	if b, err := hex.DecodeString(e.Address); err != nil || addr.Init(b) != nil {
		return "The account address is invalid."
	}
	// Final review I4: a paying wallet that cannot pay (not opened, no key
	// of the live scheme, no funds at its address) defers the payment with
	// that reason, before the hourly cap or the budget is touched.
	if len(payerMissingFunc()) > 0 {
		logger.GetLogger().Println("welcome payment deferred for", username, "- the paying wallet is not ready")
		return welcomeDeferredMessage
	}
	// WEB-11: the hourly cap, and the share of one registrable domain;
	// either defers the payment.
	if welcomeLimiter.take([]string{"global", accountKey("domain|" + domainKey(e.Email))},
		[]int{maxWelcomePerHour, maxWelcomePerDomainPerHour}, time.Hour) != limitOK {
		logger.GetLogger().Println("welcome tx hourly cap (global or of its domain) reached; deferring", username)
		return "Too many welcome payments this hour. Log in later and use \"Claim welcome QWD\"."
	}
	if !Faucet.reserve(welcomeAmountQWD) {
		logger.GetLogger().Println("welcome tx lifetime budget exhausted; skipping", username)
		return "The welcome faucet is exhausted."
	}
	tx, err := buildWelcomeTxFunc(addr)
	if err != nil {
		Faucet.refund(welcomeAmountQWD)
		logger.GetLogger().Println("welcome tx for", username, "not built:", err)
		return "The welcome payment could not be prepared. Try again later."
	}
	claimed, err := Users.ClaimWelcome(username, tx.Hash.GetHex(), tx.Height)
	if err != nil {
		// A claim the file already holds keeps its reservation; the unsent
		// transaction releases both once it can no longer land (RF-9).
		if !errors.Is(err, errNotDurable) {
			Faucet.refund(welcomeAmountQWD)
		}
		logger.GetLogger().Println("welcome claim for", username, "failed:", err)
		return "The welcome payment could not be recorded. Try again later."
	}
	if !claimed {
		Faucet.refund(welcomeAmountQWD)
		if e := Users.GetEntry(username); e != nil && e.WelcomePaid {
			return "The welcome QWD has already been sent to this account."
		}
		return "Confirm your email address first."
	}
	payWelcomeFunc(username, tx)
	return fmt.Sprintf("%d QWD are on their way to your wallet. This service holds the demo wallet keys. Use Send to transfer your welcome funds to your own QWID testnet wallet. Leave enough for the network fee.", welcomeAmountQWD)
}

// linkToken reads a mailed link's token (the query on a GET, the form on a
// POST) and reports whether it has the shape of one.
func linkToken(r *http.Request) (string, bool) {
	token := r.FormValue("token")
	if len(token) != 64 {
		return "", false
	}
	_, err := hex.DecodeString(token)
	return token, err == nil
}

// VerifyEmail is the link in the confirmation mail. A GET changes nothing
// (DELTA-07): it serves a page whose button POSTs the token, so a mail
// gateway that fetches links confirms nothing. The POST confirms the address
// and pays the welcome QWD. It answers with a small page, since it is opened
// from a mail client.
func VerifyEmail(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		JsonError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	token, ok := linkToken(r)
	if !ok {
		verifyPage(w, http.StatusBadRequest, "This confirmation link is invalid.")
		return
	}
	// The token is consumed only once the confirmation has been saved
	// (AUD-M5): a failed save leaves the link usable for a retry.
	p, ok := Verifications.peekToken(tokenConfirm, token)
	if !ok {
		verifyPage(w, http.StatusBadRequest, "This confirmation link is invalid, already used or expired. "+
			"Log in and request a new one.")
		return
	}
	if r.Method == http.MethodGet {
		linkFormPage(w, "/api/verify-email", token, "Confirm your email address for your QWID wallet.", "Confirm my address")
		return
	}
	e := Users.GetEntry(p.Username)
	if e == nil || e.Email != p.Email || e.CreatedAt != p.Gen {
		verifyPage(w, http.StatusBadRequest, "This confirmation link no longer matches an account.")
		return
	}
	marked, err := Users.MarkEmailVerifiedIfGen(p.Username, p.Gen)
	if err != nil {
		verifyPage(w, http.StatusInternalServerError, "Your address could not be confirmed. Try again later.")
		return
	}
	if !marked {
		verifyPage(w, http.StatusBadRequest, "This confirmation link no longer matches an account.")
		return
	}
	if _, _, terr := Verifications.takeToken(tokenConfirm, token); terr != nil {
		// Verified, but the token stays: a repeat click re-confirms, which is
		// harmless (the welcome payment is claimed once).
		logger.GetLogger().Println("email verification: token not consumed:", terr)
	}
	verifyPage(w, http.StatusOK, "Your email address is confirmed. "+tryPayWelcome(p.Username))
}

// ReleaseEmail is the link in the release mail (R2-WEB-01): a GET serves the
// button, the POST discards the unconfirmed sign-up the link names, if it is
// still unconfirmed and of the generation the link was issued for, judged
// under the registry lock now. The entry keeps its credentials and wallet
// under a released id; the address is free to register.
func ReleaseEmail(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		JsonError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	token, ok := linkToken(r)
	if !ok {
		verifyPage(w, http.StatusBadRequest, "This link is invalid.")
		return
	}
	p, ok := Verifications.peekToken(tokenRelease, token)
	if !ok {
		verifyPage(w, http.StatusBadRequest, "This link is invalid, already used or expired.")
		return
	}
	if r.Method == http.MethodGet {
		date := p.Gen
		if t, err := time.Parse(time.RFC3339, p.Gen); err == nil {
			date = t.Format("2 January 2006, 15:04 UTC")
		}
		linkFormPage(w, "/api/release-email", token, "Discard the unconfirmed sign-up of "+date+
			" that holds "+p.Email+"? Its wallet is kept under another name; the address is then free to register.",
			"Discard that sign-up")
		return
	}
	released, err := Users.ReleaseUnconfirmed(p.Username, p.Email, p.Gen)
	if err != nil {
		logger.GetLogger().Println("release of", p.Username, "failed:", err)
		verifyPage(w, http.StatusInternalServerError, "The sign-up could not be discarded. Try again later.")
		return
	}
	if !released {
		verifyPage(w, http.StatusBadRequest, "This link no longer matches an unconfirmed sign-up.")
		return
	}
	verifyPage(w, http.StatusOK, "The earlier sign-up is discarded. You can now register your address.")
}

func verifyPage(w http.ResponseWriter, status int, msg string) {
	linkPage(w, status, msg, `<p><a href="/">Go to your wallet</a></p>`)
}

// linkFormPage is the page a GET of a mailed link serves: no script, one
// button that POSTs the token back to action.
func linkFormPage(w http.ResponseWriter, action, token, msg, button string) {
	linkPage(w, http.StatusOK, msg, `<form method="post" action="`+action+`">`+
		`<input type="hidden" name="token" value="`+html.EscapeString(token)+`">`+
		`<button type="submit">`+html.EscapeString(button)+`</button></form>`)
}

// linkPage writes the small page of a mailed link; tail is trusted HTML.
func linkPage(w http.ResponseWriter, status int, msg, tail string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	fmt.Fprintf(w, `<!doctype html><html lang="en"><head><meta charset="utf-8">`+
		`<meta name="viewport" content="width=device-width, initial-scale=1"><title>QWID - email confirmation</title>`+
		`<link rel="icon" href="/favicon.ico"><link rel="stylesheet" href="/wallet.css"><link rel="stylesheet" href="/brand.css"></head>`+
		`<body class="verification"><main class="login-card"><h1 class="header-brand"><span class="brand-mark" aria-hidden="true"><i></i><i></i><i></i><i></i></span><span class="nav-logo-text">QW<span>ID</span></span> <span class="header-sub">Wallet</span></h1>`+
		`<p>%s</p>%s</main></body></html>`,
		html.EscapeString(msg), tail)
}

// ResendVerification (POST, logged in): mails a new confirmation link to an
// unconfirmed address, or retries the welcome payment of a confirmed one whose
// payment did not go out (hourly cap).
func ResendVerification(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		JsonError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	sess := GetSession(r.Context())
	if sess == nil {
		JsonError(w, "Not authenticated", http.StatusUnauthorized)
		return
	}
	e := Users.GetEntry(sess.Username)
	if e == nil || e.Email == "" {
		JsonError(w, "This account has no email address.", http.StatusBadRequest)
		return
	}
	if e.EmailVerified {
		JsonResponse(w, map[string]interface{}{"success": true, "message": tryPayWelcome(sess.Username)})
		return
	}
	if !verificationMailLimiter.allow(accountKey(sess.Username), maxVerificationMailsPerUser, time.Hour) {
		JsonError(w, "Too many confirmation mails. Try again later.", http.StatusTooManyRequests)
		return
	}
	if err := sendVerificationMail(sess.Username, e.Email, false); err != nil {
		logger.GetLogger().Println("resend verification:", err)
		JsonError(w, "The confirmation mail could not be sent. Try again later.", http.StatusServiceUnavailable)
		return
	}
	JsonResponse(w, map[string]interface{}{"success": true, "message": "A new confirmation link was sent to " + e.Email + "."})
}
