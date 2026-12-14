//go:build qwid_assert

package blocks

import (
	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestSettersAssertWriterRole(t *testing.T) {
	withBalanceTestDB(t)
	InitStateDB()
	a := [common.AddressLength]byte{1}
	require.Panics(t, func() { account.SetBalance(a, 7) })
	common.BlockMutex.Lock()
	defer common.BlockMutex.Unlock()
	require.NotPanics(t, func() { account.SetBalance(a, 9) })
	done := make(chan bool, 1)
	go func() { defer func() { done <- recover() != nil }(); account.SetBalance(a, 21) }()
	require.True(t, <-done)
	require.Equal(t, int64(9), account.GetBalance(a))
}

func TestLockOrderDetectsInversion(t *testing.T) {
	StateMutex.Lock()
	defer StateMutex.Unlock()
	require.Panics(t, func() { common.BlockMutex.Lock(); common.BlockMutex.Unlock() })
}
