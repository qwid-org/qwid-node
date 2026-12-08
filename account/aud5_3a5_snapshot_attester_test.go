package account

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

// AUD5-3A-5 (DELTA-03): the fork gate and the lottery evidence of linked
// headers authorise attesters on a staking snapshot read from the database,
// never the live state. The snapshot must answer exactly what the live
// account.IsAttester answers for the state it was written from.
func TestSnapshotIsAttesterMatchesLive(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	withStakingTestDB(t)
	initTestStakingAccounts()
	attester, validator, under, young := attesterTestOperator(11), attesterTestOperator(12), attesterTestOperator(13), attesterTestOperator(14)
	stake := func(op common.Address, amount, height int64, id int) {
		defer TakeWriterForTest()()

		t.Helper()
		if err := Stake(op.ByteValue, id, amount, height, 1, true); err != nil {
			t.Fatal(err)
		}
		RecordTouchedOperatorCandidates(height)
	}
	stake(attester, common.MinStakingForAttester, 100, 200)
	stake(validator, common.MinStakingForNode, 100, 7)
	stake(under, common.MinStakingForAttester-1, 100, 201)
	const at = int64(300)
	stake(young, common.MinStakingForAttester, at-1, 202) // not matured at at+1
	if err := StoreViewInputsForTest(at); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		id   int
		op   common.Address
		want bool
	}{
		{"attester", 200, attester, true},
		{"attester's account, another address", 200, validator, false},
		{"validator", 7, validator, false},
		{"under the attester minimum", 201, under, false},
		{"not matured", 202, young, false},
		{"no such account", 0, attester, false},
		{"out of range", 256, attester, false},
	}
	for _, tc := range cases {
		for _, h := range []int64{at + 1, at + common.MinNumberOfBlocksInStake + 5} {
			snap, _, err := HistoricalView(h, h-at)
			if err != nil {
				t.Fatal(err)
			}
			live := IsAttester(tc.id, tc.op, h)
			if got := snap.IsAttester(tc.id, tc.op); got != live {
				t.Errorf("%s at %d: snapshot says %v, live %v", tc.name, h, got, live)
			}
			if h == at+1 && live != tc.want {
				t.Errorf("setup %s: live IsAttester = %v, want %v", tc.name, live, tc.want)
			}
		}
	}
	var nilSnap *DelegatedView
	if nilSnap.IsAttester(200, attester) {
		t.Error("a nil snapshot authorised an attester")
	}
}
