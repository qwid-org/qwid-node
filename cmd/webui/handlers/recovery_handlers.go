package handlers

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"sync"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/keyactions"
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

// recoveryCall asks the node as the loaded wallet.
func recoveryCall(wl *wallet.Wallet) func(string, []byte) []byte {
	return func(op string, data []byte) []byte {
		return clientrpc.Call(SignMessage(wl, append([]byte(op), data...)))
	}
}

// planForMainWallet plans the loaded wallet's recovery under the chain's
// current schemes and picks its bind attempt (recoveryplan.Prepare): st is
// where that bind stands, next the node's next block.
func planForMainWallet(wl *wallet.Wallet) (p recoveryplan.Plan, st recoveryplan.BindState, next int64, err error) {
	SetCurrentEncryptions()
	// The wallet's key ids and identity keys too: a reveal into (or, for an
	// address reveal, with) one bound elsewhere could never apply, and
	// recoveryplan refuses it before the secret is public.
	keys, err := pubaKeys(wl, wl.MainAddress, wl.Account1.PublicKey.Address, wl.Account2.PublicKey.Address,
		wl.IdentityKeys[0], wl.IdentityKeys[1])
	if err != nil {
		return p, st, 0, fmt.Errorf("cannot ask the node about this identity: %v", err)
	}
	h, err := chainHeight(wl)
	if err != nil {
		return p, st, 0, fmt.Errorf("cannot read the chain height: %v", err)
	}
	p, st, err = recoveryplan.Prepare(wl, keys, common.IsPaused(), defaultRecoverySchemes, recoveryCall(wl), h+1)
	return p, st, h + 1, err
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
		"identity":       wl.MainAddress.Text(),
		"identityHex":    wl.MainAddress.GetHex(),
		"bindAddress":    common.RecoveryBindAddress.Text(),
		"bindAddressHex": common.RecoveryBindAddress.GetHex(),
		"delayBlocks":    common.RecoveryBindDelayBlocks,
	}
	if h, err := chainHeight(wl); err == nil {
		resp["height"] = h
	}
	p, st, next, err := planForMainWallet(wl)
	if err != nil {
		resp["mode"] = "none"
		resp["reason"] = err.Error()
		jsonResponse(w, resp)
		return
	}
	v := st.Verdict(p.Commit, next)
	resp["mode"] = map[bool]string{true: "address", false: "commitment"}[p.AddressMode]
	resp["newKey"], resp["newKeyHex"] = common.KeyIDText(p.NewKey.Address.ByteValue), p.NewKey.Address.GetHex()
	resp["newKeyScheme"] = map[bool]string{true: common.SigName(), false: common.SigName2()}[p.SlotPrimary]
	if p.AddressMode {
		resp["oldScheme"] = p.OldScheme
	}
	resp["bindData"] = hex.EncodeToString(p.BindData)
	resp["bind"] = st
	resp["verdict"] = v.String()
	resp["bindNote"] = st.Describe(v, p.Commit, next)
	gas := (&transactionsDefinition.Transaction{TxData: transactionsDefinition.TxData{Recipient: common.RecoveryRevealAddress,
		OptData: p.RevealOptData(), Pubkey: p.NewKey}}).GasUsageEstimate()
	resp["fundingAdvice"] = recoveryplan.FundingAdvice(wl.MainAddress, gas, common.RecoveryRevealGasPrice, common.MaxGasPrice)
	jsonResponse(w, resp)
}

// recoveryGasPrice: a bind goes at the wallets' default gas price
// (keyactions.GasPrice, G7), a reveal starts at
// common.RecoveryRevealGasPrice (audit 2026-12-05 KEYS-12), so a producer
// that orders by price alone does not leave it behind cheap traffic.
func recoveryGasPrice(recipient common.Address) int64 {
	if bytes.Equal(recipient.GetBytes(), common.RecoveryRevealAddress.GetBytes()) {
		return common.RecoveryRevealGasPrice
	}
	p, _ := keyactions.GasPrice("")
	return p
}

