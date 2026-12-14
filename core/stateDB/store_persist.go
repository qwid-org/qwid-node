package stateDB

// Persist points (design sec. 5): one atomic write carrying every changed
// key of the state, the undo journal record of the point, EM and the
// caller's extra keys (the SC marker).
//
// The journal record holds VALUES ONLY (owner's decision O6): the previous
// persist height and the evmRoot there; per changed slot the address, the
// slot key and the OLD value (zero: was absent); per address whose
// consensus fields changed the OLD fields (nonce, code hash, token; all
// zero = "default"); the code hashes whose EC key this point created. No
// tree node, no ET, no EM byte: all follow from the values. Encoding
// (node-local), u64/u32 little-endian:
//
//	record  = u64(len(body)) || body, cut into chunks of journalChunkBytes
//	          stored at EU+height(8, BE)+chunk(4, BE), chunks 0..n-1
//	body    = u64(prevHeight) || prevRoot(32)
//	          || u32(nSlots)   || nSlots   x (address(20) || key(32) || old(32))
//	          || u32(nRecords) || nRecords x (address(20) || 0            (default fields)
//	                                                     | 1 || fields)   (fields as in ER)
//	          || u32(nCreated) || nCreated x codeHash(32)
//	          || native                                     (native_journal.go)
//
// The native section (stage 3F) holds the native root at prevHeight and the
// old value of every native record the point changed.

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"github.com/qwid-org/qwid-node/logger"
	"io"
	"sort"

	"github.com/qwid-org/qwid-node/common"
)

// JournalPrunePerPersist bounds the journal records one persist point
// deletes (retention, design sec. 5): a backlog - the first persist after a
// long sync batch or idle time - drains over the following persists.
const JournalPrunePerPersist = 64

// journalChunkBytes bounds one EU value.
const journalChunkBytes = 1 << 20

// journalHeaderBytes is the length prefix plus prevHeight and prevRoot.
const journalHeaderBytes = 8 + 8 + common.HashLength

type journalSlot struct {
	addr     [common.AddressLength]byte
	key, old common.Hash
}

type journalRec struct {
	addr [common.AddressLength]byte
	old  recFields
}

// journalRecord is the undo record of one persist point.
type journalRecord struct {
	prevHeight     int64
	prevRoot       common.Hash
	slots          []journalSlot
	records        []journalRec
	created        []common.Hash
	prevNativeRoot common.Hash
	native         []nativeUndo
}

// encodeJournal returns the whole record: u64(len(body)) || body.
func encodeJournal(j journalRecord) []byte {
	body := make([]byte, 0, 8+common.HashLength+12+len(j.slots)*(common.AddressLength+2*common.HashLength)+len(j.records)*64+len(j.created)*32)
	body = appendU64(body, uint64(j.prevHeight))
	body = append(body, j.prevRoot[:]...)
	body = appendU32(body, uint32(len(j.slots)))
	for _, e := range j.slots {
		body = append(body, e.addr[:]...)
		body = append(body, e.key[:]...)
		body = append(body, e.old[:]...)
	}
	body = appendU32(body, uint32(len(j.records)))
	for _, e := range j.records {
		body = append(body, e.addr[:]...)
		if e.old.isZero() {
			body = append(body, 0)
			continue
		}
		body = append(body, 1)
		body = appendFields(body, e.old)
	}
	body = appendU32(body, uint32(len(j.created)))
	for _, h := range j.created {
		body = append(body, h[:]...)
	}
	body = appendNativeSection(body, j.prevNativeRoot, j.native)
	return append(appendU64(make([]byte, 0, 8+len(body)), uint64(len(body))), body...)
}

func appendU32(b []byte, v uint32) []byte {
	return append(b, byte(v), byte(v>>8), byte(v>>16), byte(v>>24))
}

// splitJournal cuts an encoded record into chunks of at most
// journalChunkBytes.
func splitJournal(rec []byte) [][]byte {
	var out [][]byte
	for len(rec) > journalChunkBytes {
		out = append(out, rec[:journalChunkBytes])
		rec = rec[journalChunkBytes:]
	}
	return append(out, rec)
}

