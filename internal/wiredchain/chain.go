// Package wiredchain is a test fixture: a node state with a staked operator
// producing REAL signed blocks - header signature, state root of the state
// they are built on, RANDAO, supply - and a funded sender whose transactions
// deploy and call contracts. Blocks go through blocks.CheckBaseBlock and
// blocks.CheckBlockAndTransferFunds exactly as the node applies them, so
// tests of the services and syncService packages can drive the live path,
// sync batches and the kept-suffix re-application with real block
// application (stage 2D, Task 7). Test code only: no production package
// imports it.
package wiredchain

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"
	"time"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/oracles"
	"github.com/qwid-org/qwid-node/pubkeys"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// Key is a registered key of the primary scheme.
type Key struct {
	s    oqs.Signature
	Addr common.Address
	// Pub is the key as registered (MainAddress = Addr).
	Pub common.PubKey
}

// NewKey generates a primary-scheme key and registers it for its own
// address (height 0).
func NewKey(t testing.TB) *Key { return newKey(t, nil) }

func newKey(t testing.TB, seed []byte) *Key {
	t.Helper()
	k := &Key{}
	if err := k.s.Init(common.SigName(), nil); err != nil {
		t.Skipf("liboqs unavailable: %v", err)
	}
	var pub []byte
	var err error
	if seed == nil {
		pub, err = k.s.GenerateKeyPair()
	} else {
		pub, _, err = k.s.GenerateKeyPairFromSeed(seed)
	}
	if err != nil {
		t.Fatal(err)
	}
	if k.Addr, err = common.KeyID(common.SigName(), pub); err != nil {
		t.Fatal(err)
	}
	k.Addr.Primary = true
	var pk common.PubKey
	if err := pk.Init(common.SigName(), true, pub, k.Addr); err != nil {
		t.Fatal(err)
	}
	pk.MainAddress = k.Addr
	if err := blocks.RegisterGenesisKey(pk, common.SigName(), common.SigName2()); err != nil {
		t.Fatal(err)
	}
	k.Pub = pk
	return k
}

// sign signs over SigningMessage(kind, digest) with the primary flag.
func (k *Key) sign(t testing.TB, msg []byte) common.Signature {
	t.Helper()
	raw, err := k.s.Sign(msg)
	if err != nil {
		t.Fatal(err)
	}
	sig, err := common.GetSignatureFromBytes(append([]byte{0}, raw...), k.Addr)
	if err != nil {
		t.Fatal(err)
	}
	return sig
}

// SignTx sets tx's hash and signs it as a transaction.
func (k *Key) SignTx(t testing.TB, tx *transactionsDefinition.Transaction) {
	t.Helper()
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	msg, err := common.SigningMessage(common.KindTx, tx.Hash.GetBytes())
	if err != nil {
		t.Fatal(err)
	}
	tx.Signature = k.sign(t, msg)
}

// SignNonce sets tx's hash and signs it as a validator nonce (KindNonce).
func (k *Key) SignNonce(t testing.TB, tx *transactionsDefinition.Transaction) {
	t.Helper()
	if err := tx.CalcHashAndSet(); err != nil {
		t.Fatal(err)
	}
	msg, err := common.SigningMessage(common.KindNonce, tx.Hash.GetBytes())
	if err != nil {
		t.Fatal(err)
	}
	tx.Signature = k.sign(t, msg)
}

// Base is the height of the chain's tip when New returns: blocks 0..Base
// are stored, the operator's stake (height 40) has matured.
const Base = int64(80)

// Chain is the node state the fixture builds on: Op operates delegated
// account 1 with the node minimum (staked at 40), X holds 10^12 base units
// and a spare commitment, so it may send anything. Tip is the block the
// state is after.
type Chain struct {
	Op, X *Key
	Tip   blocks.Block
	txs   map[common.Hash]transactionsDefinition.Transaction
	nonce int64
	seed  byte
	// rand is Op's RANDAO commitment after the last sealed block.
	rand randao
}

