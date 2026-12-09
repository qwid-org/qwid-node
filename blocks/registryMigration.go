package blocks

import (
	"encoding/json"
	"fmt"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/pubkeys"
)

// ReconcileLegacyRegistrations runs once after the journal rollback. Older
// writers could stop between the PM / tree / PR writes, before creating PJ.
// Resolve genesis membership lazily, only for a key without provenance.
func ReconcileLegacyRegistrations(h int64, genesisOwner func(common.PubKey) (bool, error)) error {
	return reconcileRegistrationsAtStart(h, genesisOwner)
}

func migrateLegacyKeys(h int64, interrupted bool, genesisOwner func(common.PubKey) (bool, error)) error {
	db := database.MainDB
	marker := []byte("PJ/D1")
	if v, found, err := db.GetOptional(marker); err != nil {
		return err
	} else if found {
		if len(v) != 1 || v[0] != 1 {
			return fmt.Errorf("invalid key registry migration marker")
		}
		return nil
	}
	var after []byte
	for {
		keys, err := db.KeysAfter(common.PubKeyMarshalDBPrefix[:], after, 512)
		if err != nil {
			return err
		}
		if len(keys) == 0 {
			break
		}
		for _, key := range keys {
			if len(key) != 2+common.AddressLength {
				return fmt.Errorf("invalid PM key %x", key)
			}
			derived, err := common.BytesToAddress(key[2:])
			if err != nil {
				return err
			}
			rec, err := pubkeys.RegistrationRecord(derived)
			if err != nil {
				return err
			}
			if len(rec) > 0 && common.GetInt64FromByte(rec[:8]) <= h {
				continue
			}
			raw, err := db.Get(key)
			if err != nil {
				return err
			}
			var pk common.PubKey
			if err = json.Unmarshal(raw, &pk); err != nil {
				return err
			}
			id, err := common.PubKeyToAddress(pk.GetBytes(), pk.Primary)
			if err != nil || id.ByteValue != derived.ByteValue || pk.Address.ByteValue != derived.ByteValue {
				return fmt.Errorf("invalid PM address %x", key)
			}
			keep, err := genesisOwner(pk)
			if err != nil {
				return err
			}
			if keep {
				if err := pubkeys.StoreRegistrationHeight(derived, 0); err != nil {
					return err
				}
				continue
			}
			if !interrupted && len(rec) == 0 {
				return fmt.Errorf("key %s has no registration record or interrupted journal height; verify its provenance before migrating this database", pk.Address.GetHex())
			}
			// BK may still be the old list while MK/RK have already changed.
			// Rebuild all three from BK and keep PM until the undo is durable.
			if err := removeFromKeyList(derived, pk.MainAddress); err != nil {
				return err
			}
			batch := database.NewBatch()
			batch.Delete(key)
			batch.Delete(append(common.PubKeyRegistrationHeightDBPrefix[:], derived.GetBytes()...))
			if err := db.CommitBatch(batch); err != nil {
				return err
			}
			pubkeys.InvalidatePubKeyCache(key[2:])
		}
		after = keys[len(keys)-1]
	}
	return db.Put(marker, []byte{1})
}
