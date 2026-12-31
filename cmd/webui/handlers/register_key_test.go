package handlers

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/message"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

func identityTestWallet(t *testing.T) *wallet.Wallet {
	t.Helper()
	return newIdentityTestWallet(t, false)
}

func newIdentityTestWallet(t *testing.T, phrase bool) *wallet.Wallet {
	t.Helper()
	w := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	w.SetPassword("register-key-test-password")
	if phrase {
		p, err := wallet.NewMnemonic24()
		if err != nil {
			t.Fatal(err)
		}
		if err := w.SetMnemonic(p); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.GenerateIdentityAccounts(); err != nil {
		t.Fatalf("cannot build wallet: %v", err)
	}
	return &w
}

// keyNodeStub answers PUBA with puba, STAT with a height, decodes and
// records TRAN, and answers everything else "Timeout".
type keyNodeStub struct {
	encr []byte
	pend []byte
	vote []byte
	// voteLine: the last VOTE request's payload after its op code.
	voteLine []byte
	shis     []byte
	mu       sync.Mutex
	acct     []byte // ACCT answer, "Timeout" when nil
	accs     []byte // ACCS answer, "Timeout" when nil
	vals     []byte // VALS answer, "Timeout" when nil
	puba     string
	calls    map[string]int // requests per operation
	tran     []transactionsDefinition.Transaction
	// tranReply, when set, answers every TRAN and records nothing.
	tranReply []byte
}

func startKeyNodeStub(t *testing.T, puba string) *keyNodeStub {
	t.Helper()
	if statistics.GetStatsManager() == nil {
		statistics.InitStatsManager()
	}
	st := *statistics.GetStatsManager().Stats
	st.Height = 10
	statBytes, err := common.Marshal(st, common.StatDBPrefix)
	if err != nil {
		t.Fatal(err)
	}
	n := &keyNodeStub{puba: puba, calls: map[string]int{}}
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case msg := <-clientrpc.InRPC:
				line, _, _ := common.BytesWithLenToBytes(msg)
				op := ""
				if len(line) >= 4 {
					op = string(line[:4])
				}
				n.mu.Lock()
				n.calls[op]++
				n.mu.Unlock()
				reply := []byte("Timeout")
				switch op {
				case "ENCR":
					n.mu.Lock()
					if n.encr != nil {
						reply = n.encr
					}
					n.mu.Unlock()
				case "PUBA":
					n.mu.Lock()
					reply = []byte(n.puba)
					n.mu.Unlock()
				case "PEND":
					n.mu.Lock()
					reply = n.pend
					if reply == nil {
						reply = []byte("[]")
					}
					n.mu.Unlock()
				case "VOTE":
					n.mu.Lock()
					n.voteLine = append([]byte{}, line...)
					reply = n.vote
					n.mu.Unlock()
				case "SHIS":
					n.mu.Lock()
					reply = n.shis
					n.mu.Unlock()
				case "ADEX":
					reply = account.EncodeDexView(account.DexView{CoinPool: 100_000_000_000, TokenPool: 1_000_000, TotalShares: 1})
				case "GTBL":
					reply = common.LeftPadBytes(common.GetInt64ToBytesSC(500_000), 32)
				case "DETS":
					if len(line) == 24 {
						reply = append([]byte("AC"), account.Account{Address: [20]byte(line[4:]), Balance: 100_000_000}.ReplyBytes()...)
					}
				case "STAT":
					reply = statBytes
				case "ACCT", "ACCS", "VALS":
					if op == "ACCT" && len(line) == 24 {
						reply = account.Account{Address: [20]byte(line[4:])}.ReplyBytes()
					}
					n.mu.Lock()
					if r := map[string][]byte{"ACCT": n.acct, "ACCS": n.accs, "VALS": n.vals}[op]; r != nil {
						reply = r
					}
					n.mu.Unlock()
				case "TRAN":
					n.mu.Lock()
					override := n.tranReply
					n.mu.Unlock()
					if override != nil {
						reply = override
						break
					}
					reply = []byte("transaction rejected: undecodable")
					if ok, amsg := message.CheckValidMessage(line[4:]); ok {
						if tm, ok := amsg.(message.TransactionsMessage); ok {
							n.mu.Lock()
							n.tran = append(n.tran, tm.DecodeTransactionTopic().Transactions...)
							n.mu.Unlock()
							reply = []byte("transaction sent")
						}
					}
				}
				select {
				case clientrpc.OutRPC <- reply:
				case <-stop:
					return
				}
			case <-stop:
				return
			}
		}
	}()
	t.Cleanup(func() { stop <- struct{}{} })
	return n
}

