package serverrpc

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/rpc"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/message"
	"github.com/qwid-org/qwid-node/pubkeys"
	nonceServices "github.com/qwid-org/qwid-node/services/nonceService"
	"github.com/qwid-org/qwid-node/services/transactionServices"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
	"github.com/qwid-org/qwid-node/wallet"
)

type Listener struct {
	remoteIP string
}

func extractRemoteIP(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return ""
	}
	return host
}

// The RPC slot table (NP-H6, HOSTSUPPLY-04): at most
// common.MaxConcurrentRPCConnections connections, keyed by their codec, with
// the time each was accepted. A connection's slot is freed by identity, so an
// evicted connection's own exit frees nothing.
var (
	rpcTableMu sync.Mutex
	rpcTable   = map[*limitedCodec]time.Time{}
)

// A connection at the cap may be evicted for a new one once it has no request
// read or in flight and was never used within rpcEvictUnusedAfter of accept
// (twice the client's 5 s probe) or has been idle rpcEvictIdleAfter since its
// last reply (the client's own idleRedialAfter: no client sends on a
// connection idle that long). Tests shorten rpcEvictUnusedAfter while the
// shared listener reads it, so it is atomic.
var (
	rpcEvictUnusedAfter = newAtomicDuration(10 * time.Second)
	rpcEvictIdleAfter   = 5 * time.Minute
)

// atomicDuration is a timing tests set while the listener's goroutines read
// it (go test -race).
type atomicDuration struct{ ns atomic.Int64 }

func newAtomicDuration(d time.Duration) *atomicDuration {
	a := &atomicDuration{}
	a.set(d)
	return a
}

func (a *atomicDuration) get() time.Duration  { return time.Duration(a.ns.Load()) }
func (a *atomicDuration) set(d time.Duration) { a.ns.Store(int64(d)) }

// admitRPCConn takes a slot for c. At the cap it evicts the longest-idle
// evictable connection, handing its slot to c under the table lock;
// with none evictable c is refused.
func admitRPCConn(c *limitedCodec, now time.Time) bool {
	rpcTableMu.Lock()
	var victim *limitedCodec
	if len(rpcTable) >= common.MaxConcurrentRPCConnections {
		var since time.Time
		for o, accepted := range rpcTable {
			if t, ok := o.evictableSince(accepted, now); ok && (victim == nil || t.Before(since)) {
				victim, since = o, t
			}
		}
		if victim == nil {
			rpcTableMu.Unlock()
			return false
		}
		delete(rpcTable, victim)
	}
	rpcTable[c] = now
	rpcTableMu.Unlock()
	if victim != nil {
		victim.conn.Close()
	}
	return true
}

func releaseRPCSlot(c *limitedCodec) {
	rpcTableMu.Lock()
	delete(rpcTable, c)
	rpcTableMu.Unlock()
}

// rpcReadIdleTimeout (AUD-M8): how long a connection may sit without sending a
// byte before the server closes it and frees its slot. Idle clients would
// otherwise hold every global slot forever. Not a first-request deadline: a
// client may connect long before it first calls. Atomic: tests shorten it.
var rpcReadIdleTimeout = newAtomicDuration(10 * time.Minute)

// idleDeadlineConn arms a read deadline before every Read: the request's
// own deadline while one is being read (until, set by the codec; R4-RPC-02),
// else a fresh idle deadline - a client trickling one request can no longer
// re-arm it forever.
type idleDeadlineConn struct {
	net.Conn
	idle  time.Duration
	until atomic.Int64 // unix nanoseconds; 0: between requests
}

func (c *idleDeadlineConn) Read(b []byte) (int, error) {
	d := time.Now().Add(c.idle)
	if u := c.until.Load(); u != 0 {
		d = time.Unix(0, u)
	}
	_ = c.Conn.SetReadDeadline(d)
	return c.Conn.Read(b)
}

// serveRPCConn serves one admitted connection and always closes it and frees
// its slot.
func serveRPCConn(c *limitedCodec, ip string) {
	defer releaseRPCSlot(c)
	defer c.Close()
	srv := rpc.NewServer()
	srv.Register(&Listener{remoteIP: ip})
	srv.ServeCodec(c)
}

// rpcBindHost is the RPC listener's host: RPC_BIND_ADDRESS, loopback by
// default (NP-C4), so unauthenticated operations (e.g. TRAN) are not exposed.
func rpcBindHost() string {
	if h := os.Getenv("RPC_BIND_ADDRESS"); h != "" {
		return h
	}
	return "127.0.0.1"
}

// rpcAllowedIPs reads RPC_ALLOWED_IPS (comma-separated): the non-loopback
// sources served (LEDGER-07).
func rpcAllowedIPs() map[string]bool {
	m := map[string]bool{}
	for _, s := range strings.Split(os.Getenv("RPC_ALLOWED_IPS"), ",") {
		if s = strings.TrimSpace(s); s == "" {
			continue
		}
		if ip := net.ParseIP(s); ip != nil {
			m[ip.String()] = true
		} else {
			logger.GetLogger().Printf("WARNING: RPC_ALLOWED_IPS entry %q is not an IP address; ignored", s)
		}
	}
	return m
}

// acceptRPC judges a new connection's source before it takes a slot
// (LEDGER-07: loopback, or an address RPC_ALLOWED_IPS lists), then admits
// and serves it.
func acceptRPC(conn net.Conn, allowed map[string]bool) {
	remoteIP := extractRemoteIP(conn.RemoteAddr().String())
	if ip := net.ParseIP(remoteIP); ip == nil || !(ip.IsLoopback() || allowed[ip.String()]) {
		// HOSTSUPPLY-14: a remote source can cause one line per connection.
		logger.Limited().Printf("RPC connection from %s refused: not loopback and not in RPC_ALLOWED_IPS", conn.RemoteAddr())
		conn.Close()
		return
	}
	// NP-H6, HOSTSUPPLY-04: bound concurrent RPC connections.
	cc := newLimitedCodec(&idleDeadlineConn{Conn: conn, idle: rpcReadIdleTimeout.get()})
	if !admitRPCConn(cc, time.Now()) {
		logger.Limited().Printf("RPC connection cap (%d) reached; rejecting %s", common.MaxConcurrentRPCConnections, conn.RemoteAddr())
		conn.Close()
		return
	}
	go serveRPCConn(cc, remoteIP)
}

func ListenRPC() {
	bindHost := rpcBindHost()
	allowed := rpcAllowedIPs()
	if ip := net.ParseIP(bindHost); (ip == nil || !ip.IsLoopback()) && bindHost != "localhost" && len(allowed) == 0 {
		logger.GetLogger().Printf("WARNING: RPC_BIND_ADDRESS=%s is not loopback and RPC_ALLOWED_IPS is empty: only local connections are served", bindHost)
	}
	var address = net.JoinHostPort(bindHost, strconv.Itoa(tcpip.Ports[tcpip.RPCTopic]))
	// GENESIS-06 remainder (stage 3B): signed requests from before this second
	// are refused, so a request captured before a restart cannot be replayed
	// against the memory-only replay cache after it.
	markRPCStart(time.Now().Unix())
	listener, err := net.Listen("tcp", address)
	if err != nil {
		logger.GetLogger().Fatalf("Error resolving TCP address: %v", err)
	}
	defer listener.Close()
	logger.GetLogger().Printf("RPC server listening on %s", address)
	for {
		conn, err := listener.Accept()
		if err != nil {
			logger.GetLogger().Printf("RPC accept error: %v", err)
			continue
		}
		acceptRPC(conn, allowed)
	}
}

// lookupRegisteredPubKey resolves an account's on-chain registered key.
// Indirected so tests do not need a populated key trie.
var lookupRegisteredPubKey = pubkeys.LoadPubKeyWithPrimary

// requestAccountAddress returns the account a request is about, taken from the
// first AddressLength bytes of its payload, when the operation carries one.
//
// The lengths are checked per operation rather than "at least an address":
// CNCL's older form is a bare 32-byte hash, and reading its leading bytes as an
// address would authenticate the request against whatever account they happen
// to spell. A payload that does not match is treated as carrying no account,
// which is what keeps wallets built before this change working.
//
// GTBL carries a CONTRACT address, which is not the caller's identity and must
// never be used to authenticate them.
func requestAccountAddress(operation string, payload []byte) (common.Address, bool) {
	carries := false
	switch operation {
	case "ACCT":
		// The payload is the address being queried.
		carries = len(payload) >= common.AddressLength
	case "CNCL":
		// The caller's address followed by the hash to cancel.
		carries = len(payload) == common.AddressLength+common.HashLength
	case "PEND":
		// Optional: an address narrows the pools to that account's traffic.
		carries = len(payload) == common.AddressLength
	case "VOTE":
		// The voter, followed by the two encryption blobs. Unlike the others
		// this is not optional — see handleVOTE.
		carries = len(payload) > common.AddressLength
	}
	if !carries {
		return common.Address{}, false
	}
	addr := common.Address{}
	if err := addr.Init(payload[:common.AddressLength]); err != nil {
		return common.Address{}, false
	}
	return addr, true
}

// loadLocalWalletKeys reads the public keys of every wallet generated on this
// machine. Indirected for tests.
var loadLocalWalletKeys = wallet.LocalWalletPublicKeys

var (
	localWalletKeyMutex  sync.Mutex
	localWalletKeyCache  []wallet.WalletPublicKeys
	localWalletKeyLoaded bool
)

func invalidateLocalWalletKeyCache() {
	localWalletKeyMutex.Lock()
	defer localWalletKeyMutex.Unlock()
	localWalletKeyCache, localWalletKeyLoaded = nil, false
}

