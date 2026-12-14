package main

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/stretchr/testify/require"
)

// Independent review of R3-WEB-02: record 0x41 through persist points -
// written, completed, deleted - is judged sound by the full check with
// journal replay and is outside the native root; a damaged one is a finding.
func TestRevAttestedNodeCheckStateWithEscrowCredits(t *testing.T) {
	b := stateDB.NewMemBackend()
	s, err := stateDB.OpenStore(b)
	require.NoError(t, err)
	defer account.BindStoreForTest(s.Native())()
	defer account.TakeWriterForTest()()
	addr := [common.AddressLength]byte{7}
	settled, pending, gone := [32]byte{0xa1}, [32]byte{0xa2}, [32]byte{0xa3}
	var roots [][32]byte
	for h := int64(0); h <= 6; h++ {
		account.SetBalance(addr, h+1)
		switch h {
		case 1:
			account.SetEscrowCredit(settled, account.EscrowCredit{Included: 1, IncludedTime: 100})
			account.SetEscrowCredit(gone, account.EscrowCredit{Included: 1, IncludedTime: 100})
		case 2:
			account.SetEscrowCredit(pending, account.EscrowCredit{Included: 2, IncludedTime: 110})
		case 3:
			account.SetEscrowCredit(settled, account.EscrowCredit{Included: 1, IncludedTime: 100, Settled: 3, SettledTime: 120})
			account.SetEscrowCredit(gone, account.EscrowCredit{})
		}
		k, v := account.ViewInputsPut(h)
		require.NoError(t, s.Persist(h, []stateDB.KV{{Key: k, Value: v}}, nil))
		r, err := s.NativeRoot()
		require.NoError(t, err)
		roots = append(roots, [32]byte(r))
	}
	clean := checkState(b, false, 0)
	require.Empty(t, clean.ReadErrors)
	require.Empty(t, clean.Findings)
	require.Equal(t, "full", clean.JournalReplay)

	nv := func(k [32]byte) []byte { return append([]byte{'N', 'V', account.TypeEscrowCredit}, k[:]...) }
	for name, kv := range map[string]stateDB.KV{
		"noncanonical":   {Key: nv(pending), Value: []byte{1, 2, 3}},
		"default record": {Key: nv(pending), Value: make([]byte, 32)},
		"short key":      {Key: nv(pending)[:34], Value: account.EncodeEscrowCredit(account.EscrowCredit{Included: 2, IncludedTime: 110})},
	} {
		t.Run(name, func(t *testing.T) {
			old, _, err := b.GetOptional(kv.Key)
			require.NoError(t, err)
			require.NoError(t, b.Write("test-corruption", []stateDB.KV{kv}, nil))
			defer func() {
				if old != nil {
					require.NoError(t, b.Write("test-corruption", []stateDB.KV{{Key: kv.Key, Value: old}}, nil))
				} else {
					require.NoError(t, b.Write("test-corruption", nil, [][]byte{kv.Key}))
				}
			}()
			r := checkState(b, false, 0)
			require.Empty(t, r.ReadErrors)
			require.NotEmpty(t, r.Findings, "a damaged 0x41 record passed")
			t.Logf("%s: %v", name, r.Findings[0])
		})
	}
	// The same history without any 0x41 write gives the same native roots.
	b2 := stateDB.NewMemBackend()
	s2, err := stateDB.OpenStore(b2)
	require.NoError(t, err)
	restore := account.BindStoreForTest(s2.Native())
	defer restore()
	for h := int64(0); h <= 6; h++ {
		account.SetBalance(addr, h+1)
		k, v := account.ViewInputsPut(h)
		require.NoError(t, s2.Persist(h, []stateDB.KV{{Key: k, Value: v}}, nil))
		r, err := s2.NativeRoot()
		require.NoError(t, err)
		require.Equal(t, roots[h], [32]byte(r), "native root at %d depends on 0x41", h)
	}
}
