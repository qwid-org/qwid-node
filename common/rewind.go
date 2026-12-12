package common

import (
	"encoding/binary"
	"errors"
	"fmt"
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

// tipReplyTag starts a TIPS reply: the tag, the rewind sequence and the
// height, each 8 bytes little-endian.
const tipReplyTag = "TS"

// TipReply is the TIPS answer for a sequence read before the height.
func TipReply(seq uint64, height int64) []byte {
	b := append([]byte(tipReplyTag), make([]byte, 16)...)
	binary.LittleEndian.PutUint64(b[2:10], seq)
	binary.LittleEndian.PutUint64(b[10:18], uint64(height))
	return b
}

// ParseTipReply reads a TIPS answer. Anything but a tagged 18-byte reply is an
// error, so a node without TIPS ("Invalid operation") is never read as a quiet
// one; so is an odd sequence, a rewind under way.
func ParseTipReply(reply []byte) (height int64, seq uint64, err error) {
	if len(reply) != 18 || string(reply[:2]) != tipReplyTag {
		return 0, 0, fmt.Errorf("the node does not report its rewind sequence (TIPS answered %.40q) - upgrade the node", reply)
	}
	seq = binary.LittleEndian.Uint64(reply[2:10])
	height = int64(binary.LittleEndian.Uint64(reply[10:18]))
	if seq%2 == 1 {
		return 0, 0, errors.New("the node is rewinding")
	}
	return height, seq, nil
}
