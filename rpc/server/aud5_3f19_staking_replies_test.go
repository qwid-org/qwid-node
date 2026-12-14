package serverrpc

import (
	"encoding/binary"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
)

func TestPositionReplyRoundTrip(t *testing.T) {
	t.Cleanup(account.SnapshotStateForTest())
	account.ResetStateForTest()
	a := [common.AddressLength]byte{34}
	e := account.StakingEntry{Staker: a, Stake: 100, Rewards: 4}
	for i := 0; i < 3; i++ {
		e.Locks = append(e.Locks, account.Lock{Amount: 4, InitBlock: int64(i + 1), Sender: a})
	}
	for i := 0; i < 5; i++ {
		e.Deposits = append(e.Deposits, account.HeightAmount{Height: int64(i + 1), Amount: 3})
	}
	account.SetStakingEntryForTest(7, e)
	var b []byte
	handleSTAK(append(a[:], 7), &b)
	p, n, err := account.DecodePosition(b)
	if err != nil || n != len(b) || n != 21+55+135+80 || p.ID != 7 || p.Entry.Stake != 100 || p.Locked != 12 {
		t.Fatalf("position len %d, locked %d, error %v", n, p.Locked, err)
	}
	for _, x := range [][]byte{b[:len(b)-1], b[:20]} {
		if _, _, err := account.DecodePosition(x); err == nil {
			t.Fatal("accepted truncated position")
		}
	}
	account.SetStakingEntryForTest(9, account.StakingEntry{Staker: a, LastStakeHeight: 45})
	handleACCS(a[:], &b)
	ps, err := account.DecodePositions(b)
	if err != nil || len(ps) != 2 || ps[1].ID != 9 {
		t.Fatalf("ACCS %+v %v", ps, err)
	}
	if _, err := account.DecodePositions(append(b, 0)); err == nil {
		t.Fatal("accepted trailing byte")
	}
	handleSTAK(append(a[:], 8), &b)
	p, n, err = account.DecodePosition(b)
	if err != nil || n != 21 || p.ID != 8 || p.Accrued != 0 || p.Locked != 0 {
		t.Fatal("absent position")
	}
}

func TestSTKRPaged(t *testing.T) {
	t.Cleanup(account.SnapshotStateForTest())
	account.ResetStateForTest()
	for i := 1; i <= 450; i++ {
		var a [common.AddressLength]byte
		binary.BigEndian.PutUint16(a[:2], uint16(i))
		account.SetStakingEntryForTest(17, account.StakingEntry{Staker: a, Stake: 100, Operational: i%2 == 0})
	}
	req := make([]byte, 23)
	req[0] = 17
	binary.LittleEndian.PutUint16(req[21:], 200)
	last := 0
	for _, count := range []int{200, 200, 50} {
		var b []byte
		before := account.EntryReadsForTest()
		handleSTKR(req, &b)
		if delta := account.EntryReadsForTest() - before; delta > 201 {
			t.Fatalf("read %d entries", delta)
		}
		rows, more, err := account.DecodeStakers(b)
		if err != nil || len(rows) != count || more != (count == 200) {
			t.Fatalf("page %d %v %v", len(rows), more, err)
		}
		for _, row := range rows {
			last++
			if int(binary.BigEndian.Uint16(row.Staker[:2])) != last || row.Stake != 100 || row.Flags != byte(1-last%2) {
				t.Fatalf("row %d %+v", last, row)
			}
		}
		copy(req[1:21], rows[count-1].Staker[:])
	}
}

func TestSHISLimitBounds(t *testing.T) {
	req := make([]byte, 30)
	for _, limit := range []uint16{0, 1, 100, 101} {
		binary.LittleEndian.PutUint16(req[28:], limit)
		var b []byte
		handleSHIS(req, &b)
		_, _, _, err := account.DecodeStakingEvents(b)
		if (err == nil) != (limit >= 1 && limit <= 100) {
			t.Fatalf("limit %d, %v", limit, err)
		}
	}
}
