package handlers

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/keyactions"
	"github.com/qwid-org/qwid-node/keyactions/dextrade"
	"github.com/qwid-org/qwid-node/logger"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/services/transactionServices"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

var NodeIP string
var DelegatedAccount int

type StatsResponse struct {
	Height              int64   `json:"height"`
	HeightMax           int64   `json:"heightMax"`
	TimeInterval        int64   `json:"timeInterval"`
	Transactions        int     `json:"transactions"`
	TransactionsPending int     `json:"transactionsPending"`
	Tps                 float32 `json:"tps"`
	Syncing             bool    `json:"syncing"`
	Difficulty          int32   `json:"difficulty"`
	PriceOracle         float32 `json:"priceOracle"`
	RandOracle          int64   `json:"randOracle"`
	NodeIP              string  `json:"nodeIP"`
	DelegatedAccount    int     `json:"delegatedAccount"`
	// Sync progress: how many blocks remain to the network height, the import
	// rate over the last two minutes, and the estimated seconds until synced
	// (-1 when no honest estimate exists - fresh window, stall or rewind).
	SyncRemaining    int64   `json:"syncRemaining"`
	SyncBlocksPerSec float64 `json:"syncBlocksPerSec"`
	SyncEtaSeconds   int64   `json:"syncEtaSeconds"`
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
	MultiSignNumber  uint8           `json:"multiSignNumber"`
	// Which addresses may co-sign. Without this the threshold alone is
	// unactionable: an owner whose transfer sits unapproved cannot tell
	// whether the address that signed is authorised at all.
	MultiSignAddresses []string `json:"multiSignAddresses,omitempty"`
	// PendingPolicy: an escrow or multisig policy waiting to take force
	// (stage 2C), with its maturity height.
	PendingPolicy *keyactions.PendingPolicy `json:"pendingPolicy,omitempty"`
	// Texts: the stage 2C notes the page shows, from keyactions' constants.
	Texts         map[string]string `json:"texts"`
	SentCount     int               `json:"sentCount"`
	ReceivedCount int               `json:"receivedCount"`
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
	Operator            string                `json:"operator,omitempty"`
	PendingOperator     string                `json:"pendingOperator,omitempty"`
	PendingOperatorFrom int64                 `json:"pendingOperatorFrom,omitempty"`
	OperatorNote        string                `json:"operatorNote,omitempty"`
}

// accountViewStat and accountViewVals cache the node's STAT and VALS replies
// for the account view one block interval (task 10 fix round 1; the page
// refreshes the account every 3 s).
var (
	accountViewStat = keyactions.NewReplyCache(keyactions.BlockInterval, func(r []byte) bool {
		var st statistics.Stats
		return common.Unmarshal(r, common.StatDBPrefix, &st) == nil
	})
	accountViewVals = keyactions.NewReplyCache(keyactions.BlockInterval, keyactions.ValidVALS)
)

// stakingDetailsOf reads the staker's positions (ACCS) with their locks as of
// the node's height (STAT) and the operators (VALS); a reply the node does
// not give leaves its part out.
func stakingDetailsOf(wl *wallet.Wallet) (details []StakingDetail, stake, rewards, locks float64, readErr error) {
	height := int64(0)
	var st statistics.Stats
	if err := common.Unmarshal(accountViewStat.Get(func() []byte { return clientrpc.Call(SignMessage(wl, []byte("STAT"))) }),
		common.StatDBPrefix, &st); err == nil {
		height = st.Height
	}
	ops, err := keyactions.ParseVALS(accountViewVals.Get(func() []byte { return clientrpc.Call(SignMessage(wl, []byte("VALS"))) }))
	if err != nil {
		ops = nil
	}
	accs := clientrpc.Call(SignMessage(wl, append([]byte("ACCS"), wl.MainAddress.GetBytes()...)))
	details = []StakingDetail{}
	positions, err := keyactions.ReadStakePositions(accs, wl.MainAddress.ByteValue, height, ops)
	if err != nil {
		return nil, 0, 0, 0, err
	}
	for _, p := range positions {
		stake += account.Int64toFloat64(p.Staked)
		rewards += account.Int64toFloat64(p.Rewards)
		locks += account.Int64toFloat64(p.Locked)
		details = append(details, StakingDetail{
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
			Operator:            p.Operator,
			PendingOperator:     p.PendingOperator,
			PendingOperatorFrom: p.PendingOperatorFrom,
			OperatorNote:        p.OperatorNote,
		})
	}
	return details, stake, rewards, locks, nil
}

type WalletInfoResponse struct {
	Loaded     bool   `json:"loaded"`
	Address    string `json:"address"`    // the text form, qwd2…
	AddressHex string `json:"addressHex"` // the same 20 bytes as hex
	PubKeyHex  string `json:"pubKeyHex"`
	SigName    string `json:"sigName"`
	SigName2   string `json:"sigName2"`
}

// walletReady checks if the wallet is loaded and the appropriate account
// (based on encryption pause state) is available.
func walletReady(wl *wallet.Wallet) bool {
	if wl == nil {
		return false
	}
	if !common.IsPaused() {
		return wl.Check()
	}
	return wl.Check2()
}

func GetStats(w http.ResponseWriter, r *http.Request) {
	// Open route: STAT needs no signature, so no wallet is involved.
	reply := clientrpc.Call(SignMessage(nil, []byte("STAT")))
	if bytes.Equal(reply, []byte("Timeout")) {
		jsonError(w, "Timeout", http.StatusGatewayTimeout)
		return
	}

	sm := statistics.GetStatsManager()
	st := sm.Stats
	err := common.Unmarshal(reply, common.StatDBPrefix, &st)
	if err != nil {
		jsonError(w, "Failed to unmarshal stats", http.StatusInternalServerError)
		return
	}

	remaining := st.HeightMax - st.Height
	if remaining < 0 {
		remaining = 0
	}
	rate, eta := syncEta.observe(time.Now(), st.Height, remaining)

	resp := StatsResponse{
		Height:              st.Height,
		HeightMax:           st.HeightMax,
		TimeInterval:        st.TimeInterval,
		Transactions:        st.Transactions,
		TransactionsPending: st.TransactionsPending,
		Tps:                 st.Tps,
		Syncing:             st.Syncing,
		Difficulty:          st.Difficulty,
		PriceOracle:         st.PriceOracle,
		RandOracle:          st.RandOracle,
		NodeIP:              NodeIP,
		DelegatedAccount:    DelegatedAccount,
		SyncRemaining:       remaining,
		SyncBlocksPerSec:    rate,
		SyncEtaSeconds:      eta,
	}
	jsonResponse(w, resp)
}

func GetWalletInfo(w http.ResponseWriter, r *http.Request) {
	wl := currentWallet()
	if !walletReady(wl) {
		jsonResponse(w, WalletInfoResponse{Loaded: false})
		return
	}

	resp := WalletInfoResponse{
		Loaded:     true,
		Address:    wl.MainAddress.Text(),
		AddressHex: wl.MainAddress.GetHex(),
		PubKeyHex:  common.HexPrefix(wl.Account1.PublicKey.GetHex(), 64),
		SigName:    wl.GetSigName(true),
		SigName2:   wl.GetSigName(false),
	}
	jsonResponse(w, resp)
}

type walletCredentials struct {
	WalletNumber int    `json:"walletNumber"`
	Password     string `json:"password"`
}

// The caller either publishes this wallet as a session or wipes it after use.
func unlockLocalWallet(w http.ResponseWriter, r *http.Request, req walletCredentials) *wallet.Wallet {
	if req.WalletNumber < 0 || req.WalletNumber > 255 {
		jsonError(w, "Wallet number should be between 0 and 255", http.StatusBadRequest)
		return nil
	}

	if refuseIfAnotherSession(w, r) {
		return nil
	}
	// Throttle load attempts to defeat a localhost password brute-force
	// (QWID-2026-28); past the cap attempts are delayed, not refused (S8-03).
	if !loadWalletGate(r.Context(), time.Now()) {
		jsonError(w, "Wallet-load attempt cancelled", http.StatusTooManyRequests)
		return nil
	}

	sigName, sigName2, err := SetCurrentEncryptions()
	if err != nil {
		if r := oqs.KnownAnswerRefusal(); r != nil {
			jsonError(w, r.Error(), http.StatusServiceUnavailable)
			return nil
		}
		jsonError(w, "Error retrieving encryption", http.StatusInternalServerError)
		return nil
	}

	loadedWallet, err := wallet.LoadJSON(uint8(req.WalletNumber), req.Password, sigName, sigName2)
	if err != nil {
		if errors.Is(err, wallet.ErrWalletMissingKey) {
			// Stage 2B: an address is the identity of two keys, and this
			// file holds one. Completing it changes the address, so it is
			// the operator's explicit step, with the node stopped.
			jsonError(w, fmt.Sprintf("Failed to load wallet: %v. Run `go run ./cmd/resetWallet complete %d` "+
				"(it derives the missing key from the recovery phrase, or generates one after a typed confirmation), then load it again.",
				err, req.WalletNumber), http.StatusConflict)
			return nil
		}
		jsonError(w, fmt.Sprintf("Failed to load wallet: %v", err), http.StatusBadRequest)
		return nil
	}

	loadWalletThrottleReset() // correct password: clear the brute-force counter
	TestAndSetEncryption()
	return loadedWallet
}

func LoadWallet(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		jsonError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req walletCredentials
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	loadedWallet := unlockLocalWallet(w, r, req)
	if loadedWallet == nil {
		return
	}
	// Publish the wallet with its session and wipe the one it replaces, after
	// any request using that one finishes (AUD-H4, WH-M9).
	if !publishWallet(w, r, loadedWallet) { // WH-C3: authenticate this browser session
		return
	}
	wl := loadedWallet

	warnings := []string{}
	if wl.GetSigName(true) != common.SigName() {
		warnings = append(warnings, "Primary encryption has changed. You may need to update wallet.")
	}
	if wl.GetSigName(false) != common.SigName2() {
		warnings = append(warnings, "Secondary encryption has changed. You may need to update wallet.")
	}

	resp := map[string]interface{}{
		"success":    true,
		"address":    wl.MainAddress.Text(),
		"addressHex": wl.MainAddress.GetHex(),
		"warnings":   warnings,
	}
	// Once: the load that moved a file from before identity addresses says
	// so, with the path of the copy kept of the file.
	if m := wl.AddressMigration(); m != nil {
		resp["migrationNotice"] = m.Notice()
	}
	jsonResponse(w, resp)
}

func CreateWallet(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		jsonError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		WalletNumber int    `json:"walletNumber"`
		Password     string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	if refuseIfAnotherSession(w, r) {
		return
	}
	if req.WalletNumber < 0 || req.WalletNumber > 255 {
		jsonError(w, "Wallet number should be between 0 and 255", http.StatusBadRequest)
		return
	}
	// Enforce the documented password minimum on wallet creation (QWID-2026-30);
	// this endpoint previously accepted any non-empty password.
	if err := wallet.ValidatePasswordStrength(req.Password); err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}

	// Refuse to overwrite an existing wallet, unconditionally (QWID-2026-28).
	// This endpoint is reachable without a session, and a wallet file holds
	// keys that may control staked funds — for a phrase-less wallet the old
	// keys are unrecoverable the moment the new file lands. The CLI generator
	// demands a typed confirmation naming the wallet number before overwriting;
	// an HTTP endpoint has no operator at the keyboard, so the only safe answer
	// is no. Deleting the file manually is the explicit operator action that
	// re-enables creation under this number.
	home, herr := os.UserHomeDir()
	if herr == nil {
		existing := filepath.Join(home, common.DefaultWalletHomePath+strconv.Itoa(req.WalletNumber),
			fmt.Sprintf("wallet%d.json", req.WalletNumber))
		if _, serr := os.Stat(existing); serr == nil {
			jsonError(w, fmt.Sprintf("wallet %d already exists; refusing to overwrite it — remove the file manually if you really mean to", req.WalletNumber), http.StatusConflict)
			return
		}
	}

	sigName, sigName2, err := SetCurrentEncryptions()
	if err != nil {
		jsonError(w, "Error retrieving encryption", http.StatusInternalServerError)
		return
	}

	wl := wallet.EmptyWallet(uint8(req.WalletNumber), sigName, sigName2)
	wl.SetPassword(req.Password)
	wl.Iv = wallet.GenerateNewIv()

	// Both keys, whatever is paused: the address is the identity of the two
	// (stage 2B, common.IdentityAddress), and either opens the account. The
	// spare key is required even though its scheme is paused: paused means
	// "held in reserve", and a wallet without it cannot sign once the primary
	// is paused.
	if err := wl.EnableFileRecovery(); err != nil {
		jsonError(w, "Failed to create wallet recovery material", http.StatusInternalServerError)
		return
	}
	if err := wl.GenerateIdentityAccounts(); err != nil {
		jsonError(w, fmt.Sprintf("Failed to generate the wallet's keys: %v", err), http.StatusInternalServerError)
		return
	}

	err = os.MkdirAll(wl.HomePath, 0700) // CW-H3: owner-only; matches StoreJSON's 0700 (MkdirAll won't chmod an existing dir)
	if err != nil {
		wl.Wipe()
		jsonError(w, fmt.Sprintf("Failed to create wallet directory: %v", err), http.StatusInternalServerError)
		return
	}

	err = wl.StoreNewJSON()
	if err != nil {
		wl.Wipe()
		jsonError(w, fmt.Sprintf("Failed to store wallet: %v", err), http.StatusInternalServerError)
		return
	}

	TestAndSetEncryption()
	// Publish the wallet with its session and wipe the one it replaces (AUD-H4).
	if !publishWallet(w, r, &wl) { // WH-C3: authenticate this browser session
		return
	}

	// Be explicit that this wallet has NO recovery phrase. The phrase must never
	// cross HTTP (design decision 3), so a wallet created here is generated with
	// random keys and its encrypted file is the ONLY thing that can ever restore
	// it. Saying nothing would leave the user with the impression the README
	// gives for the CLI/GUI flows — that they hold a 24-word backup — which they
	// do not.
	jsonResponse(w, map[string]interface{}{
		"success":    true,
		"address":    wl.MainAddress.Text(),
		"addressHex": wl.MainAddress.GetHex(),
		"mnemonic":   false,
		"warning": "This wallet has NO 24-word recovery phrase. The recovery phrase is never sent over HTTP, " +
			"so wallets created in the Web UI cannot have one. Back up the encrypted wallet file " +
			"(" + filepath.Join(wl.HomePath, "wallet"+strconv.Itoa(int(wl.WalletNumber))+".json") + ") " +
			"together with its password — it is the only way to restore this wallet. " +
			"For a wallet backed by a recovery phrase, create it with `go run cmd/generateNewWallet/main.go` or the Qt GUI.",
	})
}

