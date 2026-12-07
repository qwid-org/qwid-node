package database

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGetOptional(t *testing.T) {
	db := tempDB(t)

	v, found, err := db.GetOptional([]byte("absent"))
	require.NoError(t, err)
	require.False(t, found)
	require.Nil(t, v)

	require.NoError(t, db.Put([]byte("k"), []byte("val")))
	v, found, err = db.GetOptional([]byte("k"))
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, "val", string(v))

	// A stored EMPTY value is present, not absent.
	require.NoError(t, db.Put([]byte("empty"), []byte{}))
	v, found, err = db.GetOptional([]byte("empty"))
	require.NoError(t, err)
	require.True(t, found)
	require.Len(t, v, 0)

	db.Close()
	v, found, err = db.GetOptional([]byte("k"))
	require.Error(t, err)
	require.False(t, found)
	require.Nil(t, v)

	var nilDB *BlockchainDB
	_, found, err = nilDB.GetOptional([]byte("k"))
	require.Error(t, err)
	require.False(t, found)
}

func TestCommitBatchFaults(t *testing.T) {
	db := tempDB(t)
	keys := [][]byte{[]byte("a1"), []byte("a2")}
	mk := func(tag string) *Batch {
		b := NewBatch()
		b.SetTag(tag)
		for _, k := range keys {
			b.Put(k, []byte("v"))
		}
		return b
	}
	var seen []string
	restore := SetBatchFaultForTest(func(tag string) BatchFault {
		seen = append(seen, tag)
		switch tag {
		case "before":
			return BatchFaultBeforeWrite
		case "after":
			return BatchFaultAfterWrite
		}
		return BatchFaultNone
	})
	t.Cleanup(restore) // removes the hook even if an assertion below fails

	require.Error(t, db.CommitBatch(mk("before")))
	for _, k := range keys {
		_, found, err := db.GetOptional(k)
		require.NoError(t, err)
		require.False(t, found, "before-write fault must write nothing")
	}

	require.Error(t, db.CommitBatch(mk("after")))
	for _, k := range keys {
		_, found, err := db.GetOptional(k)
		require.NoError(t, err)
		require.True(t, found, "after-write fault must leave the batch written")
		require.NoError(t, db.Delete(k))
	}

	require.NoError(t, db.CommitBatch(mk("other")))
	_, found, _ := db.GetOptional(keys[0])
	require.True(t, found)
	require.NoError(t, db.Delete(keys[0]))
	require.NoError(t, db.Delete(keys[1]))

	// An untagged batch reaches the hook with the empty tag.
	require.NoError(t, db.CommitBatch(mk("")))
	require.Equal(t, []string{"before", "after", "other", ""}, seen)
	require.NoError(t, db.Delete(keys[0]))
	require.NoError(t, db.Delete(keys[1]))

	restore()
	require.NoError(t, db.CommitBatch(mk("before")))
	_, found, _ = db.GetOptional(keys[0])
	require.True(t, found, "restore must remove the hook")
	require.Len(t, seen, 4, "hook must not be consulted after restore")
}
