package serverrpc

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/rpc"
	"os"
	"strconv"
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

var rpcConnCount int64 // NP-H6: current in-flight RPC connections

// tryAcquireRPCSlot atomically reserves a connection slot if under the cap,
// returning true on success (a rejected acquire rolls the counter back). NP-H6.
func tryAcquireRPCSlot() bool {
	if atomic.AddInt64(&rpcConnCount, 1) > int64(common.MaxConcurrentRPCConnections) {
		atomic.AddInt64(&rpcConnCount, -1)
		return false
	}
	return true
}

func releaseRPCSlot() { atomic.AddInt64(&rpcConnCount, -1) }

// rpcReadIdleTimeout (AUD-M8): how long a connection may sit without sending a
// byte before the server closes it and frees its slot. Idle clients would
// otherwise hold every global slot forever. Not a first-request deadline: a
// client may connect long before it first calls. A var so tests need not wait.
var rpcReadIdleTimeout = 10 * time.Minute

// idleDeadlineConn arms a fresh read deadline before every Read.
type idleDeadlineConn struct {
	net.Conn
	idle time.Duration
}

func (c idleDeadlineConn) Read(b []byte) (int, error) {
	_ = c.Conn.SetReadDeadline(time.Now().Add(c.idle))
	return c.Conn.Read(b)
}

// serveRPCConn serves one connection and always closes it and frees its slot.
func serveRPCConn(c net.Conn, ip string) {
	defer releaseRPCSlot()
	defer c.Close()
	srv := rpc.NewServer()
	srv.Register(&Listener{remoteIP: ip})
	srv.ServeConn(idleDeadlineConn{Conn: c, idle: rpcReadIdleTimeout})
}

func ListenRPC() {
	// NP-C4: bind the wallet-node RPC to loopback by default so unauthenticated
	// operations (e.g. TRAN) are not exposed to the network. Operators who
	// deliberately run the wallet on a separate host can override the bind host
	// via RPC_BIND_ADDRESS (understanding the exposure).
	bindHost := os.Getenv("RPC_BIND_ADDRESS")
	if bindHost == "" {
		bindHost = "127.0.0.1"
	}
	var address = bindHost + ":" + strconv.Itoa(tcpip.Ports[tcpip.RPCTopic])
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
		// NP-H6: bound concurrent RPC connections.
		if !tryAcquireRPCSlot() {
			logger.GetLogger().Printf("RPC connection cap (%d) reached; rejecting %s", common.MaxConcurrentRPCConnections, conn.RemoteAddr())
			conn.Close()
			continue
		}
		remoteIP := extractRemoteIP(conn.RemoteAddr().String())
		go serveRPCConn(conn, remoteIP)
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
	case "ACCT":
		handleACCT(byt, reply)
	case "MINE":
		handleMINE(byt, reply)
	case "ENCR":
		handleENCR(byt, reply)
	case "CHTG":
		handleCHTG(reply)
	case "VOTE":
		handleVOTE(byt, reply)
	case "DETS":
		handleDETS(byt, reply)
	case "STAK":
		handleSTAK(byt, reply)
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
	case "VALS":
		handleVALS(byt, reply)
	default:
		*reply = []byte("Invalid operation")
	}
}

