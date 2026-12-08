package blocks

import (
	"fmt"
	"sync/atomic"
	"time"

	"github.com/qwid-org/qwid-node/logger"
)

// GuardLocalFault runs f and returns the local fault it raised: a failed
// read of this node's storage - the EVM state, or the key registry
// (transactionsDefinition.RaiseRegistryFault) - travels as the
// stateDB.StorageError panic and comes back as an error wrapping
// ErrLocalStorage (AUD5-3A-2, design section 1). Every entry point that
// reaches a registry reader runs under it, or under the recover of block
// application, and treats the error as no verdict: nothing is marked bad,
// nobody is charged. Any other panic is re-raised unchanged. Nil when f
// returns.
func GuardLocalFault(f func()) (err error) {
	defer recoverLocalFault(&err)
	f()
	return nil
}

// recoverLocalFault converts a storage panic at a public entry point.
func recoverLocalFault(err *error) {
	if r := recover(); r != nil {
		se, ok := storageErrorOf(r)
		if !ok {
			panic(r)
		}
		*err = fmt.Errorf("%w: %w", ErrLocalStorage, se.Err)
	}
}

// lastProducerFilterFaultLog is when a producer filter last logged items it
// held back on a local fault (unix nanoseconds).
var lastProducerFilterFaultLog atomic.Int64

// producerFilterFaultLogInterval bounds the filters' local-fault lines to one
// a minute: a failing disk would otherwise log once per candidate.
const producerFilterFaultLogInterval = time.Minute

// noteProducerFilterFault logs, at most once a minute, that a producer filter
// held n items back because this node could not read its own storage.
func noteProducerFilterFault(n int, what string, err error) {
	if n <= 0 {
		return
	}
	noteFilterFaultLine("LOCAL STORAGE FAULT in the producer filter - %d %s held back: %v", n, what, err)
}

// noteFilterFaultLine logs one local-fault line of the pool filters, sharing
// their once-a-minute bound: the producer filters' line and the two post-block
// prune lines (afterBlockPoolCleanup) use ONE limiter, so within a minute of
// a filter line a prune line is not logged (and the reverse) - the bound is
// one line a minute for all of them together.
func noteFilterFaultLine(format string, args ...any) {
	now := time.Now().UnixNano()
	last := lastProducerFilterFaultLog.Load()
	if now-last < int64(producerFilterFaultLogInterval) || !lastProducerFilterFaultLog.CompareAndSwap(last, now) {
		return
	}
	logger.GetLogger().Printf(format, args...)
}
