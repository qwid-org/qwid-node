package handlers

import (
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/keyactions"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Stage 2C, task 10: a malformed policy is refused by the web UI itself,
// with the node's words, before anything is signed or sent.
func TestWebUIModifyEscrowRefusesAMalformedPolicyLocally(t *testing.T) {
	wl := identityTestWallet(t)
	useWallet(t, wl)
	node := startKeyNodeStub(t, pubaWith(wl.Account1.Address.GetBytes(), wl.Account2.Address.GetBytes(), nil))
	signer := strings.Repeat("ab", common.AddressLength)
	var a [common.AddressLength]byte
	b, _ := hex.DecodeString(signer)
	copy(a[:], b)
	want := account.PolicyShapeRefusal(0, 1, [][common.AddressLength]byte{a, a}).Error()

	rec := call(ModifyEscrow, "POST", "/api/escrow/modify",
		`{"escrowDelay":0,"multiSigNumber":1,"multiSigAddresses":"0x`+signer+`, `+common.AddressText(a)+`"}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), want) {
		t.Fatalf("status %d %s: want 400 with %q", rec.Code, rec.Body.String(), want)
	}
	rec = call(ModifyEscrow, "POST", "/api/escrow/modify", `{"escrowDelay":0,"multiSigNumber":0}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "no policy") {
		t.Fatalf("an empty policy: status %d %s", rec.Code, rec.Body.String())
	}
	if n := len(node.sent()); n != 0 {
		t.Fatalf("%d malformed policies reached the node", n)
	}

	// A valid policy is sent, and the answer says when it takes force.
	rec = call(ModifyEscrow, "POST", "/api/escrow/modify", `{"escrowDelay":100,"multiSigNumber":0}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "60480 blocks (~1 week)") {
		t.Fatalf("valid policy: status %d %s", rec.Code, rec.Body.String())
	}
	if txs := node.sent(); len(txs) != 1 || txs[0].TxData.EscrowTransactionsDelay != 100 {
		t.Fatalf("sent %d transactions, want the escrow policy", len(txs))
	}
}

// The cancel action sends the policy cancel only while a policy is pending.
func TestWebUICancelPendingPolicy(t *testing.T) {
	wl := identityTestWallet(t)
	useWallet(t, wl)
	node := startKeyNodeStub(t, pubaWith(wl.Account1.Address.GetBytes(), wl.Account2.Address.GetBytes(), nil))
	node.mu.Lock()
	node.acct = account.Account{Address: wl.MainAddress.ByteValue, Balance: 1e9}.ReplyBytes()
	node.mu.Unlock()

	rec := call(CancelPendingPolicy, "POST", "/api/escrow/cancel-pending", `{}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "no pending policy") {
		t.Fatalf("nothing pending: status %d %s", rec.Code, rec.Body.String())
	}
	if len(node.sent()) != 0 {
		t.Fatal("a cancel was sent with nothing pending")
	}

	node.mu.Lock()
	node.acct = account.Account{Address: wl.MainAddress.ByteValue, Balance: 1e9,
		PendingTransactionDelay: 50, PolicyPendingHeight: 8}.ReplyBytes()
	node.mu.Unlock()
	rec = call(CancelPendingPolicy, "POST", "/api/escrow/cancel-pending", `{}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d %s", rec.Code, rec.Body.String())
	}
	txs := node.sent()
	if len(txs) != 1 || !transactionsDefinition.IsPolicyCancel(txs[0]) {
		t.Fatalf("sent %d transactions, want one policy cancel", len(txs))
	}
}

// The account view carries the pending policy with its maturity height and,
// per staking position, whose each lock is and the recorded operator change.
func TestWebUIAccountShowsPendingPolicyLocksAndOperatorChange(t *testing.T) {
	resetAccountViewCaches(t)
	wl := identityTestWallet(t)
	useWallet(t, wl)
	node := startKeyNodeStub(t, pubaWith(wl.Account1.Address.GetBytes(), wl.Account2.Address.GetBytes(), nil))
	var grantor [common.AddressLength]byte
	grantor[0] = 0x22

	position := account.StakingPosition{ID: 3, Locked: 595, Entry: account.StakingEntry{Stake: 1000, Locks: []account.Lock{{Amount: 600, Release: 1, InitBlock: 5, Sender: grantor, Slots: 1}}}}
	pend := strings.Repeat("cd", common.AddressLength)
	vals, _ := json.Marshal(map[string]interface{}{"validators": []map[string]interface{}{
		{"id": 3, "operatorAddress": strings.Repeat("ab", common.AddressLength), "pendingOperatorAddress": pend, "pendingOperatorFrom": 9000},
	}})
	node.mu.Lock()
	node.acct = account.Account{Address: wl.MainAddress.ByteValue, PendingMultiSignNumber: 1,
		PendingMultiSignAddresses: [][common.AddressLength]byte{grantor}, PolicyPendingHeight: 4}.ReplyBytes()
	node.accs = account.EncodePositions([]account.StakingPosition{position})
	node.vals = vals
	node.mu.Unlock()

	rec := call(GetAccount, "GET", "/api/account", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		PendingPolicy *struct {
			TakesForceAt int64  `json:"takesForceAt"`
			Note         string `json:"note"`
		} `json:"pendingPolicy"`
		StakingDetails []struct {
			DelegatedAccount    int     `json:"delegatedAccount"`
			DelegatedAddress    string  `json:"delegatedAddress"`
			Locked              float64 `json:"locked"`
			PendingOperator     string  `json:"pendingOperator"`
			PendingOperatorFrom int64   `json:"pendingOperatorFrom"`
			OperatorNote        string  `json:"operatorNote"`
			Locks               []struct {
				Sender          string `json:"sender"`
				Own             bool   `json:"own"`
				ReturnableUntil int64  `json:"returnableUntil"`
			} `json:"locks"`
		} `json:"stakingDetails"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.PendingPolicy == nil || resp.PendingPolicy.TakesForceAt != 4+common.RecoveryCommitMaturityBlocks ||
		!strings.Contains(resp.PendingPolicy.Note, "Fees follow the policy in force") {
		t.Fatalf("pending policy %+v", resp.PendingPolicy)
	}
	if len(resp.StakingDetails) != 1 {
		t.Fatalf("staking details %s", rec.Body.String())
	}
	d := resp.StakingDetails[0]
	if d.DelegatedAccount < 1 || d.DelegatedAddress != common.AddressText(common.GetDelegatedAccountAddress(int16(d.DelegatedAccount)).ByteValue) {
		t.Fatalf("the position does not name its delegated account by number: %+v", d)
	}
	if d.PendingOperator != pend || d.PendingOperatorFrom != 9000 || d.Locked != account.Int64toFloat64(595) ||
		!strings.Contains(d.OperatorNote, "block 9000") {
		t.Fatalf("staking detail %+v", d)
	}
	if len(d.Locks) != 1 || d.Locks[0].Own || d.Locks[0].Sender != common.AddressText(grantor) ||
		d.Locks[0].ReturnableUntil != 5+common.RecoveryCommitMaturityBlocks {
		t.Fatalf("locks %+v", d.Locks)
	}
}

// Fix round 1: the cancel route changes state, so it refuses GET.
func TestWebUICancelPendingPolicyRefusesGET(t *testing.T) {
	rec := call(CancelPendingPolicy, "GET", "/api/escrow/cancel-pending", "")
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET answered %d, want 405", rec.Code)
	}
}

// Fix round 1: the page's stage 2C texts come with the account reply, from
// the Go constants; STAT and VALS are read once per block interval.
func TestWebUIAccountServesTextsAndCachesNodeViews(t *testing.T) {
	resetAccountViewCaches(t)
	wl := identityTestWallet(t)
	useWallet(t, wl)
	node := startKeyNodeStub(t, `{}`)
	node.mu.Lock()
	node.acct = account.Account{Address: wl.MainAddress.ByteValue}.ReplyBytes()
	node.accs = account.EncodePositions(nil)
	node.vals = []byte(`{"validators":[]}`)
	node.mu.Unlock()
	var resp struct {
		Texts map[string]string `json:"texts"`
	}
	for i := 0; i < 5; i++ {
		rec := call(GetAccount, "GET", "/api/account", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d %s", rec.Code, rec.Body.String())
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
	}
	for k, v := range keyactions.UITexts() {
		if resp.Texts[k] != v {
			t.Errorf("text %q = %q, want %q", k, resp.Texts[k], v)
		}
	}
	node.mu.Lock()
	stat, vals := node.calls["STAT"], node.calls["VALS"]
	node.mu.Unlock()
	if stat != 1 || vals != 1 {
		t.Fatalf("%d STAT and %d VALS for five views, want 1 each", stat, vals)
	}
}
