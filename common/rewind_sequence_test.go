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

// A TIPS reply round-trips; an older node's answer, a STAT reply and a reply
// during a rewind are errors, never a sequence of 0.
func TestParseTipReply(t *testing.T) {
	h, seq, err := ParseTipReply(TipReply(8, 1234))
	if err != nil || h != 1234 || seq != 8 {
		t.Fatalf("round trip: %d %d %v", h, seq, err)
	}
	for _, reply := range [][]byte{
		[]byte("Invalid operation"),
		[]byte("Invalid signature"),
		[]byte(`ST{"height":1234}`),
		nil,
		TipReply(8, 1234)[:17],
		append(TipReply(8, 1234), 0),
		TipReply(9, 1234),
	} {
		if _, _, err := ParseTipReply(reply); err == nil {
			t.Errorf("reply %q accepted", reply)
		}
	}
}

// Only a bare "TX" is an absent transaction; a truncated or foreign reply is
// an error, never the empty location.
func TestDETSLocation(t *testing.T) {
	if loc, err := DETSLocation([]byte("TX")); err != nil || loc != "" {
		t.Fatalf("bare TX: %q, %v", loc, err)
	}
	if loc, err := DETSLocation(append([]byte("TX\x0cconfirmed_db"), 1, 2, 3)); err != nil || loc != "confirmed_db" {
		t.Fatalf("confirmed: %q, %v", loc, err)
	}
	for _, r := range [][]byte{nil, []byte("T"), []byte("Timeout"), []byte("the node could not read its transaction index - try again"),
		[]byte("TX\x00"), []byte("TX\x05"), []byte("TX\x0cconfirmed"), []byte("AC\x00")} {
		if loc, err := DETSLocation(r); err == nil {
			t.Errorf("%q read as location %q", r, loc)
		}
	}
}
