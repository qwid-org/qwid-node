package pubkeys

import (
	"bytes"
	"fmt"

	"github.com/qwid-org/qwid-node/common"
)

// KeyListsNameTheirOwner checks the registry invariant of one key, one
// identity (stage 2B, KEYS-01, design section 4): every entry of every
// identity's key list has a key record, and that record names the identity.
// It walks the whole registry, so it is for tests and checks, not for a hot
// path. Nil when the invariant holds.
func KeyListsNameTheirOwner() error {
	if GlobalMerkleTree == nil || GlobalMerkleTree.DB == nil {
		return fmt.Errorf("the key registry is not open")
	}
	prefix := common.PubKeyBytesMerkleTrieDBPrefix[:]
	keys, err := GlobalMerkleTree.DB.LoadAllKeys(prefix)
	if err != nil {
		return fmt.Errorf("cannot walk the key lists: %w", err)
	}
	for _, k := range keys {
		if len(k) != len(prefix)+common.AddressLength {
			continue
		}
		var owner common.Address
		copy(owner.ByteValue[:], k[len(prefix):])
		entries, err := LoadAddresses(owner)
		if err != nil {
			return fmt.Errorf("cannot read the key list of %s: %w", owner.GetHex(), err)
		}
		for _, e := range entries {
			rec, err := LoadPubKey(e.GetBytes())
			if err != nil {
				return fmt.Errorf("key %s in the list of %s has no record: %w", e.GetHex(), owner.GetHex(), err)
			}
			if !bytes.Equal(rec.MainAddress.GetBytes(), owner.GetBytes()) {
				return fmt.Errorf("key %s in the list of %s has a record naming %s", e.GetHex(), owner.GetHex(), rec.MainAddress.GetHex())
			}
		}
	}
	return nil
}