func (n *keyNodeStub) sent() []transactionsDefinition.Transaction {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]transactionsDefinition.Transaction(nil), n.tran...)
}

func useWallet(t *testing.T, wl *wallet.Wallet) {
	t.Helper()
	saved := mainWallet.Load()
	mainWallet.Store(wl)
	t.Cleanup(func() { mainWallet.Store(saved) })
}

func pubaWith(primary, secondary []byte, spare []byte) string {
	resp := map[string]interface{}{}
	var addrs []map[string]interface{}
	if primary != nil {
		addrs = append(addrs, map[string]interface{}{"address": hex.EncodeToString(primary), "primary": true})
		resp["hasPrimary"] = true
	}
	if secondary != nil {
		addrs = append(addrs, map[string]interface{}{"address": hex.EncodeToString(secondary), "primary": false})
		resp["hasSecondary"] = true
	}
	resp["addresses"] = addrs
	if spare != nil {
		resp["spareCommit"] = hex.EncodeToString(spare)
	}
	b, _ := json.Marshal(resp)
	return string(b)
}

func call(h http.HandlerFunc, method, path, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
	return rec
}

// The web UI adds a key that is not the committed spare through a vouched
// registration: the preview names
// the key-register address, and the transaction sent carries the second key
// with its proof of possession, signed by the registered primary.
func TestWebUIRegisterKeySendsAVouchedRegistration(t *testing.T) {
	wl := identityTestWallet(t)
	useWallet(t, wl)
	node := startKeyNodeStub(t, pubaWith(wl.Account1.Address.GetBytes(), nil, nil))

	prev := call(RegistrationRecipient, "GET", "/api/registration-recipient", "")
	var p map[string]string
	_ = json.Unmarshal(prev.Body.Bytes(), &p)
	if p["recipient"] != common.KeyRegisterAddress.Text() || p["recipientHex"] != common.KeyRegisterAddress.GetHex() || p["kind"] != "vouched registration" {
		t.Fatalf("preview %v: the note must show the real recipient", p)
	}

	rec := call(RegisterKey, "POST", "/api/register-key", "{}")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	txs := node.sent()
	if len(txs) != 1 || !txs[0].IsVouchedRegistration() ||
		!bytes.Equal(txs[0].TxData.Pubkey.GetBytes(), wl.Account2.PublicKey.GetBytes()) || txs[0].SignatureSlot() != 1 {
		t.Fatalf("sent %d transactions; want one vouched registration of the secondary key signed by the primary", len(txs))
	}
	if err := txs[0].KeyPossessionRefusal(common.SigName(), common.SigName2()); err != nil {
		t.Fatalf("proof of possession: %v", err)
	}
}

