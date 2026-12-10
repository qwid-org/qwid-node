package logger

import (
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Logger wraps log.Logger so that the calls which END the process flush the
// queue first.
//
// This exists only because of asynchronous writing. log.Fatal writes and then
// calls os.Exit, which runs no deferred work and does not wait for goroutines:
// with a queue in between, the message explaining why the node died would be
// the single message most likely to be lost. Print-style calls stay exactly as
// they were — enqueue and return.
//
// The method set is the one the codebase actually uses (Println, Printf, Print,
// Fatal, Fatalf, Fatalln, Panic, Panicf, Panicln), so no call site changes.
type Logger struct {
	l *log.Logger
	w *asyncWriter
}

func (lg *Logger) flush() {
	if lg.w != nil {
		lg.w.Flush()
	}
}

// blank reports whether a formatted message carries nothing. A line that is
// only a timestamp costs a reader attention and gives back nothing, and the
// usual source is a variable that happened to be empty rather than a
// deliberate separator — so it is dropped at the one place that sees every
// message, instead of being chased through a thousand call sites.
//
// Note this suppresses the LINE, not just its content: the timestamp prefix is
// added by log.Logger after this point, so a skipped message produces no
// output at all rather than a bare prefix.
func blank(s string) bool {
	return strings.TrimSpace(s) == ""
}

// The Print family reproduces log.Logger's own formatting exactly — Println
// uses Sprintln, Print uses Sprint, Printf uses Sprintf — because the message
// has to be built here in order to be judged empty.
func (lg *Logger) Println(v ...interface{}) {
	if s := fmt.Sprintln(v...); !blank(s) {
		lg.output(s)
	}
}

func (lg *Logger) Print(v ...interface{}) {
	if s := fmt.Sprint(v...); !blank(s) {
		lg.output(s)
	}
}

func (lg *Logger) Printf(format string, v ...interface{}) {
	if s := fmt.Sprintf(format, v...); !blank(s) {
		lg.output(s)
	}
}

func (lg *Logger) output(s string) {
	if w := tap.Load(); w != nil {
		io.WriteString(*w, s)
	}
	lg.l.Output(3, s)
}

// tap receives every line the Print family and Limited emit, before the
// queue; set only by CaptureForTest.
var tap atomic.Pointer[io.Writer]

// CaptureForTest copies every line the Print family and Limited emit to w
// (which must be safe for concurrent writes), synchronously, and starts a
// fresh Limited window, so a test counts what one window lets through. The
// returned function ends the capture. Tests only.
func CaptureForTest(w io.Writer) (end func()) {
	limited.Lock()
	limited.from, limited.n, limited.skipped = time.Time{}, 0, 0
	limited.Unlock()
	tap.Store(&w)
	return func() { tap.Store(nil) }
}

// The Fatal family ends the process through Stop.
func (lg *Logger) Fatal(v ...interface{}) {
	Stop(fmt.Sprint(v...))
}

func (lg *Logger) Fatalf(format string, v ...interface{}) {
	Stop(fmt.Sprintf(format, v...))
}

func (lg *Logger) Fatalln(v ...interface{}) {
	Stop(fmt.Sprintln(v...))
}

// exit ends the process after Stop; a variable only so a test can stub it.
var exit = os.Exit

const (
	stopsName     = "stops.log"
	maxStopsBytes = 4 << 20 // moved to stops.log.1 at the next start above this
)

// Stop is the one exit after a fatal condition (R4-SWEEP-01). It flushes the
// queue (bounded), writes line synchronously to the current part, appends
// to stops.log one record - a header, the last lines written, line - in one
// write followed by fsync, writes line to stdout (bounded) and exits with
// status 1. Nothing here waits on the MultiWriter's lock, which the drain
// holds while stdout stalls, so a full queue cannot lose the stop.
func Stop(line string) {
	InitLogger()
	async.Flush()
	stamped := []byte(time.Now().Format("2006/01/02 15:04:05 ") + strings.TrimRight(line, "\n") + "\n")
	part.Write(stamped)
	appendStop(stamped)
	done := make(chan struct{})
	go func() {
		os.Stdout.Write(stamped)
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(flushTimeout):
	}
	exit(1)
}

func appendStop(line []byte) {
	rec := []byte(fmt.Sprintf("=== %s %s pid %d\n", time.Now().Format(time.RFC3339), filepath.Base(os.Args[0]), os.Getpid()))
	recent.Lock()
	for _, l := range recent.lines {
		rec = append(rec, l...)
	}
	recent.Unlock()
	rec = append(rec, line...)
	f, err := os.OpenFile(filepath.Join(logsDir, stopsName), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		fmt.Fprintln(os.Stderr, "cannot record the stop in", stopsName+":", err)
		return
	}
	defer f.Close()
	f.Write(rec)
	f.Sync()
}

// Limited is the logger for lines remote input can cause once per item: a
// refused transaction or nonce (R4-SWEEP-01). One process-wide window, not
// keyed by sender - a key is what a flood multiplies: at most
// limitedPerWindow lines a minute, the rest only counted, and the next
// window opens with how many were suppressed - at most 61 lines a minute
// whatever the number of sources. During a flood the reason behind a block
// refusal can be among the suppressed lines; the block-level line stays.
func Limited() LimitedLogger { return LimitedLogger{} }

type LimitedLogger struct{}

const (
	limitedPerWindow = 60
	limitedWindow    = time.Minute
)

var limited struct {
	sync.Mutex
	from       time.Time
	n, skipped int
}

// clock is time.Now; a variable only so a test can move the window.
var clock = time.Now

// admit reports whether a limited line may be written now, and the note to
// write before it.
func admit() (bool, string) {
	limited.Lock()
	defer limited.Unlock()
	note := ""
	if now := clock(); now.Sub(limited.from) >= limitedWindow {
		if limited.skipped > 0 {
			note = fmt.Sprintf("%d further refusal line(s) suppressed\n", limited.skipped)
		}
		limited.from, limited.n, limited.skipped = now, 0, 0
	}
	if limited.n >= limitedPerWindow {
		limited.skipped++
		return false, ""
	}
	limited.n++
	return true, note
}

func (LimitedLogger) Println(v ...interface{}) {
	if ok, note := admit(); ok {
		if note != "" {
			GetLogger().output(note)
		}
		GetLogger().output(fmt.Sprintln(v...))
	}
}

func (LimitedLogger) Printf(format string, v ...interface{}) {
	if ok, note := admit(); ok {
		if note != "" {
			GetLogger().output(note)
		}
		GetLogger().output(fmt.Sprintf(format, v...))
	}
}

// Panic variants flush before panicking: the panic may be recovered, but it may
// equally take the process down, and the queued explanation must survive either
// way. Flush is a repeatable handshake, so logging still works if the panic is
// recovered.
func (lg *Logger) Panic(v ...interface{}) {
	s := fmt.Sprint(v...)
	lg.l.Output(2, s)
	lg.flush()
	panic(s)
}

func (lg *Logger) Panicf(format string, v ...interface{}) {
	s := fmt.Sprintf(format, v...)
	lg.l.Output(2, s)
	lg.flush()
	panic(s)
}

func (lg *Logger) Panicln(v ...interface{}) {
	s := fmt.Sprintln(v...)
	lg.l.Output(2, s)
	lg.flush()
	panic(s)
}
