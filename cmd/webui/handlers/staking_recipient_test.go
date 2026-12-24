package handlers

import (
	"bytes"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// W1 (audit 2026-12-18): "Withdraw Rewards" on a delegated account given by
// its address signed an unstake. The signed transaction must be the same
// operation whichever form names the account.
func TestStakingSignsTheChosenOperationForEveryInputForm(t *testing.T) {
	wl := identityTestWallet(t)
	useWallet(t, wl)
	node := startKeyNodeStub(t, pubaWith(wl.Account1.Address.GetBytes(), wl.Account2.Address.GetBytes(), nil))
	post := func(action, amount, acc string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		ExecuteStaking(rec, httptest.NewRequest("POST", "/api/staking/execute", strings.NewReader(
			fmt.Sprintf(`{"action":%q,"amount":%q,"delegatedAccount":%q}`, action, amount, acc))))
		return rec
	}
	seven, reward := common.GetDelegatedAccountAddress(7), common.GetDelegatedAccountAddress(7+256)
	n := 0
	for _, c := range []struct {
		action, amount string
		to             common.Address
		units          int64
	}{
		{"stake", "1000000", seven, 1000000 * 1e8},
		{"unstake", "1", seven, -1e8},
		{"withdraw", "1", reward, -1e8},
	} {
		for _, in := range []string{"7", seven.Text(), fmt.Sprintf("0x%x", seven.GetBytes())} {
			if rec := post(c.action, c.amount, in); rec.Code != 200 {
				t.Fatalf("%s %s: %d %s", c.action, in, rec.Code, rec.Body)
			}
			sent := node.sent()
			if n++; len(sent) != n {
				t.Fatalf("%s %s: %d transactions sent, want %d", c.action, in, len(sent), n)
			}
			d := sent[n-1].TxData
			if !bytes.Equal(d.Recipient.GetBytes(), c.to.GetBytes()) || d.Amount != c.units {
				t.Errorf("%s with %s signed amount %d to %x, want %d to %x",
					c.action, in, d.Amount, d.Recipient.GetBytes(), c.units, c.to.GetBytes())
			}
		}
		for _, in := range []string{"263", reward.Text()} {
			if rec := post(c.action, c.amount, in); rec.Code != 400 {
				t.Errorf("%s with the reward account %s: %d, want 400", c.action, in, rec.Code)
			}
		}
	}
	if len(node.sent()) != n {
		t.Fatalf("a refused request was sent")
	}
}
