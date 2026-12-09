package main

import (
	"bytes"
	"encoding/hex"
	"errors"
	"os"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/genesis"
	"github.com/qwid-org/qwid-node/wallet"
)

func exportSignedGenesis(dbPath, configPath, output string) error {
	if dbPath == "" || configPath == "" || output == "" {
		return errors.New("supply -db, -genesis and -out")
	}
	raw, err := os.ReadFile(configPath)
	if err != nil {
		return err
	}
	g, err := genesis.DecodeConfig(raw)
	if err != nil {
		return err
	}
	canonical, context, err := contextData(g)
	if err != nil {
		return err
	}
	temp, err := os.MkdirTemp("", "qwid-signed-genesis-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	db, err := new(database.BlockchainDB).InitReadOnly(dbPath, temp)
	if err != nil {
		return err
	}
	defer db.Close()
	id, err := db.Get(append(common.BlockByHeightDBPrefix[:], common.GetByteInt64(0)...))
	if err != nil {
		return err
	}
	if len(id) != 32 {
		return errors.New("invalid genesis index")
	}
	wire, err := db.Get(append(common.BlocksDBPrefix[:], id...))
	if err != nil {
		return err
	}
	slots := common.AttestationSlots
	common.AttestationSlots = g.AttestationSlots
	defer func() { common.AttestationSlots = slots }()
	block, err := new(blocks.Block).GetFromBytes(wire)
	if err != nil {
		return err
	}
	digest, err := genesis.GenesisConfigDigest(g)
	if err != nil {
		return err
	}
	tag, err := genesis.ChainTagFromDigest(digest)
	if err != nil {
		return err
	}
	hdr := block.GetHeader()
	hash, err := block.CalcBlockHash()
	if err != nil {
		return err
	}
	if hdr.Height != 0 || hdr.StateRoot != digest || hash != block.BlockHash || !bytes.Equal(hash[:], id) || !bytes.Equal(wire, block.GetBytes()) {
		return errors.New("archive does not match genesis")
	}
	key, err := hex.DecodeString(g.OperatorPubKey)
	if err != nil {
		return err
	}
	signature, err := hex.DecodeString(g.Signature)
	if err != nil {
		return err
	}
	if len(signature) != 667 || signature[0] != 0 || !bytes.Equal(signature, hdr.Signature.GetBytes()) {
		return errors.New("genesis signature differs from config")
	}
	headerHash, err := common.CalcHashFromBytes(hdr.GetBytesWithoutSignature())
	if err != nil {
		return err
	}
	msg := append(common.BytesToLenAndBytes([]byte(common.KindHeader)), tag[:]...)
	message, err := common.CalcHashToByte(append(msg, headerHash[:]...))
	if err != nil {
		return err
	}
	if !wallet.Verify(message, signature, key, "Falcon-padded-512", "MAYO-2", false, true) {
		return errors.New("genesis signature failed")
	}
	journal := append([]byte("QWID/signed-genesis/v1"), context[len("QWID/genesis-context/v1"):]...)
	journal = append(journal, hash[:]...)
	witness := append([]byte{'J'}, common.BytesToLenAndBytes(canonical)...)
	witness = append(witness, common.BytesToLenAndBytes(wire)...)
	if err := os.WriteFile(output+".go-journal", journal, 0600); err != nil {
		return err
	}
	return os.WriteFile(output, witness, 0600)
}
