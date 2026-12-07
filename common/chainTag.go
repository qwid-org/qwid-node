package common

import (
	"errors"
	"fmt"
	"sync"
	"testing"
)

// Kinds of signed message (stage 2A network binding). Each signature signs
// SigningMessage(kind, hash), never the bare hash, so a signature made on one
// network, or for one role, verifies nowhere else.
const (
	KindTx     = "QWID-tx-v1"
	KindNonce  = "QWID-nonce-v1"
	KindHeader = "QWID-header-v1"
	KindRPC    = "QWID-rpc-v1"
	// KindP2P: the node-to-node handshake (stage 3B, tcpip), signing
	// H(transcript).
	KindP2P = "QWID-p2p-v2"
)

// ErrChainTagUnset is what every reader of the tag gets before the process
// set it. There is no default tag: signing or verifying for an unknown
// network is refused, never done for a zero tag.
var ErrChainTagUnset = errors.New("chain tag is not set: the node sets it from genesis at start, a wallet fetches it from its node (CHTG)")

var (
	chainTagMu sync.RWMutex
	chainTag   *[32]byte // nil while unset
)

// SetChainTag sets this process's ChainTag (the network every signature is
// bound to). The node sets it from genesis in setInitParams; a wallet from
// its node's CHTG answer. Setting the same tag again is a no-op; a different
// one is refused - a process does not switch networks - and so is the zero
// tag.
func SetChainTag(tag [32]byte) error {
	if tag == ([32]byte{}) {
		return errors.New("chain tag must not be zero")
	}
	chainTagMu.Lock()
	defer chainTagMu.Unlock()
	if chainTag != nil {
		if *chainTag == tag {
			return nil
		}
		return fmt.Errorf("chain tag already set to %x, refusing %x: this process is bound to another network", chainTag[:], tag[:])
	}
	t := tag
	chainTag = &t
	return nil
}

// ChainTag returns this process's ChainTag, or ErrChainTagUnset.
func ChainTag() ([32]byte, error) {
	chainTagMu.RLock()
	defer chainTagMu.RUnlock()
	if chainTag == nil {
		return [32]byte{}, ErrChainTagUnset
	}
	return *chainTag, nil
}

// SigningMessage is what a signature of the given kind signs over hash:
// H( LB(kind) || ChainTag || hash ). An error while the tag is unset.
func SigningMessage(kind string, hash []byte) ([]byte, error) {
	tag, err := ChainTag()
	if err != nil {
		return nil, err
	}
	b := BytesToLenAndBytes([]byte(kind))
	b = append(b, tag[:]...)
	b = append(b, hash...)
	return CalcHashToByte(b)
}

// swapChainTag replaces the tag (nil = unset) and returns the previous one.
func swapChainTag(p *[32]byte) *[32]byte {
	chainTagMu.Lock()
	defer chainTagMu.Unlock()
	prev := chainTag
	chainTag = p
	return prev
}

// SetChainTagForTest sets the tag for one test, replacing whatever is set,
// and restores the previous state (unset included) when the test ends.
func SetChainTagForTest(t testing.TB, tag [32]byte) {
	t.Helper()
	v := tag
	prev := swapChainTag(&v)
	t.Cleanup(func() { swapChainTag(prev) })
}

// ClearChainTagForTest leaves the tag unset for one test (to check that a
// path refuses without it) and restores the previous state when it ends.
func ClearChainTagForTest(t testing.TB) {
	t.Helper()
	prev := swapChainTag(nil)
	t.Cleanup(func() { swapChainTag(prev) })
}
