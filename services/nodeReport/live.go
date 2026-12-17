package nodeReport

import (
	"encoding/hex"
	"os"
	"runtime/debug"
	"time"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/internal/nodereport"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/transactionsPool"
	"github.com/qwid-org/qwid-node/wallet"
)

// buildVersion is the protocol version and, when the binary carries it, the
// commit it was built from.
func buildVersion() string {
	v := common.ProtocolVersion
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			if s.Key == "vcs.revision" && len(s.Value) >= 7 {
				return v + " " + s.Value[:7]
			}
		}
	}
	return v
}

// signingKey is the key this node signs nonces with - a registered key of a
// live scheme - or false when it holds none: such a node reports nothing, as
// it sends no nonce.
func signingKey() (primary bool, scheme string, pub []byte, w *wallet.Wallet, ok bool) {
	w = wallet.GetActiveWallet()
	if w == nil {
		return false, "", nil, nil, false
	}
	p1, p2 := w.Account1.PublicKey.GetBytes(), w.Account2.PublicKey.GetBytes()
	primary, ok = services.SigningSlot(w.MainAddress, true, p1, p2)
	if !ok {
		return false, "", nil, nil, false
	}
	if primary {
		return true, common.SigName(), p1, w, true
	}
	return false, common.SigName2(), p2, w, true
}

// Start begins reporting when STATS_URL is set, and returns at once. A URL the
// node must not report to is logged and nothing is sent.
func Start() {
	cfg, err := configFromEnv(os.Getenv)
	if err != nil {
		logger.GetLogger().Println("WARNING: node reports are off:", err)
		return
	}
	if cfg.url == "" {
		return
	}
	account, err := common.GetIDFromDelegatedAccountAddress(common.GetDelegatedAccount())
	if err != nil || account < 1 || account > 255 {
		logger.GetLogger().Println("WARNING: node reports are off: DELEGATED_ACCOUNT is not 1..255")
		return
	}
	started := time.Now()
	version := buildVersion()
	watch := &tipWatch{}
	go func() {
		// Reads one atomic value: nothing here can fail.
		for range time.Tick(tipSampleEvery) {
			watch.observe(common.GetHeight(), time.Now())
		}
	}()

	collect := func() (nodereport.Report, bool) {
		_, scheme, pub, w, ok := signingKey()
		if !ok {
			return nodereport.Report{}, false
		}
		height, appliedMs := watch.last()
		hash, err := blocks.LoadHashOfBlock(height)
		if err != nil || len(hash) != common.HashLength {
			return nodereport.Report{}, false
		}
		return nodereport.Report{
			Account: int(account), Name: nameOr(cfg.name, int(account)), Operator: w.MainAddress.GetHex(), Scheme: scheme, PubKey: pub,
			Height: height, TipHash: hex.EncodeToString(hash), TipAppliedMs: appliedMs,
			PeersNonce: len(tcpip.GetPeersConnected(tcpip.NonceTopic)),
			PeersTx:    len(tcpip.GetPeersConnected(tcpip.TransactionTopic)),
			PeersSync:  len(tcpip.GetPeersConnected(tcpip.SyncTopic)),
			Syncing:    common.IsSyncing.Load(), Pending: transactionsPool.PoolsTx.NumberOfTransactions(),
			Version: version, UptimeSec: int64(time.Since(started).Seconds()),
		}, true
	}
	sign := func(msg []byte) ([]byte, error) {
		primary, _, _, w, ok := signingKey()
		if !ok {
			return nil, services.ErrSigningKeyUnreadable
		}
		sig, err := w.Sign(msg, primary)
		if err != nil {
			return nil, err
		}
		return sig.GetBytes(), nil
	}
	r := newReporter(cfg.url, collect, sign)
	logger.GetLogger().Printf("node reports: sending to %s every %s as delegated account %d", cfg.url, reportEvery, account)
	go func() {
		var lastLogged time.Time
		for range time.Tick(reportEvery) {
			if err := r.sendOnce(); err != nil && time.Since(lastLogged) >= time.Minute {
				lastLogged = time.Now()
				logger.GetLogger().Println("node report not delivered:", err)
			}
		}
	}()
}
