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

// Both public EVM view routes refuse promptly while a block writer owns the state.
func TestGTBLAndVIEWAnswerBusyDuringBlockWrite(t *testing.T) {
	viewTestTip(t, 5)
	var holder, token common.Address
	holder.ByteValue[19], token.ByteValue[19] = 0x41, 0x42
	gtbl := append(holder.GetBytes(), token.GetBytes()...)
	view, _ := json.Marshal(blocks.PasiveFunction{Address: token, OptData: []byte{1}, Height: 5})
	blocks.StateMutex.Lock() // GTBL views a registered token only
	for _, err := range []error{blocks.State.Persist(0, nil, nil), blocks.State.RegisterNewToken(token, "One", "ONE", 2, 1),
		blocks.State.Persist(1, nil, nil)} {
		if err != nil {
			blocks.StateMutex.Unlock()
			t.Fatal(err)
		}
	}
	blocks.StateMutex.Unlock()

	common.BlockMutex.Lock()
	locked := true
	defer func() {
		if locked {
			common.BlockMutex.Unlock()
		}
	}()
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

	common.BlockMutex.Unlock()
	locked = false
}

func TestVIEWRejectsHistoricalContextOnLiveState(t *testing.T) {
	viewTestTip(t, 5)
	h := int64(4)
	_, err := blocks.RPCViewAt(common.Address{}, nil, &h)
	if err == nil || err == blocks.ErrRPCViewBusy {
		t.Fatalf("historical view returned %v", err)
	}
}
