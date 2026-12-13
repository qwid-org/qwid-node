package handlers

import (
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/keyactions"
	"github.com/qwid-org/qwid-node/logger"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/services/transactionServices"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

// Opening an account (spare rule, consensus): until an identity has a way out
// of a broken signature scheme - a commitment to its spare key's address, or
// both keys registered - the only transaction it may send is a key
// registration. Website wallets used to send nothing of the kind, so every
// transfer, stake, DEX order and token deployment of a new user was dropped by
// the node ("failed to decode or verify"). The website now opens the account
// itself, with the registration every front end sends (keyactions): the
// identity key of a live scheme, to common.RecoveryCommitAddress, naming the
// other identity key's ADDRESS as the spare - the spare's public key stays
// unpublished.

// accountNeedsOpening reports whether the spare rule still refuses everything
// but a key registration from this identity.
func accountNeedsOpening(keys wallet.RegisteredKeys) bool {
	return !keys.HasSpareCover()
}

// openingInFlight remembers the opening registrations sent recently, so a
// user clicking again while the first one waits for its block does not pay
// for a second one.
var (
	openingMu       sync.Mutex
	openingInFlight = map[[common.AddressLength]byte]openingRecord{}
)

type openingRecord struct {
	hash string
	at   time.Time
}

const openingRetryAfter = 2 * time.Minute

// nodeKeys asks the node (PUBA) which keys and commitments wl's identity
// has, and which of wl's two keys are bound to another identity.
func nodeKeys(wl *wallet.Wallet) (wallet.RegisteredKeys, error) {
	return wallet.ParsePUBA(clientrpc.Call(SignMessage(keyactions.PUBARequest(wl))))
}

// buildKeyAction builds act for wl (keyactions.Build: proof of possession,
// gas, hold fee from the sender's public account record and keys), unsigned.
func buildKeyAction(wl *wallet.Wallet, act keyactions.Action, keys wallet.RegisteredKeys, acctRaw []byte) (transactionsDefinition.Transaction, error) {
	height, err := nodeHeight()
	if err != nil {
		return transactionsDefinition.Transaction{}, fmt.Errorf("failed to get network stats")
	}
	return keyactions.Build(wl, act, keys, height, acctRaw)
}

// submitKeyAction builds act (buildKeyAction), signs it in act's slot and
// hands it to the node. It returns the transaction hash.
func submitKeyAction(wl *wallet.Wallet, act keyactions.Action, keys wallet.RegisteredKeys, acctRaw []byte) (string, error) {
	tx, err := signedKeyAction(wl, act, keys, acctRaw)
	if err != nil {
		return "", err
	}
	if _, err := sendKeyAction(tx); err != nil {
		return "", err
	}
	return tx.Hash.GetHex(), nil
}

// signedKeyAction builds act (buildKeyAction) and signs it in act's slot.
func signedKeyAction(wl *wallet.Wallet, act keyactions.Action, keys wallet.RegisteredKeys, acctRaw []byte) (transactionsDefinition.Transaction, error) {
	tx, err := buildKeyAction(wl, act, keys, acctRaw)
	if err != nil {
		return tx, err
	}
	if err := tx.SignTx(wl, act.SignPrimary); err != nil {
		return tx, fmt.Errorf("failed to sign the key registration")
	}
	return tx, nil
}

// sendKeyAction hands tx to the node; refused reports that the node did not
// take it (keyactions.DefiniteRefusal), so sending again cannot pay twice.
func sendKeyAction(tx transactionsDefinition.Transaction) (refused bool, err error) {
	msg, err := transactionServices.GenerateTransactionMsg([]transactionsDefinition.Transaction{tx}, []byte("tx"), [2]byte{'T', 'T'})
	if err != nil {
		return true, fmt.Errorf("failed to generate message")
	}
	if err := clientrpc.SubmitTransaction(SignMessage(append([]byte("TRAN"), msg.GetBytes()...))); err != nil {
		text, again := keyactions.SubmitFailure(err) // says whether sending again is safe (COORD-04)
		return again, errors.New("key registration: " + text)
	}
	return false, nil
}

// accountRecord is the node's record of the sender, read publicly
// (fetchAccount): it tells an escrow/multisig account (no recovery commitment
// in its opening, a hold on a commitment change). None yet means no policy.
func accountRecord(wl *wallet.Wallet) []byte {
	_, raw, _ := fetchAccount(wl.MainAddress)
	return raw
}

// ensureAccountOpen sends the opening registration when the account needs one
// (keyactions.AccountOpening: the identity key of a live scheme, its partner
// id and, when permitted, the wallet recovery commitment). It returns
// the hash of the registration sent now or still pending ("" when the account
// is open, or when the node cannot say - consensus decides then). It is signed
// at price, the gas price of the request that needs it (0: the default,
// COORD-04). name is the session's account - a released one included - whose
// entry records the opening; it must hold wl's address.
func ensureAccountOpen(name string, wl *wallet.Wallet, price int64) (string, error) {
	keys, err := nodeKeys(wl)
	if err != nil || !accountNeedsOpening(keys) {
		return "", nil
	}
	hash, err := openOnce(wl.MainAddress.ByteValue, func() (string, error) {
		e := Users.GetEntry(name)
		if e == nil || e.Address != wl.MainAddress.GetHex() {
			return "", fmt.Errorf("cannot record the key registration: the account %q does not hold this wallet", name)
		}
		gen, addr, prev := e.CreatedAt, e.Address, e.OpeningTxHash
		if hash, err := pendingOpening(name); err != nil || hash != "" {
			return hash, err
		}
		act, raw, err := openingAction(wl, keys, price)
		if err != nil {
			return "", err
		}
		tx, err := signedKeyAction(wl, act, keys, raw)
		if err != nil {
			return "", err
		}
		// Recorded before it is sent (as the welcome claim, AUD-M2): a stop
		// in between leaves a record of nothing sent, which only waits out
		// its window - never a second opening beside a first. The record
		// matches the account checked above, so a name registered again in
		// between is left untouched and this opening is not sent.
		recorded := tx.Hash.GetHex()
		if err := Users.RecordOpening(name, recorded, tx.Height, gen, addr, prev); err != nil {
			return "", fmt.Errorf("cannot record the key registration: %w", err)
		}
		if refused, err := sendKeyAction(tx); err != nil {
			if refused {
				_ = Users.RecordOpening(name, "", 0, gen, addr, recorded)
			}
			return "", err
		}
		return recorded, nil
	})
	if err == nil && hash != "" {
		logger.GetLogger().Println("opened account", wl.MainAddress.GetHex(), "with key registration", hash)
	}
	return hash, err
}

// pendingOpening is the opening last sent for account name (users.json) while
// it may still land (WEB-14): the node holds it, or does not know it and a
// block that includes it may still be adopted - another node may include it.
// A second opening beside it would land as a commitment change: a second fee
// and a restarted maturity of the recovery commitment. "" when there is none.
func pendingOpening(name string) (string, error) {
	hash, height := Users.OpeningOf(name)
	raw, err := hex.DecodeString(hash)
	if hash == "" || err != nil || len(raw) != common.HashLength {
		return "", nil
	}
	var h common.Hash
	copy(h[:], raw)
	loc, now, err := welcomeLookupFunc(h)
	if err != nil {
		return "", fmt.Errorf("cannot check the key registration sent before: %w", err)
	}
	if (loc == "" || loc == "pool_db") && common.NeverIncludable(height, now) {
		return "", nil
	}
	return hash, nil
}

// openingAction plans the opening registration of wl at price
// (keyactions.AccountOpening), with the sender's account record.
func openingAction(wl *wallet.Wallet, keys wallet.RegisteredKeys, price int64) (keyactions.Action, []byte, error) {
	SetCurrentEncryptions()
	raw := accountRecord(wl)
	policy, err := keyactions.PolicyAccount(raw, wl.MainAddress)
	if err != nil {
		return keyactions.Action{}, nil, err
	}
	act, err := keyactions.AccountOpening(wl, keys, policy, common.IsPaused(), common.IsPaused2())
	act.GasPrice = price
	return act, raw, err
}

// openGate is requireOpenAccount for a request that may be a quote
// (COORD-04): a quote sends nothing, and for an account that still needs
// opening it answers the opening's quote ("opening": true) - the registration
// the real request sends first, at the same price.
func openGate(w http.ResponseWriter, sess *Session, price int64, quote bool) bool {
	wl := sess.Wallet
	if !quote {
		return requireOpenAccount(w, sess, price)
	}
	if !chainTagReady(w) {
		return false
	}
	keys, err := nodeKeys(wl)
	if err != nil || !accountNeedsOpening(keys) {
		return true
	}
	act, raw, err := openingAction(wl, keys, price)
	var tx transactionsDefinition.Transaction
	if err == nil {
		tx, err = buildKeyAction(wl, act, keys, raw)
	}
	if err != nil {
		JsonError(w, "Your account is not yet registered on the chain and could not be registered: "+err.Error(),
			http.StatusBadRequest)
		return false
	}
	q := keyactions.Quote(tx)
	q["opening"] = true
	JsonResponse(w, q)
	return false
}

// errOpeningInFlight: another request of the identity is sending its opening.
var errOpeningInFlight = errors.New("its key registration is being sent now")

// openOnce runs send for identity id unless an opening of it is being sent or
// was sent within openingRetryAfter (then: that one's hash). WEB-13:
// openingMu covers only the map - a placeholder marks the opening in flight -
// so one identity's node calls never hold another's.
func openOnce(id [common.AddressLength]byte, send func() (string, error)) (string, error) {
	openingMu.Lock()
	if rec, ok := openingInFlight[id]; ok && time.Since(rec.at) < openingRetryAfter {
		openingMu.Unlock()
		if rec.hash == "" {
			return "", errOpeningInFlight
		}
		return rec.hash, nil
	}
	openingInFlight[id] = openingRecord{at: time.Now()}
	openingMu.Unlock()
	hash := ""
	defer func() { // also on a panic: a failed send leaves no placeholder
		openingMu.Lock()
		if hash == "" {
			delete(openingInFlight, id)
		} else {
			openingInFlight[id] = openingRecord{hash: hash, at: time.Now()}
		}
		openingMu.Unlock()
	}()
	hash, err := send()
	if err != nil {
		hash = ""
	}
	return hash, err
}

// requireOpenAccount is the gate in front of every transaction a user sends:
// true when the account may send; otherwise it has answered the request with
// what happened (registration sent or pending, or why it cannot be). An
// opening is signed at price, the request's own gas price.
func requireOpenAccount(w http.ResponseWriter, sess *Session, price int64) bool {
	if !chainTagReady(w) {
		return false
	}
	hash, err := ensureAccountOpen(sess.Username, sess.Wallet, price)
	if errors.Is(err, errOpeningInFlight) {
		JsonError(w, "Your account's key registration is being sent. Wait about 20 seconds, then repeat this operation.",
			http.StatusConflict)
		return false
	}
	if err != nil {
		JsonError(w, "Your account is not yet registered on the chain and could not be registered: "+err.Error(),
			http.StatusBadRequest)
		return false
	}
	if hash == "" {
		return true
	}
	JsonError(w, "Your account is not yet registered on the chain, so its key registration was sent first (tx "+
		hash+", fee only). Wait about 20 seconds until it is in a block, then repeat this operation.",
		http.StatusConflict)
	return false
}

// RegisterKey is the "Register key" action (POST /api/register-key): the one
// way the website adds a key (KEYS-09). An unopened account is opened; an
// opened one registers the wallet's key the chain does not hold yet: the
// committed spare by itself (never voidable), any other key vouched for by its
// registered key of the other, live slot (keyactions.RegisterKey).
func RegisterKey(w http.ResponseWriter, r *http.Request) {
	registerKeyAction(w, r, false)
}

func SetRecoveryCommitment(w http.ResponseWriter, r *http.Request) {
	registerKeyAction(w, r, true)
}

func registerKeyAction(w http.ResponseWriter, r *http.Request, recovery bool) {
	if r.Method != http.MethodPost {
		JsonError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	sess := GetSession(r.Context())
	if sess == nil || sess.Wallet == nil {
		JsonError(w, "Wallet not loaded", http.StatusBadRequest)
		return
	}
	if !chainTagReady(w) {
		return
	}
	price, ok := bodyGasPrice(w, r)
	if !ok {
		return
	}
	wl := sess.Wallet
	keys, err := nodeKeys(wl)
	if err != nil {
		JsonError(w, "The node did not say which keys are registered; try again", http.StatusBadGateway)
		return
	}
	SetCurrentEncryptions()
	raw := accountRecord(wl)
	policy, err := keyactions.PolicyAccount(raw, wl.MainAddress)
	if err != nil {
		JsonError(w, "Invalid account reply: "+err.Error(), http.StatusBadGateway)
		return
	}
	var act keyactions.Action
	if recovery {
		reply := clientrpc.Call(clientrpc.SignRequest(wl, append([]byte("PEND"), wl.MainAddress.GetBytes()...)))
		hash, pendErr := keyactions.PendingCommitmentChange(reply, wl.MainAddress)
		if pendErr != nil {
			JsonError(w, pendErr.Error(), http.StatusBadGateway)
			return
		}
		if hash != "" {
			JsonError(w, keyactions.PendingCommitmentRefusal(hash), http.StatusConflict)
			return
		}
		act, err = keyactions.SetRecoveryCommitment(wl, keys, common.IsPaused(), common.IsPaused2())
	} else {
		act, err = keyactions.RegisterKey(wl, keys, policy, common.IsPaused(), common.IsPaused2())
	}
	if err != nil {
		JsonError(w, "Not sent: "+err.Error(), http.StatusBadRequest)
		return
	}
	if act.Kind == keyactions.Opening {
		// One opening at a time, shared with the automatic one.
		hash, err := ensureAccountOpen(sess.Username, wl, price)
		if err != nil {
			JsonError(w, "Key registration failed: "+err.Error(), http.StatusBadRequest)
			return
		}
		if hash == "" {
			JsonError(w, "Your account is already open; try again to register your other key.", http.StatusConflict)
			return
		}
		JsonResponse(w, map[string]string{"success": "true", "txHash": hash, "kind": string(act.Kind),
			"message": act.Note + " Wait about 20 seconds until it is in a block before sending QWD."})
		return
	}
	act.GasPrice = price
	hash, err := submitKeyAction(wl, act, keys, raw)
	if err != nil {
		JsonError(w, "Key registration failed: "+err.Error(), http.StatusBadRequest)
		return
	}
	logger.GetLogger().Println("key registration", act.Kind, "for", wl.MainAddress.GetHex(), "sent:", hash)
	JsonResponse(w, map[string]string{"success": "true", "txHash": hash, "kind": string(act.Kind),
		"message": act.Note + " Wait about 20 seconds until it is in a block."})
}
