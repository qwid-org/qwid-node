package blocks

import (
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/database"
)

// testEVMBackend is nil in a node: InitStateDB binds the EVM state to the
// database or stops. Only UseMemEVMBackendForTest sets it.
var testEVMBackend func() stateDB.Backend

// UseMemEVMBackendForTest lets InitStateDB, while no database is open, bind
// the EVM state to a fresh memory backend. For the TestMain of packages whose
// tests run the EVM without a database; no production code calls it. With a
// database open InitStateDB still binds to the database. It also binds State
// now when no database is open.
func UseMemEVMBackendForTest() {
	testEVMBackend = func() stateDB.Backend { return stateDB.NewMemBackend() }
	if database.MainDB == nil {
		InitStateDB()
	}
}
