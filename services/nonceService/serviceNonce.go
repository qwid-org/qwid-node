package nonceServices

import (
	"bytes"
	crand "crypto/rand"
	"encoding/binary"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/message"
	"github.com/qwid-org/qwid-node/oracles"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/voting"
	"github.com/qwid-org/qwid-node/wallet"
)

// NP-H11: oracle values influence consensus, so they must come from a
// cryptographically secure RNG, not the predictable x/exp/rand.
func cryptoRandInt63() int64 {
	var b [8]byte
	if _, err := crand.Read(b[:]); err != nil {
		logger.GetLogger().Println("crypto/rand failed:", err)
		return 0
	}
	return int64(binary.BigEndian.Uint64(b[:]) >> 1)
}

func cryptoRandIntn(n int64) int64 {
	if n <= 0 {
		return 0
	}
	return cryptoRandInt63() % n
}

var lastReplyPerPeer = make(map[[4]byte]time.Time)
var lastReplyMutex sync.Mutex
var EncryptionOptData []byte
var encryptionMutex sync.Mutex

func init() {
	ResetToDefaultEncryptionOptData()
}

func ResetToDefaultEncryptionOptData() {
	encryptionMutex.Lock()
	defer encryptionMutex.Unlock()
	// Encryption1 and Encryption2 when changed than needs to add bytes
	encryption1 := common.BytesToLenAndBytes([]byte{})
	encryption2 := common.BytesToLenAndBytes([]byte{})
	EncryptionOptData = append(encryption1, encryption2...)
}

func SetEncryptionData(ne1 []byte, ne2 []byte) {
	encryptionMutex.Lock()
	defer encryptionMutex.Unlock()
	// Encryption1 and Encryption2 when changed than needs to add bytes
	encryption1 := common.BytesToLenAndBytes(ne1)
	encryption2 := common.BytesToLenAndBytes(ne2)
	EncryptionOptData = append(encryption1, encryption2...)
}

func InitNonceService() {
	services.SendMutexNonce.Lock()
	services.SendChanNonce = make(chan []byte, 100)

	services.SendChanSelfNonce = make(chan []byte, 100)
	services.SendMutexNonce.Unlock()
	startPublishingNonceMsg()
	time.Sleep(time.Second)
	go sendNonceMsgInLoop()
	go sendNonceMsgInLoopSelf()
}

// errNoSigningKey: the node has no registered key of a live scheme, so it
// sends no nonce (already warned about, at most once a minute).
var errNoSigningKey = errors.New("no registered key of a live signature scheme")

// errSigningKeyUnreadable: the node could not read its own key registry, so
// it sends no nonce this round (AUD5-3A-3; logged where it arises, at most
// once a minute, services.NoteLocalSigningFault).
var errSigningKeyUnreadable = services.ErrSigningKeyUnreadable

var lastNoSigningKeyWarning atomic.Int64

func shouldWarnNoSigningKey() bool {
	now := time.Now().Unix()
	last := lastNoSigningKeyWarning.Load()
	return now-last >= 60 && lastNoSigningKeyWarning.CompareAndSwap(last, now)
}

// errNoTipHash: the node cannot read its tip's hash, so it sends no nonce. A
// nonce names the block it was built on, and an embedded one must name the
// containing block's ancestor (GENESIS-03): a nonce naming an empty hash would
// be refused in every block.
var errNoTipHash = errors.New("cannot read the hash of the tip block - not sending a nonce")

var lastNoTipHashWarning atomic.Int64

// shouldWarnNonceError says whether a nonce path logs err from
// generateNonceMsg: errNoSigningKey and errSigningKeyUnreadable never (they
// are warned where they arise, at most once a minute), errNoTipHash at most once a minute - the paths try
// about once a second - and any other error always.
func shouldWarnNonceError(err error) bool {
	switch err {
	case errNoSigningKey, errSigningKeyUnreadable:
		return false
	case errNoTipHash:
		now := time.Now().Unix()
		last := lastNoTipHashWarning.Load()
		return now-last >= 60 && lastNoTipHashWarning.CompareAndSwap(last, now)
	}
	return true
}

