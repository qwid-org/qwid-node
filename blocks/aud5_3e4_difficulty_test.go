package blocks

import (
	"errors"
	"fmt"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
)

// AUD5-3E-4 (stage 3E section 4, DEVNET-05): the difficulty controller. A
// block's difficulty follows from its parent's and ONE ancestor timestamp,
// read through a TimeSource on every path; the same value for every second
// a producer may stamp.

// withBlockTimeInterval sets common.BlockTimeInterval for one test.
func withBlockTimeInterval(t *testing.T, T int64) {
	t.Helper()
	saved := common.BlockTimeInterval
	common.BlockTimeInterval = T
	t.Cleanup(func() { common.BlockTimeInterval = saved })
}

// spacedTimes answers every height up to top's as if each block below top
// had been stamped BlockTimeInterval before the next: the anchors of a block
// built on a parent nobody stored, for tests that judge such a block with
// CheckBaseBlockWith.
type spacedTimes struct{ top Block }

func (s spacedTimes) TimestampAt(h int64) (int64, error) {
	th := s.top.GetHeader().Height
	if h < 0 || h > th {
		return 0, ErrAnchorUnavailable
	}
	return s.top.GetBlockTimeStamp() - common.BlockTimeInterval*(th-h), nil
}

// testTimesFor is the time source a test block on parent is built with: our
// stored chain when parent is the stored block at its height; for a parent
// not stored, the run of its unstored ancestors resealParents knows down to a
// stored block, then our stored chain (a sync batch's anchors); otherwise
// spacedTimes.
func testTimesFor(parent Block) TimeSource {
	stored := func(b Block) bool {
		if database.MainDB == nil {
			return false
		}
		hash, found, err := readStoredBlockHash(b.GetHeader().Height)
		return err == nil && found && string(hash) == string(b.BlockHash.GetBytes())
	}
	var run []Block
	for b := parent; ; {
		if stored(b) {
			if len(run) == 0 {
				return StoredTimes(b)
			}
			for i, j := 0, len(run)-1; i < j; i, j = i+1, j-1 {
				run[i], run[j] = run[j], run[i]
			}
			return ChainTimes(run, StoredTimes(b))
		}
		run = append(run, b)
		up, ok := resealParents[b.GetHeader().PreviousHash]
		if !ok || len(run) > 64 {
			return spacedTimes{top: parent}
		}
		b = up
	}
}

// minedSecond is the first second from `from` on - after parent's - in which
// delegated wins the lottery at height with difficulty d and no bonus. At
// the floor 500 about a quarter of all seconds win; no lottery hook.
func minedSecond(t testing.TB, parent Block, delegated common.Address, height, from int64, d int32) int64 {
	t.Helper()
	s, ok := WinningSecond(parent, delegated, height, from, from+1_000_000, 0, d)
	if !ok {
		t.Fatalf("no winning second within 10^6 seconds at height %d, difficulty %d", height, d)
	}
	return s
}

// storeSpacedChain stores unsigned blocks 0..top, stamped BlockTimeInterval
// apart with top at topTs, each declaring difficulty d, and returns them.
// They are only stored, never verified: the anchors of the blocks tests
// build on them.
func storeSpacedChain(t *testing.T, top, topTs int64, d int32) []Block {
	t.Helper()
	sig, err := common.GetSignatureFromBytes(make([]byte, common.SignatureLength()), common.EmptyAddress())
	if err != nil {
		t.Fatal(err)
	}
	chain := make([]Block, 0, top+1)
	prev := common.EmptyHash()
	for h := int64(0); h <= top; h++ {
		bl := Block{BaseBlock: BaseBlock{
			BaseHeader: BaseHeader{PreviousHash: prev, Height: h, Difficulty: d,
				Encryption1: []byte{}, Encryption2: []byte{}, SignatureMessage: []byte{1}, Signature: sig},
			BlockTimeStamp:  topTs - common.BlockTimeInterval*(top-h),
			Supply:          1_000_000_000_000,
			PriceOracleData: []byte{}, RandOracleData: []byte{},
		}, TransactionsHashes: []common.Hash{}}
		if bl.BlockHash, err = bl.CalcBlockHash(); err != nil {
			t.Fatal(err)
		}
		if err := bl.StoreBlock(); err != nil {
			t.Fatal(err)
		}
		chain = append(chain, bl)
		prev = bl.BlockHash
	}
	return chain
}

