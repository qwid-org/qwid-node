package nonceServices

import (
	"bytes"
	"errors"
	"fmt"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/qwid-org/qwid-node/logger"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/message"
	"github.com/qwid-org/qwid-node/oracles"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/services/transactionServices"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
	"github.com/qwid-org/qwid-node/voting"
	"github.com/qwid-org/qwid-node/wallet"
)

func OnMessage(addr [4]byte, m []byte) {
	if common.IsSyncing.Load() {
		return
	}

	h := common.GetHeight()

	defer func() {
		if r := recover(); r != nil {
			debug.PrintStack()
			logger.GetLogger().Println("recover (nonce Msg)", r)
		}

	}()

	isValid, amsg := message.CheckValidMessage(m)
	if isValid == false {
		logger.GetLogger().Println("nonce msg validation fails")
		penalizePeer(addr)
		return
	}
	tcpip.ValidRegisterPeer(addr)
	switch string(amsg.GetHead()) {
	case "nn": // nonce

		//common.NonceMutex.Lock()
		//defer common.NonceMutex.Unlock()
		//fmt.Printf("%v", nonceTransaction)
		//var topic [2]byte
		// Items under TT/BB are verified by the decoder: a registry read
		// fault there drops the message, charging nobody (AUD5-3A-3).
		var txn map[[2]byte][]transactionsDefinition.Transaction
		var err error
		if fault := blocks.GuardLocalFault(func() {
			txn, err = amsg.(message.TransactionsMessage).GetNonceTransactionsFromBytes()
		}); fault != nil {
			noteNonceLocalFault(fault)
			return
		}
		if err != nil {
			if errors.Is(err, message.ErrNonceMessageShape) {
				// No honest node sends more than one nonce in a message.
				penalizePeer(addr)
			}
			return
		}
		nonceTransaction := map[[2]byte]transactionsDefinition.Transaction{}

		for k, v := range txn {
			// Skip a topic with no items: v[0] panics on an empty list, which a
			// malformed peer message can produce (QWID-2026-17).
			if len(v) == 0 {
				continue
			}
			nonceTransaction[k] = v[0]
		}
		transaction := firstNonce(nonceTransaction)

		nonceHeight := transaction.GetHeight()
		// checking if proper height
		if nonceHeight < 1 || nonceHeight != h+1 {
			//logger.GetLogger().Print("nonce height invalid")
			return
		}
		var nonceHash [32]byte
		copy(nonceHash[:], transaction.GetHash().GetBytes())
		if nonceAlreadyProcessed(nonceHash) { // S2-08: replay
			return
		}
		// A registry read fault while verifying is this node's: the nonce is
		// dropped, its sender not charged, nothing recorded (AUD5-3A-3).
		if fault := blocks.GuardLocalFault(func() {
			isValid = transaction.VerifyNonce(common.SigName(), common.SigName2(), common.IsPaused(), common.IsPaused2())
		}); fault != nil {
			noteNonceLocalFault(fault)
			return
		}
		if isValid == false {
			// Distinguish an unregistered/unknown sender (we may simply be behind,
			// or the sender has not registered its pubkey on-chain yet) from a
			// genuinely bad signature. Only the latter is malicious and warrants a
			// ban; banning on a missing pubkey would ban our own sync source.
			sender := transaction.GetSenderAddress()
			sigb := transaction.GetSignature().GetBytes()
			// A flag other than 0 or 1 is read as an empty signature is: no
			// primary key (common.SignatureFlag, stage 3E section 5).
			primary, _ := common.SignatureFlag(sigb)
			if _, perr := pubkeys.LoadPubKeyWithPrimary(sender, primary); perr != nil {
				if errors.Is(perr, pubkeys.ErrRegistryRead) {
					noteNonceLocalFault(perr)
					return
				}
				logger.Limited().Println("nonce from sender with unregistered pubkey, ignoring (not banning)")
				return
			}
			logger.Limited().Println("nonce signature is invalid")
			penalizePeer(addr)
			return
		}
		//register checked Node IP
		tcpip.NodeRegisterPeer(addr)
		txDelAcc := transaction.TxData.Recipient
		n, err := account.IntDelegatedAccountFromAddress(txDelAcc)
		if err != nil {
			return
		}
		// Authorize the sender before mutating any oracle or voting state.  The
		// recipient is supplied by the sender, so a valid signature alone does not
		// prove that the sender controls the delegated account named there.
		mainAddress := transaction.GetSenderAddress()
		role := nonceSenderRole(n, mainAddress, nonceHeight)
		if role == roleNone {
			logger.GetLogger().Println("sender is neither an eligible top-128 staking node nor an attester", n, mainAddress.GetBytes()[:5])
			penalizePeer(addr)
			return
		}
		var self common.Address
		if w := wallet.GetActiveWallet(); w != nil {
			self = w.MainAddress
		}
		if !recordNonce(role, &transaction, h, nonceHash, mainAddress, self, txDelAcc, n, nonceHeight) {
			return
		}

		lastBlock, err := blocks.LoadBlock(h)
		if err != nil {
			logger.GetLogger().Println(err)
			return
		}

		// Not our second (or our stake has not matured): nothing to build. A
		// few hashes, checked before the pool is peeked and a merkle tree built.
		if !services.ProducerMayTry(lastBlock, nonceHeight) {
			return
		}
		produceCandidate(transaction, lastBlock, nonceHeight)

		return
	case "rb": //reject block

	case "bl": //block

		common.BlockMutex.Lock()
		defer common.BlockMutex.Unlock()

		// Re-read height under the lock: another goroutine may have advanced it
		// between the top-of-OnMessage read and acquiring BlockMutex.
		h = common.GetHeight()

		lastBlock, err := blocks.LoadBlock(h)
		if err != nil {
			logger.GetLogger().Println(err)
			return
		}
		logger.GetLogger().Printf("+++++ Processing block in nonce service ++++++")
		txnbytes := amsg.GetTransactionsBytes()
		// A block message carries exactly one block: one field, one item
		// (GenerateBlockMessage). The handler judges every block against the
		// height and parent it read above, so a second block in the same
		// message - the same block again, or a competitor - would be judged
		// on a parent that is no longer our tip and, failing the state root
		// there, rewind the block just applied (review 2026-12-18 K1).
		if !singleBlockMessage(txnbytes) {
			logger.GetLogger().Println("block message carries more than one block - refused")
			penalizePeer(addr)
			return
		}
		for k, v := range txnbytes {
			if k[0] == byte('N') {
				// v[0] panics on an empty item list from a malformed peer
				// message (QWID-2026-17).
				if len(v) == 0 {
					continue
				}
				newBlock, err := (blocks.Block{}).GetFromBytes(v[0])
				if err != nil {
					logger.GetLogger().Println(err)
					logger.GetLogger().Println("cannot load blocks from bytes")
					penalizePeer(addr)
					return
				}

				if newBlock.GetHeader().Height != h+1 {
					logger.GetLogger().Println("block of too short chain")
					return
				}
				// A block on a different parent is a competing branch, which
				// honest producers create whenever two of them build the same
				// height - not misbehaviour. Penalising it banned honest
				// peers within seconds of a fork race (S1-07 bans are real),
				// and a banned peer can no longer be synced from, so the node
				// stayed on its branch for good (audit F3-02). Leave it to
				// the sync service, which resolves forks from verified headers.
				if !bytes.Equal(newBlock.GetHeader().PreviousHash.GetBytes(), lastBlock.BlockHash.GetBytes()) {
					logger.GetLogger().Println("block does not build on our tip - leaving it to sync")
					return
				}
				// Adoption timing (F-CONS-01): a block from the near future
				// waits for its second, so stamping ahead buys no head start;
				// a block stamped long before it arrived was held back, and is
				// left to sync.
				wait, adopt := liveAdoption(newBlock.GetBlockTimeStamp(), common.GetCurrentTimeStampInSecond())
				if !adopt {
					logger.GetLogger().Printf("block %d is stamped %ds ago - leaving it to sync", newBlock.GetHeader().Height,
						common.GetCurrentTimeStampInSecond()-newBlock.GetBlockTimeStamp())
					return
				}
				source := addr
				if ip, ok := tcpip.RealIPForHandle(addr); ok {
					source = ip
				}
				// The producer and the header signature, judged before
				// anything is applied (AUD5-3A-6, COORD-02) and before
				// CheckBaseBlock (R4-CONSENSUS-04): the lottery needs no
				// stake, so anyone could otherwise make the node apply and
				// reset for a block whose only fault is its producer, and a
				// registered key that operates nothing could make it
				// authenticate up to 255 proofs and 254 attestations per
				// message. The live state is the parent's (the block builds
				// on our tip, checked above), so the verdict is the one
				// application would give. A held block comes back through
				// OnMessage at its second and is judged then, on the state
				// it is applied on.
				var view *account.DelegatedView
				var refusal error
				if fault := blocks.GuardLocalFault(func() {
					view, refusal = blocks.LiveProducerFacts(&newBlock, lastBlock)
				}); fault != nil || errors.Is(refusal, blocks.ErrLocalStorage) {
					noteNonceLocalFault(errors.Join(fault, refusal))
					return
				}
				if refusal != nil {
					refuseLiveBlock(addr, source, newBlock, lastBlock, refusal)
					return
				}
				merkleTrie, err := checkLiveBase(newBlock, lastBlock, true)
				defer merkleTrie.Destroy()
				if errors.Is(err, blocks.ErrLocalStorage) {
					// This node could not read its own storage (AUD5-3A-3):
					// the block is left unjudged - no penalty, no reset - and
					// comes back through the normal paths (a later
					// broadcast, or sync).
					noteNonceLocalFault(err)
					return
				}
				if err != nil {
					logger.GetLogger().Println(err)
					penalizePeer(addr)
					return
				}
				// The exact lottery on the facts' view (stage 3E section
				// 1.5), after CheckBaseBlock authenticated the attestations
				// it settles.
				if fault := blocks.GuardLocalFault(func() {
					refusal = blocks.LiveLotteryRefusal(view, &newBlock, lastBlock)
				}); fault != nil || errors.Is(refusal, blocks.ErrLocalStorage) {
					noteNonceLocalFault(errors.Join(fault, refusal))
					return
				}
				if refusal != nil {
					// CheckBaseBlock bound BlockHash to the block: only now
					// may it name the candidate to drop.
					discardLiveCandidate(newBlock.BlockHash)
					refuseLiveBlock(addr, source, newBlock, lastBlock, refusal)
					return
				}
				if wait > 0 {
					// The decoder's byte slices alias the wire. Give the held block
					// its own backing so other envelope items can be collected.
					owned, err := (blocks.Block{}).GetFromBytes(bytes.Clone(v[0]))
					if err != nil {
						return
					}
					holdLiveBlock(owned, wait, func() { OnMessage(addr, services.GenerateBlockMessage(owned).GetBytes()) })
					return
				}
				producer, _ := account.IntDelegatedAccountFromAddress(newBlock.GetHeader().DelegatedAccount)
				transactionServices.TrackLiveCandidate(producer, newBlock.BlockHash)
				hashesMissing := liveMissingBodies(newBlock)
				if len(hashesMissing) > 0 {
					requestLiveBodies(addr, hashesMissing, "st")
					return
				}

				transactionServices.DiscardLiveCandidate(newBlock.BlockHash)
				if !applyLiveBlock(&newBlock, lastBlock, merkleTrie, h) {
					return
				}
				// Attest the new tip at once (docs/SPEC_attestation_difficulty.md):
				// a nonce counts only in the block of its height, and the
				// producers of that block look for their winning second within
				// the next few seconds - the 10-second loop would often be late.
				if common.AttestationsEnabled() {
					go sendNonceMsg([4]byte{0, 0, 0, 0}, [2]byte{'N', 'N'})
				}
				sm := statistics.GetStatsManager()
				sm.UpdateStatistics(newBlock, lastBlock)
				logger.GetLogger().Println("TPS: ", sm.Stats.Tps)
				// NP-M11: release this iteration's merkle tree promptly instead of
				// letting deferred Destroy calls accumulate until the function
				// returns. Destroy is idempotent, so the defer above is harmless.
				merkleTrie.Destroy()
			}
		}
	default:
	}
}

