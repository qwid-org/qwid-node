package keyactions

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// ErrTokenListTimeout: a page of the token list (or a token's lookup) timed out.
var ErrTokenListTimeout = errors.New("the node did not answer the token list request")

// TokenList is the node's registered DEX tokens (LTKN, walked a page at a
// time) kept for one window and shared by a front end's token-list view and
// its token-scale lookups (audit 2026-12-09 R4-STATE-02: each view walked the
// whole registry). A lookup of a token the cached list lacks - registered
// since, or past the walk's cap - asks the node for that token alone.
type TokenList struct {
	view *ReplyCache

	mu      sync.Mutex
	decoded []byte                     // the reply index was built from
	index   map[string]json.RawMessage // lower-case hex address -> record
}

// NewTokenList keeps a walked list for ttl.
func NewTokenList(ttl time.Duration) *TokenList {
	return &TokenList{view: NewReplyCache(ttl, isTokenObject)}
}

func isTokenObject(r []byte) bool { return len(r) > 0 && r[0] == '{' }

// List returns the registered tokens as one JSON object keyed by hex address
// ("{}" for none). call sends one LTKN payload (after "LTKN") and returns the
// node's reply. Only a list is cached; a failed walk is answered and retried
// by the next caller.
func (l *TokenList) List(call func(payload []byte) []byte) ([]byte, error) {
	r := l.view.Get(func() []byte {
		timedOut := false
		all, err := transactionsDefinition.WalkLTKN(func(p []byte) []byte {
			b := call(p)
			timedOut = timedOut || bytes.Equal(b, []byte("Timeout"))
			return b
		})
		switch {
		case timedOut:
			return []byte("Timeout")
		case err != nil:
			return []byte(err.Error())
		case all == nil:
			return []byte("{}")
		}
		return all
	})
	switch {
	case isTokenObject(r):
		return r, nil
	case bytes.Equal(r, []byte("Timeout")):
		return nil, ErrTokenListTimeout
	}
	return nil, errors.New(string(r))
}

// Display returns token's decimals and symbol (transactionsDefinition.TokenDisplayFromLTKN)
// from the cached list, or, for a token it does not hold, from the node's
// answer for that token alone.
func (l *TokenList) Display(call func(payload []byte) []byte, token common.Address) (uint8, string, error) {
	key := hex.EncodeToString(token.GetBytes())
	if all, err := l.List(call); err == nil {
		if rec, ok := l.lookup(all, key); ok {
			one, _ := json.Marshal(map[string]json.RawMessage{key: rec})
			return transactionsDefinition.TokenDisplayFromLTKN(one, token)
		}
	}
	reply := call(token.GetBytes())
	if bytes.Equal(reply, []byte("Timeout")) {
		return 0, "", ErrTokenListTimeout
	}
	return transactionsDefinition.TokenDisplayFromLTKN(reply, token)
}

// lookup finds key in all, decoding all once per cached reply.
func (l *TokenList) lookup(all []byte, key string) (json.RawMessage, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.decoded) != len(all) || &l.decoded[0] != &all[0] {
		var m map[string]json.RawMessage
		if json.Unmarshal(all, &m) != nil {
			return nil, false
		}
		l.index = make(map[string]json.RawMessage, len(m))
		for k, v := range m {
			l.index[strings.ToLower(k)] = v
		}
		l.decoded = all
	}
	rec, ok := l.index[key]
	return rec, ok
}

// Reset forgets the cached list (tests).
func (l *TokenList) Reset() {
	l.view.Reset()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.decoded, l.index = nil, nil
}