func handleWALL(line []byte, reply *[]byte) {
	logger.GetLogger().Println(string(line))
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
	logger.GetLogger().Println(string(line))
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

// handleCHTG answers the node's ChainTag, 32 bytes: wallets fetch it (no
// signature, they cannot sign before they have it) and bind every signature
// to it. Unset, the answer is an error text, never 32 bytes.
func handleCHTG(reply *[]byte) {
	tag, err := common.ChainTag()
	if err != nil {
		*reply = []byte(err.Error())
		return
	}
	*reply = append([]byte(nil), tag[:]...)
}

func handleHELO(line []byte, reply *[]byte) {
	if common.IsPaused() {
		*reply = []byte("Hi1")

	} else {
		*reply = []byte("Hi0")
	}
}

// miningStarted makes MINE idempotent (S7-06): InitNonceService starts the
// nonce listeners, and a second Listen on their bound ports panicked the node.
var miningStarted atomic.Bool

func startMiningOnce(start func()) bool {
	if !miningStarted.CompareAndSwap(false, true) {
		return false
	}
	start()
	return true
}

func handleMINE(line []byte, reply *[]byte) {
	ip := [4]byte{0, 0, 0, 0}
	if len(line) == 4 {
		copy(ip[:], line)
	}
	firstDel := common.GetDelegatedAccountAddress(1)
	if firstDel.GetHex() != common.GetDelegatedAccount().Hex() {
		started := startMiningOnce(func() {
			nonceServices.InitNonceService()
			go nonceServices.StartSubscribingNonceMsgSelf()
			// Stage 3B: no nonce-topic dial to tcpip.MyIP - the
			// handshake refuses this node's own key there. The node's
			// own blocks come back to it over the self-nonce link
			// (services.BroadcastBlock, ruling R18).
		})
		if bytes.Equal(ip[:], []byte{0, 0, 0, 0}) == false {
			go nonceServices.StartSubscribingNonceMsg(ip)
		}
		if !started {
			*reply = []byte("Mining already running")
			return
		}
		*reply = []byte("Mining initiated")
	} else {
		*reply = []byte("First delegated account just automatically mines")
	}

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
	nonceServices.SetEncryptionData(en1, en2)
	*reply = []byte("Voting for new encryption is successful")
}

func handleGTBL(byt []byte, reply *[]byte) {
	if len(byt) == 2*common.AddressLength {
		addr := common.Address{}
		addr.Init(byt[:common.AddressLength])
		coin := common.Address{}
		coin.Init(byt[common.AddressLength : 2*common.AddressLength])
		inputs := append(append([]byte{}, common.SelectorBalanceOf...), common.LeftPadBytes(addr.GetBytes(), 32)...)

		h := common.GetHeight()

		bl, err := blocks.LoadBlock(h)
		if err != nil {
			*reply = []byte(fmt.Sprint(err))
			return
		}

		// The RPC view: gas-capped, reverted, concurrency-bounded (WEB-05).
		output, _, _, _, _, err := blocks.GetViewFunctionReturnsRPC(coin, inputs, bl)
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

// ltknCache is the LTKN reply built from the token records, with the
// stateDB.TokenListGeneration it was built at (audit stage 2D, Task 5 review
// M5): reading the registry takes one record read per token under the
// EXCLUSIVE StateMutex, so a client polling LTKN would hold up block
// application O(tokens) reads per call. The reply is rebuilt only when the
// generation moved - a block persisted, a rewind, a discard, a token
// registered (also in the open overlay of a sync batch) - and StateMutex is
// held only while rebuilding. Concurrent callers wait on mu for one rebuild.
var ltknCache struct {
	mu    sync.Mutex
	valid bool
	gen   uint64
	reply []byte // nil: no token registered (the reply is left as it is)
}

// ltknRebuilds counts the rebuilds of the LTKN reply (tests).
var ltknRebuilds atomic.Int64

func handleLTKN(line []byte, reply *[]byte) {
	ltknCache.mu.Lock()
	defer ltknCache.mu.Unlock()
	if !ltknCache.valid || ltknCache.gen != stateDB.TokenListGeneration() {
		r, gen, err := buildLTKN()
		if err != nil {
			*reply = []byte(fmt.Sprint(err))
			return
		}
		ltknCache.valid, ltknCache.gen, ltknCache.reply = true, gen, r
	}
	if ltknCache.reply != nil {
		*reply = append([]byte(nil), ltknCache.reply...)
	}
}

// buildLTKN reads the token registry (records persisted and in the open
// overlay) and encodes it: a JSON object keyed by the hex address, keys in
// sorted order, so equal states give equal bytes. It returns the
// generation read together with the registry, under the same lock.
func buildLTKN() ([]byte, uint64, error) {
	ltknRebuilds.Add(1)
	// Exclusively: every store call needs it, reads included (stage 2D); the
	// records read stay out of the overlay.
	blocks.StateMutex.Lock()
	gen := stateDB.TokenListGeneration()
	tokens, err := blocks.State.GetAllRegisteredTokens()
	if derr := blocks.State.DropCleanReads(); err == nil {
		err = derr
	}
	blocks.StateMutex.Unlock()
	if err != nil {
		return nil, 0, fmt.Errorf("cannot read the token registry: %w", err)
	}
	if len(tokens) == 0 {
		return nil, gen, nil
	}
	newAccs := make(map[string]stateDB.TokenInfo, len(tokens))
	for k, v := range tokens {
		newAccs[hex.EncodeToString(k[:])] = v
	}
	am, err := json.Marshal(newAccs) // map keys are written sorted
	if err != nil {
		return nil, 0, err
	}
	return am, gen, nil
}

func handleADEX(byt []byte, reply *[]byte) {
	// NP-H8: validate length before slicing (unauthenticated, network-reachable).
	if len(byt) < common.AddressLength {
		*reply = []byte("invalid ADEX request length")
		return
	}
	dexAcc := account.GetDexAccountByAddressBytes(byt[:common.AddressLength])
	marshal := dexAcc.Marshal()
	*reply = marshal
}

func handleVIEW(line []byte, reply *[]byte) {
	m := blocks.PasiveFunction{}

	err := json.Unmarshal(line, &m)
	if err != nil {
		*reply = []byte(common.RPCViewErrorPrefix + err.Error())
		return
	}

	bl, err := blocks.LoadBlock(m.Height)
	if err != nil {
		*reply = []byte(common.RPCViewErrorPrefix + err.Error())
		return
	}

	// The RPC view: gas-capped, reverted, concurrency-bounded (WEB-05).
	l, _, _, _, _, err := blocks.GetViewFunctionReturnsRPC(m.Address, m.OptData, bl)
	if errors.Is(err, blocks.ErrRPCViewBusy) {
		*reply = []byte(common.RPCViewBusyReply)
		return
	}
	if err != nil {
		// A failed run is an error reply, never success with empty output
		// (AUD5-FINAL), with what the contract returned (a revert reason's
		// ABI encoding, if any) in hex.
		msg := common.RPCViewErrorPrefix + err.Error()
		if l != "" {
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
// voidedState reports why a transaction's value never moved, or "" if it did.
func voidedState(hash []byte) string {
	record, err := database.MainDB.Get(append(common.VoidedTxDBPrefix[:], hash...))
	if err != nil {
		return ""
	}
	return common.VoidedReason(record)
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
	switch {
	case inPoolDB:
		return "pool_db"
	case inMain:
		return "memory_main"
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
		account.AccountsRWMutex.RLock()
		acc := account.Accounts.AllAccounts[byt]
		account.AccountsRWMutex.RUnlock()
		// Same as handleACCT: the state no longer carries the history lists,
		// so fill the transport slices from the DB index - the address-details
		// views (webui explorer, tx history) are built from this reply. The
		// lists end at THIS snapshot's counters (WithTxHistory), so a block
		// applied meanwhile cannot shift them against SentCount.
		acc = account.WithTxHistory(acc, byt, 50)
		am := acc.Marshal()
		*reply = append([]byte("AC"), am...)
		break
	case common.HashLength:
		var tx transactionsDefinition.Transaction
		var err error

		// Check confirmed DB (TT)
		tx, err = transactionsDefinition.LoadFromDBPoolTx(common.TransactionDBPrefix[:], line)
		inConfirmed := err == nil

		// Check pool DB (D0). Only needed for the transaction bytes when the
		// confirmed DB did not have them.
		inPoolDB := false
		if !inConfirmed {
			tx, err = transactionsDefinition.LoadFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], line)
			inPoolDB = err == nil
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
			voidedState(line),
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
	account.AccountsRWMutex.RLock()
	acc := account.Accounts.AllAccounts[byt] // value copy
	account.AccountsRWMutex.RUnlock()
	// The state no longer carries the history lists - fill the transport
	// slices with the last 50 hashes from the DB index. SentCount and
	// ReceivedCount travel alongside, so clients see the true totals even
	// though the lists are capped.
	acc = account.WithTxHistory(acc, byt, 50)
	am := acc.Marshal()

	*reply = am
}

func handleSTAK(line []byte, reply *[]byte) {
	// NP-H7: need the address plus the 1-byte delegated-account index
	// (unauthenticated, network-reachable). n is a byte, so it always indexes
	// StakingAccounts (len 256) safely.
	if len(line) < common.AddressLength+1 {
		*reply = []byte("invalid STAK request length")
		return
	}
	byt := [common.AddressLength]byte{}
	copy(byt[:], line[:common.AddressLength])
	n := int(line[common.AddressLength])
	// StakingAccount is copied by value, but StakingDetails is a map. A value
	// copy therefore still points at the live map and it must be marshalled while
	// holding the read lock. Unlocking before Marshal allowed block processing to
	// update StakingDetails concurrently, causing the runtime fatal error
	// "concurrent map iteration and map write".
	account.StakingRWMutex.RLock()
	acc := account.StakingAccounts[n].AllStakingAccounts[byt]
	am := acc.Marshal()
	account.StakingRWMutex.RUnlock()
	// GetLockedAmount acquires StakingRWMutex internally — must be called outside our lock
	locked, _ := account.GetLockedAmount(byt[:], common.GetHeight(), n)
	*reply = append(am, common.GetByteInt64(locked)...)
}

// handleACCS returns an address's staking accounts across ALL delegated accounts
// in a single response, so clients need one RPC instead of 255 STAK calls.
// Response: a 4-byte little-endian entry count, then per entry a length-prefixed
// blob = marshaled StakingAccount followed by its 8-byte locked amount.
func handleACCS(line []byte, reply *[]byte) {
	if len(line) < common.AddressLength {
		*reply = []byte("invalid ACCS request length")
		return
	}
	byt := [common.AddressLength]byte{}
	copy(byt[:], line[:common.AddressLength])

	// StakingDetails is a map, so Marshal must run under the read lock (see
	// handleSTAK). GetLockedAmount takes the lock itself, so collect the marshaled
	// accounts first and query locked amounts after releasing the lock.
	type stakeEntry struct {
		id        int
		marshaled []byte
	}
	entries := []stakeEntry{}
	account.StakingRWMutex.RLock()
	for i := 1; i < 256; i++ {
		acc := account.StakingAccounts[i].AllStakingAccounts[byt]
		if acc.StakedBalance > 0 || acc.StakingRewards > 0 {
			entries = append(entries, stakeEntry{id: i, marshaled: acc.Marshal()})
		}
	}
	account.StakingRWMutex.RUnlock()

	h := common.GetHeight()
	out := common.GetByteInt32(int32(len(entries)))
	for _, e := range entries {
		locked, _ := account.GetLockedAmount(byt[:], h, e.id)
		blob := make([]byte, 0, len(e.marshaled)+8)
		blob = append(blob, e.marshaled...)
		blob = append(blob, common.GetByteInt64(locked)...)
		out = append(out, common.BytesToLenAndBytes(blob)...)
	}
	*reply = out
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
	// Update pending transactions count in real-time
	sm.Mu.Lock()
	sm.Stats.TransactionsPending = transactionsPool.PoolsTx.NumberOfTransactions()
	sm.Stats.Height = common.GetHeight()
	sm.Stats.HeightMax = common.GetHeightMax()
	sm.Stats.Syncing = common.IsSyncing.Load()
	lastBlock, err := blocks.LoadBlock(sm.Stats.Height)
	if err == nil {
		sm.Stats.Difficulty = lastBlock.BaseBlock.BaseHeader.Difficulty
	}
	sm.Mu.Unlock()
	msb, err := common.Marshal(sm.Stats, common.StatDBPrefix)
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
			resp.Addresses = append(resp.Addresses, PubKeyAddrInfo{
				Address: a.GetHex(),
				Primary: a.Primary,
			})
		}
	}

	// HasPrimary/HasSecondary must answer "is there a key of the CURRENT
	// scheme", not "is there any key in this slot". After a scheme change the
	// superseded key is still registered and still flagged primary, so the slot
	// looks occupied while nothing can actually verify a signature made under
	// the new scheme — the UI reported "Registered" for a key the node could not
	// use. Same mistake as the retired CHCK once made.
	_, perr := pubkeys.LoadPubKeyWithPrimaryOfLength(addr, true, common.PubKeyLength())
	_, serr := pubkeys.LoadPubKeyWithPrimaryOfLength(addr, false, common.PubKeyLength2())
	if errors.Is(perr, pubkeys.ErrRegistryRead) || errors.Is(serr, pubkeys.ErrRegistryRead) {
		registryFault()
		return
	}
	resp.HasPrimary = perr == nil
	resp.HasSecondary = serr == nil

	if acc, ok := account.GetAccountByAddressBytes(addr.GetBytes()); ok {
		var zero [common.AddressLength]byte
		eff := acc.EffectiveRecoveryCommit(common.GetHeight() + 1)
		if eff != zero {
			resp.RecoveryCommit = hex.EncodeToString(eff[:])
		}
		if acc.RecoveryPendingCommit != zero && acc.RecoveryPendingCommit != eff {
			resp.RecoveryPending = hex.EncodeToString(acc.RecoveryPendingCommit[:])
		}
		spare := acc.EffectiveSpareCommit(common.GetHeight() + 1)
		if spare != zero {
			resp.SpareCommit = hex.EncodeToString(spare[:])
		}
		if acc.SparePendingCommit != zero && acc.SparePendingCommit != spare {
			resp.SparePending = hex.EncodeToString(acc.SparePendingCommit[:])
		}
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
func handleRBND(line []byte, reply *[]byte) {
	if len(line) < 32 {
		*reply = []byte("{\"error\":\"invalid bind key length\"}")
		return
	}
	var key [32]byte
	copy(key[:], line[:32])
	resp := struct {
		Exists    bool  `json:"exists"`
		Height    int64 `json:"height,omitempty"`
		ReadyAt   int64 `json:"readyAt,omitempty"`
		ExpiresAt int64 `json:"expiresAt,omitempty"`
	}{}
	if b, ok := account.GetRecoveryBind(key); ok {
		resp.Exists, resp.Height = true, b.Height
		resp.ReadyAt = b.Height + common.RecoveryBindDelayBlocks
		resp.ExpiresAt = b.Height + common.RecoveryBindExpiryBlocks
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

	totalStaked := account.GetStakedInAllDelegatedAccounts()

	validators := []ValidatorInfo{}
	// The operator of the next block: what this node would accept now.
	nextHeight := common.GetHeight() + 1
	account.StakingRWMutex.RLock()
	for i := 1; i < 256; i++ {
		stakers := account.StakingAccounts[i].AllStakingAccounts
		if len(stakers) == 0 {
			continue
		}
		sum := int64(0)
		activeStakers := 0
		for _, sa := range stakers {
			if sa.StakedBalance > 0 {
				sum += sa.StakedBalance
				activeStakers++
			}
		}
		// The operator consensus stores for the next block (stage 2C,
		// account.OperatorAt): the explorer matches block producers to
		// validators by this address.
		operatorAddr, hasOperator := account.OperatorOfLocked(i, nextHeight)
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
			IsOperational:    hasOperator,
		}
		// A recorded change is never in force yet for the next block: it is
		// promoted at the end of the block before it takes effect.
		if pending, from, ok := account.PendingOperatorOfLocked(i); ok {
			info.PendingOperatorAddress = hex.EncodeToString(pending[:])
			info.PendingOperatorFrom = from
		}
		validators = append(validators, info)
	}
	account.StakingRWMutex.RUnlock()
	// Marshal outside the lock — JSON encoding can be slow for large data sets.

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
