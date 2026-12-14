package blocks

import "github.com/qwid-org/qwid-node/account"

import (
	"bytes"
	"math/rand"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/crypto"
	"github.com/qwid-org/qwid-node/database"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// Stage 2D, Task 5d: the wired guards - EIP-6780 on the store and the state
// operations of blocks.State against the naive reference root.

func storedValue(t *testing.T, key []byte) []byte {
	t.Helper()
	v, found, err := database.MainDB.GetOptional(key)
	if err != nil {
		t.Fatal(err)
	}
	if !found {
		return nil
	}
	return v
}

func keysWithPrefix(t *testing.T, p [2]byte) [][]byte {
	t.Helper()
	keys, err := database.MainDB.LoadAllKeys(p[:])
	if err != nil {
		t.Fatal(err)
	}
	return keys
}

// EIP-6780: a contract from an earlier transaction that self-destructs keeps
// its code, storage and nonce; only its balance moves.
func TestSelfDestructKeepsOlderContract(t *testing.T) {
	defer account.TakeWriterForTest()()

	logger.InitLogger()
	sender := evmTestSender(t)
	initTestStaking()
	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 10}}}
	// init: PUSH1 7 PUSH1 0 SSTORE, then return the runtime CALLER SELFDESTRUCT
	runtime := []byte{0x33, 0xff}
	initCode := append([]byte{0x60, 0x07, 0x60, 0x00, 0x55,
		0x60, byte(len(runtime)), 0x60, 0x11, 0x60, 0x00, 0x39, 0x60, byte(len(runtime)), 0x60, 0x00, 0xf3}, runtime...)
	_, _, addr, _, err := EvaluateSC(evmDeployTx(sender, initCode, 200_000, 5), bl)
	if err != nil {
		t.Fatalf("deploy: %v", err)
	}
	setBalance(addr, 5_000)

	indexTestBlock(t, 10)
	if err := PersistState(10); err != nil {
		t.Fatal(err)
	}
	recBefore := storedValue(t, recordKeyOf(addr))
	if recBefore == nil {
		t.Fatal("the deployed contract has no record")
	}

	call := evmDeployTx(sender, []byte{0x01}, 100_000, 6)
	call.TxData.Recipient = addr
	if _, _, _, _, err := EvaluateSC(call, bl); err != nil {
		t.Fatalf("call: %v", err)
	}
	if balanceOf(t, addr) != 0 {
		t.Fatal("the self-destructing contract kept its balance")
	}

	indexTestBlock(t, 11)
	if err := PersistState(11); err != nil {
		t.Fatal(err)
	}
	StateMutex.Lock()
	code, nonce, slot := State.GetCode(addr), State.GetNonce(addr), State.GetState(addr, common.Hash{})
	StateMutex.Unlock()
	if !bytes.Equal(code, runtime) || nonce != 1 || slot != (common.Hash{31: 7}) {
		t.Fatalf("an older contract lost its state: code %x nonce %d slot %x", code, nonce, slot)
	}
	if !bytes.Equal(storedValue(t, recordKeyOf(addr)), recBefore) {
		t.Fatal("the older contract's ER value changed")
	}
}

// A contract created and destroyed in one transaction leaves nothing: a
// constructor that self-destructs, and a factory whose constructor creates a
// child that self-destructs in its own constructor.
func TestCreateAndDestroyInOneTransaction(t *testing.T) {
	logger.InitLogger()
	sender := evmTestSender(t)
	initTestStaking()
	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 10}}}

	// The constructor self-destructs.
	_, _, self, _, err := EvaluateSC(evmDeployTx(sender, []byte{0x60, 0x01, 0x60, 0x00, 0x55, 0x33, 0xff}, 200_000, 1), bl)
	if err != nil {
		t.Fatalf("deploy: %v", err)
	}
	// The factory: MSTORE the child's init code (CALLER SELFDESTRUCT) and
	// CREATE it, then stop (no runtime code).
	factoryInit := []byte{0x61, 0x33, 0xff, 0x60, 0x00, 0x52, 0x60, 0x02, 0x60, 0x1e, 0x60, 0x00, 0xf0, 0x50, 0x00}
	_, _, factory, _, err := EvaluateSC(evmDeployTx(sender, factoryInit, 300_000, 2), bl)
	if err != nil {
		t.Fatalf("factory: %v", err)
	}

	indexTestBlock(t, 10)
	if err := PersistState(10); err != nil {
		t.Fatal(err)
	}
	StateMutex.Lock()
	selfExists, factoryNonce := State.Exist(self), State.GetNonce(factory)
	StateMutex.Unlock()
	if selfExists {
		t.Fatal("a contract self-destructed in its constructor exists")
	}
	if factoryNonce != 2 {
		t.Fatalf("the factory's nonce is %d, want 2 (created, then created the child)", factoryNonce)
	}
	// Records: the sender and the factory only - no record of either
	// destroyed contract.
	want := map[string]bool{string(recordKeyOf(sender)): true, string(recordKeyOf(factory)): true}
	for _, k := range keysWithPrefix(t, common.EVMRecordDBPrefix) {
		if !want[string(k)] {
			t.Fatalf("a destroyed contract left a record %x", k)
		}
	}
	if n := len(keysWithPrefix(t, common.EVMCodeDBPrefix)); n != 0 {
		t.Fatalf("%d code keys stored; the destroyed contracts' code must leave none", n)
	}
	if n := len(keysWithPrefix(t, common.EVMTokenIndexDBPrefix)); n != 0 {
		t.Fatalf("%d token index keys stored", n)
	}
	if n := len(keysWithPrefix(t, common.EVMSlotDBPrefix)); n != 0 {
		t.Fatalf("%d slots stored; the self-destructed constructor's SSTORE must leave none", n)
	}
}