// New builds the chain state on the open database (database.MainDB): the
// pubkey and transaction merkle tries, fresh pools, the EVM state bound to
// the database, the operator's stake and the sender's balance, and the
// blocks 0..Base stored, each with every snapshot and its persist point. The
// globals it replaces are restored by t.Cleanup.
func New(t *testing.T) *Chain { return newChain(t, nil, nil, defaultAge) }

// defaultAge is how many seconds before now the block at Base is stamped: room
// for about 300 blocks before one would be stamped in the future.
const defaultAge = int64(3000)

// NewAged is New with the block at Base stamped age seconds ago, for a test
// that seals more blocks than defaultAge has room for.
func NewAged(t *testing.T, age int64) *Chain { return newChain(t, nil, nil, age) }

// NewSeeded fixes both account addresses for state-root regression vectors.
// It has twice the room of New: one of its tests seals 300 blocks, which take
// 2,900 to 3,000 seconds.
func NewSeeded(t *testing.T) *Chain {
	return newChain(t, bytes.Repeat([]byte{1}, 64), bytes.Repeat([]byte{2}, 64), 2*defaultAge)
}

func newChain(t *testing.T, operatorSeed, senderSeed []byte, age int64) *Chain {
	t.Helper()
	common.BlockMutex.Lock()
	defer common.BlockMutex.Unlock()
	if _, err := common.ChainTag(); err != nil {
		common.SetChainTagForTest(t, [32]byte{0x3D, 0x7E, 'w', 'i', 'r', 'e', 'd'})
	}
	savedPK := pubkeys.GlobalMerkleTree
	pubkeys.InitPermanentTrie()
	savedTx := transactionsPool.GlobalMerkleTree
	transactionsPool.InitPermanentTrie()
	savedPool, savedEsc, savedMS := transactionsPool.PoolsTx, transactionsPool.PoolTxEscrow, transactionsPool.PoolTxMultiSign
	transactionsPool.PoolsTx = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 0)
	transactionsPool.PoolTxEscrow = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 1)
	transactionsPool.PoolTxMultiSign = transactionsPool.NewTransactionPool(common.MaxTransactionInPool, 2)
	t.Cleanup(func() {
		pubkeys.GlobalMerkleTree = savedPK
		transactionsPool.GlobalMerkleTree = savedTx
		transactionsPool.PoolsTx, transactionsPool.PoolTxEscrow, transactionsPool.PoolTxMultiSign = savedPool, savedEsc, savedMS
	})
	blocks.InitStateDB()

	c := &Chain{Op: newKey(t, operatorSeed), X: newKey(t, senderSeed), txs: map[common.Hash]transactionsDefinition.Transaction{}}
	account.ResetStateForTest()
	account.SetAccountForTest(account.Account{Address: c.X.Addr.ByteValue, Balance: 1_000_000_000_000,
		SpareCommit: [common.AddressLength]byte{0x5A, 0x5A}})
	account.SetAccountForTest(account.Account{Address: c.Op.Addr.ByteValue, Balance: 2 * common.MinStakingForNode})
	account.ResetOperatorTriggers()
	if err := account.Stake(c.Op.Addr.ByteValue, 1, common.MinStakingForNode, 40, 1, true); err != nil {
		t.Fatal(err)
	}
	account.RecordTouchedOperatorCandidates(40)
	for _, n := range account.PromoteDueOperators(40) {
		account.ClearRandCommit(n)
	}
	account.ResetOperatorTriggers()

	enc1, err := oqs.GenerateBytesFromParams(common.SigName(), common.PubKeyLength(), common.PrivateKeyLength(), common.SignatureLength(), common.IsPaused())
	if err != nil {
		t.Fatal(err)
	}
	enc2, err := oqs.GenerateBytesFromParams(common.SigName2(), common.PubKeyLength2(), common.PrivateKeyLength2(), common.SignatureLength2(), common.IsPaused2())
	if err != nil {
		t.Fatal(err)
	}
	// Blocks 0..Base: the stored chain is contiguous from genesis, as the
	// node's (LastHeightStoredInBlocks counts from 0); every height a
	// persist point with the same native state.
	totals := account.Totals()
	supply := totals.Balances + totals.Staked + totals.Rewards
	now := common.GetCurrentTimeStampInSecond()
	prev := common.EmptyHash()
	// The blocks below the operator's first carry a placeholder signature:
	// they are only stored, never verified.
	placeholder, err := common.GetSignatureFromBytes(make([]byte, common.SignatureLength()), common.EmptyAddress())
	if err != nil {
		t.Fatal(err)
	}
	var base blocks.Block
	for h := int64(0); h <= Base; h++ {
		base = blocks.Block{BaseBlock: blocks.BaseBlock{
			BaseHeader: blocks.BaseHeader{PreviousHash: prev, Height: h, Difficulty: common.MinDifficulty, Encryption1: enc1, Encryption2: enc2,
				SignatureMessage: []byte{1}, Signature: placeholder},
			Supply:          supply,
			BlockTimeStamp:  now - age - 10*(Base-h),
			RandMix:         common.GetHashFromBytes([]byte(strings.Repeat("m", 32))),
			PriceOracleData: []byte{}, RandOracleData: []byte{},
		}, TransactionsHashes: []common.Hash{}}
		if base.BlockHash, err = base.CalcBlockHash(); err != nil {
			t.Fatal(err)
		}
		if err := base.StoreBlock(); err != nil {
			t.Fatal(err)
		}
		if err := blocks.PersistState(h); err != nil {
			t.Fatal(err)
		}
		prev = base.BlockHash
	}
	common.SetHeight(Base)
	c.Tip = base
	return c
}

