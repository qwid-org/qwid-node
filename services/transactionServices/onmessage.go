package transactionServices

import (
	"bytes"
	"compress/flate"
	"errors"
	"fmt"
	"io"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/message"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// maxBzInflatedBytes bounds a decompressed bz payload. A bz wraps a bx answer,
// which carries up to MaxNumberTransactionInChunk transactions; 16MB is ~5x the
// observed real sync-batch maximum and far below the 151MB global wire limit,
// so it bounds the decompression bomb without rejecting a legitimate bx
// (QWID-2026-08).
var maxBzInflatedBytes = int(common.MaxMsgSizeSync)

// bzDecompressSem bounds concurrent bz decompression across all peers so a
// burst of compressed frames cannot allocate unbounded memory at once
// (QWID-2026-08).
var bzDecompressSem = make(chan struct{}, 4)

// validateAndInflateBz enforces the bz shape and decompression bounds and
// returns the inflated bx bytes (QWID-2026-08): exactly one compressed payload;
// inflated size capped at maxBzInflatedBytes (read limit+1 so an over-cap
// stream is rejected, not silently truncated); concurrency bounded by
// bzDecompressSem; and the result must be a valid bx message.
func validateAndInflateBz(items map[[2]byte][][]byte) ([]byte, error) {
	total := 0
	var zb []byte
	for _, v := range items {
		for _, b := range v {
			total++
			zb = b
		}
	}
	if len(items) != 1 || total != 1 {
		return nil, fmt.Errorf("bz: must carry exactly one compressed payload (got %d topic(s), %d item(s))", len(items), total)
	}
	bzDecompressSem <- struct{}{}
	fr := flate.NewReader(bytes.NewReader(zb))
	raw, err := io.ReadAll(io.LimitReader(fr, int64(maxBzInflatedBytes)+1))
	fr.Close()
	<-bzDecompressSem
	if err != nil {
		return nil, fmt.Errorf("bz: cannot decompress: %w", err)
	}
	if len(raw) > maxBzInflatedBytes {
		return nil, fmt.Errorf("bz: inflated payload exceeds the %d-byte cap", maxBzInflatedBytes)
	}
	ok, inner := message.CheckValidMessage(raw)
	if !ok || string(inner.GetHead()) != "bx" {
		return nil, fmt.Errorf("bz: payload is not a valid bx message")
	}
	return raw, nil
}

// inflateBz is validateAndInflateBz; a variable so a test can count calls.
var inflateBz = validateAndInflateBz

// Body requests we sent, by the transport address asked (audit 2026-12-15
// S3). A bz is the compressed answer to a bt of ours: one from a source we
// asked nothing within bodyAskWindow is dropped before it is inflated - it
// used to be inflated to up to 16 MiB first and judged unsolicited after, at
// no cost to its sender. Nobody is charged: an honest answer may arrive
// after its request's window.
const (
	// bodyAskWindow covers the slowest honest answer: a full frame at the
	// sender's and receiver's deadlines, plus queueing.
	bodyAskWindow = 10 * time.Minute
	maxBodyAsks   = 4096
)

var (
	bodyAsks = struct {
		sync.Mutex
		at map[[4]byte]time.Time
	}{at: map[[4]byte]time.Time{}}
	bodyAskNow = time.Now
)

// noteBodyAsk records a bt request sent to addr (a handle or an address).
func noteBodyAsk(addr [4]byte) {
	src := bxSourceIP(addr)
	if src == ([4]byte{}) {
		return
	}
	now := bodyAskNow()
	bodyAsks.Lock()
	defer bodyAsks.Unlock()
	if _, ok := bodyAsks.at[src]; !ok && len(bodyAsks.at) >= maxBodyAsks {
		var oldest [4]byte
		first := true
		for k, t := range bodyAsks.at {
			if now.Sub(t) > bodyAskWindow {
				delete(bodyAsks.at, k)
				continue
			}
			if first || t.Before(bodyAsks.at[oldest]) {
				oldest, first = k, false
			}
		}
		if len(bodyAsks.at) >= maxBodyAsks && !first {
			delete(bodyAsks.at, oldest)
		}
	}
	bodyAsks.at[src] = now
}

// bodyAnswerAwaited reports whether we asked addr's source for bodies within
// bodyAskWindow.
func bodyAnswerAwaited(addr [4]byte) bool {
	src := bxSourceIP(addr)
	if src == ([4]byte{}) {
		return false
	}
	bodyAsks.Lock()
	defer bodyAsks.Unlock()
	t, ok := bodyAsks.at[src]
	return ok && bodyAskNow().Sub(t) <= bodyAskWindow
}

func resetBodyAsksForTest() {
	bodyAsks.Lock()
	bodyAsks.at = map[[4]byte]time.Time{}
	bodyAsks.Unlock()
}

func OnMessage(addr [4]byte, m []byte) {

	//logger.GetLogger().Println("New message nonce from:", addr)

	defer func() {
		if r := recover(); r != nil {
			//debug.PrintStack()
			logger.GetLogger().Println("recover (nonce Msg)", r)
		}

	}()

	isValid, amsg := message.CheckValidMessage(m)
	if isValid == false {
		logger.GetLogger().Println("transaction msg validation fails")
		penalizeSource(addr)
		return
	}

	switch string(amsg.GetHead()) {
	case "tx":

		// Backpressure BEFORE the expensive work, not after it (NP-H9).
		//
		// admitToPool verifies the post-quantum signature of every
		// transaction in the batch, and a batch runs to MaxTransactionsPerBlock.
		// A node whose pool was full verified thousands of signatures per
		// gossip message and then dropped them unused - burning the CPU that
		// block processing and sync need, exactly while it was least able to
		// spare it. The guard here used to drop the whole message when the
		// pool held MORE than its capacity, which it never does (it evicts at
		// the capacity), so it never fired (audit 2026-12-04).
		//
		// The guard now lives in admitToPool, per transaction and before
		// Verify: once the pool is full (count >= capacity) a transaction is
		// refused unless its gas price strictly outbids the cheapest pooled
		// entry, which it then evicts. A full pool keeps its fee market - a
		// better-paying transaction still gets in - and nothing that cannot
		// get in is verified. Decoding the frame is all a full pool spends on
		// the rest.
		//
		// This affects gossip only. The sync answers ("bx") carry no such
		// check and must not gain one: a node catching up has to accept the
		// transactions of every block it is importing, whatever its pool holds.
		// The answers to a live block's "st" request arrive here as "tx"; a
		// hash we asked for goes through admitSolicited, past the guard
		// (AUD-FINAL I2).

		// Transaction gossip travels under the transaction topic (TT) only;
		// every honest sender files it there. A frame with any other field is
		// refused whole and its sender penalised: the shared decoder used to
		// skip signature verification for items under NN and SS, so a forged
		// transaction filed under NN reached the pool (audit 2026-12-04 M1).
		decoded := amsg.(message.TransactionsMessage).DecodeTransactionTopic()
		if decoded.ForeignFields > 0 {
			tcpip.ReduceAndCheckIfBanIP(addr)
			return
		}
		// A verdict this source's earlier frame left for our next height
		// (R4-NETWORK-02).
		src := verifyBudgetSource(addr)
		deferredIntrinsic := deferredChargeDue(src)
		unpayable := 0
		unverifiable := 0
		poolFull := 0
		intrinsic := false
		intrinsicChecks := 0
		solicited := 0
		// LEDGER-08 (AUD5-3A-10): the source's verification budget. Once
		// spent, the rest of the frame's gossip is dropped unverified, no
		// penalty; answers to our st are outside the budget and still taken.
		spend := gossipSpend(addr)
		budgetSpent := false
		budgetDropped := 0
		copiesDropped := 0
		for _, t := range decoded.Transactions {
			res := admission(0)
			if liveExpected(t.Hash.GetBytes()) {
				// An answer to our st (AUD-FINAL I2): a live block we are
				// applying lacks it, so it is stored even when the pool
				// cannot take it. A copy that fails leaves the request
				// open, so failures are bounded per source.
				if !mayFailAgain(src, overProvisional) {
					copiesDropped++
					continue
				}
				res = admitSolicited(t)
				if res == refusedSignature {
					noteFailedCopy(src, overProvisional)
				}
				if res == storedSolicited {
					solicited++
				}
			} else if budgetSpent {
				budgetDropped++
				continue
			} else {
				res = admitToPool(t, spend)
			}
			switch res {
			case refusedHeight, refusedUnpayable:
				unpayable++ // counted together, as before the refactor
			case refusedSignature:
				unverifiable++
				if !intrinsic && intrinsicChecks < maxIntrinsicChecksPerFrame {
					intrinsicChecks++
					intrinsic = intrinsicVerifyFailure(t)
					if !intrinsic && t.Height > common.GetHeight() && !uncertainState() {
						deferCharge(src, t)
					}
				}
			case refusedPoolFull:
				poolFull++
			case refusedVerifyBudget:
				budgetSpent = true
				budgetDropped++
			}
		}
		if budgetDropped > 0 {
			noteVerifyBudgetDrop(budgetDropped)
		}
		// The source pays for the verification work it wasted (NP-H9): once
		// per message, however many of its transactions failed, and only for
		// a failure that holds in any chain state (intrinsicVerifyFailure) -
		// a relay forwarding what this lagging node cannot verify yet is
		// honest.
		if intrinsic || deferredIntrinsic {
			penalizeSource(addr)
		}
		// A full pool is a STATE that persists for as long as it takes the
		// chain to drain it, not an event: report it periodically, with the
		// number of messages that carried refused transactions meanwhile, so
		// the receive loop (which also carries sync and nonce traffic) never
		// waits on a log write per message.
		if poolFull > 0 {
			if dropped := notePoolFullDrop(); dropped > 0 {
				logger.GetLogger().Printf("transaction pool full: %d gossip message(s) carried transactions that do not outbid the cheapest pooled one since the last report", dropped)
			}
		}
		if copiesDropped > 0 {
			logger.Limited().Printf("tx: %d answer(s) from %s dropped unverified: too many of its copies failed", copiesDropped, tcpip.PeerLabel(addr))
		}
		if solicited > 0 {
			logger.GetLogger().Printf("tx: stored %d requested body(ies) of a live block's missing transaction(s) outside the pool", solicited)
		}
		if total := noteUnverifiableDropped(unverifiable); total > 0 {
			logger.GetLogger().Printf("rejected %d gossiped transaction(s) over the last ~%s: signature does not verify or the sender may not send it (Verify)", total, unpayableLogPeriod)
		}
		if total := noteUnpayableDropped(unpayable); total > 0 {
			logger.GetLogger().Printf("rejected %d transaction(s) at admission over the last ~%s: sender has insufficient funds (fee+amount)", total, unpayableLogPeriod)
		}
	case "bx":
		// transaction in sync - during sync, skip signature verification because
		// the syncing node may not have sender pubkeys yet (stored during block processing).
		// Block merkle tree guarantees transaction integrity.
		msg := amsg.(message.TransactionsMessage)
		rawTxn := msg.GetTransactionsBytes()

		// One bx answer carries a whole block's worth of transactions, and a node
		// catching up receives one per block. Logging a line per transaction made
		// the log — and the sync it was supposed to describe — crawl, so the loop
		// only counts. A single line per answer reports the batch and names the
		// FIRST failure of each kind, because a transaction dropped here is a block
		// that cannot be applied: the count alone would say sync is stuck without
		// saying why.
		storedCount := 0
		var storedHashes []common.Hash
		skippedExisting := 0
		undecodable := 0
		droppedCount := 0
		storeFailures := 0
		unsolicited := 0
		// Provisional bodies (AUD5-3A-7): stored without verifying, verified
		// copies that replaced one, unverified copies offered over one, and
		// bodies not stored because the provisional set was full.
		storedProvisional := 0
		provisionalReplaced := 0
		provisionalIgnored := 0
		provisionalFull := 0
		// Copies refused because this source IP supplied a body of the hash
		// that block application dropped for its signature (AUD5-3B-9).
		repeatedBadSupplier := 0
		// The frame's transport IP, as the provisional marks record their
		// sources (AUD5-3B-9): every node id behind one IP is one source. A
		// handle without a known IP gives the zero address - an unknown
		// source, never listed, never refused (bxSourceIP).
		sourceIP := bxSourceIP(addr)
		failSrc := verifyBudgetSource(addr)
		// charge: a body of this frame was bad by itself (ruling R7);
		// intrinsicChecks bounds the signature work spent finding out.
		charge := false
		intrinsicChecks := 0
		copiesDropped := 0 // not verified: the source's failed copies (failedCopies.go)
		var firstDecodeErr error
		var firstDropReason string
		var firstStoreErr error

		// The whole per-transaction pipeline (decode, dedup, signature verify,
		// store) runs in a small worker pool. One bx answer carries up to
		// MaxNumberTransactionInChunk transactions and signature verification
		// dominates the cost; processing them serially kept the receive loop
		// pinned to one core, the inbound queue backed up faster than it
		// drained, and block application starved for CPU. Two cores are left
		// free for the apply path and the other services.
		var resMutex sync.Mutex
		// Copies of one hash in this frame are judged one after the other
		// (AUD5-3A-7 fix round 1): a second copy sees what the first left -
		// the mark of a provisional body it may replace, or a verified body
		// - instead of racing it for the expectation and being dropped as
		// unsolicited.
		var hashLocks sync.Map
		var wg sync.WaitGroup
		jobs := make(chan []byte, 2*common.MaxNumberTransactionInChunk)
		workers := runtime.NumCPU() - 2
		if workers < 2 {
			workers = 2
		}
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for tb := range jobs {
					// One transaction must not take the node down: these goroutines
					// are outside OnMessage's recover (S2-10).
					func() {
						defer func() {
							if r := recover(); r != nil {
								resMutex.Lock()
								droppedCount++
								if firstDropReason == "" {
									firstDropReason = fmt.Sprintf("panic while processing a transaction: %v", r)
								}
								resMutex.Unlock()
							}
						}()
						tx := transactionsDefinition.Transaction{}
						t, rest, err := tx.GetFromBytes(tb)
						// The decoder bounds the signature and signer list. The gas floor
						// bounds the remaining signed variable fields independently of the active scheme.
						if err == nil && t.MinGasUsage() > common.MaxGasUsage {
							err = errors.New("transaction body exceeds the per-transaction gas ceiling")
						}
						if err == nil && len(rest) == 0 && !t.HashMatchesBody() {
							// S2-02: the hash came from the wire; filing a body under a
							// hash it does not produce would let block application
							// execute it as the transaction that hash commits to.
							// Bad by itself whatever our state (AUD5-3A-7, ruling
							// R7): the frame's sender is charged, once per frame.
							err = fmt.Errorf("tx %x: body does not match its hash", t.Hash.GetBytes()[:8])
							resMutex.Lock()
							charge = true
							resMutex.Unlock()
						}
						if err != nil || len(rest) > 0 {
							resMutex.Lock()
							undecodable++
							if firstDecodeErr == nil {
								if err == nil {
									err = fmt.Errorf("%v trailing bytes after transaction", len(rest))
								}
								firstDecodeErr = err
							}
							resMutex.Unlock()
							return
						}
						// Unsigned and unbounded; block execution writes its own
						// (NETWORK-02).
						t.ClearUnsignedFields()
						h := t.Hash.GetBytes()
						hl, _ := hashLocks.LoadOrStore(string(h), &sync.Mutex{})
						hl.(*sync.Mutex).Lock()
						defer hl.(*sync.Mutex).Unlock()
						if transactionsDefinition.CheckFromDBPoolTx(common.TransactionDBPrefix[:], h) {
							resMutex.Lock()
							skippedExisting++
							resMutex.Unlock()
							return
						}
						// A provisional body (AUD5-3A-7) is not "present": a copy
						// that verifies replaces it, with or without an
						// expectation; a copy that does not is ignored.
						inD0 := transactionsDefinition.CheckFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], h)
						provisional := transactionsPool.PoolsTx.IsProvisional(h)
						if inD0 && !provisional {
							resMutex.Lock()
							skippedExisting++
							resMutex.Unlock()
							return
						}
						// H5: only a body this node asked for is stored.
						var listing []transactionsPool.FallbackPayer
						var payers []int // the run's: charged to one of them (NETWORK-02)
						var floor bool   // a configured server's batch listed it
						expected, rearm := false, func() {}
						if !inD0 {
							expected, listing, payers, floor, rearm = takeExpectedBody(h)
						}
						fromSlot := len(listing) > 0
						if !expected && !provisional {
							resMutex.Lock()
							unsolicited++
							resMutex.Unlock()
							return
						}
						// A failing copy leaves these hashes open to the next
						// one: bounded per source (failedCopies.go).
						class := shareFull
						if provisional {
							class = overProvisional
						}
						if !mayFailAgain(failSrc, class) {
							rearm()
							resMutex.Lock()
							copiesDropped++
							resMutex.Unlock()
							return
						}
						// NP-C6: verify the signature whenever the sender's public key is
						// available (embedded in the tx, or already registered). Only skip
						// verification when the pubkey is genuinely not yet known during
						// sync — block application verifies every transaction's signature
						// as of the referencing block's parent (S3-06).
						//
						// A registry read fault - in the probe or inside Verify -
						// makes the body "not verifiable here" (AUD5-3A-3): stored
						// as such a body is, provisional, nobody charged.
						sigBytes := t.GetSignature().GetBytes()
						verified := false
						// A flag other than 0 or 1 (stage 3E section 5) verifies
						// nowhere: no key probe, not verified.
						if sigPrimary, flagOK := common.SignatureFlag(sigBytes); flagOK {
							canVerify := len(t.TxData.GetPubKey().GetBytes()) > 0
							if !canVerify {
								if _, perr := pubkeys.LoadPubKeyWithPrimary(t.GetSenderAddress(), sigPrimary); perr == nil {
									canVerify = true
								}
							}
							if canVerify {
								if fault := blocks.GuardLocalFault(func() {
									verified = t.Verify(common.SigName(), common.SigName2(), common.IsPaused(), common.IsPaused2())
								}); fault != nil {
									noteTxLocalFault(fault)
									verified = false
								}
							}
						}
						if verified {
							// A verified body: stored, and a provisional one it
							// replaces ends its provisional state, atomically
							// with block application's drop.
							if expected {
								// Charged to a listing account, verified or not
								// (R4-NETWORK-01, NETWORK-02): none with room - not
								// stored, the expectation back.
								var stored, full bool
								if fromSlot {
									stored, full, err = transactionsPool.PoolsTx.StoreFallbackBody(t, listing, transactionsPool.ProvisionalOrigin{}, true, 0, expectedBodiesNow())
								} else {
									stored, full, err = transactionsPool.PoolsTx.StoreRunBody(t, payers, floor, transactionsPool.ProvisionalOrigin{}, true, expectedBodiesNow())
								}
								if full {
									rearm()
									return
								}
								if err == nil && !stored {
									return
								}
							} else {
								err = transactionsPool.PoolsTx.StoreVerifiedBody(t)
							}
							if err != nil {
								resMutex.Lock()
								storeFailures++
								if firstStoreErr == nil {
									firstStoreErr = fmt.Errorf("tx %x: %w", h[:8], err)
								}
								resMutex.Unlock()
								return
							}
							resMutex.Lock()
							if provisional {
								provisionalReplaced++
							} else {
								storedCount++
							}
							storedHashes = append(storedHashes, t.Hash)
							resMutex.Unlock()
							return
						}
						if provisional {
							noteFailedCopy(failSrc, overProvisional)
						}
						// Not verified. Bad by itself - its hash and shape say so
						// whatever our state (bodyShapeFailure for every body,
						// NETWORK-02; the rest of intrinsicBodyFailure at most
						// maxIntrinsicChecksPerFrame times per frame) - it is not
						// stored and the frame's sender is charged once (ruling
						// R7). A signature this node could not judge is no one's
						// fault: an honest relay cannot judge it either.
						intrinsic := bodyShapeFailure(t)
						if !intrinsic {
							resMutex.Lock()
							judge := intrinsicChecks < maxIntrinsicChecksPerFrame
							if judge {
								intrinsicChecks++
							}
							resMutex.Unlock()
							intrinsic = judge && intrinsicBodyFailure(t)
						}
						if !expected {
							// A copy offered over a provisional body that does
							// not verify: ignored.
							resMutex.Lock()
							provisionalIgnored++
							if intrinsic {
								charge = true
							}
							resMutex.Unlock()
							return
						}
						if intrinsic {
							rearm()
							resMutex.Lock()
							charge = true
							droppedCount++
							if firstDropReason == "" {
								firstDropReason = fmt.Sprintf("tx %x is bad by itself (signature shape, declared gas, initcode size or key possession proof)", h[:8])
							}
							resMutex.Unlock()
							return
						}
						// Do not drop: this verification runs under the node's
						// CURRENT height's scheme config and key registry, while
						// the transaction belongs to a block this node is
						// fetching - e.g. a key registration authorised by a key,
						// or a sender's spare commitment, that an earlier block of
						// the same batch registers. Dropping it stalled sync
						// forever at the block that contains it ("NOT FOUND in any
						// DB" loop, incident 2026-09-08). It is stored as
						// PROVISIONAL (AUD5-3A-7): never served to others, never
						// pooled, and if block application fails on its
						// signature it is deleted without a ban count and asked
						// for again elsewhere. Block application verifies every
						// signature against the chain state of the block's parent
						// (S3-06, verifyBlockTransactions).
						//
						// The exception is keyed on the request, not on IsSyncing
						// (AUD5-FINAL, review Important 1): the hash was taken
						// from the expected set above (H5), filled only from the
						// lists of authentic headers (S2-05), which is the bound
						// NP-C6 needed. A full provisional set, or no listing
						// account with room for its bytes (R4-NETWORK-01,
						// NETWORK-02), stores nothing and puts the expectation
						// back (ruling R6); the run and the
						// fallback slots have separate shares, the run's
						// reserved (fix round 1). The frame's source is
						// recorded as the supplier (ruling R17).
						// A source whose earlier body of this hash block
						// application dropped for its signature is not stored
						// again (AUD5-3B-9): the expectation goes back, so
						// another source's copy is still taken; nobody is
						// charged (the signature may fail on our state only).
						origin := transactionsPool.ProvisionalOrigin{FromSlot: fromSlot, Supplier: addr, SourceIP: sourceIP}
						var stored, full bool
						if fromSlot {
							stored, full, err = transactionsPool.PoolsTx.StoreFallbackBody(t, listing, origin, false, maxProvisionalSlotBodies(), expectedBodiesNow())
						} else {
							stored, full, err = transactionsPool.PoolsTx.StoreRunBody(t, payers, floor, origin, false, expectedBodiesNow())
						}
						if errors.Is(err, transactionsPool.ErrRepeatedBadSupplier) {
							rearm()
							resMutex.Lock()
							repeatedBadSupplier++
							resMutex.Unlock()
							return
						}
						if err != nil {
							resMutex.Lock()
							storeFailures++
							if firstStoreErr == nil {
								firstStoreErr = fmt.Errorf("tx %x: %w", h[:8], err)
							}
							resMutex.Unlock()
							return
						}
						if !stored {
							if full && !provisional {
								noteFailedCopy(failSrc, shareFull)
							}
							resMutex.Lock()
							if full {
								rearm()
								provisionalFull++
							} else {
								// D0 holds a body already - a copy that verified,
								// or an earlier provisional copy: the first
								// stored copy stands.
								skippedExisting++
							}
							resMutex.Unlock()
							return
						}
						resMutex.Lock()
						storedProvisional++
						storedCount++
						storedHashes = append(storedHashes, t.Hash)
						resMutex.Unlock()
					}()
				}
			}()
		}
		for _, v := range rawTxn {
			for _, tb := range v {
				jobs <- tb
			}
		}
		close(jobs)
		wg.Wait()
		// ANY bx delivery counts as link liveness - including one that carried
		// only duplicates (a late answer to an earlier request). Counting only
		// new transactions made the recycle watchdog kill a perfectly live
		// connection whenever a retry round happened to deliver re-sends.
		if storedCount > 0 || skippedExisting > 0 {
			noteBxArrival()
		}
		// A stored body that the verified headers ahead list is progress on
		// them: their record stays live (NETWORK-01). Any other requested
		// body - one a merely signed header listed - renews nothing.
		for _, h := range storedHashes {
			common.RenewVerifiedAheadForBody(h)
		}
		// The frame's sender pays once for bodies bad by themselves (R7).
		if charge {
			penalizeSource(addr)
		}
		summary := fmt.Sprintf("bx: stored %d transaction(s), %d already present", storedCount, skippedExisting)
		if storedProvisional > 0 {
			summary += fmt.Sprintf("; %d stored provisional (failing verification under the CURRENT state; verified when its block applies, never served or pooled)", storedProvisional)
		}
		if provisionalReplaced > 0 {
			summary += fmt.Sprintf("; %d provisional replaced", provisionalReplaced)
		}
		if provisionalIgnored > 0 {
			summary += fmt.Sprintf("; %d unverified copy(ies) of a provisional body ignored", provisionalIgnored)
		}
		if copiesDropped > 0 {
			summary += fmt.Sprintf("; %d dropped unverified: too many copies from this source failed", copiesDropped)
		}
		if provisionalFull > 0 {
			summary += fmt.Sprintf("; %d not stored: the provisional set is full (asked for again later)", provisionalFull)
		}
		if repeatedBadSupplier > 0 {
			summary += fmt.Sprintf("; %d not stored: an earlier copy from this source failed its block's signature check (asked for again)", repeatedBadSupplier)
		}
		if unsolicited > 0 {
			atomic.AddUint64(&unsolicitedBodies, uint64(unsolicited))
			summary += fmt.Sprintf("; %d unsolicited body(ies) ignored", unsolicited)
		}
		if undecodable > 0 {
			summary += fmt.Sprintf("; %d undecodable (first: %v)", undecodable, firstDecodeErr)
		}
		if droppedCount > 0 {
			summary += fmt.Sprintf("; %d dropped (first: %s)", droppedCount, firstDropReason)
		}
		if storeFailures > 0 {
			summary += fmt.Sprintf("; %d store failure(s) (first: %v)", storeFailures, firstStoreErr)
		}
		logger.GetLogger().Println(summary)
	case "bz":
		// A bz payload is a whole serialized bx message, flate-compressed by the
		// bt handler when the answer is large. It is fed back through OnMessage
		// so the bx pipeline stays in one place; the head check makes nested bz
		// impossible.
		//
		// Hardened against a decompression bomb (QWID-2026-08). The previous
		// handler iterated over EVERY item in the outer frame and inflated each
		// up to the 151MB wire limit, so one small authenticated frame packed
		// with many highly-compressible items could force many 151MB
		// allocations while costing a single rate-limit event. Now: exactly one
		// compressed payload is permitted; the inflated size is capped at the
		// bx policy bound (16MB, ~5x the observed sync-batch max), not the
		// global 151MB; the reader takes limit+1 bytes so an over-cap stream is
		// rejected rather than silently truncated; and a small global semaphore
		// bounds concurrent decompression across all peers.
		if !bodyAnswerAwaited(addr) {
			// S3: nothing was asked of this source - not inflated, not
			// charged, counted with the unsolicited bodies.
			atomic.AddUint64(&unsolicitedBodies, 1)
			logger.Limited().Printf("bz from %s dropped before decompression: no body request to it is outstanding", tcpip.PeerLabel(addr))
			return
		}
		raw, err := inflateBz(amsg.(message.TransactionsMessage).GetTransactionsBytes())
		if err != nil {
			logger.GetLogger().Println(err)
			tcpip.ReduceAndCheckIfBanIP(addr)
			return
		}
		logger.GetLogger().Printf("bz: inflated to %d bytes", len(raw))
		OnMessage(addr, raw)
	case "st":
		// The answer goes under the transaction topic whatever field the
		// request used (AUD-FINAL I2): requests are sent under TT, and the
		// requester's tx handler takes TT only - an answer under another
		// field would be refused and its sender charged.
		//
		// One answer per request, de-duplicated and cut at one message's
		// byte budget (audit 2026-12-05 NETWORK-02): one st naming a stored
		// 4 MB body 64 times made the node load and queue 64 copies. A
		// requester whose answer stopped at the budget asks again for what
		// it still lacks.
		//
		// At most MaxHashesPerBodyRequest hashes are looked at (NETWORK-02
		// residual, AUD5-3A-10); a longer request charges its peer once.
		request, over := capBodyRequest(amsg.(message.TransactionsMessage).GetTransactionsBytes())
		if over {
			penalizeSource(addr)
		}
		if SendChannelCongested(addr) {
			noteDroppedSend()
			return
		}
		// Bounded per source IP over time too (R2-NETWORK-05).
		src := verifyBudgetSource(addr)
		if !answerAllowed(src) {
			return
		}
		budget := newAnswerBudget()
		txs := []transactionsDefinition.Transaction{}
		for _, v := range request {
			txs = append(txs, budget.collect(v, loadStBody)...)
		}
		chargeAnswer(src, budget.used())
		if budget.missing > 0 {
			logger.GetLogger().Printf("st: %d unavailable transaction bodies", budget.missing)
		}
		if len(txs) == 0 {
			return
		}
		for _, transactionMsg := range GenerateTransactionMsgs(txs, []byte("tx"), tcpip.TransactionTopic) {
			if !Send(addr, transactionMsg.GetBytes()) {
				logger.GetLogger().Println("could not send transaction in sync")
			}
		}
		logger.GetLogger().Println("SENT transaction is sync st to ", addr[:], "count:", len(txs))
	case "bt":
		// A bt answer is a multi-MB message. When the requester's send queue
		// is already backed up it would only be dropped on the way out
		// (NP-M10, NETWORK-03) - skip building it; the requester retries
		// after its retry interval. Hashes capped as st's (AUD5-3A-10).
		txn, over := capBodyRequest(amsg.(message.TransactionsMessage).GetTransactionsBytes())
		if over {
			penalizeSource(addr)
		}
		if SendChannelCongested(addr) {
			noteDroppedSend()
			return
		}
		// De-duplicated and cut at one message's byte budget per request,
		// as st (audit 2026-12-05 NETWORK-02); the requester re-asks for the
		// hashes still missing after its retry interval. Bounded per source
		// IP over time as st (R2-NETWORK-05).
		src := verifyBudgetSource(addr)
		if !answerAllowed(src) {
			return
		}
		budget := newAnswerBudget()
		defer func() { chargeAnswer(src, budget.used()) }()
		for topic, v := range txn {
			txs := budget.collect(v, loadBtBody)
			if len(txs) == 0 {
				continue
			}
			logger.GetLogger().Println("  Found", len(txs), "transactions to send")
			for _, transactionMsg := range GenerateTransactionMsgs(txs, []byte("bx"), topic) {
				out := transactionMsg.GetBytes()
				// Large answers CAN go out flate-compressed as a bz message (~25%
				// less wire bytes); disabled by default, enabled with
				// COMPRESS_BX=true on the serving node. Receivers always accept bz.
				if common.CompressBx && len(out) > compressBxThreshold {
					if zb, zerr := compressToBz(out, topic); zerr == nil {
						logger.GetLogger().Printf("bt answer compressed: %d -> %d bytes", len(out), len(zb))
						out = zb
					}
				}
				if !Send(addr, out) {
					logger.GetLogger().Println("could not send transaction is sync bt - Send failed")
				} else {
					logger.GetLogger().Println("SENT transaction is sync bt to ", addr[:], "count:", len(txs))
				}
			}
		}
		if budget.missing > 0 {
			logger.GetLogger().Printf("bt: %d unavailable transaction bodies", budget.missing)
		}
	default:
	}
}

