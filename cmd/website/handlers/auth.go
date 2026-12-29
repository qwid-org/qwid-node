package handlers

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/internal/clientip"
	"github.com/qwid-org/qwid-node/logger"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/services/transactionServices"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

var (
	registerLimiter = newRateLimiter()
	loginLimiter    = newRateLimiter()
	// WH-M11: per-account failed-login lockout (independent of the IP limiter,
	// which WH-M10 also hardens).
	loginLockout = newRateLimiter()
	// WH-M3: rate limiter for financial endpoints (send/stake/trade).
	financialLimiter = newRateLimiter()
	// WH-H2: global cap on welcome-transaction issuance, so an attacker with many
	// IPs cannot farm unlimited welcome funds via registration.
	welcomeLimiter = newRateLimiter()
)

const maxWelcomePerHour = 50

// registrationLocks serializes registration of the SAME username end-to-end
// (QWID-2026-31). The old flow checked Users.Exists, then wrote wallet0.json,
// then called the mutex-guarded Users.Create — a TOCTOU window in which two
// concurrent registrations of one username both passed Exists and both wrote the
// same wallet file, so the loser's write could clobber the winner's keys while
// the winner's login hash and welcome payment pointed at overwritten material. A
// fixed pool of sharded mutexes (keyed by username hash) bounds memory: same
// username → same shard → serialized; unrelated usernames rarely share a shard,
// and a spurious collision only serializes two harmless registrations.
const registrationLockShards = 256

var registrationLocks [registrationLockShards]sync.Mutex

func registrationLock(username string) *sync.Mutex {
	h := fnv.New32a()
	_, _ = h.Write([]byte(username))
	return &registrationLocks[h.Sum32()%registrationLockShards]
}

// FinancialRateLimit limits state-changing money operations: 20 a minute per
// account and per source key (WEB-02).
func FinancialRateLimit(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		keys, limits := sourceLimits(getClientIP(r), financialPerMinute)
		if sess := GetSession(r.Context()); sess != nil {
			keys, limits = append(keys, accountKey(sess.Username)), append(limits, financialPerMinute)
		}
		if refuseLimited(w, financialLimiter.take(keys, limits, time.Minute), "Too many requests. Please slow down.") {
			return
		}
		next(w, r)
	}
}

const financialPerMinute = 20

const (
	maxFailedLogins = 5
	lockoutWindow   = 15 * time.Minute
)

// getClientIP returns the client IP for rate limiting. WH-M10: X-Forwarded-For
// is attacker-controlled and is only trusted when TRUST_PROXY=true (i.e. the app
// really is behind a proxy that sets it). Otherwise the real transport peer
// address is used, so an attacker cannot rotate the header to bypass limits.
// WEB-03: every header line is read (clientip.FromRequest).
func getClientIP(r *http.Request) string {
	return clientip.FromRequest(r, os.Getenv("TRUST_PROXY") == "true")
}

