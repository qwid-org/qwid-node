package handlers

import (
	"os"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// Audit 2026-12-15: what a user reads names the network the service runs
// on. Chain ID 1 is QWID mainnet; any other configured id is a test network,
// whose coins are test coins.

func onChain(t *testing.T, id int16) {
	t.Helper()
	old := common.GetChainID()
	common.SetChainID(id)
	t.Cleanup(func() { common.SetChainID(old) })
}

func TestNetworkTextsFollowChainID(t *testing.T) {
	for _, id := range []int16{23, 2, 999} {
		onChain(t, id)
		n := NetworkTexts()
		if n.Mainnet || n.Coin != "test QWD" {
			t.Fatalf("chain %d: %+v, want a test network with test QWD", id, n)
		}
		all := strings.ToLower(n.Notice + n.RegisterNote + n.MoveNote + confirmationMailBody("a@b.c", "https://x/l") + welcomeSentMessage())
		if !strings.Contains(all, "testnet") || !strings.Contains(strings.ToLower(n.Notice), "no monetary value") {
			t.Fatalf("chain %d: the texts do not say testnet and test funds", id)
		}
	}
	onChain(t, 1)
	n := NetworkTexts()
	if !n.Mainnet || n.Coin != "QWD" {
		t.Fatalf("chain 1: %+v, want mainnet with QWD", n)
	}
	all := strings.ToLower(n.Notice + n.RegisterNote + n.MoveNote + confirmationMailBody("a@b.c", "https://x/l") + welcomeSentMessage())
	for _, word := range []string{"testnet", "test qwd", "demo", "no monetary value"} {
		if strings.Contains(all, word) {
			t.Fatalf("chain 1: a mainnet text says %q", word)
		}
	}
	if !strings.Contains(strings.ToLower(n.Notice), "mainnet") || !strings.Contains(strings.ToLower(confirmationMailBody("a@b.c", "https://x/l")), "mainnet") {
		t.Fatal("chain 1: the page notice and the mail do not name mainnet")
	}
}

// The served page carries no network wording of its own: every such text is
// a marker the server fills in, so the page cannot say testnet on mainnet.
func TestPageNetworkWordingComesFromMarkers(t *testing.T) {
	src, err := os.ReadFile("../static/index.html")
	if err != nil {
		t.Fatal(err)
	}
	low := strings.ToLower(string(src))
	for _, word := range []string{"testnet", "test qwd", "mainnet", "demo wallet"} {
		if strings.Contains(low, word) {
			t.Errorf("index.html itself says %q; it belongs in NetworkTexts", word)
		}
	}
	for _, id := range []int16{1, 23} {
		onChain(t, id)
		page := string(RenderPage(src))
		if strings.Contains(page, "{{net:") {
			t.Fatalf("chain %d: a marker was left in the page", id)
		}
		n := NetworkTexts()
		if !strings.Contains(page, n.Notice) || !strings.Contains(page, n.RegisterNote) || !strings.Contains(page, n.MoveNote) {
			t.Fatalf("chain %d: the page lacks its network texts", id)
		}
		if says := strings.Contains(strings.ToLower(page), "testnet"); says == n.Mainnet {
			t.Fatalf("chain %d: page says testnet = %v", id, says)
		}
	}
}

func TestChainIDFromEnv(t *testing.T) {
	for in, want := range map[string]int16{"": 23, "1": 1, "23": 23, " 7 ": 7} {
		if got, err := ChainIDFromEnv(in); err != nil || got != want {
			t.Errorf("CHAIN_ID=%q: %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"0", "-1", "main", "40000", "1.0"} {
		if _, err := ChainIDFromEnv(in); err == nil {
			t.Errorf("CHAIN_ID=%q was accepted", in)
		}
	}
}
