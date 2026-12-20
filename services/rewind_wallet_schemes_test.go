package services

import (
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/stretchr/testify/require"
)

// TestRewindMakesWalletFollowTargetSchemes: a rewind installs its target
// block's schemes and must make the active wallet sign under them too (report
// audit/2026-12-20/fork-vote.md: after a reorg undid a spare replacement the
// wallet kept the abandoned branch's key, and its nonces did not count until
// the node was restarted).
func TestRewindMakesWalletFollowTargetSchemes(t *testing.T) {
	const h = int64(10)
	logger.InitLogger()
	withTempDB(t)
	blocks.InitStateDB()
	storeChainWithBalances(t, h, 0, 1_000_000, nil)
	savedHeight, savedSyncing := common.GetHeight(), common.IsSyncing.Load()
	t.Cleanup(func() {
		common.SetHeight(savedHeight)
		common.IsSyncing.Store(savedSyncing)
	})
	enc1, enc2, err := blocks.EncryptionConfigsOfBlock(h - 1)
	require.NoError(t, err)

	var got [][2]string
	saved := followWalletSchemes
	followWalletSchemes = func(sigName, sigName2 string) error {
		got = append(got, [2]string{sigName, sigName2})
		return nil
	}
	t.Cleanup(func() { followWalletSchemes = saved })

	common.SetHeight(h)
	common.BlockMutex.Lock()
	outcome := resetAccountsAndBlocksSyncLocked(h-1, nil)
	common.BlockMutex.Unlock()
	require.Equal(t, resetDone, outcome)
	require.Equal(t, [][2]string{{enc1.SigName, enc2.SigName}}, got,
		"the rewind did not make the wallet follow its target's schemes")
}
