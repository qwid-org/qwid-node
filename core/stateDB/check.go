package stateDB

// The offline checker of the EVM store (design sec. 7, test T10). The node
// trusts the tree nodes it reads (UpdateTree re-hashes nothing on the hot
// path) and start-up reads EM and the journal headers only, so this is the
// ONLY detector of a corrupted key of the store. It shares nothing with the
// incremental tree code: every storage root and the contract root are
// recomputed by the naive reference (ReferenceRoot) from the values, and
// every stored node is re-hashed on a walk from its root.
//
// What is checked, against the stored bytes:
//   - EM decodes; without EM no other E* key exists (a store never written);
//   - per address, streamed in address order over ER, ES, EN and ET: the
//     record decodes and is not the default; ES values are 32 non-zero
//     bytes; the storage tree held by EN, walked from the record's
//     reference, re-hashes node by node, is canonical (no stored node with
//     fewer than two leaves below it), holds a leaf for exactly the ES keys
//     with their values, and every EN key of the address is reached; the
//     naive root of the ES values equals the record's storage root; ET
//     exists iff the record registers a token, with the value 0x01;
//   - the contract tree (EA, from EM's reference) the same way, its leaves
//     the record hashes of the stored records; its naive root equals EM's;
//   - EC: a key exists iff a record names its hash, holds non-empty code
//     whose Keccak-256 is the key;
//   - the journal chain: from E down to the floor F every record exists, is
//     canonical (chunks, order), links strictly downwards and ends exactly
//     at F; no EU key lies outside the chain; the codes a record says it
//     created are named by a record; and - when the current state has no
//     error - the records are undone one by one in memory, each time
//     recomputing the naive roots of the touched storage trees and of the
//     contract tree, which must equal the root the record names for its
//     previous height.
//   - the native space (stage 3F Task 2; the record contents are judged by
//     package account's checker, Task 26): every NV key names a type other
//     than 0x00 and holds a non-empty value; the native tree held by NT,
//     walked from EM's reference, re-hashes node by node, is canonical,
//     holds a leaf for exactly the committed NV records (types 0x01..0x3F)
//     with their leaf values, and every NT key is reached; the naive root
//     of the committed records equals EM's nativeRoot; the journal replay
//     also undoes each record's native section and checks the native root
//     it names. Local records (0x40..0xFF) are listed, not judged. NW keys
//     belong to package blocks and are not read.
//
// One corruption gives one error: an error is attributed to one key (the
// corrupted one, as far as a single fault can be located: a node whose own
// reference to a child no longer matches is blamed, not every ancestor),
// and a key is reported once. A failed read or listing of the backend is
// not a finding: the check stops and reports itself incomplete
// (CheckResult.ReadErrors).
//
// Memory: per address, its slots (path, key, value: ~100 B each) and the set
// of its reached node keys while it is checked; overall, the contract
// leaves (path, record hash, address: ~100 B per address with EVM state),
// the code hashes named by records (~60 B each), the heights of the
// journal chain, and during the undo replay the undo values of the records
// undone so far (bounded by the journal's size) plus the slot values of the
// touched addresses, kept across records up to replayCacheSlots (~150 MB)
// and re-listed per record past it. Cost: the replay recomputes the whole
// contract tree once per journal record that changed anything - O(records x
// contracts); CheckOptions skips the replay or limits it to the newest
// records.

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"slices"
	"sort"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto"
)

// checkMaxErrors bounds the errors CheckStore collects; the last one says
// that more were cut.
const checkMaxErrors = 1000

// checkPageKeys is the page size of the key listings.
const checkPageKeys = 256

// CheckOptions bound the journal replay, the one part of the check whose
// cost grows with the journal times the state. The zero value is the full
// check.
type CheckOptions struct {
	// NewNativeChecker supplies the protocol-specific native record checks.
	NewNativeChecker func(height int64, registered func([common.AddressLength]byte) bool) NativeChecker
	// SkipJournalReplay: check the journal chain's structure only (every
	// record from E to F present, canonical, linked, no stray key) without
	// undoing the records.
	SkipJournalReplay bool
	// JournalDepth > 0: undo only the newest JournalDepth records.
	JournalDepth int
}

// CheckResult is the outcome of CheckStoreWith.
type CheckResult struct {
	// Findings: corruption found, one error per corrupted key, naming it.
	Findings []error
	// ReadErrors: the backend failed a read or a listing (or a listed key
	// vanished, as beside a running node). The check stopped there: it is
	// INCOMPLETE, and these are not findings about the store.
	ReadErrors []error
	// JournalReplay says what the replay did: "full", "newest N records",
	// "skipped", why it did not run, or "incomplete: ..." after a read
	// failure (ReadErrors not empty).
	JournalReplay string
}

// CheckStore is the full check (CheckStoreWith with the zero options): the
// findings, then the read errors (each starting "could not read"). No
// error: the store is sound.
func CheckStore(b Backend) []error {
	r := CheckStoreWith(b, CheckOptions{})
	return append(r.Findings, r.ReadErrors...)
}

// CheckStoreWith checks every key of the EVM store over b against the rules
// of the layout and the committed roots (see the file comment). It only
// reads b.
func CheckStoreWith(b Backend, opts CheckOptions) CheckResult {
	c := &checker{b: b, opts: opts, blamed: map[string]bool{},
		contractVals: map[common.Hash]common.Hash{}, contractAddr: map[common.Hash][common.AddressLength]byte{},
		codeNamed: map[common.Hash][common.AddressLength]byte{}, badPaths: map[common.Hash]bool{}, nativeVals: map[common.Hash]common.Hash{},
		replayMode: "not run: no journal (the store was never written or EM is unreadable)"}
	c.run()
	if c.aborted {
		// Whatever mode the replay was in, it did not finish.
		c.replayMode = "incomplete: the check stopped at a read failure"
	}
	return CheckResult{Findings: c.errs, ReadErrors: c.io, JournalReplay: c.replayMode}
}