// refuseLiveBlock handles a live block refused before application by
// blocks.LiveProducerFacts or blocks.LiveLotteryRefusal. Who is charged: a
// bad header signature always (ruling R16); a producer or lottery refusal
// only when the block commits to our state root (liveRefusalRoot, ruling
// R15). Called under BlockMutex.
//
// It does not drop the live candidate: before CheckBaseBlock the block's
// BlockHash is the sender's claim, which could name another block's
// candidate.
func refuseLiveBlock(addr, source [4]byte, newBlock, lastBlock blocks.Block, refusal error) {
	if errors.Is(refusal, blocks.ErrLiveHeaderSignature) {
		// The header signature, checked first against the key registry as
		// of the parent - the same blocks as our tip, not staking state:
		// the block's own failure, charged once without a state-root
		// computation (ruling R16), so a forger without key or stake cannot
		// make the node compute a root.
		logger.GetLogger().Println("live block refused before application:", refusal)
		penalizePeer(addr)
		return
	}
	// A producer refusal (eligibility, matured stake, operator) or the
	// lottery read OUR staking state. The block's fault only if it commits
	// to exactly that state (ruling R15): a block declaring another state
	// root may be an honest producer's on the network's state while ours
	// diverged - charging it would ban the peers this node needs to resync.
	// Which blocks are refused does not change; the root is computed for
	// these refusals only.
	if recent := refusalCooldown[source]; recent.parent == lastBlock.BlockHash && time.Now().Before(recent.until) && recent.root != newBlock.GetHeader().StateRoot {
		return
	}
	rootErr, fault := liveRefusalRoot(newBlock)
	switch {
	case fault != nil:
		noteNonceLocalFault(fault)
	case rootErr == nil:
		logger.GetLogger().Println("live block refused before application:", refusal)
		penalizePeer(addr)
	default:
		var mismatch *blocks.ParentStateMismatch
		if errors.As(rootErr, &mismatch) {
			recordLiveRefusal(source, lastBlock.BlockHash, mismatch.LocalRoot)
		}
		noteLiveRefusalOnOtherRoot(refusal, rootErr)
	}
}

