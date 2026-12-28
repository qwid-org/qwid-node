package main

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	_ "net/http/pprof"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/oracles"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/transactionsPool"
	"github.com/qwid-org/qwid-node/wallet"
	"golang.org/x/term"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/genesis"
	serverrpc "github.com/qwid-org/qwid-node/rpc/server"
	"github.com/qwid-org/qwid-node/services/nodeReport"
	nonceService "github.com/qwid-org/qwid-node/services/nonceService"
	syncServices "github.com/qwid-org/qwid-node/services/syncService"
	"github.com/qwid-org/qwid-node/services/transactionServices"
	"github.com/qwid-org/qwid-node/tcpip"
)

func main() {
	hardenErr := hardenProcess() // HOSTSUPPLY-16: before the password is read
	var err error
	// Logging is always on (DEVNET-04); -log is accepted and ignored.
	logger.InitLogger()
	if hardenErr != nil {
		logger.GetLogger().Println("WARNING: cannot keep the wallet out of core dumps:", hardenErr)
	}
	defer logger.CloseLogger()
	// Before the database is opened: a mistyped option changes nothing.
	walletNumber, args, err := takeWalletArg(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		logger.GetLogger().Fatalf("FATAL: %v", err)
	}
	// Stage 3E section 6 (CRYPTOIMPL-04/-05): the liboqs version against the
	// pin, before anything else. The known answers checked are those of the
	// schemes in force at the tip (installTipSchemes) and of every scheme a
	// block or a rewind installs - the compiled defaults only without a
	// chain (genesis below); a scheme only verified (a peer's key, a vote) is
	// never checked (ruling R12). Any known-answer failure stops the node.
	oqs.RequireLibraryVersion()
	oqs.StopProcessOnKnownAnswerFailure()
	// Without a key-exchange suite no peer link can be made - nor the node's
	// own self-nonce link, which carries its nonces and blocks back to it.
	if err := tcpip.RequireKEMSuites(); err != nil {
		logger.GetLogger().Fatalf("FATAL: %v", err)
	}
	// The net/http/pprof import registers its handlers on the default mux.
	// Loopback-only, and opt-in with -pprof (S10-01): left always on, any
	// local user - or a DNS-rebinding page in the operator's browser - could
	// read /debug/pprof/cmdline and goroutine dumps and load the node with CPU
	// profiles. The Host check closes the rebinding route.
	// `go tool pprof http://127.0.0.1:6060/debug/pprof/profile` answers "what
	// is this node doing right now" definitively.
	if pprofRequested(args) {
		go func() {
			if err := http.ListenAndServe("127.0.0.1:6060", loopbackHostOnly(http.DefaultServeMux)); err != nil {
				logger.GetLogger().Println("pprof server:", err)
			}
		}()
	}
	database.InitDB()
	defer database.CloseDB()
	pubkeys.InitTrie()
	// Now you can use log functions as usual
	logger.GetLogger().Println("Application started")
	var password []byte
	if path := passwordFileArg(args); path != "" {
		password, err = readPasswordFile(path) // HOSTSUPPLY-15: unattended start
	} else {
		logger.GetLogger().Printf("Password of wallet %d:", walletNumber)
		password, err = term.ReadPassword(int(os.Stdin.Fd()))
	}
	if err != nil {
		logger.GetLogger().Fatal(err)
	}
	// Initialize wallet
	logger.GetLogger().Println("Initializing wallet...")
	wallet.InitActiveWallet(walletNumber, password, common.SigName(), common.SigName2()) // zeroes password (LEDGER-10)

	printGenesisKeys()

	// Initialize genesis block
	logger.GetLogger().Println("Initializing genesis block for setting init params...")
	genesis.InitGenesis(false)

	// Load accounts
	logger.GetLogger().Println("Loading accounts...")
	// Initialize state database
	logger.GetLogger().Println("Initializing state database...")
	blocks.InitStateDB()

	// Initialize transaction pool and merkle tree
	logger.GetLogger().Println("Initializing transaction pool and merkle tree...")
	transactionsPool.InitPermanentTrie()
	defer transactionsPool.GlobalMerkleTree.Destroy()

	// Initialize statistics
	statistics.InitStatsManager()

	// Keep the price quote warm in the background: for now the fixed QWD/USD
	// price of 0.1 USD per QWD (oracles.FixedQWDUSDPrice). The nonce path
	// reads the cache without blocking. Runs for the process lifetime;
	// nothing closes the channel.
	oracles.StartPriceFeed(nil, make(chan struct{}))

	//Load Main Blockchain
	services.SetBlockHeightAfterCheck()

	if common.GetHeight() < 0 {
		// Initialize genesis block
		logger.GetLogger().Println("Initializing genesis block with processing transactions...")
		// No chain yet: the genesis runs the compiled defaults.
		oqs.RequireKnownAnswers(oqs.DefaultSchemes()...)
		genesis.InitGenesis(true)
	}

	// Final review I2: nothing else checks that this wallet runs the delegated
	// account this node is configured for. Warning only.
	warnIfNotOperator()

	// Restore pending escrow/multisig transactions AFTER the chain's encryption
	// config is installed (SetBlockHeightAfterCheck / InitGenesis above). These
	// reloads verify each entry's signature under the CURRENT scheme; running
	// them earlier verified against the compile-time default scheme, so on a
	// chain that had voted in a different scheme every valid entry failed and
	// was lost on every restart (QWID-2026-36). A restart between an escrow's
	// acceptance and its maturity must still settle it, and the multisig pool
	// must keep a main tx across the blocks that carry its confirmations
	// ("no main transaction in multi signature pool").
	if err := transactionsPool.LoadEscrowPoolFromDB(); err != nil {
		logger.GetLogger().Fatalf("FATAL: cannot reload the pending escrow pool: %v - the node stops: without it this node would settle held transfers differently from the network. Check the disk and start the node again; if it keeps failing, delete the blockchain database (not the wallets) and resync.", err)
	}
	if err := transactionsPool.LoadMultiSignPoolFromDB(); err != nil {
		logger.GetLogger().Fatalf("FATAL: cannot reload the pending multisig pool: %v - the node stops: without it this node would settle held transfers differently from the network. Check the disk and start the node again; if it keeps failing, delete the blockchain database (not the wallets) and resync.", err)
	}
	// Stage 2C task 9: D0 bodies nothing needs any more - released or
	// solicited before the restart (those sets live in memory), or fetched
	// for a sync batch that never applied - are deleted once, here: after
	// the escrow and multisig pools are back, before any service can store
	// or admit a body. Confirmed (TT) bodies, which the kept fork suffix
	// re-applies from, are not touched.
	logger.GetLogger().Printf("start-up D0 sweep: deleted %d stored body(ies) no block, pool or confirmed record needs",
		transactionsPool.SweepOrphanBodies())

	// DEVNET-01: from here on services apply blocks. On every exit of main
	// this runs before the deferred merkle-tree Destroy and CloseDB above: it
	// waits for the block or sync batch being applied or persisted and keeps
	// every later one out, so none is cut off by the close. Never released - the
	// process ends; a second signal stops it at once.
	defer common.BlockMutex.Lock()

	// Initialize services
	logger.GetLogger().Println("Initializing transaction service...")
	transactionServices.InitTransactionService()

	logger.GetLogger().Println("Initializing sync service...")
	syncServices.InitSyncService()

	logger.GetLogger().Println("Starting RPC server...")
	go serverrpc.ListenRPC()

	logger.GetLogger().Println("Initializing nonce service...")
	nonceService.InitNonceService()
	go nonceService.StartSubscribingNonceMsgSelf()
	// Final review I-2: the self-nonce link is the production trigger; a
	// lost reconnect notification must not leave it down until restart.
	// Every 15 s the supervisor starts the same subscription again while no
	// link and no lifecycle exist. Stopped when main returns (this defer
	// runs before the shutdown stores registered above).
	selfLinkTicker := time.NewTicker(tcpip.SelfNonceSuperviseInterval)
	selfLinkDone := make(chan struct{})
	defer func() {
		close(selfLinkDone)
		selfLinkTicker.Stop()
	}()
	go tcpip.SuperviseSelfNonceLink(selfLinkTicker.C, selfLinkDone, func() {
		go nonceService.StartSubscribingNonceMsgSelf()
	})
	// Stage 3B: no dials to tcpip.MyIP on the nonce, transaction and sync
	// topics. Handshake v2 refuses this node's own key on every topic but
	// the self-nonce one (ErrHandshakeSelf), and broadcasts skip our own
	// address. What used to come back over the own nonce-topic dial - the
	// block this node produces, which only the `bl` handler applies - now
	// travels to this node over the self-nonce link (services.BroadcastBlock,
	// ruling R18).

	go announcePolicyFeeRule(selfLinkDone)

	time.Sleep(time.Second)

	// Bootstrap peers from the command line (flags like -log are skipped).
	bootstrapPeers, err := parsePeerIPs(args)
	if err != nil {
		logger.GetLogger().Println(err)
		return
	}
	bootstrapDialer := newDialer()

	if len(bootstrapPeers) > 0 {
		logger.GetLogger().Println("Connecting to bootstrap peers:", bootstrapPeers)
		for _, ip := range bootstrapPeers {
			tcpip.AddOperatorPeer(ip) // NP-H12: operator-configured, exempt from the discovery scope
			bootstrapDialer.connectToPeer(ip)
		}
	}

	// Keep re-dialling them for as long as the node runs. Peer discovery travels
	// inside 'hi' messages, which need a live connection to arrive, so once every
	// connection drops nothing reconnects on its own.
	go keepOperatorPeersLinked(bootstrapPeers, bootstrapDialer)

	// Optional: this node's own figures for an explorer's network page, only
	// when the operator set STATS_URL (docs/explorer-node-reports.md).
	nodeReport.Start()

	time.Sleep(time.Second)

	logger.GetLogger().Println("Starting peer discovery...")
	go tcpip.LookUpForNewPeersToConnect(tcpip.ChanPeer)
	topic := [2]byte{}
	ip := [4]byte{}
	reconnects := newReconnectGate(10 * time.Second)

	logger.GetLogger().Println("Entering main loop...")
QF:
	for {
		select {

		case topicip := <-tcpip.ChanPeer:
			copy(topic[:], topicip[:2])
			copy(ip[:], topicip[2:])
			var key [6]byte
			copy(key[:], topicip[:6])
			if !mayDialNotified(topic, ip) {
				continue
			}
			if !reconnects.allow(key, time.Now()) {
				logger.GetLogger().Printf("Reconnect cooldown for %c%c %v, skipping", topic[0], topic[1], ip)
				continue
			}
			if topic[0] == 'T' {
				go transactionServices.StartSubscribingTransactionMsg(ip)
			}
			if topic[0] == 'N' {
				go nonceService.StartSubscribingNonceMsg(ip)
			}
			if topic[0] == 'S' {
				go nonceService.StartSubscribingNonceMsgSelf()
			}
			if topic[0] == 'B' {
				go syncServices.StartSubscribingSyncMsg(ip)
			}

		case <-tcpip.Quit:
			logger.GetLogger().Println("Received quit signal, shutting down...")
			break QF
		}
	}

}