// signedRecoveryTx signs a recovery transaction at price for height with
// signer's key in slot primary and returns it with its TRAN body.
func signedRecoveryTx(signer *wallet.Wallet, recipient common.Address, opt []byte, pk common.PubKey, primary bool, price, height int64) (transactionsDefinition.Transaction, []byte, error) {
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: signer.MainAddress,
			SendingTime: common.GetCurrentTimeStampInSecond(), Nonce: common.RandomNonce()},
		TxData:   transactionsDefinition.TxData{Recipient: recipient, OptData: opt, Pubkey: pk},
		Height:   height,
		GasPrice: price,
	}
	tx.GasUsage = tx.GasUsageEstimate()
	if err := tx.CalcHashAndSet(); err != nil {
		return tx, nil, err
	}
	if err := tx.SignTx(signer, primary); err != nil {
		return tx, nil, err
	}
	msg, err := transactionServices.GenerateTransactionMsg([]transactionsDefinition.Transaction{tx}, []byte("tx"), [2]byte{'T', 'T'})
	if err != nil {
		return tx, nil, err
	}
	return tx, msg.GetBytes(), nil
}

// startReveal signs plan p's reveal with the loaded wallet's new key and hands
// it to activeRecovery, which sends it and signs it again at a higher price
// while it waits (fix plan 02) - for as long as this session holds the
// wallet: logout, idle expiry or another session clears it
// (clearRecoverySubmission).
func startReveal(wl *wallet.Wallet, p recoveryplan.Plan, price int64) error {
	h, err := chainHeight(wl)
	if err != nil {
		return fmt.Errorf("cannot read the chain height: %v", err)
	}
	opt, pk, primary := p.RevealOptData(), p.NewKey, p.SlotPrimary
	recipient := common.RecoveryRevealAddress
	tx, msg, err := signedRecoveryTx(wl, recipient, opt, pk, primary, price, h)
	if err != nil {
		return err
	}
	clear(activeRecovery.submission.Message)
	activeRecovery.submission = recoveryplan.Submission{Identity: wl.MainAddress, Key: pk.Address, Primary: primary, Bind: p.BindKey,
		Commit: p.Commit, Height: h, Hash: tx.Hash.GetHex(), Message: msg, Price: tx.GasPrice, GasUsage: tx.GasUsage, MaxPrice: common.MaxGasPrice,
		Resign: func(price, height int64) (string, []byte, error) {
			t, m, err := signedRecoveryTx(wl, recipient, opt, pk, primary, price, height)
			return t.Hash.GetHex(), m, err
		}}
	return nil
}