// penalizePeer charges a nonce-topic peer for a fault of its own message; a
// variable so a test can count the charges.
var penalizePeer = tcpip.ReduceAndCheckIfBanIP

// liveRefusalRoot checks the declared state root of a live block the
// precheck refused, with blocks.CheckParentStateRoot - application's check, on the
// same (the parent's) state. rootErr is nil when the block commits to our
// state and wraps blocks.ErrStateRootMismatch when it does not; any other
// failure to compute our root, and a local-fault panic, is fault.
func liveRefusalRoot(newBlock blocks.Block) (rootErr, fault error) {
	if fault = blocks.GuardLocalFault(func() { rootErr = verifyLiveStateRoot(newBlock) }); fault != nil {
		return nil, fault
	}
	if rootErr != nil && !errors.Is(rootErr, blocks.ErrStateRootMismatch) {
		return nil, rootErr
	}
	return rootErr, nil
}

// checkLiveBase and discardLiveCandidate are the live handler's
// blocks.CheckBaseBlock and transactionServices.DiscardLiveCandidate;
// variables only so a test can count the calls.
var (
	checkLiveBase        = blocks.CheckBaseBlock
	discardLiveCandidate = transactionServices.DiscardLiveCandidate
)

// verifyLiveStateRoot is liveRefusalRoot's root step (blocks.CheckParentStateRoot);
// a variable only so a test can count the root computations.
var verifyLiveStateRoot = blocks.CheckParentStateRoot

// lastLiveRefusalOnOtherRootLog is when the refusal of a live block declaring
// another state root was last logged (unix nanoseconds); one line a minute.
var lastLiveRefusalOnOtherRootLog atomic.Int64

// noteLiveRefusalOnOtherRoot logs, at most once a minute, that a live block
// was refused on our state, without a charge, because the state root it
// declares differs from ours: our state may have diverged from the network's.
func noteLiveRefusalOnOtherRoot(refusal, rootErr error) {
	now := time.Now().UnixNano()
	last := lastLiveRefusalOnOtherRootLog.Load()
	if now-last < int64(nonceLocalFaultLogInterval) || !lastLiveRefusalOnOtherRootLog.CompareAndSwap(last, now) {
		return
	}
	logger.GetLogger().Printf("WARNING: live block refused on our state (%v), nobody charged: its declared state root differs from ours (%v) - this node's state may have diverged from the network's", refusal, rootErr)
}

// nonceLocalFaultLogInterval bounds the nonce service's local-fault line to
// one a minute: nonces arrive several a second.
const nonceLocalFaultLogInterval = time.Minute

