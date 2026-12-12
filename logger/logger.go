package logger

import (
	"bufio"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"time"
)

var DefaultLogsHomePath = "/.qwid/logs/"

var (
	mw      *MultiWriter
	part    *partLog
	logsDir string
	logger  *Logger
	async   *asyncWriter
	once    sync.Once
)

// Parts of the logs (R4-SWEEP-01); variables only so a test can shrink them.
// 16 parts of 16 MiB bound the logs at 256 MiB, about 7 busy days of a node.
var (
	maxPartBytes int64 = 16 << 20
	maxParts           = 16
)

type MultiWriter struct {
	mu      sync.Mutex // rotation swaps a writer while the async goroutine writes (S9-05)
	writers []io.Writer
}

func (t *MultiWriter) setWriter(i int, w io.Writer) {
	t.mu.Lock()
	t.writers[i] = w
	t.mu.Unlock()
}

func (t *MultiWriter) Write(p []byte) (n int, err error) {
	remember(p)
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, w := range t.writers {
		n, err = w.Write(p)
		if err != nil {
			return
		}
		if n != len(p) {
			err = io.ErrShortWrite
			return
		}
	}
	return len(p), nil
}

// recent holds the last lines written, newest kept, for the record Stop
// leaves in stops.log. Its own lock: Stop reads it while the drain may hold
// the MultiWriter's lock on a stalled stdout.
var recent struct {
	sync.Mutex
	lines [][]byte
	bytes int
}

const (
	recentLines = 200
	recentBytes = 64 << 10
)

func remember(p []byte) {
	recent.Lock()
	defer recent.Unlock()
	recent.lines = append(recent.lines, append([]byte(nil), p...))
	recent.bytes += len(p)
	for len(recent.lines) > recentLines || recent.bytes > recentBytes {
		recent.bytes -= len(recent.lines[0])
		recent.lines = recent.lines[1:]
	}
}

// partLog writes the logs in parts (R4-SWEEP-01): a day's first part is
// mining-YYYY-MM-DD.log, later ones mining-YYYY-MM-DDTHHMMSS.mmm.log by start
// time, so names sort in time order. Nothing is renamed or truncated, since
// every QWID process appends to the same files, and the size judged is the
// file's, not this process's count. Its own lock: Stop writes here while the
// drain may hold the MultiWriter's lock on a stalled stdout.
type partLog struct {
	mu  sync.Mutex
	dir string
	f   *os.File
}

func (w *partLog) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if fi, err := w.f.Stat(); err == nil && fi.Size() > 0 && fi.Size()+int64(len(p)) > maxPartBytes {
		w.next(int64(len(p)))
	}
	n, err := w.f.Write(p)
	if err == nil && n != len(p) {
		err = io.ErrShortWrite
	}
	return n, err
}

// next moves to today's newest part if it has room for n bytes, else to a new
// part named by the current millisecond, and deletes the oldest parts beyond
// maxParts. A failure keeps the current file.
func (w *partLog) next(n int64) {
	now := time.Now()
	name := filepath.Join(w.dir, "mining-"+now.Format("2006-01-02T150405.000")+".log")
	if today, _ := filepath.Glob(filepath.Join(w.dir, "mining-"+now.Format("2006-01-02")+"*.log")); len(today) > 0 {
		if fi, err := os.Stat(today[len(today)-1]); err == nil && fi.Size()+n <= maxPartBytes {
			name = today[len(today)-1]
		}
	}
	f, err := openPart(name)
	if err != nil {
		return
	}
	w.f.Close()
	w.f = f
	files, _ := filepath.Glob(filepath.Join(w.dir, "mining-*.log")) // sorted: oldest first
	for len(files) > maxParts {
		_ = os.Remove(files[0])
		files = files[1:]
	}
}

func (w *partLog) swap(f *os.File) {
	w.mu.Lock()
	old := w.f
	w.f = f
	w.mu.Unlock()
	old.Close()
}

// InitLogger starts the logs in ~/.qwid/logs. Logging is always on
// (DEVNET-04): a node that discarded its log would discard its FATAL lines.
func InitLogger() {
	once.Do(func() {
		homePath, err := os.UserHomeDir()
		if err != nil {
			log.Fatal(err)
		}
		dir := filepath.Join(homePath, DefaultLogsHomePath)
		if err := start(dir); err != nil {
			log.Fatal(err)
		}
		go cleanupOldLogs(dir)
	})
}

func start(dir string) error {
	f, err := openLogFile(dir, time.Now())
	if err != nil {
		return err
	}
	logsDir = dir
	part = &partLog{dir: dir, f: f}
	mw = &MultiWriter{
		writers: []io.Writer{
			os.Stdout,
			part,
		},
	}
	// Everything below writes through the async queue, so no log call can
	// put file or terminal latency into the node's network path.
	async = newAsyncWriter(mw)
	logger = &Logger{l: log.New(async, "", log.LstdFlags), w: async}
	log.SetOutput(async)
	log.SetFlags(log.LstdFlags)
	crashOutputToStops(dir)
	return nil
}

