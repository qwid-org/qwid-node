package services

import (
	"bytes"
	"github.com/qwid-org/qwid-node/internal/testkeys"
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/stretchr/testify/require"
)

// registryPrefixes are the key registry's records: key records, key lists
// and their tries, registration records, the registration journal, scheme
// breaks, retired schemes and scheme changes.
var registryPrefixes = [][2]byte{
	common.PubKeyDBPrefix, common.PubKeyMarshalDBPrefix,
	common.PubKeyMerkleTrieDBPrefix, common.PubKeyRootHashMerkleTreeDBPrefix,
	common.PubKeyBytesMerkleTrieDBPrefix,
	common.PubKeyRegistrationJournalDBPrefix, common.PubKeyRegistrationHeightDBPrefix,
	common.SchemeBreaksDBPrefix, common.RetiredSchemesDBPrefix, common.SchemeChangesDBPrefix,
}

// registryDump is every registry record, key -> value. An EMPTY scheme-break,
// retired-scheme or scheme-change record reads as none (a rewind trimming every entry
// leaves one), so it is left out: it equals an absent record. The journal's
// meta keys PJ+TOP and PJ+CUT (AUD5-3B-8) are scan bounds, no registry
// answer, and are left out too; tests check them by value.
func registryDump(t *testing.T) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	for _, p := range registryPrefixes {
		keys, err := database.MainDB.LoadAllKeys(p[:])
		require.NoError(t, err)
		for _, k := range keys {
			if p == common.PubKeyRegistrationJournalDBPrefix && len(k) == 5 {
				continue
			}
			v, err := database.MainDB.Get(k)
			require.NoError(t, err)
			if len(v) == 0 && (p == common.SchemeBreaksDBPrefix || p == common.RetiredSchemesDBPrefix || p == common.SchemeChangesDBPrefix) {
				continue
			}
			out[string(k)] = append([]byte{}, v...)
		}
	}
	return out
}

func requireSameRegistry(t *testing.T, want, got map[string][]byte, ctx string) {
	t.Helper()
	for k, v := range want {
		g, ok := got[k]
		require.Truef(t, ok, "%s: record %x is gone", ctx, k)
		require.Truef(t, bytes.Equal(v, g), "%s: record %x changed", ctx, k)
	}
	for k := range got {
		_, ok := want[k]
		require.Truef(t, ok, "%s: record %x of %d bytes is left over", ctx, []byte(k), len(got[k]))
	}
}

// TestStartupUndoesRegistryOfUnstoredBlock (final review I-1): a fatal stop
// after the registry writes of block h+1 - its key registration
// (ProcessBlockPubKey: PM, the key list, PR, PJ) and the scheme-break and
// retired-scheme marks applyRecoveryMaintenance writes (PB, PS) - with no
// block h+1 stored and no SC+(h+1). The restart finds the tip h consistent
// and runs no rewind; the registry must be the one after h all the same,
// and a second start-up changes nothing.
func TestStartupUndoesRegistryOfUnstoredBlock(t *testing.T) {
	r := newWiredRun(t, 2)
	h := r.Tip()
	require.Equal(t, h, common.GetHeight())
	parent := lastBlockOf(t, h)
	before := registryDump(t)

	// Block h+1's registry writes: a new key of a new identity.
	var s oqs.Signature
	if err := s.Init(common.SigName(), nil); err != nil {
		t.Skipf("liboqs unavailable: %v", err)
	}
	pub, err := s.GenerateKeyPair()
	require.NoError(t, err)
	identity, err := common.BytesToAddress(bytes.Repeat([]byte{0x7A}, common.AddressLength))
	require.NoError(t, err)
	var pk common.PubKey
	require.NoError(t, testkeys.Init(&pk, pub, identity))
	pk.MainAddress = identity
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: identity, SendingTime: 1, Nonce: 1},
		TxData:  transactionsDefinition.TxData{Recipient: identity, Pubkey: pk},
		Height:  h,
	}
	require.NoError(t, tx.CalcHashAndSet())
	// Signed by the key itself (only the stored form matters here).
	raw, err := s.Sign(tx.Hash.GetBytes())
	require.NoError(t, err)
	tx.Signature, err = common.GetSignatureFromBytes(append([]byte{0}, raw...), identity)
	require.NoError(t, err)
	require.NoError(t, tx.StoreToDBPoolTx(common.TransactionPoolHashesDBPrefix[:]))
	var next blocks.Block
	next.BaseBlock.BaseHeader.Height = h + 1
	next.TransactionsHashes = []common.Hash{tx.Hash}
	require.NoError(t, blocks.ProcessBlockPubKey(next, parent))
	require.NoError(t, pubkeys.RecordSchemeBreak(h+1, 1))
	require.NoError(t, pubkeys.RecordRetiredScheme(h+1, "retired-at-h+1"))
	require.NoError(t, pubkeys.RecordSchemeChange(h+1, pubkeys.SchemeChangePausePrimary))
	_, err = pubkeys.LoadPubKey(pk.Address.GetBytes())
	require.NoError(t, err, "the fixture did not register the key")
	// The stop: nothing of h+1 is stored.
	_, err = blocks.LoadBlock(h + 1)
	require.Error(t, err)

	require.Equal(t, h, restart(t), "start-up left the consistent tip")
	_, err = pubkeys.LoadPubKey(pk.Address.GetBytes())
	require.ErrorIs(t, err, pubkeys.ErrKeyNotFound, "the key of the unstored block survived start-up")
	requireSameRegistry(t, before, registryDump(t), "after the first start-up")
	require.Equal(t, h, journalTop(t), "PJ+TOP after the first start-up")

	require.Equal(t, h, restart(t))
	requireSameRegistry(t, before, registryDump(t), "after the second start-up")
}

// TestStartupStopsWhenRegistryCannotBeCleaned (final review I-1): a failed
// read of the registry during that clean-up stops start-up with its own
// class (startupStopMessage stops the node), never a start on a registry it
// could not clean.
func TestStartupStopsWhenRegistryCannotBeCleaned(t *testing.T) {
	r := newWiredRun(t, 2)
	h := r.Tip()
	blocks.InitStateDB()
	restore := database.FailReadsForTest(common.SchemeBreaksDBPrefix)
	_, err := checkMainChain()
	restore()
	require.ErrorIs(t, err, errRegistryRollback)
	_, stop := startupStopMessage(err)
	require.True(t, stop, "start-up would go on")
	require.Equal(t, h, restart(t), "a start-up with the reads back did not reach the tip")
}
