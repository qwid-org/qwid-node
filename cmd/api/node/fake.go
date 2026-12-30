package node

import (
	"sync"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/rpc/contractreply"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

// Fake is a scripted node for tests: a chain that can grow and rewind,
// transactions with settable locations, credits and accounts, and injected
// failures. It is used by the tests of cmd/api's other packages too.
type Fake struct {
	mu       sync.Mutex
	tag      [32]byte
	seq      uint64
	blocks   []blocks.Block // index = height; block 0 made by NewFake
	salt     byte
	txs      map[[32]byte]transactionsDefinition.Transaction
	locs     map[[32]byte]Location
	credits  map[[32]byte]Credit
	voids    map[[32]byte]int64
	accounts map[[20]byte]account.Account
	keys     map[[20]byte]wallet.RegisteredKeys
	// KeysAsked is the key ids of the last Keys call.
	KeysAsked  [][20]byte
	fail       map[string][]error
	validators []Validator
	positions  map[[20]byte][]account.StakingPosition
	stakers    map[int][]account.StakerRow
	// ValidatorsCalls and StakersCalls count the calls made.
	ValidatorsCalls, StakersCalls, PositionsCalls int
	// OnPositions, when set, runs before every Positions read.
	OnPositions func()
	Submitted   [][]byte
	SubmitErr   error
	// OnTip, when set, runs at the start of every Tip call (to change the
	// chain between an indexer's two reads).
	OnTip func(call int)
	tips  int
	// OnRead answers ReadContract; without it every read is ErrNoAnswer.
	OnRead func(contract [20]byte, data []byte) (contractreply.Reply, error)
	// OnSimulate answers Simulate, likewise.
	OnSimulate func(sender, recipient [20]byte, amount, nonce int64, data []byte) (contractreply.Reply, error)
}

func (f *Fake) Simulate(sender, recipient [20]byte, amount, nonce int64, data []byte) (contractreply.Reply, error) {
	if f.OnSimulate == nil {
		return contractreply.Reply{}, ErrNoAnswer
	}
	return f.OnSimulate(sender, recipient, amount, nonce, data)
}

func (f *Fake) ReadContract(contract [20]byte, data []byte) (contractreply.Reply, error) {
	if f.OnRead == nil {
		return contractreply.Reply{}, ErrNoAnswer
	}
	return f.OnRead(contract, data)
}

func NewFake(chainTag [32]byte) *Fake {
	f := &Fake{tag: chainTag, txs: map[[32]byte]transactionsDefinition.Transaction{},
		locs: map[[32]byte]Location{}, credits: map[[32]byte]Credit{},
		accounts: map[[20]byte]account.Account{}, fail: map[string][]error{}}
	f.blocks = []blocks.Block{f.makeBlock(0, common.Hash{}, nil)}
	return f
}

func (f *Fake) makeBlock(h int64, parent common.Hash, txs []transactionsDefinition.Transaction) blocks.Block {
	var b blocks.Block
	b.BaseBlock.BaseHeader.Height = h
	b.BaseBlock.BaseHeader.PreviousHash = parent
	b.BaseBlock.BlockTimeStamp = 1_000_000 + h*10
	for _, tx := range txs {
		b.TransactionsHashes = append(b.TransactionsHashes, tx.Hash)
	}
	// A hash unique to (height, parent, branch): tests compare hashes only.
	seed := append(common.GetByteInt64(h), parent[:]...)
	seed = append(seed, f.salt)
	for _, tx := range txs {
		seed = append(seed, tx.Hash[:]...)
	}
	sum, _ := common.CalcHashToByte(seed)
	copy(b.BlockHash[:], sum)
	return b
}

// AddBlock appends a block holding txs, each confirmed unless its location
// was set before. It returns the new height.
func (f *Fake) AddBlock(txs ...transactionsDefinition.Transaction) int64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	h := int64(len(f.blocks))
	f.blocks = append(f.blocks, f.makeBlock(h, f.blocks[h-1].BlockHash, txs))
	for _, tx := range txs {
		f.txs[tx.Hash] = tx
		if _, set := f.locs[tx.Hash]; !set {
			f.locs[tx.Hash] = LocConfirmed
		}
	}
	return h
}

