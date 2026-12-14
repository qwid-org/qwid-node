package account

import (
	"errors"
	"math/rand"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
)

func TestHistoricalViewEqualsLiveViewAtItsHeight(t *testing.T) {
	withStakingTestDB(t)
	ResetStateForTest()
	r := rand.New(rand.NewSource(318))
	for q := int64(0); q < 120; q++ {
		id := 1 + r.Intn(80)
		addr := [common.AddressLength]byte{byte(id)}
		stake := common.MinStakingForAttester
		if id%2 == 0 {
			stake = common.MinStakingForNode
		}
		e := StakingEntry{Staker: addr, Stake: stake, Operational: true}
		if q > 0 {
			e.Deposits = []HeightAmount{{Height: q, Amount: stake / 2}}
		}
		SetStakingEntryForTest(id, e)
		SetDelegatedForTest(id, func(d *Delegated) { d.Operator = addr })
		want := LiveView(q + 1)
		if err := StoreViewInputsForTest(q); err != nil {
			t.Fatal(err)
		}
		got, at, err := HistoricalView(q+1, 0)
		if err != nil || at != q || *got != *want {
			t.Fatalf("height %d source %d error %v", q+1, at, err)
		}
		if totals, ok := TotalsAt(q); !ok || totals != Totals() {
			t.Fatalf("totals at %d", q)
		}
	}
}

func TestHistoricalViewStaleUpToW(t *testing.T) {
	withStakingTestDB(t)
	for q := int64(42); q <= 126; q += 21 {
		SetStakingEntryForTest(7, StakingEntry{Staker: [common.AddressLength]byte{31}, Stake: 1000, Deposits: []HeightAmount{{Height: q, Amount: 600}}})
		if err := StoreViewInputsForTest(q); err != nil {
			t.Fatal(err)
		}
		for g := int64(0); g <= 36; g++ {
			h := q + g + 1
			want := LiveView(h)
			got, at, err := HistoricalView(h, 36)
			if err != nil || at != q {
				t.Fatalf("q=%d gap=%d: %v", q, g, err)
			}
			want.stateHeight = q
			if *got != *want {
				t.Fatalf("view differs at %d gap %d", q, g)
			}
		}
		if _, _, err := HistoricalView(q+38, 36); !errors.Is(err, ErrNoViewInputs) {
			t.Fatalf("gap 37: %v", err)
		}
	}
}

func TestViewRecordSizeBound(t *testing.T) {
	var d [256]Delegated
	for i := 1; i <= 3; i++ {
		d[i].Total = 1
	}
	if n := len(EncodeViewInputs(SupplyTotals{}, &d, 100)); n != 26+3*(27+2*common.AddressLength) {
		t.Fatal(n)
	}
	for i := 1; i <= 255; i++ {
		d[i].Total = 37
		for h := int64(64); h <= 100; h++ {
			d[i].Schedule = append(d[i].Schedule, HeightAmount{Height: h, Amount: 1})
		}
	}
	b := EncodeViewInputs(SupplyTotals{}, &d, 100)
	if n := len(b); n != 26+255*(27+2*common.AddressLength+37*16) {
		t.Fatalf("full record %d", n)
	}
	if _, _, err := DecodeViewInputs(b); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]byte{b[:len(b)-1], append(append([]byte(nil), b...), 0), b[:25]} {
		if _, _, err := DecodeViewInputs(bad); err == nil {
			t.Fatal("malformed view record accepted")
		}
	}
}

func TestViewRecordsPruned(t *testing.T) {
	withStakingTestDB(t)
	for h := int64(0); h < 400; h++ {
		if err := StoreViewInputsForTest(h); err != nil {
			t.Fatal(err)
		}
	}
	for i, want := range []int{64, 64, 64, 22, 0} {
		keys, err := ViewInputsPrune(399, 1000)
		if err != nil || len(keys) != want {
			t.Fatalf("page %d: %d / %v", i, len(keys), err)
		}
		if err := PruneViewInputsForTest(399); err != nil {
			t.Fatal(err)
		}
	}
	if err := RemoveViewInputsAboveForTest(260); err != nil {
		t.Fatal(err)
	}
	keys, err := database.MainDB.KeysAfter(common.NativeViewDBPrefix[:], nil, 1000)
	if err != nil || len(keys) != 47 || string(keys[0]) != string(ViewInputsKey(214)) || string(keys[len(keys)-1]) != string(ViewInputsKey(260)) {
		t.Fatalf("after rewind %d keys, err %v", len(keys), err)
	}
}
