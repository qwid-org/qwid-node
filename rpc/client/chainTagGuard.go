package clientrpc

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/internal/networkprofile"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/wallet"
)

// The ChainTag guard of a wallet-side process (stage 2A): the Qt wallet,
// webui, website, sendingTransaction, recoverKey and saleBot sign only for the
// network of the node they talk to, so they take the tag from it (CHTG) at
// start and again after every reconnect, before signing.
//
//   - No tag yet (start, or the node was unreachable so far): whatever the
//     node answers is adopted. Every attempt to sign tries again.
//   - A tag held and the connection re-established since it was confirmed:
//     the node is asked again. The same tag goes on; another one means the
//     node now serves another network - the process keeps its tag, refuses to
//     sign until it is restarted, and logs one WARNING. It never follows.

// ErrNodeOnAnotherNetwork is wrapped by EnsureChainTag's refusal once the
// node answered another network's tag after a reconnect: a long-running
// service (saleBot) stops on it, a UI shows it.
var ErrNodeOnAnotherNetwork = errors.New("the node now answers for another network")

var (
	tagGuardMu sync.Mutex
	// tagStale: the connection to the node was (re)established since the
	// held tag was last confirmed.
	tagStale atomic.Bool
	// tagMismatch: the node answered another network's tag after a
	// reconnect. Set once, lifted only by a restart.
	tagMismatch atomic.Pointer[error]
	// lastRefusal: why the last request SignRequest refused was not built,
	// answered by Call and the RPC loop in place of the node's reply.
	lastRefusal atomic.Pointer[string]

	// tagFetchTimeout bounds a fetch over the shared channel pair, which no
	// one serves while ConnectRPC is still dialling an unreachable node.
	tagFetchTimeout = 5 * time.Second
	// logGuard writes the guard's log lines (tests capture them).
	logGuard = func(s string) { logger.GetLogger().Println(s) }
)

// markTagStale records a (re)connection: the next EnsureChainTag asks the
// node for its tag again.
func markTagStale() { tagStale.Store(true) }

// MarkChainTagUnconfirmed records that the tag this process holds was not
// given by its node (recoverKey's genesis.json fallback): the next
// EnsureChainTag asks the node and refuses on another network's tag or no
// answer, so nothing is sent until the node confirmed the tag.
func MarkChainTagUnconfirmed() { markTagStale() }

// EnsureChainTag makes sure this process holds the ChainTag of the network
// its node serves, fetching it (CHTG) when it has none yet or the connection
// was re-established since it was confirmed. Call it before signing anything:
// a nil error means a signature made now is for the node's network.
func EnsureChainTag() error {
	if m := tagMismatch.Load(); m != nil {
		return *m
	}
	if _, err := common.ChainTag(); err == nil && !tagStale.Load() {
		return nil
	}
	tagGuardMu.Lock()
	defer tagGuardMu.Unlock()
	if m := tagMismatch.Load(); m != nil {
		return *m
	}
	held, heldErr := common.ChainTag()
	if heldErr == nil && !tagStale.Load() {
		return nil
	}
	// Cleared before asking: a redial during the fetch sets it again.
	tagStale.Store(false)
	tag, err := chainTagFromReply(callForTag(common.BytesToLenAndBytes([]byte(networkprofile.ChainTagRPC))))
	if err != nil {
		if heldErr != nil {
			return fmt.Errorf("network tag not known yet: node unreachable (%v)", err)
		}
		tagStale.Store(true) // still unconfirmed: ask again next time
		return fmt.Errorf("network tag not confirmed after a reconnect: node unreachable (%v)", err)
	}
	if heldErr == nil && tag != held {
		m := fmt.Errorf("%w (chain tag %x, this process signs for %x): signing refused, restart this process to follow the node", ErrNodeOnAnotherNetwork, tag[:], held[:])
		tagMismatch.Store(&m)
		logGuard("WARNING: " + m.Error())
		return m
	}
	if err := common.SetChainTag(tag); err != nil {
		return err
	}
	return nil
}

// callForTag is Call for the tag fetch, bounded on the channel path too: a
// process whose node is unreachable at start must not hang on it.
func callForTag(msg []byte) []byte {
	directMu.RLock()
	c := direct
	directMu.RUnlock()
	if c != nil {
		return Call(msg)
	}
	if !reqMu.TryLock() {
		return []byte("Timeout")
	}
	defer reqMu.Unlock()
	timer := time.NewTimer(tagFetchTimeout)
	defer timer.Stop()
	select {
	case InRPC <- msg:
		return <-OutRPC
	case <-timer.C:
		return []byte("Timeout")
	}
}

// SignRequest builds the RPC request for line as wallet.SignRPCRequest does,
// but a request that carries a chain signature - one the node verifies, and
// TRAN, whose transactions are signed - only while EnsureChainTag succeeds.
// Otherwise it returns nil: Call and the RPC loop answer a nil request with
// the reason ("request not sent: ...") and send nothing to the node.
func SignRequest(w *wallet.Wallet, line []byte) []byte {
	if carriesChainSignature(line) {
		if err := EnsureChainTag(); err != nil {
			s := err.Error()
			lastRefusal.Store(&s)
			return nil
		}
	}
	return wallet.SignRPCRequest(w, line)
}

// carriesChainSignature: the operation is signed by the wallet (not in
// common.ConnectionsWithoutVerification), or it is TRAN.
func carriesChainSignature(line []byte) bool {
	if len(line) < 4 {
		return false
	}
	if bytes.Equal(line[:4], []byte("TRAN")) {
		return true
	}
	for _, op := range common.ConnectionsWithoutVerification {
		if bytes.Equal(line[:4], op) {
			return false
		}
	}
	return true
}

// RequestNotSentPrefix starts the answer to a request SignRequest refused
// to build: such a request definitely never reached the node (a caller may
// treat it like an explicit refusal, never as "outcome unknown").
const RequestNotSentPrefix = "request not sent: "

// NotSent reports whether err is the answer to a request that was never sent
// (RequestNotSentPrefix), e.g. from SubmitTransaction.
func NotSent(err error) bool {
	return err != nil && strings.HasPrefix(err.Error(), RequestNotSentPrefix)
}

// refusedReply answers a request SignRequest did not build.
func refusedReply() []byte {
	reason := "signing refused"
	if s := lastRefusal.Load(); s != nil {
		reason = *s
	}
	return []byte(RequestNotSentPrefix + reason)
}
