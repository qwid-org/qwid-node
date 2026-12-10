package stateDB

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/big"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/types"
	"github.com/qwid-org/qwid-node/crypto"
	"github.com/qwid-org/qwid-node/logger"
)

type TokenInfo struct {
	Name     string `json:"name"`
	Symbols  string `json:"symbols"`
	Decimals uint8  `json:"decimals"`
	// RegHeight is the height of the block whose execution registered the
	// token (stage 2D: part of the token's commitment).
	RegHeight int64 `json:"reg_height"`
}

// tokenInfoJSON is TokenInfo's wire form. encoding/json turns the bytes of a
// string that is not valid UTF-8 into U+FFFD, and the state root hashes the
// raw bytes, so a node that reloaded its snapshot would compute another root
// (AUD5-EVM-04). The exact bytes travel as base64 under name_b64/symbols_b64;
// the legacy string keys stay for the readers of the RPC token list and for
// snapshots written before.
type tokenInfoJSON struct {
	Name       string  `json:"name"`
	Symbols    string  `json:"symbols"`
	NameB64    *string `json:"name_b64,omitempty"`
	SymbolsB64 *string `json:"symbols_b64,omitempty"`
	Decimals   uint8   `json:"decimals"`
	RegHeight  int64   `json:"reg_height"`
}

func (t TokenInfo) MarshalJSON() ([]byte, error) {
	n := base64.StdEncoding.EncodeToString([]byte(t.Name))
	s := base64.StdEncoding.EncodeToString([]byte(t.Symbols))
	return json.Marshal(tokenInfoJSON{Name: t.Name, Symbols: t.Symbols, NameB64: &n, SymbolsB64: &s, Decimals: t.Decimals, RegHeight: t.RegHeight})
}

// UnmarshalJSON prefers the byte-exact keys and falls back to the legacy
// string keys.
func (t *TokenInfo) UnmarshalJSON(b []byte) error {
	var j tokenInfoJSON
	if err := json.Unmarshal(b, &j); err != nil {
		return err
	}
	t.Name, t.Symbols, t.Decimals, t.RegHeight = j.Name, j.Symbols, j.Decimals, j.RegHeight
	if j.NameB64 != nil {
		raw, err := base64.StdEncoding.DecodeString(*j.NameB64)
		if err != nil {
			return fmt.Errorf("token name_b64: %w", err)
		}
		t.Name = string(raw)
	}
	if j.SymbolsB64 != nil {
		raw, err := base64.StdEncoding.DecodeString(*j.SymbolsB64)
		if err != nil {
			return fmt.Errorf("token symbols_b64: %w", err)
		}
		t.Symbols = string(raw)
	}
	return nil
}

// StateAccount is the EVM state behind vm.StateDB (stage 2D design sec. 4):
// the per-key Store (overlay over the database) and the per-transaction
// transient state. The caller serialises every call (in the node:
// blocks.StateMutex, held exclusively - reads populate the overlay).
//
// Inside an EVM run vm.StateDB has no error return: a store error there is a
// panic with a StorageError, which block application and the RPC view
// recover and turn into a local fault.
type StateAccount struct {
	viewBalances map[[common.AddressLength]byte]int64
	store        *Store
	journal      []changeEntry
	logs         []*types.Log                                        // transient
	suicided     map[[common.AddressLength]byte]bool                 // transient
	accessAddrs  map[[common.AddressLength]byte]bool                 // transient, EIP-2929 warm addresses
	accessSlots  map[[common.AddressLength]byte]map[common.Hash]bool // transient, EIP-2929 warm slots
	refund       uint64                                              // transient
	// originStorage holds each slot's value at the start of the transaction,
	// recorded on its first write: GetCommittedState must answer it for the
	// SSTORE gas rules of EIP-2200/3529 (S6-06).
	originStorage map[[common.AddressLength]byte]map[common.Hash]common.Hash // transient
	// createdInTx holds the addresses CreateAccount created in this
	// transaction; only those lose their state on SELFDESTRUCT (EIP-6780).
	// Journalled with the create, so a revert of the create clears it.
	createdInTx map[[common.AddressLength]byte]bool // transient
}

