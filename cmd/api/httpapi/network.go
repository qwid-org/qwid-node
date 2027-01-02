package httpapi

import (
	"net/http"
	"strconv"
	"time"

	"github.com/qwid-org/qwid-node/cmd/api/index"
	"github.com/qwid-org/qwid-node/cmd/api/node"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/keyactions"
)

func (sv *server) health(w http.ResponseWriter, r *http.Request) {
	_, _, indexed, err := sv.s.Meta()
	if err != nil {
		storeFailed(w, err)
		return
	}
	_, nodeHeight := sv.ix.Lag()
	tip, tipErr := sv.n.Tip()
	if tipErr == nil {
		nodeHeight = tip.Height
	}
	stopped := ""
	if err := sv.ix.Stopped(); err != nil {
		stopped = err.Error()
	}
	writeJSON(w, map[string]any{"node": tipErr == nil, "indexed": indexed, "nodeHeight": nodeHeight,
		"lag": max(nodeHeight-indexed, 0), "stopped": stopped})
}

func schemeJSON(s node.Scheme) map[string]any {
	return map[string]any{"name": s.Name, "publicKeyBytes": s.PubKeyLen, "signatureBytes": s.SigLen, "paused": s.Paused}
}

func (sv *server) network(w http.ResponseWriter, r *http.Request) {
	sv.netMu.Lock()
	defer sv.netMu.Unlock()
	if sv.netBody != nil && time.Since(sv.netAt) < time.Second {
		writeJSON(w, sv.netBody)
		return
	}
	tip, err := sv.n.Tip()
	if err != nil {
		nodeDown(w)
		return
	}
	tipHash, found, err := sv.n.BlockHash(tip.Height)
	if err != nil || !found {
		nodeDown(w)
		return
	}
	tag, err := sv.n.ChainTag()
	if err != nil {
		nodeDown(w)
		return
	}
	primary, secondary, err := sv.n.Schemes()
	if err != nil {
		nodeDown(w)
		return
	}
	_, _, indexed, err := sv.s.Meta()
	if err != nil {
		storeFailed(w, err)
		return
	}
	body := map[string]any{
		"chainTag":   hexOf(tag[:]),
		"nodeHeight": tip.Height, "indexedHeight": indexed, "tipHash": hexOf(tipHash[:]),
		"schemes":         map[string]any{"primary": schemeJSON(primary), "secondary": schemeJSON(secondary)},
		"finalityDepth":   common.MaxForkRewindDepth,
		"defaultGasPrice": strconv.FormatInt(keyactions.DefaultGasPrice, 10),
	}
	if g := sv.cfg.Genesis; g != nil {
		body["blockInterval"] = g.BlockInterval
		body["maxGasPrice"] = strconv.FormatInt(g.MaxGasPrice, 10)
	}
	sv.netBody, sv.netAt = body, time.Now()
	writeJSON(w, body)
}

func blockJSON(b index.BlockRow, indexed int64) map[string]any {
	txs := make([]string, len(b.TxHashes))
	for i := range b.TxHashes {
		txs[i] = hexOf(b.TxHashes[i][:])
	}
	n, final := confirmations(indexed, b.Height)
	m := map[string]any{"height": b.Height, "hash": hexOf(b.Hash[:]), "parentHash": hexOf(b.Parent[:]),
		"time": b.Time, "transactions": txs, "confirmations": n, "final": final}
	// producer: the operator account that signed the block.
	putAddressOrEmpty(m, "producer", b.Producer)
	return m
}

func (sv *server) block(w http.ResponseWriter, r *http.Request) {
	_, _, indexed, err := sv.s.Meta()
	if err != nil {
		storeFailed(w, err)
		return
	}
	height := indexed
	if v := r.PathValue("height"); v != "latest" {
		height, err = strconv.ParseInt(v, 10, 64)
		if err != nil || height < 0 || len(v) > 19 || v[0] == '+' {
			writeError(w, http.StatusBadRequest, "bad_request", "the block height must be a decimal number or \"latest\"")
			return
		}
	}
	if height > indexed || height < 0 {
		writeError(w, http.StatusNotFound, "not_found", "no block is indexed at that height")
		return
	}
	b, found, err := sv.s.Block(height)
	if err != nil {
		storeFailed(w, err)
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, "not_found", "no block is indexed at that height")
		return
	}
	writeJSON(w, blockJSON(b, indexed))
}

// routes registers the routes of the later files.
func (sv *server) routes() {
	sv.route("GET", "/v1/accounts/{address}", classRead, sv.account)
	sv.route("GET", "/v1/accounts/{address}/keys", classRead, sv.keys)
	sv.route("GET", "/v1/accounts/{address}/transactions", classRead, sv.history)
	sv.route("GET", "/v1/accounts/{address}/staking", classRead, sv.staking)
	sv.route("GET", "/v1/supply", classRead, sv.supply)
	sv.route("GET", "/v1/supply/{figure}", classRead, sv.supplyFigure)
	sv.route("GET", "/v1/stats/daily", classRead, sv.daily)
	sv.route("GET", "/v1/validators", classRead, sv.validators)
	sv.route("POST", "/v1/transactions", classSubmit, sv.submit)
	sv.route("GET", "/v1/transactions/{hash}", classRead, sv.status)
	sv.route("POST", "/v1/contracts/{address}/read", classContract, sv.readContract)
	sv.route("POST", "/v1/contracts/simulate", classSimulate, sv.simulate)
	sv.route("POST", "/v1/deposits/query", classDeposit, sv.deposits)
}