// crashOutputToStops sends the trace of an unrecovered panic to stops.log
// as well as stderr, moving a stops.log above maxStopsBytes to stops.log.1
// first.
func crashOutputToStops(dir string) {
	path := filepath.Join(dir, stopsName)
	if fi, err := os.Stat(path); err == nil && fi.Size() > maxStopsBytes {
		_ = os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close() // SetCrashOutput keeps its own descriptor
	_ = debug.SetCrashOutput(f, debug.CrashOptions{})
}

func GetLogger() *Logger {
	InitLogger()
	return logger
}

func CloseLogger() {
	// Order matters: drain the queue into the file before closing it, or a
	// clean shutdown loses whatever was still in flight.
	if async != nil {
		async.Flush()
	}
	if part != nil {
		part.mu.Lock()
		part.f.Close()
		part.mu.Unlock()
	}
}

// openLogFile opens today's log file. Logs carry peer addresses, accounts
// and transaction hashes, so the directory and files are owner-only (S9-05);
// existing ones are tightened too, since the mode only applies on creation.
func openLogFile(logsDir string, now time.Time) (*os.File, error) {
	if err := os.MkdirAll(logsDir, 0o700); err != nil {
		return nil, err
	}
	_ = os.Chmod(logsDir, 0o700)
	return openPart(filepath.Join(logsDir, "mining-"+now.Format("2006-01-02")+".log"))
}

func openPart(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nil, err
	}
	_ = f.Chmod(0o600)
	return f, nil
}

// untilMidnight is the wait until the next local midnight, so each daily
// file holds one calendar day (rotation used to run 24 h after start).
func untilMidnight(now time.Time) time.Duration {
	y, m, d := now.Date()
	return time.Date(y, m, d+1, 0, 0, 0, 0, now.Location()).Sub(now)
}

// cleanupOldLogs removes log files older than 7 days
func cleanupOldLogs(logsDir string) {
	for {
		time.Sleep(untilMidnight(time.Now()))
		rotateLogFile(logsDir)
		removeOldLogs(logsDir)
	}
}

// removeOldLogs removes the log parts and the state mismatch dumps
// (R2-NETWORK-02, blocks.dumpStateIfAsked) older than 7 days.
func removeOldLogs(logsDir string) {
	for _, pattern := range []string{"mining-*.log", "state-*-mismatch.txt"} {
		files, err := filepath.Glob(filepath.Join(logsDir, pattern))
		if err != nil {
			log.Printf("Error getting log files: %v", err)
			continue
		}
		for _, file := range files {
			info, err := os.Stat(file)
			if err != nil {
				log.Printf("Error getting file info: %v", err)
				continue
			}
			if time.Since(info.ModTime()) > 7*24*time.Hour {
				if err := os.Remove(file); err != nil {
					log.Printf("Error removing old log file: %v", err)
				}
			}
		}
	}
}

// rotateLogFile creates a new log file for the current day
func rotateLogFile(logsDir string) {
	f, err := openLogFile(logsDir, time.Now())
	if err != nil {
		log.Printf("cannot rotate log file: %v", err)
		return
	}
	part.swap(f)
}

// GetHomePath returns the user's home directory
func GetHomePath() string {
	homePath, err := os.UserHomeDir()
	if err != nil {
		return "/root"
	}
	return homePath
}

// GetLogFiles returns list of log files in the directory
func GetLogFiles(dir string) ([]string, error) {
	files, err := filepath.Glob(filepath.Join(dir, "mining-*.log"))
	if err != nil {
		return nil, err
	}
	// Extract just filenames and sort by date (newest first)
	result := make([]string, 0, len(files))
	for i := len(files) - 1; i >= 0; i-- {
		result = append(result, filepath.Base(files[i]))
	}
	return result, nil
}

// ReadLogFile reads a log file with optional filtering. It streams the file
// with a buffered scanner and keeps only the offset+limit newest matching
// lines (S9-05): reading byte by byte and holding every line made one request
// on a sync-sized log take minutes and hundreds of MB.
func ReadLogFile(path, filter string, offset, limit int) ([]string, int, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, 0, err
	}
	defer file.Close()
	if offset < 0 {
		offset = 0
	}
	if limit < 0 {
		limit = 0
	}
	keep := offset + limit
	ring := make([]string, 0, min(keep, 4096))
	next, total := 0, 0
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if filter != "" && !strings.Contains(line, filter) {
			continue
		}
		total++
		if keep == 0 {
			continue
		}
		if len(ring) < keep {
			ring = append(ring, line)
		} else {
			ring[next] = line
			next = (next + 1) % keep
		}
	}
	// ring holds the newest min(total, keep) lines, oldest at index next.
	ordered := make([]string, 0, len(ring))
	for i := 0; i < len(ring); i++ {
		ordered = append(ordered, ring[(next+i)%len(ring)])
	}
	lines := []string{}
	for i := len(ordered) - 1 - offset; i >= 0 && len(lines) < limit; i-- {
		lines = append(lines, ordered[i])
	}
	return lines, total, scanner.Err()
}