type checker struct {
	tokens map[[common.AddressLength]byte]bool
	typed  NativeChecker
	b      Backend
	opts   CheckOptions
	errs   []error
	io     []error // read failures: the check stopped (aborted)
	// aborted: a read failed; nothing more is checked.
	aborted    bool
	replayMode string
	blamed     map[string]bool
	full       bool
	// faults counts every fault found, also those blamed on a key already
	// reported: a check whose result follows from the ones before it runs
	// only when they found nothing.
	faults int

	meta storeMeta
	// nativeVals: native-tree path -> leaf value of every committed NV
	// record with a valid value (the journal replay changes it).
	nativeVals map[common.Hash]common.Hash
	// nativeCur: the naive native root of nativeVals (the replay's height).
	nativeCur common.Hash
	// contractVals: contract-tree path -> record hash of every stored,
	// decodable record; contractAddr: path -> its address.
	contractVals map[common.Hash]common.Hash
	contractAddr map[common.Hash][common.AddressLength]byte
	// badPaths: contract paths of addresses whose record is missing or
	// does not decode (already reported; their leaves are not judged).
	badPaths   map[common.Hash]bool
	badRecords int
	codeNamed  map[common.Hash][common.AddressLength]byte // code hash -> first address naming it
}

// report records one error, blamed on id (once per id), naming key.
func (c *checker) report(id string, key []byte, format string, args ...any) {
	if c.aborted {
		return
	}
	c.faults++
	if c.full || c.blamed[id] {
		return
	}
	c.blamed[id] = true
	if len(c.errs) == checkMaxErrors-1 {
		c.errs = append(c.errs, fmt.Errorf("more than %d errors: the rest are not listed", checkMaxErrors-1))
		c.full = true
		return
	}
	c.errs = append(c.errs, fmt.Errorf("key %x: %s", key, fmt.Sprintf(format, args...)))
}

// ioFail records a failed read of key (or listing under it) and stops the
// check: a backend failure is never a finding.
func (c *checker) ioFail(key []byte, format string, args ...any) {
	if c.aborted {
		return
	}
	c.aborted = true
	c.io = append(c.io, fmt.Errorf("could not read %x: %s", key, fmt.Sprintf(format, args...)))
}

// stopped: nothing more is checked (a read failed, or too many errors).
func (c *checker) stopped() bool { return c.aborted || c.full }

// blame reports an error attributed to key itself.
func (c *checker) blame(key []byte, format string, args ...any) {
	c.report(string(key), key, format, args...)
}

func (c *checker) run() {
	v, found, err := c.b.GetOptional(metaKey())
	if err != nil {
		c.ioFail(metaKey(), "%v", err)
		return
	}
	if !found {
		c.checkNeverWritten()
		return
	}
	m, err := decodeMeta(v)
	if err != nil {
		c.blame(metaKey(), "%v", err)
		return
	}
	c.meta = m
	if keys, err := c.b.KeysAfter(metaKey(), metaKey(), 1); err != nil {
		c.ioFail(metaKey(), "listing: %v", err)
		return
	} else if len(keys) > 0 {
		c.blame(keys[0], "stray key under the EM prefix")
	}
	if !c.addressPass() || c.stopped() {
		return
	}
	c.codePass()
	if c.stopped() {
		return
	}
	c.contractPass()
	if c.stopped() {
		return
	}
	if c.opts.NewNativeChecker != nil {
		c.typed = c.opts.NewNativeChecker(m.height, func(a [common.AddressLength]byte) bool { return c.tokens[a] })
	}
	c.nativePass()
	if c.stopped() {
		return
	}
	c.journalPass()
}

// storePrefixes are the prefixes of the store besides EM (EVM and native).
var storePrefixes = [][2]byte{
	common.EVMSlotDBPrefix, common.EVMRecordDBPrefix, common.EVMCodeDBPrefix, common.EVMStorageNodeDBPrefix,
	common.EVMContractNodeDBPrefix, common.EVMTokenIndexDBPrefix, common.EVMUndoDBPrefix,
	common.NativeValueDBPrefix, common.NativeNodeDBPrefix,
}

// checkNeverWritten: without EM the store was never written, so no key of
// it may exist.
func (c *checker) checkNeverWritten() {
	prefixes := storePrefixes
	if c.opts.NewNativeChecker != nil {
		prefixes = append(slices.Clone(prefixes), common.NativeViewDBPrefix, common.StateCommitDBPrefix)
	}
	for _, p := range prefixes {
		keys, err := c.b.KeysAfter(p[:], nil, 1)
		if err != nil {
			c.ioFail(p[:], "listing: %v", err)
			return
		}
		if len(keys) > 0 {
			c.blame(metaKey(), "missing, but the database holds keys of the state store (first: %x)", keys[0])
			return
		}
	}
}

// ---- key listings ----

// keyCursor streams the keys under prefix, a page at a time.
type keyCursor struct {
	b      Backend
	prefix []byte
	page   [][]byte
	i      int
	after  []byte
	end    bool
	err    error
}

