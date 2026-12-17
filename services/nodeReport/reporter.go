// Package nodeReport sends this node's own figures to an explorer
// (docs/explorer-node-reports.md) when the operator set STATS_URL. It reads
// what the node already knows and sends it from its own goroutine: no consensus
// rule, no node-to-node message, and nothing the node waits for.
package nodeReport

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/internal/nodereport"
)

const (
	// reportEvery is the time between two reports.
	reportEvery = 10 * time.Second
	// sendTimeout bounds one report, connection included.
	sendTimeout = 5 * time.Second
	// tipSampleEvery is how often the height is looked at to time its change.
	tipSampleEvery = 100 * time.Millisecond
)

type reporter struct {
	url     string
	client  *http.Client
	collect func() (nodereport.Report, bool) // false: nothing to report now
	sign    func(msg []byte) ([]byte, error)
	// latencyMs is the round trip of the last accepted report, -1 when the
	// last one failed or none was sent.
	latencyMs int64
}

func newReporter(url string, collect func() (nodereport.Report, bool), sign func([]byte) ([]byte, error)) *reporter {
	return &reporter{url: url, collect: collect, sign: sign, latencyMs: -1,
		client: &http.Client{Timeout: sendTimeout,
			// Straight to STATS_URL: no proxy from the environment reads the
			// report or learns where it goes.
			Transport: &http.Transport{Proxy: nil, MaxIdleConns: 1, IdleConnTimeout: 90 * time.Second,
				TLSHandshakeTimeout: sendTimeout, ResponseHeaderTimeout: sendTimeout},
			CheckRedirect: func(*http.Request, []*http.Request) error {
				// A report goes where the operator sent it, nowhere else.
				return http.ErrUseLastResponse
			}}}
}

// sendOnce sends one report and returns why it did not arrive, nil when it
// did or when there was nothing to report. A panic below it (a read of the
// node's state failing in a way nobody foresaw) is that round's error: the
// reporter must never take the node down.
func (r *reporter) sendOnce() (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("report not built: %v", p)
		}
	}()
	rep, ok := r.collect()
	if !ok {
		return nil
	}
	rep.LatencyMs = r.latencyMs
	rep.SentMs = time.Now().UnixMilli()
	env, err := nodereport.Seal(rep, r.sign)
	if err != nil {
		return err
	}
	r.latencyMs = -1
	start := time.Now()
	resp, err := r.client.Post(r.url, "application/json", bytes.NewReader(env))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	reason, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("the explorer answered %d: %s", resp.StatusCode, strings.TrimSpace(string(reason)))
	}
	r.latencyMs = time.Since(start).Milliseconds()
	return nil
}

// tipWatch times the change of the node's height by looking at it often: no
// hook in block application.
type tipWatch struct {
	mu     sync.Mutex
	seen   bool
	height int64
	atMs   int64
}

// observe records height seen at now and returns the height with the time it
// was first seen, 0 for the height the watch started on.
func (w *tipWatch) observe(height int64, now time.Time) (int64, int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.seen {
		w.seen, w.height = true, height
	} else if height != w.height {
		w.height, w.atMs = height, now.UnixMilli()
	}
	return w.height, w.atMs
}

func (w *tipWatch) last() (int64, int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.height, w.atMs
}

// nameOr is the node's label: the operator's STATS_NAME, or the delegated
// account number when none is set.
func nameOr(name string, account int) string {
	if name == "" {
		return strconv.Itoa(account)
	}
	return name
}

type config struct {
	url  string // empty: no reports
	name string
}

// configFromEnv reads STATS_URL and STATS_NAME. No URL is no reports; a URL
// the node must not report to is an error.
func configFromEnv(get func(string) string) (config, error) {
	u := strings.TrimSpace(get("STATS_URL"))
	if u == "" {
		return config{}, nil
	}
	if err := nodereport.URLRefusal(u); err != nil {
		return config{}, errors.New("STATS_URL: " + err.Error())
	}
	name := strings.Map(func(c rune) rune {
		if c < 0x20 || c > 0x7e || strings.ContainsRune("<>&\"'`", c) {
			return -1
		}
		return c
	}, get("STATS_NAME"))
	name = strings.Join(strings.Fields(name), " ")
	if len(name) > nodereport.MaxNameBytes {
		name = name[:nodereport.MaxNameBytes]
	}
	return config{url: u, name: name}, nil
}