// Tx is a transaction of X to recipient carrying data, signed, at the tip's
// height, with a fresh nonce.
func (c *Chain) Tx(t testing.TB, recipient common.Address, data []byte) transactionsDefinition.Transaction {
	t.Helper()
	c.nonce++
	tx := transactionsDefinition.Transaction{
		TxParam:  transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: c.X.Addr, SendingTime: 1, Nonce: c.nonce},
		TxData:   transactionsDefinition.TxData{Recipient: recipient, OptData: data},
		Height:   c.Tip.GetHeader().Height,
		GasPrice: 1, GasUsage: 1_500_000,
	}
	if est := tx.GasUsageEstimate(); est > tx.GasUsage {
		tx.GasUsage = est
	}
	c.X.SignTx(t, &tx)
	return tx
}

// Deploy is X's deploy of initCode and the address it creates.
func (c *Chain) Deploy(t testing.TB, initCode []byte) (transactionsDefinition.Transaction, common.Address) {
	t.Helper()
	tx := c.Tx(t, common.EmptyAddress(), initCode)
	return tx, ContractAddress(c.X.Addr, initCode, tx.TxParam.Nonce)
}

// ContractAddress is the address the node's EVM gives a deploy from sender
// of initCode with transaction nonce (vm.EVM.Create, value 0).
func ContractAddress(sender common.Address, initCode []byte, nonce int64) common.Address {
	var b [32]byte
	inner := crypto.CreateAddress2(sender, b, crypto.Keccak256Hash(initCode).Bytes())
	return crypto.CreateAddress(inner, uint64(nonce))
}

// Pool puts txs in the pool database (D0) and the main pool, as a node
// holds them before a block includes them.
func (c *Chain) Pool(t testing.TB, txs ...transactionsDefinition.Transaction) []common.Hash {
	t.Helper()
	hashes := make([]common.Hash, 0, len(txs))
	for _, tx := range txs {
		if err := tx.StoreToDBPoolTx(common.TransactionPoolHashesDBPrefix[:]); err != nil {
			t.Fatal(err)
		}
		transactionsPool.PoolsTx.AddTransaction(tx, tx.Hash)
		c.txs[tx.Hash] = tx
		hashes = append(hashes, tx.Hash)
	}
	return hashes
}

