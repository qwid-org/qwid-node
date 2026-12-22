package index

import (
	"encoding/binary"
	"path/filepath"
	"testing"
)

// Four blocks leave a chain with 100,000 retained transfers. The retained
// history includes one multisig decision that must be reopened on every run.
func BenchmarkRollbackFourBlocks(b *testing.B) {
	s, err := OpenSQLite(filepath.Join(b.TempDir(), "index.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	raw := make([]byte, 1024)
	rows := make([]TxRow, 1000)
	for h := int64(0); h < 100; h++ {
		for i := range rows {
			r := row(0, 1, 2, 1)
			binary.BigEndian.PutUint64(r.Hash[:8], uint64(h*1000+int64(i)+1))
			r.Raw = raw
			r.CreditHeight = h
			rows[i] = r
		}
		if err := s.Apply(blockAt(h, rows...)); err != nil {
			b.Fatal(err)
		}
	}
	held := row(1, 1, 2, 10)
	held.Pool, held.State = "multisig", StateHeld
	if err := s.Apply(blockAt(100, held)); err != nil {
		b.Fatal(err)
	}
	held.State, held.DecidedAt = StateExpired, 104
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		for h := int64(101); h <= 104; h++ {
			c := blockAt(h, row(byte(h), 1, 2, 5))
			if h == 104 {
				c.UpdateTx = []TxRow{held}
				c.ClearWaiting = [][32]byte{held.Hash}
			}
			if err := s.Apply(c); err != nil {
				b.Fatal(err)
			}
		}
		b.StartTimer()
		if err := s.Rollback(100); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	if r, ok, err := s.Tx(held.Hash); err != nil || !ok || r.State != StateHeld {
		b.Fatalf("multisig not restored: %v", err)
	}
}
