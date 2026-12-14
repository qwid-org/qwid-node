package stateDB

// The per-key EVM store (stage 2D design sec. 2-6). It sits BESIDE the old
// StateAccount and is not wired into the node yet.
//
// Layers, read top down: an overlay of the changes since the last persist
// point (records, slots - zero = deleted -, code, token registrations, and
// the tree nodes already recomputed for them), then the backend holding the
// state of height E per key:
//
//	ES address(20)+slot key(32)           -> 32-byte value, never zero
//	ER address(20)                        -> record (encodeRecord)
//	EC codeHash(32)                       -> code, non-empty
//	EN address(20)+NodeKeySuffix          -> storage-tree node (two Refs)
//	EA NodeKeySuffix                      -> contract-tree node (two Refs)
//	ET address(20)                        -> 0x01: registered token
//	EU height(8, BE)+chunk(4, BE)         -> undo journal (store_persist.go), with the native section
//	EM                                    -> E, evmRoot at E, floor F, contract-tree root,
//	                                         nativeRoot at E, native-tree root
//	NV type(1)+record key, NT suffix      -> the native key space (native.go)
//
// Existence rule: a record with nonce 0, zero code hash, empty storage and
// no token is the default and has no ER key and no leaf. Stored bytes are a
// function of the committed state: the tree code keeps exactly the nodes
// reachable from the root, and an EC key exists iff a record names it
// (code is set once per address: persisted code is never replaced).
//
// The Store is not safe for concurrent use; the caller serialises (in the
// node: StateMutex).

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"sort"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto"
	"github.com/qwid-org/qwid-node/logger"
)

const (
	// PersistBatchTag tags the one write of a persist point.
	PersistBatchTag = "evm-persist"
	// RewindBatchTag tags the one write of a committed rewind.
	RewindBatchTag = "evm-rewind"
)

// TokenRecord is the token registration of an address: committed through
// TokenHash. Name and Symbol are byte-exact.
type TokenRecord struct {
	RegHeight int64
	Decimals  uint8
	Name      []byte
	Symbol    []byte
}

// Record holds the consensus fields of an address besides its storage.
// Token is nil for an address that is not a registered token.
type Record struct {
	Nonce    uint64
	CodeHash common.Hash
	Token    *TokenRecord
}

// IsDefault reports whether the record, with the given storage root, is the
// default (no leaf, no stored key).
func (r Record) IsDefault(storageRoot common.Hash) bool {
	return r.Nonce == 0 && r.CodeHash == (common.Hash{}) && storageRoot == EmptyRoot && r.Token == nil
}

// recFields are the consensus fields of a record (the storage root follows
// from the slots). A *TokenRecord held here is never mutated.
type recFields struct {
	nonce    uint64
	codeHash common.Hash
	token    *TokenRecord
}

func (f recFields) isZero() bool {
	return f.nonce == 0 && f.codeHash == (common.Hash{}) && f.token == nil
}

func (f recFields) equal(g recFields) bool {
	return f.nonce == g.nonce && f.codeHash == g.codeHash && tokenEqual(f.token, g.token)
}

func tokenEqual(a, b *TokenRecord) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.RegHeight == b.RegHeight && a.Decimals == b.Decimals &&
		bytes.Equal(a.Name, b.Name) && bytes.Equal(a.Symbol, b.Symbol)
}

func copyToken(t *TokenRecord) *TokenRecord {
	if t == nil {
		return nil
	}
	c := TokenRecord{RegHeight: t.RegHeight, Decimals: t.Decimals,
		Name: append([]byte{}, t.Name...), Symbol: append([]byte{}, t.Symbol...)}
	return &c
}

// tokenHashOfRecord is the token hash of t: EmptyRoot for no token.
func tokenHashOfRecord(t *TokenRecord) common.Hash {
	if t == nil {
		return EmptyRoot
	}
	return TokenHash(t.RegHeight, t.Decimals, t.Name, t.Symbol)
}

// storeMeta is the EM record.
type storeMeta struct {
	height     int64 // E: the height the stored state is of (-1: none)
	floor      int64 // F: journal records at or below F may be gone (-1: none pruned)
	root       common.Hash
	contract   Ref // root reference of the contract tree
	nativeRoot common.Hash
	native     Ref // root reference of the native tree
}

