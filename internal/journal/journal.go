// Package journal keeps a JSON state file current at the cost of one small
// record per change: the state file (the snapshot) plus an append-only log of
// the changes since it, <snapshot>.journal. A change is appended and fsynced
// before Append returns, so a caller that records before it acts keeps doing
// so; the snapshot is rewritten (a fold) only when the log reaches the
// snapshot's size (at least 1 MiB), and when the caller folds at start and
// stop - so the snapshot is the whole state whenever its process is stopped,
// and the hand edits made then are read at the next start.
//
// Record: len(4, BE) ‖ crc32c(len)(4) ‖ crc32c(len ‖ payload)(4) ‖ payload,
// the payload a kind byte and its data: 'B' the SHA-256 of the snapshot the
// log extends (the first record), 'C' a change, 'M' the SHA-256 of a snapshot
// a fold is about to write. A fold appends its marker, replaces the snapshot
// (temp, fsync, rename, directory sync) and removes the log; the next change
// starts a new one. At open the snapshot's hash names where replay starts:
// after the base or after the last marker equal to it; a snapshot equal to
// neither is a hand edit, accepted only while the log holds no change.
//
// Open takes an exclusive flock on <snapshot>.journal.lock and the process
// keeps it until it exits: a second process opening the same snapshot is
// refused (ErrLocked) - two writers would damage the log.
package journal

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"log"
	"math"
	"os"
	"path/filepath"
	"sync"
	"syscall"
)

// ErrNotDurable: the change is in the log, but the log was created and its
// directory could not be synced, so a power cut may still lose it. The change
// is kept; a caller withholds any act on it. The sync is retried at the next
// append.
var ErrNotDurable = errors.New("written, but not yet durable")

// ErrLocked: another process has the snapshot's journal open.
var ErrLocked = errors.New("another process holds")

// held: the journal locks this process took, by lock path. A lock is taken
// once and kept until the process exits; the same process may open a path
// again (tests reopen one to model a kill, whose lock the kill releases).
var (
	heldMu sync.Mutex
	held   = map[string]*os.File{}
)

// lock takes the exclusive, non-blocking flock on <path>.journal.lock, as
// the sale bot's store lock does.
func lock(path string) error {
	lp, err := filepath.Abs(path + ".journal.lock")
	if err != nil {
		return err
	}
	heldMu.Lock()
	defer heldMu.Unlock()
	if held[lp] != nil {
		return nil
	}
	f, err := os.OpenFile(lp, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return fmt.Errorf("journal lock %s: %w", lp, err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return fmt.Errorf("%w %s", ErrLocked, path)
		}
		return fmt.Errorf("journal lock %s: %w", lp, err)
	}
	held[lp] = f
	return nil
}

const (
	headerLen  = 12
	kindBase   = 'B'
	kindChange = 'C'
	kindMarker = 'M'
	minFold    = 1 << 20
)

var castagnoli = crc32.MakeTable(crc32.Castagnoli)

// Options are the caller's state and file operations.
type Options struct {
	// Snapshot encodes the whole state; called under the caller's lock (by
	// Append and Fold, which the caller calls under it).
	Snapshot func() ([]byte, error)
	// WriteSnapshot replaces the snapshot file durably: temp, fsync, rename,
	// directory sync. An error, a failed directory sync included, aborts the
	// fold; the log is kept.
	WriteSnapshot func(path string, data []byte) error
	// SyncDir syncs a directory (after the log is created).
	SyncDir func(dir string) error
	// SyncFile syncs the log after an append; nil: (*os.File).Sync.
	SyncFile func(*os.File) error
	Perm     os.FileMode
	// Logf reports a dropped torn tail and a failed fold; nil: log.Printf.
	Logf func(format string, args ...any)
}

// Journal is not safe for concurrent use: the caller serialises it under the
// lock that guards its state.
type Journal struct {
	path, logPath string
	o             Options
	f             *os.File // the log; nil until the first append after a fold
	size          int64    // bytes of whole records in f
	pending       int      // changes in the log the snapshot does not hold
	base          [32]byte // hash of the snapshot file as it is on disk
	snapSize      int64
	dirOwed       bool  // the log was created and its directory not synced yet
	retryAt       int64 // log size at which a failed fold is tried again
	broken        error
	folds         int
}

type record struct {
	kind byte
	data []byte
}

