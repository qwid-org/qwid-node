package services

import (
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/stretchr/testify/require"
)

// schemeBytes is the header config of scheme name.
func schemeBytes(t *testing.T, name string, paused bool) []byte {
	t.Helper()
	c, err := oqs.GenerateEncConfig(name)
	if err != nil {
		t.Skipf("liboqs has no %s: %v", name, err)
	}
	b, err := oqs.GenerateBytesFromParams(name, c.PubKeyLength, c.PrivateKeyLength, c.SignatureLength, paused)
	require.NoError(t, err)
	return b
}

// spareSpacedAt reports whether a producer would be refused a spare
// replacement at height h for its spacing (stage 3E section 7) - the
// shape rule the precheck and the binding check share.
func spareSpacedAt(t *testing.T, h int64) bool {
	t.Helper()
	parent := blocks.Block{BaseBlock: blocks.BaseBlock{BaseHeader: blocks.BaseHeader{
		Height:      h - 1,
		Encryption1: schemeBytes(t, common.SigName(), false),
		Encryption2: schemeBytes(t, common.SigName2(), false),
	}}}
	want := schemeBytes(t, "Falcon-padded-1024", true)
	err := blocks.EncryptionChangeRefusal(nil, parent, want, false, h, common.Address{})
	require.Error(t, err, "the fixture has no votes: some refusal is expected")
	require.False(t, errors.Is(err, blocks.ErrLocalStorage), "local fault: %v", err)
	return errors.Is(err, blocks.ErrSpareReplacementSpaced)
}

// TestRewindAcrossSpareReplacementRestoresSpacing (Review Focus 5): a spare
// replacement applied at h records PC+h, which spaces the next one; a rewind
// to h-1 (resetAccountsAndBlocksSyncLocked) cuts it with the block, so the
// branch that replaces h is judged by the changes that stay - the earlier
// change where there is one, nothing where there is none.
func TestRewindAcrossSpareReplacementRestoresSpacing(t *testing.T) {
	if common.SigName() == "Falcon-padded-1024" || common.SigName2() == "Falcon-padded-1024" {
		t.Skip("the test network already runs Falcon-padded-1024")
	}
	const h = int64(10)
	for _, c := range []struct {
		name    string
		earlier int64 // 0: no earlier change
	}{{"no earlier change", 0}, {"an un-pause earlier", 2}} {
		t.Run(c.name, func(t *testing.T) {
			logger.InitLogger()
			withTempDB(t)
			savedTrie := pubkeys.GlobalMerkleTree
			pubkeys.InitPermanentTrie()
			t.Cleanup(func() { pubkeys.GlobalMerkleTree = savedTrie })
			blocks.InitStateDB()
			storeChainWithBalances(t, h, 0, 1_000_000, nil)
			if c.earlier > 0 {
				require.NoError(t, pubkeys.RecordSchemeChange(c.earlier, pubkeys.SchemeChangeUnpausePrimary))
			}
			// Block h replaced the spare (applyRecoveryMaintenance's record).
			require.NoError(t, pubkeys.RecordSchemeChange(h, pubkeys.SchemeChangeReplaceSpare))
			last, err := pubkeys.LastSchemeChangeAsOf(pubkeys.NoHeightLimit)
			require.NoError(t, err)
			require.Equal(t, h, last)
			require.True(t, spareSpacedAt(t, h+1), "a second spare replacement right after the one at h")

			savedHeight, savedSyncing := common.GetHeight(), common.IsSyncing.Load()
			t.Cleanup(func() {
				common.SetHeight(savedHeight)
				common.IsSyncing.Store(savedSyncing)
			})
			common.SetHeight(h)
			require.True(t, ResetAccountsAndBlocksSync(h-1), "the rewind was refused")
			require.Equal(t, h-1, common.GetHeight())

			last, err = pubkeys.LastSchemeChangeAsOf(pubkeys.NoHeightLimit)
			require.NoError(t, err)
			require.Equal(t, c.earlier, last, "the latest change after the rewind")
			if c.earlier == 0 {
				require.False(t, spareSpacedAt(t, h), "a spare replacement at h after the rewind")
				require.False(t, spareSpacedAt(t, h+1), "a spare replacement at h+1 on the new branch")
			} else {
				require.True(t, spareSpacedAt(t, h), "the earlier change still spaces h")
			}
		})
	}
}
