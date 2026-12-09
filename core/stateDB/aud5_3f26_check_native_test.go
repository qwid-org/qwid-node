package stateDB

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/stretchr/testify/require"
)

func TestCheckNativeStructureAtThirty(t *testing.T) {
	b := NewMemBackend()
	s := mustOpen(t, b)
	for h := int64(0); h <= 30; h++ {
		for i := 0; i < 5; i++ {
			require.NoError(t, s.Native().Put(1, []byte{byte(i)}, []byte{byte(h + 1)}))
		}
		mustPersist(t, s, h)
	}
	require.Empty(t, CheckStore(b))
	check := func(name string, k, v []byte) {
		t.Run(name, func(t *testing.T) {
			old, exists, err := b.GetOptional(k)
			require.NoError(t, err)
			t.Cleanup(func() {
				if exists {
					require.NoError(t, b.Write("restore", []KV{{Key: k, Value: old}}, nil))
				} else {
					require.NoError(t, b.Write("restore", nil, [][]byte{k}))
				}
			})
			require.NoError(t, b.Write("test-corruption", []KV{{Key: k, Value: v}}, nil))
			requireOneError(t, CheckStore(b), name, k)
		})
	}
	m := s.meta
	m.nativeRoot[0] ^= 1
	check("native root mismatch", metaKey(), encodeMeta(m))
	orphan := nativeNodeKey(string(NodeKeySuffix(240, common.Hash{12})))
	check("orphan node", orphan, encodeNode(Ref{}, Ref{}))
	check("single leaf subtree", nativeNodeKey(string(NodeKeySuffix(0, common.Hash{}))), encodeNode(Ref{Kind: RefLeaf, Path: NativePath(1, []byte{0})}, Ref{}))
	j, _, err := s.readJournal(29)
	require.NoError(t, err)
	j.native[0].old = []byte{80}
	check("native journal section", journalKey(29, 0), encodeJournal(j))
}
