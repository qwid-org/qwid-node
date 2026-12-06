package blocks

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/crypto"
	"github.com/qwid-org/qwid-node/crypto/blake2b"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Stage 2D, Task 5 (the switch): the EVM state lives in the per-key store;
// the state root's EVM section is the contract-tree root; a persist point is
// one batch written last and carrying SC; a rewind is checked before the
// native loads and replays no transaction journal; a failed read is a local
// fault, never the block's.

// ---------------------------------------------------------------- fixtures

// switchDB opens a temporary database and binds the EVM state to it.
func switchDB(t *testing.T) {
	t.Helper()
	withBalanceTestDB(t)
	InitStateDB()
	initNativeAccountsBlocks()
	initTestStaking()
	account.DexAccounts = account.DexAccountsType{AllDexAccounts: map[[common.AddressLength]byte]account.DexAccount{}}
}

// storeNative stores the accounts, staking and DEX snapshots of h.
func storeNative(t *testing.T, h int64) {
	t.Helper()
	for _, store := range []func(int64) error{account.StoreAccounts, account.StoreStakingAccounts, account.StoreDexAccounts} {
		if err := store(h); err != nil {
			t.Fatal(err)
		}
	}
}

// loadNative loads the accounts, staking and DEX snapshots of h.
func loadNative(t *testing.T, h int64) {
	t.Helper()
	for _, load := range []func(int64) error{account.LoadAccounts, account.LoadStakingAccounts, account.LoadDexAccounts} {
		if err := load(h); err != nil {
			t.Fatal(err)
		}
	}
}

// evmKeys is every stored E* and SC key with its value.
func evmKeys(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, p := range [][2]byte{common.EVMSlotDBPrefix, common.EVMRecordDBPrefix, common.EVMCodeDBPrefix,
		common.EVMStorageNodeDBPrefix, common.EVMContractNodeDBPrefix, common.EVMTokenIndexDBPrefix,
		common.EVMUndoDBPrefix, common.EVMMetaDBPrefix, common.StateCommitDBPrefix} {
		keys, err := database.MainDB.LoadAllKeys(p[:])
		if err != nil {
			t.Fatal(err)
		}
		for _, k := range keys {
			v, err := database.MainDB.Get(k)
			if err != nil {
				t.Fatal(err)
			}
			out[string(k)] = string(v)
		}
	}
	return out
}