// bootstrapRetryInterval is how often the node checks whether it still has a way
// into the network.
const bootstrapRetryInterval = 15 * time.Second

// printGenesisKeys writes this wallet's genesis entry - its identity address
// and its two public keys as hex, in the encoding genesis/config/*.json
// expects (the wallet file stores keys as base64). go run ./cmd/genesisTool
// keys prints the same without a node (docs/genesis-procedure.md).
//
// This runs before genesis.InitGenesis on purpose: the operator needs these
// values precisely when the genesis config is still wrong, which is exactly
// when InitGenesis is about to abort.
func printGenesisKeys() {
	w := wallet.GetActiveWallet()
	if w == nil {
		logger.GetLogger().Println("no active wallet — cannot print genesis keys")
		return
	}

	log := logger.GetLogger()
	// The same check as go run ./cmd/genesisTool keys: the account printed is
	// the identity of the two keys, and a wallet whose address is not that
	// identity gets no entry to paste.
	k, err := genesis.KeysOfWallet(w)
	if err != nil {
		log.Println("no genesis keys to print:", err)
		return
	}
	log.Println("=========== GENESIS KEYS (hex — paste straight into genesis config) ===========")
	log.Printf("  \"account\":   \"%s\"", k.Account)
	log.Printf("  \"pub_key\":   \"%s\"   (%s)", k.PubKey, w.SigName)
	log.Printf("  \"pub_key_2\": \"%s\"   (%s)", k.PubKey2, w.SigName2)
	log.Println("  (the genesis operator uses pub_key / pub_key_2 as operator_pub_key / operator_pub_key_2)")
	log.Println("==============================================================================")
}