func newCursor(b Backend, p [2]byte) *keyCursor {
	return &keyCursor{b: b, prefix: append([]byte{}, p[:]...)}
}

// head is the current key (nil at the end or on a listing error).
func (k *keyCursor) head() []byte {
	for k.i >= len(k.page) && !k.end && k.err == nil {
		keys, err := k.b.KeysAfter(k.prefix, k.after, checkPageKeys)
		if err != nil {
			k.err = err
			return nil
		}
		k.page, k.i = keys, 0
		if len(keys) < checkPageKeys {
			k.end = true
		}
		if len(keys) > 0 {
			k.after = keys[len(keys)-1]
		}
	}
	if k.i < len(k.page) {
		return k.page[k.i]
	}
	return nil
}

func (k *keyCursor) next() { k.i++ }

// validNodeSuffix reports whether s is a NodeKeySuffix of an inner node:
// depth 0..255, ceil(depth/8) path bytes, the bits past depth zero.
func validNodeSuffix(s []byte) bool {
	if len(s) < 2 {
		return false
	}
	d := int(binary.BigEndian.Uint16(s))
	if d >= treePathBits || len(s) != 2+(d+7)/8 {
		return false
	}
	if rem := d % 8; rem != 0 && s[len(s)-1]&(byte(0xFF)>>uint(rem)) != 0 {
		return false
	}
	return true
}

// readFailed records a failed read of a key a listing returned: an error,
// or the key gone (a node writing beside the read-only open).
func (c *checker) readFailed(key []byte, found bool, err error) {
	if err != nil {
		c.ioFail(key, "%v", err)
		return
	}
	if !found {
		c.ioFail(key, "listed, then not found (is a node writing to this database?)")
	}
}

// ---- per address ----

// addressPass checks every address with an ER, ES, EN or ET key, one
// address at a time in address order. False when a listing failed.
func (c *checker) addressPass() bool {
	cur := map[[2]byte]*keyCursor{}
	order := [][2]byte{common.EVMRecordDBPrefix, common.EVMSlotDBPrefix, common.EVMStorageNodeDBPrefix, common.EVMTokenIndexDBPrefix}
	for _, p := range order {
		cur[p] = newCursor(c.b, p)
	}
	for !c.stopped() {
		var next *[common.AddressLength]byte
		for _, p := range order {
			k := cur[p]
			for h := k.head(); h != nil && len(h) < (2+common.AddressLength); h = k.head() {
				c.blame(h, "malformed key (no address)")
				k.next()
			}
			if k.err != nil {
				c.ioFail(k.prefix, "listing: %v", k.err)
				return false
			}
			if h := k.head(); h != nil {
				a := [common.AddressLength]byte(h[2:(2 + common.AddressLength)])
				if next == nil || bytes.Compare(a[:], next[:]) < 0 {
					next = &a
				}
			}
		}
		if next == nil {
			return true
		}
		if !c.checkAddress(*next, cur) {
			return false
		}
	}
	return true
}

// checkSlot is one ES key of the address being checked.
type checkSlot struct {
	key   []byte
	value common.Hash
}