func stored(t *testing.T, key []byte) bool {
	t.Helper()
	_, found, err := database.MainDB.GetOptional(key)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func recordKeyOf(a common.Address) []byte {
	return append(append([]byte{}, common.EVMRecordDBPrefix[:]...), a.GetBytes()...)
}

func lockedEVMRoot(t *testing.T) common.Hash {
	t.Helper()
	StateMutex.Lock()
	defer StateMutex.Unlock()
	r, err := State.EVMRoot()
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// replaceFatal makes EVMStateFatal record its message instead of stopping.
func replaceFatal(t *testing.T) *[]string {
	t.Helper()
	msgs := &[]string{}
	saved := EVMStateFatal
	EVMStateFatal = func(msg string) { *msgs = append(*msgs, msg) }
	t.Cleanup(func() { EVMStateFatal = saved })
	return msgs
}

// recordingHash is a hash.Hash that keeps what it was given.
type recordingHash struct{ bytes.Buffer }

func (r *recordingHash) Sum(b []byte) []byte { return append(b, r.Bytes()...) }
func (r *recordingHash) Size() int           { return 0 }
func (r *recordingHash) BlockSize() int      { return 1 }

// faultyBackend fails GetOptional for one key, and, while armed, for every
// key under prefix.
type faultyBackend struct {
	stateDB.Backend
	key    []byte
	prefix []byte
	armed  bool
	reads  int
}

func (f *faultyBackend) GetOptional(key []byte) ([]byte, bool, error) {
	if (f.key != nil && bytes.Equal(key, f.key)) || (f.armed && f.prefix != nil && bytes.HasPrefix(key, f.prefix)) {
		f.reads++
		return nil, false, fmt.Errorf("injected read fault on %x", key)
	}
	return f.Backend.GetOptional(key)
}

// useFaultyBackend reopens the EVM state over the database with a read fault
// on key.
func useFaultyBackend(t *testing.T, key []byte) *faultyBackend {
	t.Helper()
	fb := &faultyBackend{Backend: stateDB.NewDBBackend(database.MainDB), key: key}
	st, err := stateDB.OpenStateDB(fb)
	if err != nil {
		t.Fatal(err)
	}
	StateMutex.Lock()
	State = st
	StateMutex.Unlock()
	return fb
}

// switchChain is a node state with operator A producing for delegated
// account 1 and a funded, registered sender x; sealParent stores the parent
// block of p-1 at p-2 with every snapshot and its persist point.
type switchChain struct {
	opA, x stageBKey
	p      int64
	parent Block
}

func newSwitchChain(t *testing.T) *switchChain {
	t.Helper()
	logger.InitLogger()
	opA := registeredStageBKey(t) // opens the test database
	x := anotherRegisteredKey(t)
	savedTree := transactionsPool.GlobalMerkleTree
	transactionsPool.InitPermanentTrie()
	t.Cleanup(func() { transactionsPool.GlobalMerkleTree = savedTree })
	InitStateDB()
	freshMainPool(t)
	withFreshHeldPools(t)
	initTestAccounts()
	initTestStaking()
	account.DexAccounts = account.DexAccountsType{AllDexAccounts: map[[common.AddressLength]byte]account.DexAccount{}}
	setBalance(x.addr, 1_000_000_000_000)
	if err := account.Stake(opA.addr.GetBytes(), common.MinStakingForNode, 40, 1, 1, true); err != nil {
		t.Fatal(err)
	}
	applyOperatorChanges(40)
	account.ResetOperatorTriggers()
	return &switchChain{opA: opA, x: x, p: 100_000}
}

func (c *switchChain) sealParent(t *testing.T) {
	t.Helper()
	staked, rewarded := GetSupplyInStakedAccounts()
	grand := parentAt(t, c.p-2)
	grand.BaseBlock.Supply = GetSupplyInAccounts() + staked + rewarded
	grand.BaseBlock.BaseHeader.Difficulty = 1
	grand.BaseBlock.BlockTimeStamp = common.GetCurrentTimeStampInSecond() - 600
	grand.BaseBlock.RandMix = common.GetHashFromBytes([]byte(strings.Repeat("m", 32)))
	grand.BaseBlock.PriceOracleData, grand.BaseBlock.RandOracleData = []byte{}, []byte{}
	var err error
	if grand.BlockHash, err = grand.CalcBlockHash(); err != nil {
		t.Fatal(err)
	}
	if err := grand.StoreBlock(); err != nil {
		t.Fatal(err)
	}
	storeNative(t, c.p-2)
	if err := PersistEVMState(c.p - 2); err != nil {
		t.Fatal(err)
	}
	c.parent = grand
}

// signed is a transaction of x at height p-2.
func (c *switchChain) signed(t *testing.T, recipient common.Address, optData []byte, gas, nonce int64) transactionsDefinition.Transaction {
	t.Helper()
	tx := transactionsDefinition.Transaction{
		TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: c.x.addr, SendingTime: 1, Nonce: nonce},
		TxData:  transactionsDefinition.TxData{Recipient: recipient, OptData: optData},
		Height:  c.p - 2, GasPrice: 1, GasUsage: gas,
	}
	c.x.sign(t, &tx)
	return tx
}

// deployDirect deploys runtime from x outside any block.
func (c *switchChain) deployDirect(t *testing.T, runtime []byte, nonce int64) common.Address {
	t.Helper()
	initCode := append([]byte{0x60, byte(len(runtime)), 0x60, 0x0c, 0x60, 0x00, 0x39, 0x60, byte(len(runtime)), 0x60, 0x00, 0xf3}, runtime...)
	_, _, addr, _, err := EvaluateSC(evmDeployTx(c.x.addr, initCode, 1_000_000, nonce), Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: c.p - 3}}})
	if err != nil {
		t.Fatalf("deploy: %v", err)
	}
	return addr
}