// OpenStateDB opens the EVM state over b (reads EM only).
func OpenStateDB(b Backend) (StateAccount, error) {
	st, err := OpenStore(b)
	if err != nil {
		return StateAccount{}, err
	}
	sa := StateAccount{store: st}
	sa.ResetTransient()
	return sa, nil
}

// CreateStateDB is an empty EVM state in memory, for tests and tools that
// never touch the node's database.
func CreateStateDB() StateAccount {
	sa, err := OpenStateDB(NewMemBackend())
	if err != nil {
		panic(err) // an empty memory backend cannot fail
	}
	return sa
}

var errNoStore = fmt.Errorf("evm state: not opened")

// st is the store; a state that was never opened is a storage fault.
func (sa *StateAccount) st() (*Store, error) {
	if sa.store == nil {
		return nil, errNoStore
	}
	return sa.store, nil
}

// mustStore turns a store error inside an EVM run into the StorageError panic.
func mustStore(err error) {
	if err != nil {
		panic(StorageError{Err: err})
	}
}

// runStore is the store for a call from inside an EVM run.
func (sa *StateAccount) runStore() *Store {
	st, err := sa.st()
	mustStore(err)
	return st
}

// ---- the store, forwarded (all with the caller holding the state lock) ----

// EVMRoot is the root of the contract tree (design sec. 2).
func (sa *StateAccount) EVMRoot() (common.Hash, error) {
	st, err := sa.st()
	if err != nil {
		return common.Hash{}, err
	}
	return st.EVMRoot()
}

// Native is the store's native key space (nil: the state was never
// opened).
func (sa *StateAccount) Native() *NativeSpace {
	if sa.store == nil {
		return nil
	}
	return sa.store.Native()
}

// NativeRoot is the root of the native tree over the current native state
// (Store.NativeRoot).
func (sa *StateAccount) NativeRoot() (common.Hash, error) {
	st, err := sa.st()
	if err != nil {
		return common.Hash{}, err
	}
	return st.NativeRoot()
}

// NativeRootAtE is the native root of the last persist point E, from EM
// (zero: the state was never opened). Same caveat as Height.
func (sa *StateAccount) NativeRootAtE() common.Hash {
	if sa.store == nil {
		return common.Hash{}
	}
	return sa.store.NativeRootAtE()
}

// Persist writes the persist point of height in one batch with
// extraDeletes and, last, extraPuts (Store.Persist).
func (sa *StateAccount) Persist(height int64, extraPuts []KV, extraDeletes [][]byte) error {
	st, err := sa.st()
	if err != nil {
		return err
	}
	return st.Persist(height, extraPuts, extraDeletes)
}

// Discard drops the transient state and the overlay: the state is E's.
func (sa *StateAccount) Discard() error {
	sa.ResetTransient()
	st, err := sa.st()
	if err != nil {
		return err
	}
	return st.Discard()
}

// DropCleanReads drops what the overlay holds only as a read cache.
func (sa *StateAccount) DropCleanReads() error {
	st, err := sa.st()
	if err != nil {
		return err
	}
	return st.DropCleanReads()
}

// WriteChanges writes the overlay's changed slots and records (the state
// dump; Store.WriteChanges).
func (sa *StateAccount) WriteChanges(w io.Writer) error {
	st, err := sa.st()
	if err != nil {
		return err
	}
	return st.WriteChanges(w)
}

// Stats reports the overlay's size.
func (sa *StateAccount) Stats() StoreStats {
	if sa.store == nil {
		return StoreStats{}
	}
	return sa.store.Stats()
}

// RootAt is the pair (evmRoot, nativeRoot) at a persist point
// (Store.RootAt).
func (sa *StateAccount) RootAt(height int64) (evmRoot, nativeRoot common.Hash, err error) {
	st, err := sa.st()
	if err != nil {
		return common.Hash{}, common.Hash{}, err
	}
	return st.RootAt(height)
}