// checkAddress consumes and checks every key of a from the cursors.
func (c *checker) checkAddress(a [common.AddressLength]byte, cur map[[2]byte]*keyCursor) bool {
	recKey := recordKey(a)
	path := PathOf(a[:])
	of := func(p [2]byte) []byte { return prefixed(p, a[:]) }

	// ER
	var rec []byte
	k := cur[common.EVMRecordDBPrefix]
	for h := k.head(); h != nil && bytes.HasPrefix(h, of(common.EVMRecordDBPrefix)); h = k.head() {
		if len(h) != (2 + common.AddressLength) {
			c.blame(h, "malformed record key")
		} else {
			v, found, err := c.b.GetOptional(h)
			if err != nil || !found {
				c.readFailed(h, found, err)
				return false
			}
			rec = v
		}
		k.next()
	}
	// ES: slot values by tree path; invalid values are reported and left out.
	slots := map[common.Hash]checkSlot{}
	k = cur[common.EVMSlotDBPrefix]
	for h := k.head(); h != nil && bytes.HasPrefix(h, of(common.EVMSlotDBPrefix)); h = k.head() {
		k.next()
		if len(h) != (2+common.AddressLength)+common.HashLength {
			c.blame(h, "malformed slot key")
			continue
		}
		v, found, err := c.b.GetOptional(h)
		if err != nil || !found {
			c.readFailed(h, found, err)
			return false
		}
		p := PathOf(h[(2 + common.AddressLength):])
		if len(v) != common.HashLength || common.Hash(v) == (common.Hash{}) {
			c.blame(h, "holds an invalid slot value (%d bytes, zero or not 32)", len(v))
			slots[p] = checkSlot{key: h} // known, not judged in the tree
			continue
		}
		slots[p] = checkSlot{key: h, value: common.Hash(v)}
	}
	// EN: the stored node suffixes.
	nodes := map[string][]byte{}
	k = cur[common.EVMStorageNodeDBPrefix]
	for h := k.head(); h != nil && bytes.HasPrefix(h, of(common.EVMStorageNodeDBPrefix)); h = k.head() {
		k.next()
		if !validNodeSuffix(h[(2 + common.AddressLength):]) {
			c.blame(h, "malformed storage-tree node key")
			continue
		}
		nodes[string(h[(2+common.AddressLength):])] = h
	}
	// ET
	tokenIndexed := false
	k = cur[common.EVMTokenIndexDBPrefix]
	for h := k.head(); h != nil && bytes.HasPrefix(h, of(common.EVMTokenIndexDBPrefix)); h = k.head() {
		k.next()
		if len(h) != (2 + common.AddressLength) {
			c.blame(h, "malformed token index key")
			continue
		}
		v, found, err := c.b.GetOptional(h)
		if err != nil || !found {
			c.readFailed(h, found, err)
			return false
		}
		if !bytes.Equal(v, tokenIndexValue) {
			c.blame(h, "holds %x, want %x", v, tokenIndexValue)
		}
		tokenIndexed = true
	}
	for _, p := range [][2]byte{common.EVMRecordDBPrefix, common.EVMSlotDBPrefix, common.EVMStorageNodeDBPrefix, common.EVMTokenIndexDBPrefix} {
		if cur[p].err != nil {
			c.ioFail(cur[p].prefix, "listing: %v", cur[p].err)
			return false
		}
	}

	if rec == nil {
		c.badPaths[path] = true
		c.badRecords++
		c.blame(recKey, "missing: the address has %d ES keys, %d EN keys, token index %v", len(slots), len(nodes), tokenIndexed)
		return true
	}
	f, st, err := decodeRecord(rec)
	if err != nil {
		c.badPaths[path] = true
		c.badRecords++
		c.blame(recKey, "%v", err)
		return true
	}
	switch tk := tokenKey(a); {
	case f.token != nil && !tokenIndexed:
		c.blame(tk, "missing: the record of %x registers a token", a)
	case f.token == nil && tokenIndexed:
		c.blame(tk, "the record of %x registers no token", a)
	}
	if f.token != nil && c.opts.NewNativeChecker != nil {
		if c.tokens == nil {
			c.tokens = map[[common.AddressLength]byte]bool{}
		}
		c.tokens[a] = true
	}
	if f.codeHash != (common.Hash{}) {
		if _, ok := c.codeNamed[f.codeHash]; !ok {
			c.codeNamed[f.codeHash] = a
		}
	}

	// The storage tree.
	before := c.faults
	w := &treeWalk{c: c, tags: StorageTreeTags, what: "ES",
		nodeKey: func(s []byte) []byte { return storageNodeKey(a, string(s)) },
		value: func(p common.Hash) (common.Hash, []byte, bool) {
			s, ok := slots[p]
			if !ok || s.value == (common.Hash{}) { // absent, or invalid (reported)
				return common.Hash{}, nil, false
			}
			return s.value, s.key, true
		},
		known: func(p common.Hash) bool { _, ok := slots[p]; return ok },
	}
	w.walkRoot(st, recKey)
	w.unreached(func(yield func(common.Hash, []byte)) {
		for p, s := range slots {
			yield(p, s.key)
		}
	})
	w.orphans(nodes)
	if c.faults == before {
		vals := make(map[common.Hash]common.Hash, len(slots))
		for p, s := range slots {
			vals[p] = s.value
		}
		if r := ReferenceRoot(StorageTreeTags, vals); r != st.RootHash() {
			c.blame(recKey, "names storage root %x, the ES keys give %x", st.RootHash(), r)
		}
	}
	c.contractVals[path] = RecordHash(f.nonce, f.codeHash, st.RootHash(), tokenHashOfRecord(f.token))
	c.contractAddr[path] = a
	return true
}

// ---- tree walk ----

// treeWalk checks one stored tree against the values its leaves must hold.
type treeWalk struct {
	c       *checker
	tags    TreeTags
	what    string                                        // the value prefix, for messages
	nodeKey func(suffix []byte) []byte                    // the stored key of a node
	value   func(common.Hash) (common.Hash, []byte, bool) // the value at a path and its key
	known   func(common.Hash) bool                        // a path whose value key exists (judged or not)
	reached map[string]bool                               // node suffixes reached
	leaves  map[common.Hash]bool                          // leaf paths reached
	// unmatched: leaves whose path has no value key.
	unmatched []unmatchedLeaf
}

type unmatchedLeaf struct {
	path   common.Hash
	holder []byte
}

// childResult is what a holder learns about one of its references.
type childResult struct {
	ok      bool // the reference's hash matches the subtree it names
	blamed  bool // the subtree already blamed one of its keys
	leafBad bool // a leaf reference whose value gives another hash
	key     []byte
	got     common.Hash // the hash the subtree's stored content gives
	want    common.Hash // the hash the reference names
	valKey  []byte      // for a leaf: the value's key
}

// walkRoot walks the tree whose root reference ref is held by holder (the
// record or EM).
func (w *treeWalk) walkRoot(ref Ref, holder []byte) {
	w.reached, w.leaves = map[string]bool{}, map[common.Hash]bool{}
	r := w.child(ref, 0, common.Hash{}, 0, holder, true)
	if r.ok || r.blamed {
		return
	}
	if r.leafBad {
		w.c.blame(holder, "its root leaf for path %x names hash %x, the value of %x gives %x", ref.Path, r.want, r.valKey, r.got)
		return
	}
	w.c.blame(holder, "names root %x, the stored tree (%x) hashes to %x", r.want, r.key, r.got)
}