// runOf builds blocks at heights first.. stamped at ts with difficulty d
// (only height, timestamp and difficulty matter to a time source).
func runOf(first int64, d int32, ts ...int64) []Block {
	out := make([]Block, len(ts))
	for i, s := range ts {
		out[i] = Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: first + int64(i), Difficulty: d}, BlockTimeStamp: s}}
	}
	return out
}

func TestDifficultyControllerRule(t *testing.T) {
	withBlockTimeInterval(t, 10)
	for _, c := range []struct {
		name               string
		parentD            int32
		parentTs, anchorTs int64
		h                  int64
		want               int32
	}{
		// Blocks 1 and 2: the parent's difficulty, whatever the times.
		{"h=1 keeps d0", 820, 1_000, 0, 1, 820},
		{"h=2 keeps d1", 820, 1_000, 999, 2, 820},
		// h = 3, w = 1: step = 4*(10*1 - span)/1.
		{"h=3 span 10 = T*w: unchanged", 820, 110, 100, 3, 820},
		{"h=3 span 5: 4*(10-5)/1 = +20", 820, 105, 100, 3, 840},
		// h = 4, w = 2: the least span is 2 (timestamps strictly increase).
		{"h=4 span 20 = T*w: unchanged", 820, 120, 100, 4, 820},
		{"h=4 span 2: 4*(20-2)/2 = +36, the largest rise", 820, 102, 100, 4, 856},
		// h = 5, w = 3: Go division truncates toward zero.
		{"h=5 span 32: 4*(30-32)/3 = -8/3 = -2 (not -3)", 820, 132, 100, 5, 818},
		{"h=5 span 28: 4*(30-28)/3 = 8/3 = +2", 820, 128, 100, 5, 822},
		// h = 6, w = 4 (and every later height).
		{"h=6 span 40 = T*w: unchanged", 820, 140, 100, 6, 820},
		{"h=6 span 400: 4*(40-400)/4 = -360, clamped to -120", 820, 500, 100, 6, 700},
		{"h=6 span 4: 4*(40-4)/4 = +36", 820, 104, 100, 6, 856},
		{"h=100 span 41: 4*(40-41)/4 = -1", 820, 141, 100, 100, 819},
		// The difficulty clamps.
		{"floor: 520 - 120 = 400 -> 500", 520, 500, 100, 6, 500},
		{"ceiling: 12790 + 36 = 12826 -> 12800", 12790, 104, 100, 6, 12800},
	} {
		if got := DifficultyAt(c.parentD, c.parentTs, c.anchorTs, c.h); got != c.want {
			t.Errorf("%s: DifficultyAt = %d, want %d", c.name, got, c.want)
		}
		if !ValidDifficulty(c.want, c.parentD, c.parentTs, c.anchorTs, c.h) || ValidDifficulty(c.want+1, c.parentD, c.parentTs, c.anchorTs, c.h) {
			t.Errorf("%s: ValidDifficulty does not accept exactly %d", c.name, c.want)
		}
	}
	// The anchor: h-1-min(4, h-2) from height 3, none below.
	for h, want := range map[int64]int64{0: -1, 1: -1, 2: -1, 3: 1, 4: 1, 5: 1, 6: 1, 7: 2, 100: 95} {
		if got := AnchorHeight(h); got != want {
			t.Errorf("AnchorHeight(%d) = %d, want %d", h, got, want)
		}
	}
	// NextDifficulty reads the parent and the anchor from the source:
	// heights 1..6 stamped 100, 102, 104, 106, 108, 110; block 7 on block 6
	// is judged on span ts(6) - ts(2) = 8 over w = 4: 4*(40-8)/4 = +32.
	run := runOf(1, 820, 100, 102, 104, 106, 108, 110)
	d, err := NextDifficulty(run[5], ChainTimes(run, nil))
	if err != nil || d != 852 {
		t.Fatalf("NextDifficulty on block 6 = %d, %v; want 852", d, err)
	}
	// Block 3 on block 2 (w = 1): span ts(2) - ts(1) = 2: 4*(10-2) = +32.
	if d, err := NextDifficulty(run[1], ChainTimes(run, nil)); err != nil || d != 852 {
		t.Fatalf("NextDifficulty on block 2 = %d, %v; want 852", d, err)
	}
	// Block 2 on block 1 reads no anchor at all.
	if d, err := NextDifficulty(run[0], ChainTimes(nil, nil)); err != nil || d != 820 {
		t.Fatalf("NextDifficulty on block 1 = %d, %v; want 820 without an anchor", d, err)
	}
}