// warnIfNotOperator logs a WARNING when the node's wallet's identity is not the
// operator of this node's DELEGATED_ACCOUNT for the next block in the loaded
// staking state (genesis or later, stage 2C account.OperatorAt): such a node
// follows the chain but produces no block for that account. Never fatal -
// the stake may arrive later, or a recorded change may hand it the account
// (announced by pendingOperatorNote).
func warnIfNotOperator() {
	w := wallet.GetActiveWallet()
	if w == nil {
		return
	}
	n, err := account.IntDelegatedAccountFromAddress(common.GetDelegatedAccount())
	if err != nil {
		logger.GetLogger().Println("WARNING: DELEGATED_ACCOUNT is not a delegated account:", err)
		return
	}
	next := common.GetHeight() + 1
	op, ok := account.OperatorOf(n, next)
	pending, from, hasPending := account.PendingOperatorOf(n)
	if msg := operatorMismatch(n, w.MainAddress.ByteValue, op, ok, common.GetHeight()); msg != "" {
		logger.GetLogger().Println(msg)
	}
	if msg := pendingOperatorNote(n, w.MainAddress.ByteValue, op, hasPending, pending, from); msg != "" {
		logger.GetLogger().Println(msg)
	}
}

// pendingOperatorNote announces a recorded operator change of delegated
// account n that concerns self - it becomes the operator from height from, or
// stops being it - and is empty otherwise. An operator change takes effect
// common.OperatorChangeDelayBlocks after the block that recorded it (stage 2C).
func pendingOperatorNote(n int, self, operator [common.AddressLength]byte, hasPending bool, pending [common.AddressLength]byte, from int64) string {
	if !hasPending {
		return ""
	}
	if pending == self {
		return fmt.Sprintf("delegated account %d (DELEGATED_ACCOUNT): this node's wallet (%s) is recorded as its next operator and operates it from height %d",
			n, hex.EncodeToString(self[:]), from)
	}
	if operator == self {
		next := "nobody (no operational stake is left)"
		var none [common.AddressLength]byte
		if pending != none {
			next = hex.EncodeToString(pending[:])
		}
		return fmt.Sprintf("WARNING: this node's wallet (%s) stops operating delegated account %d (DELEGATED_ACCOUNT) at height %d: the recorded next operator is %s",
			hex.EncodeToString(self[:]), n, from, next)
	}
	return ""
}

