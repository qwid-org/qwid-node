package services

import (
	"bytes"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/message"
	"github.com/qwid-org/qwid-node/oracles"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
	"github.com/qwid-org/qwid-node/wallet"
)

var (
	SendChanNonce      chan []byte
	SendChanSelfNonce  chan []byte
	SendMutexNonce     sync.RWMutex
	SendMutexSelfNonce sync.RWMutex
	SendChanTx         chan []byte
	SendMutexTx        sync.RWMutex
	SendChanSync       chan []byte
	SendMutexSync      sync.RWMutex
)

// producerLookbackSeconds: how far back a producer looks for its winning
// second. A block stamped much earlier than it arrives is left to sync by live
// nodes (liveAdoption), so older tickets are of no use.
const producerLookbackSeconds = 5

// ProducerLookbackSeconds is producerLookbackSeconds for the nonce service's
// re-select deadline (fix plan 01 C4).
const ProducerLookbackSeconds = producerLookbackSeconds

// ProducerMayTry reports whether this node holds a winning ticket for height
// now - the cheap check before a candidate block is assembled. Never while a
// fork rewind holds own production (ProductionHeld, AUD5-3A-4).
func ProducerMayTry(lastBlock blocks.Block, height int64) bool {
	if ProductionHeld(time.Now()) {
		return false
	}
	w := wallet.GetActiveWallet()
	if w == nil {
		return false
	}
	delID, err := account.IntDelegatedAccountFromAddress(common.GetDelegatedAccount())
	if err != nil || !blocks.ProducerStakeMatured(delID, height) {
		return false
	}
	now := common.GetCurrentTimeStampInSecond()
	// An upper bound of the bonus a candidate could have (ruling R2): the
	// full bonus while any attestation for this height is stored, none
	// otherwise - a node not winning even with it need not assemble
	// anything. The candidate itself settles exactly
	// (CreateBlockFromNonceMessage).
	q := int64(0)
	if common.AttestationsEnabled() && len(oracles.GenerateAttestations(height)) > 0 {
		q = common.AttestationBonusResolution
	}
	d, err := blocks.NextDifficulty(lastBlock, blocks.StoredTimes(lastBlock))
	if err != nil {
		noteProducerDifficultyFault(height, err)
		return false
	}
	_, ok := blocks.WinningSecond(lastBlock, common.GetDelegatedAccount(), height, now-producerLookbackSeconds, now, q, d)
	return ok
}

// lastProducerDifficultyLog is when noteProducerDifficultyFault last logged
// (unix nanoseconds).
var lastProducerDifficultyLog atomic.Int64

// noteProducerDifficultyFault logs, at most once a minute, that the producer
// does not try at height because the difficulty of its block cannot be
// derived (a local storage fault, or a tip no longer our stored block).
func noteProducerDifficultyFault(height int64, err error) {
	now := time.Now().UnixNano()
	last := lastProducerDifficultyLog.Load()
	if now-last < int64(time.Minute) || !lastProducerDifficultyLog.CompareAndSwap(last, now) {
		return
	}
	logger.GetLogger().Printf("no block attempted at height %d: its difficulty cannot be derived: %v", height, err)
}

// attestationsSelectedForTest, when set, replaces the attestations a
// candidate embeds after AuthorizedAttestations chose them: the seam for an
// item the producer's selection keeps and the validator refuses (fix plan 01
// G16). Nil in production.
var attestationsSelectedForTest func([][]byte) [][]byte

// SetAttestationsSelectedForTest installs that seam until the returned
// restore runs. Tests only.
func SetAttestationsSelectedForTest(f func([][]byte) [][]byte) (restore func()) {
	saved := attestationsSelectedForTest
	attestationsSelectedForTest = f
	return func() { attestationsSelectedForTest = saved }
}

// CreateBlockFromNonceMessage builds this node's candidate block on lastBlock
// and returns it with its attestation settlement - the one block application
// will compute for it (blocks.BindAttestations), which the caller's own
// candidate check (CheckOwnCandidate) uses.
func CreateBlockFromNonceMessage(nonceTx []transactionsDefinition.Transaction,
	lastBlock blocks.Block,
	merkleTrie *transactionsPool.MerkleTree,
	txs []common.Hash) (blocks.Block, blocks.AttestationSettlement, error) {
	return createCandidate(nonceTx, lastBlock, merkleTrie, txs, false)
}

