package account

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/stretchr/testify/require"
)

func TestCheckNonCanonicalValue(t *testing.T) {
	c := NewNativeChecker(30, func([common.AddressLength]byte) bool { return true })
	require.Error(t, c.CheckRecord(TypeAccount, make([]byte, common.AddressLength), []byte{0xff}))
}
func TestCheckDefaultRecordStored(t *testing.T) {
	c := NewNativeChecker(30, nil)
	require.Error(t, c.CheckRecord(TypeAccount, make([]byte, common.AddressLength), make([]byte, 9)))
}
func TestCheckTotalsMismatch(t *testing.T) {
	c := NewNativeChecker(30, nil)
	require.NoError(t, c.CheckRecord(TypeAccount, make([]byte, common.AddressLength), EncodeAccount(Account{Balance: 7})))
	require.ErrorContains(t, c.Finish(), "4e5607")
}