// CanRewind reports whether the stored state can be rewound to target.
func (sa *StateAccount) CanRewind(target int64) error {
	st, err := sa.st()
	if err != nil {
		return err
	}
	return st.CanRewind(target)
}

// RewindTargets starts one walk of the journal chain that decides many
// rewind targets (Store.RewindTargets).
func (sa *StateAccount) RewindTargets() (*RewindTargets, error) {
	st, err := sa.st()
	if err != nil {
		return nil, err
	}
	return st.RewindTargets()
}

// PrepareRewind drops the transient state and prepares the rewind to target
// in memory (Store.PrepareRewind).
func (sa *StateAccount) PrepareRewind(target int64) (evmRoot, nativeRoot common.Hash, undone []int64, err error) {
	sa.ResetTransient()
	st, err := sa.st()
	if err != nil {
		return common.Hash{}, common.Hash{}, nil, err
	}
	return st.PrepareRewind(target)
}

// CommitRewind writes the prepared rewind (Store.CommitRewind).
func (sa *StateAccount) CommitRewind(target int64, extraDeletes [][]byte) error {
	st, err := sa.st()
	if err != nil {
		return err
	}
	return st.CommitRewind(target, extraDeletes)
}

// Height is E, the height whose state the database holds (-1: none). On a
// broken store it is memory's value: never decide on it then.
func (sa *StateAccount) Height() int64 {
	if sa.store == nil {
		return -1
	}
	return sa.store.Height()
}

// JournalFloor is F (-1: nothing pruned). Same caveat as Height.
func (sa *StateAccount) JournalFloor() int64 {
	if sa.store == nil {
		return -1
	}
	return sa.store.JournalFloor()
}

// ---- tokens ----

// TokenInfoOf is the RPC view of a token record.
func TokenInfoOf(t TokenRecord) TokenInfo {
	return TokenInfo{Name: string(t.Name), Symbols: string(t.Symbol), Decimals: t.Decimals, RegHeight: t.RegHeight}
}

// RegisterNewToken registers a as a token, at the height of the block whose
// execution registers it. It runs after the deployment finished and stays
// outside the transaction journal.
func (sa *StateAccount) RegisterNewToken(a common.Address, name string, symbol string, decimals uint8, height int64) error {
	st, err := sa.st()
	if err != nil {
		return err
	}
	return st.SetToken(a.ByteValue, &TokenRecord{RegHeight: height, Decimals: decimals, Name: []byte(name), Symbol: []byte(symbol)})
}

// TokenOf is the token registration of a; ok is false for an address that is
// not a registered token. The error is a local storage fault.
func (sa *StateAccount) TokenOf(a common.Address) (TokenInfo, bool, error) {
	st, err := sa.st()
	if err != nil {
		return TokenInfo{}, false, err
	}
	r, err := st.RecordOf(a.ByteValue)
	if err != nil {
		return TokenInfo{}, false, err
	}
	if r.Token == nil {
		return TokenInfo{}, false, nil
	}
	return TokenInfoOf(*r.Token), true, nil
}

// GetAllRegisteredTokens returns every registered token. The error is a
// local storage fault. A map: sort before any deterministic use.
func (sa *StateAccount) GetAllRegisteredTokens() (map[[common.AddressLength]byte]TokenInfo, error) {
	st, err := sa.st()
	if err != nil {
		return nil, err
	}
	ts, err := st.Tokens()
	if err != nil {
		return nil, err
	}
	out := make(map[[common.AddressLength]byte]TokenInfo, len(ts))
	for a, t := range ts {
		out[a] = TokenInfoOf(t)
	}
	return out, nil
}

// StorageError is the panic value of a state read that failed inside an EVM
// run, where vm.StateDB has no error return. Block application and the RPC
// view recover it and turn it into a local fault (blocks.ErrLocalStorage):
// never a verdict about the block, the transaction or the peer. An alias of
// common.StorageError (stage 3F, D15), which package account raises too.
type StorageError = common.StorageError

