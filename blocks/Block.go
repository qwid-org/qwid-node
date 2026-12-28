package blocks

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

type Block struct {
	BaseBlock          BaseBlock     `json:"base_block"`
	TransactionsHashes []common.Hash `json:"transactions_hashes"`
	BlockHash          common.Hash   `json:"block_hash"`
	BlockFee           int64         `json:"block_fee"`

	// contractPrice is the price oracle value this block's contracts read: the
	// parent's (withContractPrice). Not serialized, not hashed - set for block
	// execution only. A block loaded or built without it serves its own price,
	// which is what a view call wants: the price the NEXT block's contracts read.
	contractPrice    int64
	hasContractPrice bool
}

// withContractPrice returns bl with its contracts reading the price parent
// established (audit 2026-11-13, F-CONS-02 proposal 1). A producer decides
// whether its own block establishes a price, and orders its transactions;
// with its own block's price it could trade on a contract at a price it had
// just frozen. The parent's price was fixed by someone else, before.
func (bl Block) withContractPrice(parent Block) Block {
	bl.contractPrice = parent.BaseBlock.PriceOracle
	bl.hasContractPrice = true
	return bl
}

// contractOraclePrice is what the 0x100 precompile serves during bl's
// execution: the parent's price for block execution, bl's own otherwise.
func (bl Block) contractOraclePrice() int64 {
	if bl.hasContractPrice {
		return bl.contractPrice
	}
	return bl.BaseBlock.PriceOracle
}

// GetString returns a string representation of Block.
func (b Block) GetString() string {
	// Convert transaction hashes to a slice of strings
	var txHashesStrings []string
	for _, hash := range b.TransactionsHashes {
		txHashesStrings = append(txHashesStrings, hash.GetHex())
	}
	// Join the slice of transaction hash strings with a separator
	transactionsHashesString := strings.Join(txHashesStrings, ", ")

	// Use the GetString method of BaseBlock to get its string representation
	return fmt.Sprintf("BaseBlock: {%s}\nTransactionsHashes: [%s]\nBlockHash: %s",
		b.BaseBlock.GetString(), transactionsHashesString, b.BlockHash.GetHex())
}

func (tb Block) GetBaseBlock() BaseBlock {
	return tb.BaseBlock
}
func (tb Block) GetBlockHeaderHash() common.Hash {
	return tb.BaseBlock.BlockHeaderHash
}
func (tb Block) GetBlockTimeStamp() int64 {
	return tb.BaseBlock.BlockTimeStamp
}
func (tb Block) GetBlockSupply() int64 {
	return tb.BaseBlock.Supply
}
func (tb Block) GetRewardPercentage() int16 {
	return tb.BaseBlock.RewardPercentage
}
func (tb Block) GetHeader() BaseHeader {
	return tb.GetBaseBlock().BaseHeader
}
func (tb Block) GetBlockTransactionsHashes() []common.Hash {
	return tb.TransactionsHashes
}
func (tb Block) GetBlockHash() common.Hash {
	return tb.BlockHash
}
func (tb Block) GetBytes() []byte {
	b := tb.BaseBlock.GetBytes()
	b = append(b, tb.BlockHash.GetBytes()...)
	b = append(b, common.GetByteInt64(tb.BlockFee)...)
	for _, tx := range tb.TransactionsHashes {
		b = append(b, tx.GetBytes()...)
	}
	return b
}

func (tb Block) GetBytesForHash() []byte {
	return tb.BaseBlock.bytesForHash()
}

func (tb Block) GetFromBytes(b []byte) (Block, error) {
	return tb.decode(b, common.AttestationsEnabled())
}

// DecodeArchivedBlock identifies the historical framing by matching the full
// embedded block hash against the canonical height index.
func DecodeArchivedBlock(raw, hash []byte) (Block, error) {
	for _, enabled := range []bool{false, true} {
		b, err := (Block{}).decode(raw, enabled)
		if err == nil && bytes.Equal(b.BlockHash.GetBytes(), hash) {
			return b, nil
		}
	}
	return Block{}, fmt.Errorf("block does not decode with indexed hash %x", hash)
}
func (tb Block) decode(b []byte, attestations bool) (Block, error) {
	b, err := tb.BaseBlock.decode(b, attestations)
	if err != nil {
		return Block{}, err
	}
	// BaseBlock consumes variable-length oracle fields, so the remainder can be
	// shorter than the 40-byte block-hash + fee tail sliced next. Re-check before
	// slicing, or b[0:32]/b[0:8] panic (QWID-2026-17).
	if len(b) < 40 {
		return Block{}, fmt.Errorf("not enough bytes for block hash and fee: have %d", len(b))
	}
	tb.BlockHash = common.GetHashFromBytes(b[0:32])
	b = b[32:]
	tb.BlockFee = common.GetInt64FromByte(b[0:8])
	b = b[8:]
	if len(b)%32 != 0 {
		return Block{}, fmt.Errorf("wrongly decompile block")
	}
	transactionHashesLength := len(b) / 32
	for i := 0; i < transactionHashesLength; i++ {
		bb := b[i*32 : (i+1)*32]
		tb.TransactionsHashes = append(tb.TransactionsHashes, common.GetHashFromBytes(bb))
	}

	return tb, nil
}

func (tb Block) CalcBlockHash() (common.Hash, error) {
	toByte, err := common.CalcHashToByte(tb.GetBytesForHash())
	if err != nil {
		return common.Hash{}, err
	}
	hash := common.GetHashFromBytes(toByte)
	return hash, nil
}

