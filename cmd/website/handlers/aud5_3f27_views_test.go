package handlers

import (
	"encoding/json"
	"github.com/qwid-org/qwid-node/account"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestWalletRewardAmountsAndInvalidReply(t *testing.T) {
	resetAccountViewCaches(t)
	wl := newOpeningTestWallet(t)
	useNodeWallet(t, wl)
	node := startKeyNode(t, "{}")
	for _, valid := range []bool{true, false} {
		node.mu.Lock()
		node.accs = account.EncodePositions([]account.StakingPosition{{ID: 7, Accrued: 80, Entry: account.StakingEntry{Stake: 1, Rewards: 240}}})
		if !valid {
			node.accs = []byte("Timeout")
		}
		node.mu.Unlock()
		req := httptest.NewRequest("GET", "/api/account", nil)
		req = req.WithContext(contextWithSession(req.Context(), &Session{Username: "alice", Wallet: wl}))
		rec := httptest.NewRecorder()
		GetAccount(rec, req)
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
	wl := newOpeningTestWallet(t)
	useNodeWallet(t, wl)
	node := startKeyNode(t, "{}")
	for _, valid := range []bool{true, false} {
		node.mu.Lock()
		node.shis = account.EncodeStakingEvents([]account.StakingEvent{{Kind: account.EventStake, Height: 7, Amount: 300, ID: 2}}, []int64{0}, 0)
		if !valid {
			node.shis = []byte("Timeout")
		}
		node.mu.Unlock()
		req := httptest.NewRequest("GET", "/api/history", nil)
		req = req.WithContext(contextWithSession(req.Context(), &Session{Username: "alice", Wallet: wl}))
		rec := httptest.NewRecorder()
		GetHistory(rec, req)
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