// slotEntry is one slot in the overlay: its value in the backend (base),
// its current value, and the value the overlay's storage tree holds.
type slotEntry struct{ base, cur, tree common.Hash }

// nodeEntry is a buffered tree node: written, or deleted.
type nodeEntry struct {
	left, right Ref
	deleted     bool
}

// addrEntry is one address in the overlay (also the read cache of its
// record and slots).
type addrEntry struct {
	base        recFields // fields in the backend
	baseStorage Ref       // storage-tree root reference in the backend
	cur         recFields
	slots       map[common.Hash]*slotEntry
	storage     Ref                  // storage-tree reference with every slot at its tree value
	nodes       map[string]nodeEntry // buffered EN nodes by NodeKeySuffix
	treeFields  recFields            // the fields the contract tree holds
	treeStorage Ref                  // the storage reference the contract tree holds
}

// Store is the EVM state: overlay over a Backend at height E.
type Store struct {
	b             Backend
	meta          storeMeta
	revision      uint64 // incremented when a persist or rewind batch commits
	contract      Ref    // contract-tree reference with every record at its tree value
	contractNodes map[string]nodeEntry
	addrs         map[[common.AddressLength]byte]*addrEntry
	codes         map[common.Hash][]byte                  // code by hash: set in the overlay or read
	stale         map[[common.AddressLength]byte]struct{} // addresses whose trees may be behind the overlay
	rewind        *rewindPlan                             // set by PrepareRewind until CommitRewind or Discard
	broken        error                                   // set by a failed backend Write; wraps ErrStoreBroken
	warnedKeys    map[string]struct{}                     // malformed EU keys already reported by pruning
	native        *NativeSpace                            // the native key space (native.go); its own lock
}

// ErrStoreBroken is wrapped by every call on a store whose backend Write
// failed (in Persist or CommitRewind), together with that write's error. The
// database may be at the old point (failure before the write) or at the new
// one (failure after it) while memory is at neither for sure, and a real
// database error does not tell which: the store is never used again. Only a
// new OpenStore over the backend reads the point the database is at.
var ErrStoreBroken = errors.New("evm store: broken by a failed write, reopen it")

// breakWith marks the store broken by err and returns the sticky error.
func (s *Store) breakWith(err error) error {
	s.broken = fmt.Errorf("%w: %w", ErrStoreBroken, err)
	if s.native != nil {
		s.native.setBroken(s.broken)
	}
	return s.broken
}

// OpenStore opens the store over b, reading EM only. No EM is the empty
// state before genesis: Height() == -1, JournalFloor() == -1.
func OpenStore(b Backend) (*Store, error) {
	if b == nil {
		return nil, errors.New("evm store: no backend")
	}
	s := &Store{b: b, meta: storeMeta{height: -1, floor: -1}, native: newNativeSpace(b)}
	v, found, err := b.GetOptional(metaKey())
	if err != nil {
		return nil, fmt.Errorf("evm store: reading %x: %w", metaKey(), err)
	}
	if found {
		m, err := decodeMeta(v)
		if err != nil {
			return nil, fmt.Errorf("evm store: key %x: %w", metaKey(), err)
		}
		s.meta = m
	}
	s.native.baseRoot = s.meta.native
	s.clearOverlay()
	return s, nil
}

// NativeRootAtE is the native root EM holds: the root of the native state
// at E (EmptyRoot before the first persist point).
func (s *Store) NativeRootAtE() common.Hash { return s.meta.nativeRoot }

// Height is E, the height whose state the backend holds (-1: none), as this
// Store last knew it. After a failed Persist or CommitRewind (the store is
// broken) it reports MEMORY's value, which may be behind the database: never
// log or decide on it after a break - a new OpenStore (after a restart) reads
// the real E.
func (s *Store) Height() int64 { return s.meta.height }

// JournalFloor is F: no rewind below it (-1: nothing pruned), as this Store
// last knew it. After a failed Persist or CommitRewind (the store is broken)
// it reports MEMORY's value, which may be behind the database: never log or
// decide on it after a break - a new OpenStore (after a restart) reads the
// real F.
func (s *Store) JournalFloor() int64 { return s.meta.floor }

