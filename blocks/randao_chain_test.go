package blocks

import (
	"bytes"
	"crypto/rand"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
)

func heldOf(c common.Hash) (h [common.HashLength]byte) {
	copy(h[:], c.GetBytes())
	return h
}

func TestRandaoStepsAroundTheActivation(t *testing.T) {
	const from = 100_000
	t.Cleanup(SetPolicyFeeActivationForTest(from))
	end := int64(from) // the first height of account 1's next period
	for randaoPeriod(1, end) == randaoPeriod(1, from) {
		end++
	}
	for _, c := range []struct {
		name          string
		since, height int64
		want          RandaoStep
	}{
		{"old rule, nothing committed", 0, 50, RandaoChoose},
		{"old rule, due", from - 9, from - 1, RandaoOpen},
		{"old rule, lapsed", 10, 11 + common.RandaoCommitExpiry, RandaoChoose},
		{"a commitment from below is opened once above", from - 1, from, RandaoOpen},
		{"and lapses as it always did", from - 1, from + common.RandaoCommitExpiry, RandaoChoose},
		{"new account above", 0, from, RandaoChoose},
		{"first block after the choice", from, from + 1, RandaoWait},
		{"last waiting block", from, from + randaoMaturity - 1, RandaoWait},
		{"first reveal", from, from + randaoMaturity, RandaoNext},
		{"last block of the period", from, end - 1, RandaoNext},
		{"next period", from, end, RandaoChoose},
		{"a period that ends while waiting", end - 1, end, RandaoChoose},
	} {
		if got := RandaoStepOf(1, c.since, c.height); got != c.want {
			t.Errorf("%s: step %d, want %d", c.name, got, c.want)
		}
	}
	if got := RandaoFreeFrom(1, from); got != end {
		t.Errorf("free from %d, want %d", got, end)
	}
	if got := RandaoFreeFrom(1, from-1); got != from+common.RandaoCommitExpiry {
		t.Errorf("an old commitment is free from %d", got)
	}
}

// No two accounts choose a chain within half of a waiting time of each other,
// and no chain outlives RandaoCommitExpiry.
func TestRandaoPeriodsAreSpread(t *testing.T) {
	starts := map[int64]int{}
	for h := int64(1); h <= common.RandaoCommitExpiry; h++ {
		for n := 1; n <= 255; n++ {
			if randaoPeriod(n, h) != randaoPeriod(n, h-1) {
				for d := int64(0); d < 33; d++ {
					if m, ok := starts[h-d]; ok {
						t.Fatalf("accounts %d and %d start %d blocks apart", m, n, d)
					}
				}
				starts[h] = n
			}
		}
	}
	if len(starts) != 255 {
		t.Fatalf("%d accounts started a period in %d blocks", len(starts), common.RandaoCommitExpiry)
	}
}

