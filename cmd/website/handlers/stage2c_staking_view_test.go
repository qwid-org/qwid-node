package handlers

import (
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
)

// Stage 2C, task 10: the website's staking view names whose each lock is -
// a lock another address made says it does not count toward operatorship
// and when a scheme break would return it - and the account's recorded
// operator change with its height.
func TestWebsiteStakingViewShowsLocksAndOperatorChange(t *testing.T) {
	wl := newOpeningTestWallet(t)
	useNodeWallet(t, wl)
	node := startKeyNode(t, `{}`)
	var grantor [common.AddressLength]byte
	grantor[0] = 0x33
	da := common.GetDelegatedAccountAddress(2)
	sa := account.StakingAccount{
		StakedBalance: 1000, LockedAmount: []int64{600}, ReleasePerBlock: []int64{1}, LockedInitBlock: []int64{5},
		LockSender: []common.Address{{ByteValue: grantor}}, LockSlots: []byte{2},
		Address: wl.MainAddress.ByteValue, DelegatedAccount: da.ByteValue,
	}
	blob := append(sa.Marshal(), common.GetByteInt64(595)...)
	pend := strings.Repeat("00", common.AddressLength)
	vals, _ := json.Marshal(map[string]interface{}{"validators": []map[string]interface{}{
		{"id": 2, "operatorAddress": hex.EncodeToString(grantor[:]), "pendingOperatorAddress": pend, "pendingOperatorFrom": 700},
	}})
	node.mu.Lock()
	node.acct = account.Account{Address: wl.MainAddress.ByteValue, Balance: 5}.Marshal()
	node.accs = append(common.GetByteInt32(1), common.BytesToLenAndBytes(blob)...)
	node.vals = vals
	node.mu.Unlock()

	req := httptest.NewRequest("GET", "/api/account", nil)
	req = req.WithContext(contextWithSession(req.Context(), &Session{Username: "alice", Wallet: wl}))
	rec := httptest.NewRecorder()
	GetAccount(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		LockedAmount   float64 `json:"lockedAmount"`
		StakingDetails []struct {
			Locked              float64 `json:"locked"`
			PendingOperatorFrom int64   `json:"pendingOperatorFrom"`
			OperatorNote        string  `json:"operatorNote"`
			Locks               []struct {
				Sender string `json:"sender"`
				Own    bool   `json:"own"`
				Note   string `json:"note"`
			} `json:"locks"`
		} `json:"stakingDetails"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.StakingDetails) != 1 || resp.LockedAmount != account.Int64toFloat64(595) {
		t.Fatalf("account %s", rec.Body.String())
	}
	d := resp.StakingDetails[0]
	if d.PendingOperatorFrom != 700 || !strings.Contains(d.OperatorNote, "no operator from block 700") {
		t.Fatalf("operator change %+v", d)
	}
	if len(d.Locks) != 1 || d.Locks[0].Own || d.Locks[0].Sender != hex.EncodeToString(grantor[:]) ||
		!strings.Contains(d.Locks[0].Note, "does not count toward your operatorship") ||
		!strings.Contains(d.Locks[0].Note, "returns to") {
		t.Fatalf("locks %+v", d.Locks)
	}
}