// Review focus 4: the first block whose window holds a long outage takes
// the largest step down; the difficulty never leaves the floor, and the
// blocks after it follow the formula.
func TestFirstBlockAfterOutage(t *testing.T) {
	withBlockTimeInterval(t, 10)
	const day = int64(86_400)
	// Blocks 95..99 stamped T apart, block 100 three days after block 99,
	// at difficulty 600.
	ts := []int64{1_000, 1_010, 1_020, 1_030, 1_040, 1_040 + 3*day}
	run := runOf(95, 600, ts...)
	// Block 101 on block 100: span = ts(100) - ts(96) = 3 days + 30 s:
	// 4*(40 - span)/4 = -259,190 -> -120; 600 - 120 = 480 -> the floor 500.
	d, err := NextDifficulty(run[5], ChainTimes(run, nil))
	if err != nil || d != common.MinDifficulty {
		t.Fatalf("first block after the outage: difficulty %d, %v; want the floor %d", d, err, common.MinDifficulty)
	}
	// The next blocks at T: 102..104's windows still hold the outage
	// (anchors 97, 98, 99): -120 each, at the floor. Block 105's anchor is
	// 100: span 40 -> step 0. Then three fast blocks (2 s): block 106's span
	// ts(105) - ts(101) = 10+10+10+2 = 32: 4*(40-32)/4 = +8; block 107's 24:
	// +16; block 108's 16: +24.
	want := map[int64]int32{102: 500, 103: 500, 104: 500, 105: 500, 106: 508, 107: 524, 108: 548}
	parent := run[5]
	parent.BaseBlock.BaseHeader.Difficulty = d
	next := []int64{10, 10, 10, 10, 2, 2, 2} // blocks 101..107 after their parents
	for i, gap := range next {
		bl := runOf(parent.GetHeader().Height+1, 0, parent.GetBlockTimeStamp()+gap)[0]
		bl.BaseBlock.BaseHeader.Difficulty, err = NextDifficulty(parent, ChainTimes(run, nil))
		if err != nil {
			t.Fatal(err)
		}
		if bl.GetHeader().Difficulty < common.MinDifficulty {
			t.Fatalf("block %d below the floor: %d", bl.GetHeader().Height, bl.GetHeader().Difficulty)
		}
		run = append(run, bl)
		parent = bl
		h := int64(102 + i)
		got, err := NextDifficulty(parent, ChainTimes(run, nil))
		if err != nil || got != want[h] {
			t.Fatalf("block %d: difficulty %d, %v; want %d", h, got, err, want[h])
		}
	}
}

