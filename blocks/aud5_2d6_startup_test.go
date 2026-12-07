package blocks

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Stage 2D, Task 6 (T10): start-up reads O(1) keys of the EVM store, and the
// state dump lists the overlay's changes instead of every slot.

// countingBackend counts the reads of the EVM store, per kind and prefix.
type countingBackend struct {
	stateDB.Backend
	gets, lists int
	byPrefix    map[string]int
}

func (c *countingBackend) GetOptional(key []byte) ([]byte, bool, error) {
	c.gets++
	c.byPrefix[string(key[:2])]++
	return c.Backend.GetOptional(key)
}

func (c *countingBackend) KeysAfter(prefix, after []byte, limit int) ([][]byte, error) {
	c.lists++
	c.byPrefix[string(prefix[:2])]++
	return c.Backend.KeysAfter(prefix, after, limit)
}

func slotOf(i int) common.Hash {
	var h common.Hash
	h[0] = 0x51
	h[28], h[29], h[30], h[31] = byte(i>>24), byte(i>>16), byte(i>>8), byte(i)
	return h
}

// evmContract is an address with a nonce and n slots in the overlay.
func evmContract(t *testing.T, marker byte, n int) common.Address {
	t.Helper()
	a := testAddress(marker)
	a.ByteValue[0] = 0xEC
	StateMutex.Lock()
	defer StateMutex.Unlock()
	State.SetNonce(a, 1)
	for i := 1; i <= n; i++ {
		State.SetState(a, slotOf(i), slotOf(i+1))
	}
	return a
}

// TestStartUpReadsO1: with 10^5 slots persisted, opening the EVM state reads
// at most 4 keys and lists none, and the EVM share of a start-up height
// check (CanRewindEVMState, EVMRootAt, VerifyStateCommitWithEVMRoot at E)
// reads no slot (ES) and no storage-tree node (EN).
func TestStartUpReadsO1(t *testing.T) {
	switchDB(t)
	storeNative(t, 0)
	if err := PersistEVMState(0); err != nil {
		t.Fatal(err)
	}
	evmContract(t, 1, 100_000)
	storeNative(t, 1)
	if err := PersistEVMState(1); err != nil {
		t.Fatal(err)
	}

	cb := &countingBackend{Backend: stateDB.NewDBBackend(database.MainDB), byPrefix: map[string]int{}}
	savedDB, savedHook := database.MainDB, testEVMBackend
	database.MainDB, testEVMBackend = nil, func() stateDB.Backend { return cb }
	InitStateDB()
	database.MainDB, testEVMBackend = savedDB, savedHook
	if cb.gets > 4 || cb.lists != 0 {
		t.Fatalf("InitStateDB: %d reads, %d listings (%v), want at most 4 and none", cb.gets, cb.lists, cb.byPrefix)
	}
	if State.Height() != 1 {
		t.Fatalf("E = %d, want 1", State.Height())
	}

	cb.byPrefix = map[string]int{}
	if err := CanRewindEVMState(1); err != nil {
		t.Fatal(err)
	}
	root, err := EVMRootAt(1)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyStateCommitWithEVMRoot(1, root); err != nil {
		t.Fatal(err)
	}
	for _, p := range [][2]byte{common.EVMSlotDBPrefix, common.EVMStorageNodeDBPrefix} {
		if n := cb.byPrefix[string(p[:])]; n != 0 {
			t.Fatalf("the start-up check of E read %d %s keys (%v)", n, p[:], cb.byPrefix)
		}
	}
	if errs := stateDB.CheckStore(stateDB.NewDBBackend(database.MainDB)); len(errs) != 0 {
		t.Fatalf("CheckStore on 10^5 slots: %v", errs)
	}
}

// TestStateDumpListsChangedKeys: with QWID_STATE_DUMP_DIR set, the dump
// holds the evmRoot and the overlay's changed slot and record keys, not
// every slot.
func TestStateDumpListsChangedKeys(t *testing.T) {
	switchDB(t)
	storeNative(t, 0)
	if err := PersistEVMState(0); err != nil {
		t.Fatal(err)
	}
	a := evmContract(t, 2, 50)
	storeNative(t, 1)
	if err := PersistEVMState(1); err != nil {
		t.Fatal(err)
	}
	b := evmContract(t, 3, 0) // a new record: nonce 1, no slot
	StateMutex.Lock()
	State.SetState(a, slotOf(7), common.Hash{}) // a slot deleted
	State.SetState(a, slotOf(60), slotOf(61))   // a slot added
	StateMutex.Unlock()

	dir := t.TempDir()
	t.Setenv("QWID_STATE_DUMP_DIR", dir)
	dumpStateIfAsked(2, false)
	out, err := os.ReadFile(filepath.Join(dir, "state-2.txt"))
	if err != nil {
		t.Fatal(err)
	}
	slotKey := func(addr common.Address, k common.Hash) string {
		return hex.EncodeToString(append(append(append([]byte{}, common.EVMSlotDBPrefix[:]...), addr.GetBytes()...), k[:]...))
	}
	recKey := func(addr common.Address) string {
		return hex.EncodeToString(append(append([]byte{}, common.EVMRecordDBPrefix[:]...), addr.GetBytes()...))
	}
	root := lockedEVMRoot(t)
	for _, want := range []string{"evmRoot " + hex.EncodeToString(root[:]), slotKey(a, slotOf(7)), slotKey(a, slotOf(60)), recKey(a), recKey(b)} {
		if !strings.Contains(string(out), want) {
			t.Fatalf("the dump lacks %s:\n%s", want, out)
		}
	}
	if strings.Contains(string(out), slotKey(a, slotOf(8))) {
		t.Fatalf("the dump lists an unchanged slot:\n%s", out)
	}
	if n := bytes.Count(out, []byte("\nslot ")); n != 2 {
		t.Fatalf("%d slot lines, want 2:\n%s", n, out)
	}
	again := filepath.Join(dir, "again")
	t.Setenv("QWID_STATE_DUMP_DIR", again)
	dumpStateIfAsked(2, false)
	out2, err := os.ReadFile(filepath.Join(again, "state-2.txt"))
	if err != nil || !bytes.Equal(out, out2) {
		t.Fatal(fmt.Sprint("two dumps of one state differ: ", err))
	}
}

// TestStoredDeployCarriesItsContract (fix round 1, M-2): cmd/scanChain tells
// a same-block deploy before a DEX order from the stored body of the deploy,
// whose ContractAddress block application writes: it must be the token.
func TestStoredDeployCarriesItsContract(t *testing.T) {
	c := newSwitchChain(t)
	c.sealParent(t)
	r := applyDexTrade(t, c.opA, c.x, c.parent, nil, 1)
	deploy := r.txs[0][0]
	stored, err := transactionsDefinition.LoadFromDBPoolTx(common.TransactionDBPrefix[:], deploy.Hash.GetBytes())
	if err != nil {
		t.Fatal(err)
	}
	if stored.TxData.Recipient != common.EmptyAddress() || stored.ContractAddress.ByteValue != r.token.ByteValue {
		t.Fatalf("the stored deploy names contract %x, the token is %x", stored.ContractAddress.GetBytes(), r.token.GetBytes())
	}
}
