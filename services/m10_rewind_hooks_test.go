package services

import (
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/oracles"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// AUD-M10: the rewind forgets the abandoned branch's attestations and calls
// the registered rewind hooks (the nonce service's replay records) with its
// target.
func TestM10RewindDropsAttestationsAndCallsTheHooks(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	withTempDB(t)
	blocks.InitStateDB()
	storeSnapshotsUpTo(t, 10)
	savedHeight := common.GetHeight()
	defer common.SetHeight(savedHeight)

	rewindHooksMu.Lock()
	savedHooks := rewindHooks
	rewindHooks = nil
	rewindHooksMu.Unlock()
	t.Cleanup(func() {
		rewindHooksMu.Lock()
		rewindHooks = savedHooks
		rewindHooksMu.Unlock()
	})
	var got []int64
	RegisterRewindHook(func(h int64) { got = append(got, h) })
	oracles.DropAttestationsAbove(0)
	defer oracles.DropAttestationsAbove(0)
	require.NoError(t, oracles.SaveAttestation(common.GetDelegatedAccountAddress(5), 13, []byte{5, 13}))
	require.NoError(t, oracles.SaveAttestation(common.GetDelegatedAccountAddress(6), 11, []byte{6, 11}))

	common.SetHeight(12)
	ResetAccountsAndBlocksSync(10)

	assert.Equal(t, []int64{10}, got, "the rewind hooks were not called with the target")
	assert.Empty(t, oracles.GenerateAttestations(13), "an abandoned-branch attestation survived the rewind")
	assert.Len(t, oracles.GenerateAttestations(11), 1, "the attestation on the kept tip was dropped")
}
