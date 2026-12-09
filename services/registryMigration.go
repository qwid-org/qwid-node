package services

import (
	"bytes"
	"fmt"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"os"
	"path/filepath"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/genesis"
)

func reconcileLegacyKeys(height int64) error {
	var owners map[[common.AddressLength]byte][common.AddressLength]byte
	return blocks.ReconcileLegacyRegistrations(height, func(pk common.PubKey) (bool, error) {
		if owners == nil {
			home, err := os.UserHomeDir()
			if err != nil {
				return false, err
			}
			cfg, err := genesis.Load(filepath.Join(home, ".qwid/genesis/config/genesis.json"))
			if err != nil {
				return false, err
			}
			block, err := blocks.LoadBlock(0)
			if err != nil {
				return false, err
			}
			digest, err := genesis.GenesisConfigDigest(cfg)
			if err != nil {
				return false, err
			}
			if digest != block.GetHeader().StateRoot {
				return false, fmt.Errorf("cannot classify unjournalled key %s: genesis configuration does not match stored genesis", pk.Address.GetHex())
			}
			owners, err = genesis.RegisteredKeyOwners(cfg)
			if err != nil {
				return false, err
			}
		}
		owner, found := owners[pk.Address.ByteValue]
		if found && owner != pk.MainAddress.ByteValue {
			return false, fmt.Errorf("wrong owner of genesis key %s", pk.Address.GetHex())
		}
		if !found {
			// A missing PR may also be damage to an already canonical key.
			// Every on-chain registration carries the public key in its body.
			// Require a readable canonical history before deleting legacy PM.
			for h := int64(1); h <= height; h++ {
				block, err := blocks.LoadBlock(h)
				if err != nil {
					return false, err
				}
				for _, hash := range block.TransactionsHashes {
					raw, err := database.MainDB.Get(append(common.TransactionDBPrefix[:], hash.GetBytes()...))
					if err != nil {
						return false, err
					}
					tx, rest, err := new(transactionsDefinition.Transaction).GetFromBytes(raw)
					if err != nil || len(rest) != 0 || tx.Hash != hash || !tx.HashMatchesBody() {
						return false, fmt.Errorf("cannot authenticate archived transaction %x in block %d", hash.GetBytes(), h)
					}
					if bytes.Contains(raw, pk.GetBytes()) {
						return false, fmt.Errorf("unjournalled key %s appears in canonical block %d; restore from a verified checkpoint", pk.Address.GetHex(), h)
					}
				}
			}
		}
		return found, nil
	})
}