// localWalletKeys returns the cached local wallet keys, scanning the wallet
// directory on first use. Cached because the scan touches the filesystem and
// runs on the RPC path. A wallet generated while the node is up is picked up
// by walletKeysHoldingAddress, which rescans when no known wallet holds the
// address it is asked about (refreshLocalWalletKeys).
func localWalletKeys() []wallet.WalletPublicKeys {
	localWalletKeyMutex.Lock()
	defer localWalletKeyMutex.Unlock()
	if localWalletKeyLoaded {
		return localWalletKeyCache
	}
	keys, err := loadLocalWalletKeys()
	if err != nil {
		logger.GetLogger().Println("cannot read local wallet public keys:", err)
	}
	localWalletKeyCache, localWalletKeyLoaded = keys, true
	return localWalletKeyCache
}

// schemeHalf picks the half of a key pair matching the scheme the signature
// selected. Verifying a secondary signature against a primary key can only ever
// fail, so getting this wrong locks out every wallet on the second scheme.
func schemeHalf(w wallet.WalletPublicKeys, primary bool) []byte {
	if primary {
		return w.Primary
	}
	return w.Secondary
}

// activeWalletKeys returns the node's own wallet as one entry, or nothing when
// no wallet has been loaded yet. GetActiveWallet returns nil until then, and
// dereferencing it inside an RPC handler would answer an unauthenticated
// request with a panic; an empty result fails cleanly as "Invalid signature".
func activeWalletKeys() []wallet.WalletPublicKeys {
	aw := wallet.GetActiveWallet()
	if aw == nil {
		return nil
	}
	return []wallet.WalletPublicKeys{{
		Number:      aw.WalletNumber,
		MainAddress: aw.MainAddress,
		Primary:     aw.Account1.PublicKey.GetBytes(),
		Secondary:   aw.Account2.PublicKey.GetBytes(),
	}}
}

// candidateVerificationKeys returns every public key a signed request may
// legitimately be signed with.
//
// A request that NAMES an account is authenticated by that account alone: its
// key as registered on-chain. Accepting anything else would let anyone holding
// a local wallet sign requests about other people's accounts.
//
// An account with no on-chain key has never had a transaction processed, so
// there is nothing to check it against. Rather than lock it out — a wallet's
// very first request would otherwise be refused — the node accepts the wallet
// on this machine that HOLDS that address, and only that one. This is what
// makes it safe for a privileged operation such as cancelling to name an
// address instead of implicitly meaning the mining wallet.
//
// A request that names no account (WALL, MINE, VOTE, PEER, ...) carries no
// identity to check, so any wallet the operator generated on this machine is
// accepted — not just the mining one. Their public halves are stored
// unencrypted in the wallet files, so the node needs no password to know them.
func candidateVerificationKeys(operation string, payload []byte, primary bool) [][]byte {
	if addr, named := requestAccountAddress(operation, payload); named {
		pk, err := lookupRegisteredPubKey(addr, primary)
		if errors.Is(err, pubkeys.ErrRegistryRead) {
			// The node cannot read its key registry (AUD5-3A-3): no key, so
			// the request is refused - never authenticated by a local
			// wallet in place of the account's on-chain key.
			logger.GetLogger().Println("RPC request refused: cannot read the key registry:", err)
			return nil
		}
		if err == nil {
			if b := pk.GetBytes(); len(b) > 0 {
				return [][]byte{b}
			}
		}
		return walletKeysHoldingAddress(addr, primary)
	}
	// AUD-M7: the unnamed CNCL (a bare hash) resolves its owner from the
	// node's active wallet (callerAddress), so only that wallet's keys may
	// authenticate it - exactly like MINE.
	if nodeLevelOperations[operation] || operation == "CNCL" {
		return schemeHalves(activeWalletKeys(), primary)
	}
	return everyLocalWalletKey(primary)
}

// nodeLevelOperations change how the NODE behaves rather than reporting on an
// account, so only the wallet the node runs as may ask for them. They name no
// account, and without this they would fall through to "any wallet on this
// machine" — which would let a second wallet start the node's mining services.
//
// VOTE belongs to the same class but is not listed here: it carries the voter's
// address, so it takes the stricter account path above and is checked against
// that account's registered key.
var nodeLevelOperations = map[string]bool{"MINE": true}

// walletKeysHoldingAddress returns the keys of the local wallets whose own main
// address is addr — normally exactly one, and none when the address belongs to
// somebody else. An empty result means the request cannot be authenticated and
// is refused, which is the intended answer for a stranger's account.
func walletKeysHoldingAddress(addr common.Address, primary bool) [][]byte {
	if keys := localKeysHoldingAddress(addr, primary); len(keys) > 0 {
		return keys
	}
	// A wallet generated after the list was read - a new faucet wallet, say -
	// can only authenticate this way until its key is registered on chain.
	if refreshLocalWalletKeys() {
		return localKeysHoldingAddress(addr, primary)
	}
	return [][]byte{}
}

// localWalletKeyRefreshInterval throttles the rescans of the wallet directory
// that unknown addresses trigger.
const localWalletKeyRefreshInterval = 10 * time.Second

var localWalletKeyRefreshedAt time.Time

// refreshLocalWalletKeys drops the cached wallet list, so the next read scans
// the directory again - at most once per localWalletKeyRefreshInterval. It
// reports whether it did.
func refreshLocalWalletKeys() bool {
	localWalletKeyMutex.Lock()
	defer localWalletKeyMutex.Unlock()
	if time.Since(localWalletKeyRefreshedAt) < localWalletKeyRefreshInterval {
		return false
	}
	localWalletKeyRefreshedAt = time.Now()
	localWalletKeyCache, localWalletKeyLoaded = nil, false
	return true
}

func localKeysHoldingAddress(addr common.Address, primary bool) [][]byte {
	want := addr.GetBytes()
	keys := [][]byte{}
	for _, w := range append(activeWalletKeys(), localWalletKeys()...) {
		owner := w.MainAddress
		if !bytes.Equal(owner.GetBytes(), want) {
			continue
		}
		if k := schemeHalf(w, primary); len(k) > 0 {
			keys = append(keys, k)
		}
	}
	return keys
}

// schemeHalves collects the matching half of each wallet's key pair, dropping
// wallets that have none.
func schemeHalves(wallets []wallet.WalletPublicKeys, primary bool) [][]byte {
	keys := [][]byte{}
	for _, w := range wallets {
		if k := schemeHalf(w, primary); len(k) > 0 {
			keys = append(keys, k)
		}
	}
	return keys
}

// everyLocalWalletKey returns the key of every wallet on this machine, the
// active one first: it is the common case, so a valid request usually verifies
// on the first attempt instead of after a walk through the others.
func everyLocalWalletKey(primary bool) [][]byte {
	return schemeHalves(append(activeWalletKeys(), localWalletKeys()...), primary)
}

func (l *Listener) Send(lineBeg []byte, reply *[]byte) error {
	if len(lineBeg) > int(common.MaxMsgSizeRPC) {
		return errors.New("RPC request too large")
	}
	if len(lineBeg) < 4 {
		*reply = []byte("Error with message. Too small length calling server")
		return nil
	}

	line, left, err := common.BytesWithLenToBytes(lineBeg)
	if err != nil {
		*reply = []byte("wrong query")
		return nil
	}
	if len(line) < 4 {
		*reply = []byte("wrong query length")
		return nil
	}
	operation := string(line[0:4])

	verificationNeeded := true
	for _, noVerification := range common.ConnectionsWithoutVerification {
		if bytes.Equal([]byte(operation), noVerification) {
			verificationNeeded = false
			break
		}
	}
	byt := []byte{}
	signatureBytes := []byte{}

	if len(line) > 4 {
		byt = line[4:]
	}
	signatureBytes = left
	if verificationNeeded {
		if l.remoteIP != "127.0.0.1" && l.remoteIP != "::1" {
			*reply = []byte("Private operations only allowed from localhost")
			return nil
		}
		// S7-07: a replay guard sits between the request and its signature.
		if len(signatureBytes) <= common.RPCGuardLength {
			*reply = []byte("Invalid signature with length 0")
			return nil
		}
		guard := signatureBytes[:common.RPCGuardLength]
		signatureBytes = signatureBytes[common.RPCGuardLength:]
		signedMessage, err := wallet.RPCSigningMessage(append(common.BytesToLenAndBytes(line), guard...))
		if err != nil {
			*reply = []byte("Invalid signature: " + err.Error())
			return nil
		}
		// The slot flag is exactly 0 or 1 (stage 3E section 5).
		primary, flagOK := common.SignatureFlag(signatureBytes)
		if !flagOK {
			*reply = []byte("Invalid signature")
			return nil
		}
		signed := false
		for _, pubKey := range candidateVerificationKeys(operation, byt, primary) {
			if len(pubKey) == 0 {
				continue
			}
			if wallet.Verify(signedMessage, signatureBytes, pubKey, common.SigName(), common.SigName2(), common.IsPaused(), common.IsPaused2()) {
				signed = true
				break
			}
		}
		if !signed {
			*reply = []byte("Invalid signature")
			return nil
		}
		// Only after the signature: unsigned junk must not fill the cache.
		if err := acceptRPCGuard(guard, time.Now().Unix()); err != nil {
			*reply = []byte(err.Error())
			return nil
		}
	}

	safeDispatch(operation, reply, func() { dispatch(operation, byt, reply) })
	return nil
}

// safeDispatch runs one RPC handler and turns a panic into an error reply.
// net/rpc does not recover, so a panic in any handler stopped the whole node
// (audit 2026-11-12 F-RPC-01).
func safeDispatch(operation string, reply *[]byte, run func()) {
	defer func() {
		if r := recover(); r != nil {
			logger.GetLogger().Printf("RPC %s handler panicked: %v", operation, r)
			*reply = []byte("internal error in " + operation)
		}
	}()
	run()
}

