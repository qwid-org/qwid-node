# Stage 3F: native state in the per-key store - Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Close audit row NETWORK-07: accounts, recovery binds, staking and DEX state move from whole maps with per-height snapshots and an O(state) root into the per-key store of stage 2D (one tree, one persist batch, one undo journal), and the three per-block fan-outs go - rewards through an accumulator per delegated account, the staking detail log out of consensus state, DEX providers as pool shares - as rules valid from height 0 of the genesis that also carries stage 3E.

**Architecture:** Everything new is built and tested BESIDE the running code first (engine Tasks 1-2, record codecs Task 3, rule functions with today's code as the oracle Task 4). Then the tests (Tasks 5-7) and the production call sites (Tasks 9-10) move onto the final API while it still sits on the old maps, with today's behaviour pinned first (Task 8). The consensus rules then change family by family while persistence keeps its snapshot mechanism under the design's TRANSITIONAL RULES (accounts Tasks 11-14, staking 15-19, DEX 20-21). Storage is switched last, behind a differential test (Task 22) and in one indivisible task of five ordered commits (Task 23). Protocol constants and the pinned chain-tag vectors change once (Task 24); hardening, tools, front ends, cost tests and documentation follow (25-29); an end-to-end run of real binaries is the merge gate (Task 30).

**Tech Stack:** Go (`unset GOROOT; /usr/local/go/bin/go`), RocksDB, liboqs 0.13.0. Module `github.com/qwid-org/qwid-node`.

**Spec:** `docs/superpowers/specs/2026-12-08-stage3f-native-state-design.md` ("the design"; binding: record encodings 2.2, existence 2.3, the write rule 2.4, the block order 2.5, sections 3-18, "Decisions" D1-D21, "Changes after the builder check" B1-B11, the transitional rules, section 15 API, section 16 layouts). Code facts with file:line: `docs/superpowers/specs/2026-12-08-stage3f-recon.md` ("recon"), `docs/superpowers/specs/2026-12-08-stage3f-builder-check.md` ("builder check"). Every implementer and reviewer reads the design sections their task names, in full, before the first step. Line numbers below are at b6cd4be and drift as tasks land - search by function name.

## Global Constraints

Binding for every task; a task's text never relaxes them.

- **No migration, no activation height.** Every rule holds from height 0 of a fresh genesis (the 3E genesis); the node never reads a database of an earlier format, there is no dual format and no transition code in the final tree. The only "transitional" code is the design's transitional rules for Tasks 11-22, all deleted by Task 23.
- **EVM consensus bytes do not move.** `core/stateDB/testdata/smt_vectors.json` is never changed; `TestVectors`, `TestVectorFileIsGeneratorOutput`, `FuzzTreeAgainstReference` (core/stateDB) and `TestStateOpsMatchReference` (blocks) are a GATE in every task that touches `core/stateDB` (Tasks 1, 2, 13, 22, 23, 25, 26): run them and say so in the report. Tags 0x00-0x05, `RecordHash`, `TokenHash`, the storage and contract trees are not edited.
- **Encodings (design section 0), exact.** H = unkeyed Blake2b-256 (`common.CalcHashToByte`). Record values: `u8`; `u16`, `u32`, `u64` LITTLE-endian; `i64` = the u64 of its two's complement, little-endian (`common.GetByteInt64`); `u128` = 16 bytes little-endian; `addr` 20 bytes; `hash` 32 bytes; a list = its count then its items. BIG-endian only: numbers inside index keys (`u64be`), the height in `NW`/`EU` keys, the `HK` sequence number. A decoder accepts exactly what the encoder emits (whole value consumed, no unknown mask bit, lists in their stated order, no zero amount, no duplicate or height-0 schedule/deposit item); anything else is a decode error = a local storage fault, never "absent".
- **Key prefixes (node-local):** `NV` + type(1) + key = record value, never empty; `NT` + `NodeKeySuffix` = native-tree node; `NW` + height(8 BE) = view inputs; `HK` + staker(20) + seq(8 BE) = staking-history event; `EM` gains nativeRoot and the native tree's root reference; `EU` body = the 2D body followed by the native section. `AC`, `SA`, `DA` and their `LAST` keys are retired in Task 23 (constants deleted).
- **Record types:** committed 0x01 account (key addr), 0x02 recovery bind (key 32), 0x03 delegated account (key id 1..255), 0x04 staking entry (id + staker), 0x05 DEX pool (token), 0x06 DEX share (token + provider), 0x07 supply totals (empty key), 0x08 scheme breaks (empty key); local (no leaf, still overlaid, journalled, rewound) 0x40 history counters, 0x80 policy-due index, 0x81 bind-expiry index, 0x82 young-lock index, 0x83 operator-candidate index, 0x84 pacing-expiry index. Class by range: 0x01-0x3F committed, 0x40-0xFF local; an index value is the one byte 0x01.
- **Domain tags:** `NativeTreeTags = {Leaf: 0x06, Inner: 0x07}`; `NativeRecordTag = 0x08`; `path(type, key) = H(type || key)`; `V(type, value) = H(0x08 || type || value)`; `StateRoot = H(bytes("native") || bytes(nativeRoot) || bytes("evm") || bytes(evmRoot))` with `bytes(b) = u64(len(b)) little-endian || b` (the root writer's, `blocks/stateRoot.go:308`); empty tree = 32 zero bytes.
- **Existence (2.3):** a record equal to its type's default has no key and no leaf; every getter returns the default for an absent key; every rule judges the VALUE - except the sender rule (below), the only rule that asks about the key.
- **The write rule (2.4), consensus.** (i) A setter whose result equals the stored record byte for byte (or both absent) writes NOTHING: no overlay mark, no leaf change, no undo item, no index change. (ii) A setter changes only the fields its rule names and re-emits every other stored byte. Stale content leaves only by: N1 the maturity cut (deposits of the entry and schedule items of its delegated record at heights <= h - 1 - W) - applied by, and only by, `Stake`, `Unstake`, `StakeLockedFor` and a lock void of that entry; N2 a voided pending commitment pair or policy - only by a commitment or policy operation on that account and by `PromoteDuePolicies(h)` for the accounts its scan names; N3 pacing memory - only by `ExpirePacing(h)`; N4 default = no key - every setter. Balance setters (`SetBalance`, `AddBalance`, the EVM bridge) NEVER normalise. The calls that write nothing are listed in 2.4 and tested by `TestNoOpSettersWriteNothing` (Tasks 11, 16, 17).
- **The order of a block's native writes (2.5), consensus:** (1) checks, no write; (2) `EvaluateSmartContracts` in block order; (3) supply equation; (4) key registry; (5) `ProcessBlockTransfers`: transactions in block order (a staking operation = `Settle`, then the change, then the delegated record's deltas, N1), then `payBlockRewards` (payees in the order of `AttestationSettlement.Payees`, then the producer), then `applyRandaoCommit`, then escrow settlements; (6) `endOfBlockMaintenance`: (a) on a break `account.RecordSchemeBreak(h)`; (b) `PromoteDuePolicies(h)`; (c) `PruneRecoveryBinds(h)`; (d) on a break: held commitment voids, `VoidLocks`, `RestartPendingOperatorChanges(h)`; (e) `RecordTouchedOperatorCandidates(h)` then `PromoteDueOperators(h)` with `ClearRandCommit` of each promoted id; (f) `ExpirePacing(h)`; (g) local index cleanup.
- **Integers only.** No float on any path of this plan. Accumulator scale 2^64 (`RewardAccumulatorScaleBits = 64`), `acc` and `rem` u128, products on at least 192 bits (`math/big` or limbs; the vectors decide equality); `Distribute(n, D)`: `num = D*2^64 + rem`, `acc += num / total`, `rem = num mod total`, `unsettled += D`; `Settle(e)`: `r = S_e*(acc - accPaid_e)`, `rewards_e += r >> 64`, `unsettled -= r >> 64`, `rem += r mod 2^64`, `accPaid_e = acc` (0 if the setter leaves S_e = 0); a staker's settlement rounds DOWN, the fraction goes to `rem`. Operator cut `amount * perMille / 1000` (integer division). DEX products on 128 bits, `DexMinimumLiquidity = 1000`: add into an empty pool `z0 = isqrt(c*k)` (floor), refused unless `z0 > 1000`, provider gets `z0 - 1000`; add into a pool `z = min(c*Z/C, k*Z/K)`, refused unless `z >= 1`, `c' = ceil(z*C/Z)`, `k' = ceil(z*K/Z)`; remove `c' = z*C/Z`, `k' = z*K/Z` (floors). Supply deltas with `common.AddInt64Checked`.
- **Constants:** W = `common.MinNumberOfBlocksInStake` = 36; M = `common.RecoveryCommitMaturityBlocks` = 60,480; bind expiry `height > b.Height + common.RecoveryBindExpiryBlocks` (120,960); `common.NativeViewRetentionBlocks` = `MaxForkRewindDepth` + W + `MaxBlocksBetweenPersistPoints()` = 128 + 36 + 21 = 185; at most 37 schedule/deposit items per record; `NW` record at most 26 + 255 x (67 + 37 x 16) = 168,045 bytes; pruning at most 64 `EU` and 64 `NW` keys a persist batch.
- **Sender rule (2.3, D19), consensus:** a transaction in block h is valid only if, in the state after h-1, its sender has a stored non-default account record, or - for an unstake or a reward withdrawal naming delegated account n - a staking entry (n, sender). One function (`account.SenderKnown`), three sites: the block check, pool admission, the producer filter.
- **Lock order, outermost first:** `common.BlockMutex` -> `blocks.StateMutex` -> `account.mirrorMu` -> `NativeSpace.mu`. `BlockMutex` is the WRITER ROLE of the native space: every setter, `NativeRoot`, `Persist`, `Discard` and rewind runs under it. The engine never calls into `account`; `account` never takes `StateMutex`. No caller holds `mirrorMu` or `NativeSpace.mu` across a call.
- **Failure policy (11.6):** a failed READ or an undecodable stored value is a LOCAL fault: the typed getters panic with `common.StorageError` (alias `stateDB.StorageError`), turned into "no verdict" by `blocks.GuardLocalFault`, application's recover and `serverrpc.safeDispatch` - block not applied, state at the parent, nobody charged, nothing marked bad. A failed WRITE of the persist batch or of a rewind's batch breaks the store (`stateDB.ErrStoreBroken`) and the node stops (fatal texts say "the state", not "the EVM state").
- **CHECK = APPLY = PRODUCER.** A transaction that passes `CheckBlockTransfers` must not fail in application; a rule added to application is added to the check, pool admission and `FilterUnbuildableTransactions`, or its failure is a paid skip. Every rule task carries a parity test.
- **Pin today's behaviour before changing it.** Where the design says "as today" or "written against today's code first", the test is written and seen PASSING on the unchanged code (Task 8, or the task's own first step) before the function is edited: DEX state refusals are paid skips; the sender-existence rule; genesis stake matured at once; full exit keeps pacing; the boundaries of `matured`, bind expiry, `StakeChangedAt`, `OperationalSince`, the lock minimum; reward totals parity.
- **TDD.** Every other guard test is seen FAILING (or not compiling) before its implementation; the report quotes the failing run.
- **Green tree after every task and every commit:** `go build ./...`, `go vet` of touched packages, the tests of touched packages before each commit; the FULL `go test ./... -count=1` at the end of each task; `-race` on `./account ./blocks ./core/stateDB ./services/... ./rpc/server` for Tasks 1, 2, 13, 22, 23, 25. No task's tests may depend on a later task.
- **Go and HOME isolation:** `unset GOROOT; /usr/local/go/bin/go`, never `-mod=mod`. Tests, `go run` and binaries NEVER run with the real HOME: `export HOME=$(mktemp -d)` holding `.qwid/.env` with exactly `DELEGATED_ACCOUNT=1`, `REWARD_PERCENTAGE=200`, `NODE_IP=127.0.0.1`, `HEIGHT_OF_NETWORK=0`. The owner's LIVE testnet node runs on the build host: never `~/.qwid`, never `pkill`/`killall`, never a node binary outside Task 30, and there only inside `unshare -rnm` network namespaces with scratch HOMEs.
- **Never edit by hand:** `genesis/config/genesis.json` (the owner's signed file), anything under `docs/releases/`, `docs/chain-tag-vectors.md` (generated with `-update-chain-tag-vectors`), a pinned hash.
- **Pinned values, each regenerated through its flag, ONCE, in the task named:** `account/testdata/native_vectors.json` - created in Task 3 (sections 1-3) and completed in Task 4 (sections 4-7) with `-update-native-vectors`, FROZEN afterwards (a later task that needs to change it stops and reports); `docs/chain-tag-vectors.md` and `pinnedDigestHex`/`pinnedChainTagHex` (`genesis/chainTag_test.go:54-55`) - Task 24 only, `-update-chain-tag-vectors`; `pinnedEVMSourceHash` (`genesis/aud5_3e_final_evm_source_pin_test.go`) - by every task that edits `blocks/evaluate.go` or a file of `core/evm` (Tasks 9, 11, 13, 20, 23; any other task that finds it must edit them says so), with `go test ./genesis -run TestEVMSourcesPinned -update-evm-source-pin -v`, and the commit body states "EVM behaviour unchanged" (then `common.EVMRules` stays) or what changed.
- **Protocol constants (`genesis/protocolConstants.go`, `common.ProtocolVersion`):** changed in Task 24 ONLY. Until then a task that adds an exported consensus constant to a package the coverage test scans (`common`, `params`, `blocks`, `account`, `core/evm`, ...; `genesis/aud5_3e11_protocol_coverage_test.go`) adds its name to that test's exclusion map under the one reason `why3FPending = "stage 3F: enters the protocol list in Task 24"`; `common.StakingDetailsRetentionBlocks` stays defined (unread after Task 15) until Task 24 deletes it with its line.
- **Commits:** local only, never push, no bare `git stash`, commit only the files of your own task. Subject `AUD5-3F-<task number> ...` as each task gives it; the message ends with the line `Co-Authored-By: <the model that writes the commit> <noreply@anthropic.com>`.
- **No subagents.** An implementer or reviewer does its task itself.
- **Docs** (CLAUDE.md, README, docs/genesis-procedure.md, the verification table) change in Task 29 only.
- **A site that fits no row of the design's tables comes back to the controller before it is changed** (2.3's "absent vs zero" table, 7.1's reader list): report NEEDS_CONTEXT with file:line; do not pick a reading.

## Review Focus

Failure modes most likely to bite, each with the task that owns its test.

1. **Fees paid to the producer** (B1). Only `AttestationSettlement.Minted` reaches `DistributeReward`/`CreditReward`; fees stay in `BlockFee`. A build that credits fees halts at the first block with a fee. `TestFeesNeverDistributed`, `TestSupplyEquationEveryBlock` (Task 16).
2. **Canonical-write determinism** (B2). Two nodes that ran different no-op setter calls, reads, views or reverted calls must hold identical `NV` bytes. `TestNoOpSettersWriteNothing`, `TestBalanceSetterPreservesOtherBytes` (Task 11, extended in 16 and 17), `TestStoredBytesAreFunctionOfOperations` (Task 22).
3. **Genesis stake matured at once** (B3). No deposit or schedule item at height 0; a genesis validator is eligible at block 1. `TestGenesisStakeMaturityUnchanged` pinned on today's code (Task 8), kept green by Task 15.
4. **Sender known as of the parent, with the staking-entry clause** (B4, D19). `TestSenderFundedInSameBlockRefused` (Task 8), `TestZeroBalanceStakerCanUnstakeAndWithdraw`, `TestSenderRuleAgreesAcrossCheckAdmissionFilter` (Task 11).
5. **DEX shape in `Verify`, state as a paid skip** (B5, D20). `TestDexStateRefusalIsPaidSkipToday` (Task 8), `TestDexShapeRefusedInVerify`, `TestDexStateRefusalIsPaidSkip` (Task 20).
6. **The read-cache fence** (B6). `TestReadCacheFencedAcrossDiscardPersistRewind` (Task 1, re-run against the real persist and rewind in Task 2).
7. **A reader that misses the lazy break rule** (7.1). `TestLazyBreakVoidEqualsEagerWalk` (Tasks 4 and 12), `TestNoRawAccountReadOutsideAccount` (Tasks 10, 12), `TestRepliesAreNormalised` (Task 14).
8. **Pacing memory** (B10, D6). `TestFullExitKeepsPacing` (Task 8), `TestExpirePacingRemovesEntryAtWindowEnd`, `TestPacingIndexMatchesEntries` (Task 17).
9. **`HistoricalView`'s height is the block being judged** (B9). `TestHistoricalViewEqualsLiveViewAtItsHeight`, `TestHistoricalViewStaleUpToW`, `TestForkGateA4OnlyOnViewAtParent` (Task 18).
10. **The P5 race** (an RPC view's transient balance write against block application). `TestViewBalanceIsolatedFromBlockApplication` under `-race`, seen failing on today's code first (Task 13).
11. **Check/apply parity.** `TestWithdrawCheckApplyParity` (Task 16), `TestRandomValidBlocksApply` (Task 11, re-run in 16, 17, 20, 23).
12. **State lost at the switch.** Per persist site a failed batch leaves E, `SC`, `NV`, `NW` untouched and stops the node; a rewind restores bytes, roots, indexes and counters. Task 23's own tests and pre-flight checklist; an independent review of Tasks 1-2 and 23 before anything builds on them.

## Coverage of the design

| Design | Work package | Task |
|---|---|---|
| 1 engine | W1 | 1, 2 |
| 0, 2.1-2.2, 3.1, 11.6 fault type, frozen vectors 1-3 | W2 | 3 |
| 4.2, 5.1, 6.6, 7.1 predicate, 8.2 math, vectors 4-7, parity simulation | W3 | 4 |
| 15 test hooks | W4 | 5, 6, 7 |
| "written against today's code first", "What is left to the builder" boundaries | W5 | 8 |
| 15 API on the old maps, 2.3 sender rule as a function | W5 | 9, 10 |
| 2.3, 2.4, 7.2-7.4, 9 (balances), 13, 16 (ACCT/DETS/PUBA), 7.1 | W6 | 11, 12, 13, 14 |
| 4, 5, 6, 10, 7.4 `HK`, 16 (STAK/ACCS/STKR/SHIS/VALS), 3.2 no height argument | W7 | 15, 16, 17, 18, 19 |
| 8, 16 (ADEX) | W8 | 20, 21 |
| 12.3 mirrors, 15 on `account.KV`, 2.1 index types | W9 | 22 |
| 3.2, 11, 14 persist | W10 | 23 |
| 18 | (W6/W14) | 24 |
| 11.6 entry points, 12 | W11 | 25 |
| 17 | W12 | 26 |
| 16 front ends | W13 | 27 |
| Testing: root cost | W14 | 28 |
| Documentation | W14 | 29 |
| Testing: end to end | W15 | 30 |

## File structure (decided once)

| File | Responsibility | Created / removed |
|---|---|---|
| `core/stateDB/native.go` | `NativeSpace`: overlay, fenced read cache, `Scan`, lock, generation | Task 1 |
| `core/stateDB/native_root.go` | native tree node store, `NativeRoot`, tags, `NativePath`, `NativeLeafValue` | Task 1 |
| `core/stateDB/native_journal.go` | native section of the undo record, undo into the overlay | Task 2 |
| `common/storageError.go` | `common.StorageError` | Task 3 |
| `account/kv.go` | `KV`, `BindStore` | Task 3 |
| `account/native_codec.go` | type bytes, record structs, encoders/decoders, key builders | Task 3 |
| `account/maturity.go`, `accumulator.go`, `breaks.go`, `u128.go` | pure rule functions | Task 4 |
| `account/testhooks.go` | the test hooks of design section 15 (non-test file: other packages' tests call it) | Task 5 |
| `account/api_*.go` (`api_accounts.go`, `api_staking.go`, `api_dex.go`) | the section-15 API on the family maps | Tasks 5, 9; replaced by `store_*.go` in Task 23 |
| `account/root_transitional.go`, `account/snapshot_transitional.go` | transitional root sections and record-dump snapshots | Tasks 10, 11; deleted in Task 23 |
| `account/replies.go` | reply encoders and the six decoders of section 16 | Tasks 14, 19, 21 |
| `account/viewInputs.go` | `NW` record codec, `HistoricalView` | Task 18 |
| `account/stakingHistory.go` | `HK` events | Task 19 |
| `account/store_*.go`, `account/mirrors.go` | the section-15 API on `account.KV`, mirrors | Task 22 |
| `account/check.go`, `core/stateDB/check_native.go` | offline invariants and native walks | Task 26 |
| deleted in Task 23 | `account/accountsStates.go`, `accountsStakingStates.go`, `accountsDexStates.go`, `snapshotDecode.go`, `snapshotLoadable.go`, `snapshotRetention.go`, `heightMeta.go`, `stakingSnapshot.go` (Task 18), the map implementation | |

Test files are named `aud5_3f<task>_<topic>_test.go` in the package under test.

---

### Task 1: engine I - the native key space in memory (design 1.1, 1.2, 3.1; W1)  [L]

No production caller: the space exists inside `stateDB.Store`, empty and unused. Persistence comes in Task 2.

**Files:**
- Create: `core/stateDB/native.go`, `core/stateDB/native_root.go`
- Modify: `core/stateDB/store.go` - `Store` :145 (one new field `native *NativeSpace`, created in `OpenStore` :174), `Discard` :211 and `clearOverlay` :285 (both sides); `core/stateDB/backend.go` - `MemBackend` :70 gets a mutex around `data` and a read hook `SetReadHookForTest(func(key []byte))` called inside `GetOptional` before it returns (to pause a reader)
- Modify: `common/const.go` (prefix block :246-381): `NativeValueDBPrefix = [2]byte{'N','V'}`, `NativeNodeDBPrefix = {'N','T'}`, `NativeViewDBPrefix = {'N','W'}`, `StakingHistoryDBPrefix = {'H','K'}`
- Test: `core/stateDB/aud5_3f1_native_space_test.go`, `core/stateDB/aud5_3f1_native_fuzz_test.go`

**Interfaces:**
- Consumes: `UpdateTree(t TreeTags, ns NodeStore, root Ref, changes []Change) (Ref, error)` (smt.go:275), `PathOf`, `ReferenceRoot` (smt_reference.go), `NodeKeySuffix`, `Backend` (`GetOptional`, `KeysAfter`, `Write`), `overlayNodes` (store_root.go:19), `breakWith` (store.go:167).
- Produces (package `stateDB`):
  - `var NativeTreeTags = TreeTags{0x06, 0x07}`; `const NativeRecordTag byte = 0x08`; `const NativeLocalTypeMin byte = 0x40` (types 0x01..0x3F committed, 0x40..0xFF local, 0x00 refused).
  - `func NativePath(typ byte, key []byte) common.Hash` = H(typ || key); `func NativeLeafValue(typ byte, value []byte) common.Hash` = H(0x08 || typ || value).
  - `func (s *Store) Native() *NativeSpace`.
  - `func (n *NativeSpace) Get(typ byte, key []byte) (value []byte, found bool, err error)`; `Put(typ byte, key, value []byte) error` (empty value or type 0 = error; a broken store = `ErrStoreBroken`); `Delete(typ byte, key []byte) error`; `Scan(typ byte, prefix, after []byte, limit int) (keys, values [][]byte, err error)` - ascending key order, overlay merged with `KeysAfter` on `NV`+typ+prefix, deleted keys skipped, keys returned WITHOUT the `NV`+typ prefix; `Generation() uint64`.
  - `func (s *Store) NativeRoot() (common.Hash, error)` - one `UpdateTree` with `NativeTreeTags` over the committed records whose `cur` differs from `tree`; cached until the next change.
  - `func (n *NativeSpace) SetCacheSizeForTest(records int)`; default cache 262,144 records, least recently used.
  - Overlay entry per (type, key): `base` (backend bytes or absent), `cur`, `tree`; an entry whose `cur` equals `base` is CLEAN (no leaf change, no batch key, no undo item later).
  - THE FENCE: a read missing overlay and cache notes the generation under the shared lock, reads the backend with NO lock held, and inserts under the exclusive lock only if the generation is unchanged and the key is still in neither overlay nor cache; otherwise it drops the result and starts again. The generation moves under the exclusive lock in `Discard` (Task 2 adds the persist fold and the rewind).
  - Locking: `NativeSpace.mu` (RWMutex): `Get` shared, `Put`/`Delete` exclusive for the map update; tree-node maps are touched only by the writer.

- [ ] **Step 1: Write the failing tests** (`aud5_3f1_native_space_test.go`, on `NewMemBackend`)
  - `TestNativeGetPutDeleteScan`: absent -> (nil, false, nil); put/get; delete then absent; `Scan` over 5 overlay and 5 backend keys (seed the backend with `Write`), with a deleted backend key, returns ascending keys, honours `prefix`, `after` (exclusive) and `limit`; an empty value and type 0x00 are errors.
  - `TestNativeRootMatchesReference`: 300 seeded records of types 0x01..0x08 -> `NativeRoot()` == `ReferenceRoot` over {(NativePath, NativeLeafValue)} with `NativeTreeTags`; after deleting half, again; an empty space gives `EmptyRoot`.
  - `TestLocalTypesReachNoLeaf`: puts of types 0x40, 0x80, 0xFF leave `NativeRoot()` unchanged and are returned by `Get`/`Scan`.
  - `TestWriteBackToBaseIsClean`: seed the backend with (0x01, k) = v; `Put` another value then `Put` v again: `NativeRoot()` equals the root before, `TreeHashCount()` did not move for the second root, and the test accessor `nativeDirtyCountForTest()` is 0.
  - `TestNativeTagsDistinctFromEVM`: the same (path, value) set gives three different roots under `StorageTreeTags`, `ContractTreeTags`, `NativeTreeTags`; `NativeRecordTag` differs from `RecordHashTag` (0x04) and `TokenHashTag` (0x05).
  - `TestReadCacheFencedAcrossDiscard` (Review Focus 6, first half): a reader paused inside the backend read by the `MemBackend` hook; meanwhile (a) `Discard()`, (b) a `Put` of the same key; release; the next `Get` returns the new value (b) or the backend's current value (a), never the paused read's.
  - `TestDiscardDropsNativeOverlay`: puts, `Discard()`, every key reads as the backend holds it; `Generation()` grew.
  - `aud5_3f1_native_fuzz_test.go` `FuzzNativeSpaceAgainstReference`: random put/delete of typed keys against a naive map; root == `ReferenceRoot` at every 16th step.
  - `common`: the existing distinct-prefix test covers `NV`, `NT`, `NW`, `HK` (run it).
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./core/stateDB ./common -run 'Native|ReadCacheFenced|LocalTypes|WriteBackToBase' -count=1` - FAIL (undefined).
- [ ] **Step 3: Implement.** The native node store reuses `overlayNodes` with prefix `NT` and its own node map.
- [ ] **Step 4: Run** PASS, also `-race`; the GATE: `go test ./core/stateDB -run 'TestVectors|TestVectorFileIsGeneratorOutput' -count=1` and `go test ./core/stateDB -run xxx -fuzz FuzzTreeAgainstReference -fuzztime 20s`; `git diff --stat -- core/stateDB/testdata` is empty.
- [ ] **Step 5: Full suite and commit** - `AUD5-3F-1 engine: native key space in the EVM store (overlay, fenced read cache, scan, native tree with tags 0x06/0x07), unused`.

---

### Task 2: engine II - one persist batch, one undo record, one rewind for both spaces (design 1.3, 1.4, 11.1; W1)  [L]

**Files:**
- Create: `core/stateDB/native_journal.go`
- Modify: `core/stateDB/store_persist.go` - `journalRecord` :57, `encodeJournal` :66, `decodeJournal` :109 (native section after the 2D body), `collectChanges` :271, `Persist` :351; `core/stateDB/store_rewind.go` - `walkChain` :75, `CanRewind` :108, `RewindTargets.Check` :145, `RootAt` :191, `PrepareRewind` :224, `CommitRewind` :280; `core/stateDB/store.go` - `storeMeta` :114, `encodeMeta` :490, `decodeMeta` :497 (nativeRoot, native root reference; a value of the pre-3F length is the error `"the EVM/native state meta record is from before stage 3F: this database cannot be used - delete the blockchain database and resync"`), `Stats` :230 (native counts); `core/stateDB/check.go` - `journalPass` :789 and `checkNeverWritten` :228 decode the native section and know the prefixes `NV`, `NT` (full native checks are Task 26: here the checker must keep exit 0 on a store with an empty native space and not report `NV`/`NT`/`NW` keys as stray)
- Modify callers of the changed signatures, behaviour unchanged: `blocks/evmState.go` `PersistEVMState` :54 (`State.Persist(height, puts, nil)`), `EVMRewindTargets.Check` :141, `RewindEVMState` :161, `EVMRootAt` :205; `internal/wiredchain/chain.go` :211
- Test: `core/stateDB/aud5_3f2_native_persist_test.go`, `core/stateDB/aud5_3f2_native_rewind_test.go`
- Existing tests that change: those calling `Persist(h, extra)`, `PrepareRewind`, `RewindTargets.Check`, `RootAt` (`grep -rn "\.Persist(\|PrepareRewind(\|RootAt(\|\.Check(" --include=*_test.go core/stateDB blocks services`): the extra argument / return value only.

**Interfaces:**
- Consumes: Task 1.
- Produces:
  - `func (s *Store) Persist(height int64, extraPuts []KV, extraDeletes [][]byte) error` - also `NativeRoot()`, the changed `NV` keys of BOTH classes, the changed `NT` keys, the native section; still ONE `Write(PersistBatchTag)`; `extraPuts` stay last in the batch (the caller's `SC` key is the last key written). After a successful write it takes `NativeSpace.mu` exclusively only to fold the overlay into the read cache and move the generation.
  - Native section, appended to the 2D body of every record (also when nothing changed): `prevNativeRoot(32) || u32(nNative) || nNative x ( type(1) || u16(len(key)) || key || (0 | 1 || u32(len(old)) || old) )`, one item per record of either class whose value differs from the backend's, sorted by (type, key); VALUES ONLY. Integer widths inside `EU`/`EM` follow the file's existing helpers (`appendU32`, `appendU64`); they are node-local.
  - `func (s *Store) PrepareRewind(target int64) (evmRoot, nativeRoot common.Hash, undone []int64, err error)` - writes the native old values into the overlay too (per key the OLDEST record's value wins) and recomputes both roots.
  - `func (s *Store) CommitRewind(target int64, extraDeletes [][]byte) error` - signature unchanged; one batch with the `NV`/`NT` changes; moves the generation.
  - `func (w *RewindTargets) Check(target int64) (evmRoot, nativeRoot common.Hash, err error)`; `func (s *Store) RootAt(height int64) (evmRoot, nativeRoot common.Hash, err error)`; `func (s *Store) NativeRootAtE() common.Hash` (the root `EM` holds).
  - `ErrStoreBroken`, `ErrRewindRefused`, `ErrJournalStructure` keep their meaning for the whole store. F, chunking (`journalChunkBytes`), `JournalPrunePerPersist` apply to the whole record, unchanged.

- [ ] **Step 1: Write the failing tests**
  - `TestPersistNativeOnlyEVMOnlyMixed`: three persist points (native records only; EVM slots only; both); after each, a fresh `OpenStore` on the same backend reads every value, `NativeRootAtE()` and the EVM root from `EM` equal the roots computed before the persist; the batch tag is `PersistBatchTag` and `Write` was called once per persist (count through a wrapping backend).
  - `TestPersistWritesUndoRecordWhenNothingChanged`: a persist with no change still writes `EU`+h whose native section has `nNative` = 0 and `prevNativeRoot` = the root before.
  - `TestRewindRestoresNativeAndLocal`: 6 persist points changing committed records, counters (0x40) and index records (0x80..0x84), creating and deleting keys; rewind to each earlier point in turn: `Backend.Dump` of `NV` and `NT` equals the dump taken at that point byte for byte, both roots equal, `Height()` = target.
  - `TestUndoChainWithChunking`: one persist changing enough native bytes to exceed `journalChunkBytes` twice; `CanRewind` and a rewind across it succeed; a missing middle chunk is `ErrJournalStructure`.
  - `TestRewindTargetsCheckReturnsBothRoots`, `TestRootAtReturnsBothRoots`: equal to the roots recorded at each persist point.
  - `TestFailedPersistLeavesNativeUntouched`: `FailNextWrite`; `Persist` returns an error, the store is broken (`ErrStoreBroken` on the next call), the backend dump is unchanged.
  - `TestExtraDeletesAndPutsOrder`: `extraDeletes` are applied; the last key of the batch is the last `extraPuts` key (inspect through the wrapping backend).
  - `TestReadCacheFencedAcrossDiscardPersistRewind` (Review Focus 6, complete): the Task 1 test extended with (c) a `Persist` that changed the key and (d) a rewind that restores it, each while the reader is paused in the backend read.
  - `TestOldMetaRecordRefused`: an `EM` value of the 2D length -> `OpenStore` returns the error text above.
  - `TestCheckStoreAcceptsEmptyNativeSpace`: `CheckStore` on a store persisted three times with EVM changes only returns no error.
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./core/stateDB -run 'PersistNative|UndoRecordWhenNothing|RestoresNativeAndLocal|UndoChainWithChunking|BothRoots|FailedPersistLeavesNative|ExtraDeletes|FencedAcrossDiscardPersistRewind|OldMetaRecord|EmptyNativeSpace' -count=1` - FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** PASS and `-race`; the GATE of Task 1 Step 4, plus `go test ./blocks -run TestStateOpsMatchReference -count=1` and the 2D suites `go test ./core/stateDB ./blocks ./services/... -run 'Persist|Rewind|Journal|Startup|Crash' -count=1`.
- [ ] **Step 5: Full suite and commit** - `AUD5-3F-2 engine: native section in the undo record, both roots in EM, persist/rewind/discard for both spaces in one batch`.

**After Tasks 1-2: an independent review of the engine (controller) before Task 22 builds on it.**

---

### Task 3: records - the storage fault type, `account.KV`, codecs of every record type, frozen vectors 1-3 (design 0, 2.1, 2.2, 3.1, 3.2; W2)  [M]

Pure encode/decode; nothing calls it.

**Files:**
- Create: `common/storageError.go`; `account/kv.go`; `account/native_codec.go`; `account/u128.go` (the `U128` type only; its arithmetic is Task 4); `account/testdata/native_vectors.json`
- Modify: `blocks/stateRoot.go` (two constants and `StateRootOf`, added, unused until Task 23)
- Modify: `core/stateDB/methods.go` :318-326 - `type StorageError = common.StorageError` (alias; `Error()` text becomes `"state storage: " + e.Err.Error()`; grep tests and logs for `"evm state storage"` and update them)
- Modify: `genesis/aud5_3e11_protocol_coverage_test.go` - the exclusion reason `why3FPending` (Global Constraints) with the new exported names of `account` and `common`
- Test: `account/aud5_3f3_codec_test.go`, `account/aud5_3f3_native_vectors_test.go` (holds the flag `-update-native-vectors`)

**Interfaces:**
- Consumes: `stateDB.NativePath`, `NativeLeafValue`, `NativeTreeTags`, `ReferenceRoot` (Task 1) - in TESTS only (`account` must not import `core/stateDB`: that is an import cycle; the vector test lives in package `account_test` and may import both).
- Produces:
  - `common.StorageError struct{ Err error }` with `Error()` and `Unwrap()`.
  - `account/kv.go`: the interface `KV` exactly as design section 15 (`Get`, `Put`, `Delete`, `Scan`, `Generation`), `func BindStore(kv KV)`, and the unexported `func raiseStorageFault(err error)` (panics with `common.StorageError{Err: err}`).
  - Type bytes: `TypeAccount = 0x01`, `TypeRecoveryBind = 0x02`, `TypeDelegated = 0x03`, `TypeStakingEntry = 0x04`, `TypeDexPool = 0x05`, `TypeDexShare = 0x06`, `TypeSupplyTotals = 0x07`, `TypeSchemeBreaks = 0x08`, `TypeHistoryCounters = 0x40`, `TypePolicyDueIndex = 0x80`, `TypeBindExpiryIndex = 0x81`, `TypeYoungLockIndex = 0x82`, `TypeOperatorCandidateIndex = 0x83`, `TypePacingExpiryIndex = 0x84`; `func NativeTypeNames() map[byte]string` (the eight committed names, for Task 24's list).
  - State-root section tags: `const StateRootNativeSection = "native"`, `StateRootEVMSection = "evm"` (in `blocks/stateRoot.go`, unused until Task 23) and `func StateRootOf(nativeRoot, evmRoot common.Hash) common.Hash` (the formula of Global Constraints), in `blocks/stateRoot.go`.
  - Structs (new; fields exactly these): `U128{Hi, Lo uint64}`; `Lock{Amount, Release, InitBlock int64; Sender [20]byte; Slots uint8}`; `StakingEntry{Staker [20]byte /* the key, not encoded */; Stake, Rewards int64; AccPaid U128; LastStakeHeight int64; Operational bool; OperationalSince int64; Locks []Lock; Deposits []HeightAmount}` (`HeightAmount` exists, `account/stakeAccount.go:643`); `Delegated{Total int64; Stakers uint32; StakeChangedAt int64; Operator, PendingOperator [20]byte; PendingSince int64; RandCommit [32]byte; RandCommitHeight int64; Acc, Rem U128; Unsettled int64; Schedule []HeightAmount}`; `Pool{CoinPool, TokenPool, TotalShares int64}`; `SupplyTotals{Balances, Staked, Rewards int64}`; `Counters{Sent, Received, StakeEvents int64}`. Record 0x01 is encoded from the EXISTING `Account` struct (`account/baseAccount.go:13`): `Address`, the transport slices, `SentCount`, `ReceivedCount` are not encoded; record 0x02 from the existing `RecoveryBind` (`account/recovery.go:165`).
  - Codecs, each pair `Encode<T>(v) []byte` (returns nil for the default value) and `Decode<T>(...) (T, error)`: `EncodeAccount(a Account) []byte` / `DecodeAccount(addr [20]byte, b []byte) (Account, error)`; `EncodeRecoveryBind` / `DecodeRecoveryBind`; `EncodeDelegated` / `DecodeDelegated`; `EncodeStakingEntry` / `DecodeStakingEntry(staker [20]byte, b []byte)`; `EncodePool` / `DecodePool`; `EncodeShares(z int64) []byte` / `DecodeShares`; `EncodeSupplyTotals` / `DecodeSupplyTotals`; `EncodeSchemeBreaks(heights []int64) []byte` / `DecodeSchemeBreaks`; `EncodeCounters` / `DecodeCounters`. Layouts: design 2.2, byte for byte (account: `mask u8 || balance i64` then the groups of bits 0-4 in bit order, a bit set iff any field of its group is non-zero, bits 5-7 zero; a plain account is 9 bytes; bind 60 bytes; delegated 150 + 16 per schedule item; entry 55 + 45 per lock + 16 per deposit).
  - Key builders: `KeyDelegated(n int) []byte` (1 byte), `KeyStakingEntry(n int, staker [20]byte) []byte` (21), `KeyDexShare(token, provider [20]byte) []byte` (40), `KeyPolicyDue(pendingHeight int64, addr [20]byte)`, `KeyBindExpiry(height int64, bindKey [32]byte)`, `KeyYoungLock(initBlock int64, n int, staker [20]byte)`, `KeyOperatorCandidate(n int, stake, operationalSince int64, staker [20]byte)` = `id || u64be(2^63-1-stake) || u64be(operationalSince) || staker`, `KeyPacingExpiry(lastStakeHeight int64, n int, staker [20]byte)`; `IndexValue = []byte{0x01}`.
  - Canonical-form refusals the decoders enforce: unknown mask bit; a set bit whose group is all zero; a non-default value that is trailing-short or -long; schedule/deposit items not strictly ascending by height, at height <= 0, or with amount <= 0; more than 37 items; a lock with amount <= 0; an entry with stake 0 and (accPaid != 0, or operational, or operationalSince != 0, or deposits); breaks not strictly ascending; shares <= 0; an encoded default (e.g. 9 zero bytes for an account).

- [ ] **Step 1: Write the failing tests**
  - `TestCodecRoundTrip`: for each type 500 seeded random valid values: `Decode(Encode(v)) == v` and `Encode(Decode(b)) == b`; every default value encodes to nil.
  - `TestCodecRejectsNonCanonical`: one case per refusal above, each returning an error (table with the offending bytes built by hand).
  - `TestRecordSizes`: plain account 9 bytes; bind 60; delegated with empty schedule 150 and with 37 items 742; entry without locks/deposits 55, +45 per lock, +16 per deposit; pool 24; share 8; totals 24; counters 24.
  - `TestKeyBuildersAreInjectiveAndSorted`: fixed lengths per type; `KeyOperatorCandidate` sorts by DESCENDING stake then ascending `operationalSince` then staker under bytewise order (100 seeded triples); `KeyPolicyDue`, `KeyBindExpiry`, `KeyYoungLock`, `KeyPacingExpiry` sort by ascending height.
  - `TestStorageErrorAlias`: a `panic(common.StorageError{...})` is matched by `recover().(stateDB.StorageError)` and by `blocks.GuardLocalFault` (returns an error wrapping `blocks.ErrLocalStorage`).
  - `TestStateRootOf` (blocks): equals `H(u64le(6) || "native" || u64le(32) || nativeRoot || u64le(3) || "evm" || u64le(32) || evmRoot)` computed in the test.
  - `TestNativeVectors` (`aud5_3f3_native_vectors_test.go`): reads `account/testdata/native_vectors.json` and checks section 1 (per committed type at least four records - minimal, every optional group, maximal lists (37 schedule or deposit items; for an account the largest signer list `account.PolicyShapeRefusal` accepts), a boundary value (i64 maximum) - each with its JSON, bytes, `path`, `V`), section 2 (tree vectors: sets of 0, 1, 2, 3, 17 and 1,000 seeded records with `nativeRoot`; one set before and after a delete that collapses a subtree), section 3 (`StateRoot` for three (nativeRoot, evmRoot) pairs, the all-empty state included). With `-update-native-vectors` it rewrites sections 1-3 from the code; `TestNativeVectorFileIsGeneratorOutput` fails if the file differs from the generator's output.
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./account ./blocks ./common -run 'Codec|RecordSizes|KeyBuilders|StorageErrorAlias|StateRootOf|NativeVector' -count=1` - FAIL.
- [ ] **Step 3: Implement**; then generate the file ONCE: `unset GOROOT; /usr/local/go/bin/go test ./account -run TestNativeVectors -update-native-vectors -v`; quote the command in the commit body.
- [ ] **Step 4: Run** PASS; build, vet; `go test ./genesis -run ProtocolConstantsCover -count=1` (the exclusion entries).
- [ ] **Step 5: Full suite and commit** - `AUD5-3F-3 native records: common.StorageError, account.KV, canonical codecs of the eight committed and six local types, frozen vectors 1-3`.

---

### Task 4: rule library - maturity schedule, reward accumulator, DEX share math, the lazy-break predicate; vectors 4-7; parity against today's code (design 4.2, 5.1, 5.2, 7.1, 8.2; W3)  [L]

Pure functions over the Task 3 structs; no storage, no caller. Today's code is the oracle inside the same test binary.

**Files:**
- Create: `account/maturity.go`, `account/accumulator.go`, `account/breaks.go`; extend `account/u128.go`
- Modify: `blocks/dexMath.go` (add; `dexMulDiv` :28 and `dexOrderAmounts` :101 unchanged); `common/const.go` (`DexMinimumLiquidity int64 = 1000`, `RewardAccumulatorScaleBits = 64` - both on the `why3FPending` exclusion list)
- Modify: `account/testdata/native_vectors.json` (sections 4-7 added by the flag; sections 1-3 must come out byte-identical)
- Test: `account/aud5_3f4_maturity_test.go`, `account/aud5_3f4_accumulator_test.go`, `account/aud5_3f4_breaks_test.go`, `blocks/aud5_3f4_dex_shares_test.go`, `blocks/aud5_3f4_reward_parity_test.go`

**Interfaces:**
- Consumes: Task 3's structs; today's `maturedStakeOf` (`account/stakeAccount.go:605`), `MaturityWindowDeposits` (:653), `stake`/`Unstake`/`VoidLocks`/`returnDeposit` (:237, :667, :414, :514), `distributeReward` (`blocks/processBlock.go:1771`, COPIED into the parity test as `refDistributeReward`), `VoidPendingRecoveryCommits` (`account/recovery.go:147`), `VoidPendingPolicies` (`account/policy.go:181`), `matured` (`account/recovery.go:13`), `policyDue` (`account/policy.go:41`).
- Produces (`account`):
  - `func CutBelow(items []HeightAmount, h int64) []HeightAmount` - drops items with height <= h - 1 - W (N1), W = `common.MinNumberOfBlocksInStake`.
  - `func AddDeposit(deposits []HeightAmount, height, amount int64) []HeightAmount` (amounts at one height summed; height 0 adds NOTHING); `func ReturnDeposit(deposits []HeightAmount, initBlock, r int64) []HeightAmount` (floored at 0, item dropped at 0).
  - `func EntrySteps(stake int64, deposits []HeightAmount) []HeightAmount` - `step(h_j) = max(0, S - u_{j+1}) - max(0, S - u_j)` with suffix sums u; zero steps omitted.
  - `func ApplyScheduleDelta(schedule, oldSteps, newSteps []HeightAmount) ([]HeightAmount, error)` - adds new - old per height, items reaching 0 omitted, a negative result is an error (an invariant breach).
  - `func MaturedAt(total int64, schedule []HeightAmount, p int64) int64` = total - sum of schedule amounts at heights > p - W, floored at 0.
  - `func (d *Delegated) Distribute(amount int64) error` (requires `d.Total > 0`; amount 0 changes nothing; range-checks u128); `func Settle(d *Delegated, e *StakingEntry) error` (sets `e.AccPaid = d.Acc`; the caller zeroes it when the stake becomes 0); `func Accrued(d Delegated, e StakingEntry) int64`; `func AccumulatorInvariantHolds(d Delegated, entries []StakingEntry) bool` (`unsettled*2^64 == sum S_e*(acc - accPaid_e) + rem`).
  - `func VoidedByBreak(pendingHeight int64, breaks []int64) bool` - true iff a break b with `pendingHeight <= b <= pendingHeight + M - 1` exists (binary search; M = `common.RecoveryCommitMaturityBlocks`); used for BOTH the pending policy (height `PolicyPendingHeight`) and the pending commitment pair (`RecoveryPendingHeight`). The implementer first proves with the oracle test below that today's two walks give exactly this interval for both; if either differs at a boundary, STOP and report.
  - `func NormaliseAccount(a Account, breaks []int64, height int64) Account` - drops a voided pending policy and a voided pending pair, then today's `promoteMatured(height)`.
- Produces (`blocks/dexMath.go`): `func isqrt128(hi, lo uint64) uint64`; `func mintShares(c, k int64, p account.Pool) (z, cTaken, kTaken int64, ok bool)` (empty pool: z = isqrt(c*k) - 1000 for the provider, pool gets Z = isqrt, refused unless isqrt > 1000; else the in-ratio rule); `func burnShares(z int64, p account.Pool) (c, k int64, ok bool)`; `func dexSpotPrice(p account.Pool, tokenDecimals uint8) int64` (today's `dexTokenPrice` definition on the recorded reserves).

- [ ] **Step 1: Write the failing tests**
  - `TestMaturedScheduleEqualsWindowDeposits`: 300 seeded histories on TODAY's maps (stake, unstake, third-party lock, lock void, several entries per id, heights advancing 1..200, a height-0 genesis entry) mirrored step by step into Task 3 structs with the functions above (cut, deposit, steps, delta at each stake-changing operation only); after every step and for every p in [state height, state height + 36]: `MaturedAt(d.Total, d.Schedule, p) == maturedStakeOf(&StakingAccounts, n, p, 36)`.
  - `TestMaturityBytesIndependentOfReadHeight`: `EncodeDelegated`/`EncodeStakingEntry` unchanged by any number of `MaturedAt` reads at growing p.
  - `TestStakeZeroDropsDeposits`: an entry unstaked to 0 has no deposits and steps; `MaturedAt` unchanged against the oracle.
  - `TestGenesisDepositNotRecorded`: `AddDeposit(nil, 0, x)` is empty; `MaturedAt(total, nil, p) == total` for p = 0..40.
  - `TestAccumulatorWorkedExample`: stakers A = 3 and B = 4 base units (total 7), 7 blocks of amount 100 with perMille 200 (cut 20, rest 80): `rem` after each Distribute is 6, 5, 4, 3, 2, 1, 0; after 7 blocks `acc == 80 * 2^64` exactly; `Accrued` A = 240, B = 320; the operator's credits sum to 140; total 700. (Today's code pays 238 / 315 / 147: asserted in the parity test below.)
  - `TestAccumulatorInvariant` (fuzz, `FuzzAccumulator` + a seeded 10^4-step run): random Distribute / stake change with Settle first / withdrawal; `AccumulatorInvariantHolds` after every step; `Unsettled >= sum Accrued`.
  - `TestSettleBeforeStakeChange`: changing S without Settle breaks the invariant (the test asserts the helper detects it); with Settle it holds.
  - `TestAccumulatorBounds`: `Distribute` of `common.MaxTotalSupply` at total 1; a 2^58 stake settling against the resulting `acc`; a settlement whose fraction is 2^64 - 1; none errors, all exact against `math/big` computed in the test.
  - `TestLazyBreakVoidEqualsEagerWalk` (Review Focus 7, predicate level): 500 seeded accounts with pending policies and pending commitment pairs at random heights, breaks at random heights INCLUDING every boundary (t - 1, t, t + M - 2, t + M - 1, t + M); oracle = today's `VoidPendingRecoveryCommits`/`VoidPendingPolicies`/`PromoteDuePolicies` run eagerly on the maps in block order; at every height `NormaliseAccount(stored, breaks, h)` has the same policy in force, pending policy, effective recovery and spare commitments (`EffectiveRecoveryCommit(h)`, `EffectiveSpareCommit(h)`) as the eagerly maintained account.
  - `TestVoidedPendingNotPromoted`: a pair set at t, a break at t + M - 1, a read at t + M: not in force.
  - `blocks/aud5_3f4_dex_shares_test.go`: `TestIsqrt128` (perfect square, one below, a product above 2^64, 0, the maximum; against `big.Int.Sqrt`); `TestFirstDepositLocksMinimum` (c = k = 1001: z0 = 1001, provider 1; c*k with isqrt = 1000: refused); `TestMintOffRatioTakesOnlyInRatioPart` (pool C = 1,000,000, K = 2,000,000, Z = 1,414,213; offer c = 1000, k = 5000: z = min(1000*Z/C, 5000*Z/K) = 1414, c' = ceil(1414*C/Z) = 1000, k' = ceil(1414*K/Z) = 2000 - the implementer recomputes the three numbers with `math/big` in the test and asserts c' <= c, k' <= k); `TestMintBurnNeverLowersShareValue` (fuzz: after any mint or burn `C'*Z >= C*Z'` and `K'*Z >= K*Z'`, C >= 1, K >= 1); `TestLiquidityRoundTripNoProfit` (mint then burn the same shares returns at most what was taken).
  - `blocks/aud5_3f4_reward_parity_test.go` `TestRewardParityWithPerBlockPayout`: `refDistributeReward` (today's function copied verbatim, operating on a plain map) beside the accumulator over 10^5 seeded blocks (heavy; 2,000 blocks without `QWID_HEAVY_TESTS`) of stakes, unstakes, locks, operator percentages 0..500, attester payouts with perMille 0, withdrawals: per staker `|new - old| <= settlements + paid blocks`; per account `sum(new settled + accrued) + rem/2^64 share == sum(old)` stated as `sum(new rewards) + unsettled == sum(old rewards)` at every block; the operator's total == the sum of its cuts; first rows: the worked example gives today 238 / 315 / 147 and 3F 240 / 320 / 140.
  - `TestNativeVectors` now also checks sections 4 (accumulator sequences with every intermediate `acc`, `rem`, `unsettled`, `rewards`: total = 1 with the largest amount, a 2^58 stake, a fraction of 2^64 - 1), 5 (a maturity history - deposits, unstakes, a void - with entry bytes, the delegated schedule and `MaturedAt` at each of the next 40 heights), 6 (DEX: the three isqrt cases, an off-ratio deposit, a burn, each with c', k', z and the pool after) and 7 (the lazy break rule: (pending height, breaks, read height) -> present/absent at every boundary).
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./account ./blocks -run 'Matur|Accumulator|SettleBefore|LazyBreak|VoidedPending|Isqrt|FirstDeposit|MintOffRatio|MintBurn|RoundTrip|RewardParity|GenesisDeposit|StakeZero|NativeVectors' -count=1` - FAIL.
- [ ] **Step 3: Implement**; then complete the vector file: `-update-native-vectors`; `git diff` of the file must show ADDED sections 4-7 only. From this commit on the file is FROZEN.
- [ ] **Step 4: Run** PASS; the heavy parity once (`QWID_HEAVY_TESTS=1 go test ./blocks -run RewardParity -count=1 -timeout 30m`), its figures in the commit body.
- [ ] **Step 5: Full suite and commit** - `AUD5-3F-4 rule library: unmaturing schedule, reward accumulator (scale 2^64), DEX share mint/burn, lazy break predicate; frozen vectors 4-7; parity with today's maturity, payout and break walks`.

---
### Task 5: test hooks and the read side of the API, on the OLD maps; `account`'s own tests and `internal/wiredchain` off the maps (design 15 "Tests"; W4)  [M]

No production line changes behaviour. Later tasks change the hooks' implementation, not the tests.

**Files:**
- Create: `account/testhooks.go` (a non-test file: tests of other packages call it; every name ends in `ForTest`), `account/api_read.go`
- Modify: the 17 test files of `account` that name the maps or mutexes (`grep -lE '\b(Accounts|StakingAccounts|DexAccounts|AccountsRWMutex|StakingRWMutex|DexRWMutex)\b' account/*_test.go`) - EXCEPT the files that test the snapshot code itself, which keep their direct use until Task 23 deletes them with their subject: `determinism_marshal_test.go`, `qwid14_snapshot_decode_test.go`, `qwid15_staking_checkpoint_test.go`, `dexPersistence_test.go`, `snapshotPrune_db_test.go`, `snapshotRetention_test.go`, `stakeLastHeightPersistence_test.go`, `stakingDetailsPrune_test.go`
- Modify: `internal/wiredchain/chain.go` (:158-171, :224 raw map writes and snapshot stores) and `run.go` (:105, :165-168, :268-270) - state built through the hooks and setters; the snapshot stores stay (they are the persistence until Task 23)
- Test: `account/aud5_3f5_testhooks_test.go`

**Interfaces:**
- Consumes: Task 3's structs.
- Produces (`account/testhooks.go`):
  - `func UseMemStoreForTest()` (here: `ResetStateForTest()`; Task 23 makes it bind a memory `KV`), `func ResetStateForTest()` (empties accounts, binds, staking 0..255 with initialised maps, DEX, operator triggers, the pending-policy index; bumps the staking generation).
  - `func SetAccountForTest(a Account)` (key `a.Address`); `func SetStakingEntryForTest(n int, e StakingEntry)` (key `e.Staker`; on the old struct: `Deposits` become positive `StakingDetails` at their heights, `Locks` the five parallel slices, `AccPaid` must be zero until Task 16); `func SetDelegatedForTest(n int, f func(d *Delegated))` (reads the id's `Delegated`, lets the test set `StakeChangedAt`, `Operator`, `PendingOperator`, `PendingSince`, `RandCommit`, `RandCommitHeight`, writes those six back; `Total`/`Stakers`/`Schedule` are derived and a change to them is ignored); `func SetRecoveryBindForTest(key [32]byte, b RecoveryBind)`; `func SetPoolForTest(token [20]byte, p Pool)`; `func SetSharesForTest(token, provider [20]byte, z int64)`; transitional, deleted in Task 20: `func SetDexProviderForTest(token, provider [20]byte, coin, tokens int64)` and `func DexProviderForTest(token, provider [20]byte) (coin, tokens int64)` (today's per-provider balances).
  - `func AllAccountsForTest() []Account` (sorted by address); `func AllStakingEntriesForTest(n int) []StakingEntry` (sorted by staker); `func CheckInvariantsForTest() error` (here: the totals walk is consistent and every entry's five lock slices have one length; Task 26 replaces the body with the offline checker's invariants).
  - `SetDelegatedForTest`, `SetRecoveryBindForTest`, `AllStakingEntriesForTest` and the two DEX-provider hooks are additions to the design's list (Open point 6).
- Produces (`account/api_read.go`, section-15 names, thin wrappers over the maps): `func GetAccount(addr [20]byte, height int64) Account` (the stored account with today's `promoteMatured(height)` applied to the COPY; the default account with `Address = addr` if absent); `func GetStakingEntry(n int, staker [20]byte) StakingEntry` (default if absent; conversion as the hook's inverse, deposits from positive details at heights > 0 within the last 37 heights of the entry's newest detail); `func GetDelegated(n int) Delegated` (`Total` and `Stakers` by a walk of the id's entries, `Schedule` empty until Task 15); `func Totals() SupplyTotals` (the walk of `blocks.GetSupplyInAccounts`/`GetSupplyInStakedAccounts`, moved here; the two `blocks` functions call it); `func GetPool(token [20]byte) Pool` (`TotalShares` 0 until Task 20). Methods on `StakingEntry` with today's logic, each pinned equal to the old method in the test: `LockedRemainder(i int, height int64) int64`, `LockedTotal(height int64) int64`, `OwnStake(height int64) int64`.

- [ ] **Step 1: Write the failing tests** (`aud5_3f5_testhooks_test.go`)
  - `TestHooksRoundTrip`: set an account with every optional group, an entry with two locks and two deposits, a delegated record's six fields, a bind, a pool; read each back through `GetAccount`/`GetStakingEntry`/`GetDelegated`/`GetRecoveryBind`/`GetPool`: equal.
  - `TestStakingEntryMethodsEqualOld`: 200 seeded entries; `LockedRemainder`, `LockedTotal`, `OwnStake` of the new struct equal the old `StakingAccount` methods (`stakeAccount.go:138, :157, :189`) at 5 heights each.
  - `TestGetDelegatedAggregates`: `Total`, `Stakers` equal a hand count; `Totals()` equals the two old supply walks.
  - `TestResetStateForTestEmptiesEverything`.
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./account -run 'HooksRoundTrip|MethodsEqualOld|GetDelegatedAggregates|ResetStateForTest' -count=1` - FAIL (undefined).
- [ ] **Step 3: Implement** the hooks and the read API; convert the listed test files and `internal/wiredchain` (a write of a map entry -> the matching hook; a read -> the read API; a lock/unlock of a mutex around them -> removed).
- [ ] **Step 4: Run** PASS; `go test ./account ./internal/... ./blocks ./services/... -count=1` (wiredchain users).
- [ ] **Step 5: Full suite and commit** - `AUD5-3F-5 test hooks and read API on the maps; account tests and wiredchain stop writing the state maps`.

---

### Task 6: `blocks` tests off the maps (W4)  [L, mechanical]

**Files:**
- Modify: the test files of `blocks` naming `account.Accounts`, `account.StakingAccounts`, `account.DexAccounts` or one of the three mutexes (60 at b6cd4be: `grep -rlE 'account\.(Accounts|StakingAccounts|DexAccounts|AccountsRWMutex|StakingRWMutex|DexRWMutex)\b' --include=*_test.go blocks`)
- Test: `blocks/aud5_3f6_no_map_in_tests_test.go`

**Interfaces:**
- Consumes: Task 5's hooks and read API. Produces: nothing.

- [ ] **Step 1: Write the failing test** `TestBlocksTestsDoNotTouchStateMaps`: a source scan (go/parser) of every `_test.go` of `blocks`: no selector `account.Accounts`, `account.StakingAccounts`, `account.DexAccounts`, `account.AccountsRWMutex`, `account.StakingRWMutex`, `account.DexRWMutex`.
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./blocks -run TestBlocksTestsDoNotTouchStateMaps -count=1` - FAIL listing the 60 files; record the list in the report.
- [ ] **Step 3: Convert**, file by file, with these patterns ONLY (a test whose intent does not survive a pattern is reported, not redesigned): whole-map reset -> `account.ResetStateForTest()`; `AllAccounts[a] = acc` -> `account.SetAccountForTest(acc)`; `AllStakingAccounts[a] = sa` -> `account.SetStakingEntryForTest(n, e)`; assignments of `StakeChangedAt`/`Operator`/`PendingOperator`/`PendingSince`/`RandCommit*` -> `account.SetDelegatedForTest`; `AllDexAccounts[t] = d` -> `SetPoolForTest` + `SetDexProviderForTest`; reads -> `GetAccount`/`GetBalance`/`GetStakingEntry`/`GetDelegated`/`GetPool`/`DexProviderForTest`; mutex lock/unlock pairs around them -> removed. Assertions on `StakingDetails` of REWARDS and on per-provider DEX balances stay on the old getters (`GetStakingAccountByAddressBytes`, `DexProviderForTest`) - they are rewritten with their rules in Tasks 16 and 20; mark each with the comment `// 3F: rewritten in Task 16` / `Task 20`.
- [ ] **Step 4: Run** the scan test PASS; `go test ./blocks -count=1` with the SAME pass/fail set as before the task (compare `go test -json` test names; no test deleted or skipped).
- [ ] **Step 5: Full suite and commit** - `AUD5-3F-6 blocks tests set and read state through the test hooks`.

---

### Task 7: the remaining test packages off the maps; the tree-wide scan (W4)  [M, mechanical]

**Files:**
- Modify: the test files outside `account` and `blocks` naming the maps or mutexes (33 at b6cd4be: `services` 6, `services/nonceService` 7, `services/syncService` 5, `services/transactionServices` 3, `rpc/server` 5, `genesis` 4, `oracles` 1, `core/stateDB` 1, `cmd/genesisTool` 1)
- Test: `account/aud5_3f7_no_map_in_tests_test.go`

**Interfaces:** Consumes Task 5. Produces nothing.

- [ ] **Step 1: Write the failing test** `TestNoTestOutsideAccountTouchesStateMaps`: the Task 6 scan over every `_test.go` of the module outside `account/` (walk from the module root; skip `.claude`, `ethereum`, `vendor`).
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./account -run TestNoTestOutsideAccountTouchesStateMaps -count=1` - FAIL listing 33 files.
- [ ] **Step 3: Convert** with Task 6's patterns. Tests that store or load snapshots (`account.StoreAccounts`, `LoadAccounts`, ... in `services`, `genesis`) keep those CALLS - they are the persistence until Task 23.
- [ ] **Step 4: Run** PASS; `go test ./... -count=1` with the same test-name set as before the task.
- [ ] **Step 5: Commit** - `AUD5-3F-7 no test outside package account names the state maps or their mutexes`.

---

### Task 8: pin today's behaviour (design 2.3, 5.2, 6.6, 8.2, 14, "What is left to the builder"; W5)  [M]

Tests only, written through the hooks, each seen PASSING on the unchanged code. They are the contract of the rule tasks: a later task that must change one of these expectations says so in its text below, otherwise a failing pin is a defect of that task.

**Files:**
- Create: `blocks/aud5_3f8_pins_test.go`, `account/aud5_3f8_pins_test.go`, `genesis/aud5_3f8_pins_test.go`, `rpc/server/aud5_3f8_pins_test.go`

**Interfaces:** Consumes Task 5. Produces nothing.

- [ ] **Step 1: Write the pins**
  - `TestSenderFundedInSameBlockRefused` (blocks; Review Focus 4): a block whose tx1 funds a fresh address X and whose tx2 is sent by X: `CheckBlockTransfers` returns an error containing `no account found`; the same for tx2 = a contract call and a DEX order; pool admission of tx2 against the tip answers `refusedUnpayable`.
  - `TestZeroBalanceAccountCanUnstakeToday` (blocks): a staker whose native balance is 0 and whose account entry exists unstakes and withdraws rewards in one block (the release pays the fee): block valid. (Task 11 keeps it valid when the zero account has no record.)
  - `TestFullExitKeepsPacing` (blocks; Review Focus 8): in block h a staker unstakes its whole stake in n and withdraws all its rewards; a stake into n by it at h+1 and at h+35 is refused by `account.StakeChangeRefusal` (`staking must be delayed`), at h+36 accepted.
  - `TestGenesisStakeMaturityUnchanged` (genesis; Review Focus 3): genesis from `genesis/testdata/genesis-3e.json` with a throwaway operator; for every staking id n and p = 0..40: `account.MaturedStakeInDelegatedAccount(n, p, 36)` equals the id's total; `blocks.ProducerStakeMatured(n, 1)` is true for the validator ids.
  - `TestGenesisStateFieldsPinned` (genesis): per genesis staking entry `Stake`, `Operational`, `OperationalSince == genesis.Timestamp`, `LastStakeHeight == 0`, its locks (today one lock record per entry, amount 0 without a lock - recorded here as "no lock" when the amount is 0); per id `StakeChangedAt == genesis.Timestamp`, the operator, nothing pending; the producing id's staking rewards after genesis equal `account.GetReward(common.InitSupply)` split by today's rule (genesis PAYS the block-0 reward, `genesis/genesis.go:1070-1071`); `Totals()` + `BlockFee(0)` == the genesis block's supply; the policy of a genesis transaction's recipient is in force at 0.
  - `TestFeesNotPaidToProducerToday` (blocks; Review Focus 1): a block with total fee F: the sum of all staking rewards grows by exactly `settlement.Minted`, `BlockFee` by F, balances fall by F plus the transferred amounts.
  - `TestRewardSplitPinned` (blocks): stakers 3 and 4 base units (the operator is the first), 7 blocks of 100 minted at 20%: today the stakers' pro-rata parts are 238 and 315 and the operator's cut plus remainders 147 (total 700).
  - `TestDexStateRefusalIsPaidSkipToday` (blocks; Review Focus 5): one case per state refusal of `GenerateOptDataDEX` (`blocks/evaluate.go:205-336`) and of the DEX branch of `EvaluateSCForBlock` (:414-565) - token not registered; pool cannot price the order (`dexOrderAmounts` error: empty side, whole-pool buy, result beyond int64); coin limit broken; `not enough coins in account`; `not enough coins in account beside the sender's other transactions of the block`; `not enough tokens in account`; pool reserve overdraw; provider balance too small (operation 5); a failed and an empty `balanceOf` view; a failed token transfer (`EvaluateSCDex` error); a NEGATIVE side on operation 2 and a zero token amount on 3/4/5 (`evaluate.go:221`: TODAY a skip; Task 20 turns them into a `Verify` refusal). Pinned separately as `TestDexAddWithZeroSideAllowedToday`: operation 2 with ONE side 0 is executed today (Task 20 refuses it in `Verify`) - each: the block applies, the fee is paid, no pool or provider record and no balance but the fee changes. A case that is NOT a paid skip today: STOP, report NEEDS_CONTEXT with the case and file:line.
  - `TestDexAccountBalanceVsPools` (blocks): after a seeded run of adds, trades and withdrawals, record whether the DEX account's native balance EQUALS the sum of `CoinPool` or only bounds it; the result goes into the report (Task 26 needs it).
  - Boundaries (account): `TestCommitMaturityBoundaryPinned` (a pair set at t is effective at t + 60,480, not at t + 60,479; a break at t + 60,479 voids it, at t + 60,480 not); `TestPolicyPromotionBoundaryPinned` (in force after block t + 60,479; voided by a break in that block; a policy set in the break block is voided); `TestBindExpiryBoundaryPinned` (kept by `PruneRecoveryBinds(b.Height + 120,960)`, removed at + 120,961); `TestStakeChangedAtAndOperationalSincePinned` (which of stake, unstake, third-party lock, lock void, reward, withdrawal move `StakeChangedAt` to the block time, set or clear `OperationalSince` and the flag, move `LastStakeHeight`); `TestLockScheduleAndMinimumsPinned` (`LockScheduleRefusal`, `blocks.MinOwnStake`, `common.MinStakingUser` at their boundaries).
  - `TestAbsentVersusZeroToday` (blocks): the rows of the design's 2.3 table that claim "no verdict change": `HeldPoolOf(tx, acc, false)` is not held; `OpensAccount` of an absent account; an unstake and a reward withdrawal of a missing entry are refused; a transfer of 0 to a fresh address is valid.
  - `TestVALSReplyPinned` (rpc/server): the JSON of `VALS` for a seeded staking state, field for field (`totalStaked`, per id `id`, `delegatedAddress`, `operatorAddress`, `totalStaked`, `stakerCount`, `isOperational`, `pendingOperatorAddress`, `pendingOperatorFrom`).
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./blocks ./account ./genesis ./rpc/server -run 'SenderFundedInSameBlock|ZeroBalanceAccountCanUnstakeToday|FullExitKeepsPacing|GenesisStakeMaturity|GenesisStateFieldsPinned|FeesNotPaidToProducerToday|RewardSplitPinned|PaidSkipToday|BalanceVsPools|BoundaryPinned|SincePinned|MinimumsPinned|AbsentVersusZeroToday|VALSReplyPinned' -count=1` - PASS on the unchanged code. A pin that cannot be made to pass because today's behaviour differs from the design's "as today" is reported with file:line and NOT bent.
- [ ] **Step 3: Full suite and commit** - `AUD5-3F-8 pins of today's behaviour: sender existence, pacing after a full exit, genesis stake maturity and fields, fees outside rewards, DEX state refusals as paid skips, maturity/expiry boundaries, VALS`.

---

### Task 9: the section-15 API on the old maps; `blocks` call sites (design 15, 2.3 sender rule as a function; W5)  [L]

Behaviour-preserving: state roots, replies and every existing test unchanged.

**Files:**
- Create: `account/api_accounts.go`, `account/api_staking.go`
- Modify: `account/stakeAccount.go`, `account/accountsStates.go`, `account/baseAccount.go`, `account/operator.go` (the old exported functions become unexported bodies behind the new names; `ModifyAccountToEscrow`/`ModifyAccountToMultiSign` `baseAccount.go:86-130` are deleted if `grep` confirms no production caller - recon J.6)
- Modify (`blocks`, 186 `account.` references; the families): `blockAccountState.go` (`AddBalance` :9 becomes a call of `account.AddBalance`; the supply walks call `account.Totals()`), `processTransaction.go` (the 15 `GetAccountByAddressBytes` reads :59, :91, :129, :171, :455, :511, :568, :585, :670, :689, :803, :1121, :1194, :1296, :1428; `SetAccountByAddressBytes` :949, :966; the staking calls :1030-1120), `processBlock.go` (:1060 running balance, :1103-1111 the sender check, `producerOperatorRefusal` :180, `distributeReward` :1771), `recovery.go` (:40, :66, :109 and the 5 `AddTransactionsSender`), `evaluate.go` (:259 sender read, :264 the DEX pseudo-account, :435-439) - evaluate.go is under `TestEVMSourcesPinned`: re-pin, commit body "EVM behaviour unchanged"
- Test: `account/aud5_3f9_api_test.go`, `blocks/aud5_3f9_sender_rule_test.go`

**Interfaces:**
- Consumes: Task 5's read API; Task 8's pins (must stay green untouched).
- Produces (`account`; names of design section 15; the staking setters keep a block-time parameter the design's listing omits, because `StakeChangedAt` and `OperationalSince` are block timestamps today, `stakeAccount.go:262-303` - Open point 1; unstake and withdrawal amounts keep today's NEGATIVE sign - Open point 2):
  - `func AccountStored(addr [20]byte) bool` (here: the map has the key); `func SenderKnown(sender [20]byte, unstakeOrWithdrawFrom int) bool` (here: `AccountStored(sender)` only - today's rule; the staking clause is added in Task 11, where accounts start to be deleted; the parameter is already passed by every caller: n for an unstake (negative amount, recipient id 1..255) or a reward withdrawal (recipient id 256..511 -> n = id - 256), else 0).
  - `func SetBalance(addr [20]byte, v int64)` (exists, `accountsStates.go:70`); `func AddBalance(addr [20]byte, delta int64) error` (today's `blocks.AddBalance` body, :9-36); `func UpdateAccount(addr [20]byte, height int64, f func(*Account) error) error`; the kept names `SetAccountCommitments`, `OpenAccountCommitments`, `ConsumeAccountRecoveryCommit`, `SetPendingPolicy`, `CancelPendingPolicy`, `PromoteDuePolicies(height int64) int` unchanged; `func HistoryCounters(addr [20]byte) (sent, received, stakeEvents int64)` (from `SentCount`/`ReceivedCount`; 0 events).
  - `func Stake(staker [20]byte, n int, amount, height, blockTime int64, operational bool) error`; `func StakeLocked(staker [20]byte, n int, amount, locked, release, height, blockTime int64, operational bool, slots uint8) error` (the owner's own lock; in today's code and not in the design's listing - kept); `func StakeLockedFor(staker, sender [20]byte, n int, amount, locked, release, height, blockTime int64, slots uint8) error`; `func Unstake(staker [20]byte, n int, amount, height, blockTime int64) error` (amount < 0); `func WithdrawReward(staker [20]byte, n int, amount, height int64) error` (amount < 0); `func VoidLocks(slots uint8, height, blockTime int64) (touched []int, err error)` (today's results kept; the design lists it without them); `func StakeChangeRefusal(staker [20]byte, n int, amount, height int64) error`; `func ScanStakers(n int, after [20]byte, limit int) []StakingEntry`; `func StakingOf(staker [20]byte) []StakingPosition` with `type StakingPosition struct{ ID int; Entry StakingEntry; Accrued, Locked int64 }` (Accrued 0 until Task 16).
  - Removed from the exported surface (callers moved): `GetAccountByAddressBytes`, `SetAccountByAddressBytes`, `GetStakingAccountByAddressBytes`, `GetStakedInDelegatedAccount`, `StakedInDelegatedAccount` (-> `GetDelegated(n).Total`), `Reward` (kept unexported for `distributeReward` until Task 16 through `func RewardStakerTransitional(...)` in `api_staking.go`).
  - The `ok` of `GetAccountByAddressBytes`: every one of the sites above becomes a read of the value through `GetAccount(addr, h)` EXCEPT the sender check (`processBlock.go:1103`), which calls `SenderKnown`. The implementer records each site in the report as `file:line - row of the design's 2.3 table`; a site fitting no row is NEEDS_CONTEXT, unchanged.

- [ ] **Step 1: Write the failing tests**
  - `TestAPIWrappersEqualOldFunctions` (account): a seeded sequence of 500 operations applied twice, once through the old function bodies (reference copies in the test) and once through the new names: `AllAccountsForTest()`, `AllStakingEntriesForTest(n)`, `GetDelegated(n)` equal after every step, errors equal.
  - `TestSenderKnownIsTodaysRule` (blocks): `SenderKnown(x, 0)` equals the map's `ok` for 100 addresses; the block check, `admitToPool` (`services/transactionServices/onmessage.go:881` - converted in Task 10; here only the block check) and Task 8's `TestSenderFundedInSameBlockRefused` unchanged.
  - `TestStateRootUnchangedByAPI` (blocks): the state root of a seeded wiredchain run of 30 blocks equals the root recorded before this task (the test stores the expected hex, generated on the parent commit and quoted in the commit body).
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./account ./blocks -run 'APIWrappersEqualOld|SenderKnownIsTodaysRule|StateRootUnchangedByAPI' -count=1` - FAIL (undefined).
- [ ] **Step 3: Implement**; convert the `blocks` call sites; re-pin the EVM sources.
- [ ] **Step 4: Run** PASS; `go test ./account ./blocks ./genesis -count=1`; Task 8's pins.
- [ ] **Step 5: Full suite and commit** - `AUD5-3F-9 account store API on the maps (section 15 names, SenderKnown); blocks reads and writes state only through it`.

---

### Task 10: the remaining production call sites; maps and mutexes unexported (W5)  [L]

**Files:**
- Create: `account/root_transitional.go`
- Modify: `blocks/stateRoot.go` (`writeNativeSections` :82-205 reads `account.RootAccounts()`, `RootRecoveryBinds()`, `RootStaking()`, `RootDex()` instead of the maps; same bytes), `rpc/server/server.go` (15 map/mutex uses: `handleADEX` :778, `handleDETS` :880, `handleACCT` :954, `handleSTAK` :975, `handleACCS` :1004, `handlePUBA` :1437 (:1521-1534), `handleRBND` :1551, `handleVALS` :1573), `services/transactionServices/onmessage.go` :881 (`account.SenderKnown`), `transactionsDefinition/recovery.go` (:82, :133, :314, :575, :595), `transactionsDefinition/transaction.go` :1110, `transactionsDefinition/holdFee.go` (`HeldPoolOf` :36 and `RequiredHoldFee` :85 lose the `exists` argument: judged on the policy fields of the value), `genesis/genesis.go` (:425, :497-500, :529-546, :825: state through the setters - below), `cmd/mining/main.go` (:119-152 fresh-database stores, map writes :127, :136, :145), `cmd/checkSupply/main.go`, `cmd/scanChain/main.go` :194, `core/stateDB/methods.go` and `journal.go` (already on `SetBalance`/`GetBalance`: verify), `voting/votingEncryptionSchemes.go`, `oracles/oraclesDefinition.go` :188, `services/nonceService/onmessage.go` :556, `blocks/encryptionVote.go`
- Modify: `account/accountsStates.go` :20-21, `accountsStakingStates.go` :35, `accountsDexStates.go` :17-18, `helper.go` :20 - `Accounts`, `StakingAccounts`, `DexAccounts`, `AccountsRWMutex`, `StakingRWMutex`, `DexRWMutex` become unexported; `genesis/aud5_3e11_protocol_coverage_test.go` :88 loses their exclusion line
- Test: `account/aud5_3f10_scan_test.go`, `genesis/aud5_3f10_genesis_setters_test.go`

**Interfaces:**
- Consumes: Task 9.
- Produces:
  - `account/root_transitional.go` (deleted in Task 23): `func RootAccounts() []Account`, `func RootRecoveryBinds() (keys [][32]byte, binds []RecoveryBind)`, `func RootStaking() []RootStakingID` (per id with at least one entry: the fields `writeNativeSections` hashes today, entries sorted by address as old `StakingAccount` values), `func RootDex() []RootDexPool` - sorted copies taken under the (now unexported) locks.
  - Genesis through setters (design 14; Open point 3): `func SetGenesisStake(staker [20]byte, n int, amount, locked, release, blockTime int64, operational bool) error` in `account/api_staking.go` - the staking allocation of genesis: stake `amount` at height 0, flag and `OperationalSince = blockTime` exactly as `genesisStakingAccount` (`genesis/genesis.go:402`) sets them today, a lock (payer = the staker, mask 0, init block 0) only when `locked > 0`, `StakeChangedAt = blockTime`, `LastStakeHeight = 0`, and (from Task 15 on) NO deposit and NO schedule item. `genesis.CreateBlockFromGenesis` calls `account.SetBalance` for the operator's allocation, `SetGenesisStake` per staking entry in config order, then `initGenesisOperators` as today. The block-0 reward stays paid through `ProcessBlockTransfers` (`genesis.go:1071`) as today (Open point 4).
  - `func OperatorOf(n int, height int64) ([20]byte, bool)` and `func PendingOperatorOf(n int) (pending [20]byte, effective int64, ok bool)` replace `OperatorOfLocked`/`PendingOperatorOfLocked` (callers `cmd/mining/main.go`, `rpc/server/server.go`).

- [ ] **Step 1: Write the failing tests**
  - `TestNoStateMapOrMutexOutsideAccount` (account): go/parser scan of every non-test `.go` file outside `account/`: none names `account.Accounts`, `StakingAccounts`, `DexAccounts` or the three mutexes (they no longer compile - the scan guards a re-export).
  - `TestNoRawAccountReadOutsideAccount` (account; Review Focus 7, first form): outside `account/` no call of `GetAccountByAddressBytes`, `GetStakingAccountByAddressBytes` or `Account.Unmarshal` on anything but an RPC reply (the reply decoders move in Task 14; until then the allowed files are listed in the test: the front ends and wallet-side consumers of design 7.1).
  - `TestGenesisThroughSetters` (genesis): Task 8's `TestGenesisStakeMaturityUnchanged` and `TestGenesisStateFieldsPinned` still pass, and the state root after genesis (`SC`+0) equals the new fixture root recorded with no zero-amount lock. The owner selected this change in Task 10. For the seeded fixture the legacy root is 7ddaed59e85025d5690412d59328920ce84d3225f7ba2c27789d47ac235db6f0 and the new root is e78692e316b2d16e0e74546db56ec0f34fa6c70dfa789e995d3118712dd4b3c5.
  - `TestHeldPoolOfWithoutExists` (transactionsDefinition): for 50 seeded (tx, account) pairs `HeldPoolOf(tx, acc)` equals the old `HeldPoolOf(tx, acc, true)`, and the default account gives the old `exists=false` answer except for an approval, classified as multisig by owner decision.
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./account ./genesis ./transactionsDefinition -run 'NoStateMapOrMutex|NoRawAccountRead|GenesisThroughSetters|HeldPoolOfWithoutExists' -count=1` - FAIL.
- [ ] **Step 3: Implement.** The fresh-database branch of `cmd/mining` keeps storing the empty snapshots through `account.StoreAccounts(0)` etc. (deleted in Task 23).
- [ ] **Step 4: Run** PASS; `go build ./... && go vet ./account ./blocks ./rpc/... ./services/... ./genesis ./cmd/...`; Task 8's pins; Task 9's `TestStateRootUnchangedByAPI`.
- [ ] **Step 5: Full suite and commit** - `AUD5-3F-10 every production reader and writer of native state goes through the account API; the maps and their mutexes are unexported; genesis writes through setters`.

---

### Task 11: ACCOUNTS family I - records 0x01, 0x02, 0x07, 0x40 on a map: existence and deletion, the write rule, counters out of the record, `totals.balances`, policy-due and bind-expiry indexes, the sender rule's staking clause (design 2.3, 2.4, 7.2-7.4, 9, transitional rules; W6)  [L]

From here the state root differs from the parent commit's (intermediate commits are not runnable networks).

**Files:**
- Create: `account/snapshot_transitional.go`, `account/family_accounts.go`
- Modify: `account/api_accounts.go`, `account/accountsStates.go` (the accounts map holds record values per the transitional rules; `Marshal`/`Unmarshal` :87-176 become the record dump), `account/baseAccount.go`, `account/recovery.go` (`AddRecoveryBind` :189, `DeleteRecoveryBind` :209, `PruneRecoveryBinds` :216), `account/policy.go` (`PromoteDuePolicies` :146 scans the index; the pending-policy set :207-250 becomes the 0x80 index), `account/txHistory.go` (:67, :81 counters from 0x40; `migrateTxHistoryLocked` :132 deleted), `account/root_transitional.go` (`RootAccounts`/`RootRecoveryBinds` replaced by the transitional section), `account/snapshotLoadable.go`
- Modify: `blocks/stateRoot.go` (the `accounts` and `recovery-binds` sections :82-121 become ONE section `bytes("native-accounts") || u64(count) || count x (type || key || V(type, value))` over the committed records 0x01, 0x02, 0x07 in (type, key) order), `blocks/blockAccountState.go` and `processBlock.go` :1596-1617 (the supply check reads `account.Totals().Balances` + the old staking walk), `blocks/processBlock.go` :1103, `services/transactionServices/onmessage.go` :881, `blocks/processTransaction.go` `FilterUnbuildableTransactions` :211 (the three sender-rule sites), `blocks/processTransaction.go` :949, :966 and `blocks/evaluate.go` :264 (`SetAccountByAddressBytes` as a creator becomes a read; evaluate.go: re-pin `TestEVMSourcesPinned`, commit body "EVM behaviour unchanged; the DEX pseudo-account is no longer created empty")
- Test: `account/aud5_3f11_existence_test.go`, `account/aud5_3f11_write_rule_test.go`, `blocks/aud5_3f11_sender_rule_test.go`, `blocks/aud5_3f11_parity_test.go`
- Existing tests that change: Task 9's `TestStateRootUnchangedByAPI` and Task 10's root-hex assertion in `TestGenesisThroughSetters` are deleted (the root changes here by design; the field pins stay); those asserting that a zero-balance account exists after a transfer of 0, a reverted EVM transfer or a policy recipient; `SentCount`/`ReceivedCount` on the account (now `HistoryCounters`); `account/txHistory_test.go`, `txHistoryTransport_test.go`.

**Interfaces:**
- Consumes: Tasks 3, 4, 9, 10. The lazy break rule is NOT here (Task 12): `VoidPendingRecoveryCommits` and `VoidPendingPolicies` still walk eagerly.
- Produces:
  - TRANSITIONAL RULES, accounts family (design "Work packages"): the family map is `map[byte]map[string][]byte` - type -> key -> RECORD VALUE (Task 3 codecs), holding types 0x01, 0x02, 0x07, 0x40 (and 0x08 from Task 12); `account/snapshot_transitional.go`: `func encodeFamilySnapshot(m ...) []byte` = `count u32 || count x (type u8 || u16 len || key || u32 len || value)` sorted by (type, key), stored under the EXISTING `AC`+height key by `StoreAccounts`, loaded by `LoadAccounts`, pruned and checked by the existing snapshot code (`CheckSnapshotsLoadable`, `SnapshotSupply`); derived indexes 0x80/0x81 are in-memory sorted sets rebuilt when the map is loaded; counters 0x40 are in the dump and NOT in the root section.
  - Existence: a setter whose result is the default value deletes the key; `GetAccount` of an absent key returns the default account. A transfer of 0 to a fresh address, a zero-balance DEX pseudo-account, a policy recipient with no content write nothing.
  - `SenderKnown(sender, n)`: `AccountStored(sender)`, or `n` in 1..255 and the staking entry (n, sender) is not default (`GetStakingEntry(n, sender)` on the still-old staking map: an entry with stake, rewards, a lock or a `LastStakeHeight`).
  - `SetBalance`/`AddBalance` rewrite the balance field of the STORED record and nothing else, delete the key only at balance 0 with mask 0, and move `totals.balances` by the difference with `common.AddInt64Checked`; `Totals().Balances` is the committed record 0x07 (fields `Staked`, `Rewards` stay 0 in the record until Task 16; `Totals()` fills them from the old walk).
  - `UpdateAccount(addr, height, f)`: read, f edits, write only if the encoded result differs (2.4 (i)); maintains index 0x80 (`KeyPolicyDue(PolicyPendingHeight, addr)` iff the stored account has a pending policy).
  - Binds: `AddRecoveryBind` writes 0x02 and `KeyBindExpiry(b.Height, key)`; `PruneRecoveryBinds(h)` scans the index for heights with `h > height + common.RecoveryBindExpiryBlocks`.
  - Counters: `AddTransactionsSender/Recipient` write record 0x40; `HistoryCounters` reads it; the `HS`/`HR` index writes are unchanged.
  - Test-build assertion (build tag `qwid_assert`, also on in `TestMain` of `blocks` through `account.EnableAssertsForTest()`): at every supply check `Totals().Balances` equals the walk over the family map.

- [ ] **Step 1: Write the failing tests**
  - `TestDefaultAccountHasNoRecord`: balance to 0 with no group -> `AccountStored` false, not in `AllAccountsForTest()`; zero balance WITH a commitment or policy -> stored; `GetAccount` of an unknown address is the default with the address set.
  - `TestTransferOfZeroWritesNothing`, `TestPolicyRecipientAndDexAccountNotCreated` (blocks).
  - `TestNoOpSettersWriteNothing` (Review Focus 2; accounts part): `SetBalance` to the same value, `AddBalance(a, 0)`, an `UpdateAccount` whose f changes nothing, `PromoteDuePolicies` with nothing due, `PruneRecoveryBinds` with nothing expired: the family snapshot bytes and the root section are identical before and after (a write counter hook `account.WritesForTest()` does not move).
  - `TestBalanceSetterPreservesOtherBytes`: an account with every group; `SetBalance(a, x)` then `SetBalance(a, prev)` restores the exact prior record bytes; from absent: `SetBalance(a, 5)`, `SetBalance(a, 0)` restores absence.
  - `TestTotalsBalancesFollowSetters`: 2,000 seeded operations; `Totals().Balances` equals the recount after each; an overflow is an error.
  - `TestPolicyDueIndexMatchesAccounts`, `TestBindExpiryIndexMatchesBinds`: after seeded sequences the index equals the set recomputed from the records; `PruneRecoveryBinds` keeps Task 8's boundary.
  - `TestCountersSurviveSnapshotAndRewind` (services): counters equal after `StoreAccounts`/`LoadAccounts` and after a rewind of 3 blocks; they are absent from the root section (changing one leaves the root unchanged).
  - `TestZeroBalanceStakerCanUnstakeAndWithdraw` (Review Focus 4): the staker of Task 8's `TestZeroBalanceAccountCanUnstakeToday`, now WITHOUT an account record: block valid; the same sender's plain transfer in that block is refused.
  - `TestSenderRuleAgreesAcrossCheckAdmissionFilter`: 12 cases (stored account; absent; absent with entry + unstake; absent with entry + withdrawal from its id; absent with entry + withdrawal from ANOTHER id; absent with entry + transfer; funded in the same block; ...): the block check, `admitToPool` and `FilterUnbuildableTransactions` give the same verdict.
  - `TestRandomValidBlocksApply` (Review Focus 11; `blocks/aud5_3f11_parity_test.go`): 300 seeded random blocks (transfers incl. amount 0 and to fresh addresses, stakes, unstakes, withdrawals, policy set/cancel, commitment changes, binds, senders whose balance reaches 0 after the fee): every block `CheckBlockTransfers` accepts is applied without error.
  - Task 8's pins stay green EXCEPT the "transfer of 0 creates an account" clause of `TestAbsentVersusZeroToday`, which this task changes to "writes nothing" (say so in the commit).
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./account ./blocks ./services -run 'DefaultAccountHasNoRecord|TransferOfZero|NotCreated|NoOpSetters|BalanceSetterPreserves|TotalsBalances|IndexMatches|CountersSurvive|ZeroBalanceStaker|SenderRuleAgrees|RandomValidBlocksApply' -count=1` - FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** PASS; the reset, rewind and start-up suites untouched and green: `go test ./services/... -run 'Rewind|Reset|Startup|Crash|KeptSuffix' -count=1`.
- [ ] **Step 5: Full suite and commit** - `AUD5-3F-11 accounts as records: default accounts have no record, balance setters touch only the balance, history counters and totals.balances as records, policy and bind indexes, sender rule with the staking-entry clause`.

---

### Task 12: ACCOUNTS family II - scheme breaks without a walk: record 0x08, normalisation on read, every reader (design 7.1, 7.2, N2; W6)  [L]

**Files:**
- Modify: `account/breaks.go` (storage of 0x08), `account/api_accounts.go` (`GetAccount` normalises; the unexported `storedAccount` is the raw read), `account/recovery.go` (`VoidPendingRecoveryCommits` :147 deleted; `EffectiveRecoveryCommit`, `EffectiveSpareCommit`, `HasCommitments`, `promoteMatured` operate on normalised values), `account/policy.go` (`VoidPendingPolicies` :181 deleted; `PromoteDuePolicies` cleans due keys whose policy a break voided)
- Modify: `blocks/recovery.go` - `applyRecoveryMaintenance` :178 and `applyPolicyMaintenance` :234 and `endOfBlockMaintenance` (`blocks/processBlock.go:1284`) re-ordered to design 2.5 step 6: (a) `account.RecordSchemeBreak(h)` when `brokenSlots != 0`, (b) `PromoteDuePolicies(h)` (on EVERY block - in a break block the rule itself promotes none), (c) `PruneRecoveryBinds(h)`, (d) on a break the registry break record, `voidHeldCommitmentRegistrations`, `VoidLocks`, `RestartPendingOperatorChanges`, (e) the operator step; the N2 operations (`settleCommitment` :169, the opening, `ConsumeAccountRecoveryCommit`, policy set and cancel) go through `UpdateAccount`
- Modify the readers of design 7.1 (node side): `blocks/recovery.go` :40, :66, :109; `blocks/processTransaction.go` (the 15 reads); `transactionsDefinition/recovery.go` :82, :133, :314, :575, :595; `transactionsDefinition/transaction.go` :1110; `transactionsDefinition/holdFee.go`; `rpc/server/server.go` PUBA :1521-1534 (reads `RecoveryPendingCommit`/`SparePendingCommit` from `GetAccount(addr, tip+1)`), ACCT/DETS marshal from the normalised value
- Test: `account/aud5_3f12_lazy_break_test.go`, `blocks/aud5_3f12_break_block_test.go`, `account/aud5_3f12_raw_read_scan_test.go`

**Interfaces:**
- Consumes: `VoidedByBreak`, `NormaliseAccount` (Task 4); Task 11.
- Produces: `func RecordSchemeBreak(height int64)` (appends to record 0x08, ascending and distinct; a repeated height writes nothing); `func SchemeBreaks() []int64`; `GetAccount(addr, height)` = `NormaliseAccount(storedAccount(addr), SchemeBreaks(), height)`; `UpdateAccount` reads NORMALISED, so a commitment or policy operation on an account whose stored bytes hold a voided group rewrites it without the group (N2); `SetBalance`/`AddBalance` keep the voided group byte for byte. `PromoteDuePolicies(h)`: scan index 0x80 up to `KeyPolicyDue(h - M + 1, ...)` inclusive; per key read the normalised account: a pending policy still present with that height -> into force; absent because voided -> the stored account rewritten without the group and the key deleted; otherwise a stale key (logged as a defect, deleted).

- [ ] **Step 1: Write the failing tests**
  - `TestLazyBreakVoidEqualsEagerWalk` (Review Focus 7; integration level): Task 4's oracle test re-run against the real setters, `RecordSchemeBreak` and `GetAccount`, with random commitment and policy operations and balance changes between the breaks: at every height every account's effective commitments, pending fields and policy in force equal the eager oracle's.
  - `TestVoidedGroupStaysInBytesUntilN2`: after a break the stored record bytes still hold the voided pair; a balance change keeps them; a commitment change removes them; a voided pending POLICY leaves at the end of block t + M - 1 through `PromoteDuePolicies` and is not promoted.
  - `TestNormalisedAccountBytesAfterWrite`: two stores, one where the voided account receives a commitment operation, one where it does not: readers agree; the bytes differ exactly by the voided group.
  - `TestBreakBlockPromotesNoPolicy` (blocks): a policy due in the break block and one set in the break block are both absent afterwards; Task 8's `TestPolicyPromotionBoundaryPinned` and `TestCommitMaturityBoundaryPinned` pass unchanged.
  - `TestEndOfBlockOrder` (blocks): a recording stub around the six steps shows the order (a)-(e) of design 2.5 on a break block and (b), (c), (e) on a normal block.
  - `TestNoRawAccountReadOutsideAccount` (final node-side form): `storedAccount` and `DecodeAccount` are referenced only in `account/` non-test files and by the reply decoder files listed for Task 14.
  - `TestPUBANormalised` (rpc/server): PUBA of an account with a voided pending pair reports no pending commitment.
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./account ./blocks ./rpc/server -run 'LazyBreakVoid|VoidedGroupStays|NormalisedAccountBytes|BreakBlockPromotesNoPolicy|EndOfBlockOrder|NoRawAccountRead|PUBANormalised' -count=1` - FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** PASS; `TestRandomValidBlocksApply` with breaks added to its generator; the 2B/2C break suites (`go test ./blocks ./account -run 'Break|Void|Policy|Commit' -count=1`).
- [ ] **Step 5: Full suite and commit** - `AUD5-3F-12 scheme breaks as a committed list: pending commitments and policies voided on read, removed from the stored bytes only by a commitment or policy operation or at the policy's due block; end-of-block order of design 2.5`.

---

### Task 13: ACCOUNTS family III - the balance bridge and the view mode (design 13, D10, P5; W6)  [M]

**Files:**
- Modify: `core/stateDB/methods.go` - `AddBalance` :354, `SubBalance` :372, `GetBalance` :394 (view mode); `core/stateDB/journal.go` :62-70 (the revert replays `SetBalance(addr, prev)`: unchanged, verified by test); `blocks/implicitView.go` `implicitView` :25 and `blocks/evaluate.go` `GetViewFunctionReturnsRPC` :941 (enter and leave the view mode) - evaluate.go: re-pin `TestEVMSourcesPinned`, commit body states "EVM behaviour unchanged for transactions; a view's balance changes no longer reach the native state"
- Test: `core/stateDB/aud5_3f13_view_mode_test.go`, `blocks/aud5_3f13_view_race_test.go`, `blocks/aud5_3f13_revert_test.go`

**Interfaces:**
- Consumes: Task 11's `SetBalance` semantics.
- Produces: `func (sa *StateAccount) BeginView()` / `EndView()` - while a view is open, `AddBalance`/`SubBalance` write a map private to the run, `GetBalance` reads it over `account.GetBalance`, nothing is journalled to the native state, and `EndView` drops the map. Nested or unbalanced calls panic (a caller bug). Both view entry points use `defer EndView()`.

- [ ] **Step 1: Write the failing tests**
  - `TestViewBalanceIsolatedFromBlockApplication` (Review Focus 10): FIRST on the unchanged code, under `-race` and with a deterministic interleaving hook: an RPC view that moves value from A (sets A 100 -> 150 transiently), a block's native credit of 10 to A in between, the view's revert: today A ends at 100 (the credit lost) or the race detector fires - record which, quote it in the report. THEN the same test must end with A = 110 and no race.
  - `TestViewWritesNoNativeRecord`: after an RPC view and an implicit view that each move value, `account.WritesForTest()` did not move and the family snapshot bytes are unchanged; inside the view `GetBalance` shows the moved value.
  - `TestRevertedTransferLeavesNoRecord`: a transaction whose call transfers to a fresh address and reverts: the address has no record, the root section and totals are unchanged; a successful one creates it.
  - `TestRevertRestoresExactBytes`: an account with a voided pending group (Task 12) receives value in a call that reverts: record bytes identical before and after.
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test -race ./core/stateDB ./blocks -run 'ViewBalanceIsolated|ViewWritesNoNativeRecord|RevertedTransferLeaves|RevertRestoresExactBytes' -count=1` - FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** PASS under `-race`; the engine GATE; the view suites (`go test ./blocks ./rpc/server -run 'View|GTBL|Implicit' -count=1`).
- [ ] **Step 5: Full suite and commit** - `AUD5-3F-13 EVM views never write native balances (private balance map per view); a reverted transfer leaves no account record`.

---

### Task 14: ACCOUNTS family IV - ACCT, DETS and PUBA replies, their decoder, every consumer (design 16, 7.1 wallet side; W6)  [M]

**Files:**
- Create: `account/replies.go`
- Modify: `rpc/server/server.go` `handleACCT` :954, `handleDETS` :880 (the 20-byte branch), `handlePUBA` :1437; consumers: `transactionsDefinition/holdFee.go` :150-169 (`ApplyHoldFeeFromAccount`, `ApplyHoldFeeFromAccountAndKeys`), `keyactions/keyactions.go`, `keyactions/governance.go`, `recoveryplan/plan.go`, `wallet/dualKey.go`, `wallet/recovery.go`, `cmd/saleBot/config.go`, `cmd/saleBot/qwid/qwid.go`, `cmd/webui/handlers/policy_handlers.go`, `cmd/webui/handlers/handlers.go`, `cmd/webui/main.go`, `cmd/gui/qtwidgets/keytx.go`, `account.go`, `escrow.go`, `txdetails.go`, `cmd/website/handlers/account_fetch.go`, `payer_check.go`, `transaction_handlers.go`, `cmd/explorer/handlers/account_handlers.go`, `search_handlers.go`
- Modify: `account/baseAccount.go` - `Account.Marshal` :162 / `Unmarshal` :204 deleted (a consumer not moved does not compile)
- Test: `account/aud5_3f14_replies_test.go`, `rpc/server/aud5_3f14_replies_test.go`

**Interfaces:**
- Produces (`account/replies.go`): `func EncodeAccountReply(addr [20]byte, a Account, sent, received int64) []byte` = `addr(20) || u32 len || account record of 2.2 || sent i64 || received i64` (little-endian; the record of an unknown address is the 9-byte default record `mask 0 || balance 0` - the ONE place an encoded default exists); `func DecodeAccountReply(b []byte) (addr [20]byte, a Account, sent, received int64, err error)` (strict: the whole reply consumed). `DETS` keeps its type tag and location framing around this body. Transaction-history slices that `WithTxHistory` (`account/txHistory.go:111`) appended to the old marshal travel as before, after the body (the implementer keeps the existing framing of that part and states it in the report).
- The server builds both replies from `GetAccount(addr, tip+1)` (normalised). A reply that does not decode is an error shown to the user, never a zero account.

- [ ] **Step 1: Write the failing tests**
  - `TestAccountReplyRoundTrip`: seeded accounts incl. the default; strict decode refuses a truncated and an over-long reply.
  - `TestRepliesAreNormalised` (Review Focus 7): ACCT, DETS and PUBA of an account with a voided pending pair and a voided pending policy equal those of the same account without them.
  - `TestUnknownAddressIsZeroAccount`: ACCT of an unknown address decodes to the default account, counters 0.
  - `TestHoldFeeFromNewReply`: `ApplyHoldFeeFromAccount` on the new reply gives today's fee for an escrow, a multisig, a plain and a pending-policy account; a garbled reply is an error.
  - Each front-end handler test that fed an old marshal is updated to the new reply (list them with `grep -rln "Marshal()" --include=*_test.go cmd keyactions recoveryplan wallet transactionsDefinition`).
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./account ./rpc/server ./transactionsDefinition ./keyactions ./recoveryplan ./wallet ./cmd/... -run 'AccountReply|RepliesAreNormalised|UnknownAddressIsZero|HoldFeeFromNewReply' -count=1` - FAIL.
- [ ] **Step 3: Implement**; `go build ./...` proves no consumer was missed (Qt: `go vet ./cmd/gui/...` if Qt is installed, else `gofmt -l` and say so).
- [ ] **Step 4: Run** PASS; package tests of every touched directory.
- [ ] **Step 5: Full suite and commit** - `AUD5-3F-14 ACCT/DETS carry the normalised account record; one decoder in package account for every consumer`.

---

### Task 15: STAKING family I - records 0x03 and 0x04 on a map, the maturity schedule, views from the delegated records, `ComputeStateRoot()` without a height (design 4, 9, 3.2, transitional rules; W7)  [L]

Rewards still go through today's per-staker payout (Task 16 replaces it); the indexes and pacing expiry are Task 17; the fork gate still reads the staking snapshot (Task 18).

**Files:**
- Create: `account/family_staking.go`
- Modify: `account/api_staking.go`, `account/stakeAccount.go` (`stake` :237, `Unstake` :667, `StakeLocked*`, `VoidLocks` :414, `returnDeposit` :514 on the new records; `maturedStakeOf` :605, `MaturityWindowDeposits` :653, `inMaturityWindow` :628, `StakingDetail`, the fold into key 0 DELETED), `account/accountsStakingStates.go` (the staking family map holds record values 0x03, 0x04; `Marshal`/`Unmarshal` become the record dump under the existing `SA`+height key), `account/delegatedView.go` (`NewDelegatedView` :68 takes the 255 delegated records: `func NewDelegatedView(d *[256]Delegated, height int64) *DelegatedView`), `account/stakingSnapshot.go` (the snapshot reader decodes the record dump and keeps its five methods and `ViewAt` on delegated records - deleted in Task 18), `account/operator.go` (operator fields in the delegated record; the candidate search still walks the id's entries), `account/snapshotLoadable.go` (`SnapshotSupply` from the dumped totals)
- Modify: `blocks/stateRoot.go` - `ComputeStateRoot()` and `computeStateRootLocked()` lose `parentHeight` (:47, :61); the staking section :122-180 becomes the transitional section `bytes("native-staking") || u64(count) || count x (type || key || V)`; `VerifyStateRoot` :215; callers `services/blockCreation.go:222`, `blocks/evmState.go:57`, `internal/wiredchain/chain.go:313`, `blocks/processBlock.go` (the validator's call); the supply check (`processBlock.go:1596-1617`) reads `account.Totals()` only (three additions); `blocks/blockAccountState.go` `GetSupplyInAccounts`/`GetSupplyInStakedAccounts` deleted
- Modify: `rpc/server/server.go` `handleSTAK` :975, `handleACCS` :1004 - until Task 19 they answer today's entry marshal built from the new entry with an EMPTY details list (`account.LegacyStakingReply(e StakingEntry) []byte`, in `api_staking.go`, deleted in Task 19); front ends unchanged
- Test: `account/aud5_3f15_staking_records_test.go`, `account/aud5_3f15_maturity_state_test.go`, `blocks/aud5_3f15_root_test.go`
- Existing tests that change: every assertion on `StakingDetails` (stake/unstake rows -> the entry's fields and `Deposits`; reward rows marked in Task 6 stay on `GetStakingEntry(n, s).Rewards`); `account/stakingDetailsPrune_test.go`, `qwid15_staking_checkpoint_test.go` deleted with their subject; tests calling `ComputeStateRoot(h)`.

**Interfaces:**
- Consumes: Task 4 (`CutBelow`, `AddDeposit`, `ReturnDeposit`, `EntrySteps`, `ApplyScheduleDelta`, `MaturedAt`), Tasks 9-12.
- Produces:
  - The staking setters on records (signatures of Task 9): each (1) reads the entry and the delegated record, (2) applies N1 to the entry's deposits and the record's schedule at heights <= h - 1 - W, (3) changes the entry, (4) `ApplyScheduleDelta(schedule, EntrySteps(old), EntrySteps(new))`, `Total += dS`, `Stakers +=` the change of [S > 0], `StakeChangedAt = blockTime` where Task 8's `TestStakeChangedAtAndOperationalSincePinned` says it moves, (5) writes entry and record only if their bytes changed. An entry whose stake reaches 0 drops its deposits and clears `Operational`/`OperationalSince`/`AccPaid`; a default entry is deleted. `SetGenesisStake` (Task 10) records NO deposit and NO schedule item.
  - `func MaturedStakeInDelegatedAccount(n int, p int64) int64` = `MaturedAt(GetDelegated(n).Total, .Schedule, p)` (the `window` argument goes; W is the constant); `GetDelegated(n)` reads the stored record (in-memory array of 255 decoded records, kept by the setters - the mirror of design 12.3 in its transitional form); `GetStakedInEligibleDelegatedAccounts`, `IsTop128StakingNode`, `OperatorAt`, `GetRandCommit`/`SetRandCommit`/`ClearRandCommit`, `PromoteDueOperators`, `RestartPendingOperatorChanges` read and write delegated records only.
  - `Totals()`: `Staked` and `Rewards` are now maintained in record 0x07 by the setters (`Rewards` = the sum of entry `rewards`; Task 16 adds `unsettled`); the `qwid_assert` build compares all three with a recount at every supply check.
  - `LiveView(height)` builds from the 255 records: no entry read (`account.EntryReadsForTest()` counter = 0 across a view construction).
  - The root section's bytes are a function of the state alone: no height enters it.

- [ ] **Step 1: Write the failing tests**
  - `TestMaturedScheduleEqualsWindowDeposits` (state level): Task 4's histories driven through the REAL setters; the oracle is the test's naive per-entry recomputation from its own log of deposits (today's rule: sum over entries of max(0, S_e - D_e(p)), height-0 deposits never counted); equal for every p in [h, h + 36] after every operation.
  - `TestMaturityBytesIndependentOfReadHeight`, `TestStakeZeroDropsDeposits` on the stored records.
  - `TestCutOnlyByStakeChangingOperations` (N1): after a deposit at height 10, a reward credit, an operator step, a RANDAO commit and `MaturedAt` reads at height 100 leave the entry's and the record's bytes unchanged; a stake at height 100 removes the item (10 <= 100 - 1 - 36).
  - `TestScheduleAtMost37Items`: 60 blocks of one deposit each: never more than 37 items stored.
  - `TestDelegatedAggregatesFollowSetters`: 2,000 seeded operations; per id `Total` = sum of S_e, `Stakers` = entries with S_e > 0, schedule = sum of `EntrySteps` above the cut; `Totals().Staked` = recount.
  - `TestViewBuiltWithoutEntryReads`: `LiveView` with 10,000 stakers in one id reads 0 entries; its `Total`, `Operator`, `Matured`, `IsEligible`, `EAll`, `EAtt` equal the values computed on the parent commit for the same seeded state (hex/ints recorded in the test).
  - `TestStateRootHasNoHeightArgument` (blocks): the root of a state is the same when computed at two different tips' heights with no write in between (today it moves with the height while a deposit leaves the window); `VerifyStateRoot` of block h+1 and the producer's root agree over 80 blocks of a wiredchain run with stakes in it.
  - `TestSupplyCheckReadsTotalsOnly` (blocks): the supply check of a block performs no account or entry scan (`account.ScansForTest()` = 0) and Task 8's `TestFeesNotPaidToProducerToday` holds.
  - Task 8's `TestGenesisStakeMaturityUnchanged`, `TestGenesisStateFieldsPinned`, `TestFullExitKeepsPacing`, `TestStakeChangedAtAndOperationalSincePinned`, `TestLockScheduleAndMinimumsPinned`, `TestRewardSplitPinned` stay green unchanged.
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./account ./blocks -run 'MaturedSchedule|MaturityBytes|StakeZeroDrops|CutOnlyBy|AtMost37|AggregatesFollow|WithoutEntryReads|NoHeightArgument|ReadsTotalsOnly' -count=1` - FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** PASS; the 2C/3E staking, operator, lock and attestation suites (`go test ./account ./blocks ./services/... -run 'Stak|Operator|Lock|Matur|Attest|Lottery|Eligib' -count=1`); `TestRandomValidBlocksApply`.
- [ ] **Step 5: Full suite and commit** - `AUD5-3F-15 staking as delegated records and entries: maturity through the stored schedule, views without reading stakers, staking detail log gone, state root without a height argument, supply check from the totals record`.

---

### Task 16: STAKING family II - rewards through the accumulator, withdrawals, the attestation payee rule (design 5, 9; W7)  [L]

**Files:**
- Modify: `account/api_staking.go` (`DistributeReward`, `CreditReward`, `Withdrawable`, `WithdrawReward`; every stake setter calls `Settle` first; `RewardStakerTransitional` deleted), `account/family_staking.go`
- Modify: `blocks/processBlock.go` - `payBlockRewards` :1725-1757 rewritten per design 5.2; `distributeReward` :1771 DELETED; `blocks/processTransaction.go` :1030-1120 (the withdrawal branch), `rewardWithdrawals` :729 and `CheckStakingTransaction` :789 (judged against `account.Withdrawable` as of the parent), `FilterUnbuildableTransactions` :211 (the same figure; the draw-return rule kept); `blocks/attestations.go` `settle` (:330-375, the payee condition: an account with `Total(n) > 0` in the view is paid; "the signer has no entry" is dropped)
- Test: `account/aud5_3f16_rewards_test.go`, `blocks/aud5_3f16_pay_block_test.go`, `blocks/aud5_3f16_withdraw_parity_test.go`
- Existing tests that change: every test asserting a per-staker reward after ONE block (now `Withdrawable`); the reward rows marked `// 3F: rewritten in Task 16` in Task 6; tests expecting the block error `no staked amount in delegated account which was rewarded` (D8: gone); Task 8's `TestRewardSplitPinned` is REPLACED by `TestRewardSplitAccumulator` below (say so in the commit).

**Interfaces:**
- Consumes: Task 4 (`Distribute`, `Settle`, `Accrued`), Task 15.
- Produces:
  - `func DistributeReward(n int, amount, height int64)` (design 5.1; requires `Total > 0`; amount 0 writes nothing; one delegated-record write, NO entry write); `func CreditReward(n int, staker [20]byte, amount, height int64)` (amount 0 writes nothing; creates the entry if absent - a zero-stake entry with rewards exists); `func Withdrawable(n int, staker [20]byte) int64` (= `rewards + Accrued`; a read, no write); `WithdrawReward(staker, n, amount, height)`: Settle, require |amount| <= rewards, rewards -= |amount|, balance += |amount|.
  - `payBlockRewards(block, s)`: `producer := s.Minted - sum(p.Pay)`; per payee in the order of `s.Payees`: `GetDelegated(p.ID).Total > 0` -> `DistributeReward(p.ID, p.Pay, h)`, else `producer += p.Pay`; then `pay(n_p, producer, header.OperatorAccount, rewardPerc)`: `cut = producer * rewardPerc / 1000`; `Total > 0` -> `DistributeReward(n_p, producer - cut, h)` and `CreditReward(n_p, operator, cut, h)`; else `CreditReward(n_p, operator, producer, h)`. The operator is the header's `OperatorAccount` (equal to `OperatorAt(n_p, h)` for a block that passed `producerOperatorRefusal`). No "left != 0" error.
  - `Totals().Rewards` = sum of entry `rewards` + sum of `Unsettled`: `DistributeReward` adds the amount, `CreditReward` adds it, `Settle` leaves it, a withdrawal moves it to `Balances`.
  - ONLY `s.Minted` and its parts reach these two functions. Fees stay in `BlockFee`.

- [ ] **Step 1: Write the failing tests**
  - `TestRewardSplitAccumulator`: Task 8's setup (stakers 3 and 4, the operator the first, 7 blocks of 100 at 20%): `Withdrawable` = 240 (+ the operator's 140 credited = 380 for the first staker) and 320; `GetDelegated(n).Rem == 0`, `Acc == 80 * 2^64`, `Unsettled == 560` before any settlement.
  - `TestFeesNeverDistributed` (Review Focus 1): 50 seeded blocks with fees and hold-fee refunds: after each, `Totals().Rewards` grew by exactly `settlement.Minted`; `BlockFee(h) - BlockFee(h-1)` = the block's fees less refunds; `TestSupplyEquationEveryBlock`: `Balances + Staked + Rewards + BlockFee(h) == Supply(h)` at every height, with the `qwid_assert` recount on.
  - `TestRewardWritesOneDelegatedRecord`: paying an id with 10,000 stakers writes 1 delegated record and at most 1 entry (the operator's) - `account.WritesForTest()` by type.
  - `TestRewardWithZeroTotalGoesToOperator`: a paid id whose total is 0: the operator's entry is credited the whole amount; a payee id with total 0: its pay joins the producer's amount; no block error.
  - `TestSettleBeforeStakeChange` (state level): stake, 3 paid blocks, a second stake, 3 paid blocks: `Withdrawable` equals the hand-computed value (first period on the old stake, second on the new); `AccumulatorInvariantHolds` after every operation over a seeded 2,000-step run; an entry unstaked to 0 has `AccPaid == 0` and keeps its settled rewards.
  - `TestNoOpSettersWriteNothing` (staking part; Review Focus 2): `DistributeReward(n, 0, h)`, `CreditReward(n, s, 0, h)`, a `Settle` that moves nothing inside a refused operation, `Withdrawable` reads: record bytes and the write counter unchanged.
  - `TestWithdrawCheckApplyParity` (Review Focus 11): 500 seeded blocks with several withdrawals of one (staker, n) per block, stakes of the same staker before and after them in the block, and amounts at `Withdrawable` exactly, one above, and split in two: every block `CheckBlockTransfers` accepts applies; one withdrawing `Withdrawable + 1` is refused by the check, by admission and by the producer filter alike.
  - `TestAttestationPayeeRule`: a payee whose signer has no entry in the id but whose id has stake is PAID (into the accumulator); `Minted` and the sum rule of 3E R5 (`sum(pay_i) + leftover == S`) unchanged - 3E's attestation suites re-run green.
  - Task 4's `TestRewardParityWithPerBlockPayout` now also runs the REAL `payBlockRewards` as its "new" side (2,000 blocks).
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./account ./blocks -run 'RewardSplitAccumulator|FeesNeverDistributed|SupplyEquationEveryBlock|RewardWritesOne|ZeroTotalGoesToOperator|SettleBeforeStakeChange|NoOpSetters|WithdrawCheckApplyParity|AttestationPayeeRule|RewardParity' -count=1` - FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** PASS; `go test ./blocks ./account ./services/... -run 'Attest|Reward|Withdraw|Supply|Lottery' -count=1`; `TestRandomValidBlocksApply`.
- [ ] **Step 5: Full suite and commit** - `AUD5-3F-16 rewards through the accumulator: one delegated-record write per paid account, settlement before every stake change, withdrawals against settled + accrued, fees never distributed, an unpayable remainder goes to the operator's entry`.

---

### Task 17: STAKING family III - operator-candidate, young-lock and pacing indexes; `ExpirePacing`; lock voids by index (design 6, 2.5 steps (e)-(g); W7)  [M]

**Files:**
- Modify: `account/operator.go` (`recordOperatorCandidate` and `stakersBefore` :22-75: the candidate by the index scan of design 6.1; "no stake but the candidate's own as of the parent" from the delegated record's `Stakers` and the candidate's own stake captured at the id's first touch in the block), `account/api_staking.go` (`VoidLocks` by a scan of index 0x82 from `KeyYoungLock(h - M + 1, ...)`; index upkeep in every entry setter), `account/family_staking.go` (in-memory sorted sets for 0x82, 0x83, 0x84, rebuilt on load)
- Create: `account/pacing.go`
- Modify: `blocks/processBlock.go` `endOfBlockMaintenance` :1284 - step (f) `account.ExpirePacing(h)` after the operator step, step (g) `account.CleanYoungLockIndex(h)` (at most 64 keys older than M, oldest first, local)
- Test: `account/aud5_3f17_indexes_test.go`, `blocks/aud5_3f17_pacing_test.go`

**Interfaces:**
- Consumes: Task 3's key builders; Tasks 15, 16.
- Produces: `func ExpirePacing(height int64)` - scans index 0x84 for keys with `lastStakeHeight <= height - W`, sets `LastStakeHeight = 0` in each entry named (the entry is then default and deleted); `func CleanYoungLockIndex(height int64) int`. Index 0x84 holds `KeyPacingExpiry(e.LastStakeHeight, n, staker)` iff the stored entry has stake 0, rewards 0, no lock and `LastStakeHeight > 0`; 0x83 one key per entry with `Operational`; 0x82 one key per lock with a non-zero mask. `ExpirePacing` is the ONLY writer that clears pacing memory (N3).

- [ ] **Step 1: Write the failing tests**
  - `TestOperatorCandidateByIndexEqualsWalk`: 300 seeded staking states (third-party locks above and below the winner, ties on stake and on `OperationalSince`): the index scan picks the candidate the full walk (kept in the test as the oracle) picks; with no third-party lock the scan reads exactly 1 entry (`EntryReadsForTest`).
  - `TestFrontRunRuleFromDelegatedRecord`: the 2C cases of "an account that held no stake but the candidate's own before this block" (a front-run stake in the same block does not count; stake held before does, even if it leaves in the block) give today's results (the existing 2C tests re-run unchanged).
  - `TestVoidLocksByIndexEqualsWalk`: seeded locks (own and third-party, masks 0..3, ages around M): the entries voided, the amounts returned and the balances equal the full-walk oracle's; a lock exactly M blocks old is not voided, M - 1 is (Task 8's boundary).
  - `TestExpirePacingRemovesEntryAtWindowEnd` (Review Focus 8): a full exit at height h (stake 0, rewards 0): the entry exists with `LastStakeHeight = h` after block h + 35 and during the transactions of block h + 36, and is absent after block h + 36 (`ExpirePacing(h + 36)`: h <= h + 36 - 36); Task 8's `TestFullExitKeepsPacing` stays green (refused at h+1..h+35, accepted at h+36). An entry that becomes empty long after its window (last reward withdrawn at h + 500) is removed by that block's step.
  - `TestPacingIndexMatchesEntries`, `TestYoungLockIndexCoversMaskedLocks`, `TestOperatorIndexMatchesEntries`: after 2,000 seeded operations each index equals the set recomputed from the records (0x82: a superset limited to locks younger than M after cleanup).
  - `TestNoOpSettersWriteNothing` (maintenance part): `ExpirePacing`, `RecordTouchedOperatorCandidates`, `PromoteDueOperators`, `RestartPendingOperatorChanges`, `VoidLocks` with nothing to do write nothing.
  - `TestEndOfBlockOrder` (Task 12) extended with (f), (g).
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./account ./blocks -run 'CandidateByIndex|FrontRunRule|VoidLocksByIndex|ExpirePacing|IndexMatches|IndexCovers|NoOpSetters|EndOfBlockOrder|FullExitKeepsPacing' -count=1` - FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** PASS; `TestRandomValidBlocksApply`; the 2C operator and lock suites.
- [ ] **Step 5: Full suite and commit** - `AUD5-3F-17 staking indexes: operator candidate by descending-stake scan, lock voids over young masked locks, pacing memory removed at the end of its window`.

---

### Task 18: STAKING family IV - view-input records (`NW`) and `HistoricalView`; the staking snapshot reader goes (design 10; W7)  [M]

**Files:**
- Create: `account/viewInputs.go`
- Delete: `account/stakingSnapshot.go`
- Modify: `common/const.go` (`NativeViewRetentionBlocks`, a func or var computed as `MaxForkRewindDepth + MinNumberOfBlocksInStake + MaxBlocksBetweenPersistPoints()`; node-local, on the coverage test's runtime exclusion list), `blocks/persistPoint.go` `StorePersistPoint` :17 and `services/syncService/onmessage.go` :1373-1395 (the sync batch end) and `services/forkSuffix.go` `storeStateSnapshots` :506 - each writes `NW`+h beside the staking snapshot through `account.StoreViewInputs(h)` and prunes (`account.PruneViewInputs(h)`), until Task 23 moves both into the persist batch; `services/helperReset.go` (a rewind deletes `NW` keys above its target, :330-345)
- Modify: `blocks/lottery.go` `ProducerEligibleIn` :167, `blocks/lotteryEvidence.go` `CheckLotteryEvidence` :66, `authenticatedBonusWins` :97, `AuthorizeAttestationSignersIn` :151 (take `*account.DelegatedView`), `services/syncService/fork_verify.go` (`readStakingSnapshotNear` :42 -> a `historicalView` variable; `competingBlockValidOn` :124-160: A4 iff `stateHeight == parent height`; `stakeSnapshots` :198-215 -> a cache of views by block height; `linkedHeader` :261, `lotteryEvidenceHolds` :306, `judgeLotteryEvidence` :321), `services/helperReset.go` `SupplyInvariantDelta` :65 and `consistentRewindTarget` :94 (totals from `NW`+h; `SnapshotSupply` no longer called)
- Test: `account/aud5_3f18_view_inputs_test.go`, `services/syncService/aud5_3f18_fork_gate_test.go`

**Interfaces:**
- Consumes: Task 15's delegated records.
- Produces:
  - `func EncodeViewInputs(t SupplyTotals, d *[256]Delegated, height int64) []byte` / `func DecodeViewInputs(b []byte) (SupplyTotals, *[256]Delegated, error)` - layout of design 10.2 (`balances i64 || staked i64 || rewards i64 || n u16 || n x (id u8 || total i64 || stakeChangedAt i64 || operator || pendingOperator || pendingSince i64 || m u16 || m x (height i64 || amount i64))`, ascending id, one item per non-default delegated record, its schedule cut at the persist height).
  - `func ViewInputsPut(height int64) (key, value []byte)` and `func ViewInputsPrune(height int64, limit int) (keys [][]byte, err error)` (keys below `height - NativeViewRetentionBlocks`, oldest first, at most 64) - what Task 23 hands to `Persist` as `extraPuts`/`extraDeletes`; `StoreViewInputs`/`PruneViewInputs` are their direct-write wrappers for this task.
  - `func HistoricalView(blockHeight, maxGap int64) (v *DelegatedView, stateHeight int64, err error)` - `blockHeight` is the block being JUDGED: reads the record at the highest q <= blockHeight - 1 with (blockHeight - 1) - q <= maxGap (one `KeysAfter`-style seek through `database`), returns a view with `Height() == blockHeight`; `var ErrNoViewInputs` when none is in range; a failed or undecodable read panics with `common.StorageError`.
  - `func TotalsAt(height int64) (SupplyTotals, bool)`.

- [ ] **Step 1: Write the failing tests**
  - `TestHistoricalViewEqualsLiveViewAtItsHeight` (Review Focus 9): over a 120-block seeded run with a persist point at every block: for every h, `HistoricalView(h, 0)` answers `Total`, `Operator`, `Matured`, `IsEligible`, `IsTop128StakingNode`, `IsAttester`, `EAll`, `EAtt` exactly as the `LiveView(h)` taken when h - 1 was the tip; `stateHeight == h - 1`; `v.Height() == h`.
  - `TestHistoricalViewStaleUpToW`: persist points every 21 blocks: `HistoricalView(h, 36)` with q = h - 1 - g, g in 0..36, equals the view built from the state as it stood at q, asked for height h (matured stake as of p = h - 1: deposits made at q' <= q that left the window by h - 1 count as matured); g = 37 -> `ErrNoViewInputs`.
  - `TestViewRecordSizeBound`: 255 ids with 37 schedule items each: 168,071 bytes exactly (including the 26-byte header); 3 ids without schedule: 26 + 3 x 67 = 227 bytes.
  - `TestViewRecordsPruned`: after 400 persist points at most 185 heights are kept below the tip plus the backlog rule (at most 64 deleted per call); a rewind deletes those above its target.
  - `TestForkGateA4OnlyOnViewAtParent` (services/syncService; ruling R23): a competing block whose attester changed role in the gap: with the record AT index-1 A4 refuses (`forkRefused`); with the nearest record 5 below, A4 is skipped and the evidence rule decides; with none within 36, `forkRefused` ("no view inputs near the parent"), nobody charged.
  - `TestSupplyInvariantDeltaFromViewInputs` (services): equals the value computed from `Totals()` at that height; a height without a record is the error the rewind-target check treats as "not a target".
  - The 3A/3E fork-gate, lottery-evidence and `linkedHeader` suites re-run green on the view.
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./account ./services/... ./blocks -run 'HistoricalView|ViewRecord|ForkGateA4|SupplyInvariantDeltaFromViewInputs' -count=1` - FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** PASS; `go test ./services/... ./blocks -run 'Fork|Linked|Evidence|Eligib|Rewind|Reset' -count=1`.
- [ ] **Step 5: Full suite and commit** - `AUD5-3F-18 view-input records NW and HistoricalView (the block being judged): fork gate, linked headers, lottery evidence and the supply delta read them; the staking snapshot reader is gone`.

---

### Task 19: STAKING family V - staking history `HK`, RPC `STAK`/`ACCS`/`SHIS`/`STKR`/`VALS`, decoders and consumers (design 7.4, 16; W7)  [M]

**Files:**
- Create: `account/stakingHistory.go`
- Modify: `account/replies.go` (POSITION, events, stakers), `account/api_staking.go` (the setters append events when called from block application; `LegacyStakingReply` deleted), `rpc/server/server.go` (dispatch :444-488: `SHIS`, `STKR` added - both names are absent from the table today; `handleSTAK` :975, `handleACCS` :1004, `handleVALS` :1573 built from delegated records), the no-wallet list `common.ConnectionsWithoutVerification` (`SHIS`, `STKR`)
- Modify consumers (decoding only - wording is Task 27): `cmd/gui/qtwidgets/staking.go`, `cmd/webui/handlers/handlers.go`, `cmd/website/handlers/staking_handlers.go`, `wallet_handlers.go`, `cmd/explorer/handlers/account_handlers.go`, `validators_handlers.go`, `keyactions/governance.go`; `StakingAccount.Marshal`/`Unmarshal` deleted
- Test: `account/aud5_3f19_history_test.go`, `rpc/server/aud5_3f19_staking_replies_test.go`

**Interfaces:**
- Produces:
  - `type StakingEvent struct{ Kind, ID uint8; Height, Amount int64; Counterparty [20]byte }`; kinds 1 stake, 2 unstake, 3 lock received, 4 lock paid, 5 reward withdrawal, 6 lock voided: returned, 7 lock voided: unlocked; encoded 38 bytes `kind || id || height i64 || amount i64 || counterparty`; key `HK` + staker(20) + seq(8 BE), seq = the staker's `stakeEvents` counter (record 0x40) before the append; written directly (outside batch and journal, like `HS`/`HR`; a re-applied block overwrites the tail). `func AppendStakingEvent(staker [20]byte, e StakingEvent)`, `func ReadStakingEvents(staker [20]byte, before int64, limit int) (events []StakingEvent, seqs []int64, next int64, err error)`. Genesis and views append nothing.
  - Replies (design 16, little-endian): `func EncodePosition(p StakingPosition) []byte` = `id u8 || accrued i64 || locked i64 || u32 len || entry record` (len 0 and zeros for no entry); `func DecodePosition(b []byte) (StakingPosition, int, error)`; `func DecodePositions(b []byte) ([]StakingPosition, error)` (`count u32 || count x POSITION`, ascending id, one per id whose entry exists); `func DecodeStakingEvents(b []byte) (events []StakingEvent, seqs []int64, next int64, err error)` (`count u16 || next i64 || count x (seq i64 || 38 bytes)`); `type StakerRow struct{ Staker [20]byte; Stake, Rewards, Accrued int64; Flags uint8 }` (flag bit 0 = operational, bit 1 = has locks), `func DecodeStakers(b []byte) (rows []StakerRow, more bool, err error)` (`count u16 || more u8 || count x (staker || stake i64 || rewards i64 || accrued i64 || flags u8)`).
  - Requests: `STAK` = staker(20) || id u8; `ACCS` = staker(20); `SHIS` = staker(20) || before i64 || limit u16 (1..100; outside -> error reply); `STKR` = id u8 || after staker(20) || limit u16 (1..200). `locked` = sum of `LockedRemainder` at tip + 1. No reply walks more than its page; `ACCS` is 255 point reads.

- [ ] **Step 1: Write the failing tests**
  - `TestStakingHistoryEvents`: one block with a stake, an unstake, a third-party lock (kind 3 for the staker and 4 for the payer), a reward withdrawal; a break block voiding a third-party (6) and an own (7) lock: `ReadStakingEvents` returns them newest first with the right counterparties; paging with `before`/`next`; no event for a reward payout.
  - `TestHistoryCounterSurvivesRewind` (services): after a rewind of 3 blocks `stakeEvents` is the earlier value and re-applied events overwrite the tail (no duplicate seq).
  - `TestPositionReplyRoundTrip`, `TestACCSListsOnlyExistingEntries`, `TestSTKRPaged` (450 stakers: pages of 200, 200, 50 with `more` 1, 1, 0, ascending, no duplicate), `TestSHISLimitBounds`.
  - `TestStakingRepliesBounded` (P9): `STAK` for an entry with 3 locks and 5 deposits is 1 + 8 + 8 + 4 + 55 + 135 + 80 bytes; no reply grows with the number of blocks the staker was rewarded in.
  - Task 8's `TestVALSReplyPinned` green unchanged.
  - A garbled reply is an error in each decoder (truncated, over-long, a non-canonical entry record).
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./account ./rpc/server ./services -run 'StakingHistory|HistoryCounterSurvives|PositionReply|ACCSLists|STKRPaged|SHISLimit|RepliesBounded|VALSReplyPinned' -count=1` - FAIL.
- [ ] **Step 3: Implement**; `go build ./...` shows every consumer of the deleted marshal.
- [ ] **Step 4: Run** PASS; the front-end handler tests (`go test ./cmd/... ./keyactions -count=1`).
- [ ] **Step 5: Full suite and commit** - `AUD5-3F-19 staking history HK with SHIS, paged STKR, fixed-size STAK/ACCS positions with settled and accrued rewards, VALS from delegated records; one decoder per reply`.

---

### Task 20: DEX family I - pool and share records, operations 2 and 5 by shares, operation 6 retired, the shape rule in `Verify` (design 8; W8)  [L]

Depends on Task 14 (accounts family); independent of Tasks 15-19.

**Files:**
- Create: `account/api_dex.go`, `account/family_dex.go`
- Delete: `account/dexAccount.go` (the provider-balance structs); Task 5's `SetDexProviderForTest`/`DexProviderForTest`
- Modify: `account/accountsDexStates.go` (the DEX family map holds record values 0x05, 0x06; the record dump under the existing `DA`+height key), `blocks/stateRoot.go` (the DEX section :181-205 becomes `bytes("native-dex") || u64(count) || ...`), `transactionsDefinition/dexOrder.go` (`ParseDexOptData` :33 renamed and extended), `transactionsDefinition/transaction.go` (its call in `Verify`, ~:674), `blocks/evaluate.go` (`GenerateOptDataDEX` :205-336, the DEX branch of `EvaluateSCForBlock` :414-565, `blocks.GetBalance` :901) - re-pin `TestEVMSourcesPinned`; commit body: "EVM interpreter unchanged; the DEX branch of blocks/evaluate.go changed (operations 2, 5, 6) - a consensus change from genesis carried by ProtocolVersion 3F-1 (Task 24), EVMRules unchanged per design section 18", `blocks/dexMath.go` (`dexShareDelta`, `dexTokenPrice` deleted; `dexSpotPrice` kept), `blocks/processTransaction.go` (`DexOrderRefusal` unchanged; the filter and admission use `DexShapeRefusal` through `Verify`)
- Test: `transactionsDefinition/aud5_3f20_dex_shape_test.go`, `blocks/aud5_3f20_dex_state_test.go`, `account/aud5_3f20_dex_records_test.go`
- Existing tests that change: per-provider balance assertions marked `// 3F: rewritten in Task 20`; operation-6 tests (now: refused in `Verify`); Task 8's `TestDexAddWithZeroSideAllowedToday` is replaced by the `Verify` refusal; Task 8's `TestDexStateRefusalIsPaidSkipToday` keeps every case that is still a state case (below) and loses the shape cases.

**Interfaces:**
- Consumes: `mintShares`, `burnShares`, `dexSpotPrice` (Task 4); `account.AddBalance` (Task 11).
- Produces:
  - `account`: `func GetPool(token [20]byte) Pool`, `func SetPool(token [20]byte, p Pool)` (the zero pool deletes), `func GetShares(token, provider [20]byte) int64`, `func SetShares(token, provider [20]byte, z int64)` (0 deletes), `type PoolOfToken struct{ Token [20]byte; Pool Pool }`, `func ScanPools(after [20]byte, limit int) []PoolOfToken`, `type ProviderShare struct{ Provider [20]byte; Shares int64 }`, `func ScanProviders(token, after [20]byte, limit int) []ProviderShare`.
  - `transactionsDefinition`: `func DexShapeRefusal(optData []byte, op byte, amount int64) (tokenAmount, limit int64, hasLimit bool, err error)` (the implementer keeps today's return values of `ParseDexOptData` and adds `amount`): refused - an operation other than 2, 3, 4, 5 (6 included); operation 2 with `amount <= 0` or token amount <= 0; operation 3 or 4 with token amount <= 0; operation 5 with shares <= 0 or `amount != 0`; OptData not 8 or 16 bytes, a negative limit, a limit on operation 2 or 5. Called by `Verify`: such a transaction never enters a pool or a candidate and a block carrying one is INVALID. `GenerateOptDataDEX` keeps the same tests as a defence.
  - Block application (STATE, a paid skip - the order stays, fee paid, no effect, never a block error): token not registered; pool absent for 3, 4, 5; `isqrt(c*k) <= 1000` on a first deposit; `z < 1`; more shares than the provider holds; a coin limit broken; a result outside int64; the provider cannot cover the OFFERED c under `blockReservedSpend`; a failed or empty balance view; a failed token transfer.
  - Operation 2: `OptData[0:8]` = k offered, `Amount` = c offered; only c' coins and k' tokens move (the token call moves k', computed before the call). Operation 5: `OptData[0:8]` = z shares, `Amount` = 0; c' coins and k' tokens to the provider. Trades (3, 4) read and write the pool record and the trader's account, nothing else of the DEX; they trade on the RECORDED reserves. The pool's coins stay in the native balance of the DEX account (`evaluate.go:264`).
  - `CheckBlockTransfers` judges a DEX order on shape (through `Verify`), fee and reserved spend only.

- [ ] **Step 1: Write the failing tests**
  - `TestDexShapeRefusedInVerify` (Review Focus 5): one case per shape refusal above: `Verify` false; `admitToPool` refuses; `CheckBlockTransfers` of a block carrying it returns an error; and the valid neighbour of each case (e.g. operation 5 with shares 1 and amount 0) verifies.
  - `TestDexStateRefusalIsPaidSkip`: one case per state refusal above: block valid, fee paid, no pool or share record changed, no balance changed but the fee (compare `AllAccountsForTest` and the DEX family dump before/after).
  - `TestFirstDepositLocksMinimum` (state): c = k = 2,000: pool (2000, 2000, 2000), provider's shares 1,000; `sum(shares) + 1000 == TotalShares`; burning all 1,000 leaves the pool (1000, 1000, 1000) - it can never be emptied.
  - `TestAddTakesOnlyInRatioPart`: Task 4's numbers through a block: the provider's coin balance falls by c' + fee, not c; the token contract's `balanceOf` moved by k'.
  - `TestDonationDoesNotMovePrice`: a native transfer to the DEX address and a token `transfer` to it change no pool record and no trade price.
  - `TestTradeTouchesOnlyPool`: a pool with 10^4 share records: a buy and a sell each write exactly the pool record and the trader's account record (`WritesForTest` by type), besides counters and totals.
  - `TestLiquidityRoundTripNoProfit`, `TestMintBurnNeverLowersShareValue` (through blocks, 300 seeded operations mixed with trades): `C*K` never decreases through trades; per-share reserves never fall through liquidity operations.
  - `TestDexCheckApplyParity`: `TestRandomValidBlocksApply` with DEX orders of every operation and state case in its generator.
  - `TestGetBalanceDexReadsRecordedReserves` (`blocks.GetBalance`).
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./transactionsDefinition ./blocks ./account -run 'DexShape|DexStateRefusal|FirstDeposit|InRatioPart|Donation|TradeTouchesOnlyPool|RoundTrip|MintBurn|DexCheckApplyParity|RecordedReserves' -count=1` - FAIL.
- [ ] **Step 3: Implement**; re-pin the EVM sources.
- [ ] **Step 4: Run** PASS; `go test ./blocks ./transactionsDefinition ./services/transactionServices -run 'Dex|DEX|Token|ImplicitView' -count=1`.
- [ ] **Step 5: Full suite and commit** - `AUD5-3F-20 DEX by pool shares: operations 2 and 5 in integers with 1000 locked share units, operation 6 retired, malformed orders refused in Verify, state refusals paid skips, a trade writes the pool and the trader only`.

---

### Task 21: DEX family II - `ADEX` reply, its decoder, the front-end forms' requests (design 16; W8)  [M]

**Files:**
- Modify: `account/replies.go`, `rpc/server/server.go` `handleADEX` :778; consumers: `cmd/webui/handlers/handlers.go` (:2185-2210: `withdrawQWD` removed; `withdrawToken` becomes a share burn), `cmd/website/handlers/dex_handlers.go` (:308-310), `cmd/gui/qtwidgets/dex.go`, `cmd/explorer/handlers` (pool views, if any: grep `ADEX`)
- Test: `account/aud5_3f21_dex_reply_test.go`, `rpc/server/aud5_3f21_adex_test.go`, the handler tests `cmd/webui/handlers/dex_decimals_test.go`, `cmd/website/handlers/dex_decimals_test.go`, `web05_dex_limit_test.go`

**Interfaces:**
- Produces: `type DexView struct{ CoinPool, TokenPool, TotalShares, ProviderShares, ProviderCoin, ProviderToken, SpotPrice int64 }`; `func EncodeDexView(v DexView) []byte` (56 bytes, 7 x i64 little-endian); `func DecodeDexView(b []byte) (DexView, error)` (exactly 56 bytes). Request `ADEX` = token(20) [|| provider(20)]; `ProviderCoin = ProviderShares * C / Z`, `ProviderToken = ProviderShares * K / Z` (floors, 128-bit products; 0 without provider or pool); `SpotPrice` = `dexSpotPrice` on read (needs the token's decimals from its record); an unknown token answers 56 zero bytes.
- Front-end requests: add liquidity sends operation 2 with both amounts as maxima; withdraw sends operation 5 with a share count (a percentage is converted client-side: `shares * pct / 100`, integer); no handler builds operation 6.

- [ ] **Step 1: Write the failing tests**: `TestDexViewRoundTrip`; `TestADEXFixedSize` (a pool with 10^4 providers answers 56 bytes; with a provider argument the three provider fields equal the hand computation; unknown token = 56 zero bytes); `TestWebUIWithdrawBuildsOperation5`, `TestWebsiteWithdrawBuildsOperation5`, `TestNoFrontEndBuildsOperation6` (a source scan of `cmd/webui`, `cmd/website`, `cmd/gui` for the operation byte 6 in a DEX order builder and for `withdrawQWD`).
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./account ./rpc/server ./cmd/... -run 'DexView|ADEXFixedSize|WithdrawBuildsOperation5|NoFrontEndBuildsOperation6' -count=1` - FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** PASS; `go test ./cmd/... ./rpc/... -count=1`.
- [ ] **Step 5: Full suite and commit** - `AUD5-3F-21 ADEX as a fixed 56-byte view with the provider's share; front ends withdraw by shares, operation 6 removed`.

---

### Task 22: the store implementation beside the map one, and the differential test (design 12.3, 15, 2.1; W9)  [L]

Production still runs the maps: an unexported switch selects the implementation, map by default.

**Files:**
- Create: `account/store_accounts.go`, `account/store_staking.go`, `account/store_dex.go`, `account/store_indexes.go`, `account/mirrors.go`, `account/impl_switch.go`
- Modify: `account/api_*.go`, `family_*.go` - each exported function dispatches once through `impl` (an unexported interface `stateImpl` with the two implementations); `account/kv.go` (`BindStore` stores the `KV`; `ReloadMirrors`)
- Test: `account/aud5_3f22_differential_test.go`, `account/aud5_3f22_mirrors_test.go`, `account/aud5_3f22_fuzz_test.go`, `blocks/aud5_3f22_native_ops_test.go`

**Interfaces:**
- Consumes: Task 1-2 (`stateDB.NativeSpace` satisfies `account.KV`: asserted in a `blocks` test, `var _ account.KV = (*stateDB.NativeSpace)(nil)`), Tasks 11-21.
- Produces:
  - `func ReloadMirrors()` - 255 delegated records, the totals, the breaks list: 257 point reads through `KV.Get`; `account.mirrorMu` (RWMutex): a setter takes it exclusively, calls `KV.Put`/`Delete`, updates the mirror, releases; a mirror reader takes it shared and touches no engine lock; nobody holds it across a call out of `account`.
  - The store implementation: every getter decodes with Task 3's codecs (a `Get` error or a decode error -> `raiseStorageFault`); every setter encodes and applies the write rule on BYTES (`Put` only when the encoded value differs from the stored one; `Delete` when default); indexes as record types 0x80-0x84 with value `IndexValue`, maintained in the same setter; counters 0x40; scans through `KV.Scan`.
  - `func useStoreImplForTest(kv KV) (restore func())` (unexported; same-package tests) and, for `blocks` tests of this task, the exported `func UseStoreImplForTest(kv KV) func()` in `testhooks.go`.
  - Multi-record readers that must not straddle a `Discard` (`StakingOf`, `ScanStakers` pages, the VALS data): read `KV.Generation()` before and after and retry once.

- [ ] **Step 1: Write the failing tests**
  - `TestStoreAndMapImplementationsAgree` (the whole claim of this task): one seeded generator of 10^4 blocks (2,000 without `QWID_HEAVY_TESTS`) of every setter in the block order of design 2.5 - transfers incl. zero and fresh addresses, EVM-style balance set/restore pairs, commitments, policies, binds, breaks, stakes, unstakes, own and third-party locks, lock voids, rewards, withdrawals, operator steps, RANDAO commits, pacing expiry, DEX adds, trades, burns, counters - run through BOTH implementations (the store one on a `stateDB.Store` over `MemBackend`); after EVERY block: identical sets of (type, key), identical `V(type, value)` per committed record, identical local records (0x40, 0x80-0x84), identical `Totals()`, identical `LiveView(h+1)` answers, identical results and errors of every call.
  - `TestStoredBytesAreFunctionOfOperations` (Review Focus 2): two store-backed runs of the same blocks, the second with extra no-op setter calls, reads, `GetAccount` at other heights, reverted balance pairs and `Discard`-free view constructions interleaved: `Backend.Dump` of `NV` equal byte for byte after a persist at every 10th block, and both roots equal.
  - `TestNativeOpsMatchReference` (blocks): a seeded 10^4-step run of every setter on the store implementation with `NativeRoot()` compared to `ReferenceRoot` over the committed records at random points, with a persist, a rewind and a discard mixed in (after each: `ReloadMirrors`, then mirrors == a fresh decode of the store).
  - `FuzzNativeTreeAgainstReference` (account, package `account_test`): random typed puts/deletes through the real setters against a naive map.
  - `TestMirrorsEqualStoreAfterDiscardAndRewind`; `TestReloadMirrorsReads257Keys` (a counting `KV`).
  - `TestCorruptValueIsLocalFault`: a stored value that does not decode makes the getter panic with `common.StorageError` - never "absent"; `blocks.GuardLocalFault` turns it into `ErrLocalStorage`.
  - `TestIndexRecordsMatchRecomputation` on the store implementation (0x80, 0x81, 0x83, 0x84 equal; 0x82 superset).
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./account ./blocks -run 'ImplementationsAgree|FunctionOfOperations|NativeOpsMatchReference|MirrorsEqual|Reads257|CorruptValueIsLocalFault|IndexRecordsMatch' -count=1` - FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** PASS, also `-race ./account ./blocks -run 'ImplementationsAgree|Mirrors'`; the heavy differential once (`QWID_HEAVY_TESTS=1`, `-timeout 60m`), its duration in the commit body; `go test ./account -run xxx -fuzz FuzzNativeTreeAgainstReference -fuzztime 60s`; the engine GATE.
- [ ] **Step 5: Full suite and commit** - `AUD5-3F-22 store implementation of the account API beside the map one (records, indexes 0x80-0x84, mirrors); the two agree record for record over a seeded 10^4-block run`.

---

### Task 23: THE SWITCH - the store implementation becomes the only one (design 3.2, 11, 12.3, 14; W10)  [L]

ONE task, merged whole, reviewed independently before anything builds on it. A preparatory mechanical commit, then FIVE commits in the design's order. How the tree stays green at every commit: commits 1-4 add the store path of their concern BESIDE the snapshot path, selected by Task 22's switch through `account.UsesStore()` (map by default), and their tests run with the switch on; no commit persists state one way and loads it another, because under either switch value every path is of one kind. Commit 5 turns the switch on for good and deletes the map implementation, the snapshot code and the switch. No rule and no record changes in this task: Task 22's differential test fixed them. If a rule or codec must change, STOP and report.

**Pre-flight checklist** (the implementer ticks each in the report before commit 1):
- [ ] Tasks 1-2 passed their independent engine review; Task 22's heavy differential run (`QWID_HEAVY_TESTS=1`) is green on the parent commit - quote its duration.
- [ ] `git status` clean; the parent commit's full suite green (`go test ./... -count=1`), `-race` green on `./account ./blocks ./core/stateDB ./services/... ./rpc/server`.
- [ ] The list of EVERY production caller of a snapshot function, produced now and pasted into the report: `grep -rn "StoreAccounts\|StoreStakingAccounts\|StoreDexAccounts\|LoadAccounts\|LoadStakingAccounts\|LoadDexAccounts\|CheckSnapshotsLoadable\|SnapshotSupply\|RemoveSnapshot\|StoreViewInputs\|PruneViewInputs" --include=*.go . | grep -v _test`. At b6cd4be: `blocks/persistPoint.go:21-29`, `services/syncService/onmessage.go:1373-1387`, `services/forkSuffix.go:506`, `genesis/genesis.go:548`, `cmd/mining/main.go:119-199`, `services/helperReset.go:70, :122, :261-271, :330-345`, `services/helperLoadBlockchain.go:88-94`, `cmd/checkSupply/main.go:114-173`, `cmd/scanChain/main.go:132`, `internal/wiredchain/chain.go:224` and `run.go`. Each must appear in exactly one commit below; one that does not is reported before work starts. (The design calls its own W10 file list exhaustive; `cmd/checkSupply`, `cmd/scanChain` and `internal/wiredchain` are missing from it - Open point 7.)
- [ ] The list of every production caller of a native setter, of `ComputeStateRoot` and of a persist, each with the place it takes `common.BlockMutex` (block application `services/nonceService/onmessage.go:294`, sync batch `services/syncService/onmessage.go:1347`, kept-suffix re-application `services/forkSuffix.go:455`, rewind `services/helperReset.go:199`, genesis, the producer's candidate root `services/blockCreation.go:217-222`). A caller without it is reported (design 12.1 proof obligation; Task 25 adds the assertion build).
- [ ] The engine GATE green; `git diff --stat b6cd4be -- core/stateDB/testdata` empty.

**Files:**
- Modify: `blocks/persistPoint.go`, `blocks/evmState.go`, `blocks/evmStateTesthook.go`, `blocks/stateRoot.go`, `blocks/evaluate.go` (`InitStateDB` :153) - re-pin `TestEVMSourcesPinned` ("EVM behaviour unchanged: InitStateDB binds the native space"), `services/helperReset.go`, `services/stateResetFatal.go`, `services/helperLoadBlockchain.go`, `services/forkSuffix.go`, `services/syncService/onmessage.go`, `services/nonceService/onmessage.go` (:719-740), `cmd/mining/main.go`, `genesis/genesis.go`, `cmd/checkSupply/main.go`, `cmd/scanChain/main.go`, `cmd/checkEVMState/main.go` (compiles against the renamed names; its replacement is Task 26), `internal/wiredchain/chain.go`, `run.go`, `common/const.go`
- Delete (commit 5): `account/accountsStates.go`, `accountsStakingStates.go`, `accountsDexStates.go`, `snapshotDecode.go`, `snapshotLoadable.go`, `snapshotRetention.go`, `heightMeta.go`, `snapshot_transitional.go`, `root_transitional.go`, `family_*.go`, `impl_switch.go`, the map halves of `api_*.go`; the snapshot test files kept by Task 5 (`determinism_marshal_test.go`, `qwid14_snapshot_decode_test.go`, `dexPersistence_test.go`, `snapshotPrune_db_test.go`, `snapshotRetention_test.go`, `stakeLastHeightPersistence_test.go`); `common.AccountsDBPrefix`, `StakingAccountsDBPrefix`, `DexAccountsDBPrefix` (`common/const.go:330, :331, :354`)
- Test: `blocks/aud5_3f23_persist_sites_test.go`, `services/aud5_3f23_rewind_test.go`, `services/aud5_3f23_failed_block_test.go`, `services/aud5_3f23_startup_test.go`, `services/syncService/aud5_3f23_batch_end_test.go`, `genesis/aud5_3f23_genesis_persist_test.go`
- Existing tests that change: 2D's ordering tests "the snapshots already written when the EVM batch fails" (one per site) are REPLACED by the per-site tests below; tests of `CheckSnapshotsLoadable` as a rewind refusal are deleted with it.

**Interfaces:**
- Consumes: everything before.
- Produces (final names; the old ones do not survive commit 0):
  - `blocks.PersistState(height int64) error`, `blocks.PersistStateOrDie(height int64)`, `blocks.CanRewindState(target int64) error`, `blocks.NewStateRewindTargets() (*StateRewindTargets, error)` with `Check(target int64) error`, `blocks.RewindState(target int64) error`, `blocks.StateRootAt(height int64) (common.Hash, error)`, `blocks.StateFatal`, `blocks.StateFatalStep`, `blocks.StateRewindError`, `blocks.UseMemStateBackendForTest`, `blocks.WrapStateBackendForTest`; `blocks.StorePersistPoint(h int64)` (no `nativeErr` argument) = `PersistStateOrDie(h)`.
  - `PersistState(h)`: under `StateMutex` (callers hold `BlockMutex`): `root = StateRootOf(State.NativeRoot(), evmRoot)`; `State.Persist(h, extraPuts = [NW+h (account.ViewInputsPut), SC+h = root LAST], extraDeletes = account.ViewInputsPrune(h, 64))`. Fatal text: `FATAL: persisting the state at height N failed: <err>` + `StateFatalStep` (which names `go run ./cmd/checkState` once Task 26 lands; until then the 2D tool name stays in the constant and Task 26 changes it).
  - `ComputeStateRoot()` = `StateRootOf(nativeRoot, evmRoot)` - two sections; the transitional sections are gone.
  - `RewindState(target)`: `PrepareRewind` (both roots) -> `StateRootOf` must equal `SC`+target -> `CommitRewind(target, extraDeletes = SC and NW keys above target)` -> `account.ReloadMirrors()`. Any failure after the first write is fatal (`StateRewindError`, naming the E from before the rewind).
  - Failed live block: `State.Discard()` + `account.ReloadMirrors()` - no disk read of the state.
  - Start-up: `blocks.InitStateDB` opens the store, `account.BindStore(State.Native())`, `account.ReloadMirrors()`; `checkMainChain` compares `SC` with the state root of `EM`'s two roots.
  - `account.UseMemStoreForTest()` binds a fresh memory `KV` (a `stateDB.Store` cannot be built in `account`: the hook takes a constructor registered by `blocks`' test helper, or `account` ships a minimal in-memory `KV` of its own for packages below `blocks` - the implementer picks the second and says so).

- [ ] **Commit 0 (mechanical rename, no behaviour):** `PersistEVMState` -> `PersistState`, `PersistEVMStateOrDie` -> `PersistStateOrDie`, `CanRewindEVMState` -> `CanRewindState`, `NewEVMRewindTargets`/`EVMRewindTargets` -> `NewStateRewindTargets`/`StateRewindTargets`, `RewindEVMState` -> `RewindState`, `EVMRootAt` -> kept (it answers the evmRoot) plus the new `StateRootAt` in commit 2, `EVMStateFatal`/`EVMStateFatalStep`/`EVMRewindError` -> `StateFatal`/`StateFatalStep`/`StateRewindError`, `UseMemEVMBackendForTest`/`WrapEVMBackendForTest` -> `UseMemStateBackendForTest`/`WrapStateBackendForTest`; fatal TEXTS: "the EVM state" -> "the state" (tests asserting the texts updated). `gofmt -l` empty, full suite green. Subject: `AUD5-3F-23.0 rename the EVM-state persist/rewind/fatal names to state-wide names (mechanical)`.

- [ ] **Commit 1 - persist sites.** Tests first (each with `account.UseStoreImplForTest` on and a `WrapStateBackendForTest` backend whose next `Write` fails):
  - `TestPersistSiteLiveCommit`, `TestPersistSiteSyncBatchEnd`, `TestPersistSiteBucketBoundary`, `TestPersistSiteKeptSuffixEnd`, `TestPersistSiteGenesis`: the failed batch leaves E, every `SC`, `NV`, `NT` and `NW` key exactly as before the call (backend dump compared) and the fatal hook fires once with the text above; the successful case writes ONE batch whose last key is `SC`+h and which holds `NW`+h.
  - `TestCrashBetweenPoolWritesAndBatchRestartsAtE` (services): pools and registry written, the batch not: start-up continues from E.
  - `TestNoNativeSnapshotWrittenInStoreMode`: no key with prefix `AC`, `SA`, `DA` after 50 blocks.
  Then implement: `StorePersistPoint`, the sync batch end (`services/syncService/onmessage.go:1373-1395`, keeping its per-phase timing), `services/forkSuffix.go:506`, genesis (`genesis/genesis.go:548`, :1085: totals must equal the genesis supply BEFORE the persist, else the genesis error `genesis: the state totals %d differ from the supply %d`), `internal/wiredchain`. Under the map switch each site keeps today's code. Run `go test ./blocks ./services/... ./genesis -count=1`. Subject: `AUD5-3F-23.1 persist sites: one batch with NV/NT, EU, EM, NW and SC last (store mode)`.

- [ ] **Commit 2 - rewind.** Tests first:
  - `TestRewindRestoresNativeAndLocalThroughServices`: a 60-block wiredchain run in store mode with every operation family; `resetAccountsAndBlocksSyncLocked` to 5 earlier persist points in turn: `NV`/`NT` dump, both roots, `Totals()`, mirrors, counters and indexes equal those recorded at the target; `SC` and `NW` keys above the target are gone.
  - `TestRewindRefusalsBeforeAnythingIsTouched`: target without `SC`, below F, above E, a missing undo chunk, a native section that does not decode: refused (`stateDB.ErrRewindRefused` / `ErrJournalStructure`), dump unchanged, sync mode set, nothing loaded.
  - `TestRewindTargetsOneWalk`: `NewStateRewindTargets` reads each `EU` record once for 10 candidates (counting backend).
  - `TestRewindRootMismatchIsFatal`: a corrupted old value in an undo record: fatal with `StateRewindError` naming the E from before.
  - `TestConsistentRewindTargetUsesTotalsAtNW`: a target whose `NW` record is missing is not chosen.
  Then implement `services/helperReset.go` (:94 `consistentRewindTarget`, :122 the loadable check dropped in store mode, :261-271 the three loads -> `blocks.RewindState`, :330-345 snapshot deletes dropped), `blocks/evmState.go`. Run 2D's rewind suites in both modes. Subject: `AUD5-3F-23.2 rewind of the whole state through the undo journal (store mode)`.

- [ ] **Commit 3 - failed-block reset.** Tests first:
  - `TestFailedLiveBlockIsDiscard`: a live block that fails after `VerifyStateRoot` (a forced application error): the state equals the parent's (dump, roots, mirrors), the backend saw NO read of an `NV` key range and no write during the reset (counting backend), pools/registry/block index reset as today.
  - `TestFailedSyncBatchReturnsToBatchStart`: a batch failing at its third block returns to the batch's first persist point; nothing of the batch is stored.
  - `TestFailedKeptSuffixBlockRestores`: as today's kept-suffix failure test, in store mode.
  - `TestResetRefusedIsStateResetFatal`: unchanged text of step (f).
  Then implement `services/stateResetFatal.go` `ResetAfterFailedBlockLocked` :28, `services/nonceService/onmessage.go` `resetToParent` :719, `services/syncService/onmessage.go` :1464-1470. Subject: `AUD5-3F-23.3 a failed live block is a discard of the overlay and a mirror reload (store mode)`.

- [ ] **Commit 4 - start-up.** Tests first:
  - `TestStartupTipEqualsE`, `TestStartupTipAboveE` (blocks stored above the last persist point: start-up continues from E and re-syncs), `TestStartupGenesisOnlyRequiresSC0` (a database with block 0 and no `SC`+0: the existing "stop during genesis" error), `TestStartupReadsBoundedKeySet`: with 50,000 accounts and 5,000 staking entries in the store, start-up up to "services may start" performs `EM` + at most 257 `NV` point reads + the `SC`/`EU`/`NW` reads of its walk - no `KeysAfter` over `NV` (counting backend; the bound is asserted as a number: at most 300 `NV` reads).
  - `TestStartupFallThroughRewindUsesJournal`, `TestStartupOldMetaRecordStops` (Task 2's error text reaches the operator).
  Then implement `blocks/evaluate.go` `InitStateDB`, `services/helperLoadBlockchain.go` (:32 `checkBlockConsistencyWith`, :88-94 loads dropped, :202 `checkMainChain`; `errEVMStoreUnusable`/`errEVMJournalDamaged` texts say "the state store" / "the state undo journal"), `cmd/mining/main.go` (:115-200: no load, no fresh-database stores, NO shutdown stores in store mode). Subject: `AUD5-3F-23.4 start-up binds the store and reads the mirrors only (store mode)`.

- [ ] **Commit 5 - the switch and the deletions.** Order inside the commit: (1) the switch on by default: run the FULL suite - every failure here is a test that still assumed maps or snapshots: fix the TEST if it tests a deleted mechanism (delete it, listing it in the commit body) or stop and report if it shows a behaviour difference; (2) delete the map implementation, the transitional files, the snapshot code, `heightMeta.go`, `SnapshotSupply`, `CheckSnapshotsLoadable`, the shutdown stores, the three prefix constants, `UsesStore`, `UseStoreImplForTest`; the test hooks' bodies become store writes through the real setters' bookkeeping, `CheckInvariantsForTest` keeps its Task 5 body until Task 26; (3) `cmd/checkSupply` reads `account.TotalsAt(h)` per height with an `NW` record ("not kept" otherwise), `cmd/scanChain` :132/:194 opens the store read-only for the tip state; (4) `TestStoreAndMapImplementationsAgree` is deleted with the map side - its generator stays as `TestNativeOpsMatchReference`'s. New tests: `TestNoSnapshotCodeLeft` (a source scan: no identifier `StoreAccounts`, `LoadAccounts`, `StoreStakingAccounts`, `LoadStakingAccounts`, `StoreDexAccounts`, `LoadDexAccounts`, `AccountsDBPrefix`, `StakingAccountsDBPrefix`, `DexAccountsDBPrefix`, `StakingDetails` in non-test code), `TestGenesisPersistsSC0AndNW0` (after genesis: `SC`+0 == `StateRootOf(...)`, `NW`+0 decodes to the genesis delegated records, `Totals()` + `BlockFee(0)` == supply; Task 8's genesis pins green), `TestStateRootIsTwoSections` (== Task 3's `StateRootOf`). Run the full suite, `-race`, the engine GATE, `TestRandomValidBlocksApply`, `TestNativeOpsMatchReference`, 2D's persist/rewind/start-up suites. Subject: `AUD5-3F-23.5 the store is the only native state: state root of two sections; maps, snapshots, shutdown stores and prefixes AC/SA/DA deleted`.

- [ ] **Final step:** full `go test ./... -count=1` and `-race` on the listed packages; the report lists, per pre-flight caller, the commit that converted it.

**After Task 23: an independent review of the whole task (controller) before Tasks 24-30.**

---

### Task 24: protocol constants and `ProtocolVersion` "3F-1"; the chain-tag vectors regenerated once (design 18)  [S]

**Files:**
- Modify: `common/protocolConstants.go:20` (`ProtocolVersion = "3F-1"`), `genesis/protocolConstants.go` (`protocolConstantTable()` :116), `common/const.go` (`StakingDetailsRetentionBlocks` :451 DELETED - verify no reader: `grep -rn StakingDetailsRetentionBlocks --include=*.go .`), `genesis/aud5_3e11_protocol_coverage_test.go` (the `why3FPending` reason and its entries REMOVED; node-local 3F names listed under the runtime reason), `genesis/chainTag_test.go:54-55` (pinned digest and tag), `docs/chain-tag-vectors.md` (GENERATED), `genesis/testdata/genesis-3e.json` only if a test requires its signatures to be remade (then through `genesisTool sign` with a throwaway wallet, said in the commit)
- Test: `genesis/aud5_3f24_protocol_constants_test.go`

**Interfaces:**
- Produces: lines ADDED to the list - `NativeTreeTags` (0x06, 0x07), `NativeRecordTag` (0x08), one line per committed record type 0x01..0x08 with its name (`account.NativeTypeNames()`), the state-root section tags `"native"` and `"evm"`, `RewardAccumulatorScaleBits` (64), `DexMinimumLiquidity` (1000). Line REMOVED: `StakingDetailsRetentionBlocks`. NOT in the list (node-local): `NativeViewRetentionBlocks`, the read-cache size, the local type bytes 0x40, 0x80-0x84, the index-cleanup rates. `common.EVMRules` unchanged.

- [ ] **Step 1: Write the failing test** `TestProtocolConstants3F`: `common.ProtocolVersion == "3F-1"`; `genesis.ProtocolConstants()` contains each added line with its value and no `StakingDetailsRetentionBlocks`; `TestProtocolConstantsCoverCompiledConsensusValues` passes with NO `why3FPending` entry left.
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./genesis -run 'ProtocolConstants' -count=1` - FAIL.
- [ ] **Step 3: Implement**; then regenerate ONCE: `unset GOROOT; /usr/local/go/bin/go test ./genesis -run TestChainTagVectorsDocumentMatchesCode -update-chain-tag-vectors -v`, and set `pinnedDigestHex`/`pinnedChainTagHex` from the output of the pinned-config test's failure message (the values it prints as "got"). Never edit the document by hand.
- [ ] **Step 4: Run** `go test ./genesis ./common -count=1` PASS; `go test ./genesis -run 'TestChainTag|TestEVMSourcesPinned' -count=1`.
- [ ] **Step 5: Full suite and commit** - `AUD5-3F-24 ProtocolVersion 3F-1: native tree and record tags, record types, state-root section tags, accumulator scale and DEX minimum liquidity in the protocol list; StakingDetailsRetentionBlocks removed; chain-tag vectors regenerated`.

---

### Task 25: hardening - native read faults at every entry point, the writer-role assertion, the lock-rank checker, race suites (design 11.6, 12; W11)  [M]

**Files:**
- Create: `account/assert_writer.go` (build tag `qwid_assert`) and `account/assert_writer_off.go`; `account/lockrank_test.go` helpers; `core/stateDB/backend_fault.go` (a `Backend` wrapper `FaultingBackend` for tests: fails reads of a chosen prefix; in a non-test file because `blocks` and `services` tests use it)
- Modify (guards only, where a test below finds an unguarded entry point): `blocks/localFault.go`, `services/nonceService/onmessage.go`, `services/transactionServices/onmessage.go`, `services/syncService/fork_verify.go`, `rpc/server/server.go`
- Test: `blocks/aud5_3f25_native_fault_test.go`, `services/nonceService/aud5_3f25_native_fault_test.go`, `services/transactionServices/aud5_3f25_native_fault_test.go`, `services/syncService/aud5_3f25_native_fault_test.go`, `rpc/server/aud5_3f25_race_test.go`, `blocks/aud5_3f25_writer_role_test.go`

**Interfaces:**
- Produces: `func AssertWriterRole()` (with the tag: panics unless `common.BlockMutex` is held - through a `common.BlockMutexHeldForTest()` probe set by a wrapper the tag enables; without the tag: empty and inlined), called at the top of every native setter; a test-build lock-rank checker recording acquisitions of `BlockMutex`, `StateMutex`, `mirrorMu`, `NativeSpace.mu` per goroutine and failing on an inversion.

- [ ] **Step 1: Write the failing tests**
  - `TestNativeFaultAtEveryBlocksEntryPoint` (model: `TestRegistryFaultAtEveryBlocksEntryPoint`, `blocks/aud5_3a2_registry_local_fault_test.go:88`): with `FaultingBackend` failing `NV` reads (cache size 0): `CheckBlockAndTransferFunds`, `CheckBaseBlock`, `LiveProducerRefusal`, `VerifyStateRoot`, `FilterUnbuildableTransactions`, `AssembleCandidate`, `AuthorizedOracleProofs`, `AuthorizedAttestations`, `CandidateSettlement`, `GetViewFunctionReturnsRPC`, `DexOrderRefusal`, `HeldTxRefusal` - each returns an error wrapping `blocks.ErrLocalStorage` (or holds the item back), applies nothing, marks nothing bad, charges nobody; the state afterwards equals the parent's.
  - `TestNativeFaultAtEveryServiceEntryPoint` (model: `services/nonceService/aud5_3a3_registry_fault_test.go:171`): the live `bl` handler, nonce receipt, `admitToPool`/`admitSolicited` (`refusedLocalFault`), the sync verify pass and batch, the fork gate and `linkedHeader` (`forkRefused` / not linked), `ProducerMayTry` and block creation (nothing produced that round), every RPC handler of Tasks 14, 19, 21 (an error reply through `safeDispatch`).
  - `TestCorruptNativeValueIsLocalFault`: a non-canonical `NV` value under an account read during block application: no verdict, never "absent".
  - `TestSettersAssertWriterRole` (run with `-tags qwid_assert`): a setter without `BlockMutex` panics; a full wiredchain run of 100 blocks, a sync batch, a rewind, a kept-suffix re-application, genesis and the producer's candidate root never do.
  - `TestLockOrder` (`-race -tags qwid_assert`): RPC readers (ACCT, ACCS, VALS, ADEX, STKR, a contract VIEW) against block application, a failed block's discard and a rewind, 20 s: no inversion, no race; `TestMultiRecordReadersRetryAcrossDiscard`: a VALS/`StakingOf` reply is never built from records of two generations.
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test -tags qwid_assert -race ./blocks ./services/... ./rpc/server ./account -run 'NativeFault|CorruptNativeValue|WriterRole|LockOrder|RetryAcrossDiscard' -count=1` - FAIL.
- [ ] **Step 3: Implement** the helpers; guard every entry point the tests show unguarded (each named in the commit body).
- [ ] **Step 4: Run** PASS; the full suite once WITH `-tags qwid_assert` and once without; `-race` on the listed packages; the engine GATE.
- [ ] **Step 5: Commit** - `AUD5-3F-25 native read faults are local faults at every entry point; writer-role assertion and lock-rank checker in the test build`.

---

### Task 26: tools - `cmd/checkState`, `checkSupply`, `scanChain`, the state dump (design 17; W12)  [L]

**Files:**
- Create: `cmd/checkState/main.go` (from `cmd/checkEVMState/main.go`, same flags `-db`, `-journal`, `-journal-depth`, exit codes 0 / 2 / 1); `core/stateDB/check_native.go`; `account/check.go`
- Delete: `cmd/checkEVMState/`
- Modify: `core/stateDB/check.go` (`CheckStoreWith` :108 takes a native checker: `type NativeChecker interface{ CheckRecord(typ byte, key, value []byte) error; Finish() error }` so `stateDB` does not import `account`), `blocks/evmState.go` (`StateFatalStep` names `go run ./cmd/checkState`), `services/helperLoadBlockchain.go` (the `errEVMJournalDamaged` text), `blocks/stateRoot.go` `dumpStateIfAsked` :249, `cmd/checkSupply/main.go`, `cmd/scanChain/main.go`, `account/testhooks.go` (`CheckInvariantsForTest` = `account.CheckInvariants` on the bound store)
- Test: `core/stateDB/aud5_3f26_check_native_test.go`, `account/aud5_3f26_check_test.go`, `blocks/aud5_3f26_dump_test.go`, `cmd/checkState/main_test.go`

**Interfaces:**
- Produces: `func CheckInvariants(kv KV, tokenRegistered func([20]byte) bool, dexAccountBalance int64) error`; the seven check groups of design 17, each corruption giving ONE error naming its key: (1) every `NV` value decodes, re-encodes to the same bytes and is not a default record; (2) `nativeRoot` in `EM` == `ReferenceRoot` (tags 0x06/0x07) over all committed records - the NAIVE definition, in memory (64 bytes per leaf; the builder's choice of design "left to the builder", stated in the tool's help); (3) every `NT` node re-hashed on a walk from the root: no orphan, no node with fewer than two leaves below it; (4) totals = recount of balances, stakes, `rewards` + `unsettled`; per id `total`, `stakers`, the schedule above the record's cut, the accumulator invariant; per pool `totalShares == 1000 + sum of its share records`, a pool only for a registered token, the DEX account's balance against the sum of `coinPool` - `==` or `>=` as Task 8's `TestDexAccountBalanceVsPools` recorded; (5) indexes 0x80, 0x81, 0x83, 0x84 equal the recomputed sets, 0x82 holds at least the masked locks younger than M; (6) the journal chain from E to F with the native sections, each record undone in memory against the roots it names; (7) `NW`+E equals the view inputs recomputed from the records; no `NW` or `SC` key above E.
- State dump: `evmRoot`, `nativeRoot`, the totals, then the native records changed since the last persist point as `type key = value` / `type key deleted` in hex, sorted; the EVM part as 2D.

- [ ] **Step 1: Write the failing tests**: one test per corruption class, each on a store built by a 30-block run then damaged through a direct `Backend.Write` under a tag of the test's own (`"test-corruption"`), each expecting exactly one error naming the key: `TestCheckNonCanonicalValue`, `TestCheckDefaultRecordStored`, `TestCheckNativeRootMismatch`, `TestCheckOrphanNativeNode`, `TestCheckSingleLeafSubtree`, `TestCheckTotalsMismatch`, `TestCheckDelegatedAggregateMismatch`, `TestCheckScheduleMismatch`, `TestCheckAccumulatorInvariantBroken`, `TestCheckPoolSharesMismatch`, `TestCheckPoolOfUnregisteredToken`, `TestCheckIndexMissingKey` and `TestCheckIndexStrayKey` (per index type), `TestCheckNativeJournalSection`, `TestCheckViewInputsMismatch`, `TestCheckKeyAboveE`; `TestCheckCleanStore` (exit 0; EVM checks unchanged - 2D's checker tests re-run); `TestCheckSupplyOverViewInputs` (kept heights verified, others "not kept", exit 1 only when it cannot run); `TestStateDumpListsChangedNativeRecords`; `TestCheckInvariantsAfterEveryConvertedSuite` (the `TestMain` of `blocks` and `services` call `account.CheckInvariantsForTest()` after `m.Run()` and fail the binary on an error).
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./core/stateDB ./account ./blocks ./cmd/checkState ./cmd/checkSupply -run 'TestCheck|StateDump' -count=1` - FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** PASS; the engine GATE; `go vet ./cmd/...`.
- [ ] **Step 5: Full suite and commit** - `AUD5-3F-26 cmd/checkState replaces checkEVMState with the native checks; checkSupply over the view-input records; state dump with the native records`.

---

### Task 27: front ends - wording and views (design 16; W13)  [M]

Display only: the decoders moved in Tasks 14, 19, 21. Depends on those three only.

**Files:**
- Modify: `cmd/webui/handlers/handlers.go` (staking and DEX views and their embedded page), `cmd/website/handlers/staking_handlers.go`, `wallet_handlers.go`, `dex_handlers.go`, `cmd/gui/qtwidgets/staking.go`, `dex.go`, `history.go`, `cmd/explorer/handlers/account_handlers.go`, `validators_handlers.go`, `keyactions/governance.go`
- Test: `keyactions/aud5_3f27_texts_test.go`, `cmd/webui/handlers/aud5_3f27_views_test.go`, `cmd/website/handlers/aud5_3f27_views_test.go`, `cmd/explorer/handlers/aud5_3f27_views_test.go`

**Interfaces:**
- Produces (`keyactions/governance.go`, the one source of the texts): `func RewardsLine(settled, accrued int64) string` = "Rewards: S settled + A accrued = W withdrawable"; `func PoolShareLine(z, total, coin, token int64, symbol string, decimals uint8) string` = "Your pool share: z of Z (p%), worth c QWD + k TOKEN now" (p with two decimals, computed in integers: `z * 10000 / Z`); `const AddLiquidityNote = "taken in the pool's current ratio; the rest stays in your account"`; `const FirstDepositNote = "the first deposit sets the price; 1,000 share units stay locked in the pool"`; `func StakingEventText(e account.StakingEvent) string` for the seven kinds.
- Views: the withdraw-reward form accepts up to W; "History" lists `SHIS` events (paged), no per-block reward rows; add-liquidity amount fields labelled as maxima; withdraw takes shares or a percentage; the explorer's validator page lists stakers through `STKR` (paged, 200 a page). Texts on operators, locks and policies (2C) unchanged. A reply that does not decode is shown as an error, never as a zero position or pool.

- [ ] **Step 1: Write the failing tests**: `TestRewardsLine` (settled 240, accrued 80 base units -> the three figures in QWD with 8 decimals), `TestPoolShareLine` (z = 1,000 of Z = 2,000 -> "50.00%"), `TestStakingEventTexts`; per front end a handler test that feeds a canned `STAK`/`ACCS`/`ADEX`/`SHIS` reply and asserts the JSON fields (`settled`, `accrued`, `withdrawable`, `shares`, `totalShares`, `shareCoin`, `shareToken`, `history[]`) and that a garbled reply yields an error field; `TestNoPerBlockRewardRows` (a source scan of the three front ends for the removed reward-detail fields - the implementer lists the old field names from the handlers before deleting them).
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./keyactions ./cmd/... -run 'RewardsLine|PoolShareLine|StakingEventTexts|aud5_3f27|NoPerBlockRewardRows' -count=1` - FAIL.
- [ ] **Step 3: Implement** (Qt: layouts are the implementer's; `go vet ./cmd/gui/...` where Qt is installed).
- [ ] **Step 4: Run** PASS; `go test ./cmd/... ./keyactions -count=1`.
- [ ] **Step 5: Full suite and commit** - `AUD5-3F-27 front ends: settled and accrued rewards, staking history, pool shares, liquidity forms by ratio and by shares`.

---

### Task 28: root-cost and heavy tests (design Testing "Root cost", 11.2, 20; W14)  [M]

**Files:**
- Create: `blocks/aud5_3f28_root_cost_test.go` (model: `TestRootCostIndependentOfTotalSlots`, `blocks/aud5_2d7_bench_test.go:255`)

- [ ] **Step 1: Write the tests** (they pass or the task reports the measured figure - a failure here is a finding, not something to tune away):
  - `TestNativeRootCostIndependentOfTotal`: a block of 50 transfers between existing accounts at 10^3 accounts and (under `QWID_HEAVY_TESTS=1`) at 10^6: tree hashes (`TreeHashCount`) and backend reads of root + persist within 2.5x of each other; wall time of root + persist under 50 ms at 10^6 (on `MemBackend`; reported, and asserted only under the heavy flag); without the flag the comparison runs at 10^3 against 10^5.
  - `TestRewardWritesAtMostThreeStakingRecords`: a block paying a delegated account with 10^5 stakers (10^3 without the flag) writes <= 3 staking records (1 delegated record, the operator's entry, nothing else).
  - `TestTradeWritesTwoRecords`: a trade in a pool with 10^4 providers writes 2 committed records (pool, trader) besides counters and totals.
  - `TestStartupReadsIndependentOfAccounts`: Task 23's start-up count at 10^3 and 10^5 accounts: equal.
  - `TestViewInputRecordIndependentOfStakers`: the `NW` record's size with 10 and with 10^4 stakers in 3 ids: equal.
  - `TestBreakVoidCostFollowsYoungLocks`: a break with L = 0, 100, 1,000 young masked locks among 10^4 entries: entry writes == L (+ at most 255 delegated records).
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./blocks -run 'aud5_3f28|NativeRootCost|AtMostThreeStakingRecords|TradeWritesTwoRecords|ReadsIndependent|IndependentOfStakers|FollowsYoungLocks' -count=1`, then once `QWID_HEAVY_TESTS=1 ... -timeout 30m`; record hashes, reads, milliseconds and peak RSS for Task 29's CLAUDE.md figures.
- [ ] **Step 3: Full suite and commit** - `AUD5-3F-28 root cost independent of the number of accounts, stakers and providers: measured (figures in the message)`.

---

### Task 29: documentation (design "Documentation", "Rollout", "Known limits after 3F"; W14)  [M]

**Files:**
- Modify: `CLAUDE.md`, `README.md` (grep first for `checkEVMState`, `StoreAccounts`, snapshot wording, DEX `withdrawQWD`, staking detail wording), `docs/genesis-procedure.md`, `docs/superpowers/specs/2026-12-05-audit-1205-verification.md` (row NETWORK-07, line 246, and the note at line 16)
- Not touched: `docs/sale-runbook.md` (no change), `docs/releases/`, `docs/chain-tag-vectors.md`, `genesis/config/genesis.json`, the whitepaper (the owner's)
- Test: `genesis/aud5_3f29_docs_test.go`

- [ ] **Step 1: Write the failing test** `TestDocsNameOnlyExistingThings`: CLAUDE.md and README mention none of `cmd/checkEVMState`, `PersistEVMStateOrDie`, `StoreAccounts`, `StoreStakingAccounts`, `StoreDexAccounts`, `CheckSnapshotsLoadable`, `StakingDetailsRetentionBlocks`, `UseMemEVMBackendForTest`, `ReadStakingSnapshotNear`, `withdrawQWD`; both mention `cmd/checkState`, `NV`, `NT`, `NW`, `HK`, `PersistStateOrDie`, `HistoricalView`, `DexMinimumLiquidity`, "3F-1"; every `go run ./cmd/<x>` named in CLAUDE.md is an existing directory.
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./genesis -run TestDocsNameOnlyExistingThings -count=1` - FAIL.
- [ ] **Step 3: Write.** CLAUDE.md, section by section:
  - Build & Run Commands: `cmd/checkState` replaces `cmd/checkEVMState` (same flags and exit codes); `checkSupply` over the kept `NW` heights ("not kept" for older ones); the heavy-test line gains Task 28's command.
  - Database Prefix System: `NV` (type + key -> record; committed types 0x01-0x08 with their names, local 0x40 and 0x80-0x84), `NT`, `NW`, `HK` IN; `AC`, `SA`, `DA` OUT; `EU` (2D body + native section), `EM` (E, both roots, both root references, F); `SC` unchanged.
  - State-size invariants: rewritten - no snapshots, no staking details, no fold, no `LAST` meta keys; counters in record 0x40; history `HS`/`HR`/`HK`.
  - "EVM state and persist points" becomes "State and persist points": one batch for the whole state (`blocks.PersistStateOrDie`), the write rule and existence rule in two sentences each, failure policy (read fault local, write failure fatal with the new texts), rewind (`RewindState`), failed live block = discard, start-up (bounded reads), operator steps (a)-(f) with the tool's new name and WITHOUT "a native snapshot failed to store"; the lock order; `UseMemStateBackendForTest`.
  - Block header commitments: `StateRoot = H(bytes("native") || bytes(nativeRoot) || bytes("evm") || bytes(evmRoot))`, `ComputeStateRoot()` without a height; the staking commitment = delegated records and entries; the maturity schedule; `HistoricalView` in the fork-gate paragraph (replacing `ReadStakingSnapshotNear`), ruling R23 restated on `stateHeight`.
  - Rewards: the accumulator (scale 2^64, settlement rounds down, fractions return through `rem`), fees paid to nobody, the operator's cut, the worked example (3 and 4 base units, 100 a block, 20%, 7 blocks: 240 / 320 / 140; before 3F 238 / 315 / 147), attester payee rule.
  - Staking: pacing memory and `ExpirePacing`; sender rule with the staking-entry clause; genesis stake matured at once.
  - DEX: shares, `DexMinimumLiquidity` 1000, operations 2 and 5, operation 6 retired, shape refused in `Verify` vs state as a paid skip, trades on recorded reserves (donations move no price).
  - RPC: ACCT/DETS, STAK, ACCS, ADEX layouts, `SHIS`, `STKR`, VALS unchanged; one decoder per reply in `account`.
  - Network Constants: staking-detail retention removed; `NativeViewRetentionBlocks` 185.
  - "Known limits of stage 3F": the design's "Known limits after 3F" list (items 1-17), each in the house style, with Task 28's MEASURED figures replacing the modelled ones where measured (say which are still modelled).
  - "Rollout (stage 3F)": fresh genesis together with 3E, no migration, a database of an earlier format is refused at start (`EM` length), every node upgrades together, front ends and tools of this version only, the owner regenerates and signs `genesis/config/genesis.json` (docs/genesis-procedure.md), `cmd/checkState` after the first day.
  - `docs/genesis-procedure.md`: a "Stage 3F" section - genesis writes through the setters, genesis stake is matured at once and has no deposit item, genesis persists `SC`+0 and `NW`+0, totals must equal the supply, the ChainTag changes with `ProtocolVersion` "3F-1" (sign once).
  - Verification table: NETWORK-07 -> FIXED in stage 3F, with the commit range and "root O(changed records x log), measured in Task 28"; line 16's note updated.
- [ ] **Step 4: Run** PASS; `go test ./genesis -count=1`.
- [ ] **Step 5: Commit** - `AUD5-3F-29 docs: native state in the per-key store - prefixes, persist points, state root, accumulator, DEX shares, RPC replies, checkState, known limits and rollout of stage 3F`.

---

### Task 30: end-to-end run of real binaries on a throwaway genesis (merge gate; no code; W15)  [L]

Model: stage 3E's run (`audit/AUD5_3E_E2E_EVIDENCE.md`; the 3E plan's Task 13). Nothing is committed but the evidence file; if a defect shows, STOP, report it, and fix it in a new numbered task (`AUD5-3F-31 ...`) before re-running. Scripts, probes and scratch HOMEs live in the scratchpad, never in the repo.

**Set-up rules (binding):** ONE `unshare -rnm` session; inside it `mount -t tmpfs none /run`, four network namespaces `a`, `b`, `c`, `d` (10.77.0.1-4) on a bridge `br0` in a fifth, one veth per node, `ip link set <veth> down` to partition. Listeners bind fixed ports on 0.0.0.0, so nodes never share a namespace. Never the real HOME, never `pkill`/`killall` (kill by the PIDs the script recorded), never a binary outside the namespaces. Nodes start as in the 3E run: `(echo <pw>; sleep infinity) | script -qfec '$S/bin/mining -log <peers>' /dev/null`; wallets through `pexpect` (`ReadPassword` needs a tty).

**Files:**
- Create: `audit/AUD5_3F_E2E_EVIDENCE.md`
- Never touched: `~/.qwid`, `genesis/config/genesis.json`

- [ ] **Step 1: Build** into `$S/bin` (`S` = a scratch directory): `./cmd/mining ./cmd/generateNewWallet ./cmd/genesisTool ./cmd/explorer ./cmd/checkState ./cmd/checkSupply ./cmd/sendingTransaction`. Probes that need a log line the node does not print (per-block application time, the `NV` read count at start-up) are built with `go build -overlay` from scratch copies - never a repo change; say in the evidence which binary is a probe build.
- [ ] **Step 2: Throwaway genesis.** Four scratch HOMEs `$S/h1..h4`, each `.qwid/.env`: `DELEGATED_ACCOUNT=<1|2|3|1>`, `REWARD_PERCENTAGE=200`, `NODE_IP=10.77.0.<i>`, `NODE_IP_SELF_NONCE=127.0.0.1`, `HEIGHT_OF_NETWORK=0`, `ALLOW_PRIVATE_PEERS=true`. `generateNewWallet -genesis` and `genesisTool keys` in each. From `genesis/testdata/genesis-3e.json`: operator = h1's keys; staking: delegated 1 (h1) and 3 (h3) at `MinStakingForNode`; delegated 2 (h2) at 200,000 QWD (an ATTESTER whose stake makes the bonus q > 0: the 3E run needed 200,000 QWD for q = 90; with 2,000 QWD q rounds to 0); h4 = a DELEGATOR wallet funded by a genesis transaction (no stake at genesis); `date` = now; `genesisTool sign -genesis` with h1's wallet 0; copy to every HOME's `.qwid/genesis/config/genesis.json`; record `genesisTool tag`.
- [ ] **Step 3: Rewards through the accumulator (gate A).** Nodes 1-3 up; h4's wallet opens its account, stakes 5,000 QWD into delegated 1 at about height 20, adds 3,000 at about 120, unstakes 2,000 at about 250; a third-party lock from h1's wallet into h4's entry at about 150; a reward withdrawal by h4 at about 300 and again at about 450. Run to height >= 500. An INDEPENDENT recomputation (`verify.py`, integers only, reading blocks through the explorer `/api/block` and nothing from the node's state): replays `payBlockRewards` of every block from the block's header fields, its attestations and the staking transactions - `acc`, `rem`, `unsettled` per delegated account and `rewards`/`accPaid` per entry - and compares AT EVERY HEIGHT h4's and the operators' `settled` and `accrued` from RPC `STAK` (sampled every block by a poller) with its own figures: equal to the base unit. Also: `Totals` (STAT) + `BlockFee` == `Supply` at every height; fees of the blocks carrying h4's transactions are in `BlockFee`, not in any reward; blocks show `|C| >= 1` and `q > 0`; the attester account's pay per attested block equals `S * m_2 / E_att` for five blocks checked by hand in the file.
- [ ] **Step 4: Operator change and history (gate B).** h4 (or a fifth wallet) stakes with "Intend to be an Operator" in a delegated account where it becomes the candidate: `VALS` shows `pendingOperatorAddress`/`pendingOperatorFrom` (the 8,640-block delay is NOT waited for: the pending record and its restart are the gate); `SHIS` for h4 lists its stakes, unstake, lock received, withdrawals in order; `STKR 1` pages list h4 and the operator.
- [ ] **Step 5: DEX by shares (gate C).** Deploy the token template from h1's wallet; first deposit (operation 2) by h1: pool `Z = isqrt(c*k)`, h1's shares `Z - 1000` (ADEX); a second provider (h4) adds off the pool's ratio: only the in-ratio part leaves its balance (balance delta == c' + fee, token `balanceOf` delta == k'); trades in both directions by a third wallet (`C*K` before <= after, from ADEX); h4 burns half its shares (operation 5): receives `z*C/Z`, `z*K/Z`; an operation-6 order and an operation-2 order with a zero side are REFUSED at submission (RPC `TRAN` reply) and never appear in a block; a buy with a coin limit the pool breaks is in a block, fee paid, pool unchanged. All amounts recomputed in `verify.py`.
- [ ] **Step 6: Fork, journal rewind of native state, kept suffix (gate D).** With stakes, a pending withdrawal and DEX orders in flight, partition node 3 from nodes 1-2 (`ip link set` its veth down); each side builds >= 3 blocks carrying native transactions (transfers creating accounts, a stake, a trade) and - on the side with the attester - attestations with q > 0; heal: the node on the losing branch logs the fork rewind, rewinds THROUGH THE JOURNAL (`RewindState` log line; no snapshot load exists), and all nodes hold the same tip hash and the same `SC` root within 2 minutes; `STAK`/`ADEX`/`ACCT` of the wallets used are equal on all three nodes. THEN the kept-suffix re-application, which 3E's run did not exercise: partition again so that node 3's side is the weaker branch offered to node 1, let node 1 rewind for the fork (`FK` kept-suffix log line), cut the link to the adopted branch's source BEFORE the branch passes node 1's old height, and wait `ForkAdoptionWindow` (5 min): node 1 logs the kept suffix re-applied, its tip returns to the old tip's hash, its `SC` root at that height equals the one it had before the rewind (recorded before the partition), and `checkSupply` later holds over those heights. If the schedule of the first partition already adopted a branch built with q > 0 blocks, say so; else repeat the fork with the attester on the winning side until one adopted block has q > 0.
- [ ] **Step 7: Failed block discarded on the live path (gate E).** A probe build of ONE node's binary (overlay) that corrupts one transaction's application at a chosen height on that node only: its log shows the block refused after it changed state, the reset WITHOUT a rewind (the discard line), no `StateResetFatal`, and the node then adopts the network's block at that height by sync; its roots equal the others' afterwards.
- [ ] **Step 8: Root cost flat while accounts grow (gate F).** A scratch sender creates accounts in bulk (transfers of 1 base unit to fresh addresses, up to the pool and block limits; at least 200,000 accounts if time allows, at least 50,000 otherwise - say which). From the probe build's per-block application time and the persist time lines: the median time of blocks with ~50 transfers at 10^3, 10^4 and at the final account count - within 2x of each other; the persist batch size (log line or database size delta per block) does not grow with the account count; no `AC`/`SA`/`DA` key exists in any database (`ldb`-free check: `cmd/checkState` output or a scratch key scanner).
- [ ] **Step 9: Restart and offline tools (gate G).** Stop every node in turn (SIGINT by recorded PID): the shutdown writes nothing (database unchanged between the last persist log line and exit, by file size and a scratch key count); restart: start-up log shows the tip and continues producing; the probe's start-up counter shows `EM` + at most 300 `NV` point reads with >= 50,000 accounts in the store; start-up wall time before and after the bulk accounts within 2x. On each STOPPED node: `checkState` exits 0 (with `-journal`), `checkSupply` prints the invariant held for every kept height and "not kept" for the older ones. One database copy is then corrupted (one `NV` byte flipped by a scratch tool on a COPY): `checkState` exits 2 naming the key.
- [ ] **Step 10: 3E scenarios repeated in the same run:** difficulty controller figures of heights 1..20 and the mean interval over the last 100 blocks (9-11 s) with two validators; attester paid by stake (Step 3).
- [ ] **Step 11: Evidence and commit** - `audit/AUD5_3F_E2E_EVIDENCE.md`: the commands, log lines (grep output, not paraphrase), heights, hashes, balances, `verify.py`'s summary line per gate (heights compared, mismatches = 0), measured times, the tag, and every deviation from this scenario with its reason; commit `AUD5-3F-30 end-to-end evidence: accumulator rewards checked at every height, DEX by shares, fork with a journal rewind of native state and attestation bonus, kept suffix re-applied, failed block discarded, restart on a bounded key set, checkState and checkSupply, block cost flat while accounts grow`.

---

## Frozen vectors and pinned values

| Value | Test | Created / changed in | Regeneration |
|---|---|---|---|
| `core/stateDB/testdata/smt_vectors.json` | `TestVectors`, `TestVectorFileIsGeneratorOutput` | NEVER changed by this plan | (`-update-smt-vectors`: forbidden here) |
| `account/testdata/native_vectors.json` sections 1-3 (records, tree, state root) | `TestNativeVectors`, `TestNativeVectorFileIsGeneratorOutput` | Task 3 | `go test ./account -run TestNativeVectors -update-native-vectors -v` |
| the same file, sections 4-7 (accumulator, maturity, DEX, lazy break rule) | `TestNativeVectors` | Task 4; FROZEN afterwards | the same flag; sections 1-3 must not move |
| `docs/chain-tag-vectors.md`, `pinnedDigestHex`, `pinnedChainTagHex` | `TestChainTagVectorsDocumentMatchesCode`, `TestChainTagOfPinnedConfig` | Task 24, once | `go test ./genesis -run TestChainTagVectorsDocumentMatchesCode -update-chain-tag-vectors -v` |
| `pinnedEVMSourceHash` | `TestEVMSourcesPinned` | Tasks 9, 11, 13, 20, 23 (each edits `blocks/evaluate.go`) | `go test ./genesis -run TestEVMSourcesPinned -update-evm-source-pin -v`; `EVMRules` unchanged |
| state-root hex of Tasks 9, 10 (`TestStateRootUnchangedByAPI`, `TestGenesisThroughSetters`) | themselves | recorded on the parent commit of each; the tests are DELETED in Task 11, whose records change the root | - |

## Design statements not turned into a task

- The whitepaper's reward and DEX paragraphs (design "Documentation": "the owner's to align") - no task.
- Moving the escrow/multisig pools and the key registry into the store (design 11.7: "the natural next stage") - out of scope, listed in Task 29's known limits.
- `docs/sale-runbook.md` - the design says no change; Task 29 does not touch it.
- The signed `genesis/config/genesis.json` for the 3E+3F network - the owner's action (docs/genesis-procedure.md, Task 29), not a task.
- Streaming `ReferenceRoot` from a sorted file in the checker (design 17, "if it wants the bound lower") - Task 26 keeps it in memory (64 MB at 10^6 leaves) and says so; no task for the streamed form.
- CI generation of anything: none needed in 3F (no liboqs-dependent vector).

## Open points for the controller

1. **Block time in the staking setters (contradiction with the code).** Design section 15 lists `Stake(staker, n, amount, height, operational)`, `Unstake(staker, n, amount, height)`, `StakeLockedFor(..., height, slots)`, `VoidLocks(slots, height)` without a timestamp, and section 14 says genesis `stakeChangedAt` is 0. In the code `StakeChangedAt` and `OperationalSince` are block TIMESTAMPS set from `stakingTime` (`account/stakeAccount.go:262-303`, `:667-722`; `VoidLocks(brokenSlots, height, blockTime)` `:414`), and genesis sets both to `genesis.Timestamp` (`genesis/genesis.go:402-417`, `:544`). The plan keeps the design's names and argument order and ADDS a `blockTime int64` parameter (Task 9), and pins today's values (Task 8 `TestGenesisStateFieldsPinned`, `TestStakeChangedAtAndOperationalSincePinned`). Alternative: make both fields heights - a consensus change the design does not state.
2. **Sign of unstake and withdrawal amounts.** Design 5.3 writes `WithdrawReward(staker, n, x)` with x positive ("require x <= rewards"); today's callers pass the transaction's NEGATIVE amount (`account/stakeAccount.go` `Unstake`, `WithdrawReward`). The plan keeps today's sign at the API (Task 9); the rule is on |amount|.
3. **Genesis staking entries cannot be written with the public setters.** Design 14 says "staking entries (`Stake` at height 0; locks ... `StakeLockedFor`)". Today a genesis entry is operational AND may carry a lock, in one write, and a lock record is ALWAYS present, 0/0 included (`genesisStakingAccount`, `genesis/genesis.go:402`); two own operations at height 0 would meet the pacing rule and a zero lock is not encodable in record 0x04. The plan adds one dedicated setter `account.SetGenesisStake` (Task 10) that goes through the same bookkeeping, records no deposit item and no zero lock. Consequence to confirm: a genesis entry WITHOUT a lock has an empty lock list in 3F (today: one 0/0 lock record) - no rule reads a zero lock, Task 8 pins the readers' answers.
4. **Genesis pays a block reward today.** Design 14: "no reward, no RANDAO commit" at genesis. The code pays the block-0 reward through `ProcessBlockTransfers(genesisBlock, genesisBlock, blocks.GenesisSettlement(reward), ...)` (`genesis/genesis.go:1070-1071`), and `applyRandaoCommit` returns nil at height 0 (`blocks/randao.go:172`). The plan keeps the genesis reward (through the accumulator from Task 16) and pins it (Task 8); dropping it changes the genesis supply equation and needs the owner.
5. **`VoidLocks` and `PromoteDueOperators` results.** The design's listing shows them without results; the code uses `VoidLocks`' `(touched []int, err error)` for the operator marking and `PromoteDueOperators`' `[]int` for `ClearRandCommit` (`blocks/processBlock.go:1308-1325`). The plan keeps the results.
6. **Test hooks beyond the design's list.** `SetDelegatedForTest`, `SetRecoveryBindForTest`, `AllStakingEntriesForTest` and, until Task 20, `SetDexProviderForTest`/`DexProviderForTest` (Task 5): tests set operator, RANDAO and `StakeChangedAt` fields and per-provider DEX balances directly today, and the design's hook list has no way to do that. Also `StakeLocked` (the owner's own lock) stays in the API although the design's listing has only `StakeLockedFor`.
7. **W10's "exhaustive" file list is not.** It omits `cmd/checkSupply/main.go:114-173`, `cmd/scanChain/main.go:132`, `internal/wiredchain/chain.go:211-224` and `run.go`, `cmd/checkEVMState/main.go`, which call functions W10 deletes or renames; and `services/blockCreation.go:222` calls `ComputeStateRoot(height)`, which changes in W7 (Task 15). Task 23 converts them minimally (its pre-flight grep is the authority); the full tool work stays in Task 26.
8. **Task 23 keeps every commit green by a switch, not by five red commits.** The design says the five concerns are five commits "each with its tests" with "no green intermediate point at which state is persisted one way and loaded another". The plan reads this as: commits 1-4 add the store path BESIDE the snapshot path behind Task 22's switch (tests run in store mode), commit 5 flips and deletes - so the full suite is green at every commit. It adds a sixth, mechanical rename commit (23.0) before them. Alternative: flip in commit 1 and accept a red suite until commit 5.
9. **Protocol constants: one late task instead of "in the same task as each constant".** Design 18 / W6 put `ProtocolVersion` "3F-1" and each constant's list line in the task that introduces it. Any change of the list breaks `TestChainTagVectorsDocumentMatchesCode` and `TestChainTagOfPinnedConfig` (`genesis/chainTag_test.go:54-55`) until regeneration, and the instruction is to regenerate pinned values ONCE. The plan parks new exported consensus constants on the coverage test's exclusion map (reason `why3FPending`) and does everything in Task 24, after the switch. Between Tasks 11 and 24 the tree therefore carries 3F rules under the version string "3E-1" (never a runnable network). Alternative: regenerate in Task 11 and again whenever a line is added (3-4 times).
10. **`common.StakingDetailsRetentionBlocks`** is unread from Task 15 but deleted in Task 24 (its list line must go with the single regeneration).
11. **Number of test files.** The design says 114 test files write the maps; grep at b6cd4be finds 110 (93 outside `account`: blocks 60, services 6, nonceService 7, syncService 5, transactionServices 3, rpc/server 5, genesis 4, oracles 1, core/stateDB 1, cmd/genesisTool 1; 17 in `account`). Tasks 6-7 use the scan tests, not the count.
12. **Producer's operator in `payBlockRewards`.** Design 5.2 pays `OperatorAt(n_p, h)`; the code uses the header's `OperatorAccount` (`blocks/processBlock.go:1740`). Equal for a block that passed `producerOperatorRefusal`; Task 16 keeps the header's field (no second read).
13. **The lazy break interval.** Design 7.1's predicate is implemented as "a break b with pendingHeight <= b <= pendingHeight + M - 1 voids" for BOTH the pending commitment pair and the pending policy. Today's two eager walks are written differently (`matured`: `height >= pending + M`, `account/recovery.go:13`; `policyDue`: `height >= pending + M - 1` at the END of the block, `account/policy.go:41`; a break block promotes no policy). Task 4's oracle test decides; if the two do not share the interval at a boundary the implementer stops and reports - the plan does not pick.
14. **DEX: a zero side on operation 2 is ACCEPTED today.** `blocks/evaluate.go:221` skips operation 2 only for a NEGATIVE side; the design's 8.2 says "operation 2 allows a zero side" and refuses it in `Verify` from genesis. Pinned as today's behaviour in Task 8 (`TestDexAddWithZeroSideAllowedToday`) and changed deliberately in Task 20 - listed because it is the one DEX case where 3F refuses what today executes.
15. **DEX account balance vs the pools.** Whether the DEX account's native balance equals or only bounds the sum of `coinPool` is measured in Task 8 and decides the checker's comparison in Task 26; the design leaves it open.
16. **`STAK`/`ACCS` between Tasks 15 and 19.** With `StakingDetails` gone in Task 15, the two replies carry today's entry marshal with an empty details list until Task 19 replaces them (`LegacyStakingReply`): front ends show no per-block reward rows in between. Not a runnable network in between anyway.
17. **`account.UseMemStoreForTest` for packages below `blocks`.** `account` cannot import `core/stateDB`; Task 23 lets the implementer ship a minimal in-memory `KV` inside `account` for those packages (its root is never computed there). Alternative: a constructor registered by a test helper of `blocks`.
18. **`HK` writes and a failed block.** `HK` is written directly like `HS`/`HR` (design 7.4), so events of a failed or rewound block stay on disk above the restored `stakeEvents` counter until overwritten; readers stop at the counter. Task 19 tests the counter and the overwrite; stale tail keys are not deleted (as `HS`/`HR` today).
19. **Oversized tasks.** Task 23 (the switch; indivisible by design), Task 22 (store implementation of every family plus the differential test), Task 15 and Task 11 are each larger than one comfortable review. Possible further cuts: Task 22 by family (three tasks, the differential test growing with each); Task 11 into existence/write rule and indexes/counters/sender rule. Task 6 (60 test files) is large but mechanical and guarded by a name-set comparison.
20. **End-to-end scope.** The operator-change gate checks the pending record only (the 8,640-block delay is about a day); a scheme break with lock voids is not in the run (it needs a vote over a voting window and is covered by unit and differential tests) - say if either must be in the merge gate. The kept-suffix scenario depends on timing (cutting the link before the adopted branch passes the old height); if it cannot be staged with real binaries in three attempts, the evidence file says so and the gate falls back to `services`' kept-suffix tests in store mode (Task 23, commit 3).
21. **Probe builds in the end-to-end run.** Gates E, F and G need log lines or a fault the release binary does not have; the plan uses `go build -overlay` scratch builds as the 3E run did. If the owner wants those lines in the product (a per-block application-time line on the live path, an `NV`-read count at start-up), that is one more small task.