// ---- vm.StateDB ----

// CreateAccount writes nothing persistent (existence rule): an address has
// EVM state only through a non-default record. It marks a as created in this
// transaction (EIP-6780), journalled.
func (sa *StateAccount) CreateAccount(a common.Address) {
	if sa.createdInTx == nil {
		sa.createdInTx = map[[common.AddressLength]byte]bool{}
	}
	sa.journal = append(sa.journal, createAccountChange{addr: a.ByteValue, prev: sa.createdInTx[a.ByteValue]})
	sa.createdInTx[a.ByteValue] = true
}

// bigToBaseUnits converts an EVM *big.Int amount (base units, 1:1 with native
// QWD) to int64. ok is false when the amount is outside int64 range; callers
// saturate rather than wrap (unreachable with valid balances).
func bigToBaseUnits(amount *big.Int) (v int64, ok bool) {
	if amount == nil {
		return 0, true
	}
	if !amount.IsInt64() {
		return 0, false
	}
	return amount.Int64(), true
}

// BeginView isolates native balance changes for a single EVM query. The
// caller owns the StateAccount for the duration of the view.
func (sa *StateAccount) BeginView() {
	if sa.viewBalances != nil {
		panic("EVM view already active")
	}
	sa.viewBalances = make(map[[common.AddressLength]byte]int64)
}

func (sa *StateAccount) EndView() {
	if sa.viewBalances == nil {
		panic("no active EVM view")
	}
	sa.viewBalances = nil
}

func (sa *StateAccount) balance(addr [common.AddressLength]byte) int64 {
	if v, ok := sa.viewBalances[addr]; ok {
		return v
	}
	return account.GetBalance(addr)
}

func (sa *StateAccount) changeBalance(addr [common.AddressLength]byte, prev, next int64) {
	if prev == next {
		return
	}
	if sa.viewBalances != nil {
		old, exists := sa.viewBalances[addr]
		sa.journal = append(sa.journal, viewBalanceChange{addr: addr, prev: old, exists: exists})
		sa.viewBalances[addr] = next
		return
	}
	sa.journal = append(sa.journal, balanceChange{addr: addr, prev: prev})
	account.SetBalance(addr, next)
}

func (sa *StateAccount) AddBalance(a common.Address, amount *big.Int) {
	amt, ok := bigToBaseUnits(amount)
	if !ok {
		logger.GetLogger().Println("EVM AddBalance: amount exceeds int64 range, saturating", a.GetHex())
		amt = math.MaxInt64
	}
	prev := sa.balance(a.ByteValue)
	next := prev + amt
	if next < prev { // int64 overflow => saturate
		next = math.MaxInt64
	}
	sa.changeBalance(a.ByteValue, prev, next)
}

func (sa *StateAccount) SubBalance(a common.Address, amount *big.Int) {
	amt, ok := bigToBaseUnits(amount)
	if !ok {
		logger.GetLogger().Println("EVM SubBalance: amount exceeds int64 range, saturating", a.GetHex())
		amt = math.MaxInt64
	}
	prev := sa.balance(a.ByteValue)
	// amt is non-negative (EVM balances are uint256-derived) and both operands
	// are in [0, MaxInt64], so prev-amt cannot int64-underflow; a negative
	// result just means "insufficient balance" => floor at 0 (a native balance
	// must never go negative).
	next := prev - amt
	if next < 0 {
		next = 0
	}
	sa.changeBalance(a.ByteValue, prev, next)
}

func (sa *StateAccount) GetBalance(a common.Address) *big.Int {
	return new(big.Int).SetInt64(sa.balance(a.ByteValue))
}

func (sa *StateAccount) record(a common.Address) Record {
	r, err := sa.runStore().RecordOf(a.ByteValue)
	mustStore(err)
	return r
}

