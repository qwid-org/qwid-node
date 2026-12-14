package main

import (
	"fmt"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/stretchr/testify/require"
)

// archivedBlock is a block of height h stored under BI, its supply the
// variant v (another v, another hash).
func archivedBlock(t *testing.T, h, v int64) (blocks.Block, stateDB.KV) {
	t.Helper()
	sig, err := common.GetSignatureFromBytes(make([]byte, common.SignatureLength()), common.EmptyAddress())
	require.NoError(t, err)
	bl := blocks.Block{
		BaseBlock: blocks.BaseBlock{
			BaseHeader: blocks.BaseHeader{Height: h, Encryption1: []byte{}, Encryption2: []byte{}, SignatureMessage: []byte{1}, Signature: sig},
			Supply:     v, PriceOracleData: []byte{}, RandOracleData: []byte{},
		},
		TransactionsHashes: []common.Hash{},
	}
	bl.BlockHash, err = bl.CalcBlockHash()
	require.NoError(t, err)
	return bl, stateDB.KV{Key: append(common.BlocksDBPrefix[:], bl.BlockHash.GetBytes()...), Value: bl.GetBytes()}
}

// TestCheckStateFindsAMarkerNamingAnotherBlock (HOSTSUPPLY-08): a state
// commit marker is the state root and the hash of the block stored at its
// height; checkState reports a marker naming another block, one with no
// block stored at its height and one in the old 32-byte format.
func TestCheckStateFindsAMarkerNamingAnotherBlock(t *testing.T) {
	b := stateDB.NewMemBackend()
	s, err := stateDB.OpenStore(b)
	require.NoError(t, err)
	defer account.BindStoreForTest(s.Native())()
	defer account.TakeWriterForTest()()
	addr := [common.AddressLength]byte{4}
	index := func(h int64) []byte { return append(common.BlockByHeightDBPrefix[:], common.GetByteInt64(h)...) }
	scKey := append(common.StateCommitDBPrefix[:], common.GetByteInt64(1)...)
	var marker []byte
	for h := int64(0); h <= 2; h++ {
		bl, body := archivedBlock(t, h, 1)
		require.NoError(t, b.Write("fixture", []stateDB.KV{body, {Key: index(h), Value: bl.BlockHash.GetBytes()}}, nil))
		account.SetBalance(addr, h+1)
		k, v := account.ViewInputsPut(h)
		root := common.Hash{byte(h + 1)}
		sc := append(root.GetBytes(), bl.BlockHash.GetBytes()...)
		if h == 1 {
			marker = sc
		}
		require.NoError(t, s.Persist(h, []stateDB.KV{{Key: k, Value: v}, {Key: append(common.StateCommitDBPrefix[:], common.GetByteInt64(h)...), Value: sc}}, nil))
	}
	clean := checkState(b, false, 0)
	require.Empty(t, clean.ReadErrors)
	require.Empty(t, clean.Findings)

	other, otherBody := archivedBlock(t, 1, 2)
	for _, c := range []struct {
		name string
		kvs  []stateDB.KV
		del  [][]byte
		want string
	}{
		{"another block indexed", []stateDB.KV{otherBody, {Key: index(1), Value: other.BlockHash.GetBytes()}}, nil,
			fmt.Sprintf("state commit marker at 1 names block %x, the block index holds %x", marker[32:], other.BlockHash.GetBytes())},
		{"no block indexed", nil, [][]byte{index(1)}, fmt.Sprintf("missing record %x", index(1))},
		{"old 32-byte marker", []stateDB.KV{{Key: scKey, Value: marker[:32]}}, nil, "state commit marker at 1 has 32 bytes, want 64"},
	} {
		t.Run(c.name, func(t *testing.T) {
			bh, _, err := b.GetOptional(index(1))
			require.NoError(t, err)
			defer func() {
				require.NoError(t, b.Write("restore", []stateDB.KV{{Key: index(1), Value: bh}, {Key: scKey, Value: marker}}, nil))
			}()
			require.NoError(t, b.Write("test-corruption", c.kvs, c.del))
			r := checkState(b, false, 0)
			require.Empty(t, r.ReadErrors)
			require.Len(t, r.Findings, 1, "%v", r.Findings)
			require.ErrorContains(t, r.Findings[0], c.want)
		})
	}
}
