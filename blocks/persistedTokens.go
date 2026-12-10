package blocks

import (
	"errors"
	"sync/atomic"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
)

// backendRef boxes the state backend (an interface of several concrete
// types) for an atomic.Pointer.
type backendRef struct{ b stateDB.Backend }

// persistedBackend is the backend InitStateDB opened State on.
var persistedBackend atomic.Pointer[backendRef]

var errNoStateBackend = errors.New("the state is not open")

// PersistedToken reads a token's registration as of the last persist point,
// taking neither BlockMutex nor StateMutex (R4-STATE-02; RPC LTKN, ADEX).
func PersistedToken(a common.Address) (stateDB.TokenRecord, bool, error) {
	r := persistedBackend.Load()
	if r == nil {
		return stateDB.TokenRecord{}, false, errNoStateBackend
	}
	return stateDB.PersistedToken(r.b, a.ByteValue)
}

// PersistedTokenPage is stateDB.PersistedTokensAfter on the state backend,
// taking neither mutex.
func PersistedTokenPage(after *[20]byte, limit int) ([]stateDB.AddrToken, error) {
	r := persistedBackend.Load()
	if r == nil {
		return nil, errNoStateBackend
	}
	return stateDB.PersistedTokensAfter(r.b, after, limit)
}