// lastNonceLocalFaultLog is when that line was last logged (unix nanoseconds).
var lastNonceLocalFaultLog atomic.Int64

// noteNonceLocalFault logs, at most once a minute, that a nonce or a live
// block was dropped unjudged because this node could not read its own
// storage (blocks.ErrLocalStorage, AUD5-3A-3).
func noteNonceLocalFault(err error) {
	now := time.Now().UnixNano()
	last := lastNonceLocalFaultLog.Load()
	if now-last < int64(nonceLocalFaultLogInterval) || !lastNonceLocalFaultLog.CompareAndSwap(last, now) {
		return
	}
	logger.GetLogger().Println("LOCAL STORAGE FAULT on the nonce topic - message left unjudged, nobody charged:", err)
}

// Accessed under BlockMutex. Briefly cool down sources whose state differs from ours.
type rootRefusal struct {
	parent, root common.Hash
	until        time.Time
}

var refusalCooldown = map[[4]byte]rootRefusal{}

func recordLiveRefusal(source [4]byte, parent, root common.Hash) {
	now := time.Now()
	for ip, recent := range refusalCooldown {
		if !now.Before(recent.until) {
			delete(refusalCooldown, ip)
		}
	}
	if len(refusalCooldown) < 256 {
		refusalCooldown[source] = rootRefusal{parent, root, now.Add(time.Second)}
	}
}

type heldProducer struct {
	height   int64
	producer common.Address
}

var heldMu sync.Mutex
var heldProducers = map[heldProducer]bool{}

func holdLiveBlock(block blocks.Block, wait int64, retry func()) {
	key := heldProducer{block.GetHeader().Height, block.GetHeader().DelegatedAccount}
	heldMu.Lock()
	if heldProducers[key] || len(heldProducers) >= 16 {
		heldMu.Unlock()
		return
	}
	heldProducers[key] = true
	heldMu.Unlock()
	now := time.Now()
	d := time.Duration(wait) * time.Second
	if err := blocks.ValidateBlockTxHashes(block.TransactionsHashes); err == nil {
		if !transactionsPool.PoolsTx.HoldBodies(block.TransactionsHashes, now, now.Add(d+heldBodyGrace)) {
			logger.GetLogger().Printf("held block %d: not all its bodies are kept until its second (held-body bound full or a hold's lifetime reached); those are left to the sweep", block.GetHeader().Height)
		}
	}
	time.AfterFunc(d, func() {
		defer func() { heldMu.Lock(); delete(heldProducers, key); heldMu.Unlock() }()
		retry()
	})
}

// heldBodyGrace is how long past its second a held block's bodies stay
// kept: the retry waits for common.BlockMutex behind whatever runs then.
const heldBodyGrace = 30 * time.Second

// liveAdoption decides when a block received live for the next height is
// processed: now (wait 0), after wait seconds (stamped ahead of our clock but
// within the tolerance), or not on the live path at all (stamped more than the
// tolerance ago - it was held back; sync still takes it if its chain is
// longer). A block beyond the tolerance is processed at once so that
// validation refuses it.
func liveAdoption(ts, now int64) (wait int64, adopt bool) {
	f := common.MaxBlockForwardInTime
	switch {
	case ts > now+f:
		return 0, true
	case ts > now:
		return ts - now, true
	case ts < now-f:
		return 0, false
	}
	return 0, true
}

// saveValidatorNonce records a validator's nonce: its price submission, the
// nonce itself as the oracle proof backing it, and its scheme votes. With
// replace (KEYS-04, slotReplaces) the nonce takes the place of the one stored
// for its height in all three.
func saveValidatorNonce(transaction transactionsDefinition.Transaction, txDelAcc common.Address, n int, nonceHeight int64, replace bool) {
	optData := transaction.TxData.OptData[8+common.HashLength:]
	stakedInDelAccInt := account.GetDelegated(n).Total
	price := common.GetInt64FromByte(optData[:8])

	savePrice, saveProof := oracles.SavePriceOracle, oracles.SaveOracleProof
	if replace {
		savePrice, saveProof = oracles.ReplacePriceOracle, oracles.ReplaceOracleProof
	}
	err := savePrice(price, nonceHeight, txDelAcc, stakedInDelAccInt)
	if err != nil {
		logger.GetLogger().Println("could not save price oracle", err)
	}
	// Retain the signed nonce transaction so it can be embedded in the block
	// as a provenance proof for the oracle values above.
	err = saveProof(txDelAcc, nonceHeight, transaction.GetBytes())
	if err != nil {
		logger.GetLogger().Println("could not save oracle proof", err)
	}

	vote1, b2, err := common.BytesWithLenToBytes(optData[16:])
	if err != nil {
		logger.GetLogger().Println("could not save voting, parse bytes fails, 1", err)
	}
	vote2, _, err := common.BytesWithLenToBytes(b2[:])
	if err != nil {
		logger.GetLogger().Println("could not save voting, parse bytes fails, 2", err)
	}
	if replace {
		if err := voting.ReplaceVotes(vote1, vote2, nonceHeight, txDelAcc, stakedInDelAccInt); err != nil {
			logger.GetLogger().Println("could not replace voting", err)
		}
		return
	}
	err = voting.SaveVotesEncryption1(vote1[:], nonceHeight, txDelAcc, stakedInDelAccInt)
	if err != nil {
		logger.GetLogger().Println("could not save voting, 1", err)
	}
	err = voting.SaveVotesEncryption2(vote2[:], nonceHeight, txDelAcc, stakedInDelAccInt)
	if err != nil {
		logger.GetLogger().Println("could not save voting, 2", err)
	}
}

