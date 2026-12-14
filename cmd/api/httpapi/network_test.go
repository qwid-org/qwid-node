//go:build !qwid256

package httpapi

import (
	"encoding/hex"
	"testing"

	"github.com/qwid-org/qwid-node/cmd/api/node"
)

func TestHealth(t *testing.T) {
	e := newEnv(t, Config{})
	e.f.AddBlock()
	e.f.AddBlock()
	e.sync()
	e.f.AddBlock()
	if _, err := e.ix.Pass(); err != nil { // sees the node at 3, indexes it
		t.Fatal(err)
	}
	r := e.get("/v1/health")
	if r.Code != 200 || r.Body["node"] != true || r.Body["indexed"] != 3.0 || r.Body["nodeHeight"] != 3.0 || r.Body["lag"] != 0.0 || r.Body["stopped"] != "" {
		t.Fatalf("%s", r.Raw)
	}
	e.f.FailNext("Tip", node.ErrNoAnswer)
	if r := e.get("/v1/health"); r.Code != 200 || r.Body["node"] != false {
		t.Fatalf("node down: %d %s", r.Code, r.Raw)
	}
}

func TestNetworkWithoutGenesisOmitsFields(t *testing.T) {
	e := newEnv(t, Config{})
	e.f.AddBlock()
	e.sync()
	r := e.get("/v1/network")
	if r.Code != 200 {
		t.Fatal(r.Raw)
	}
	tag := [32]byte{1}
	if r.Body["chainTag"] != hex.EncodeToString(tag[:]) || r.Body["nodeHeight"] != 1.0 || r.Body["indexedHeight"] != 1.0 ||
		r.Body["finalityDepth"] != 128.0 || r.Body["defaultGasPrice"] != "10" || r.Body["chainId"] != 23.0 {
		t.Fatalf("%s", r.Raw)
	}
	tip, _, _ := e.f.BlockHash(1)
	if r.Body["tipHash"] != hex.EncodeToString(tip[:]) {
		t.Fatal("tip hash")
	}
	p := r.Body["schemes"].(map[string]any)["primary"].(map[string]any)
	if p["name"] != "Falcon-padded-512" || p["publicKeyBytes"] != 897.0 || p["signatureBytes"] != 666.0 || p["paused"] != false {
		t.Fatalf("%v", p)
	}
	if _, ok := r.Body["blockInterval"]; ok {
		t.Fatal("blockInterval served without a genesis file")
	}
	if _, ok := r.Body["maxGasPrice"]; ok {
		t.Fatal("maxGasPrice served without a genesis file")
	}
	g := newEnv(t, Config{Genesis: &GenesisInfo{BlockInterval: 10, MaxGasPrice: 100000}})
	if r := g.get("/v1/network"); r.Body["blockInterval"] != 10.0 || r.Body["maxGasPrice"] != "100000" {
		t.Fatalf("%s", r.Raw)
	}
}

func TestNetworkNodeDown(t *testing.T) {
	e := newEnv(t, Config{})
	e.f.FailNext("Tip", node.ErrNoAnswer)
	if r := e.get("/v1/network"); r.Code != 503 || r.errCode() != "node_unavailable" {
		t.Fatalf("%d %s", r.Code, r.Raw)
	}
}

func TestBlocks(t *testing.T) {
	e := newEnv(t, Config{})
	tx := mkTx(t, 1, 2, 5)
	e.f.AddBlock(tx)
	e.f.AddBlock()
	e.sync()
	e.f.AddBlock() // 3: not indexed
	r := e.get("/v1/blocks/1")
	h1, _, _ := e.f.BlockHash(1)
	h0, _, _ := e.f.BlockHash(0)
	txs, _ := r.Body["transactions"].([]any)
	if r.Code != 200 || r.Body["height"] != 1.0 || r.Body["hash"] != hex.EncodeToString(h1[:]) ||
		r.Body["parentHash"] != hex.EncodeToString(h0[:]) || len(txs) != 1 || txs[0] != hex.EncodeToString(tx.Hash[:]) ||
		r.Body["confirmations"] != 2.0 || r.Body["final"] != false || r.Body["time"] == 0.0 {
		t.Fatalf("%s", r.Raw)
	}
	if r := e.get("/v1/blocks/latest"); r.Body["height"] != 2.0 {
		t.Fatalf("latest: %s", r.Raw)
	}
	if r := e.get("/v1/blocks/3"); r.Code != 404 || r.errCode() != "not_found" {
		t.Fatalf("above the index: %d %s", r.Code, r.Raw)
	}
	if r := e.get("/v1/blocks/-1"); r.Code != 400 {
		t.Fatalf("negative: %d", r.Code)
	}
}