// Repool pools again the transactions of bls (after a rewind removed the
// blocks that included them).
func (c *Chain) Repool(t testing.TB, bls ...blocks.Block) {
	t.Helper()
	for _, bl := range bls {
		for _, h := range bl.TransactionsHashes {
			tx, ok := c.txs[h]
			if !ok {
				t.Fatalf("transaction %x was not made by the fixture", h.GetBytes())
			}
			c.Pool(t, tx)
		}
	}
}

// Seal builds Op's block on parent listing txs (pooled here), with the
// state root of the state the node holds now - which must be parent's - the
// difficulty following from parent's, the supply the invariant demands and
// the RANDAO fields; it is signed and hashed. It applies nothing.
func (c *Chain) Seal(t testing.TB, parent blocks.Block, txs ...transactionsDefinition.Transaction) blocks.Block {
	t.Helper()
	common.BlockMutex.Lock()
	defer common.BlockMutex.Unlock()
	h := parent.GetHeader().Height + 1
	hashes := c.Pool(t, txs...)
	raw := make([][]byte, 0, len(hashes))
	for _, x := range hashes {
		raw = append(raw, x.GetBytes())
	}
	tree, err := transactionsPool.BuildMerkleTree(h, raw, transactionsPool.GlobalMerkleTree.DB)
	if err != nil {
		t.Fatal(err)
	}
	root := common.GetHashFromBytes(tree.GetRootHash())
	tree.Destroy()
	stateRoot, err := blocks.ComputeStateRoot()
	if err != nil {
		t.Fatal(err)
	}
	c.seed++
	reveal, commit := c.rand.seal(t, h, bytes.Repeat([]byte{c.seed}, 32))
	// The difficulty controller's value on parent (stage 3E section 4) and
	// the first second after parent's that wins at it - no lottery hook: at
	// the floor 500 about a quarter of all seconds win.
	d, err := blocks.NextDifficulty(parent, blocks.StoredTimes(parent))
	if err != nil {
		t.Fatal(err)
	}
	delegated := common.GetDelegatedAccountAddress(1)
	ts, won := blocks.WinningSecond(parent, delegated, h, parent.GetBlockTimeStamp()+1, parent.GetBlockTimeStamp()+1_000_000, 0, d)
	if !won {
		t.Fatalf("no winning second within 10^6 seconds after block %d at difficulty %d", h-1, d)
	}
	price, err := oracles.BlockPrice(h, 1, nil, parent.BaseBlock.PriceOracle)
	if err != nil {
		t.Fatal(err)
	}
	bl := blocks.Block{
		BaseBlock: blocks.BaseBlock{
			BaseHeader: blocks.BaseHeader{
				PreviousHash:     parent.BlockHash,
				Difficulty:       d,
				Height:           h,
				DelegatedAccount: delegated,
				OperatorAccount:  c.Op.Addr,
				RootMerkleTree:   root,
				Encryption1:      parent.GetHeader().Encryption1,
				Encryption2:      parent.GetHeader().Encryption2,
				StateRoot:        stateRoot,
			},
			BlockTimeStamp:   ts,
			RewardPercentage: 100,
			Supply:           parent.GetBlockSupply() + blocks.NoAttestationSettlement(parent).Minted,
			PriceOracle:      price,
			PriceOracleData:  []byte{},
			RandOracleData:   []byte{},
			RandReveal:       reveal,
		},
		TransactionsHashes: hashes,
	}
	_, bl.BaseBlock.RandMix, bl.BaseBlock.RandOracle = blocks.RandaoFields(parent, h, reveal, nil)
	bl.BaseBlock.RandCommit = commit
	bl.BaseBlock.BaseHeader.SignatureMessage = blocks.NonceMessage(ts, bl.GetHeader().DelegatedAccount, parent, h)
	c.Reseal(t, &bl)
	return bl
}

// SealSibling is Seal for a block that competes with the chain's next one:
// it reveals what parent committed and leaves that reveal for the next
// Seal, so both blocks are valid on parent; its own commitment differs.
func (c *Chain) SealSibling(t testing.TB, parent blocks.Block, txs ...transactionsDefinition.Transaction) blocks.Block {
	t.Helper()
	saved := c.rand
	bl := c.Seal(t, parent, txs...)
	c.rand = saved
	return bl
}