// admissibleTxHeight reports whether a transaction stamped txHeight could go
// into the next block (S4-01): blocks reject transactions above their height
// or older than MaxTransactionAgeBlocks, so the pool need not hold them.
// admission is the pool's verdict on one transaction.
type admission int

const (
	admitted admission = iota
	alreadyKnown
	refusedHeight
	refusedUnpayable
	refusedStore
	refusedHeld
	refusedState
	refusedLock
	refusedSignature
	refusedPoolFull
	refusedDexToken
	refusedRevealSuperseded
	refusedRevealCapacity
	refusedLocalFault
	// refusedVerifyBudget: the gossip source spent its verification
	// budget (LEDGER-08, AUD5-3A-10); nothing was verified or charged.
	refusedVerifyBudget
	// refusedBanned: this node banned the hash (transactionsPool.ErrTxBanned:
	// it broke a block, or was refused past MaxNumberOfTxBans). It used to
	// answer alreadyKnown, which TRAN reports as success (DEVNET-02).
	refusedBanned
	// refusedPolicyFee: blocks.PolicyFeeRefusal.
	refusedPolicyFee
	// refusedPolicyCall: blocks.PolicyCallRefusal.
	refusedPolicyCall
	// refusedPolicyKey: blocks.PolicyKeyRefusal.
	refusedPolicyKey
	// refusedUnusedAccount: blocks.UnusedAccountRefusal.
	refusedUnusedAccount
	storedSolicited
)

