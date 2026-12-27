package handlers

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

func hashOf(b ...byte) common.Hash {
	h := common.Hash{}
	copy(h[:], b)
	return h
}

// chainOf builds heights 0..n on one branch; tag tells branches apart.
func chainOf(n int64, tag byte) map[int64]blockPoint {
	m := map[int64]blockPoint{}
	for h := int64(0); h <= n; h++ {
		p := blockPoint{Height: h, Timestamp: 1000 + 10*h, Difficulty: 800, Hash: hashOf(tag, byte(h), byte(h>>8), 1)}
		if h > 0 {
			p.Prev = m[h-1].Hash
		}
		m[h] = p
	}
	return m
}

func sourceOf(m map[int64]blockPoint, reads *[]int64) blockSource {
	return func(h int64) (blockPoint, bool) {
		*reads = append(*reads, h)
		p, ok := m[h]
		return p, ok
	}
}

// The window is server state all visitors share: a refresh reads only the
// blocks it does not hold yet, never more than the per-request bound (S8-02).
func TestNetworkWindowReadsOnlyNewBlocks(t *testing.T) {
	chain := chainOf(300, 1)
	var reads []int64
	w := &networkWindow{size: 100, readsPerRefresh: 50}

	got := w.refresh(200, sourceOf(chain, &reads))
	if len(reads) != 50 || len(got) != 50 || got[0].Height != 151 || got[49].Height != 200 {
		t.Fatalf("first refresh: %d reads, %d points (%v..), want 50 newest", len(reads), len(got), got[0].Height)
	}
	reads = nil
	got = w.refresh(200, sourceOf(chain, &reads))
	// The tip is read again (a block of its height may have replaced it), so
	// 49 reads are left for older blocks.
	if len(got) != 99 || got[0].Height != 102 {
		t.Fatalf("second refresh: %d points from %d, want 99 from 102", len(got), got[0].Height)
	}
	if len(reads) > 50 {
		t.Fatalf("second refresh made %d reads, bound is 50", len(reads))
	}
	reads = nil
	got = w.refresh(202, sourceOf(chain, &reads))
	// Only the two new blocks: the block they link to is held and is not
	// read again.
	if len(reads) != 2 {
		t.Fatalf("two new blocks cost %d reads (%v), want 2", len(reads), reads)
	}
	if len(got) != 100 || got[0].Height != 103 || got[99].Height != 202 {
		t.Fatalf("window after two blocks: %d..%d (%d)", got[0].Height, got[len(got)-1].Height, len(got))
	}
}

// After a fork rewind the cached blocks of the abandoned branch must go: the
// window follows the hashes each block names, not the heights.
func TestNetworkWindowFollowsAReorg(t *testing.T) {
	a := chainOf(120, 1)
	var reads []int64
	w := &networkWindow{size: 20, readsPerRefresh: 50}
	w.refresh(120, sourceOf(a, &reads))

	// Branch b shares 0..115 with a and differs from 116.
	b := chainOf(121, 1)
	for h := int64(116); h <= 121; h++ {
		p := b[h]
		p.Hash = hashOf(2, byte(h), 0, 1)
		p.Prev = b[h-1].Hash
		p.TxCount = 7
		b[h] = p
	}
	reads = nil
	got := w.refresh(121, sourceOf(b, &reads))
	for _, p := range got {
		if p.Height >= 116 && p.TxCount != 7 {
			t.Fatalf("height %d still shows the abandoned branch", p.Height)
		}
	}
	for i := 1; i < len(got); i++ {
		if got[i].Prev != got[i-1].Hash {
			t.Fatalf("window does not link at %d", got[i].Height)
		}
	}
	if len(reads) > 8 {
		t.Fatalf("a 5-block reorg cost %d reads: %v", len(reads), reads)
	}
}

// A height the node does not answer leaves a shorter window, never a gap.
func TestNetworkWindowStopsAtAnUnreadableBlock(t *testing.T) {
	chain := chainOf(50, 1)
	delete(chain, 45)
	var reads []int64
	w := &networkWindow{size: 20, readsPerRefresh: 50}
	got := w.refresh(50, sourceOf(chain, &reads))
	if len(got) != 5 || got[0].Height != 46 {
		t.Fatalf("got %d points from %v, want 46..50", len(got), got)
	}
}

func TestSummarizeNetwork(t *testing.T) {
	var pts []blockPoint
	// Heights 10..14, 10 s apart but one 30 s gap; producers 1,1,2,1,3.
	times := []int64{100, 110, 120, 150, 160}
	prod := []int{1, 1, 2, 1, 3}
	for i := range times {
		pts = append(pts, blockPoint{Height: 10 + int64(i), Timestamp: times[i], Difficulty: int32(800 + i), TxCount: i,
			Fee: int64(i) * 100000000, Delegated: prod[i], Attestations: 2, Proofs: 3, Bytes: 1000})
	}
	s := summarizeNetwork(pts)
	if s.AvgBlockTime != 15 {
		t.Errorf("average block time %v, want 15 (60 s over 4 intervals)", s.AvgBlockTime)
	}
	if len(s.Blocks) != 5 || s.Blocks[0].BlockTime != 0 || s.Blocks[3].BlockTime != 30 {
		t.Errorf("block times %+v", s.Blocks)
	}
	// 1+2+3+4 transactions in the 60 s after the first block.
	if s.Tps < 0.166 || s.Tps > 0.167 {
		t.Errorf("tps %v, want 10/60", s.Tps)
	}
	if s.AvgAttestations != 2 || s.Transactions != 10 {
		t.Errorf("attestations %v, transactions %v", s.AvgAttestations, s.Transactions)
	}
	if len(s.Producers) != 3 || s.Producers[0].ID != 1 || s.Producers[0].Blocks != 3 || s.Producers[0].LastHeight != 13 || s.Producers[0].LastTime != 150 {
		t.Errorf("producers %+v, want account 1 first with 3 blocks, last at 13", s.Producers)
	}
	if s.Best.Height != 14 || s.Best.Timestamp != 160 || s.Best.Difficulty != 804 {
		t.Errorf("best %+v", s.Best)
	}
}

