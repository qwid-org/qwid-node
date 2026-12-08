package syncServices

import (
	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/stretchr/testify/require"
	"sync/atomic"
	"testing"
)

func TestNativeFaultAtSyncBatch(t *testing.T) {
	r := syncWiredRun(t, 3)
	charges := countSyncCharges(t)
	r.C.Repool(t, r.Above...)
	blocks.State.Native().SetCacheSizeForTest(0)
	var hits atomic.Int64
	stop := database.FailReadsWhereForTest(func(k []byte) bool {
		if len(k) >= 3 && k[0] == 'N' && k[1] == 'V' && k[2] == account.TypeAccount {
			hits.Add(1)
			return true
		}
		return false
	})
	defer stop()
	syncBatch(t, r.Above)
	require.Positive(t, hits.Load())
	require.Equal(t, r.P, common.GetHeight())
	require.Zero(t, *charges)
	stop()
	syncBatch(t, r.Above)
	r.CheckTip(t, "reapplying batch after a native read fault")
}
