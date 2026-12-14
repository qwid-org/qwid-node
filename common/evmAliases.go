package common

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"sync/atomic"
)

// Genesis aliases are immutable for the lifetime of a network. Only the signed
// table can associate an EVM caller with a native identity.
type EVMAliasTable struct {
	byNative map[[AddressLength]byte][20]byte
	byAlias  map[[20]byte][AddressLength]byte
}

var evmAliases atomic.Pointer[EVMAliasTable]
var ErrEVMIdentity = errors.New("identity cannot be represented in the EVM")

func ParseEVMAliases(entries map[string]string) (*EVMAliasTable, error) {
	if len(entries) == 0 {
		return nil, nil
	}
	if AddressLength == 20 {
		return nil, fmt.Errorf("evm_aliases requires the 32-byte genesis profile")
	}
	table := &EVMAliasTable{byNative: make(map[[AddressLength]byte][20]byte, len(entries)), byAlias: make(map[[20]byte][AddressLength]byte, len(entries))}
	for id, alias := range entries {
		raw, e := hex.DecodeString(id)
		if e != nil || len(raw) != AddressLength || hex.EncodeToString(raw) != id || bytes.Equal(raw[:AddressLength-20], make([]byte, AddressLength-20)) {
			return nil, fmt.Errorf("invalid native evm_aliases identity %q", id)
		}
		b, e := hex.DecodeString(alias)
		if e != nil || len(b) != 20 || b[0] != 0xfe || hex.EncodeToString(b) != alias {
			return nil, fmt.Errorf("EVM alias %q must be lowercase hex, 20 bytes, starting with fe", alias)
		}
		n, a := [AddressLength]byte(raw), [20]byte(b)
		if _, ok := table.byAlias[a]; ok {
			return nil, fmt.Errorf("duplicate EVM alias %q", alias)
		}
		table.byAlias[a] = n
		table.byNative[n] = a
	}
	return table, nil
}

func SetGenesisEVMAliases(table *EVMAliasTable) { evmAliases.Store(table) }

// EVMAddress returns the exact Ethereum address visible to Solidity. Contract
// and precompile addresses already live in the zero-extended Ethereum space.
func EVMAddress(native Address) ([20]byte, error) {
	b := native.ByteValue[:]
	if AddressLength == 20 {
		return [20]byte(b), nil
	}
	if table := evmAliases.Load(); table != nil {
		if a, ok := table.byNative[native.ByteValue]; ok {
			return a, nil
		}
	}
	if bytes.Equal(b[:AddressLength-20], make([]byte, AddressLength-20)) {
		a := [20]byte(b[AddressLength-20:])
		if isAssignedEVMAlias(a) {
			return [20]byte{}, fmt.Errorf("%w: use the native identity registered for alias %x", ErrEVMIdentity, a)
		}
		return a, nil
	}
	return [20]byte{}, fmt.Errorf("%w: %x has no registered alias", ErrEVMIdentity, b)
}

func isAssignedEVMAlias(alias [20]byte) bool {
	if table := evmAliases.Load(); table != nil {
		_, ok := table.byAlias[alias]
		return ok
	}
	return false
}

// FromEVMAddress resolves an address read from an EVM operand to its native
// owner. Unassigned addresses retain their exact 160-bit value by zero extension.
func FromEVMAddress(alias [20]byte) Address {
	if table := evmAliases.Load(); AddressLength > 20 && table != nil {
		if n, ok := table.byAlias[alias]; ok {
			return SetByteAddress(n)
		}
	}
	var address Address
	address.Primary = true
	copy(address.ByteValue[AddressLength-20:], alias[:])
	return address
}

// IsShadowedEVMAlias reports whether a native payment would use the zero-extended
// encoding of an assigned Ethereum alias instead of the registered owner.
func IsShadowedEVMAlias(addr Address) bool {
	if AddressLength == 20 {
		return false
	}
	return evmAliases.Load().Shadows(addr)
}

// Shadows reports whether a padded EVM alias has a separately registered native owner.
func (table *EVMAliasTable) Shadows(addr Address) bool {
	if table == nil || AddressLength == 20 {
		return false
	}
	b := addr.ByteValue[:]
	if !bytes.Equal(b[:AddressLength-20], make([]byte, AddressLength-20)) {
		return false
	}
	_, ok := table.byAlias[[20]byte(b[AddressLength-20:])]
	return ok
}
