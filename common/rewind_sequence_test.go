package common

import "testing"

// The rewind sequence starts even, from this process's start time, so a
// restart between two reads does not repeat the previous process's value.
func TestRewindSequenceStartsEvenPerProcess(t *testing.T) {
	if rewindEpoch%2 != 0 {
		t.Fatalf("process sequence %d is odd", rewindEpoch)
	}
	if rewindEpoch != rewindEpochFrom(processStartNano) {
		t.Fatalf("sequence %d is not this process's start %d", rewindEpoch, processStartNano)
	}
	a := rewindEpochFrom(1_000_000_000)
	b := rewindEpochFrom(1_000_000_001)
	if a%2 != 0 || b%2 != 0 || a == b {
		t.Fatalf("starts a nanosecond apart: %d and %d", a, b)
	}
	if rewindEpochFrom(-1) != 0 {
		t.Fatalf("negative start %d, want 0", rewindEpochFrom(-1))
	}
}

// BeginRewind makes the sequence odd; EndRewind leaves it even and two higher.
func TestRewindSequenceBracketsARewind(t *testing.T) {
	before := RewindSequence()
	if before%2 != 0 {
		t.Fatalf("sequence %d is odd while no rewind runs", before)
	}
	BeginRewind()
	t.Cleanup(func() {
		if RewindSequence()%2 == 1 {
			EndRewind()
		}
	})
	if got := RewindSequence(); got != before+1 || got%2 != 1 {
		t.Fatalf("during rewind sequence %d, want %d", got, before+1)
	}
	EndRewind()
	if got := RewindSequence(); got != before+2 || got%2 != 0 {
		t.Fatalf("after rewind sequence %d, want %d", got, before+2)
	}
}
