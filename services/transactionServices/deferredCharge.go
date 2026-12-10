package transactionServices

import (
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Deferred gossip charges (R4-NETWORK-02, fix plan 06). A transaction stamped
// above our height is not judged intrinsic (uncertainScheme): the block at its
// height may change a scheme. A forger used to stamp every forgery so and was
// never charged. Now the last such transaction of a source IP, when nothing
// but its height withheld the verdict, is parked; on that source's next tx
// frame, once our height reached its Height and our state is certain, it is
// judged again and an intrinsic failure charges the source once. Gossip only,
// never bx. A relay of a transaction signed with a key registered at that
// height stays exempt (penaltyKeySettleBlocks).
const (
	maxDeferredChargeSources = 128             // at most about 25 MB of parked transactions
	deferredChargeTTL        = 2 * time.Minute // a source that sends nothing again is forgotten
)

type deferredCharge struct {
	tx transactionsDefinition.Transaction
	at time.Time
}

var (
	deferredCharges = struct {
		sync.Mutex
		m map[[4]byte]deferredCharge
	}{m: map[[4]byte]deferredCharge{}}
	deferredChargeNow = time.Now
)

// deferCharge parks t for src, replacing what src had parked; at the bound the
// oldest source leaves.
func deferCharge(src [4]byte, t transactionsDefinition.Transaction) {
	// A copy of its own: the decoded transaction may alias the whole frame.
	own, _, err := (&transactionsDefinition.Transaction{}).GetFromBytes(t.GetBytes())
	if err != nil {
		return
	}
	now := deferredChargeNow()
	deferredCharges.Lock()
	defer deferredCharges.Unlock()
	m := deferredCharges.m
	for k, d := range m {
		if now.Sub(d.at) > deferredChargeTTL {
			delete(m, k)
		}
	}
	if _, ok := m[src]; !ok && len(m) >= maxDeferredChargeSources {
		var oldest [4]byte
		var at time.Time
		for k, d := range m {
			if at.IsZero() || d.at.Before(at) {
				oldest, at = k, d.at
			}
		}
		delete(m, oldest)
	}
	m[src] = deferredCharge{own, now}
}

// deferredChargeDue judges src's parked transaction once our height reached
// its Height and our state is certain, and reports whether its failure is
// intrinsic. Until then it stays parked (at most deferredChargeTTL).
func deferredChargeDue(src [4]byte) bool {
	deferredCharges.Lock()
	d, ok := deferredCharges.m[src]
	if !ok {
		deferredCharges.Unlock()
		return false
	}
	if deferredChargeNow().Sub(d.at) > deferredChargeTTL {
		delete(deferredCharges.m, src)
		deferredCharges.Unlock()
		return false
	}
	if d.tx.Height > common.GetHeight() || uncertainState() {
		deferredCharges.Unlock()
		return false
	}
	delete(deferredCharges.m, src)
	deferredCharges.Unlock()
	// A scheme change after its stamp (a pause, a spare replacement) may have
	// voided the key that signed it while the relay was honest; an unreadable
	// record decides nothing either: dropped uncharged (NET-1).
	if c, err := pubkeys.LastSchemeChangeAsOf(common.GetHeight()); err != nil || c > d.tx.Height {
		return false
	}
	return intrinsicVerifyFailure(d.tx)
}