func dispatch(operation string, byt []byte, reply *[]byte) {
	switch operation {
	case "STAT":
		handleSTAT(byt, reply)
	case "WALL":
		handleWALL(byt, reply)
	case "TRAN":
		handleTRAN(byt, reply)
	case "CNCL":
		handleCNCL(byt, reply)
	case "VIEW":
		handleVIEW(byt, reply)
	case "CVEW":
		handleCVEW(byt, reply)
	case "SIMU":
		handleSIMU(byt, reply)
	case "ACCT":
		handleACCT(byt, reply)
	case "MINE":
		handleMINE(byt, reply)
	case "ENCR":
		handleENCR(byt, reply)
	case "CHTG":
		handleCHTG(byt, reply)
	case "VOTE":
		handleVOTE(byt, reply)
	case "DETS":
		handleDETS(byt, reply)
	case "STAK":
		handleSTAK(byt, reply)
	case "SHIS":
		handleSHIS(byt, reply)
	case "STKR":
		handleSTKR(byt, reply)
	case "ACCS":
		handleACCS(byt, reply)
	case "ADEX":
		handleADEX(byt, reply)
	case "LTKN":
		handleLTKN(byt, reply)
	case "GTBL":
		handleGTBL(byt, reply)
	case "PEND":
		handlePEND(byt, reply)
	case "PEER":
		handlePEER(byt, reply)
	case "PUBA":
		handlePUBA(byt, reply)
	case "RBND":
		handleRBND(byt, reply)
	case "HELO":
		handleHELO(byt, reply)
	case "BHAT":
		handleBHAT(byt, reply)
	case "VOID":
		handleVOID(byt, reply)
	case "CRED":
		handleCRED(byt, reply)
	case "INCL":
		handleINCL(byt, reply)
	case "TIPS":
		// The sequence is read before the height. A rewind that finishes
		// between the two reads publishes the lower height with the sequence
		// from before it finished; the caller's second read sees the new one.
		seq := common.RewindSequence()
		*reply = common.TipReply(seq, common.GetHeight())
	case "VALS":
		handleVALS(byt, reply)
	default:
		*reply = []byte("Invalid operation")
	}
}

func handleWALL(line []byte, reply *[]byte) {
	// HOSTSUPPLY-14: the size and digest of the request, never its bytes.
	logger.GetLogger().Printf("WALL request bytes=%d sha256=%x", len(line), sha256.Sum256(line))
	w := wallet.GetActiveWallet()
	// NP-C5: return a redacted public projection — never the KdfSalt, the
	// EncryptedSecretKey, the Iv, or HomePath (the offline-attack material).
	r, err := json.Marshal(w.PublicView())
	if err != nil {
		logger.GetLogger().Println("Cannot marshal wallet public view")
		return
	}
	*reply = r
}

// CHCK used to sit here. It answered whether an account's two scheme keys
// were registered, looking them up under the first address of the request -
// the primary key's id, which stage 2B made no longer an account's address
// (an address is the identity of its two keys) - and told users to send a
// transaction "including" the key, which consensus refuses (KEYS-09: a key
// travels only in a key registration). No front end calls it any more: they
// ask PUBA about the identity, and register keys with "Register key"
// (keyactions). The operation is unknown now.

// ESCR and MULT used to sit here. Both only logged their payload and returned
// nothing — handleESCR's intended body was commented out — and nothing in the
// tree ever called either of them.
//
// Escrow and multi-signature are configured by TRANSACTION, not by RPC: the
// wallet builds a TxData carrying EscrowTransactionsDelay, MultiSignNumber and
// MultiSignAddresses, signs it with its own key and submits it through TRAN
// (cmd/webui ModifyEscrow, cmd/gui escrow). Consensus then applies it to the
// sender's account. That path is already bound to the caller's account, so
// there was nothing for these two to answer for and nothing to make them carry
// an address for — only an authenticated RPC operation that did nothing.

func handleENCR(line []byte, reply *[]byte) {
	if len(line) > 0 {
		logger.GetLogger().Printf("ENCR request bytes=%d sha256=%x", len(line), sha256.Sum256(line))
	}
	*reply = nil

	enb1, err := oqs.GenerateBytesFromParams(common.SigName(), common.PubKeyLength(), common.PrivateKeyLength(), common.SignatureLength(), common.IsPaused())
	if err != nil {
		*reply = []byte(err.Error())
		return
	}
	enb := common.BytesToLenAndBytes(enb1)

	enb2, err := oqs.GenerateBytesFromParams(common.SigName2(), common.PubKeyLength2(), common.PrivateKeyLength2(), common.SignatureLength2(), common.IsPaused2())
	if err != nil {
		*reply = []byte(err.Error())
		return
	}
	enb = append(enb, common.BytesToLenAndBytes(enb2)...)
	// Then the chain parameters a client needs to decode blocks
	// (attestations): clients do not read the genesis. Older clients read the
	// two configs and ignore the rest.
	enb = append(enb, common.ChainParamsBytes()...)
	*reply = enb
}

// Bare CHTG retains the original 32-byte reply. CHTG with payload "ID"
// returns the same tag followed by the genesis ID (little-endian int16).
func handleCHTG(payload []byte, reply *[]byte) {
	tag, err := common.ChainTag()
	if err != nil {
		*reply = []byte(err.Error())
		return
	}
	*reply = append([]byte(nil), tag[:]...)
	if string(payload) == "ID" {
		*reply = append(*reply, common.GetByteInt16(common.GetChainID())...)
	}
}

// handleBHAT answers the hash of the block this node stores at a height
// (payload: the height, 8 bytes little-endian, common.GetByteInt64): 32 bytes,
// or a text - every text is longer than 32 bytes, so a 32-byte reply is a
// hash (gap G2, the saleBot's final-node cross-check of plan 08).
func handleBHAT(line []byte, reply *[]byte) {
	if len(line) != 8 {
		*reply = []byte("BHAT needs an 8-byte little-endian height")
		return
	}
	h := common.GetInt64FromByte(line)
	if database.MainDB == nil {
		*reply = []byte("BHAT: the node has no block database open")
		return
	}
	hash, found, err := database.MainDB.GetOptional(append(common.BlockByHeightDBPrefix[:], line...))
	switch {
	case err != nil:
		*reply = []byte(fmt.Sprintf("BHAT: cannot read the block hash at height %d: %v", h, err))
	case !found:
		*reply = []byte(fmt.Sprintf("BHAT: no block is stored at height %d", h))
	case len(hash) != common.HashLength:
		*reply = []byte(fmt.Sprintf("BHAT: the block hash stored at height %d has %d bytes", h, len(hash)))
	default:
		*reply = append([]byte(nil), hash...)
	}
}

// handleVOID answers the void record of a transaction (payload: its 32-byte
// hash): "CX" followed by the 9 bytes common.VoidedRecord stored - the height
// of the block that voided it, 8 bytes little-endian, then the reason - or
// "CX" alone when none is stored, or a text starting "VOID:" for a malformed
// request or a failed read. The saleBot counts a cancellation's depth from
// that block (R2-SALE-02).
func handleVOID(line []byte, reply *[]byte) {
	if len(line) != common.HashLength {
		*reply = []byte("VOID: needs a 32-byte transaction hash")
		return
	}
	if database.MainDB == nil {
		*reply = []byte("VOID: the node has no block database open")
		return
	}
	record, found, err := database.MainDB.GetOptional(append(common.VoidedTxDBPrefix[:], line...))
	switch {
	case err != nil:
		*reply = []byte(fmt.Sprintf("VOID: cannot read the void record: %v", err))
	case !found:
		*reply = []byte("CX")
	case len(record) != 9:
		*reply = []byte(fmt.Sprintf("VOID: the void record has %d bytes", len(record)))
	default:
		*reply = append([]byte("CX"), record...)
	}
}

// handleINCL answers the height of the block of our chain that carries a
// transaction (payload: its 32-byte hash): "IH" and the height, 8 bytes
// little-endian; "IH" alone when no block of ours does; any other reply is a
// non-answer: a text starting "INCL:", always longer than an answer. DETS
// gives the transaction's own height, which is the one it was signed for.
func handleINCL(line []byte, reply *[]byte) {
	if len(line) != common.HashLength {
		*reply = []byte("INCL: needs a 32-byte transaction hash")
		return
	}
	height, found, err := transactionsPool.LookupIncludedTxHeight(line)
	if err == nil && !found {
		height = 0 // genesis writes no IX
		found, err = genesisTransaction(line)
	}
	switch {
	case err != nil:
		*reply = []byte(fmt.Sprintf("INCL: cannot read the transaction index: %v", err))
	case !found:
		*reply = []byte("IH")
	default:
		*reply = append([]byte("IH"), common.GetByteInt64(height)...)
	}
}

// handleCRED answers the node-local escrow record of a held transfer
// (payload: its 32-byte hash; account.EscrowCredit, R3-WEB-02) as of the last
// persist point: "CR" and 32 bytes - the height of the block that credited
// its recipient, that block's time, the height of the block that included it
// and that block's time, 8 bytes little-endian each - once it is credited;
// "CR" alone when the node holds no record or only the inclusion; any other
// reply is a non-answer: a text starting "CRED:", always longer than a record
// reply, for a payload that is not 32 bytes or a failed read, or safeDispatch's
// generic "internal error in CRED" after a panic. It reads the persisted backend under no
// block or state mutex. An attester approves a delivery only from this reply
// (saleBot attest); no reply is a refusal.
func handleCRED(line []byte, reply *[]byte) {
	if len(line) != common.HashLength {
		*reply = []byte("CRED: needs a 32-byte transaction hash")
		return
	}
	c, found, err := blocks.PersistedEscrowCredit([32]byte(line))
	switch {
	case err != nil:
		*reply = []byte(fmt.Sprintf("CRED: cannot read the escrow record: %v", err))
	case !found || !c.IsSettled():
		*reply = []byte("CR")
	default:
		r := append([]byte("CR"), common.GetByteInt64(c.Settled)...)
		r = append(r, common.GetByteInt64(c.SettledTime)...)
		r = append(r, common.GetByteInt64(c.Included)...)
		*reply = append(r, common.GetByteInt64(c.IncludedTime)...)
	}
}

