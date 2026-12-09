package stateDB

import (
	"bytes"
	"sync/atomic"
)

// FaultingBackend injects prefix-specific read errors for integration tests.
// Configure Backend, Prefix and Err before enabling faults.
type FaultingBackend struct {
	Backend
	Prefix  []byte
	Err     error
	Enabled atomic.Bool
}

func (b *FaultingBackend) GetOptional(key []byte) ([]byte, bool, error) {
	if b.Enabled.Load() && bytes.HasPrefix(key, b.Prefix) {
		return nil, false, b.Err
	}
	return b.Backend.GetOptional(key)
}

func (b *FaultingBackend) KeysAfter(prefix, after []byte, limit int) ([][]byte, error) {
	if b.Enabled.Load() && bytes.HasPrefix(prefix, b.Prefix) {
		return nil, b.Err
	}
	return b.Backend.KeysAfter(prefix, after, limit)
}
