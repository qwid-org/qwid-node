package handlers

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"strconv"
	"sync"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/recoveryplan"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/services/transactionServices"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

// The Recovery tab runs what cmd/recoverKey does - prepare, bind, reveal -
// from the browser. Everything secret (the phrase, the recovery secret, the
// old address key) stays in the loaded wallet on this machine: the browser
// only ever sees hashes and the transactions' outcome.

// defaultRecoverySchemes are the built-in schemes, captured at package
// initialisation - before the chain's are installed - because an old
// account's address may come from a key of one of them.
var defaultRecoverySchemes = []string{common.SigName(), common.SigName2()}

// pubaKeys asks the node about identity addr and which of keyIDs are bound
// to another identity (wallet.PUBAPayload).
func pubaKeys(wl *wallet.Wallet, addr common.Address, keyIDs ...common.Address) (wallet.RegisteredKeys, error) {
	return wallet.ParsePUBA(clientrpc.Call(SignMessage(wl, append([]byte("PUBA"), wallet.PUBAPayload(addr, keyIDs...)...))))
}

// planForMainWallet plans the loaded wallet's recovery under the chain's
// current schemes.
func planForMainWallet(wl *wallet.Wallet) (recoveryplan.Plan, error) {
	SetCurrentEncryptions()
	// The wallet's key ids and identity keys too: a reveal into (or, for an
	// address reveal, with) one bound elsewhere could never apply, and
	// recoveryplan refuses it before the secret is public.
	keys, err := pubaKeys(wl, wl.MainAddress, wl.Account1.PublicKey.Address, wl.Account2.PublicKey.Address,
		wl.IdentityKeys[0], wl.IdentityKeys[1])
	if err != nil {
		return recoveryplan.Plan{}, fmt.Errorf("cannot ask the node about this identity: %v", err)
	}
	return recoveryplan.Make(wl, keys, common.IsPaused(), defaultRecoverySchemes)
}

type bindStatus struct {
	Exists    bool  `json:"exists"`
	Height    int64 `json:"height,omitempty"`
	ReadyAt   int64 `json:"readyAt,omitempty"`
	ExpiresAt int64 `json:"expiresAt,omitempty"`
}

func bindOnChain(wl *wallet.Wallet, key [32]byte) bindStatus {
	var b bindStatus
	_ = json.Unmarshal(clientrpc.Call(SignMessage(wl, append([]byte("RBND"), key[:]...))), &b)
	return b
}

func chainHeight(wl *wallet.Wallet) (int64, error) {
	st := statistics.GetStatsManager().Stats
	if err := common.Unmarshal(clientrpc.Call(SignMessage(wl, []byte("STAT"))), common.StatDBPrefix, &st); err != nil {
		return 0, err
	}
	return st.Height, nil
}

// RecoveryStatus says whether the loaded wallet's account needs recovering,
// by which route, and where its bind stands.
func RecoveryStatus(w http.ResponseWriter, r *http.Request) {
	wl := currentWallet()
	if !walletReady(wl) {
		jsonError(w, "Load wallet first", http.StatusBadRequest)
		return
	}
	if !chainTagReady(w) {
		return
	}
	resp := map[string]interface{}{
		"identity":    wl.MainAddress.GetHex(),
		"bindAddress": common.RecoveryBindAddress.GetHex(),
		"delayBlocks": common.RecoveryBindDelayBlocks,
	}
	if h, err := chainHeight(wl); err == nil {
		resp["height"] = h
	}
	p, err := planForMainWallet(wl)
	if err != nil {
		resp["mode"] = "none"
		resp["reason"] = err.Error()
		jsonResponse(w, resp)
		return
	}
	resp["mode"] = map[bool]string{true: "address", false: "commitment"}[p.AddressMode]
	resp["newKey"] = p.NewKey.Address.GetHex()
	resp["newKeyScheme"] = map[bool]string{true: common.SigName(), false: common.SigName2()}[p.SlotPrimary]
	if p.AddressMode {
		resp["oldScheme"] = p.OldScheme
	}
	resp["bindData"] = hex.EncodeToString(p.BindData)
	resp["bind"] = bindOnChain(wl, p.BindKey)
	jsonResponse(w, resp)
}