func handleHELO(line []byte, reply *[]byte) {
	if common.IsPaused() {
		*reply = []byte("Hi1")

	} else {
		*reply = []byte("Hi0")
	}
}

// handleMINE (HOSTSUPPLY-03): cmd/mining starts the nonce service at
// start-up, so MINE starts nothing - starting it again bound the nonce ports
// a second time and panicked the node. It only dials the nonce peer it is
// given (four bytes, not all zero).
func handleMINE(line []byte, reply *[]byte) {
	if len(line) == 4 && !bytes.Equal(line, []byte{0, 0, 0, 0}) {
		var ip [4]byte
		copy(ip[:], line)
		go nonceServices.StartSubscribingNonceMsg(ip)
	}
	*reply = []byte("mining runs from start-up")
}

// handleVOTE records the node's vote on a signature-scheme change.
//
// The node has exactly ONE vote: it is cast by its delegated account, weighted
// by that account's stake (voting.SaveVotesEncryption1), and it travels inside
// the nonce transaction the mining wallet signs. There is no per-account vote
// to keep, so unlike CNCL and PEND the address in the request is not a
// question to answer — it is the claim of who is voting, and the node casts the
// vote only for the wallet it actually mines with.
//
// This is deliberately fail-closed: a payload naming nobody is refused rather
// than treated as the node's own. Falling back would leave the vote castable by
// any wallet that can reach the RPC socket, which is exactly what accepting a
// signature from every locally-generated wallet made possible.
func handleVOTE(line []byte, reply *[]byte) {
	voter, named := requestAccountAddress("VOTE", line)
	if !named {
		*reply = []byte("vote must name the voting account")
		return
	}
	line = line[common.AddressLength:]

	miner := wallet.GetActiveWallet()
	if miner == nil {
		*reply = []byte("this node has no wallet loaded and cannot vote")
		return
	}
	if !bytes.Equal(voter.GetBytes(), miner.MainAddress.GetBytes()) {
		// The vote belongs to the account the node stakes with. Another wallet
		// on the same machine is a different owner, not a co-owner.
		*reply = []byte("only the wallet this node mines with can cast its vote")
		return
	}

	enb1, line, err := common.BytesWithLenToBytes(line)
	if err != nil {
		*reply = []byte("cannot decode bytes 1")
		return
	}
	en1 := []byte{}
	if len(enb1) > 0 {
		config1, err := oqs.FromBytesToEncryptionConfig(enb1)
		if err != nil {
			*reply = []byte("cannot decode encryption from bytes 1")
			return
		}
		en1, _ = oqs.GenerateBytesFromParams(config1.SigName, config1.PubKeyLength, config1.PrivateKeyLength, config1.SignatureLength, config1.IsPaused)
	}
	enb2, left, err := common.BytesWithLenToBytes(line)
	if err != nil || len(left) > 0 {
		*reply = []byte("cannot decode bytes 2")
		return
	}
	en2 := []byte{}
	if len(enb2) > 0 {
		config2, err := oqs.FromBytesToEncryptionConfig(enb2)
		if err != nil {
			*reply = []byte("cannot decode encryption from bytes 2")
			return
		}
		en2, _ = oqs.GenerateBytesFromParams(config2.SigName, config2.PubKeyLength, config2.PrivateKeyLength, config2.SignatureLength, config2.IsPaused)
	}
	for slot, en := range [][]byte{en1, en2} {
		if len(en) == 0 {
			continue
		}
		name, _, _, _, _, err := oqs.GenerateParamsEncryptionSchemesFromBytes(en)
		if err == nil {
			err = blocks.SchemeVoteRefusal(name, slot == 0)
		}
		if err == nil && !oqs.CanonicalVote(en) {
			err = fmt.Errorf("scheme %q: the vote is not in its canonical form", name)
		}
		if err != nil {
			// A vote the nonce shape refuses would make every nonce of this
			// node invalid on every peer (review 2026-12-18).
			*reply = []byte("vote refused: " + err.Error())
			return
		}
	}
	nonceServices.SetEncryptionData(en1, en2)
	*reply = []byte("Voting for new encryption is successful")
}

func handleGTBL(byt []byte, reply *[]byte) {
	if len(byt) == 2*common.AddressLength {
		addr := common.Address{}
		addr.Init(byt[:common.AddressLength])
		coin := common.Address{}
		coin.Init(byt[common.AddressLength : 2*common.AddressLength])
		// WEB-05: balanceOf runs only on a registered token, read from the
		// last persist point without a mutex (as LTKN), before the view takes
		// a slot. Every refusal is longer than 32 bytes: the wallets show
		// "token balance unavailable".
		if _, ok, err := blocks.PersistedToken(coin); err != nil {
			*reply = []byte("GTBL: the node could not read its token registry - try again")
			return
		} else if !ok {
			*reply = []byte("GTBL: " + coin.GetHex() + " is not a registered token")
			return
		}
		inputs := append(append([]byte{}, common.SelectorBalanceOf...), common.LeftPadBytes(addr.GetBytes(), 32)...)

		output, err := blocks.RPCViewAt(coin, inputs, nil)
		if errors.Is(err, blocks.ErrRPCViewBusy) {
			*reply = []byte(common.RPCViewBusyReply)
			return
		}
		if err != nil {
			*reply = []byte("Some error in SC query GTBL")
			return
		}
		*reply = common.Hex2Bytes(output)
	} else {
		*reply = []byte("Invalid query GTBL")
	}
}

// ltknUsage answers an LTKN request of another shape.
const ltknUsage = "LTKN needs a 20-byte token address or a page request ('P', limit 1-256, optional cursor)"

// handleLTKN answers one token (payload: its 20-byte address) or a page of
// tokens ('P' ‖ uint16 BE limit 1..256 ‖ optional 20-byte cursor: the
// tokens above the cursor, ascending) from the records of the last persist
// point, read with neither BlockMutex nor StateMutex (R4-STATE-02). The
// reply is a JSON object keyed by hex address (encoding/json sorts the
// keys), or nil when nothing matches; a read fault is an error text.
func handleLTKN(line []byte, reply *[]byte) {
	var tokens []stateDB.AddrToken
	switch {
	case len(line) == 20:
		t, found, err := blocks.PersistedToken(common.Address{ByteValue: [20]byte(line)})
		if err != nil {
			*reply = []byte(fmt.Sprintf("cannot read the token registry: %v", err))
			return
		}
		if found {
			tokens = []stateDB.AddrToken{{Address: [20]byte(line), Token: t}}
		}
	case (len(line) == 3 || len(line) == 23) && line[0] == 'P':
		limit := int(binary.BigEndian.Uint16(line[1:3]))
		if limit < 1 || limit > 256 {
			*reply = []byte(ltknUsage)
			return
		}
		var after *[20]byte
		if len(line) == 23 {
			after = (*[20]byte)(line[3:23])
		}
		page, err := blocks.PersistedTokenPage(after, limit)
		if err != nil {
			*reply = []byte(fmt.Sprintf("cannot read the token registry: %v", err))
			return
		}
		tokens = page
	default:
		*reply = []byte(ltknUsage)
		return
	}
	if len(tokens) == 0 {
		return
	}
	m := make(map[string]stateDB.TokenInfo, len(tokens))
	for _, t := range tokens {
		m[hex.EncodeToString(t.Address[:])] = stateDB.TokenInfoOf(t.Token)
	}
	am, err := json.Marshal(m)
	if err != nil {
		*reply = []byte(fmt.Sprintf("cannot encode the token list: %v", err))
		return
	}
	*reply = am
}

func handleADEX(byt []byte, reply *[]byte) {
	if len(byt) != 20 && len(byt) != 40 {
		*reply = []byte("invalid ADEX request length")
		return
	}
	var provider *[20]byte
	if len(byt) == 40 {
		provider = (*[20]byte)(byt[20:])
	}
	v, err := blocks.DexViewOf(common.Address{ByteValue: [20]byte(byt[:20])}, provider)
	if err != nil {
		*reply = []byte(err.Error())
		return
	}
	*reply = account.EncodeDexView(v)
}

func handleVIEW(line []byte, reply *[]byte) {
	m := blocks.PasiveFunction{}

	err := json.Unmarshal(line, &m)
	if err != nil {
		*reply = []byte(common.RPCViewErrorPrefix + err.Error())
		return
	}

	l, err := blocks.RPCViewAt(m.Address, m.OptData, &m.Height)
	if errors.Is(err, blocks.ErrRPCViewBusy) {
		*reply = []byte(common.RPCViewBusyReply)
		return
	}
	if err != nil {
		// A failed run is an error reply, never success with empty output
		// (AUD5-FINAL), with the revert's message, if any, and what the
		// contract returned in hex.
		msg := common.RPCViewErrorPrefix + err.Error()
		if l != "" {
			ret, _ := hex.DecodeString(l)
			if reason := blocks.RevertReason(ret); reason != "" {
				msg += ": " + reason
			}
			msg += " (returned 0x" + l + ")"
		}
		*reply = []byte(msg)
		return
	}
	*reply, _ = hex.DecodeString(l)
}

