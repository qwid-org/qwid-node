package handlers

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// A node reply is not trusted to be text: a hostile node, or anyone on a
// non-loopback RPC link, could put markup in it, and the page runs with the
// unlocked wallet. Each view handler passes on only typed, validated values.

const nodeMarkup = `<img src=x onerror=alert(1)>`

// nodeAnswers answers every RPC with reply(op, line) until the test ends.
func nodeAnswers(t *testing.T, reply func(op string, line []byte) []byte) {
	t.Helper()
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
				select {
				case clientrpc.OutRPC <- reply(op, line):
				case <-stop:
					return
				}
			case <-stop:
				return
			}
		}
	}()
	t.Cleanup(func() { stop <- struct{}{} })
}

// markupIn returns the first string of a JSON reply that could open a tag,
// or "".
func markupIn(t *testing.T, body []byte) string {
	t.Helper()
	var v interface{}
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("reply is not JSON: %s", body)
	}
	var walk func(interface{}) string
	walk = func(v interface{}) string {
		switch x := v.(type) {
		case string:
			if strings.ContainsAny(x, "<>\"'") {
				return x
			}
		case []interface{}:
			for _, e := range x {
				if s := walk(e); s != "" {
					return s
				}
			}
		case map[string]interface{}:
			for k, e := range x {
				if strings.ContainsAny(k, "<>\"'") {
					return k
				}
				if s := walk(e); s != "" {
					return s
				}
			}
		}
		return ""
	}
	return walk(v)
}

// nodeReplyCase runs h once per node reply and fails on any markup it passes on.
func nodeReplyCase(t *testing.T, op string, h http.HandlerFunc, path string, replies map[string]string) {
	t.Helper()
	var mu sync.Mutex
	current := ""
	nodeAnswers(t, func(got string, _ []byte) []byte {
		mu.Lock()
		defer mu.Unlock()
		if got == op {
			return []byte(current)
		}
		return []byte("Timeout")
	})
	for name, reply := range replies {
		mu.Lock()
		current = reply
		mu.Unlock()
		rec := call(h, "GET", path, "")
		if s := markupIn(t, rec.Body.Bytes()); s != "" {
			t.Errorf("%s: the handler passed on node markup %q (status %d)", name, s, rec.Code)
		}
	}
}

func TestPeersViewPassesNoNodeMarkup(t *testing.T) {
	useWallet(t, identityTestWallet(t))
	nodeReplyCase(t, "PEER", GetPeers, "/api/peers", map[string]string{
		"connected ip":    `{"connectedPeers":[{"ip":"` + nodeMarkup + `","trustLevel":1,"isNodePeer":true,"topics":["sync"]}],"peerCount":1}`,
		"connected topic": `{"connectedPeers":[{"ip":"10.0.0.1","trustLevel":1,"topics":["sync","` + nodeMarkup + `"]}],"peerCount":1}`,
		"connected extra": `{"connectedPeers":[{"ip":"10.0.0.1","trustLevel":1,"topics":["sync"],"note":"` + nodeMarkup + `"}],"peerCount":1}`,
		"banned ip":       `{"bannedPeers":[{"ip":"` + nodeMarkup + `","remainingTime":60}],"bannedCount":1}`,
		"allowlisted ip":  `{"whitelistedIPs":["` + nodeMarkup + `"]}`,
		"top-level extra": `{"motd":"` + nodeMarkup + `"}`,
	})
}

