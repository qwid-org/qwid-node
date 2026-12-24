package main

import (
	"reflect"
	"strings"
	"testing"
)

func TestTakeWalletArg(t *testing.T) {
	ip := "203.0.113.5"
	for _, c := range []struct {
		args []string
		n    uint8
		rest []string
	}{
		{nil, 0, []string{}},
		{[]string{ip}, 0, []string{ip}},
		{[]string{"-wallet", "12", ip}, 12, []string{ip}},
		{[]string{"--wallet", "12", ip}, 12, []string{ip}},
		{[]string{ip, "-wallet=12", "-pprof"}, 12, []string{ip, "-pprof"}},
		{[]string{"--wallet=255", "-password-file=/x", ip}, 255, []string{"-password-file=/x", ip}},
		{[]string{ip, "-wallet", "0"}, 0, []string{ip}},
	} {
		n, rest, err := takeWalletArg(c.args)
		if err != nil || n != c.n || !reflect.DeepEqual(rest, c.rest) {
			t.Errorf("%v: wallet %d, rest %v, err %v; want %d, %v", c.args, n, rest, err, c.n, c.rest)
		}
		// The number must never reach the peer list.
		if peers, err := parsePeerIPs(rest); err != nil || len(peers) > 1 {
			t.Errorf("%v: peers %v, %v", c.args, peers, err)
		}
	}
}

// A wallet option that cannot be read must stop the node: running wallet 0
// instead could run one identity on two nodes.
func TestTakeWalletArgRefuses(t *testing.T) {
	for _, args := range [][]string{
		{"-wallet"}, {"-wallet="}, {"-wallet", "203.0.113.5"}, {"-wallet", "-pprof"},
		{"-wallet", "256"}, {"--wallet=-1"}, {"-wallet=+1"}, {"-wallet=1x"},
		{"-wallet=1", "-wallet=2"}, {"-wallet=1", "--wallet", "1"},
		{"-wallet12"}, {"--wallets=3"}, {"-Wallet=3"},
	} {
		if n, _, err := takeWalletArg(args); err == nil || !strings.Contains(err.Error(), "wallet") {
			t.Errorf("%v: accepted as wallet %d (err %v)", args, n, err)
		}
	}
}
