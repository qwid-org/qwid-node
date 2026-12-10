package blocks

import (
	"errors"
	"fmt"
	"slices"

	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// The classes of CheckCandidate's refusals (fix plan 01 C4/C5). An error
// wrapping ErrLocalStorage is this node's storage and none of these.
var (
	// ErrCandidateTransfers: CheckBlockTransfers refused the candidate; a
	// *TxRefusal in the chain names the transactions it refused.
	ErrCandidateTransfers = errors.New("candidate transfers refused")
	// ErrCandidateBody: a check before the transfers refused it - the
	// header, the embedded proofs or attestations, the lottery, the
	// producer.
	ErrCandidateBody = errors.New("candidate refused before its transfers")
	// ErrCandidateStale: the candidate was built on a state that is no
	// longer ours (the tip moved, a difficulty anchor left our chain, the
	// settlement application binds is not the one it was built with).
	ErrCandidateStale = errors.New("candidate built on a stale state")
)

// CheckCandidate judges the producer's own candidate bl, built on our tip
// lastBlock with settlement s, by the code a validator runs before it changes
// anything (fix plan 01 C5): CheckBaseBlock - the live bl handler's
// precheck - then judgeBeforeApply, block application's prefix, and the
// settlement application binds must be s. nil means a validator on this
// state gives no refusal up to the block's mutating part. The caller holds
// common.BlockMutex with lastBlock our stored tip. tree is the candidate's
// transaction tree; the one CheckBaseBlock builds is destroyed.
func CheckCandidate(bl, lastBlock Block, tree *transactionsPool.MerkleTree, s AttestationSettlement) (err error) {
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		if se, ok := storageErrorOf(r); ok {
			err = fmt.Errorf("%w: checking the own candidate at height %d: %v", ErrLocalStorage, bl.GetHeader().Height, se.Err)
			return
		}
		// Not a verdict on the candidate, and never a block: the caller
		// sends nothing.
		logger.GetLogger().Printf("PANIC checking the own candidate at height %d: %v", bl.GetHeader().Height, r)
		err = fmt.Errorf("panic checking the own candidate at height %d: %v", bl.GetHeader().Height, r)
	}()
	built, err := CheckBaseBlock(bl, lastBlock, true)
	if built != nil {
		built.Destroy()
	}
	switch {
	case err == nil:
	case errors.Is(err, ErrLocalStorage):
		return err
	case errors.Is(err, ErrAnchorUnavailable):
		return fmt.Errorf("%w: %w", ErrCandidateStale, err)
	default:
		return fmt.Errorf("%w: %w", ErrCandidateBody, err)
	}
	var mutating bool
	var ph applyPhases
	bound, _, _, err := judgeBeforeApply(&bl, lastBlock, tree, &mutating, &ph)
	var te transfersError
	switch {
	case err == nil:
	case errors.Is(err, ErrLocalStorage):
		return err
	case errors.As(err, &te):
		return fmt.Errorf("%w: %w", ErrCandidateTransfers, te.err)
	default:
		return fmt.Errorf("%w: %w", ErrCandidateBody, err)
	}
	if bound.Q != s.Q || bound.Minted != s.Minted || !slices.Equal(bound.Payees, s.Payees) {
		return fmt.Errorf("%w: application settles %+v, the candidate was built with %+v", ErrCandidateStale, bound, s)
	}
	return nil
}