// Q13: block 1 used to be exempt from the timestamp rules - stamped at any
// time, it held block 2 back until the clock reached it.
func TestBlock1NotInFuture(t *testing.T) {
	now := common.GetCurrentTimeStampInSecond()
	genesis := timestampBlock(0, now-1_000)
	if err := validateBlockTimestamp(timestampBlock(1, now+common.MaxBlockForwardInTime+1), genesis, true); err == nil {
		t.Fatal("block 1 stamped now+16 s was accepted")
	}
	if err := validateBlockTimestamp(timestampBlock(1, now+common.MaxBlockForwardInTime), genesis, true); err != nil {
		t.Fatalf("block 1 stamped now+15 s was refused: %v", err)
	}
	// Its lower bound is the genesis timestamp, nothing else.
	if err := validateBlockTimestamp(timestampBlock(1, now-1_000), genesis, true); err == nil {
		t.Fatal("block 1 stamped at the genesis second was accepted")
	}
	if err := validateBlockTimestamp(timestampBlock(1, now-999), genesis, false); err != nil {
		t.Fatalf("block 1 one second after genesis was refused: %v", err)
	}
}

// difficultyTestBlock is signedTestBlock with the difficulty the controller
// derives on parent from times and the first winning second from parent's
// second + 1.
func difficultyTestBlock(t *testing.T, k stageBKey, parent Block, times TimeSource) Block {
	t.Helper()
	d, err := NextDifficulty(parent, times)
	if err != nil {
		t.Fatal(err)
	}
	h := parent.GetHeader().Height + 1
	ts := minedSecond(t, parent, common.GetDelegatedAccountAddress(1), h, parent.GetBlockTimeStamp()+1, d)
	return signedTestBlockAt(t, k, h, parent, common.Hash{}, d, ts)
}

// difficultyBatch stores our chain 0..9 (difficulty 820, ten seconds apart,
// in the past) and builds n blocks above it, none stored.
func difficultyBatch(t *testing.T, n int) (stageBKey, Block, []Block) {
	t.Helper()
	k, tip := headerTestSetup(t)
	batch := make([]Block, 0, n)
	parent := tip
	for i := 0; i < n; i++ {
		bl := difficultyTestBlock(t, k, parent, ChainTimes(batch, StoredTimes(tip)))
		batch = append(batch, bl)
		parent = bl
	}
	return k, tip, batch
}

// Review focus 1: block k+1 of a sync batch is judged before block k is
// stored - its anchor comes from the batch, then the stored chain.
func TestBatchAnchorsBeforeStore(t *testing.T) {
	_, tip, batch := difficultyBatch(t, 6)
	parent := tip
	for i, bl := range batch {
		tree, err := CheckBaseBlockWith(bl, parent, false, ChainTimes(batch[:i], StoredTimes(tip)))
		tree.Destroy()
		if err != nil {
			t.Fatalf("batch block %d refused with the batch's anchors: %v", bl.GetHeader().Height, err)
		}
		parent = bl
	}
	// Block 5 of the batch (height 15, anchor 10 = the batch's first) judged
	// on the stored chain alone: its parent is not stored.
	tree, err := CheckBaseBlock(batch[5], batch[4], false)
	tree.Destroy()
	if !errors.Is(err, ErrAnchorUnavailable) {
		t.Fatalf("a batch block judged on our stored chain alone: %v, want ErrAnchorUnavailable", err)
	}
}