// operatorMismatch is warnIfNotOperator's message, empty when self is the
// operator of delegated account n.
func operatorMismatch(n int, self, operator [common.AddressLength]byte, ok bool, height int64) string {
	if ok && self == operator {
		return ""
	}
	selfHex := hex.EncodeToString(self[:])
	if !ok {
		return fmt.Sprintf("WARNING: delegated account %d (DELEGATED_ACCOUNT) has no operator in the staking state at height %d; "+
			"this node's wallet (%s) is not its operator and this node will not produce blocks for it", n, height, selfHex)
	}
	return fmt.Sprintf("WARNING: this node's wallet (%s) is not the operator of delegated account %d (DELEGATED_ACCOUNT) at height %d - "+
		"the operator is %s; this node will not produce blocks for it. Check that it holds the keys of the "+
		"account's staking entry (genesis: pub_key / pub_key_2) and that DELEGATED_ACCOUNT is right", selfHex, n, height, hex.EncodeToString(operator[:]))
}

// parsePeerIPs extracts bootstrap peer addresses from the command line. Flags
// (anything starting with "-") are skipped; every remaining argument may hold one
// address or a comma-separated list, so both of these work:
//
//	mining 1.2.3.4
//	mining 1.2.3.4,5.6.7.8 9.10.11.12
//
// An unparsable address is an error rather than a silent skip: a typo in the only
// way back into the network should not look like success.
func parsePeerIPs(args []string) ([][4]byte, error) {
	var out [][4]byte
	seen := map[[4]byte]bool{}

	for _, arg := range args {
		if strings.HasPrefix(arg, "-") {
			continue
		}
		for _, field := range strings.Split(arg, ",") {
			field = strings.TrimSpace(field)
			if field == "" {
				continue
			}
			ip, err := parseIPv4(field)
			if err != nil {
				return nil, err
			}
			if seen[ip] {
				continue
			}
			seen[ip] = true
			out = append(out, ip)
		}
	}
	return out, nil
}

func parseIPv4(s string) ([4]byte, error) {
	parts := strings.Split(s, ".")
	if len(parts) != 4 {
		return [4]byte{}, fmt.Errorf("invalid IP address %q: expected four parts", s)
	}
	var ip [4]byte
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || n > 255 {
			return [4]byte{}, fmt.Errorf("invalid IP address part %q in %q", p, s)
		}
		ip[i] = byte(n)
	}
	return ip, nil
}

