package transactionsPool

import (
	"bytes"
	"fmt"
	"github.com/qwid-org/qwid-node/logger"
	"sync"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
)

type MerkleTree struct {
	Root     []MerkleNode
	TxHashes [][]byte
	DB       *database.BlockchainDB
}

type MerkleNode struct {
	Left  *MerkleNode
	Right *MerkleNode
	Data  []byte
}

var GlobalMerkleTree *MerkleTree
var globalMutex sync.RWMutex

func InitPermanentTrie() {
	merkleNodes, err := NewMerkleTree([][]byte{})
	if err != nil {
		logger.GetLogger().Fatal(err)
	}

	globalMutex.Lock()
	defer globalMutex.Unlock()

	GlobalMerkleTree = new(MerkleTree)
	GlobalMerkleTree.Root = merkleNodes

	// Use the global MainDB instance
	if database.MainDB == nil {
		logger.GetLogger().Fatal("MainDB is not initialized")
	}
	GlobalMerkleTree.DB = database.MainDB
}

func GetGlobalMerkleTree() *MerkleTree {
	globalMutex.RLock()
	defer globalMutex.RUnlock()
	return GlobalMerkleTree
}

// Domain tags (S4-10): a leaf hashes 0x00 || data and an inner node
// 0x01 || left || right, so a leaf can never pass for an inner node. An odd
// node is promoted to the next level unchanged instead of being paired with a
// copy of itself, so [a,b,c] and [a,b,c,c] no longer share a root. (The
// duplicate-hash check of QWID-2026-35 blocked that collision; the
// construction no longer depends on it.)
const (
	merkleLeafTag  byte = 0x00
	merkleInnerTag byte = 0x01
)

// MerkleTags are the leaf and inner-node domain bytes of the transaction
// Merkle tree (they enter genesis.ProtocolConstants, line TxMerkleTags).
func MerkleTags() (leaf, inner byte) { return merkleLeafTag, merkleInnerTag }

func NewMerkleTree(data [][]byte) ([]MerkleNode, error) {
	var nodes []MerkleNode
	for _, d := range data {
		node, err := NewMerkleNode(nil, nil, d)
		if err != nil {
			return nil, err
		}
		nodes = append(nodes, *node)
	}

	for len(nodes) > 1 {
		level := make([]MerkleNode, 0, (len(nodes)+1)/2)
		for i := 0; i+1 < len(nodes); i += 2 {
			node, err := NewMerkleNode(&nodes[i], &nodes[i+1], nil)
			if err != nil {
				return nil, err
			}
			level = append(level, *node)
		}
		if len(nodes)%2 != 0 {
			level = append(level, nodes[len(nodes)-1])
		}
		nodes = level
	}
	return nodes, nil
}

func NewMerkleNode(left, right *MerkleNode, data []byte) (*MerkleNode, error) {
	node := MerkleNode{}

	// No lock needed: this creates a new local node from local data.
	// The caller (BuildMerkleTree) acquires globalMutex after tree construction.
	var input []byte
	if left == nil && right == nil {
		input = append([]byte{merkleLeafTag}, data...)
	} else {
		// A fresh buffer: appending to left.Data wrote into its backing array.
		input = make([]byte, 0, 1+len(left.Data)+len(right.Data))
		input = append(input, merkleInnerTag)
		input = append(input, left.Data...)
		input = append(input, right.Data...)
	}
	hash, err := common.CalcHashToByte(input)
	if err != nil {
		logger.GetLogger().Println("hash calculation fails")
		return nil, err
	}
	node.Data = hash[:]
	node.Left = left
	node.Right = right
	return &node, nil
}

func (t *MerkleTree) IsTxHashInTree(hash []byte) bool {
	if t == nil {
		return false
	}
	globalMutex.RLock()
	defer globalMutex.RUnlock()
	// Compare against the raw transaction-hash list, not the tree nodes. A leaf
	// node stores H(txhash), so comparing a raw txhash against node data never
	// matched — the check was structurally dead (QWID-2026-23) — and indexing
	// t.Root[0] panicked on an empty tree (QWID-2026-21). Iterating TxHashes is
	// correct and empty-safe, and needs no change to root computation.
	for _, h := range t.TxHashes {
		if bytes.Equal(h, hash) {
			return true
		}
	}
	return false
}