// txLocation describes where a transaction currently is.
//
// Being on the chain and being outstanding are independent facts: an escrow
// transfer is written to the confirmed DB by the block that carries it and
// only then enters the escrow pool, where it waits until its settlement
// height. The same holds for a transfer awaiting co-signatures. Reporting a
// single first-match location put every such transaction under plain
// "confirmed_db" and made the wallet show unsettled transfers as done.
//
// "confirmed_db" therefore still wins as the primary state — that is what most
// callers ask about — and the outstanding state is appended as a qualifier:
//
//	confirmed_db            on chain, nothing outstanding
//	confirmed_db+escrow     on chain, value not moved yet
//	confirmed_db+multisig   on chain, awaiting signatures
//
// Transactions that never reached a block keep their previous single values.
// voidedState reports why a transaction's value never moved, or "" if it
// did. A failed read of its void record (CX) is an error, as in VOID, never
// "no void", which made DETS answer a voided transfer confirmed_db
// (R2-SALE-01).
func voidedState(hash []byte) (string, error) {
	record, found, err := database.MainDB.GetOptional(append(common.VoidedTxDBPrefix[:], hash...))
	if err != nil || !found {
		return "", err
	}
	return common.VoidedReason(record), nil
}

// genesisTransaction: block 0 lists h. Genesis stores its transactions'
// bodies in TT but writes no IX (StoreBlock marks heights above 0), so DETS
// reads block 0's list. Display only: admission never consults it.
func genesisTransaction(h []byte) (bool, error) {
	bl, found, err := blocks.LoadBlockOptional(0)
	if err != nil || !found {
		return false, err
	}
	for _, g := range bl.TransactionsHashes {
		if bytes.Equal(g.GetBytes(), h) {
			return true, nil
		}
	}
	return false, nil
}

func txLocation(inConfirmed, inPoolDB, inMain, inEscrow, inMultisig bool, voided string) string {
	// Being voided outranks every other state. The transaction is on the chain
	// and it has left its pool, so the checks below would call it confirmed —
	// but its value never moved, and reporting that as confirmed makes an
	// account's history impossible to reconcile.
	if voided != "" {
		return voided
	}
	if inConfirmed {
		switch {
		case inEscrow:
			return "confirmed_db+escrow"
		case inMultisig:
			return "confirmed_db+multisig"
		}
		return "confirmed_db"
	}
	// A pooled transaction also has its D0 body: it is waiting in the main
	// pool (R2-WEB-02). pool_db is a D0 body in no pool - held for a block,
	// solicited, or released and not yet swept.
	switch {
	case inMain:
		return "memory_main"
	case inPoolDB:
		return "pool_db"
	case inEscrow:
		return "memory_escrow"
	case inMultisig:
		return "memory_multisign"
	}
	return ""
}

func handleDETS(line []byte, reply *[]byte) {

	switch len(line) {
	case common.AddressLength:
		byt := [common.AddressLength]byte{}
		copy(byt[:], line)
		acc := account.GetAccount(byt, common.GetHeight()+1)
		// Same as handleACCT: the state no longer carries the history lists,
		// so fill the transport slices from the DB index - the address-details
		// views (webui explorer, tx history) are built from this reply. The
		// lists end at THIS snapshot's counters (WithTxHistory), so a block
		// applied meanwhile cannot shift them against SentCount.
		acc = account.WithTxHistory(acc, byt, 50)
		am := account.EncodeAccountReply(byt, acc, acc.SentCount, acc.ReceivedCount)
		*reply = append([]byte("AC"), am...)
		break
	case common.HashLength:
		// Confirmed = a block of our stored chain carried it: its inclusion
		// mark IX, or block 0's list (genesis writes no IX). The TT body
		// archive outlives a rewind, so a body there whose block was rewound
		// is no confirmation (R2-COORD-01); TT is read for the bytes only.
		_, inConfirmed, err := transactionsPool.LookupIncludedTxHeight(line)
		tx, ttErr := transactionsDefinition.LoadFromDBPoolTx(common.TransactionDBPrefix[:], line)
		if err == nil && !inConfirmed && ttErr == nil {
			inConfirmed, err = genesisTransaction(line)
		}
		voided := ""
		if err == nil {
			voided, err = voidedState(line)
		}
		if err != nil {
			// Never a "TX" reply: a bare one reads as "unknown", which
			// would make the website and the saleBot pay again, and one
			// without the void record could read confirmed_db.
			logger.GetLogger().Println("DETS: cannot read the transaction index or void record:", err)
			*reply = []byte("the node could not read its transaction index - try again")
			return
		}

		// Check pool DB (D0); its body when TT has none.
		d0, d0Err := transactionsDefinition.LoadFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], line)
		inPoolDB := d0Err == nil
		if ttErr != nil {
			tx = d0
		}

		// Pool membership is checked unconditionally: a confirmed transaction
		// can still be waiting in the escrow or multisig pool, and that is
		// exactly the state the old first-match resolution hid.
		location := txLocation(
			inConfirmed,
			inPoolDB,
			transactionsPool.PoolsTx.HasTransaction(line),
			transactionsPool.PoolTxEscrow.HasTransaction(line),
			transactionsPool.PoolTxMultiSign.HasTransaction(line),
			voided,
		)

		if location == "" {
			logger.GetLogger().Println("transaction not found in any location:", hex.EncodeToString(line))
			*reply = []byte("TX")
			return
		}
		txb := tx.GetBytes()
		locationBytes := []byte(location)
		// Format: "TX" + 1 byte location length + location string + tx bytes
		*reply = append([]byte("TX"), byte(len(locationBytes)))
		*reply = append(*reply, locationBytes...)
		*reply = append(*reply, txb...)
		break
	case 8:
		height := common.GetInt64FromByte(line)
		block, err := blocks.LoadBlock(height)
		if err != nil {
			logger.GetLogger().Println(err)
			*reply = []byte("BL")
			return
		}
		bb := block.GetBytes()
		*reply = append([]byte("BL"), bb...)
		break
	default:
		*reply = []byte("NO")
	}
}

func handleACCT(line []byte, reply *[]byte) {
	// NP-M8: validate length before slicing (network-reachable).
	if len(line) < common.AddressLength {
		*reply = []byte("invalid ACCT request length")
		return
	}
	byt := [common.AddressLength]byte{}
	copy(byt[:], line[:common.AddressLength])
	acc := account.GetAccount(byt, common.GetHeight()+1)
	// The state no longer carries the history lists - fill the transport
	// slices with the last 50 hashes from the DB index. SentCount and
	// ReceivedCount travel alongside, so clients see the true totals even
	// though the lists are capped.
	acc = account.WithTxHistory(acc, byt, 50)
	am := account.EncodeAccountReply(byt, acc, acc.SentCount, acc.ReceivedCount)

	*reply = am
}

func handleSTAK(line []byte, reply *[]byte) {
	if len(line) != 21 || line[20] == 0 {
		*reply = []byte("invalid STAK request")
		return
	}
	*reply = account.EncodePosition(account.PositionOf(int(line[20]), [20]byte(line[:20])))
}
func handleACCS(line []byte, reply *[]byte) {
	if len(line) != 20 {
		*reply = []byte("invalid ACCS request length")
		return
	}
	*reply = account.EncodePositions(account.StakingOf([20]byte(line)))
}
func handleSHIS(line []byte, reply *[]byte) {
	if len(line) != 30 {
		*reply = []byte("invalid SHIS request length")
		return
	}
	before := int64(binary.LittleEndian.Uint64(line[20:28]))
	limit := int(binary.LittleEndian.Uint16(line[28:]))
	events, seqs, next, err := account.ReadStakingEvents([20]byte(line[:20]), before, limit)
	if err != nil {
		*reply = []byte(err.Error())
		return
	}
	*reply = account.EncodeStakingEvents(events, seqs, next)
}
func handleSTKR(line []byte, reply *[]byte) {
	if len(line) != 23 || line[0] == 0 {
		*reply = []byte("invalid STKR request")
		return
	}
	limit := int(binary.LittleEndian.Uint16(line[21:]))
	if limit < 1 || limit > 200 {
		*reply = []byte("invalid STKR limit")
		return
	}
	rows, more := account.StakerPage(int(line[0]), [20]byte(line[1:21]), limit)
	*reply = account.EncodeStakers(rows, more)
}

// rejectUnacceptableTransactions returns the first reason a submitted batch
// must not be broadcast. It covers the cases the chain will refuse outright, so
// the wallet learns why instead of watching a transaction never confirm.
//
// The whole payload is broadcast or not, so one bad transaction refuses the
// batch — accepting part of it is not something the caller can act on.
func rejectUnacceptableTransactions(txs []transactionsDefinition.Transaction) error {
	for _, tx := range txs {
		if err := blocks.ValidateContractDeployment(tx); err != nil {
			return err
		}
		if err := checkOperatorIntent(tx, common.GetDelegatedAccount()); err != nil {
			return err
		}
	}
	return nil
}

