package pubkeys

import (
	"errors"
	"fmt"
)

// The registry's readers answer three ways (AUD5-3A-1, design 1a): an answer,
// "not found" (an ordinary answer: genesis and fresh identities depend on
// it), or a failed read. No reader answers on a failed read.
var (
	// ErrRegistryRead wraps every failed database read of the key registry
	// and every stored record that cannot be decoded.
	ErrRegistryRead = errors.New("key registry read failed")
	// ErrKeyNotFound is "absent": no such key, no key as of a height, no key
	// of a slot or length. Its text is the one the readers always gave.
	ErrKeyNotFound = errors.New("key not found")
)

// readError wraps err, a failed read or decode of `what`, in ErrRegistryRead.
// The cause stays in the chain (errors.Is finds a database error too).
func readError(what string, err error) error {
	return fmt.Errorf("%w: %s: %w", ErrRegistryRead, what, err)
}
