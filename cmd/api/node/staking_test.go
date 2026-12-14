//go:build !qwid256

package node

import (
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/account"
)

func TestParseValidators(t *testing.T) {
	reply := []byte(`{"totalStaked":3000000.5,"validators":[` +
		`{"id":1,"delegatedAddress":"0001000000000000000000000000000000000000","operatorAddress":"0a00000000000000000000000000000000000000","totalStaked":1234567.50000001,"stakerCount":3,"isOperational":true,"pendingOperatorAddress":"0b00000000000000000000000000000000000000","pendingOperatorFrom":9000},` +
		`{"id":7,"delegatedAddress":"0007000000000000000000000000000000000000","operatorAddress":"0000000000000000000000000000000000000000","totalStaked":1000,"stakerCount":1,"isOperational":false}]}`)
	vs, err := parseValidators(reply)
	if err != nil {
		t.Fatal(err)
	}
	if len(vs) != 2 {
		t.Fatalf("got %d validators", len(vs))
	}
	a := vs[0]
	if a.ID != 1 || a.Address != [20]byte{0, 1} || a.Operator != [20]byte{0x0a} || a.Stakers != 3 ||
		!a.HasPending || a.PendingOperator != [20]byte{0x0b} || a.PendingFrom != 9000 {
		t.Fatalf("first: %+v", a)
	}
	if a.TotalText != "1234567.50000001" {
		t.Fatalf("total text %q: the JSON number's own text is wanted, not a float", a.TotalText)
	}
	b := vs[1]
	if b.ID != 7 || b.Operator != ([20]byte{}) || b.HasPending || b.TotalText != "1000" {
		t.Fatalf("second: %+v", b)
	}
}

func TestParseValidatorsRefusesGarbage(t *testing.T) {
	for _, r := range []string{"", "Invalid operation", `{"error":"failed to marshal validators"}`,
		`{"validators":[{"id":0,"delegatedAddress":"00","operatorAddress":"00","totalStaked":1,"stakerCount":1}]}`,
		`{"validators":[{"id":2,"delegatedAddress":"0002000000000000000000000000000000000000","operatorAddress":"zz","totalStaked":1,"stakerCount":1}]}`,
		`{"validators":[{"id":2,"delegatedAddress":"0002000000000000000000000000000000000000","operatorAddress":"0000000000000000000000000000000000000000","totalStaked":"x","stakerCount":1}]}`} {
		if _, err := parseValidators([]byte(r)); !errors.Is(err, ErrNoAnswer) {
			t.Errorf("%q: got %v, want ErrNoAnswer", r, err)
		}
	}
}

func TestPositionsDecodes(t *testing.T) {
	in := []account.StakingPosition{
		{ID: 1, Accrued: 4, Locked: 0, Entry: account.StakingEntry{Stake: 200000000000, Rewards: 3, LastStakeHeight: 100}},
		{ID: 9, Accrued: 0, Locked: 0, Entry: account.StakingEntry{Stake: 5, LastStakeHeight: 7}},
	}
	out, err := parsePositions(account.EncodePositions(in))
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 2 || out[0].ID != 1 || out[0].Entry.Stake != 200000000000 || out[0].Entry.Rewards != 3 ||
		out[0].Accrued != 4 || out[0].Entry.LastStakeHeight != 100 || out[1].ID != 9 {
		t.Fatalf("got %+v", out)
	}
	if _, err := parsePositions([]byte("invalid ACCS request length")); !errors.Is(err, ErrNoAnswer) {
		t.Fatalf("text reply: %v", err)
	}
}

func TestStakersPages(t *testing.T) {
	f := NewFake([32]byte{1})
	var rows []account.StakerRow
	for i := 0; i < 450; i++ {
		rows = append(rows, account.StakerRow{Staker: [20]byte{byte(i >> 8), byte(i), 1}, Stake: int64(i + 1)})
	}
	f.SetStakers(3, rows)
	var after [20]byte
	var sizes []int
	var sum int64
	for {
		page, more, err := f.Stakers(3, after, 200)
		if err != nil {
			t.Fatal(err)
		}
		sizes = append(sizes, len(page))
		for _, r := range page {
			sum += r.Stake
		}
		if !more {
			break
		}
		after = page[len(page)-1].Staker
	}
	if len(sizes) != 3 || sizes[0] != 200 || sizes[1] != 200 || sizes[2] != 50 || sum != 450*451/2 {
		t.Fatalf("pages %v sum %d", sizes, sum)
	}
	f.FailNext("Stakers", ErrNoAnswer)
	if _, _, err := f.Stakers(3, [20]byte{}, 200); !errors.Is(err, ErrNoAnswer) {
		t.Fatalf("scripted failure: %v", err)
	}
	// A real page round-trips through the node's own encoding.
	got, more, err := parseStakers(account.EncodeStakers(rows[:200], true))
	if err != nil || !more || len(got) != 200 {
		t.Fatalf("parseStakers: %d %v %v", len(got), more, err)
	}
}