// CreateBareBlockFromNonceMessage is CreateBlockFromNonceMessage embedding no
// oracle proof and no attestation: the header repeats the parent's schemes
// (a vote needs the proofs' stake), the price is carried forward and the
// block wins only without a bonus. The producer's one rebuild after its own
// check refused a candidate's body (ErrCandidateBody, fix plan 01 F7): an
// embedded item its selection kept and validators refuse costs the items,
// not the slot.
func CreateBareBlockFromNonceMessage(nonceTx []transactionsDefinition.Transaction,
	lastBlock blocks.Block,
	merkleTrie *transactionsPool.MerkleTree,
	txs []common.Hash) (blocks.Block, blocks.AttestationSettlement, error) {
	return createCandidate(nonceTx, lastBlock, merkleTrie, txs, true)
}

// tipIs reports, under common.BlockMutex held by the caller, whether
// lastBlock is still our stored tip: its height our height and its hash the
// stored one there. A failed read of that hash wraps blocks.ErrLocalStorage.
func tipIs(lastBlock blocks.Block) error {
	h := lastBlock.GetHeader().Height
	if tip := common.GetHeight(); tip != h {
		return fmt.Errorf("%w: our tip is at %d, the candidate builds on %d", ErrCandidateStale, tip, h)
	}
	stored, err := blocks.LoadHashOfBlock(h)
	if err != nil {
		return fmt.Errorf("%w: reading the hash of our tip %d: %w", blocks.ErrLocalStorage, h, err)
	}
	if !bytes.Equal(stored, lastBlock.GetBlockHash().GetBytes()) {
		return fmt.Errorf("%w: our block %d is no longer the candidate's parent", ErrCandidateStale, h)
	}
	return nil
}