// dialer serializes redial attempts so a peer that is slow or unreachable does
// not accumulate one blocked goroutine per retry interval. Each
// StartSubscribing* call runs until its connection ends, so without this a peer
// that never answers would leak goroutines for as long as the node runs.
type dialer struct {
	mu       sync.Mutex
	inFlight map[string]bool
}

func newDialer() *dialer {
	return &dialer{inFlight: map[string]bool{}}
}

// run starts fn in the background unless a call with the same key is still
// running. Reports whether it started one.
func (d *dialer) run(key string, fn func()) bool {
	d.mu.Lock()
	if d.inFlight[key] {
		d.mu.Unlock()
		return false
	}
	d.inFlight[key] = true
	d.mu.Unlock()

	go func() {
		defer func() {
			d.mu.Lock()
			delete(d.inFlight, key)
			d.mu.Unlock()
		}()
		fn()
	}()
	return true
}

// connectToPeer opens the nonce, sync and transaction subscriptions to one peer.
func (d *dialer) connectToPeer(ip [4]byte) {
	if tcpip.IsIPBanned(ip) {
		logger.GetLogger().Printf("bootstrap peer %v is banned, skipping", ip)
		return
	}
	for _, topic := range peerTopics {
		d.connectTopic(topic, ip)
	}
}

// connectTopic opens one topic's subscription to a peer, unless one started
// here is still running.
func (d *dialer) connectTopic(topic [2]byte, ip [4]byte) {
	switch topic {
	case tcpip.NonceTopic:
		d.run(fmt.Sprintf("N%v", ip), func() { nonceService.StartSubscribingNonceMsg(ip) })
	case tcpip.SyncTopic:
		d.run(fmt.Sprintf("B%v", ip), func() { syncServices.StartSubscribingSyncMsg(ip) })
	case tcpip.TransactionTopic:
		d.run(fmt.Sprintf("T%v", ip), func() { transactionServices.StartSubscribingTransactionMsg(ip) })
	}
}

// The operator's peers - the command-line arguments and WHITELIST_IP - are
// the node's own way into the network: peer discovery travels inside 'hi'
// messages, which need a live connection to arrive. Their outbound links are
// kept up one by one (audit 2026-12-15 B3). It used to be "re-dial them when
// no peer is connected at all", and a connection made TO us counted as a
// peer: whoever held a few inbound links kept the node from ever regaining
// an operator's peer that had restarted, and a dial that failed three times
// was not tried again.

// peerTopics are the topics a peer link exists on.
var peerTopics = [][2]byte{tcpip.NonceTopic, tcpip.SyncTopic, tcpip.TransactionTopic}

const (
	// operatorRedialMin and operatorRedialMax bound the pause between two
	// attempts at an operator's peer whose links are missing: doubled after
	// every attempt, reset once all its links are up.
	operatorRedialMin = bootstrapRetryInterval
	operatorRedialMax = 5 * time.Minute
)

// operatorLinkKeeper re-dials the missing outbound links of the operator's
// peers. linked reports an outbound lifecycle - live or being attempted - to
// an address on a topic; a connection that address made to us is none.
type operatorLinkKeeper struct {
	peers  [][4]byte
	linked func(topic [2]byte, ip [4]byte) bool
	banned func(ip [4]byte) bool
	dial   func(topic [2]byte, ip [4]byte)
	next   map[[4]byte]time.Time     // no attempt before
	wait   map[[4]byte]time.Duration // the pause that led to next
}

// tick dials every missing link of every peer whose pause has passed.
func (k *operatorLinkKeeper) tick(now time.Time) {
	for _, ip := range k.peers {
		if k.banned(ip) {
			continue
		}
		var missing [][2]byte
		for _, topic := range peerTopics {
			if !k.linked(topic, ip) {
				missing = append(missing, topic)
			}
		}
		if len(missing) == 0 {
			delete(k.next, ip)
			delete(k.wait, ip)
			continue
		}
		if now.Before(k.next[ip]) {
			continue
		}
		for _, topic := range missing {
			k.dial(topic, ip)
		}
		k.wait[ip] = min(max(2*k.wait[ip], operatorRedialMin), operatorRedialMax)
		k.next[ip] = now.Add(k.wait[ip])
	}
}