func TestRandaoRefusalInEachStep(t *testing.T) {
	const from = 100_000
	t.Cleanup(SetPolicyFeeActivationForTest(from))
	seed := seedOf(5)
	top := RandaoNewCommitment(seed, from)
	r1, ok := RandaoSeedBehind(seed, heldOf(top))
	if !ok {
		t.Fatal("the chain does not open its own commitment")
	}
	r2, _ := RandaoSeedBehind(seed, heldOf(common.GetHashFromBytes(r1)))
	other := RandaoCommitment(seedOf(9))
	wait, next := int64(from+1), int64(from+randaoMaturity)
	for _, c := range []struct {
		name   string
		held   common.Hash
		height int64
		reveal []byte
		commit common.Hash
		ok     bool
	}{
		{"waiting, unchanged", top, wait, nil, top, true},
		{"waiting, a new commitment", top, wait, nil, other, false},
		{"waiting, a reveal", top, wait, r1, common.GetHashFromBytes(r1), false},
		{"the next seed", top, next, r1, common.GetHashFromBytes(r1), true},
		{"the seed after it", common.GetHashFromBytes(r1), next + 1, r2, common.GetHashFromBytes(r2), true},
		{"a seed skipped", top, next, r2, common.GetHashFromBytes(r2), false},
		{"no reveal", top, next, nil, top, false},
		{"a chosen commitment after the reveal", top, next, r1, other, false},
	} {
		err := RandaoRefusal(1, heldOf(c.held), from, c.height, c.reveal, c.commit)
		if (err == nil) != c.ok {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	// A commitment of the old rule, also of an older program.
	old := heldOf(RandaoCommitment(seed))
	if err := RandaoRefusal(1, old, from-1, from, seed, other); err != nil {
		t.Errorf("the last old commitment: %v", err)
	}
	if RandaoRefusal(1, old, from-1, from, nil, other) == nil {
		t.Error("the last old commitment may be withheld")
	}
}

// A chain has a seed for every block of a period, the last one included.
func TestRandaoChainLastsAWholePeriod(t *testing.T) {
	t.Cleanup(SetPolicyFeeActivationForTest(1))
	seed, blocks := seedOf(3), int64(0)
	held := RandaoNewCommitment(seed, 1)
	all := [][]byte{seed}
	for int64(len(all)) < common.RandaoCommitExpiry {
		all = append(all, RandaoCommitment(all[len(all)-1]).GetBytes())
	}
	for i := len(all) - 1; i >= 0; i-- {
		if RandaoCommitment(all[i]) != held {
			t.Fatalf("seed %d does not open", i)
		}
		held = common.GetHashFromBytes(all[i])
		blocks++
	}
	if blocks != common.RandaoCommitExpiry {
		t.Fatalf("%d blocks", blocks)
	}
	if s, ok := RandaoSeedBehind(seed, heldOf(RandaoCommitment(seed))); !ok || !bytes.Equal(s, seed) {
		t.Fatal("the last seed is not found")
	}
	if _, ok := RandaoSeedBehind(seedOf(4), heldOf(held)); ok {
		t.Fatal("a foreign seed opens the chain")
	}
}

// The attack of the report of 31 December 2026. Account 1 of n equal accounts
// tries seeds, whenever the rules let it choose one, until it wins the block
// after next. Under the old rule it soon makes every block; under the new one
// it keeps its fair share.
func TestRandaoSeedChoiceCannotKeepTheLottery(t *testing.T) {
	defer account.TakeWriterForTest()()
	t.Cleanup(account.SnapshotStateForTest())
	const n, span = 4, 700
	old := grindingShare(t, 1<<40, n, span)
	now := grindingShare(t, 1, n, span)
	t.Logf("share of the last %d blocks: %.2f under the old rule, %.2f under the new", span/2, old, now)
	if old < 0.95 {
		t.Errorf("the attack does not work under the old rule (%.2f): the test proves nothing", old)
	}
	if now > 0.45 {
		t.Errorf("the attacker made %.2f of the blocks under the new rule", now)
	}
}

// grindingShare is the part of the last span/2 of span blocks that account 1
// makes, every block judged by the node's own rules.
func grindingShare(t *testing.T, activation int64, n int, span int64) float64 {
	defer SetPolicyFeeActivationForTest(activation)()
	account.ResetStateForTest()
	type chain struct {
		seed []byte
		held common.Hash
	}
	var tip Block
	tip.BlockHash = common.GetHashFromBytes(randSeed(t))
	tip.BaseBlock.BaseHeader.Difficulty, tip.BaseBlock.BlockTimeStamp = 1000, 1_000_000
	times := []int64{1_000_000}
	difficulty := func(parent Block, times []int64) int32 {
		h, anchor := parent.GetHeader().Height+1, int64(0)
		if a := AnchorHeight(h); a >= 0 {
			anchor = times[a]
		}
		return DifficultyAt(parent.GetHeader().Difficulty, parent.GetBlockTimeStamp(), anchor, h)
	}
	winner := func(parent Block, d int32) (int, int64) {
		h, id := parent.GetHeader().Height+1, 0
		var best Block
		for i := 1; i <= n; i++ {
			ts, ok := WinningSecond(parent, common.GetDelegatedAccountAddress(int16(i)), h, 0, parent.GetBlockTimeStamp()+5000, 0, d)
			var b Block
			b.BaseBlock.BaseHeader.Height, b.BaseBlock.BlockTimeStamp = h, ts
			b.BaseBlock.BaseHeader.DelegatedAccount = common.GetDelegatedAccountAddress(int16(i))
			if ok && (id == 0 || BetterAtEqualHeight(b, best, parent)) {
				id, best = i, b
			}
		}
		return id, best.GetBlockTimeStamp()
	}
	chains, late := map[int]*chain{}, 0
	for h := int64(1); h <= span; h++ {
		d := difficulty(tip, times)
		id, ts := winner(tip, d)
		_, since := account.GetRandCommit(id)
		step := RandaoStepOf(id, since, h)
		var b Block
		b.BaseBlock.BaseHeader.Height, b.BaseBlock.BaseHeader.Difficulty, b.BaseBlock.BlockTimeStamp = h, d, ts
		b.BaseBlock.BaseHeader.DelegatedAccount = common.GetDelegatedAccountAddress(int16(id))
		if step.Reveals() {
			c := chains[id]
			b.BaseBlock.RandReveal, _ = RandaoSeedBehind(c.seed, heldOf(c.held))
		}
		_, b.BaseBlock.RandMix, b.BaseBlock.RandOracle = RandaoFields(tip, h, b.BaseBlock.RandReveal, nil)
		switch step {
		case RandaoWait:
			b.BaseBlock.RandCommit = chains[id].held
		case RandaoNext:
			b.BaseBlock.RandCommit = common.GetHashFromBytes(b.BaseBlock.RandReveal)
			chains[id].held = b.BaseBlock.RandCommit
		default:
			seed, seen := randSeed(t), append(append([]int64{}, times...), ts)
			d1 := difficulty(b, seen)
			if next, ts1 := winner(b, d1); id == 1 && next == 1 {
				for try := 0; try < 500; try++ {
					var b1 Block
					b1.BaseBlock.BaseHeader.Height, b1.BaseBlock.BaseHeader.Difficulty, b1.BaseBlock.BlockTimeStamp = h+1, d1, ts1
					_, b1.BaseBlock.RandMix, _ = RandaoFields(b, h+1, seed, nil)
					if w, _ := winner(b1, difficulty(b1, append(append([]int64{}, seen...), ts1))); w == 1 {
						break
					}
					seed = randSeed(t)
				}
			}
			b.BaseBlock.RandCommit = RandaoNewCommitment(seed, h)
			chains[id] = &chain{seed, b.BaseBlock.RandCommit}
		}
		b.BaseBlock.BaseHeader.SignatureMessage = blockNonce(b, tip)
		for _, err := range []error{verifyRandaoStateless(b, tip), verifyRandaoReveal(b), CheckLotteryWeighted(b, tip, 0), applyRandaoCommit(b)} {
			if err != nil {
				t.Fatalf("block %d of account %d: %v", h, id, err)
			}
		}
		if id == 1 && h > span/2 {
			late++
		}
		tip, times = b, append(times, ts)
	}
	return float64(late) / float64(span/2)
}

func randSeed(t *testing.T) []byte {
	s := make([]byte, randaoSeedLength)
	if _, err := rand.Read(s); err != nil {
		t.Fatal(err)
	}
	return s
}