func createCandidate(nonceTx []transactionsDefinition.Transaction,
	lastBlock blocks.Block,
	merkleTrie *transactionsPool.MerkleTree,
	txs []common.Hash, bare bool) (blocks.Block, blocks.AttestationSettlement, error) {

	encryption1 := []byte{}
	encryption2 := []byte{}
	b := []byte{}
	var err error
	myWallet := wallet.GetActiveWallet()
	heightTransaction := nonceTx[0].GetHeight()
	//totalFee := int64(0)
	for _, at := range nonceTx {
		heightLastBlocktransaction := common.GetInt64FromByte(at.GetData().GetOptData()[:8])
		hashLastBlocktransaction := at.GetData().GetOptData()[8:40]
		if !bytes.Equal(hashLastBlocktransaction, lastBlock.GetBlockHash().GetBytes()) {
			ha, err := blocks.LoadHashOfBlock(heightTransaction - 2)
			if err != nil {
				return blocks.Block{}, blocks.AttestationSettlement{}, err
			}
			return blocks.Block{}, blocks.AttestationSettlement{}, fmt.Errorf("last block hash and nonce hash do not match %v %v", ha, hashLastBlocktransaction)
		}
		if heightTransaction != heightLastBlocktransaction+1 {
			return blocks.Block{}, blocks.AttestationSettlement{}, fmt.Errorf("last block height and nonce height do not match")
		}
		encryption1, b, err = common.BytesWithLenToBytes(at.GetData().GetOptData()[56:])
		if err != nil {
			return blocks.Block{}, blocks.AttestationSettlement{}, err
		}
		encryption2, b, err = common.BytesWithLenToBytes(b[:])
		if err != nil {
			return blocks.Block{}, blocks.AttestationSettlement{}, err
		}
	}

	// Proof-of-synergy (whitepaper 3.3.3, audit 2026-11-12 F-CONS-01): one
	// ticket per second. Take the earliest winning second of the last
	// producerLookbackSeconds - never one ahead of our clock: validators accept
	// up to MaxBlockForwardInTime of skew, an honest producer uses none. The
	// difficulty is the block's one value (blocks.NextDifficulty, stage 3E
	// section 4), from the parent and an ancestor of our stored chain - the
	// same validators derive - and a second after the parent's is the only
	// kind offered (audit F3-04).
	delID, derr := account.IntDelegatedAccountFromAddress(common.GetDelegatedAccount())
	if derr != nil || !blocks.ProducerStakeMatured(delID, heightTransaction) {
		return blocks.Block{}, blocks.AttestationSettlement{}, blocks.ErrStakeNotMatured
	}
	// The body's proofs and attestations are chosen first: the attester
	// stake its counting attestations carry eases its lottery threshold
	// (stage 3E section 1), so the winning second depends on them. Only proofs whose signers still operate their delegated accounts:
	// a stale one would get every candidate rejected (AuthorizedOracleProofs).
	// One view of the staking state (the tip's, the candidate's parent) for
	// every staking question of this candidate (stage 3E section 2).
	view := account.LiveView(heightTransaction)
	var oracleProofs [][]byte
	if !bare {
		oracleProofs = blocks.AuthorizedOracleProofsOn(view, oracles.GenerateOracleProofs(heightTransaction), lastBlock)
	}
	// S4-05: our vote goes into the header only if the proofs in this very
	// block carry enough stake for it; otherwise repeat the parent's config.
	// Validators run the same tally, so a block is never built to be rejected.
	// A vote this node could not judge (its key registry unreadable,
	// AUD5-3A-3) builds no block: the header would not carry the vote.
	// Decided before the attestations (fix plan 01 G1): validators verify
	// those under the names of the block's own header slots, so the producer
	// selects them under the same (blocks.AttestationSchemeNames). Under
	// BlockMutex, on lastBlock while it is our stored tip.
	common.BlockMutex.Lock()
	if err := tipIs(lastBlock); err != nil {
		common.BlockMutex.Unlock()
		return blocks.Block{}, blocks.AttestationSettlement{}, err
	}
	var voteFault error
	encryption1, encryption2 = ownSchemeVotes(lastBlock, encryption1, encryption2,
		func(vote []byte, primary bool) []byte {
			cfg, ferr := ownSchemeVote(oracleProofs, lastBlock, vote, primary, heightTransaction, myWallet.MainAddress)
			if ferr != nil && voteFault == nil {
				voteFault = ferr
			}
			return cfg
		})
	common.BlockMutex.Unlock()
	if voteFault != nil {
		noteLocalSigningFault(voteFault)
		return blocks.Block{}, blocks.AttestationSettlement{}, fmt.Errorf("%w: %w", ErrSigningKeyUnreadable, voteFault)
	}
	// The attestations by matured stake, heaviest first, within the slots
	// and the budget (stage 3E section 1.6), and the settlement validators
	// will compute for them on the same parent state: the bonus the winning
	// second is judged with and what the block mints.
	var attestations [][]byte
	if !bare {
		attestations = blocks.AuthorizedAttestations(view, oracles.GenerateAttestations(heightTransaction), lastBlock, heightTransaction, delID, encryption1, encryption2)
		if attestationsSelectedForTest != nil {
			attestations = attestationsSelectedForTest(attestations)
		}
	}
	settlement, err := blocks.CandidateSettlement(view, lastBlock, heightTransaction, common.GetDelegatedAccount(), attestations)
	if err != nil {
		return blocks.Block{}, blocks.AttestationSettlement{}, err
	}
	diff, err := blocks.NextDifficulty(lastBlock, blocks.StoredTimes(lastBlock))
	if err != nil {
		return blocks.Block{}, blocks.AttestationSettlement{}, err
	}
	now := common.GetCurrentTimeStampInSecond()
	blockTimeStamp, won := blocks.WinningSecond(lastBlock, common.GetDelegatedAccount(),
		heightTransaction, now-producerLookbackSeconds, now, settlement.Q, diff)
	if !won {
		return blocks.Block{}, blocks.AttestationSettlement{}, blocks.ErrNoWinningSecond
	}
	supply := lastBlock.GetBlockSupply() + settlement.Minted
	nonceMessage := blocks.NonceMessage(blockTimeStamp, common.GetDelegatedAccount(), lastBlock, heightTransaction)
	rootMerkleTrie := common.Hash{}
	rootMerkleTrie.Set(merkleTrie.GetRootHash())
	// The body is fixed BEFORE the header is signed: the signature now covers
	// it through BodyHash (S3-04), so the oracle values have to be known first.
	// S4-06: the oracle data is derived from exactly the proofs embedded, so
	// the two always agree, and the values are computed the way validators
	// recompute them.
	priceOracleData, err := blocks.OracleDataFromProofs(oracleProofs)
	if err != nil {
		return blocks.Block{}, blocks.AttestationSettlement{}, err
	}
	totalStaked := view.EligibleStake()
	priceOracle, err := oracles.BlockPrice(heightTransaction, totalStaked, priceOracleData, lastBlock.BaseBlock.PriceOracle)
	if err != nil {
		return blocks.Block{}, blocks.AttestationSettlement{}, err
	}
	randReveal, randCommit, randMix, randOracle, err := randaoForBlock(myWallet, lastBlock, heightTransaction)
	if err != nil {
		// No seed, no block: never a commitment to a zero or network-free
		// seed. Logged here at most once a minute - this runs every second
		// the node wins - and the caller stays quiet about it.
		if errors.Is(err, ErrRandaoSeedUnavailable) && shouldLogRandaoSeedFailure() {
			logger.GetLogger().Printf("no block produced at height %d: %v", heightTransaction, err)
		}
		return blocks.Block{}, blocks.AttestationSettlement{}, err
	}
	bb := blocks.BaseBlock{
		BlockTimeStamp:   blockTimeStamp,
		RewardPercentage: common.GetMyRewardPercentage(),
		Supply:           supply,
		PriceOracle:      priceOracle,
		RandOracle:       randOracle,
		PriceOracleData:  priceOracleData,
		OracleProofs:     oracleProofs,
		Attestations:     attestations,
		RandReveal:       randReveal,
		RandCommit:       randCommit,
		RandMix:          randMix,
	}
	bodyHash, err := bb.CalcBodyHash()
	if err != nil {
		return blocks.Block{}, blocks.AttestationSettlement{}, err
	}
	// S3-05: commit to the state this block is built on - ours after
	// lastBlock. Under BlockMutex, so no block is half-applied while hashing.
	common.BlockMutex.Lock()
	if common.GetHeight() != lastBlock.GetHeader().Height {
		common.BlockMutex.Unlock()
		return blocks.Block{}, blocks.AttestationSettlement{}, fmt.Errorf("height moved to %d while building on %d", common.GetHeight(), lastBlock.GetHeader().Height)
	}
	stateRoot, err := blocks.ComputeStateRoot()
	common.BlockMutex.Unlock()
	if err != nil {
		return blocks.Block{}, blocks.AttestationSettlement{}, err
	}
	bh := blocks.BaseHeader{
		PreviousHash:     lastBlock.GetBlockHash(),
		Difficulty:       diff,
		Height:           heightTransaction,
		DelegatedAccount: common.GetDelegatedAccount(),
		OperatorAccount:  myWallet.MainAddress,
		RootMerkleTree:   rootMerkleTrie,
		BodyHash:         bodyHash,
		StateRoot:        stateRoot,
		Encryption1:      encryption1,
		Encryption2:      encryption2,
		Signature:        common.Signature{},
		SignatureMessage: nonceMessage,
	}
	// Never sign a header with a key peers cannot verify: only a registered key
	// of a live scheme. A header cannot carry its pubkey, and a node holding no
	// such key (its scheme replaced or un-paused before it registered) would
	// only produce blocks every peer rejects - and get banned for it.
	signPrimary, ok, serr := SigningSlotChecked(myWallet.MainAddress, common.GetNodeSignPrimary(heightTransaction),
		myWallet.Account1.PublicKey.GetBytes(), myWallet.Account2.PublicKey.GetBytes())
	if serr != nil {
		// This node's registry could not be read: nothing signed this round.
		noteLocalSigningFault(serr)
		return blocks.Block{}, blocks.AttestationSettlement{}, serr
	}
	if !ok {
		return blocks.Block{}, blocks.AttestationSettlement{}, fmt.Errorf("not producing: this node holds no registered key of a live signature scheme")
	}
	sign, _, err := bh.Sign(signPrimary)
	if err != nil {
		return blocks.Block{}, blocks.AttestationSettlement{}, err
	}
	bh.Signature = sign
	bhHash, err := bh.CalcHash()
	if err != nil {
		return blocks.Block{}, blocks.AttestationSettlement{}, err
	}
	bb.BaseHeader = bh
	bb.BlockHeaderHash = bhHash

	bl := blocks.Block{
		BaseBlock:          bb,
		TransactionsHashes: txs,
		BlockHash:          common.Hash{},
	}
	hash, err := bl.CalcBlockHash()
	if err != nil {
		return blocks.Block{}, blocks.AttestationSettlement{}, err
	}
	bl.BlockHash = hash

	return bl, settlement, nil
}