// keepOperatorPeersLinked runs the keeper for as long as the node runs, over
// the command-line peers and the WHITELIST_IP addresses.
func keepOperatorPeersLinked(cli [][4]byte, d *dialer) {
	seen := map[[4]byte]bool{}
	var peers [][4]byte
	for _, ip := range append(append([][4]byte{}, cli...), tcpip.ConfiguredPeers()...) {
		if !seen[ip] && !tcpip.IsSelfIP(ip) {
			seen[ip] = true
			peers = append(peers, ip)
		}
	}
	if len(peers) == 0 {
		logger.GetLogger().Println("no peers given on the command line or in WHITELIST_IP - " +
			"this node cannot rejoin the network on its own if every connection drops")
		return
	}
	k := &operatorLinkKeeper{
		peers:  peers,
		linked: tcpip.OutboundLifecycle,
		banned: tcpip.IsIPBanned,
		dial:   d.connectTopic,
		next:   map[[4]byte]time.Time{},
		wait:   map[[4]byte]time.Duration{},
	}
	for {
		time.Sleep(time.Second)
		k.tick(time.Now())
	}
}

// mayDialNotified reports whether a ChanPeer notification for (topic, ip)
// may start an outbound link (audit 2026-12-15 B4): the self-nonce link
// always; otherwise only to an operator's peer or one discovery chose - a
// peer that merely connected to us is not dialled back. ip may be a handle.
func mayDialNotified(topic [2]byte, ip [4]byte) bool {
	if topic == tcpip.SelfNonceTopic {
		return true
	}
	if tcpip.IsPeerHandle(ip) {
		real, ok := tcpip.RealIPForHandle(ip)
		if !ok {
			return false
		}
		ip = real
	}
	return tcpip.MayDial(ip)
}

// pprofRequested reports whether the operator asked for the profiling server.
// takeWalletArg reads -wallet N (also --wallet, and -wallet=N) and returns the
// other arguments without it, so that the number is not read as a peer address.
// No option is wallet 0. An option that cannot be read, or is misspelt, is an
// error, never wallet 0: that could run one identity on two nodes.
func takeWalletArg(args []string) (uint8, []string, error) {
	var n uint8
	seen := false
	rest := []string{}
	for i := 0; i < len(args); i++ {
		name, value, hasValue := strings.Cut(args[i], "=")
		if name != "-wallet" && name != "--wallet" {
			if strings.HasPrefix(strings.ToLower(strings.TrimLeft(name, "-")), "wallet") && strings.HasPrefix(name, "-") {
				return 0, nil, fmt.Errorf("unknown option %s: the node's wallet is chosen with -wallet N", name)
			}
			rest = append(rest, args[i])
			continue
		}
		if seen {
			return 0, nil, fmt.Errorf("-wallet is given twice: a node runs one wallet")
		}
		seen = true
		if !hasValue {
			if i++; i < len(args) {
				value = args[i]
			}
		}
		v, err := strconv.ParseUint(value, 10, 8)
		if err != nil {
			return 0, nil, fmt.Errorf("-wallet needs a wallet number from 0 to 255, got %q", value)
		}
		n = uint8(v)
	}
	return n, rest, nil
}

// passwordFileArg is the path of -password-file=<path>, or "" (one
// argument, so parsePeerIPs skips it as a flag).
func passwordFileArg(args []string) string {
	for _, a := range args {
		if path, ok := strings.CutPrefix(a, "-password-file="); ok {
			return path
		}
	}
	return ""
}

// readPasswordFile reads the node's wallet's password from a regular file no one but
// its owner may read or write (HOSTSUPPLY-15), one trailing newline
// stripped. There is no environment-variable source: without the flag the
// node asks on the terminal.
func readPasswordFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("password file %s is not a regular file", path)
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("password file %s has mode %v: no one but its owner may read or write it (chmod 600)", path, fi.Mode().Perm())
	}
	b, err := io.ReadAll(f)
	if err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(b, []byte("\n")), nil
}

func pprofRequested(args []string) bool {
	for _, a := range args {
		if a == "-pprof" || a == "--pprof" {
			return true
		}
	}
	return false
}

// loopbackHostOnly refuses requests whose Host header is not a loopback name,
// so a page that rebinds its own domain to 127.0.0.1 cannot read responses.
func loopbackHostOnly(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if host != "127.0.0.1" && host != "localhost" && host != "::1" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}