// decodeJournal decodes a whole record (the chunks joined).
func decodeJournal(rec []byte) (journalRecord, error) {
	d := decoder{b: rec}
	n := d.u64()
	if d.err == nil && n != uint64(len(d.b)) {
		return journalRecord{}, fmt.Errorf("journal: body of %d bytes declared, %d present", n, len(d.b))
	}
	var j journalRecord
	j.prevHeight = int64(d.u64())
	j.prevRoot = d.hash()
	count := func(entryBytes int) int {
		c := d.u32()
		if d.err == nil && uint64(c)*uint64(entryBytes) > uint64(len(d.b)) {
			d.err = fmt.Errorf("journal: %d entries cannot fit in %d bytes", c, len(d.b))
			return 0
		}
		return int(c)
	}
	ns := count(common.AddressLength + 2*common.HashLength)
	for i := 0; i < ns && d.err == nil; i++ {
		e := journalSlot{addr: d.addr(), key: d.hash(), old: d.hash()}
		if i > 0 && d.err == nil {
			p := j.slots[i-1]
			if c := bytes.Compare(p.addr[:], e.addr[:]); c > 0 || c == 0 && bytes.Compare(p.key[:], e.key[:]) >= 0 {
				d.err = errors.New("journal: slot entries not strictly ascending")
			}
		}
		j.slots = append(j.slots, e)
	}
	nr := count(common.AddressLength + 1)
	for i := 0; i < nr && d.err == nil; i++ {
		e := journalRec{addr: d.addr()}
		switch d.byte1() {
		case 0:
		case 1:
			e.old = d.fields()
			if d.err == nil && e.old.isZero() {
				d.err = errors.New("journal: default fields encoded in full")
			}
		default:
			if d.err == nil {
				d.err = errors.New("journal: bad record kind")
			}
		}
		if i > 0 && d.err == nil && bytes.Compare(j.records[i-1].addr[:], e.addr[:]) >= 0 {
			d.err = errors.New("journal: record entries not strictly ascending")
		}
		j.records = append(j.records, e)
	}
	nc := count(common.HashLength)
	seen := map[common.Hash]bool{}
	for i := 0; i < nc && d.err == nil; i++ {
		h := d.hash()
		if d.err == nil && (seen[h] || h == (common.Hash{})) {
			d.err = errors.New("journal: created code hash repeated or zero")
		}
		seen[h] = true
		j.created = append(j.created, h)
	}
	if d.err == nil {
		j.prevNativeRoot, j.native = d.nativeSection()
	}
	if err := d.done(); err != nil {
		return journalRecord{}, fmt.Errorf("journal: %w", err)
	}
	return j, nil
}

// journalChunkKeys lists the chunk keys of the record at h, checking that
// they are exactly chunks 0..n-1, n >= 1.
func (s *Store) journalChunkKeys(h int64) ([][]byte, error) {
	prefix := journalKey(h, 0)[:2+8]
	var keys [][]byte
	var after []byte
	for {
		page, err := s.b.KeysAfter(prefix, after, 64)
		if err != nil {
			return nil, fmt.Errorf("evm store: listing %x: %w", prefix, err)
		}
		keys = append(keys, page...)
		if len(page) < 64 {
			break
		}
		after = page[len(page)-1]
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("%w: the journal record of height %d is missing", ErrRewindRefused, h)
	}
	for i, k := range keys {
		if !bytes.Equal(k, journalKey(h, uint32(i))) {
			return nil, fmt.Errorf("%w: the journal record of height %d has a stray or missing chunk at %x", ErrRewindRefused, h, k)
		}
	}
	return keys, nil
}

// errJournalChunkVanished: a chunk the listing returned was then not found -
// the database changed under the read (beside a running node) or failed.
// The node's rewind refuses it like any missing record; the offline checker
// counts it as a read failure, not as corruption.
var errJournalChunkVanished = errors.New("journal chunk listed, then not found")

// readJournal reads and decodes the record at h; it also returns its
// number of chunks. A missing or undecodable record wraps ErrRewindRefused;
// a backend failure is returned as it is.
func (s *Store) readJournal(h int64) (journalRecord, int, error) {
	keys, err := s.journalChunkKeys(h)
	if err != nil {
		return journalRecord{}, 0, err
	}
	var rec []byte
	for i, k := range keys {
		v, found, err := s.b.GetOptional(k)
		if err != nil {
			return journalRecord{}, 0, fmt.Errorf("evm store: reading %x: %w", k, err)
		}
		if !found {
			return journalRecord{}, 0, fmt.Errorf("%w: %w: journal chunk %x", ErrRewindRefused, errJournalChunkVanished, k)
		}
		// Canonical split: every chunk but the last is full, the last is
		// not empty.
		if last := i == len(keys)-1; (!last && len(v) != journalChunkBytes) || (last && (len(v) == 0 || len(v) > journalChunkBytes)) {
			return journalRecord{}, 0, fmt.Errorf("%w: journal chunk %x holds %d bytes, not a canonical split", ErrRewindRefused, k, len(v))
		}
		rec = append(rec, v...)
	}
	j, err := decodeJournal(rec)
	if err != nil {
		return journalRecord{}, 0, fmt.Errorf("%w: key %x (height %d): %v", ErrRewindRefused, keys[0], h, err)
	}
	return j, len(keys), nil
}