// notJudged fails when tx was ban-counted, blocked or dropped from the pool.
func notJudged(t *testing.T, tx transactionsDefinition.Transaction) {
	t.Helper()
	if transactionsDefinition.CheckFromDBPoolTx(common.BadTransactionDBPrefix[:], tx.Hash.GetBytes()) {
		t.Fatal("the transaction was recorded as bad")
	}
	if !transactionsPool.PoolsTx.TransactionExists(tx.Hash.GetBytes()) {
		t.Fatal("the transaction left the pool")
	}
}

// ---------------------------------------------------------------- tests

func TestStateRootEVMSectionIsTheTreeRoot(t *testing.T) {
	logger.InitLogger()
	switchDB(t)
	a := testAddress(0x51)
	setBalance(a, 77)
	expected := func(evmRoot common.Hash) common.Hash {
		var native recordingHash
		writeNativeSections(rootWriter{h: &native}, 5)
		h, err := blake2b.New256(nil)
		if err != nil {
			t.Fatal(err)
		}
		h.Write(native.Bytes())
		h.Write(common.GetByteInt64(3))
		h.Write([]byte("evm"))
		h.Write(common.GetByteInt64(32))
		h.Write(evmRoot[:])
		return common.GetHashFromBytes(h.Sum(nil))
	}
	evmRoot := lockedEVMRoot(t)
	if evmRoot != (common.Hash{}) {
		t.Fatalf("the empty EVM state has root %x, want 32 zero bytes", evmRoot)
	}
	if got := stateRootNow(t, 5); got != expected(evmRoot) {
		t.Fatal("the state root of an empty EVM state is not the native sections followed by the EVM root")
	}
	StateMutex.Lock()
	State.SetNonce(a, 3)
	State.SetState(a, common.Hash{1}, common.Hash{2})
	State.ResetTransient()
	StateMutex.Unlock()
	evmRoot = lockedEVMRoot(t)
	if evmRoot == (common.Hash{}) {
		t.Fatal("a non-default record left the EVM root empty")
	}
	if got := stateRootNow(t, 5); got != expected(evmRoot) {
		t.Fatal("the state root's EVM section is not the contract-tree root")
	}
}

func TestExistenceRule(t *testing.T) {
	logger.InitLogger()
	sender := evmTestSender(t)
	initTestStaking()
	account.DexAccounts = account.DexAccountsType{AllDexAccounts: map[[common.AddressLength]byte]account.DexAccount{}}
	var precompile common.Address
	precompile.ByteValue[common.AddressLength-2] = 0x01 // 0x...0100, the price oracle
	fresh := testAddress(0x5A)
	before := lockedEVMRoot(t)

	call := evmDeployTx(sender, []byte{0x01}, 100_000, 1)
	call.TxData.Recipient = precompile
	pay := evmDeployTx(sender, []byte{0x01}, 100_000, 2)
	pay.TxData.Recipient, pay.TxData.Amount = fresh, 1_000
	ivPool(t, &call)
	ivPool(t, &pay)
	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 11}, BlockTimeStamp: 1_700_000_000},
		TransactionsHashes: []common.Hash{call.Hash, pay.Hash}}
	if ok, _, _, _, _ := EvaluateSCForBlock(bl); !ok {
		t.Fatal("the block failed")
	}
	if balanceOf(t, fresh) != 1_000 {
		t.Fatal("the value CALL did not pay the fresh address")
	}
	if after := lockedEVMRoot(t); after != before {
		t.Fatalf("a CALL to a precompile or a fresh address changed the EVM root: %x -> %x", before, after)
	}
	storeNative(t, 11)
	if err := PersistEVMState(11); err != nil {
		t.Fatal(err)
	}
	for _, a := range []common.Address{precompile, fresh} {
		if stored(t, recordKeyOf(a)) {
			t.Fatalf("%s has a record", a.GetHex())
		}
	}

	_, _, contract, _, err := EvaluateSC(evmDeployTx(sender, deployRuntime([]byte{0x00}), 1_000_000, 3), bl)
	if err != nil {
		t.Fatal(err)
	}
	storeNative(t, 12)
	if err := PersistEVMState(12); err != nil {
		t.Fatal(err)
	}
	StateMutex.Lock()
	defer StateMutex.Unlock()
	if !stored(t, recordKeyOf(sender)) || State.GetNonce(sender) != 1 || !State.Exist(sender) {
		t.Fatalf("the deploying EOA: record %v, nonce %d, want a record with nonce 1", stored(t, recordKeyOf(sender)), State.GetNonce(sender))
	}
	if !stored(t, recordKeyOf(contract)) || State.GetNonce(contract) != 1 || State.GetCodeHash(contract) != crypto.Keccak256Hash([]byte{0x00}) || !State.Exist(contract) {
		t.Fatal("the created contract has no record with nonce 1 and its code hash")
	}
	if State.Exist(precompile) || State.Exist(fresh) {
		t.Fatal("a precompile or a paid fresh address exists in the EVM state")
	}
}