// saveAttestation records an attester's nonce; with replace (KEYS-04,
// slotReplaces) in place of the one stored for its height.
func saveAttestation(transaction transactionsDefinition.Transaction, txDelAcc common.Address, nonceHeight int64, replace bool) {
	save := oracles.SaveAttestation
	if replace {
		save = oracles.ReplaceAttestation
	}
	if err := save(txDelAcc, nonceHeight, transaction.GetBytes()); err != nil {
		logger.GetLogger().Println("could not save attestation", err)
	}
}

// beforeNonceSave lets a test run a rewind between a nonce's admission and
// its save.
var beforeNonceSave = func() {}

// recordNonce admits a nonce for nonceHeight, whose signature and sender's
// role were checked, on our tip at h, and saves it as an oracle proof and
// votes or as an attestation. It reports whether the nonce was saved.
//
// AUD-M10: a nonce of another node on a parent other than our tip is
// dropped (not penalised) before it claims the replay slots; then S2-08 and
// one nonce per validator and height. Our own nonces are exempt. h and the
// tip hash are read without common.BlockMutex; a rewind's drop of the
// abandoned heights' records waits until the save is done
// (services.HoldNonceRecords, M10), so a rewind that moves the tip meanwhile
// removes what this saved - the stale proof or attestation and its
// validator's replay slot. A receipt that starts after the drop finds the
// rewound blocks already removed: its tip read fails and another node's
// nonce is dropped. The sender is not charged. Our own nonces skip the
// parent check, so one of them arriving in that window is still saved.
func recordNonce(role nonceRole, transaction *transactionsDefinition.Transaction, h int64, nonceHash [32]byte, mainAddress, self, txDelAcc common.Address, n int, nonceHeight int64) bool {
	defer services.HoldNonceRecords()()
	tipHash, terr := blocks.LoadHashOfBlock(h)
	if terr != nil {
		tipHash = nil
		if shouldLogMissingTipHash(common.GetCurrentTimeStampInSecond()) {
			logger.GetLogger().Println("WARNING: cannot load the hash of our tip", h, "- dropping the nonces of other nodes:", terr)
		}
	}
	// Ruling R2 (AUD5-3A-3): the refusals that need no judgement come
	// first and record nothing (off-tip, time window, duplicate, final
	// slot); then whether the nonce counts (blocks.ProofCounts, KEYS-04)
	// is judged BEFORE admitNonce claims the replay slots, so a registry
	// read fault there drops the nonce with nothing recorded - neither
	// its hash nor its validator's slot.
	refused, needCounts := nonceRefusedUnjudged(transaction, tipHash, nonceHash, mainAddress, self,
		transaction.TxParam.SendingTime, common.GetCurrentTimeStampInSecond(), nonceHeight)
	if refused {
		return false
	}
	var counted bool
	if needCounts {
		if fault := blocks.GuardLocalFault(func() {
			counted = countsOnTip(transaction, h, tipHash)()
		}); fault != nil {
			noteNonceLocalFault(fault)
			return false
		}
	}
	claim := admitNonce(role, transaction, tipHash, nonceHash, mainAddress, self, transaction.TxParam.SendingTime, common.GetCurrentTimeStampInSecond(), nonceHeight, h, func() bool { return counted })
	if claim == slotRefused {
		return false
	}
	// NP-C7: validate length before slicing so a crafted short OptData
	// cannot panic the node. Need the 8-byte + hash header, plus 8 bytes for
	// price, 8 for rand.
	if len(transaction.TxData.OptData) < 8+common.HashLength+16 {
		logger.Limited().Println("nonce tx OptData too short for oracle/voting data")
		return false
	}
	beforeNonceSave()
	if role == roleAttester {
		// An attestation (docs/SPEC_attestation_difficulty.md): kept for
		// the block of this height, never counted in the price or the
		// votes. It may still give this node a winning second.
		saveAttestation(*transaction, txDelAcc, nonceHeight, claim == slotReplaces)
	} else {
		saveValidatorNonce(*transaction, txDelAcc, n, nonceHeight, claim == slotReplaces)
	}
	return true
}

// countsOnTip is blocks.ProofCounts for a nonce on our tip at height h (whose
// hash is tipHash) - the verdict a block built on that tip gives the nonce as
// an oracle proof. A tip that cannot be loaded counts nothing: such a nonce
// can still be replaced. The tip is loaded once per height and hash
// (tipBlock, final fix wave N5), not once per judged nonce.
func countsOnTip(tx *transactionsDefinition.Transaction, h int64, tipHash []byte) func() bool {
	return func() bool {
		lastBlock, err := tipBlock(h, tipHash)
		if err != nil {
			return false
		}
		return blocks.ProofCounts(tx, lastBlock)
	}
}

var (
	tipBlockMu    sync.Mutex
	tipBlockHash  []byte
	tipBlockValue blocks.Block
)

// tipBlock is the block at height h whose hash is hash, from a one-entry
// cache: every nonce judged for a height reads the same tip. Only a block
// whose hash matches is cached or served, so a rewind (another block at h)
// is never answered from the cache; without a hash nothing is cached.
func tipBlock(h int64, hash []byte) (blocks.Block, error) {
	tipBlockMu.Lock()
	defer tipBlockMu.Unlock()
	if len(hash) > 0 && bytes.Equal(hash, tipBlockHash) && tipBlockValue.GetHeader().Height == h {
		return tipBlockValue, nil
	}
	b, err := blocks.LoadBlock(h)
	if err != nil {
		return blocks.Block{}, err
	}
	if len(hash) > 0 && bytes.Equal(b.GetBlockHash().GetBytes(), hash) {
		tipBlockHash = append([]byte{}, hash...)
		tipBlockValue = b
	}
	return b, nil
}