// readJournalHeader reads the previous height and root named by the record
// at h from its first chunk only.
func (s *Store) readJournalHeader(h int64) (int64, common.Hash, error) {
	key := journalKey(h, 0)
	v, found, err := s.b.GetOptional(key)
	if err != nil {
		return 0, common.Hash{}, fmt.Errorf("evm store: reading %x: %w", key, err)
	}
	if !found {
		return 0, common.Hash{}, fmt.Errorf("%w: the journal record of height %d is missing", ErrRewindRefused, h)
	}
	if len(v) < journalHeaderBytes {
		return 0, common.Hash{}, fmt.Errorf("%w: the journal record of height %d has no header", ErrRewindRefused, h)
	}
	d := decoder{b: v}
	d.u64()
	prev := int64(d.u64())
	return prev, d.hash(), nil
}

// stateDelta is every backend change of the overlay against E, with the
// values a journal record needs.
type stateDelta struct {
	puts     []KV
	deletes  [][]byte
	slots    []journalSlot
	records  []journalRec
	newCodes []common.Hash // code hashes changed records name now (non-zero, distinct)
}

// collectChanges lists the overlay's changes in a fixed order (addresses,
// slot keys and node keys sorted), so the journal bytes are a function of
// the state before and after. EVMRoot must have run: the trees are current.
func (s *Store) collectChanges() stateDelta {
	var d stateDelta
	seenCode := map[common.Hash]bool{}
	for _, a := range sortedAddrs(s.addrs) {
		e := s.addrs[a]
		keys := make([]common.Hash, 0, len(e.slots))
		for k, se := range e.slots {
			if se.cur != se.base {
				keys = append(keys, k)
			}
		}
		sort.Slice(keys, func(i, j int) bool { return bytes.Compare(keys[i][:], keys[j][:]) < 0 })
		for _, k := range keys {
			se := e.slots[k]
			d.slots = append(d.slots, journalSlot{addr: a, key: k, old: se.base})
			if se.cur == (common.Hash{}) {
				d.deletes = append(d.deletes, slotKey(a, k))
			} else {
				d.puts = append(d.puts, KV{Key: slotKey(a, k), Value: append([]byte{}, se.cur[:]...)})
			}
		}
		for _, suffix := range sortedNodeKeys(e.nodes) {
			n := e.nodes[suffix]
			if n.deleted {
				d.deletes = append(d.deletes, storageNodeKey(a, suffix))
			} else {
				d.puts = append(d.puts, KV{Key: storageNodeKey(a, suffix), Value: encodeNode(n.left, n.right)})
			}
		}
		fieldsChanged := !e.cur.equal(e.base)
		if fieldsChanged || e.storage != e.baseStorage {
			if e.cur.isZero() && e.storage.Kind == RefEmpty {
				d.deletes = append(d.deletes, recordKey(a))
			} else {
				d.puts = append(d.puts, KV{Key: recordKey(a), Value: encodeRecord(e.cur, e.storage)})
			}
		}
		if fieldsChanged {
			d.records = append(d.records, journalRec{addr: a, old: e.base})
		}
		switch {
		case e.cur.token != nil && e.base.token == nil:
			d.puts = append(d.puts, KV{Key: tokenKey(a), Value: append([]byte{}, tokenIndexValue...)})
		case e.cur.token == nil && e.base.token != nil:
			d.deletes = append(d.deletes, tokenKey(a))
		}
		if h := e.cur.codeHash; h != e.base.codeHash && h != (common.Hash{}) && !seenCode[h] {
			seenCode[h] = true
			d.newCodes = append(d.newCodes, h)
		}
	}
	for _, suffix := range sortedNodeKeys(s.contractNodes) {
		n := s.contractNodes[suffix]
		if n.deleted {
			d.deletes = append(d.deletes, contractNodeKey(suffix))
		} else {
			d.puts = append(d.puts, KV{Key: contractNodeKey(suffix), Value: encodeNode(n.left, n.right)})
		}
	}
	return d
}

