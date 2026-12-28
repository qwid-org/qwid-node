package handlers

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/keyactions"
	"github.com/qwid-org/qwid-node/logger"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/wallet"
)

type WalletInfoResponse struct {
	Loaded     bool   `json:"loaded"`
	Address    string `json:"address"`    // the text form, qwd2…
	AddressHex string `json:"addressHex"` // the same 20 bytes as hex
	PubKeyHex  string `json:"pubKeyHex"`
	SigName    string `json:"sigName"`
	SigName2   string `json:"sigName2"`
	// KeysIncomplete: the session has no wallet - its file holds one key
	// and the user has not agreed to complete it (stage 2B).
	KeysIncomplete bool `json:"keysIncomplete,omitempty"`
}

type AccountResponse struct {
	Address          string          `json:"address"`    // the text form, qwd2…
	AddressHex       string          `json:"addressHex"` // the same 20 bytes as hex
	Balance          float64         `json:"balance"`
	StakedAmount     float64         `json:"stakedAmount"`
	LockedAmount     float64         `json:"lockedAmount"`
	RewardsAmount    float64         `json:"rewardsAmount"`
	TotalHoldings    float64         `json:"totalHoldings"`
	StakingPositions []StakingDetail `json:"stakingDetails"`
	EscrowDelay      int64           `json:"escrowDelay"`
	SentCount        int             `json:"sentCount"`
	ReceivedCount    int             `json:"receivedCount"`
}

// StakingDetail is one staking position: per delegated account, never per
// deposit height (the node's per-height deposit records are not shown).
type StakingDetail struct {
	Settled          float64 `json:"settled"`
	Accrued          float64 `json:"accrued"`
	Withdrawable     float64 `json:"withdrawable"`
	RewardsLine      string  `json:"rewardsLine"`
	DelegatedAccount int     `json:"delegatedAccount"` // its number, 1..255
	DelegatedAddress string  `json:"delegatedAddress"`
	Staked           float64 `json:"staked"`
	Rewards          float64 `json:"rewards"`
	// Stage 2C: what is still locked, whose each lock is, and the
	// account's operator with a recorded change (RPC VALS).
	Locked              float64               `json:"locked"`
	Locks               []keyactions.LockInfo `json:"locks,omitempty"`
	PendingOperatorFrom int64                 `json:"pendingOperatorFrom,omitempty"`
	OperatorNote        string                `json:"operatorNote,omitempty"`
}

func GetWalletInfo(w http.ResponseWriter, r *http.Request) {
	sess := GetSession(r.Context())
	if sess == nil {
		JsonResponse(w, WalletInfoResponse{Loaded: false})
		return
	}
	if sess.Wallet == nil {
		// A wallet with one key, not completed yet (stage 2B): its address,
		// nothing that needs the wallet.
		if me, ok := sessionAddress(sess); ok {
			JsonResponse(w, WalletInfoResponse{Loaded: true, Address: me.Text(), AddressHex: me.GetHex(), KeysIncomplete: true})
			return
		}
		JsonResponse(w, WalletInfoResponse{Loaded: false})
		return
	}

	wl := sess.Wallet
	JsonResponse(w, WalletInfoResponse{
		Loaded:     true,
		Address:    wl.MainAddress.Text(),
		AddressHex: wl.MainAddress.GetHex(),
		PubKeyHex:  common.HexPrefix(wl.Account1.PublicKey.GetHex(), 64),
		SigName:    wl.GetSigName(true),
		SigName2:   wl.GetSigName(false),
	})
}

// accountViewStat and accountViewVals cache the node's STAT and VALS replies
// for /api/account, one block interval, shared by every user (task 10 fix
// round 1).
var (
	accountViewStat = keyactions.NewReplyCache(keyactions.BlockInterval, func(r []byte) bool {
		var st statistics.Stats
		return common.Unmarshal(r, common.StatDBPrefix, &st) == nil
	})
	accountViewVals = keyactions.NewReplyCache(keyactions.BlockInterval, keyactions.ValidVALS)
)

