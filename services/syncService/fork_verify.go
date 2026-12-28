package syncServices

import (
	"bytes"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/oracles"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

type forkVerdict int

const (
	// forkInvalid: the competing block proves nothing - wrong height, wrong
	// hash or no valid producer signature. Never rewind for it.
	forkInvalid forkVerdict = iota
	// forkVerified: an authentic block that links to our own block index-1;
	// the chains share that ancestor and diverge at index.
	forkVerified
	// forkDeeper: an authentic block whose parent is not ours - the fork point
	// lies further back and needs earlier headers to locate.
	forkDeeper
	// forkRefused: not adopted, on a verdict that depends on OUR state rather
	// than on the block (AUD-FINAL I1): a branch this node gave up on within
	// the last hour, a parent or staking snapshot we cannot read, a producer
	// not eligible in our nearest older snapshot. An honest peer serving the
	// network's branch can meet any of these, so it is not penalised.
	forkRefused
)

// Variables so tests can reach the state-dependent refusals.
var (
	isAbandonedFork = services.IsAbandonedFork
	historicalView  = account.HistoricalView
)

// verifyCompetingBlock judges a peer's block that differs from ours at index
// (S2-01). Rewinding deletes blocks, so only a block that a real, eligible
// producer could have added to our block index-1 may move the chain back -
// and only to the ancestor it demonstrably shares with us.
//
// The header signature is checked under the scheme configuration of our own
// block index-1, the same rule verifyBlockHeaderSignature applies when a block
// is applied: a block is signed under the rules in force before it.
//
// Audit 2026-12-04 H2 (the pre-rewind gate): a forkVerified block also passes
// every check that needs no state but its parent's - CheckBaseBlock against
// our block index-1, so the declared difficulty, timestamp, body hash, RANDAO
// mix and the embedded proofs and attestations (against the key registry as
// of index-1) - and its producer is eligible in the staking snapshot of
// index-1, read without touching the live state (account.HistoricalView).
// CheckLottery alone trusted the declared difficulty and an unverified
// attestation count: any opened account could make every node rewind.
// Whether the branch is worth adopting is the caller's question
// (strongerBranch).
func verifyCompetingBlock(block blocks.Block, index int64) forkVerdict {
	if index < 1 || block.GetHeader().Height != index {
		return forkInvalid
	}
	hash, err := block.CalcBlockHash()
	if err != nil || !bytes.Equal(hash.GetBytes(), block.BlockHash.GetBytes()) {
		return forkInvalid
	}
	if isAbandonedFork(block.BlockHash.GetBytes()) {
		logger.GetLogger().Println("competing block", index, "starts a branch this node already gave up on")
		return forkRefused
	}
	if oracles.PriceWhereNone(index, block.BaseBlock.PriceOracle) {
		// Refused, not invalid: its peer may be a node of an older version.
		logger.Limited().Printf("competing block %d carries a QWD price, which no block has from %d on - not rewinding for it", index, oracles.NoPriceFrom())
		return forkRefused
	}
	parent, err := blocks.LoadBlock(index - 1)
	if err != nil {
		logger.GetLogger().Println("cannot load our block", index-1, "to judge a competing block:", err)
		return forkRefused
	}
	sigName, sigName2, isPaused, isPaused2, err := parent.GetSigNames()
	if err != nil {
		return forkRefused
	}
	header := block.GetHeader()
	if len(header.Signature.GetBytes()) == 0 {
		return forkInvalid
	}
	// A key registry this node cannot read judges nothing (AUD5-3A-3): a
	// refusal on our state, never charged.
	signed, fault := verifyHeaderSignature(header, sigName, sigName2, isPaused, isPaused2)
	if fault != nil {
		logger.GetLogger().Println("cannot judge competing block", index, "- local storage fault:", fault)
		return forkRefused
	}
	if !signed {
		return forkInvalid
	}
	if !bytes.Equal(header.PreviousHash.GetBytes(), parent.BlockHash.GetBytes()) {
		return forkDeeper
	}
	if verdict, err := competingBlockValidOn(block, parent); err != nil {
		logger.GetLogger().Println("competing block", index, "is not valid on our block", index-1, ":", err)
		return verdict
	}
	return forkVerified
}

// competingBlockValidOn is the H2 gate proper: the stateless block checks
// against parent (which includes the lottery, now at the verified difficulty)
// and, in the staking snapshot of parent's height, the producer's eligibility,
// the attesters' authorisation (rule A4, AUD5-3A-5; only when the snapshot
// is at parent's height, ruling R23) and a lottery that holds
// on the attester stake that snapshot authorises - a bonus only on a
// snapshot at parent's height (blocks.CheckLotteryEvidence, stage 3E).
// A snapshot more than MinNumberOfBlocksInStake blocks below it is too far to
// judge eligibility by, and the block is refused.
//
// On an error it also says which: a CheckBaseBlock failure is the block's own
// (forkInvalid); a missing snapshot, eligibility judged on our nearest
// older one, or our own storage failing CheckBaseBlock's reads
// (blocks.ErrLocalStorage, AUD5-3A-3), an attester not authorised on it, or
// a lottery that fails on the evidence it authorises, is our state's (forkRefused, AUD-FINAL I1).
func competingBlockValidOn(block, parent blocks.Block) (forkVerdict, error) {
	trie, err := blocks.CheckBaseBlockWith(block, parent, false, checkTimes(parent))
	trie.Destroy()
	if errors.Is(err, blocks.ErrLocalStorage) {
		noteSyncLocalFault(err)
		return forkRefused, err
	}
	// The difficulty's anchors are no longer on our stored chain: another
	// handler moved it (a fork rewind, a kept-suffix restore) after parent
	// was loaded - our state, not the block's (stage 3E fix round 1). The
	// stored source reads parent's ancestry by hash, so a difficulty it does
	// derive is the one parent's own ancestry gives, whatever moved.
	if errors.Is(err, blocks.ErrAnchorUnavailable) {
		return forkRefused, err
	}
	if err != nil {
		return forkInvalid, err
	}
	snap, stateHeight, err := guardedHistoricalView(block.GetHeader().Height, common.MinNumberOfBlocksInStake)
	if err != nil {
		return forkRefused, err
	}
	if err := blocks.ProducerEligibleIn(snap, block); err != nil {
		return forkRefused, err
	}
	// Rule A4 on the same snapshot (AUD5-3A-5, DELTA-03): CheckBaseBlock
	// authenticated the attestations' signatures, but whether their signers
	// attest for the accounts they name is a question of stake - judged on
	// our snapshot, so a refusal on our state. Only on a snapshot AT the
	// parent's height (ruling R23, final review I-3): on an older one an
	// attester whose role changed in the gap would refuse an honest block
	// on every attempt; there the evidence rule below, which counts only
	// the signers the snapshot authorises, judges the block alone.
	if stateHeight == parent.GetHeader().Height {
		if err := blocks.AuthorizeAttestationSignersIn(snap, block.BaseBlock.Attestations, block.GetHeader().Height); err != nil {
			return forkRefused, err
		}
	}
	// The lottery CheckBaseBlock judged allows a block with attestations
	// the full bonus (the precheck, stage 3E); the real bonus is the attested
	// share of the eligible stake, settled only in block application, so
	// unsigned or unauthorised attestations could buy the fork block an
	// easier draw (AUD5-3A-5 fix round 1, ruling R13). Its lottery must also
	// hold on the evidence our snapshot authorises - only the lottery.
	if err, fault := judgeLotteryEvidence(block, parent, snap); fault != nil {
		noteSyncLocalFault(fault)
		return forkRefused, fault
	} else if err != nil {
		return forkRefused, err
	}
	return forkVerified, nil
}

// branchEvidence is what a peer has shown of its branch above a fork point
// that is still being located (audit 2026-12-04 H2): an authentic run of
// headers from anchor up to tip. The anchor's own authenticity waits for its
// parent, which the answer to the fork request supplies. It travels with the
// fork request, because that answer lies at or below our height by design and
// so cannot show by itself that the branch is longer than ours.
//
// deferred are the run's lowest headers (at most common.DifficultyWindow,
// above the anchor, in height order) whose difficulty could not be judged:
// their anchors lie below the run, on the peer's branch (stage 3E section
// 4.2, E2). Every other check passed; tip counts them provisionally. The
// join re-judges them with the answer's run below them (branchTipFrom) and
// cuts tip below the first that fails; nothing that moves state reads an
// unjudged difficulty.
type branchEvidence struct {
	anchor   blocks.Block
	tip      int64
	deferred []blocks.Block
}

// A storage fault is a local refusal, independent of the peer serving the block.
func guardedHistoricalView(height, gap int64) (v *account.DelegatedView, q int64, err error) {
	if fault := blocks.GuardLocalFault(func() { v, q, err = historicalView(height, gap) }); fault != nil {
		noteSyncLocalFault(fault)
		return nil, 0, fault
	}
	return
}

type stakeViews map[int64]*account.DelegatedView

func (c stakeViews) near(height int64) *account.DelegatedView {
	if v, ok := c[height]; ok {
		return v
	}
	v, _, _ := guardedHistoricalView(height, common.MinNumberOfBlocksInStake)
	c[height] = v
	return v
}

// linkState is linkedHeader's verdict.
type linkState int

const (
	// notLinked: the header fails a check, or cannot be judged on our state.
	notLinked linkState = iota
	// linked: every check passed.
	linked
	// linkedDeferred: every check passed but the difficulty, whose anchor
	// the time source does not hold (blocks.ErrAnchorUnavailable) - a header
	// low in a run whose first parent is not ours (stage 3E section 4.2).
	// Only branchTipFrom's deeper-fork walk may count it, and only for the
	// lowest common.DifficultyWindow headers of the run.
	linkedDeferred
)

// anchorTimes is blocks.StoredTimes; a variable so tests can make our stored
// chain unable to answer.
var anchorTimes = blocks.StoredTimes

// checkTimes is the stored source of the two full checks that run without
// common.BlockMutex - the fork gate (competingBlockValidOn) and the batch
// verify pass: blocks.StoredTimes; a variable so tests can move our chain
// between the parent's load and the anchor read.
var checkTimes = blocks.StoredTimes

// linkedHeader reports whether block, at index on top of parent, extends an
// authentic branch: authenticBatchHeader (hash, link, transaction list,
// producer signature) plus the stateless lottery rules - a timestamp after the
// parent's and not ahead of our clock, the difficulty the controller derives
// from the parent's and the anchor times holds (stage 3E section 4), and a
// nonce that wins at it, counting only the attester stake we
// authenticated (lotteryEvidenceHolds) - and a producer eligible in OUR
// staking snapshot near index-1 (blocks.ProducerEligibleIn). Without that
// last rule any registered key - Sybil keys over all 255 delegated ids - could
// sign a long header chain above one eligible fork block. Our snapshot stands
// in for the branch's own state, which we do not have; fork adoption is
// shallow (common.MaxForkRewindDepth), so the two differ little, and a header
// with no snapshot of ours within MinNumberOfBlocksInStake ends the walk.
//
// A difficulty whose anchor times does not hold gives linkedDeferred (every
// other check passed); a failed read of our own storage for it links
// nothing and charges nobody.
func linkedHeader(block blocks.Block, index int64, parent blocks.Block, snaps stakeViews, times blocks.TimeSource) linkState {
	if !authenticBatchHeader(block, index, parent) {
		return notLinked
	}
	snap := snaps.near(index)
	if snap == nil || blocks.ProducerEligibleIn(snap, block) != nil {
		return notLinked
	}
	ts := block.GetBlockTimeStamp()
	if ts <= parent.GetBlockTimeStamp() || ts > common.GetCurrentTimeStampInSecond()+common.MaxBlockForwardInTime {
		return notLinked
	}
	deferred := false
	want, err := blocks.NextDifficulty(parent, times)
	switch {
	case errors.Is(err, blocks.ErrLocalStorage):
		noteSyncLocalFault(err)
		return notLinked
	case errors.Is(err, blocks.ErrAnchorUnavailable):
		// Without its anchor the difficulty is still one controller step
		// from the parent's at most (fix round 1).
		if !blocks.DifficultyWithinOneStep(block.GetHeader().Difficulty, parent.GetHeader().Difficulty, index) {
			return notLinked
		}
		deferred = true
	case err != nil:
		return notLinked
	case want != block.GetHeader().Difficulty:
		return notLinked
	}
	if !lotteryEvidenceHolds(block, parent, snap) {
		return notLinked
	}
	if deferred {
		return linkedDeferred
	}
	return linked
}

// lotteryEvidenceHolds is blocks.CheckLotteryEvidence (AUD5-3A-5, DELTA-03;
// stage 3E): the lottery counting only the attester stake authenticated on
// our key registry and authorised on snap, a bonus only when snap is at the
// parent's height - never blocks.CheckLottery, the precheck, which allows
// any block with attestations the full bonus.
// A failed read of our registry links nothing and charges nobody (AUD5-3A-3).
func lotteryEvidenceHolds(block, parent blocks.Block, snap *account.DelegatedView) bool {
	err, fault := judgeLotteryEvidence(block, parent, snap)
	if fault != nil {
		noteSyncLocalFault(fault)
		return false
	}
	return err == nil
}

// judgeLotteryEvidence runs blocks.CheckLotteryEvidence under
// blocks.GuardLocalFault: err is the evidence's verdict, fault a failed read
// of our own registry (in which case err means nothing). The registry is read
// as of min(parent height, our height) (ruling R14): as of the parent - what
// consensus reads - for a fork-branch header at or below our tip, and as of
// our tip, all we hold, for a header above it.
func judgeLotteryEvidence(block, parent blocks.Block, snap *account.DelegatedView) (err, fault error) {
	asOf := min(parent.GetHeader().Height, common.GetHeight())
	fault = blocks.GuardLocalFault(func() {
		err = blocks.CheckLotteryEvidence(block, parent, snap, asOf)
	})
	return err, fault
}

// verifiedAheadTop is the top of the run of headers in a sync batch that
// extends OUR chain above our tip h: it starts at height h+1 on our block h and
// continues over consecutive linkedHeader checks (signature, link, transaction
// list, timestamp, difficulty, lottery, producer eligible in our staking
// snapshot). It returns h when the batch holds no such header - a batch on a
// competing fork among them, which the fork path gates on its own. This is the
// evidence that makes the node "behind" (common.SetVerifiedAhead, audit
// 2026-12-05 NETWORK-01). bodies are the transaction hashes those verified
// headers list - the bodies whose arrival is progress on them.
//
// The difficulty anchors come from the run, then our stored chain below h+1
// (stage 3E section 4.2); a header whose difficulty cannot be judged there
// ends the run - nothing is deferred on our own chain (ruling R4).
func verifiedAheadTop(blcks []blocks.Block, indices []int64, h int64) (top int64, bodies []common.Hash) {
	start := -1
	for i, index := range indices {
		if index == h+1 {
			start = i
			break
		}
	}
	if start < 0 {
		return h, nil
	}
	parent, err := blocks.LoadBlock(h)
	if err != nil {
		return h, nil
	}
	below := anchorTimes(parent)
	snaps := stakeViews{}
	top = h
	for i := start; i < len(blcks) && indices[i] == top+1; i++ {
		if linkedHeader(blcks[i], indices[i], parent, snaps, blocks.ChainTimes(blcks[start:i], below)) != linked {
			break
		}
		top, parent = indices[i], blcks[i]
		bodies = append(bodies, blcks[i].TransactionsHashes...)
	}
	if services.PassOver(producerAccount(blcks[start]), top, h) {
		return h, nil
	}
	return top, bodies
}

// branchTipFrom walks a batch upward from blcks[from], whose authenticity the
// caller has established or deferred, over consecutive linked headers, and
// returns the highest height reached - joined with carried evidence when the
// walk meets it: either the batch holds the carried anchor itself, or the
// anchor sits right on top of the walk's last block.
//
// Difficulty anchors (stage 3E section 4.2): the walk's own headers, then
// below. below is our stored chain under blcks[from] when its parent is our
// block (a verified fork block); nil for a run whose first parent is not
// ours (a deeper fork), where nothing below the run is known: there the
// lowest common.DifficultyWindow headers above blcks[from] may be linked
// with their difficulty deferred, and they are returned. At the join the
// carried anchor (when it lies on top of the walk) and the carried deferred
// headers are judged again, on the walk's run below them: the carried tip
// counts only while all of them pass - the first that fails cuts it below
// itself, and a carried anchor that fails drops the carried evidence. A
// header still undecidable there counts as failed, unless this walk is a
// deeper one and it is among its own lowest headers (then it is deferred
// again, with the new evidence).
func branchTipFrom(blcks []blocks.Block, indices []int64, from int, carried *branchEvidence, below blocks.TimeSource) (tip int64, deferred []blocks.Block) {
	snaps := stakeViews{}
	deeper := below == nil
	lowest := indices[from]
	// accept judges b at height h on chain's last block, with the anchors
	// chain holds and then below.
	accept := func(chain []blocks.Block, b blocks.Block, h int64) bool {
		switch linkedHeader(b, h, chain[len(chain)-1], snaps, blocks.ChainTimes(chain, below)) {
		case linked:
			return true
		case linkedDeferred:
			if deeper && h <= lowest+common.DifficultyWindow {
				deferred = append(deferred, b)
				return true
			}
		}
		return false
	}
	i := from
	for i+1 < len(blcks) && indices[i+1] == indices[i]+1 && accept(blcks[from:i+1], blcks[i+1], indices[i+1]) {
		i++
	}
	tip = indices[i]
	if carried == nil {
		return tip, deferred
	}
	a := carried.anchor.GetHeader().Height
	var chain, rejudge []blocks.Block
	switch {
	case a >= lowest && a <= tip:
		at := from + int(a-lowest)
		if !bytes.Equal(blcks[at].BlockHash.GetBytes(), carried.anchor.BlockHash.GetBytes()) {
			return tip, deferred
		}
		chain = append([]blocks.Block{}, blcks[from:at+1]...)
		rejudge = carried.deferred
	case a == tip+1:
		chain = append([]blocks.Block{}, blcks[from:i+1]...)
		rejudge = append([]blocks.Block{carried.anchor}, carried.deferred...)
	default:
		return tip, deferred
	}
	reached := chain[len(chain)-1].GetHeader().Height
	for _, b := range rejudge {
		h := reached + 1
		if b.GetHeader().Height != h || !accept(chain, b, h) {
			break
		}
		chain = append(chain, b)
		reached = h
	}
	if reached < a {
		// The carried anchor itself fails: the carried evidence proves nothing.
		return tip, deferred
	}
	if reached == a+int64(len(carried.deferred)) {
		return max(tip, carried.tip), deferred
	}
	// A carried deferred header fails: the carried branch is judged only up
	// to the header below it.
	return max(tip, reached), deferred
}

// evidenceFrom is the branch evidence a batch shows from blcks[from] up,
// joined with what an earlier step of the fork walk carried. blcks[from]'s
// parent is not ours (a deeper fork): its lowest headers' difficulty is
// deferred (branchTipFrom).
func evidenceFrom(blcks []blocks.Block, indices []int64, from int, carried *branchEvidence) *branchEvidence {
	tip, deferred := branchTipFrom(blcks, indices, from, carried, nil)
	return &branchEvidence{anchor: blcks[from], tip: tip, deferred: deferred}
}

// storedTimesBelow is the time source of our stored chain up to height: the
// anchors of a run whose first parent is our block at height. A block we
// cannot load answers every height with a local fault.
func storedTimesBelow(height int64) blocks.TimeSource {
	parent, err := blocks.LoadBlock(height)
	if err != nil {
		return unreadableTimes{fmt.Errorf("%w: loading our block %d: %v", blocks.ErrLocalStorage, height, err)}
	}
	return anchorTimes(parent)
}

// unreadableTimes answers every height with err.
type unreadableTimes struct{ err error }

func (u unreadableTimes) TimestampAt(int64) (int64, error) { return 0, u.err }

// forkTooDeep: a fork whose common ancestor with us, index-1 or lower, lies
// more than common.MaxForkRewindDepth below our tip h is never adopted
// automatically. A live kept-suffix record can still restore blocks down to
// its old tip, so the bound is measured from the higher of h and that old tip.
func forkTooDeep(index, h int64) bool {
	bound := h
	if old, ok := services.KeptSuffixOldTip(); ok && old > bound {
		bound = old
	}
	return bound-(index-1) > common.MaxForkRewindDepth
}

// strongerBranch reports whether a branch whose first block fork (at index,
// on our block index-1) reaches peerTip should replace ours at height h: it
// is longer, or as long and its first block wins the equal-height order
// against ours on the shared parent (BetterAtEqualHeight). A branch that only
// matches ours, or is shorter, never moves us back (audit 2026-12-04 H2).
func strongerBranch(fork blocks.Block, index, peerTip, h int64) (services.ForkAdoption, bool) {
	adopt := services.ForkAdoption{Required: h + 1, ForkBlock: fork.BlockHash.GetBytes(), ForkHeight: index}
	if peerTip > h {
		return adopt, true
	}
	if peerTip < h {
		return adopt, false
	}
	ours, err := blocks.LoadBlock(index)
	if err != nil {
		return adopt, false
	}
	parent, err := blocks.LoadBlock(index - 1)
	if err != nil || !blocks.BetterAtEqualHeight(fork, ours, parent) {
		return adopt, false
	}
	adopt.Required = h
	return adopt, true
}

// authenticBatchHeader reports whether a block of a sync batch, at index on
// top of parent, is authentic enough to act on before full verification
// (S2-05): its declared height and hash, its link to parent, a valid producer
// signature, and a transaction list matching the signed merkle root - the
// signature covers the root, not the list, so the list is checked separately
// - that CheckBaseBlock's list rule admits: at most MaxTransactionsPerBlock
// hashes, none twice (stage 2C task 9) - and no price where none may be
// (oracles.PriceWhereNone). Only authentic headers may feed the
// missing-transaction requests: the one right above our tip on this check
// alone, higher ones only within a linkedHeader run (sh handler).
func authenticBatchHeader(block blocks.Block, index int64, parent blocks.Block) bool {
	header := block.GetHeader()
	if header.Height != index || !bytes.Equal(header.PreviousHash.GetBytes(), parent.BlockHash.GetBytes()) {
		return false
	}
	if blocks.ValidateBlockTxHashes(block.TransactionsHashes) != nil || oracles.PriceWhereNone(index, block.BaseBlock.PriceOracle) {
		return false
	}
	hash, err := block.CalcBlockHash()
	if err != nil || !bytes.Equal(hash.GetBytes(), block.BlockHash.GetBytes()) {
		return false
	}
	if !bytes.Equal(merkleRoot(block.TransactionsHashes), header.RootMerkleTree.GetBytes()) {
		return false
	}
	sigName, sigName2, isPaused, isPaused2, err := parent.GetSigNames()
	if err != nil || len(header.Signature.GetBytes()) == 0 {
		return false
	}
	// A key registry this node cannot read authenticates nothing
	// (AUD5-3A-3): the header is not acted on - no bodies fetched, no
	// verified-ahead record armed - and nobody is charged.
	signed, fault := verifyHeaderSignature(header, sigName, sigName2, isPaused, isPaused2)
	if fault != nil {
		noteSyncLocalFault(fault)
		return false
	}
	return signed
}

// verifyHeaderSignature is header.Verify under blocks.GuardLocalFault: fault
// is a failed read of this node's key registry (blocks.ErrLocalStorage), in
// which case signed means nothing.
func verifyHeaderSignature(header blocks.BaseHeader, sigName, sigName2 string, isPaused, isPaused2 bool) (signed bool, fault error) {
	fault = blocks.GuardLocalFault(func() {
		signed = header.Verify(sigName, sigName2, isPaused, isPaused2)
	})
	return signed, fault
}

// merkleRoot computes the root CheckBaseBlock compares against, without a
// database: the same tree, and the empty hash for an empty list.
func merkleRoot(hashes []common.Hash) []byte {
	data := make([][]byte, 0, len(hashes))
	for _, h := range hashes {
		data = append(data, h.GetBytes())
	}
	nodes, err := transactionsPool.NewMerkleTree(data)
	if err != nil || len(nodes) == 0 {
		return common.EmptyHash().GetBytes()
	}
	return nodes[0].Data
}

// betterTipAtOurHeight: a peer's block at our own height h, on our parent,
// that wins the equal-height order (earlier second, smaller ticket, smaller
// hash) and passes the pre-rewind gate (verifyCompetingBlock). Without it two
// blocks won in the same second split the network until one side grew longer.
func betterTipAtOurHeight(peer blocks.Block, h int64) bool {
	if h < 1 {
		return false
	}
	ours, err := blocks.LoadBlock(h)
	if err != nil || bytes.Equal(ours.BlockHash.GetBytes(), peer.BlockHash.GetBytes()) {
		return false
	}
	parent, err := blocks.LoadBlock(h - 1)
	if err != nil || !blocks.BetterAtEqualHeight(peer, ours, parent) {
		return false
	}
	return !services.PassOver(producerAccount(peer), h, h) && verifyCompetingBlock(peer, h) == forkVerified
}

// penalizeForkSource charges a peer whose competing block fails a check of
// its own (forkInvalid); a variable so tests can count the charges.
var penalizeForkSource = tcpip.ReduceAndCheckIfBanIP

var (
	majorityRefusedMutex sync.Mutex
	majorityRefusedLast  time.Time
	// majorityRefusedLogInterval bounds the operator warning below: the
	// refusal repeats with every batch the peers send.
	majorityRefusedLogInterval = 10 * time.Minute
)

// branchServedByMost reports whether the branch shown in branch (a run of
// blocks starting at the refused one) is the one most of our live peers
// serve: more than half the live claim sources either name, at their claimed
// height, the hash this run holds there, or claim a height above both the
// run and our own tip - a chain longer than ours that is not ours, which a
// batch rarely reaches the top of.
func branchServedByMost(branch []blocks.Block) bool {
	hashes := map[int64][]byte{}
	top := common.GetHeight()
	for _, b := range branch {
		hashes[b.GetHeader().Height] = b.BlockHash.GetBytes()
		top = max(top, b.GetHeader().Height)
	}
	peerHeightClaimsMutex.RLock()
	defer peerHeightClaimsMutex.RUnlock()
	now := time.Now()
	type vote struct{ live, on bool }
	bySource := map[[4]byte]vote{}
	for addr, claim := range peerHeightClaims {
		if now.Sub(claim.timestamp) > ClaimExpiryDuration || tcpip.IsSelfIP(addr) {
			continue
		}
		src := addr
		if real, ok := tcpip.RealIPForHandle(addr); ok {
			src = real
		}
		v := bySource[src]
		v.live = true
		if h, ok := hashes[claim.height]; (ok && bytes.Equal(h, claim.blockHash)) || claim.height > top {
			v.on = true
		}
		bySource[src] = v
	}
	on := 0
	for _, v := range bySource {
		if v.on {
			on++
		}
	}
	return len(bySource) > 0 && 2*on > len(bySource)
}

// warnIfMajorityBranchRefused tells the operator, at most once per
// majorityRefusedLogInterval, when the branch this node just refused on its
// own state is the one most peers serve: the node is probably on a minority
// branch and may need a manual resync (AUD-FINAL I1).
func warnIfMajorityBranchRefused(branch []blocks.Block, index int64) {
	if !branchServedByMost(branch) {
		return
	}
	majorityRefusedMutex.Lock()
	now := time.Now()
	due := now.Sub(majorityRefusedLast) >= majorityRefusedLogInterval
	if due {
		majorityRefusedLast = now
	}
	majorityRefusedMutex.Unlock()
	if due {
		logger.GetLogger().Printf("WARNING: this node refuses, on its own state (a branch it gave up on, a missing staking snapshot or producer eligibility), the branch most peers serve from height %d; it may be on a minority branch - check the log and resync if it does not recover", index)
	}
}