func generateNonceMsg(topic [2]byte) (message.TransactionsMessage, error) {
	h := common.GetHeight()
	lastBlockHash, err := blocks.LoadHashOfBlock(h)
	if err != nil || len(lastBlockHash) != common.HashLength {
		return message.TransactionsMessage{}, errNoTipHash
	}
	w := wallet.GetActiveWallet()
	primary := common.GetNodeSignPrimary(h)
	sender := wallet.GetActiveWallet().MainAddress

	var nonceTransaction transactionsDefinition.Transaction
	tp := transactionsDefinition.TxParam{
		ChainID:     common.GetChainID(),
		Sender:      sender,
		SendingTime: common.GetCurrentTimeStampInSecond(),
		Nonce:       0,
	}
	optData := common.GetByteInt64(h)
	optData = append(optData, lastBlockHash...)

	// The QWD/USD quote (for now the fixed 0.1, oracles.FixedQWDUSDPrice), taken from the cache the background price feed
	// keeps warm (oracles.StartPriceFeed). This read never blocks and never
	// fails: a node whose feed is down submits 0, which GeneratePriceData skips,
	// so it drops out of the median instead of dragging it with a made-up
	// number. Block production is unaffected either way.
	priceOracle, ok := oracles.CurrentPrice()
	if !ok {
		priceOracle = 0
	}
	optData = append(optData, common.GetByteInt64(priceOracle)...)
	// The former rand proposal slot stays in the layout, zeroed: RAND now
	// comes from the producers' RANDAO reveals (S4-06), not from nonces.
	optData = append(optData, common.GetByteInt64(0)...)

	voting.VotesEncryptionMutex.Lock()
	if voting.AfterReset {
		ResetToDefaultEncryptionOptData()
		voting.AfterReset = false
	}
	voting.VotesEncryptionMutex.Unlock()

	// NP-M12: read EncryptionOptData under encryptionMutex — the lock the writers
	// (SetEncryptionData/ResetToDefaultEncryptionOptData) hold — not VotesEncryptionMutex.
	encryptionMutex.Lock()
	optData = append(optData, EncryptionOptData...)
	encryptionMutex.Unlock()
	// Room for the second signature (audit 2026-11-14), filled below.
	optData = append(optData, common.BytesToLenAndBytes(nil)...)

	// Nonce transactions never carry a pubkey. Key registration happens through
	// exactly one channel: a transaction the operator sends MANUALLY with the
	// pubkey included (signed with that key), processed by ProcessBlockPubKey
	// when it lands in a block. Sign only with a key peers can verify - a
	// registered key of a live scheme. Without one, send no nonce at all: an
	// unverifiable nonce reads as a forgery and gets this node banned, cutting
	// it off from the chain it can still follow.
	pubkey := common.PubKey{}
	slot, ok, serr := services.SigningSlotChecked(sender, primary, w.Account1.PublicKey.GetBytes(), w.Account2.PublicKey.GetBytes())
	if serr != nil {
		// This node's registry could not be read (AUD5-3A-3): no nonce this
		// round, logged at most once a minute.
		services.NoteLocalSigningFault(serr)
		return message.TransactionsMessage{}, errSigningKeyUnreadable
	}
	if !ok {
		if shouldWarnNoSigningKey() {
			logger.GetLogger().Println("WARNING: this node holds no registered key of a live signature scheme - " +
				"not sending nonces (it keeps following the chain). Register the key of the current scheme " +
				"by sending a transaction with the pubkey included")
		}
		return message.TransactionsMessage{}, errNoSigningKey
	}
	primary = slot

	dataTx := transactionsDefinition.TxData{
		Recipient: common.GetDelegatedAccount(), // will be delegated account temporary
		Amount:    0,
		OptData:   optData[:],
		Pubkey:    pubkey,
	}
	nonceTransaction = transactionsDefinition.Transaction{
		TxData:    dataTx,
		TxParam:   tp,
		Hash:      common.Hash{},
		Signature: common.Signature{},
		Height:    h + 1,
		GasPrice:  0,
		GasUsage:  0,
	}

	// With the primary live, the spare signs the nonce too: a validator holding
	// an eligible spare key counts (vote and price) only with both signatures,
	// so breaking one scheme no longer forges its vote (blocks.ProofCounts).
	// A registry that cannot be read sends no nonce: one without the second
	// signature would not count where it should (AUD5-3A-3).
	spareRegistered := false
	if primary && !common.IsPaused() {
		reg, rerr := ownKeyRegistered(sender, false, w.Account2.PublicKey.GetBytes())
		if rerr != nil {
			services.NoteLocalSigningFault(rerr)
			return message.TransactionsMessage{}, errSigningKeyUnreadable
		}
		spareRegistered = reg
	}
	if spareRegistered {
		if msg, merr := transactionsDefinition.NonceSecondSignatureMessage(nonceTransaction); merr == nil {
			if sig2, serr := w.Sign(msg, false); serr == nil {
				_ = transactionsDefinition.SetNonceSecondSignature(&nonceTransaction, sig2.GetBytes())
			}
		}
	}

	err = (&nonceTransaction).CalcHashAndSet()
	if err != nil {
		return message.TransactionsMessage{}, err
	}

	err = (&nonceTransaction).SignNonce(w, primary)
	if err != nil {
		return message.TransactionsMessage{}, err
	}

	bm := message.BaseMessage{
		Head:    []byte("nn"),
		ChainID: common.GetChainID(),
	}
	bb := nonceTransaction.GetBytes()
	n := message.TransactionsMessage{
		BaseMessage:       bm,
		TransactionsBytes: map[[2]byte][][]byte{topic: {bb}},
	}

	return n, nil
}