// child checks the reference ref found at side `side` of the node at
// (d-1, at) - or at the root (d = 0, root set).
func (w *treeWalk) child(ref Ref, d int, at common.Hash, side byte, holder []byte, root bool) childResult {
	switch ref.Kind {
	case RefEmpty:
		return childResult{ok: true}
	case RefLeaf:
		if !root && !underPosition(ref.Path, at, d-1, side) {
			w.c.blame(holder, "holds leaf %x that is not under its position (depth %d)", ref.Path, d-1)
			return childResult{ok: true, blamed: true}
		}
		if w.leaves[ref.Path] {
			w.c.blame(holder, "holds leaf %x a second time", ref.Path)
			return childResult{ok: true, blamed: true}
		}
		w.leaves[ref.Path] = true
		v, vk, ok := w.value(ref.Path)
		if !ok {
			if !w.known(ref.Path) {
				w.unmatched = append(w.unmatched, unmatchedLeaf{path: ref.Path, holder: holder})
			}
			return childResult{ok: true}
		}
		got := LeafHash(w.tags, ref.Path, v)
		return childResult{ok: got == ref.Hash, leafBad: got != ref.Hash, got: got, want: ref.Hash, valKey: vk}
	case RefInner:
		if !root {
			at = withBit(at, d-1, side)
		}
		return w.node(d, at, ref.Hash, holder)
	default:
		w.c.blame(holder, "holds a reference of unknown kind %d", ref.Kind)
		return childResult{ok: true, blamed: true}
	}
}

// node checks the inner node at (d, at) whose reference names want.
func (w *treeWalk) node(d int, at common.Hash, want common.Hash, holder []byte) childResult {
	suffix := NodeKeySuffix(uint16(d), at)
	key := w.nodeKey(suffix)
	if d >= treePathBits {
		w.c.blame(holder, "holds an inner reference at depth %d", d)
		return childResult{ok: true, blamed: true}
	}
	v, found, err := w.c.b.GetOptional(key)
	if err != nil {
		w.c.ioFail(key, "%v", err)
		return childResult{ok: true, blamed: true}
	}
	if !found {
		w.c.blame(key, "missing: %x names an inner node %x there", holder, want)
		return childResult{ok: true, blamed: true}
	}
	w.reached[string(suffix)] = true
	l, r, err := decodeNode(v)
	if err != nil {
		w.c.blame(key, "%v", err)
		return childResult{ok: true, blamed: true}
	}
	if (l.Kind == RefEmpty && r.Kind != RefInner) || (r.Kind == RefEmpty && l.Kind != RefInner) {
		w.c.blame(key, "not canonical: a node with fewer than two leaves below it is stored")
		return childResult{ok: true, blamed: true}
	}
	lr := w.child(l, d+1, at, 0, key, false)
	rr := w.child(r, d+1, at, 1, key, false)
	got := InnerHash(w.tags, l.RootHash(), r.RootHash())
	res := childResult{ok: got == want, got: got, want: want, key: key}
	bad := []childResult{}
	for _, x := range []childResult{lr, rr} {
		if !x.ok && !x.blamed {
			bad = append(bad, x)
		}
	}
	if !res.ok && len(bad) > 0 {
		// This node no longer matches its holder AND holds a reference that
		// does not match its child: the node itself is corrupted.
		w.c.blame(key, "corrupted: it hashes to %x where %x names %x, and holds a reference %x that its child does not match (%x)",
			got, holder, want, bad[0].want, bad[0].got)
		res.blamed = true
		return res
	}
	for _, x := range bad {
		if x.leafBad {
			w.c.report(string(x.valKey), x.valKey, "its value gives leaf hash %x, the %s node %x holds %x", x.got, w.what, key, x.want)
		} else {
			w.c.blame(x.key, "corrupted: it hashes to %x, its parent %x names %x", x.got, key, x.want)
		}
	}
	return res
}

// unreached reports the values no leaf reached; a single unmatched leaf
// and a single unreached value are one fault (a leaf path rewritten).
func (w *treeWalk) unreached(all func(func(common.Hash, []byte))) {
	var missed []unmatchedLeaf
	all(func(p common.Hash, k []byte) {
		if !w.leaves[p] {
			missed = append(missed, unmatchedLeaf{path: p, holder: k})
		}
	})
	sort.Slice(missed, func(i, j int) bool { return bytes.Compare(missed[i].holder, missed[j].holder) < 0 })
	if len(w.unmatched) == 1 && len(missed) == 1 {
		u, m := w.unmatched[0], missed[0]
		w.c.blame(u.holder, "holds a leaf for path %x that no %s key has, while %x (path %x) has no leaf", u.path, w.what, m.holder, m.path)
		return
	}
	for _, u := range w.unmatched {
		w.c.report(string(u.holder)+string(u.path[:]), u.holder, "holds a leaf for path %x, but no %s key has that path (missing)", u.path, w.what)
	}
	for _, m := range missed {
		if w.c.badPaths[m.path] {
			continue
		}
		w.c.blame(m.holder, "is not in its tree (no leaf for path %x)", m.path)
	}
}

// orphans reports the stored node keys the walk did not reach.
func (w *treeWalk) orphans(stored map[string][]byte) {
	keys := make([]string, 0, len(stored))
	for s := range stored {
		if !w.reached[s] {
			keys = append(keys, s)
		}
	}
	sort.Strings(keys)
	for _, s := range keys {
		w.c.blame(stored[s], "orphan: not reachable from its root")
	}
}

// underPosition reports whether path lies at side `side` of the node at
// (d, at): its first d bits are at's and its bit d is side.
func underPosition(path, at common.Hash, d int, side byte) bool {
	for i := 0; i < d; i++ {
		if PathBit(path, i) != PathBit(at, i) {
			return false
		}
	}
	return PathBit(path, d) == side
}

// withBit is p with bit i set to v.
func withBit(p common.Hash, i int, v byte) common.Hash {
	mask := byte(1) << (7 - uint(i%8))
	if v == 0 {
		p[i/8] &^= mask
	} else {
		p[i/8] |= mask
	}
	return p
}

