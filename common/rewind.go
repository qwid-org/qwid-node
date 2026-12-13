package common

import (
	"sync/atomic"
	"time"
)

// processStartNano is this process's start, the input of rewindEpoch.
var processStartNano int64

// rewindEpoch is the even sequence this process started at. A restart starts
// at another value, so two reads across a restart do not match.
var rewindEpoch uint64

// rewindSeq is odd while a rewind runs and even otherwise. It lives in memory
// only: a stop in the middle of a rewind ends the process, and the next start
// begins at rewindEpoch again.
var rewindSeq atomic.Uint64

func init() {
	processStartNano = time.Now().UnixNano()
	rewindEpoch = rewindEpochFrom(processStartNano)
	rewindSeq.Store(rewindEpoch)
}

// rewindEpochFrom is an even sequence. Two starts a nanosecond apart differ.
func rewindEpochFrom(n int64) uint64 {
	if n < 0 {
		n = 0
	}
	return uint64(n) << 1
}

// BeginRewind marks a rewind as running. The sequence becomes odd.
func BeginRewind() { rewindSeq.Add(1) }

// EndRewind marks that rewind finished. The sequence is even and two above
// the value it had before BeginRewind.
func EndRewind() { rewindSeq.Add(1) }

// RewindSequence is the current rewind sequence.
func RewindSequence() uint64 { return rewindSeq.Load() }
