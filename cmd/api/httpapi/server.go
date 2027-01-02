// Package httpapi is the public /v1 HTTP interface of cmd/api: reads from
// the index and the node, and relays signed transactions. It never sees a
// key and builds nothing for a client.
package httpapi

import (
	"encoding/hex"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/qwid-org/qwid-node/cmd/api/index"
	"github.com/qwid-org/qwid-node/cmd/api/node"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

// Config is what the operator sets.
type Config struct {
	TrustProxy  bool
	CORSOrigins []string
	// APIKeyHashes: SHA-256 (hex) of an API key -> its consumer's name.
	APIKeyHashes map[string]string
	// Genesis is nil without -genesis.
	Genesis *GenesisInfo
	// NonCirculating is empty without -non-circulating: the circulating
	// supply is then not served.
	NonCirculating []NonCirculating
	// NoContractReads turns the /v1/contracts routes off.
	NoContractReads bool
}

// GenesisInfo holds the network ID and optional parameters from genesis.json.
type GenesisInfo struct {
	ChainID                    int16
	BlockInterval, MaxGasPrice int64
	// MinStake is min_staking_user: the least a stake transaction stakes
	// and the least an unstake leaves. 0: not known.
	MinStake int64
	// MaxSupply is max_total_supply. 0: not known.
	MaxSupply int64
}

type server struct {
	n      node.Node
	s      index.Store
	ix     *index.Indexer
	cfg    Config
	limits *limits
	mux    *http.ServeMux
	// contractRun is held by the one contract call at the node; a second
	// request is answered busy, so the other node call slot of the public
	// routes stays free for ordinary reads.
	contractRun sync.Mutex

	netMu   sync.Mutex
	netAt   time.Time
	netBody map[string]any

	valMu     sync.Mutex
	valAt     time.Time
	valFailAt time.Time
	valBody   map[string]any

	dayMu   sync.Mutex
	dayAt   time.Time
	dayBody map[string]any

	supMu     sync.Mutex
	supAt     time.Time
	supFailAt time.Time
	sup       supplyNow
}

// New is the API's handler.
func New(n node.Node, s index.Store, ix *index.Indexer, cfg Config) http.Handler {
	sv := &server{n: n, s: s, ix: ix, cfg: cfg, limits: newLimits(), mux: http.NewServeMux()}
	sv.route("GET", "/v1/health", classRead, sv.health)
	sv.route("GET", "/v1/network", classRead, sv.network)
	sv.route("GET", "/v1/blocks/{height}", classRead, sv.block)
	sv.route("GET", "/v1/openapi.json", classRead, sv.openAPI)
	sv.routes()
	sv.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if sv.admit(w, r, classRead) {
			writeError(w, http.StatusNotFound, "not_found", "no such route")
		}
	})
	return http.HandlerFunc(sv.serve)
}

// route registers one method of a path; another method on it is 405.
func (sv *server) route(method, pattern string, c class, h http.HandlerFunc) {
	sv.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
		if !sv.admit(w, r, c) {
			return
		}
		if r.Method != method {
			w.Header().Set("Allow", method)
			writeError(w, http.StatusMethodNotAllowed, "bad_request", "this route takes "+method)
			return
		}
		h(w, r)
	})
}

// serve answers CORS and recovers a handler's panic.
func (sv *server) serve(w http.ResponseWriter, r *http.Request) {
	// Also covers bodyless responses (OPTIONS, HEAD) and mux redirects.
	w.Header().Set("X-QWID-Chain-ID", strconv.Itoa(int(common.GetChainID())))
	defer func() {
		if p := recover(); p != nil {
			logger.GetLogger().Printf("api: panic serving %s %s: %v", r.Method, r.URL.Path, p)
			writeError(w, http.StatusInternalServerError, "internal_error", "internal error")
		}
	}()
	if o := r.Header.Get("Origin"); o != "" {
		w.Header().Add("Vary", "Origin")
		if slices.Contains(sv.cfg.CORSOrigins, o) {
			w.Header().Set("Access-Control-Allow-Origin", o)
			w.Header().Set("Access-Control-Expose-Headers", "X-QWID-Chain-ID")
			if r.Method == http.MethodOptions {
				w.Header().Set("Access-Control-Allow-Methods", "GET, POST")
				w.Header().Set("Access-Control-Allow-Headers", "Content-Type, X-API-Key")
				w.Header().Set("Access-Control-Max-Age", "600")
			}
		}
	}
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	sv.mux.ServeHTTP(w, r)
}

func writeJSON(w http.ResponseWriter, v map[string]any) { writeStatus(w, http.StatusOK, v) }

func writeStatus(w http.ResponseWriter, status int, v map[string]any) {
	// Cached responses (including validators) are shared by concurrent readers.
	body := maps.Clone(v)
	body["chainId"] = common.GetChainID()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeStatus(w, status, map[string]any{"error": map[string]string{"code": code, "message": message}})
}

// nodeDown answers a read the node did not answer.
func nodeDown(w http.ResponseWriter) {
	writeError(w, http.StatusServiceUnavailable, "node_unavailable", "the node did not answer - try again")
}

// storeFailed answers a failed index read.
func storeFailed(w http.ResponseWriter, err error) {
	logger.GetLogger().Println("api: index read failed:", err)
	writeError(w, http.StatusInternalServerError, "internal_error", "the index could not be read - try again")
}

// confirmations of something at height when the index is at indexed; final
// once no rewind the node follows can remove it. No height (-1), none.
func confirmations(indexed, height int64) (n int64, final bool) {
	if height < 0 || indexed < height {
		return 0, false
	}
	n = indexed - height + 1
	return n, n > common.MaxForkRewindDepth
}

func hexOf(b []byte) string { return hex.EncodeToString(b) }
