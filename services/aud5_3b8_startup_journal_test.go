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

// journalTopKey is PJ+TOP, the highest journalled height (AUD5-3B-8).
var journalTopKey = append(common.PubKeyRegistrationJournalDBPrefix[:], 'T', 'O', 'P')

func journalTop(t *testing.T) int64 {
	t.Helper()
	v, found, err := database.MainDB.GetOptional(journalTopKey)
	require.NoError(t, err)
	require.True(t, found, "no PJ+TOP")
	require.Len(t, v, 8)
	return common.GetInt64FromByte(v)
}

// TestStopAfterEntryUndoneAtStartup (Review Focus 5): block h+1's key
// registration is journalled (PJ+TOP raised to h+1 first) and the node stops
// before the block is stored. Start-up at h undoes it by scanning h+1..TOP
// alone - no full sweep - and lowers TOP to h.
func TestStopAfterEntryUndoneAtStartup(t *testing.T) {
	r := newWiredRun(t, 2)
	h := r.Tip()
	parent := lastBlockOf(t, h)

	var s oqs.Signature
	if err := s.Init(common.SigName(), nil); err != nil {
		t.Skipf("liboqs unavailable: %v", err)
	}
	pub, err := s.GenerateKeyPair()
	require.NoError(t, err)
	identity, err := common.BytesToAddress(bytes.Repeat([]byte{0x7B}, common.AddressLength))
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
	raw, err := s.Sign(tx.Hash.GetBytes())
	require.NoError(t, err)
	tx.Signature, err = common.GetSignatureFromBytes(append([]byte{0}, raw...), identity)
	require.NoError(t, err)
	require.NoError(t, tx.StoreToDBPoolTx(common.TransactionPoolHashesDBPrefix[:]))
	var next blocks.Block
	next.BaseBlock.BaseHeader.Height = h + 1
	next.TransactionsHashes = []common.Hash{tx.Hash}
	require.NoError(t, blocks.ProcessBlockPubKey(next, parent))
	_, err = pubkeys.LoadPubKey(pk.Address.GetBytes())
	require.NoError(t, err, "the fixture did not register the key")
	require.Equal(t, h+1, journalTop(t), "TOP not raised to the registration's height")
	_, err = blocks.LoadBlock(h + 1)
	require.Error(t, err)

	sweeps := blocks.FullJournalSweeps()
	require.NoError(t, undoRegistryAbove(h))
	require.Equal(t, sweeps, blocks.FullJournalSweeps(), "start-up swept the whole journal")
	_, err = pubkeys.LoadPubKey(pk.Address.GetBytes())
	require.ErrorIs(t, err, pubkeys.ErrKeyNotFound, "the key of the unstored block survived start-up")
	require.Equal(t, h, journalTop(t), "TOP not lowered to the start height")
}

// A process stopped after the TT/IX batch can have two adjacent heights in
// one page. Restart must preserve the older inclusion and the archived body.
func TestRestartReconcilesInclusions(t *testing.T) {
	r := newWiredRun(t, 2)
	h := r.Tip()
	var keep, stale common.Hash
	keep[0], stale[0] = 23, 24
	key := func(hash common.Hash) []byte { return append(common.IncludedTxDBPrefix[:], hash.GetBytes()...) }
	body := append(common.TransactionDBPrefix[:], stale.GetBytes()...)
	require.NoError(t, database.MainDB.Put(body, []byte("archived")))
	require.NoError(t, database.MainDB.Put(key(keep), common.GetByteInt64(h)))
	require.NoError(t, database.MainDB.Put(key(stale), common.GetByteInt64(h+1)))
	for i := 0; i < 2; i++ {
		require.NoError(t, undoRegistryAbove(h))
		v, found, err := database.MainDB.GetOptional(key(keep))
		require.NoError(t, err)
		require.True(t, found)
		require.Equal(t, common.GetByteInt64(h), v)
		_, found, err = database.MainDB.GetOptional(key(stale))
		require.NoError(t, err)
		require.False(t, found)
		v, err = database.MainDB.Get(body)
		require.NoError(t, err)
		require.Equal(t, []byte("archived"), v)
	}
}
