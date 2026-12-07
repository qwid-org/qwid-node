package services

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/wallet"
)

// AUD5-3A-3 (design section 1c): a failed read of this node's key registry
// is a local fault on the signing decisions - nothing is signed this round,
// the fault is logged at most once a minute, no panic escapes.

// signingFaultPrefixes: the key lists (BK) and the registration records (PR)
// the signing decision reads.
var signingFaultPrefixes = [][2]byte{
	common.PubKeyRegistrationHeightDBPrefix, common.PubKeyBytesMerkleTrieDBPrefix,
}

func TestSigningSlotFault(t *testing.T) {
	withTempDB(t)
	saved := pubkeys.GlobalMerkleTree
	pubkeys.InitPermanentTrie()
	t.Cleanup(func() { pubkeys.GlobalMerkleTree = saved })

	own := bytes.Repeat([]byte{7}, common.PubKeyLength())
	addr, err := common.PubKeyToAddress(own, true)
	if err != nil {
		t.Fatal(err)
	}
	var pk common.PubKey
	if err := pk.Init(own, addr); err != nil {
		t.Skipf("cannot build key: %v", err)
	}
	pk.MainAddress = addr
	if err := blocks.StorePubKey(pk); err != nil {
		t.Fatal(err)
	}
	if err := blocks.StorePubKeyInPatriciaTrie(pk, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
	if slot, ok := SigningSlot(addr, true, own, nil); !ok || !slot {
		t.Fatal("setup: the node's registered key is not found")
	}
	savedWallet := wallet.GetActiveWallet()
	wallet.SetActiveWallet(&wallet.Wallet{MainAddress: addr})
	t.Cleanup(func() { wallet.SetActiveWallet(savedWallet) })

	for _, p := range signingFaultPrefixes {
		pubkeys.InvalidatePubKeyCache(addr.GetBytes())
		restore := database.FailReadsForTest(p)
		func() {
			defer restore()
			defer func() {
				if r := recover(); r != nil {
					t.Fatalf("fault on %s: a panic escaped: %v", p, r)
				}
			}()
			if slot, ok := SigningSlot(addr, true, own, nil); ok || slot {
				t.Errorf("fault on %s: SigningSlot = (%v, %v), want (false, false)", p, slot, ok)
			}
			_, _, err := SigningSlotChecked(addr, true, own, nil)
			if !errors.Is(err, ErrSigningKeyUnreadable) || !errors.Is(err, pubkeys.ErrRegistryRead) {
				t.Errorf("fault on %s: SigningSlotChecked error %v, want ErrSigningKeyUnreadable wrapping the registry read", p, err)
			}
			// ProducerMayTry reads no key registry (stake maturity and the
			// lottery): it must not panic; what it lets through stops at
			// CreateBlockFromNonceMessage's SigningSlotChecked above.
			_ = ProducerMayTry(blocks.Block{}, 1)
		}()
	}
	if slot, ok := SigningSlot(addr, true, own, nil); !ok || !slot {
		t.Fatal("after the fault: the node's registered key is not found")
	}
}

// TestLocalSigningFaultLogIsBounded: one shared line a minute.
func TestLocalSigningFaultLogIsBounded(t *testing.T) {
	if localSigningFaultLogInterval != time.Minute {
		t.Fatalf("interval %v, want a minute", localSigningFaultLogInterval)
	}
	saved := lastLocalSigningFaultLog.Load()
	t.Cleanup(func() { lastLocalSigningFaultLog.Store(saved) })
	lastLocalSigningFaultLog.Store(0)
	cause := errors.New("disk gone")
	if !noteLocalSigningFault(cause) {
		t.Fatal("the first fault was not logged")
	}
	if noteLocalSigningFault(cause) {
		t.Fatal("a second line within the minute was logged")
	}
	lastLocalSigningFaultLog.Store(lastLocalSigningFaultLog.Load() - int64(localSigningFaultLogInterval))
	if !noteLocalSigningFault(cause) {
		t.Fatal("a minute later the fault was not logged")
	}
}
