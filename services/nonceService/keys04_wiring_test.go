package nonceServices

import (
	"github.com/qwid-org/qwid-node/internal/testkeys"
	"path/filepath"
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Final fix wave N4/N5: the KEYS-04 entry point end to end - OnMessage's call
// admitNonce(..., countsOnTip(&tx, h, tipHash)) - with real keys registered in
// a key registry and a parent stored in the database, so a wrong height, tip
// or predicate wiring fails here rather than passing the slot-logic tests.

type wiringKey struct {
	s    oqs.Signature
	pub  []byte
	addr common.Address
}

func newWiringKey(t *testing.T, primary bool) wiringKey {
	t.Helper()
	name := common.SigName()
	if !primary {
		name = common.SigName2()
	}
	var k wiringKey
	if err := k.s.Init(name, nil); err != nil {
		t.Skipf("liboqs unavailable: %v", err)
	}
	var err error
	if k.pub, err = k.s.GenerateKeyPair(); err != nil {
		t.Fatal(err)
	}
	if k.addr, err = testkeys.ID(k.pub, primary); err != nil {
		t.Fatal(err)
	}
	return k
}

func registerWiringKey(t *testing.T, k wiringKey, identity common.Address, primary bool) {
	t.Helper()
	var pk common.PubKey
	if err := testkeys.Init(&pk, k.pub, identity); err != nil {
		t.Fatal(err)
	}
	pk.Primary, pk.Address, pk.MainAddress = primary, k.addr, identity
	if err := blocks.RegisterGenesisKey(pk, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
}

// wiringChain is a fresh database with a validator identity holding both keys
// (the spare an eligible second factor) and a stored tip at height 99.
func wiringChain(t *testing.T) (primary, spare wiringKey, identity common.Address, tipHash []byte) {
	t.Helper()
	logger.InitLogger()
	common.SetChainTagForTest(t, [32]byte{0x23, 0x04})
	db := &database.BlockchainDB{}
	pdb, err := db.InitPermanent(filepath.Join(t.TempDir(), "blockchain"))
	if err != nil {
		t.Skipf("RocksDB unavailable: %v", err)
	}
	savedDB, savedTree := database.MainDB, pubkeys.GlobalMerkleTree
	database.MainDB = pdb
	pubkeys.InitPermanentTrie()
	t.Cleanup(func() {
		pdb.Close()
		database.MainDB, pubkeys.GlobalMerkleTree = savedDB, savedTree
	})
	primary, spare = newWiringKey(t, true), newWiringKey(t, false)
	identity.ByteValue[common.AddressLength-1] = 0x5A
	registerWiringKey(t, primary, identity, true)
	registerWiringKey(t, spare, identity, false)

	enc1, err := oqs.GenerateBytesFromParams(common.SigName(), common.PubKeyLength(), common.PrivateKeyLength(), common.SignatureLength(), false)
	if err != nil {
		t.Fatal(err)
	}
	enc2, err := oqs.GenerateBytesFromParams(common.SigName2(), common.PubKeyLength2(), common.PrivateKeyLength2(), common.SignatureLength2(), true)
	if err != nil {
		t.Fatal(err)
	}
	tip := blocks.Block{BaseBlock: blocks.BaseBlock{
		BaseHeader: blocks.BaseHeader{Height: 99, Encryption1: enc1, Encryption2: enc2},
		Supply:     1_000_000_000_000,
	}}
	// A block round-trips through StoreBlock/LoadBlock only with a header
	// signature.
	if tip.BaseBlock.BaseHeader.Signature, err = common.GetSignatureFromBytes([]byte{0, 1, 2, 3}, identity); err != nil {
		t.Fatal(err)
	}
	if tip.BlockHash, err = tip.CalcBlockHash(); err != nil {
		t.Fatal(err)
	}
	if err := tip.StoreBlock(); err != nil {
		t.Fatal(err)
	}
	if tipHash, err = blocks.LoadHashOfBlock(99); err != nil {
		t.Fatal(err)
	}
	return primary, spare, identity, tipHash
}

// wiringNonce is identity's nonce for height 100 on tipHash, signed by
// primary; with spare given, it carries spare's second signature.
func wiringNonce(t *testing.T, identity common.Address, tipHash []byte, now, price int64, primary wiringKey, spare *wiringKey) transactionsDefinition.Transaction {
	t.Helper()
	opt := append(common.GetByteInt64(100), tipHash...)
	opt = append(opt, common.GetByteInt64(price)...)
	opt = append(opt, common.GetByteInt64(0)...)
	opt = append(opt, common.BytesToLenAndBytes(nil)...)
	opt = append(opt, common.BytesToLenAndBytes(nil)...)
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: identity, SendingTime: now},
		TxData:  transactionsDefinition.TxData{Recipient: common.GetDelegatedAccountAddress(1), OptData: opt},
		Height:  100,
	}
	if spare != nil {
		msg, err := transactionsDefinition.NonceSecondSignatureMessage(tx)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := spare.s.Sign(msg)
		if err != nil {
			t.Fatal(err)
		}
		if err := transactionsDefinition.SetNonceSecondSignature(&tx, append([]byte{1}, raw...)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	msg, err := common.SigningMessage(common.KindNonce, tx.Hash.GetBytes())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := primary.s.Sign(msg)
	if err != nil {
		t.Fatal(err)
	}
	sig, err := common.GetSignatureFromBytes(append([]byte{0}, raw...), primary.addr)
	if err != nil {
		t.Fatal(err)
	}
	tx.Signature = sig
	return tx
}

func admitAsOnMessage(tx *transactionsDefinition.Transaction, tipHash []byte, self common.Address, now int64) slotClaim {
	var nonceHash [32]byte
	copy(nonceHash[:], tx.GetHash().GetBytes())
	const h = 99
	return admitNonce(roleValidator, tx, tipHash, nonceHash, tx.GetSenderAddress(), self,
		tx.TxParam.SendingTime, now, tx.GetHeight(), h, countsOnTip(tx, h, tipHash))
}

func TestKEYS04WiringWithRealKeysAndAStoredParent(t *testing.T) {
	resetSeenNonces()
	defer resetSeenNonces()
	primary, spare, identity, tipHash := wiringChain(t)
	var self common.Address
	self.ByteValue[0] = 0xEE
	now := common.GetCurrentTimeStampInSecond()

	// What a forger of the primary sends first: one signature only.
	forged := wiringNonce(t, identity, tipHash, now, 1, primary, nil)
	real := wiringNonce(t, identity, tipHash, now, 2, primary, &spare)
	for name, n := range map[string]transactionsDefinition.Transaction{"forged": forged, "real": real} {
		if !n.VerifyNonce(common.SigName(), common.SigName2(), false, true) {
			t.Fatalf("setup: the %s nonce does not verify", name)
		}
	}
	if countsOnTip(&forged, 99, tipHash)() || !countsOnTip(&real, 99, tipHash)() {
		t.Fatal("countsOnTip on the stored tip: want the one-signature nonce not counting and the dual-signed one counting")
	}
	if got := admitAsOnMessage(&forged, tipHash, self, now); got != slotActs {
		t.Fatalf("the forged one-signature nonce first: %v, want acted on", got)
	}
	if got := admitAsOnMessage(&real, tipHash, self, now); got != slotReplaces {
		t.Fatalf("the real dual-signed nonce after it: %v, want it to replace the forged one", got)
	}
	again := wiringNonce(t, identity, tipHash, now, 3, primary, &spare)
	if got := admitAsOnMessage(&again, tipHash, self, now); got != slotRefused {
		t.Fatalf("a further counting nonce: %v, want refused (a counting nonce is final)", got)
	}
}

// N5: once a slot holds a non-counting nonce, a further primary-signed nonce
// without a second-signature field is refused before the predicate runs - it
// cannot count - so a stream of them costs no block load or signature check.
func TestKEYS04NonCountingSlotRefusesUnshapedNoncesUnjudged(t *testing.T) {
	resetSeenNonces()
	defer resetSeenNonces()
	primary, spare, identity, tipHash := wiringChain(t)
	var self common.Address
	self.ByteValue[0] = 0xEE
	now := common.GetCurrentTimeStampInSecond()
	first := wiringNonce(t, identity, tipHash, now, 1, primary, nil)
	if got := admitAsOnMessage(&first, tipHash, self, now); got != slotActs {
		t.Fatalf("setup: the first nonce: %v", got)
	}
	judged := false
	probe := func() bool { judged = true; return true }
	unshaped := wiringNonce(t, identity, tipHash, now, 4, primary, nil)
	var h [32]byte
	copy(h[:], unshaped.GetHash().GetBytes())
	if got := admitNonce(roleValidator, &unshaped, tipHash, h, identity, self, now, now, 100, 99, probe); got != slotRefused {
		t.Fatalf("a primary-signed nonce without a second signature for a non-counting slot: %v, want refused", got)
	}
	if judged {
		t.Fatal("the predicate ran for a nonce that cannot count")
	}
	shaped := wiringNonce(t, identity, tipHash, now, 5, primary, &spare)
	copy(h[:], shaped.GetHash().GetBytes())
	if got := admitNonce(roleValidator, &shaped, tipHash, h, identity, self, now, now, 100, 99, probe); got != slotReplaces || !judged {
		t.Fatalf("a nonce with a second signature for a non-counting slot: %v (judged %v), want judged and replacing", got, judged)
	}
}

// N5: the tip is loaded once per height and hash, and a block of another
// hash at the height (after a rewind) is never served from the cache.
func TestTipBlockCacheFollowsTheHash(t *testing.T) {
	_, _, _, tipHash := wiringChain(t)
	b, err := tipBlock(99, tipHash)
	if err != nil || b.GetHeader().Height != 99 {
		t.Fatalf("tip: %v", err)
	}
	if err := blocks.RemoveBlockFromDB(99); err != nil {
		t.Fatal(err)
	}
	if _, err := tipBlock(99, tipHash); err != nil {
		t.Fatalf("the cached tip of the same hash was not served: %v", err)
	}
	other := append([]byte{}, tipHash...)
	other[0] ^= 0xFF
	if _, err := tipBlock(99, other); err == nil {
		t.Fatal("a tip of another hash was served from the cache")
	}
}