func ChangePassword(w http.ResponseWriter, r *http.Request) {
	wl := currentWallet()
	if r.Method != "POST" {
		jsonError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if !walletReady(wl) {
		jsonError(w, "Load wallet first", http.StatusBadRequest)
		return
	}

	var req struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	// Enforce the documented minimum (8) at the HTTP boundary for a clear error
	// (QWID-2026-30); ChangePassword also enforces it internally.
	if err := wallet.ValidatePasswordStrength(req.NewPassword); err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}

	if err := wl.ChangePassword(req.CurrentPassword, req.NewPassword); err != nil {
		jsonError(w, fmt.Sprintf("Password change failed: %v", err), http.StatusBadRequest)
		return
	}

	jsonResponse(w, map[string]string{"success": "Password changed"})
}

// GetMnemonic is permanently disabled. The recovery phrase derives every key of
// the wallet, so it must never cross the network: even on localhost it would end
// up in browser history, caches and any proxy in between. Use the CLI
// (cmd/generateNewWallet) or the Qt GUI, which keep it on the machine.
// The route stays registered so clients get this explanation instead of a 404.
func GetMnemonic(w http.ResponseWriter, r *http.Request) {
	jsonError(w, "The recovery phrase is available only locally, in the CLI wallet generator "+
		"or the Qt GUI. It is never served over HTTP.", http.StatusForbidden)
}

func GetAccount(w http.ResponseWriter, r *http.Request) {
	wl := currentWallet()
	if !walletReady(wl) {
		jsonError(w, "Load wallet first", http.StatusBadRequest)
		return
	}
	if !chainTagReady(w) {
		return
	}

	inb := append([]byte("ACCT"), wl.MainAddress.GetBytes()...)
	re := clientrpc.Call(SignMessage(wl, inb))
	if bytes.Equal(re, []byte("Timeout")) {
		jsonError(w, "Timeout", http.StatusGatewayTimeout)
		return
	}

	var acc account.Account
	if err := acc.ReadReply(re); err != nil {
		jsonError(w, "Cannot read the account: "+err.Error(), http.StatusInternalServerError)
		return
	}

	conf := acc.GetBalanceConfirmedFloat()
	// One ACCS call returns the stake across all delegated accounts at once.
	stakingDetails, stake, rewards, locks, err := stakingDetailsOf(wl)
	if err != nil {
		jsonError(w, "Invalid staking positions: "+err.Error(), http.StatusBadGateway)
		return
	}

	signers := make([]string, 0, len(acc.MultiSignAddresses))
	for _, a := range acc.MultiSignAddresses {
		addr := common.Address{}
		if err := addr.Init(a[:]); err == nil {
			signers = append(signers, addr.Text())
		}
	}

	resp := AccountResponse{
		Address:            wl.MainAddress.Text(),
		AddressHex:         wl.MainAddress.GetHex(),
		Balance:            conf,
		StakedAmount:       stake,
		LockedAmount:       locks,
		RewardsAmount:      rewards,
		TotalHoldings:      conf + stake + rewards,
		StakingPositions:   stakingDetails,
		EscrowDelay:        acc.TransactionDelay,
		MultiSignNumber:    acc.MultiSignNumber,
		MultiSignAddresses: signers,
		PendingPolicy:      keyactions.PendingPolicyOf(acc),
		Texts:              keyactions.UITexts(),
		SentCount:          int(acc.SentCount),
		ReceivedCount:      int(acc.ReceivedCount),
	}
	jsonResponse(w, resp)
}

// recipientFromInput reads the recipient of the send form: an address, or a
// delegated account's number. 0 with contract data is a deployment, whose
// recipient is the empty address; the page's "Review deployment" fills it in.
func recipientFromInput(text string, contractData bool) (common.Address, error) {
	if len(text) >= 20 {
		a, err := addressFromInput(text)
		if err != nil {
			return a, fmt.Errorf("Recipient: %w", err)
		}
		return a, nil
	}
	i, err := strconv.Atoi(text)
	if err == nil && i == 0 && contractData {
		return common.EmptyAddress(), nil
	}
	if err != nil || i < 1 || i > 255 {
		return common.Address{}, errors.New("Invalid delegated account number")
	}
	return common.GetDelegatedAccountAddress(int16(i)), nil
}

func SendTransaction(w http.ResponseWriter, r *http.Request) {
	wl := currentWallet()
	if r.Method != "POST" {
		jsonError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if !walletReady(wl) {
		jsonError(w, "Load wallet first", http.StatusBadRequest)
		return
	}
	if !chainTagReady(w) {
		return
	}

	var req struct {
		GasPrice                   string             `json:"gasPrice"`
		Quote                      bool               `json:"quote"`
		Recipient                  string             `json:"recipient"`
		Amount                     common.DecimalText `json:"amount"`
		LockedAmount               common.DecimalText `json:"lockedAmount"`
		ReleasePerBlock            common.DecimalText `json:"releasePerBlock"`
		DelegatedAccountForLocking string             `json:"delegatedAccountForLocking"`
		MultiSigTxHash             string             `json:"multiSigTxHash"`
		SmartContractData          string             `json:"smartContractData"`
		Gas                        int64              `json:"gas"` // of a contract transaction: what its quote showed
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	price, ok := requestGasPrice(w, req.GasPrice)
	if !ok {
		return
	}

	ar, err := recipientFromInput(req.Recipient, req.SmartContractData != "")
	if err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}

	// Validate and convert amounts: exact, from the typed text (R2-WEB-04).
	am, err := common.ParseUnits(string(req.Amount), common.Decimals)
	if err != nil {
		jsonError(w, "Amount: "+err.Error(), http.StatusBadRequest)
		return
	}
	lam, err := req.LockedAmount.Units(common.Decimals)
	if err != nil {
		jsonError(w, "LockedAmount: "+err.Error(), http.StatusBadRequest)
		return
	}
	if lam > am {
		jsonError(w, "Locked amount cannot be larger than amount", http.StatusBadRequest)
		return
	}
	rlam, err := req.ReleasePerBlock.Units(common.Decimals)
	if err != nil {
		jsonError(w, "ReleasePerBlock: "+err.Error(), http.StatusBadRequest)
		return
	}
	if rlam > lam {
		jsonError(w, "Release per block cannot be larger than locked amount", http.StatusBadRequest)
		return
	}

	if req.MultiSigTxHash != "" {
		if err := keyactions.ApprovalRefusal(ar, lam); err != nil {
			jsonError(w, "Multisig: "+err.Error(), http.StatusBadRequest)
			return
		}
	}
	// Reject regular transfers to delegated accounts — use staking operations instead
	if n, err := account.IntDelegatedAccountFromAddress(ar); err == nil && n > 0 {
		isStakingOp := lam > 0 || len(req.SmartContractData) > 0
		if !isStakingOp {
			jsonError(w, "Cannot send regular transfer to delegated account. Use staking operations instead.", http.StatusBadRequest)
			return
		}
	}
	// Stage 2C: a lock releases in full within MaxLockBlocks.
	if err := transactionsDefinition.LockScheduleRefusal(lam, rlam); err != nil {
		jsonError(w, "Lock: "+err.Error(), http.StatusBadRequest)
		return
	}

	// Parse delegated account for locking
	lar := common.Address{}
	if req.DelegatedAccountForLocking == "" {
		req.DelegatedAccountForLocking = "1"
	}
	if len(req.DelegatedAccountForLocking) < 20 {
		i, err := strconv.Atoi(req.DelegatedAccountForLocking)
		if err != nil || i > 255 {
			jsonError(w, "Invalid delegated account for locking", http.StatusBadRequest)
			return
		}
		lar = common.GetDelegatedAccountAddress(int16(i))
	} else {
		var err error
		if lar, err = addressFromInput(req.DelegatedAccountForLocking); err != nil {
			jsonError(w, "Delegated account for locking: a number, or "+err.Error(), http.StatusBadRequest)
			return
		}
	}

	// Parse multi-sig hash if provided
	hashms := common.Hash{}
	if req.MultiSigTxHash != "" {
		har, err := hex.DecodeString(req.MultiSigTxHash)
		if err != nil {
			jsonError(w, "Invalid multi-sig hash hex", http.StatusBadRequest)
			return
		}
		if len(har) != common.HashLength {
			jsonError(w, "Hash should be 32 bytes (64 hex characters)", http.StatusBadRequest)
			return
		}
		hashms.Set(har)
	}

	// Parse smart contract data if provided
	scData := []byte{}
	if len(req.SmartContractData) > 0 {
		var err error
		scData, err = hex.DecodeString(req.SmartContractData)
		if err != nil {
			jsonError(w, "Invalid smart contract data: expected hexadecimal bytes", http.StatusBadRequest)
			return
		}
	}

	// The key that signs is the live scheme's. A key travels only in a
	// registration (KEYS-09), sent with "Register key" (RegisterKey): a
	// transfer carries none.
	SetCurrentEncryptions()
	signPrimary := !common.IsPaused()
	pk := common.PubKey{}

	// Build transaction
	txd := transactionsDefinition.TxData{
		Recipient:                  ar,
		Amount:                     am,
		OptData:                    scData,
		Pubkey:                     pk,
		LockedAmount:               lam,
		ReleasePerBlock:            rlam,
		DelegatedAccountForLocking: lar,
	}

	par := transactionsDefinition.TxParam{
		ChainID:     common.GetChainID(),
		Sender:      wl.MainAddress,
		SendingTime: common.GetCurrentTimeStampInSecond(),
		Nonce:       common.RandomNonce(),
	}
	if req.MultiSigTxHash != "" {
		par.MultiSignTx = hashms
	}

	tx := transactionsDefinition.Transaction{
		TxData:    txd,
		TxParam:   par,
		Hash:      common.Hash{},
		Signature: common.Signature{},
		Height:    0,
		GasPrice:  price,
		GasUsage:  0,
	}

	if refusal := sendRefusal(wl, &tx, signPrimary); refusal != "" {
		jsonError(w, refusal, http.StatusBadRequest)
		return
	}

	// Get current height from stats
	reply := clientrpc.Call(SignMessage(wl, []byte("STAT")))
	sm := statistics.GetStatsManager()
	st := sm.Stats
	if err := common.Unmarshal(reply, common.StatDBPrefix, &st); err != nil {
		jsonError(w, "Failed to get network stats", http.StatusInternalServerError)
		return
	}

	tx.GasUsage = tx.GasUsageEstimate()
	tx.Height = st.Height
	// An escrow or multisig sender pays for the pool slot (F-POOL-01).
	acct := clientrpc.Call(SignMessage(wl, append([]byte("ACCT"), tx.TxParam.Sender.GetBytes()...)))
	if err := transactionsDefinition.ApplyHoldFeeFromAccount(&tx, acct); err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}
	isContract := runsContract(tx, acct)
	var note string
	if isContract {
		if req.Gas != 0 {
			err = acceptedGas(&tx, req.Gas)
		} else {
			note, err = setContractGas(&tx, trySimulate(func() []byte { return clientrpc.Call(SignMessage(wl, simulateRequest(tx))) }))
			if err != nil && req.Quote {
				note, err = failingNote(err), nil
			}
		}
		if err != nil {
			jsonError(w, err.Error(), http.StatusUnprocessableEntity)
			return
		}
	}

	if err := tx.CalcHashAndSet(); err != nil {
		jsonError(w, fmt.Sprintf("Failed to calculate hash: %v", err), http.StatusInternalServerError)
		return
	}

	if req.Quote {
		quote := keyactions.Quote(tx)
		if isContract {
			quote["contractGas"] = true
			if note != "" {
				quote["note"] = note
			}
		}
		jsonResponse(w, quote)
		return
	}
	if err := tx.SignTx(wl, signPrimary); err != nil {
		jsonError(w, fmt.Sprintf("Failed to sign transaction: %v", err), http.StatusInternalServerError)
		return
	}

	msg, err := transactionServices.GenerateTransactionMsg([]transactionsDefinition.Transaction{tx}, []byte("tx"), [2]byte{'T', 'T'})
	if err != nil {
		jsonError(w, fmt.Sprintf("Failed to generate message: %v", err), http.StatusInternalServerError)
		return
	}

	tmm := msg.GetBytes()
	if err := clientrpc.SubmitTransaction(SignMessage(wl, append([]byte("TRAN"), tmm...))); err != nil {
		submitFailed(w, err)
		return
	}

	jsonResponse(w, map[string]string{
		"success": "true",
		"txHash":  tx.Hash.GetHex(),
		"message": "Transaction sent successfully",
	})
}

