package handlers

import (
	"errors"
	"fmt"

	"github.com/qwid-org/qwid-node/account"
	"strings"
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

// The paying wallet (final review client I4). Since stage 2B the site's node
// wallet has a new (identity) address: until it is funded there and opened on
// chain, every welcome payment is refused by the node, and users were told
// "try again later" for a reason that never passes by itself. The wallet is
// checked at start-up and before a welcome payment (cached for a minute); what
// it lacks is logged once as a WARNING naming the address, and the user is
// told that the welcome payment is deferred.

// payerMissing lists what the paying wallet lacks to pay one welcome amount:
// spare cover (the spare rule refuses everything but a key registration), its
// own key of the live scheme registered (it signs in that slot), a balance of
// one welcome amount and its fee (stage 2C task 1, M-5: with the amount alone
// the node refused the payment after the claim was recorded). Empty when it
// can pay.
func payerMissing(keys wallet.RegisteredKeys, own1, own2 [common.AddressLength]byte, primaryLive bool, balance int64) []string {
	var missing []string
	if !keys.HasSpareCover() {
		missing = append(missing, "an opening registration (no spare cover: the node refuses its payments)")
	}
	own, slot := own2, "secondary"
	if primaryLive {
		own, slot = own1, "primary"
	}
	if !keys.HasKey(own, primaryLive) {
		missing = append(missing, "its own key of the live ("+slot+") scheme registered")
	}
	if need := int64(welcomeAmountQWD)*100_000_000 + welcomeMaxFee(); balance < need {
		missing = append(missing, fmt.Sprintf("a balance of at least %d QWD and the fee, %d base units (it holds %d)",
			welcomeAmountQWD, need, balance))
	}
	return missing
}

const payerCheckTTL = time.Minute

var (
	payerMu        sync.Mutex
	payerCheckedAt time.Time
	payerLast      []string
	payerLogged    string
)

// payerBalance is the paying wallet's balance from fetchAccount's answer: 0
// for an address without an account record (nothing was ever paid to it),
// unknown when the node did not answer (M-6: read as 0, a transient timeout
// deferred payments and logged the WARNING for a minute).
func payerBalance(acc account.Account, err error) (balance int64, known bool) {
	switch {
	case err == nil:
		return acc.Balance, true
	case errors.Is(err, errAccountTimeout):
		return 0, false
	}
	return 0, true
}

// checkPayerFunc is checkPayer; tests replace it.
var checkPayerFunc = checkPayer

// payerMissingFunc is what the welcome payment asks; tests replace it.
var payerMissingFunc = cachedPayerMissing

// cachedPayerMissing is checkPayer, at most once a minute. Without a node
// wallet, or when the node cannot be read, nothing is reported missing: the
// payment then proceeds and the node decides, as before - and such an
// unknown state is not cached, so the next payment asks again.
func cachedPayerMissing() []string {
	payerMu.Lock()
	defer payerMu.Unlock()
	if !payerCheckedAt.IsZero() && time.Since(payerCheckedAt) < payerCheckTTL {
		return payerLast
	}
	missing, known := checkPayerFunc()
	if !known {
		return nil
	}
	payerLast, payerCheckedAt = missing, time.Now()
	return payerLast
}

// CheckPayingWallet is the start-up check (cmd/website main).
func CheckPayingWallet() {
	cachedPayerMissing()
}

// checkPayer says what the paying wallet lacks; known is false when the
// node did not answer (nothing is reported then).
func checkPayer() (missing []string, known bool) {
	wl := NodeWallet
	if wl == nil {
		// Stage 3E section 6: after a known-answer refusal the website runs
		// without its paying wallet; payments are deferred, never attempted.
		if r := oqs.KnownAnswerRefusal(); r != nil {
			return []string{"the paying wallet, not loaded: " + r.Error()}, true
		}
		return nil, true
	}
	keys, err := nodeKeys(wl)
	if err != nil {
		logger.GetLogger().Println("paying wallet check: the node did not answer PUBA:", err)
		return nil, false
	}
	balance, known := payerBalance(fetchAccountBalance(wl.MainAddress))
	if !known {
		logger.GetLogger().Println("paying wallet check: the node did not answer DETS")
		return nil, false
	}
	SetCurrentEncryptions()
	missing = payerMissing(keys, wl.Account1.Address.ByteValue, wl.Account2.Address.ByteValue, !common.IsPaused(), balance)
	logPayerMissing(wl.MainAddress, missing)
	return missing, true
}

// fetchAccountBalance is fetchAccount without the raw bytes.
func fetchAccountBalance(addr common.Address) (account.Account, error) {
	acc, _, err := fetchAccount(addr)
	return acc, err
}

// logPayerMissing writes the WARNING once per distinct state (and a line when
// the wallet becomes ready again).
func logPayerMissing(addr common.Address, missing []string) {
	state := strings.Join(missing, "; ")
	if state == payerLogged {
		return
	}
	payerLogged = state
	if state == "" {
		logger.GetLogger().Println("paying wallet", addr.GetHex(), "is ready for welcome payments")
		return
	}
	msg := "WARNING: the paying wallet " + addr.GetHex() + " cannot pay welcome QWD; it lacks: " + state +
		". Fund this address and open it (send it QWD, then log in to the web UI with this wallet and use \"Register Key\", or send any transaction from the website with it); welcome payments are deferred meanwhile."
	logger.GetLogger().Println(msg)
	fmt.Println(msg)
}

// welcomeDeferredMessage is what the user is told while the paying wallet
// cannot pay.
const welcomeDeferredMessage = "The welcome payment is deferred: the site's paying wallet is not ready yet. " +
	"Log in later and use \"Claim welcome QWD\"."

// welcomeMaxFee is the highest fee a welcome payment declares: its gas
// estimate at the highest gas price buildWelcomeTransaction draws (M-5).
func welcomeMaxFee() int64 {
	var to common.Address
	to.ByteValue[0] = 1 // an ordinary address: a plain transfer
	tx := transactionsDefinition.Transaction{TxData: transactionsDefinition.TxData{Recipient: to,
		Amount: int64(welcomeAmountQWD) * 100_000_000}}
	return welcomeMaxGasPrice * tx.GasUsageEstimate()
}