// Created in transaction 1, destroyed in transaction 2 of the same block:
// the contract stays (it was not created in the destroying transaction).
func TestCreateRevertThenDestroyLater(t *testing.T) {
	logger.InitLogger()
	sender := evmTestSender(t)
	initTestStaking()
	runtime := []byte{0x33, 0xff}
	deploy := evmDeployTx(sender, deployRuntime(runtime), 200_000, 1)
	ivPool(t, &deploy)
	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 11}, BlockTimeStamp: 1_700_000_000},
		TransactionsHashes: []common.Hash{deploy.Hash}}
	ok, _, addresses, _, _ := EvaluateSCForBlock(bl)
	if !ok {
		t.Fatal("the deploying block failed")
	}
	addr, found := addresses[deploy.Hash]
	if !found {
		t.Fatal("no contract address for the deployment")
	}
	// The second transaction of the block, in the same open window.
	call := evmDeployTx(sender, []byte{0x01}, 100_000, 2)
	call.TxData.Recipient = addr
	if _, _, _, _, err := EvaluateSC(call, bl); err != nil {
		t.Fatalf("call: %v", err)
	}
	StateMutex.Lock()
	defer StateMutex.Unlock()
	if !bytes.Equal(State.GetCode(addr), runtime) || !State.Exist(addr) {
		t.Fatal("a contract created by an earlier transaction of the block was removed by SELFDESTRUCT")
	}
}

// refModel is the naive EVM state: per address nonce, code, slots.
type refModel map[[common.AddressLength]byte]*refAccount

type refAccount struct {
	nonce uint64
	code  []byte
	slots map[common.Hash]common.Hash
}

func (m refModel) clone() refModel {
	out := refModel{}
	for a, acc := range m {
		c := &refAccount{nonce: acc.nonce, code: append([]byte(nil), acc.code...), slots: map[common.Hash]common.Hash{}}
		for k, v := range acc.slots {
			c.slots[k] = v
		}
		out[a] = c
	}
	return out
}

func (m refModel) acc(a [common.AddressLength]byte) *refAccount {
	if m[a] == nil {
		m[a] = &refAccount{slots: map[common.Hash]common.Hash{}}
	}
	return m[a]
}

// root is the contract-tree root computed by recursion over the whole model
// (stateDB.ReferenceRoot, which shares nothing with the store's tree code).
func (m refModel) root() common.Hash {
	leaves := map[common.Hash]common.Hash{}
	for a, acc := range m {
		storage := map[common.Hash]common.Hash{}
		for k, v := range acc.slots {
			storage[stateDB.PathOf(k[:])] = v
		}
		storageRoot := stateDB.ReferenceRoot(stateDB.StorageTreeTags, storage)
		var codeHash common.Hash
		if len(acc.code) > 0 {
			codeHash = crypto.Keccak256Hash(acc.code)
		}
		if acc.nonce == 0 && codeHash == (common.Hash{}) && storageRoot == stateDB.EmptyRoot {
			continue
		}
		leaves[stateDB.PathOf(a[:])] = stateDB.RecordHash(acc.nonce, codeHash, storageRoot, stateDB.EmptyRoot)
	}
	return stateDB.ReferenceRoot(stateDB.ContractTreeTags, leaves)
}