// The classes of CheckOwnCandidate's refusals (blocks.CheckCandidate).
var (
	ErrCandidateTransfers = blocks.ErrCandidateTransfers
	ErrCandidateBody      = blocks.ErrCandidateBody
	ErrCandidateStale     = blocks.ErrCandidateStale
)

// CheckOwnCandidate is the producer's last check of its own candidate before
// broadcasting it: under common.BlockMutex, on lastBlock while it is still
// our stored tip, the code validators run before they change anything
// (blocks.CheckCandidate, fix plan 01 C5) - CheckBaseBlock, then block
// application's prefix up to the transfer check, with the candidate's own
// settlement s. nil means validators applying the block on lastBlock's state
// reach no refusal before its mutating part; an error wrapping
// blocks.ErrLocalStorage is this node's storage; ErrCandidateStale means the
// tip moved. It takes common.BlockMutex itself: never call it holding it.
func CheckOwnCandidate(bl, lastBlock blocks.Block, tree *transactionsPool.MerkleTree, s blocks.AttestationSettlement) error {
	common.BlockMutex.Lock()
	defer common.BlockMutex.Unlock()
	if err := tipIs(lastBlock); err != nil {
		return err
	}
	return blocks.CheckCandidate(bl, lastBlock, tree, s)
}

func GenerateBlockMessage(bl blocks.Block) message.TransactionsMessage {

	bm := message.BaseMessage{
		Head:    []byte("bl"),
		ChainID: common.GetChainID(),
	}
	txm := [2]byte{}
	copy(txm[:], append([]byte("N"), 0))
	atm := message.TransactionsMessage{
		BaseMessage:       bm,
		TransactionsBytes: map[[2]byte][][]byte{},
	}
	atm.TransactionsBytes[txm] = [][]byte{bl.GetBytes()}

	return atm
}

