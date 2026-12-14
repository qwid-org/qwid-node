//go:build !qwid256

package index

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/cmd/api/node"
	"github.com/qwid-org/qwid-node/common"
)

func producerOf(id int) [20]byte { return common.GetDelegatedAccountAddress(int16(id)).ByteValue }

// fillStats applies blocks 0..1200: account 1 produces the even heights
// (share 200, 300 in its last 10), account 3 the odd ones (share 0), and
// account 2 attests in 1100..1150.
func fillStats(t *testing.T, s Store) {
	t.Helper()
	var parent [32]byte
	for h := int64(0); h <= 1200; h++ {
		b := BlockRow{Height: h, Parent: parent, Time: 5000 + h*10, Producer: producerOf(3)}
		b.Hash[0], b.Hash[1], b.Hash[2] = byte(h), byte(h>>8), 1
		if h%2 == 0 {
			b.Producer, b.RewardPerMille = producerOf(1), 200
			if h > 1180 {
				b.RewardPerMille = 300
			}
		}
		c := Change{Block: b}
		if h >= 1100 && h <= 1150 {
			c.Attesters = []int{2}
		}
		if err := s.Apply(c); err != nil {
			t.Fatalf("block %d: %v", h, err)
		}
		parent = b.Hash
	}
}

func TestStatsCountsWindow(t *testing.T) {
	s := openTemp(t)
	fillStats(t, s)
	st, indexed, err := s.Stats(1000)
	if err != nil || indexed != 1200 {
		t.Fatalf("indexed %d err %v", indexed, err)
	}
	want1 := ValidatorStats{Blocks: 500, LastBlockHeight: 1200, LastBlockTime: 5000 + 12000,
		ShareBlocks: 50, ShareLast: 300, ShareMin: 200, ShareMax: 300}
	if st[1] != want1 {
		t.Errorf("account 1: %+v, want %+v", st[1], want1)
	}
	want2 := ValidatorStats{Attestations: 51, LastAttestationHeight: 1150}
	if st[2] != want2 {
		t.Errorf("account 2: %+v, want %+v", st[2], want2)
	}
	want3 := ValidatorStats{Blocks: 500, LastBlockHeight: 1199, LastBlockTime: 5000 + 11990, ShareBlocks: 50}
	if st[3] != want3 {
		t.Errorf("account 3: %+v, want %+v", st[3], want3)
	}
}

func TestStatsAfterRollback(t *testing.T) {
	s := openTemp(t)
	fillStats(t, s)
	if err := s.Rollback(1100); err != nil {
		t.Fatal(err)
	}
	st, indexed, err := s.Stats(1000)
	if err != nil || indexed != 1100 {
		t.Fatalf("indexed %d err %v", indexed, err)
	}
	if st[2] != (ValidatorStats{Attestations: 1, LastAttestationHeight: 1100}) {
		t.Errorf("account 2 after rollback: %+v", st[2])
	}
	if st[1].Blocks != 500 || st[1].LastBlockHeight != 1100 || st[1].ShareLast != 200 || st[1].ShareMax != 200 {
		t.Errorf("account 1 after rollback: %+v", st[1])
	}
}

func TestStatsIgnoresGenesisBlock(t *testing.T) {
	s := openTemp(t)
	if err := s.Apply(Change{Block: BlockRow{Height: 0, Producer: producerOf(1), RewardPerMille: 100}}); err != nil {
		t.Fatal(err)
	}
	st, _, err := s.Stats(1000)
	if err != nil || len(st) != 0 {
		t.Fatalf("stats %+v err %v", st, err)
	}
}

func TestSchemaV1Refused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite3", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE meta (k TEXT PRIMARY KEY, v BLOB NOT NULL);
		INSERT INTO meta (k, v) VALUES ('schema', '1'), ('indexed', '-1');
		CREATE TABLE blocks (height INTEGER PRIMARY KEY, hash BLOB NOT NULL, parent BLOB NOT NULL,
		  time INTEGER NOT NULL, producer BLOB NOT NULL, txhashes BLOB NOT NULL);`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	_, err = OpenSQLite(path)
	if err == nil || !strings.Contains(err.Error(), "start with a new index file") {
		t.Fatalf("an index of schema 1 opened: %v", err)
	}
}

func TestFollowRecordsShareAndAttesters(t *testing.T) {
	f := node.NewFake([32]byte{1})
	f.AddBlockWith(4, 250, []int{9, 7, 9})
	ix, s := newIndexer(t, f, noCredits{})
	drain(t, ix)
	b, found, err := s.Block(1)
	if err != nil || !found || b.RewardPerMille != 250 || b.Producer != producerOf(4) {
		t.Fatalf("block row %+v found %v err %v", b, found, err)
	}
	st, _, err := s.Stats(1000)
	if err != nil {
		t.Fatal(err)
	}
	if st[4].Blocks != 1 || st[4].ShareLast != 250 || st[7].Attestations != 1 || st[9].Attestations != 1 || st[9].LastAttestationHeight != 1 {
		t.Fatalf("stats %+v", st)
	}
}
