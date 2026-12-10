package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/wallet"
)

// HOSTSUPPLY-12: the website refuses to run the node's own wallet or an
// operator's, and refuses to start when the node does not say.
func TestRefuseNodeWallet(t *testing.T) {
	addr := func(b byte) common.Address {
		var a common.Address
		for i := range a.ByteValue {
			a.ByteValue[i] = b
		}
		return a
	}
	site := &wallet.Wallet{WalletNumber: 1, MainAddress: addr(0x11)}
	me := hex.EncodeToString(site.MainAddress.GetBytes())
	o := addr(0x22)
	other := hex.EncodeToString(o.GetBytes())
	wall := func(a common.Address) string {
		b, _ := json.Marshal(wallet.PublicWalletView{WalletNumber: 0, MainAddress: a})
		return string(b)
	}
	vals := func(op, pending string) string {
		return fmt.Sprintf(`{"validators":[{"id":3,"operatorAddress":%q,"pendingOperatorAddress":%q,"pendingOperatorFrom":%d}]}`,
			op, pending, map[bool]int{true: 900, false: 0}[pending != ""])
	}
	cases := []struct {
		name, wall, vals, want string
	}{
		{"the node's own wallet", wall(site.MainAddress), vals(other, ""), "node's own wallet"},
		{"an operator", wall(addr(0x22)), vals(strings.ToUpper(me), ""), "operator of delegated account 3"},
		{"a recorded operator", wall(addr(0x22)), vals(other, me), "operator of delegated account 3"},
		{"WALL timeout", "Timeout", vals(other, ""), "did not answer which wallet"},
		{"VALS unreadable", wall(addr(0x22)), "Timeout", "did not answer its validators"},
		{"a dedicated wallet", wall(addr(0x22)), vals(other, ""), ""},
	}
	for _, c := range cases {
		err := refuseNodeWallet(site, func(line []byte) []byte {
			switch string(line) {
			case "WALL":
				return []byte(c.wall)
			case "VALS":
				return []byte(c.vals)
			}
			if bytes.Equal(line, append([]byte("ACCT"), site.MainAddress.GetBytes()...)) {
				return []byte("{}") // WEB-5: the named request first, its reply unused
			}
			t.Fatalf("%s: unexpected request %q", c.name, line)
			return nil
		})
		if c.want == "" {
			if err != nil {
				t.Errorf("%s: refused: %v", c.name, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want an error naming %q", c.name, err, c.want)
		}
	}
}

// WEB-5 (final review): a node whose wallet-key cache predates the paying
// wallet answers the unnamed WALL "Invalid signature" until a request naming
// the wallet's address makes it read its wallet directory again
// (serverrpc.walletKeysHoldingAddress). The website names its address first;
// when WALL still fails, the error says to restart the node.
func TestRefuseNodeWalletRefreshesTheNodesWalletList(t *testing.T) {
	site := &wallet.Wallet{WalletNumber: 1}
	site.MainAddress.ByteValue[0] = 0x11
	var node wallet.PublicWalletView
	node.MainAddress.ByteValue[0] = 0x22
	wall, _ := json.Marshal(node)
	named := append([]byte("ACCT"), site.MainAddress.GetBytes()...)
	known := false
	err := refuseNodeWallet(site, func(line []byte) []byte {
		switch {
		case bytes.Equal(line, named):
			known = true
			return []byte("{}")
		case string(line) == "WALL" && known:
			return wall
		case string(line) == "WALL":
			return []byte("Invalid signature")
		case string(line) == "VALS":
			return []byte(`{"validators":[]}`)
		}
		t.Fatalf("unexpected request %q", line)
		return nil
	})
	if err != nil {
		t.Fatalf("WEB-5: a dedicated wallet made after the node started is refused: %v", err)
	}
	err = refuseNodeWallet(site, func(line []byte) []byte {
		if string(line) == "WALL" {
			return []byte("Invalid signature")
		}
		return []byte(`{"validators":[]}`)
	})
	if err == nil || !strings.Contains(err.Error(), "restart the node") {
		t.Fatalf("WEB-5: a WALL refusal does not say to restart the node: %v", err)
	}
}