// poolAdmitsPriority is the full-pool guard (NP-H9); a variable so a test can
// open it to reach the self-eviction path.
var poolAdmitsPriority = func(priority int64) bool {
	return transactionsPool.PoolsTx.AdmitsPriority(priority)
}

// poolAdmits is the full-pool guard for t: its price outbids the cheapest
// entry not protected, or it is a recovery reveal the pool would keep - one
// replacing its identity's worse reveal, or one among the oldest-bind
// reveals protected from eviction by price (audit 2026-12-05 KEYS-12, fix
// plan 02; transactionsPool.AdmitsReveal). A reveal passing the guard of a
// full pool costs Verify only its state checks unless a matured bind with its
// exact payload exists - a bind paid for and RecoveryBindDelayBlocks old.
func poolAdmits(t transactionsDefinition.Transaction) bool {
	if t.IsRecoveryReveal() {
		return transactionsPool.PoolsTx.AdmitsReveal(t)
	}
	return poolAdmitsPriority(t.GetGasPrice())
}

// txLocalFaultLogInterval bounds the transaction topic's local-fault line to
// one a minute: gossip carries thousands of transactions a minute.
const txLocalFaultLogInterval = time.Minute

// lastTxLocalFaultLog is when that line was last logged (unix nanoseconds).
var lastTxLocalFaultLog atomic.Int64