// Review Focus 1: seeded random sequences of state operations on
// blocks.State; after every step the store's EVMRoot equals the naive
// recomputation of the model.
func TestStateOpsMatchReference(t *testing.T) {
	logger.InitLogger()
	switchDB(t)
	addrs := [][common.AddressLength]byte{{0xA1}, {0xA2}, {0xA3}}
	keys := []common.Hash{{1}, {2}, {3}, {31: 4}}
	cur, persisted := refModel{}, refModel{}
	snaps := map[int]refModel{}
	height := int64(0)
	roots := map[common.Hash]bool{}
	check := func(step string) {
		t.Helper()
		got := lockedEVMRoot(t)
		if want := cur.root(); got != want {
			t.Fatalf("%s: EVMRoot %x, reference %x", step, got, want)
		}
		roots[got] = true
	}

	// The fixed case: set, zero, revert in one transaction leaves no trace.
	a, k := common.Address{ByteValue: addrs[0]}, keys[0]
	StateMutex.Lock()
	s := State.Snapshot()
	State.SetState(a, k, common.Hash{31: 9})
	State.SetState(a, k, common.Hash{})
	State.RevertToSnapshot(s)
	State.ResetTransient()
	StateMutex.Unlock()
	check("set-zero-revert")
	height++

	indexTestBlock(t, height)
	if err := PersistState(height); err != nil {
		t.Fatal(err)
	}
	if len(keysWithPrefix(t, common.EVMSlotDBPrefix))+len(keysWithPrefix(t, common.EVMRecordDBPrefix)) != 0 {
		t.Fatal("a slot set, zeroed and reverted reached the database")
	}

	rng := rand.New(rand.NewSource(20261206))
	for i := 0; i < 600; i++ {
		a := addrs[rng.Intn(len(addrs))]
		ca := common.Address{ByteValue: a}
		op := rng.Intn(9)
		StateMutex.Lock()
		switch op {
		case 0, 1: // SetState
			k, v := keys[rng.Intn(len(keys))], common.Hash{31: byte(1 + rng.Intn(5))}
			State.SetState(ca, k, v)
			cur.acc(a).slots[k] = v
		case 2: // zero
			k := keys[rng.Intn(len(keys))]
			State.SetState(ca, k, common.Hash{})
			delete(cur.acc(a).slots, k)
		case 3: // SetNonce
			n := uint64(rng.Intn(3))
			State.SetNonce(ca, n)
			cur.acc(a).nonce = n
		case 4: // SetCode, only where no code is set (the store refuses replacing persisted code)
			if len(cur.acc(a).code) == 0 && len(persisted.acc(a).code) == 0 {
				code := []byte{0x60, byte(rng.Intn(256)), 0x00}
				State.SetCode(ca, code)
				cur.acc(a).code = code
			}
		case 5: // Snapshot
			snaps[State.Snapshot()] = cur.clone()
		case 6: // RevertToSnapshot
			best := -1
			for id := range snaps {
				if id > best && rng.Intn(2) == 0 {
					best = id
				}
			}
			if best >= 0 {
				State.RevertToSnapshot(best)
				cur = snaps[best].clone()
				for id := range snaps {
					if id >= best {
						delete(snaps, id)
					}
				}
			}
		case 7: // ResetTransient: the transaction ends
			State.ResetTransient()
			snaps = map[int]refModel{}
		case 8: // Discard or persist
			if rng.Intn(2) == 0 {
				if err := State.Discard(); err != nil {
					StateMutex.Unlock()
					t.Fatal(err)
				}
				cur = persisted.clone()
				snaps = map[int]refModel{}
				StateMutex.Unlock()
				check("discard")
				continue
			}
			State.ResetTransient()
			snaps = map[int]refModel{}
			StateMutex.Unlock()
			height++

			indexTestBlock(t, height)
			if err := PersistState(height); err != nil {
				t.Fatal(err)
			}
			persisted = cur.clone()
			check("persist")
			continue
		}
		StateMutex.Unlock()
		check("op")
	}
	if len(roots) < 50 {
		t.Fatalf("only %d distinct roots: the sequence exercised too little", len(roots))
	}
}