// While the primary is paused a fresh account opens with its second key,
// naming the first as its partner (Task 1 review: the web UI never built
// that opening).
func TestWebUIOpensAnAccountWhileThePrimaryIsPaused(t *testing.T) {
	wl := identityTestWallet(t)
	useWallet(t, wl)
	p1, p2 := common.IsPaused(), common.IsPaused2()
	common.SetIsPaused(true, true)
	common.SetIsPaused(false, false)
	t.Cleanup(func() { common.SetIsPaused(p1, true); common.SetIsPaused(p2, false) })
	node := startKeyNodeStub(t, `{}`)

	rec := call(RegisterKey, "POST", "/api/register-key", "{}")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	txs := node.sent()
	if len(txs) != 1 || !txs[0].IsCommitmentRegistration() || txs[0].SignatureSlot() != 2 ||
		!bytes.Equal(txs[0].TxData.Pubkey.GetBytes(), wl.Account2.PublicKey.GetBytes()) {
		t.Fatal("want one opening carrying and signed by the secondary key")
	}
	var partner common.Address
	_ = partner.Init(txs[0].TxData.OptData[:common.AddressLength])
	if partner.ByteValue != wl.Account1.Address.ByteValue {
		t.Fatal("the opening must name the primary key as its partner")
	}
}

// A PUBA reply that does not parse says nothing about the identity's keys:
// nothing is sent.
func TestWebUIRegisterKeyRefusedWhenTheNodeDoesNotAnswer(t *testing.T) {
	wl := identityTestWallet(t)
	useWallet(t, wl)
	node := startKeyNodeStub(t, "Timeout")
	rec := call(RegisterKey, "POST", "/api/register-key", "{}")
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "did not say which keys are registered") {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if len(node.sent()) != 0 {
		t.Fatal("a registration was sent blind")
	}
}

// A send carries no key, whatever an old form posts.
func TestWebUISendCarriesNoKey(t *testing.T) {
	wl := identityTestWallet(t)
	useWallet(t, wl)
	node := startKeyNodeStub(t, pubaWith(wl.Account1.Address.GetBytes(), wl.Account2.Address.GetBytes(), nil))
	body := `{"recipient":"0x` + strings.Repeat("ab", common.AddressLength) + `","amount":1,"includePubKey":true,"usePrimaryEncryption":true}`
	rec := call(SendTransaction, "POST", "/api/send", body)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	txs := node.sent()
	if len(txs) != 1 || len(txs[0].TxData.Pubkey.GetBytes()) != 0 {
		t.Fatal("a transfer carried a public key")
	}
}

// The committed spare in force registers itself (pure, never voidable), even
// while the primary could vouch.
func TestWebUIRegisterKeySendsTheCommittedSparesOwnRegistration(t *testing.T) {
	wl := identityTestWallet(t)
	useWallet(t, wl)
	node := startKeyNodeStub(t, pubaWith(wl.Account1.Address.GetBytes(), nil, wl.Account2.Address.GetBytes()))
	rec := call(RegisterKey, "POST", "/api/register-key", "{}")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	txs := node.sent()
	if len(txs) != 1 || !txs[0].IsPureRegistration() || txs[0].IsVouchedRegistration() || txs[0].SignatureSlot() != 2 {
		t.Fatal("want the committed spare's pure registration, signed by itself")
	}
}

// A second press while the opening is not in a block yet sends nothing new.
func TestWebUIOpeningIsSentOnce(t *testing.T) {
	wl := identityTestWallet(t)
	useWallet(t, wl)
	t.Cleanup(func() {
		openingMu.Lock()
		delete(openingInFlight, wl.MainAddress.ByteValue)
		openingMu.Unlock()
	})
	node := startKeyNodeStub(t, `{}`)
	first := call(RegisterKey, "POST", "/api/register-key", "{}")
	second := call(RegisterKey, "POST", "/api/register-key", "{}")
	if first.Code != http.StatusOK || second.Code != http.StatusOK {
		t.Fatalf("status %d / %d", first.Code, second.Code)
	}
	if len(node.sent()) != 1 {
		t.Fatalf("%d openings sent, want 1", len(node.sent()))
	}
	var a, b map[string]string
	_ = json.Unmarshal(first.Body.Bytes(), &a)
	_ = json.Unmarshal(second.Body.Bytes(), &b)
	if a["txHash"] == "" || a["txHash"] != b["txHash"] {
		t.Fatal("the second press must answer the first opening's hash")
	}
}