// noteTxLocalFault logs, at most once a minute, that a transaction was left
// unjudged because this node could not read its own storage
// (blocks.ErrLocalStorage, AUD5-3A-3).
func noteTxLocalFault(err error) {
	now := time.Now().UnixNano()
	last := lastTxLocalFaultLog.Load()
	if now-last < int64(txLocalFaultLogInterval) || !lastTxLocalFaultLog.CompareAndSwap(last, now) {
		return
	}
	logger.GetLogger().Println("LOCAL STORAGE FAULT on the transaction topic - transaction left unjudged, nobody charged:", err)
}

// verifyForPool is the signature check of pool admission and of solicited
// st answers: Verify with the schemes in force; a variable so a test can
// count the verifications (AUD5-3A-10).
var verifyForPool = func(t transactionsDefinition.Transaction) bool {
	return t.Verify(common.SigName(), common.SigName2(), common.IsPaused(), common.IsPaused2())
}

// penalizeSource charges a gossip source for wasted work; a variable so a
// test can count the charges.
var penalizeSource = tcpip.ReduceAndCheckIfBanIP

func (a admission) String() string {
	switch a {
	case refusedHeight:
		return "transaction height is outside the admission window (stamp it with the node's current height)"
	case refusedUnpayable:
		return "sender has insufficient funds (fee+amount, including its transactions already pooled)"
	case refusedPoolFull:
		return "the transaction pool is full and the transaction's gas price does not outbid the cheapest pooled one; raise the gas price or try again later"
	case refusedSignature:
		return "transaction does not verify: bad signature or hash, a key not registered, or a transaction the sender may not send yet (the node log names the reason)"
	case refusedUnusedAccount:
		return blocks.ErrNoDexOperation.Error()
	case refusedState:
		return fmt.Sprintf("the current chain state does not allow this stake change, lock, reward withdrawal, cancellation or deployment "+
			"(minimum stake %d base units, %d for an operator; an unstake leaves nothing or at least that minimum; "+
			"minimum lock %d; a withdrawal at most the rewards; one own operation per staking position is pooled - "+
			"send the next one after it is included; the node log names the rule)",
			blocks.MinOwnStake(false), blocks.MinOwnStake(true), common.MinStakingUser)
	case refusedLock:
		return "escrow and multisig accounts cannot create locked stakes"
	case refusedHeld:
		return "transaction would be held in the escrow or multisig pool and does not pay its hold fee, or is an approval no signer of a pending transaction may send"
	case refusedDexToken:
		return "DEX order for a contract that is not a registered token"
	case refusedLocalFault:
		return "the node could not read its own state to check the transaction; try again later"
	case refusedRevealCapacity:
		return transactionsDefinition.ErrRevealKeyLimit.Error()
	case refusedRevealSuperseded:
		return "a preferred recovery reveal of this identity is already pooled (an older bind, or the same bind paying more or signed later)"
	case refusedStore:
		return "the node could not store the transaction"
	case refusedVerifyBudget:
		return "the source's budget of signature verifications is spent for now; send it again later"
	case refusedBanned:
		return "this node has banned the transaction (it made a block fail, or was refused too often); it is not pooled here"
	case refusedPolicyFee:
		return "an escrow or multisig account sends at most 100,000 gas a transaction (it runs no contracts), " +
			"no DEX order, and pays at most 500 QWD in fees a day (8,640 blocks); lower the gas price, or send it later"
	case refusedPolicyCall:
		return "an escrow or multisig account cannot call a contract: the network would move the amount and never run the call; " +
			"call it from an account without such a policy"
	case refusedPolicyKey:
		return "an escrow or multisig account already holds a key of this scheme, and another key cannot replace it: " +
			"use the account's recovery phrase, or move the coins to a new account"
	case storedSolicited:
		return "stored for a block being applied, outside the pool"
	}
	return "admitted"
}

