package blocks

import (
	"math"
	"math/big"
	"math/rand"
	"sort"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// AUD5-3E-4: the simulation of design section 4.3, as a test. The rule is
// the consensus code itself (DifficultyAt, AnchorHeight - integers); the
// lottery is modelled by its exact win probability per second at d: one
// ticket per validator and second, q = 0, a block in the first second any
// validator wins, instant propagation. Floats only for the model's
// probabilities and the statistics.

// winProbability is the exact chance that one ticket wins at difficulty d
// with no bonus: num, the AND of two uniform 128-bit halves (each bit 1 with
// probability 1/4, independently), satisfies num^10 <= 2^e, e = 1280 - d/10
// (validProof) - that is num <= r, r = floor(2^(e/10)) the integer tenth root.
func winProbability(d int32) float64 {
	e := 1280 - int64(d/10)
	if e < 0 {
		return 0
	}
	limit := new(big.Int).Lsh(big.NewInt(1), uint(e))
	// r = the largest integer with r^10 <= 2^e, by bisection.
	lo, hi := big.NewInt(0), new(big.Int).Lsh(big.NewInt(1), 129)
	ten := big.NewInt(10)
	one := big.NewInt(1)
	for new(big.Int).Sub(hi, lo).Cmp(one) > 0 {
		mid := new(big.Int).Rsh(new(big.Int).Add(lo, hi), 1)
		if new(big.Int).Exp(mid, ten, nil).Cmp(limit) <= 0 {
			lo = mid
		} else {
			hi = mid
		}
	}
	r := lo
	if r.BitLen() > 128 {
		return 1
	}
	// P(num <= r): walking from the top bit, num < r first at a bit where r
	// has 1 and num 0, num equal to r on every bit above it.
	p, equal := 0.0, 1.0
	for bit := 127; bit >= 0; bit-- {
		if r.Bit(bit) == 1 {
			p += equal * 0.75
			equal *= 0.25
		} else {
			equal *= 0.75
		}
	}
	return p + equal
}

// winProbabilities caches winProbability across simulations.
var winProbabilities = map[int32]float64{}

type simulation struct {
	rng *rand.Rand
	ts  []int64 // ts[h], h = 0.. (ts[0] is genesis)
	d   []int32
	n   int // validators online
}

func newSimulation(seed int64, validators int, d0 int32) *simulation {
	return &simulation{rng: rand.New(rand.NewSource(seed)), ts: []int64{0}, d: []int32{d0}, n: validators}
}

// next produces block h = len(ts): its difficulty by the rule, its second
// the first after the parent's in which any of n tickets wins; extra adds
// seconds to its interval (a slow block).
func (s *simulation) next(extra int64) {
	h := int64(len(s.ts))
	parent := h - 1
	anchor := int64(0)
	if a := AnchorHeight(h); a >= 0 {
		anchor = s.ts[a]
	}
	d := DifficultyAt(s.d[parent], s.ts[parent], anchor, h)
	p, ok := winProbabilities[d]
	if !ok {
		p = winProbability(d)
		winProbabilities[d] = p
	}
	any := 1 - math.Pow(1-p, float64(s.n))
	gap := int64(1)
	for s.rng.Float64() >= any {
		gap++
	}
	s.ts = append(s.ts, s.ts[parent]+gap+extra)
	s.d = append(s.d, d)
}

func (s *simulation) interval(h int) float64 { return float64(s.ts[h] - s.ts[h-1]) }

func meanOf(xs []float64) float64 {
	t := 0.0
	for _, x := range xs {
		t += x
	}
	return t / float64(len(xs))
}

func TestDifficultySimulation(t *testing.T) {
	if testing.Short() {
		t.Skip("the difficulty simulation runs 20,000 blocks per case")
	}
	withBlockTimeInterval(t, 10)
	const (
		warmup   = 2_000
		measured = 20_000
	)
	t.Run("steady", func(t *testing.T) {
		for _, n := range []int{1, 4, 32} {
			s := newSimulation(int64(1000+n), n, 820)
			for len(s.ts) <= warmup+measured {
				s.next(0)
			}
			xs := make([]float64, 0, measured)
			for h := warmup + 1; h <= warmup+measured; h++ {
				xs = append(xs, s.interval(h))
			}
			sort.Float64s(xs)
			mean, p90 := meanOf(xs), xs[len(xs)*9/10]
			dsum := 0.0
			for h := warmup + 1; h <= warmup+measured; h++ {
				dsum += float64(s.d[h])
			}
			t.Logf("%2d validators: mean %.2f s, median %.0f s, p90 %.0f s, p99 %.0f s, mean d %.0f",
				n, mean, xs[len(xs)/2], p90, xs[len(xs)*99/100], dsum/measured)
			if mean < 9.7 || mean > 10.3 {
				t.Errorf("%d validators: mean block time %.2f s outside [9.7, 10.3]", n, mean)
			}
			if p90 > 25 {
				t.Errorf("%d validators: p90 %.0f s above 25 s", n, p90)
			}
		}
	})
	// Half the validators leave, or their number doubles: within 40 blocks
	// the mean of the next 100 is back in the band - averaged over 100 runs,
	// since 100 geometric intervals alone spread +-1 s.
	t.Run("settling", func(t *testing.T) {
		for _, c := range []struct {
			name       string
			from, to   int
			seedOffset int64
		}{
			{"4 -> 2", 4, 2, 0}, {"32 -> 16", 32, 16, 1}, {"4 -> 8", 4, 8, 2}, {"32 -> 64", 32, 64, 3},
		} {
			const runs, settle, window = 100, 40, 100
			total, count := 0.0, 0
			for r := 0; r < runs; r++ {
				s := newSimulation(int64(7_000+100*c.seedOffset+int64(r)), c.from, 820)
				for len(s.ts) <= 500 { // steady from 820 within ~50 blocks
					s.next(0)
				}
				s.n = c.to
				event := len(s.ts) - 1
				for len(s.ts) <= event+settle+window {
					s.next(0)
				}
				for h := event + settle + 1; h <= event+settle+window; h++ {
					total += s.interval(h)
					count++
				}
			}
			mean := total / float64(count)
			t.Logf("%s: mean of blocks 41..140 after the change %.2f s", c.name, mean)
			if mean < 9.7 || mean > 10.3 {
				t.Errorf("%s: mean of the 100 blocks after the first 40 is %.2f s, outside [9.7, 10.3]", c.name, mean)
			}
		}
	})
	// Ten consecutive slow blocks (+200 s each): the difficulty floors at
	// MinDifficulty and never below; then it recovers.
	t.Run("slow blocks", func(t *testing.T) {
		for _, n := range []int{1, 4} {
			s := newSimulation(int64(9_000+n), n, 820)
			for len(s.ts) <= warmup {
				s.next(0)
			}
			for i := 0; i < 10; i++ {
				s.next(200)
			}
			low := s.d[warmup]
			for h := warmup; h < len(s.d); h++ {
				low = min(low, s.d[h])
			}
			for len(s.ts) <= warmup+10+2_000 {
				s.next(0)
			}
			for h := warmup; h < len(s.d); h++ {
				if s.d[h] < common.MinDifficulty {
					t.Fatalf("%d validators: difficulty %d below the floor at block %d", n, s.d[h], h)
				}
				low = min(low, s.d[h])
			}
			xs := make([]float64, 0, 1_000)
			for h := len(s.ts) - 1_000; h < len(s.ts); h++ {
				xs = append(xs, s.interval(h))
			}
			t.Logf("%d validators: lowest difficulty %d, mean of the last 1,000 blocks after the slow run %.2f s", n, low, meanOf(xs))
			if low != common.MinDifficulty {
				t.Errorf("%d validators: ten slow blocks took the difficulty to %d, not the floor %d", n, low, common.MinDifficulty)
			}
			if m := meanOf(xs); m < 9.0 || m > 11.0 {
				t.Errorf("%d validators: no recovery after the slow blocks: mean %.2f s", n, m)
			}
		}
	})
}

// The model's probability is the lottery's: at d = 500 about 24% of tickets
// win (design section 4.1: p(500) = 0.237), checked against validProof on
// real tickets.
func TestWinProbabilityMatchesTheLottery(t *testing.T) {
	if p := winProbability(500); p < 0.23 || p > 0.24 {
		t.Fatalf("p(500) = %.4f, want about 0.237", p)
	}
	rng := rand.New(rand.NewSource(5))
	for _, d := range []int32{500, 820} {
		wins, n := 0, 40_000
		for i := 0; i < n; i++ {
			var h common.Hash
			rng.Read(h[:])
			if validProof(h, d) {
				wins++
			}
		}
		got, want := float64(wins)/float64(n), winProbability(d)
		if math.Abs(got-want) > 0.01 {
			t.Fatalf("d=%d: %.4f of random tickets win, the model says %.4f", d, got, want)
		}
	}
}