func SendNonce(ip [4]byte, nb []byte) {
	nb = append(ip[:], nb...)
	SendMutexNonce.Lock()
	defer SendMutexNonce.Unlock()
	select {
	case SendChanNonce <- nb:
	default:
		logger.GetLogger().Println("SendNonce: channel full, dropping message")
	}

}

// SendSelfNonce puts nb, addressed to ip, on the self-nonce send channel.
// Unlike nonceService.SendSelf it waits for the channel's lock instead of
// giving up when the nonce loop holds it: a produced block must not be lost
// to a momentary collision with a nonce.
func SendSelfNonce(ip [4]byte, nb []byte) bool {
	nb = append(ip[:], nb...)
	SendMutexSelfNonce.Lock()
	defer SendMutexSelfNonce.Unlock()
	select {
	case SendChanSelfNonce <- nb:
		return true
	default:
		logger.GetLogger().Println("SendSelfNonce: channel full, dropping message")
		return false
	}
}

// BroadcastBlock sends a block this node produced to every peer on the
// nonce topic and to this node itself over the self-nonce link (stage 3B,
// ruling R18). A live block is applied only by the `bl` handler, so the
// producer applies its own block when it comes back on that link - the one
// that carries its own nonces. Before stage 3B the node's own dial on the
// nonce topic brought it back; handshake v2 refuses our own key there. A
// node whose self-nonce link is down neither receives its own nonces nor
// applies its own blocks (it learns them through sync).
func BroadcastBlock(bl blocks.Block) {
	atm := GenerateBlockMessage(bl)
	nb := atm.GetBytes()
	var ip [4]byte
	var peers = tcpip.GetPeersConnected(tcpip.NonceTopic)
	for topicip, _ := range peers {
		copy(ip[:], topicip[2:])
		SendNonce(ip, nb)
	}
	SendSelfNonce(tcpip.MyIPSelfNonce, nb)
}

