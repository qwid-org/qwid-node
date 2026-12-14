package blocks

import (
	"errors"
	"fmt"
	"sync/atomic"

	"github.com/qwid-org/qwid-node/account"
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
func PersistedTokenPage(after *[common.AddressLength]byte, limit int) ([]stateDB.AddrToken, error) {
	r := persistedBackend.Load()
	if r == nil {
		return nil, errNoStateBackend
	}
	return stateDB.PersistedTokensAfter(r.b, after, limit)
}

// PersistedEscrowCredit reads the node-local escrow record of a transaction
// (account.EscrowCredit, type 0x41) as of the last persist point, taking
// neither mutex (RPC CRED, R3-WEB-02). A record that does not decode is an
// error, never "absent".
func PersistedEscrowCredit(hash [32]byte) (account.EscrowCredit, bool, error) {
	r := persistedBackend.Load()
	if r == nil {
		return account.EscrowCredit{}, false, errNoStateBackend
	}
	key := append(append(common.NativeValueDBPrefix[:], account.TypeEscrowCredit), hash[:]...)
	v, found, err := r.b.GetOptional(key)
	if err != nil || !found {
		return account.EscrowCredit{}, false, err
	}
	c, err := account.DecodeEscrowCredit(v)
	if err != nil {
		return account.EscrowCredit{}, false, fmt.Errorf("escrow record %x: %w", hash[:8], err)
	}
	return c, true, nil
}