// checkOperatorIntent refuses a stake that intends to become the operator of
// a delegated account other than the one this node runs (DELEGATED_ACCOUNT
// in .env). The largest own operational stake in a delegated account is
// recorded as its next operator and takes the account over
// common.OperatorChangeDelayBlocks later (at once if it has none), so such a
// stake - easily sent by mistake, from a wallet whose node runs another
// account - takes the account away from the node that was producing for it,
// and nothing here would produce for it instead. Becoming an operator on
// purpose means setting DELEGATED_ACCOUNT first.
//
// This is a local guard against mistakes, not a consensus rule: the chain
// cannot know any node's .env, and a stake sent through another node is not
// stopped.
func checkOperatorIntent(tx transactionsDefinition.Transaction, mine common.Address) error {
	if tx.TxData.Amount <= 0 || len(tx.TxData.OptData) == 0 || tx.GetLockedAmount() > 0 {
		return nil
	}
	target, err := account.IntDelegatedAccountFromAddress(tx.TxData.Recipient)
	if err != nil || target >= 256 {
		return nil // not a stake
	}
	own, err := account.IntDelegatedAccountFromAddress(mine)
	if err == nil && own == target {
		return nil
	}
	ownText := "none"
	if err == nil {
		ownText = fmt.Sprintf("%d", own)
	}
	return fmt.Errorf("staking with 'Intend to be an Operator' into delegated account %d, but this node runs delegated account %s (DELEGATED_ACCOUNT in .env): the largest own operational stake is recorded as the account's next operator and takes over %d blocks (~1 day) later - at once only when the account has no operator and no other staker's stake - so this would take account %d away from the node producing for it. Stake without the operator flag, or set DELEGATED_ACCOUNT=%d first if this node is to operate it",
		target, ownText, common.OperatorChangeDelayBlocks, target, target)
}

// handleTRAN accepts a transaction batch from the local wallet.
//
// It used to answer "transaction sent" before looking at the payload and then
// hand it to the network unconditionally. A submission the chain refuses — a
// contract deployment from an escrow or multi-signature account, which cannot
// execute — was therefore reported as accepted, and the only evidence of
// failure was that it never confirmed. Decoding and checking first costs one
// parse and turns that silence into a message.
//
// Only locally-submitted transactions take this path; peer traffic still goes
// straight to transactionServices.OnMessage, which is deliberately untouched.
func handleTRAN(byt []byte, reply *[]byte) {

	isValid, amsg := message.CheckValidMessage(byt)
	if !isValid {
		*reply = []byte("transaction rejected: malformed message")
		return
	}
	txMsg, ok := amsg.(message.TransactionsMessage)
	if !ok {
		*reply = []byte("transaction rejected: not a transaction message")
		return
	}
	// A submission travels under the transaction topic (TT) only, as every
	// wallet files it. Items under NN or SS used to be decoded WITHOUT
	// signature verification and admitted to the pool (audit 2026-12-04 M1);
	// they are refused, whole, instead. The transactions are decoded
	// unverified: AdmitLocalTransactions verifies each before admitting it.
	decoded := txMsg.DecodeTransactionTopic()
	if decoded.ForeignFields > 0 {
		*reply = []byte(fmt.Sprintf("transaction rejected: %d field(s) under a topic other than the transaction topic TT; submit transactions under TT only",
			decoded.ForeignFields))
		return
	}
	// The decoder drops what it cannot decode without an error; answering
	// "transaction sent" for a submission it discarded told the wallet a
	// refused transaction existed.
	if decoded.Undecodable > 0 {
		*reply = []byte(fmt.Sprintf("transaction rejected: %d of %d transaction(s) failed to decode: %v",
			decoded.Undecodable, decoded.Undecodable+len(decoded.Transactions), decoded.FirstDecodeErr))
		return
	}
	txs := decoded.Transactions
	// The whole batch is charged to the RPC verification budget before any
	// costly check and before anything is pooled (audit 2026-12-15): all or
	// nothing, a refusal the wallet may simply repeat.
	if ok, retry := tranVerify.reserve(len(txs), tranNow()); !ok {
		*reply = []byte(fmt.Sprintf("transaction rejected: the node is checking too many submitted transactions - nothing was taken; send it again later (in about %d s)",
			int(retry/time.Second)+1))
		logger.Limited().Printf("RPC TRAN: verification budget of %d per %s used up - a submission of %d refused", tranVerifyBudget, tranVerifyWindow, len(txs))
		return
	}
	if err := rejectUnacceptableTransactions(txs); err != nil {
		logger.GetLogger().Println("refusing local submission:", err)
		*reply = []byte("transaction rejected: " + err.Error())
		return
	}

	// Pool admission (signature, funds, height window, minimum stake) runs here, before
	// the reply, not after it in OnMessage: a wallet told "transaction sent"
	// for a transaction the pool then dropped believed in a transfer that
	// never existed. Admitted transactions propagate through the pool's delta
	// broadcast loop, exactly as OnMessage-admitted ones did.
	if err := transactionServices.AdmitLocalTransactions(txs); err != nil {
		*reply = []byte("transaction rejected: " + err.Error())
		return
	}
	*reply = []byte("transaction sent")

}

// callerAddress resolves the account a request acts for: the one it names, or
// the node's own wallet when it names none. The second result is false when
// neither is available — no address in the payload and no wallet loaded — which
// the caller must treat as "cannot act", not as "the empty account".
//
// The old handlers read wallet.GetActiveWallet().MainAddress directly. That is
// nil until a wallet is loaded, so a request arriving first panicked inside the
// RPC server instead of answering.
func callerAddress(operation string, payload []byte) (common.Address, bool) {
	if addr, named := requestAccountAddress(operation, payload); named {
		return addr, true
	}
	if aw := wallet.GetActiveWallet(); aw != nil {
		return aw.MainAddress, true
	}
	return common.Address{}, false
}

// handleCNCL cancels a pooled transaction on behalf of the account named in the
// request — the address, then the 32-byte hash. Ownership is still checked
// against the pooled sender, so naming an address is not a way to cancel
// somebody else's transaction; the signature check has already established that
// the caller controls the address it named.
//
// The older payload is the bare hash and still means the node's own wallet.
func handleCNCL(byt []byte, reply *[]byte) {

	*reply = []byte("hash is not 32 bytes")

	hash := byt
	if len(byt) == common.AddressLength+common.HashLength {
		hash = byt[common.AddressLength:]
	}
	if len(hash) != common.HashLength {
		return
	}

	owner, ok := callerAddress("CNCL", byt)
	if !ok {
		*reply = []byte("no wallet to cancel on behalf of")
		return
	}
	ownerBytes := owner.GetBytes()

	if tx, ok := transactionsPool.PoolsTx.GetTransactionByHash(hash); ok {
		// Checked before anything is removed: the former pop-and-re-add left
		// the sender's pending spend counted twice.
		if bytes.Equal(tx.TxParam.Sender.GetBytes(), ownerBytes) == false {
			*reply = []byte("you are not the owner of transaction")
			return
		}
		// Dropped, not removed: it leaves unincluded, so its D0 body is swept
		// after the next block (audit 2026-12-04, D0 leak).
		transactionsPool.PoolsTx.DropTransactionByHash(hash)
		transactionsPool.PoolsTx.BanTransactionByHash(hash)
		*reply = []byte("transaction cancelled locally")
		return
	}
	if transactionsPool.PoolTxEscrow.TransactionExists(hash) {
		tx, _ := transactionsPool.PoolTxEscrow.GetTransactionByHash(hash)
		if bytes.Equal(tx.TxParam.Sender.GetBytes(), ownerBytes) == false {
			*reply = []byte("you are not the owner of transaction")
			return
		}
		// Escrow has already been accepted by consensus. Do not remove only
		// this node's copy; the WebUI must submit a signed cancellation tx.
		*reply = []byte("escrow cancellation transaction required")
		return
	}
	if transactionsPool.PoolTxMultiSign.TransactionExists(hash) {
		tx, _ := transactionsPool.PoolTxMultiSign.GetTransactionByHash(hash)
		if bytes.Equal(tx.TxParam.Sender.GetBytes(), ownerBytes) == false {
			*reply = []byte("you are not the owner of transaction")
			return
		}
		// S7-06: like escrow, the multisig pool decides settlement
		// (ProcessTransactionsMultiSign). Removing one node's copy would make
		// it settle differently from the network.
		// The protocol has no multisig cancellation; the transaction settles
		// only once co-signed and otherwise expires from every pool alike.
		*reply = []byte("multisig transactions cannot be cancelled locally: it settles only when co-signed, otherwise it expires")
		return
	}
	*reply = []byte("transaction not found in a cancellable pool")
}

func handleSTAT(byt []byte, reply *[]byte) {
	sm := statistics.GetStatsManager()
	// Copy the statistics under their lock so another refresh cannot change the reply during marshaling.
	// Unlocked by defer, so a panic (nil Stats) cannot leave it held (HOSTSUPPLY-13).
	replyStats := func() statistics.Stats {
		sm.Mu.Lock()
		defer sm.Mu.Unlock()
		return *sm.Stats
	}()
	replyStats.TransactionsPending = transactionsPool.PoolsTx.NumberOfTransactions()
	replyStats.Height = common.GetHeight()
	replyStats.HeightMax = common.GetHeightMax()
	replyStats.Syncing = common.IsSyncing.Load()
	lastBlock, err := blocks.LoadBlock(replyStats.Height)
	if err == nil {
		replyStats.Difficulty = lastBlock.BaseBlock.BaseHeader.Difficulty
	}
	totals := account.Totals()
	replyStats.Balances, replyStats.Staked, replyStats.Rewards = totals.Balances, totals.Staked, totals.Rewards
	msb, err := common.Marshal(replyStats, common.StatDBPrefix)
	if err != nil {
		logger.GetLogger().Println(err)
		return
	}
	*reply = msb
}

