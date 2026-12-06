package handlers

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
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
// one welcome amount. Empty when it can pay.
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
	if balance < int64(welcomeAmountQWD)*100_000_000 {
		missing = append(missing, fmt.Sprintf("a balance of at least %d QWD (it holds %d base units)", welcomeAmountQWD, balance))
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

// payerMissingFunc is what the welcome payment asks; tests replace it.
var payerMissingFunc = cachedPayerMissing

// cachedPayerMissing is checkPayer, at most once a minute. Without a node
// wallet, or when the node cannot be read, nothing is reported missing: the
// payment then proceeds and the node decides, as before.
func cachedPayerMissing() []string {
	payerMu.Lock()
	defer payerMu.Unlock()
	if !payerCheckedAt.IsZero() && time.Since(payerCheckedAt) < payerCheckTTL {
		return payerLast
	}
	payerLast = checkPayer()
	payerCheckedAt = time.Now()
	return payerLast
}

// CheckPayingWallet is the start-up check (cmd/website main).
func CheckPayingWallet() {
	cachedPayerMissing()
}

func checkPayer() []string {
	wl := NodeWallet
	if wl == nil {
		return nil
	}
	keys, err := nodeKeys(wl)
	if err != nil {
		logger.GetLogger().Println("paying wallet check: the node did not answer PUBA:", err)
		return nil
	}
	acc, _, err := fetchAccount(wl.MainAddress)
	balance := acc.Balance
	if err != nil {
		balance = 0 // no account record yet: nothing was ever paid to it
	}
	SetCurrentEncryptions()
	missing := payerMissing(keys, wl.Account1.Address.ByteValue, wl.Account2.Address.ByteValue, !common.IsPaused(), balance)
	logPayerMissing(wl.MainAddress, missing)
	return missing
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