// AddBlockWith appends a block produced by delegated account producer with
// the operator share (per mille) and one embedded attestation per id of
// attesters (repeats included, as given).
func (f *Fake) AddBlockWith(producer int, share int16, attesters []int, txs ...transactionsDefinition.Transaction) int64 {
	h := f.AddBlock(txs...)
	f.mu.Lock()
	defer f.mu.Unlock()
	b := &f.blocks[h]
	b.BaseBlock.BaseHeader.DelegatedAccount = common.GetDelegatedAccountAddress(int16(producer))
	b.BaseBlock.RewardPercentage = share
	for _, id := range attesters {
		tx := transactionsDefinition.EmptyTransaction()
		tx.TxData.Recipient = common.GetDelegatedAccountAddress(int16(id))
		tx.Height = h
		b.BaseBlock.Attestations = append(b.BaseBlock.Attestations, tx.GetBytes())
	}
	return h
}

// Rewind drops every block above toHeight, as a fork rewind does: the
// sequence moves by 2 and later blocks get other hashes.
func (f *Fake) Rewind(toHeight int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, b := range f.blocks[toHeight+1:] {
		for _, h := range b.TransactionsHashes {
			delete(f.locs, h)
		}
	}
	f.blocks = f.blocks[:toHeight+1]
	f.seq += 2
	f.salt++
}

// BumpSeq moves the rewind sequence without changing the chain.
func (f *Fake) BumpSeq(by uint64) { f.mu.Lock(); f.seq += by; f.mu.Unlock() }

func (f *Fake) SetLocation(hash [32]byte, loc Location) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.locs[hash] = loc
	if f.voids == nil {
		f.voids = map[[32]byte]int64{}
	}
	// A void location comes with the node's void record, of the next
	// block unless SetVoid says otherwise.
	if loc == LocCancelled || loc == LocExpired {
		f.voids[hash] = int64(len(f.blocks))
	} else {
		delete(f.voids, hash)
	}
}

// SetVoid sets the height of hash's void record; a negative height removes
// the record.
func (f *Fake) SetVoid(hash [32]byte, height int64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.voids == nil {
		f.voids = map[[32]byte]int64{}
	}
	if height < 0 {
		delete(f.voids, hash)
		return
	}
	f.voids[hash] = height
}

func (f *Fake) Void(hash [32]byte) (int64, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.failed("Void"); err != nil {
		return 0, false, err
	}
	h, ok := f.voids[hash]
	return h, ok, nil
}

// SetTx makes the node know tx at loc without a block holding it (a pooled
// transaction).
func (f *Fake) SetTx(tx transactionsDefinition.Transaction, loc Location) {
	f.mu.Lock()
	f.txs[tx.Hash] = tx
	f.locs[tx.Hash] = loc
	f.mu.Unlock()
}

func (f *Fake) SetCredit(hash [32]byte, c Credit) { f.mu.Lock(); f.credits[hash] = c; f.mu.Unlock() }

func (f *Fake) SetAccount(a account.Account) { f.mu.Lock(); f.accounts[a.Address] = a; f.mu.Unlock() }

// FailNext makes the next call of method ("Tip", "Block", "BlockHash", "Tx",
// "Credit", "Account", "Keys") return err, once.
func (f *Fake) FailNext(method string, err error) {
	f.mu.Lock()
	f.fail[method] = append(f.fail[method], err)
	f.mu.Unlock()
}

// FailAt makes the nth call (1-based, counted from now) of method return err.
func (f *Fake) FailAt(method string, n int, err error) {
	f.mu.Lock()
	q := make([]error, n)
	q[n-1] = err
	f.fail[method] = q
	f.mu.Unlock()
}

// failed pops the next scripted outcome of method. Caller holds mu.
func (f *Fake) failed(method string) error {
	q := f.fail[method]
	if len(q) == 0 {
		return nil
	}
	f.fail[method] = q[1:]
	return q[0]
}