func handlePEND(byt []byte, reply *[]byte) {
	// Get pending transactions from all pools.
	//
	// MaturesAt is set for escrow only, where it is the height the transfer
	// settles at. An escrow transaction is confirmed on-chain the moment its
	// block is processed and only then enters the escrow pool
	// (blocks/processTransaction.go), so it is legitimately both "in
	// confirmed_db" and "waiting" until it matures. Reporting it as bare
	// "pending", like a transaction still waiting to reach a block, reads as
	// though it might never land.
	type PendingTx struct {
		Hash      string  `json:"hash"`
		Sender    string  `json:"sender"`
		Recipient string  `json:"recipient"`
		Amount    float64 `json:"amount"`
		Height    int64   `json:"height"`
		Pool      string  `json:"pool"`
		MaturesAt int64   `json:"maturesAt,omitempty"`
		// Multisig only. Approves is the hash of the transaction a
		// co-signature is aimed at — without it an owner with several pending
		// transfers cannot tell which one a signature belongs to. Approvals /
		// Required are the progress on a main transaction.
		Approves  string `json:"approves,omitempty"`
		Approvals int    `json:"approvals,omitempty"`
		Required  int    `json:"required,omitempty"`
	}

	// A request naming an account gets that account's traffic — what it sent and
	// what is coming to it — instead of the whole pool. The pools hold every
	// node's transactions, so an unfiltered answer showed a wallet a list it
	// could not attribute. A bare PEND still returns everything: wallets built
	// before this change send one, and an empty list would read as "nothing
	// pending".
	//
	// Each pool answers at most pendPerPool entries. A named account's are
	// found in the WHOLE pool before that cap (stage 2C task 1, M-7): the
	// first 50 entries filtered missed the account's pending transaction
	// behind better-paying ones, and with it the wallets' in-flight guard.
	const pendPerPool = 50
	scan := pendPerPool
	concerns := func(transactionsDefinition.Transaction) bool { return true }
	if addr, named := requestAccountAddress("PEND", byt); named {
		scan = common.MaxTransactionInPool
		want := addr.GetBytes()
		concerns = func(tx transactionsDefinition.Transaction) bool {
			return bytes.Equal(tx.TxParam.Sender.GetBytes(), want) ||
				bytes.Equal(tx.TxData.Recipient.GetBytes(), want)
		}
	}

	pendingTxs := []PendingTx{}

	// Get from main pool
	txs := transactionsPool.PoolsTx.PeekTransactions(scan, 0)
	found := 0
	for _, tx := range txs {
		if found >= pendPerPool {
			break
		}
		if !concerns(tx) {
			continue
		}
		found++
		pendingTxs = append(pendingTxs, PendingTx{
			Hash:      tx.Hash.GetHex(),
			Sender:    tx.TxParam.Sender.GetHex(),
			Recipient: tx.TxData.Recipient.GetHex(),
			Amount:    float64(tx.TxData.Amount) / 1e8,
			Height:    tx.Height,
			Pool:      "main",
		})
	}

	// Escrow. MaturesAt comes from blocks.EscrowMaturityHeight, which reads the
	// sender account's delay — the value settlement actually gates on. The
	// escrow pool's own ordering key must NOT be used here: it is
	// tx.Height + tx.TxData.EscrowTransactionsDelay, and that field is set only
	// on a ModifyEscrow configuration transaction, so for an ordinary transfer
	// it is zero and the key equals the transaction's own height.
	found = 0
	for _, e := range transactionsPool.PoolTxEscrow.PeekEntries(scan) {
		tx := e.Transaction
		if found >= pendPerPool {
			break
		}
		if !concerns(tx) {
			continue
		}
		found++
		pendingTxs = append(pendingTxs, PendingTx{
			Hash:      tx.Hash.GetHex(),
			Sender:    tx.TxParam.Sender.GetHex(),
			Recipient: tx.TxData.Recipient.GetHex(),
			Amount:    float64(tx.TxData.Amount) / 1e8,
			Height:    tx.Height,
			Pool:      "escrow",
			MaturesAt: blocks.EscrowMaturityHeight(tx),
		})
	}

	// Multisig: this used to call PeekTransactions(50, math.MaxInt64), but the
	// multisig pool matches priority by equality against a key derived from
	// the multi-signature hash, so that query could never match and the wallet
	// showed no pending multi-signature transactions at all. No MaturesAt
	// here: a multisig transaction waits for co-signers, not for a height.
	found = 0
	for _, e := range transactionsPool.PoolTxMultiSign.PeekEntries(scan) {
		tx := e.Transaction
		if found >= pendPerPool {
			break
		}
		if !concerns(tx) {
			continue
		}
		found++
		entry := PendingTx{
			Hash:      tx.Hash.GetHex(),
			Sender:    tx.TxParam.Sender.GetHex(),
			Recipient: tx.TxData.Recipient.GetHex(),
			Amount:    float64(tx.TxData.Amount) / 1e8,
			Height:    tx.Height,
			Pool:      "multisig",
		}
		if bytes.Equal(tx.TxParam.MultiSignTx.GetBytes(), blocks.ZerosHash) {
			// A main transaction: report how far its approvals have got. The
			// group is keyed by this transaction's own hash, which is also the
			// key its co-signatures were pooled under.
			group := transactionsPool.PoolTxMultiSign.PeekTransactions(
				common.MaxTransactionInPool, common.GetInt64FromByte(tx.Hash.GetBytes()))
			entry.Approvals, entry.Required = blocks.CountMultiSignApprovals(tx, group)
		} else {
			entry.Approves = tx.TxParam.MultiSignTx.GetHex()
		}
		pendingTxs = append(pendingTxs, entry)
	}

	result, err := json.Marshal(pendingTxs)
	if err != nil {
		*reply = []byte("[]")
		return
	}
	*reply = result
}

func handlePEER(byt []byte, reply *[]byte) {
	type PeersResponse struct {
		ConnectedPeers []map[string]interface{} `json:"connectedPeers"`
		BannedPeers    []map[string]interface{} `json:"bannedPeers"`
		WhitelistedIPs []string                 `json:"whitelistedIPs"`
		PeerCount      int                      `json:"peerCount"`
		BannedCount    int                      `json:"bannedCount"`
	}

	connectedPeers := tcpip.GetConnectedPeersInfo()
	bannedPeers := tcpip.GetBannedPeersInfo()
	whitelistedIPs := tcpip.GetWhitelistedIPs()

	resp := PeersResponse{
		ConnectedPeers: connectedPeers,
		BannedPeers:    bannedPeers,
		WhitelistedIPs: whitelistedIPs,
		PeerCount:      len(connectedPeers),
		BannedCount:    len(bannedPeers),
	}

	result, err := json.Marshal(resp)
	if err != nil {
		*reply = []byte("{\"error\":\"failed to marshal peer info\"}")
		return
	}
	*reply = result
}

// maxPUBAKeyIDs bounds the key ids one PUBA request asks about.
const maxPUBAKeyIDs = 4

func handlePUBA(line []byte, reply *[]byte) {
	if len(line) < common.AddressLength {
		*reply = []byte("{\"error\":\"invalid address length\"}")
		return
	}

	addr := common.Address{}
	err := addr.Init(line[:common.AddressLength])
	if err != nil {
		*reply = []byte("{\"error\":\"invalid address\"}")
		return
	}

	type PubKeyAddrInfo struct {
		Address string `json:"address"`
		Primary bool   `json:"primary"`
		// Scheme: the signature scheme the key is of - part of its id
		// (protocol 3G-1). A wallet finds its own key by id and scheme.
		Scheme string `json:"scheme,omitempty"`
	}
	type PubKeyResponse struct {
		HasPrimary      bool             `json:"hasPrimary"`
		HasSecondary    bool             `json:"hasSecondary"`
		Addresses       []PubKeyAddrInfo `json:"addresses"`
		RecoveryCommit  string           `json:"recoveryCommit,omitempty"`
		RecoveryPending string           `json:"recoveryPending,omitempty"`
		SpareCommit     string           `json:"spareCommit,omitempty"`
		SparePending    string           `json:"sparePending,omitempty"`
		BoundElsewhere  []string         `json:"boundElsewhere,omitempty"`
	}

	resp := PubKeyResponse{}
	// A key registry the node cannot read is an error reply, never "no
	// keys" (AUD5-3A-3): a wallet that read "no keys" would offer to open
	// an opened account.
	registryFault := func() {
		*reply = []byte("{\"error\":\"the node could not read its key registry - try again\"}")
	}
	// Key ids after the identity (wallet.PUBAPayload): those bound to ANOTHER
	// identity, in force or voided (stage 2B, KEYS-01). Consensus never
	// registers them for this one, so a wallet refuses to publish a reveal
	// into one (recoveryplan). At most a wallet's two keys are asked about.
	ids := line[common.AddressLength:]
	for i := 0; i+common.AddressLength <= len(ids) && i < maxPUBAKeyIDs*common.AddressLength; i += common.AddressLength {
		var id common.Address
		if id.Init(ids[i:i+common.AddressLength]) != nil {
			continue
		}
		bound, err := pubkeys.BoundElsewhereAsOf(id, addr, pubkeys.NoHeightLimit)
		if err != nil {
			registryFault()
			return
		}
		if bound {
			resp.BoundElsewhere = append(resp.BoundElsewhere, id.GetHex())
		}
	}
	// Keys in force only: one a scheme break voided is of no use to the wallet.
	addresses, err := pubkeys.LoadAddressesAsOf(addr, pubkeys.NoHeightLimit)
	if errors.Is(err, pubkeys.ErrRegistryRead) {
		registryFault()
		return
	}
	if err == nil {
		for _, a := range addresses {
			pk, kerr := pubkeys.LoadPubKey(a.GetBytes())
			if errors.Is(kerr, pubkeys.ErrRegistryRead) {
				registryFault()
				return
			}
			resp.Addresses = append(resp.Addresses, PubKeyAddrInfo{
				Address: a.GetHex(),
				Primary: a.Primary,
				Scheme:  pk.Scheme,
			})
		}
	}

	// HasPrimary/HasSecondary must answer "is there a key of the CURRENT
	// scheme", not "is there any key in this slot". After a scheme change the
	// superseded key is still registered and still flagged primary, so the slot
	// looks occupied while nothing can actually verify a signature made under
	// the new scheme — the UI reported "Registered" for a key the node could not
	// use. Same mistake as the retired CHCK once made.
	_, perr := pubkeys.LoadPubKeyOfScheme(addr, common.SigName())
	_, serr := pubkeys.LoadPubKeyOfScheme(addr, common.SigName2())
	if errors.Is(perr, pubkeys.ErrRegistryRead) || errors.Is(serr, pubkeys.ErrRegistryRead) {
		registryFault()
		return
	}
	resp.HasPrimary = perr == nil
	resp.HasSecondary = serr == nil

	height := common.GetHeight() + 1
	acc := account.GetAccount(addr.ByteValue, height)
	var zero [common.AddressLength]byte
	eff := acc.EffectiveRecoveryCommit(height)
	if eff != zero {
		resp.RecoveryCommit = hex.EncodeToString(eff[:])
	}
	if acc.RecoveryPendingCommit != zero && acc.RecoveryPendingCommit != eff {
		resp.RecoveryPending = hex.EncodeToString(acc.RecoveryPendingCommit[:])
	}
	spare := acc.EffectiveSpareCommit(height)
	if spare != zero {
		resp.SpareCommit = hex.EncodeToString(spare[:])
	}
	if acc.SparePendingCommit != zero && acc.SparePendingCommit != spare {
		resp.SparePending = hex.EncodeToString(acc.SparePendingCommit[:])
	}

	result, err := json.Marshal(resp)
	if err != nil {
		*reply = []byte("{\"error\":\"failed to marshal pubkey info\"}")
		return
	}
	*reply = result
}

