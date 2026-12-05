package serverrpc

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
)

// viewTestTip stores a block at height h in a temporary DB and makes it the tip.
func viewTestTip(t *testing.T, h int64) {
	t.Helper()
	db := &database.BlockchainDB{}
	pdb, err := db.InitPermanent(filepath.Join(t.TempDir(), "blockchain"))
	if err != nil {
		t.Skipf("RocksDB unavailable: %v", err)
	}
	savedDB := database.MainDB
	database.MainDB = pdb
	savedHeight := common.GetHeight()
	t.Cleanup(func() {
		common.SetHeight(savedHeight)
		pdb.Close()
		database.MainDB = savedDB
	})
	sig, err := common.GetSignatureFromBytes([]byte{0, 1, 2, 3}, common.EmptyAddress())
	if err != nil {
		t.Fatal(err)
	}
	bl := blocks.Block{
		BaseBlock: blocks.BaseBlock{
			BaseHeader: blocks.BaseHeader{
				PreviousHash:     common.EmptyHash(),
				DelegatedAccount: common.EmptyAddress(),
				OperatorAccount:  common.EmptyAddress(),
				Height:           h,
				Encryption1:      []byte{},
				Encryption2:      []byte{},
				SignatureMessage: []byte{1},
				Signature:        sig,
			},
			PriceOracleData: []byte{},
			RandOracleData:  []byte{},
		},
		TransactionsHashes: []common.Hash{},
	}
	if bl.BlockHash, err = bl.CalcBlockHash(); err != nil {
		t.Fatal(err)
	}
	if err := bl.StoreBlock(); err != nil {
		t.Fatal(err)
	}
	common.SetHeight(h)
	blocks.InitStateDB()
}

// Audit 2026-12-05 WEB-05: GTBL and VIEW run the bounded RPC view; one beyond
// the concurrency limit is answered with the busy reply at once, without
// waiting for the state block application holds.
func TestGTBLAndVIEWAnswerBusyBeyondTheLimit(t *testing.T) {
	viewTestTip(t, 5)
	var holder, token common.Address
	holder.ByteValue[19], token.ByteValue[19] = 0x41, 0x42
	gtbl := append(holder.GetBytes(), token.GetBytes()...)
	view, _ := json.Marshal(blocks.PasiveFunction{Address: token, OptData: []byte{1}, Height: 5})

	blocks.StateMutex.Lock()
	locked := true
	defer func() {
		if locked {
			blocks.StateMutex.Unlock()
		}
	}()
	done := make(chan []byte, common.RPCViewConcurrency)
	for i := 0; i < common.RPCViewConcurrency; i++ {
		go func() {
			var reply []byte
			handleGTBL(gtbl, &reply)
			done <- reply
		}()
	}
	deadline := time.Now().Add(5 * time.Second)
	for blocks.RPCViewsInFlight() < common.RPCViewConcurrency {
		if time.Now().After(deadline) {
			t.Fatalf("%d views in flight, want %d", blocks.RPCViewsInFlight(), common.RPCViewConcurrency)
		}
		time.Sleep(time.Millisecond)
	}

	for name, call := range map[string]func(*[]byte){
		"GTBL": func(r *[]byte) { handleGTBL(gtbl, r) },
		"VIEW": func(r *[]byte) { handleVIEW(view, r) },
	} {
		got := make(chan []byte, 1)
		go func() {
			var reply []byte
			call(&reply)
			got <- reply
		}()
		select {
		case reply := <-got:
			if string(reply) != common.RPCViewBusyReply {
				t.Fatalf("%s beyond the limit answered %q, want the busy reply", name, reply)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("%s beyond the limit waited for the state instead of answering busy", name)
		}
	}

	blocks.StateMutex.Unlock()
	locked = false
	for i := 0; i < common.RPCViewConcurrency; i++ {
		if reply := <-done; string(reply) == common.RPCViewBusyReply {
			t.Fatal("a GTBL within the limit was refused")
		}
	}
}
