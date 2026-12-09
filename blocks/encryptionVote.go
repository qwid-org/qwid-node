package blocks

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Signature-scheme governance, decided from the chain alone (S4-05, S3-06).
//
// A validator's vote travels in every nonce it signs (after the oracle
// values), and those nonces are embedded in the block as OracleProofs. So the
// tally is taken from the block itself - signatures checked in CheckBaseBlock
// (AuthenticateOracleProofs), signers bound to their delegated accounts and
// stake weighed against the parent's staking snapshot in VerifyStakeDependent.
// Every node, live or syncing, reaches the same verdict. The old tally used
// each node's own map of the nonces it happened to receive, and was skipped
// entirely while syncing.
//
// A vote counts while the voter keeps sending it, within the proof freshness
// window (OraclesHeightDistance); a validator silent for that long does not
// vote.

// proofVotes returns the two scheme votes carried by an oracle nonce.
func proofVotes(tx *transactionsDefinition.Transaction) (vote1, vote2 []byte, err error) {
	if len(tx.TxData.OptData) < oracleOptDataMinLen {
		return nil, nil, fmt.Errorf("nonce carries no vote data")
	}
	vote1, rest, err := common.BytesWithLenToBytes(tx.TxData.OptData[oracleOptDataMinLen:])
	if err != nil {
		return nil, nil, err
	}
	vote2, _, err = common.BytesWithLenToBytes(rest)
	if err != nil {
		return nil, nil, err
	}
	return vote1, vote2, nil
}

