package blocks

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/stretchr/testify/require"
)

func TestReopenRegistrationAtEveryWriteBoundary(t *testing.T) {
	for boundary := 0; boundary <= 5; boundary++ {
		t.Run(fmt.Sprint(boundary), func(t *testing.T) {
			savedDB, savedTrie := database.MainDB, pubkeys.GlobalMerkleTree
			path := filepath.Join(t.TempDir(), "chain")
			open := func() {
				db, err := new(database.BlockchainDB).InitPermanent(path)
				require.NoError(t, err)
				database.MainDB = db
				pubkeys.InitPermanentTrie()
			}
			open()
			defer func() { database.MainDB.Close(); database.MainDB, pubkeys.GlobalMerkleTree = savedDB, savedTrie }()
			owner := testIdentity(t, 42)
			parent := testKey(t, owner, 1, true)
			child := testKey(t, owner, 2, false)
			register := func(pk common.PubKey, h int64) {
				require.NoError(t, registerPubKeyAtHeight(pk, h, common.SigName(), common.SigName2()))
			}
			register(parent, 1)
			before := registrySnapshot(t)
			register(child, 2)
			applied := registrySnapshot(t)
			require.NoError(t, UnregisterPubKeysAboveStart(1))
			tree, err := planKeyListAdd(child, common.SigName(), common.SigName2())
			require.NoError(t, err)
			steps := []func() error{
				func() error { return raisePubKeyJournalTop(2) },
				func() error { return journalPubKeyRegistration(2, child.Address, owner, nil) },
				func() error { return StorePubKey(child) },
				func() error { return tree.StoreTree(owner) },
				func() error { return pubkeys.StoreRegistrationHeight(child.Address, 2) },
			}
			for _, step := range steps[:boundary] {
				require.NoError(t, step())
			}
			database.MainDB.Close()
			open()
			require.NoError(t, UnregisterPubKeysAboveStart(1))
			require.Equal(t, before, registrySnapshot(t))
			register(child, 2)
			require.Equal(t, applied, registrySnapshot(t))
			require.NoError(t, UnregisterPubKeysAboveStart(1))
			require.Equal(t, before, registrySnapshot(t))
		})
	}
}

func TestLegacyKeyMigrationKeepsGenesisAndRemovesUnstoredRegistration(t *testing.T) {
	withTempRegistry(t)
	owner := testIdentity(t, 32)
	genesis := testKey(t, owner, 23, true)
	other := testKey(t, owner, 24, false)
	for _, pk := range []common.PubKey{genesis, other} {
		require.NoError(t, StorePubKey(pk))
		require.NoError(t, StorePubKeyInPatriciaTrie(pk, common.SigName(), common.SigName2()))
	}
	require.NoError(t, raisePubKeyJournalTop(1))
	classify := func(pk common.PubKey) (bool, error) { return pk.Address == genesis.Address, nil }
	require.NoError(t, ReconcileLegacyRegistrations(0, classify))
	requireListed(t, genesis, true, "genesis")
	requireListed(t, other, false, "unstored registration")
	rec, err := pubkeys.RegistrationRecord(genesis.Address)
	require.NoError(t, err)
	require.Equal(t, common.GetByteInt64(0), rec)
	_, err = pubkeys.LoadPubKey(other.Address.GetBytes())
	require.ErrorIs(t, err, pubkeys.ErrKeyNotFound)
	require.NoError(t, ReconcileLegacyRegistrations(0, func(common.PubKey) (bool, error) { t.Fatal("migration ran twice"); return false, nil }))
}

func TestBlockAndInclusionCommitTogether(t *testing.T) {
	k, parent := headerTestSetup(t)
	block := signedTestBlock(t, k, 10, parent, common.Hash{})
	block.TransactionsHashes = []common.Hash{{23}}
	ix := append(common.IncludedTxDBPrefix[:], block.TransactionsHashes[0].GetBytes()...)
	bh := append(common.BlockByHeightDBPrefix[:], common.GetByteInt64(10)...)
	body := append(common.BlocksDBPrefix[:], block.BlockHash.GetBytes()...)
	check := func(expected bool) {
		for _, key := range [][]byte{ix, bh, body} {
			_, found, err := database.MainDB.GetOptional(key)
			require.NoError(t, err)
			require.Equal(t, expected, found)
		}
	}
	fault := func(point database.BatchFault, op func() error) {
		restore := database.SetBatchFaultForTest(func(string) database.BatchFault { return point })
		defer restore()
		require.Error(t, op())
	}
	fault(database.BatchFaultBeforeWrite, block.StoreBlock)
	check(false)
	fault(database.BatchFaultAfterWrite, block.StoreBlock)
	check(true)
	remove := func() error { return RemoveBlockFromDB(10) }
	fault(database.BatchFaultBeforeWrite, remove)
	check(true)
	fault(database.BatchFaultAfterWrite, remove)
	check(false)
}