// admitToPool verifies one transaction, applies the pool admission rules and
// adds it if they pass. Gossip and local submission (AdmitLocalTransactions)
// share it, so a wallet is told exactly what gossip would have done.
//
// Verification is the first thing after the (free) height window and comes
// before any read of pool state and every pool, pending-spend or D0 change:
// the decoders feeding this take the transaction unverified
// (message.DecodeTransactionTopic), so this is the one place the pool's
// signature check happens (audit 2026-12-04 M1). It is Verify with the schemes
// in force, the check the decoder applied to TT items before: key
// registrations, recovery reveals (signed by the new key), address reveals and
// the committed spare verify through it as they did.
//
// A read of this node's own storage that fails on the way - the key
// registry inside Verify or the pool rules, raised as the StorageError panic
// - is refusedLocalFault (AUD5-3A-3): nothing was pooled, the source is not
// charged. The panic is raised before any pool change (the reveal reads
// before the pool lock, HeldTxRefusal before the insertion).
//
// spend is called immediately before Verify - after the height window, the
// reveal and full-pool guards and the de-duplication, so a transaction this
// node already holds costs nothing - and a false answer refuses the
// transaction unverified as refusedVerifyBudget (LEDGER-08, AUD5-3A-10). Gossip
// passes its source's budget (gossipSpend); nil is no limit (RPC TRAN).
func admitToPool(t transactionsDefinition.Transaction, spend func() bool) (res admission) {
	if fault := blocks.GuardLocalFault(func() { res = admitToPoolJudged(t, spend) }); fault != nil {
		noteTxLocalFault(fault)
		return refusedLocalFault
	}
	return res
}