func Register(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		JsonError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if knownAnswerRefused(w) {
		return
	}

	ip := getClientIP(r)
	if refuseLimited(w, registerLimiter.allowSource(ip, 5, 10*time.Minute), "Too many registration attempts. Try again later.") {
		return
	}

	// The email address is the account name (email_verify.go): the registry
	// key, the session's username and the wallet directory all come from it,
	// and the welcome QWD is paid once it is confirmed.
	var req struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		JsonError(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	email, err := normalizeEmail(req.Email)
	if err != nil {
		JsonError(w, "A valid email address is required", http.StatusBadRequest)
		return
	}
	username := email
	// WH-M1/WEB-10: the shared minimum strength and bcrypt's 72-byte bound,
	// before any lookup, directory or KDF: every refusal takes the same time.
	if err := websitePassword(req.Password); err != nil {
		JsonError(w, err.Error(), http.StatusBadRequest)
		return
	}

	// Hold a per-username lock across the whole Exists → wallet write → Create
	// sequence, closing the TOCTOU that let two concurrent same-username
	// registrations clobber each other's wallet file (QWID-2026-31).
	rlk := registrationLock(username)
	rlk.Lock()
	defer rlk.Unlock()

	// R2-WEB-01: an address held by a sign-up nobody confirmed, of any age,
	// is released only by its mailbox: this registration creates nothing and
	// mails that mailbox a link that discards the earlier sign-up.
	// (c): its reply is the new account's, word for word; only the mail says
	// which of the two happened.
	if name, held := Users.EmailHolder(email); held != nil && unconfirmedSignup(held) {
		if err := sendReleaseMail(name, held.Email, held.CreatedAt, email); err != nil {
			logger.GetLogger().Println("register: release mail for", name, "not sent:", err)
		}
		registrationReply(w, email)
		return
	}

	// An address already registered gets the same generic answer as a taken
	// username (WH-H3): no oracle for which addresses have accounts.
	if Users.Exists(username) || Users.EmailTaken(email) {
		// WH-H3: do not disclose that the username exists. Return the same generic
		// 400 as other registration failures (not a distinct "already taken"/409),
		// so the response is not a trivially-scriptable enumeration oracle. Bulk
		// enumeration is further throttled by registerLimiter (5/10min/IP). The
		// existence check is retained because the wallet directory is derived from
		// the username and must not be overwritten.
		JsonError(w, "Registration could not be completed. Please try different details.", http.StatusBadRequest)
		return
	}

	// Create user wallet directory, a new one per registration (R2-WEB-06:
	// a released entry keeps its directory, so the name's next account
	// needs its own); a registration that fails after this removes it (WEB-10).
	walletDir, err := newWalletDir(UserWalletDir(WebsiteBasePath, username))
	if err != nil {
		JsonError(w, "Failed to create wallet directory", http.StatusInternalServerError)
		return
	}
	registered := false
	defer func() {
		if !registered {
			_ = os.RemoveAll(walletDir)
		}
	}()

	// S7-03: key generation, Argon2id and bcrypt run in a bounded number of
	// slots; registration never takes the reserved one (WEB-04).
	releaseKDF := acquireKDF(r.Context(), false)
	if releaseKDF == nil {
		JsonError(w, "Server busy. Try again shortly.", http.StatusServiceUnavailable)
		return
	}
	defer releaseKDF()

	// Create wallet. It is needed only until it is stored and its address
	// read: the user's session loads its own copy at login. Wiped on every
	// exit (WH-M9).
	wl := wallet.EmptyWallet(0, SigName, SigName2)
	defer wl.Wipe()
	wl.HomePath = walletDir
	wl.SetPassword(req.Password)
	wl.Iv = wallet.GenerateNewIv()

	// Both keys, whatever is paused: the address is the identity of the two
	// (stage 2B, common.IdentityAddress), and either opens the account. The
	// spare key is required even though its scheme is paused: paused means
	// "held in reserve", and a wallet without it cannot sign once the primary
	// is paused.
	if err := wl.EnableFileRecovery(); err != nil {
		JsonError(w, "Failed to create wallet recovery material", http.StatusInternalServerError)
		return
	}
	if err := wl.GenerateIdentityAccounts(); err != nil {
		logger.GetLogger().Println("registration: cannot generate the wallet's keys:", err)
		JsonError(w, "Failed to generate the wallet's keys", http.StatusInternalServerError)
		return
	}

	if err := wl.StoreJSON(); err != nil {
		logger.GetLogger().Println("registration: cannot store the wallet:", err)
		JsonError(w, "Failed to store wallet", http.StatusInternalServerError)
		return
	}
	// StoreJSON counts a directory that did not sync as written. The account
	// is recorded only once the wallet directory and its parent both synced.
	if err := wallet.SyncDir(walletDir); err != nil {
		logger.GetLogger().Println("registration: wallet directory not durable:", err)
		JsonError(w, "Registration failed - please try again", http.StatusInternalServerError)
		return
	}
	if err := wallet.SyncDir(filepath.Dir(walletDir)); err != nil {
		logger.GetLogger().Println("registration: wallet parent directory not durable:", err)
		JsonError(w, "Registration failed - please try again", http.StatusInternalServerError)
		return
	}

	address := wl.MainAddress.GetHex()

	// Register user
	if err := Users.Create(username, req.Password, walletDir, address, email); err != nil {
		// WH-H3: Create also guards duplicates; on a TOCTOU race with the Exists
		// check above it returns "user already exists". Do not surface that — log
		// server-side and return the same generic message so this path is not a
		// fallback enumeration oracle.
		logger.GetLogger().Println("register: Users.Create failed:", err)
		JsonError(w, "Registration could not be completed. Please try different details.", http.StatusBadRequest)
		return
	}
	registered = true

	// The welcome QWD waits for the confirmed address: mail the link. A mail
	// that cannot go out does not fail the registration - the user can ask
	// for a new link after logging in.
	if err := sendVerificationMail(username, email, true); err != nil {
		logger.GetLogger().Println("register: verification mail for", username, "not sent:", err)
	}
	registrationReply(w, email)
}

// registrationReply is the one answer of a registration that went through
// (c): a new account and an address held by an unconfirmed earlier sign-up
// get the same text, whether its mail went out or not - the mail tells the
// mailbox which happened. No recovery phrase either: the phrase must never
// cross HTTP (design decision 3), so website wallets are generated with
// random keys. Say so, rather than letting the README's "new wallets are
// created from a 24-word recovery phrase" be read as covering this flow.
func registrationReply(w http.ResponseWriter, email string) {
	JsonResponse(w, map[string]interface{}{
		"success":  true,
		"mnemonic": false,
		"message": "We sent a mail to " + email + ": follow it to finish. If none arrives within a few minutes, " +
			"log in and use \"Resend confirmation\", or register again later. NOTE: website wallets have NO 24-word " +
			"recovery phrase — recovery phrases are never sent over the network. Your password and this site's " +
			"encrypted wallet file are the only way to reach their funds.",
	})
}

func Login(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		JsonError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if knownAnswerRefused(w) {
		return
	}

	ip := getClientIP(r)

	var req struct {
		Username string `json:"username"`
		Email    string `json:"email"`
		Password string `json:"password"`
		// CompleteWallet is the user's consent (keyCompletionConsent) to
		// complete a wallet that holds one key: the site generates the
		// missing key and the address changes (stage 2B).
		CompleteWallet bool `json:"completeWallet"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		JsonError(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	// The email address is the account name; accounts from before email
	// registration log in with their username (loginKey).
	if req.Email != "" {
		req.Username = req.Email
	}
	// WEB-02: a login name is at most an address long (normalizeEmail's
	// bound); a longer one names no account and reaches no table, lock or KDF.
	// WEB-10: bcrypt takes at most 72 bytes, so a longer password is no
	// account's either.
	if len(strings.TrimSpace(req.Username)) > maxLoginNameBytes || len(req.Password) > maxPasswordBytes {
		JsonError(w, "Invalid email or password", http.StatusUnauthorized)
		return
	}
	req.Username = loginKey(req.Username)
	loginName := req.Username

	// WEB-01: a browser that logged in to this account before skips the
	// per-source limiter and the account-wide ceiling, and has its own
	// bounds, charged here before credLock and the KDF (takeTrustedAttempt);
	// every other source keeps both (WH-M11/S7-04): a source that hit the
	// failed-attempt limit for this account, or the account's overall
	// ceiling, is refused.
	const lockedMsg = "Account temporarily locked due to failed login attempts. Try again later."
	deviceLock, trusted := trustedDevice(r, loginName)
	if trusted {
		if refuseLimited(w, takeTrustedAttempt(deviceLock, loginName, ip), "Too many login attempts. Try again later.") {
			return
		}
	} else {
		if refuseLimited(w, loginLimiter.allowSource(ip, 10, 10*time.Minute), "Too many login attempts. Try again later.") {
			return
		}
		if refuseLimited(w, loginLockedOut(loginName, ip), lockedMsg) {
			return
		}
	}
	leaveQueue := func() {}
	if !trusted {
		// C-1 (audit 2026-12-19 round 4): a bounded number of untrusted
		// logins wait on one account, so its trusted owner is never
		// behind more than those.
		leave := enterUntrustedLogin(accountKey(loginName))
		if leave == nil {
			JsonError(w, "Server busy. Try again shortly.", http.StatusServiceUnavailable)
			return
		}
		leaveQueue = sync.OnceFunc(leave)
		defer leaveQueue()
	}
	recordFailure := func() {
		if !trusted { // a trusted attempt was counted as a failure in advance
			recordLoginFailure(loginName, ip)
		}
	}
	clearFailures := func() {
		if trusted {
			deviceLockout.clearFailures(deviceLock)
		} else {
			clearLoginFailures(loginName, ip)
		}
	}

	// AUD-M3: one credential operation per account at a time. A login reads
	// the wallet and writes it back (loadWalletFromStruct always re-stores
	// it); a password rotation between the two would be overwritten with the
	// old ciphertext, and this login's DeleteByUsername would wipe the
	// rotating session's wallet. Taken before the KDF slot, so logins queued
	// on one account do not hold the slots other accounts need.
	// AUD-M5: the account is the entry named by the address - or, when no
	// such entry takes the password, an entry released from that address when
	// a new registrant took it over (credentials are never released with the
	// address). The session runs under the id that matched.
	var (
		entry      *UserEntry
		viaPending bool
		unlockCred func()
		matchedID  string
		releaseKDF func()
		judged     bool // a candidate's password was checked
		checks     int  // bcrypt comparisons so far, and their time
		checking   time.Duration
	)
	for _, cand := range append([]string{loginName}, Users.ReleasedIDs(loginName)...) {
		unlock := credLock(cand)
		// S7-03: bcrypt + Argon2id run in a bounded number of slots; a
		// trusted device may take the reserved one (WEB-04).
		if releaseKDF = acquireKDF(r.Context(), trusted); releaseKDF == nil {
			unlock()
			// An earlier candidate refused the password: that guess was
			// judged and counts (DELTA-1). Nothing judged: no failure.
			if judged {
				recordFailure()
			} else if trusted {
				deviceLockout.refund(deviceLock)
			}
			JsonError(w, "Server busy. Try again shortly.", http.StatusServiceUnavailable)
			return
		}
		judged = true
		began := time.Now()
		en, vp, n, aerr := Users.authenticate(cand, req.Password)
		checks, checking = checks+n, checking+time.Since(began)
		if aerr != nil {
			releaseKDF()
			unlock()
			continue
		}
		entry, viaPending, unlockCred, matchedID = en, vp, unlock, cand
		break
	}
	if entry == nil {
		recordFailure()
		// The account's locks, KDF slot and queue place are free by now.
		leaveQueue()
		waitFailedLogin(r.Context(), failedLoginPad(checks, checking))
		JsonError(w, "Invalid email or password", http.StatusUnauthorized)
		return
	}
	defer unlockCred()
	req.Username = matchedID
	// A released account's login says nothing about the address's current
	// owner: it must not reset the owner's failure counters (AUD-M5); it
	// takes back only this attempt's advance failure (DELTA-1).
	releasedOrClear := func() {
		if matchedID == loginName {
			clearFailures()
		} else if trusted {
			deviceLockout.refund(deviceLock)
		}
	}

	// The cookie is bound to the password hash, so it is set once an
	// interrupted rotation is settled.
	trustDevice := func() {
		if matchedID == loginName {
			setDeviceCookie(w, loginName)
		}
	}

	// Load user's wallet
	if loginBeforeLoadHook != nil {
		loginBeforeLoadHook(req.Username)
	}
	userWallet, err := loadUserWallet(entry.WalletDir, req.Password)
	// A wallet file with one key (stage 2B) is completed only with the
	// user's consent: the missing key is random (website wallets have no
	// phrase) and the address changes.
	keysIncomplete := errors.Is(err, wallet.ErrWalletMissingKey)
	if keysIncomplete && req.CompleteWallet {
		userWallet, err = wallet.CompleteIdentityKeys(entry.WalletDir, 0, req.Password, SigName, SigName2, true)
		keysIncomplete = false
	}
	releaseKDF()
	if keysIncomplete {
		// Logged in without a wallet: the account's state can be seen,
		// nothing can be sent (every sending handler needs the wallet).
		releasedOrClear()
		trustDevice()
		Sessions.DeleteByUsername(req.Username)
		token, terr := Sessions.Create(req.Username, nil)
		if terr != nil {
			JsonError(w, "Failed to create session", http.StatusInternalServerError)
			return
		}
		Sessions.SetCookie(w, token)
		JsonResponse(w, map[string]interface{}{
			"success":          true,
			"username":         req.Username,
			"address":          storedAddressText(entry.Address),
			"addressHex":       entry.Address,
			"email":            entry.Email,
			"emailVerified":    entry.EmailVerified,
			"welcomePaid":      entry.WelcomePaid,
			"keysIncomplete":   true,
			"completionNotice": keyCompletionConsent,
		})
		return
	}
	if err != nil {
		if entry.PendingPasswordHash != "" {
			// An interrupted rotation (AUD-M3): both hashes are accepted, but
			// only the password the wallet file is under opens it. This one
			// does not; the other one will, and settles the rotation.
			recordFailure()
			JsonError(w, "Invalid email or password", http.StatusUnauthorized)
			return
		}
		// The detail (a wallet error may name paths or wallet numbers) stays
		// in the server log.
		logger.GetLogger().Printf("login of %s: cannot load or complete the wallet: %v", req.Username, err)
		JsonError(w, "Your wallet could not be opened. Please try again later or contact support.", http.StatusInternalServerError)
		return
	}
	releasedOrClear()

	// Settle an interrupted rotation by the password that opened the wallet:
	// the pending one means the wallet was re-encrypted (finish it), the old
	// one that it never was (abandon it). The load rewrites the file and
	// counts a directory that did not sync as written, so settle only after
	// this directory sync succeeds. A failed sync or a failed save keeps both
	// hashes; the login still succeeds and the next one retries.
	if entry.PendingPasswordHash != "" {
		if serr := wallet.SyncDir(userWallet.HomePath); serr != nil {
			logger.GetLogger().Printf("login of %s: wallet directory not synced, password change stays pending: %v", req.Username, serr)
		} else if viaPending {
			if serr := Users.CommitPendingPassword(req.Username, entry.PendingPasswordHash); serr != nil {
				logger.GetLogger().Println("login: settling the interrupted password change of", req.Username, "not persisted:", serr)
			}
		} else if serr := Users.AbandonPendingPassword(req.Username, entry.PendingPasswordHash); serr != nil {
			logger.GetLogger().Println("login: settling the interrupted password change of", req.Username, "not persisted:", serr)
		}
	}

	trustDevice()

	// The stored address follows the wallet: a login that moved a legacy
	// file to its identity address, or completed a one-key file, records it
	// (start-up already recomputed it for files with two keys).
	address := userWallet.MainAddress.GetHex()
	if aerr := Users.SetIdentityAddress(req.Username, address); aerr != nil {
		logger.GetLogger().Println("login: new address of", req.Username, "not saved:", aerr)
	}

	// WH-H8: invalidate any prior sessions for this user before issuing a new one.
	Sessions.DeleteByUsername(req.Username)

	token, err := Sessions.Create(req.Username, userWallet)
	if err != nil {
		userWallet.Wipe() // no session holds it (WH-M9)
		JsonError(w, "Failed to create session", http.StatusInternalServerError)
		return
	}

	Sessions.SetCookie(w, token)

	resp := map[string]interface{}{
		"success":       true,
		"username":      req.Username,
		"address":       storedAddressText(address),
		"addressHex":    address,
		"email":         entry.Email,
		"emailVerified": entry.EmailVerified,
		"welcomePaid":   entry.WelcomePaid,
	}
	// Shown once: the load that moved the file reports it, later loads do not.
	if notice := websiteMigrationNotice(userWallet.AddressMigration()); notice != "" {
		resp["migrationNotice"] = notice
	}
	JsonResponse(w, resp)
}

func Logout(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		JsonError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	cookie, err := r.Cookie(sessionCookieName)
	if err == nil {
		Sessions.Delete(cookie.Value)
	}
	Sessions.ClearCookie(w)

	JsonResponse(w, map[string]string{"success": "true"})
}

func GetSessionInfo(w http.ResponseWriter, r *http.Request) {
	sess := GetSession(r.Context())
	if sess == nil {
		JsonError(w, "Not authenticated", http.StatusUnauthorized)
		return
	}

	entry := Users.GetEntry(sess.Username)
	address := ""
	if entry != nil {
		address = entry.Address
	}

	email, verified, paid := "", false, false
	if entry != nil {
		email, verified, paid = entry.Email, entry.EmailVerified, entry.WelcomePaid
	}
	resp := map[string]interface{}{
		"username":       sess.Username,
		"address":        storedAddressText(address),
		"addressHex":     address,
		"email":          email,
		"emailVerified":  verified,
		"welcomePaid":    paid,
		"keysIncomplete": sess.Wallet == nil,
	}
	if sess.Wallet == nil {
		// After a page reload the browser offers the same consent step as
		// at login.
		resp["completionNotice"] = keyCompletionConsent
	}
	JsonResponse(w, resp)
}

func loadUserWallet(walletDir, password string) (*wallet.Wallet, error) {
	return wallet.LoadJSONFromDir(walletDir, 0, password, SigName, SigName2)
}

// welcomeAmountQWD is paid once an account confirms its email address.
const welcomeAmountQWD = 15

// buildWelcomeTxFunc builds and signs the welcome transaction; tests replace
// it. It sends nothing: the caller records the hash before the send (AUD-M2).
var buildWelcomeTxFunc = buildWelcomeTransaction

// submitWelcomeFunc hands the signed transaction to the node; tests replace it.
var submitWelcomeFunc = submitWelcomeTx

// welcomeLookupFunc asks the node where it holds the transaction (DETS
// location, "" when unknown) and for its current height; tests replace it.
var welcomeLookupFunc = lookupWelcomeTx

// welcomeChainGuard confirms the node serves this process's network
// (clientrpc.EnsureChainTag); tests replace it.
var welcomeChainGuard = clientrpc.EnsureChainTag

// welcomeLocks serialize tryPayWelcome per account (AUD-M2): reconcile,
// refund, release and re-claim are one single-flight step.
var welcomeLocks sync.Map

func welcomeLock(username string) func() {
	m, _ := welcomeLocks.LoadOrStore(username, &sync.Mutex{})
	mu := m.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// welcomeReconcileLimiter bounds the node lookups a resend can cause per user.
var welcomeReconcileLimiter = newRateLimiter()

func buildWelcomeTransaction(recipient common.Address) (transactionsDefinition.Transaction, error) {
	var tx transactionsDefinition.Transaction
	if NodeWallet == nil {
		return tx, errors.New("node wallet not loaded")
	}
	// Stage 2A: signed only for the network of the node the site talks to.
	if err := clientrpc.EnsureChainTag(); err != nil {
		return tx, err
	}
	amount := int64(welcomeAmountQWD * 1e8)

	txd := transactionsDefinition.TxData{
		Recipient:                  recipient,
		Amount:                     amount,
		OptData:                    []byte{},
		Pubkey:                     common.PubKey{},
		LockedAmount:               0,
		ReleasePerBlock:            0,
		DelegatedAccountForLocking: common.GetDelegatedAccountAddress(1),
	}

	par := transactionsDefinition.TxParam{
		ChainID:     common.GetChainID(),
		Sender:      NodeWallet.MainAddress,
		SendingTime: common.GetCurrentTimeStampInSecond(),
		Nonce:       common.RandomNonce(),
	}

	tx = transactionsDefinition.Transaction{
		TxData:    txd,
		TxParam:   par,
		Hash:      common.Hash{},
		Signature: common.Signature{},
		Height:    0,
		GasPrice:  welcomeGasPrice,
		GasUsage:  0,
	}

	height, err := nodeHeight()
	if err != nil {
		return tx, err
	}

	tx.GasUsage = tx.GasUsageEstimate()
	tx.Height = height

	if err := tx.CalcHashAndSet(); err != nil {
		return tx, fmt.Errorf("failed to calc hash: %w", err)
	}

	// Refresh the scheme state from the node before choosing which key signs.
	// This process caches it, and a signature-scheme pause or replacement happens
	// on the chain, not here: without the refresh the UI keeps signing with a
	// scheme the node has since paused, and every such transaction is rejected.
	SetCurrentEncryptions()
	primary := !common.IsPaused()
	if err := tx.SignTx(NodeWallet, primary); err != nil {
		return tx, fmt.Errorf("failed to sign: %w", err)
	}
	return tx, nil
}

// nodeHeight reads the node's current height with STAT.
func nodeHeight() (int64, error) {
	reply := clientrpc.Call(SignMessage([]byte("STAT")))
	if bytes.Equal(reply, []byte("Timeout")) {
		return 0, errors.New("timeout getting stats")
	}
	var st statistics.Stats // only the node's reply is read
	if err := common.Unmarshal(reply, common.StatDBPrefix, &st); err != nil {
		return 0, fmt.Errorf("failed to unmarshal stats: %w", err)
	}
	return st.Height, nil
}

// nodeTip reads the node's height and rewind sequence with TIPS. A node
// without TIPS, or one rewinding, is an error: the caller keeps the claim or
// the opening record. Never the shared account-view cache: a cached reply
// would pair a height from before a rewind with a status read after it.
func nodeTip() (int64, uint64, error) {
	reply := clientrpc.Call(SignMessage([]byte("TIPS")))
	if bytes.Equal(reply, []byte("Timeout")) {
		return 0, 0, errors.New("timeout reading the node's tip")
	}
	return common.ParseTipReply(reply)
}

// lookupWelcomeTx: DETS on the hash answers "TX" + location + bytes for a
// transaction the node holds (pool or chain) and a bare "TX" for an unknown
// one. Both answers count only while the node is confirmed to serve this
// process's network (stage 2A), checked before the reads and after them (a
// reconnection in between may have reached a node of another network, where
// our transaction is unknown and the height far past its window).
func lookupWelcomeTx(h common.Hash) (string, int64, error) {
	if err := welcomeChainGuard(); err != nil {
		return "", 0, err
	}
	loc, height, err := readWelcomeTx(h)
	if err != nil {
		return "", 0, err
	}
	if err := welcomeChainGuard(); err != nil {
		return "", 0, err
	}
	return loc, height, nil
}

func readWelcomeTx(h common.Hash) (string, int64, error) {
	// Height and rewind sequence first, then status, then the sequence again.
	// A changed or odd sequence, or a node that does not report it, is
	// indeterminate. The caller keeps the claim or the opening record.
	height, seq, err := nodeTip()
	if err != nil {
		return "", 0, err
	}
	// Only a bare "TX" is absent; a truncated or unexpected reply is an
	// error and the caller keeps the claim or the opening record.
	loc, err := common.DETSLocation(clientrpc.Call(SignMessage(append([]byte("DETS"), h.GetBytes()...))))
	if err != nil {
		return "", 0, err
	}
	height2, seq2, err := nodeTip()
	if err != nil {
		return "", 0, err
	}
	if seq != seq2 || height2 < height {
		return "", 0, errors.New("the node rewound while the transaction was checked")
	}
	return loc, height, nil
}

func submitWelcomeTx(tx transactionsDefinition.Transaction) error {
	msg, err := transactionServices.GenerateTransactionMsg([]transactionsDefinition.Transaction{tx}, []byte("tx"), [2]byte{'T', 'T'})
	if err != nil {
		return fmt.Errorf("transaction rejected: failed to generate msg: %w", err) // nothing was sent
	}
	return clientrpc.SubmitTransaction(SignMessage(append([]byte("TRAN"), msg.GetBytes()...)))
}

// isExplicitRejection: only the node's own refusal (handleTRAN answers
// "transaction rejected: ...") proves the transaction was not admitted. A
// timeout, an empty reply or a reply lost on reconnect may hide an admitted
// transaction (AUD-M2).
func isExplicitRejection(err error) bool {
	return err != nil && strings.HasPrefix(err.Error(), "transaction rejected")
}

// submitWelcomeTransaction sends the already claimed, already signed welcome
// transaction. The claim and the budget reservation are given back only on an
// explicit rejection or a request that was never sent (clientrpc.NotSent); on
// any other outcome both stay, and a later resend
// reconciles them against the node by the stored hash.
func submitWelcomeTransaction(username string, tx transactionsDefinition.Transaction) {
	err := submitWelcomeFunc(tx)
	if err == nil {
		logger.GetLogger().Println("sendWelcomeTransaction: sent", welcomeAmountQWD, "QWD to", tx.TxData.Recipient.GetHex())
		return
	}
	if isExplicitRejection(err) || clientrpc.NotSent(err) {
		// The node refused it, or it never left this process (no ChainTag):
		// either way it was not admitted.
		logger.GetLogger().Println("sendWelcomeTransaction: not admitted:", err)
		releaseWelcomeIfLogged(username, tx.Hash.GetHex())
		return
	}
	logger.GetLogger().Println("sendWelcomeTransaction: outcome unknown (", err, "); claim kept for", username, "tx", tx.Hash.GetHex())
}

// knownAnswerRefused answers the known-answer refusal (stage 3E section 6,
// fix round 2): after this process's liboqs failed a scheme's known answer,
// logins, registrations and password changes - which load, create or
// re-encrypt a wallet under the schemes - are refused with the operator's
// step until the website restarts; the open routes stay up.
func knownAnswerRefused(w http.ResponseWriter) bool {
	if err := oqs.KnownAnswerRefusal(); err != nil {
		JsonError(w, err.Error(), http.StatusServiceUnavailable)
		return true
	}
	return false
}