func sortedNodeKeys(m map[string]nodeEntry) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Persist makes height a persist point: ONE Write(PersistBatchTag) with the
// changed ES/ER/ET/EN/EA keys, the new EC keys, the changed NV keys (both
// classes) and NT nodes, the journal record EU+height (the 2D body and the
// native section), the deletion of the journal records retention lets go
// (prunableJournal), EM with the new floor and both roots, extraDeletes,
// and LAST extraPuts (the caller's SC marker is the batch's last key); then
// it clears the EVM overlay and folds the native one into its read cache. A
// record is written even when nothing changed. An error before the Write
// (roots, reads) changes nothing. An error from the Write breaks the store
// (ErrStoreBroken on every later call): the database is at E or at height,
// and only a new OpenStore finds out which; the caller treats it as fatal.
func (s *Store) Persist(height int64, extraPuts []KV, extraDeletes [][]byte) error {
	if s.broken != nil {
		return s.broken
	}
	if s.rewind != nil {
		return errRewindPending
	}
	if height <= s.meta.height || height < 0 {
		return fmt.Errorf("evm store: persist at %d, stored state is at %d", height, s.meta.height)
	}
	root, err := s.EVMRoot()
	if err != nil {
		return fmt.Errorf("evm store: persist at %d: %w", height, err)
	}
	nativeRoot, err := s.NativeRoot()
	if err != nil {
		return fmt.Errorf("persist at %d: %w", height, err)
	}
	nd, err := s.native.collectChanges()
	if err != nil {
		return fmt.Errorf("persist at %d: %w", height, err)
	}
	if nd.root.RootHash() != nativeRoot {
		return fmt.Errorf("native store: persist at %d: the native tree moved after its root was computed (a second writer)", height)
	}
	d := s.collectChanges()
	j := journalRecord{prevHeight: s.meta.height, prevRoot: s.meta.root, slots: d.slots, records: d.records,
		prevNativeRoot: s.meta.nativeRoot, native: nd.undo}
	for _, h := range d.newCodes {
		key := codeKey(h)
		_, found, err := s.b.GetOptional(key)
		if err != nil {
			return fmt.Errorf("evm store: persist at %d: reading %x: %w", height, key, err)
		}
		if found {
			continue
		}
		code, ok := s.codes[h]
		if !ok || len(code) == 0 {
			return fmt.Errorf("evm store: persist at %d: no code for hash %x", height, h)
		}
		d.puts = append(d.puts, KV{Key: key, Value: code})
		j.created = append(j.created, h)
	}
	pruned, floor, err := s.prunableJournal(height)
	if err != nil {
		return fmt.Errorf("evm store: persist at %d: %w", height, err)
	}
	d.puts = append(d.puts, nd.puts...)
	d.deletes = append(d.deletes, nd.deletes...)
	d.deletes = append(d.deletes, pruned...)
	meta := storeMeta{height: height, floor: floor, root: root, contract: s.contract, nativeRoot: nativeRoot, native: nd.root}
	d.puts = append(d.puts, KV{Key: metaKey(), Value: encodeMeta(meta)})
	for i, c := range splitJournal(encodeJournal(j)) {
		d.puts = append(d.puts, KV{Key: journalKey(height, uint32(i)), Value: c})
	}
	d.deletes = append(d.deletes, extraDeletes...)
	d.puts = append(d.puts, extraPuts...)
	if err := s.b.Write(PersistBatchTag, d.puts, d.deletes); err != nil {
		return s.breakWith(fmt.Errorf("persist at %d: %w", height, err))
	}
	s.meta = meta
	s.revision++
	s.clearEVMOverlay()
	if err := s.native.fold(nd); err != nil {
		return s.breakWith(fmt.Errorf("persist at %d: %w", height, err))
	}
	return nil
}

// journalWarning logs a WARNING about the journal (a malformed EU key met
// while pruning); a variable for tests.
var journalWarning = func(msg string) { logger.GetLogger().Println(msg) }

