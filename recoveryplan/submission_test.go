package recoveryplan

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
)

func TestRetrySignedRecovery(t *testing.T) {
	s := Submission{Height: 100, Primary: true, Message: []byte("signed body")}
	s.Key.ByteValue[0] = 9
	var sent int
	height := int64(100)
	keys := `{"addresses":[]}`
	call := func(op string, data []byte) []byte {
		switch op {
		case "STAT":
			out, _ := common.Marshal(map[string]int64{"height": height}, common.StatDBPrefix)
			return out
		case "RBND":
			// An address opening (no Commit): the bind has no window.
			return []byte(fmt.Sprintf(`{"exists":true,"readyAt":102,"expiresAt":110,"identity":"%x"}`, s.Identity.GetBytes()))
		case "PUBA":
			return []byte(keys)
		case "TRAN":
			if !bytes.Equal(data, s.Message) {
				t.Fatal("signed body changed")
			}
			sent++
			if sent == 1 {
				return []byte("pool full")
			}
			return []byte("transaction sent")
		}
		t.Fatalf("unexpected operation %s", op)
		return nil
	}
	check := func(wantPending bool, wantError bool, wantSent int) {
		t.Helper()
		pending, msg, err := s.poll(call)
		if pending != wantPending || (err != nil) != wantError || sent != wantSent {
			t.Fatalf("height %d: pending %v, sent %d, status %q, err %v", height, pending, sent, msg, err)
		}
	}
	check(true, false, 0)
	height++
	check(true, false, 1)
	height++
	check(true, false, 2)
	keys = fmt.Sprintf(`{"addresses":[{"address":"%s","primary":true}]}`, s.Key.GetHex())
	check(false, false, 2)
	keys = `{}`
	height = 110
	check(false, true, 2)
}

// resignHarness is a node for Submission.poll: the bind matures at readyAt,
// the identity holds balance, TRAN takes every body refuse does not refuse.
type resignHarness struct {
	t            *testing.T
	tip, readyAt int64
	balance      int64
	refuse       func(body string) bool
	sent         []string
	identity     common.Address
	resigns      int
	unreadable   bool // ACCT answers nothing readable
}

func (h *resignHarness) call(op string, data []byte) []byte {
	switch op {
	case "STAT":
		out, _ := common.Marshal(map[string]int64{"height": h.tip}, common.StatDBPrefix)
		return out
	case "RBND":
		return []byte(fmt.Sprintf(`{"exists":true,"readyAt":%d,"expiresAt":%d,"identity":"%x"}`, h.readyAt, h.readyAt+common.RecoveryBindExpiryBlocks, h.identity.GetBytes()))
	case "PUBA":
		return []byte(`{"addresses":[]}`)
	case "ACCT":
		if h.unreadable {
			return []byte("Timeout")
		}
		return account.Account{Address: h.identity.ByteValue, Balance: h.balance}.ReplyBytes()
	case "TRAN":
		if h.refuse != nil && h.refuse(string(data)) {
			return []byte("refused")
		}
		h.sent = append(h.sent, string(data))
		return []byte("transaction sent")
	}
	h.t.Fatalf("unexpected operation %s", op)
	return nil
}

func (h *resignHarness) submission(price, maxPrice int64) *Submission {
	s := &Submission{Height: h.tip, Primary: true, Identity: h.identity, Price: price, GasUsage: 1000, MaxPrice: maxPrice,
		Message: []byte(fmt.Sprintf("body %d %d", price, h.tip))}
	s.Key.ByteValue[0] = 9
	s.Resign = func(price, height int64) (string, []byte, error) {
		h.resigns++
		return fmt.Sprintf("h %d %d", price, height), []byte(fmt.Sprintf("body %d %d", price, height)), nil
	}
	return s
}

