// Export the exact archived block bytes and the independently calculated Go journal.
package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/genesis"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/wallet"
)

func run(dbPath, genesisPath string, height int64, output string) error {
	if height < 1 || dbPath == "" || genesisPath == "" || output == "" {
		return errors.New("supply -db, -genesis, -height (>=1) and -out")
	}
	config, err := os.ReadFile(genesisPath)
	if err != nil {
		return err
	}
	var encoding struct {
		Slots int64 `json:"attestation_slots"`
	}
	if err = json.Unmarshal(config, &encoding); err != nil {
		return err
	}
	common.AttestationSlots = encoding.Slots
	temp, err := os.MkdirTemp("", "qwid-envelope-reader-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(temp)
	db, err := new(database.BlockchainDB).InitReadOnly(dbPath, temp)
	if err != nil {
		return err
	}
	defer db.Close()
	previousDB := database.MainDB
	database.MainDB = db
	priorTrie := pubkeys.GlobalMerkleTree
	pubkeys.InitPermanentTrie()
	defer func() { pubkeys.GlobalMerkleTree = priorTrie }()
	defer func() { database.MainDB = previousDB }()
	genesisBlock, err := blocks.LoadBlock(0)
	if err != nil {
		return err
	}
	tag, err := genesis.ChainTagFromDigest(genesisBlock.GetHeader().StateRoot)
	if err != nil {
		return err
	}
	flagByte := byte(0)
	if common.AttestationsEnabled() {
		flagByte = 1
	}
	witness := []byte{flagByte}
	var pair [2]blocks.Block
	var wireHashes [2]common.Hash
	for i := range pair {
		h := height - 1 + int64(i)
		id, err := db.Get(append(common.BlockByHeightDBPrefix[:], common.GetByteInt64(h)...))
		if err != nil {
			return err
		}
		if len(id) != 32 {
			return fmt.Errorf("invalid block index at %d", h)
		}
		raw, err := db.Get(append(common.BlocksDBPrefix[:], id...))
		if err != nil {
			return err
		}
		b, err := pair[i].GetFromBytes(raw)
		if err != nil {
			return err
		}
		if b.GetHeader().Height != h || !bytes.Equal(b.BlockHash[:], id) || !bytes.Equal(b.GetBytes(), raw) {
			return fmt.Errorf("inconsistent archive at %d", h)
		}
		pair[i] = b
		wireHashes[i], err = common.CalcHashFromBytes(raw)
		if err != nil {
			return err
		}
		witness = append(witness, common.BytesToLenAndBytes(raw)...)
	}
	p, b := pair[0], pair[1]
	hdr := b.GetHeader()
	if hdr.PreviousHash != p.BlockHash {
		return errors.New("parent changed during export")
	}
	ticket := blocks.LotteryTicket(b, p)
	journal := append([]byte("QWID/block-envelope/v1"), flagByte)
	journal = append(journal, p.BlockHash[:]...)
	journal = append(journal, b.BlockHash[:]...)
	journal = binary.LittleEndian.AppendUint64(journal, uint64(height))
	journal = binary.LittleEndian.AppendUint64(journal, uint64(b.GetBlockTimeStamp()))
	journal = append(journal, hdr.StateRoot[:]...)
	journal = append(journal, ticket[:]...)
	journal = append(journal, hdr.RootMerkleTree[:]...)
	for _, wireHash := range wireHashes {
		journal = append(journal, wireHash[:]...)
	}
	sig := hdr.Signature.GetBytes()
	primary, ok := common.SignatureFlag(sig)
	if !ok {
		return errors.New("invalid producer signature flag")
	}
	// Both Falcon sizes have distinct key encodings and fixed signature lengths.
	var scheme string
	var keyLen int
	switch len(sig) - 1 {
	case 666:
		scheme = "Falcon-padded-512"
		keyLen = 897
	case 1280:
		scheme = "Falcon-padded-1024"
		keyLen = 1793
	default:
		return errors.New("this signature guest supports padded Falcon only")
	}
	pk, err := pubkeys.LoadPubKeyWithPrimaryOfLengthAsOf(hdr.OperatorAccount, primary, keyLen, height-1)
	if err != nil {
		return err
	}
	key := pk.GetBytes()
	headerHash, err := common.CalcHashFromBytes(hdr.GetBytesWithoutSignature())
	if err != nil {
		return err
	}
	msg := append(common.BytesToLenAndBytes([]byte(common.KindHeader)), tag[:]...)
	msg = append(msg, headerHash[:]...)
	signed, err := common.CalcHashToByte(msg)
	if err != nil {
		return err
	}
	if !wallet.Verify(signed, sig, key, scheme, scheme, false, false) {
		return errors.New("producer signature failed")
	}
	witness = append(witness, tag[:]...)
	witness = append(witness, common.BytesToLenAndBytes(key)...)
	keyHash, err := common.CalcHashFromBytes(key)
	if err != nil {
		return err
	}
	journal = append(journal, tag[:]...)
	journal = append(journal, keyHash[:]...)
	if err = os.WriteFile(output+".go-journal", journal, 0600); err != nil {
		return err
	}
	return os.WriteFile(output, witness, 0600)
}
func main() {
	db := flag.String("db", "", "source RocksDB directory")
	gen := flag.String("genesis", "", "source genesis JSON")
	height := flag.Int64("height", 0, "child height")
	out := flag.String("out", "", "new witness path")
	contextOnly := flag.Bool("context", false, "export initial auxiliary context from genesis")
	execute := flag.Bool("execute-genesis", false, "export the reference genesis execution and its Ethereum checkpoint")
	signed := flag.Bool("signed-genesis", false, "export the signed block zero and its initial registry")
	count := flag.Int64("count", 0, "export a proof batch of 1..32 blocks ending at height")
	flag.Parse()
	var err error
	if (*signed || *execute) && ((*signed && *execute) || *contextOnly || *count != 0 || *height != 0) {
		err = errors.New("signed genesis requires a standalone export")
	} else if *signed || *execute {
		err = exportSignedGenesis(*db, *gen, *out, *execute)
	} else if *contextOnly && *count != 0 {
		err = errors.New("choose either context or a block batch")
	} else if *count != 0 {
		err = exportBatch(*db, *gen, *height, *count, *out)
	} else if *contextOnly {
		err = exportContext(*gen, *out)
	} else {
		err = run(*db, *gen, *height, *out)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