func (sa *StateAccount) GetNonce(a common.Address) uint64 {
	return sa.record(a).Nonce
}

func (sa *StateAccount) SetNonce(a common.Address, n uint64) {
	prev := sa.GetNonce(a)
	sa.journal = append(sa.journal, nonceChange{addr: a.ByteValue, prev: prev})
	mustStore(sa.runStore().SetNonce(a.ByteValue, n))
}

// GetCodeHash is zero for an address without code, else Keccak-256 of the
// code: the value the record commits to.
// GetCodeHash follows the Merge rule (stage 2D ruling I3, consensus through
// EXTCODEHASH): an address that does not exist in the EIP-161 sense (Empty)
// answers zero; an existing one without code (a funded EOA, an account with a
// nonce, a contract that deployed empty code) answers keccak256(""); one with
// code its Keccak. The store keeps the zero hash for "no code" - the record
// bytes and the root do not change.
func (sa *StateAccount) GetCodeHash(a common.Address) common.Hash {
	h := sa.record(a).CodeHash
	if h == (common.Hash{}) && !sa.Empty(a) {
		return emptyCodeHash
	}
	return h
}

// emptyCodeHash is keccak256 of no bytes.
var emptyCodeHash = crypto.Keccak256Hash(nil)

func (sa *StateAccount) GetCode(a common.Address) []byte {
	c, err := sa.runStore().Code(a.ByteValue)
	mustStore(err)
	return c
}

func (sa *StateAccount) SetCode(a common.Address, c []byte) {
	prev := sa.GetCode(a)
	sa.journal = append(sa.journal, codeChange{addr: a.ByteValue, prevCode: prev})
	mustStore(sa.runStore().SetCode(a.ByteValue, c))
}

func (sa *StateAccount) GetCodeSize(a common.Address) int {
	return len(sa.GetCode(a))
}

func (sa *StateAccount) AddRefund(gas uint64) {
	sa.refund += gas
}
func (sa *StateAccount) SubRefund(gas uint64) {
	if gas > sa.refund {
		sa.refund = 0 // clamp; refund is not applied to the fee this phase (DB-C4 accounting-only)
		return
	}
	sa.refund -= gas
}
func (sa *StateAccount) GetRefund() uint64 {
	return sa.refund
}

// GetCommittedState is the slot's value at the start of the transaction
// (S6-06). It used to return the current value, which priced SSTORE unlike
// Ethereum (EIP-2200/3529).
func (sa *StateAccount) GetCommittedState(a common.Address, h common.Hash) common.Hash {
	if m, ok := sa.originStorage[a.ByteValue]; ok {
		if v, ok := m[h]; ok {
			return v
		}
	}
	return sa.GetState(a, h)
}

func (sa *StateAccount) GetState(a common.Address, h common.Hash) common.Hash {
	v, err := sa.runStore().Slot(a.ByteValue, h)
	mustStore(err)
	return v
}

// SetState sets a slot; zero deletes it (absent and zero are one state).
func (sa *StateAccount) SetState(a common.Address, h common.Hash, h2 common.Hash) {
	prev := sa.GetState(a, h)
	if sa.originStorage == nil {
		sa.originStorage = map[[common.AddressLength]byte]map[common.Hash]common.Hash{}
	}
	origin, ok := sa.originStorage[a.ByteValue]
	if !ok {
		origin = map[common.Hash]common.Hash{}
		sa.originStorage[a.ByteValue] = origin
	}
	if _, recorded := origin[h]; !recorded {
		origin[h] = prev
	}
	sa.journal = append(sa.journal, slotChange{addr: a.ByteValue, key: h, prev: prev})
	mustStore(sa.runStore().SetSlot(a.ByteValue, h, h2))
}

