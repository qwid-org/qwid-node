package handlers

import (
	"bytes"
	"encoding/hex"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// A send naming a multisig transaction is an approval: one whose recipient is
// a delegated or reward account, or that carries a lock, is a staking
// transaction nodes refuse to carry a multisig hash. The send handler refuses
// it before any node call, quote or not; plain stakes, unstakes and reward
// withdrawals, a locked stake and an ordinary approval still go.
func TestSendRefusesMultisigHashOnStakingTarget(t *testing.T) {
	wl := identityTestWallet(t)
	useWallet(t, wl)
	node := startKeyNodeStub(t, pubaWith(wl.Account1.Address.GetBytes(), wl.Account2.Address.GetBytes(), nil))
	ms := strings.Repeat("cd", common.HashLength)
	hexOf := func(n int16) string {
		a := common.GetDelegatedAccountAddress(n)
		return hex.EncodeToString(a.GetBytes())
	}
	send := func(body string) (int, string) {
		rec := httptest.NewRecorder()
		SendTransaction(rec, httptest.NewRequest("POST", "/api/send", strings.NewReader(body)))
		return rec.Code, rec.Body.String()
	}
	calls := func() int {
		node.mu.Lock()
		defer node.mu.Unlock()
		n := 0
		for _, c := range node.calls {
			n += c
		}
		return n
	}

	for _, target := range []string{
		`"recipient":"7","amount":"0"`,
		`"recipient":"0x` + hexOf(255) + `","amount":"0"`,
		`"recipient":"0x` + hexOf(256) + `","amount":"0"`,
		`"recipient":"0x` + hexOf(263) + `","amount":"0"`,
		`"recipient":"0x` + hexOf(511) + `","amount":"0"`,
		`"recipient":"7","amount":"1","lockedAmount":"1","releasePerBlock":"1"`,
		`"recipient":"0x` + strings.Repeat("ab", 20) + `","amount":"1","lockedAmount":"1","releasePerBlock":"1"`,
	} {
		for _, quote := range []string{``, `,"quote":true`} {
			body := `{` + target + `,"multiSigTxHash":"` + ms + `"` + quote + `}`
			if code, out := send(body); code != 400 || !strings.Contains(out, "Multisig: a multisig approval cannot stake") {
				t.Errorf("%s: %d %s, want 400 naming the multisig approval", body, code, out)
			}
		}
	}
	if n := calls(); n != 0 {
		t.Fatalf("refused sends called the node %d times: %v", n, node.calls)
	}

	to := `"recipient":"0x` + strings.Repeat("ab", 20) + `"`
	if code, out := send(`{` + to + `,"amount":"0","multiSigTxHash":"` + ms + `"}`); code != 200 {
		t.Fatalf("ordinary approval: %d %s", code, out)
	}
	if code, out := send(`{"recipient":"7","amount":"1","lockedAmount":"1","releasePerBlock":"1"}`); code != 200 {
		t.Fatalf("locked stake without a multisig hash: %d %s", code, out)
	}
	for _, action := range []string{
		`"action":"stake","amount":"1000000"`,
		`"action":"unstake","amount":"1"`,
		`"action":"withdraw","amount":"1"`,
	} {
		rec := httptest.NewRecorder()
		ExecuteStaking(rec, httptest.NewRequest("POST", "/api/staking/execute",
			strings.NewReader(`{`+action+`,"delegatedAccount":"7","multiSigTxHash":"`+ms+`"}`)))
		if rec.Code != 200 {
			t.Fatalf("%s: %d %s", action, rec.Code, rec.Body.String())
		}
	}

	sent := node.sent()
	if len(sent) != 5 {
		t.Fatalf("sent %d transactions, want 5", len(sent))
	}
	if !sent[0].IsApproval() || hex.EncodeToString(sent[0].TxParam.MultiSignTx.GetBytes()) != ms {
		t.Fatalf("the ordinary approval was sent without its hash: %+v", sent[0].TxParam)
	}
	for _, tx := range sent[1:] {
		if tx.IsApproval() {
			t.Fatalf("a staking transaction was sent with a multisig hash: %+v", tx)
		}
	}
	reward := common.GetDelegatedAccountAddress(7 + 256)
	if !bytes.Equal(sent[4].TxData.Recipient.GetBytes(), reward.GetBytes()) || sent[4].TxData.Amount != -100000000 {
		t.Fatalf("withdrawal sent as %+v", sent[4].TxData)
	}
}