// Discard drops the overlay and the read cache (and a prepared rewind), EVM
// and native, and moves the native space's generation: the state is E's.
// On a broken store it returns the ErrStoreBroken error and changes
// nothing.
func (s *Store) Discard() error {
	if s.broken != nil {
		return s.broken
	}
	s.clearOverlay()
	return nil
}

// StoreStats counts what the overlay holds (tests, and a log line).
type StoreStats struct {
	Addresses     int // address entries (changed or cached)
	Slots         int // slot entries over all addresses
	StorageNodes  int // buffered storage-tree node writes
	ContractNodes int // buffered contract-tree node writes
	Codes         int // code bodies held (set in the overlay or read)
	Stale         int // addresses whose trees are behind the overlay
	// The native space: overlay entries (written, clean or not), those
	// whose value differs from the backend's, buffered NT node writes, and
	// records in the read cache (absent ones included).
	NativeEntries int
	NativeDirty   int
	NativeNodes   int
	NativeCached  int
}

// Stats reports the overlay's size, EVM and native.
func (s *Store) Stats() StoreStats {
	st := StoreStats{Addresses: len(s.addrs), ContractNodes: len(s.contractNodes), Codes: len(s.codes), Stale: len(s.stale)}
	for _, e := range s.addrs {
		st.Slots += len(e.slots)
		st.StorageNodes += len(e.nodes)
	}
	if s.native != nil {
		st.NativeEntries, st.NativeDirty, st.NativeNodes, st.NativeCached = s.native.counts()
	}
	return st
}

// DropCleanReads drops what the overlay holds only as a read cache: address
// entries without a pending change, slot entries equal to the backend and to
// their tree, code bodies no pending record change needs. It changes no read
// result, not EVMRoot and not what the next Persist writes. Callers use it
// to bound memory outside block application (RPC views).
//
// It does not touch the native space: native reads never enter its overlay
// (they go to the bounded read cache), its overlay holds only the writer
// role's writes, and an RPC view is no writer.
func (s *Store) DropCleanReads() error {
	if s.broken != nil {
		return s.broken
	}
	needCode := map[common.Hash]bool{}
	for a, e := range s.addrs {
		_, stale := s.stale[a]
		for k, se := range e.slots {
			if se.cur == se.base && se.tree == se.base {
				delete(e.slots, k)
			}
		}
		if e.cur.codeHash != e.base.codeHash {
			needCode[e.cur.codeHash] = true
		}
		if !stale && len(e.slots) == 0 && len(e.nodes) == 0 &&
			e.cur.equal(e.base) && e.storage == e.baseStorage &&
			e.treeFields.equal(e.base) && e.treeStorage == e.baseStorage {
			delete(s.addrs, a)
		}
	}
	for h := range s.codes {
		if !needCode[h] {
			delete(s.codes, h)
		}
	}
	return nil
}

// clearOverlay drops the EVM overlay and the native one (Discard, a
// prepared rewind, OpenStore).
func (s *Store) clearOverlay() {
	s.clearEVMOverlay()
	if s.native != nil {
		s.native.discard()
	}
}

// clearEVMOverlay drops the EVM overlay and a prepared rewind; the native
// space is left to its caller (Persist and CommitRewind fold it).
func (s *Store) clearEVMOverlay() {
	s.contract = s.meta.contract
	s.contractNodes = map[string]nodeEntry{}
	s.addrs = map[[common.AddressLength]byte]*addrEntry{}
	s.codes = map[common.Hash][]byte{}
	s.stale = map[[common.AddressLength]byte]struct{}{}
	s.rewind = nil
}

// ---- keys ----

func prefixed(p [2]byte, parts ...[]byte) []byte {
	n := 2
	for _, x := range parts {
		n += len(x)
	}
	k := make([]byte, 0, n)
	k = append(k, p[:]...)
	for _, x := range parts {
		k = append(k, x...)
	}
	return k
}

func slotKey(a [common.AddressLength]byte, k common.Hash) []byte {
	return prefixed(common.EVMSlotDBPrefix, a[:], k[:])
}
func recordKey(a [common.AddressLength]byte) []byte { return prefixed(common.EVMRecordDBPrefix, a[:]) }
func codeKey(h common.Hash) []byte                  { return prefixed(common.EVMCodeDBPrefix, h[:]) }
func tokenKey(a [common.AddressLength]byte) []byte {
	return prefixed(common.EVMTokenIndexDBPrefix, a[:])
}
func metaKey() []byte { return prefixed(common.EVMMetaDBPrefix) }

