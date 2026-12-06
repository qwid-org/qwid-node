# Stage 2D: EVM state storage, commitment and implicit-view gas - Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Close EVM-02 (implicit views metered in declared gas) and EVM-08 (EVM state committed by a sparse Merkle tree per address and stored per key with a values-only undo journal), with EVM-03, EVM-06 and EIP-6780 SELFDESTRUCT that the rebuild carries.

**Architecture:** The EVM section of the state root becomes one 32-byte root of a contract tree whose leaves hash per-address records (nonce, code hash, storage-tree root, token hash). `blocks.State` keeps implementing `vm.StateDB` over three layers: transaction journal, an overlay of changes since the last persist point, the database (current state per key). A persist point writes ONE batch (changed keys, tree nodes, undo journal, `EM`, `SC`); a rewind replays journal values and recomputes the tree with the same code. Implicit views run under a fixed cap that `MinGasUsage` charges.

**Tech Stack:** Go (run as `unset GOROOT; /usr/local/go/bin/go`, never `-mod=mod`), RocksDB (`database`), Blake2b-256 (`common` hashing as `blocks/stateRoot.go:54`), the in-tree EVM (`core/evm`).

**Spec:** `docs/superpowers/specs/2026-12-06-stage2d-evm-state-design.md` (authority; "design sec. N" below). Facts about today's code: `docs/superpowers/specs/2026-12-06-stage2d-recon.md` ("recon A5" etc.). Project rules: `CLAUDE.md`.

Task numbering: the design's Task 1 (2C carry-over) is already on the branch (586d529 and its follow-up); this plan's Tasks 1..8 are the design's Tasks 2..9.

## Global Constraints

Consensus (copied from the design; a reviewer checks every task against these):