func TestPersistIsLastAndCarriesSC(t *testing.T) {
	logger.InitLogger()
	switchDB(t)
	a := testAddress(0x52)
	StateMutex.Lock()
	State.SetNonce(a, 1)
	State.ResetTransient()
	StateMutex.Unlock()
	storeNative(t, 3)
	if err := PersistEVMState(3); err != nil {
		t.Fatal(err)
	}
	sc, err := database.MainDB.Get(stateCommitKey(3))
	if err != nil {
		t.Fatal(err)
	}
	if root := stateRootNow(t, 3); !bytes.Equal(sc, root.GetBytes()) {
		t.Fatal("SC+3 is not the state root of 3")
	}

	StateMutex.Lock()
	State.SetNonce(a, 2)
	State.ResetTransient()
	StateMutex.Unlock()
	storeNative(t, 4)
	snapshot := evmKeys(t)
	hookRan := false
	restore := database.SetBatchFaultForTest(func(tag string) database.BatchFault {
		if tag == stateDB.PersistBatchTag {
			hookRan = true
			return database.BatchFaultBeforeWrite
		}
		return database.BatchFaultNone
	})
	t.Cleanup(restore)
	msgs := replaceFatal(t)
	PersistEVMStateOrDie(4)
	restore()
	if !hookRan {
		t.Fatal("the fault hook never ran: the persist wrote no tagged batch")
	}
	if len(*msgs) != 1 || !strings.Contains((*msgs)[0], "4") {
		t.Fatalf("a failed persist reached EVMStateFatal with %q, want one message naming height 4", *msgs)
	}
	if stored(t, stateCommitKey(4)) {
		t.Fatal("SC+4 exists after a failed persist")
	}
	after := evmKeys(t)
	if len(after) != len(snapshot) {
		t.Fatalf("a failed persist changed the stored EVM keys: %d -> %d", len(snapshot), len(after))
	}
	for k, v := range snapshot {
		if after[k] != v {
			t.Fatalf("a failed persist changed key %x", k)
		}
	}
}

func TestRewindOrder(t *testing.T) {
	logger.InitLogger()
	sender := evmTestSender(t)
	initTestStaking()
	account.DexAccounts = account.DexAccountsType{AllDexAccounts: map[[common.AddressLength]byte]account.DexAccount{}}
	storeNative(t, 2)
	if err := PersistEVMState(2); err != nil {
		t.Fatal(err)
	}

	// A refusal comes before the native loads and touches nothing.
	beforeAcc := account.Accounts.Marshal()
	if err := CanRewindEVMState(5); err == nil {
		t.Fatal("a rewind to a height without SC was not refused")
	}
	if !bytes.Equal(account.Accounts.Marshal(), beforeAcc) {
		t.Fatal("a refused rewind check changed the accounts")
	}

	// Block 3: its last transaction moves value through the EVM and leaves
	// its journal behind.
	fresh := testAddress(0x5B)
	pay := evmDeployTx(sender, []byte{0x01}, 100_000, 1)
	pay.TxData.Recipient, pay.TxData.Amount = fresh, 4_000
	ivPool(t, &pay)
	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 3}, BlockTimeStamp: 1_700_000_000}, TransactionsHashes: []common.Hash{pay.Hash}}
	if ok, _, _, _, _ := EvaluateSCForBlock(bl); !ok {
		t.Fatal("block 3 failed")
	}
	if balanceOf(t, fresh) != 4_000 {
		t.Fatal("the value did not move")
	}

	// The rewind: native state of 2 loaded, then the EVM state.
	loadNative(t, 2)
	want := map[[common.AddressLength]byte]int64{}
	for k, acc := range account.Accounts.AllAccounts {
		want[k] = acc.Balance
	}
	if err := CanRewindEVMState(2); err != nil {
		t.Fatal(err)
	}
	if err := RewindEVMState(2); err != nil {
		t.Fatal(err)
	}
	for k, acc := range account.Accounts.AllAccounts {
		if acc.Balance != want[k] {
			t.Fatalf("the rewind changed the loaded balance of %x: %d -> %d (a transaction journal was replayed)", k, want[k], acc.Balance)
		}
	}
	sc, err := database.MainDB.Get(stateCommitKey(2))
	if err != nil {
		t.Fatal(err)
	}
	if root := stateRootNow(t, 2); !bytes.Equal(sc, root.GetBytes()) {
		t.Fatal("the rewound state does not reproduce SC+2")
	}
}

