package blocks

import (
	"sync/atomic"

	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/database"
)

// testEVMBackend is nil in a node: InitStateDB binds the EVM state to the
// database or stops. Only UseMemStateBackendForTest sets it.
var testEVMBackend func() stateDB.Backend

// UseMemStateBackendForTest lets InitStateDB, while no database is open, bind
// the EVM state to a fresh memory backend. For the TestMain of packages whose
// tests run the EVM without a database; no production code calls it. With a
// database open InitStateDB still binds to the database. It also binds State
// now when no database is open.
func UseMemStateBackendForTest() {
	testEVMBackend = func() stateDB.Backend { return stateDB.NewMemBackend() }
	if database.MainDB == nil {
		InitStateDB()
	}
}

// wrapEVMBackendForTest, when set, wraps the backend InitStateDB binds (a
// test injecting read failures). Nil in a node.
var wrapEVMBackendForTest func(stateDB.Backend) stateDB.Backend

// WrapStateBackendForTest makes the next InitStateDB calls bind the EVM state
// to wrap(backend); restore undoes it. For tests only.
func WrapStateBackendForTest(wrap func(stateDB.Backend) stateDB.Backend) (restore func()) {
	saved := wrapEVMBackendForTest
	wrapEVMBackendForTest = wrap
	return func() { wrapEVMBackendForTest = saved }
}

// stateCommitReadFault, when set, is asked before each read of an SC marker
// by stateCommitExists and fails it with its error (a test injecting a read
// failure of a marker). Nil in a node.
var stateCommitReadFault atomic.Pointer[func(height int64) error]

// FailStateCommitReadForTest makes stateCommitExists ask fault(height)
// before reading SC+height and fail with its non-nil error; restore undoes
// it. For tests only.
func FailStateCommitReadForTest(fault func(height int64) error) (restore func()) {
	saved := stateCommitReadFault.Swap(&fault)
	return func() { stateCommitReadFault.Store(saved) }
}
