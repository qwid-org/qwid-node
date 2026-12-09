package nonceServices

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/internal/wiredchain"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/message"
	"github.com/qwid-org/qwid-node/oracles"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/services"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// AUD5-3A-3 (design section 1c): a failed read of the key registry on the
// nonce topic is a local fault - the nonce dropped with nothing recorded,
// the live block left unjudged, nobody charged.

// registryFaultPrefixes: the registration records (PR) and the key lists (BK).
var registryFaultPrefixes = [][2]byte{
	common.PubKeyRegistrationHeightDBPrefix, common.PubKeyBytesMerkleTrieDBPrefix,
}

// faultPeer is the peer the messages come from.
var faultPeer = [4]byte{198, 51, 100, 23}

// wiredNode is wiredchain.New on a temporary database with the nonce
// handler's globals pinned: not syncing, the replay records empty, the
// penalties counted.
func wiredNode(t *testing.T) (*wiredchain.Chain, *int) {
	t.Helper()
	logger.InitLogger()
	db := &database.BlockchainDB{}
	pdb, err := db.InitPermanent(filepath.Join(t.TempDir(), "blockchain"))
	if err != nil {
		t.Skipf("RocksDB unavailable: %v", err)
	}
	savedDB, savedHeight, savedSync := database.MainDB, common.GetHeight(), common.IsSyncing.Load()
	database.MainDB = pdb
	t.Cleanup(func() {
		pdb.Close()
		database.MainDB = savedDB
		common.SetHeight(savedHeight)
		common.IsSyncing.Store(savedSync)
		blocks.InitStateDB()
	})
	c := wiredchain.New(t)
	common.IsSyncing.Store(false)
	tip := c.Tip.GetHeader().Height
	oracles.DropSubmissionsAbove(tip)
	oracles.DropAttestationsAbove(tip)
	t.Cleanup(func() { oracles.DropSubmissionsAbove(tip); oracles.DropAttestationsAbove(tip) })
	// Each fixture installs a fresh database and local state, including
	// fixtures with the same synthetic parent hash.
	clear(refusalCooldown)
	t.Cleanup(func() { clear(refusalCooldown) })
	resetSeenNonces()
	t.Cleanup(resetSeenNonces)
	if statistics.GetStatsManager() == nil {
		statistics.InitStatsManager()
	}
	charges := 0
	saved := penalizePeer
	penalizePeer = func([4]byte) { charges++ }
	t.Cleanup(func() { penalizePeer = saved })
	return c, &charges
}

// opNonce is the operator's nonce for the height above the tip, on the tip.
func opNonce(t *testing.T, c *wiredchain.Chain, price int64) transactionsDefinition.Transaction {
	t.Helper()
	h := c.Tip.GetHeader().Height
	opt := append(common.GetByteInt64(h), c.Tip.BlockHash.GetBytes()...)
	opt = append(opt, common.GetByteInt64(price)...)
	opt = append(opt, common.GetByteInt64(0)...)
	opt = append(opt, common.BytesToLenAndBytes(nil)...)
	opt = append(opt, common.BytesToLenAndBytes(nil)...)
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: c.Op.Addr, SendingTime: common.GetCurrentTimeStampInSecond()},
		TxData:  transactionsDefinition.TxData{Recipient: common.GetDelegatedAccountAddress(1), OptData: opt},
		Height:  h + 1,
	}
	c.Op.SignNonce(t, &tx)
	return tx
}

func nonceMsg(tx transactionsDefinition.Transaction) []byte {
	return message.TransactionsMessage{
		BaseMessage:       message.BaseMessage{Head: []byte("nn"), ChainID: common.GetChainID()},
		TransactionsBytes: map[[2]byte][][]byte{{'N', 'N'}: {tx.GetBytes()}},
	}.GetBytes()
}

// liveNext is the operator's next block on the tip, stamped at a recent
// winning second (wiredchain.LiveSecond): the live handler processes it at
// once.
func liveNext(t *testing.T, c *wiredchain.Chain) blocks.Block {
	t.Helper()
	bl := c.Seal(t, c.Tip)
	parent := c.Tip
	c.Restamp(t, &bl, parent, wiredchain.LiveSecond(t, parent, bl.GetHeader().DelegatedAccount, bl.GetHeader().Height, bl.GetHeader().Difficulty))
	return bl
}

