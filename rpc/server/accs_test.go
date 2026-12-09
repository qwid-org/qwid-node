package serverrpc

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/stretchr/testify/assert"
)

// TestHandleACCSRoundTrip verifies that handleACCS finds a stake in a delegated
// account outside the old 1..4 range (here id 5) and encodes it in a form the UI
// clients decode using the shared position decoder.
func TestHandleACCSRoundTrip(t *testing.T) {
	account.ResetStakingForTest()

	var addr [common.AddressLength]byte
	addr[0] = 0xDA

	account.SetStakingEntryForTest(5, account.StakingEntry{
		Stake:   common.MinStakingForNode,
		Rewards: 0,

		Staker: addr,
	})

	var reply []byte
	handleACCS(addr[:], &reply)

	positions, err := account.DecodePositions(reply)
	if !assert.NoError(t, err) || !assert.Len(t, positions, 1) {
		return
	}
	assert.Equal(t, 5, positions[0].ID)
	assert.Equal(t, common.MinStakingForNode, positions[0].Entry.Stake)
}