// LiveSecond is a second in which delegated wins the lottery for the block
// at height on parent at difficulty d (no bonus), recent enough for the live
// handler to apply a block stamped with it at once (not more than 10 s ago,
// not in the future: nonceService.liveAdoption). The difficulty is one value
// per block (stage 3E section 4), so when no second of the last ten wins it
// waits for the clock's next ones - about a quarter of all seconds win at
// the floor; t.Fatal after two minutes.
func LiveSecond(t testing.TB, parent blocks.Block, delegated common.Address, height int64, d int32) int64 {
	t.Helper()
	deadline := time.Now().Add(2 * time.Minute)
	for time.Now().Before(deadline) {
		now := common.GetCurrentTimeStampInSecond()
		for s := now; s >= now-10 && s > parent.GetBlockTimeStamp(); s-- {
			if at, ok := blocks.WinningSecond(parent, delegated, height, s, s, 0, d); ok {
				return at
			}
		}
		time.Sleep(time.Until(time.Unix(now+1, 0)))
	}
	t.Fatalf("no winning second for block %d at difficulty %d within two minutes", height, d)
	return 0
}

// Restamp moves bl, built on parent, to second ts (its nonce message
// follows) and reseals it by Op; the difficulty does not depend on the
// second.
func (c *Chain) Restamp(t testing.TB, bl *blocks.Block, parent blocks.Block, ts int64) {
	t.Helper()
	bl.BaseBlock.BlockTimeStamp = ts
	bl.BaseBlock.BaseHeader.SignatureMessage = blocks.NonceMessage(ts, bl.GetHeader().DelegatedAccount, parent, bl.GetHeader().Height)
	c.Reseal(t, bl)
}

// Reseal recomputes bl's body hash, header signature (by Op), header hash
// and block hash after its fields changed.
func (c *Chain) Reseal(t testing.TB, bl *blocks.Block) {
	t.Helper()
	ResealBy(t, bl, c.Op)
}

// ResealBy is Reseal with the header signed by k instead of Op.
func ResealBy(t testing.TB, bl *blocks.Block, k *Key) {
	t.Helper()
	body, err := bl.BaseBlock.CalcBodyHash()
	if err != nil {
		t.Fatal(err)
	}
	bl.BaseBlock.BaseHeader.BodyHash = body
	digest, err := bl.BaseBlock.BaseHeader.HeaderSigningMessage()
	if err != nil {
		t.Fatal(err)
	}
	bl.BaseBlock.BaseHeader.Signature = k.sign(t, digest)
	if bl.BaseBlock.BlockHeaderHash, err = bl.BaseBlock.BaseHeader.CalcHash(); err != nil {
		t.Fatal(err)
	}
	if bl.BlockHash, err = bl.CalcBlockHash(); err != nil {
		t.Fatal(err)
	}
}

// ApplyLive applies bl on parent through the production live path's parts:
// blocks.CheckBaseBlock, blocks.CheckBlockAndTransferFunds (the function
// nonceService.liveBlockFunds is) and blocks.CommitLiveBlock - the commit
// nonceService.applyLiveBlock runs: the block, the native snapshots, the EVM
// persist batch with SC last. Only applyLiveBlock's reset-on-failure glue is
// not here (this package cannot import nonceService: services' tests use
// it); its tests in nonceService cover it. It returns the block as applied
// (application sets its BlockFee). On an error nothing was stored; the state
// may be partly applied - the caller rewinds, as the node does.
func ApplyLive(t testing.TB, bl, parent blocks.Block) (blocks.Block, error) {
	t.Helper()
	common.BlockMutex.Lock()
	defer common.BlockMutex.Unlock()
	tree, err := blocks.CheckBaseBlock(bl, parent, true)
	defer tree.Destroy()
	if err != nil {
		return bl, err
	}
	if err := blocks.CheckBlockAndTransferFunds(&bl, parent, tree, true); err != nil {
		return bl, err
	}
	if err := blocks.CommitLiveBlock(&bl); err != nil {
		t.Fatal(err)
	}
	common.SetHeight(bl.GetHeader().Height)
	return bl, nil
}

