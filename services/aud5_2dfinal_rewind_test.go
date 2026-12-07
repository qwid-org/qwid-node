package services

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/stretchr/testify/require"
)

// Stage 2D final review I-2: a rewind compares the state root recomputed
// over the loaded native state with SC+target (blocks.RewindEVMState). The
// check inside the EVM store (PrepareRewind) sees only the EVM state; this
// one is what turns a rewind onto a native snapshot that does not belong to
// the target into a stop. Here the accounts snapshot at the target decodes,
// passes the supply invariant (one base unit moves between two accounts, so
// the target is still chosen) and loads - and is not the target's state.
func TestRewindOntoAlteredNativeSnapshotIsFatal(t *testing.T) {
	r := newWiredRun(t, 4)
	key := append(append([]byte{}, common.AccountsDBPrefix[:]...), common.GetByteInt64(r.P)...)
	b, err := database.MainDB.Get(key)
	require.NoError(t, err)
	var snap account.AccountsType
	require.NoError(t, snap.Unmarshal(b))
	var from, to [common.AddressLength]byte
	found := 0
	for a, acc := range snap.AllAccounts {
		switch {
		case found == 0 && acc.Balance > 0:
			from = a
			found++
		case found == 1:
			to = a
			found++
		}
	}
	require.Equal(t, 2, found, "setup: the snapshot at P needs two accounts, one funded")
	f, g := snap.AllAccounts[from], snap.AllAccounts[to]
	f.Balance--
	g.Balance++
	snap.AllAccounts[from], snap.AllAccounts[to] = f, g
	require.NoError(t, database.MainDB.Put(key, snap.Marshal()))
	require.NoError(t, account.CheckSnapshotsLoadable(r.P), "setup: the altered snapshot must still load")
	delta, err := SupplyInvariantDelta(r.P)
	require.NoError(t, err)
	require.Zero(t, delta, "setup: the altered snapshot must keep the supply invariant")

	before := wiredchain.EVMDump(t)
	fatal := recordFatal(t)

	ResetAccountsAndBlocksSync(r.P)

	require.Len(t, *fatal, 1, "a rewind onto a native state that is not the target's did not stop")
	require.Contains(t, (*fatal)[0], "does not match SC")
	wiredchain.RequireSameEVMDump(t, before, wiredchain.EVMDump(t), "a rewind refused by the SC comparison")
	blocks.StateMutex.Lock()
	e := blocks.State.Height()
	blocks.StateMutex.Unlock()
	require.Equal(t, r.Tip(), e, "the EVM store left E")
	for h := r.P + 1; h <= r.Tip(); h++ {
		_, err := blocks.LoadBlock(h)
		require.NoError(t, err, "block %d was removed", h)
	}
}
