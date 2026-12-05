package handlers

import (
	"bytes"
	"fmt"
	"math/rand"
	"net/http"
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/services/transactionServices"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

// Opening an account (spare rule, consensus): until an identity has a way out
// of a broken signature scheme - a commitment to its spare key's address, or
// both keys registered - the only transaction it may send is a key
// registration. Website wallets used to send nothing of the kind, so every
// transfer, stake, DEX order and token deployment of a new user was dropped by
// the node ("failed to decode or verify"). The website now opens the account
// itself, with the registration the CLI and the web UI send: the key the
// address comes from (or the registered one), to common.RecoveryCommitAddress,
// carrying the spare key's ADDRESS - the spare's public key stays unpublished.

// accountNeedsOpening reports whether the spare rule still refuses everything
// but a key registration from this identity.
func accountNeedsOpening(keys wallet.RegisteredKeys) bool {
	return !keys.HasSpareCover()
}

// openingRegistrationData builds the opening registration for wl and says
// which slot signs it. primaryPaused/secondaryPaused are the chain's scheme
// states; a paused scheme may not set commitments, so no opening is possible
// while the key that would sign belongs to one.
func openingRegistrationData(wl *wallet.Wallet, keys wallet.RegisteredKeys, primaryPaused, secondaryPaused bool) (transactionsDefinition.TxData, bool, error) {
	var registerPrimary bool
	switch {
	case !keys.AnyPrimary && !keys.AnySecondary:
		// The first key must be the one the address is the hash of.
		switch {
		case bytes.Equal(wl.Account1.Address.GetBytes(), wl.MainAddress.GetBytes()):
			registerPrimary = true
		case bytes.Equal(wl.Account2.Address.GetBytes(), wl.MainAddress.GetBytes()):
			registerPrimary = false
		default:
			return transactionsDefinition.TxData{}, false, fmt.Errorf("neither key of this wallet derives its address " +
				"under the chain's current signature schemes, so the account cannot be opened; create a new account")
		}
	case keys.HasPrimary && !primaryPaused:
		registerPrimary = true
	case keys.HasSecondary && !secondaryPaused:
		registerPrimary = false
	default:
		return transactionsDefinition.TxData{}, false, fmt.Errorf("the registered key of this account belongs to a " +
			"paused signature scheme, which may not set a spare commitment; wait until it is un-paused")
	}
	if (registerPrimary && primaryPaused) || (!registerPrimary && secondaryPaused) {
		return transactionsDefinition.TxData{}, false, fmt.Errorf("the key that must open this account belongs to a " +
			"paused signature scheme; wait until it is un-paused")
	}
	// A failed derivation of the recovery commitment (other than "no
	// phrase") stops the opening: sent without C_0, the account would stay
	// without recovery for good (stage 2A, GENESIS-02).
	spare, rec, ok, err := wl.OpeningCommitments(keys, registerPrimary)
	if err != nil {
		return transactionsDefinition.TxData{}, false, err
	}
	if !ok {
		return transactionsDefinition.TxData{}, false, fmt.Errorf("this account already has a recovery commitment " +
			"but no spare key; it cannot be opened from the website")
	}
	pk := wl.Account2.PublicKey
	if registerPrimary {
		pk = wl.Account1.PublicKey
	}
	recipient, opt := transactionsDefinition.CommitmentRegistration(spare, rec)
	return transactionsDefinition.TxData{
		Recipient:                  recipient,
		Amount:                     0,
		OptData:                    opt,
		Pubkey:                     pk,
		LockedAmount:               0,
		ReleasePerBlock:            0,
		DelegatedAccountForLocking: common.GetDelegatedAccountAddress(1),
	}, registerPrimary, nil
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

// ensureAccountOpen sends the opening registration when the account needs one.
// It returns the hash of the registration sent now or still pending ("" when
// the account is open, or when the node cannot say - consensus decides then).
func ensureAccountOpen(wl *wallet.Wallet) (string, error) {
	keys, err := wallet.ParsePUBA(clientrpc.Call(SignMessage(append([]byte("PUBA"), wl.MainAddress.GetBytes()...))))
	if err != nil || !accountNeedsOpening(keys) {
		return "", nil
	}

	openingMu.Lock()
	defer openingMu.Unlock()
	if rec, ok := openingInFlight[wl.MainAddress.ByteValue]; ok && time.Since(rec.at) < openingRetryAfter {
		return rec.hash, nil
	}

	SetCurrentEncryptions()
	txd, signPrimary, err := openingRegistrationData(wl, keys, common.IsPaused(), common.IsPaused2())
	if err != nil {
		return "", err
	}
	tx := transactionsDefinition.Transaction{
		TxData: txd,
		TxParam: transactionsDefinition.TxParam{
			ChainID:     int16(23),
			Sender:      wl.MainAddress,
			SendingTime: common.GetCurrentTimeStampInSecond(),
			Nonce:       common.RandomNonce(),
		},
		GasPrice: int64(rand.Intn(0x0000000f)) + 1,
	}
	reply := clientrpc.Call(SignMessage([]byte("STAT")))
	st := statistics.GetStatsManager().Stats
	if err := common.Unmarshal(reply, common.StatDBPrefix, &st); err != nil {
		return "", fmt.Errorf("failed to get network stats")
	}
	tx.GasUsage = tx.GasUsageEstimate()
	tx.Height = st.Height
	if err := tx.CalcHashAndSet(); err != nil {
		return "", fmt.Errorf("failed to calculate hash")
	}
	if err := tx.SignTx(wl, signPrimary); err != nil {
		return "", fmt.Errorf("failed to sign the key registration")
	}
	msg, err := transactionServices.GenerateTransactionMsg([]transactionsDefinition.Transaction{tx}, []byte("tx"), [2]byte{'T', 'T'})
	if err != nil {
		return "", fmt.Errorf("failed to generate message")
	}
	if err := clientrpc.SubmitTransaction(SignMessage(append([]byte("TRAN"), msg.GetBytes()...))); err != nil {
		return "", fmt.Errorf("key registration rejected by node: %v", err)
	}
	hash := tx.Hash.GetHex()
	openingInFlight[wl.MainAddress.ByteValue] = openingRecord{hash: hash, at: time.Now()}
	logger.GetLogger().Println("opened account", wl.MainAddress.GetHex(), "with key registration", hash)
	return hash, nil
}

// requireOpenAccount is the gate in front of every transaction a user sends:
// true when the account may send; otherwise it has answered the request with
// what happened (registration sent or pending, or why it cannot be).
func requireOpenAccount(w http.ResponseWriter, wl *wallet.Wallet) bool {
	if !chainTagReady(w) {
		return false
	}
	hash, err := ensureAccountOpen(wl)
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