// prunableJournal lists the journal keys the persist point at height
// deletes (retention, design sec. 5): the records at or below
// height - common.SnapshotRetentionBlocks, oldest first (EU keys are
// big-endian), at most JournalPrunePerPersist records, every chunk of each.
// It returns them with the new floor F: the highest deleted height, or the
// old F when nothing goes. The chain stays whole from E down to F: records
// leave in chain order, so the lowest kept record names F as its previous
// height. A rewind target inside the window keeps every record above it.
//
// F never moves down: the listing starts above the old F, so a stray key at
// or below it is neither deleted nor counted. A key that is not height+chunk
// is not a journal record: it is skipped (the chain does not run through
// it, so skipping keeps the chain whole), left for the offline checker and
// reported once per key with a WARNING. Reads only.
func (s *Store) prunableJournal(height int64) ([][]byte, int64, error) {
	oldFloor := s.meta.floor
	floor := oldFloor
	threshold := height - common.SnapshotRetentionBlocks
	if threshold <= floor {
		return nil, floor, nil
	}
	prefix := common.EVMUndoDBPrefix[:]
	var keys [][]byte
	var after []byte
	if oldFloor >= 0 {
		after = journalKey(oldFloor, ^uint32(0))
	}
	records := 0
	for {
		page, err := s.b.KeysAfter(prefix, after, 256)
		if err != nil {
			return nil, floor, fmt.Errorf("listing %x: %w", prefix, err)
		}
		for _, k := range page {
			if len(k) != 2+12 {
				s.warnMalformedJournalKey(k)
				continue
			}
			h := int64(binary.BigEndian.Uint64(k[2:10]))
			if h <= oldFloor {
				continue
			}
			if h > threshold || h > s.meta.height {
				return keys, floor, nil
			}
			if records == 0 || h != floor { // the first chunk of a record
				if records == JournalPrunePerPersist {
					return keys, floor, nil
				}
				records++
				floor = h
			}
			keys = append(keys, k)
		}
		if len(page) < 256 {
			return keys, floor, nil
		}
		after = page[len(page)-1]
	}
}

// warnMalformedJournalKey logs, once per key and store, that pruning met a
// key under EU that is not a journal key.
func (s *Store) warnMalformedJournalKey(k []byte) {
	if s.warnedKeys == nil {
		s.warnedKeys = map[string]struct{}{}
	}
	if _, done := s.warnedKeys[string(k)]; done {
		return
	}
	s.warnedKeys[string(k)] = struct{}{}
	journalWarning(fmt.Sprintf("WARNING: EVM undo journal: key %x is not a journal key (height+chunk); retention skips it. "+
		"Stop the node and run `go run ./cmd/checkState` to check the EVM store", k))
}

// WriteChanges writes the overlay's changes against E, one line each, in
// a fixed order (addresses, then slot keys, sorted) for the state dump: a
// slot line per slot whose value differs from the stored one, a record line
// per address whose fields or storage root changed, with the stored key,
// old and new values. It brings the trees up to date first (EVMRoot) and
// writes nothing to the backend.
func (s *Store) WriteChanges(w io.Writer) error {
	if _, err := s.EVMRoot(); err != nil {
		return err
	}
	fields := func(f recFields, st Ref) string {
		tok := "none"
		if f.token != nil {
			tok = fmt.Sprintf("%d/%d/%x/%x", f.token.RegHeight, f.token.Decimals, f.token.Name, f.token.Symbol)
		}
		return fmt.Sprintf("nonce %d code %x storage %x token %s", f.nonce, f.codeHash[:], st.RootHash().Bytes(), tok)
	}
	for _, a := range sortedAddrs(s.addrs) {
		e := s.addrs[a]
		keys := make([]common.Hash, 0, len(e.slots))
		for k, se := range e.slots {
			if se.cur != se.base {
				keys = append(keys, k)
			}
		}
		sort.Slice(keys, func(i, j int) bool { return bytes.Compare(keys[i][:], keys[j][:]) < 0 })
		for _, k := range keys {
			se := e.slots[k]
			if _, err := fmt.Fprintf(w, "slot %x %x -> %x\n", slotKey(a, k), se.base[:], se.cur[:]); err != nil {
				return err
			}
		}
		if !e.cur.equal(e.base) || e.storage != e.baseStorage {
			if _, err := fmt.Fprintf(w, "record %x %s -> %s\n", recordKey(a), fields(e.base, e.baseStorage), fields(e.cur, e.storage)); err != nil {
				return err
			}
		}
	}
	return nil
}
