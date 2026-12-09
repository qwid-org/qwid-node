package syncServices

import (
	"bytes"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// AUD5-3A-3 (design section 1c): a failed read of the key registry in sync
// is a local fault - the batch stops unjudged, a header is not acted on, a
// competing block is refused on our state - and nobody is charged.

var syncFaultPrefixes = [][2]byte{
	common.PubKeyRegistrationHeightDBPrefix, common.PubKeyBytesMerkleTrieDBPrefix,
}

// countSyncCharges counts every sync penalty: the peer's, the batch
// source's and the fork source's.
func countSyncCharges(t *testing.T) *int {
	t.Helper()
	n := 0
	savedPeer, savedBatch, savedFork := penalizePeer, penalizeBatchSource, penalizeForkSource
	penalizePeer = func([4]byte) { n++ }
	penalizeBatchSource = func([4]byte) { n++ }
	penalizeForkSource = func([4]byte) { n++ }
	t.Cleanup(func() { penalizePeer, penalizeBatchSource, penalizeForkSource = savedPeer, savedBatch, savedFork })
	return &n
}

func syncStackHas(fn string) bool {
	pcs := make([]uintptr, 64)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs)])
	for {
		fr, more := frames.Next()
		if strings.HasSuffix(fr.Function, "/"+fn) {
			return true
		}
		if !more {
			return false
		}
	}
}

// failSyncRegistryUnder fails the registry reads made under fn (any, when
// fn is "") until the returned function runs.
func failSyncRegistryUnder(fn string, hits *int) func() {
	return database.FailReadsWhereForTest(func(key []byte) bool {
		registry := false
		for _, p := range syncFaultPrefixes {
			registry = registry || bytes.HasPrefix(key, p[:])
		}
		if !registry || (fn != "" && !syncStackHas(fn)) {
			return false
		}
		// Block application verifies transactions in parallel: the
		// counter is shared by its goroutines.
		syncFaultHitsMu.Lock()
		*hits++
		syncFaultHitsMu.Unlock()
		return true
	})
}

// syncFaultHitsMu guards the counters failSyncRegistryUnder increments.
var syncFaultHitsMu sync.Mutex

// opProofBlock is bl - the run's block above P - embedding the operator's
// nonce for its height as an oracle proof, resealed: CheckBaseBlock reads
// the key registry to authenticate the proof.
func opProofBlock(t *testing.T, r *wiredchain.Run, bl blocks.Block) blocks.Block {
	t.Helper()
	parent := r.ParentP
	opt := append(common.GetByteInt64(parent.GetHeader().Height), parent.BlockHash.GetBytes()...)
	opt = append(opt, common.GetByteInt64(7)...)
	opt = append(opt, common.GetByteInt64(0)...)
	opt = append(opt, common.BytesToLenAndBytes(nil)...)
	opt = append(opt, common.BytesToLenAndBytes(nil)...)
	nonce := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: r.C.Op.Addr, SendingTime: bl.GetBlockTimeStamp()},
		TxData:  transactionsDefinition.TxData{Recipient: common.GetDelegatedAccountAddress(1), OptData: opt},
		Height:  bl.GetHeader().Height,
	}
	r.C.Op.SignNonce(t, &nonce)
	bl.BaseBlock.OracleProofs = [][]byte{nonce.GetBytes()}
	data, err := blocks.OracleDataFromProofs(bl.BaseBlock.OracleProofs)
	if err != nil {
		t.Fatal(err)
	}
	bl.BaseBlock.PriceOracleData = data
	r.C.Reseal(t, &bl)
	return bl
}

func TestSyncLocalFaultChargesNobody(t *testing.T) {
	r := syncWiredRun(t, 3)
	charges := countSyncCharges(t)
	r.C.Repool(t, r.Above...)
	proofBlock := opProofBlock(t, r, r.Above[0])
	if tree, err := blocks.CheckBaseBlock(proofBlock, r.ParentP, false); err != nil {
		t.Fatalf("setup: the block embedding the proof fails its base check: %v", err)
	} else {
		tree.Destroy()
	}
	requireAtP := func(what string) {
		t.Helper()
		if h := common.GetHeight(); h != r.P {
			t.Errorf("%s: the node moved to %d, want %d", what, h, r.P)
		}
		if *charges != 0 {
			t.Errorf("%s: %d charge(s)", what, *charges)
		}
	}
	noPanic := func(what string, f func()) {
		t.Helper()
		defer func() {
			if p := recover(); p != nil {
				t.Fatalf("%s: a panic escaped: %v", what, p)
			}
		}()
		f()
	}
	forget := func() {
		pubkeys.InvalidatePubKeyCache(r.C.Op.Addr.GetBytes())
		pubkeys.InvalidatePubKeyCache(r.C.X.Addr.GetBytes())
	}

	for _, p := range syncFaultPrefixes {
		what := "fault on " + string(p[:])
		forget()
		restore := database.FailReadsForTest(p)
		noPanic(what, func() {
			// The headers authenticate nothing: the first pass stops, nothing
			// verified, nothing armed.
			syncBatch(t, r.Above)
			indices := heightsFrom(r.P+1, len(r.Above))
			if top, bodies := verifiedAheadTop(r.Above, indices, r.P); top != r.P || len(bodies) != 0 {
				t.Errorf("%s: verifiedAheadTop = %d (%d bodies), want %d", what, top, len(bodies), r.P)
			}
			// The fork gate: a refusal on our state, never the block's.
			if v := verifyCompetingBlock(r.Above[0], r.P+1); v != forkRefused {
				t.Errorf("%s: verifyCompetingBlock = %v, want forkRefused", what, v)
			}
			if v, err := competingBlockValidOn(proofBlock, r.ParentP); v != forkRefused || err == nil {
				t.Errorf("%s: competingBlockValidOn = %v (%v), want forkRefused", what, v, err)
			}
		})
		restore()
		requireAtP(what)
	}

	// The verify pass: the headers authenticate (their reads succeed), the
	// fault meets CheckBaseBlock - the block is left unjudged, the batch
	// stops, nobody charged, no fork request.
	hits := 0
	forget()
	// The batch judges through CheckBaseBlockWith (its difficulty anchors
	// from the batch, stage 3E section 4.2).
	restore := failSyncRegistryUnder("blocks.CheckBaseBlockWith", &hits)
	noPanic("verify pass", func() { syncBatch(t, []blocks.Block{proofBlock}) })
	restore()
	if hits == 0 {
		t.Fatal("verify pass: the fault never reached CheckBaseBlock")
	}
	requireAtP("verify pass")

	// Batch application: the fault meets the signature check of the
	// transactions - reset to the parent, nobody charged.
	hits = 0
	forget()
	restore = failSyncRegistryUnder("transactionsDefinition.(*Transaction).VerifyAsOf", &hits)
	noPanic("batch application", func() { syncBatch(t, r.Above) })
	restore()
	if hits == 0 {
		t.Fatal("batch application: the fault never reached the transactions' signature check")
	}
	requireAtP("batch application")

	// The registry reads again: the batch applies.
	r.C.Repool(t, r.Above...)
	syncBatch(t, r.Above)
	if h := common.GetHeight(); h != r.Tip() {
		t.Fatalf("without the fault the batch did not apply: height %d, want %d", h, r.Tip())
	}
	if *charges != 0 {
		t.Fatalf("%d charge(s)", *charges)
	}
}