// firstNonce picks the nonce a message carries, with its unsigned fields
// cleared (audit 2026-12-05 NETWORK-02): the nonce's bytes are kept as the
// oracle proof or attestation a block embeds, so padding outside its hash
// would ride along into every candidate.
func firstNonce(nonces map[[2]byte]transactionsDefinition.Transaction) transactionsDefinition.Transaction {
	var transaction transactionsDefinition.Transaction
	for _, v := range nonces {
		transaction = v
		break
	}
	transaction.ClearUnsignedFields()
	return transaction
}

// readCandidate uses the next block's height for all admission windows. A
// transaction the own check named lately is left out (excluded, fix plan 01
// C4).
func readCandidate(height int64, limit int) ([]transactionsDefinition.Transaction, error) {
	raw := poolCandidates(transactionsPool.PoolsTx, limit)
	available := raw[:0]
	for _, tx := range raw {
		if excluded(tx.Hash.GetBytes(), height) {
			continue
		}
		_, included, err := transactionsPool.LookupIncludedTxHeight(tx.Hash.GetBytes())
		if err != nil {
			return nil, err
		}
		if included {
			transactionsPool.RemoveDuplicateTransactionByHash(tx.Hash.GetBytes())
			continue
		}
		available = append(available, tx)
	}
	txs := blocks.AssembleCandidate(available, height)
	if candidateSeamForTest != nil {
		txs = candidateSeamForTest(height, txs)
	}
	return txs, nil
}

// checkOwnCandidate is services.CheckOwnCandidate; tests replace it.
var checkOwnCandidate = services.CheckOwnCandidate

// candidateSeamForTest, when set, changes the selection after the filter -
// a test's stand-in for a transaction the filter keeps and the check refuses.
var candidateSeamForTest func(height int64, txs []transactionsDefinition.Transaction) []transactionsDefinition.Transaction

func producerTransactions(height int64, limit int) ([]transactionsDefinition.Transaction, error) {
	initialSize := transactionsPool.PoolsTx.NumberOfTransactions()
	txs, err := readCandidate(height, limit)
	if err != nil || len(txs) >= limit || initialSize <= limit {
		return txs, err
	}
	var gas int64
	for _, tx := range txs {
		gas += max(tx.GasUsage, 0)
	}
	if gas >= common.MaxGasUsagePerBlock {
		return txs, nil
	}
	// One wider pass over the bounded pool also finds lower-priced usable
	// entries when every transaction in the first window was held back.
	return readCandidate(height, common.MaxTransactionInPool)
}

// produceCandidate builds this node's block at height on parent and
// broadcasts it once CheckOwnCandidate accepts it (fix plan 01 C4/C5). A
// candidate the check refuses by naming transactions (blocks.TxRefusal) is
// built again without them: one re-selection always, more while the lookback
// window leaves room, then one attempt without transactions; nothing is sent
// unchecked.
//
// Timing (review F4). Every attempt is stamped with the earliest winning
// second in [now - L, now], L = services.ProducerLookbackSeconds (5 s), so
// the first candidate's second s is found by every attempt that starts before
// s + L + 1 (the deadline; seconds are whole). An attempt without
// transactions does the work of a transaction attempt but the transactions,
// so the time the last transaction attempt took bounds it: a further
// transaction attempt starts only while it and the empty one still fit before
// the deadline (now + 2 x the last attempt's time), after the first
// re-selection, which runs whatever the time, as it always did. An attempt
// that runs past the window ends in ErrNoWinningSecond: no block, nothing
// invalid sent. The loop ends: every failed transaction attempt leaves at
// least one transaction out of the next selection (purged, blocked or
// excluded), and after the first re-selection the deadline is fixed.
func produceCandidate(nonce transactionsDefinition.Transaction, parent blocks.Block, height int64) {
	// Every nonce receive loop - one per peer connection, and the self loop
	// - reaches here and they run in parallel (P01-6): one builds, the others
	// return.
	if !producing.TryLock() {
		return
	}
	defer producing.Unlock()
	if alreadyBroadcast(height, parent.BlockHash) {
		return
	}
	create := services.CreateBlockFromNonceMessage
	bareRebuilt, reselected, empty := false, false, false
	var deadline time.Time
	for {
		started := time.Now()
		var txs []transactionsDefinition.Transaction
		var err error
		if !empty {
			txs, err = producerTransactions(height, int(common.MaxTransactionsPerBlock))
			if err != nil {
				noteNonceLocalFault(err)
				return
			}
		}
		hashes := make([]common.Hash, 0, len(txs))
		leaves := make([][]byte, 0, len(txs))
		for _, tx := range txs {
			hashes = append(hashes, tx.Hash)
			leaves = append(leaves, tx.Hash.GetBytes())
		}
		tree, err := transactionsPool.BuildMerkleTree(height, leaves, transactionsPool.GlobalMerkleTree.DB)
		if err != nil {
			noteNonceLocalFault(err)
			return
		}
		bl, settlement, err := create([]transactionsDefinition.Transaction{nonce}, parent, tree, hashes)
		if err != nil {
			tree.Destroy()
			if !errors.Is(err, blocks.ErrNoWinningSecond) && !errors.Is(err, blocks.ErrStakeNotMatured) && !errors.Is(err, services.ErrRandaoSeedUnavailable) && !errors.Is(err, services.ErrSigningKeyUnreadable) {
				logger.GetLogger().Println(err)
			}
			return
		}
		if deadline.IsZero() {
			deadline = time.Unix(bl.GetBlockTimeStamp()+services.ProducerLookbackSeconds+1, 0)
		}
		err = checkOwnCandidate(bl, parent, tree, settlement)
		tree.Destroy()
		if err == nil {
			services.BroadcastBlock(bl)
			recordBroadcast(height, parent.BlockHash, bl.BlockHash)
			return
		}
		// First: a local fault wraps ErrLocalStorage and may also carry a
		// TxRefusal (review F5).
		if errors.Is(err, blocks.ErrLocalStorage) {
			noteNonceLocalFault(err)
			return
		}
		logger.GetLogger().Println("new block is not valid:", err)
		if errors.Is(err, services.ErrCandidateBody) {
			// An embedded item our selection kept and the validators'
			// check refuses (review F7): rebuild once without oracle proofs
			// and attestations - checked like any candidate - rather than
			// lose the slot.
			if bareRebuilt {
				return
			}
			bareRebuilt = true
			create = services.CreateBareBlockFromNonceMessage
			continue
		}
		if empty || !errors.Is(err, services.ErrCandidateTransfers) {
			return // stale, or the attempt without transactions refused
		}
		var refusal *blocks.TxRefusal
		if !errors.As(err, &refusal) {
			// A refusal naming no transaction - a rule the selection and
			// the check disagree on that nobody knows of yet: one attempt
			// without transactions, as at 731543a, never no block for as
			// long as the transaction stays pooled.
			noteProducerDisagreement(fmt.Sprintf("the own block check refused a candidate naming no transaction (%v)", err))
			empty = true
			continue
		}
		settleRefusal(refusal, txs, height)
		if !reselected || time.Now().Add(2*time.Since(started)).Before(deadline) {
			reselected = true
			continue
		}
		empty = true
	}
}