// RecoveryBind sends phase 1 - the bind - paid and signed by another wallet
// on this machine that can still send (the account being recovered usually
// cannot). That wallet is loaded only to sign the bind in advance at doubling
// gas prices (recoveryplan.BindLadder, KEYS-12) and is wiped right after; the
// page then polls with ?poll=1 while the copies are sent, until the bind is on
// chain. A bind that would have to wait for a new bind epoch (~14 days) is
// left to cmd/recoverKey, which can stay running that long.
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
	activeRecovery.Lock()
	defer activeRecovery.Unlock()
	if r.URL.Query().Get("poll") != "" {
		l := activeRecovery.bind
		if l == nil || l.Identity != wl.MainAddress {
			jsonError(w, "No bind is being sent in this wallet session", http.StatusConflict)
			return
		}
		pending, status, err := l.Poll(recoveryCall(wl))
		if !pending {
			activeRecovery.bind = nil
		}
		if err != nil {
			jsonError(w, err.Error(), http.StatusConflict)
			return
		}
		jsonResponse(w, map[string]interface{}{"pending": pending, "message": status})
		return
	}
	var req struct {
		PayerWallet   int    `json:"payerWallet"`
		PayerPassword string `json:"payerPassword"`
		MaxBindSpend  string `json:"maxBindSpend"` // QWD: the most every copy of the bind may cost together
		Confirm       bool   `json:"confirm"`      // false: only say what the bind can cost
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.PayerWallet < 0 || req.PayerWallet > 255 {
		jsonError(w, "Give the number (0-255) and password of the wallet that pays for the bind", http.StatusBadRequest)
		return
	}
	// Every copy a block includes pays its fee (review L1): the user sets the
	// total, sees what the copies cost within it and confirms before any is sent.
	spendF, err := strconv.ParseFloat(req.MaxBindSpend, 64)
	maxSpend, err2 := common.CoinToBaseUnitsChecked(spendF)
	if err != nil || err2 != nil || maxSpend <= 0 {
		jsonError(w, "Give the most the bind may cost in total, in QWD", http.StatusBadRequest)
		return
	}
	p, st, next, err := planForMainWallet(wl)
	if err != nil {
		jsonError(w, err.Error(), http.StatusBadRequest)
		return
	}
	switch v := st.Verdict(p.Commit, next); v {
	case recoveryplan.BindCounts:
		jsonError(w, "The bind is already on chain: "+st.Describe(v, p.Commit, next), http.StatusConflict)
		return
	case recoveryplan.BindHold:
		jsonError(w, "Nothing sent: "+st.Describe(v, p.Commit, next)+". The web UI cannot keep a bind waiting that long: on this machine run "+
			"go run ./cmd/recoverKey bind -wallet <paying wallet> -max-bind-spend <QWD> -data "+hex.EncodeToString(p.BindData)+
			" - it signs the bind now and sends it at that block - and keep it running until the bind is on chain.", http.StatusConflict)
		return
	case recoveryplan.BindBurned, recoveryplan.BindNotInForce:
		jsonError(w, "Nothing sent: "+st.Describe(v, p.Commit, next), http.StatusBadRequest)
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
	var acc account.Account
	if err := acc.ReadReply(recoveryCall(wl)("ACCT", payer.MainAddress.GetBytes())); err != nil {
		jsonError(w, "Cannot read the paying account: "+err.Error(), http.StatusBadGateway)
		return
	}
	primary := !common.IsPaused()
	probe := transactionsDefinition.Transaction{TxData: transactionsDefinition.TxData{Recipient: common.RecoveryBindAddress, OptData: p.BindData}}
	gas, start, budget := probe.GasUsageEstimate(), recoveryGasPrice(common.RecoveryBindAddress), min(acc.Balance, maxSpend)
	if !req.Confirm {
		prices, total := recoveryplan.LadderPrices(gas, start, common.MaxGasPrice, budget)
		if len(prices) == 0 {
			jsonError(w, "Nothing sent: one copy of the bind costs more than the paying account holds or your limit allows", http.StatusBadRequest)
			return
		}
		jsonResponse(w, map[string]interface{}{"success": true, "confirm": true, "payer": payer.MainAddress.Text(), "payerHex": payer.MainAddress.GetHex(),
			"message": "Nothing sent yet. The bind is " + recoveryplan.LadderCost(gas, prices, total) +
				". A copy at a higher price is sent every 3 blocks while none is on chain; each copy a block includes pays its fee."})
		return
	}
	l, err := recoveryplan.SignBindLadder(wl.MainAddress, p.Commit, p.BindKey, next, gas, start, common.MaxGasPrice, budget,
		func(price, height int64) ([]byte, error) {
			_, msg, err := signedRecoveryTx(payer, common.RecoveryBindAddress, p.BindData, common.PubKey{}, primary, price, height)
			return msg, err
		})
	if err != nil {
		msg := "The bind was not signed: " + err.Error()
		if payerNotice != "" {
			msg += "\n" + payerNotice
		}
		jsonError(w, msg, http.StatusBadRequest)
		return
	}
	if activeRecovery.bind != nil {
		activeRecovery.bind.Wipe()
	}
	activeRecovery.bind = l
	pending, status, err := l.Poll(recoveryCall(wl))
	if !pending {
		activeRecovery.bind = nil
	}
	if err != nil {
		jsonError(w, err.Error(), http.StatusConflict)
		return
	}
	resp := map[string]interface{}{
		"success": true, "pending": pending, "payer": payer.MainAddress.Text(), "payerHex": payer.MainAddress.GetHex(), "message": status,
		"plan": l.Plan(st, next) + " Keep this tab open and stay logged in.",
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
	bind       *recoveryplan.BindLadder // the bind's signed copies, while they are sent
}

// Called while holding the exclusive wallet lock, outside all handlers.
func clearRecoverySubmission() {
	clear(activeRecovery.submission.Message)
	activeRecovery.submission = recoveryplan.Submission{}
	if activeRecovery.bind != nil {
		activeRecovery.bind.Wipe()
		activeRecovery.bind = nil
	}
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
	bump := r.URL.Query().Has("gasPrice") && hash != "" && price > s.Price
	if bump || (hash == "" && (s.Hash == "" || s.Identity != wl.MainAddress)) {
		p, st, next, err := planForMainWallet(wl)
		if err != nil {
			jsonError(w, err.Error(), http.StatusBadRequest)
			return
		}
		// KEYS-12: no reveal is signed for a bind that cannot count.
		if v := st.Verdict(p.Commit, next); v != recoveryplan.BindCounts {
			jsonError(w, "The reveal was not signed: "+st.Describe(v, p.Commit, next), http.StatusConflict)
			return
		}
		if err := startReveal(wl, p, price); err != nil {
			jsonError(w, err.Error(), http.StatusBadGateway)
			return
		}
	}
	pending, status, err := s.Poll(wl)
	hash = s.Hash // the body Poll signed again, if it did: the page polls with it next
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
