package transactionsDefinition

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/wallet"
)

// AUD5-3A-2: a failed read of the key registry inside verification is a
// local fault of this node, raised as the stateDB.StorageError panic the
// entry points recover (blocks.GuardLocalFault) - never a verdict.

func TestRaiseRegistryFaultOnlyOnReadErrors(t *testing.T) {
	RaiseRegistryFault(nil)
	RaiseRegistryFault(pubkeys.ErrKeyNotFound)
	RaiseRegistryFault(fmt.Errorf("absent: %w", pubkeys.ErrKeyNotFound))
	RaiseRegistryFault(errors.New("some refusal"))

	readErr := fmt.Errorf("%w: x", pubkeys.ErrRegistryRead)
	defer func() {
		r := recover()
		se, ok := r.(stateDB.StorageError)
		if !ok {
			t.Fatalf("recovered %#v, want a stateDB.StorageError", r)
		}
		if se.Unwrap() != readErr || !errors.Is(se, pubkeys.ErrRegistryRead) {
			t.Fatalf("StorageError carries %v, want the registry read error", se.Unwrap())
		}
	}()
	RaiseRegistryFault(readErr)
	t.Fatal("RaiseRegistryFault returned on a registry read error")
}

// withRegistryDB binds the key registry to a temporary database.
func withRegistryDB(t *testing.T) {
	t.Helper()
	db, err := (&database.BlockchainDB{}).InitPermanent(filepath.Join(t.TempDir(), "blockchain"))
	if err != nil {
		t.Fatal(err)
	}
	savedDB, savedTree := database.MainDB, pubkeys.GlobalMerkleTree
	database.MainDB = db
	pubkeys.GlobalMerkleTree = &pubkeys.MerkleTree{DB: db}
	t.Cleanup(func() {
		database.MainDB, pubkeys.GlobalMerkleTree = savedDB, savedTree
		db.Close()
	})
}

// registerWalletKeys stores both of w's keys under its identity, as a
// genesis registration does (no PR record: height 0, never voidable).
func registerWalletKeys(t *testing.T, w *wallet.Wallet) {
	t.Helper()
	for _, pk := range []common.PubKey{w.Account1.PublicKey, w.Account2.PublicKey} {
		pk.MainAddress = w.MainAddress
		b, err := json.Marshal(pk)
		if err != nil {
			t.Fatal(err)
		}
		if err := database.MainDB.Put(append(common.PubKeyMarshalDBPrefix[:], pk.Address.GetBytes()...), b); err != nil {
			t.Fatal(err)
		}
		if err := pubkeys.AddPubKeyToAddress(pk, w.MainAddress); err != nil {
			t.Fatal(err)
		}
	}
	forgetWalletKeys(w)
}

// forgetWalletKeys drops w's keys from the registry's read cache, so the
// next read goes to the database.
func forgetWalletKeys(w *wallet.Wallet) {
	pubkeys.InvalidatePubKeyCache(w.Account1.PublicKey.Address.GetBytes())
	pubkeys.InvalidatePubKeyCache(w.Account2.PublicKey.Address.GetBytes())
}

// requireStorageErrorPanic runs f with reads of prefix failing and requires
// the StorageError panic carrying ErrRegistryRead.
func requireStorageErrorPanic(t *testing.T, prefix [2]byte, what string, f func()) {
	t.Helper()
	restore := database.FailReadsForTest(prefix)
	defer restore()
	defer func() {
		t.Helper()
		r := recover()
		se, ok := r.(stateDB.StorageError)
		if !ok || !errors.Is(se.Err, pubkeys.ErrRegistryRead) {
			t.Fatalf("%s: recovered %#v, want a StorageError carrying ErrRegistryRead", what, r)
		}
	}()
	f()
	t.Fatalf("%s: returned instead of raising the registry fault", what)
}

func TestVerifyRaisesOnRegistryFault(t *testing.T) {
	w := signingWallet(t)
	withRegistryDB(t)
	registerWalletKeys(t, w)
	tx := plainTx(w)
	tx.TxData.Recipient = common.Address{ByteValue: [common.AddressLength]byte{0xEE, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0A, 0x0B, 0x0C, 0x0D, 0x0E, 0x0F, 0x10, 0x11, 0x12, 0x13}}
	if est := tx.GasUsageEstimate(); est > tx.GasUsage {
		tx.GasUsage = est
	}
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	if err := tx.SignTx(w, true); err != nil {
		t.Fatal(err)
	}
	verify := func() bool {
		c := tx
		return c.Verify(common.SigName(), common.SigName2(), false, false)
	}
	if !verify() {
		t.Fatal("a correctly signed transfer of a registered sender does not verify without a fault")
	}
	for _, p := range [][2]byte{common.PubKeyRegistrationHeightDBPrefix, common.SchemeBreaksDBPrefix,
		common.PubKeyMarshalDBPrefix, common.PubKeyBytesMerkleTrieDBPrefix} {
		forgetWalletKeys(w)
		requireStorageErrorPanic(t, p, "Verify with "+string(p[:])+" failing", func() { verify() })
	}
	if !verify() {
		t.Fatal("the verdict changed after the fault: the transfer no longer verifies")
	}
}

// The readers that feed a verdict or block application raise on a failed
// read; absent stays an answer.
func TestRegistryHelpersRaiseOnReadFault(t *testing.T) {
	w := signingWallet(t)
	withRegistryDB(t)
	registerWalletKeys(t, w)
	fresh := common.Address{ByteValue: [common.AddressLength]byte{0xF1}}
	if !IdentityUnopened(fresh, pubkeys.NoHeightLimit) || IdentityUnopened(w.MainAddress, pubkeys.NoHeightLimit) {
		t.Fatal("IdentityUnopened answers changed without a fault")
	}
	keyID := w.Account1.PublicKey.Address
	if !keyInForceFor(keyID, w.MainAddress, pubkeys.NoHeightLimit) {
		t.Fatal("keyInForceFor: the registered key is not in force without a fault")
	}
	if retired, err := pubkeys.SchemeRetiredAsOf("OLD", pubkeys.NoHeightLimit); err != nil || retired {
		t.Fatalf("SchemeRetiredAsOf without a fault: (%v, %v)", retired, err)
	}
	bk, pr := common.PubKeyBytesMerkleTrieDBPrefix, common.PubKeyRegistrationHeightDBPrefix
	requireStorageErrorPanic(t, bk, "IdentityUnopened", func() { IdentityUnopened(w.MainAddress, pubkeys.NoHeightLimit) })
	requireStorageErrorPanic(t, bk, "hasSpareCover", func() { hasSpareCover(w.MainAddress, common.SigName(), common.SigName2(), pubkeys.NoHeightLimit) })
	requireStorageErrorPanic(t, pr, "keyInForceFor", func() { keyInForceFor(keyID, w.MainAddress, pubkeys.NoHeightLimit) })
	requireStorageErrorPanic(t, pr, "KeyRegistrationDead", func() {
		tx := plainTx(w)
		tx.TxData.Pubkey = w.Account1.PublicKey
		_ = KeyRegistrationDead(tx, pubkeys.NoHeightLimit, false, false)
	})
	requireStorageErrorPanic(t, common.RetiredSchemesDBPrefix, "addressRevealSchemeRefusal", func() {
		_ = addressRevealSchemeRefusal("OLD", common.SigName(), common.SigName2(), pubkeys.NoHeightLimit)
	})
}
