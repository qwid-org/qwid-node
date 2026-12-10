package handlers

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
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
	// maxVerificationMailsPerUser bounds the resends of one account per hour.
	maxVerificationMailsPerUser = 3
)

var verificationMailLimiter = &rateLimiter{entries: make(map[string][]time.Time)}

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
	return writeFileAtomic(v.filePath, data, 0600)
}

func tokenKey(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// issue creates a token for username's address, replacing its earlier ones
// and dropping expired ones.
func (v *EmailVerifications) issue(username, email, gen string) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	token := hex.EncodeToString(b)
	v.mu.Lock()
	defer v.mu.Unlock()
	now := time.Now().Unix()
	for k, p := range v.pending {
		if p.Username == username || p.ExpiresAt < now {
			delete(v.pending, k)
		}
	}
	v.pending[tokenKey(token)] = pendingVerification{Username: username, Email: email, Gen: gen, ExpiresAt: time.Now().Add(verificationTTL).Unix()}
	if err := v.saveLocked(); err != nil {
		return "", err
	}
	return token, nil
}

// take consumes a token: its verification if the token is known and not
// expired. A token works once.
// If the consumption cannot be persisted the token is kept (an error is
// returned): otherwise a restart would resurrect an already used link.
func (v *EmailVerifications) take(token string) (pendingVerification, bool, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	k := tokenKey(token)
	p, ok := v.pending[k]
	if !ok {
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

// peek returns a token's verification without consuming it.
func (v *EmailVerifications) peek(token string) (pendingVerification, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	p, ok := v.pending[tokenKey(token)]
	if !ok || p.ExpiresAt < time.Now().Unix() {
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

// sendVerificationMail issues a token and mails the link, off the request.
func sendVerificationMail(username, email string) error {
	base := publicURLFunc()
	if base == "" {
		return fmt.Errorf("WEBSITE_PUBLIC_URL is not set; cannot build the confirmation link")
	}
	if !verificationMailLimiter.allow("global", maxVerificationMailsPerHour, time.Hour) {
		return fmt.Errorf("too many confirmation mails this hour")
	}
	ent := Users.GetEntry(username)
	if ent == nil || ent.Email != email {
		return fmt.Errorf("no such account")
	}
	token, err := Verifications.issue(username, email, ent.CreatedAt)
	if err != nil {
		return err
	}
	link := base + "/api/verify-email?token=" + token
	body := fmt.Sprintf("Hello %s,\n\n"+
		"please confirm your email address for your QWID wallet by opening this link:\n\n%s\n\n"+
		"Once it is confirmed, %d test QWD are sent to your wallet. The link is valid for 24 hours.\n\n"+
		"This is a custodial testnet demo wallet: test QWD have no monetary value and do not carry over to mainnet. This service holds the demo wallet keys. Use Send to transfer your welcome funds to your own QWID testnet wallet. Leave enough for the network fee.\n\n"+
		"If you did not create a QWID wallet, ignore this message.\n\n-- QWID\n",
		username, link, welcomeAmountQWD)
	runAsync(func() {
		if err := sendMailFunc(email, "Confirm your email for QWID", body); err != nil {
			logger.GetLogger().Println("verification mail to", username, "failed:", err)
		}
	})
	return nil
}

// reconcileWelcome handles a resend for an account already marked paid whose
// transaction hash is stored (AUD-M2). It reports whether the account is free
// to be paid again (the claim was released) and the message for the user.
// Only a transaction the node does not know AND whose height window has
// passed (it can no longer be included) frees the account.
func reconcileWelcome(username string, e *UserEntry) (retry bool, msg string) {
	if !welcomeReconcileLimiter.allow("user:"+username, 6, time.Hour) {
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
	case "":
	case "cancelled", "expired", "pool_db":
		// Voided, or only a stale pool-database body: the value did not move
		// and may never. Never repaid automatically.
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
	if !welcomeLimiter.allow("global", maxWelcomePerHour, time.Hour) {
		logger.GetLogger().Println("welcome tx hourly cap reached; deferring", username)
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
		Faucet.refund(welcomeAmountQWD)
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

// VerifyEmail is the link in the confirmation mail (GET): it confirms the
// address and pays the welcome QWD. It answers with a small page, since it is
// opened from a mail client.
func VerifyEmail(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		JsonError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	token := r.URL.Query().Get("token")
	if len(token) != 64 {
		verifyPage(w, http.StatusBadRequest, "This confirmation link is invalid.")
		return
	}
	if _, err := hex.DecodeString(token); err != nil {
		verifyPage(w, http.StatusBadRequest, "This confirmation link is invalid.")
		return
	}
	// The token is consumed only once the confirmation has been saved
	// (AUD-M5): a failed save leaves the link usable for a retry.
	p, ok := Verifications.peek(token)
	if !ok {
		verifyPage(w, http.StatusBadRequest, "This confirmation link is invalid, already used or expired. "+
			"Log in and request a new one.")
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
	if _, _, terr := Verifications.take(token); terr != nil {
		// Verified, but the token stays: a repeat click re-confirms, which is
		// harmless (the welcome payment is claimed once).
		logger.GetLogger().Println("email verification: token not consumed:", terr)
	}
	verifyPage(w, http.StatusOK, "Your email address is confirmed. "+tryPayWelcome(p.Username))
}

func verifyPage(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	fmt.Fprintf(w, `<!doctype html><html lang="en"><head><meta charset="utf-8">`+
		`<meta name="viewport" content="width=device-width, initial-scale=1"><title>QWID - email confirmation</title>`+
		`<link rel="icon" href="/favicon.ico"><link rel="stylesheet" href="/wallet.css"><link rel="stylesheet" href="/brand.css"></head>`+
		`<body class="verification"><main class="login-card"><h1 class="header-brand"><span class="brand-mark" aria-hidden="true"><i></i><i></i><i></i><i></i></span><span class="nav-logo-text">QW<span>ID</span></span> <span class="header-sub">Wallet</span></h1>`+
		`<p>%s</p><p><a href="/">Go to your wallet</a></p></main></body></html>`,
		html.EscapeString(msg))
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
	if !verificationMailLimiter.allow("user:"+sess.Username, maxVerificationMailsPerUser, time.Hour) {
		JsonError(w, "Too many confirmation mails. Try again later.", http.StatusTooManyRequests)
		return
	}
	if err := sendVerificationMail(sess.Username, e.Email); err != nil {
		logger.GetLogger().Println("resend verification:", err)
		JsonError(w, "The confirmation mail could not be sent. Try again later.", http.StatusServiceUnavailable)
		return
	}
	JsonResponse(w, map[string]interface{}{"success": true, "message": "A new confirmation link was sent to " + e.Email + "."})
}