func (n *MerkleNode) containsTxHash(index int64, hash []byte) (bool, int64) {
	if n == nil {
		return false, index - 1
	}

	// No lock here: callers (IsTxHashInTree, FindTransactionInBlocks) hold globalMutex.RLock.
	// Recursive RLock deadlocks when a writer is waiting (Go RWMutex blocks new readers).
	index++
	if bytes.Equal(n.Data, hash) {
		return true, index - 1
	}

	left, indexLeft := n.Left.containsTxHash(index, hash)
	right, indexRight := n.Right.containsTxHash(index, hash)
	contrains := left || right
	ind := index - 1
	if left {
		ind = indexLeft
	}
	if right {
		ind = indexRight
	}
	return contrains, ind
}

func (t *MerkleTree) GetRootHash() []byte {
	if t == nil {
		return common.EmptyHash().GetBytes()
	}
	globalMutex.RLock()
	defer globalMutex.RUnlock()
	if len(t.Root) > 0 {
		return t.Root[0].Data
	}
	return common.EmptyHash().GetBytes()
}

func BuildMerkleTree(height int64, blockTransactionsHashes [][]byte, db *database.BlockchainDB) (*MerkleTree, error) {
	if db == nil {
		return nil, fmt.Errorf("database is nil")
	}

	merkleNodes, err := NewMerkleTree(blockTransactionsHashes)
	if err != nil {
		return nil, err
	}

	tree := new(MerkleTree)
	globalMutex.Lock()
	defer globalMutex.Unlock()

	tree.Root = merkleNodes
	tree.DB = db
	tree.TxHashes = blockTransactionsHashes

	return tree, nil
}

func (t *MerkleTree) StoreTree(height int64) error {
	if t == nil {
		return fmt.Errorf("merkle tree is nil")
	}

	globalMutex.RLock()
	merkleNodes := t.Root
	txHashes := t.TxHashes
	db := t.DB
	globalMutex.RUnlock()

	if db == nil {
		return fmt.Errorf("database is nil")
	}

	prefix := common.MerkleNodeDBPrefix[:]
	key := append(prefix, common.GetByteInt64(height)...)

	treeb, err := common.Marshal(merkleNodes, common.MerkleNodeDBPrefix)
	if err != nil {
		return err
	}
	err = db.Put(key, treeb)
	if err != nil {
		return err
	}

	prefix = common.RootHashMerkleTreeDBPrefix[:]
	key = append(prefix, common.GetByteInt64(height)...)
	err = db.Put(key, t.GetRootHash())
	if err != nil {
		return err
	}

	ret := []byte{}
	for _, a := range txHashes {
		ret = append(ret, a...)
	}

	prefix = common.TransactionsHashesByHeightDBPrefix[:]
	key = append(prefix, common.GetByteInt64(height)...)
	err = db.Put(key, ret)
	if err != nil {
		return err
	}

	return nil
}

func LoadTxHashes(height int64) ([][]byte, error) {
	if GlobalMerkleTree == nil {
		return nil, fmt.Errorf("global merkle tree is nil")
	}

	globalMutex.RLock()
	defer globalMutex.RUnlock()

	if GlobalMerkleTree.DB == nil {
		return nil, fmt.Errorf("database is nil")
	}

	prefix := common.TransactionsHashesByHeightDBPrefix[:]
	key := append(prefix, common.GetByteInt64(height)...)
	txbytes, err := GlobalMerkleTree.DB.Get(key)
	if err != nil {
		return nil, err
	}
	len_tx := common.HashLength
	ret := [][]byte{}
	for i := 0; i < len(txbytes)/len_tx; i++ {
		ret = append(ret, txbytes[len_tx*i:len_tx*(i+1)])
	}
	return ret, nil
}

func LoadHashMerkleTreeByHeight(height int64) ([]byte, error) {
	if GlobalMerkleTree == nil {
		return nil, fmt.Errorf("global merkle tree is nil")
	}

	globalMutex.RLock()
	defer globalMutex.RUnlock()

	if GlobalMerkleTree.DB == nil {
		return nil, fmt.Errorf("database is nil")
	}

	prefix := common.RootHashMerkleTreeDBPrefix[:]
	key := append(prefix, common.GetByteInt64(height)...)
	hash, err := GlobalMerkleTree.DB.Get(key)
	if err != nil {
		return nil, err
	}
	return hash, nil
}