// admitToPoolJudged is admitToPool without the local-fault guard.
func admitToPoolJudged(t transactionsDefinition.Transaction, spend func() bool) admission {
	// Unsigned and unbounded: what is pooled, stored and relayed is the
	// signed transaction alone (audit 2026-12-05 NETWORK-02).
	t.ClearUnsignedFields()
	if !admissibleTxHeight(t.GetHeight()) {
		return refusedHeight
	}
	// The full-pool guard (NP-H9), before the signature work: a full pool
	// (count >= capacity) takes only a transaction that outbids its cheapest
	// entry, or a recovery reveal while a priced entry is left (KEYS-12). One already pooled or confirmed answers "already known", as
	// below.
	// One reveal per identity in the pool (KEYS-12): the preferred one stays.
	reason := admitted
	if t.IsRecoveryReveal() {
		switch transactionsPool.PoolsTx.RevealAdmission(t) {
		case nil:
		case transactionsPool.ErrRevealSuperseded:
			reason = refusedRevealSuperseded
		case transactionsDefinition.ErrRevealKeyLimit:
			reason = refusedRevealCapacity
		default:
			reason = refusedPoolFull
		}
	} else if !poolAdmitsPriority(t.GetGasPrice()) {
		reason = refusedPoolFull
	}
	if reason != admitted {
		if transactionsPool.PoolsTx.TransactionExists(t.Hash.GetBytes()) || onOurChain(t.Hash.GetBytes()) {
			return alreadyKnown
		}
		return reason
	}
	// De-duplication before the signature work (AUD5-3A-10): a pooled or
	// confirmed transaction whose hash is its body's is "already known"
	// without a verification and costs no budget - the node holds that
	// signed body, verified, and admitVerified answered the same after a
	// Verify that passed. A copy carrying another, invalid signature (the
	// signature is outside the hash) used to be refusedSignature; it changes
	// nothing either way. A body under a known hash that is not its own goes
	// on to Verify, which refuses it as before.
	if t.HashMatchesBody() && (transactionsPool.PoolsTx.TransactionExists(t.Hash.GetBytes()) || onOurChain(t.Hash.GetBytes())) {
		return alreadyKnown
	}
	if spend != nil && !spend() {
		return refusedVerifyBudget
	}
	if !verifyForPool(t) {
		return refusedSignature
	}
	return admitVerified(t)
}

// onOurChain: a block of our stored chain carried the transaction - its
// inclusion mark IX, which a rewind removes (R2-COORD-01). The TT body
// archive is kept across a rewind, so it says "body available", never
// "confirmed". A failed read is a local fault: the caller's GuardLocalFault
// turns it into refusedLocalFault.
func onOurChain(h []byte) bool {
	_, included, err := transactionsPool.LookupIncludedTxHeight(h)
	if err != nil {
		panic(common.StorageError{Err: err})
	}
	return included
}

// beforePoolInsert lets a test store a block between admitVerified's
// inclusion check and its insertion; afterPoolInsert lets it change the pool
// right after the insertion.
var beforePoolInsert, afterPoolInsert = func() {}, func() {}

// admitVerified is admitToPool after the full-pool guard and the signature
// check: the pool rules and the insertion.
func admitVerified(t transactionsDefinition.Transaction) admission {
	if transactionsPool.PoolsTx.TransactionExists(t.Hash.GetBytes()) || onOurChain(t.Hash.GetBytes()) {
		return alreadyKnown
	}
	// DDoS defense: reject an unpayable transaction at pool ADMISSION so a
	// flood of insufficient-funds txs from one address can never fill the pool
	// and starve good transactions. CUMULATIVE affordability: the sender's
	// already-pooled spend plus this transaction's fee+amount must fit its
	// confirmed balance - a sender with 11 QWD could otherwise pool thousands
	// of individually-affordable txs that together need ~25k QWD, none of
	// which the block can include, stalling production (incident 2026-09-08).
	senderAddr := t.GetSenderAddress()
	sacc := account.GetAccount(senderAddr.ByteValue, common.GetHeight())
	// Checked sums (audit 2026-12-05 COORD-06): a wrapped fee+amount read as
	// affordable and pooled a transfer no block could apply. A release is no
	// credit (transactionsPool.TxSpend, stage 2C); a fee it cannot compute
	// refuses it.
	cost, costOK := transactionsPool.TxSpend(t)
	if !costOK || !account.SenderKnown(senderAddr.ByteValue, t.StakeReleaseID()) {
		return refusedUnpayable
	}
	// A reveal replaces its identity's pooled one: that one's spend is not
	// counted (fix plan 02, R4-KEYS-01). An early refusal, which keeps the
	// order of the refusal reasons; the insertion below judges it again.
	pending := transactionsPool.PoolsTx.PendingSpend(senderAddr.GetBytes())
	if t.IsRecoveryReveal() {
		pending = transactionsPool.PoolsTx.PendingSpendReplacingReveal(t)
	}
	if total, ok := common.AddInt64Checked(pending, cost); !ok || total > sacc.Balance {
		return refusedUnpayable
	}
	// The block check's shape rule for a transaction naming a multisig
	// transaction (P01-2, fix plan 01 C3), a staking, lock or reward
	// transaction naming one included (RF-1).
	if err := blocks.ApprovalShapeRefusal(t); err != nil {
		logger.Limited().Println("pool admission:", err)
		return refusedHeld
	}
	// The block check's rules for held transactions (F-POOL-01), so the pool
	// holds nothing a block must refuse.
	if err := blocks.HeldTxRefusal(t, nil); err != nil {
		if errors.Is(err, blocks.ErrLocalStorage) {
			return refusedLocalFault
		}
		logger.Limited().Println("pool admission:", err)
		return refusedHeld
	}
	// A staking transaction passes the block check's staking rule on the tip
	// (blocks.StakingRefusal, fix plan 01 C1) - the minima of a stake, a lock
	// and the balance an unstake leaves among them, which a check here of its
	// own used to judge as refusedBelowMinStaking.
	if err := blocks.UnusedAccountRefusal(t); err != nil {
		logger.Limited().Println("pool admission:", err)
		return refusedUnusedAccount
	}
	if err := blocks.PoolStateRefusal(t, common.GetHeight()+1); err != nil {
		logger.Limited().Println("pool admission:", err)
		if errors.Is(err, blocks.ErrLockFromRestrictedAccount) {
			return refusedLock
		}
		return refusedState
	}
	if err := blocks.LockRefusal(t); err != nil {
		logger.Limited().Println("pool admission:", err)
		return refusedLock
	}
	// What an escrow or multisig account may burn as fees (policyFees.go).
	if err := blocks.PolicyFeeRefusal(t, common.GetHeight()+1); err != nil {
		logger.Limited().Println("pool admission:", err)
		return refusedPolicyFee
	}
	// Execution runs no contract for such an account.
	if err := blocks.PolicyCallRefusal(t, common.GetHeight()+1); err != nil {
		logger.Limited().Println("pool admission:", err)
		return refusedPolicyCall
	}
	// One stolen key must not replace the owner's (policyKeys.go).
	if err := blocks.PolicyKeyRefusal(t, common.GetHeight()+1); err != nil {
		logger.Limited().Println("pool admission:", err)
		return refusedPolicyKey
	}
	// Execution skips such an order without calling the contract (audit
	// 2026-12-05 EVM-05); the pool does not hold it.
	if err := blocks.DexOrderRefusal(t); err != nil {
		logger.Limited().Println("pool admission:", err)
		if errors.Is(err, blocks.ErrLocalStorage) {
			return refusedLocalFault // this node's storage: the source is not charged
		}
		return refusedDexToken
	}
	// A provisional D0 body (AUD5-3A-7) counts as absent: it is not this
	// transaction's verified body, which replaces it below.
	provisional := transactionsPool.PoolsTx.IsProvisional(t.Hash.GetBytes())
	hadBody := !provisional && transactionsDefinition.CheckFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], t.Hash.GetBytes())
	beforePoolInsert()
	// The affordability above is binding only here, judged under the pool
	// lock with the insertion: two admissions of one sender between the
	// check and the insertion cannot both pass. Why nothing was pooled comes
	// from the insertion too, never from a re-read the pool may have moved
	// past: only a pooled hash is "already known", which TRAN reports as
	// success.
	evicted, err := transactionsPool.PoolsTx.AdmitTransaction(t, sacc.Balance)
	afterPoolInsert()
	switch {
	case err == nil:
	case errors.Is(err, transactionsPool.ErrUnaffordable):
		return refusedUnpayable
	case errors.Is(err, transactionsPool.ErrApprovalPooled):
		return refusedHeld
	case errors.Is(err, transactionsPool.ErrPositionHeld):
		// The pool holds another transaction on this staking position (fix
		// plan 01 C2): not charged, the sender sends this one after that
		// one is included.
		n, _ := t.StakePosition()
		logger.Limited().Printf("pool admission: %s already has a pooled operation on staking position %d", senderAddr.GetHex(), n)
		return refusedState
	case errors.Is(err, transactionsDefinition.ErrRevealKeyLimit):
		return refusedRevealCapacity
	case errors.Is(err, transactionsPool.ErrTxBanned):
		return refusedBanned
	default:
		// Pooled already.
		return alreadyKnown
	}
	if bytes.Equal(evicted, t.Hash.GetBytes()) {
		// The pool evicted the candidate itself: it pays least, in a pool that
		// filled up after the guard above. Its body is not stored - that was
		// the D0 leak (audit 2026-12-04): nothing would ever delete it. A body
		// D0 held before (a bx body for a block not applied yet) is not this
		// admission's to release - and a provisional one is replaced by this
		// verified copy, leaving the sweep to its solicited record.
		if hadBody {
			transactionsPool.PoolsTx.KeepBody(t.Hash.GetBytes())
		} else if provisional {
			if err := transactionsPool.PoolsTx.StoreVerifiedBody(t); err != nil {
				logger.GetLogger().Println("replacing a provisional body:", err)
			}
		}
		return refusedPoolFull
	}
	if err := transactionsPool.PoolsTx.StoreVerifiedBody(t); err != nil {
		transactionsPool.PoolsTx.RemoveTransactionByHash(t.Hash.GetBytes())
		if rerr := transactionsDefinition.RemoveTransactionFromDBbyHash(common.TransactionPoolHashesDBPrefix[:], t.Hash.GetBytes()); rerr != nil {
			logger.GetLogger().Println(rerr)
		}
		logger.GetLogger().Println(err)
		return refusedStore
	}
	// A block stored since the check above (POOL-1): StoreBlock's pool
	// removal may have run before this insertion, so the entry and its
	// body go here. A failed read keeps them: the transaction is pooled,
	// so the answer stays admitted (the age-out bounds a stale entry).
	if _, included, err := transactionsPool.LookupIncludedTxHeight(t.Hash.GetBytes()); err == nil && included {
		transactionsPool.PoolsTx.RemoveTransactionByHash(t.Hash.GetBytes())
		if err := transactionsDefinition.RemoveTransactionFromDBbyHash(common.TransactionPoolHashesDBPrefix[:], t.Hash.GetBytes()); err != nil {
			logger.GetLogger().Println(err)
		}
		return alreadyKnown
	}
	// Deliberately NOT broadcast here: the delta loop
	// (broadcastTransactionsMsgInLoop) propagates new pool entries within a
	// second, batched; forwarding each one immediately flooded the send
	// channel with duplicates of the next delta batch.
	return admitted
}

