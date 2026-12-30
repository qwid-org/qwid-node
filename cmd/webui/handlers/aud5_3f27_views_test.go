package handlers

import (
	"encoding/json"
	"github.com/qwid-org/qwid-node/account"
	"github.com/stretchr/testify/require"
	"net/http"
	"testing"
)

func TestWalletRewardAmountsAndInvalidReply(t *testing.T) {
	resetAccountViewCaches(t)
	wl := identityTestWallet(t)
	useWallet(t, wl)
	node := startKeyNodeStub(t, "{}")
	for _, valid := range []bool{true, false} {
		node.mu.Lock()
		node.accs = account.EncodePositions([]account.StakingPosition{{ID: 7, Accrued: 80, Entry: account.StakingEntry{Stake: 1, Rewards: 240}}})
		if !valid {
			node.accs = []byte("Timeout")
		}
		node.mu.Unlock()
		rec := call(GetAccount, "GET", "/api/account", "")
		if !valid {
			require.Equal(t, http.StatusBadGateway, rec.Code)
			require.Contains(t, rec.Body.String(), "error")
			continue
		}
		require.Equal(t, http.StatusOK, rec.Code)
		var reply struct {
			Rows []StakingDetail `json:"stakingDetails"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &reply))
		require.Len(t, reply.Rows, 1)
		require.Equal(t, 0.00000240, reply.Rows[0].Settled)
		require.Equal(t, 0.00000080, reply.Rows[0].Accrued)
		require.Equal(t, 0.00000320, reply.Rows[0].Withdrawable)
	}
}

func TestHistoryReadsStakingPage(t *testing.T) {
	wl := identityTestWallet(t)
	useWallet(t, wl)
	node := startKeyNodeStub(t, "{}")
	for _, valid := range []bool{true, false} {
		node.mu.Lock()
		node.shis = account.EncodeStakingEvents([]account.StakingEvent{{Kind: account.EventStake, Height: 7, Amount: 300, ID: 2}}, []int64{0}, 0)
		if !valid {
			node.shis = []byte("Timeout")
		}
		node.mu.Unlock()
		rec := call(GetHistory, "GET", "/api/history", "")
		if !valid {
			require.Equal(t, http.StatusBadGateway, rec.Code)
			require.Contains(t, rec.Body.String(), "error")
			continue
		}
		require.Equal(t, http.StatusOK, rec.Code)
		var page struct {
			History []struct{ Action, Amount string }
			Next    string
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &page))
		require.Len(t, page.History, 1)
		require.Equal(t, "Staked", page.History[0].Action)
		require.Equal(t, "0.00000300", page.History[0].Amount)
		require.Equal(t, "0", page.Next)
	}
}

// The node refuses a wallet it does not know in words: the page shows them.
func TestAccountShowsNodeRefusal(t *testing.T) {
	resetAccountViewCaches(t)
	useWallet(t, identityTestWallet(t))
	node := startKeyNodeStub(t, "{}")
	node.mu.Lock()
	node.acct = []byte("Invalid signature")
	node.mu.Unlock()
	rec := call(GetAccount, "GET", "/api/account", "")
	require.Equal(t, http.StatusInternalServerError, rec.Code)
	require.Contains(t, rec.Body.String(), "the node answered: Invalid signature")
}
