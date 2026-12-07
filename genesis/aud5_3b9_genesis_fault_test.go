package genesis

import (
	"encoding/hex"
	"errors"
	"runtime"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
)

// AUD5-3B-9 (design section 5 item 8, m-6): genesis creation's Verify calls
// run under blocks.GuardLocalFault; a registry fault is an error naming the
// key registry, never a raw panic.
func TestGenesisVerifyUnderRegistryFault(t *testing.T) {
	ok, err := guardedVerify("x", func() bool { panic(stateDB.StorageError{Err: errors.New("disk")}) })
	if ok || !errors.Is(err, blocks.ErrLocalStorage) || !strings.Contains(err.Error(), "cannot read the key registry") {
		t.Fatalf("guardedVerify under a fault: %v %v", ok, err)
	}
	if ok, err := guardedVerify("x", func() bool { return true }); !ok || err != nil {
		t.Fatalf("guardedVerify without a fault: %v %v", ok, err)
	}

	logger.InitLogger()
	w := genesisTestWallet(t)
	first, second := hex.EncodeToString(w.Account1.PublicKey.GetBytes()), hex.EncodeToString(w.Account2.PublicKey.GetBytes())
	common.ClearChainTagForTest(t)
	ordinary := common.IdentityAddress(common.Address{ByteValue: [common.AddressLength]byte{7}}, common.Address{ByteValue: [common.AddressLength]byte{8}})
	g := signableConfig(t, first, second, ordinary)
	if _, err := SignConfig(&g, w); err != nil {
		t.Fatal(err)
	}
	op, _, err := deriveGenesisIdentities(g)
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyAsNode(g, op); err != nil {
		t.Fatalf("setup: the signed config does not verify: %v", err)
	}
	// The registry reads made inside the transaction's and the header's
	// signature checks fail; the registration before them reads normally.
	for _, under := range []string{"VerifyGenesis", "(*BaseHeader).Verify"} {
		hits := 0
		restore := database.FailReadsWhereForTest(func(key []byte) bool {
			if len(key) < 2 || key[0] != 'P' || !stackHas(under) {
				return false
			}
			hits++
			return true
		})
		err = verifyAsNode(g, op)
		restore()
		if hits == 0 {
			t.Fatalf("%s: no registry read was failed", under)
		}
		if !errors.Is(err, blocks.ErrLocalStorage) || !strings.Contains(err.Error(), "cannot read the key registry") {
			t.Fatalf("%s: verifyAsNode under a registry fault: %v", under, err)
		}
	}
	if err := verifyAsNode(g, op); err != nil {
		t.Fatalf("the config no longer verifies after the faults: %v", err)
	}
}

// stackHas reports whether a function whose name contains fn is on the
// calling goroutine's stack.
func stackHas(fn string) bool {
	pcs := make([]uintptr, 64)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs)])
	for {
		f, more := frames.Next()
		if strings.Contains(f.Function, fn) {
			return true
		}
		if !more {
			return false
		}
	}
}