// Next seals a block on the tip with txs, applies it live and moves the tip.
func (c *Chain) Next(t testing.TB, txs ...transactionsDefinition.Transaction) blocks.Block {
	t.Helper()
	bl, err := ApplyLive(t, c.Seal(t, c.Tip, txs...), c.Tip)
	if err != nil {
		t.Fatalf("block %d: %v", c.Tip.GetHeader().Height+1, err)
	}
	c.Tip = bl
	return bl
}

// ---------------------------------------------------------------- contracts

// StorageRuntime: SSTORE(calldata[0:32], calldata[32:64]); STOP.
var StorageRuntime = []byte{0x60, 0x20, 0x35, 0x60, 0x00, 0x35, 0x55, 0x00}

// StorageInit deploys StorageRuntime after storing slots (key byte -> value
// byte, both non-zero) in its constructor.
func StorageInit(slots ...[2]byte) []byte {
	var ctor []byte
	for _, s := range slots {
		ctor = append(ctor, 0x60, s[1], 0x60, s[0], 0x55) // PUSH1 v PUSH1 k SSTORE
	}
	return deploying(ctor, StorageRuntime)
}

// deploying is ctor followed by the copy and return of runtime.
func deploying(ctor, runtime []byte) []byte {
	off := len(ctor) + 12
	code := append(append([]byte{}, ctor...), 0x60, byte(len(runtime)), 0x60, byte(off), 0x60, 0x00, 0x39,
		0x60, byte(len(runtime)), 0x60, 0x00, 0xf3)
	return append(code, runtime...)
}

// SetSlot is the calldata of StorageRuntime setting slot key to value.
func SetSlot(key, value byte) []byte {
	data := make([]byte, 64)
	data[31], data[63] = key, value
	return data
}

// CreateAndDestroyInit stores a slot and self-destructs in its constructor:
// a contract created and destroyed in one transaction (EIP-6780: it leaves
// no record, no code, no slot).
func CreateAndDestroyInit(beneficiary common.Address) []byte {
	code := []byte{0x60, 0x07, 0x60, 0x01, 0x55, 0x73}
	code = append(code, beneficiary.GetBytes()...)
	return append(code, 0xff)
}

// TokenInit deploys a token-shaped contract whose name(), symbol() and
// decimals() pass the registration rules (registered at its deploy).
func TokenInit(name, symbol string, decimals uint64) []byte {
	cases := []struct{ sel, data []byte }{
		{common.SelectorName, abiString(name)},
		{common.SelectorSymbol, abiString(symbol)},
		{common.SelectorDecimals, word(decimals)},
		{common.SelectorBalanceOf, word(1)},
	}
	runtime := dispatcher(cases)
	code := push2(len(runtime))
	code = append(code, push2(15)...)
	code = append(code, 0x60, 0x00, 0x39)
	code = append(code, push2(len(runtime))...)
	code = append(code, 0x60, 0x00, 0xf3)
	code = append(code, runtime...)
	for _, s := range [][]byte{common.SelectorName, common.SelectorSymbol, common.SelectorDecimals,
		common.SelectorBalanceOf, common.SelectorTransfer} {
		code = append(code, s...)
	}
	return code
}

func push2(v int) []byte { return []byte{0x61, byte(v >> 8), byte(v)} }

func word(v uint64) []byte {
	w := make([]byte, 32)
	binary.BigEndian.PutUint64(w[24:], v)
	return w
}

func abiString(s string) []byte {
	out := append(word(0x20), word(uint64(len(s)))...)
	out = append(out, s...)
	if r := len(s) % 32; r != 0 {
		out = append(out, make([]byte, 32-r)...)
	}
	return out
}

