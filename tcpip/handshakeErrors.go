package tcpip

import (
	"errors"
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/logger"
)

// Typed handshake refusals (stage 3B, design section 1). Callers match them
// with errors.Is, never by the text of an error. Only two charge the peer
// (handshakePenalised): a signature that does not verify under the key the
// peer presented, and an oversized handshake frame - both judged on the
// peer's own bytes alone. Every other refusal (another version, topic,
// network or KEM, a self-presentation, a malformed field, a timeout) closes
// the connection and charges nobody: an honest node on another release or
// another network must never be banned for it.
var (
	ErrHandshakeVersion       = errors.New("peer speaks another handshake version - upgrade it")
	ErrHandshakeTopic         = errors.New("peer dialled another topic")
	ErrHandshakeNetwork       = errors.New("peer is on another network")
	ErrHandshakeKEM           = errors.New("peer uses another key exchange")
	ErrHandshakeSelf          = errors.New("peer presented this node's own key on a topic other than the self-nonce one")
	ErrHandshakeNotSelf       = errors.New("self-nonce peer is not this node")
	ErrHandshakeMalformed     = errors.New("malformed handshake message")
	ErrHandshakeSignature     = errors.New("handshake signature invalid")
	ErrHandshakeFrameTooLarge = errors.New("handshake frame too large")
	ErrHandshakeNoChainTag    = errors.New("handshake without a chain tag: this node signs nothing for an unknown network")
)

// handshakePenalised reports whether a handshake failure charges the peer
// (one BanIP, as before 3B).
func handshakePenalised(err error) bool {
	return errors.Is(err, ErrHandshakeSignature) || errors.Is(err, ErrHandshakeFrameTooLarge)
}

const (
	// handshakeRefusalLogInterval: at most one refusal line per source IP
	// in this time - a peer on another version redials every few seconds.
	handshakeRefusalLogInterval = 10 * time.Minute
	// maxHandshakeRefusalLogEntries bounds the limiter's table.
	maxHandshakeRefusalLogEntries = 4096
)

var (
	handshakeRefusalMu     sync.Mutex
	handshakeRefusalLogged = map[[4]byte]time.Time{}
	handshakeRefusalNow    = time.Now
)

// shouldLogHandshakeRefusal reports whether a refusal from ip is logged now
// and records it. A full table drops the entries older than the interval
// first, then the oldest one.
func shouldLogHandshakeRefusal(ip [4]byte) bool {
	handshakeRefusalMu.Lock()
	defer handshakeRefusalMu.Unlock()
	now := handshakeRefusalNow()
	if last, ok := handshakeRefusalLogged[ip]; ok && now.Sub(last) < handshakeRefusalLogInterval {
		return false
	}
	if _, ok := handshakeRefusalLogged[ip]; !ok && len(handshakeRefusalLogged) >= maxHandshakeRefusalLogEntries {
		for k, at := range handshakeRefusalLogged {
			if now.Sub(at) >= handshakeRefusalLogInterval {
				delete(handshakeRefusalLogged, k)
			}
		}
		if len(handshakeRefusalLogged) >= maxHandshakeRefusalLogEntries {
			var oldest [4]byte
			first := true
			for k, at := range handshakeRefusalLogged {
				if first || at.Before(handshakeRefusalLogged[oldest]) {
					oldest, first = k, false
				}
			}
			delete(handshakeRefusalLogged, oldest)
		}
	}
	handshakeRefusalLogged[ip] = now
	return true
}

// logHandshakeRefusal logs an inbound handshake failure from ip, at most
// once per source IP per handshakeRefusalLogInterval. A peer on another
// handshake version or another network is what an operator must act on
// (upgrade it, or check its genesis), so those lines carry WARNING:.
func logHandshakeRefusal(ip [4]byte, err error) {
	if err == nil || !shouldLogHandshakeRefusal(ip) {
		return
	}
	prefix := ""
	if errors.Is(err, ErrHandshakeVersion) || errors.Is(err, ErrHandshakeNetwork) {
		prefix = "WARNING: "
	}
	logger.GetLogger().Printf("%sinbound handshake from %d.%d.%d.%d refused: %v (further refusals from this address are not logged for %v)",
		prefix, ip[0], ip[1], ip[2], ip[3], err, handshakeRefusalLogInterval)
}