// recoveryGasPrice: a bind goes at a random low gas price, a reveal at
// common.RecoveryRevealGasPrice (audit 2026-12-05 KEYS-12), so a producer
// that orders by price alone does not leave it behind cheap traffic.
func recoveryGasPrice(recipient common.Address) int64 {
	if bytes.Equal(recipient.GetBytes(), common.RecoveryRevealAddress.GetBytes()) {
		return common.RecoveryRevealGasPrice
	}
	return int64(rand.Intn(0x0000000f)) + 1
}

// recoveryTx builds, signs with signer's key in slot primary and submits a
// recovery transaction.
func recoveryTx(signer *wallet.Wallet, recipient common.Address, opt []byte, pk common.PubKey, primary bool, bind *[32]byte, price int64) (string, error) {
	h, err := chainHeight(signer)
	if err != nil {
		return "", fmt.Errorf("cannot read the chain height: %v", err)
	}
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: signer.MainAddress,
			SendingTime: common.GetCurrentTimeStampInSecond(), Nonce: common.RandomNonce()},
		TxData:   transactionsDefinition.TxData{Recipient: recipient, OptData: opt, Pubkey: pk},
		Height:   h,
		GasPrice: price,
	}
	tx.GasUsage = tx.GasUsageEstimate()
	if err := tx.CalcHashAndSet(); err != nil {
		return "", err
	}
	if err := tx.SignTx(signer, primary); err != nil {
		return "", err
	}
	msg, err := transactionServices.GenerateTransactionMsg([]transactionsDefinition.Transaction{tx}, []byte("tx"), [2]byte{'T', 'T'})
	if err != nil {
		return "", err
	}
	if bind != nil {
		clear(activeRecovery.submission.Message)
		activeRecovery.price = price
		activeRecovery.submission = recoveryplan.Submission{Identity: signer.MainAddress, Key: pk.Address, Primary: primary, Bind: *bind, Height: h, Hash: tx.Hash.GetHex(), Message: msg.GetBytes()}
		return tx.Hash.GetHex(), nil
	}
	if err := clientrpc.SubmitTransaction(SignMessage(signer, append([]byte("TRAN"), msg.GetBytes()...))); err != nil {
		return "", err
	}
	return tx.Hash.GetHex(), nil
}