// tokenIndexValue is the value of every ET key.
var tokenIndexValue = []byte{1}

func storageNodeKey(a [common.AddressLength]byte, suffix string) []byte {
	return prefixed(common.EVMStorageNodeDBPrefix, a[:], []byte(suffix))
}

func contractNodeKey(suffix string) []byte {
	return prefixed(common.EVMContractNodeDBPrefix, []byte(suffix))
}

// journalKey is EU + height (8 bytes, big-endian) + chunk (4 bytes,
// big-endian).
func journalKey(h int64, chunk uint32) []byte {
	var b [12]byte
	binary.BigEndian.PutUint64(b[:8], uint64(h))
	binary.BigEndian.PutUint32(b[8:], chunk)
	return prefixed(common.EVMUndoDBPrefix, b[:])
}

// ---- value encodings (node-local; only the hashes are consensus) ----

// decoder reads a value strictly: every read is bounds-checked.
type decoder struct {
	b   []byte
	err error
}

func (d *decoder) take(n int) []byte {
	if d.err != nil {
		return nil
	}
	if n < 0 || n > len(d.b) {
		d.err = fmt.Errorf("truncated: need %d bytes, have %d", n, len(d.b))
		return nil
	}
	v := d.b[:n]
	d.b = d.b[n:]
	return v
}

func (d *decoder) u64() uint64 {
	v := d.take(8)
	if v == nil {
		return 0
	}
	return binary.LittleEndian.Uint64(v)
}

func (d *decoder) u32() uint32 {
	v := d.take(4)
	if v == nil {
		return 0
	}
	return binary.LittleEndian.Uint32(v)
}

func (d *decoder) byte1() byte {
	v := d.take(1)
	if v == nil {
		return 0
	}
	return v[0]
}

func (d *decoder) hash() common.Hash {
	var h common.Hash
	copy(h[:], d.take(common.HashLength))
	return h
}

func (d *decoder) addr() [common.AddressLength]byte {
	var a [common.AddressLength]byte
	copy(a[:], d.take(common.AddressLength))
	return a
}

func (d *decoder) bytesField() []byte {
	n := d.u64()
	if d.err == nil && n > uint64(len(d.b)) {
		d.err = fmt.Errorf("truncated: field of %d bytes, have %d", n, len(d.b))
		return nil
	}
	return append([]byte{}, d.take(int(n))...)
}

func (d *decoder) ref() Ref {
	if d.err != nil {
		return Ref{}
	}
	r, n, err := DecodeRef(d.b)
	if err != nil {
		d.err = err
		return Ref{}
	}
	d.b = d.b[n:]
	return r
}

// done reports the first error, or trailing bytes.
func (d *decoder) done() error {
	if d.err == nil && len(d.b) != 0 {
		return fmt.Errorf("%d trailing bytes", len(d.b))
	}
	return d.err
}

func appendFields(b []byte, f recFields) []byte {
	b = appendU64(b, f.nonce)
	b = append(b, f.codeHash[:]...)
	if f.token == nil {
		return append(b, 0)
	}
	b = append(b, 1)
	b = appendU64(b, uint64(f.token.RegHeight))
	b = append(b, f.token.Decimals)
	b = appendBytes(b, f.token.Name)
	return appendBytes(b, f.token.Symbol)
}

func (d *decoder) fields() recFields {
	var f recFields
	f.nonce = d.u64()
	f.codeHash = d.hash()
	switch d.byte1() {
	case 0:
	case 1:
		t := &TokenRecord{}
		t.RegHeight = int64(d.u64())
		t.Decimals = d.byte1()
		t.Name = d.bytesField()
		t.Symbol = d.bytesField()
		f.token = t
	default:
		if d.err == nil {
			d.err = errors.New("bad token flag")
		}
	}
	return f
}

// encodeRecord is the ER value: the fields (nonce u64 LE, codeHash, token
// flag and fields), then the storage-tree root reference.
func encodeRecord(f recFields, storage Ref) []byte {
	b := appendFields(make([]byte, 0, 80), f)
	return append(b, storage.Encode()...)
}

