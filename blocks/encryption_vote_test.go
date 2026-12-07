package blocks

import (
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// nonceTxWithVotes is an oracle nonce carrying the validator's scheme votes,
// laid out as the nonce service writes them: price, rand, then the two
// length-prefixed votes.
func nonceTxWithVotes(id uint8, height int64, vote1, vote2 []byte) *transactionsDefinition.Transaction {
	tx := nonceTxFor(id, height, 1, 1)
	tx.TxData.OptData = append(tx.TxData.OptData, common.BytesToLenAndBytes(vote1)...)
	tx.TxData.OptData = append(tx.TxData.OptData, common.BytesToLenAndBytes(vote2)...)
	return tx
}

func encCfg(t *testing.T, name string, pub, priv, sig int, paused bool) []byte {
	t.Helper()
	b, err := oqs.GenerateBytesFromParams(name, pub, priv, sig, paused)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func falcon512(t *testing.T, paused bool) []byte {
	return encCfg(t, "Falcon-512", 897, 1281, 752, paused)
}

// falconPadded1024 is these tests' replacement scheme: a fixed-length one,
// as only those can be voted in (stage 3E section 5; it was Falcon-1024).
func falconPadded1024(t *testing.T, paused bool) []byte {
	return encCfg(t, "Falcon-padded-1024", 1793, 2305, 1280, paused)
}
func mayo5(t *testing.T) []byte { return encCfg(t, "MAYO-5", 5554, 40, 964, false) }

// S4-05: votes are read from the signed nonces embedded in the block, and only
// a vote for exactly the proposed config counts.
func TestEncryptionVoteTallyCountsOnlyMatchingVotes(t *testing.T) {
	logger.InitLogger()
	x, y := falcon512(t, true), falconPadded1024(t, true)
	txs := map[byte]*transactionsDefinition.Transaction{
		1: nonceTxWithVotes(1, 100, x, nil),
		2: nonceTxWithVotes(2, 100, x, nil),
		3: nonceTxWithVotes(3, 100, y, nil),
		4: nonceTxWithVotes(4, 100, nil, x), // a secondary-slot vote is not a primary vote
	}
	stake := map[int]int64{1: 10, 2: 20, 3: 40, 4: 80}
	got, err := tallyEncryptionVotes([][]byte{{1}, {2}, {3}, {4}}, true, x, decoderFor(txs, 0),
		func(id int) int64 { return stake[id] }, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got != 30 {
		t.Fatalf("tally = %d, want 30", got)
	}
	if _, err := tallyEncryptionVotes([][]byte{{9}}, true, x, decoderFor(txs, 9), nil, nil); err == nil {
		t.Fatal("an undecodable proof must fail the tally")
	}
}

// Pausing needs a third of the stake; replacing and UN-pausing need two
// thirds. Un-pausing used to need no vote at all.
func TestEncryptionVoteThresholds(t *testing.T) {
	logger.InitLogger()
	live, _ := oqs.FromBytesToEncryptionConfig(falcon512(t, false))
	paused, _ := oqs.FromBytesToEncryptionConfig(falcon512(t, true))
	other, _ := oqs.FromBytesToEncryptionConfig(falconPadded1024(t, true))
	cases := []struct {
		name          string
		parent, next  oqs.ConfigEnc
		staked, total int64
		want          bool
	}{
		{"pause at 1/3", live, paused, 33, 99, true},
		{"pause below 1/3", live, paused, 32, 99, false},
		{"replace at 2/3", paused, other, 66, 99, true},
		{"replace below 2/3", paused, other, 65, 99, false},
		{"unpause below 2/3", paused, live, 65, 99, false},
		{"unpause at 2/3", paused, live, 66, 99, true},
		{"no stake at all", live, paused, 0, 0, false},
	}
	for _, c := range cases {
		if got := voteThresholdMet(c.parent, c.next, c.staked, c.total); got != c.want {
			t.Errorf("%s: got %v want %v", c.name, got, c.want)
		}
	}
}

// S3-06: the shape of a scheme change is judged against the PARENT block's
// config, never the node's globals and never skipped because of IsSyncing.
func TestEncryptionChangeShapeUsesParentConfigEvenWhileSyncing(t *testing.T) {
	logger.InitLogger()
	withTempRegistry(t) // the shape rule reads the retired schemes (stage 3E section 8b)
	common.IsSyncing.Store(true)
	defer common.IsSyncing.Store(false)

	liveParent := blockWithEnc(99, falcon512(t, false), mayo5(t))
	pausedParent := blockWithEnc(99, falcon512(t, true), mayo5(t))

	if _, err := checkEncryptionChangeShape(falconPadded1024(t, true), liveParent, true, 100); err == nil {
		t.Fatal("replacing a live scheme without pausing it first must be rejected")
	}
	if _, err := checkEncryptionChangeShape(falconPadded1024(t, false), pausedParent, true, 100); err == nil {
		t.Fatal("a replacement scheme must start paused")
	}
	if _, err := checkEncryptionChangeShape(mayo5(t), pausedParent, true, 100); err == nil {
		t.Fatal("both slots may not hold the same scheme")
	}
	if _, err := checkEncryptionChangeShape(encCfg(t, "Falcon-padded-1024", 999, 2305, 1280, true), pausedParent, true, 100); err == nil {
		t.Fatal("an invalid config must be rejected")
	}
	changed, err := checkEncryptionChangeShape(falconPadded1024(t, true), pausedParent, true, 100)
	if err != nil || !changed {
		t.Fatalf("a well-formed replacement: changed=%v err=%v", changed, err)
	}
	changed, err = checkEncryptionChangeShape(falcon512(t, false), liveParent, true, 100)
	if err != nil || changed {
		t.Fatalf("the parent's own config is no change: changed=%v err=%v", changed, err)
	}
}

// End to end on the pure core: a change is authorised only by the votes in
// the block's own proofs, weighed by the parent's stake.
func TestEncryptionChangeAuthorisedOnlyByBlockProofs(t *testing.T) {
	logger.InitLogger()
	parent := blockWithEnc(99, falcon512(t, false), mayo5(t))
	pause := falcon512(t, true)
	txs := map[byte]*transactionsDefinition.Transaction{
		1: nonceTxWithVotes(1, 100, pause, nil),
		2: nonceTxWithVotes(2, 100, nil, nil),
	}
	stake := func(id int) int64 { return map[int]int64{1: 40, 2: 60}[id] }
	if err := encryptionChangeAuthorised([][]byte{{1}, {2}}, parent, pause, true, 100, 100, decoderFor(txs, 0), stake, nil); err != nil {
		t.Fatalf("40%% of stake may pause: %v", err)
	}
	if err := encryptionChangeAuthorised([][]byte{{2}}, parent, pause, true, 100, 100, decoderFor(txs, 0), stake, nil); err == nil {
		t.Fatal("a change without votes in the block must be rejected")
	}
}

// GOV-01 (audit 2026-12-04): a slot whose bytes differ from the parent's while
// decoding to the same config (another pause byte) used to pass as "no change"
// - no vote needed - while ProcessBlockEncryption, comparing raw bytes, took it
// for a scheme change: it flushed every node's pool and reset every operator's
// standing scheme vote. One producer could suppress scheme governance. Such a
// header is now invalid; a producer's own check treats it as no change.
func TestEncryptionChangeShapeRejectsAliasedEncoding(t *testing.T) {
	logger.InitLogger()
	alias := func(b []byte, pause byte) []byte {
		out := append([]byte(nil), b...)
		out[len(out)-1] = pause
		return out
	}
	pausedParent := blockWithEnc(99, falcon512(t, true), mayo5(t))
	liveParent := blockWithEnc(99, falcon512(t, false), mayo5(t))
	for _, c := range []struct {
		name    string
		bytes   []byte
		parent  Block
		primary bool
	}{
		{"primary paused, pause byte 2", alias(falcon512(t, true), 2), pausedParent, true},
		// The secondary's pause state is derived from the primary's, so even
		// the canonical bytes 0/1 alias each other in the normal chain state.
		{"secondary (derived paused), pause byte 1", alias(mayo5(t), 1), liveParent, false},
		{"secondary (derived paused), pause byte 7", alias(mayo5(t), 7), liveParent, false},
	} {
		changed, err := checkEncryptionChangeShape(c.bytes, c.parent, c.primary, 100)
		if err == nil || !errors.Is(err, errAliasedEncryption) {
			t.Errorf("%s: changed=%v err=%v, want errAliasedEncryption", c.name, changed, err)
		}
		// A producer checking its own vote: no change, keep the parent's bytes.
		if err := EncryptionChangeRefusal(nil, c.parent, c.bytes, c.primary, 100, common.Address{}); !IsNoChange(err) {
			t.Errorf("%s: producer refusal %v, want no change", c.name, err)
		}
	}
	// The parent's own bytes are still simply no change.
	if changed, err := checkEncryptionChangeShape(mayo5(t), liveParent, false, 100); err != nil || changed {
		t.Fatalf("parent's own secondary bytes: changed=%v err=%v", changed, err)
	}
}