func GetAccount(w http.ResponseWriter, r *http.Request) {
	me, ok := sessionAddress(GetSession(r.Context()))
	if !ok {
		JsonError(w, "Wallet not loaded", http.StatusBadRequest)
		return
	}

	acc, _, err := fetchAccount(me)
	if err != nil {
		JsonError(w, "Failed to read account: "+err.Error(), http.StatusBadGateway)
		return
	}

	conf := acc.GetBalanceConfirmedFloat()
	stake, rewards, locks := 0.0, 0.0, 0.0
	stakingDetails := []StakingDetail{}

	// One ACCS call returns the stake across all delegated accounts at once;
	// the locks are read as of the node's height (STAT), the operators from
	// VALS. A reply the node does not give leaves its part out.
	// STAT and VALS are shared by every user for one block (accountViewStat,
	// accountViewVals): VALS walks every delegated account on the node.
	height := int64(0)
	var st statistics.Stats
	if err := common.Unmarshal(accountViewStat.Get(func() []byte { return clientrpc.Call(SignMessage([]byte("STAT"))) }),
		common.StatDBPrefix, &st); err == nil {
		height = st.Height
	}
	ops, err := keyactions.ParseVALS(accountViewVals.Get(func() []byte { return clientrpc.Call(SignMessage([]byte("VALS"))) }))
	if err != nil {
		ops = nil
	}
	accs := clientrpc.Call(SignMessage(append([]byte("ACCS"), me.GetBytes()...)))
	positions, err := keyactions.ReadStakePositions(accs, me.ByteValue, height, ops)
	if err != nil {
		JsonError(w, "Invalid staking positions: "+err.Error(), http.StatusBadGateway)
		return
	}
	for _, p := range positions {
		stake += account.Int64toFloat64(p.Staked)
		rewards += account.Int64toFloat64(p.Rewards)
		locks += account.Int64toFloat64(p.Locked)
		stakingDetails = append(stakingDetails, StakingDetail{
			DelegatedAccount:    p.DelegatedAccount,
			DelegatedAddress:    p.DelegatedAddress,
			Staked:              account.Int64toFloat64(p.Staked),
			Rewards:             account.Int64toFloat64(p.Rewards),
			Settled:             account.Int64toFloat64(p.Settled),
			Accrued:             account.Int64toFloat64(p.Accrued),
			Withdrawable:        account.Int64toFloat64(p.Rewards),
			RewardsLine:         keyactions.RewardsLine(p.Settled, p.Accrued),
			Locked:              account.Int64toFloat64(p.Locked),
			Locks:               p.Locks,
			PendingOperatorFrom: p.PendingOperatorFrom,
			OperatorNote:        p.OperatorNote,
		})
	}

	resp := AccountResponse{
		Address:          me.Text(),
		AddressHex:       me.GetHex(),
		Balance:          conf,
		StakedAmount:     stake,
		LockedAmount:     locks,
		RewardsAmount:    rewards,
		TotalHoldings:    conf + stake + rewards,
		StakingPositions: stakingDetails,
		EscrowDelay:      acc.TransactionDelay,
		SentCount:        int(acc.SentCount),
		ReceivedCount:    int(acc.ReceivedCount),
	}
	JsonResponse(w, resp)
}

// GetMnemonic is permanently disabled — see the note on the webui handler. This
// server is multi-user and remote, so serving recovery phrases would put every
// user's keys on the wire.
func GetMnemonic(w http.ResponseWriter, r *http.Request) {
	JsonError(w, "The recovery phrase is available only locally, in the CLI wallet generator "+
		"or the Qt GUI. It is never served over HTTP.", http.StatusForbidden)
}