// admitSolicited takes the answer to one of our st requests (AUD-FINAL I2):
// the body of a transaction a live block we are applying lacks. It is
// verified as admitToPool verifies, and the expectation is consumed only by a
// body that verifies, so a forged answer does not shut out the honest one. A
// pool with room (or one it outbids) admits it as gossip would; otherwise -
// a full pool of better-paying transactions, a sender whose pooled spend
// already covers its balance - its body is stored in D0 anyway, as a bx body
// is, since the block needs it whatever the pool holds. The D0 sweep keeps it
// for the expectation window (KeepSolicitedBody).
func admitSolicited(t transactionsDefinition.Transaction) admission {
	t.ClearUnsignedFields() // NETWORK-02, as admitToPool
	h := t.Hash.GetBytes()
	if !t.HashMatchesBody() {
		return refusedSignature
	}
	pooled := transactionsPool.PoolsTx.TransactionExists(h)
	confirmed := transactionsDefinition.CheckFromDBPoolTx(common.TransactionDBPrefix[:], h)
	// A provisional D0 body (AUD5-3A-7) counts as absent: a verified copy
	// replaces it below.
	inD0 := transactionsDefinition.CheckFromDBPoolTx(common.TransactionPoolHashesDBPrefix[:], h) &&
		!transactionsPool.PoolsTx.IsProvisional(h)
	if pooled || confirmed || inD0 {
		// A stored body a live block asked for is that request's now: a
		// replaced fallback slot that stored it no longer ends its window
		// (stage 2C task 9, fix round 2).
		if takeLiveExpected(h) && !pooled && !confirmed {
			transactionsPool.PoolsTx.KeepSolicitedBody(h, expectedBodiesNow())
		}
		return alreadyKnown
	}
	// A registry read fault here leaves the expectation in place
	// (AUD5-3A-3): refusedLocalFault, nobody charged, and the next answer
	// is judged again.
	var verified bool
	if fault := blocks.GuardLocalFault(func() {
		verified = verifyForPool(t)
	}); fault != nil {
		noteTxLocalFault(fault)
		return refusedLocalFault
	}
	if !verified {
		return refusedSignature
	}
	if !takeLiveExpected(h) {
		return alreadyKnown // a concurrent answer took it
	}
	storedAt := expectedBodiesNow()
	// The expectation is consumed: a fault in the pool rules stores the
	// body outside the pool below, never loses it.
	var res admission
	admittedNow := false
	if fault := blocks.GuardLocalFault(func() {
		if admissibleTxHeight(t.GetHeight()) && poolAdmits(t) {
			res = admitVerified(t)
			// A banned hash is answered as before refusedBanned existed:
			// its body is not stored outside the pool (DEVNET-02 changes
			// only TRAN and gossip).
			if res == refusedBanned {
				res = alreadyKnown
			}
			admittedNow = res == admitted || res == alreadyKnown
		}
	}); fault != nil {
		noteTxLocalFault(fault)
	}
	if admittedNow {
		// Pooled: a later eviction must not sweep it before the block.
		transactionsPool.PoolsTx.KeepSolicitedBody(h, storedAt)
		return res
	}
	if err := transactionsPool.PoolsTx.StoreVerifiedBody(t); err != nil {
		logger.GetLogger().Println("storing a requested body:", err)
		return refusedStore
	}
	transactionsPool.PoolsTx.KeepSolicitedBody(h, storedAt)
	return storedSolicited
}

// AdmitLocalTransactions admits transactions submitted by the local wallet
// (RPC TRAN) synchronously, so the reply can name what the pool refused
// instead of claiming success for a transaction it then dropped. Pooled or
// confirmed duplicates count as accepted: resubmitting is harmless.
//
// A full pool is judged per transaction (admitToPool, NP-H9): one that
// outbids the cheapest pooled entry is still admitted.
func AdmitLocalTransactions(txs []transactionsDefinition.Transaction) error {
	refused := 0
	var first admission
	for _, t := range txs {
		switch a := admitToPool(t, nil); a {
		case admitted, alreadyKnown:
		default:
			if refused == 0 {
				first = a
			}
			refused++
		}
	}
	if refused > 0 {
		return fmt.Errorf("%d of %d transaction(s) refused by the pool: %v", refused, len(txs), first)
	}
	return nil
}