// Open reads the snapshot at path (nil when there is none) and the changes
// its log holds that the snapshot does not, oldest first, for the caller to
// apply in order. It refuses a log damaged anywhere but at its end, and a
// snapshot changed while its log holds changes.
func Open(path string, o Options) (*Journal, []byte, [][]byte, error) {
	if o.SyncFile == nil {
		o.SyncFile = (*os.File).Sync
	}
	if o.Logf == nil {
		o.Logf = log.Printf
	}
	j := &Journal{path: path, logPath: path + ".journal", o: o}
	if err := lock(path); err != nil {
		return nil, nil, nil, err
	}
	snap, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil, err
	}
	j.base, j.snapSize = sha256.Sum256(snap), int64(len(snap))
	data, err := os.ReadFile(j.logPath)
	if errors.Is(err, os.ErrNotExist) {
		return j, snap, nil, nil
	}
	if err != nil {
		return nil, nil, nil, err
	}
	recs, good, err := parse(data)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("journal %s: %w - restore %s and its journal together from a backup", j.logPath, err, filepath.Base(path))
	}
	if len(recs) == 0 {
		j.dropLog() // a log cut before its first record
		return j, snap, nil, nil
	}
	if recs[0].kind != kindBase || len(recs[0].data) != 32 {
		return nil, nil, nil, fmt.Errorf("journal %s does not start with its snapshot's hash - restore %s and its journal together from a backup", j.logPath, filepath.Base(path))
	}
	start, changes := -1, 0
	if bytes.Equal(recs[0].data, j.base[:]) {
		start = 0
	}
	for i, r := range recs[1:] {
		switch {
		case r.kind == kindChange:
			changes++
		case r.kind == kindMarker && len(r.data) == 32:
			if bytes.Equal(r.data, j.base[:]) {
				start = i + 1
			}
		default:
			return nil, nil, nil, fmt.Errorf("journal %s: unknown record %q - restore %s and its journal together from a backup", j.logPath, r.kind, filepath.Base(path))
		}
	}
	if start < 0 {
		if changes > 0 {
			return nil, nil, nil, fmt.Errorf("%s changed while its journal holds %d changes not in it - restore the pair, start and stop once, then edit", filepath.Base(path), changes)
		}
		j.dropLog() // edited by hand after a clean stop
		return j, snap, nil, nil
	}
	var out [][]byte
	for _, r := range recs[start+1:] {
		if r.kind == kindChange {
			out = append(out, r.data)
		}
	}
	if len(out) == 0 {
		// The snapshot holds every change (a kill after a fold wrote it, or
		// a removal that failed): the log goes, or a hand edit after the
		// next stop would be refused.
		j.dropLog()
		return j, snap, nil, nil
	}
	f, err := os.OpenFile(j.logPath, os.O_RDWR, 0)
	if err != nil {
		return nil, nil, nil, err
	}
	if int64(len(data)) > good {
		// Appends resume at good only once the cut is on disk; otherwise the
		// open fails and a later start cuts again.
		if err = f.Truncate(good); err == nil {
			err = o.SyncFile(f)
		}
		if err != nil {
			f.Close()
			return nil, nil, nil, fmt.Errorf("journal %s: dropping its torn last record: %w", j.logPath, err)
		}
		o.Logf("WARNING: journal %s: dropped %d bytes of a record a stop cut short", j.logPath, int64(len(data))-good)
	}
	j.f, j.size, j.pending = f, good, len(out)
	return j, snap, out, nil
}

// parse returns the log's whole records and where they end. Only a torn
// tail ends it early: fewer bytes than a header, nothing but zeros, a
// header whose payload reaches the end of the file without matching its
// checksum, or a damaged header with nothing after it. Damage anywhere else
// is an error.
func parse(data []byte) ([]record, int64, error) {
	var recs []record
	off := 0
	for off < len(data) {
		rest := data[off:]
		if len(rest) < headerLen || allZero(rest) {
			break
		}
		lenField := rest[:4]
		if crc32.Checksum(lenField, castagnoli) != binary.BigEndian.Uint32(rest[4:8]) {
			if len(rest) > headerLen {
				return nil, 0, fmt.Errorf("the length of the record at offset %d is damaged", off)
			}
			break
		}
		n := uint64(binary.BigEndian.Uint32(lenField))
		if headerLen+n > uint64(len(rest)) {
			break // its payload runs past the end
		}
		end := headerLen + int(n)
		payload := rest[headerLen:end]
		if crc32.Update(crc32.Checksum(lenField, castagnoli), castagnoli, payload) != binary.BigEndian.Uint32(rest[8:12]) {
			if end == len(rest) {
				break
			}
			return nil, 0, fmt.Errorf("the record at offset %d is damaged", off)
		}
		if n == 0 {
			return nil, 0, fmt.Errorf("the record at offset %d is empty", off)
		}
		recs = append(recs, record{payload[0], payload[1:]})
		off += end
	}
	return recs, int64(off), nil
}

func allZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}
	return true
}

func frame(kind byte, data []byte) []byte {
	b := make([]byte, headerLen, headerLen+1+len(data))
	binary.BigEndian.PutUint32(b, uint32(1+len(data)))
	binary.BigEndian.PutUint32(b[4:], crc32.Checksum(b[:4], castagnoli))
	b = append(append(b, kind), data...)
	binary.BigEndian.PutUint32(b[8:], crc32.Update(crc32.Checksum(b[:4], castagnoli), castagnoli, b[headerLen:]))
	return b
}

// Append records one change durably before it returns. On an error the
// change is not in the log - the caller undoes it in memory - except
// ErrNotDurable, where it is (see there). A log that reached its fold size
// is folded after the change; a failed fold is logged and tried again later.
func (j *Journal) Append(change []byte) error {
	err := j.write(kindChange, change)
	if err != nil && !errors.Is(err, ErrNotDurable) {
		return err
	}
	j.pending++
	if err != nil {
		return err
	}
	if limit := max(minFold, j.snapSize); j.size >= limit && j.size >= j.retryAt {
		if ferr := j.Fold(); ferr != nil {
			j.retryAt = j.size + limit
			j.o.Logf("WARNING: %s: folding its journal failed, the journal keeps every change: %v", j.path, ferr)
		}
	}
	return nil
}

func (j *Journal) write(kind byte, data []byte) error {
	if j.broken != nil {
		return j.broken
	}
	if len(data) >= math.MaxUint32 {
		return fmt.Errorf("journal %s: a record of %d bytes is too large", j.logPath, len(data))
	}
	if j.f == nil {
		f, err := os.OpenFile(j.logPath, os.O_RDWR|os.O_CREATE|os.O_TRUNC, j.o.Perm)
		if err != nil {
			return err
		}
		j.f, j.size, j.dirOwed = f, 0, true
	}
	var buf []byte
	if j.size == 0 {
		buf = frame(kindBase, j.base[:])
	}
	buf = append(buf, frame(kind, data)...)
	if _, err := j.f.WriteAt(buf, j.size); err != nil {
		return j.undo(err)
	}
	if err := j.o.SyncFile(j.f); err != nil {
		return j.undo(err)
	}
	j.size += int64(len(buf))
	if j.dirOwed {
		if err := j.o.SyncDir(filepath.Dir(j.logPath)); err != nil {
			return fmt.Errorf("%w: %s: %v", ErrNotDurable, j.logPath, err)
		}
		j.dirOwed = false
	}
	return nil
}

// undo cuts a failed append off the log; a log it cannot cut refuses every
// later append until the process restarts and reads it again.
func (j *Journal) undo(err error) error {
	terr := j.f.Truncate(j.size)
	if terr == nil {
		terr = j.f.Sync()
	}
	if terr != nil {
		j.broken = fmt.Errorf("journal %s: a failed append could not be removed (%v) after: %w - restart to read it again", j.logPath, terr, err)
	}
	return err
}

// Fold writes the state into the snapshot and removes the log. It does
// nothing while the snapshot holds every change. On an error the log is kept
// and still read with the snapshot that is on disk.
func (j *Journal) Fold() error {
	if j.pending == 0 {
		return nil
	}
	snap, err := j.o.Snapshot()
	if err != nil {
		return err
	}
	h := sha256.Sum256(snap)
	if err := j.write(kindMarker, h[:]); err != nil {
		return err
	}
	if err := j.o.WriteSnapshot(j.path, snap); err != nil {
		return err
	}
	j.f.Close()
	j.f, j.size, j.pending, j.retryAt = nil, 0, 0, 0
	j.base, j.snapSize = h, int64(len(snap))
	j.folds++
	j.dropLog()
	return nil
}

// dropLog removes a log that holds no change the snapshot lacks. One that
// stays, or comes back after a power cut, ends with the marker of the
// snapshot on disk: it is read as folded, but a hand edit made beside it is
// refused - so the removal is synced, and the next start removes it again.
func (j *Journal) dropLog() {
	if err := os.Remove(j.logPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		j.o.Logf("WARNING: journal %s: %v - its changes are in %s; the next start removes it, and a hand edit is refused until then", j.logPath, err, filepath.Base(j.path))
	} else if err := j.o.SyncDir(filepath.Dir(j.logPath)); err != nil {
		j.o.Logf("WARNING: journal %s: removed, but its directory did not sync (%v) - after a power cut, start and stop once before a hand edit", j.logPath, err)
	}
}

// Folds counts the folds done since Open.
func (j *Journal) Folds() int { return j.folds }