// withProof is bl carrying proof as its one embedded oracle proof (and the
// oracle data it backs), resealed: CheckBaseBlock authenticates the proof
// against the key registry.
func withProof(t *testing.T, c *wiredchain.Chain, bl blocks.Block, proof transactionsDefinition.Transaction) blocks.Block {
	t.Helper()
	bl.BaseBlock.OracleProofs = [][]byte{proof.GetBytes()}
	data, err := blocks.OracleDataFromProofs(bl.BaseBlock.OracleProofs)
	if err != nil {
		t.Fatal(err)
	}
	bl.BaseBlock.PriceOracleData = data
	c.Reseal(t, &bl)
	return bl
}

func proofsAt(h int64) int { return len(oracles.GenerateOracleProofs(h)) }

// slotTaken reports whether the replay records hold the nonce or a slot of
// its validator at its height.
func slotTaken(tx transactionsDefinition.Transaction) bool {
	var hash [32]byte
	copy(hash[:], tx.GetHash().GetBytes())
	seenNoncesMu.Lock()
	defer seenNoncesMu.Unlock()
	_, slot := seenSenders[senderHeight{tx.GetSenderAddress().ByteValue, tx.GetHeight()}]
	_, seen := seenNonces[hash]
	return slot || seen
}

// stackHas reports whether fn (package.Func) is on the calling stack.
func stackHas(fn string) bool {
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

func isRegistryKey(key []byte) bool {
	for _, p := range registryFaultPrefixes {
		if bytes.HasPrefix(key, p[:]) {
			return true
		}
	}
	return false
}

// TestRegistryFaultAtEveryServiceEntryPoint (Review Focus 1): with the
// registry unreadable, a valid nonce from a peer is dropped - not stored,
// its hash and its validator's slot not recorded - and a valid live block
// is not applied; nobody is charged, no panic escapes. Once the registry
// reads again both are taken.
func TestRegistryFaultAtEveryServiceEntryPoint(t *testing.T) {
	c, charges := wiredNode(t)
	h := c.Tip.GetHeader().Height
	nonce := opNonce(t, c, 7)
	if !nonce.VerifyNonce(common.SigName(), common.SigName2(), common.IsPaused(), common.IsPaused2()) {
		t.Fatal("setup: the operator's nonce does not verify")
	}
	block := liveNext(t, c)
	proofBlock := withProof(t, c, block, nonce)
	if tree, err := blocks.CheckBaseBlock(proofBlock, c.Tip, true); err != nil {
		t.Fatalf("setup: the block embedding the proof fails its base check: %v", err)
	} else {
		tree.Destroy()
	}
	funds := 0
	savedFunds := liveBlockFunds
	liveBlockFunds = func(b *blocks.Block, p blocks.Block, m *transactionsPool.MerkleTree, live bool) error {
		funds++
		return savedFunds(b, p, m, live)
	}
	t.Cleanup(func() { liveBlockFunds = savedFunds })
	blockMsg := services.GenerateBlockMessage(block).GetBytes()
	proofBlockMsg := services.GenerateBlockMessage(proofBlock).GetBytes()

	requireNothing := func(what string) {
		t.Helper()
		if n := proofsAt(h + 1); n != 0 {
			t.Errorf("%s: %d oracle proof(s) stored", what, n)
		}
		if nonceAlreadyProcessed(nonceHash(nonce)) || slotTaken(nonce) {
			t.Errorf("%s: the nonce's hash or its validator's slot was recorded", what)
		}
		if *charges != 0 {
			t.Errorf("%s: the peer was charged %d time(s)", what, *charges)
		}
		if funds != 0 || common.GetHeight() != h {
			t.Errorf("%s: the block was applied (funds calls %d, height %d)", what, funds, common.GetHeight())
		}
	}

	for _, p := range registryFaultPrefixes {
		pubkeys.InvalidatePubKeyCache(c.Op.Addr.GetBytes())
		restore := database.FailReadsForTest(p)
		func() {
			defer restore()
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("fault on %s: a panic escaped: %v", p, r)
				}
			}()
			OnMessage(faultPeer, nonceMsg(nonce))
			// The live handler's CheckBaseBlock reads the registry for the
			// embedded proof: left unjudged there, never applied.
			OnMessage(faultPeer, proofBlockMsg)
		}()
		requireNothing("fault on " + string(p[:]))

		// A block with nothing for CheckBaseBlock to read in the registry
		// meets the fault in the live producer precheck (AUD5-3A-6: the
		// header key, read before application): not applied, state at the
		// parent, nobody charged.
		pubkeys.InvalidatePubKeyCache(c.Op.Addr.GetBytes())
		restore = database.FailReadsForTest(p)
		OnMessage(faultPeer, blockMsg)
		restore()
		if *charges != 0 || common.GetHeight() != h {
			t.Errorf("fault on %s in application: charges %d, height %d", p, *charges, common.GetHeight())
		}
		funds = 0
	}

	// The fault only inside block application, after the precheck passed
	// (the CheckBlockAndTransferFunds row): not applied, state back at the
	// parent, nobody charged.
	pubkeys.InvalidatePubKeyCache(c.Op.Addr.GetBytes())
	appHits := 0
	restore := database.FailReadsWhereForTest(func(key []byte) bool {
		if !isRegistryKey(key) || !stackHas("blocks.CheckBlockAndTransferFunds") || stackHas("blocks.LiveProducerRefusal") {
			return false
		}
		appHits++
		return true
	})
	func() {
		defer restore()
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("fault in application: a panic escaped: %v", r)
			}
		}()
		OnMessage(faultPeer, blockMsg)
	}()
	if appHits == 0 {
		t.Fatal("the fault never reached block application")
	}
	if funds != 1 || *charges != 0 || common.GetHeight() != h {
		t.Fatalf("fault in application: funds calls %d (want 1: the precheck passed), charges %d, height %d", funds, *charges, common.GetHeight())
	}
	funds = 0

	// R2: the fault only in the KEYS-04 judgement (blocks.ProofCounts), after
	// the signature verified - the nonce is still dropped with nothing
	// recorded.
	pubkeys.InvalidatePubKeyCache(c.Op.Addr.GetBytes())
	hits := 0
	restore = database.FailReadsWhereForTest(func(key []byte) bool {
		if !isRegistryKey(key) || !stackHas("blocks.ProofCounts") {
			return false
		}
		hits++
		return true
	})
	OnMessage(faultPeer, nonceMsg(nonce))
	restore()
	if hits == 0 {
		t.Fatal("the fault never reached blocks.ProofCounts")
	}
	requireNothing("fault in ProofCounts")

	// The registry reads again: the nonce is taken, the block applied.
	OnMessage(faultPeer, nonceMsg(nonce))
	if proofsAt(h+1) != 1 || !nonceAlreadyProcessed(nonceHash(nonce)) {
		t.Fatalf("without the fault the nonce was not taken (proofs %d)", proofsAt(h+1))
	}
	OnMessage(faultPeer, blockMsg)
	if funds != 1 || common.GetHeight() != h+1 {
		t.Fatalf("without the fault the block was not applied (funds calls %d, height %d)", funds, common.GetHeight())
	}
	if *charges != 0 {
		t.Fatalf("the peer was charged %d time(s)", *charges)
	}
}