// TestSubmissionEscalatesPrice (fix plan 02, review F4 a, c): signed long
// before the bind matures, the reveal is first sent at its own price once it
// matures; every escalateBlocks without inclusion it is signed again at
// double the price, up to MaxPrice and what the balance pays.
func TestSubmissionEscalatesPrice(t *testing.T) {
	for _, c := range []struct {
		name    string
		balance int64
		want    []int64
	}{
		{"capped at MaxPrice", 1 << 50, []int64{100, 200, 400, 800, 1600, 3200, 6400, 12800, 25600, 51200, common.MaxGasPrice}},
		{"capped by the balance", 700 * 1000, []int64{100, 200, 400, 700}},
	} {
		h := &resignHarness{t: t, tip: 100, readyAt: 200, balance: c.balance}
		s := h.submission(100, common.MaxGasPrice)
		var prices []int64
		var at []int64
		for h.tip = 100; h.tip < 300; h.tip++ {
			before := len(h.sent)
			if pending, msg, err := s.poll(h.call); !pending || err != nil {
				t.Fatalf("%s: tip %d: pending %v, %q, %v", c.name, h.tip, pending, msg, err)
			}
			if h.tip+1 < h.readyAt {
				if len(h.sent) != 0 {
					t.Fatalf("%s: sent before the bind matured", c.name)
				}
				continue
			}
			if len(h.sent) != before+1 {
				t.Fatalf("%s: tip %d: %d bodies sent, want one", c.name, h.tip, len(h.sent)-before)
			}
			if len(prices) == 0 || prices[len(prices)-1] != s.Price {
				prices, at = append(prices, s.Price), append(at, h.tip+1)
			}
		}
		if fmt.Sprint(prices) != fmt.Sprint(c.want) {
			t.Fatalf("%s: prices %v, want %v", c.name, prices, c.want)
		}
		for i := 1; i < len(at); i++ {
			if at[i]-at[i-1] != escalateBlocks {
				t.Fatalf("%s: price %d after %d blocks, want %d", c.name, prices[i], at[i]-at[i-1], escalateBlocks)
			}
		}
		if at[0] != h.readyAt {
			t.Fatalf("%s: first send at %d, want the bind's maturity %d", c.name, at[0], h.readyAt)
		}
	}
}

// TestSubmissionResignsBeforeAgeOut (review F2): at the cap the reveal is
// signed again at its price resignMargin blocks before it ages out, so the
// new copy - later height, preferred - is pooled before the old one leaves.
func TestSubmissionResignsBeforeAgeOut(t *testing.T) {
	h := &resignHarness{t: t, tip: 100, readyAt: 101, balance: 1 << 50}
	s := h.submission(common.MaxGasPrice, common.MaxGasPrice)
	h.tip = 100 + common.MaxTransactionAgeBlocks - resignMargin - 2 // next - Height = age - margin - 1
	s.poll(h.call)
	if h.resigns != 0 {
		t.Fatal("signed again before the margin")
	}
	h.tip++
	s.poll(h.call)
	if h.resigns != 1 || s.Height != h.tip || s.Price != common.MaxGasPrice || h.sent[len(h.sent)-1] != fmt.Sprintf("body %d %d", common.MaxGasPrice, h.tip) {
		t.Fatalf("at the margin: resigns %d, height %d, price %d, last sent %q", h.resigns, s.Height, s.Price, h.sent[len(h.sent)-1])
	}
}

// TestRefusedResignKeepsAcceptedBody (review F4 b): a re-signed body the node
// refuses replaces nothing; the accepted body is sent again.
func TestRefusedResignKeepsAcceptedBody(t *testing.T) {
	h := &resignHarness{t: t, tip: 100, readyAt: 101, balance: 1 << 50,
		refuse: func(body string) bool { return body != "body 100 100" }}
	s := h.submission(100, common.MaxGasPrice)
	for ; h.tip < 110; h.tip++ {
		s.poll(h.call)
	}
	if s.Price != 100 || string(s.Message) != "body 100 100" || s.Hash != "" || h.resigns == 0 {
		t.Fatalf("price %d, body %q, hash %q after %d refused re-signs", s.Price, s.Message, s.Hash, h.resigns)
	}
	for _, b := range h.sent {
		if b != "body 100 100" {
			t.Fatalf("sent %q", b)
		}
	}
}

// TestUnreadableBalanceKeepsPriceAndSaysSo (advisor, review F4): a node that
// does not answer ACCT leaves the price where it is, and the status says why
// - escalation never stops silently.
func TestUnreadableBalanceKeepsPriceAndSaysSo(t *testing.T) {
	h := &resignHarness{t: t, tip: 100, readyAt: 101, balance: 1 << 50, unreadable: true}
	s := h.submission(100, common.MaxGasPrice)
	var msg string
	for ; h.tip < 110; h.tip++ {
		_, msg, _ = s.poll(h.call)
	}
	if s.Price != 100 || h.resigns != 0 || !strings.Contains(msg, "did not answer the account's balance") {
		t.Fatalf("price %d, %d re-signs, status %q", s.Price, h.resigns, msg)
	}
}