// Step 13 (T11): a token deploy, a contract call and a DEX order through
// real, signed blocks applied by CheckBlockAndTransferFunds on the new
// store; then a rewind to the parent and the same blocks re-applied give the
// same state roots, the same EVM root and the same registration.
func TestTokenCallAndDexOrderAcrossRewindAndReapply(t *testing.T) {
	c := newSwitchChain(t)
	c.sealParent(t)
	p := c.p

	deploy := c.signed(t, common.EmptyAddress(), ivInitCode(ivRuntime(ivTokenCases()), true), 1_000_000, 1)
	sealed1 := realBlock(t, c.opA, p-1, c.parent, nil, seedOf(1), deploy)
	b1, err := applyRealBlock(t, sealed1, c.parent)
	if err != nil {
		t.Fatalf("the deploying block: %v", err)
	}
	StateMutex.Lock()
	var token common.Address
	tokens, terr := State.GetAllRegisteredTokens()
	StateMutex.Unlock()
	if terr != nil || len(tokens) != 1 {
		t.Fatalf("after the deploy %d tokens are registered (%v), want 1", len(tokens), terr)
	}
	for a, ti := range tokens {
		token = common.Address{ByteValue: a}
		if ti.RegHeight != p-1 {
			t.Fatalf("the token was registered at %d, want the applying block's height %d", ti.RegHeight, p-1)
		}
	}
	root1 := stateRootNow(t, p-1)

	call := c.signed(t, token, common.SelectorName, 300_000, 2)
	order := transactionsDefinition.Transaction{
		TxParam:         transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: c.x.addr, SendingTime: 1, Nonce: 3},
		TxData:          transactionsDefinition.TxData{Recipient: common.GetDelegatedAccountAddress(512 + 3), OptData: common.GetByteInt64(100)},
		ContractAddress: token,
		Height:          p - 1, GasPrice: 1, GasUsage: 400_000,
	}
	call.Height = p - 1
	c.x.sign(t, &call)
	c.x.sign(t, &order)
	sealed2 := realBlock(t, c.opA, p, b1, seedOf(1), seedOf(2), call, order)
	if _, err := applyRealBlock(t, sealed2, b1); err != nil {
		t.Fatalf("the block with the call and the DEX order: %v", err)
	}
	root2 := stateRootNow(t, p)
	evm2 := lockedEVMRoot(t)

	// Rewind to the parent of both and apply them again.
	rewindTo(t, p-2, p)
	pooled(t, deploy, call, order)
	if _, err := applyRealBlock(t, sealed1, c.parent); err != nil {
		t.Fatalf("the deploying block re-applied: %v", err)
	}
	if got := stateRootNow(t, p-1); got != root1 {
		t.Fatal("the re-applied deploy gives another state root")
	}
	if _, err := applyRealBlock(t, sealed2, b1); err != nil {
		t.Fatalf("the second block re-applied: %v", err)
	}
	if got := stateRootNow(t, p); got != root2 {
		t.Fatal("the re-applied call and DEX order give another state root")
	}
	if got := lockedEVMRoot(t); got != evm2 {
		t.Fatal("the re-applied blocks give another EVM root")
	}
}

// Ruling I3: EXTCODEHASH follows the Merge rule; the store keeps a zero code
// hash for "no code".
func TestExtCodeHashMergeRule(t *testing.T) {
	logger.InitLogger()
	sender := evmTestSender(t)
	initTestStaking()
	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 10}}}
	// runtime: PUSH1 0 CALLDATALOAD EXTCODEHASH PUSH1 0 MSTORE PUSH1 32 PUSH1 0 RETURN
	probe := c5Deploy(t, sender, deployRuntime([]byte{0x60, 0x00, 0x35, 0x3f, 0x60, 0x00, 0x52, 0x60, 0x20, 0x60, 0x00, 0xf3}), 1, bl)
	emptyCode := c5Deploy(t, sender, []byte{0x00}, 2, bl) // init STOP: deployed, no code
	withCode := c5Deploy(t, sender, deployRuntime([]byte{0x00}), 3, bl)
	funded := testAddress(0x77)
	setBalance(funded, 100)
	never := testAddress(0x78)

	indexTestBlock(t, 10)
	if err := PersistState(10); err != nil {
		t.Fatal(err)
	}
	keccakEmpty := crypto.Keccak256Hash(nil)
	for _, c := range []struct {
		name string
		addr common.Address
		want common.Hash
	}{
		{"a never-touched address", never, common.Hash{}},
		{"a funded EOA", funded, keccakEmpty},
		{"a contract with empty deployed code", emptyCode, keccakEmpty},
		{"a contract with code", withCode, crypto.Keccak256Hash([]byte{0x00})},
	} {
		arg := make([]byte, 32)
		copy(arg[12:], c.addr.GetBytes())
		_, _, ret, _, _, err := viewForRPC(probe, arg, bl)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if common.BytesToHash(ret) != c.want {
			t.Fatalf("EXTCODEHASH of %s = %x, want %x", c.name, ret, c.want)
		}
	}
	// The record of the empty-code contract stores a zero code hash.
	st, err := stateDB.OpenStore(stateDB.NewDBBackend(database.MainDB))
	if err != nil {
		t.Fatal(err)
	}
	rec, err := st.RecordOf(emptyCode.ByteValue)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Nonce != 1 || rec.CodeHash != (common.Hash{}) {
		t.Fatalf("the empty-code contract's record: nonce %d code hash %x, want 1 and zero", rec.Nonce, rec.CodeHash)
	}
}

func c5Deploy(t *testing.T, sender common.Address, initCode []byte, nonce int64, bl Block) common.Address {
	t.Helper()
	_, _, addr, _, err := EvaluateSC(evmDeployTx(sender, initCode, 300_000, nonce), bl)
	if err != nil {
		t.Fatalf("deploy: %v", err)
	}
	return addr
}
