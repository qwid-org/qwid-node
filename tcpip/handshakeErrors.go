package tcpip

import (
	"errors"
	"fmt"
	"net"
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
	// and refusal class in this time - a peer on another version redials
	// every few seconds.
	handshakeRefusalLogInterval = 10 * time.Minute
	// maxHandshakeRefusalLogEntries bounds the limiter's table.
	maxHandshakeRefusalLogEntries = 4096
)

// handshakeRefusalKey is one entry of the limiter: a source IP and the
// class of its refusal, so a first EOF line does not hide that address's
// later "another handshake version" or "another network" WARNING.
type handshakeRefusalKey struct {
	ip    [4]byte
	class string
}

// handshakeRefusalClasses are the typed refusals, each its own class.
var handshakeRefusalClasses = []error{
	ErrHandshakeVersion, ErrHandshakeTopic, ErrHandshakeNetwork, ErrHandshakeKEM,
	ErrHandshakeSelf, ErrHandshakeNotSelf, ErrHandshakeMalformed,
	ErrHandshakeSignature, ErrHandshakeFrameTooLarge, ErrHandshakeNoChainTag,
}

// handshakeRefusalClass names err's class: a typed refusal, a timeout, or
// any other transport failure (the peer went away, a reset).
func handshakeRefusalClass(err error) string {
	for _, c := range handshakeRefusalClasses {
		if errors.Is(err, c) {
			return c.Error()
		}
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return "timeout"
	}
	return "transport"
}

var (
	handshakeRefusalMu     sync.Mutex
	handshakeRefusalLogged = map[handshakeRefusalKey]time.Time{}
	handshakeRefusalNow    = time.Now
)

// shouldLogHandshakeRefusal reports whether a refusal of class from ip is
// logged now and records it. A full table drops the entries older than the
// interval first, then the oldest one.
func shouldLogHandshakeRefusal(ip [4]byte, class string) bool {
	handshakeRefusalMu.Lock()
	defer handshakeRefusalMu.Unlock()
	key := handshakeRefusalKey{ip, class}
	now := handshakeRefusalNow()
	if last, ok := handshakeRefusalLogged[key]; ok && now.Sub(last) < handshakeRefusalLogInterval {
		return false
	}
	if _, ok := handshakeRefusalLogged[key]; !ok && len(handshakeRefusalLogged) >= maxHandshakeRefusalLogEntries {
		for k, at := range handshakeRefusalLogged {
			if now.Sub(at) >= handshakeRefusalLogInterval {
				delete(handshakeRefusalLogged, k)
			}
		}
		if len(handshakeRefusalLogged) >= maxHandshakeRefusalLogEntries {
			var oldest handshakeRefusalKey
			first := true
			for k, at := range handshakeRefusalLogged {
				if first || at.Before(handshakeRefusalLogged[oldest]) {
					oldest, first = k, false
				}
			}
			delete(handshakeRefusalLogged, oldest)
		}
	}
	handshakeRefusalLogged[key] = now
	return true
}

// logHandshakeRefusal logs an inbound handshake failure from ip and reports
// whether it did. A refusal that charges a source which is banned for it
// (handshakePenalised) is always logged: the ban bounds how often it
// recurs. Any other - and a charged refusal of a whitelisted source, which
// is never banned and has no connection-rate limit - is logged at most once
// per source IP and refusal class per handshakeRefusalLogInterval. A peer on another handshake version or
// another network is what an operator must act on (upgrade it, or check its
// genesis), so those lines carry WARNING:.
func logHandshakeRefusal(ip [4]byte, err error) bool {
	if err == nil {
		return false
	}
	charged := handshakePenalised(err)
	banned := charged && !isWhitelisted(ip)
	if !banned && !shouldLogHandshakeRefusal(ip, handshakeRefusalClass(err)) {
		return false
	}
	prefix, suffix := "", fmt.Sprintf(" (further refusals of this kind from this address are not logged for %v)", handshakeRefusalLogInterval)
	if errors.Is(err, ErrHandshakeVersion) || errors.Is(err, ErrHandshakeNetwork) {
		prefix = "WARNING: "
	}
	if banned {
		suffix = " (the source is charged)"
	}
	logger.GetLogger().Printf("%sinbound handshake from %d.%d.%d.%d refused: %v%s",
		prefix, ip[0], ip[1], ip[2], ip[3], err, suffix)
	return true
}