func (f *Fake) Tip() (Tip, error) {
	f.mu.Lock()
	f.tips++
	n, hook := f.tips, f.OnTip
	f.mu.Unlock()
	if hook != nil {
		hook(n)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.failed("Tip"); err != nil {
		return Tip{}, err
	}
	if f.seq%2 == 1 {
		return Tip{}, ErrNoAnswer
	}
	return Tip{Height: int64(len(f.blocks)) - 1, Seq: f.seq}, nil
}

func (f *Fake) Block(height int64) (blocks.Block, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.failed("Block"); err != nil {
		return blocks.Block{}, false, err
	}
	if height < 0 || height >= int64(len(f.blocks)) {
		return blocks.Block{}, false, nil
	}
	return f.blocks[height], true, nil
}

func (f *Fake) BlockHash(height int64) ([32]byte, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.failed("BlockHash"); err != nil {
		return [32]byte{}, false, err
	}
	if height < 0 || height >= int64(len(f.blocks)) {
		return [32]byte{}, false, nil
	}
	return f.blocks[height].BlockHash, true, nil
}

func (f *Fake) Tx(hash [32]byte) (Location, transactionsDefinition.Transaction, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.failed("Tx"); err != nil {
		return LocUnknown, transactionsDefinition.Transaction{}, err
	}
	loc, ok := f.locs[hash]
	if !ok {
		return LocUnknown, transactionsDefinition.Transaction{}, nil
	}
	return loc, f.txs[hash], nil
}

func (f *Fake) Credit(hash [32]byte) (Credit, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.failed("Credit"); err != nil {
		return Credit{}, false, err
	}
	c, ok := f.credits[hash]
	return c, ok, nil
}

func (f *Fake) Account(addr [20]byte) (account.Account, int64, int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.failed("Account"); err != nil {
		return account.Account{}, 0, 0, err
	}
	a := f.accounts[addr]
	a.Address = addr
	return a, a.SentCount, a.ReceivedCount, nil
}

func (f *Fake) Keys(identity [20]byte, keyIDs [][20]byte) (wallet.RegisteredKeys, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.failed("Keys"); err != nil {
		return wallet.RegisteredKeys{}, err
	}
	f.KeysAsked = keyIDs
	return f.keys[identity], nil
}

// SetKeys sets what Keys answers for identity.
func (f *Fake) SetKeys(identity [20]byte, k wallet.RegisteredKeys) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.keys == nil {
		f.keys = map[[20]byte]wallet.RegisteredKeys{}
	}
	f.keys[identity] = k
}

func (f *Fake) ChainTag() ([32]byte, error) { return f.tag, nil }

func (f *Fake) Schemes() (Scheme, Scheme, error) {
	return Scheme{common.SigName(), common.PubKeyLength(), common.SignatureLength(), common.IsPaused()},
		Scheme{common.SigName2(), common.PubKeyLength2(), common.SignatureLength2(), common.IsPaused2()}, nil
}

func (f *Fake) Submit(raw []byte) error {
	var tx transactionsDefinition.Transaction
	tx, rest, err := tx.GetFromBytes(raw)
	if err != nil || len(rest) != 0 || !tx.HashMatchesBody() {
		return ErrMalformed
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Submitted = append(f.Submitted, raw)
	if f.SubmitErr != nil {
		return f.SubmitErr
	}
	f.txs[tx.Hash] = tx
	if _, ok := f.locs[tx.Hash]; !ok {
		f.locs[tx.Hash] = LocMain
	}
	return nil
}

// ClearCredit forgets a credit (a rewind removed the settlement).
func (f *Fake) ClearCredit(hash [32]byte) { f.mu.Lock(); delete(f.credits, hash); f.mu.Unlock() }

// SetSupply sets the coin supply of the block at height.
func (f *Fake) SetSupply(height, supply int64) {
	f.mu.Lock()
	f.blocks[height].BaseBlock.Supply = supply
	f.mu.Unlock()
}