func (t *MerkleTree) Destroy() {
	if t != nil {
		globalMutex.Lock()
		defer globalMutex.Unlock()
		t.Root = nil
		t.TxHashes = nil
		t.DB = nil
	}
}

func LoadTreeWithoutTxHashes(height int64) (*MerkleTree, error) {
	if GlobalMerkleTree == nil {
		return nil, fmt.Errorf("global merkle tree is nil")
	}

	globalMutex.RLock()
	defer globalMutex.RUnlock()

	if GlobalMerkleTree.DB == nil {
		return nil, fmt.Errorf("database is nil")
	}

	tree := new(MerkleTree)
	prefix := common.MerkleNodeDBPrefix[:]
	key := append(prefix, common.GetByteInt64(height)...)
	treeb, err := GlobalMerkleTree.DB.Get(key)
	if err != nil {
		return &MerkleTree{}, err
	}

	var merkleNodes []MerkleNode
	err = common.Unmarshal(treeb, common.MerkleNodeDBPrefix, &merkleNodes)
	if err != nil {
		return &MerkleTree{}, err
	}
	tree.Root = merkleNodes

	prefix = common.RootHashMerkleTreeDBPrefix[:]
	key = append(prefix, common.GetByteInt64(height)...)
	rootHash, err := GlobalMerkleTree.DB.Get(key)
	if err != nil || len(tree.Root) == 0 {
		return &MerkleTree{}, err
	}
	tree.Root[0].Data = rootHash

	return tree, nil
}

// FindTransactionInBlocks reports whether targetHash is one of the
// transactions committed at height, returning that height when found.
//
// It reads the flat committed-hash list (TransactionsHashesByHeightDBPrefix),
// which StoreTree writes at the same moment as the Merkle tree and which holds
// exactly the same membership information. It used to ALSO load the height's
// whole Merkle tree and JSON-decode it first — a multi-megabyte decode for a
// full 5000-tx block — and CheckTransactionInDBAndInMarkleTrie calls this once
// PER TRANSACTION of the block being applied: profiling a slow sync showed 88%
// of the node's entire CPU inside that decode, stretching a two-second block
// apply into minutes. The tree traversal also returned a node INDEX rather
// than a height on success, which the caller's `txHeight <= 0` test then
// misread for index 0; the flat list returns the height, as intended.
func FindTransactionInBlocks(targetHash []byte, height int64) (int64, error) {
	hashes, err := LoadTxHashes(height)
	if err != nil {
		return -1, err
	}
	for _, h := range hashes {
		if bytes.Equal(h[:], targetHash[:]) {
			return height, nil
		}
	}
	return -1, fmt.Errorf("tx hash not found")
}

func LastHeightStoredInMerleTrie() (int64, error) {
	if GlobalMerkleTree == nil {
		return -1, fmt.Errorf("global merkle tree is nil")
	}

	globalMutex.RLock()
	defer globalMutex.RUnlock()

	if GlobalMerkleTree.DB == nil {
		return -1, fmt.Errorf("database is nil")
	}

	return database.LastContiguousHeight(GlobalMerkleTree.DB, func(h int64) []byte {
		return append(common.RootHashMerkleTreeDBPrefix[:], common.GetByteInt64(h)...)
	})
}

func RemoveMerkleTrieFromDB(height int64) error {
	if GlobalMerkleTree == nil {
		return fmt.Errorf("global merkle tree is nil")
	}

	globalMutex.RLock()
	defer globalMutex.RUnlock()

	if GlobalMerkleTree.DB == nil {
		return fmt.Errorf("database is nil")
	}

	hb := common.GetByteInt64(height)
	prefix := append(common.RootHashMerkleTreeDBPrefix[:], hb...)
	err := GlobalMerkleTree.DB.Delete(prefix)
	if err != nil {
		logger.GetLogger().Println("cannot remove root merkle trie hash", err)
		return err
	}

	prefix = append(common.MerkleNodeDBPrefix[:], hb...)
	err = GlobalMerkleTree.DB.Delete(prefix)
	if err != nil {
		logger.GetLogger().Println("cannot remove merkle trie node", err)
		return err
	}

	prefix = append(common.TransactionsHashesByHeightDBPrefix[:], hb...)
	err = GlobalMerkleTree.DB.Delete(prefix)
	if err != nil {
		logger.GetLogger().Println("cannot remove merkle trie transaction hashes", err)
		return err
	}
	return nil
}
