package common

// StorageError is the panic value of a state read that failed or of a stored
// value that does not decode, where the reader has no error return (inside
// an EVM run, the typed getters of package account). Block application, the
// RPC view and blocks.GuardLocalFault recover it and turn it into a local
// fault (blocks.ErrLocalStorage): never a verdict about the block, the
// transaction or the peer. It lives in common so that account, below
// core/stateDB, raises the same fault (stage 3F, design D15);
// stateDB.StorageError is an alias of it.
type StorageError struct{ Err error }

func (e StorageError) Error() string { return "state storage: " + e.Err.Error() }

func (e StorageError) Unwrap() error { return e.Err }