// An honest PEER reply still reaches the page whole, counts recomputed.
func TestPeersViewKeepsAValidReply(t *testing.T) {
	useWallet(t, identityTestWallet(t))
	nodeAnswers(t, func(op string, _ []byte) []byte {
		return []byte(`{"connectedPeers":[{"ip":"10.0.0.1","trustLevel":3,"validTrust":3,"isNodePeer":true,"topics":["transactions","nonce","self-nonce","sync"]}],` +
			`"bannedPeers":[{"ip":"192.0.2.7","banExpiration":99,"remainingTime":75}],"whitelistedIPs":["198.51.100.2"],"peerCount":9,"bannedCount":9}`)
	})
	rec := call(GetPeers, "GET", "/api/peers", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var got struct {
		ConnectedPeers []struct {
			IP         string
			TrustLevel int
			IsNodePeer bool
			Topics     []string
		}
		BannedPeers []struct {
			IP            string
			RemainingTime int64
		}
		WhitelistedIPs []string
		PeerCount      int
		BannedCount    int
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.ConnectedPeers) != 1 || got.ConnectedPeers[0].IP != "10.0.0.1" || got.ConnectedPeers[0].TrustLevel != 3 ||
		!got.ConnectedPeers[0].IsNodePeer || len(got.ConnectedPeers[0].Topics) != 4 ||
		len(got.BannedPeers) != 1 || got.BannedPeers[0].IP != "192.0.2.7" || got.BannedPeers[0].RemainingTime != 75 ||
		len(got.WhitelistedIPs) != 1 || got.WhitelistedIPs[0] != "198.51.100.2" || got.PeerCount != 1 || got.BannedCount != 1 {
		t.Fatalf("valid peer reply not passed on: %s", rec.Body.String())
	}
}

func TestKeyInfoViewPassesNoNodeMarkup(t *testing.T) {
	useWallet(t, identityTestWallet(t))
	addr := strings.Repeat("ab", common.AddressLength)
	nodeReplyCase(t, "PUBA", GetPubKeyInfo, "/api/pubkey-info", map[string]string{
		"address":     `{"hasPrimary":true,"hasSecondary":false,"addresses":[{"address":"` + nodeMarkup + `","primary":true}]}`,
		"hex sibling": `{"hasPrimary":true,"hasSecondary":false,"addresses":[{"address":"` + addr + `","addressHex":"` + nodeMarkup + `","primary":true}]}`,
		"extra field": `{"hasPrimary":true,"hasSecondary":false,"addresses":[{"address":"` + addr + `","primary":true}],"spareCommit":"` + nodeMarkup + `"}`,
	})
}

func TestPendingViewPassesNoNodeMarkup(t *testing.T) {
	useWallet(t, identityTestWallet(t))
	h := strings.Repeat("cd", common.HashLength)
	a := strings.Repeat("ab", common.AddressLength)
	entry := func(field, value string) string {
		e := map[string]interface{}{"hash": h, "sender": a, "recipient": a, "amount": 1.5, "height": 7, "pool": "multisig", "approves": h}
		e[field] = value
		b, _ := json.Marshal([]interface{}{e})
		return string(b)
	}
	replies := map[string]string{}
	for _, f := range []string{"hash", "sender", "recipient", "senderHex", "recipientHex", "pool", "approves", "note"} {
		replies[f] = entry(f, nodeMarkup)
	}
	nodeReplyCase(t, "PEND", GetPendingTransactions, "/api/pending", replies)
}

// detsReply is a DETS answer for tx at location loc.
func detsReply(t *testing.T, loc string, tx transactionsDefinition.Transaction) []byte {
	t.Helper()
	b := tx.GetBytes()
	if _, _, err := (&transactionsDefinition.Transaction{}).GetFromBytes(b); err != nil {
		t.Fatalf("test transaction does not decode: %v", err)
	}
	return append(append([]byte{'T', 'X', byte(len(loc))}, loc...), b...)
}

func TestHistoryAndDetailsPassNoNodeLocation(t *testing.T) {
	wl := identityTestWallet(t)
	useWallet(t, wl)
	tx := transactionsDefinition.Transaction{Height: 3}
	tx.TxParam.Sender = wl.MainAddress
	tx.TxData.Amount = 5
	tx.Hash = common.Hash{1}
	if err := tx.Signature.Init([]byte{0, 1, 2, 3}, wl.MainAddress); err != nil {
		t.Fatal(err)
	}
	acct := account.Account{Address: wl.MainAddress.ByteValue, TransactionsSender: []common.Hash{tx.Hash}, TransactionsRecipient: []common.Hash{tx.Hash}}
	var mu sync.Mutex
	loc := ""
	nodeAnswers(t, func(op string, _ []byte) []byte {
		mu.Lock()
		defer mu.Unlock()
		switch op {
		case "ACCT":
			return acct.ReplyBytes()
		case "DETS":
			return detsReply(t, loc, tx)
		case "SHIS":
			return account.EncodeStakingEvents(nil, nil, 0)
		}
		return []byte("Timeout")
	})
	for _, l := range []string{nodeMarkup, "confirmed_db+escrow"} {
		mu.Lock()
		loc = l
		mu.Unlock()
		rec := call(GetHistory, "GET", "/api/history", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("history status %d: %s", rec.Code, rec.Body.String())
		}
		if s := markupIn(t, rec.Body.Bytes()); s != "" {
			t.Errorf("history passed on node markup %q", s)
		}
		if l == "confirmed_db+escrow" && strings.Count(rec.Body.String(), `"location":"confirmed_db+escrow"`) != 2 {
			t.Errorf("a known location was not passed on: %s", rec.Body.String())
		}
		rec = call(GetDetails, "GET", "/api/details?summary=1&hash="+strings.Repeat("01", common.HashLength), "")
		if s := markupIn(t, rec.Body.Bytes()); s != "" {
			t.Errorf("details passed on node markup %q", s)
		}
	}
}