// Block 0 carries the config's date, not a production time: its distance to
// block 1 is no block time.
func TestSummaryLeavesOutTheGenesisInterval(t *testing.T) {
	pts := []blockPoint{{Height: 0, Timestamp: 5}, {Height: 1, Timestamp: 1000000, TxCount: 4}, {Height: 2, Timestamp: 1000008, TxCount: 4}}
	s := summarizeNetwork(pts)
	if s.Blocks[1].BlockTime != 0 || s.AvgBlockTime != 8 {
		t.Errorf("block 1 time %v, average %v; want 0 and 8", s.Blocks[1].BlockTime, s.AvgBlockTime)
	}
	if s.Tps != 0.5 {
		t.Errorf("tps %v, want 4 transactions over 8 s", s.Tps)
	}
	if e := summarizeNetwork(nil); len(e.Blocks) != 0 || e.AvgBlockTime != 0 {
		t.Errorf("empty window: %+v", e)
	}
}

// The validator list adds stake to the producers and lists the staked
// accounts that produced nothing after them; an account without stake is not
// a row.
func TestNetworkProducersWithValidators(t *testing.T) {
	s := networkSummary{Producers: []networkProducer{{ID: 2, Blocks: 4}, {ID: 9, Blocks: 1}}}
	withValidators(&s, ValidatorsResponse{TotalStaked: 60, Validators: []ValidatorInfo{
		{ID: 1, TotalStaked: 10, StakerCount: 1, OperatorAddress: "00000000000000000000000000000000000000aa"},
		{ID: 2, TotalStaked: 30, StakerCount: 3, IsOperational: true},
		{ID: 3, TotalStaked: 20},
		{ID: 4, TotalStaked: 0},
	}})
	ids := []int{}
	for _, p := range s.Producers {
		ids = append(ids, p.ID)
	}
	if len(ids) != 4 || ids[0] != 2 || ids[1] != 9 || ids[2] != 3 || ids[3] != 1 {
		t.Fatalf("order %v, want producers 2, 9 and then the idle 3, 1 by stake", ids)
	}
	if p := s.Producers[0]; p.TotalStaked != 30 || p.StakerCount != 3 || !p.IsOperational {
		t.Errorf("producer 2 lacks its stake figures: %+v", p)
	}
	if p := s.Producers[3]; p.OperatorHex != "00000000000000000000000000000000000000aa" || p.Operator == "" || p.Blocks != 0 {
		t.Errorf("idle account 1: %+v", p)
	}
	if s.TotalStaked != 60 {
		t.Errorf("total staked %v", s.TotalStaked)
	}
}

func TestNetworkProducersWithNodes(t *testing.T) {
	s := networkSummary{Producers: []networkProducer{{ID: 2, Blocks: 4}, {ID: 9, Blocks: 1}}}
	withNodes(&s, map[int]networkNode{9: {Name: "nine", Height: 5}, 4: {Name: "four"}})
	if len(s.Producers) != 3 || s.Producers[0].Node != nil || s.Producers[1].Node == nil || s.Producers[1].Node.Name != "nine" {
		t.Fatalf("producers %+v", s.Producers)
	}
	if p := s.Producers[2]; p.ID != 4 || p.Node == nil || p.Node.Name != "four" {
		t.Fatalf("a reporting node without a row was not listed: %+v", p)
	}
}

// The attesters are ranked by blocks attested, then stake; the producers' rows
// are not touched by them.
func TestNetworkAttestersRanking(t *testing.T) {
	s := summarizeNetwork([]blockPoint{
		{Height: 0, Attesters: []int{99}},
		{Height: 1, Timestamp: 10, Delegated: 1, Attesters: []int{5, 7}},
		{Height: 2, Timestamp: 20, Delegated: 1, Attesters: []int{5, 6}},
	})
	withValidators(&s, ValidatorsResponse{Validators: []ValidatorInfo{
		{ID: 5, TotalStaked: 1000, StakerCount: 1, OperatorAddress: "00000000000000000000000000000000000000aa"},
		{ID: 6, TotalStaked: 1000}, {ID: 7, TotalStaked: 3000},
	}})
	if len(s.Attesters) != 3 || s.Attesters[0].ID != 5 || s.Attesters[1].ID != 7 || s.Attesters[2].ID != 6 {
		t.Fatalf("ranking %+v, want 5 (two blocks), 7 (more stake), 6", s.Attesters)
	}
	if a := s.Attesters[0]; a.Attested != 2 || a.LastHeight != 2 || a.LastTime != 20 || a.TotalStaked != 1000 || a.Operator == "" {
		t.Errorf("attester 5: %+v", a)
	}
	if s.Producers[0].ID != 1 || s.Producers[0].Blocks != 2 {
		t.Errorf("producers %+v", s.Producers)
	}
}
