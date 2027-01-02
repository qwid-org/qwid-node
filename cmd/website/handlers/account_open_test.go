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

func newOpeningTestWallet(t *testing.T) *wallet.Wallet {
	t.Helper()
	w := wallet.EmptyWallet(0, common.SigName(), common.SigName2())
	w.SetPassword("opening-test-password")
	if err := w.GenerateIdentityAccounts(); err != nil {
		t.Fatalf("cannot build wallet: %v", err)
	}
	return &w
}

// An identity that already has spare cover needs nothing.
func TestAccountNeedsOpening(t *testing.T) {
	var spare common.Address
	spare.ByteValue[0] = 1
	cases := []struct {
		name string
		keys wallet.RegisteredKeys
		want bool
	}{
		{"fresh", wallet.RegisteredKeys{}, true},
		{"primary only", wallet.RegisteredKeys{HasPrimary: true, AnyPrimary: true}, true},
		{"spare committed", wallet.RegisteredKeys{HasPrimary: true, AnyPrimary: true, SpareCommit: spare}, false},
		{"spare pending", wallet.RegisteredKeys{HasPrimary: true, AnyPrimary: true, SparePending: spare}, false},
		{"both keys", wallet.RegisteredKeys{HasPrimary: true, HasSecondary: true, AnyPrimary: true, AnySecondary: true}, false},
	}
	for _, c := range cases {
		if got := accountNeedsOpening(c.keys); got != c.want {
			t.Errorf("%s: accountNeedsOpening = %v, want %v", c.name, got, c.want)
		}
	}
}

// keyNode is a node for the key handlers: PUBA answers puba, STAT a height,
// DETS nothing (no account record), TRAN is decoded and recorded.
type keyNode struct {
	shis []byte
	mu   sync.Mutex
	puba string
	acct []byte // DETS answer for an account ("AC" + record), none when nil
	accs []byte // ACCS answer, "Timeout" when nil
	vals []byte // VALS answer, "Timeout" when nil
	tran []transactionsDefinition.Transaction
	ops  []string
	// tranReply, when set, answers every TRAN and records nothing.
	tranReply []byte
	// during, when set, runs after the reply is chosen and before it is
	// sent, so a test can change the registry between two steps of one request.
	during func(op string)
}

func startKeyNode(t *testing.T, puba string) *keyNode {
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
	n := &keyNode{puba: puba}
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
				n.ops = append(n.ops, op)
				n.mu.Unlock()
				reply := []byte("Timeout")
				switch op {
				case "PEND":
					reply = []byte("[]")
				case "PUBA":
					n.mu.Lock()
					reply = []byte(n.puba)
					n.mu.Unlock()
				case "SHIS":
					n.mu.Lock()
					reply = n.shis
					n.mu.Unlock()
				case "ADEX":
					reply = account.EncodeDexView(account.DexView{CoinPool: 100_000_000_000, TokenPool: 1_000_000, TotalShares: 1})
				case "GTBL":
					reply = common.LeftPadBytes(common.GetInt64ToBytesSC(500_000), 32)
				case "STAT":
					reply = statBytes
				case "TIPS":
					reply = common.TipReply(2, st.Height)
				case "ACCS", "VALS":
					n.mu.Lock()
					if r := map[string][]byte{"ACCS": n.accs, "VALS": n.vals}[op]; r != nil {
						reply = r
					}
					n.mu.Unlock()
				case "DETS":
					n.mu.Lock()
					if len(line) == 24 {
						reply = append([]byte("AC"), account.Account{Address: [20]byte(line[4:])}.ReplyBytes()...)
					}
					if n.acct != nil {
						reply = append([]byte("AC"), n.acct...)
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
							d := tm.DecodeTransactionTopic()
							n.mu.Lock()
							n.tran = append(n.tran, d.Transactions...)
							n.mu.Unlock()
							reply = []byte("transaction sent")
						}
					}
				}
				n.mu.Lock()
				during := n.during
				n.mu.Unlock()
				if during != nil {
					during(op)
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

func (n *keyNode) sent() []transactionsDefinition.Transaction {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]transactionsDefinition.Transaction(nil), n.tran...)
}

// useNodeWallet makes w the wallet that signs this process's RPC requests.
func useNodeWallet(t *testing.T, w *wallet.Wallet) {
	t.Helper()
	old := NodeWallet
	NodeWallet = w
	t.Cleanup(func() { NodeWallet = old })
}

func pubaJSON(keys map[string]bool, spare string) string {
	var addrs []map[string]interface{}
	resp := map[string]interface{}{}
	for a, primary := range keys {
		addrs = append(addrs, map[string]interface{}{"address": a, "primary": primary})
		if primary {
			resp["hasPrimary"] = true
		} else {
			resp["hasSecondary"] = true
		}
	}
	resp["addresses"] = addrs
	if spare != "" {
		resp["spareCommit"] = spare
	}
	b, _ := json.Marshal(resp)
	return string(b)
}

// aliceHolds registers the account postAs sends as, holding w: an opening is
// recorded under the session's account (REV5-7).
func aliceHolds(t *testing.T, w *wallet.Wallet) {
	t.Helper()
	newEmailTestEnv(t)
	if err := Users.Create("alice", "password123", "wd-alice", w.MainAddress.GetHex(), "alice@example.com"); err != nil {
		t.Fatal(err)
	}
}

func postAs(w *wallet.Wallet, path, body string, h http.HandlerFunc) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	req = req.WithContext(contextWithSession(req.Context(), &Session{Username: "alice", Wallet: w}))
	rec := httptest.NewRecorder()
	h(rec, req)
	return rec
}