func decodeRecord(v []byte) (recFields, Ref, error) {
	d := decoder{b: v}
	f := d.fields()
	st := d.ref()
	if err := d.done(); err != nil {
		return recFields{}, Ref{}, fmt.Errorf("record: %w", err)
	}
	if f.isZero() && st.Kind == RefEmpty {
		return recFields{}, Ref{}, errors.New("record: a default record is stored")
	}
	return f, st, nil
}

func encodeNode(l, r Ref) []byte { return append(l.Encode(), r.Encode()...) }

func decodeNode(v []byte) (Ref, Ref, error) {
	d := decoder{b: v}
	l, r := d.ref(), d.ref()
	if err := d.done(); err != nil {
		return Ref{}, Ref{}, fmt.Errorf("node: %w", err)
	}
	return l, r, nil
}

// encodeMeta is the EM value: E (u64 LE), evmRoot, F (u64 LE), the
// contract-tree root reference, then (stage 3F) nativeRoot and the native
// tree's root reference.
func encodeMeta(m storeMeta) []byte {
	b := appendU64(make([]byte, 0, 160), uint64(m.height))
	b = append(b, m.root[:]...)
	b = appendU64(b, uint64(m.floor))
	b = append(b, m.contract.Encode()...)
	b = append(b, m.nativeRoot[:]...)
	return append(b, m.native.Encode()...)
}

// errMetaBefore3F: an EM value that ends after the contract-tree
// reference - written by a node before stage 3F. No migration.
var errMetaBefore3F = errors.New("the EVM/native state meta record is from before stage 3F: this database cannot be used - delete the blockchain database and resync")

func decodeMeta(v []byte) (storeMeta, error) {
	d := decoder{b: v}
	var m storeMeta
	m.height = int64(d.u64())
	m.root = d.hash()
	m.floor = int64(d.u64())
	m.contract = d.ref()
	if d.err == nil && len(d.b) == 0 {
		return storeMeta{}, errMetaBefore3F
	}
	m.nativeRoot = d.hash()
	m.native = d.ref()
	if err := d.done(); err != nil {
		return storeMeta{}, fmt.Errorf("meta: %w", err)
	}
	if m.height < 0 || m.floor < -1 || m.floor > m.height {
		return storeMeta{}, fmt.Errorf("meta: height %d, floor %d", m.height, m.floor)
	}
	if m.contract.RootHash() != m.root {
		return storeMeta{}, fmt.Errorf("meta: root %x does not match the contract-tree reference %x", m.root, m.contract.RootHash())
	}
	if m.native.RootHash() != m.nativeRoot {
		return storeMeta{}, fmt.Errorf("meta: native root %x does not match the native-tree reference %x", m.nativeRoot, m.native.RootHash())
	}
	return m, nil
}

// ---- reads ----

// entry returns the overlay entry of a, loading its record on first use.
func (s *Store) entry(a [common.AddressLength]byte) (*addrEntry, error) {
	if e, ok := s.addrs[a]; ok {
		return e, nil
	}
	key := recordKey(a)
	v, found, err := s.b.GetOptional(key)
	if err != nil {
		return nil, fmt.Errorf("evm store: reading %x: %w", key, err)
	}
	e := &addrEntry{slots: map[common.Hash]*slotEntry{}, nodes: map[string]nodeEntry{}}
	if found {
		f, st, err := decodeRecord(v)
		if err != nil {
			return nil, fmt.Errorf("evm store: key %x: %w", key, err)
		}
		e.base, e.baseStorage = f, st
	}
	e.cur, e.storage = e.base, e.baseStorage
	e.treeFields, e.treeStorage = e.base, e.baseStorage
	s.addrs[a] = e
	return e, nil
}

// slotEntry returns the overlay entry of slot k of a, reading its value on
// first use.
func (s *Store) slotEntry(a [common.AddressLength]byte, e *addrEntry, k common.Hash) (*slotEntry, error) {
	if se, ok := e.slots[k]; ok {
		return se, nil
	}
	var v common.Hash
	if e.baseStorage.Kind != RefEmpty { // an empty stored tree has no ES key
		key := slotKey(a, k)
		raw, found, err := s.b.GetOptional(key)
		if err != nil {
			return nil, fmt.Errorf("evm store: reading %x: %w", key, err)
		}
		if found {
			if len(raw) != common.HashLength || common.Hash(raw) == (common.Hash{}) {
				return nil, fmt.Errorf("evm store: key %x holds an invalid slot value of %d bytes", key, len(raw))
			}
			v = common.Hash(raw)
		}
	}
	se := &slotEntry{base: v, cur: v, tree: v}
	e.slots[k] = se
	return se, nil
}