func (tb Block) CheckProofOfSynergy(parent Block) bool {
	return CheckLottery(tb, parent) == nil
}

func (b Block) GetTransactionsHashes(height int64) ([]common.Hash, error) {
	txsHashes, err := transactionsPool.LoadTxHashes(height)
	if err != nil {
		return nil, err
	}
	hs := []common.Hash{}
	for _, hb := range txsHashes {
		eh := common.GetHashFromBytes(hb)
		hs = append(hs, eh)
	}
	return hs, nil
}

func (bl Block) StoreBlock() error {
	batch := database.NewBatch()
	hash := bl.GetBlockHash().GetBytes()
	batch.Put(append(common.BlocksDBPrefix[:], hash...), bl.GetBytes())
	height := bl.GetHeader().Height
	heightBytes := common.GetByteInt64(height)
	batch.Put(append(common.BlockByHeightDBPrefix[:], heightBytes...), hash)
	if height > 0 {
		for _, tx := range bl.TransactionsHashes {
			batch.Put(append(common.IncludedTxDBPrefix[:], tx.GetBytes()...), heightBytes)
		}
	}
	if err := database.MainDB.CommitBatch(batch); err != nil {
		return fmt.Errorf("%w: storing block %d: %w", ErrLocalStorage, height, err)
	}
	if height > 0 {
		// Admission refuses a hash only once IX holds it: a gossip copy
		// pooled between application's pool removal and this batch
		// leaves now, with its D0 body (POOL-1).
		RemoveAllTransactionsRelatedToBlock(bl)
	}
	return nil
}

func RemoveBlockFromDB(height int64) error {
	heightBytes := common.GetByteInt64(height)
	index := append(common.BlockByHeightDBPrefix[:], heightBytes...)
	hash, err := database.MainDB.Get(index)
	if err != nil {
		return err
	}
	body := append(common.BlocksDBPrefix[:], hash...)
	raw, found, err := database.MainDB.GetOptional(body)
	if err != nil {
		return err
	}
	batch := database.NewBatch()
	defer batch.Discard()
	bl, decodeErr := DecodeArchivedBlock(raw, hash)
	if found && decodeErr == nil && bl.GetHeader().Height == height {
		for _, tx := range bl.TransactionsHashes {
			batch.Delete(append(common.IncludedTxDBPrefix[:], tx.GetBytes()...))
		}
	} else {
		// A rewind may be repairing a locally damaged archive. Without a
		// readable hash list, collect the inclusion keys for this height.
		prefix := common.IncludedTxDBPrefix[:]
		var after []byte
		for {
			keys, err := database.MainDB.KeysAfter(prefix, after, 512)
			if err != nil {
				return err
			}
			if len(keys) == 0 {
				break
			}
			for _, k := range keys {
				v, err := database.MainDB.Get(k)
				if err != nil {
					return err
				}
				if bytes.Equal(v, heightBytes) {
					batch.Delete(k)
				}
			}
			after = keys[len(keys)-1]
		}
	}
	// A bad index may point at another canonical height's intact body.
	if found && (decodeErr != nil || bl.GetHeader().Height == height) {
		batch.Delete(body)
	}
	batch.Delete(index)
	if err := database.MainDB.CommitBatch(batch); err != nil {
		return err
	}
	transactionsPool.NoteInclusionsUndone()
	return nil
}

func LastHeightStoredInBlocks() (int64, error) {
	return database.LastContiguousHeight(database.MainDB, func(h int64) []byte {
		return append(common.BlockByHeightDBPrefix[:], common.GetByteInt64(h)...)
	})
}

func LoadHashOfBlock(height int64) ([]byte, error) {
	bh := common.GetByteInt64(height)
	hashb, err := database.MainDB.Get(append(common.BlockByHeightDBPrefix[:], bh...))
	if err != nil {
		return nil, err
	}
	return hashb, nil
}

// LoadBlockOptional reads the block stored at height. found is false when no
// block is indexed or stored there; a read failure is an error wrapping
// ErrLocalStorage, never "not found" (HOSTSUPPLY-10); a stored block that
// does not decode is another error.
func LoadBlockOptional(height int64) (Block, bool, error) {
	hb, found, err := database.MainDB.GetOptional(append(common.BlockByHeightDBPrefix[:], common.GetByteInt64(height)...))
	if err != nil {
		return Block{}, false, fmt.Errorf("%w: reading the hash of block %d: %v", ErrLocalStorage, height, err)
	}
	if !found {
		return Block{}, false, nil
	}
	abl, found, err := database.MainDB.GetOptional(append(common.BlocksDBPrefix[:], hb...))
	if err != nil {
		return Block{}, false, fmt.Errorf("%w: reading block %d: %v", ErrLocalStorage, height, err)
	}
	if !found {
		return Block{}, false, nil
	}
	b, err := (&Block{}).GetFromBytes(abl)
	if err != nil {
		return Block{}, true, err
	}
	return b, true, nil
}

func LoadBlock(height int64) (Block, error) {
	bh := common.GetByteInt64(height)
	hb, err := database.MainDB.Get(append(common.BlockByHeightDBPrefix[:], bh...))
	if err != nil {
		return Block{}, err
	}
	abl, err := database.MainDB.Get(append(common.BlocksDBPrefix[:], hb...))
	if err != nil {
		return Block{}, err
	}
	block := Block{}
	b, err := block.GetFromBytes(abl)
	if err != nil {
		return Block{}, err
	}
	return b, nil
}