- H is unkeyed Blake2b-256. `path = H(key)`, key = the 32-byte slot key (storage tree) or the 20-byte address (contract tree); a path preimage carries no tag. Bit i of a path, i in 0..255, is `(path[i/8] >> (7 - i%8)) & 1`; 0 goes left.
- `EMPTY` = 32 zero bytes. `leaf(path, V) = H(tagL || path || V)`. `inner(l, r) = H(tagI || l || r)`. `Root(S, d)`: `EMPTY` if S is empty; `leaf(path, V)` if S has one element (whatever d is); otherwise `inner(Root(S0, d+1), Root(S1, d+1))`. Single-leaf subtrees collapse at any depth; a chain of inner nodes with one empty child is NOT skipped.
- Tags: storage tree tagL = 0x00, tagI = 0x01; contract tree tagL = 0x02, tagI = 0x03; record hash 0x04; token hash 0x05.
- Encodings: `u64` = 8 bytes little-endian; `bytes(b)` = `u64(len(b)) || b`.
- `tokenHash` = 32 zero bytes if the address is not a registered token, else `H(0x05 || u64(regHeight) || u64(decimals) || bytes(name) || bytes(symbol))`. `recHash = H(0x04 || u64(nonce) || codeHash || storageRoot || tokenHash)`. `evmRoot = Root({ (H(address), recHash) : record of address is non-default })`, tags 0x02/0x03.
- `codeHash`: 32 zero bytes if code was never set, else Keccak-256 of the code (what `GetCodeHash` returns). `storageRoot`: `EMPTY` for no storage. `regHeight`: height of the block whose execution registered the token.
- Zero = delete: the storage tree commits slots with value != 0; `SetState(k, 0)` removes the leaf; absent and zero are one state.
- Existence rule: an address has EVM state iff its record is non-default (nonce 0, zero codeHash, `EMPTY` storageRoot, zero tokenHash = default: no leaf, no database key). `Exist(a)` = "record of a is non-default"; `CreateAccount` writes nothing persistent; `Empty` is unchanged.
- State root: sections `"accounts"`, `"recovery-binds"`, `"staking"`, `"dex"` byte-for-byte as today, then `section("evm") = bytes("evm")`, `bytes(evmRoot) = u64(32) || evmRoot`, and nothing else. Genesis `evmRoot = EMPTY`; block 0's header field stays `GenesisConfigDigest`.
- SELFDESTRUCT is EIP-6780: the balance moves; record and slots are removed only for an address CREATED IN THE SAME TRANSACTION.
- `ImplicitViewGas = 50_000`, `TokenViewsPerDeploy = 3`, `DexViewsPerOrder = 2`, `MaxTokenTextBytes = 64`. Reserve: 100,000 gas per DEX order, 150,000 per token-shaped deploy, added to `MinGasUsage`. DEX floor 241,600 -> 341,600 gas (16 bytes of OptData). `GasUsageEstimate` = reserve + 10 x (floor - reserve), capped at `MaxGasUsage`. The deploy runs on `evmGasBudget(GasUsage) - reserve`. New-slot gas stays 20,000. The constant is never raised to make a test pass.
- ABI string rule, for the return data `ret` of `name()` and of `symbol()`: (1) `len(ret) >= 64`; (2) the first 32-byte word equals 0x20 in full (31 zero bytes, then 0x20); (3) in the second word the top 24 bytes are zero and the low 8 bytes, big-endian, give a length L with 1 <= L <= `MaxTokenTextBytes`; (4) `len(ret) >= 64 + L`. The text is `ret[64:64+L]`, byte-exact; padding and trailing bytes are ignored. L = 0 fails.
- `decimals()` return shape (ruling 9): at least 32 bytes; the first 32-byte word is read with `common.Int64FromSCWord` (top 24 bytes zero) and must be in 0..18; trailing bytes are ignored; shorter data fails.
- `evmGasBudget(GasUsage) - reserve` saturates at 0.
- Registration needs `name()` and `symbol()` passing the rule and `decimals()` a word in 0..18. A view that errs, exceeds its cap or fails to decode: deployed, NOT registered, never a block error. A DEX balance view that fails: order skipped, fee paid. Implicit views are reverted on every exit and run with the block being applied as context (price: the parent's).

Node-local (design sec. 3, 5, 6):

- Prefixes: `ES` address(20)+slot key(32) -> 32-byte value, never zero; `ER` address(20) -> record; `EC` codeHash(32) -> code, non-empty; `EN` address(20)+depth(2)+path prefix (ceil(depth/8) bytes, unused bits 0) -> storage-tree node; `EA` depth(2)+path prefix -> contract-tree node; `ET` address(20) -> one byte; `EU` height(8, BIG-endian)+chunk(4, big-endian) -> undo journal; `EM` (single key) -> E, evmRoot at E, journal floor F, contract-tree root reference. `EV` is removed. `SC`+height stays little-endian (`stateCommitKey`).
- Stored bytes are a deterministic function of the committed state: a collapse deletes every node key below it; an empty tree has no node key; an `EC` key exists iff some record names its hash.
- Persist cadence: exactly today's snapshot points - every live block, the end of a sync batch (skipped after a failed block), every `NumberOfHashesInBucket` (20) blocks and the end of a kept-suffix re-application, genesis. `PersistEVMState` is called LAST, after `StoreAccounts`, `StoreStakingAccounts`, `StoreDexAccounts`, and writes ONE batch that also carries `SC`+height. A journal record is written at every persist point, even when nothing changed.
- Journal contents (values only): previous persist height and the evmRoot at that height; per changed slot: address, slot key, OLD value (zero = was absent); per changed record: the OLD nonce, codeHash, token fields, or "default"; the code hashes whose `EC` key this persist point created. No tree node, no `ET`, no `EM` bytes. Chunks of at most 1 MiB.
- Retention: at every persist point, on every path, records with height <= E - `SnapshotRetentionBlocks` (4320) are deleted oldest first, at most 64 a call; F becomes the highest deleted height. No deep rewind below F.
- Failure policy (R1, R5): a failed persist (root, old-value read, `CommitBatch`), a rewind that fails after any state was touched, and a rewind whose recomputed root mismatches are FATAL (log what and at which height, stop). A rewind refused before anything is touched changes nothing. Native snapshots are never written ahead of the EVM state.
- Refusal checks before the native loads: `CanRewindEVMState(target)` runs BEFORE `LoadAccounts`/`LoadStakingAccounts`/`LoadDexAccounts` and touches nothing.
- A database read error is a LOCAL fault, never the block's or the peer's (ruling 1): in block application (token lookup included) it aborts the block through the existing reset-to-parent path with the error logged; the block is NOT marked bad and the peer is NOT penalised; pool admission refuses without charging the peer; the producer filter holds the transaction back.
- Rewind refusals cover the native state too (ruling 2): before anything is touched the rewind verifies that the accounts, staking and DEX snapshots the target needs can be read and decoded. Genesis stores a DEX snapshot at height 0. Fatal remains only for a failure or mismatch after state was touched.
- Journal floor F = -1 until something is pruned; the height-0 journal record names previous height -1 with root `EMPTY` (ruling 3). Genesis is a full persist point, called last, fatal on error (ruling 6).
- No memory backend in a node binary (ruling 5): `InitStateDB()` binds to the database and fails loudly without one; only tests select the memory backend, through one helper referenced from `_test.go` files alone.
- Errors (R4): `EVMRoot` and persist return errors, never panic. Inside an EVM run only, a database read error is a typed panic caught by the recover of block application or of the RPC dispatcher. A node-local storage failure is never a deterministic "skip".

Project rules:

- Check/apply parity: a transaction that passes `CheckBlockTransfers` must not fail in `ProcessTransaction`; a rule added to one is added to pool admission and `FilterUnbuildableTransactions`, or its failure is non-fatal (design sec. 10).
- Never read or write `~/.qwid`; tests use temporary directories (`internal/testhome`, `t.TempDir()`). Shipped `genesis/config/*.json` and `docs/releases/` are not edited. No migration code.
- CLAUDE.md follows every changed rule, in the task that changes it.
- Tests first; each guard test is seen failing before its fix. Every task ends with `unset GOROOT; /usr/local/go/bin/go build ./... && /usr/local/go/bin/go vet ./... && /usr/local/go/bin/go test ./...` and commits whose subject starts `AUD5-2D-<n> `. Local commits on `feature/audit-1205-stage2`; never push; no bare `git stash`.

## Review Focus

1. A slot set, then zeroed, in one transaction that then reverts (and the same across two transactions between persist points; and a slot written back to its base value): root and `ES` keys must equal "never touched". Pinned by `TestSlotSetZeroedReverted` (Task 4, store level) and `TestStateOpsMatchReference` (Task 5, through the transaction journal).
2. A rewind across a sync batch boundary: tip on live cadence, target a batch end below one or more batches; and a failed block in the middle of a batch (the batch's earlier blocks are dropped with the overlay). Pinned by `TestRewindAcrossSyncBatchBoundary` and `TestFailedBlockInBatchDropsTheBatch` (Task 7).
3. A crash between the native snapshots of height h and the EVM batch: native snapshots at h exist without `SC`+h; start-up must land on E and re-sync to the same root. Pinned by `TestCrashBeforePersistBatch` live and batch variants (Task 7), with the library half in `TestPersistFaults` (Task 4).
4. A token whose `name()` returns exactly 64 / 65 text bytes, an offset word 0x21, a length with a high bit set, or data one byte short. Pinned by `TestTokenTextFromABI` and `TestTokenRegistrationABIClauses` (Task 1).
5. A contract created and self-destructed in one transaction (no record, no `EC` key, no registration), also when a later rewind crosses that block. Pinned by `TestCreateAndDestroyInOneTransaction` (Task 5) and a case of `TestRewindEqualsNeverAppliedWired` (Task 7).

---

### Task 1: EVM-02 and EVM-06 on the OLD state layout (design Task 2; sec. 8, 10)

**Files:**
- Modify: `common/const.go`, `common/typesVM.go` (`GetStringFromSCBytes` removed), `common/qwid_findings_spec_test.go`, `transactionsDefinition/transaction.go` (`:95-117`), `blocks/evaluate.go` (`:209-335`, `:426-470`, `:559-613`, `:680-690`, `:768`, `:882-1012`), `core/stateDB/const.go` (deleted), `rpc/server/server.go` (selector import), CLAUDE.md.
- Create: `common/tokenSelectors.go`, `common/tokenText.go`, `transactionsDefinition/tokenShaped.go`, `blocks/implicitView.go`.
- Test: `common/tokenText_test.go`, `transactionsDefinition/implicit_view_reserve_test.go`, `blocks/aud5_2d1_implicit_view_test.go`; ported: `blocks/{block_test,sc_token_registration_test,sc_endtoend_test,audit_2026_11_12_full_test,audit_1205_evm05_test,audit_1205_web05_test,evm_hardening_test,evm_reset_test,s606_chainid_test,view_error_test}.go`.

**Interfaces:**
- Consumes: nothing from this plan.
- Produces:
  - `common.ImplicitViewGas int64 = 50_000`, `common.TokenViewsPerDeploy int64 = 3`, `common.DexViewsPerOrder int64 = 2`, `common.MaxTokenTextBytes = 64`.
  - `common.SelectorName`, `SelectorSymbol`, `SelectorDecimals`, `SelectorBalanceOf`, `SelectorTransfer` (`[]byte`, the five values of `core/stateDB/const.go:7-11`).
  - `common.TokenTextFromABI(ret []byte) (text []byte, ok bool)`.
  - `transactionsDefinition.TokenShaped(optData []byte) bool` (replaces `blocks.IsTokenToRegister`).
  - `func (mt *Transaction) ImplicitViewReserve() int64`.
  - `blocks.implicitView(contract common.Address, input []byte, bl Block) (ret []byte, gasUsed uint64, err error)`.
  - `blocks.GetBalance(coin, owner common.Address, bl Block) (int64, error)`; `blocks.GenerateOptDataDEX(tx transactionsDefinition.Transaction, operation int, reserved int64, bl Block) ([]byte, common.Address, int64, int64, int64, error)`.
  - `blocks.GetViewFunctionReturns` no longer exists; tests that need an uncapped-ish view use `GetViewFunctionReturnsRPC`.

- [ ] **Step 1: failing tests for the pure rules.** `TestTokenTextFromABI` (table): offset word 0x20 with L = 1, 32, 64 -> ok, text byte-exact (invalid UTF-8 kept); L = 64 with 100 trailing bytes -> ok; offset word 0x21 -> not ok; offset 0x20 preceded by a non-zero byte in the first 31 -> not ok; a set bit in the length word's top 24 bytes -> not ok; L = 0 -> not ok; L = 65 -> not ok; `len(ret) = 64 + L - 1` -> not ok; `len(ret) = 63` -> not ok. `TestTokenShaped`: all five selectors anywhere in OptData -> true; any one missing -> false. `TestImplicitViewReserve`: DEX order -> 100,000; token-shaped deploy (empty recipient) -> 150,000; token-shaped bytes sent to a non-empty recipient -> 0; plain transfer -> 0. `TestGasFloorsWithReserve`: DEX order with 16 bytes of OptData has `MinGasUsage() == 341_600` and `GasUsageEstimate() == 341_600`; a token-shaped deploy's `GasUsageEstimate() == 150_000 + 10*(MinGasUsage()-150_000)` below the cap and `MaxGasUsage` at it; a DEX order declaring 241,600 and a token-shaped deploy declaring its old floor fail `Verify` (guard: both pass again if the reserve is removed from `MinGasUsage`).
- [ ] **Step 2:** run `go test ./common ./transactionsDefinition -run 'TokenText|TokenShaped|ImplicitViewReserve|GasFloors'`; expected: build failure (undefined names).
- [ ] **Step 3:** implement the constants, selectors, `TokenTextFromABI`, `TokenShaped`, `ImplicitViewReserve`, and the two gas functions as the Global Constraints state them. `TokenShaped` is the byte search of `evaluate.go:956-974` unchanged. Delete `GetStringFromSCBytes` and `core/stateDB/const.go`; port their users. Run Step 2's command: PASS.
- [ ] **Step 4: failing execution tests** in `blocks/aud5_2d1_implicit_view_test.go`, contracts as hand-assembled bytecode fixtures in the test file:
  - `TestImplicitViewCap`: a view that loops forever returns an out-of-gas error with `gasUsed == 50_000`; the block containing its deploy stays valid.
  - `TestTokenRegistrationABIClauses`: one token-shaped deploy per failing clause of Step 1 for `name()` and for `symbol()`, plus failing `decimals()` (reverts; returns 19; returns 31 bytes; a non-zero byte in the word's top 24), and `decimals()` returning 18 followed by trailing bytes registers -> contract deployed (code present), NOT registered, block valid, and the state root equal on two independent applications; L = 64 with trailing bytes -> registered with exactly those 64 bytes.
  - `TestFailedDecimalsNoLongerRegistersWithZero` (guard for O4).
  - `TestImplicitViewLeavesNoState`: `balanceOf` that CALLs precompile 0x100 during a DEX order -> state root before == after for a skipped order (guards C7 and recon H3).
  - `TestDeployRunsOnDeclaredMinusReserve`: a token-shaped deploy whose constructor needs G gas succeeds when declaring G + 150,000 + intrinsic and runs out of gas one unit below.
  - `TestBalanceViewSeesAppliedBlock`: a token whose `balanceOf` returns NUMBER (and one returning TIMESTAMP, one the 0x100 price): the DEX views see the applied block's number and time and the parent's price; no `LoadBlock` on the path (the test runs with the tip block absent from the database).
  - `TestTemplateViewCosts`: the five views of `smartContracts/contract.sol`'s template through `implicitView`; logs each cost; fails above 50,000; `t.Logf` a REPORT line for any above 25,000 (the task report repeats those lines; the constant is not changed).
- [ ] **Step 5:** run `go test ./blocks -run 'ImplicitView|TokenRegistration|FailedDecimals|DeployRunsOn|BalanceViewSees|TemplateViewCosts'`; expected: FAIL.
- [ ] **Step 6:** implement `implicitView`: `StaticCall` with `uint64(common.ImplicitViewGas)`, `PrepareAccessList` as today (`evaluate.go:942`), `State.Snapshot()` before, `RevertToSnapshot` + `ResetTransient` after on every exit including panic (defer), `bl` as the block context. Rewrite the registration block (`evaluate.go:565-597`): three `implicitView` calls; register only if `TokenTextFromABI` accepts name and symbol and `tokenDecimalsFromWord` accepts `decimals()`; a view error leaves `decimalsOK` false. `GetBalance` takes `bl`, drops `LoadBlock`. `EvaluateSC` deploy budget: `evmGasBudget(tx.GasUsage) - uint64(tx.ImplicitViewReserve())`, saturating at 0. Delete `GetViewFunctionReturns` and `IsTokenToRegister`; port their tests.
- [ ] **Step 7:** run Step 5's command: PASS. Fix every existing test that hard-codes the old DEX floor or a 32-byte token name (recon G: `sc_endtoend_test.go`, `audit_1205_evm04_test.go`, `s707_dex_limit_test.go`, website/webui decimals tests).
- [ ] **Step 8:** CLAUDE.md: the gas paragraph (`MinGasUsage` includes the view reserve; estimate formula), the registration rules, the DEX floor, "~439 orders a block". Full build, vet, suite. Commit `AUD5-2D-1 implicit views capped at 50,000 gas and charged in the declared floor; ABI string rule; a failed token view does not register`.

### Task 2: Database additions (design Task 3; sec. 3)

**Files:** Modify `database/DbRocksDB.go` (`:186-245`, `:388-417`). Test: `database/optional_fault_test.go`.

**Interfaces - Produces:**
- `func (db *BlockchainDB) GetOptional(key []byte) (value []byte, found bool, err error)` - `found` from `value.Exists()`; a stored empty value is `(empty, true, nil)`.
- `func (b *Batch) SetTag(tag string)`; `type BatchFault int` with `BatchFaultNone`, `BatchFaultBeforeWrite` (nothing written, error returned), `BatchFaultAfterWrite` (written, error returned); `func SetBatchFaultForTest(hook func(tag string) BatchFault) (restore func())`. The hook is nil outside tests; `CommitBatch` consults it once per call.

- [ ] **Step 1:** failing tests: `TestGetOptional` (absent -> `(nil,false,nil)`; present with a value; present with an EMPTY value -> `found` true; closed database -> error, `found` false). `TestCommitBatchFaults` (before-write: error, no key of the batch readable; after-write: error, every key readable; a batch with another tag unaffected; `restore()` removes the hook).
- [ ] **Step 2:** run `go test ./database -run 'GetOptional|CommitBatchFaults'`: build failure.
- [ ] **Step 3:** implement. **Step 4:** run: PASS. Full build, vet, suite.
- [ ] **Step 5:** commit `AUD5-2D-2 database: GetOptional tells absent from failed; tagged batches with a test-only commit fault seam`.

### Task 3: The tree library (design Task 4; sec. 1, 2)

**Files:**
- Create: `core/stateDB/smt.go` (hashing, references, `UpdateTree`), `core/stateDB/smt_reference.go` (the naive reference; non-test, `cmd/checkEVMState` uses it), `core/stateDB/smt_vectors_gen_test.go` (regenerates the file under `-update-smt-vectors`), `core/stateDB/testdata/smt_vectors.json`.
- Test: `core/stateDB/smt_test.go`, `core/stateDB/smt_fuzz_test.go`, `core/stateDB/smt_bench_test.go`.

**Interfaces - Produces** (package `stateDB`; no database import in these files):
- `type TreeTags struct{ Leaf, Inner byte }`; `var StorageTreeTags = TreeTags{0x00, 0x01}`; `var ContractTreeTags = TreeTags{0x02, 0x03}`; `const RecordHashTag byte = 0x04`; `const TokenHashTag byte = 0x05`; `var EmptyRoot common.Hash`.
- `func PathOf(key []byte) common.Hash`; `func PathBit(path common.Hash, i int) byte`; `func LeafHash(t TreeTags, path, value common.Hash) common.Hash`; `func InnerHash(t TreeTags, l, r common.Hash) common.Hash`.
- `func TokenHash(regHeight int64, decimals uint8, name, symbol []byte) common.Hash`; `func RecordHash(nonce uint64, codeHash, storageRoot, tokenHash common.Hash) common.Hash`.
- `type RefKind byte` (`RefEmpty`, `RefLeaf`, `RefInner`); `type Ref struct { Kind RefKind; Path common.Hash; Hash common.Hash }` (`Path` set for a leaf only); `func (r Ref) RootHash() common.Hash` (`EmptyRoot` for `RefEmpty`); `func (r Ref) Encode() []byte`; `func DecodeRef(b []byte) (Ref, int, error)`.
- `type NodeStore interface { GetNode(depth uint16, path common.Hash) (left, right Ref, found bool, err error); PutNode(depth uint16, path common.Hash, left, right Ref); DeleteNode(depth uint16, path common.Hash) }` - a node is identified by its depth and the first `depth` bits of `path`.
- `func NodeKeySuffix(depth uint16, path common.Hash) []byte` = depth (2 bytes big-endian) + the first ceil(depth/8) path bytes with unused bits cleared.
- `type Change struct { Path, Value common.Hash; Delete bool }`; `func UpdateTree(t TreeTags, ns NodeStore, root Ref, changes []Change) (Ref, error)` - the result is independent of the order of `changes`; a change equal to what the tree holds writes nothing; a delete of an absent path is a no-op.
- `func ReferenceRoot(t TreeTags, pairs map[common.Hash]common.Hash) common.Hash` - `Root(S, d)` literally, over sorted pairs.
- `func TreeHashCount() uint64`, `func ResetTreeHashCount()` (counts `LeafHash` + `InnerHash` calls; for T7).

- [ ] **Step 1:** write `ReferenceRoot`, the hashing functions and the vector generator; generate and commit `smt_vectors.json` with the design's list: empty; one leaf; two leaves splitting at bit 0; two sharing 1, 7, 8 and 9 leading bits (paths given directly); three leaves; each of those with one leaf then deleted; 100 random pairs (seeded); one full contract record (`RecordHash` with a token) and the contract-tree root over 3 records. Hand-check in the test: empty = 32 zero bytes; one leaf = `H(0x00 || path || V)` computed inline with `blake2b`.
- [ ] **Step 2:** failing tests (T2, T1 tree level) against a map-backed `NodeStore` in the test file: `TestVectors` (reference AND `UpdateTree` reproduce every vector); `TestOrderIndependence` (all 720 permutations of 6 inserts give one root and one node-key set); `TestDeleteRestoresRoot` (root and node-key set after insert+delete equal before); `TestCollapseLeavesNoNodeBelow` (two leaves sharing 9 bits, delete one: zero node keys remain; three leaves, delete one: only the nodes of the remaining pair); `TestEmptyTreeHasNoNodes`; `TestLeafHashIndependentOfDepth`; `TestTagsSeparateTrees` (same pairs, storage tags vs contract tags: different roots); `TestNoChangeWritesNothing` (counting store); `FuzzTreeAgainstReference` (random set / overwrite / delete batches; after every batch root == `ReferenceRoot` and the node-key set == that of a tree built fresh from the final pairs).
- [ ] **Step 3:** run `go test ./core/stateDB -run 'Vectors|OrderIndependence|DeleteRestores|Collapse|EmptyTree|LeafHash|TagsSeparate|NoChangeWrites' && go test ./core/stateDB -run xxx -fuzz FuzzTreeAgainstReference -fuzztime 30s`: FAIL (no `UpdateTree`).
- [ ] **Step 4:** implement `UpdateTree`: sort changes by path, recurse by bit from the root reference, read a node only where two or more keys or an existing inner node meet, collapse a subtree left with one leaf to that leaf's reference and `DeleteNode` everything below. Run Step 3: PASS.
- [ ] **Step 5 (T7, tree level):** `BenchmarkTreeUpdate10Of{1e3,1e5,1e6}` and `TestTreeUpdateHashCountIsLogarithmic`: changing 10 leaves in trees of 10^3, 10^5, 10^6 leaves costs at most `10 * (log2(n) + 4) + 16` hashes each (asserted with `TreeHashCount`; the 10^6 case under `testing.Short()` skip).
- [ ] **Step 6:** full build, vet, suite. Commit `AUD5-2D-3 sparse Merkle tree with single-leaf collapse over an abstract node store; naive reference and frozen vectors`.

### Task 4: The store as a library next to the old state, not wired (design Task 5; sec. 2-6)

Nothing outside `core/stateDB` and `common/const.go` changes; `blocks.State` still runs on the old maps at the end of this task.

**Files:**
- Modify: `common/const.go` (new prefixes; `EV` stays until Task 5).
- Create: `core/stateDB/backend.go`, `core/stateDB/store.go` (layers, records, code, tokens), `core/stateDB/store_root.go`, `core/stateDB/store_persist.go` (batch, journal encoding), `core/stateDB/store_rewind.go`.
- Test: `common/prefix_distinct_test.go`, `core/stateDB/store_test.go`, `core/stateDB/store_persist_test.go`, `core/stateDB/store_rewind_test.go`, `core/stateDB/store_fuzz_test.go`.

**Interfaces:**
- Consumes: Task 2 `GetOptional`, `SetTag`, `SetBatchFaultForTest`; Task 3 everything.
- Produces:
  - `common.EVMSlotDBPrefix` `ES`, `EVMRecordDBPrefix` `ER`, `EVMCodeDBPrefix` `EC`, `EVMStorageNodeDBPrefix` `EN`, `EVMContractNodeDBPrefix` `EA`, `EVMTokenIndexDBPrefix` `ET`, `EVMUndoDBPrefix` `EU`, `EVMMetaDBPrefix` `EM` (all `[2]byte`).
  - `type KV struct{ Key, Value []byte }`; `type Backend interface { GetOptional(key []byte) ([]byte, bool, error); KeysAfter(prefix, after []byte, limit int) ([][]byte, error); Write(tag string, puts []KV, deletes [][]byte) error }` - `Write` is atomic. `func NewDBBackend(db *database.BlockchainDB) Backend` (one tagged `database.Batch` per `Write`); `func NewMemBackend() *MemBackend` (sorted map; `Dump(prefixes ...[2]byte) map[string][]byte`; `FailNextWrite(BatchFault)`).
  - `const PersistBatchTag = "evm-persist"`, `const RewindBatchTag = "evm-rewind"`.
  - `type TokenRecord struct { RegHeight int64; Decimals uint8; Name, Symbol []byte }`; `type Record struct { Nonce uint64; CodeHash common.Hash; Token *TokenRecord }`; `func (r Record) IsDefault(storageRoot common.Hash) bool`.
  - `type Store struct{ ... }`; `func OpenStore(b Backend) (*Store, error)` - reads `EM` only; no `EM` = empty state, `Height() == -1`, `JournalFloor() == -1`.
  - `func (s *Store) Height() int64` (E); `func (s *Store) JournalFloor() int64` (F).
  - `func (s *Store) Slot(addr [20]byte, key common.Hash) (common.Hash, error)`; `func (s *Store) SetSlot(addr [20]byte, key, value common.Hash) error` (zero deletes); `func (s *Store) RecordOf(addr [20]byte) (Record, error)`; `func (s *Store) SetNonce(addr [20]byte, n uint64) error`; `func (s *Store) SetCode(addr [20]byte, code []byte) error` (empty code = zero codeHash); `func (s *Store) Code(addr [20]byte) ([]byte, error)`; `func (s *Store) SetToken(addr [20]byte, t *TokenRecord) error` (nil clears - used only by revert paths and rewind); `func (s *Store) Tokens() (map[[20]byte]TokenRecord, error)` (`ET` scan + `ER`, merged with the overlay).
  - `func (s *Store) HasState(addr [20]byte) (bool, error)` (record non-default, the existence rule).
  - `func (s *Store) EVMRoot() (common.Hash, error)` - cached; recomputes only stale storage trees and changed records.
  - `func (s *Store) Persist(height int64, extra []KV) error` - one `Write(PersistBatchTag, ...)`: keys of sec. 5 step 1, the `EU` record, `extra` (the caller's `SC` key); then clears the overlay. On error the overlay is kept and nothing was written (before-write fault) or the caller treats the node as dead (after-write).
  - `func (s *Store) Discard()` - drops the overlay and the read cache; the state is E's.
  - `func (s *Store) RootAt(height int64) (common.Hash, error)` - `EM`'s root when `height == E`, else the root the journal record directly above `height` names; error if the chain from E does not reach `height` exactly.
  - `func (s *Store) CanRewind(target int64) error` - refuses `target > E`, `target < F`, a broken, missing or undecodable chain; reads only.
  - `func (s *Store) PrepareRewind(target int64) (evmRoot common.Hash, undone []int64, err error)` - `Discard`, then journal old values into the overlay (per key the OLDEST record wins), `EVMRoot`, compare with the root the lowest record names; memory only. `undone` = heights of the records consumed, descending.
  - `func (s *Store) CommitRewind(target int64, extraDeletes [][]byte) error` - one `Write(RewindBatchTag, ...)`: sec. 6 step 4 (`EC` keys the undone records created, the `EU` records, `EM` with E = target) plus `extraDeletes`; clears the overlay; writes no journal record.
  - Journal record genesis convention: the first record (at height 0) names previous height -1 and root `EmptyRoot`.

- [ ] **Step 1:** `TestDBPrefixesAreDistinct` in `common`: every `[2]byte` prefix declared in `common/const.go` (collected by parsing the file with `go/parser`, so a new one cannot be forgotten) is unique; add the eight prefixes. Run: PASS after adding (it fails if `ES` is given an existing value - show that once).
- [ ] **Step 2: failing store tests** (T1 store level, T3), all against `NewMemBackend()` and repeated against a temp-directory RocksDB through `NewDBBackend`:
  - `TestSlotSetZeroedReverted` (Review Focus 1): set k=v then k=0 with no persist between -> root == before, after `Persist` no `ES`/`EN` key and the `ER` key absent; the same with a `Persist` between the two (journal holds old v; second persist deletes the keys); a slot written back to its base value: `EVMRoot` performs zero hashes (`TreeHashCount`).
  - `TestZeroAbsentOneRoot` (T3): never written, written-then-zeroed, deleted -> one root, byte-equal `Dump`.
  - `TestDefaultRecordHasNoKey`: nonce 1 then 0 -> no `ER`, no `EA` key; `HasState` false.
  - `TestCodeContentAddressed`: two addresses with one code -> one `EC` key; `EC` exists iff a record names it.
  - `TestTokenRecord`: `SetToken` -> `ET` key, `Tokens()` returns byte-exact name (invalid UTF-8), root == `ReferenceRoot` over `RecordHash(..., TokenHash(...))`; changing `RegHeight` changes the root (guard for C4).
  - `TestEVMRootMatchesReference` + `FuzzStoreAgainstReference`: random set / overwrite / zero / nonce / code / token / `Discard` / `Persist` over 5 addresses; after every step `EVMRoot` == recomputation from plain sorted maps with `ReferenceRoot` and `RecordHash`.
  - `TestStoredBytesAreAFunctionOfState`: two different operation histories with one final state -> byte-equal `Dump(ES,ER,EC,EN,EA,ET)`.
- [ ] **Step 3:** run `go test ./core/stateDB -run 'SlotSetZeroed|ZeroAbsent|DefaultRecord|CodeContent|TokenRecord|EVMRootMatches|StoredBytes'`: build failure.
- [ ] **Step 4:** implement `backend.go`, `store.go`, `store_root.go` (two `NodeStore` adapters over the overlay: `EN`+address and `EA`). Run Step 3 and 30 s of the fuzz target: PASS.
- [ ] **Step 5: failing persist and rewind tests** (T4, T6 against the library):
  - `TestPersistWritesOneBatch`: exactly one `Write` per `Persist`, tag `PersistBatchTag`, containing `EM`, an `EU` record and `extra`; a persist with no change still writes `EU`+height.
  - `TestJournalHoldsValuesOnly`: decoding the `EU` record of a persist that changed 3 slots and created a contract yields exactly 3 (address, key, old value) entries, the old records, the created code hash, the previous height and root; its size is below 200 bytes + 90 per slot (guard for O6: fails if node bytes are journalled); a 3 MiB change set is split into chunks <= 1 MiB.
  - `TestRewindEqualsNeverApplied` (T4): two backends; A persists heights 1..P then stops; B persists 1..P..P+m (m = 1, 5, 21; changes above P include a token registered, a contract created, a slot zeroed, a storage tree emptied, a slot changed twice) then `CanRewind(P)`, `PrepareRewind(P)`, `CommitRewind(P, nil)`: `Dump(ES,ER,EC,EN,EA,ET,EM,EU)` of B byte-equal to A's; re-applying the same changes gives B's original tip root.
  - `TestRewindOldestValueWins`: a slot changed at P+1 (a->b) and P+2 (b->c): after rewind it is a.
  - `TestCanRewindRefusals` (T6): target above E; below F (F set by hand in `EM`); an `EU` record deleted from the middle; a record truncated; a target that is not a persist point -> each an error, and `Dump` of everything plus the overlay untouched (a slot set before the call is still readable after).
  - `TestRewindRootMismatch` (T6): one journal old-value byte flipped -> `PrepareRewind` errors naming target, E and both roots; `Dump` unchanged (database still E's).
  - `TestPersistFaults` (library half of T5): `BatchFaultBeforeWrite` -> error, `Dump` unchanged, a new `OpenStore` reports the previous E; `BatchFaultAfterWrite` -> error, a new `OpenStore` reports the new E and root.
  - `TestRootAt`: every persisted height of a 5-point chain returns its root; a height between two points errors.
- [ ] **Step 6:** run `go test ./core/stateDB -run 'Persist|Journal|Rewind|RootAt'`: FAIL. **Step 7:** implement `store_persist.go`, `store_rewind.go`. Run: PASS.
- [ ] **Step 8:** full build, vet, suite. Commit `AUD5-2D-4 per-key EVM store: overlay, records, tree roots, one-batch persist with a values-only journal, checked rewind (not wired)`.

### Task 5: THE SWITCH (design Task 6; sec. 2, 4-7, 9) - one task, reviewed on the most capable model

`StateAccount` moves onto the `Store`; root, persist, rewind, start-up and genesis follow; the old persistence is deleted. Four commits, each with a green build and suite: 5a prepares on the OLD layout, 5b is the flip (the only unavoidably large commit), 5c removes what is dead, 5d adds the wired guard tests.

**Files:**
- `core/stateDB`: `methods.go`, `journal.go`, `stateObject.go` (deleted if unused), `persistence.go` (deleted); tests `methods_test.go`, `s606_semantics_test.go`, `audit_preimage_test.go`, `tokeninfo_json_test.go` ported; `persistence_test.go`, `persistence_gap_test.go`, `prune_test.go` deleted (their subjects are Task 4's tests).
- `core/evm/interface.go` (`ForEachStorage` and `RegisterNewToken` leave the interface).
- `blocks`: `evaluate.go` (`:21-23`, `:145-179`, `:338-359`, `:451-453`, `:492-501`, `:559-561`, `:590-592`), `stateRoot.go` (`:182-222`, `:230-291`, `:352-373`), `processBlock.go` (`:1031-1039`), `processTransaction.go` (`:307`); create `blocks/evmState.go` (persist, rewind, fatal hook, `ErrLocalStorage`) and `blocks/evmStateTesthook.go`. Tests: `evm_persistence_test.go`, `evm_store_on_change_test.go` (rewritten as `TestPersistEVMStateEveryPoint`), `audit_1205_evm04_test.go`, `audit_1205_evm05_test.go`, `audit_1205_web05_test.go`, `s606_evm_semantics_test.go`, `stage_b_header_test.go`, `aud5_2c_final_apply_test.go`, `determinism_test.go`; new `blocks/aud5_2d5_switch_test.go`.
- `services`: `helperReset.go` (`:37-76`, `:124-147`, `:195-256`), `helperLoadBlockchain.go` (`:25-81`, `:117-140`), `forkSuffix.go` (`:444-460`), `nonceService/onmessage.go` (`:337-381`), `syncService/onmessage.go` (`:1228-1267`), `transactionServices/onmessage.go` (`:666`); tests `helperResetEVM_test.go` (rewritten), `helperReset_test.go`, `helperResetRewind_test.go`, `state_commit_test.go`, `crash_consistency_test.go`, `h2_kept_suffix_test.go`, `transactionServices/audit_1205_evm05_test.go`.
- `account/snapshotLoadable.go` (create: `CheckSnapshotsLoadable`), the `TestMain` of `blocks`, `services`, `services/syncService`, `services/transactionServices`, `services/nonceService`, `rpc/server`, `cmd/genesisTool`.
- `genesis/genesis.go` (`:959-980`), `rpc/server/server.go` (`:694-711`), `rpc/server/audit_dispatch_test.go`, `cmd/scanChain/main.go` (`:106-132`, `:248-266` - it does not compile otherwise; its test is Task 6), `common/const.go` (`EV` removed), CLAUDE.md.

**Interfaces:**
- Consumes: Task 4 `Store` and `Backend`; Task 1 `implicitView`.
- Produces:
  - `func stateDB.OpenStateDB(b Backend) (StateAccount, error)`; `stateDB.CreateStateDB() StateAccount` = `OpenStateDB(NewMemBackend())`. `StateAccount` keeps only the store pointer and the transient fields (journal, logs, suicided, access lists, refund, originStorage, `createdInTx map[[20]byte]bool`).
  - `type stateDB.StorageError struct{ Err error }` - the typed panic of a failed read inside an EVM run.
  - `func (sa *StateAccount) EVMRoot() (common.Hash, error)`; `Persist`, `Discard`, `RootAt`, `CanRewind`, `PrepareRewind`, `CommitRewind`, `Height`, `JournalFloor` forwarded from the store with Task 4's signatures (`Discard` and `PrepareRewind` also `ResetTransient`).
  - `func (sa *StateAccount) RegisterNewToken(a common.Address, name, symbol string, decimals uint8, height int64) error`; `func (sa *StateAccount) TokenOf(a common.Address) (TokenInfo, bool, error)`; `func (sa *StateAccount) GetAllRegisteredTokens() (map[[common.AddressLength]byte]TokenInfo, error)`; `TokenInfo` gains `RegHeight int64` with JSON key `reg_height`.
  - `blocks.InitStateDB()` - binds `State` to `stateDB.NewDBBackend(database.MainDB)` and reads `EM` only; with `database.MainDB == nil` it calls `EVMStateFatal` ("no database for the EVM state"). `func blocks.UseMemEVMBackendForTest()` (in `blocks/evmStateTesthook.go`) sets a package switch under which `InitStateDB()` with a nil `MainDB` binds to a fresh `stateDB.NewMemBackend()`; with a database open it still binds to the database. No production code calls it.
  - ONE root body (ruling 10): `blocks.computeStateRootWithEVMRoot(parentHeight int64, evmRoot common.Hash, dump io.Writer) (common.Hash, error)` (takes no `StateMutex`). Thin wrappers only: `blocks.computeStateRootLocked(parentHeight int64) (common.Hash, error)` (caller holds `StateMutex`; `State.EVMRoot()` then the body); `ComputeStateRoot(parentHeight)` unchanged in signature: locks exclusively with defer, calls the locked wrapper.
  - `func blocks.PersistEVMState(height int64) error`; `func blocks.PersistEVMStateOrDie(height int64)` (the four sites call this); `var blocks.EVMStateFatal = func(msg string) { logger.GetLogger().Fatal(msg) }` (tests replace it).
  - `func blocks.CanRewindEVMState(target int64) error` (store refusals + `SC`+target must exist); `func blocks.RewindEVMState(target int64) error` (caller: native state of `target` already loaded).
  - `func blocks.EVMRootAt(height int64) (common.Hash, error)`; `func blocks.VerifyStateCommitWithEVMRoot(height int64, evmRoot common.Hash) error`. `blocks.VerifyStateCommit(height)` = that with `State.EVMRoot()`.
  - `blocks.registeredToken(contract common.Address) (stateDB.TokenInfo, bool, error)`; `blocks.DexOrderRefusal` unchanged in signature - a lookup error is returned wrapped in `blocks.ErrLocalStorage` (`errors.Is`), the same sentinel block application returns for a recovered `stateDB.StorageError`. Callers: application aborts the block and resets to the parent, and every caller of `CheckBlockAndTransferFunds` that marks a block bad, ban-counts a transaction (`RemoveBlockBreakingTransactionByHash`) or penalises a peer (`ReduceAndCheckIfBanIP`) skips that for `ErrLocalStorage`; pool admission refuses without charging the peer; the producer filter holds the transaction back, never drops it.
  - `func account.CheckSnapshotsLoadable(height int64) error` - reads and decodes the accounts and staking snapshots of `height` and the DEX snapshot at or below it into throwaway values; changes no live state.
  - Gone: `CommitEVMState`, `CommitEVMStateIfChanged`, `StoreStateCommit`, `services.RevertVMToBlockHeight`, everything in the checklist of Step 9.

**5a - prepare on the old layout (behaviour unchanged)**

- [ ] **Step 1:** every reader and writer OUTSIDE `core/stateDB` goes through methods: add `TokenOf` and the error-returning `GetAllRegisteredTokens` on the old maps (errors always nil for now) and use them in `registeredToken`, `EvaluateSCForBlock` (`:492-501`), `handleLTKN`, `cmd/scanChain`; thread the new `registeredToken` error to its three callers with the handling above (guard: `TestTokenLookupFaultIsLocal` in Step 3). Port the tests of recon D7 that poke maps (`blocks/evm_persistence_test.go:19-22`, `blocks/s606_evm_semantics_test.go`, `blocks/audit_1205_web05_test.go`, `blocks/audit_1205_evm05_test.go`, `services/helperResetEVM_test.go`, `rpc/server/audit_dispatch_test.go`, `services/transactionServices/audit_1205_evm05_test.go`) to `SetNonce`/`SetCode`/`SetState`/`GetNonce`/`GetState`/`Exist`/`TokenOf`.
- [ ] **Step 2:** verify: `grep -rnE 'State\.(Accounts|Codes|CodeHashes|StatesHashes|Nonces|Tokens|Balances|States)\b' --include=*.go . | grep -v '^./core/stateDB/' | grep -v '^./blocks/stateRoot.go'` prints nothing. Full build, vet, suite. Commit `AUD5-2D-5 prep: EVM state read and written through methods only outside core/stateDB`.

**5b - the flip**

- [ ] **Step 3: failing guard tests** in `blocks/aud5_2d5_switch_test.go` (temp-directory database):
  - `TestStateRootEVMSectionIsTheTreeRoot`: with accounts, staking and DEX fixed, the state root equals the hash of the four native sections followed by `bytes("evm") || u64(32) || evmRoot`, recomputed in the test from `State.EVMRoot()`; an empty EVM state gives `evmRoot` = 32 zero bytes.
  - `TestExistenceRule` (T3 wired): after a block with a zero-value CALL to precompile 0x100 and a value CALL to a fresh address, `evmRoot` is unchanged and no `ER` key exists for either; an EOA that deploys has a record with nonce 1 and the created contract one with nonce 1 and its code hash; `Exist` is true for both, false for the precompile.
  - `TestPersistIsLastAndCarriesSC`: after `PersistEVMState(h)`, `SC`+h equals `ComputeStateRoot(h)`; with `BatchFaultBeforeWrite` on `PersistBatchTag` neither `SC`+h nor any `E*` change exists and `PersistEVMStateOrDie` reaches the replaced `EVMStateFatal` with a message naming h.
  - `TestRewindOrder`: `CanRewindEVMState` on a target without `SC` errors and `account.Accounts` is byte-equal before and after (guard: refusal before the native loads); `RewindEVMState` to a persisted target reproduces `SC`+target; no `balanceChange` of the last transaction touches the loaded balances (guard for EVM-03: a block whose last transaction moved value through the EVM, then rewind, then compare every account balance with the snapshot).
  - `TestStartUpWalksFromE`: blocks stored to E+3 with native snapshots but no `SC` above E -> `checkMainChain` accepts E and removes the rest.
  - `TestStorageErrorFailsTheBlock`: a backend whose `GetOptional` fails for one `ES` key: a block SLOADing it fails with `ErrLocalStorage` (not a skipped transaction), state is reset to the parent, `StateMutex` is free; the same read in `GetViewFunctionReturnsRPC` is an error reply.
  - `TestTokenLookupFaultIsLocal` (ruling 1; in `services/nonceService` and `services/syncService` for the two application paths, `services/transactionServices` for admission, `blocks` for the filter): the backend fails the `ER` read of a DEX order's token. Live block and sync batch: the block is not applied, the node is at the parent, the block is NOT in the bad-block record, no transaction of it is ban-counted or blocked, the sending peer's ban score is unchanged, and the same block applies once the fault is removed. Admission: refused, peer not charged. Filter: the order is still in the pool, absent from the candidate. Guard: each assertion fails if `ErrLocalStorage` is treated as an ordinary block error.
  - `TestRewindRefusedWhenANativeSnapshotIsUnreadable` (ruling 2; `services`): the DEX snapshot the target needs deleted, then the staking snapshot corrupted: the rewind is refused with the existing report, and accounts, staking, DEX in memory, every `E*`/`SC` key and the stored blocks are unchanged; `EVMStateFatal` is not called. `TestGenesisStoresDexSnapshotAtZero`: after `InitGenesis` on a temp database, `account.LoadDexAccounts(0)` reads a snapshot stored AT 0 and a rewind to 0 succeeds without `cmd/mining`'s fresh-database writes.
  - `TestInitStateDBNeedsADatabase` (ruling 5): with the test switch off and `MainDB` nil, `InitStateDB` reaches the replaced `EVMStateFatal`.
- [ ] **Step 4:** run `go test ./blocks -run 'EVMSectionIsTheTreeRoot|ExistenceRule|PersistIsLast|RewindOrder|StorageErrorFails' ./services -run StartUpWalksFromE`: build failure.
- [ ] **Step 4a (ruling 5):** add `blocks/evmStateTesthook.go` and call `blocks.UseMemEVMBackendForTest()` from the `TestMain` of each package whose tests call `blocks.InitStateDB` or run the EVM without opening a database - today `blocks`, `services`, `services/syncService`, `services/transactionServices`, `services/nonceService`, `rpc/server`, `cmd/genesisTool` (confirm the list with `grep -rln 'InitStateDB\|EvaluateSC\|ComputeStateRoot' --include=*_test.go .`; a package without a `TestMain` gets one that wraps `testhome.Run`). Verify: `grep -rn 'UseMemEVMBackendForTest\|NewMemBackend' --include=*.go . | grep -v '_test.go:' | grep -v '^./blocks/evmStateTesthook.go:' | grep -v '^./core/stateDB/'` prints nothing, and `grep -rn 'NewMemBackend' core/stateDB/*.go | grep -v _test.go` shows only its definition and `CreateStateDB`; `grep -rn 'CreateStateDB' --include=*.go . | grep -v _test.go | grep -v '^./core/stateDB/'` prints nothing (no node path builds a memory-backed state).
- [ ] **Step 5: re-base `core/stateDB`.** `StateAccount` fields replaced (Interfaces); each `vm.StateDB` method reads and writes the store, panicking `StorageError` on a store error; `journal.go` reverts write the previous value back into the overlay (`slotChange`, `nonceChange`, `codeChange`, `createAccountChange` - which also clears `createdInTx`); `CreateAccount` journals and marks `createdInTx` only; `Exist` = `HasState`; `GetCodeHash` from the record; `Suicide` keeps the transient mark; `FinaliseTx`: for a suicided address in `createdInTx` clear nonce, code and every slot this transaction's journal wrote for it (so the record is default), for any other nothing; `RegisterNewToken` with the height, outside the journal; `ResetTransient` clears `createdInTx`. Delete `persistence.go`, `MarkChanged`, `ChangedSinceStore`, `SetSnapShotNum`, `GetSnapShotNum`, `RecordContractCreation`, `CleanupContractsAfterHeight`, `GetCoinBalance`, `SetCoinBalance`, `ForEachStorage`, `AddPreimage`'s map. Port the package's tests; `go test ./core/stateDB` PASS.
- [ ] **Step 6: `blocks`.** `InitStateDB`; `stateRoot.go` EVM section, the one root body and its wrappers; `ErrLocalStorage` returned by the recover of block application for a `stateDB.StorageError` and by the token lookup; `dumpStateIfAsked` writes the evmRoot line (the changed-key dump is Task 6); `evmState.go` with `PersistEVMState` (`StateMutex` exclusive: `computeStateRootLocked(height)`, `State.Persist(height, []KV{{stateCommitKey(height), root}})`), `CanRewindEVMState`, `RewindEVMState` (`PrepareRewind`; `computeStateRootLocked(target)` must equal `SC`+target; `CommitRewind(target, SC keys of undone)`), `EVMRootAt`, `VerifyStateCommitWithEVMRoot`; remove `MarkChanged` calls and the `processBlock.go:1034-1039` bookkeeping (`O0`/`C0` writes stay); registration passes `bl.GetHeader().Height`.
- [ ] **Step 7: `services`, `genesis`.** The four persist sites: order `StoreAccounts`, `StoreStakingAccounts`, `StoreDexAccounts`, `blocks.PersistEVMStateOrDie(h)`; genesis the same with height 0, storing a DEX snapshot at 0 as well (so `SC`+0 exists and a rewind to 0 needs no fallback; a persist error there is fatal); the `PruneStored` call removed. `helperReset.go`: `account.CheckSnapshotsLoadable(height)` and `CanRewindEVMState(height)` before `LoadAccounts` with the existing refusal report (log, `IsSyncing`, return); a `LoadDexAccounts` error after that pre-check is no longer tolerated (`:224-227`) - state was touched, so it goes to `blocks.EVMStateFatal`; the callers of block application skip bad-block marking, transaction ban-counting and peer penalties for `ErrLocalStorage` (`nonceService/onmessage.go:322-333`, the sync batch loop, `forkSuffix.go:419-425`); `RewindEVMState(height)` where `RevertVMToBlockHeight` was, an error -> `blocks.EVMStateFatal` naming target, E and the roots; `consistentRewindTarget` also requires `SC`+h and h >= `State.JournalFloor()`. Every caller that resets after a failed block first lands in `RewindEVMState`, whose `PrepareRewind` discards the overlay - confirm for `nonceService/onmessage.go:322-333`, `forkSuffix.go:419-425` and the sync path. `helperLoadBlockchain.go`: walk from min(block tip, `State.Height()`); `checkBlockConsistency(h)`: `CanRewindEVMState(h)`, `EVMRootAt(h)`, `VerifyStateCommitWithEVMRoot(h, root)`.
- [ ] **Step 8:** rewrite `services/helperResetEVM_test.go` against sec. 6 (rewind to a persist point between two others; refusal on a height without `SC`), fix `state_commit_test.go`, `crash_consistency_test.go`, `helperResetRewind_test.go` (a rewind to 0 reads the DEX snapshot genesis now stores; fixtures that build height 0 by hand store one), `aud5_2c_final_apply_test.go` (`:48`, `:232`). Run Step 4's command and the full suite: PASS. Commit `AUD5-2D-5 EVM state on the per-key store: tree root in the state root, one-batch persist written last, checked rewind, O(1) start-up, EIP-6780`.

**5c - what must be gone**

- [ ] **Step 9:** each command prints nothing (run from the repository root, `--include=*.go`, excluding `docs/`):
  - `grep -rn 'EVMStateDBPrefix\|persistedStateJSON' .` (EV/JSON persistence)
  - `grep -rn 'MarkChanged\|ChangedSinceStore\|changedSinceStore' .`
  - `grep -rn 'HeightToSnapShotNum\|ContractsByHeight\|SetSnapShotNum\|GetSnapShotNum\|RecordContractCreation\|CleanupContractsAfterHeight\|SnapShotNum' .` (per-height bookkeeping)
  - `grep -rnE 'State\.Accounts|sa\.Accounts|StatesHashes|\.CodeHashes\b|sa\.(Codes|Nonces|Tokens|Balances|States)\b' .` (`State.Accounts` as a hashed set and the old maps)
  - `grep -rn 'CommitEVMState\|StoreStateCommit\|RevertVMToBlockHeight\|LoadAtOrBelow\|ClosestStoredHeight\|RemoveStoredAbove\|PruneStored\|evmSnapshotsToPrune' .`
  - `grep -rn 'ForEachStorage\|GetCoinBalance\|SetCoinBalance\|GetViewFunctionReturns(\|IsTokenToRegister\|GetStringFromSCBytes' .`
  - `grep -rn "'E', 'V'" common/const.go`
  - and `grep -rn 'StateMutex.RLock' blocks/stateRoot.go` (the root takes the lock exclusively with defer).
- [ ] **Step 10:** CLAUDE.md: the prefix list (`EV` out, the eight in), the `StateRoot` paragraph (EVM section), the persist order and R1, the local-fault rule, rewind pre-checks and the genesis DEX snapshot, SELFDESTRUCT. Full build, vet, suite. Commit `AUD5-2D-5 old EVM persistence, change marks and per-height bookkeeping removed`.

**5d - wired guards**

- [ ] **Step 11 (T9, Review Focus 5):** `TestSelfDestructKeepsOlderContract` (code, storage and nonce stay; balance moved; the address's `ER` value is byte-equal before and after); `TestCreateAndDestroyInOneTransaction` (constructor self-destructs, and a factory that creates then destroys a child in one transaction: no `ER`, no `EC` key for the code, no `ET`, not registered although token-shaped, `evmRoot` equals a run without the child except the creator's nonce); `TestCreateRevertThenDestroyLater` (created in transaction 1, destroyed in transaction 2 of one block: stays).
- [ ] **Step 12 (T1 wired, Review Focus 1):** `TestStateOpsMatchReference`: seeded random sequences of `SetState` / zero / `SetNonce` / `SetCode` / `Snapshot`+`RevertToSnapshot` / `ResetTransient` / `Discard` / `PersistEVMState` on `blocks.State`; after every step `EVMRoot` == the naive recomputation; includes the fixed case set-then-zero-then-revert in one transaction.
- [ ] **Step 13 (T11):** `TestEndOfBlockStepThroughRealBlockApplication` (`blocks/aud5_2c_final_apply_test.go:177`) and `TestStateDeterminismAcrossReplay` (`blocks/determinism_test.go:144`) get a token deploy, a contract call and a DEX order in the applied blocks and pass, rewind and re-application included.
- [ ] **Step 14:** full build, vet, suite. Commit `AUD5-2D-5 guards: EIP-6780, state operations against the reference, 2C integration on the new store`.

### Task 6: Tools and readers (design Task 7; sec. 7, 9)

**Files:** `rpc/server/server.go` (`:694-711`), `cmd/scanChain/main.go`, `blocks/stateRoot.go` (`dumpStateIfAsked`), create `core/stateDB/check.go`, `cmd/checkEVMState/main.go`; tests `core/stateDB/check_test.go`, `rpc/server/ltkn_test.go`, `cmd/scanChain/tokens_test.go`, `blocks/aud5_2d6_startup_test.go`.

**Interfaces - Produces:** `func stateDB.CheckStore(b Backend) []error` (recomputes every storage root from `ES` with `ReferenceRoot`, compares with `ER` and `EN`; the contract root against `EA` and `EM`; `ET` and `EC` against `ER`; the journal chain from E down to F); `cmd/checkEVMState` opens the database read-only (`InitReadOnly`), prints each error, exits 1 on any. `scanChain`: `registeredBefore(tokens map[[20]byte]stateDB.TokenInfo, contract common.Address, height int64) bool` = registered and `RegHeight <= height-1`.

- [ ] **Step 1:** failing tests. `TestLTKNShape`: the reply keeps `name`, `symbols`, `name_b64`, `symbols_b64`, `decimals` and adds `reg_height`; a token registered in the overlay (not yet persisted) is listed; `transactionsDefinition.TokenDecimalsFromLTKN` still decodes it. `TestRegisteredBefore`: token registered at 7 -> false for a block at 7, true at 8. `TestCheckStoreDetects` (T10): a clean store -> no error; a flipped `ES` value, a flipped `EN` node, a missing `ET` entry, a missing `EC` code, a removed `EU` record inside the chain -> one error each naming the key. `TestStartUpReadsO1` (T10): with 10^5 slots persisted, a counting backend sees at most 4 `GetOptional` calls and no `KeysAfter` during `InitStateDB`, and `checkBlockConsistency(E)` adds no `ES`/`EN` read. `TestStateDumpListsChangedKeys`: with `QWID_STATE_DUMP_DIR` in a temp directory the dump holds the evmRoot and the overlay's changed slot and record keys, not every slot.
- [ ] **Step 2:** run them: FAIL. **Step 3:** implement. **Step 4:** PASS; `go build ./cmd/explorer/... ./cmd/checkSupply/... ./cmd/scanChain/... ./cmd/checkEVMState/...` and run `checkSupply` and `scanChain` against a temp-directory chain produced by the Task 5 integration fixture (never `~/.qwid`).
- [ ] **Step 5:** CLAUDE.md (`checkEVMState` under Build & Run; `LTKN` field). Full build, vet, suite. Commit `AUD5-2D-6 LTKN and scanChain on the token records, offline checkEVMState, start-up reads O(1) EVM keys`.

### Task 7: Retention, crash points and rewind equality on the wired node, benchmarks (design Task 8; sec. 5, 6, 11)

**Files:** `core/stateDB/store_persist.go` (pruning inside the persist batch), tests `core/stateDB/store_retention_test.go`, `services/aud5_2d7_crash_test.go`, `services/aud5_2d7_rewind_test.go`, `services/syncService/aud5_2d7_batch_test.go`, `blocks/aud5_2d7_bench_test.go`.

**Interfaces - Produces:** `const stateDB.JournalPrunePerPersist = 64`; `Persist` deletes, in its batch, `EU` records with height <= height - `common.SnapshotRetentionBlocks`, oldest first (`KeysAfter` on `EU`), at most 64, and stores F = the highest deleted height in `EM`.

- [ ] **Step 1:** failing retention tests (`SnapshotRetentionBlocks` set to 10 for the test, restored after): after 100 persists F == 90 once the backlog is drained and never more than 64 records leave per call; `CanRewind(F)` succeeds and `CanRewind(F-1)` refuses; a rewind to F reproduces its root (the records ABOVE the floor are kept); `consistentRewindTarget` never returns a height below F; guard: removing the prune makes the `EU` key count grow without bound (asserted <= window + 64).
- [ ] **Step 2:** run: FAIL. **Step 3:** implement. **Step 4:** PASS.
- [ ] **Step 5 (T4 wired, Review Focus 2 and 5):** `TestRewindEqualsNeverAppliedWired`, three cadences - live blocks, sync batches of 21, a kept-suffix re-application (bucket of 20) - each applying signed blocks P+1..P+m through `CheckBlockAndTransferFunds` with a token registered, a contract created, a contract created and destroyed in one transaction, a slot zeroed and a storage tree emptied above P; rewind to P through `ResetAccountsAndBlocksSync`: state root equal and every key of `ES ER EC EN EA ET EM EU SC` byte-equal to a second database that stopped at P; re-application reaches the original tip root. (m is far below the retention window, so no pruning differs; `TestRewindAfterPruningDiffersOnlyInFloor` shows that with pruning the two databases differ exactly in F and the pruned `EU` keys.) `TestRewindAcrossSyncBatchBoundary`: batches end at 21 and 42, live blocks 43..45, rewind requested to 30 lands on 21 with root == `SC`+21. `TestFailedBlockInBatchDropsTheBatch`: block 5 of a batch invalid -> state == batch start, no `E*` key changed, the batch's stored blocks are re-applied by the next sync to the same root. `TestForkRewindThroughRewindForFork`: `RewindForFork` with EVM activity in the removed suffix, the branch abandoned, the suffix re-applied: tip root as before.
- [ ] **Step 6 (T5, Review Focus 3):** `TestCrashBeforePersistBatch` (live path and batch path): `SetBatchFaultForTest` fails `PersistBatchTag` before the write after the native snapshots of h were stored; the replaced `EVMStateFatal` records the stop; a restart (`InitStateDB`, `checkMainChain`) lands on E = h-1 (live) or the previous batch end, whose marker verifies, and re-sync reaches the root an undisturbed node has. `TestCrashAfterPersistBatch`: `BatchFaultAfterWrite` -> restart lands on h. `TestCrashBeforeRewindBatch`: restart finds the old tip consistent. `TestCrashAfterRewindBatch`: blocks and native snapshots above the target still stored -> the walk starts at E = target, accepts it, removes the rest.
- [ ] **Step 7 (T6 wired):** `TestRewindRefusalTouchesNothing` (target below F, journal gap, no marker, an unreadable accounts, staking or DEX snapshot: every `E*`/`SC` key and `account.Accounts`, staking, DEX in memory unchanged, `IsSyncing` set); `TestRewindMismatchIsFatal` (tampered journal value: `EVMStateFatal` called with target, E and both roots; database still E's).
- [ ] **Step 8 (T7):** `BenchmarkRootAndPersist10Slots{1e3,1e5,1e6}` and `TestRootCostIndependentOfTotalSlots` - PASS CRITERION: for one block changing 10 slots of one contract, the hash count of `EVMRoot` + `Persist` at 10^6 total slots is at most 3 x that at 10^3, the `ES`/`EN` reads at most 3 x, and the time at most 5 x (a full rehash would be 1000 x); the 10^6 case is skipped under `-short`. `BenchmarkStateRootNativeSections` records the O(accounts) share at 50,000 accounts (recorded in the task report, no threshold).
- [ ] **Step 9:** run the new tests: PASS. Full build, vet, suite. Commit `AUD5-2D-7 journal retention inside the persist batch; crash-point, rewind-equality and failure-policy tests on the wired node; root cost benchmarks`.

### Task 8: Documentation (design Task 9)

**Files:** CLAUDE.md, README.md, `docs/superpowers/specs/2026-12-05-audit-1205-verification.md` (rows `:88-93`).

- [ ] **Step 1:** CLAUDE.md read end to end against Tasks 1-7: Database Prefix System, Block header commitments (EVM section, tree, records), the gas paragraph (floors, reserve, estimate), registration and ABI rule, failure policy (a storage failure stops the node), no deep rewind below the journal floor, SELFDESTRUCT, `cmd/checkEVMState`, the design's "Risks and limits" as known limits. No statement about `EV` snapshots, store-on-change or EVM pruning every 720 blocks remains: `grep -n 'store-on-change\|PruneStored\|EVM state snapshots' CLAUDE.md` prints nothing.
- [ ] **Step 2:** verification rows EVM-01 (consensus views reverted), EVM-02, EVM-03, EVM-06, EVM-08 marked fixed with the commit subjects and the guard tests' names.
- [ ] **Step 3:** full build, vet, suite. Commit `AUD5-2D-8 documentation: EVM state layout, root, gas floors, failure policy`.

---

## Test map (design T1..T11)

| Design | Task | Tests |
|---|---|---|
| T1 | 3, 4, 5 | `FuzzTreeAgainstReference`, `FuzzStoreAgainstReference`, `TestStateOpsMatchReference` |
| T2 | 3 | `TestVectors`, `TestOrderIndependence`, `TestDeleteRestoresRoot`, `TestCollapseLeavesNoNodeBelow` |
| T3 | 4, 5 | `TestZeroAbsentOneRoot`, `TestDefaultRecordHasNoKey`, `TestExistenceRule` |
| T4 | 4, 7 | `TestRewindEqualsNeverApplied`, `TestRewindEqualsNeverAppliedWired` |
| T5 | 4, 7 | `TestPersistFaults`, `TestCrash{Before,After}{Persist,Rewind}Batch` |
| T6 | 4, 5, 7 | `TestCanRewindRefusals`, `TestRewindRefusedWhenANativeSnapshotIsUnreadable`, `TestRewindRootMismatch`, `TestRewindOrder`, `TestRewindRefusalTouchesNothing`, `TestRewindMismatchIsFatal` |
| T7 | 3, 7 | `TestTreeUpdateHashCountIsLogarithmic`, `TestRootCostIndependentOfTotalSlots`, benchmarks |
| T8 | 1 | `blocks/aud5_2d1_implicit_view_test.go`, `TestTokenTextFromABI`, `TestGasFloorsWithReserve` |
| T9 | 5 | `TestSelfDestructKeepsOlderContract`, `TestCreateAndDestroyInOneTransaction` |
| T10 | 6 | `TestStartUpReadsO1`, `TestCheckStoreDetects` |
| T11 | 5 | the two existing integration tests, extended |

Reference implementation: `stateDB.ReferenceRoot` (`core/stateDB/smt_reference.go`). Vector file: `core/stateDB/testdata/smt_vectors.json`.