func sendNonceMsgInLoopSelf() {
	var topic = [2]byte{'S', 'S'}
	// Q:
	for {
		ret := sendNonceMsgSelf(tcpip.MyIPSelfNonce, topic)

		if !ret {
			time.Sleep(3 * time.Second)
		}

		// select {
		// case s := <-chanRecv:
		// 	if len(s) == 4 && bytes.Equal(s, []byte("EXIT")) {
		// 		break Q
		// 	}
		// default:

		// }
		time.Sleep(time.Second)
	}
}

// isEligibleProducer is the testable core of canProduce: given the operator
// address, its delegated-account id, and whether its pubkey is registered
// on-chain, report whether it may produce the block at height (the next one:
// the account's operator for it, account.OperatorAt).
func isEligibleProducer(operator common.Address, delID int, pubkeyRegistered bool, height int64) bool {
	if !pubkeyRegistered {
		return false
	}
	return account.IsTop128StakingNode(delID, operator, height)
}

// canProduce reports whether this node is currently an eligible block producer:
// its operator pubkey is registered on-chain (so peers can verify the blocks it
// signs) and it is a staked top-128 validator. A node that is not (yet) a
// registered, staked validator must not emit nonces — peers cannot verify them
// and would otherwise reject/ban us.
func canProduce() bool {
	w := wallet.GetActiveWallet()
	if w == nil {
		return false
	}
	operator := w.MainAddress
	registered, ok := operatorKeyRegistered(operator)
	if !ok {
		return false
	}
	delID, err := account.IntDelegatedAccountFromAddress(common.GetDelegatedAccount())
	if err != nil {
		return false
	}
	return isEligibleProducer(operator, delID, registered, common.GetHeight()+1)
}

// mayEmitNonce: a node that is behind, syncing, or neither a registered,
// staked producer nor a registered attester must not emit nonces - neither in
// the send loop nor as a reply (S2-09). An attester's nonce is an attestation
// (docs/SPEC_attestation_difficulty.md). Nor while a fork rewind holds own
// production (services.ProductionHeld, AUD5-3A-4): no own nonce, attestations
// included (ruling R4).
func mayEmitNonce() bool {
	if common.IsBehindNetwork() || common.IsSyncing.Load() {
		return false
	}
	if services.ProductionHeld(time.Now()) {
		return false
	}
	return canEmit()
}

// canEmit is canProduce widened to attesters.
func canEmit() bool {
	w := wallet.GetActiveWallet()
	if w == nil {
		return false
	}
	operator := w.MainAddress
	registered, ok := operatorKeyRegistered(operator)
	if !ok {
		return false
	}
	delID, err := account.IntDelegatedAccountFromAddress(common.GetDelegatedAccount())
	if err != nil {
		return false
	}
	return isEligibleEmitter(operator, delID, registered, common.GetHeight()+1)
}

// operatorKeyRegistered reports whether operator has a primary key
// registered; ok is false when the registry could not be read (AUD5-3A-3):
// nothing is emitted this round, the fault is logged at most once a minute
// (services.NoteLocalSigningFault), and nothing is judged.
func operatorKeyRegistered(operator common.Address) (registered, ok bool) {
	_, err := pubkeys.LoadPubKeyWithPrimary(operator, true)
	if errors.Is(err, pubkeys.ErrRegistryRead) {
		services.NoteLocalSigningFault(err)
		return false, false
	}
	return err == nil, true
}

// isEligibleEmitter is the testable core of canEmit: a registered operator
// that may produce, or - attestations on - attest for a block at height.
func isEligibleEmitter(operator common.Address, delID int, pubkeyRegistered bool, height int64) bool {
	if !pubkeyRegistered {
		return false
	}
	return nonceSenderRole(delID, operator, height) != roleNone
}

type nonceRole int