// handleRBND reports whether a recovery bind is stored under the given
// 32-byte key (common.RecoveryBindKey), from which height, and when its reveal
// becomes possible - so a wallet can tell the owner where the recovery stands.
// The key is a hash; it reveals nothing about the secret.
//
// KEYS-12: it also reports the identity's recovery state at the next block -
// the bind's identity, or the 20 bytes after the key when no bind is stored -
// so a wallet decides whether a bind can still count: the commitment in force
// (commit), the block a pending one replaces it (pendingAt), and the bind epoch
// (epochCommit, epochStart, windowEnd = start+W, nextEpochAt = start+W+expiry,
// the first block a bind can start a new epoch of that commitment). inWindow:
// the bind lies in [epochStart, windowEnd). The node cannot tell which
// commitment a bind is for (the record holds no tag): the wallet compares
// epochCommit with RecoveryCommitmentOfTag of its bind's tag.
func handleRBND(line []byte, reply *[]byte) {
	if len(line) < 32 {
		*reply = []byte("{\"error\":\"invalid bind key length\"}")
		return
	}
	var key [32]byte
	copy(key[:], line[:32])
	resp := struct {
		Exists      bool   `json:"exists"`
		Height      int64  `json:"height,omitempty"`
		ReadyAt     int64  `json:"readyAt,omitempty"`
		ExpiresAt   int64  `json:"expiresAt,omitempty"`
		Identity    string `json:"identity,omitempty"`
		Commit      string `json:"commit,omitempty"`
		PendingAt   int64  `json:"pendingAt,omitempty"`
		EpochCommit string `json:"epochCommit,omitempty"`
		EpochStart  int64  `json:"epochStart,omitempty"`
		WindowEnd   int64  `json:"windowEnd,omitempty"`
		NextEpochAt int64  `json:"nextEpochAt,omitempty"`
		InWindow    bool   `json:"inWindow,omitempty"`
	}{}
	var identity [common.AddressLength]byte
	known := false
	if b, ok := account.GetRecoveryBind(key); ok {
		resp.Exists, resp.Height = true, b.Height
		resp.ReadyAt = b.Height + common.RecoveryBindDelayBlocks
		resp.ExpiresAt = b.Height + common.RecoveryBindExpiryBlocks
		identity, known = b.Identity, true
	} else if len(line) >= 32+common.AddressLength {
		copy(identity[:], line[32:32+common.AddressLength])
		known = true
	}
	if known {
		next := common.GetHeight() + 1
		acc := account.GetAccount(identity, next)
		var zero [common.AddressLength]byte
		resp.Identity = hex.EncodeToString(identity[:])
		if c := acc.EffectiveRecoveryCommit(next); c != zero {
			resp.Commit = hex.EncodeToString(c[:])
		}
		if acc.RecoveryPendingCommit != zero && acc.EffectiveRecoveryCommit(next) != acc.RecoveryPendingCommit {
			resp.PendingAt = acc.RecoveryPendingHeight + common.RecoveryCommitMaturityBlocks
		}
		if acc.RecoveryEpochCommit != zero {
			resp.EpochCommit = hex.EncodeToString(acc.RecoveryEpochCommit[:])
			resp.EpochStart = acc.RecoveryEpochHeight
			resp.WindowEnd = acc.RecoveryEpochHeight + common.RecoveryBindWindowBlocks
			resp.NextEpochAt = resp.WindowEnd + common.RecoveryBindExpiryBlocks
			resp.InWindow = resp.Exists && resp.EpochStart <= resp.Height && resp.Height < resp.WindowEnd
		}
	}
	out, _ := json.Marshal(resp)
	*reply = out
}

func handleVALS(line []byte, reply *[]byte) {
	type ValidatorInfo struct {
		ID               int     `json:"id"`
		DelegatedAddress string  `json:"delegatedAddress"`
		OperatorAddress  string  `json:"operatorAddress"`
		TotalStaked      float64 `json:"totalStaked"`
		StakerCount      int     `json:"stakerCount"`
		IsOperational    bool    `json:"isOperational"`
		// Stage 2C: a recorded operator change - the operator to be (all
		// zeros: none) and the height of the first block it operates. Both
		// absent when nothing is pending.
		PendingOperatorAddress string `json:"pendingOperatorAddress,omitempty"`
		PendingOperatorFrom    int64  `json:"pendingOperatorFrom,omitempty"`
	}
	type VALSResponse struct {
		TotalStaked float64         `json:"totalStaked"`
		Validators  []ValidatorInfo `json:"validators"`
	}

	records := account.DelegatedAccounts()
	totalStaked := records[0].Total

	validators := []ValidatorInfo{}
	// The operator of the next block: what this node would accept now.
	nextHeight := common.GetHeight() + 1
	for i := 1; i < 256; i++ {
		d := records[i]
		totalStaked += d.Total
		sum := d.Total
		activeStakers := int(d.Stakers)
		operatorAddr := d.Operator
		effective := d.PendingSince + common.OperatorChangeDelayBlocks
		if d.PendingSince > 0 && nextHeight >= effective {
			operatorAddr = d.PendingOperator
		}
		if sum == 0 {
			continue
		}
		da := common.GetDelegatedAccountAddress(int16(i))
		info := ValidatorInfo{
			ID:               i,
			DelegatedAddress: da.GetHex(),
			OperatorAddress:  hex.EncodeToString(operatorAddr[:]),
			TotalStaked:      account.Int64toFloat64(sum),
			StakerCount:      activeStakers,
			IsOperational:    operatorAddr != ([20]byte{}),
		}
		// A recorded change is never in force yet for the next block: it is
		// promoted at the end of the block before it takes effect.
		if d.PendingSince > 0 {
			info.PendingOperatorAddress = hex.EncodeToString(d.PendingOperator[:])
			info.PendingOperatorFrom = effective
		}
		validators = append(validators, info)
	}

	resp := VALSResponse{
		TotalStaked: account.Int64toFloat64(totalStaked),
		Validators:  validators,
	}

	result, err := json.Marshal(resp)
	if err != nil {
		*reply = []byte("{\"error\":\"failed to marshal validators\"}")
		return
	}
	*reply = result
}

// Seen replay guards (S7-07), kept for as long as their time can still pass
// the freshness check, so a request is accepted at most once.
var (
	rpcGuardMu   sync.Mutex
	rpcGuardSeen = map[[common.RPCGuardLength]byte]int64{} // guard -> request time
)

// rpcStartSec is the second (unix time) the RPC listener started; 0 = not
// recorded (tests and tools that never run ListenRPC), and then the rule below
// is off. Stage 3B, GENESIS-06 remainder (design section 4).
var rpcStartSec atomic.Int64

// markRPCStart records the second the RPC listener starts.
func markRPCStart(sec int64) { rpcStartSec.Store(sec) }

// errRPCSignedBeforeStart refuses a signed request whose guard time is at or
// before the RPC listener's start: the replay cache is memory-only, so a
// request captured before a restart could otherwise be replayed after it. The
// comparison is <= because guards carry whole seconds: a request of the start
// second may have been signed before the restart. One legitimate request is
// refused - signed and queued while the client reconnected across the restart -
// and the user sends it again (a TRAN carries no guard and is never resent).
var errRPCSignedBeforeStart = errors.New("request was signed before this node started - send it again")

// acceptRPCGuard admits a signed request's guard once, and only while it is
// fresh: within common.RPCGuardMaxAge seconds of now and after the second the
// RPC listener started.
func acceptRPCGuard(guard []byte, now int64) error {
	t := common.RPCGuardTime(guard)
	if t < now-common.RPCGuardMaxAge || t > now+common.RPCGuardMaxAge {
		return fmt.Errorf("request expired or from the future (check the clock)")
	}
	if s := rpcStartSec.Load(); s > 0 && t <= s {
		return errRPCSignedBeforeStart
	}
	var k [common.RPCGuardLength]byte
	copy(k[:], guard)
	rpcGuardMu.Lock()
	defer rpcGuardMu.Unlock()
	for g, gt := range rpcGuardSeen {
		if gt < now-common.RPCGuardMaxAge {
			delete(rpcGuardSeen, g)
		}
	}
	if _, dup := rpcGuardSeen[k]; dup {
		return fmt.Errorf("request already processed (replay)")
	}
	rpcGuardSeen[k] = t
	return nil
}
