package tcpip

import (
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/logger"
)

// SelfNonceSuperviseInterval is how often the self-nonce supervisor checks
// the node's link to itself (final review I-2).
const SelfNonceSuperviseInterval = 15 * time.Second

// NoSelfLinkLogInterval bounds the "no self-nonce link" line to one a
// minute.
const NoSelfLinkLogInterval = time.Minute

// selfNonceLinkNeedsDial reports whether the self-nonce link to
// MyIPSelfNonce is down: no lifecycle holds its dial (a lifecycle holds it
// from its first dial until its stream ends, beginDial/endDial) and no
// connection to that address is registered on the topic.
func selfNonceLinkNeedsDial() bool {
	PeersMutex.RLock()
	ip := MyIPSelfNonce
	_, sending := tcpConnections[SelfNonceTopic][ip]
	_, reading := outboundConns[SelfNonceTopic][ip]
	PeersMutex.RUnlock()
	if sending || reading {
		return false
	}
	dialingMutex.Lock()
	_, dialling := dialing[dialKey(SelfNonceTopic, ip)]
	dialingMutex.Unlock()
	return !dialling
}

// SuperviseSelfNonceLink re-dials the self-nonce link - the node's
// production trigger - at every tick of tick while it is down, until done is
// closed (final review I-2). The ChanPeer notification of a lifecycle that
// ends is the other re-dial; it can be lost (the reconnect cooldown, a full
// channel, a lifecycle whose first dial fails notifies nobody), and the
// supervisor repairs that within one tick. start must begin the same
// subscription the reconnect path begins (nonceService's
// StartSubscribingNonceMsgSelf); two lifecycles never run at once: the
// supervisor starts none while a dial is held, and beginDial refuses a
// second one racing it.
func SuperviseSelfNonceLink(tick <-chan time.Time, done <-chan struct{}, start func()) {
	superviseSelfNonceLink(tick, done, start, nil)
}

// superviseSelfNonceLink is SuperviseSelfNonceLink; handled, when set, runs
// after each tick (tests).
func superviseSelfNonceLink(tick <-chan time.Time, done <-chan struct{}, start func(), handled func()) {
	for {
		select {
		case <-done:
			return
		case <-tick:
			if selfNonceLinkNeedsDial() {
				logger.GetLogger().Println("self-nonce link down - dialling it again")
				start()
			}
			if handled != nil {
				handled()
			}
		}
	}
}

var (
	noSelfLinkMutex sync.Mutex
	noSelfLinkLast  time.Time
	noSelfLinkNow   = time.Now
	noSelfLinkPrint = func() {
		logger.GetLogger().Println("WARNING: no self-nonce link: the node cannot receive its own nonces")
	}
)

// noSelfLinkLog logs, at most once per NoSelfLinkLogInterval, that a
// self-nonce message found no connection to send on.
func noSelfLinkLog() {
	noSelfLinkMutex.Lock()
	now := noSelfLinkNow()
	if !noSelfLinkLast.IsZero() && now.Sub(noSelfLinkLast) < NoSelfLinkLogInterval {
		noSelfLinkMutex.Unlock()
		return
	}
	noSelfLinkLast = now
	print := noSelfLinkPrint
	noSelfLinkMutex.Unlock()
	print()
}