// One table over the anchor sources of section 4.2.
func TestDifficultyAnchorSources(t *testing.T) {
	_, tip, batch := difficultyBatch(t, 6)
	for _, c := range []struct {
		name   string
		block  Block
		parent Block
		times  TimeSource
	}{
		// A sync batch: the batch's earlier blocks, then our stored chain.
		{"batch", batch[3], batch[2], ChainTimes(batch[:3], StoredTimes(tip))},
		// A fork run above a stored ancestor: the run, then the stored chain.
		{"fork run above the stored ancestor", batch[4], batch[3], ChainTimes(batch[:4], StoredTimes(tip))},
		// The stored chain: the first block of the batch, on our tip.
		{"stored chain", batch[0], tip, StoredTimes(tip)},
		// A run whose anchors all lie in it: nothing below is read.
		{"run alone", batch[5], batch[4], ChainTimes(batch, nil)},
	} {
		tree, err := CheckBaseBlockWith(c.block, c.parent, false, c.times)
		tree.Destroy()
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	// The same source with the run cut short: the anchor is not held.
	tree, err := CheckBaseBlockWith(batch[4], batch[3], false, ChainTimes(batch[3:4], nil))
	tree.Destroy()
	if !errors.Is(err, ErrAnchorUnavailable) {
		t.Fatalf("an anchor below the run: %v, want ErrAnchorUnavailable", err)
	}
	// A failed read of our block storage is a local fault, no verdict.
	restore := database.FailReadsForTest(common.BlockByHeightDBPrefix)
	tree, err = CheckBaseBlockWith(batch[1], batch[0], false, ChainTimes(batch[:1], StoredTimes(tip)))
	restore()
	tree.Destroy()
	if !errors.Is(err, ErrLocalStorage) {
		t.Fatalf("a read fault of the block store: %v, want ErrLocalStorage", err)
	}
	// StoredTimes refuses a parent that is not our stored block.
	other := tip
	other.BaseBlock.BlockTimeStamp++
	other.BlockHash, _ = other.CalcBlockHash()
	if _, err := StoredTimes(other).TimestampAt(other.GetHeader().Height - 4); !errors.Is(err, ErrAnchorUnavailable) {
		t.Fatalf("StoredTimes of a block we did not store: %v, want ErrAnchorUnavailable", err)
	}
}

// Producer parity: a candidate declares NextDifficulty on the stored chain;
// one unit more is refused by the check every path runs.
func TestWinningSecondUsesBlockDifficulty(t *testing.T) {
	k, tip, batch := difficultyBatch(t, 1)
	d, err := NextDifficulty(tip, StoredTimes(tip))
	if err != nil {
		t.Fatal(err)
	}
	if batch[0].GetHeader().Difficulty != d {
		t.Fatalf("built with %d, NextDifficulty %d", batch[0].GetHeader().Difficulty, d)
	}
	tree, err := CheckBaseBlock(batch[0], tip, true)
	tree.Destroy()
	if err != nil {
		t.Fatalf("the block built at NextDifficulty is refused: %v", err)
	}
	// d+1, its lottery won at d+1: refused for the difficulty, on the live
	// path and in a batch alike, and no local fault.
	ts := minedSecond(t, tip, common.GetDelegatedAccountAddress(1), tip.GetHeader().Height+1, tip.GetBlockTimeStamp()+1, d+1)
	bad := signedTestBlockAt(t, k, tip.GetHeader().Height+1, tip, common.Hash{}, d+1, ts)
	for name, check := range map[string]func() error{
		"live (stored anchors)": func() error {
			tree, err := CheckBaseBlock(bad, tip, true)
			tree.Destroy()
			return err
		},
		"batch (chain anchors)": func() error {
			tree, err := CheckBaseBlockWith(bad, tip, false, ChainTimes(nil, StoredTimes(tip)))
			tree.Destroy()
			return err
		},
	} {
		err := check()
		if err == nil || errors.Is(err, ErrLocalStorage) || errors.Is(err, ErrAnchorUnavailable) {
			t.Fatalf("%s: a block declaring d+1: %v, want a difficulty refusal", name, err)
		}
		if want := fmt.Sprintf("declared difficulty %d does not match the expected difficulty %d", d+1, d); err.Error() != want {
			t.Fatalf("%s: %q, want %q", name, err, want)
		}
	}
}

// One difficulty per block: every second a producer may stamp is judged at
// the value NextDifficulty gives - the parity of WinningSecond with the check.
func TestWinningSecondDifficultyIndependentOfSecond(t *testing.T) {
	k, tip := headerTestSetup(t)
	d, err := NextDifficulty(tip, StoredTimes(tip))
	if err != nil {
		t.Fatal(err)
	}
	h := tip.GetHeader().Height + 1
	delegated := common.GetDelegatedAccountAddress(1)
	won := 0
	for s := tip.GetBlockTimeStamp() + 1; s <= tip.GetBlockTimeStamp()+60; s++ {
		at, ok := WinningSecond(tip, delegated, h, s, s, 0, d)
		if ok != validProof(lotteryHash(NonceMessage(s, delegated, tip, h)), d) {
			t.Fatalf("second %d: WinningSecond %v, the ticket at d=%d %v", s, ok, d, !ok)
		}
		if !ok {
			continue
		}
		won++
		// A block stamped at this second, declaring d, passes the check -
		// whatever the second.
		bl := signedTestBlockAt(t, k, h, tip, common.Hash{}, d, at)
		tree, err := CheckBaseBlock(bl, tip, true)
		tree.Destroy()
		if err != nil {
			t.Fatalf("a block stamped %d s after its parent at d=%d is refused: %v", at-tip.GetBlockTimeStamp(), d, err)
		}
	}
	if won == 0 {
		t.Fatal("no second of the first minute wins: the fixture proves nothing")
	}
}

// storeWithAnchors stores *bl and, below it, its ancestry at the heights
// bl.h-DifficultyWindow..bl.h-1 as far as it is not stored: placeholder
// blocks stamped BlockTimeInterval apart below bl, each stored under the hash
// its child names (the stored source walks a parent's ancestry by hash,
// stage 3E fix round 1) - the anchors a block on bl is judged with on our
// stored chain, for a test whose chain starts at bl. A *bl without a
// signature gets a placeholder one (and its hash is recomputed), so it
// decodes when it is read as an anchor itself.
func storeWithAnchors(t *testing.T, bl *Block) {
	t.Helper()
	sig, err := common.GetSignatureFromBytes(make([]byte, common.SignatureLength()), common.EmptyAddress())
	if err != nil {
		t.Fatal(err)
	}
	if len(bl.GetHeader().Signature.GetBytes()) == 0 {
		bl.BaseBlock.BaseHeader.Signature = sig
		if bl.BlockHash, err = bl.CalcBlockHash(); err != nil {
			t.Fatal(err)
		}
	}
	if err := bl.StoreBlock(); err != nil {
		t.Fatal(err)
	}
	h := bl.GetHeader().Height
	key := bl.GetHeader().PreviousHash
	for a := h - 1; a >= max(0, h-common.DifficultyWindow); a-- {
		raw, found, err := database.MainDB.GetOptional(append(common.BlocksDBPrefix[:], key.GetBytes()...))
		if err != nil {
			t.Fatal(err)
		}
		if found {
			stored, err := Block{}.GetFromBytes(raw)
			if err != nil {
				t.Fatal(err)
			}
			key = stored.GetHeader().PreviousHash
			continue
		}
		nb, err := common.CalcHashToByte([]byte(fmt.Sprintf("test anchor below %d", a)))
		if err != nil {
			t.Fatal(err)
		}
		next := common.GetHashFromBytes(nb)
		anchor := Block{BaseBlock: BaseBlock{
			BaseHeader: BaseHeader{PreviousHash: next, Height: a, Difficulty: bl.GetHeader().Difficulty, Encryption1: []byte{}, Encryption2: []byte{},
				SignatureMessage: []byte{1}, Signature: sig},
			BlockTimeStamp: bl.GetBlockTimeStamp() - common.BlockTimeInterval*(h-a),
			Supply:         bl.GetBlockSupply(), PriceOracleData: []byte{}, RandOracleData: []byte{},
		}, TransactionsHashes: []common.Hash{}}
		if err := database.MainDB.Put(append(common.BlocksDBPrefix[:], key.GetBytes()...), anchor.GetBytes()); err != nil {
			t.Fatal(err)
		}
		if _, found, err := readStoredBlockHash(a); err != nil {
			t.Fatal(err)
		} else if !found {
			if err := database.MainDB.Put(append(common.BlockByHeightDBPrefix[:], common.GetByteInt64(a)...), key.GetBytes()); err != nil {
				t.Fatal(err)
			}
		}
		key = next
	}
}