// Production state (fix plan 01 C4), node-local and in memory.
var (
	// producing: one candidate is built at a time (P01-6).
	producing sync.Mutex

	// lastBroadcast is the block this node last broadcast (review F2):
	// produceCandidate builds nothing more on its parent at its height
	// until the block fails application (forgetBroadcast) or broadcastLapse
	// passes - our block comes back on the self-nonce link and is applied,
	// moving the tip, within moments, and liveAdoption leaves a block stamped
	// more than MaxBlockForwardInTime ago to sync.
	lastBroadcastMu sync.Mutex
	lastBroadcast   struct {
		height        int64
		parent, block common.Hash
		at            time.Time
	}
	// A variable only so a test can shorten it.
	broadcastLapse = time.Duration(common.MaxBlockForwardInTime) * time.Second
)

func alreadyBroadcast(height int64, parent common.Hash) bool {
	lastBroadcastMu.Lock()
	defer lastBroadcastMu.Unlock()
	return lastBroadcast.height == height && lastBroadcast.parent == parent && time.Since(lastBroadcast.at) < broadcastLapse
}

func recordBroadcast(height int64, parent, block common.Hash) {
	lastBroadcastMu.Lock()
	defer lastBroadcastMu.Unlock()
	lastBroadcast.height, lastBroadcast.parent, lastBroadcast.block, lastBroadcast.at = height, parent, block, time.Now()
}

// forgetBroadcast: live block failed application and the state was reset to
// its parent (applyLiveBlock). If it was our last broadcast, the next
// trigger builds again at that height - without the transaction that broke
// it, which application blocked (removeFailedTransaction); a lone validator
// would otherwise wait broadcastLapse at every such height. Another node's
// block failing on the same parent leaves the record: we have a block there.
func forgetBroadcast(block common.Hash) {
	lastBroadcastMu.Lock()
	defer lastBroadcastMu.Unlock()
	if lastBroadcast.block == block {
		lastBroadcast.height = 0
	}
}

const (
	// exclusionHeights: a transaction the own check named and did not find
	// invalid on its own is left out of the selection at this height and the
	// next two (review F5): an in-block conflict (a second opening of an
	// identity, a key registered twice, a lock past its position's limit) is
	// usually gone once its partner landed, and a transaction the check took
	// out of the pools may come back by gossip before then. A recovery reveal
	// is left out of this height only.
	exclusionHeights = 3
	// maxExclusions: one refusal names at most a block's transactions.
	maxExclusions = 4 * int(common.MaxTransactionsPerBlock)
)

// exclusions maps a hash the own check named to the last height it is left
// out at; entries stay as the memory of refusals that recur.
var exclusions = struct {
	sync.Mutex
	until map[string]int64
}{until: map[string]int64{}}

// excluded reports whether hash is left out of the selection at height; an
// exclusion reaching further than exclusionHeights above it (a rewind lowered
// the tip) has lapsed.
func excluded(hash []byte, height int64) bool {
	exclusions.Lock()
	defer exclusions.Unlock()
	until, ok := exclusions.until[string(hash)]
	return ok && until >= height && until-height < exclusionHeights
}

// settleRefusal acts on the transactions refusal names in the candidate txs
// at height: one invalid on its own is blocked, as a transaction that breaks
// our own block is (removeFailedTransaction); every one is left out of the
// next selections. A recovery reveal is never blocked and is left out of
// this height only: nobody else can make the check name the owner's reveal,
// and the reveal lane must try it again at the next height.
func settleRefusal(refusal *blocks.TxRefusal, txs []transactionsDefinition.Transaction, height int64) {
	reveals := map[string]bool{}
	for i := range txs {
		if txs[i].IsRecoveryReveal() {
			reveals[string(txs[i].Hash.GetBytes())] = true
		}
	}
	exclusions.Lock()
	defer exclusions.Unlock()
	if len(exclusions.until)+len(refusal.Hashes) > maxExclusions {
		// ponytail: forgets every exclusion and refusal memory at once; a
		// named transaction may then cost one more attempt.
		clear(exclusions.until)
	}
	for _, hash := range refusal.Hashes {
		heights := int64(exclusionHeights)
		if reveals[string(hash)] {
			heights = 1
		} else if refusal.Alone {
			transactionsPool.RemoveBlockBreakingTransactionByHash(hash, height)
		}
		if until, ok := exclusions.until[string(hash)]; ok && until < height {
			noteRecurringRefusal(hash, refusal.Err)
		}
		exclusions.until[string(hash)] = height + heights - 1
	}
}