// tallyEncryptionVotes sums the stake of the proofs voting for exactly want
// in the given slot. A proof without readable vote data simply does not vote.
// counts says whether a proof's vote counts (ProofCounts: pause gate, second
// signature); nil counts every proof.
func tallyEncryptionVotes(proofs [][]byte, primary bool, want []byte, decode verifiedDecoder, stakeOf func(id int) int64, counts func(*transactionsDefinition.Transaction) bool) (int64, error) {
	staked := int64(0)
	seen := map[uint8]bool{}
	for _, pb := range proofs {
		tx, err := decode(pb)
		if err != nil {
			return 0, err
		}
		id, _, err := extractOracleSubmission(tx)
		if err != nil {
			return 0, err
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		if counts != nil && !counts(tx) {
			continue
		}
		v1, v2, err := proofVotes(tx)
		if err != nil {
			continue
		}
		v := v1
		if !primary {
			v = v2
		}
		if len(v) > 0 && bytes.Equal(v, want) {
			staked += stakeOf(int(id))
		}
	}
	return staked, nil
}

// voteThresholdMet: pausing the live scheme needs a third of the stake, every
// other change - replacing a scheme, un-pausing one - two thirds.
func voteThresholdMet(parent, next oqs.ConfigEnc, staked, total int64) bool {
	if staked <= 0 || total <= 0 {
		return false
	}
	if next.SigName == parent.SigName && next.IsPaused && !parent.IsPaused {
		return staked*3 >= total
	}
	return staked*3 >= total*2
}

// parentSlotConfig is the parent's config of one slot, with the secondary's
// pause flag derived from the primary's exactly as GetSigNames does.
func parentSlotConfig(parent Block, primary bool) (oqs.ConfigEnc, error) {
	h := parent.GetHeader()
	if primary {
		return FromBytesToEncryptionConfig(h.Encryption1, true)
	}
	cfg, err := FromBytesToEncryptionConfig(h.Encryption2, false)
	if err != nil {
		return cfg, err
	}
	_, _, _, paused2, err := parent.GetSigNames()
	cfg.IsPaused = paused2
	return cfg, err
}

// errAliasedEncryption: a header slot whose bytes differ from the parent's but
// decode to the same config (GOV-01, audit 2026-12-04).
var errAliasedEncryption = errors.New("encryption config differs from the parent's in its bytes but not in its value")

// errVariableLengthScheme: a replacement by a scheme outside
// oqs.FixedLengthSignatureSchemes (stage 3E section 5). Such a scheme has no
// exact signature length, so its signatures would have more than one encoding;
// only fixed-length schemes are ever in force.
var errVariableLengthScheme = errors.New("not a fixed-length signature scheme")

// errPrimaryHandshakeBound: a primary replacement by a scheme whose public
// key, or key and signature, do not fit one P2P handshake frame (stage 3E
// section 8a): every honest pair of nodes would refuse each other's
// handshake.
var errExcludedScheme = errors.New("excluded from protocol roster")

var errPrimaryHandshakeBound = errors.New("does not fit the P2P handshake as the primary scheme")

// errUsedKeyLength: a replacement by a scheme whose public-key length is the
// replaced scheme's, the other slot's or that of a scheme the chain retired
// (stage 3E section 8b, E3). A key's slot and scheme are told by its length
// (common.PubKeyInSlots), so a length in use, or once in use, would let a key
// of one scheme pass for a key of another.
var errUsedKeyLength = errors.New("public-key length already used on this chain")

// ErrSpareReplacementSpaced: a replacement of the spare within
// SchemeChangeSpacingBlocks after the previous scheme change of any slot
// (stage 3E section 7, KEYS-10).
var ErrSpareReplacementSpaced = errors.New("spare replacement too soon after the previous scheme change")

// NonceSignatureBudgetRefusal checks the framed size of a dual-signed
// nonce including two nonempty votes, against the oracle proof section.
func NonceSignatureBudgetRefusal(first, second int) error {
	tx := transactionsDefinition.Transaction{}
	tx.TxData.OptData = make([]byte, oracleOptDataMinLen+3*4+2*oqs.EncryptionConfigBytes())
	size := int64(4 + len(tx.GetBytes()) + first + second + 2)
	if 4+int64(MaxOracleProofs)*size > int64(common.MaxOracleProofBudgetBytes) {
		return fmt.Errorf("signed nonce of %d framed bytes exceeds the per-block evidence budget at full participation", size)
	}
	return nil
}

// PrimaryHandshakeBoundRefusal applies the two handshake bounds to a primary
// scheme of public-key length pub and signature length sig: the one rule for
// a voted primary (checkEncryptionChangeShape) and the genesis default
// (genesis.genesisSchemesRefusal, ruling R10).
func PrimaryHandshakeBoundRefusal(name string, pub, sig int) error {
	if pub > common.MaxPrimaryPubKeyHandshakeBytes {
		return fmt.Errorf("scheme %q: %w: a public key of %d bytes, at most %d",
			name, errPrimaryHandshakeBound, pub, common.MaxPrimaryPubKeyHandshakeBytes)
	}
	if pub+sig > common.MaxPrimarySchemeHandshakeBytes {
		return fmt.Errorf("scheme %q: %w: a public key and signature of %d bytes, at most %d",
			name, errPrimaryHandshakeBound, pub+sig, common.MaxPrimarySchemeHandshakeBytes)
	}
	return nil
}

// usedKeyLengthRefusal refuses next when its public-key length equals the
// replaced scheme's (cur), the other slot's or that of any scheme retired as
// of block asOf. A scheme unknown to liboqs is refused all the same: its
// length cannot be told apart (every retired name passed VerifyEncConfig,
// so this build knows it). A failed read of the retired schemes is a local
// fault (the StorageError panic).
func usedKeyLengthRefusal(next, cur, other string, asOf int64) error {
	refuse := func(role, name string) error {
		return fmt.Errorf("replacement scheme %q: %w: it has the public-key length of %s %q", next, errUsedKeyLength, role, name)
	}
	if sameKeyLength(next, cur) {
		return refuse("the replaced scheme", cur)
	}
	if sameKeyLength(next, other) {
		return refuse("the other slot's scheme", other)
	}
	retired, err := pubkeys.RetiredSchemeNamesAsOf(asOf)
	transactionsDefinition.RaiseRegistryFault(err)
	if err != nil {
		return err
	}
	for _, name := range retired {
		if sameKeyLength(next, name) {
			return refuse("the retired scheme", name)
		}
	}
	return nil
}

// spareReplacementSpacingRefusal refuses a spare replacement at height h
// within SchemeChangeSpacingBlocks after the latest scheme change of any
// slot up to the parent (pubkeys.LastSchemeChangeAsOf(h-1); none, 0, spaces
// nothing). A failed read of the PC record is a local fault.
func spareReplacementSpacingRefusal(h int64) error {
	c, err := pubkeys.LastSchemeChangeAsOf(h - 1)
	transactionsDefinition.RaiseRegistryFault(err)
	if err != nil {
		return err
	}
	if c > 0 && h-c < common.SchemeChangeSpacingBlocks {
		return fmt.Errorf("%w: the last change was at block %d, a spare replacement is possible from block %d",
			ErrSpareReplacementSpaced, c, c+common.SchemeChangeSpacingBlocks)
	}
	return nil
}

// checkEncryptionChangeShape validates one header slot of the block at
// height against the parent's config and reports whether it proposes a
// change. Nothing here reads the node's own config or sync mode; the key
// registry's scheme records (PS, PC) are read as of the parent, a failed
// read being a local fault (the StorageError panic, under GuardLocalFault or
// block application's recover).
//
// A slot either repeats the parent's bytes exactly or changes the decoded
// config. Bytes that differ but decode to the same config (another non-zero
// pause byte; for the secondary slot, whose pause state is derived from the
// primary's, any pause byte) are refused: they needed no vote here, yet
// ProcessBlockEncryption compares raw bytes and took them for a scheme change
// - flushing every node's pool and resetting every operator's standing scheme
// vote, so one producer could suppress scheme governance (GOV-01).
func checkEncryptionChangeShape(newBytes []byte, parent Block, primary bool, height int64) (bool, error) {
	parentBytes := parent.GetHeader().Encryption1
	if !primary {
		parentBytes = parent.GetHeader().Encryption2
	}
	if bytes.Equal(newBytes, parentBytes) {
		return false, nil
	}
	next, err := oqs.FromBytesToEncryptionConfig(newBytes)
	if err != nil {
		return false, err
	}
	if !oqs.VerifyEncConfig(next) {
		return false, fmt.Errorf("encryption config %q does not match the scheme", next.SigName)
	}
	cur, err := parentSlotConfig(parent, primary)
	if err != nil {
		return false, err
	}
	if next.SigName == cur.SigName && next.IsPaused == cur.IsPaused {
		if len(parentBytes) == 0 {
			// An empty parent slot means "unchanged" (FromBytesToEncryptionConfig):
			// there are no parent bytes to alias. Headers are never empty
			// (CheckBaseBlock), so this is only a parent without the field.
			return false, nil
		}
		return false, fmt.Errorf("%w (%q)", errAliasedEncryption, next.SigName)
	}
	other, err := parentSlotConfig(parent, !primary)
	if err != nil {
		return false, err
	}
	if next.SigName == other.SigName {
		return false, fmt.Errorf("both slots cannot hold %q", next.SigName)
	}
	if next.SigName != cur.SigName {
		// Only a fixed-length scheme is voted in (stage 3E section 5),
		// whatever else the replacement is: judged first, so the refusal is
		// the same at every site.
		if !oqs.IsFixedLengthSignatureScheme(next.SigName) {
			return false, fmt.Errorf("replacement scheme %q: %w", next.SigName, errVariableLengthScheme)
		}
		if common.ConsensusRules == common.ConsensusRulesV2 {
			if err := NonceSignatureBudgetRefusal(next.SignatureLength, other.SignatureLength); err != nil {
				return false, err
			}
		}
		// Only slot 1 travels in the P2P handshake (stage 3E section 8a).
		if primary {
			pub, perr := oqs.PubKeyLength(next.SigName)
			sig, serr := oqs.SignatureLengthOf(next.SigName)
			if perr != nil || serr != nil {
				return false, fmt.Errorf("replacement scheme %q: unknown lengths: %v %v", next.SigName, perr, serr)
			}
			if err := PrimaryHandshakeBoundRefusal(next.SigName, pub, sig); err != nil {
				return false, fmt.Errorf("replacement %w", err)
			}
		}
		// A key's slot is told by its length (common.PubKeyInSlots, GOV-04):
		// a scheme of the other slot's key length would leave one slot's keys
		// unregistrable - a rule from genesis, which refuses such defaults.
		// The replaced scheme's and every retired scheme's length are refused
		// too (stage 3E section 8b): a key of the old scheme would pass for
		// one of the new (A -> B -> A' included).
		if err := usedKeyLengthRefusal(next.SigName, cur.SigName, other.SigName, height-1); err != nil {
			return false, err
		}
		if oqs.IsFixedLengthSignatureScheme(next.SigName) && !oqs.ProtocolSchemeAllowed(next.SigName) {
			return false, fmt.Errorf("replacement %s: %w", next.SigName, errExcludedScheme)
		}
		if !cur.IsPaused {
			return false, fmt.Errorf("pause %q before replacing it with %q", cur.SigName, next.SigName)
		}
		if !next.IsPaused {
			return false, fmt.Errorf("replacement scheme %q has to start paused", next.SigName)
		}
		// Only a replacement of the spare is spaced (stage 3E section 7).
		if !primary {
			if err := spareReplacementSpacingRefusal(height); err != nil {
				return false, err
			}
		}
	}
	return true, nil
}

func encryptionChangeAuthorised(proofs [][]byte, parent Block, want []byte, primary bool, height int64, total int64, decode verifiedDecoder, stakeOf func(id int) int64, counts func(*transactionsDefinition.Transaction) bool) error {
	next, err := oqs.FromBytesToEncryptionConfig(want)
	if err != nil {
		return err
	}
	cur, err := parentSlotConfig(parent, primary)
	if err != nil {
		return err
	}
	staked, err := tallyEncryptionVotes(proofs, primary, want, decode, stakeOf, counts)
	if err != nil {
		return err
	}
	if !voteThresholdMet(cur, next, staked, total) {
		return fmt.Errorf("not enough stake votes for %q (paused=%v) at height %d: %d of %d",
			next.SigName, next.IsPaused, height, staked, total)
	}
	return nil
}

// decodeProof decodes an embedded oracle proof without re-checking its
// signature; callers run after AuthenticateOracleProofs has done that.
func decodeProof(pb []byte) (*transactionsDefinition.Transaction, error) {
	var tx transactionsDefinition.Transaction
	decoded, rest, err := tx.GetFromBytes(pb)
	if err != nil {
		return nil, fmt.Errorf("cannot decode oracle proof: %w", err)
	}
	if len(rest) != 0 {
		return nil, fmt.Errorf("oracle proof has %d trailing bytes", len(rest))
	}
	return &decoded, nil
}

// isUnpause reports whether next makes this slot's paused scheme active.
func isUnpause(cur, next oqs.ConfigEnc) bool {
	return next.SigName == cur.SigName && cur.IsPaused && !next.IsPaused
}

// isSpareReplacement reports whether next replaces the scheme of the spare
// slot.
func isSpareReplacement(cur, next oqs.ConfigEnc, primary bool) bool {
	return !primary && next.SigName != cur.SigName
}

// checkEncryptionSlotChanges validates both header slots against the parent
// (checkEncryptionChangeShape) and reports which change, in slot order. A
// block changes at most one slot (KEYS-13): today's shape rules judge each
// slot against the parent alone, so a block could pause the live primary
// (one third of the stake) and replace the spare (two thirds) at once - the
// new spare then the only live scheme, and nobody holding a key of it. And a
// spare replacement is valid only while the primary is live, in the parent
// and in the block itself.
func checkEncryptionSlotChanges(newBlock, lastBlock Block) ([2]bool, error) {
	var changed [2]bool
	for i, primary := range []bool{true, false} {
		slot := newBlock.GetHeader().Encryption1
		if !primary {
			slot = newBlock.GetHeader().Encryption2
		}
		c, err := checkEncryptionChangeShape(slot, lastBlock, primary, newBlock.GetHeader().Height)
		if err != nil {
			return changed, fmt.Errorf("encryption %d: %w", i+1, err)
		}
		changed[i] = c
	}
	if changed[0] && changed[1] {
		return changed, fmt.Errorf("a block changes at most one signature-scheme slot: this one changes both")
	}
	if changed[1] {
		cur, err := parentSlotConfig(lastBlock, false)
		if err != nil {
			return changed, err
		}
		next, err := oqs.FromBytesToEncryptionConfig(newBlock.GetHeader().Encryption2)
		if err != nil {
			return changed, err
		}
		primary, err := parentSlotConfig(lastBlock, true)
		if err != nil {
			return changed, err
		}
		// Unreachable behind checkEncryptionChangeShape, which already
		// refuses replacing a live spare (the spare is live exactly while the
		// primary is paused); kept so the rule stands on its own here.
		if isSpareReplacement(cur, next, false) && primary.IsPaused {
			return changed, fmt.Errorf("the spare %q can be replaced only while the primary %q is live", cur.SigName, primary.SigName)
		}
	}
	return changed, nil
}

// checkSpareReplacementKeyQuorum: replacing the spare breaks slot 2
// (KEYS-13), voiding every key vouched for by a spare signature within a
// maturity period - which is how a new primary key arrives after a primary
// replacement (it starts paused; the spare vouches for it). If the operators
// holding most of the stake sign with such keys, nobody can sign the next
// blocks and no transaction can repair it: the chain halts. So a spare
// replacement needs two thirds of the stake to sit with operators holding a
// key of the live primary, in force as of the parent, that a slot-2 break at
// this block does not void (hasSurvivingKey). Until then the vote is refused:
// governance waits until the re-keyed validators' keys are a maturity period
// old or registered again through a path that is not voidable.
func checkSpareReplacementKeyQuorum(want []byte, parent Block, primary bool, total int64,
	stakeAndOperator func(id int) (int64, common.Address),
	hasSurvivingKey func(op common.Address, primary bool, keyLen int) bool) error {
	next, err := oqs.FromBytesToEncryptionConfig(want)
	if err != nil {
		return err
	}
	cur, err := parentSlotConfig(parent, primary)
	if err != nil {
		return err
	}
	if !isSpareReplacement(cur, next, primary) {
		return nil
	}
	live, err := parentSlotConfig(parent, true)
	if err != nil {
		return err
	}
	if total <= 0 {
		return fmt.Errorf("refusing to replace the spare %q: nothing is staked", cur.SigName)
	}
	withKeys := int64(0)
	for id := 1; id < 256; id++ {
		staked, op := stakeAndOperator(id)
		if staked > 0 && hasSurvivingKey(op, true, live.PubKeyLength) {
			withKeys += staked
		}
	}
	if withKeys*3 < total*2 {
		return fmt.Errorf("refusing to replace the spare %q: operators holding only %d of %d staked hold a key of the live primary %q that the replacement does not void, two thirds are needed - "+
			"a primary key registered with a spare signature within the last %d blocks is voided by it; wait until such keys are that old",
			cur.SigName, withKeys, total, live.SigName, common.RecoveryCommitMaturityBlocks)
	}
	return nil
}

// operatorHasKeySurvivingSpareBreak answers, from the registry as of the
// parent, whether an operator holds a key a slot-2 break at breakHeight does
// not void.
func operatorHasKeySurvivingSpareBreak(asOf, breakHeight int64) func(common.Address, bool, int) bool {
	return func(op common.Address, primary bool, keyLen int) bool {
		has, err := pubkeys.HasKeySurvivingBreakAt(op, primary, keyLen, asOf, breakHeight, pubkeys.Slot2)
		// A failed read decides no quorum: a local fault (AUD5-3A-2).
		transactionsDefinition.RaiseRegistryFault(err)
		return err == nil && has
	}
}

// checkSchemeChangeKeyQuorums runs the stake quorums of a scheme change: an
// un-pause (checkUnpauseKeyQuorum) and a spare replacement
// (checkSpareReplacementKeyQuorum), against view, the parent's staking state
// for the changing block's height.
func checkSchemeChangeKeyQuorums(want []byte, parent Block, primary bool, view *account.DelegatedView) error {
	total := view.EligibleStake()
	parentHeight := parent.GetHeader().Height
	if err := checkUnpauseKeyQuorum(want, parent, primary, total,
		stakeAndOperatorOfDelegated(view), operatorHasKeyAsOf(parentHeight)); err != nil {
		return err
	}
	return checkSpareReplacementKeyQuorum(want, parent, primary, total,
		stakeAndOperatorOfDelegated(view), operatorHasKeySurvivingSpareBreak(parentHeight, view.Height()))
}

// checkUnpauseKeyQuorum: un-pausing a scheme makes it the one every following
// block and transaction must be signed with, and pauses the other. If the
// operators holding most of the stake have no key of it yet, nobody can sign
// the next blocks - and, the other scheme now being paused, nobody can
// register those keys either: the chain halts for good. So an un-pause needs
// two thirds of the stake to sit with operators that registered a key of the
// scheme by the parent block - the same share that must vote for it.
func checkUnpauseKeyQuorum(want []byte, parent Block, primary bool, total int64,
	stakeAndOperator func(id int) (int64, common.Address),
	hasKey func(op common.Address, primary bool, keyLen int) bool) error {
	next, err := oqs.FromBytesToEncryptionConfig(want)
	if err != nil {
		return err
	}
	cur, err := parentSlotConfig(parent, primary)
	if err != nil {
		return err
	}
	if !isUnpause(cur, next) {
		return nil
	}
	if total <= 0 {
		return fmt.Errorf("refusing to un-pause %q: nothing is staked", next.SigName)
	}
	withKeys := int64(0)
	for id := 1; id < 256; id++ {
		staked, op := stakeAndOperator(id)
		if staked > 0 && hasKey(op, primary, next.PubKeyLength) {
			withKeys += staked
		}
	}
	if withKeys*3 < total*2 {
		return fmt.Errorf("refusing to un-pause %q: operators holding only %d of %d staked have registered a key of it, two thirds are needed - register the keys first, then un-pause",
			next.SigName, withKeys, total)
	}
	return nil
}

// stakeAndOperatorOfDelegated counts only delegated accounts that can vote in
// the view's block, like the total it is weighed against
// (GetStakedInEligibleDelegatedAccounts), each with its operator for that
// block (account.OperatorAt, stage 2C): the whole account's stake, even when
// the operator itself holds none. An account without an operator cannot vote
// and counts 0.
func stakeAndOperatorOfDelegated(view *account.DelegatedView) func(id int) (int64, common.Address) {
	return func(id int) (int64, common.Address) {
		if !view.IsEligible(id) {
			return 0, common.Address{}
		}
		return view.Total(id), view.Operator(id)
	}
}

// operatorHasKeyAsOf answers from the key registry as of the parent block, so
// every node judges an un-pause alike whatever it has applied since.
func operatorHasKeyAsOf(asOf int64) func(common.Address, bool, int) bool {
	return func(op common.Address, primary bool, keyLen int) bool {
		_, err := pubkeys.LoadPubKeyWithPrimaryOfLengthAsOf(op, primary, keyLen, asOf)
		// A failed read decides no quorum: a local fault (AUD5-3A-2).
		transactionsDefinition.RaiseRegistryFault(err)
		return err == nil
	}
}

// stakeOfDelegated weighs a vote by the whole stake of its delegated account
// in view (StakedInDelegatedAccount; a vote names an id in 1..255).
func stakeOfDelegated(view *account.DelegatedView) func(id int) int64 {
	return view.Total
}

// VerifyEncryptionVotes rejects a block whose header changes a signature
// scheme without enough stake voting for it in the block's own proofs. It
// must run against the parent's staking snapshot (VerifyStakeDependent).
func VerifyEncryptionVotes(newBlock, lastBlock Block) error {
	return verifyEncryptionVotesOn(account.LiveView(newBlock.GetHeader().Height), newBlock, lastBlock)
}

// verifyEncryptionVotesOn is VerifyEncryptionVotes on view, the parent's
// staking state for newBlock's height.
func verifyEncryptionVotesOn(view *account.DelegatedView, newBlock, lastBlock Block) error {
	changed, err := checkEncryptionSlotChanges(newBlock, lastBlock)
	if err != nil {
		return err
	}
	for i, primary := range []bool{true, false} {
		if !changed[i] {
			continue
		}
		want := newBlock.GetHeader().Encryption1
		if !primary {
			want = newBlock.GetHeader().Encryption2
		}
		// The producer's own key (pause, un-pause, spare replacement), here
		// against the registry after the parent's registrations and breaks.
		// CheckBaseBlock runs it too, but only as a precheck: in batched sync
		// it sees the registry from before the batch, without the breaks of
		// the batch's earlier blocks (CLAUDE.md, H1).
		if err := checkPauseLeavesRegisteredKey(newBlock, lastBlock, want, primary); err != nil {
			return err
		}
		if err := encryptionChangeAuthorised(newBlock.BaseBlock.OracleProofs, lastBlock, want, primary,
			newBlock.GetHeader().Height, view.EligibleStake(), decodeProof, stakeOfDelegated(view),
			func(tx *transactionsDefinition.Transaction) bool { return ProofCounts(tx, lastBlock) }); err != nil {
			return err
		}
		if err := checkSchemeChangeKeyQuorums(want, lastBlock, primary, view); err != nil {
			return err
		}
	}
	return nil
}

// EncryptionChangeAuthorised lets a producer check its own vote before
// putting it in a header, so it never builds a block validators must reject.
func EncryptionChangeAuthorised(proofs [][]byte, lastBlock Block, want []byte, primary bool, height int64, operator common.Address) bool {
	return EncryptionChangeRefusal(proofs, lastBlock, want, primary, height, operator) == nil
}

// errNoChange marks a vote equal to the parent's config: nothing to authorise.
var errNoChange = fmt.Errorf("no change from the parent's config")

// EncryptionChangeRefusal says why a producer may not put want into its
// header, or nil if it may. It runs every rule validators apply to a scheme
// change to one slot - shape, votes, the un-pause and spare-replacement stake
// quorums and the producer's own key (operator) - and the staking state must
// be the parent's. That a block changes at most one slot
// (checkEncryptionSlotChanges) is the caller's to keep: it adopts at most one
// change (services.ownSchemeVotes).
//
// A failed read of the key registry is returned wrapped in ErrLocalStorage
// (AUD5-3A-2): the producer proposes no change on it.
func EncryptionChangeRefusal(proofs [][]byte, lastBlock Block, want []byte, primary bool, height int64, operator common.Address) (refusal error) {
	if err := GuardLocalFault(func() {
		refusal = encryptionChangeRefusal(proofs, lastBlock, want, primary, height, operator)
	}); err != nil {
		return err
	}
	return refusal
}

func encryptionChangeRefusal(proofs [][]byte, lastBlock Block, want []byte, primary bool, height int64, operator common.Address) error {
	changed, err := checkEncryptionChangeShape(want, lastBlock, primary, height)
	if errors.Is(err, errAliasedEncryption) {
		// The producer's vote is the parent's config in other bytes: nothing
		// to change, and the header must keep the parent's bytes.
		return errNoChange
	}
	if err != nil {
		return err
	}
	if !changed {
		return errNoChange
	}
	asBuilt := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: height, OperatorAccount: operator}}}
	if err := checkPauseLeavesRegisteredKey(asBuilt, lastBlock, want, primary); err != nil {
		return err
	}
	view := account.LiveView(height)
	if err := encryptionChangeAuthorised(proofs, lastBlock, want, primary, height,
		view.EligibleStake(), decodeProof, stakeOfDelegated(view),
		func(tx *transactionsDefinition.Transaction) bool { return ProofCounts(tx, lastBlock) }); err != nil {
		return err
	}
	return checkSchemeChangeKeyQuorums(want, lastBlock, primary, view)
}

// IsNoChange reports whether a refusal only means the vote equals the parent.
func IsNoChange(err error) bool { return err == errNoChange }

// sameKeyLength reports whether schemes a and b have one public-key length,
// or either is unknown to liboqs (refused all the same: its length cannot be
// told apart).
func sameKeyLength(a, b string) bool {
	la, errA := oqs.PubKeyLength(a)
	lb, errB := oqs.PubKeyLength(b)
	return errA != nil || errB != nil || la == lb
}