// Suicide marks a self-destruct for this transaction (transient, journalled).
// What it removes is decided at FinaliseTx (EIP-6780).
func (sa *StateAccount) Suicide(a common.Address) bool {
	if !sa.createdInTx[a.ByteValue] && !sa.Exist(a) {
		return false
	}
	if sa.suicided == nil {
		sa.suicided = map[[common.AddressLength]byte]bool{}
	}
	if !sa.suicided[a.ByteValue] {
		sa.journal = append(sa.journal, suicideChange{addr: a.ByteValue})
		sa.suicided[a.ByteValue] = true
	}
	return true
}

func (sa *StateAccount) HasSuicided(a common.Address) bool {
	return sa.suicided[a.ByteValue]
}

// Exist reports whether a has EVM state: its record is non-default (a nonce,
// code, a token or a non-zero slot). A CALL to a precompile or a value
// transfer to a fresh address leaves none.
func (sa *StateAccount) Exist(a common.Address) bool {
	ok, err := sa.runStore().HasState(a.ByteValue)
	mustStore(err)
	return ok
}

// Empty returns whether the given account is empty per EIP-161
// (nonce == 0 && code == 0 && balance == 0).
func (sa *StateAccount) Empty(a common.Address) bool {
	r := sa.record(a)
	return r.Nonce == 0 && r.CodeHash == (common.Hash{}) && sa.GetBalance(a).Sign() == 0
}

// PrepareAccessList resets the warm address/slot sets for a new transaction
// and pre-warms the sender, destination, precompiles, and the tx's EIP-2930
// access list, per EIP-2929/2930. This bypasses the journal since it only
// happens at the start of a transaction, before any snapshot can be taken.
func (sa *StateAccount) PrepareAccessList(sender common.Address, dest *common.Address, precompiles []common.Address, txAccesses types.AccessList) {
	sa.accessAddrs = map[[common.AddressLength]byte]bool{}
	sa.accessSlots = map[[common.AddressLength]byte]map[common.Hash]bool{}
	sa.addAddrNoJournal(sender)
	if dest != nil {
		sa.addAddrNoJournal(*dest)
	}
	for _, p := range precompiles {
		sa.addAddrNoJournal(p)
	}
	for _, tuple := range txAccesses {
		sa.addAddrNoJournal(tuple.Address)
		for _, h := range tuple.StorageKeys {
			sa.addSlotNoJournal(tuple.Address, h)
		}
	}
}

func (sa *StateAccount) addAddrNoJournal(a common.Address) {
	sa.accessAddrs[a.ByteValue] = true
}

func (sa *StateAccount) addSlotNoJournal(a common.Address, slot common.Hash) {
	m, ok := sa.accessSlots[a.ByteValue]
	if !ok {
		m = map[common.Hash]bool{}
		sa.accessSlots[a.ByteValue] = m
	}
	m[slot] = true
}

func (sa *StateAccount) AddressInAccessList(addr common.Address) bool {
	return sa.accessAddrs[addr.ByteValue]
}

func (sa *StateAccount) SlotInAccessList(addr common.Address, slot common.Hash) (addressOk bool, slotOk bool) {
	addressOk = sa.accessAddrs[addr.ByteValue]
	if m, ok := sa.accessSlots[addr.ByteValue]; ok {
		slotOk = m[slot]
	}
	return addressOk, slotOk
}

// AddAddressToAccessList adds the given address to the access list. This operation is safe to perform
// even if the feature/fork is not active yet
func (sa *StateAccount) AddAddressToAccessList(addr common.Address) {
	if sa.accessAddrs == nil {
		sa.accessAddrs = map[[common.AddressLength]byte]bool{}
	}
	if !sa.accessAddrs[addr.ByteValue] {
		sa.journal = append(sa.journal, accessAddrChange{addr: addr.ByteValue})
		sa.accessAddrs[addr.ByteValue] = true
	}
}

// AddSlotToAccessList adds the given (address,slot) to the access list. This operation is safe to perform
// even if the feature/fork is not active yet
func (sa *StateAccount) AddSlotToAccessList(addr common.Address, slot common.Hash) {
	sa.AddAddressToAccessList(addr)
	if sa.accessSlots == nil {
		sa.accessSlots = map[[common.AddressLength]byte]map[common.Hash]bool{}
	}
	m, ok := sa.accessSlots[addr.ByteValue]
	if !ok || !m[slot] {
		sa.journal = append(sa.journal, accessSlotChange{addr: addr.ByteValue, slot: slot})
		sa.addSlotNoJournal(addr, slot)
	}
}

