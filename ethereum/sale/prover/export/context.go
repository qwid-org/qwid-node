package main

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/crypto/blake2b"
	"github.com/qwid-org/qwid-node/genesis"
)

func exportContext(input, output string) error {
	if input == "" || output == "" {
		return errors.New("supply -genesis and -out")
	}
	raw, err := os.ReadFile(input)
	if err != nil {
		return err
	}
	g, err := genesis.DecodeConfig(raw)
	if err != nil {
		return err
	}
	canonical, journal, err := contextData(g)
	if err != nil {
		return err
	}
	if err = os.WriteFile(output+".go-journal", journal, 0600); err != nil {
		return err
	}
	return os.WriteFile(output, append([]byte{'G'}, canonical...), 0600)
}

func contextData(g genesis.Genesis) ([]byte, []byte, error) {
	g.Signature = ""
	canonical, err := json.Marshal(g)
	if err != nil {
		return nil, nil, err
	}
	digest, err := genesis.GenesisConfigDigest(g)
	if err != nil {
		return nil, nil, err
	}
	tag, err := genesis.ChainTagFromDigest(digest)
	if err != nil {
		return nil, nil, err
	}
	records := map[common.Hash]common.Hash{}
	register := func(first, second string) (common.Address, error) {
		var ids [2]common.Address
		var pubs [2][]byte
		for i, s := range []string{first, second} {
			pub, err := hex.DecodeString(s)
			if err != nil {
				return common.Address{}, err
			}
			if len(pub) != []int{897, 4912}[i] {
				return common.Address{}, errors.New("unsupported genesis scheme pair")
			}
			id, err := common.KeyID([]string{"Falcon-padded-512", "MAYO-2"}[i], pub)
			if err != nil {
				return common.Address{}, err
			}
			ids[i] = id
			pubs[i] = pub
		}
		owner := common.IdentityAddress(ids[0], ids[1])
		for i, id := range ids {
			path := blake2b.Sum256(append([]byte{1}, id.GetBytes()...))
			data := append([]byte{byte(i)}, owner.GetBytes()...)
			pubHash := blake2b.Sum256(pubs[i])
			value := blake2b.Sum256(append(data, pubHash[:]...))
			if previous, ok := records[path]; ok && previous != value {
				return common.Address{}, errors.New("conflicting genesis key owner")
			}
			records[path] = value
		}
		return owner, nil
	}
	if _, err := register(g.OperatorPubKey, g.OperatorPubKey2); err != nil {
		return nil, nil, err
	}
	for _, stake := range g.StakedBalances {
		if stake.PubKey == "" && stake.PubKey2 == "" {
			continue
		}
		owner, err := register(stake.PubKey, stake.PubKey2)
		if err != nil {
			return nil, nil, err
		}
		id, err := hex.DecodeString(stake.Account)
		if err != nil || len(id) != 20 || owner.ByteValue != [20]byte(id) {
			return nil, nil, errors.New("invalid staking identity")
		}
	}
	registry := stateDB.ReferenceRoot(stateDB.TreeTags{Leaf: 0xa0, Inner: 0xa1}, records)
	data := append([]byte("QWID/context/v1"), digest[:]...)
	data = append(data, registry[:]...)
	context := blake2b.Sum256(append(data, make([]byte, 32)...))
	journal := []byte("QWID/genesis-context/v1")
	for _, part := range [][]byte{tag[:], digest[:], registry[:], context[:]} {
		journal = append(journal, part...)
	}
	return canonical, journal, nil
}