func ChangePassword(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		JsonError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// It re-encrypts the wallet file: refused, like login and registration,
	// while this process's liboqs failed a known answer (final wave D2).
	if knownAnswerRefused(w) {
		return
	}

	sess := GetSession(r.Context())
	if sess == nil || sess.Wallet == nil {
		JsonError(w, "Wallet not loaded", http.StatusBadRequest)
		return
	}

	var req struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		JsonError(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	// Enforce the documented minimum (8) at the HTTP boundary too, so the error
	// is clear rather than surfacing from deep in ChangePasswordInPlace
	// (QWID-2026-30).
	if err := websitePassword(req.NewPassword); err != nil {
		JsonError(w, err.Error(), http.StatusBadRequest)
		return
	}

	// S7-03: the current-password check is a guessing oracle; limit it per user
	// and run the KDFs in a bounded number of slots.
	if !changePasswordLimiter.allow(accountKey(sess.Username), maxPasswordChangeAttempts, passwordChangeWindow) {
		JsonError(w, "Too many password change attempts. Try again later.", http.StatusTooManyRequests)
		return
	}

	// AUD-M3: the whole rotation runs under the account's credential lock, so
	// no login of this account reads the wallet before and writes it back
	// after it (taken before the KDF slot, as in Login).
	unlockCred := credLock(sess.Username)
	defer unlockCred()
	// A login that ran before we got the lock ended this session and wiped
	// its wallet (WH-H8); rotating that wallet would write wiped keys.
	if !Sessions.Holds(sess) {
		JsonError(w, "Session ended. Please log in again.", http.StatusUnauthorized)
		return
	}
	// A second rotation would replace the only pending hash. Leave the pair
	// for a login that can sync the wallet directory.
	if e := Users.GetEntry(sess.Username); e != nil && e.PendingPasswordHash != "" {
		JsonError(w, "Your previous password change is not finished yet. Log out and log in again, then change the password.", http.StatusConflict)
		return
	}

	releaseKDF := acquireKDF(r.Context(), true) // a session: the reserved slot (WEB-04)
	if releaseKDF == nil {
		JsonError(w, "Server busy. Try again shortly.", http.StatusServiceUnavailable)
		return
	}
	defer releaseKDF()

	wl := sess.Wallet
	if !wl.VerifyPassword(req.CurrentPassword) {
		JsonError(w, "Wrong current password", http.StatusBadRequest)
		return
	}

	// Compute the new login hash BEFORE mutating anything, so a hashing
	// failure aborts with both stores still on the old password (QWID-2026-30).
	newHash, err := bcryptHash(req.NewPassword)
	if err != nil {
		JsonError(w, "Password change failed", http.StatusInternalServerError)
		return
	}

	// Asked before the hash changes: the change voids every trusted-device
	// cookie of the account, and only a browser that held one gets a new one.
	_, device := trustedDevice(r, sess.Username)

	// AUD-M3: three durable steps, each leaving one password that both
	// authenticates and opens the wallet; Login settles an interrupted one.
	//  1. the registry records the new hash as PENDING (the old one stays);
	//  2. the wallet file is re-encrypted under the new password;
	//  3. the new hash becomes the login hash and the pending one is cleared.
	if err := Users.SetPendingPasswordHash(sess.Username, newHash); err != nil {
		logger.GetLogger().Println("change password: pending hash for", sess.Username, "not saved:", err)
		JsonError(w, "Password change failed; no changes were applied", http.StatusInternalServerError)
		return
	}
	if rotationStageHook != nil && rotationStageHook(stagePendingSaved) {
		return
	}

	if err := wl.ChangePasswordInPlace(req.CurrentPassword, req.NewPassword); err != nil {
		if errors.Is(err, wallet.ErrNotDurable) {
			// The file is in place under the new password, but its directory
			// did not sync: a power cut may bring back the old file. No commit:
			// both hashes stay, and the next login - with whichever password
			// the file is under - settles the rotation.
			logger.GetLogger().Printf("change password for %q: %v; both passwords stay accepted until a login settles which one opens the wallet", sess.Username, err)
			JsonError(w, "Password change failed. Log in again with your current or your new password.", http.StatusInternalServerError)
			return
		}
		// The file may be under either password (the store itself may have
		// failed after the in-memory switch). Put the wallet back under the
		// old one; only when that is known to be on disk drop the pending
		// hash. Otherwise both hashes stay and the next login settles it.
		onDiskOld := true
		if wl.VerifyPassword(req.NewPassword) {
			if rbErr := wl.ChangePasswordInPlace(req.NewPassword, req.CurrentPassword); rbErr != nil {
				onDiskOld = false
				logger.GetLogger().Printf("change password for %q: wallet store failed (%v) and the rollback failed (%v); both passwords stay accepted until a login settles which one opens the wallet", sess.Username, err, rbErr)
			}
		}
		if onDiskOld {
			if aerr := Users.AbandonPendingPassword(sess.Username, newHash); aerr != nil {
				logger.GetLogger().Println("change password: abandoning the pending hash of", sess.Username, "not saved:", aerr)
			}
			JsonError(w, "Password change failed; no changes were applied", http.StatusInternalServerError)
			return
		}
		JsonError(w, "Password change failed. Log in again with your current or your new password.", http.StatusInternalServerError)
		return
	}
	if rotationStageHook != nil && rotationStageHook(stageWalletWritten) {
		return
	}

	if err := Users.CommitPendingPassword(sess.Username, newHash); err != nil {
		// The wallet is under the new password and the registry accepts it
		// as pending: the next login with it finishes the rotation.
		logger.GetLogger().Println("change password: final hash for", sess.Username, "not saved, the next login finishes it:", err)
	}

	// Whoever held a token or a trusted-device cookie of this account loses it;
	// this browser goes on under new ones.
	token, held, err := Sessions.Rotate(sess)
	if err != nil {
		logger.GetLogger().Println("change password: no new session token for", sess.Username, "- its sessions are ended:", err)
		Sessions.DeleteByUsername(sess.Username)
	} else if held {
		Sessions.SetCookie(w, token)
		if device {
			setDeviceCookie(w, sess.Username)
		}
	}

	JsonResponse(w, map[string]string{"success": "Password changed"})
}

// Test seams for AUD-M3, nil in production: rotationStageHook runs after each
// durable step of ChangePassword (true = stop there, as a crash would);
// loginBeforeLoadHook runs in Login between authentication and the wallet load.
const (
	stagePendingSaved  = "pending-saved"
	stageWalletWritten = "wallet-written"
)

var rotationStageHook func(stage string) (crash bool)
var loginBeforeLoadHook func(username string)
