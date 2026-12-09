package handlers

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"math/rand"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/logger"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/services/transactionServices"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

// Rate limiting
type rateLimiter struct {
	mu      sync.Mutex
	entries map[string][]time.Time
}

var (
	registerLimiter = &rateLimiter{entries: make(map[string][]time.Time)}
	loginLimiter    = &rateLimiter{entries: make(map[string][]time.Time)}
	// WH-M11: per-account failed-login lockout (independent of the IP limiter,
	// which WH-M10 also hardens).
	loginLockout = &rateLimiter{entries: make(map[string][]time.Time)}
	// WH-M3: rate limiter for financial endpoints (send/stake/trade).
	financialLimiter = &rateLimiter{entries: make(map[string][]time.Time)}
	// WH-H2: global cap on welcome-transaction issuance, so an attacker with many
	// IPs cannot farm unlimited welcome funds via registration.
	welcomeLimiter = &rateLimiter{entries: make(map[string][]time.Time)}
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

// FinancialRateLimit limits state-changing money operations per client IP.
func FinancialRateLimit(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !financialLimiter.allow(getClientIP(r), 20, time.Minute) {
			JsonError(w, "Too many requests. Please slow down.", http.StatusTooManyRequests)
			return
		}
		next(w, r)
	}
}

const (
	maxFailedLogins = 5
	lockoutWindow   = 15 * time.Minute
)

// recordFailure logs a failed login for username. clearFailures resets them on
// a successful login. isLockedOut reports whether the account is currently locked.
func (rl *rateLimiter) recordFailure(username string) {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	rl.entries[username] = append(rl.entries[username], time.Now())
}

func (rl *rateLimiter) clearFailures(username string) {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	delete(rl.entries, username)
}

func (rl *rateLimiter) isLockedOut(username string) bool {
	return rl.lockedOutAfter(username, maxFailedLogins)
}

func (rl *rateLimiter) lockedOutAfter(key string, limit int) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	cutoff := time.Now().Add(-lockoutWindow)
	var valid []time.Time
	for _, t := range rl.entries[key] {
		if t.After(cutoff) {
			valid = append(valid, t)
		}
	}
	rl.entries[key] = valid
	return len(valid) >= limit
}

// cleanup drops keys whose timestamps are all older than maxAge, so the map does
// not grow unboundedly with one entry per IP/username ever seen (WH-M8).
func (rl *rateLimiter) cleanup(maxAge time.Duration) {
	rl.mu.Lock()
	defer rl.mu.Unlock()
	cutoff := time.Now().Add(-maxAge)
	for k, times := range rl.entries {
		var valid []time.Time
		for _, t := range times {
			if t.After(cutoff) {
				valid = append(valid, t)
			}
		}
		if len(valid) == 0 {
			delete(rl.entries, k)
		} else {
			rl.entries[k] = valid
		}
	}
}

func init() {
	// WH-M8: periodically purge stale rate-limiter/lockout entries.
	go func() {
		ticker := time.NewTicker(10 * time.Minute)
		defer ticker.Stop()
		for range ticker.C {
			for _, rl := range []*rateLimiter{registerLimiter, loginLimiter, loginLockout, loginLockoutGlobal, financialLimiter, welcomeLimiter, publicReadLimiter, changePasswordLimiter, dexViewLimiter, accountViewLimiter} {
				rl.cleanup(time.Hour)
			}
		}
	}()
}

func (rl *rateLimiter) allow(ip string, maxCount int, window time.Duration) bool {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	now := time.Now()
	cutoff := now.Add(-window)

	// Clean old entries
	var valid []time.Time
	for _, t := range rl.entries[ip] {
		if t.After(cutoff) {
			valid = append(valid, t)
		}
	}
	rl.entries[ip] = valid

	if len(valid) >= maxCount {
		return false
	}
	rl.entries[ip] = append(rl.entries[ip], now)
	return true
}