const (
	roleNone nonceRole = iota
	// roleValidator: a top-128 operator; its nonce carries price and votes
	// and backs them as an oracle proof.
	roleValidator
	// roleAttester: the operator of an account that cannot produce; its nonce
	// is an attestation and nothing else.
	roleAttester
)

// nonceSenderRole says what a nonce signed by sender for delegated account n
// is to a node about to receive the block at height, in the current
// (parent) staking state.
func nonceSenderRole(n int, sender common.Address, height int64) nonceRole {
	view := roleView(height)
	if view.IsTop128StakingNode(n, sender) {
		return roleValidator
	}
	if common.AttestationsEnabled() && view.IsAttester(n, sender) {
		return roleAttester
	}
	return roleNone
}

// roleMemo is the staking view nonceSenderRole last judged on, with the
// height and staking generation it was built for (stage 3E section 2,
// DELTA-06, ruling R3: only the nonce service memoises a view). Every nonce
// of a height is judged on it until the staking state changes.
var roleMemo struct {
	sync.Mutex
	view       *account.DelegatedView
	height     int64
	generation uint64
}

// roleView is the live staking state's view for height, memoised on
// (height, account.StakingGeneration()). The generation is read before and
// after the view is built: it moves, under the staking write lock, with every
// change of the state, so a view built while one ran is not kept.
func roleView(height int64) *account.DelegatedView {
	roleMemo.Lock()
	defer roleMemo.Unlock()
	gen := account.StakingGeneration()
	if roleMemo.view != nil && roleMemo.height == height && roleMemo.generation == gen {
		return roleMemo.view
	}
	view := account.LiveView(height)
	if account.StakingGeneration() == gen {
		roleMemo.view, roleMemo.height, roleMemo.generation = view, height, gen
	} else {
		roleMemo.view = nil
	}
	return view
}

func sendNonceMsg(ip [4]byte, topic [2]byte) bool {
	if !mayEmitNonce() {
		return false
	}
	n, err := generateNonceMsg(topic)
	if err != nil {
		if shouldWarnNonceError(err) {
			logger.GetLogger().Println(err)
		}
		return false
	}
	if !Send(ip, n.GetBytes()) {
		logger.GetLogger().Println("could not send nonce message")
		return false
	}
	noteOwnNonceSent()
	return true
}

// lastAttestationSentLog is when the attestation-sent line was last logged
// (unix nanoseconds).
var lastAttestationSentLog atomic.Int64

// noteOwnNonceSent logs, at most once a minute, that this node sent an
// attestation - its nonce while its delegated account cannot produce at the
// next height (Task 13 F5: an attester logged nothing).
func noteOwnNonceSent() {
	w := wallet.GetActiveWallet()
	if w == nil {
		return
	}
	delID, err := account.IntDelegatedAccountFromAddress(common.GetDelegatedAccount())
	if err != nil {
		return
	}
	height := common.GetHeight() + 1
	noteAttestationSent(nonceSenderRole(delID, w.MainAddress, height), height, delID, time.Now())
}

// noteAttestationSent is noteOwnNonceSent's testable core; it reports whether
// it logged.
func noteAttestationSent(role nonceRole, height int64, delID int, now time.Time) bool {
	if role != roleAttester {
		return false
	}
	t := now.UnixNano()
	last := lastAttestationSentLog.Load()
	if t-last < int64(nonceLocalFaultLogInterval) || !lastAttestationSentLog.CompareAndSwap(last, t) {
		return false
	}
	logger.GetLogger().Printf("attestation sent for height %d (delegated account %d)", height, delID)
	return true
}

func sendNonceMsgSelf(ip [4]byte, topic [2]byte) bool {
	if common.IsBehindNetwork() {
		return false
	}
	// Mirror sendNonceMsg: a node importing blocks must not emit nonces on the
	// self-nonce path either. Relying on the IsSyncing check in OnMessage alone
	// would leave block production one refactor away from restarting mid-sync.
	if common.IsSyncing.Load() {
		return false
	}
	if !canProduce() {
		return false
	}
	n, err := generateNonceMsg(topic)
	if err != nil {
		if shouldWarnNonceError(err) {
			logger.GetLogger().Println(err)
		}
		return false
	}
	if !SendSelf(ip, n.GetBytes()) {
		logger.GetLogger().Println("could not send self nonce message")
		return false
	}
	return true
}

func Send(addr [4]byte, nb []byte) bool {
	nb = append(addr[:], nb...)
	if services.SendMutexNonce.TryLock() {
		defer services.SendMutexNonce.Unlock()
		select {
		case services.SendChanNonce <- nb:
			return true
		default:
			return false
		}
	}
	return false
}

