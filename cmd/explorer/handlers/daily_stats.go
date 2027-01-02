package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/logger"
)

// DailyStatsAPI is the public API (cmd/api) the last day's figures come from:
// the node keeps no count of a day, the API's index does.
var DailyStatsAPI = "http://127.0.0.1:8091"

const (
	dailyCache = time.Minute
	// dailyMaxAge: figures up to an older block are of another day, the API's
	// index stands still.
	dailyMaxAge = time.Hour
)

// dailyStats is /v1/stats/daily, field by field: nothing else is passed on.
type dailyStats struct {
	Height       int64  `json:"height"`
	Time         int64  `json:"time"`
	Blocks       int64  `json:"blocks"`
	Transactions int64  `json:"transactions"`
	Senders      int64  `json:"senders"`
	Fees         string `json:"fees"` // base units
}

var (
	dailyClient = http.Client{Timeout: 5 * time.Second}
	dailyMu     sync.Mutex
	dailyAt     time.Time
	dailyLast   *dailyStats // nil: the last read failed
)

func readDailyStats() (*dailyStats, error) {
	resp, err := dailyClient.Get(DailyStatsAPI + "/v1/stats/daily")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the API answered %s", resp.Status)
	}
	d := new(dailyStats)
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(d); err != nil {
		return nil, err
	}
	if time.Since(time.Unix(d.Time, 0)) > dailyMaxAge {
		return nil, errors.New("the API's index is more than an hour behind")
	}
	return d, nil
}

// GetDailyStats answers the transactions, senders and fees of the last 24
// hours. The API is asked at most once a minute, also while it fails.
func GetDailyStats(w http.ResponseWriter, r *http.Request) {
	dailyMu.Lock()
	defer dailyMu.Unlock()
	if time.Since(dailyAt) >= dailyCache {
		d, err := readDailyStats()
		if err != nil {
			logger.Limited().Printf("daily statistics are not shown: %v", err)
		}
		dailyLast, dailyAt = d, time.Now()
	}
	if dailyLast == nil {
		jsonError(w, "Daily statistics are not available", http.StatusServiceUnavailable)
		return
	}
	jsonResponse(w, dailyLast)
}