// getClientIP returns the client IP for rate limiting. WH-M10: X-Forwarded-For
// is attacker-controlled and is only trusted when TRUST_PROXY=true (i.e. the app
// really is behind a proxy that sets it). Otherwise the real transport peer
// address is used, so an attacker cannot rotate the header to bypass limits.
func getClientIP(r *http.Request) string {
	if os.Getenv("TRUST_PROXY") == "true" {
		// The proxy APPENDS the address it saw; earlier entries are whatever
		// the client sent, so the last one is the only trustworthy one.
		if fwd := r.Header.Get("X-Forwarded-For"); fwd != "" {
			parts := strings.Split(fwd, ",")
			if last := strings.TrimSpace(parts[len(parts)-1]); last != "" {
				return last
			}
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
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
	if !registerLimiter.allow(ip, 5, 10*time.Minute) {
		JsonError(w, "Too many registration attempts. Try again later.", http.StatusTooManyRequests)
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
	// WH-M1: enforce the shared minimum password strength (8+ chars).
	if err := wallet.ValidatePasswordStrength(req.Password); err != nil {
		JsonError(w, err.Error(), http.StatusBadRequest)
		return
	}

	// Hold a per-username lock across the whole Exists → wallet write → Create
	// sequence, closing the TOCTOU that let two concurrent same-username
	// registrations clobber each other's wallet file (QWID-2026-31).
	rlk := registrationLock(username)
	rlk.Lock()
	defer rlk.Unlock()

	// AUD-M5: an abandoned signup (unconfirmed past the link's lifetime) no
	// longer holds the name or the mailbox; its wallet is archived.
	if err := Users.ExpireStale(username, email); err != nil {
		logger.GetLogger().Println("register: expiring a stale signup failed:", err)
		JsonError(w, "Registration could not be completed. Please try different details.", http.StatusInternalServerError)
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

	// Create user wallet directory
	walletDir := UserWalletDir(WebsiteBasePath, username)
	if err := os.MkdirAll(walletDir, 0700); err != nil {
		JsonError(w, "Failed to create wallet directory", http.StatusInternalServerError)
		return
	}

	// S7-03: key generation, Argon2id and bcrypt run in a bounded number of slots.
	if !acquireKDF(r.Context()) {
		JsonError(w, "Server busy. Try again shortly.", http.StatusServiceUnavailable)
		return
	}
	defer releaseKDF()

	// Create wallet
	wl := wallet.EmptyWallet(0, SigName, SigName2)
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

	// The welcome QWD waits for the confirmed address: mail the link. A mail
	// that cannot go out does not fail the registration - the user can ask
	// for a new link after logging in.
	mailNote := "We sent a confirmation link to " + email + ". Confirm your address to receive " +
		fmt.Sprint(welcomeAmountQWD) + " test QWD."
	if err := sendVerificationMail(username, email); err != nil {
		logger.GetLogger().Println("register: verification mail for", username, "not sent:", err)
		mailNote = "The confirmation mail could not be sent now; log in and use \"Resend confirmation\" to receive " +
			fmt.Sprint(welcomeAmountQWD) + " test QWD."
	}

	// No recovery phrase here either: the phrase must never cross HTTP (design
	// decision 3), so website wallets are generated with random keys. Say so,
	// rather than letting the README's "new wallets are created from a 24-word
	// recovery phrase" be read as covering this flow.
	JsonResponse(w, map[string]interface{}{
		"success":  true,
		"address":  address,
		"mnemonic": false,
		"message": "Account created successfully. " + mailNote + " Please login. NOTE: this wallet has NO 24-word recovery phrase — " +
			"recovery phrases are never sent over the network. Your password and this site's encrypted wallet file " +
			"are the only way to reach these funds.",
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
	if !loginLimiter.allow(ip, 10, 10*time.Minute) {
		JsonError(w, "Too many login attempts. Try again later.", http.StatusTooManyRequests)
		return
	}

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
	req.Username = loginKey(req.Username)

	// WH-M11/S7-04: reject logins from a source that has hit the failed-attempt
	// limit for this account, or once the account's overall ceiling is hit.
	if loginLockedOut(req.Username, ip) {
		JsonError(w, "Account temporarily locked due to failed login attempts. Try again later.", http.StatusTooManyRequests)
		return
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
	loginName := req.Username
	var (
		entry      *UserEntry
		viaPending bool
		unlockCred func()
		matchedID  string
	)
	for _, cand := range append([]string{loginName}, Users.ReleasedIDs(loginName)...) {
		unlock := credLock(cand)
		// S7-03: bcrypt + Argon2id run in a bounded number of slots.
		if !acquireKDF(r.Context()) {
			unlock()
			JsonError(w, "Server busy. Try again shortly.", http.StatusServiceUnavailable)
			return
		}
		en, vp, aerr := Users.Authenticate(cand, req.Password)
		if aerr != nil {
			releaseKDF()
			unlock()
			continue
		}
		entry, viaPending, unlockCred, matchedID = en, vp, unlock, cand
		break
	}
	if entry == nil {
		recordLoginFailure(loginName, ip)
		JsonError(w, "Invalid email or password", http.StatusUnauthorized)
		return
	}
	defer unlockCred()
	req.Username = matchedID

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
		if matchedID == loginName {
			clearLoginFailures(loginName, ip)
		}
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
			"address":          entry.Address,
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
			recordLoginFailure(loginName, ip)
			JsonError(w, "Invalid email or password", http.StatusUnauthorized)
			return
		}
		// The detail (a wallet error may name paths or wallet numbers) stays
		// in the server log.
		logger.GetLogger().Printf("login of %s: cannot load or complete the wallet: %v", req.Username, err)
		JsonError(w, "Your wallet could not be opened. Please try again later or contact support.", http.StatusInternalServerError)
		return
	}
	// A released account's login says nothing about the address's current
	// owner: it must not reset the owner's failure counters (AUD-M5).
	if matchedID == loginName {
		clearLoginFailures(loginName, ip)
	}

	// Settle an interrupted rotation by the password that opened the wallet:
	// the pending one means the wallet was re-encrypted (finish it), the old
	// one that it never was (abandon it). A save error keeps both hashes,
	// which is still consistent; the next login retries.
	if entry.PendingPasswordHash != "" {
		var serr error
		if viaPending {
			serr = Users.CommitPendingPassword(req.Username, entry.PendingPasswordHash)
		} else {
			serr = Users.AbandonPendingPassword(req.Username, entry.PendingPasswordHash)
		}
		if serr != nil {
			logger.GetLogger().Println("login: settling the interrupted password change of", req.Username, "not persisted:", serr)
		}
	}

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
		JsonError(w, "Failed to create session", http.StatusInternalServerError)
		return
	}

	Sessions.SetCookie(w, token)

	resp := map[string]interface{}{
		"success":       true,
		"username":      req.Username,
		"address":       address,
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
		"address":        address,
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

// welcomeMaxGasPrice is the highest gas price a welcome payment draws; the
// paying wallet check counts the fee at it (welcomeMaxFee).
const welcomeMaxGasPrice = 0x0f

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
var welcomeReconcileLimiter = &rateLimiter{entries: make(map[string][]time.Time)}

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
		ChainID:     int16(23),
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
		GasPrice:  int64(rand.Intn(welcomeMaxGasPrice)) + 1,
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
	reply := clientrpc.Call(SignMessage(append([]byte("DETS"), h.GetBytes()...)))
	if bytes.Equal(reply, []byte("Timeout")) || len(reply) < 2 || string(reply[:2]) != "TX" {
		return "", 0, fmt.Errorf("unexpected DETS reply: %.40q", reply)
	}
	loc := ""
	if len(reply) > 3 && len(reply) >= 3+int(reply[2]) {
		loc = string(reply[3 : 3+int(reply[2])])
	}
	height, err := nodeHeight()
	if err != nil {
		return "", 0, err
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