// lastRecurringRefusalLog is when noteProducerDisagreement last logged (unix
// nanoseconds).
var lastRecurringRefusalLog atomic.Int64

// noteRecurringRefusal logs, at most once a minute, a transaction the own
// check refuses again at a later height: the producer's selection and the
// block check disagree on a rule nobody knows of yet.
func noteRecurringRefusal(hash []byte, why error) {
	noteProducerDisagreement(fmt.Sprintf("the own block check refused transaction %x again at a later height (%v)", hash[:min(8, len(hash))], why))
}

// noteProducerDisagreement logs what at most once a minute: the producer's
// selection and the block check disagree.
func noteProducerDisagreement(what string) {
	now := time.Now().UnixNano()
	last := lastRecurringRefusalLog.Load()
	if now-last < int64(time.Minute) || !lastRecurringRefusalLog.CompareAndSwap(last, now) {
		return
	}
	logger.GetLogger().Printf("WARNING: %s: the producer's selection and the block check disagree", what)
}

// poolCandidates is what the producer reads from pool p: the best-paying
// limit entries, then every pooled recovery reveal not
// among them (audit 2026-12-05 KEYS-12) - blocks.AssembleCandidate places
// usable reveals first, so a full block of better-paying transactions must
// not hide them.
func poolCandidates(p *transactionsPool.TransactionPool, limit int) []transactionsDefinition.Transaction {
	txs := p.PeekTransactions(limit, 0)
	seen := make(map[common.Hash]bool, len(txs))
	for _, tx := range txs {
		seen[tx.Hash] = true
	}
	for _, tx := range p.PeekRecoveryReveals() {
		if !seen[tx.Hash] {
			txs = append(txs, tx)
		}
	}
	return txs
}

// liveBlockFunds applies a live block's transactions; a variable only so a
// test can inject a failure of this node's own storage.
var liveBlockFunds = blocks.CheckBlockAndTransferFunds

// requestLiveBodies asks addr for the bodies a live block lacks (st). A
// variable so a test can see the request.
var requestLiveBodies = transactionServices.SendGT

// liveMissingBodies lists the bodies a live block lacks: those no pool or
// database holds (blocks.IsAllTransactions), and those whose only body is a
// PROVISIONAL sync body (AUD5-3A-7 fix round 1, review test 6b). A live
// block builds on our tip, so its transactions verify on our state: a body
// that did not verify when it arrived is treated as absent and fetched
// again with st, whose answer is verified (admitSolicited) and replaces it.
// Which blocks apply does not change; a provisional body is only not tried
// first, which would fail the block, reset the state and drop the body.
func liveMissingBodies(bl blocks.Block) [][]byte {
	missing := blocks.IsAllTransactions(bl)
	listed := make(map[string]bool, len(missing))
	for _, hb := range missing {
		listed[string(hb)] = true
	}
	for _, h := range bl.TransactionsHashes {
		if hb := h.GetBytes(); !listed[string(hb)] && transactionsPool.PoolsTx.IsProvisional(hb) {
			listed[string(hb)] = true
			missing = append(missing, hb)
		}
	}
	return missing
}

// resetToParent resets the state to the parent after a failed live block
// (services.ResetAfterFailedBlockLocked); a variable only so a test can count
// the resets.
var resetToParent = services.ResetAfterFailedBlockLocked

// applyLiveBlock applies a live block that passed CheckBaseBlock on
// lastBlock (the tip at h) and makes it a persist point. On a failure it
// resets to the parent and reports false; nothing here judges the block or
// penalises its peer, so a local storage fault (blocks.ErrLocalStorage)
// leaves the block free to apply later. The caller holds common.BlockMutex.
func applyLiveBlock(newBlock *blocks.Block, lastBlock blocks.Block, merkleTrie *transactionsPool.MerkleTree, h int64) bool {
	err := liveBlockFunds(newBlock, lastBlock, merkleTrie, true)
	if err != nil {
		// Locked variant: common.BlockMutex is held for this whole case.
		// A local storage fault (blocks.ErrLocalStorage) is not the
		// block's: nothing here marks it or penalises the peer. A refused
		// reset after a state change stops the node (AUD5-3A-4).
		logger.GetLogger().Println("check transfer transactions in block fails", err)
		resetToParent(lastBlock.GetHeader().Height, err)
		forgetBroadcast(newBlock.BlockHash)
		return false
	}
	// The production commit of a live block (shared with the wired test
	// fixture): the block, the native snapshots, the EVM persist batch with
	// SC LAST (stage 2D).
	if err := blocks.CommitLiveBlock(newBlock); err != nil {
		logger.GetLogger().Println(err)
		logger.GetLogger().Println("cannot store block")
		// The block was applied: always a state change.
		resetToParent(lastBlock.GetHeader().Height, fmt.Errorf("committing the block: %w", err))
		forgetBroadcast(newBlock.BlockHash)
		return false
	}
	common.SetHeight(h + 1)
	delegated, _ := account.IntDelegatedAccountFromAddress(newBlock.GetHeader().DelegatedAccount)
	services.BlockTaken(delegated, newBlock.BlockHash, h+1)
	return true
}

// singleBlockMessage: the fields of a `bl` message hold exactly one item in
// all, under a key starting with 'N' - what GenerateBlockMessage sends.
func singleBlockMessage(fields map[[2]byte][][]byte) bool {
	items := 0
	for k, v := range fields {
		if k[0] != byte('N') {
			return false
		}
		items += len(v)
	}
	return items == 1
}