// ---- codes ----

func (c *checker) codePass() {
	seen := map[common.Hash]bool{}
	k := newCursor(c.b, common.EVMCodeDBPrefix)
	for h := k.head(); h != nil && !c.stopped(); h = k.head() {
		k.next()
		if len(h) != 2+common.HashLength {
			c.blame(h, "malformed code key")
			continue
		}
		hash := common.Hash(h[2:])
		v, found, err := c.b.GetOptional(h)
		if err != nil || !found {
			c.readFailed(h, found, err)
			return
		}
		seen[hash] = true
		_, named := c.codeNamed[hash]
		switch {
		case len(v) == 0:
			c.blame(h, "holds empty code")
		case crypto.Keccak256Hash(v) != hash:
			c.blame(h, "holds code whose Keccak-256 is %x", crypto.Keccak256Hash(v))
		case !named && c.badRecords == 0: // a broken record may have named it
			c.blame(h, "no record names this code")
		}
	}
	if k.err != nil {
		c.ioFail(k.prefix, "listing: %v", k.err)
		return
	}
	hashes := make([]common.Hash, 0, len(c.codeNamed))
	for h := range c.codeNamed {
		if !seen[h] {
			hashes = append(hashes, h)
		}
	}
	sort.Slice(hashes, func(i, j int) bool { return bytes.Compare(hashes[i][:], hashes[j][:]) < 0 })
	for _, h := range hashes {
		a := c.codeNamed[h]
		c.blame(codeKey(h), "missing: the record of %x names this code", a)
	}
}

// ---- the contract tree ----

func (c *checker) contractPass() {
	nodes := map[string][]byte{}
	k := newCursor(c.b, common.EVMContractNodeDBPrefix)
	for h := k.head(); h != nil && !c.stopped(); h = k.head() {
		k.next()
		if !validNodeSuffix(h[2:]) {
			c.blame(h, "malformed contract-tree node key")
			continue
		}
		nodes[string(h[2:])] = h
	}
	if k.err != nil {
		c.ioFail(k.prefix, "listing: %v", k.err)
		return
	}
	before := c.faults
	w := &treeWalk{c: c, tags: ContractTreeTags, what: "ER",
		nodeKey: func(s []byte) []byte { return contractNodeKey(string(s)) },
		value: func(p common.Hash) (common.Hash, []byte, bool) {
			v, ok := c.contractVals[p]
			if !ok {
				return common.Hash{}, nil, false
			}
			return v, recordKey(c.contractAddr[p]), true
		},
		known: func(p common.Hash) bool { _, ok := c.contractVals[p]; return ok || c.badPaths[p] },
	}
	w.walkRoot(c.meta.contract, metaKey())
	w.unreached(func(yield func(common.Hash, []byte)) {
		for p, a := range c.contractAddr {
			yield(p, recordKey(a))
		}
	})
	w.orphans(nodes)
	if c.faults == before && c.badRecords == 0 { // a broken record's leaf is not judged
		if r := ReferenceRoot(ContractTreeTags, c.contractVals); r != c.meta.root {
			c.blame(metaKey(), "names evmRoot %x, the stored records give %x", c.meta.root, r)
		}
	}
}

// ---- the native space ----

// nativePass checks the NV records' keys and values and the native tree
// (see the file comment).
func (c *checker) nativePass() {
	type nativeVal struct {
		key  []byte
		leaf common.Hash // zero: invalid value (reported, not judged)
	}
	vals := map[common.Hash]nativeVal{}
	before := c.faults
	k := newCursor(c.b, common.NativeValueDBPrefix)
	for h := k.head(); h != nil && !c.stopped(); h = k.head() {
		k.next()
		if len(h) < 3 || h[2] == 0 {
			c.blame(h, "malformed native record key (no type, or type 0x00)")
			continue
		}
		v, found, err := c.b.GetOptional(h)
		if err != nil || !found {
			c.readFailed(h, found, err)
			return
		}
		typ, key := h[2], h[3:]
		if c.typed != nil {
			if err := c.typed.CheckRecord(typ, key, v); err != nil {
				c.blame(h, "%v", err)
				return
			}
		}
		if len(v) == 0 {
			c.blame(h, "holds an empty native record value")
			if committedType(typ) {
				vals[NativePath(typ, key)] = nativeVal{key: h}
			}
			continue
		}
		if committedType(typ) {
			vals[NativePath(typ, key)] = nativeVal{key: h, leaf: NativeLeafValue(typ, v)}
		}
	}
	if k.err != nil {
		c.ioFail(k.prefix, "listing: %v", k.err)
		return
	}
	if c.typed != nil && c.faults == before {
		if err := c.typed.Finish(); err != nil {
			if keyed, ok := err.(interface {
				RecordKey() []byte
				Unwrap() error
			}); ok {
				c.blame(keyed.RecordKey(), "%v", keyed.Unwrap())
			} else {
				c.blame(metaKey(), "%v", err)
			}
			return
		}
		c.checkHeightKeys()
		if c.stopped() || c.faults != before {
			return
		}
	}
	nodes := map[string][]byte{}
	k = newCursor(c.b, common.NativeNodeDBPrefix)
	for h := k.head(); h != nil && !c.stopped(); h = k.head() {
		k.next()
		if !validNodeSuffix(h[2:]) {
			c.blame(h, "malformed native-tree node key")
			continue
		}
		nodes[string(h[2:])] = h
	}
	if k.err != nil {
		c.ioFail(k.prefix, "listing: %v", k.err)
		return
	}
	w := &treeWalk{c: c, tags: NativeTreeTags, what: "NV",
		nodeKey: func(s []byte) []byte { return nativeNodeKey(string(s)) },
		value: func(p common.Hash) (common.Hash, []byte, bool) {
			v, ok := vals[p]
			if !ok || v.leaf == (common.Hash{}) {
				return common.Hash{}, nil, false
			}
			return v.leaf, v.key, true
		},
		known: func(p common.Hash) bool { _, ok := vals[p]; return ok },
	}
	w.walkRoot(c.meta.native, metaKey())
	// A broken node can hide an entire subtree, so reachability below it is unknown.
	if c.stopped() || c.faults != before {
		return
	}
	w.unreached(func(yield func(common.Hash, []byte)) {
		for p, v := range vals {
			yield(p, v.key)
		}
	})
	w.orphans(nodes)
	for p, v := range vals {
		if v.leaf != (common.Hash{}) {
			c.nativeVals[p] = v.leaf
		}
	}
	if c.faults == before {
		c.nativeCur = ReferenceRoot(NativeTreeTags, c.nativeVals)
		if c.nativeCur != c.meta.nativeRoot {
			c.blame(metaKey(), "names nativeRoot %x, the NV records give %x", c.meta.nativeRoot, c.nativeCur)
		}
	}
}