func nonceHash(tx transactionsDefinition.Transaction) (h [32]byte) {
	copy(h[:], tx.GetHash().GetBytes())
	return h
}

// TestNoTask3Markers: every site Task 1 marked for this task has its final
// handling.
func TestNoTask3Markers(t *testing.T) {
	marker := []byte("AUD5-3A: read error handled in " + "task 3")
	root := filepath.Join("..", "..")
	for _, dir := range []string{"services", "rpc", "cmd"} {
		err := filepath.Walk(filepath.Join(root, dir), func(path string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() || !strings.HasSuffix(path, ".go") {
				return err
			}
			b, rerr := os.ReadFile(path)
			if rerr != nil {
				return rerr
			}
			if bytes.Contains(b, marker) {
				t.Errorf("%s still carries the marker %q", path, marker)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

// TestNonceRefusedBeforeProofCounts (fix round 1): the refusals that need no
// judgement - another node's nonce off our tip, one already processed, one
// for a final slot - come before blocks.ProofCounts: a fault confined to
// ProofCounts never fires for them, and nothing is recorded for the off-tip
// nonce.
func TestNonceRefusedBeforeProofCounts(t *testing.T) {
	c, charges := wiredNode(t)
	h := c.Tip.GetHeader().Height
	offTip := opNonce(t, c, 7)
	opt := append([]byte{}, offTip.TxData.OptData...)
	copy(opt[8:8+common.HashLength], bytes.Repeat([]byte{0xEE}, common.HashLength))
	offTip.TxData.OptData = opt
	c.Op.SignNonce(t, &offTip)
	onTip := opNonce(t, c, 7)

	hits := 0
	restore := database.FailReadsWhereForTest(func(key []byte) bool {
		if !isRegistryKey(key) || !stackHas("blocks.ProofCounts") {
			return false
		}
		hits++
		return true
	})
	pubkeys.InvalidatePubKeyCache(c.Op.Addr.GetBytes())
	OnMessage(faultPeer, nonceMsg(offTip))
	restore()
	if hits != 0 {
		t.Fatalf("an off-tip nonce of another node ran blocks.ProofCounts (%d faulted read(s))", hits)
	}
	if slotTaken(offTip) || proofsAt(h+1) != 0 || *charges != 0 {
		t.Fatalf("the off-tip nonce was recorded (slot %v, proofs %d, charges %d)", slotTaken(offTip), proofsAt(h+1), *charges)
	}

	// The nonce on the tip is taken; resent, and again as a second nonce of
	// the same (final, primary-signed) slot, it is refused before ProofCounts.
	OnMessage(faultPeer, nonceMsg(onTip))
	if proofsAt(h+1) != 1 {
		t.Fatalf("setup: the nonce on the tip was not taken (proofs %d)", proofsAt(h+1))
	}
	again := opNonce(t, c, 8)
	restore = database.FailReadsWhereForTest(func(key []byte) bool {
		if !isRegistryKey(key) || !stackHas("blocks.ProofCounts") {
			return false
		}
		hits++
		return true
	})
	pubkeys.InvalidatePubKeyCache(c.Op.Addr.GetBytes())
	OnMessage(faultPeer, nonceMsg(onTip))
	OnMessage(faultPeer, nonceMsg(again))
	restore()
	if hits != 0 {
		t.Fatalf("a duplicate or a nonce for a final slot ran blocks.ProofCounts (%d faulted read(s))", hits)
	}
	if *charges != 0 {
		t.Fatalf("%d charge(s)", *charges)
	}
}

// untilWinning runs create until it answers anything but
// blocks.ErrNoWinningSecond. A block's difficulty is one value (stage 3E
// section 4) and the producer looks for a winning second among the last
// five: at the floor about a quarter of all seconds win, so a window
// without one is followed by a winning second within a few seconds.
// t.Fatal after two minutes.
func untilWinning[T any](t *testing.T, create func() (T, error)) (T, error) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Minute)
	for {
		v, err := create()
		if !errors.Is(err, blocks.ErrNoWinningSecond) {
			return v, err
		}
		if time.Now().After(deadline) {
			t.Fatal("the producer held no winning second for two minutes")
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// TestSigningFaultSignsNothing (fix round 1): with this node's key registry
// unreadable, nonce creation sends no nonce and block creation builds no
// signed block - both answer services.ErrSigningKeyUnreadable - and with the
// registry readable again both work.
func TestSigningFaultSignsNothing(t *testing.T) {
	c := withOwnNonceChain(t)
	for i := 0; i < 40; i++ { // past MinNumberOfBlocksInStake: the stake matured
		c.store()
	}
	tip := c.stored[len(c.stored)-1]
	nonce, _ := c.ownNonce()
	create := func() (blocks.Block, error) {
		return untilWinning(t, func() (blocks.Block, error) {
			bl, _, err := services.CreateBlockFromNonceMessage([]transactionsDefinition.Transaction{nonce}, tip, nil, nil)
			return bl, err
		})
	}
	if bl, err := create(); err != nil || len(bl.GetHeader().Signature.GetBytes()) == 0 {
		t.Fatalf("setup: without the fault no signed block was built: %v", err)
	}
	for _, p := range registryFaultPrefixes {
		pubkeys.InvalidatePubKeyCache(c.operator.GetBytes())
		restore := database.FailReadsForTest(p)
		func() {
			defer restore()
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("fault on %s: a panic escaped: %v", p, r)
				}
			}()
			msg, err := generateNonceMsg([2]byte{'N', 'N'})
			if !errors.Is(err, services.ErrSigningKeyUnreadable) || len(msg.TransactionsBytes[[2]byte{'N', 'N'}]) != 0 {
				t.Errorf("fault on %s: nonce creation: %d nonce(s), error %v", p, len(msg.TransactionsBytes[[2]byte{'N', 'N'}]), err)
			}
			bl, err := create()
			if !errors.Is(err, services.ErrSigningKeyUnreadable) || len(bl.GetHeader().Signature.GetBytes()) != 0 {
				t.Errorf("fault on %s: block creation: signature %d bytes, error %v", p, len(bl.GetHeader().Signature.GetBytes()), err)
			}
		}()
	}
	pubkeys.InvalidatePubKeyCache(c.operator.GetBytes())
	if _, err := generateNonceMsg([2]byte{'N', 'N'}); err != nil {
		t.Fatalf("after the fault: nonce creation: %v", err)
	}
	if _, err := create(); err != nil {
		t.Fatalf("after the fault: block creation: %v", err)
	}
}
