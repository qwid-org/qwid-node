package serverrpc

import (
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/common"
)

// RPC TRAN verification budget (audit 2026-12-15). Every transaction a TRAN
// carries costs this node a signature verification (and the registry reads
// before it) before the reply. Gossip has had a budget since LEDGER-08; the
// RPC had none, so whatever reaches it - a website relaying its users, a
// local program - could keep the node verifying. One budget for ALL RPC
// connections, its own counter: the website's load never spends what P2P
// relay has, and the reverse.
//
// A batch is charged whole, when its size is known and before any costly
// check or pool change; a transaction that then fails verification has still
// spent its unit. A batch that does not fit is refused whole, at once, with
// a hint when to send it again - never taken in part.
const (
	// tranVerifyBudget: two blocks' worth per window, the gossip budget's
	// scale (common.GossipVerifyBudget).
	tranVerifyBudget = 2 * int(common.MaxTransactionsPerBlock)
	tranVerifyWindow = 10 * time.Second
)

type tranBudget struct {
	mu     sync.Mutex
	limit  int
	window time.Duration
	start  time.Time
	used   int
}

// reserve takes n units of the current window. Refused: nothing is taken and
// retry is the time until the window ends.
func (b *tranBudget) reserve(n int, now time.Time) (ok bool, retry time.Duration) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if now.Sub(b.start) >= b.window || now.Before(b.start) {
		b.start, b.used = now, 0
	}
	if n > b.limit-b.used {
		return false, b.window - now.Sub(b.start)
	}
	b.used += n
	return true, 0
}

var (
	tranVerify = &tranBudget{limit: tranVerifyBudget, window: tranVerifyWindow}
	tranNow    = time.Now
)