func admissibleTxHeight(txHeight int64) bool {
	next := common.GetHeight() + 1
	return txHeight <= next && next-txHeight <= common.MaxTransactionAgeBlocks
}

// poolFullDrops counts gossip messages refused because the pool is full, and
// notePoolFullDrop reports how many have accumulated when it is time to log
// again. Returning the count rather than a bare bool keeps the suppressed
// volume visible: "dropped 4200 messages" and "dropped 3" describe very
// different situations and must not look alike in the log.
var (
	poolFullMutex     sync.Mutex
	poolFullDrops     int
	poolFullLastLog   time.Time
	poolFullLogPeriod = 10 * time.Second
)

func notePoolFullDrop() int {
	poolFullMutex.Lock()
	defer poolFullMutex.Unlock()
	poolFullDrops++
	now := time.Now()
	if !poolFullLastLog.IsZero() && now.Sub(poolFullLastLog) < poolFullLogPeriod {
		return 0
	}
	poolFullLastLog = now
	n := poolFullDrops
	poolFullDrops = 0
	return n
}

// unpayableDrops accumulates transactions rejected at admission for insufficient
// funds; noteUnpayableDropped adds this message's count and returns the running
// total only when the throttle period has elapsed (else 0). A transactional
// DDoS floods thousands of unpayable txs per second, one per gossip message, so
// logging per rejection floods the log — the whole point of dropping them was to
// stay quiet under the flood.
var (
	unpayableMutex     sync.Mutex
	unpayableDrops     int
	unpayableLastLog   time.Time
	unpayableLogPeriod = 10 * time.Second
)

// unverifiableDrops is noteUnpayableDropped's counterpart for gossiped
// transactions that do not verify: anyone can send them, so they are counted
// and reported periodically, never logged one by one.
var (
	unverifiableMutex   sync.Mutex
	unverifiableDrops   int
	unverifiableLastLog time.Time
)

func noteUnverifiableDropped(n int) int {
	if n <= 0 {
		return 0
	}
	unverifiableMutex.Lock()
	defer unverifiableMutex.Unlock()
	unverifiableDrops += n
	now := time.Now()
	if !unverifiableLastLog.IsZero() && now.Sub(unverifiableLastLog) < unpayableLogPeriod {
		return 0
	}
	unverifiableLastLog = now
	total := unverifiableDrops
	unverifiableDrops = 0
	return total
}

func noteUnpayableDropped(n int) int {
	if n <= 0 {
		return 0
	}
	unpayableMutex.Lock()
	defer unpayableMutex.Unlock()
	unpayableDrops += n
	now := time.Now()
	if !unpayableLastLog.IsZero() && now.Sub(unpayableLastLog) < unpayableLogPeriod {
		return 0
	}
	unpayableLastLog = now
	total := unpayableDrops
	unpayableDrops = 0
	return total
}

// loadForBt finds a requested transaction: confirmed DB, then pool, then the
// bad-transaction DB - the last only if it still verifies. A bad transaction
// is served as it is and NOT copied into the confirmed prefix (S2-07): that
// prefix means "already in the chain" to gossip dedup and the nonce service,
// so promoting it kept a once-rejected transaction out of every later block.
// verify answers whether the body verifies, or a local fault (the node could
// not judge it): such a body is not served either, and logged by verify
// itself, not as a failed validation.
func loadForBt(hs []byte, verify func(transactionsDefinition.Transaction) (bool, error)) (transactionsDefinition.Transaction, bool) {
	if t, err := transactionsDefinition.LoadFromDBPoolTx(common.TransactionDBPrefix[:], hs); err == nil {
		return t, true
	}
	// A provisional body (AUD5-3A-7) is never served: it did not verify
	// here, and its requester would charge whoever relays a bad one.
	if t, prov, err := transactionsPool.PoolsTx.LoadBody(hs); err == nil && !prov {
		return t, true
	}
	t, err := transactionsDefinition.LoadFromDBPoolTx(common.BadTransactionDBPrefix[:], hs)
	if err != nil {
		return t, false
	}
	ok, fault := verify(t)
	if fault != nil {
		return t, false
	}
	if !ok {
		return t, false
	}
	return t, true
}

// loadStBody and loadBtBody are the st and bt answers' loaders; variables
// so a test can count the loads (AUD5-3A-10).
var (
	loadStBody = loadForSt
	loadBtBody = func(hs []byte) (transactionsDefinition.Transaction, bool) {
		return loadForBt(hs, func(t transactionsDefinition.Transaction) (ok bool, fault error) {
			// A body this node cannot judge now (its registry
			// unreadable) is not served (AUD5-3A-3), logged at
			// most once a minute, never as a failed validation.
			if fault = blocks.GuardLocalFault(func() {
				ok = t.Verify(common.SigName(), common.SigName2(), common.IsPaused(), common.IsPaused2())
			}); fault != nil {
				noteTxLocalFault(fault)
				return false, fault
			}
			return ok, nil
		})
	}
)

// answerBudget bounds one st or bt answer (audit 2026-12-05 NETWORK-02): each
// requested hash is loaded at most once, and loading stops once the bodies
// collected fill one transaction message (MaxTxMessageBytes, counted as
// chunkTransactions counts). A single body larger than the budget is still
// sent when it is the first; the requester asks again for the rest.
type answerBudget struct {
	missing int
	seen    map[string]struct{}
	left    int
	any     bool
	full    bool
}

func newAnswerBudget() *answerBudget {
	return &answerBudget{seen: map[string]struct{}{}, left: common.MaxTxMessageBytes}
}

// used is the bytes collected so far, counted as collect counts them.
func (b *answerBudget) used() int { return common.MaxTxMessageBytes - b.left }

// collect loads the requested hashes in order, one body at a time, skipping
// repeats and what load does not find, until the budget is spent.
func (b *answerBudget) collect(hashes [][]byte, load func([]byte) (transactionsDefinition.Transaction, bool)) []transactionsDefinition.Transaction {
	out := []transactionsDefinition.Transaction{}
	for _, hs := range hashes {
		if b.full {
			break
		}
		if _, dup := b.seen[string(hs)]; dup {
			continue
		}
		b.seen[string(hs)] = struct{}{}
		t, ok := load(hs)
		if !ok {
			b.missing++
			continue
		}
		n := len(t.GetBytes()) + 4
		if n == 4 {
			continue
		}
		if b.any && n > b.left {
			b.full = true
			break
		}
		b.left -= n
		b.any = true
		out = append(out, t)
	}
	return out
}

// loadForSt finds a requested body: pool DB (not a provisional body), then
// confirmed DB. A live block
// lists pooled or confirmed transactions; the bad-transaction DB is not
// served (stage 2C task 9) - its entries failed a block and are served
// only to bt, and only when they verify (loadForBt).
func loadForSt(hs []byte) (transactionsDefinition.Transaction, bool) {
	// A provisional body (AUD5-3A-7) is never served.
	if t, prov, err := transactionsPool.PoolsTx.LoadBody(hs); err == nil && !prov {
		return t, true
	}
	if t, err := transactionsDefinition.LoadFromDBPoolTx(common.TransactionDBPrefix[:], hs); err == nil {
		return t, true
	}
	return transactionsDefinition.Transaction{}, false
}

// bxSourceIP is the transport IP a bx frame from addr came from, or the zero
// address when none is known. tcpip.RealIPForHandle answers a released
// handle with the handle itself; a handle value is no source IP - listed as
// one, it would make whoever arrives under that unresolved handle later a
// "repeated bad supplier" - so it gives the zero address, as a handle held
// without a recorded IP does.
func bxSourceIP(addr [4]byte) [4]byte {
	real, ok := tcpip.RealIPForHandle(addr)
	if !ok || tcpip.InHandleRange(real) {
		return [4]byte{}
	}
	return real
}
