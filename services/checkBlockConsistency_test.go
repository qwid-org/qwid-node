package services

import (
	"fmt"

	"github.com/qwid-org/qwid-node/blocks"
)

// checkBlockConsistency is checkBlockConsistencyWith on a fresh journal
// walk, for tests that judge one height.
func checkBlockConsistency(height int64) error {
	targets, err := blocks.NewStateRewindTargets()
	if err != nil {
		return fmt.Errorf("cannot read the EVM undo journal: %w", err)
	}
	return checkBlockConsistencyWith(height, targets)
}
