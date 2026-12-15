// Package testkeys builds public keys for tests the way the process's
// current schemes name them. Tests only: production code names a key's
// scheme explicitly (common.KeyID, common.NamedKeyInSlots).
package testkeys

import (
	"github.com/qwid-org/qwid-node/common"
)

// SchemeOf is the process's scheme of a slot.
func SchemeOf(primary bool) string {
	if primary {
		return common.SigName()
	}
	return common.SigName2()
}

// ID is the key id of pub as a key of the process's scheme of the slot.
func ID(pub []byte, primary bool) (common.Address, error) {
	id, err := common.KeyID(SchemeOf(primary), pub)
	id.Primary = primary
	return id, err
}

// SlotOf: a key of the primary scheme's length is the primary key, any other
// the secondary - what PubKey.Init decided before keys named their scheme.
func SlotOf(pub []byte) bool {
	return len(pub) == common.PubKeyLength()
}

// Init makes pk the key pub of the process's scheme of its slot (SlotOf),
// registered to mainAddress.
func Init(pk *common.PubKey, pub []byte, mainAddress common.Address) error {
	primary := SlotOf(pub)
	return pk.Init(SchemeOf(primary), primary, pub, mainAddress)
}