// RecoveryBind sends phase 1 - the bind - paid and signed by another wallet
// on this machine that can still send (the account being recovered usually
// cannot). That wallet is loaded only to sign and is wiped right after; the
// wallet loaded in the session is untouched.
func RecoveryBind(w http.ResponseWriter, r *http.Request) {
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
	var req struct {
		PayerWallet   int    `json:"payerWallet"`
		PayerPassword string `json:"payerPassword"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PayerWallet < 0 || req.PayerWallet > 255 {
		jsonError(w, "Give the number (0-255) and password of the wallet that pays for the bind", http.StatusBadRequest)
		return
	}
	p, err := planForMainWallet(wl)
	if err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}
	if b := bindOnChain(wl, p.BindKey); b.Exists {
		jsonError(w, fmt.Sprintf("the bind is already on chain (block %d); the reveal is possible from block %d", b.Height, b.ReadyAt), http.StatusConflict)
		return
	}
	payer := wl
	payerNotice := ""
	if uint8(req.PayerWallet) != wl.WalletNumber {
		sigName, sigName2, err := SetCurrentEncryptions()
		if err != nil {
			if r := oqs.KnownAnswerRefusal(); r != nil {
				jsonError(w, r.Error(), http.StatusServiceUnavailable)
				return
			}
			jsonError(w, "Cannot read the chain's signature schemes", http.StatusInternalServerError)
			return
		}
		payer, err = wallet.LoadJSON(uint8(req.PayerWallet), req.PayerPassword, sigName, sigName2)
		if err != nil {
			jsonError(w, "Cannot open the paying wallet: "+err.Error(), http.StatusBadRequest)
			return
		}
		defer payer.Wipe()
		// The paying wallet's file may predate identity addresses: this load
		// moved it, and the bind is paid from its new address.
		if m := payer.AddressMigration(); m != nil {
			payerNotice = m.Notice()
		}
	}
	if bytes.Equal(payer.MainAddress.GetBytes(), wl.MainAddress.GetBytes()) && payer != wl {
		jsonError(w, "The paying wallet is this same identity; choose a wallet that can still send", http.StatusBadRequest)
		return
	}
	txHash, err := recoveryTx(payer, common.RecoveryBindAddress, p.BindData, common.PubKey{}, !common.IsPaused(), nil, recoveryGasPrice(common.RecoveryBindAddress))
	if err != nil {
		msg := "The bind was refused: " + err.Error()
		if payerNotice != "" {
			msg += "\n" + payerNotice
		}
		jsonError(w, msg, http.StatusBadGateway)
		return
	}
	resp := map[string]interface{}{
		"success": true, "txHash": txHash, "payer": payer.MainAddress.GetHex(),
		"message": fmt.Sprintf("Bind sent. The reveal becomes possible %d blocks after it is included.", common.RecoveryBindDelayBlocks),
	}
	if payerNotice != "" {
		resp["migrationNotice"] = payerNotice
	}
	jsonResponse(w, resp)
}

// The local web wallet keeps one signed reveal in memory. Polls identify the
// submission by hash and wallet, so another tab cannot resume a different job.
var activeRecovery struct {
	sync.Mutex
	submission recoveryplan.Submission
	price      int64
}

// Called while holding the exclusive wallet lock, outside all handlers.
func clearRecoverySubmission() {
	clear(activeRecovery.submission.Message)
	activeRecovery.submission = recoveryplan.Submission{}
}

// RecoveryReveal sends phase 2 - the reveal - from the account itself,
// signed by its new key: it registers that key and sets the next commitments.
func RecoveryReveal(w http.ResponseWriter, r *http.Request) {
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
	activeRecovery.Lock()
	defer activeRecovery.Unlock()
	price := common.RecoveryRevealGasPrice
	if raw := r.URL.Query().Get("gasPrice"); raw != "" {
		var err error
		price, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || price < 1 || price > common.MaxGasPrice {
			jsonError(w, "Invalid reveal gas price", 400)
			return
		}
	}
	hash := r.URL.Query().Get("hash")
	s := &activeRecovery.submission
	if hash != "" && (s.Hash != hash || s.Identity != wl.MainAddress) {
		jsonError(w, "The tracked reveal is no longer in this wallet session", http.StatusConflict)
		return
	}
	bump := r.URL.Query().Has("gasPrice") && hash != "" && price > activeRecovery.price
	if bump || (hash == "" && (s.Hash == "" || s.Identity != wl.MainAddress)) {
		p, err := planForMainWallet(wl)
		if err != nil {
			jsonError(w, err.Error(), http.StatusBadRequest)
			return
		}
		if _, err := recoveryTx(wl, common.RecoveryRevealAddress, p.RevealOptData(), p.NewKey, p.SlotPrimary, &p.BindKey, price); err != nil {
			jsonError(w, err.Error(), http.StatusBadGateway)
			return
		}
	}
	hash = s.Hash
	pending, status, err := s.Poll(wl)
	if !pending {
		clear(s.Message)
		*s = recoveryplan.Submission{}
	}
	if err != nil {
		jsonError(w, err.Error(), http.StatusConflict)
		return
	}
	jsonResponse(w, map[string]interface{}{"pending": pending, "txHash": hash, "message": status})
}