// randaoForBlock produces this node's RANDAO fields for its block at height on
// top of lastBlock (S4-06): it opens the commitment the chain holds for it, if
// one is due, and makes the commitment its step asks for (blocks.RandaoStepOf). A node that cannot open
// its commitment - its wallet secret changed - cannot produce until the
// commitment lapses; a block without the reveal would be rejected anyway.
func randaoForBlock(w *wallet.Wallet, lastBlock blocks.Block, height int64) (reveal []byte, commit, mix common.Hash, rand int64, err error) {
	n, err := account.IntDelegatedAccountFromAddress(common.GetDelegatedAccount())
	if err != nil || n < 1 || n > 255 {
		return nil, common.Hash{}, common.Hash{}, 0, fmt.Errorf("wrong delegated account for RANDAO")
	}
	return randaoForBlockOf(w, n, lastBlock, height)
}

// ErrRandaoSeedUnavailable: the wallet cannot derive a RANDAO seed now - the
// ChainTag is not set (seeds are per network, stage 2A GENESIS-07) or its
// secret is locked or wiped. The node produces no block meanwhile.
var ErrRandaoSeedUnavailable = errors.New("cannot derive this node's RANDAO seed")

// randaoForBlockOf is randaoForBlock for delegated account n.
func randaoForBlockOf(w *wallet.Wallet, n int, lastBlock blocks.Block, height int64) (reveal []byte, commit, mix common.Hash, rand int64, err error) {
	held, heldAt := account.GetRandCommit(n)
	fail := func(err error) ([]byte, common.Hash, common.Hash, int64, error) {
		return nil, common.Hash{}, common.Hash{}, 0, err
	}
	step := blocks.RandaoStepOf(n, heldAt, height)
	if step.Reveals() {
		seed, serr := w.RandaoSeed(heldAt)
		if serr != nil {
			return fail(fmt.Errorf("%w (reveal of height %d): %w", ErrRandaoSeedUnavailable, heldAt, serr))
		}
		var ok bool
		if reveal, ok = blocks.RandaoSeedBehind(seed, held); !ok {
			return fail(fmt.Errorf(
				"cannot open this node's RANDAO commitment from height %d (wallet secret changed?): "+
					"it can produce again from height %d", heldAt, blocks.RandaoFreeFrom(n, heldAt)))
		}
	}
	switch step {
	case blocks.RandaoWait:
		commit = common.GetHashFromBytes(held[:])
	case blocks.RandaoNext:
		commit = common.GetHashFromBytes(reveal)
	default:
		next, serr := w.RandaoSeed(height)
		if serr != nil {
			return fail(fmt.Errorf("%w (commitment at height %d): %w", ErrRandaoSeedUnavailable, height, serr))
		}
		commit = blocks.RandaoNewCommitment(next, height)
	}
	_, mix, rand = blocks.RandaoFields(lastBlock, height, reveal, nil)
	return reveal, commit, mix, rand, nil
}