// Slot is the value of slot key of addr (zero: absent).
func (s *Store) Slot(addr [common.AddressLength]byte, key common.Hash) (common.Hash, error) {
	if s.broken != nil {
		return common.Hash{}, s.broken
	}
	e, err := s.entry(addr)
	if err != nil {
		return common.Hash{}, err
	}
	se, err := s.slotEntry(addr, e, key)
	if err != nil {
		return common.Hash{}, err
	}
	return se.cur, nil
}

// RecordOf returns the record of addr (the default for an address without
// state). The token is a copy.
func (s *Store) RecordOf(addr [common.AddressLength]byte) (Record, error) {
	if s.broken != nil {
		return Record{}, s.broken
	}
	e, err := s.entry(addr)
	if err != nil {
		return Record{}, err
	}
	return Record{Nonce: e.cur.nonce, CodeHash: e.cur.codeHash, Token: copyToken(e.cur.token)}, nil
}

// Code is the code of addr (nil when its code hash is zero). A code hash
// named by a record whose EC key is missing is an error naming the key.
func (s *Store) Code(addr [common.AddressLength]byte) ([]byte, error) {
	if s.broken != nil {
		return nil, s.broken
	}
	e, err := s.entry(addr)
	if err != nil {
		return nil, err
	}
	h := e.cur.codeHash
	if h == (common.Hash{}) {
		return nil, nil
	}
	if c, ok := s.codes[h]; ok {
		return append([]byte{}, c...), nil
	}
	key := codeKey(h)
	c, found, err := s.b.GetOptional(key)
	if err != nil {
		return nil, fmt.Errorf("evm store: reading %x: %w", key, err)
	}
	if !found || len(c) == 0 {
		return nil, fmt.Errorf("evm store: code key %x named by the record of %x is missing", key, addr)
	}
	s.codes[h] = c
	return append([]byte{}, c...), nil
}

// HasState reports whether the record of addr is non-default (the
// existence rule): a nonce, code, a token or a non-zero slot.
func (s *Store) HasState(addr [common.AddressLength]byte) (bool, error) {
	if s.broken != nil {
		return false, s.broken
	}
	e, err := s.entry(addr)
	if err != nil {
		return false, err
	}
	if !e.cur.isZero() {
		return true, nil
	}
	for _, se := range e.slots {
		if se.cur != (common.Hash{}) {
			return true, nil
		}
	}
	if _, stale := s.stale[addr]; !stale {
		return e.storage.Kind != RefEmpty, nil
	}
	if e.baseStorage.Kind == RefEmpty {
		return false, nil
	}
	// Some stored slot the overlay has not zeroed?
	prefix := prefixed(common.EVMSlotDBPrefix, addr[:])
	var after []byte
	for {
		keys, err := s.b.KeysAfter(prefix, after, 64)
		if err != nil {
			return false, fmt.Errorf("evm store: listing %x: %w", prefix, err)
		}
		for _, k := range keys {
			if len(k) != len(prefix)+common.HashLength {
				return false, fmt.Errorf("evm store: malformed slot key %x", k)
			}
			se, ok := e.slots[common.Hash(k[len(prefix):])]
			if !ok || se.cur != (common.Hash{}) {
				return true, nil
			}
		}
		if len(keys) < 64 {
			return false, nil
		}
		after = keys[len(keys)-1]
	}
}

