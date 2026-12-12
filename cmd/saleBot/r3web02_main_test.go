package main

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/wallet"
)

// R2-D: a host clock more than 60 s behind the Ethereum head stops the start.
func TestClockRefusal(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	if err := clockRefusal(now, uint64(now.Unix())+60); err != nil {
		t.Errorf("60 s behind refused: %v", err)
	}
	if err := clockRefusal(now, uint64(now.Unix())-3600); err != nil {
		t.Errorf("clock ahead refused: %v", err)
	}
	err := clockRefusal(now, uint64(now.Unix())+61)
	if err == nil || !strings.Contains(err.Error(), "2027-01-15T08:00:00Z") || !strings.Contains(err.Error(), "2027-01-15T08:01:01Z") {
		t.Errorf("61 s behind: %v", err)
	}
}

type heightAccount struct{}

func (heightAccount) Height() (int64, error)                   { return 77, nil }
func (heightAccount) Account(a common.Address) ([]byte, error) { return a.GetBytes(), nil }

// P1 (R2-E): -gas-price reaches the delivery's signing.
func TestDeliveryBuilderGasPrice(t *testing.T) {
	var got int64
	old := buildDelivery
	buildDelivery = func(w *wallet.Wallet, id uint64, to common.Address, amount, height int64, acc []byte, gasPrice int64) ([32]byte, []byte, error) {
		got = gasPrice
		return [32]byte{}, nil, nil
	}
	t.Cleanup(func() { buildDelivery = old })
	w := &wallet.Wallet{}
	build := deliveryBuilder(config{GasPrice: 777}, heightAccount{}, w, func() error { return nil })
	if _, _, err := build(1, common.Address{}, 5); err != nil || got != 777 {
		t.Errorf("gas price %d (err %v), want 777", got, err)
	}
	build = deliveryBuilder(config{GasPrice: 777}, heightAccount{}, w, func() error { return errors.New("other network") })
	if _, _, err := build(1, common.Address{}, 5); err == nil {
		t.Error("built without the chain tag")
	}
}