// ownSchemeVotes is the pair of scheme configs this producer puts in its
// header. A block changes at most one slot (KEYS-13,
// blocks.checkEncryptionSlotChanges), so the slots are not decided
// independently: the primary's vote is tried first (adopt), and only if it
// changes nothing is the spare's - a pause of the primary wins over a spare
// replacement voted at the same time, and a spare replacement is never valid
// next to any primary change anyway.
//
// A vote installing a scheme this build holds no known answer for (stage 3E
// section 6: the OV variants) is not proposed - its liboqs implementation
// could not be checked on any node - and the other slot's vote is tried.
func ownSchemeVotes(lastBlock blocks.Block, vote1, vote2 []byte, adopt func(vote []byte, primary bool) []byte) (e1, e2 []byte) {
	parent1, parent2 := lastBlock.GetHeader().Encryption1, lastBlock.GetHeader().Encryption2
	vote1 = withoutUncheckedScheme(vote1, parent1, true)
	vote2 = withoutUncheckedScheme(vote2, parent2, false)
	e1 = adopt(vote1, true)
	if !bytes.Equal(e1, parent1) {
		return e1, parent2
	}
	return e1, adopt(vote2, false)
}

// withoutUncheckedScheme is vote, or nothing when vote names a scheme other
// than the parent slot's that has no known answer (oqs.HasKnownAnswer). A
// pause or un-pause of the scheme in force keeps its name and stays; a vote
// that does not decode is left to the refusal in ownSchemeVote.
func withoutUncheckedScheme(vote, parent []byte, primary bool) []byte {
	if len(vote) == 0 {
		return vote
	}
	cfg, err := oqs.FromBytesToEncryptionConfig(vote)
	if err != nil || oqs.HasKnownAnswer(cfg.SigName) {
		return vote
	}
	if was, err := oqs.FromBytesToEncryptionConfig(parent); err == nil && was.SigName == cfg.SigName {
		return vote
	}
	if shouldLogUncheckedSchemeVote() {
		logger.GetLogger().Printf("WARNING: own %s scheme vote for %s not proposed: this build holds no known answer of it, so no node can check its liboqs implementation",
			map[bool]string{true: "primary", false: "secondary"}[primary], cfg.SigName)
	}
	return nil
}

var lastUncheckedSchemeVoteLog atomic.Int64

func shouldLogUncheckedSchemeVote() bool {
	now := time.Now().Unix()
	last := lastUncheckedSchemeVoteLog.Load()
	return now-last >= 60 && lastUncheckedSchemeVoteLog.CompareAndSwap(last, now)
}

// ownSchemeVote is the scheme config this producer puts in its header: its own
// vote if validators would accept it, otherwise the parent's. A refused vote
// used to fall back silently, leaving an operator who voted with no clue why
// nothing changed; the reason is now logged, at most once a minute per slot.
// A refusal this node could not judge - its own storage unreadable
// (blocks.ErrLocalStorage) - is returned as the fault, with the parent's
// config: the caller builds no block on it.
func ownSchemeVote(proofs [][]byte, lastBlock blocks.Block, vote []byte, primary bool, height int64, operator common.Address) ([]byte, error) {
	parent := lastBlock.GetHeader().Encryption1
	if !primary {
		parent = lastBlock.GetHeader().Encryption2
	}
	if len(vote) == 0 {
		return parent, nil
	}
	err := blocks.EncryptionChangeRefusal(proofs, lastBlock, vote, primary, height, operator)
	if err == nil {
		return vote, nil
	}
	if errors.Is(err, blocks.ErrLocalStorage) {
		return parent, err
	}
	if !blocks.IsNoChange(err) && shouldLogVoteRefusal(primary) {
		logger.GetLogger().Printf("own %s scheme vote not adopted at block %d: %v",
			map[bool]string{true: "primary", false: "secondary"}[primary], height, err)
	}
	return parent, nil
}

var lastVoteRefusalLog [2]atomic.Int64

// lastRandaoSeedLog: when a failed RANDAO seed derivation was last logged.
var lastRandaoSeedLog atomic.Int64

func shouldLogRandaoSeedFailure() bool {
	now := time.Now().Unix()
	last := lastRandaoSeedLog.Load()
	return now-last >= 60 && lastRandaoSeedLog.CompareAndSwap(last, now)
}

func shouldLogVoteRefusal(primary bool) bool {
	i := 0
	if !primary {
		i = 1
	}
	now := time.Now().Unix()
	last := lastVoteRefusalLog[i].Load()
	return now-last >= 60 && lastVoteRefusalLog[i].CompareAndSwap(last, now)
}