// Tokens returns every registered token: the ET index merged with the
// overlay. The records are copies.
func (s *Store) Tokens() (map[[common.AddressLength]byte]TokenRecord, error) {
	if s.broken != nil {
		return nil, s.broken
	}
	addrs := map[[common.AddressLength]byte]struct{}{}
	prefix := common.EVMTokenIndexDBPrefix[:]
	var after []byte
	for {
		keys, err := s.b.KeysAfter(prefix, after, 256)
		if err != nil {
			return nil, fmt.Errorf("evm store: listing %x: %w", prefix, err)
		}
		for _, k := range keys {
			if len(k) != 2+common.AddressLength {
				return nil, fmt.Errorf("evm store: malformed token index key %x", k)
			}
			v, found, err := s.b.GetOptional(k)
			if err != nil {
				return nil, fmt.Errorf("evm store: reading %x: %w", k, err)
			}
			if !found || !bytes.Equal(v, tokenIndexValue) {
				return nil, fmt.Errorf("evm store: token index key %x holds %x, want %x", k, v, tokenIndexValue)
			}
			addrs[[common.AddressLength]byte(k[2:])] = struct{}{}
		}
		if len(keys) < 256 {
			break
		}
		after = keys[len(keys)-1]
	}
	out := map[[common.AddressLength]byte]TokenRecord{}
	for a := range addrs { // read through: clean records are not cached
		if _, ok := s.addrs[a]; ok {
			continue // the overlay entry decides below
		}
		key := recordKey(a)
		v, found, err := s.b.GetOptional(key)
		if err != nil {
			return nil, fmt.Errorf("evm store: reading %x: %w", key, err)
		}
		var f recFields
		if found {
			if f, _, err = decodeRecord(v); err != nil {
				return nil, fmt.Errorf("evm store: key %x: %w", key, err)
			}
		}
		if f.token == nil {
			return nil, fmt.Errorf("evm store: token index key %x names an address without a token", tokenKey(a))
		}
		out[a] = *copyToken(f.token)
	}
	for a, e := range s.addrs {
		if _, indexed := addrs[a]; indexed && e.base.token == nil {
			return nil, fmt.Errorf("evm store: token index key %x names an address without a token", tokenKey(a))
		}
		if e.cur.token != nil {
			out[a] = *copyToken(e.cur.token)
		}
	}
	return out, nil
}

// AddrToken is one token of a page of PersistedTokensAfter.
type AddrToken struct {
	Address [common.AddressLength]byte
	Token   TokenRecord
}

// maxPersistedTokenPage bounds a page of PersistedTokensAfter.
const maxPersistedTokenPage = 256

// PersistedToken reads the token registration of a at the last persist
// point straight from b: one ER read, no Store and no lock (R4-STATE-02).
// Persist and CommitRewind write ER and ET in one batch, and both backends
// allow concurrent reads. Found exactly when the record holds a token.
func PersistedToken(b Backend, a [common.AddressLength]byte) (TokenRecord, bool, error) {
	key := recordKey(a)
	v, found, err := b.GetOptional(key)
	if err != nil {
		return TokenRecord{}, false, fmt.Errorf("evm store: reading %x: %w", key, err)
	}
	if !found {
		return TokenRecord{}, false, nil
	}
	f, _, err := decodeRecord(v)
	if err != nil {
		return TokenRecord{}, false, fmt.Errorf("evm store: key %x: %w", key, err)
	}
	if f.token == nil {
		return TokenRecord{}, false, nil
	}
	return *copyToken(f.token), true, nil
}

// PersistedTokensAfter returns up to limit (1..256) persisted tokens whose
// addresses sort after *after (from the first when nil), ascending: ET
// listings and one ER read per key. An index key whose record holds no token
// - a rewind landing between the listing and the read - is skipped, and the
// listing goes on after it until the page is full or the index ends, so a
// page shorter than limit means the end of the list: LTKN readers stop on it
// (token pagination: a short page used to end their walk early).
func PersistedTokensAfter(b Backend, after *[common.AddressLength]byte, limit int) ([]AddrToken, error) {
	if limit < 1 || limit > maxPersistedTokenPage {
		return nil, fmt.Errorf("evm store: token page of %d, want 1..%d", limit, maxPersistedTokenPage)
	}
	var from []byte
	if after != nil {
		from = tokenKey(*after)
	}
	out := make([]AddrToken, 0, limit)
	for len(out) < limit {
		want := limit - len(out)
		keys, err := b.KeysAfter(common.EVMTokenIndexDBPrefix[:], from, want)
		if err != nil {
			return nil, fmt.Errorf("evm store: listing %x: %w", common.EVMTokenIndexDBPrefix[:], err)
		}
		for _, k := range keys {
			if len(k) != 2+common.AddressLength {
				return nil, fmt.Errorf("evm store: malformed token index key %x", k)
			}
			a := [common.AddressLength]byte(k[2:])
			t, found, err := PersistedToken(b, a)
			if err != nil {
				return nil, err
			}
			if found {
				out = append(out, AddrToken{Address: a, Token: t})
			}
		}
		if len(keys) < want {
			break
		}
		from = keys[len(keys)-1]
	}
	return out, nil
}

