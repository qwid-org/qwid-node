package index

import "testing"

// Blocks 10 minutes apart: the last day is the newest 144 of them. The block
// exactly 24 hours old is not of it, and block 0 never is.
func TestDay(t *testing.T) {
	s := openTemp(t)
	if _, found, err := s.Day(); found || err != nil {
		t.Fatalf("empty index: found %v, err %v", found, err)
	}
	var parent [32]byte
	add := func(h int64, senders ...byte) {
		t.Helper()
		b := BlockRow{Height: h, Parent: parent, Time: 1_000_000 + h*600, Producer: producerOf(1)}
		b.Hash[0], b.Hash[1], b.Hash[2] = byte(h), byte(h>>8), 1
		c := Change{Block: b}
		for i, x := range senders {
			r := TxRow{Height: h, Index: i, Sender: [20]byte{x}, Amount: 1, Fee: 100 + int64(x), Kind: KindTransfer, State: StateConfirmed, CreditHeight: h, DecidedAt: h, Raw: []byte{1}}
			r.Hash = [32]byte{byte(h), byte(h >> 8), byte(i), 7}
			c.Txs = append(c.Txs, r)
		}
		if err := s.Apply(c); err != nil {
			t.Fatalf("block %d: %v", h, err)
		}
		parent = b.Hash
	}
	add(0, 9, 9)
	add(1, 1)
	if d, _, err := s.Day(); err != nil || d != (DayStats{Height: 1, Time: 1_000_600, Blocks: 1, Transactions: 1, Senders: 1, Fees: 101}) {
		t.Fatalf("a young chain: %+v, %v", d, err)
	}
	for h := int64(2); h <= 200; h++ {
		switch h {
		case 56: // 24 hours before block 200
			add(h, 5)
		case 57, 199:
			add(h, 1, 2)
		case 200:
			add(h, 2)
		default:
			add(h)
		}
	}
	want := DayStats{Height: 200, Time: 1_000_000 + 200*600, Blocks: 144, Transactions: 5, Senders: 2, Fees: 2*101 + 3*102}
	if d, found, err := s.Day(); err != nil || !found || d != want {
		t.Fatalf("%+v, %v; want %+v", d, err, want)
	}
	if err := s.Rollback(199); err != nil {
		t.Fatal(err)
	}
	if d, _, err := s.Day(); err != nil || d.Height != 199 || d.Transactions != 5 || d.Fees != 105+2*101+2*102 {
		t.Fatalf("after a rollback: %+v, %v", d, err)
	}
}
