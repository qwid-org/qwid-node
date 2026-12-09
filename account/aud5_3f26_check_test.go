package account

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestCheckNonCanonicalValue(t *testing.T) {
	c := NewNativeChecker(30, func([20]byte) bool { return true })
	require.Error(t, c.CheckRecord(TypeAccount, make([]byte, 20), []byte{0xff}))
}
func TestCheckDefaultRecordStored(t *testing.T) {
	c := NewNativeChecker(30, nil)
	require.Error(t, c.CheckRecord(TypeAccount, make([]byte, 20), make([]byte, 9)))
}
func TestCheckTotalsMismatch(t *testing.T) {
	c := NewNativeChecker(30, nil)
	require.NoError(t, c.CheckRecord(TypeAccount, make([]byte, 20), EncodeAccount(Account{Balance: 7})))
	require.ErrorContains(t, c.Finish(), "4e5607")
}