// An escrow account of a phrase wallet opens with the partner only; "Set
// recovery commitment" then sends the commitment change carrying C.
func TestWebUIPolicyAccountOpensWithoutCAndSetsItAfterwards(t *testing.T) {
	wl := newIdentityTestWallet(t, true)
	useWallet(t, wl)
	t.Cleanup(func() {
		openingMu.Lock()
		delete(openingInFlight, wl.MainAddress.ByteValue)
		openingMu.Unlock()
	})
	node := startKeyNodeStub(t, `{}`)
	node.mu.Lock()
	node.acct = account.Account{Address: wl.MainAddress.ByteValue, TransactionDelay: common.MaxTransactionDelay}.ReplyBytes()
	node.mu.Unlock()
	if rec := call(RegisterKey, "POST", "/api/register-key", "{}"); rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	txs := node.sent()
	if len(txs) != 1 || !txs[0].IsCommitmentRegistration() || len(txs[0].TxData.OptData) != common.AddressLength {
		t.Fatal("an escrow account must open with the partner only")
	}

	// The opening applied: the primary is registered, the spare committed.
	node.mu.Lock()
	node.puba = pubaWith(wl.Account1.Address.GetBytes(), nil, wl.Account2.Address.GetBytes())
	node.tran = nil
	node.mu.Unlock()
	prev := call(RegistrationRecipient, "GET", "/api/registration-recipient", "")
	var p map[string]interface{}
	_ = json.Unmarshal(prev.Body.Bytes(), &p)
	if p["needsRecoveryCommitment"] != true {
		t.Fatalf("preview %v: the recovery commitment must be offered", p)
	}
	if rec := call(SetRecoveryCommitment, "POST", "/api/set-recovery-commitment", "{}"); rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	txs = node.sent()
	if len(txs) != 1 || !txs[0].IsCommitmentRegistration() || len(txs[0].TxData.OptData) != 2*common.AddressLength ||
		!bytes.Equal(txs[0].TxData.OptData[:common.AddressLength], wl.Account2.Address.GetBytes()) {
		t.Fatal("want the commitment change keeping the spare and carrying C")
	}
	if !transactionsDefinition.PaysHoldFee(txs[0], common.HeldTxFeePerWeek) {
		t.Fatal("the commitment change from an escrow account must pay its hold")
	}
}

func TestWebUIReportsNodeRefusals(t *testing.T) {
	wl := identityTestWallet(t)
	useWallet(t, wl)
	n := startKeyNodeStub(t, `{"error":"registry read failed"}`)
	if rec := call(GetPubKeyInfo, "GET", "/api/pubkey-info", ""); rec.Code != http.StatusBadGateway {
		t.Fatalf("PUBA: %d %s", rec.Code, rec.Body.String())
	}
	n.mu.Lock()
	n.puba = pubaWith(wl.Account1.Address.GetBytes(), nil, wl.Account2.Address.GetBytes())
	n.pend = []byte("Timeout")
	n.vote = []byte("only the mining wallet can vote")
	n.mu.Unlock()
	if rec := call(SetRecoveryCommitment, "POST", "/api/set-recovery-commitment", "{}"); rec.Code == http.StatusOK || !strings.Contains(rec.Body.String(), "pending transactions") || len(n.sent()) != 0 {
		t.Fatalf("PEND: %d %s", rec.Code, rec.Body.String())
	}
	vote := func() *httptest.ResponseRecorder { return call(Vote, "POST", "/api/vote", `{"action":"pausePrimary"}`) }
	if rec := vote(); rec.Code == http.StatusOK || !strings.Contains(rec.Body.String(), "only the mining wallet") {
		t.Fatalf("VOTE: %d %s", rec.Code, rec.Body.String())
	}
	n.mu.Lock()
	n.vote = []byte("Voting for new encryption is successful")
	n.mu.Unlock()
	if rec := vote(); rec.Code != http.StatusOK {
		t.Fatalf("accepted vote: %d %s", rec.Code, rec.Body.String())
	}
}