func SendSelf(addr [4]byte, nb []byte) bool {
	nb = append(addr[:], nb...)
	if services.SendMutexSelfNonce.TryLock() {
		defer services.SendMutexSelfNonce.Unlock()
		select {
		case services.SendChanSelfNonce <- nb:
			return true
		default:
			return false
		}
	}
	return false
}

func sendNonceMsgInLoop() {
	for {
		if len(tcpip.GetPeersConnected(tcpip.NonceTopic)) == 0 {
			time.Sleep(3 * time.Second)
			continue
		}
		var topic = [2]byte{'N', 'N'}
		ret := sendNonceMsg([4]byte{0, 0, 0, 0}, topic)
		if !ret {
			time.Sleep(3 * time.Second)
		}
		time.Sleep(10 * time.Second)
	}
}

func startPublishingNonceMsg() {
	tcpip.RegisterTopicHandler(tcpip.NonceTopic, OnMessage)
	go tcpip.StartNewListener(tcpip.NonceTopic)
	go tcpip.LoopSend(services.SendChanNonce, tcpip.NonceTopic)
	tcpip.RegisterTopicHandler(tcpip.SelfNonceTopic, OnMessage)
	go tcpip.StartNewListener(tcpip.SelfNonceTopic)
	go tcpip.LoopSend(services.SendChanSelfNonce, tcpip.SelfNonceTopic)
}

func StartSubscribingNonceMsg(ip [4]byte) {
	recvChan := make(chan []byte, 100) // Use a buffered channel
	quit := false
	var ipr [4]byte
	go tcpip.StartNewConnection(ip, recvChan, tcpip.NonceTopic)
	for !services.QUIT.Load() && !quit {
		select {
		case s := <-recvChan:
			if len(s) == 4 && bytes.Equal(s, []byte("EXIT")) {
				quit = true
				break
			}
			if len(s) > 4 {
				copy(ipr[:], s[:4])
				OnMessage(ipr, s[4:])
				//send reply to valid nonce message from other nodes
				if !bytes.Equal(ipr[:], tcpip.MyIP[:]) && !bytes.Equal(ipr[:], []byte{0, 0, 0, 0}) {
					lastReplyMutex.Lock()
					lastTime := lastReplyPerPeer[ipr]
					if time.Since(lastTime) >= 5*time.Second {
						lastReplyPerPeer[ipr] = time.Now()
						lastReplyMutex.Unlock()
						sendReply(ipr)
					} else {
						lastReplyMutex.Unlock()
					}
				}
			}
		case <-tcpip.Quit:
			services.QUIT.Store(true)
		}
	}
}

func sendReply(addr [4]byte) {
	if !mayEmitNonce() {
		return
	}
	logger.GetLogger().Println("send reply to", tcpip.PeerLabel(addr))
	var topic = [2]byte{'N', 'N'}
	n, err := generateNonceMsg(topic)
	if err != nil {
		if shouldWarnNonceError(err) {
			logger.GetLogger().Println(err)
		}
		return
	}
	if Send(addr, n.GetBytes()) {
		logger.GetLogger().Println("send reply sent to", tcpip.PeerLabel(addr))
		noteOwnNonceSent()
	}
}

func StartSubscribingNonceMsgSelf() {
	recvChanSelf := make(chan []byte, 100) // Use a buffered channel
	recvChanExit := make(chan []byte, 100) // Use a buffered channel
	quit := false
	var ip [4]byte
	go tcpip.StartNewConnection(tcpip.MyIPSelfNonce, recvChanSelf, tcpip.SelfNonceTopic)

	for !services.QUIT.Load() && !quit {
		select {
		case s := <-recvChanSelf:
			if len(s) == 4 && bytes.Equal(s, []byte("EXIT")) {
				recvChanExit <- s
				quit = true
				break
			}
			if len(s) > 4 {
				copy(ip[:], s[:4])
				OnMessage(ip, s[4:])
			}
		case <-tcpip.Quit:
			services.QUIT.Store(true)
		default:

			// Optional: Add a small sleep to prevent busy-waiting
			time.Sleep(time.Millisecond)
		}
	}
}

// ownKeyRegistered reports whether own - this node's key of the given slot -
// is registered to addr and in force. A registry that cannot be read is an
// error (services.ErrSigningKeyUnreadable), never "not registered".
func ownKeyRegistered(addr common.Address, primary bool, own []byte) (bool, error) {
	if len(own) == 0 {
		return false, nil
	}
	return services.OwnKeyInForce(addr, own, primary)
}