// RevertToSnapshot undoes the journal down to sn, newest first. Every undo
// writes the previous value back into the overlay through the store's
// setters, so a change set and reverted leaves no trace in the root, the
// existence of a record, the persist journal or the stored bytes.
func (sa *StateAccount) RevertToSnapshot(sn int) {
	if sn < 0 {
		sn = 0
	}
	if sn > len(sa.journal) {
		sn = len(sa.journal)
	}
	for i := len(sa.journal) - 1; i >= sn; i-- {
		sa.journal[i].revert(sa)
	}
	sa.journal = sa.journal[:sn]
}

func (sa *StateAccount) Snapshot() int {
	return len(sa.journal)
}

func (sa *StateAccount) AddLog(l *types.Log) {
	sa.journal = append(sa.journal, logChange{})
	sa.logs = append(sa.logs, l)
}

// GetLogs returns the logs accumulated during the current execution.
func (sa *StateAccount) GetLogs() []*types.Log { return sa.logs }

// ClearLogs resets the per-execution log buffer (call before running a tx).
func (sa *StateAccount) ClearLogs() { sa.logs = nil }

// ClearSuicided resets the per-execution suicide set (call before running a tx).
func (sa *StateAccount) ClearSuicided() { sa.suicided = map[[common.AddressLength]byte]bool{} }

// ClearAccessList resets the per-execution EIP-2929 warm address/slot sets
// (call before running a tx).
func (sa *StateAccount) ClearAccessList() {
	sa.accessAddrs = map[[common.AddressLength]byte]bool{}
	sa.accessSlots = map[[common.AddressLength]byte]map[common.Hash]bool{}
}

// ResetTransient clears all per-transaction execution state (journal, logs,
// suicides, access list, refund, origin values, the created-in-transaction
// set). Call it before each top-level VM invocation so transient state never
// leaks across transactions on the shared singleton StateAccount. The
// overlay is not touched.
func (sa *StateAccount) ResetTransient() {
	sa.journal = nil
	sa.logs = nil
	sa.suicided = map[[common.AddressLength]byte]bool{}
	sa.accessAddrs = map[[common.AddressLength]byte]bool{}
	sa.accessSlots = map[[common.AddressLength]byte]map[common.Hash]bool{}
	sa.refund = 0
	sa.originStorage = nil
	sa.createdInTx = map[[common.AddressLength]byte]bool{}
}

// FinaliseTx applies what a successful transaction leaves for its end:
// SELFDESTRUCT under EIP-6780. An address that self-destructed and was
// created in this same transaction loses its nonce, code and every slot this
// transaction wrote for it - it had no state before (the collision check of
// CREATE), so its record becomes the default again: no leaf, no key, no code
// stored. Any other self-destruct keeps code, storage and nonce (its balance
// already moved). Call it only after the transaction succeeded; a reverted
// one has already unmarked its self-destructs through the journal.
func (sa *StateAccount) FinaliseTx() {
	for addr := range sa.suicided {
		if !sa.createdInTx[addr] {
			continue
		}
		st := sa.runStore()
		for _, e := range sa.journal {
			if c, ok := e.(slotChange); ok && c.addr == addr {
				mustStore(st.SetSlot(addr, c.key, common.Hash{}))
			}
		}
		mustStore(st.SetCode(addr, nil))
		mustStore(st.SetNonce(addr, 0))
	}
	sa.suicided = map[[common.AddressLength]byte]bool{}
}

// AddPreimage keeps nothing: KECCAK256 preimages are not state (F-EVM-01),
// and recording is off in every interpreter configuration.
func (sa *StateAccount) AddPreimage(h common.Hash, b []byte) {}
