package stateDB

// The EVM root of the store (design sec. 2 and 4): the storage tree of every
// stale address is brought up to its slots, the records of changed addresses
// are rehashed, the contract tree is updated, and the root is cached until
// the next write. Both trees run through UpdateTree over NodeStore adapters
// that buffer node writes in the overlay.

import (
	"fmt"

	"github.com/qwid-org/qwid-node/common"
)

// overlayNodes is a NodeStore buffering writes in nodes over the backend
// keys built by key. It meets the three points of the NodeStore contract:
// reads see every buffered put and delete; a buffered delete shadows the
// backend; the caller drops nodes whenever UpdateTree fails.
type overlayNodes struct {
	b     Backend
	nodes map[string]nodeEntry
	key   func(suffix string) []byte
	space string // names the store in errors; "" is "evm store"
}

func (o overlayNodes) label() string {
	if o.space == "" {
		return "evm store"
	}
	return o.space
}

func (o overlayNodes) GetNode(depth uint16, path common.Hash) (Ref, Ref, bool, error) {
	suffix := string(NodeKeySuffix(depth, path))
	if n, ok := o.nodes[suffix]; ok {
		if n.deleted {
			return Ref{}, Ref{}, false, nil
		}
		return n.left, n.right, true, nil
	}
	key := o.key(suffix)
	v, found, err := o.b.GetOptional(key)
	if err != nil {
		return Ref{}, Ref{}, false, fmt.Errorf("%s: reading %x: %w", o.label(), key, err)
	}
	if !found {
		return Ref{}, Ref{}, false, nil
	}
	l, r, err := decodeNode(v)
	if err != nil {
		return Ref{}, Ref{}, false, fmt.Errorf("%s: key %x: %w", o.label(), key, err)
	}
	return l, r, true, nil
}

func (o overlayNodes) PutNode(depth uint16, path common.Hash, left, right Ref) {
	o.nodes[string(NodeKeySuffix(depth, path))] = nodeEntry{left: left, right: right}
}

func (o overlayNodes) DeleteNode(depth uint16, path common.Hash) {
	o.nodes[string(NodeKeySuffix(depth, path))] = nodeEntry{deleted: true}
}

func (s *Store) storageNodes(a [common.AddressLength]byte, e *addrEntry) overlayNodes {
	return overlayNodes{b: s.b, nodes: e.nodes, key: func(suffix string) []byte { return storageNodeKey(a, suffix) }}
}

func (s *Store) contractNodeStore() overlayNodes {
	return overlayNodes{b: s.b, nodes: s.contractNodes, key: contractNodeKey}
}

// EVMRoot is the root of the contract tree over the current state. It is
// cached: with nothing written since the last call it costs nothing, and a
// slot written back to the value its tree holds costs no hash. An error
// leaves the store usable: the failed tree's node buffer is dropped and its
// state returns to the backend's, to be recomputed on the next call.
func (s *Store) EVMRoot() (common.Hash, error) {
	if s.broken != nil {
		return common.Hash{}, s.broken
	}
	if len(s.stale) == 0 {
		return s.contract.RootHash(), nil
	}
	addrs := sortedAddrs(s.stale)
	for _, a := range addrs {
		if err := s.updateStorageTree(a, s.addrs[a]); err != nil {
			return common.Hash{}, err
		}
	}
	var changes []Change
	var changed [][common.AddressLength]byte
	for _, a := range addrs {
		e := s.addrs[a]
		if e.cur.equal(e.treeFields) && e.storage == e.treeStorage {
			continue
		}
		var v common.Hash // zero: the record is default, no leaf
		if !(e.cur.isZero() && e.storage.Kind == RefEmpty) {
			v = RecordHash(e.cur.nonce, e.cur.codeHash, e.storage.RootHash(), tokenHashOfRecord(e.cur.token))
		}
		changes = append(changes, Change{Path: PathOf(a[:]), Value: v})
		changed = append(changed, a)
	}
	if len(changes) > 0 {
		ref, err := UpdateTree(ContractTreeTags, s.contractNodeStore(), s.contract, changes)
		if err != nil {
			s.resetContractTree()
			return common.Hash{}, fmt.Errorf("evm store: contract tree: %w", err)
		}
		s.contract = ref
		for _, a := range changed {
			e := s.addrs[a]
			e.treeFields, e.treeStorage = e.cur, e.storage
		}
	}
	s.stale = map[[common.AddressLength]byte]struct{}{}
	return s.contract.RootHash(), nil
}

// updateStorageTree brings the storage tree of a up to its slots.
func (s *Store) updateStorageTree(a [common.AddressLength]byte, e *addrEntry) error {
	var changes []Change
	var keys []common.Hash
	for k, se := range e.slots {
		if se.cur != se.tree {
			changes = append(changes, Change{Path: PathOf(k[:]), Value: se.cur})
			keys = append(keys, k)
		}
	}
	if len(changes) == 0 {
		return nil
	}
	ref, err := UpdateTree(StorageTreeTags, s.storageNodes(a, e), e.storage, changes)
	if err != nil {
		// Drop the whole node buffer of this tree: the failed call may have
		// written part of its nodes, and earlier calls built on them.
		e.nodes = map[string]nodeEntry{}
		e.storage = e.baseStorage
		for _, se := range e.slots {
			se.tree = se.base
		}
		return fmt.Errorf("evm store: storage tree of %x: %w", a, err)
	}
	e.storage = ref
	for _, k := range keys {
		se := e.slots[k]
		se.tree = se.cur
	}
	return nil
}

// resetContractTree drops the contract tree's node buffer and returns it to
// the backend's state; every overlay address becomes stale.
func (s *Store) resetContractTree() {
	s.contractNodes = map[string]nodeEntry{}
	s.contract = s.meta.contract
	for a, e := range s.addrs {
		e.treeFields, e.treeStorage = e.base, e.baseStorage
		s.stale[a] = struct{}{}
	}
}
