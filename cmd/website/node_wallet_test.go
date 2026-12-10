package main

import (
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