// undoNative applies the native section of j to the replay's native values
// and returns the naive native root of the state reached.
func (c *checker) undoNative(j *journalRecord) common.Hash {
	for _, it := range j.native {
		if !committedType(it.typ) {
			continue
		}
		p := NativePath(it.typ, it.key)
		if it.old == nil {
			delete(c.nativeVals, p)
		} else {
			c.nativeVals[p] = NativeLeafValue(it.typ, it.old)
		}
	}
	c.nativeCur = ReferenceRoot(NativeTreeTags, c.nativeVals)
	return c.nativeCur
}

// ---- the journal ----

// journalPass walks the chain from E down to F and, unless the options or
// a fault found before say otherwise, undoes each record in memory and
// checks the root it names.
func (c *checker) journalPass() {
	replay := true
	switch {
	case c.opts.SkipJournalReplay:
		replay, c.replayMode = false, "skipped (structure only)"
	case c.faults > 0:
		replay, c.replayMode = false, "not run: the current state has findings"
	case c.opts.JournalDepth > 0:
		c.replayMode = fmt.Sprintf("newest %d records", c.opts.JournalDepth)
	default:
		c.replayMode = "full"
	}
	s := &Store{b: c.b, meta: c.meta} // readJournal reads the backend only
	chain := map[int64]int{}          // height -> chunks
	brokenAt := int64(-2)             // heights at or below are not known to the chain
	rp := &replayState{c: c, addrs: map[[common.AddressLength]byte]*replayAddr{}, root: c.meta.root}
	replayed := 0
	for h := c.meta.height; h > c.meta.floor && !c.stopped(); {
		key := journalKey(h, 0)
		j, chunks, err := s.readJournal(h)
		if err != nil {
			// A backend failure, or a chunk listed and then not found:
			// a read failure, not a finding.
			if !errors.Is(err, ErrRewindRefused) || errors.Is(err, errJournalChunkVanished) {
				c.ioFail(key, "journal record of height %d: %v", h, err)
				return
			}
			c.blame(key, "journal record of height %d (on the chain from E = %d): %v", h, c.meta.height, err)
			brokenAt = h
			break
		}
		chain[h] = chunks
		if j.prevHeight >= h || j.prevHeight < c.meta.floor {
			c.blame(key, "the record of %d names previous height %d (the floor is %d)", h, j.prevHeight, c.meta.floor)
			brokenAt = h
			break
		}
		for _, ch := range j.created {
			if _, ok := c.codeNamed[ch]; !ok && c.badRecords == 0 { // a broken record may name it
				c.blame(key, "the record of %d says it created code %x, which no record names", h, ch)
			}
		}
		if replay && c.opts.JournalDepth > 0 && replayed == c.opts.JournalDepth {
			replay = false
		}
		if replay {
			replayed++
			got, err := rp.undo(&j)
			switch {
			case err != nil:
				c.ioFail(key, "undoing the record of %d: %v", h, err)
				return
			case got != j.prevRoot:
				c.blame(key, "the record of %d names evmRoot %x for height %d, undoing it gives %x", h, j.prevRoot, j.prevHeight, got)
				replay = false
				c.replayMode += fmt.Sprintf(" (stopped at the mismatch at %d)", h)
			}
			if replay && len(j.native) > 0 {
				if got := c.undoNative(&j); got != j.prevNativeRoot {
					c.blame(key, "the record of %d names nativeRoot %x for height %d, undoing it gives %x", h, j.prevNativeRoot, j.prevHeight, got)
					replay = false
					c.replayMode += fmt.Sprintf(" (stopped at the mismatch at %d)", h)
				}
			} else if replay && j.prevNativeRoot != c.nativeCur {
				c.blame(key, "the record of %d changes no native record but names nativeRoot %x for height %d, the state there gives %x",
					h, j.prevNativeRoot, j.prevHeight, c.nativeCur)
				replay = false
				c.replayMode += fmt.Sprintf(" (stopped at the mismatch at %d)", h)
			}
		}
		h = j.prevHeight
	}
	if c.stopped() {
		return
	}
	k := newCursor(c.b, common.EVMUndoDBPrefix)
	for key := k.head(); key != nil && !c.stopped(); key = k.head() {
		k.next()
		if len(key) != 2+12 {
			c.blame(key, "malformed journal key")
			continue
		}
		h := int64(binary.BigEndian.Uint64(key[2:10]))
		chunk := int(binary.BigEndian.Uint32(key[10:]))
		if n, ok := chain[h]; ok && chunk < n {
			continue
		}
		if h <= brokenAt {
			continue // below a break: not known either way
		}
		c.blame(key, "stray: not part of the journal chain from E = %d down to F = %d", c.meta.height, c.meta.floor)
	}
	if k.err != nil {
		c.ioFail(k.prefix, "listing: %v", k.err)
	}
}