func TestStorageErrorFailsTheBlock(t *testing.T) {
	c := newSwitchChain(t)
	// runtime: PUSH1 0 SLOAD POP STOP
	contract := c.deployDirect(t, []byte{0x60, 0x00, 0x54, 0x50, 0x00}, 1)
	// A stored slot: an empty storage tree is answered without a read.
	StateMutex.Lock()
	State.SetState(contract, common.Hash{}, common.Hash{31: 1})
	State.ResetTransient()
	StateMutex.Unlock()
	c.sealParent(t)
	rootBefore := stateRootNow(t, c.p-2)
	slot := append(append(append([]byte{}, common.EVMSlotDBPrefix[:]...), contract.GetBytes()...), make([]byte, 32)...)
	fb := useFaultyBackend(t, slot)

	call := c.signed(t, contract, []byte{0x01}, 100_000, 2)
	sealed := realBlock(t, c.opA, c.p-1, c.parent, nil, seedOf(1), call)
	_, err := applyRealBlock(t, sealed, c.parent)
	if !errors.Is(err, ErrLocalStorage) {
		t.Fatalf("a block whose SLOAD hit a read fault: %v, want ErrLocalStorage", err)
	}
	if fb.reads == 0 {
		t.Fatal("the faulty key was never read")
	}
	if !StateMutex.TryLock() {
		t.Fatal("StateMutex is held after the failed block")
	}
	StateMutex.Unlock()
	notJudged(t, call)

	// The caller's reset: back to the parent.
	rewindTo(t, c.p-2, c.p-2)
	if got := stateRootNow(t, c.p-2); got != rootBefore {
		t.Fatal("the reset after the failed block is not at the parent's state")
	}

	// An RPC view reading the same slot answers an error.
	var viewErr error
	if p := panicOf(func() { _, _, _, _, _, viewErr = GetViewFunctionReturnsRPC(contract, nil, c.parent) }); p != nil {
		t.Fatalf("the RPC view panicked: %v", p)
	}
	if !errors.Is(viewErr, ErrLocalStorage) {
		t.Fatalf("the RPC view on a read fault: %v, want ErrLocalStorage", viewErr)
	}
}

