package account

import (
	"bytes"
	"math"
	"testing"
)

func TestPolicyFeeWindow(t *testing.T) {
	var a Account
	add := func(fee int64, rescue bool, h int64) {
		t.Helper()
		if err := a.AddPolicyFee(fee, rescue, h); err != nil {
			t.Fatal(err)
		}
	}
	want := func(h, ordinary, rescue int64) {
		t.Helper()
		if o, r := a.PolicyFeesAt(h); o != ordinary || r != rescue {
			t.Fatalf("at %d: %d and %d, want %d and %d", h, o, r, ordinary, rescue)
		}
	}
	add(0, false, 90)
	if a.PolicyFeeStart != 0 {
		t.Fatal("a fee of nothing opened a window")
	}
	add(5, false, 100)
	add(7, true, 200)
	add(1, false, 100+PolicyFeeWindow-1)
	want(100+PolicyFeeWindow-1, 6, 7)
	want(100+PolicyFeeWindow, 0, 0)
	if a.PolicyFeeStart != 100 {
		t.Fatalf("a later fee moved the window to %d", a.PolicyFeeStart)
	}
	add(3, true, 100+PolicyFeeWindow)
	want(100+PolicyFeeWindow, 0, 3)
	if a.PolicyFeeStart != 100+PolicyFeeWindow {
		t.Fatalf("the new window starts at %d", a.PolicyFeeStart)
	}
	before := a
	if a.AddPolicyFee(math.MaxInt64, true, 101+PolicyFeeWindow) == nil || a.AddPolicyFee(-1, true, 5) == nil {
		t.Fatal("an overflow or a negative fee was counted")
	}
	if a.PolicyRescueFees != before.PolicyRescueFees || a.PolicyFeeStart != before.PolicyFeeStart {
		t.Fatal("a refused fee changed the sums")
	}
}

// The group is 24 bytes behind mask bit 6, and absent from every other
// record: roots below the activation height stay what they were.
func TestPolicyFeeGroupBytes(t *testing.T) {
	a := Account{Address: [20]byte{9}, Balance: 5, TransactionDelay: 720}
	plain := EncodeAccount(a)
	a.PolicyFeeStart, a.PolicyFees, a.PolicyRescueFees = 0x0102, 3, 4
	b := EncodeAccount(a)
	want := append([]byte{plain[0] | 1<<6}, plain[1:]...)
	want = append(want, 2, 1, 0, 0, 0, 0, 0, 0, 3, 0, 0, 0, 0, 0, 0, 0, 4, 0, 0, 0, 0, 0, 0, 0)
	if !bytes.Equal(b, want) {
		t.Fatalf("got  %x\nwant %x", b, want)
	}
	got, err := DecodeAccount(a.Address, b)
	if err != nil || got.PolicyFeeStart != 0x0102 || got.PolicyFees != 3 || got.PolicyRescueFees != 4 || got.TransactionDelay != 720 {
		t.Fatalf("%+v, %v", got, err)
	}
}
