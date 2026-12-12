package services

import (
	"bytes"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/stretchr/testify/require"
)

// A read error while settling the kept suffix is this node's storage. The
// record is the only local copy of the removed blocks, so it stays, and so
// does the production hold. A parent hash that is stored and different, and
// a kept block that is confirmed absent, still drop the record.

func keptSuffixDue(t *testing.T) time.Time {
	t.Helper()
	withKeptSuffixChain(t)
	t.Cleanup(clearProductionHold)
	require.True(t, RewindForFork(5, ForkAdoption{Required: 11, ForkBlock: adoptedFork, ForkHeight: 6}))
	return time.Now()
}

func settleKeptSuffix() bool {
	return RestoreKeptSuffixIfDue(time.Now().Add(ForkAdoptionWindow + time.Second))
}

func blockHashKey(height int64) []byte {
	return append(common.BlockByHeightDBPrefix[:], common.GetByteInt64(height)...)
}

func stackHas(fn string) bool {
	pcs := make([]uintptr, 64)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs)])
	for {
		fr, more := frames.Next()
		if strings.HasSuffix(fr.Function, "."+fn) {
			return true
		}
		if !more {
			return false
		}
	}
}

func TestH2ReadFaultOnParentKeepsTheKeptSuffix(t *testing.T) {
	since := keptSuffixDue(t)
	stop := database.FailReadsForTest(common.BlockByHeightDBPrefix)
	t.Cleanup(stop)

	settleKeptSuffix()

	require.True(t, HasKeptSuffix(), "a read fault on the parent's hash dropped the kept blocks")
	require.True(t, ProductionHeld(since), "a read fault on the parent's hash ended the production hold")
	require.Equal(t, int64(5), common.GetHeight(), "a read fault rewound or re-applied")
}

func TestH2ReadFaultOnKeptBlockKeepsTheRecord(t *testing.T) {
	since := keptSuffixDue(t)
	stop := database.FailReadsWhereForTest(func(key []byte) bool {
		return bytes.Equal(key, keptBlockKey(7))
	})
	t.Cleanup(stop)

	settleKeptSuffix()

	require.True(t, HasKeptSuffix(), "a read fault on a kept block dropped the record")
	require.Equal(t, int64(6), common.GetHeight(), "the fault was not after the first re-applied block")
	_, err := database.MainDB.Get(keptBlockKey(10))
	require.NoError(t, err, "a later kept block was deleted")
	require.True(t, ProductionHeld(since), "a read fault on a kept block ended the production hold")
}

func TestH2ReadFaultOnBaseBlockKeepsTheRecord(t *testing.T) {
	since := keptSuffixDue(t)
	parentKey := blockHashKey(5)
	hits := 0
	stop := database.FailReadsWhereForTest(func(key []byte) bool {
		if !bytes.Equal(key, parentKey) || !stackHas("reapplyKept") {
			return false
		}
		hits++
		return true
	})
	t.Cleanup(stop)

	settleKeptSuffix()

	require.NotZero(t, hits, "the base block was not read while re-applying")
	require.True(t, HasKeptSuffix(), "a read fault on the base block dropped the record")
	require.Equal(t, int64(5), common.GetHeight())
	require.True(t, ProductionHeld(since), "a read fault on the base block ended the production hold")
}

func TestH2DifferentParentHashDropsTheKeptSuffix(t *testing.T) {
	since := keptSuffixDue(t)
	key := blockHashKey(5)
	got, err := database.MainDB.Get(key)
	require.NoError(t, err)
	other := append([]byte(nil), got...)
	other[0] ^= 0xff
	require.NoError(t, database.MainDB.Put(key, other))

	settleKeptSuffix()

	require.False(t, HasKeptSuffix(), "a different parent hash kept the blocks")
	require.False(t, ProductionHeld(since), "a different parent hash left the production hold")
	require.Equal(t, int64(5), common.GetHeight(), "a different parent hash re-applied the kept blocks")
}

func TestH2MissingKeptBlockDropsTheRecord(t *testing.T) {
	since := keptSuffixDue(t)
	require.NoError(t, database.MainDB.Delete(keptBlockKey(7)))

	settleKeptSuffix()

	require.False(t, HasKeptSuffix(), "a confirmed-missing kept block kept the record")
	require.False(t, ProductionHeld(since))
}
