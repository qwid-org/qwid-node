package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/stretchr/testify/require"
)

// AUD5-3A-4: a local fault while the header signature is checked - before
// the mutation mark - is a local fault that applied nothing: the reset
// that follows may be refused without stopping the node.
func TestLocalFaultAtHeaderCheckAppliedNothing(t *testing.T) {
	c := newFaultChain(t)
	h := c.parent.GetHeader().Height
	bl := realBlock(t, c.op, h+1, c.parent, nil, seedOf(1))
	for _, p := range registryFaultPrefixes {
		if p == common.RetiredSchemesDBPrefix {
			continue // the header check reads no PS record
		}
		tree, err := CheckBaseBlock(bl, c.parent, true)
		require.NoError(t, err)
		forgetKeys(c.op, c.x)
		stop := failReadsFor(t, p)
		applied := bl
		err = CheckBlockAndTransferFunds(&applied, c.parent, tree, true)
		stop()
		tree.Destroy()
		require.ErrorIs(t, err, ErrLocalStorage, "fault on %s", p[:])
		require.ErrorIs(t, err, ErrNothingApplied, "fault on %s", p[:])
		require.False(t, StateChanged(err), "fault on %s", p[:])
	}
}
