package main

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/ethereum/go-ethereum/accounts/abi"
	ethcommon "github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"os"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/genesis"
	"github.com/qwid-org/qwid-node/wallet"
)

func exportSignedGenesis(dbPath, configPath, output string, execute bool) error {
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
	if execute {
		switch hex.EncodeToString(tag[:]) {
		case "b9728369e4f6229e57f2b4dc268978719ae9ed08fd0837b576471d22e8205a07",
			"304ece61725f23c7e6f33d6c1901c3f4636616cc8c3fe0d8d4bda5192dfa3854":
		default:
			return errors.New("unsupported execution genesis")
		}
		sc, err := db.Get(append(common.StateCommitDBPrefix[:], common.GetByteInt64(0)...))
		if err != nil {
			return err
		}
		// SC is the state root, then the hash of the block it follows.
		if len(sc) != 64 || !bytes.Equal(sc[32:], id) {
			return errors.New("invalid SC at height zero")
		}
		header := genesisCheckpoint{Hash: ethcommon.Hash(hash), State: ethcommon.BytesToHash(sc[:32]), Context: ethcommon.BytesToHash(context[len(context)-32:]), Timestamp: uint64(g.Timestamp)}
		journal, err = checkpointJournal(tag, header)
		if err != nil {
			return err
		}
		checkpoint, err := json.MarshalIndent(header, "", "  ")
		if err != nil {
			return err
		}
		if err = os.WriteFile(output+".checkpoint.json", checkpoint, 0600); err != nil {
			return err
		}
		witness[0] = 'K'
	}
	if err := os.WriteFile(output+".go-journal", journal, 0600); err != nil {
		return err
	}
	return os.WriteFile(output, witness, 0600)
}

type genesisCheckpoint struct {
	Hash      ethcommon.Hash `json:"hash"`
	State     ethcommon.Hash `json:"state"`
	Context   ethcommon.Hash `json:"context"`
	Ticket    ethcommon.Hash `json:"ticket"`
	Timestamp uint64         `json:"timestamp"`
}

func checkpointJournal(tag [32]byte, header genesisCheckpoint) ([]byte, error) {
	tuple, err := abi.NewType("tuple", "", []abi.ArgumentMarshaling{
		{Name: "hash", Type: "bytes32"}, {Name: "state", Type: "bytes32"}, {Name: "context", Type: "bytes32"}, {Name: "ticket", Type: "bytes32"}, {Name: "timestamp", Type: "uint64"},
	})
	if err != nil {
		return nil, err
	}
	domainType, _ := abi.NewType("string", "", nil)
	tagType, _ := abi.NewType("bytes32", "", nil)
	encoded, err := (abi.Arguments{{Type: domainType}, {Type: tagType}, {Type: tuple}}).Pack("QwidSale/genesis/v2", tag, header)
	if err != nil {
		return nil, err
	}
	return crypto.Keccak256(encoded), nil
}