// ---- writes (overlay only) ----

var errRewindPending = errors.New("evm store: a prepared rewind is pending (CommitRewind or Discard first)")

// mutable returns the entry of a for a write, marking it stale.
func (s *Store) mutable(a [common.AddressLength]byte) (*addrEntry, error) {
	if s.broken != nil {
		return nil, s.broken
	}
	if s.rewind != nil {
		return nil, errRewindPending
	}
	e, err := s.entry(a)
	if err != nil {
		return nil, err
	}
	s.stale[a] = struct{}{}
	return e, nil
}

// SetSlot sets slot key of addr to value; zero deletes the slot.
func (s *Store) SetSlot(addr [common.AddressLength]byte, key, value common.Hash) error {
	e, err := s.mutable(addr)
	if err != nil {
		return err
	}
	se, err := s.slotEntry(addr, e, key)
	if err != nil {
		return err
	}
	se.cur = value
	return nil
}

// SetNonce sets the EVM nonce of addr.
func (s *Store) SetNonce(addr [common.AddressLength]byte, n uint64) error {
	e, err := s.mutable(addr)
	if err != nil {
		return err
	}
	e.cur.nonce = n
	return nil
}

// codeRefusalLog writes SetCode's refusal line; a variable only so a test
// can read it.
var codeRefusalLog = func(msg string) { logger.GetLogger().Println(msg) }

// SetCode sets the code of addr; empty code is the zero code hash.
//
// An address whose PERSISTED code hash is non-zero refuses any other code,
// empty included; this keeps "an EC key exists iff a record names it"
// without reference counts. The refusal is keyed on what is persisted, so
// its answer differs between a node persisting per block and one persisting
// per sync batch (a contract created earlier in the same batch is not yet
// persisted): it is a guard against a caller bug, NEVER a block verdict.
// The caller must itself allow code removal only for an address created in
// the same transaction (EIP-6780), checked against the current state, and
// must treat this error as a local fault.
func (s *Store) SetCode(addr [common.AddressLength]byte, code []byte) error {
	if s.broken != nil {
		return s.broken
	}
	if s.rewind != nil {
		return errRewindPending
	}
	h := codeHashOfBytes(code)
	e, err := s.entry(addr)
	if err != nil {
		return err
	}
	if e.base.codeHash != (common.Hash{}) && h != e.base.codeHash {
		codeRefusalLog(fmt.Sprintf("EVM STORE: SetCode refused to replace the persisted code %x of contract %x - a caller bug (block execution never does this); it fails the block as a local storage fault",
			e.base.codeHash, addr))
		return fmt.Errorf("evm store: the persisted code %x of %x cannot be replaced", e.base.codeHash, addr)
	}
	s.stale[addr] = struct{}{}
	e.cur.codeHash = h
	if len(code) != 0 {
		if _, ok := s.codes[h]; !ok {
			s.codes[h] = append([]byte{}, code...)
		}
	}
	return nil
}

// SetToken sets the token registration of addr (a copy); nil clears it,
// which only revert paths and rewind do.
func (s *Store) SetToken(addr [common.AddressLength]byte, t *TokenRecord) error {
	e, err := s.mutable(addr)
	if err != nil {
		return err
	}
	e.cur.token = copyToken(t)
	return nil
}

// codeHashOfBytes is the code hash of code: zero for no code, else its
// Keccak-256 (what GetCodeHash returns).
func codeHashOfBytes(code []byte) common.Hash {
	if len(code) == 0 {
		return common.Hash{}
	}
	return crypto.Keccak256Hash(code)
}

// sortedAddrs returns the keys of m in byte order.
func sortedAddrs[V any](m map[[common.AddressLength]byte]V) [][common.AddressLength]byte {
	out := make([][common.AddressLength]byte, 0, len(m))
	for a := range m {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool { return bytes.Compare(out[i][:], out[j][:]) < 0 })
	return out
}