// What the user reads before and after a removal only this node performs
// (S6): the node drops the transaction from its own pool and bans its hash
// here; it cannot take it back from the nodes it was already relayed to.
const (
	localRemovalWarning = "This removes the transaction from this node only. It was already relayed: another node may still include it in a block. " +
		"Do not send the payment again until the transaction can no longer be included (about a day), or you may pay twice. Remove it from this node?"
	localRemovalDone = "Removed from this node only. Another node may still include it in a block: check its status before you send it again."
)

func CancelTransaction(w http.ResponseWriter, r *http.Request) {
	wl := currentWallet()
	if r.Method != "POST" {
		jsonError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if !walletReady(wl) {
		jsonError(w, "Load wallet first", http.StatusBadRequest)
		return
	}
	if !chainTagReady(w) {
		return
	}

	var req struct {
		GasPrice     string `json:"gasPrice"`
		Quote        bool   `json:"quote"`
		ConfirmLocal bool   `json:"confirmLocal"`
		TxHash       string `json:"txHash"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	price, ok := requestGasPrice(w, req.GasPrice)
	if !ok {
		return
	}

	tmm, err := hex.DecodeString(req.TxHash)
	if err != nil || len(tmm) != common.HashLength {
		jsonError(w, "Invalid transaction hash", http.StatusBadRequest)
		return
	}

	// Audit 2026-12-15 S6: where the transaction is decides what "cancel"
	// means, and it is read before anything changes. A quote used to run
	// the node's CNCL first, which removes a pooled transaction from this
	// node at once - and only from this node.
	location, err := common.DETSLocation(clientrpc.Call(SignMessage(wl, append([]byte("DETS"), tmm...))))
	if err != nil {
		jsonError(w, "The node did not say where this transaction is - nothing was changed. Try again.", http.StatusBadGateway)
		return
	}
	// A held transfer is in a block and in the escrow pool, which the node
	// reports as confirmed_db+escrow; memory_escrow is the pool alone.
	escrow := location == "memory_escrow" || location == "confirmed_db+escrow"
	switch {
	case escrow:
		// A cancellation transaction, built below; a quote of it sends nothing.
	case location == "memory_main" || location == "pool_db":
		if req.Quote || !req.ConfirmLocal {
			code := http.StatusOK
			if !req.Quote {
				code = http.StatusConflict
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(code)
			json.NewEncoder(w).Encode(map[string]any{"localOnly": true, "warning": localRemovalWarning})
			return
		}
	default:
		if req.Quote {
			state := location
			if state == "" {
				state = "not known to this node"
			}
			jsonError(w, "This transaction is not waiting in this node's pool ("+state+"): there is nothing to cancel.", http.StatusConflict)
			return
		}
	}

	if !escrow || !req.Quote {
		// Name the account the cancellation is for. Without it the node checks
		// ownership against the wallet it mines with, so any other wallet was told
		// "you are not the owner" about its own transaction.
		cancel := append([]byte("CNCL"), wl.MainAddress.GetBytes()...)
		reply := clientrpc.Call(SignMessage(wl, append(cancel, tmm...)))
		if string(reply) == "transaction cancelled locally" {
			jsonResponse(w, map[string]string{"message": localRemovalDone})
			return
		}
		if string(reply) != "escrow cancellation transaction required" {
			jsonResponse(w, map[string]string{"message": string(reply)})
			return
		}
	}

	var target common.Hash
	target.Set(tmm)
	statsReply := clientrpc.Call(SignMessage(wl, []byte("STAT")))
	stats := statistics.GetStatsManager().Stats
	if err := common.Unmarshal(statsReply, common.StatDBPrefix, &stats); err != nil {
		jsonError(w, "Failed to get network stats", http.StatusInternalServerError)
		return
	}
	tx, err := keyactions.EscrowCancel(wl.MainAddress, target, stats.Height, price)
	if err != nil {
		jsonError(w, fmt.Sprintf("Failed to build the cancellation: %v", err), http.StatusInternalServerError)
		return
	}
	// Refresh the scheme state from the node before choosing which key signs.
	// This process caches it, and a signature-scheme pause or replacement happens
	// on the chain, not here: without the refresh the UI keeps signing with a
	// scheme the node has since paused, and every such transaction is rejected.
	SetCurrentEncryptions()
	primary := !common.IsPaused()
	if req.Quote {
		jsonResponse(w, keyactions.Quote(tx))
		return
	}
	if err := tx.SignTx(wl, primary); err != nil {
		jsonError(w, fmt.Sprintf("Failed to sign cancellation: %v", err), http.StatusInternalServerError)
		return
	}
	msg, err := transactionServices.GenerateTransactionMsg([]transactionsDefinition.Transaction{tx}, []byte("tx"), [2]byte{'T', 'T'})
	if err != nil {
		jsonError(w, fmt.Sprintf("Failed to generate cancellation message: %v", err), http.StatusInternalServerError)
		return
	}
	if err := clientrpc.SubmitTransaction(SignMessage(wl, append([]byte("TRAN"), msg.GetBytes()...))); err != nil {
		submitFailed(w, err)
		return
	}

	jsonResponse(w, map[string]string{
		"success": "true",
		"txHash":  tx.Hash.GetHex(),
		"message": "Escrow cancellation transaction sent",
	})
}

func Stake(w http.ResponseWriter, r *http.Request) {
	jsonResponse(w, map[string]string{"status": "use /api/staking/execute"})
}

func Unstake(w http.ResponseWriter, r *http.Request) {
	jsonResponse(w, map[string]string{"status": "use /api/staking/execute"})
}

func ClaimRewards(w http.ResponseWriter, r *http.Request) {
	jsonResponse(w, map[string]string{"status": "use /api/staking/execute"})
}

func ExecuteStaking(w http.ResponseWriter, r *http.Request) {
	wl := currentWallet()
	if r.Method != "POST" {
		jsonError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if !walletReady(wl) {
		jsonError(w, "Load wallet first", http.StatusBadRequest)
		return
	}
	if !chainTagReady(w) {
		return
	}

	var req struct {
		GasPrice         string             `json:"gasPrice"`
		Quote            bool               `json:"quote"`
		Action           string             `json:"action"` // stake, unstake, withdraw
		DelegatedAccount string             `json:"delegatedAccount"`
		Amount           common.DecimalText `json:"amount"`
		IntendOperator   bool               `json:"intendOperator"`
		TargetOperator   string             `json:"targetOperator"` // Address to stake FOR (optional)
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	price, ok := requestGasPrice(w, req.GasPrice)
	if !ok {
		return
	}

	// The operation is req.Action's, whatever form names the account (W1).
	ar, err := keyactions.StakingRecipient(req.DelegatedAccount, req.Action == "withdraw")
	if err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}

	// Validate and convert amount: exact, from the typed text (R2-WEB-04).
	am, err := common.ParseUnits(string(req.Amount), common.Decimals)
	if err != nil {
		jsonError(w, "Amount: "+err.Error(), http.StatusBadRequest)
		return
	}
	if am <= 0 {
		jsonError(w, "Amount must be greater than 0", http.StatusBadRequest)
		return
	}

	// Check minimum staking
	// An operator stake may go down to the attester minimum; the node
	// refuses it unless the chain has attestations on.
	if minStake := common.WalletStakeMinimum(req.IntendOperator); req.Action == "stake" && am < minStake {
		jsonError(w, fmt.Sprintf("Minimum staking amount is %f", float64(minStake)/1e8), http.StatusBadRequest)
		return
	}

	// Negate amount for unstake/withdraw
	if req.Action == "unstake" || req.Action == "withdraw" {
		am *= -1
	}

	// Operator flag
	optData := []byte{}
	if req.IntendOperator {
		optData = []byte{1}
	}

	// The key that signs is the live scheme's.
	SetCurrentEncryptions()
	signPrimary := !common.IsPaused()

	// A key travels only in a registration (KEYS-09), sent with "Register
	// key": a stake carries none.
	pk := common.PubKey{}

	// Build transaction
	var recipient common.Address
	var lockedAmount int64 = 0
	var releasePerBlock int64 = 0
	var delegatedAccountForLocking common.Address

	if req.TargetOperator != "" && req.Action == "stake" {
		// Staking FOR another node - use locked staking path
		target, err := addressFromInput(req.TargetOperator)
		if err != nil {
			jsonError(w, "Target operator: "+err.Error(), http.StatusBadRequest)
			return
		}
		targetBytes := target.GetBytes()
		recipient = common.Address{}
		if err := recipient.Init(append([]byte{1}, targetBytes...)); err != nil {
			jsonError(w, "Failed to init target operator address", http.StatusBadRequest)
			return
		}
		// Use locked staking with immediate release (all released in 1 block)
		lockedAmount = am
		releasePerBlock = am
		delegatedAccountForLocking = ar // The delegated account
	} else {
		recipient = ar
		delegatedAccountForLocking = common.GetDelegatedAccountAddress(1)
	}

	txd := transactionsDefinition.TxData{
		Recipient:                  recipient,
		Amount:                     am,
		OptData:                    optData,
		Pubkey:                     pk,
		LockedAmount:               lockedAmount,
		ReleasePerBlock:            releasePerBlock,
		DelegatedAccountForLocking: delegatedAccountForLocking,
	}

	par := transactionsDefinition.TxParam{
		ChainID:     common.GetChainID(),
		Sender:      wl.MainAddress,
		SendingTime: common.GetCurrentTimeStampInSecond(),
		Nonce:       common.RandomNonce(),
	}

	tx := transactionsDefinition.Transaction{
		TxData:    txd,
		TxParam:   par,
		Hash:      common.Hash{},
		Signature: common.Signature{},
		Height:    0,
		GasPrice:  price,
		GasUsage:  0,
	}

	// Get current height
	reply := clientrpc.Call(SignMessage(wl, []byte("STAT")))
	sm := statistics.GetStatsManager()
	st := sm.Stats
	if err := common.Unmarshal(reply, common.StatDBPrefix, &st); err != nil {
		jsonError(w, "Failed to get network stats", http.StatusInternalServerError)
		return
	}

	tx.GasUsage = tx.GasUsageEstimate()
	tx.Height = st.Height

	if err := tx.CalcHashAndSet(); err != nil {
		jsonError(w, fmt.Sprintf("Failed to calculate hash: %v", err), http.StatusInternalServerError)
		return
	}

	if req.Quote {
		jsonResponse(w, keyactions.Quote(tx))
		return
	}
	if err := tx.SignTx(wl, signPrimary); err != nil {
		jsonError(w, fmt.Sprintf("Failed to sign transaction: %v", err), http.StatusInternalServerError)
		return
	}

	msg, err := transactionServices.GenerateTransactionMsg([]transactionsDefinition.Transaction{tx}, []byte("tx"), [2]byte{'T', 'T'})
	if err != nil {
		jsonError(w, fmt.Sprintf("Failed to generate message: %v", err), http.StatusInternalServerError)
		return
	}

	tmm := msg.GetBytes()
	if err := clientrpc.SubmitTransaction(SignMessage(wl, append([]byte("TRAN"), tmm...))); err != nil {
		submitFailed(w, err)
		return
	}

	jsonResponse(w, map[string]string{
		"success": "true",
		"txHash":  tx.Hash.GetHex(),
		"message": "Staking transaction sent successfully",
	})
}

func GetPendingTransactions(w http.ResponseWriter, r *http.Request) {
	wl := currentWallet()
	if !walletReady(wl) {
		jsonError(w, "Load wallet first", http.StatusBadRequest)
		return
	}
	if !chainTagReady(w) {
		return
	}
	// Ask for THIS wallet's pending transactions. The pools hold the whole
	// network's traffic, so an unnamed request answered with a list the wallet
	// could not attribute to itself.
	reply := clientrpc.Call(SignMessage(wl, append([]byte("PEND"), wl.MainAddress.GetBytes()...)))
	if bytes.Equal(reply, []byte("Timeout")) {
		jsonError(w, "Timeout", http.StatusGatewayTimeout)
		return
	}

	// Parse the response - it contains transaction data
	transactions := []pendingView{}

	if len(reply) > 0 {
		if !json.Valid(reply) {
			// Return raw data if not JSON
			jsonResponse(w, map[string]interface{}{
				"raw":   hex.EncodeToString(reply),
				"count": 0,
			})
			return
		}
		var txList []pendingView
		if err := json.Unmarshal(reply, &txList); err != nil {
			jsonError(w, "The node sent an invalid pending list", http.StatusBadGateway)
			return
		}
		for i := range txList {
			if !txList[i].canonical() {
				jsonError(w, "The node sent an invalid pending list", http.StatusBadGateway)
				return
			}
		}
		if txList != nil {
			transactions = txList
		}
	}

	jsonResponse(w, map[string]interface{}{
		"transactions": transactions,
		"count":        len(transactions),
	})
}

func GetHistory(w http.ResponseWriter, r *http.Request) {
	wl := currentWallet()
	if !walletReady(wl) {
		jsonError(w, "Load wallet first", http.StatusBadRequest)
		return
	}
	if !chainTagReady(w) {
		return
	}

	// Get account to fetch transaction hashes
	inb := append([]byte("ACCT"), wl.MainAddress.GetBytes()...)
	re := clientrpc.Call(SignMessage(wl, inb))
	if bytes.Equal(re, []byte("Timeout")) {
		jsonError(w, "Timeout", http.StatusGatewayTimeout)
		return
	}

	var acc account.Account
	if err := acc.ReadReply(re); err != nil {
		jsonError(w, "Cannot read the account: "+err.Error(), http.StatusInternalServerError)
		return
	}

	transactions := []map[string]interface{}{}

	// Fetch sent transactions (limit to last 50)
	sentHashes := acc.TransactionsSender
	if len(sentHashes) > 50 {
		sentHashes = sentHashes[len(sentHashes)-50:]
	}
	for i := len(sentHashes) - 1; i >= 0; i-- {
		h := sentHashes[i]
		reply := clientrpc.Call(SignMessage(wl, append([]byte("DETS"), h.GetBytes()...)))
		if len(reply) > 3 && string(reply[:2]) == "TX" {
			locLen := int(reply[2])
			if len(reply) > 3+locLen {
				tx := transactionsDefinition.Transaction{}
				tx, _, err := tx.GetFromBytes(reply[3+locLen:])
				if err == nil {
					transactions = append(transactions, map[string]interface{}{
						"type":         "sent",
						"hash":         tx.Hash.GetHex(),
						"recipient":    tx.TxData.Recipient.Text(),
						"recipientHex": tx.TxData.Recipient.GetHex(),
						"amount":       account.Int64toFloat64(tx.TxData.Amount),
						"height":       tx.Height,
						"time":         tx.TxParam.SendingTime,
						// DETS already reports where the transaction lives; the
						// history discarded it and listed everything alike, so a
						// transfer still sitting in escrow looked settled.
						"location": knownLocation(reply[3 : 3+locLen]),
					})
				}
			}
		}
	}

	// Fetch received transactions (limit to last 50)
	recvHashes := acc.TransactionsRecipient
	if len(recvHashes) > 50 {
		recvHashes = recvHashes[len(recvHashes)-50:]
	}
	for i := len(recvHashes) - 1; i >= 0; i-- {
		h := recvHashes[i]
		reply := clientrpc.Call(SignMessage(wl, append([]byte("DETS"), h.GetBytes()...)))
		if len(reply) > 3 && string(reply[:2]) == "TX" {
			locLen := int(reply[2])
			if len(reply) > 3+locLen {
				tx := transactionsDefinition.Transaction{}
				tx, _, err := tx.GetFromBytes(reply[3+locLen:])
				if err == nil {
					transactions = append(transactions, map[string]interface{}{
						"type":      "received",
						"hash":      tx.Hash.GetHex(),
						"sender":    tx.TxParam.Sender.Text(),
						"senderHex": tx.TxParam.Sender.GetHex(),
						"amount":    account.Int64toFloat64(tx.TxData.Amount),
						"height":    tx.Height,
						"time":      tx.TxParam.SendingTime,
						"location":  knownLocation(reply[3 : 3+locLen]),
					})
				}
			}
		}
	}

	var before int64
	if raw := r.URL.Query().Get("before"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 0 {
			jsonError(w, "Invalid history cursor", http.StatusBadRequest)
			return
		}
		before = n
	}
	history, next, err := keyactions.StakingHistoryPage(wl.MainAddress.ByteValue, before, func(req []byte) []byte { return clientrpc.Call(SignMessage(wl, req)) })
	if err != nil {
		jsonError(w, "Invalid staking history: "+err.Error(), http.StatusBadGateway)
		return
	}
	jsonResponse(w, map[string]interface{}{
		"transactions": transactions,
		"history":      history, "next": strconv.FormatInt(next, 10),
		"address":    wl.MainAddress.Text(),
		"addressHex": wl.MainAddress.GetHex(),
	})
}

func GetDetails(w http.ResponseWriter, r *http.Request) {
	wl := currentWallet()
	hash := r.URL.Query().Get("hash")
	if hash == "" {
		jsonError(w, "Hash parameter required", http.StatusBadRequest)
		return
	}

	var b []byte
	var err error
	if len(hash) < 16 {
		height, err := strconv.Atoi(hash)
		if err != nil {
			jsonError(w, "Invalid height format", http.StatusBadRequest)
			return
		}
		b = common.GetByteInt64(int64(height))
	} else if a, aerr := common.ParseAddressAny(hash); aerr == nil {
		// A search box: the text form, 0x and bare hex all find the account.
		b = a[:]
	} else if t := strings.TrimSpace(hash); strings.HasPrefix(strings.ToLower(t), "qwd") {
		jsonError(w, "Address: "+aerr.Error(), http.StatusBadRequest)
		return
	} else {
		b, err = hex.DecodeString(t)
		if err != nil {
			jsonError(w, "Invalid hash format", http.StatusBadRequest)
			return
		}
	}

	reply := clientrpc.Call(SignMessage(wl, append([]byte("DETS"), b...)))
	if len(reply) <= 2 {
		jsonError(w, "Not found", http.StatusNotFound)
		return
	}

	switch string(reply[:2]) {
	case "TX":
		// Format: "TX" + 1 byte location length + location string + tx bytes
		if len(reply) < 3 {
			jsonError(w, "Transaction not found", http.StatusNotFound)
			return
		}
		locLen := int(reply[2])
		if len(reply) < 3+locLen {
			jsonError(w, "Invalid response format", http.StatusInternalServerError)
			return
		}
		location := knownLocation(reply[3 : 3+locLen])
		tx := transactionsDefinition.Transaction{}
		tx, _, err := tx.GetFromBytes(reply[3+locLen:])
		if err != nil {
			jsonError(w, "Failed to parse transaction", http.StatusInternalServerError)
			return
		}
		result := map[string]string{"type": "transaction", "location": location}
		if location == "confirmed_db" {
			result["execution"], result["reason"] = tx.ExecutionResult()
		}
		if r.URL.Query().Get("summary") != "1" {
			result["data"] = tx.GetString()
		}
		jsonResponse(w, result)
	case "AC":
		var acc account.Account
		if err := acc.ReadReply(reply[2:]); err != nil {
			jsonError(w, "Failed to parse account", http.StatusInternalServerError)
			return
		}

		// Fetch transaction history for this account
		transactions := []map[string]interface{}{}

		// Fetch sent transactions (limit to last 20)
		sentHashes := acc.TransactionsSender
		if len(sentHashes) > 20 {
			sentHashes = sentHashes[len(sentHashes)-20:]
		}
		for i := len(sentHashes) - 1; i >= 0; i-- {
			h := sentHashes[i]
			txReply := clientrpc.Call(SignMessage(wl, append([]byte("DETS"), h.GetBytes()...)))
			if len(txReply) > 3 && string(txReply[:2]) == "TX" {
				locLen := int(txReply[2])
				if len(txReply) > 3+locLen {
					tx := transactionsDefinition.Transaction{}
					tx, _, err := tx.GetFromBytes(txReply[3+locLen:])
					if err == nil {
						transactions = append(transactions, map[string]interface{}{
							"type":         "sent",
							"hash":         tx.Hash.GetHex(),
							"recipient":    tx.TxData.Recipient.Text(),
							"recipientHex": tx.TxData.Recipient.GetHex(),
							"amount":       account.Int64toFloat64(tx.TxData.Amount),
							"height":       tx.Height,
						})
					}
				}
			}
		}

		// Fetch received transactions (limit to last 20)
		recvHashes := acc.TransactionsRecipient
		if len(recvHashes) > 20 {
			recvHashes = recvHashes[len(recvHashes)-20:]
		}
		for i := len(recvHashes) - 1; i >= 0; i-- {
			h := recvHashes[i]
			txReply := clientrpc.Call(SignMessage(wl, append([]byte("DETS"), h.GetBytes()...)))
			if len(txReply) > 3 && string(txReply[:2]) == "TX" {
				locLen := int(txReply[2])
				if len(txReply) > 3+locLen {
					tx := transactionsDefinition.Transaction{}
					tx, _, err := tx.GetFromBytes(txReply[3+locLen:])
					if err == nil {
						transactions = append(transactions, map[string]interface{}{
							"type":      "received",
							"hash":      tx.Hash.GetHex(),
							"sender":    tx.TxParam.Sender.Text(),
							"senderHex": tx.TxParam.Sender.GetHex(),
							"amount":    account.Int64toFloat64(tx.TxData.Amount),
							"height":    tx.Height,
						})
					}
				}
			}
		}

		// Get address hex
		addr := common.Address{}
		addr.Init(acc.Address[:])

		jsonResponse(w, map[string]interface{}{
			"type":             "account",
			"address":          addr.Text(),
			"addressHex":       addr.GetHex(),
			"balance":          acc.GetBalanceConfirmedFloat(),
			"transactionDelay": acc.TransactionDelay,
			"multiSignNumber":  acc.MultiSignNumber,
			"sentCount":        acc.SentCount,
			"receivedCount":    acc.ReceivedCount,
			"transactions":     transactions,
		})
	case "BL":
		bb := blocks.Block{}
		bb, err = bb.GetFromBytes(reply[2:])
		if err != nil {
			jsonError(w, "Failed to parse block", http.StatusInternalServerError)
			return
		}
		jsonResponse(w, map[string]interface{}{
			"type": "block",
			"data": bb.GetString(),
		})
	default:
		jsonResponse(w, map[string]interface{}{
			"type": "unknown",
			"data": string(reply),
		})
	}
}

// tokenList: one LTKN walk per block interval, shared by the token list view
// and every token-scale lookup (R4-STATE-02).
var tokenList = keyactions.NewTokenList(keyactions.BlockInterval)

func ltknCall(wl *wallet.Wallet) func([]byte) []byte {
	return func(p []byte) []byte { return clientrpc.Call(SignMessage(wl, append([]byte("LTKN"), p...))) }
}

func GetTokens(w http.ResponseWriter, r *http.Request) {
	// Open route (not under RequireAuth): LTKN is signed by the published
	// wallet if there is one, so hold the read lock against its wipe while
	// signing. With no wallet the request goes unsigned, the node refuses it
	// and no tokens are shown (a refusal is never cached).
	walletMu.RLock()
	defer walletMu.RUnlock()
	if !chainTagReady(w) {
		return
	}
	tokens, err := tokenList.List(ltknCall(currentWallet()))
	if errors.Is(err, keyactions.ErrTokenListTimeout) {
		jsonError(w, "Timeout", http.StatusGatewayTimeout)
		return
	}
	if err != nil {
		tokens = []byte("{}")
	}
	jsonResponse(w, map[string]interface{}{"tokens": json.RawMessage(tokens)})
}

// tokenDisplayFunc returns a DEX token's decimals and symbol from the node's registered
// token list (LTKN). Token amounts are scaled by them, never by the coin's 8
// decimals. A variable so tests can stand in for the node.
var tokenDisplayFunc = func(wl *wallet.Wallet, token common.Address) (uint8, string, error) {
	return tokenList.Display(ltknCall(wl), token)
}

func GetPools(w http.ResponseWriter, r *http.Request) {
	jsonResponse(w, map[string]interface{}{"pools": []interface{}{}})
}

func Trade(w http.ResponseWriter, r *http.Request) {
	jsonResponse(w, map[string]string{"status": "not implemented"})
}

// nodeKeys asks the node (PUBA) which keys and commitments wl's identity
// has, and which of wl's two keys are bound to another identity.
func nodeKeys(wl *wallet.Wallet) (wallet.RegisteredKeys, error) {
	return wallet.ParsePUBA(clientrpc.Call(SignMessage(wl, keyactions.PUBARequest(wl))))
}

// keyPlan is a planned key registration with what the node said about the
// identity's keys and the sender's account (ACCT reply).
type keyPlan struct {
	act  keyactions.Action
	keys wallet.RegisteredKeys
	acct []byte
}

// planKeyAction asks the node about wl's keys and account and plans with
// plan: "Register key" (keyactions.RegisterKey - the opening of an unopened
// account, the committed spare's own registration, or a vouched one) or "Set
// recovery commitment" (keyactions.SetRecoveryCommitment). The account record
// tells an escrow/multisig account, whose opening carries no recovery
// commitment and whose commitment change pays the hold.
func planKeyAction(wl *wallet.Wallet, recovery bool) (keyPlan, error) {
	keys, err := nodeKeys(wl)
	if err != nil {
		return keyPlan{}, fmt.Errorf("the node did not say which keys are registered - try again")
	}
	acct := clientrpc.Call(SignMessage(wl, append([]byte("ACCT"), wl.MainAddress.GetBytes()...)))
	SetCurrentEncryptions()
	var act keyactions.Action
	if recovery {
		// One commitment change at a time (final fix wave C5): a second one
		// while the first waits would pay a second fee (and hold).
		pend := clientrpc.Call(SignMessage(wl, append([]byte("PEND"), wl.MainAddress.GetBytes()...)))
		h, pendErr := keyactions.PendingCommitmentChange(pend, wl.MainAddress)
		if pendErr != nil {
			return keyPlan{}, pendErr
		}
		if h != "" {
			return keyPlan{keys: keys, acct: acct}, fmt.Errorf("%s", keyactions.PendingCommitmentRefusal(h))
		}
		act, err = keyactions.SetRecoveryCommitment(wl, keys, common.IsPaused(), common.IsPaused2())
	} else {
		policy, decodeErr := keyactions.PolicyAccount(acct, wl.MainAddress)
		if decodeErr != nil {
			return keyPlan{}, decodeErr
		}
		act, err = keyactions.RegisterKey(wl, keys, policy, common.IsPaused(), common.IsPaused2())
	}
	return keyPlan{act: act, keys: keys, acct: acct}, err
}

// RegistrationRecipient previews "Register key" (GET): what it would send
// and to which recipient - the commitment address for an opening, the
// key-register address for a vouched registration, the wallet's own address
// for the committed spare - or why nothing can be registered now. It also
// says whether "Set recovery commitment" applies.
func RegistrationRecipient(w http.ResponseWriter, r *http.Request) {
	wl := currentWallet()
	if !walletReady(wl) {
		jsonError(w, "Load wallet first", http.StatusBadRequest)
		return
	}
	p, err := planKeyAction(wl, false)
	resp := map[string]interface{}{
		"needsRecoveryCommitment": keyactions.NeedsRecoveryCommitment(wl, p.keys),
	}
	if err != nil {
		resp["error"] = err.Error()
		jsonResponse(w, resp)
		return
	}
	resp["kind"] = string(p.act.Kind)
	resp["recipient"], resp["recipientHex"] = p.act.Recipient.Text(), p.act.Recipient.GetHex()
	resp["key"], resp["keyHex"] = common.KeyIDText(p.act.Key.Address.ByteValue), p.act.Key.Address.GetHex()
	resp["note"] = p.act.Note
	jsonResponse(w, resp)
}

// openingInFlight remembers the opening sent per identity for
// openingRetryAfter: a second press of "Register key" (or a double click)
// while the first opening is not in a block yet answers its hash instead of
// sending another opening.
var (
	openingMu       sync.Mutex
	openingInFlight = map[[common.AddressLength]byte]openingRecord{}
)

type openingRecord struct {
	hash string
	at   time.Time
}

const openingRetryAfter = 60 * time.Second

// RegisterKey is the one way the web UI adds a key (POST /api/register-key,
// KEYS-09): it sends what RegistrationRecipient previews.
func RegisterKey(w http.ResponseWriter, r *http.Request) {
	sendKeyAction(w, r, false)
}

// SetRecoveryCommitment (POST /api/set-recovery-commitment) gives an opened
// account of a phrase wallet the recovery commitment its opening could not
// carry (an escrow/multisig account, or an opening by a paused scheme's key):
// a commitment change, held like a transfer from a policy account.
func SetRecoveryCommitment(w http.ResponseWriter, r *http.Request) {
	sendKeyAction(w, r, true)
}

func sendKeyAction(w http.ResponseWriter, r *http.Request, recovery bool) {
	wl := currentWallet()
	if r.Method != http.MethodPost {
		jsonError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !walletReady(wl) {
		jsonError(w, "Load wallet first", http.StatusBadRequest)
		return
	}
	if !chainTagReady(w) {
		return
	}
	price, quote, ok := bodyGasPrice(w, r)
	if !ok {
		return
	}
	p, err := planKeyAction(wl, recovery)
	if err != nil {
		jsonError(w, "Not sent: "+err.Error(), http.StatusBadRequest)
		return
	}
	act := p.act
	act.GasPrice = price
	if act.Kind == keyactions.Opening {
		openingMu.Lock()
		defer openingMu.Unlock()
		if rec, ok := openingInFlight[wl.MainAddress.ByteValue]; ok && time.Since(rec.at) < openingRetryAfter {
			jsonResponse(w, map[string]string{"success": "true", "txHash": rec.hash, "kind": string(act.Kind),
				"message": "The opening of this account was already sent; wait until it is in a block."})
			return
		}
	}
	reply := clientrpc.Call(SignMessage(wl, []byte("STAT")))
	st := statistics.GetStatsManager().Stats
	if err := common.Unmarshal(reply, common.StatDBPrefix, &st); err != nil {
		jsonError(w, "Failed to get network stats", http.StatusInternalServerError)
		return
	}
	tx, err := keyactions.Build(wl, act, p.keys, st.Height, p.acct)
	if err != nil {
		jsonError(w, "Not sent: "+err.Error(), http.StatusBadRequest)
		return
	}
	if quote {
		jsonResponse(w, keyactions.Quote(tx))
		return
	}
	if err := tx.SignTx(wl, act.SignPrimary); err != nil {
		jsonError(w, fmt.Sprintf("Failed to sign the key registration: %v", err), http.StatusInternalServerError)
		return
	}
	msg, err := transactionServices.GenerateTransactionMsg([]transactionsDefinition.Transaction{tx}, []byte("tx"), [2]byte{'T', 'T'})
	if err != nil {
		jsonError(w, fmt.Sprintf("Failed to generate message: %v", err), http.StatusInternalServerError)
		return
	}
	if err := clientrpc.SubmitTransaction(SignMessage(wl, append([]byte("TRAN"), msg.GetBytes()...))); err != nil {
		submitFailed(w, err)
		return
	}
	if act.Kind == keyactions.Opening {
		openingInFlight[wl.MainAddress.ByteValue] = openingRecord{hash: tx.Hash.GetHex(), at: time.Now()}
	}
	jsonResponse(w, map[string]string{
		"success": "true",
		"txHash":  tx.Hash.GetHex(),
		"kind":    string(act.Kind),
		"message": act.Note,
	})
}

// sendRefusal reports why consensus would refuse tx because of the sender's
// keys (dual-key rule, paused-scheme rule; wallet.SendRefusal), or "" — also
// when the node cannot say which keys are registered, leaving it to consensus.
func sendRefusal(wl *wallet.Wallet, tx *transactionsDefinition.Transaction, signPrimary bool) string {
	keys, err := nodeKeys(wl)
	if err != nil {
		return tx.WalletShape().FieldRefusal()
	}
	signingPaused := (signPrimary && common.IsPaused()) || (!signPrimary && common.IsPaused2())
	return wallet.SendRefusal(keys, len(tx.TxData.Pubkey.GetBytes()) > 0, tx.IsKeyRegistration(), signingPaused,
		tx.CommitmentOptData(), wallet.CommittedSpareRegistration(keys, tx.TxData.Pubkey, tx.IsPureRegistration()), tx.WalletShape())
}

func GetPubKeyInfo(w http.ResponseWriter, r *http.Request) {
	wl := currentWallet()
	if !walletReady(wl) {
		jsonError(w, "Load wallet first", http.StatusBadRequest)
		return
	}

	reply := clientrpc.Call(SignMessage(wl, append([]byte("PUBA"), wl.MainAddress.GetBytes()...)))
	if bytes.Equal(reply, []byte("Timeout")) {
		jsonError(w, "Timeout", http.StatusGatewayTimeout)
		return
	}

	var resp *pubKeyView
	if _, err := wallet.ParsePUBA(reply); err != nil {
		jsonError(w, "The node did not return registered key information. Try again.", http.StatusBadGateway)
		return
	}
	if err := json.Unmarshal(reply, &resp); err != nil || resp == nil || !resp.canonical() {
		jsonError(w, "Failed to parse pubkey info", http.StatusBadGateway)
		return
	}

	jsonResponse(w, resp)
}

func GetEncryptionStatus(w http.ResponseWriter, r *http.Request) {
	// Refresh encryption config from node
	SetCurrentEncryptions()

	jsonResponse(w, map[string]interface{}{
		"primaryName":            common.SigName(),
		"primaryPaused":          common.IsPaused(),
		"primaryPubKeyLength":    common.PubKeyLength(),
		"primarySignatureLength": common.SignatureLength(),

		"secondaryName":            common.SigName2(),
		"secondaryPaused":          common.IsPaused2(),
		"secondaryPubKeyLength":    common.PubKeyLength2(),
		"secondarySignatureLength": common.SignatureLength2(),

		"votingWindow": common.VotingHeightDistance,

		// The only schemes a replacement vote may name (blocks.SchemeVoteChoices).
		"primaryChoices":   blocks.SchemeVoteChoices(true, common.SigName(), common.SigName2()),
		"secondaryChoices": blocks.SchemeVoteChoices(false, common.SigName(), common.SigName2()),
	})
}

func Vote(w http.ResponseWriter, r *http.Request) {
	wl := currentWallet()
	if r.Method != "POST" {
		jsonError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if !walletReady(wl) {
		jsonError(w, "Load wallet first", http.StatusBadRequest)
		return
	}
	if !chainTagReady(w) {
		return
	}

	var req struct {
		Action         string `json:"action"`         // pausePrimary, unpausePrimary, replacePrimary, replaceSecondary
		EncryptionName string `json:"encryptionName"` // Name of encryption (optional, uses current if empty)
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	var enb []byte

	switch req.Action {
	case "pausePrimary", "unpausePrimary", "replacePrimary":
		// A pause or un-pause names the primary in force: a vote naming any
		// other scheme is a replacement, whatever the button said.
		encName := common.SigName()
		if req.Action == "replacePrimary" {
			encName = req.EncryptionName
			if encName == "" {
				jsonError(w, "choose the scheme to replace the primary with", http.StatusBadRequest)
				return
			}
		}
		if err := blocks.SchemeVoteRefusal(encName, true); err != nil {
			jsonError(w, err.Error(), http.StatusBadRequest)
			return
		}
		config, err := oqs.GenerateEncConfig(encName)
		if err != nil {
			jsonError(w, fmt.Sprintf("Invalid encryption name: %v", err), http.StatusBadRequest)
			return
		}
		isPaused := req.Action == "pausePrimary" || req.Action == "replacePrimary"
		enb1, err := oqs.GenerateBytesFromParams(config.SigName, config.PubKeyLength, config.PrivateKeyLength, config.SignatureLength, isPaused)
		if err != nil {
			jsonError(w, fmt.Sprintf("Failed to generate encryption params: %v", err), http.StatusInternalServerError)
			return
		}
		enb = common.BytesToLenAndBytes(enb1)
		enb = append(enb, common.BytesToLenAndBytes([]byte{})...)

	case "pauseSecondary", "unpauseSecondary":
		// The spare's liveness is derived from the primary's (common.IsPaused2),
		// so voting it on or off separately cannot express anything: exactly one
		// scheme is usable at a time, and which one follows from whether the
		// primary is paused. Accepting these would let an operator publish a
		// config the invariant forbids.
		jsonError(w, "the secondary scheme is the spare: it is paused whenever the primary is live and usable "+
			"whenever the primary is paused, so it cannot be paused or unpaused on its own. "+
			"Use pausePrimary/unpausePrimary, or replaceSecondary to change which algorithm the spare is.",
			http.StatusBadRequest)
		return

	case "replaceSecondary":
		encName := req.EncryptionName
		if encName == "" {
			jsonError(w, "choose the scheme to replace the spare with", http.StatusBadRequest)
			return
		}
		if err := blocks.SchemeVoteRefusal(encName, false); err != nil {
			jsonError(w, err.Error(), http.StatusBadRequest)
			return
		}
		config, err := oqs.GenerateEncConfig(encName)
		if err != nil {
			jsonError(w, fmt.Sprintf("Invalid encryption name: %v", err), http.StatusBadRequest)
			return
		}
		// A spare is by definition not live, and its state is derived anyway.
		isPaused := true
		enb2, err := oqs.GenerateBytesFromParams(config.SigName, config.PubKeyLength, config.PrivateKeyLength, config.SignatureLength, isPaused)
		if err != nil {
			jsonError(w, fmt.Sprintf("Failed to generate encryption params: %v", err), http.StatusInternalServerError)
			return
		}
		enb = common.BytesToLenAndBytes([]byte{})
		enb = append(enb, common.BytesToLenAndBytes(enb2)...)

	default:
		jsonError(w, "Invalid action. Use: pausePrimary, unpausePrimary, replacePrimary, replaceSecondary", http.StatusBadRequest)
		return
	}

	// Name the voting account. The node has one vote, belonging to the account
	// it stakes with, and casts it only for that wallet — so a webui unlocked
	// with a different wallet is told so instead of silently overwriting it.
	vote := append([]byte("VOTE"), wl.MainAddress.GetBytes()...)
	reply := clientrpc.Call(SignMessage(wl, append(vote, enb...)))
	if string(reply) == "Timeout" {
		jsonError(w, "Vote request timed out", http.StatusGatewayTimeout)
		return
	}
	if string(reply) != "Voting for new encryption is successful" {
		jsonError(w, "Vote refused: "+string(reply), http.StatusBadRequest)
		return
	}

	jsonResponse(w, map[string]string{
		"success": "true",
		"message": string(reply),
	})
}

func ModifyEscrow(w http.ResponseWriter, r *http.Request) {
	wl := currentWallet()
	if r.Method != "POST" {
		jsonError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if !walletReady(wl) {
		jsonError(w, "Load wallet first", http.StatusBadRequest)
		return
	}
	if !chainTagReady(w) {
		return
	}

	var req struct {
		GasPrice          string `json:"gasPrice"`
		Quote             bool   `json:"quote"`
		EscrowDelay       int64  `json:"escrowDelay"`
		MultiSigNumber    int    `json:"multiSigNumber"`
		MultiSigAddresses string `json:"multiSigAddresses"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	price, ok := requestGasPrice(w, req.GasPrice)
	if !ok {
		return
	}

	// Parse multi-sig addresses
	multiAddresses := [][common.AddressLength]byte{}
	if req.MultiSigAddresses != "" {
		addrs := strings.Split(req.MultiSigAddresses, ",")
		for _, addr := range addrs {
			addr = strings.TrimSpace(addr)
			if addr == "" {
				continue
			}
			ab, err := common.ParseAddressInput(addr)
			if err != nil {
				jsonError(w, fmt.Sprintf("Signer %s: %s", addr, err.Error()), http.StatusBadRequest)
				return
			}
			multiAddresses = append(multiAddresses, ab)
		}
	}

	// Stage 2C: the policy's shape, with the node's words, before anything
	// is signed (account.PolicyShapeRefusal).
	if err := keyactions.PolicyRefusal(req.EscrowDelay, req.MultiSigNumber, multiAddresses); err != nil {
		jsonError(w, "Policy: "+err.Error(), http.StatusBadRequest)
		return
	}

	// The key that signs is the live scheme's. No public key travels with an
	// escrow change: a key travels only in a key registration (KEYS-09), sent
	// with "Register key".
	SetCurrentEncryptions()
	signPrimary := !common.IsPaused()
	pk := common.PubKey{}

	// Build transaction
	txd := transactionsDefinition.TxData{
		Recipient:               wl.MainAddress,
		Amount:                  0,
		OptData:                 []byte{},
		Pubkey:                  pk,
		EscrowTransactionsDelay: req.EscrowDelay,
		MultiSignNumber:         uint8(req.MultiSigNumber),
		MultiSignAddresses:      multiAddresses,
	}

	par := transactionsDefinition.TxParam{
		ChainID:     common.GetChainID(),
		Sender:      wl.MainAddress,
		SendingTime: common.GetCurrentTimeStampInSecond(),
		Nonce:       common.RandomNonce(),
	}

	tx := transactionsDefinition.Transaction{
		TxData:    txd,
		TxParam:   par,
		Hash:      common.Hash{},
		Signature: common.Signature{},
		Height:    0,
		GasPrice:  price,
		GasUsage:  0,
	}

	// Get current height
	reply := clientrpc.Call(SignMessage(wl, []byte("STAT")))
	sm := statistics.GetStatsManager()
	st := sm.Stats
	if err := common.Unmarshal(reply, common.StatDBPrefix, &st); err != nil {
		jsonError(w, "Failed to get network stats", http.StatusInternalServerError)
		return
	}

	tx.GasUsage = tx.GasUsageEstimate()
	tx.Height = st.Height
	if refusal := sendRefusal(wl, &tx, signPrimary); refusal != "" {
		jsonError(w, refusal, http.StatusBadRequest)
		return
	}

	if err := tx.CalcHashAndSet(); err != nil {
		jsonError(w, fmt.Sprintf("Failed to calculate hash: %v", err), http.StatusInternalServerError)
		return
	}

	if req.Quote {
		jsonResponse(w, keyactions.Quote(tx))
		return
	}
	if err := tx.SignTx(wl, signPrimary); err != nil {
		jsonError(w, fmt.Sprintf("Failed to sign transaction: %v", err), http.StatusInternalServerError)
		return
	}

	msg, err := transactionServices.GenerateTransactionMsg([]transactionsDefinition.Transaction{tx}, []byte("tx"), [2]byte{'T', 'T'})
	if err != nil {
		jsonError(w, fmt.Sprintf("Failed to generate message: %v", err), http.StatusInternalServerError)
		return
	}

	tmm := msg.GetBytes()
	if err := clientrpc.SubmitTransaction(SignMessage(wl, append([]byte("TRAN"), tmm...))); err != nil {
		submitFailed(w, err)
		return
	}

	jsonResponse(w, map[string]string{
		"success": "true",
		"txHash":  tx.Hash.GetHex(),
		"message": "Policy sent. " + keyactions.PolicyMaturityNote + " " + keyactions.PolicyPooledTransferWarning,
	})
}

func CallSmartContract(w http.ResponseWriter, r *http.Request) {
	wl := currentWallet()
	if r.Method != "POST" {
		jsonError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if !chainTagReady(w) {
		return
	}
	var req struct {
		Address   string `json:"address"`
		InputData string `json:"inputData"`
		ABI       string `json:"abi"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	address, err := addressFromInput(req.Address)
	if err != nil {
		jsonError(w, "Contract address: "+err.Error(), http.StatusBadRequest)
		return
	}

	optData := []byte{}
	if req.InputData != "" {
		optData, err = hex.DecodeString(req.InputData)
		if err != nil {
			jsonError(w, "Invalid input data hex", http.StatusBadRequest)
			return
		}
	}

	// Get current height
	reply := clientrpc.Call(SignMessage(wl, []byte("STAT")))
	sm := statistics.GetStatsManager()
	st := sm.Stats
	if err := common.Unmarshal(reply, common.StatDBPrefix, &st); err != nil {
		jsonError(w, "Failed to get network stats", http.StatusInternalServerError)
		return
	}

	pf := blocks.PasiveFunction{
		Height:  st.Height,
		OptData: optData,
		Address: address,
	}

	b, _ := json.Marshal(pf)
	reply = clientrpc.Call(SignMessage(wl, append([]byte("VIEW"), b...)))
	if string(reply) == common.RPCViewBusyReply {
		jsonError(w, common.RPCViewBusyReply, http.StatusServiceUnavailable)
		return
	}
	if string(reply) == "Timeout" {
		jsonError(w, "Timeout", http.StatusGatewayTimeout)
		return
	}
	if strings.HasPrefix(string(reply), common.RPCViewErrorPrefix) {
		// Reverted, out of gas, or no such block: an error, not empty output.
		jsonError(w, string(reply), http.StatusUnprocessableEntity)
		return
	}

	result, err := keyactions.ReadableResult(req.ABI, optData, reply)
	if err != nil {
		result = "Not decoded: " + err.Error() + "."
	}
	jsonResponse(w, map[string]string{
		"success": "true",
		"output":  hex.EncodeToString(reply),
		"result":  result,
	})
}

// solImportWordRE finds the import keyword once comments and string literals
// are blanked out.
var solImportWordRE = regexp.MustCompile(`\bimport\b`)

// containsSolImport reports whether Solidity source has an import statement
// anywhere (WH-C1). The old line-start pattern missed `pragma ...; import
// "/path";` on one line (S8-04). Comments and string literals are blanked
// first, so a mention of the word there is not an import. --base-path and
// --allow-paths remain the actual confinement.
func containsSolImport(code string) bool {
	return solImportWordRE.MatchString(blankSolCommentsAndStrings(code))
}

func blankSolCommentsAndStrings(code string) string {
	out := []byte(code)
	for i := 0; i < len(out); i++ {
		switch {
		case out[i] == '/' && i+1 < len(out) && out[i+1] == '/':
			for i < len(out) && out[i] != '\n' {
				out[i] = ' '
				i++
			}
		case out[i] == '/' && i+1 < len(out) && out[i+1] == '*':
			end := strings.Index(code[i+2:], "*/")
			stop := len(out)
			if end >= 0 {
				stop = i + 2 + end + 2
			}
			for ; i < stop; i++ {
				out[i] = ' '
			}
			i--
		case out[i] == '"' || out[i] == '\'':
			q := out[i]
			out[i] = ' '
			for i++; i < len(out) && out[i] != q; i++ {
				if out[i] == '\\' && i+1 < len(out) {
					out[i] = ' '
					i++
				}
				out[i] = ' '
			}
			if i < len(out) {
				out[i] = ' '
			}
		}
	}
	return string(out)
}

// sanitizeSolcError strips the temp directory path from compiler output so
// filesystem structure and any included file contents are not leaked (WH-H1).
func sanitizeSolcError(s, tmpDir string) string {
	s = strings.ReplaceAll(s, tmpDir+string(filepath.Separator), "")
	s = strings.ReplaceAll(s, tmpDir, "")
	const maxLen = 2000
	if len(s) > maxLen {
		s = s[:maxLen] + "…(truncated)"
	}
	return s
}

func CompileSmartContract(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		jsonError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	if req.Code == "" {
		jsonError(w, "No Solidity code provided", http.StatusBadRequest)
		return
	}
	const maxCodeSize = 512 * 1024 // 512 KB
	if len(req.Code) > maxCodeSize {
		jsonError(w, "Contract code too large (max 512 KB)", http.StatusBadRequest)
		return
	}
	// WH-C1: reject imports. Solidity `import` is the only way user code can pull
	// in external files (e.g. import "/etc/passwd"), so disallow it entirely. The
	// --base-path/--allow-paths confinement below is the defense-in-depth backstop.
	if containsSolImport(req.Code) {
		jsonError(w, "import statements are not allowed", http.StatusBadRequest)
		return
	}

	// Isolate the contract in its own directory so solc's base path can be
	// confined to it (WH-C1).
	tmpDir, err := os.MkdirTemp("", "qwid-solc-")
	if err != nil {
		jsonError(w, "Failed to create temp dir", http.StatusInternalServerError)
		return
	}
	defer os.RemoveAll(tmpDir)
	tmpPath := filepath.Join(tmpDir, "contract.sol")
	if err = os.WriteFile(tmpPath, []byte(req.Code), 0600); err != nil {
		jsonError(w, "Failed to write contract file", http.StatusInternalServerError)
		return
	}

	// solcArgs confines filesystem access to tmpDir: --base-path is the import
	// root and --allow-paths is the only extra readable location.
	solcArgs := func(flag string) []string {
		return []string{"--evm-version", "paris", "--base-path", tmpDir, "--allow-paths", tmpDir, flag, tmpPath}
	}

	// Compile bytecode
	cmd := exec.Command("solc", solcArgs("--bin")...)
	var binOut bytes.Buffer
	var binErr bytes.Buffer
	cmd.Stdout = &binOut
	cmd.Stderr = &binErr
	err = cmd.Run()
	if err != nil {
		// WH-H1: sanitize compiler output so absolute paths / file contents are
		// not leaked back to the client.
		jsonError(w, "Solidity compiler error: "+sanitizeSolcError(binErr.String(), tmpDir), http.StatusBadRequest)
		return
	}

	lines := strings.Split(binOut.String(), "\n")
	bytecode := ""
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if len(line) > 0 {
			bytecode = line
			break
		}
	}

	// Compile ABI
	cmd = exec.Command("solc", solcArgs("--abi")...)
	var abiOut bytes.Buffer
	var abiErr bytes.Buffer
	cmd.Stdout = &abiOut
	cmd.Stderr = &abiErr
	err = cmd.Run()
	if err != nil {
		jsonResponse(w, map[string]string{
			"bytecode": bytecode,
			"abi":      "",
			"warning":  "ABI generation failed: " + sanitizeSolcError(abiErr.String(), tmpDir),
		})
		return
	}

	abiLines := strings.Split(abiOut.String(), "\n")
	abiStr := ""
	for i := len(abiLines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(abiLines[i])
		if len(line) > 0 {
			abiStr = line
			break
		}
	}

	jsonResponse(w, map[string]string{
		"bytecode": bytecode,
		"abi":      abiStr,
	})
}

// EncodeContractCall (POST /api/smartcontract/encode) is the call data of a
// function of the pasted ABI with the typed arguments, and what it says.
func EncodeContractCall(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		jsonError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		ABI       string `json:"abi"`
		Signature string `json:"signature"`
		Arguments string `json:"arguments"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	data, readable, err := keyactions.EncodeContractCall(req.ABI, req.Signature, req.Arguments)
	if err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}
	jsonResponse(w, map[string]string{"data": hex.EncodeToString(data), "readable": readable})
}

func GetDexInfo(w http.ResponseWriter, r *http.Request) {
	// Open route (not under RequireAuth): the token-balance lookup below uses
	// the session's wallet, so hold the read lock like RequireAuth does.
	walletMu.RLock()
	defer walletMu.RUnlock()
	if !chainTagReady(w) {
		return
	}
	wl := currentWallet()
	tokenAddr := r.URL.Query().Get("token")
	if tokenAddr == "" {
		jsonError(w, "Token address required", http.StatusBadRequest)
		return
	}

	coinAddr, err := addressFromInput(tokenAddr)
	if err != nil {
		jsonError(w, "Token address: "+err.Error(), http.StatusBadRequest)
		return
	}

	// Get DEX account info
	m := []byte("ADEX")
	m = append(m, coinAddr.GetBytes()...)
	if walletReady(wl) && isAuthed(r) {
		m = append(m, wl.MainAddress.GetBytes()...)
	}
	reply := clientrpc.Call(SignMessage(wl, m))

	// Token amounts are shown in the token's own decimals; when they are
	// unknown (unregistered token, no node answer) no token amount is shown
	// rather than one at the wrong scale.
	decimals, symbol, decErr := tokenDisplayFunc(wl, coinAddr)

	poolInfo := map[string]interface{}{}
	dexAcc, decodeErr := account.DecodeDexView(reply)
	if decodeErr != nil {
		jsonError(w, "DEX pool unavailable", http.StatusBadGateway)
		return
	}
	{
		if decErr == nil {
			poolInfo["tokenPool"] = account.Int64toFloat64ByDecimals(dexAcc.TokenPool, decimals)
		}
		poolInfo["coinPool"] = account.Int64toFloat64(dexAcc.CoinPool)
	}

	holdings := map[string]interface{}{"shares": fmt.Sprint(dexAcc.ProviderShares), "shareCoin": account.Int64toFloat64(dexAcc.ProviderCoin), "providerShares": fmt.Sprint(dexAcc.ProviderShares), "totalShares": fmt.Sprint(dexAcc.TotalShares), "providerCoin": account.Int64toFloat64(dexAcc.ProviderCoin)}
	if decErr == nil {
		holdings["providerToken"] = account.Int64toFloat64ByDecimals(dexAcc.ProviderToken, decimals)
		holdings["shareToken"] = holdings["providerToken"]
		holdings["shareLine"] = keyactions.PoolShareLine(dexAcc.ProviderShares, dexAcc.TotalShares, dexAcc.ProviderCoin, dexAcc.ProviderToken, symbol, decimals)
	}
	// S8-01: this endpoint needs no session, so any web page can reach it with
	// a referrer-less GET. The balance lookup runs a view on a contract the
	// caller names; only an authenticated session (whose SameSite=Strict
	// cookie a cross-site request never carries) may trigger it.
	if decErr == nil && walletReady(wl) && isAuthed(r) {
		// Get token balance
		m = []byte("GTBL")
		m = append(m, wl.MainAddress.GetBytes()...)
		m = append(m, coinAddr.GetBytes()...)
		reply = clientrpc.Call(SignMessage(wl, m))
		switch {
		case string(reply) == common.RPCViewBusyReply:
			holdings["tokenBalanceError"] = common.RPCViewBusyReply
		case len(reply) == 32:
			holdings["tokenBalance"] = account.Int64toFloat64ByDecimals(common.GetInt64FromSCByte(reply), decimals)
		default:
			holdings["tokenBalanceError"] = "token balance unavailable"
		}
	}

	resp := map[string]interface{}{
		"addLiquidityNote": keyactions.AddLiquidityNote, "firstDepositNote": keyactions.FirstDepositNote,
		"spotPriceLine": keyactions.PoolSpotPriceLine(dexAcc, symbol),
		"pool":          poolInfo,
		"holdings":      holdings,
	}
	if decErr == nil {
		resp["tokenDecimals"] = decimals
	} else {
		resp["tokenError"] = decErr.Error()
	}
	jsonResponse(w, resp)
}

// dexSigningKey chooses the slot from the node for both the fee quote and
// the signed order. A spare commitment permits spending with the primary
// even when the spare public key has never been published.
func dexSigningKey(w http.ResponseWriter, wl *wallet.Wallet) (bool, bool) {
	first, second, err := SetCurrentEncryptions()
	if err != nil {
		jsonError(w, "Cannot read the node's signing schemes: "+err.Error(), http.StatusServiceUnavailable)
		return false, false
	}
	primary := !common.IsPaused()
	scheme, key := first, wl.Account1.Address
	if !primary {
		if common.IsPaused2() {
			jsonError(w, "Both signing schemes are paused.", http.StatusBadRequest)
			return false, false
		}
		scheme, key = second, wl.Account2.Address
	}
	if wl.GetSigName(primary) != scheme {
		jsonError(w, "The signing scheme has changed. Reload the wallet before placing a DEX order.", http.StatusConflict)
		return false, false
	}
	keys, err := nodeKeys(wl)
	if err != nil {
		jsonError(w, "Cannot check this wallet's registered keys: "+err.Error(), http.StatusServiceUnavailable)
		return false, false
	}
	if !keys.HasKey(key.ByteValue, primary) || !keys.HasSpareCover() {
		jsonError(w, "DEX order requires a registered active signing key and a registered or committed spare. Open Send → Register Key to check this wallet.", http.StatusBadRequest)
		return false, false
	}
	return primary, true
}

func ExecuteDex(w http.ResponseWriter, r *http.Request) {
	wl := currentWallet()
	if r.Method != "POST" {
		jsonError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if !walletReady(wl) {
		jsonError(w, "Load wallet first", http.StatusBadRequest)
		return
	}
	if !chainTagReady(w) {
		return
	}

	var req struct {
		GasPrice     string             `json:"gasPrice"`
		Quote        bool               `json:"quote"`
		TokenAddress string             `json:"tokenAddress"`
		Operation    string             `json:"operation"`
		Shares       json.Number        `json:"shares"`
		TokenAmount  common.DecimalText `json:"tokenAmount"`
		QwdAmount    common.DecimalText `json:"qwdAmount"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	price, ok := requestGasPrice(w, req.GasPrice)
	if !ok {
		return
	}

	coinAddr, err := addressFromInput(req.TokenAddress)
	if err != nil {
		jsonError(w, "Token address: "+err.Error(), http.StatusBadRequest)
		return
	}

	// Determine operation code
	var operation int
	switch req.Operation {
	case "addLiquidity":
		operation = 2
	case "withdrawShares":
		operation = 5

	default:
		jsonError(w, "Invalid operation", http.StatusBadRequest)
		return
	}

	var qwdAm, tokenAm int64
	if operation == 5 {
		tokenAm, err = req.Shares.Int64()
		if err != nil || tokenAm <= 0 || nonZeroText(req.QwdAmount) || nonZeroText(req.TokenAmount) {
			jsonError(w, "Enter a positive whole number of shares to withdraw", http.StatusBadRequest)
			return
		}
	} else {
		qwdAm, err = common.ParseUnits(string(req.QwdAmount), common.Decimals)
		if err != nil {
			jsonError(w, "QwdAmount: "+err.Error(), http.StatusBadRequest)
			return
		}
		if err := req.TokenAmount.CheckShape(); err != nil || req.TokenAmount == "" {
			jsonError(w, "TokenAmount: enter digits with an optional decimal point", http.StatusBadRequest)
			return
		}
		// The token amount is in the token's own decimals, not the coin's.
		decimals, _, err := tokenDisplayFunc(wl, coinAddr)
		if err != nil {
			jsonError(w, "Token: "+err.Error(), http.StatusBadRequest)
			return
		}
		tokenAm, err = common.ParseUnits(string(req.TokenAmount), decimals)
		if err != nil {
			jsonError(w, "TokenAmount: "+err.Error(), http.StatusBadRequest)
			return
		}

		if tokenAm <= 0 || qwdAm <= 0 {
			jsonError(w, "Both deposit amounts must be positive", http.StatusBadRequest)
			return
		}
	}

	signPrimary, ok := dexSigningKey(w, wl)
	if !ok {
		return
	}

	ar := common.GetDelegatedAccountAddress(int16(512 + operation))
	txd := transactionsDefinition.TxData{
		Recipient:                  ar,
		Amount:                     qwdAm,
		OptData:                    common.GetByteInt64(tokenAm),
		Pubkey:                     common.PubKey{},
		LockedAmount:               0,
		ReleasePerBlock:            0,
		DelegatedAccountForLocking: common.GetDelegatedAccountAddress(1),
	}

	par := transactionsDefinition.TxParam{
		ChainID:     common.GetChainID(),
		Sender:      wl.MainAddress,
		SendingTime: common.GetCurrentTimeStampInSecond(),
		Nonce:       common.RandomNonce(),
	}

	tx := transactionsDefinition.Transaction{
		TxData:          txd,
		TxParam:         par,
		Hash:            common.Hash{},
		Signature:       common.Signature{},
		Height:          0,
		GasPrice:        price,
		GasUsage:        0,
		ContractAddress: coinAddr,
	}

	// Get current height
	reply := clientrpc.Call(SignMessage(wl, []byte("STAT")))
	sm := statistics.GetStatsManager()
	st := sm.Stats
	if err := common.Unmarshal(reply, common.StatDBPrefix, &st); err != nil {
		jsonError(w, "Failed to get network stats", http.StatusInternalServerError)
		return
	}

	tx.Height = st.Height
	tx.GasUsage = tx.GasUsageEstimate()
	// An escrow or multisig sender pays for the pool slot (F-POOL-01).
	if err := transactionsDefinition.ApplyHoldFeeFromAccount(&tx,
		clientrpc.Call(SignMessage(wl, append([]byte("ACCT"), tx.TxParam.Sender.GetBytes()...)))); err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}

	if err := tx.CalcHashAndSet(); err != nil {
		jsonError(w, fmt.Sprintf("Failed to calculate hash: %v", err), http.StatusInternalServerError)
		return
	}

	if req.Quote {
		jsonResponse(w, keyactions.Quote(tx))
		return
	}
	if err := tx.SignTx(wl, signPrimary); err != nil {
		jsonError(w, fmt.Sprintf("Failed to sign transaction: %v", err), http.StatusInternalServerError)
		return
	}

	msg, err := transactionServices.GenerateTransactionMsg([]transactionsDefinition.Transaction{tx}, []byte("tx"), [2]byte{'T', 'T'})
	if err != nil {
		jsonError(w, fmt.Sprintf("Failed to generate message: %v", err), http.StatusInternalServerError)
		return
	}

	tmm := msg.GetBytes()
	if err := clientrpc.SubmitTransaction(SignMessage(wl, append([]byte("TRAN"), tmm...))); err != nil {
		submitFailed(w, err)
		return
	}

	jsonResponse(w, map[string]string{
		"success": "true",
		"txHash":  tx.Hash.GetHex(),
		"message": "DEX order submitted",
	})
}

func TradeDex(w http.ResponseWriter, r *http.Request) {
	wl := currentWallet()
	if r.Method != "POST" {
		jsonError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if !walletReady(wl) {
		jsonError(w, "Load wallet first", http.StatusBadRequest)
		return
	}
	if !chainTagReady(w) {
		return
	}

	var req struct {
		GasPrice     string             `json:"gasPrice"`
		Quote        bool               `json:"quote"`
		TokenAddress string             `json:"tokenAddress"`
		Action       string             `json:"action"` // buy or sell
		Amount       common.DecimalText `json:"amount"`
		// Limit (QWD, optional, S7-07): most to pay for a buy, least to
		// receive for a sell. The order is not executed beyond it.
		Limit common.DecimalText `json:"limit"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		jsonError(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	price, ok := requestGasPrice(w, req.GasPrice)
	if !ok {
		return
	}

	coinAddr, err := addressFromInput(req.TokenAddress)
	if err != nil {
		jsonError(w, "Token address: "+err.Error(), http.StatusBadRequest)
		return
	}

	var operation int
	if req.Action == "buy" {
		operation = dextrade.Buy
	} else if req.Action == "sell" {
		operation = dextrade.Sell
	} else {
		jsonError(w, "Invalid action: use 'buy' or 'sell'", http.StatusBadRequest)
		return
	}

	// AUD-M6: amount and limit are converted with checks, before anything is
	// signed; a limit that rounds to 0 would silently mean "no limit". The
	// amount is in tokens, scaled by the token's own decimals.
	if err := transactionsDefinition.DexOrderPrecheck(req.Amount, req.Limit); err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}
	decimals, symbol, err := tokenDisplayFunc(wl, coinAddr)
	if err != nil {
		jsonError(w, "Token: "+err.Error(), http.StatusBadRequest)
		return
	}
	_, optData, err := transactionsDefinition.DexOrderFromInput(req.Amount, req.Limit, decimals)
	if err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}

	signPrimary, ok := dexSigningKey(w, wl)
	if !ok {
		return
	}

	txd := dextrade.Data(operation, optData)

	par := transactionsDefinition.TxParam{
		ChainID:     common.GetChainID(),
		Sender:      wl.MainAddress,
		SendingTime: common.GetCurrentTimeStampInSecond(),
		Nonce:       common.RandomNonce(),
	}

	tx := transactionsDefinition.Transaction{
		TxData:          txd,
		TxParam:         par,
		Hash:            common.Hash{},
		Signature:       common.Signature{},
		Height:          0,
		GasPrice:        price,
		GasUsage:        0,
		ContractAddress: coinAddr,
	}

	// Get current height
	reply := clientrpc.Call(SignMessage(wl, []byte("STAT")))
	sm := statistics.GetStatsManager()
	st := sm.Stats
	if err := common.Unmarshal(reply, common.StatDBPrefix, &st); err != nil {
		jsonError(w, "Failed to get network stats", http.StatusInternalServerError)
		return
	}

	tx.Height = st.Height
	tx.GasUsage = tx.GasUsageEstimate()

	// An order that cannot execute is skipped by the block and still pays its
	// fee: the pool and both balances are checked before anything is signed.
	note, err := dextrade.Trade{
		Operation: operation, Token: coinAddr, Owner: wl.MainAddress, OptData: optData,
		MaxFee: tx.GasPrice * tx.GasUsage, Symbol: symbol, TokenDecimals: decimals,
	}.Preview(func(b []byte) []byte { return clientrpc.Call(SignMessage(wl, b)) })
	if err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}

	if err := tx.CalcHashAndSet(); err != nil {
		jsonError(w, fmt.Sprintf("Failed to calculate hash: %v", err), http.StatusInternalServerError)
		return
	}

	if req.Quote {
		quote := keyactions.Quote(tx)
		quote["note"] = note
		jsonResponse(w, quote)
		return
	}
	if err := tx.SignTx(wl, signPrimary); err != nil {
		jsonError(w, fmt.Sprintf("Failed to sign transaction: %v", err), http.StatusInternalServerError)
		return
	}

	msg, err := transactionServices.GenerateTransactionMsg([]transactionsDefinition.Transaction{tx}, []byte("tx"), [2]byte{'T', 'T'})
	if err != nil {
		jsonError(w, fmt.Sprintf("Failed to generate message: %v", err), http.StatusInternalServerError)
		return
	}

	tmm := msg.GetBytes()
	if err := clientrpc.SubmitTransaction(SignMessage(wl, append([]byte("TRAN"), tmm...))); err != nil {
		submitFailed(w, err)
		return
	}

	jsonResponse(w, map[string]string{
		"success": "true",
		"txHash":  tx.Hash.GetHex(),
		"message": fmt.Sprintf("%s order submitted", req.Action),
	})
}

// GetPeers returns information about connected and banned peers
func GetPeers(w http.ResponseWriter, r *http.Request) {
	if !chainTagReady(w) {
		return
	}
	wl := currentWallet()
	reply := clientrpc.Call(SignMessage(wl, []byte("PEER")))
	if bytes.Equal(reply, []byte("Timeout")) {
		jsonError(w, "Timeout", http.StatusGatewayTimeout)
		return
	}

	var resp peersView
	if err := json.Unmarshal(reply, &resp); err != nil || !resp.canonical() {
		jsonError(w, "Failed to parse peer info", http.StatusInternalServerError)
		return
	}

	jsonResponse(w, resp)
}

func jsonResponse(w http.ResponseWriter, data interface{}) {
	json.NewEncoder(w).Encode(data)
}

func jsonError(w http.ResponseWriter, message string, code int) {
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]string{"error": message})
}

// GetLogFiles returns list of available log files
func GetLogFiles(w http.ResponseWriter, r *http.Request) {
	homePath, err := getHomeDir()
	if err != nil {
		jsonError(w, "Cannot get home directory", http.StatusInternalServerError)
		return
	}

	logsDir := homePath + "/.qwid/logs/"
	files, err := getLogFileList(logsDir)
	if err != nil {
		jsonError(w, fmt.Sprintf("Cannot read logs directory: %v", err), http.StatusInternalServerError)
		return
	}

	jsonResponse(w, map[string]interface{}{
		"files": files,
	})
}

// GetLogs returns log content with filtering
func GetLogs(w http.ResponseWriter, r *http.Request) {
	homePath, err := getHomeDir()
	if err != nil {
		jsonError(w, "Cannot get home directory", http.StatusInternalServerError)
		return
	}

	logsDir := homePath + "/.qwid/logs/"

	// Get parameters
	fileName := r.URL.Query().Get("file")
	filter := r.URL.Query().Get("filter")
	offsetStr := r.URL.Query().Get("offset")
	limitStr := r.URL.Query().Get("limit")

	offset := 0
	limit := 500 // default limit
	if offsetStr != "" {
		offset, _ = strconv.Atoi(offsetStr)
	}
	if limitStr != "" {
		limit, _ = strconv.Atoi(limitStr)
	}
	if limit > 5000 {
		limit = 5000 // max limit
	}

	// If no file specified, use today's log
	if fileName == "" {
		fileName = "mining-" + getCurrentDate() + ".log"
	}

	// Prevent path traversal: strip all directory components, then verify the
	// resolved path stays inside logsDir.
	cleanedLogsDir := filepath.Clean(logsDir)
	filePath := filepath.Join(cleanedLogsDir, filepath.Base(fileName))
	if !strings.HasPrefix(filePath, cleanedLogsDir+string(filepath.Separator)) {
		jsonError(w, "Invalid file path", http.StatusBadRequest)
		return
	}

	// Read log file
	content, totalLines, err := readLogFile(filePath, filter, offset, limit)
	if err != nil {
		jsonError(w, fmt.Sprintf("Cannot read log file: %v", err), http.StatusInternalServerError)
		return
	}

	jsonResponse(w, map[string]interface{}{
		"lines":      content,
		"totalLines": totalLines,
		"offset":     offset,
		"limit":      limit,
		"file":       fileName,
		"filter":     filter,
	})
}

func getHomeDir() (string, error) {
	homePath := ""
	if h, err := getUserHomeDir(); err == nil {
		homePath = h
	}
	return homePath, nil
}

func getUserHomeDir() (string, error) {
	return getHomeDirImpl()
}

func getHomeDirImpl() (string, error) {
	// Use os.UserHomeDir
	return osUserHomeDir()
}

func osUserHomeDir() (string, error) {
	return getEnvHome(), nil
}

func getEnvHome() string {
	home := getEnv("HOME")
	if home == "" {
		home = "/root"
	}
	return home
}

func getEnv(key string) string {
	return envGet(key)
}

func envGet(key string) string {
	// Simple env lookup - in real code use os.Getenv
	return lookupEnv(key)
}

func lookupEnv(key string) string {
	// Import os is already in the file through logger package
	// Use a simple implementation
	if key == "HOME" {
		// Get home from user home dir utility
		return getUserHomePath()
	}
	return ""
}

func getUserHomePath() string {
	// Use the same path as logger package
	return getHomePath()
}

func getHomePath() string {
	home, _ := osGetUserHomeDir()
	return home
}

func osGetUserHomeDir() (string, error) {
	return osUserHomeDirImpl()
}

func osUserHomeDirImpl() (string, error) {
	// We need to import os, but since we have issues let's use the logger path
	// Logger uses os.UserHomeDir internally
	// For now, hardcode common paths
	return detectHomeDir(), nil
}

func detectHomeDir() string {
	// Try common environment variable
	// Since we cannot easily import os here without circular issues,
	// Use a simpler approach - the logger already sets up paths
	return logger.GetHomePath()
}

func getCurrentDate() string {
	return getCurrentTimeDate()
}

func getCurrentTimeDate() string {
	return getTimeNowDate()
}

func getTimeNowDate() string {
	return formatTimeDate()
}

func formatTimeDate() string {
	return getFormattedDate()
}

func getFormattedDate() string {
	return common.GetCurrentDate()
}

func getLogFileList(dir string) ([]string, error) {
	return listLogFiles(dir)
}

func listLogFiles(dir string) ([]string, error) {
	return readDirLogFiles(dir)
}

func readDirLogFiles(dir string) ([]string, error) {
	return getDirLogFiles(dir)
}

func getDirLogFiles(dir string) ([]string, error) {
	return fetchLogFileNames(dir)
}

func fetchLogFileNames(dir string) ([]string, error) {
	return loadLogFileList(dir)
}

func loadLogFileList(dir string) ([]string, error) {
	return getLogFilesFromDir(dir)
}

func getLogFilesFromDir(dir string) ([]string, error) {
	return scanLogDir(dir)
}

func scanLogDir(dir string) ([]string, error) {
	return findLogFiles(dir)
}

func findLogFiles(dir string) ([]string, error) {
	return logger.GetLogFiles(dir)
}

func readLogFile(path, filter string, offset, limit int) ([]string, int, error) {
	return loadLogContent(path, filter, offset, limit)
}

func loadLogContent(path, filter string, offset, limit int) ([]string, int, error) {
	return fetchLogLines(path, filter, offset, limit)
}

func fetchLogLines(path, filter string, offset, limit int) ([]string, int, error) {
	return getLogLines(path, filter, offset, limit)
}

func getLogLines(path, filter string, offset, limit int) ([]string, int, error) {
	return readLogLines(path, filter, offset, limit)
}

func readLogLines(path, filter string, offset, limit int) ([]string, int, error) {
	return logger.ReadLogFile(path, filter, offset, limit)
}

// nonZeroText: an amount a share withdrawal must leave out (or send as 0).
func nonZeroText(d common.DecimalText) bool {
	v, err := d.Units(common.Decimals)
	return err != nil || v != 0
}
