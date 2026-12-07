package database

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

// AUD5-3A-1: the read-fault seam fails Get and GetOptional for keys of the
// given 2-byte prefixes, on every *BlockchainDB, until restored.
func TestFailReadsForTest(t *testing.T) {
	db := tempDB(t)
	require.NoError(t, db.Put([]byte("PRkey"), []byte("pr")))
	require.NoError(t, db.Put([]byte("XXkey"), []byte("xx")))

	restore := FailReadsForTest([2]byte{'P', 'R'})
	v, err := db.Get([]byte("PRkey"))
	require.True(t, errors.Is(err, ErrInjectedReadFault), "Get: %v", err)
	require.Nil(t, v)
	v, found, err := db.GetOptional([]byte("PRkey"))
	require.True(t, errors.Is(err, ErrInjectedReadFault), "GetOptional: %v", err)
	require.False(t, found)
	require.Nil(t, v)
	// An absent key of the prefix fails too: the fault is the read itself.
	_, found, err = db.GetOptional([]byte("PRabsent"))
	require.True(t, errors.Is(err, ErrInjectedReadFault))
	require.False(t, found)

	v, err = db.Get([]byte("XXkey"))
	require.NoError(t, err)
	require.Equal(t, "xx", string(v))
	v, found, err = db.GetOptional([]byte("XXkey"))
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "xx", string(v))

	// A short key cannot match a 2-byte prefix.
	_, _, err = db.GetOptional([]byte("P"))
	require.NoError(t, err)

	restore()
	v, err = db.Get([]byte("PRkey"))
	require.NoError(t, err)
	require.Equal(t, "pr", string(v))
	v, found, err = db.GetOptional([]byte("PRkey"))
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "pr", string(v))
}
