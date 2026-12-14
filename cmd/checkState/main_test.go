package main

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/stretchr/testify/require"
)

func TestCheckPersistedState(t *testing.T) {
	b := stateDB.NewMemBackend()
	s, err := stateDB.OpenStore(b)
	require.NoError(t, err)
	defer account.BindStoreForTest(s.Native())()
	defer account.TakeWriterForTest()()
	addr, token := [common.AddressLength]byte{4}, [common.AddressLength]byte{9}
	e := account.StakingEntry{Staker: addr, Stake: 7, Operational: true, OperationalSince: 1, Deposits: []account.HeightAmount{{Height: 1, Amount: 7}}, Locks: []account.Lock{{Amount: 2, InitBlock: 1, Slots: 1}}}
	account.SetStakingEntryForTest(1, e)
	account.SetStakingEntryForTest(1, account.StakingEntry{Staker: token, LastStakeHeight: 2})
	account.SetRecoveryBindForTest([32]byte{4}, account.RecoveryBind{Height: 1})
	account.SetAccountForTest(account.Account{Address: token, PendingTransactionDelay: 3, PolicyPendingHeight: 2})
	account.SetBalance(common.GetDexAccountAddress().ByteValue, 100)
	pool := account.Pool{CoinPool: 100, TokenPool: 120, TotalShares: 1001}
	account.SetPoolForTest(token, pool)
	account.SetSharesForTest(token, addr, 1)
	require.NoError(t, s.SetToken(token, &stateDB.TokenRecord{Name: []byte("Token"), Symbol: []byte("T"), RegHeight: 1}))
	for h := int64(0); h <= 30; h++ {
		account.SetBalance(addr, h+1)
		k, v := account.ViewInputsPut(h)
		require.NoError(t, s.Persist(h, []stateDB.KV{{Key: k, Value: v}}, nil))
	}
	clean := checkState(b, false, 0)
	require.Empty(t, clean.ReadErrors)
	require.Empty(t, clean.Findings)
	require.Equal(t, "full", clean.JournalReplay)
	nv := func(typ byte, k []byte) []byte { return append([]byte{'N', 'V', typ}, k...) }
	damage := func(name string, k, v, blame []byte) {
		t.Run(name, func(t *testing.T) {
			old, exists, err := b.GetOptional(k)
			require.NoError(t, err)
			write := func(value []byte, keep bool) {
				if keep {
					require.NoError(t, b.Write("test-corruption", []stateDB.KV{{Key: k, Value: value}}, nil))
				} else {
					require.NoError(t, b.Write("test-corruption", nil, [][]byte{k}))
				}
			}
			defer write(old, exists)
			write(v, v != nil)
			r := checkState(b, false, 0)
			require.Empty(t, r.ReadErrors)
			require.Len(t, r.Findings, 1)
			require.ErrorContains(t, r.Findings[0], fmt.Sprintf("key %x:", blame))
		})
	}
	key := nv(account.TypeAccount, addr[:])
	damage("noncanonical", key, []byte{0xff}, key)
	damage("default", key, make([]byte, 9), key)
	key = nv(account.TypeSupplyTotals, nil)
	damage("supply totals", key, account.EncodeSupplyTotals(account.SupplyTotals{Balances: 1}), key)
	key = nv(account.TypeDelegated, []byte{1})
	raw, _, err := b.GetOptional(key)
	require.NoError(t, err)
	for _, tc := range []struct {
		name string
		edit func(*account.Delegated)
	}{
		{"delegated total", func(d *account.Delegated) { d.Total++ }},
		{"maturity schedule", func(d *account.Delegated) { d.Schedule = nil }},
		{"accumulator", func(d *account.Delegated) { d.Unsettled++ }},
	} {
		d, err := account.DecodeDelegated(raw)
		require.NoError(t, err)
		tc.edit(&d)
		damage(tc.name, key, account.EncodeDelegated(d), key)
	}
	key = nv(account.TypeDexPool, token[:])
	pool.TotalShares++
	damage("pool shares", key, account.EncodePool(pool), key)
	key = nv(account.TypeDexPool, addr[:])
	damage("unregistered pool", key, account.EncodePool(pool), key)
	for _, typ := range []byte{account.TypePolicyDueIndex, account.TypeBindExpiryIndex, account.TypeYoungLockIndex, account.TypeOperatorCandidateIndex, account.TypePacingExpiryIndex} {
		keys, err := b.KeysAfter(nv(typ, nil), nil, 2)
		require.NoError(t, err)
		require.Len(t, keys, 1, "type %x", typ)
		k := keys[0]
		damage(fmt.Sprintf("missing index %x", typ), k, nil, k)
		stray := bytes.Clone(k)
		stray[len(stray)-1] ^= 1
		damage(fmt.Sprintf("stray index %x", typ), stray, account.IndexValue(), stray)
	}
	key = account.ViewInputsKey(30)
	damage("view inputs", key, []byte{1}, key)
	for _, k := range [][]byte{account.ViewInputsKey(31), append([]byte("SC"), common.GetByteInt64(31)...)} {
		damage(fmt.Sprintf("height above tip %s", k[:2]), k, []byte{1}, k)
	}
}

func TestArchiveCheckerFindsDanglingInclusionAndUnjournalledKey(t *testing.T) {
	b := stateDB.NewMemBackend()
	hash := common.Hash{12}
	var owner, derived common.Address
	owner.ByteValue[0], derived.ByteValue[0] = 10, 11
	writes := []stateDB.KV{
		{Key: append(common.IncludedTxDBPrefix[:], hash.GetBytes()...), Value: common.GetByteInt64(17)},
		{Key: append(common.PubKeyBytesMerkleTrieDBPrefix[:], owner.GetBytes()...), Value: derived.GetBytesWithPrimary()},
	}
	require.NoError(t, b.Write("fixture", writes, nil))
	var r stateDB.CheckResult
	checkArchive(b, &r)
	require.Empty(t, r.ReadErrors)
	msgs := fmt.Sprint(r.Findings)
	require.Contains(t, msgs, fmt.Sprintf("%x", common.BlockByHeightDBPrefix))
	require.Contains(t, msgs, fmt.Sprintf("%x", common.PubKeyRegistrationHeightDBPrefix))
}