// "Register key" on an opened account whose second key is not the committed
// spare: a vouched registration of it, signed by the registered primary, with a proof of possession, to the
// key-register address - never a key on another transaction.
func TestRegisterKeyHandlerSendsAVouchedRegistration(t *testing.T) {
	wl := newOpeningTestWallet(t)
	useNodeWallet(t, wl)
	node := startKeyNode(t, pubaJSON(map[string]bool{hex.EncodeToString(wl.Account1.Address.GetBytes()): true}, ""))

	rec := postAs(wl, "/api/register-key", `{}`, RegisterKey)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	txs := node.sent()
	if len(txs) != 1 {
		t.Fatalf("%d transactions sent, want 1", len(txs))
	}
	tx := txs[0]
	if !tx.IsVouchedRegistration() || !bytes.Equal(tx.TxData.Pubkey.GetBytes(), wl.Account2.PublicKey.GetBytes()) {
		t.Fatal("not a vouched registration of the secondary key")
	}
	if err := tx.KeyPossessionRefusal(common.SigName(), common.SigName2()); err != nil {
		t.Fatalf("proof of possession: %v", err)
	}
	if tx.SignatureSlot() != 1 || !bytes.Equal(tx.TxParam.Sender.GetBytes(), wl.MainAddress.GetBytes()) {
		t.Fatal("must be sent by the identity, signed by its registered primary key")
	}
}

// A fresh account's first transaction sends its opening first (and the user
// repeats the action): the identity key of the live slot, the partner id.
// The send request's old "includePubKey" field changes nothing.
func TestFirstSendOpensTheAccount(t *testing.T) {
	wl := newOpeningTestWallet(t)
	useNodeWallet(t, wl)
	aliceHolds(t, wl)
	node := startKeyNode(t, `{}`)
	body := `{"recipient":"0x` + strings.Repeat("ab", common.AddressLength) + `","amount":1,"includePubKey":true}`
	rec := postAs(wl, "/api/send", body, SendTransaction)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	txs := node.sent()
	if len(txs) != 1 {
		t.Fatalf("%d transactions sent, want the opening only", len(txs))
	}
	tx := txs[0]
	if !tx.IsCommitmentRegistration() || tx.TxData.Amount != 0 {
		t.Fatal("the first transaction must be the opening")
	}
	var partner common.Address
	_ = partner.Init(tx.TxData.OptData[:common.AddressLength])
	if !common.ProvesIdentity(wl.MainAddress, tx.TxData.Pubkey.Address, partner) {
		t.Fatal("the opening's key and partner do not make the account's address")
	}
}

// An open account's send carries no key, whatever the request says.
func TestSendCarriesNoKey(t *testing.T) {
	wl := newOpeningTestWallet(t)
	useNodeWallet(t, wl)
	node := startKeyNode(t, pubaJSON(map[string]bool{
		hex.EncodeToString(wl.Account1.Address.GetBytes()): true,
		hex.EncodeToString(wl.Account2.Address.GetBytes()): false,
	}, ""))
	node.mu.Lock()
	node.acct = account.Account{Address: wl.MainAddress.ByteValue, Balance: 1e12}.ReplyBytes()
	node.mu.Unlock()
	body := `{"recipient":"0x` + strings.Repeat("ab", common.AddressLength) + `","amount":1,"includePubKey":true}`
	rec := postAs(wl, "/api/send", body, SendTransaction)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if len(node.sent()) != 1 {
		t.Fatalf("%d transactions sent, want the transfer", len(node.sent()))
	}
	for _, tx := range node.sent() {
		if len(tx.TxData.Pubkey.GetBytes()) != 0 {
			t.Fatal("a transfer carried a public key")
		}
	}
}

// "Register key" of the committed spare in force: its own pure registration,
// signed by itself (never voidable), even while the primary could vouch.
func TestRegisterKeyHandlerSendsTheCommittedSparesOwnRegistration(t *testing.T) {
	wl := newOpeningTestWallet(t)
	useNodeWallet(t, wl)
	node := startKeyNode(t, pubaJSON(map[string]bool{hex.EncodeToString(wl.Account1.Address.GetBytes()): true},
		hex.EncodeToString(wl.Account2.Address.GetBytes())))
	rec := postAs(wl, "/api/register-key", `{}`, RegisterKey)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	txs := node.sent()
	if len(txs) != 1 || !txs[0].IsPureRegistration() || txs[0].IsVouchedRegistration() || txs[0].SignatureSlot() != 2 ||
		!bytes.Equal(txs[0].TxData.Pubkey.GetBytes(), wl.Account2.PublicKey.GetBytes()) {
		t.Fatal("want the committed spare's pure registration, signed by itself")
	}
}

func TestWebsiteSetsFileBackedRecoveryCommitment(t *testing.T) {
	wl := newOpeningTestWallet(t)
	useNodeWallet(t, wl)
	if err := wl.EnableFileRecovery(); err != nil {
		t.Fatal(err)
	}
	n := startKeyNode(t, pubaJSON(map[string]bool{wl.Account1.Address.GetHex(): true}, wl.Account2.Address.GetHex()))
	rec := postAs(wl, "/api/set-recovery-commitment", "{}", SetRecoveryCommitment)
	if rec.Code != http.StatusOK {
		t.Fatalf("%d: %s", rec.Code, rec.Body.String())
	}
	txs := n.sent()
	c, err := wl.RecoveryCommitmentAddress(0)
	if err != nil || len(txs) != 1 || !txs[0].IsCommitmentRegistration() || !bytes.Equal(txs[0].TxData.OptData, append(wl.Account2.Address.GetBytes(), c.GetBytes()...)) {
		t.Fatal("incorrect commitment change", err)
	}
}