// replayAddr is an address the replay has touched: its fields, storage root
// and slot values at the height reached, the slot values as overrides of
// the stored (E) ones.
type replayAddr struct {
	fields      recFields
	storageRoot common.Hash
	overrides   map[common.Hash]common.Hash
	// vals: the address's slot values (by path) at the height reached, kept
	// across records while the replay's cache has room (nil: not loaded;
	// uncached: over the cap, re-listed from ES at every change).
	vals     map[common.Hash]common.Hash
	uncached bool
}

// replayCacheSlots caps the slot values the replay keeps across records
// (~150 B each); past it an address's slots are re-listed per record.
var replayCacheSlots = 1 << 20

// replayState undoes journal records in memory over the stored state.
type replayState struct {
	c      *checker
	addrs  map[[common.AddressLength]byte]*replayAddr
	root   common.Hash // evmRoot at the height reached
	cached int         // slot values held in replayAddr.vals
}

func (r *replayState) addr(a [common.AddressLength]byte) (*replayAddr, error) {
	if ra, ok := r.addrs[a]; ok {
		return ra, nil
	}
	ra := &replayAddr{storageRoot: EmptyRoot, overrides: map[common.Hash]common.Hash{}}
	v, found, err := r.c.b.GetOptional(recordKey(a))
	if err != nil {
		return nil, fmt.Errorf("reading %x: %w", recordKey(a), err)
	}
	if found {
		f, st, err := decodeRecord(v)
		if err != nil {
			return nil, fmt.Errorf("key %x: %w", recordKey(a), err)
		}
		ra.fields, ra.storageRoot = f, st.RootHash()
	}
	r.addrs[a] = ra
	return ra, nil
}

// undo applies j's old values and returns the evmRoot of the state reached,
// computed naively.
func (r *replayState) undo(j *journalRecord) (common.Hash, error) {
	touched := map[[common.AddressLength]byte]bool{}
	storage := map[[common.AddressLength]byte]bool{}
	for _, e := range j.slots {
		ra, err := r.addr(e.addr)
		if err != nil {
			return common.Hash{}, err
		}
		ra.overrides[e.key] = e.old
		if ra.vals != nil {
			ra.vals[PathOf(e.key[:])] = e.old // zero: ReferenceRoot leaves it out
		}
		touched[e.addr], storage[e.addr] = true, true
	}
	for _, e := range j.records {
		ra, err := r.addr(e.addr)
		if err != nil {
			return common.Hash{}, err
		}
		ra.fields = e.old
		touched[e.addr] = true
	}
	if len(touched) == 0 {
		return r.root, nil
	}
	for a := range storage {
		root, err := r.storageRoot(a, r.addrs[a])
		if err != nil {
			return common.Hash{}, err
		}
		r.addrs[a].storageRoot = root
	}
	for a := range touched {
		ra, p := r.addrs[a], PathOf(a[:])
		if ra.fields.isZero() && ra.storageRoot == EmptyRoot {
			delete(r.c.contractVals, p)
			continue
		}
		r.c.contractVals[p] = RecordHash(ra.fields.nonce, ra.fields.codeHash, ra.storageRoot, tokenHashOfRecord(ra.fields.token))
	}
	r.root = ReferenceRoot(ContractTreeTags, r.c.contractVals)
	return r.root, nil
}

// storageRoot is the naive storage root of a: its stored slots with the
// overrides (zero: absent). The values are listed from ES once and kept
// while the cache has room.
func (r *replayState) storageRoot(a [common.AddressLength]byte, ra *replayAddr) (common.Hash, error) {
	if ra.vals != nil {
		return ReferenceRoot(StorageTreeTags, ra.vals), nil
	}
	vals := map[common.Hash]common.Hash{}
	prefix := prefixed(common.EVMSlotDBPrefix, a[:])
	var after []byte
	for {
		keys, err := r.c.b.KeysAfter(prefix, after, checkPageKeys)
		if err != nil {
			return common.Hash{}, fmt.Errorf("listing %x: %w", prefix, err)
		}
		for _, k := range keys {
			v, found, err := r.c.b.GetOptional(k)
			if err != nil || !found {
				return common.Hash{}, fmt.Errorf("reading %x (found %v): %v", k, found, err)
			}
			vals[PathOf(k[len(prefix):])] = common.Hash(v)
		}
		if len(keys) < checkPageKeys {
			break
		}
		after = keys[len(keys)-1]
	}
	for k, v := range ra.overrides {
		vals[PathOf(k[:])] = v // zero: ReferenceRoot leaves it out
	}
	if !ra.uncached && r.cached+len(vals) <= replayCacheSlots {
		ra.vals = vals
		r.cached += len(vals)
	} else {
		ra.uncached = true
	}
	return ReferenceRoot(StorageTreeTags, vals), nil
}
