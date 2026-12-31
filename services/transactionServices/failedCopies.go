package transactionServices

import (
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/common"
)

// Copies that fail Verify and leave their hash open to the next copy.
//
// A bx body, or the answer to an st request, is outside the gossip budget:
// this node asked for it. But a copy that fails Verify does not settle its
// hash: a provisional body stays replaceable, a full provisional share and a
// live request keep the expectation. The hash does not cover the signature,
// so one source could send any number of copies with a corrupted one, each
// verified, nobody charged - and compressed in a bz, 5,000 of them are a 50 KB
// frame. So each source may fail failedCopyLimit times per failedCopyWindow in
// each class; past it the copies of that class are dropped unverified, nobody
// charged, and an expectation stays for another source or a later answer. An
// honest source fails at most on late duplicates of bodies this node cannot
// judge yet, which it does not need.
//
// Checked before Verify and counted after, so the workers of a frame may pass
// the limit by one copy each.
type failedCopyClass int

const (
	// overProvisional: a copy of a hash already marked provisional, or of one
	// a live block asked for.
	overProvisional failedCopyClass = iota
	// shareFull: a requested body not stored because its share was full. A
	// class of its own: late duplicates must not hold back a first copy.
	shareFull
	failedCopyClasses
)

const (
	failedCopyLimit  = int(common.MaxTransactionsPerBlock)
	failedCopyWindow = common.GossipVerifyWindow
)

var failedCopies = struct {
	sync.Mutex
	windows [failedCopyClasses]map[[4]byte]*verifyWindow // at most maxVerifyBudgetSources each
	now     func() time.Time
}{
	windows: [failedCopyClasses]map[[4]byte]*verifyWindow{{}, {}},
	now:     time.Now,
}

// mayFailAgain reports whether src is below the limit of class.
func mayFailAgain(src [4]byte, class failedCopyClass) bool {
	failedCopies.Lock()
	defer failedCopies.Unlock()
	w, ok := failedCopies.windows[class][src]
	return !ok || failedCopies.now().Sub(w.start) >= failedCopyWindow || w.used < failedCopyLimit
}

// noteFailedCopy counts a copy from src that failed Verify.
func noteFailedCopy(src [4]byte, class failedCopyClass) {
	failedCopies.Lock()
	defer failedCopies.Unlock()
	now, table := failedCopies.now(), failedCopies.windows[class]
	w, ok := table[src]
	if !ok {
		if len(table) >= maxVerifyBudgetSources {
			makeRoomForWindowLocked(table, now, failedCopyWindow)
		}
		w = &verifyWindow{start: now}
		table[src] = w
	} else if now.Sub(w.start) >= failedCopyWindow {
		w.start, w.used = now, 0
	}
	w.used++
}