// Ruling 1, the block application and producer filter parts (admission:
// services/transactionServices).
func TestTokenLookupFaultIsLocal(t *testing.T) {
	c := newSwitchChain(t)
	token := c.deployDirect(t, sstoreFirstRuntime, 1)
	StateMutex.Lock()
	if err := State.RegisterNewToken(token, "T", "T", 8, c.p-3); err != nil {
		t.Fatal(err)
	}
	StateMutex.Unlock()
	c.sealParent(t)
	useFaultyBackend(t, recordKeyOf(token))

	order := transactionsDefinition.Transaction{
		TxParam:         transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: c.x.addr, SendingTime: 1, Nonce: 2},
		TxData:          transactionsDefinition.TxData{Recipient: common.GetDelegatedAccountAddress(512 + 3), OptData: common.GetByteInt64(100)},
		ContractAddress: token,
		Height:          c.p - 2, GasPrice: 1, GasUsage: 400_000,
	}
	c.x.sign(t, &order)

	// The producer filter holds it back.
	if err := DexOrderRefusal(order); !errors.Is(err, ErrLocalStorage) {
		t.Fatalf("DexOrderRefusal on a read fault: %v, want ErrLocalStorage", err)
	}
	transactionsPool.PoolsTx.AddTransaction(order, order.Hash)
	if kept := FilterUnbuildableTransactions([]transactionsDefinition.Transaction{order}, c.p-1); len(kept) != 0 {
		t.Fatal("the producer filter put an order it could not check into the candidate")
	}
	if !transactionsPool.PoolsTx.TransactionExists(order.Hash.GetBytes()) {
		t.Fatal("the producer filter dropped an order it could not check")
	}

	// Block application: not applied, not judged; the same block applies
	// once the fault is gone.
	sealed := realBlock(t, c.opA, c.p-1, c.parent, nil, seedOf(1), order)
	if _, err := applyRealBlock(t, sealed, c.parent); !errors.Is(err, ErrLocalStorage) {
		t.Fatalf("a block whose token lookup failed: %v, want ErrLocalStorage", err)
	}
	notJudged(t, order)
	rewindTo(t, c.p-2, c.p-2)
	InitStateDB() // the fault is gone
	if _, err := applyRealBlock(t, sealed, c.parent); err != nil {
		t.Fatalf("the block does not apply once the fault is gone: %v", err)
	}
}

func TestInitStateDBNeedsADatabase(t *testing.T) {
	saved, savedDB, savedState := testEVMBackend, database.MainDB, State
	t.Cleanup(func() {
		testEVMBackend, database.MainDB = saved, savedDB
		StateMutex.Lock()
		State = savedState
		StateMutex.Unlock()
	})
	testEVMBackend, database.MainDB = nil, nil
	msgs := replaceFatal(t)
	InitStateDB()
	if len(*msgs) != 1 || !strings.Contains((*msgs)[0], "no database") {
		t.Fatalf("InitStateDB without a database: %q, want EVMStateFatal", *msgs)
	}
}

// Fix round 1, I5: a failed read while computing the state root of a valid
// block is a local fault (ErrLocalStorage), not a bad block.
func TestRootCheckReadFaultIsLocal(t *testing.T) {
	c := newSwitchChain(t)
	contract := c.deployDirect(t, []byte{0x00}, 1)
	// Two slots: the storage tree's root is an inner node stored under EN.
	StateMutex.Lock()
	State.SetState(contract, common.Hash{1}, common.Hash{31: 1})
	State.SetState(contract, common.Hash{2}, common.Hash{31: 2})
	State.ResetTransient()
	StateMutex.Unlock()
	c.sealParent(t)
	change := func() {
		StateMutex.Lock()
		State.SetState(contract, common.Hash{1}, common.Hash{31: 5})
		State.ResetTransient()
		StateMutex.Unlock()
	}
	// The parent's state carries an unpersisted change (as inside a sync
	// batch); the block commits to the state with it.
	change()
	sealed := realBlock(t, c.opA, c.p-1, c.parent, nil, seedOf(1))
	// The same state again, over a backend that fails the storage-tree
	// nodes the root needs.
	fb := useFaultyBackend(t, nil)
	fb.prefix = common.EVMStorageNodeDBPrefix[:]
	change()
	fb.armed = true
	_, err := applyRealBlock(t, sealed, c.parent)
	fb.armed = false
	if !errors.Is(err, ErrLocalStorage) {
		t.Fatalf("a root check whose node read failed: %v, want ErrLocalStorage", err)
	}
	if fb.reads == 0 {
		t.Fatal("no storage-tree node was read")
	}
	if !StateMutex.TryLock() {
		t.Fatal("StateMutex is held")
	}
	StateMutex.Unlock()
	// Without the fault the block applies.
	_, err = applyRealBlock(t, sealed, c.parent)
	if err != nil {
		t.Fatalf("the block does not apply once the fault is gone: %v", err)
	}
}