// dispatcher returns each selector's fixed data; other selectors revert.
func dispatcher(cases []struct{ sel, data []byte }) []byte {
	const header, dispatch, fallback, body = 6, 11, 4, 16
	bodyAt := header + dispatch*len(cases) + fallback
	dataAt := bodyAt + body*len(cases)
	code := []byte{0x60, 0x00, 0x35, 0x60, 0xe0, 0x1c}
	for i, c := range cases {
		code = append(code, 0x80, 0x63)
		code = append(code, c.sel...)
		code = append(code, 0x14)
		code = append(code, push2(bodyAt+body*i)...)
		code = append(code, 0x57)
	}
	code = append(code, 0x60, 0x00, 0x80, 0xfd)
	at := dataAt
	for _, c := range cases {
		code = append(code, 0x5b)
		code = append(code, push2(len(c.data))...)
		code = append(code, push2(at)...)
		code = append(code, 0x60, 0x00, 0x39)
		code = append(code, push2(len(c.data))...)
		code = append(code, 0x60, 0x00, 0xf3)
		at += len(c.data)
	}
	for _, c := range cases {
		code = append(code, c.data...)
	}
	return code
}

// ---------------------------------------------------------------- state

// StatePrefixes are the prefixes of the EVM store and the state commit
// markers: what a rewind must restore byte for byte.
var StatePrefixes = [][2]byte{
	common.EVMSlotDBPrefix, common.EVMRecordDBPrefix, common.EVMCodeDBPrefix,
	common.EVMStorageNodeDBPrefix, common.EVMContractNodeDBPrefix, common.EVMTokenIndexDBPrefix,
	common.EVMMetaDBPrefix, common.EVMUndoDBPrefix, common.StateCommitDBPrefix,
	common.NativeValueDBPrefix, common.NativeNodeDBPrefix, common.NativeViewDBPrefix,
}

// EVMRoot is the EVM state's root now.
func EVMRoot(t testing.TB) common.Hash {
	t.Helper()
	blocks.StateMutex.Lock()
	defer blocks.StateMutex.Unlock()
	r, err := blocks.State.EVMRoot()
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// Nonce is the EVM nonce of a.
func Nonce(a common.Address) uint64 {
	blocks.StateMutex.Lock()
	defer blocks.StateMutex.Unlock()
	return blocks.State.GetNonce(a)
}

// Storage is the value of slot key of contract a.
func Storage(a common.Address, key byte) common.Hash {
	var k common.Hash
	k[31] = key
	blocks.StateMutex.Lock()
	defer blocks.StateMutex.Unlock()
	return blocks.State.GetState(a, k)
}

// Tokens is the number of registered tokens.
func Tokens(t testing.TB) int {
	t.Helper()
	blocks.StateMutex.Lock()
	defer blocks.StateMutex.Unlock()
	m, err := blocks.State.GetAllRegisteredTokens()
	if err != nil {
		t.Fatal(err)
	}
	return len(m)
}

// randao is the commitment delegated account 1 holds: commit, chosen at since
// (0: none) from seed.
type randao struct {
	since  int64
	seed   []byte
	commit common.Hash
}

// seal moves r past a block at h and returns that block's reveal and
// commitment; fresh is the seed it uses if the block chooses one.
func (r *randao) seal(t testing.TB, h int64, fresh []byte) (reveal []byte, commit common.Hash) {
	t.Helper()
	step := blocks.RandaoStepOf(1, r.since, h)
	if step.Reveals() {
		var held [common.HashLength]byte
		copy(held[:], r.commit.GetBytes())
		var ok bool
		if reveal, ok = blocks.RandaoSeedBehind(r.seed, held); !ok {
			t.Fatalf("block %d: no seed opens the commitment from %d", h, r.since)
		}
	}
	switch step {
	case blocks.RandaoWait:
	case blocks.RandaoNext:
		r.commit = common.GetHashFromBytes(reveal)
	default:
		*r = randao{since: h, seed: fresh, commit: blocks.RandaoNewCommitment(fresh, h)}
	}
	return reveal, r.commit
}
