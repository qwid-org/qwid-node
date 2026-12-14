package keyactions

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/stretchr/testify/require"
)

func TestRewardsLine(t *testing.T) {
	require.Equal(t, "Rewards: 0.00000240 QWD settled + 0.00000080 QWD accrued = 0.00000320 QWD withdrawable", RewardsLine(240, 80))
}
func TestPoolShareLine(t *testing.T) {
	require.Equal(t, "Your pool share: 1000 of 2000 (50.00%), worth 1.00000000 QWD + 1.23 ABC now", PoolShareLine(1000, 2000, 100000000, 123, "ABC", 2))
	require.Contains(t, PoolShareLine(math.MaxInt64-1, math.MaxInt64, 1, 1, "T", 0), "99.99%")
}
func TestStakingEventTexts(t *testing.T) {
	names := map[string]bool{}
	for kind := account.EventStake; kind <= account.EventLockUnlocked; kind++ {
		name := StakingEventText(account.StakingEvent{Kind: kind})
		require.NotContains(t, names, name)
		require.NotEqual(t, "Unknown staking event", name)
		names[name] = true
	}
	addr := [common.AddressLength]byte{33}
	rows, next, err := StakingHistoryPage(addr, 8, func(req []byte) []byte {
		require.Equal(t, "SHIS", string(req[:4]))
		require.Equal(t, addr[:], req[4:24])
		require.Equal(t, uint64(8), binary.LittleEndian.Uint64(req[24:]))
		require.Equal(t, uint16(100), binary.LittleEndian.Uint16(req[32:]))
		return account.EncodeStakingEvents([]account.StakingEvent{{Kind: account.EventLockReturned, ID: 3, Height: 30, Amount: 10}}, []int64{7}, 7)
	})
	require.NoError(t, err)
	require.EqualValues(t, 7, next)
	require.Len(t, rows, 1)
	require.Equal(t, "0.00000010", rows[0].Amount)
	_, _, err = StakingHistoryPage(addr, 0, func([]byte) []byte { return []byte("Timeout") })
	require.Error(t, err)
}

func TestNoPerBlockRewardRows(t *testing.T) {
	for _, dir := range []string{"gui/qtwidgets", "website/handlers", "webui/handlers", "explorer/handlers"} {
		files, err := filepath.Glob(filepath.Join("..", "cmd", dir, "*.go"))
		require.NoError(t, err)
		for _, file := range files {
			raw, err := os.ReadFile(file)
			require.NoError(t, err)
			for _, old := range []string{"GetHistoryUnconfirmedRewards", "StakingDetailsRetentionBlocks"} {
				require.NotContains(t, string(raw), old, file)
			}
		}
	}
}
