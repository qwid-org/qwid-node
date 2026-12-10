package logger

// R4-SWEEP-01 (adopted from lane r4-sweep's TestR4Sweep_FloodErasesEarlierFatal):
// a flood of log lines - one gossip frame of refused transactions wrote one
// line each - must neither erase an earlier stop nor grow the logs without
// bound, and a stop must be recorded even when the queue cannot drain.

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func readParts(t *testing.T, dir string) (all []byte, total int64) {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "mining-*.log"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, b...)
		total += int64(len(b))
	}
	return all, total
}

func flood(bytes int) {
	const line = "transaction gas price must be greater than 0"
	for i := 0; i*(len(line)+21) < bytes; i++ {
		GetLogger().Println(line)
		if i%4000 == 3999 {
			async.Flush() // never drop here: the test is about the file, not the queue
		}
	}
	async.Flush()
}

func TestFloodKeepsStopAndBoundsDisk(t *testing.T) {
	once.Do(func() {}) // this test owns the globals; GetLogger must not replace them
	savedBytes, savedParts, savedExit := maxPartBytes, maxParts, exit
	t.Cleanup(func() { maxPartBytes, maxParts, exit = savedBytes, savedParts, savedExit })
	maxPartBytes, maxParts = 64<<10, 4
	exits := 0
	exit = func(code int) {
		if code != 1 {
			t.Errorf("exit status %d, want 1", code)
		}
		exits++
	}
	dir := t.TempDir()
	if err := start(dir); err != nil {
		t.Fatal(err)
	}
	budget := maxPartBytes * int64(maxParts)

	// (i) A stop, then a flood of twice a part: the FATAL line stays.
	GetLogger().Println("context: the block before the stop")
	const fatal1 = "FATAL: persisting the state at height 41 failed"
	GetLogger().Fatal(fatal1)
	if exits != 1 {
		t.Fatalf("Fatal exited %d times", exits)
	}
	flood(2 * int(maxPartBytes))
	if all, _ := readParts(t, dir); !bytes.Contains(all, []byte(fatal1)) {
		t.Fatal("(i) the FATAL line written before the flood is gone from the logs")
	}

	// (ii) Ten times the budget: the parts stay within it, stops.log keeps
	// the stop after its context.
	flood(10 * int(budget))
	all, total := readParts(t, dir)
	if total > budget+200 {
		t.Fatalf("(ii) the parts hold %d bytes, budget %d", total, budget)
	}
	if bytes.Contains(all, []byte(fatal1)) {
		t.Log("(ii) note: the flood did not rotate the stop out of the parts")
	}
	stops, err := os.ReadFile(filepath.Join(dir, stopsName))
	if err != nil {
		t.Fatalf("(ii) no stops.log: %v", err)
	}
	ctx, fat := bytes.Index(stops, []byte("context: the block before the stop")), bytes.Index(stops, []byte(fatal1))
	if ctx < 0 || fat < 0 || ctx > fat || !bytes.HasPrefix(stops, []byte("=== ")) {
		t.Fatalf("(ii) stops.log does not hold the stop after its context:\n%s", stops)
	}
	if fi, _ := os.Stat(filepath.Join(dir, stopsName)); fi.Mode().Perm() != 0o600 {
		t.Fatalf("(ii) stops.log mode %v", fi.Mode().Perm())
	}

	// (iii) The drain stalls on stdout and the queue is full: Stop still
	// writes the FATAL line to the part and to stops.log.
	blocked := &blockingWriter{release: make(chan struct{})}
	mw.setWriter(0, blocked)
	t.Cleanup(func() {
		close(blocked.release)
		mw.setWriter(0, os.Stdout)
		async.Flush() // nothing writes into dir once TempDir removes it
	})
	for i := 0; i < asyncQueueDepth+100; i++ {
		GetLogger().Println("queued behind a stalled stdout")
	}
	const fatal3 = "FATAL: rewind to height 7 failed"
	began := time.Now()
	Stop(fatal3)
	if exits != 2 {
		t.Fatalf("Stop exited %d times in all", exits)
	}
	if d := time.Since(began); d > 3*flushTimeout {
		t.Fatalf("(iii) Stop took %v", d)
	}
	if all, _ := readParts(t, dir); !bytes.Contains(all, []byte(fatal3)) {
		t.Fatal("(iii) the FATAL line did not reach the part")
	}
	stops, _ = os.ReadFile(filepath.Join(dir, stopsName))
	if strings.Count(string(stops), "=== ") != 2 || !bytes.Contains(stops, []byte(fatal3)) {
		t.Fatalf("(iii) stops.log does not hold the second stop:\n%s", stops)
	}
}

// One window lets 60 lines through, the next opens with the count of the
// suppressed ones (R4-SWEEP-01), whatever the senders.
func TestLimitedLogBounded(t *testing.T) {
	var buf safeBuffer
	end := CaptureForTest(&buf)
	defer end()
	t0 := time.Now()
	saved := clock
	defer func() { clock = saved }()
	clock = func() time.Time { return t0 }
	for i := 0; i < 5000; i++ {
		Limited().Printf("Verify: sender %d refused\n", i)
	}
	if n := strings.Count(buf.String(), "\n"); n != limitedPerWindow {
		t.Fatalf("one window wrote %d lines, want %d", n, limitedPerWindow)
	}
	clock = func() time.Time { return t0.Add(limitedWindow) }
	Limited().Println("next window")
	out := buf.String()
	if !strings.Contains(out, "4940 further refusal line(s) suppressed\n") || !strings.HasSuffix(out, "next window\n") {
		t.Fatalf("the next window does not open with the suppressed count:\n%s", out[len(out)-200:])
	}
}
