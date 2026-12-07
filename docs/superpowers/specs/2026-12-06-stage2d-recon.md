# Stage 2D reconnaissance: EVM-02 (implicit view metering) and EVM-08 (EVM state storage and commitment)

Read-only survey of branch `feature/audit-1205-stage2` (HEAD b3d29bb). Every
fact carries file:line in this checkout. The audit rows this recon serves are
`docs/superpowers/specs/2026-12-05-audit-1205-verification.md:89` (EVM-02) and
`:90` (EVM-08), with the notes at `:107-111`, `:118`.

Status of neighbouring rows at HEAD, because 2D builds on them:
- EVM-05 (c) is DONE: the registered-token check now precedes the first
  `GetBalance` (`blocks/evaluate.go:229-240`), the DEX call and views call
  `PrepareAccessList` (`:869`, `:942`), the SSTORE panic is gone
  (`core/evm/operations_acl.go:40-50`), and block application recovers panics
  (`blocks/processBlock.go:1212-1228`).
- EVM-01 is done for RPC views only: `GetViewFunctionReturnsRPC` reverts
  (`blocks/evaluate.go:1078-1083`); the consensus view
  `GetViewFunctionReturns` (`:882-954`) still runs on the live `State` and is
  never reverted.
- EVM-03 is OPEN: `services/helperReset.go:40-50` (see B).
- EVM-06 is OPEN: `common/typesVM.go:69-88` reads the word at `startIndex` as
  the length; the caller passes `0` (`blocks/evaluate.go:570`, `:576`), so the
  ABI offset word (0x20) becomes the length and names are 32 bytes.
- `PERFORMANCE_REVIEW.md` (cited by the verification doc `:112-118`) is not in
  this checkout.

---

## A. The EVM state object

A1. Type and global. `blocks.State` is a value of `stateDB.StateAccount`
(`blocks/evaluate.go:21`), guarded by `blocks.StateMutex sync.RWMutex`
(`:22`); `blocks.VM *vm.EVM` is a package-level EVM reused by block execution
(`:23`, assigned at `:745`, `:857`, `:930`). `InitStateDB` replaces it with
`CreateStateDB()` and `Load(-1)` (`blocks/evaluate.go:145-153`).

A2. `StateAccount` fields (`core/stateDB/methods.go:68-100`):

| Field | Type | Consensus? | Persisted (EV JSON)? | In root? |
|---|---|---|---|---|
| `Accounts` | `map[[20]byte]account.Account` | yes, as an existence set | yes, whole `account.Account` JSON (`persistence.go:18,30`) | KEYS ONLY (`stateRoot.go:184-187`) |
| `Codes` | `map[[20]byte][]byte` | yes | yes, `[]byte` -> base64 (`persistence.go:19,31`) | key + full code bytes (`stateRoot.go:188-192`) |
| `CodeHashes` | `map[[20]byte]common.Hash` | derived (Keccak of code, `methods.go:272`) | yes, hex (`persistence.go:20,32`) | no |
| `StatesHashes` | `map[[20]byte]map[common.Hash]common.Hash` (contract storage) | yes | yes, hex keys/values (`persistence.go:21,33`) | every slot (`stateRoot.go:198-213`) |
| `Nonces` | `map[[20]byte]uint64` | yes | yes (`persistence.go:22,34`) | key + value (`stateRoot.go:193-197`) |
| `States` | `map[common.Hash][]byte` (Keccak preimages) | no | written as omitempty and dropped on load (`persistence.go:23,63-65`) | no |
| `Balances` | `map[[20]byte]map[[20]byte]int64` | none: never written by any code (only `GetCoinBalance`/`SetCoinBalance`, `methods.go:516-532`, which nothing calls) | yes (`persistence.go:24,35`) | no |
| `Tokens` | `map[[20]byte]TokenInfo` | yes (DEX registry) | yes, with `name_b64`/`symbols_b64` (`methods.go:29-66`) | key, raw Name, raw Symbols, Decimals (`stateRoot.go:214-221`) |
| `SnapShotNum` | `int` | no (mirror of `len(journal)`) | no | no |
| `journal` | `[]changeEntry` | transient, per transaction | no | no |
| `logs` | `[]*types.Log` | transient | no | no |
| `suicided` | `map[[20]byte]bool` | transient | no | no |
| `accessAddrs`, `accessSlots` | EIP-2929 warm sets | transient | no | no |
| `refund` | `uint64` | transient, never applied to a fee (`methods.go:284`) | no | no |
| `originStorage` | per-tx slot values at first write (`methods.go:84-87`) | transient | no | no |
| `HeightToSnapShotNum` | `map[int64]int` | node-local | no (JSON tag exists, but `Marshal` uses `persistedStateJSON`) | no |
| `ContractsByHeight` | `map[int64][][20]byte` | node-local | no (same) | no |
| `changedSinceStore` | `bool` | node-local | no | no |

A3. No transient storage (EIP-1153 TLOAD/TSTORE): the interpreter runs the
Merge jump table (`blocks/evaluate.go:669` -> `core/evm/jump_table.go:60-61`),
and `grep TSTORE` finds nothing in `core/` or `blocks/`.

A4. Key/value widths. `common.Hash` is `[32]byte` (`common/types.go:505`);
`common.Address` is a struct whose `ByteValue [20]byte` is the map key
(`common/types.go:305-308`). Storage is 32-byte key -> 32-byte value. Code is
an unbounded `[]byte` (bounded in practice by `ErrMaxCodeSizeExceeded`,
`blocks/evaluate.go:119`). Nonces `uint64`. Token names/symbols are Go strings
holding raw bytes (32 bytes each for ABI-encoded strings, EVM-06).

A5. Mutators and journal (`core/stateDB/methods.go`, `journal.go`):
- `CreateAccount` (`methods.go:160-176`): journals `createAccountChange`
  (`journal.go:81-93`); inserts a zero `account.Account` into `State.Accounts`.
- `AddBalance`/`SubBalance` (`methods.go:204-244`): read and write the NATIVE
  balance via `account.GetBalance`/`account.SetBalance` (bridge, see C6);
  journal `balanceChange` (`journal.go:70-77`), whose revert calls
  `account.SetBalance`. Early return when the value does not change
  (`methods.go:215`, `:238`).
- `SetNonce` (`:252-257`) -> `nonceChange` (`journal.go:97-109`).
- `SetCode` (`:267-273`) -> `codeChange` (`journal.go:112-127`); also sets
  `CodeHashes`.
- `SetState` (`:311-332`) -> `slotChange` (`journal.go:15-32`); records
  `originStorage` on the first write of a slot in the transaction (`:318-328`).
  It ALWAYS stores the value, zero included (`:331`): a slot written to zero
  stays in the map and is hashed. Only reverting the write of a slot that did
  not exist deletes the key (`journal.go:27-29`).
- `Suicide` (`:334-347`) -> `suicideChange`; `FinaliseTx` (`:502-511`)
  deletes code, code hash, ALL storage, nonce and the `Accounts` entry of
  every self-destructed address (not journalled; runs only on success,
  `blocks/evaluate.go:84-91`).
- `AddLog` (`:460-464`) -> `logChange`.
- `AddAddressToAccessList`/`AddSlotToAccessList` (`:416-440`) journal;
  `PrepareAccessList` (`:371-387`) does not.
- `RegisterNewToken` (`:182-189`): NOT journalled; called by block execution
  after the deploy finished (`blocks/evaluate.go:591`); also in the `vm.StateDB`
  interface (`core/evm/interface.go:33`) but no interpreter code calls it.
- `AddPreimage` (`:512-514`): only when `EnablePreimageRecording`
  (`core/evm/instructions.go:249-251`), which is false
  (`blocks/evaluate.go:674`).

A6. Snapshot/revert. `Snapshot()` = `len(journal)` (`methods.go:456-458`);
`RevertToSnapshot(n)` replays the journal backwards to n (`:442-454`). The
journal is cleared before EVERY top-level run by `ResetTransient`
(`:486-495`; called at `blocks/evaluate.go:756`, `:866`, `:939`, `:1077`,
`:1082`), so a snapshot number is only meaningful inside one transaction.
`finishExecution` reverts the whole transaction (`RevertToSnapshot(0)`) when
the native supply moved (`blocks/evaluate.go:84-88`, `journal.go:135-149`).
The EVM's own call-frame snapshots use the same journal (`core/evm/evm.go:177`,
`:351`).

A7. `vm.StateDB` interface the interpreter needs (`core/evm/interface.go:27-77`):
account create/exist/empty, balance, nonce, code (+hash, size), refund,
`GetCommittedState`/`GetState`/`SetState`, suicide, access list, snapshot,
logs, preimage, `ForEachStorage`. `ForEachStorage` iterates a contract's
whole storage map (`methods.go:538-551`); no caller in non-test code
(grep shows only the definition and interface).

A8. Account creation by CALL. `evm.Call` creates the callee when it does not
exist and is a precompile or receives value (`core/evm/evm.go:179-194`). A
zero-value CALL to a precompile (including the QWID oracle precompiles 0x100,
0x101) therefore inserts the precompile address into `State.Accounts` once -
a persisted, hashed change. Deploys create the contract account at
`core/evm/evm.go:432` and set its nonce to 1 (`:434`); the caller's EVM nonce
is incremented in `State.Nonces` (`:415-419`).

A9. No Merkle trie in the node. No `trie` import, no `IntermediateRoot`, no
state `Commit` in non-test code (the only `Commit` hits are RANDAO/recovery
functions). `go.mod:15` requires `github.com/ethereum/go-ethereum v1.15.11`,
but it is imported only by `cmd/saleBot` and `cmd/website/handlers/sale_handlers.go`
(Ethereum-side sale code); its `trie` package exists in the module cache.
`database/blockchaindb.go:60-80` (`InMemoryDBReader.Node`) and
`database/DbRocksDB.go:147` (`GetNode`) are trie-reader leftovers with no
callers.

## B. Persistence

B1. Key and value. `EV` + 8-byte height, LITTLE-ENDIAN
(`core/stateDB/persistence.go:293`, `common/types.go:545-548`;
`common/const.go:285`). Value: `json.Marshal(persistedStateJSON)` of the WHOLE
state (`persistence.go:17-39`): hex-keyed maps of accounts, codes, code
hashes, storage (hex key -> hex value), nonces, balances, tokens.
`encoding/json` sorts map keys, so the bytes are deterministic for a given
state. Written with a single `database.MainDB.Put` (`persistence.go:294`),
not a batch.

B2. Size of one snapshot (by encoding, not measured): a storage slot is
`"<64 hex>":"<64 hex>",` = ~134 bytes; code is base64 (4/3 x code size) plus
its 64-hex hash; each `State.Accounts` entry is a full `account.Account` JSON
(`account/baseAccount.go:14-49`; zero-value fields with `omitempty` skipped,
`address` as a JSON array of 20 numbers). So one snapshot is ~134 x N_slots +
1.33 x total code + ~150-200 B x N_accounts, and Store/Load are O(whole EVM
state) every time.

B3. When written. `CommitEVMStateIfChanged(h)` (`blocks/evaluate.go:172-179`)
stores only when `changedSinceStore` is set. Callers:
- live block: `services/nonceService/onmessage.go:344` (per block, after
  `StoreBlock` `:328` and `StoreAccounts` `:337`, before staking `:348`, DEX
  `:357`, SC marker `:361`);
- sync batch: once per batch, at the batch-end height, in a defer
  (`services/syncService/onmessage.go:1228-1267`, EVM at `:1244`);
- kept fork suffix: `services/forkSuffix.go:444-460` (`storeStateSnapshots`),
  every `NumberOfHashesInBucket` (20, `common/const.go:45`) applied blocks and
  at the end (`:432-438`);
- unconditional `CommitEVMState(0)` for genesis (`genesis/genesis.go:974`,
  `blocks/evaluate.go:159-163`).
Store errors are logged and ignored; the SC marker is still written
(`nonceService/onmessage.go:344-346`, `:361`).

B4. The "changed" mark. `MarkChanged` (`core/stateDB/methods.go:124-126`) is
set BEFORE every DEX token call (`blocks/evaluate.go:451-453`) and every
contract deploy/call (`:559-561`), whether or not the run succeeds or writes
anything. It is cleared only by a successful `Store`/`Load`
(`persistence.go:298`, `:322`). `RevertVMToBlockHeight` sets it when no
snapshot is restorable (`services/helperReset.go:64`).

B5. Highest stored height. NO `EV`+"LAST" meta key (unlike accounts/staking/DEX,
`account/heightMeta.go:22-66`): `LastStoredHeight`/`ClosestStoredHeight`
enumerate every `EV` key with `LoadAllKeys` and take the max
(`persistence.go:345-391`); key order is meaningless because heights are
little-endian (`:348-349`).

B6. Height without a snapshot. `LoadAtOrBelow(h)` loads the closest stored
height <= h (`persistence.go:331-343`). Exactness rests on the invariant that
every height whose block changed the state has a snapshot (`methods.go:90-98`).
That invariant does NOT hold inside a sync batch or a kept-suffix
re-application (snapshot only at the batch end, B3); it is exact only for
heights that are themselves batch ends, which are the heights that also carry
accounts/staking snapshots.

B7. Startup. `cmd/mining/main.go:194` -> `InitStateDB` -> `Load(-1)`
(newest EV key). Then `checkMainChain` walks down from the block tip at most
`MaxStartupRewind` (128, `common/const.go:129`) heights
(`services/helperLoadBlockchain.go:117-140`); `checkBlockConsistency`
(`:25-81`) requires accounts and staking snapshots, the supply invariant, a
DEX snapshot, `State.LoadAtOrBelow(h)` (`:74-79`) and finally
`VerifyStateCommit(h)` (`:80`, `blocks/stateRoot.go:360-373`), which recomputes
the full root and compares it with `SC`+height. Genesis writes no SC marker
(`genesis/genesis.go:959-980`); height 0 is never checked
(`helperLoadBlockchain.go:26-28`, `:127-130`).

B8. Rewind (`services/helperReset.go:171-313`). Order: target chosen by
`consistentRewindTarget` from accounts+staking snapshot existence and the
supply invariant only (`:124-147`, `:181`) - EVM snapshot existence is not
consulted; `LoadAccounts` (`:207`), `LoadStakingAccounts` (`:213`),
`LoadDexAccounts` (`:224`), then `RevertVMToBlockHeight` (`:247`, body `:37-76`):
1. takes the max `HeightToSnapShotNum` value at or below the target and
   `RevertToSnapshot(lastNum)` (`:40-50`) - but the journal holds only the
   last transaction (A6), and replaying its `balanceChange` entries calls
   `account.SetBalance` on accounts JUST loaded from the snapshot (EVM-03);
2. `CleanupContractsAfterHeight` (`:51`; `methods.go:147-158`) deletes
   `Nonces/Codes/CodeHashes` (not storage, `Accounts` or `Tokens`) of
   contracts recorded above the target - `ContractsByHeight` is memory-only,
   empty after a restart;
3. `LoadAtOrBelow(target)` (`:57`) replaces the whole in-memory state; on
   failure the in-memory state is kept and marked changed (`:58-64`);
4. `RemoveStoredAbove(target)` (`:72`; `persistence.go:397-412`), one `Delete`
   per key.
No root/SC check runs after a rewind. SC markers above the target are not
deleted (none of `:251-296` touches `SC`); they are overwritten when the
height is re-applied. `HeightToSnapShotNum` entries above the target are not
removed.

B9. Fork paths. `RewindForFork` keeps removed blocks (`FK`) and re-applies
them with full validation through `applyKeptBlock` ->
`CheckBlockAndTransferFunds` (`services/forkSuffix.go:386-396`, `:401-440`),
re-executing the EVM; a failure resets to the parent
(`:419-425`). The fork gate reads staking snapshots off the live state
(`account.ReadStakingSnapshotNear`, CLAUDE.md) - it reads no EVM state.
`MaxForkRewindDepth = MaxStartupRewind` = 128 (`common/const.go:326`).

B10. Pruning. Every `SnapshotPruneInterval` (720) blocks on the live path
(`nonceService/onmessage.go:373-381`), `State.PruneStored(tip)`
(`persistence.go:452-466`) applies `evmSnapshotsToPrune` (`:420-447`): keep
everything above `tip - SnapshotRetentionBlocks` (4320, ~12 h,
`common/const.go:332`), the earliest snapshot, and the closest snapshot at or
below each `SnapshotCheckpointInterval` (8640, `common/const.go:343`)
checkpoint and the window floor. A height outside the window that is not a
checkpoint then resolves (closest-below) to a state that may be stale.
`PruneStored` runs without `StateMutex` (it touches only the DB).

B11. Journal-derived per-height bookkeeping. `EvaluateSmartContracts`
records `SetSnapShotNum(height, State.Snapshot())` for EVERY successfully
evaluated block, contract activity or not (`blocks/processBlock.go:1031-1039`),
so `HeightToSnapShotNum` grows by one entry per block for the process
lifetime; it also records `RecordContractCreation` for every address returned
by `EvaluateSCForBlock` (`:1036-1038`), which includes CALL targets, not only
deployments (`blocks/evaluate.go:625`, `:637`).

B12. Other EVM-adjacent DB writes per block: output logs `O0`+txhash and
`C0`+txhash -> OptData (`blocks/processBlock.go:1040-1057`;
`common/const.go:281-283`), and the transaction's `OutputLogs`/
`ContractAddress` re-stored into the pool DB (`blocks/evaluate.go:466-467`,
`:607-608`, `:625-629`). None is in the root.

## C. The state root

C1. Definition: `ComputeStateRoot(parentHeight)` = `computeStateRoot`
(`blocks/stateRoot.go:46-225`), one Blake2b-256 stream. Encoding
(`rootWriter`, `:297-333`): `bytes(b)` writes an 8-byte LE length then b;
`i64` 8 bytes LE; `section(s)` = `bytes(s)`; `bool` as i64; `i64s` count then
values. Every variable-length list is preceded by its count (AUD-FINAL M1,
`:293-296`). Maps are walked in byte order of their keys (`sortedAddrKeys`,
`:335-342`; slot keys sorted with `bytes.Compare`, `:203-207`).

C2. Sections in order:
1. `"accounts"` (`:60-88`, under `AccountsRWMutex.RLock`): count; per address
   sorted: address, Balance, TransactionDelay, MultiSignNumber, signer count +
   signers, RecoveryCommit, RecoveryPendingCommit, RecoveryPendingHeight,
   SpareCommit, SparePendingCommit, PendingTransactionDelay,
   PendingMultiSignNumber, pending signer count + signers, PolicyPendingHeight.
2. `"recovery-binds"` (`:89-98`): count; per bind key: key, Identity,
   Payload, Height.
3. `"staking"` (`:101-161`, `StakingRWMutex.RLock`): count of non-empty
   delegated accounts; per id: id, StakeChangedAt, Operator, PendingOperator,
   PendingSince, RandCommit, RandCommitHeight, staker count; per staker
   sorted: address, StakedBalance, StakingRewards, LockedAmount[],
   ReleasePerBlock[], LockedInitBlock[], lock count + (sender, slot mask) per
   lock, DelegatedAccount, OperationalAccount, OperationalSince,
   LastStakeHeight, maturity-window deposits (count + (height, amount)) -
   the only place `parentHeight` is used (`:153`).
4. `"dex"` (`:163-180`, `DexRWMutex.RLock`): count; per token address:
   CoinPool, TokenPool, TokenPrice, provider count + (owner, CoinBalance,
   TokenBalance).
5. `"evm"` (`:182-222`, `StateMutex.RLock`): count + keys of `State.Accounts`
   (values NOT hashed); count + (address, full code bytes) of `Codes`; count
   + (address, nonce) of `Nonces`; count of contracts with storage, then per
   contract: address, slot count, every (slot, value) sorted; count + (address,
   Name bytes, Symbols bytes, Decimals) of `Tokens`.

C3. What the EVM section covers / omits. Covered: existence set, code bytes,
nonces, every storage slot (zero-valued ones included, A5), token registry.
Not covered: `CodeHashes` (derivable), `Balances` (dead field), `States`,
`HeightToSnapShotNum`, `ContractsByHeight`, logs, `OutputLogs`, the values
of `State.Accounts` entries (persisted but unhashed - so `State.Accounts`
values may differ between nodes without detection; they are only read by
`Exist`/`Suicide`, `methods.go:334-358`).

C4. EVM balances. There is no EVM balance store: `GetBalance` reads
`account.Accounts` (`methods.go:245-247`, `account/accountsStates.go:80-84`),
`AddBalance`/`SubBalance` write it (`account/accountsStates.go:70-77`), so
contract and EOA QWD balances are hashed in the `"accounts"` section, not in
`"evm"`. `SetBalance` inserts a map entry for an unknown address
(`accountsStates.go:73-76`); reverting a `balanceChange` to a new address
calls `SetBalance(addr, 0)` (`journal.go:75-77`), which leaves a zero-balance
native account in `account.Accounts` (hashed: the account count and entry).

C5. Callers:
- producer: `services/blockCreation.go:175` (under `common.BlockMutex`,
  `:169-185`), stamped into `BaseHeader.StateRoot` (`:195`);
- validator: `VerifyStateRoot` (`blocks/stateRoot.go:230-245`) at the start of
  `checkBlockAndTransferFunds` (`blocks/processBlock.go:1265`) and of
  `CheckBlockAndTransactions` (`:1106`, no non-test caller);
- SC marker: `StoreStateCommit` (`stateRoot.go:352-358`) after every live
  block (`nonceService/onmessage.go:361`), every sync batch end
  (`syncService/onmessage.go:1262`), kept-suffix stores (`forkSuffix.go:457`);
  `VerifyStateCommit` at startup per checked height (`helperLoadBlockchain.go:80`);
- diagnostics: `dumpStateIfAsked` re-walks the state on a mismatch or with
  `QWID_STATE_DUMP_DIR` (`stateRoot.go:257-291`);
- tests (G).
So the live path computes the full root at least twice per block (verify
before apply, SC marker after), the sync path once per block plus once per
batch, the producer once per candidate.

C6. Cost profile: O(accounts + stakers + DEX providers + EVM accounts + total
code bytes + total slots) per call, plus O(s log s) slot-key sorting and one
`[]common.Hash` allocation per contract (`:203`), plus one 8-byte allocation
per field (`common.GetByteInt64`, `:303`, `:310`). Every call holds
`StateMutex.RLock` for the whole EVM walk (`:183-222`). The audit's benchmark
note: "State-root allocations (17.4 MB, 600k allocs at 50k accounts)", still
applies, EVM part carries the full rehash
(`docs/superpowers/specs/2026-12-05-audit-1205-verification.md:118`).

C7. Consumers that depend on the root's shape:
- header: `BaseHeader.StateRoot common.Hash` (`blocks/baseBlock.go:26-30`),
  fixed 32 bytes at offset 149..181 of the header encoding
  (`baseBlock.go:178`, `:192`, `:291`, `:314`), signed by the producer
  (`GetBytesWithoutSignature`, `:170-181`), in `BlockHeaderHash`/`BlockHash`;
- genesis: block 0's StateRoot is `GenesisConfigDigest`, not a state root
  (`genesis/genesis.go:95-110`), read back by `genesis/chainTag.go:56-75` for
  the `GB` handshake (`services/syncService/serviceSync.go:89`);
  `VerifyStateRoot` skips height 0 (`stateRoot.go:231-233`);
- SC marker values (`stateRoot.go:357`) - node-local, recomputed at startup;
- no RPC, explorer or `cmd/` tool reads `StateRoot` (grep of `cmd`, `rpc`,
  `www` finds only the comment at `cmd/mining/main.go:115`).
A new commitment must still fold into this one 32-byte field.

## D. Readers/writers of contract storage and code outside the interpreter

D1. RPC (`rpc/server/server.go`):
- `GTBL` (`:660-692`): `balanceOf(addr)` on token `coin` through
  `GetViewFunctionReturnsRPC` with the tip block as context;
- `LTKN` (`:694-711`): copies `State.GetAllRegisteredTokens()` under
  `StateMutex.RLock` and JSON-encodes it (consumers rely on `name`/`symbols`
  string keys, `methods.go:23-28`);
- `VIEW` (`:724-757`): `m.Height` selects only the BLOCK CONTEXT
  (`LoadBlock(m.Height)`, `:733`); storage is always the live tip state.
- `ADEX` (`:713-722`) reads the DEX account (not EVM).
`GetViewFunctionReturnsRPC` (`blocks/evaluate.go:1036-1089`): gas
`RPCViewGasLimit` 1,000,000 (`common/const.go:94`), at most
`RPCViewConcurrency` 2 in flight (`:97`, `evaluate.go:1019`, `:1037-1042`),
own EVM, journal reverted and transient state reset on every exit
(`:1078-1083`).

D2. Block execution (all in `blocks/evaluate.go`): DEX token call
`EvaluateSCDex` (`:808-880`), token-registration views and `GetBalance` (E),
`registeredToken`/`DexOrderRefusal` read `State.Tokens` (`:338-359`),
`EvaluateSCForBlock` re-reads `State.Tokens` (`:492-501`).

D3. Pool admission and block check read `State.Tokens` via `DexOrderRefusal`
(`services/transactionServices/onmessage.go:666`,
`blocks/processTransaction.go:307`).

D4. `cmd/scanChain`: `tokensBefore.registered` loads the EV snapshot
closest at or below `height-1` for each DEX order's block
(`cmd/scanChain/main.go:106-132`, used at `:180`, `:209`), and the tip's
registry for check D (`:248-266`) - HISTORICAL reads at arbitrary heights,
via `ClosestStoredHeight`/`Load` on a private `StateAccount`.

D5. Not readers: `cmd/explorer` shows only `tx.ContractAddress`
(`cmd/explorer/handlers/tx_handlers.go:44-45`); `cmd/checkSupply` uses no
EVM state. Wallet UIs reach contract state only through RPC (`GTBL`, `VIEW`,
`LTKN`).

D6. Iterate-ALL-storage consumers today: `ComputeStateRoot` (every slot of
every contract, `stateRoot.go:198-213`), `Marshal`/`Store` (whole state,
`persistence.go:28-39`), `Unmarshal`/`Load`, `FinaliseTx` (deletes a whole
contract's storage map, `methods.go:506`), `ForEachStorage` (no caller),
`dumpStateIfAsked`. No RPC or tool iterates storage.

D7. Tests that build or poke the maps directly (would need porting):
`blocks/audit_1205_evm04_test.go`, `blocks/audit_1205_evm05_test.go`,
`blocks/evm_persistence_test.go` (writes `State.Codes/Nonces/StatesHashes`
at `:19-22`), `blocks/s606_evm_semantics_test.go`,
`core/stateDB/{audit_preimage,methods,persistence_gap,persistence,s606_semantics}_test.go`,
`rpc/server/audit_dispatch_test.go`, `services/helperResetEVM_test.go`,
`services/transactionServices/audit_1205_evm05_test.go`.

## E. Block execution of contracts and the implicit views

E1. Order in `checkBlockAndTransferFunds` (`blocks/processBlock.go:1230ff`):
header signature (`:1259`), `VerifyStateRoot` (`:1265`), producer checks
(`:1273`), `CheckBlockTransfers` (`:1279`, the gas sum, E6),
`EvaluateSmartContracts` (`:1287`) - all EVM work - then supply check,
pubkeys, merkle tree, `ProcessBlockTransfers` (native fees/transfers,
~`:1338`), tx store batch (`:1354-1378`).

E2. `EvaluateSCForBlock` (`blocks/evaluate.go:387-644`) walks the block's
transactions in order; skips escrow/multisig senders (`:413-420`), recovery
addresses and commitments (`:423-425`); delegated recipient > 512 = DEX order
(`:426-541`); other delegated recipients skipped (`:542-544`); OptData-bearing
non-delegated = `EvaluateSC` (`:562`), deploy when recipient is empty
(`:767-773`), call otherwise (`:774-781`).

E3. Implicit views, all via `GetViewFunctionReturns` (`:882-954`), each with
gas `uint64(common.MaxGasUsage)` = 13,700,000 (`:944`; `common/const.go:31`),
`StaticCall` on the live `State`, not reverted, journal reset first
(`:939`), callee warmed (`:942`):
- token-shaped deploy (`IsTokenToRegister`, a byte search of the INITCODE for
  the five selectors, `:956-974`), only if the deploy succeeded (`:565`):
  `name()` (`:566-571`), `symbol()` (`:572-577`), `decimals()` (`:578-588`),
  each with `bl` (the applied block) as context;
- DEX order, inside `GenerateOptDataDEX` (`:209-335`), after the
  registered-token check (`:232-235`): `GetBalance(token, sender)` (`:237`)
  and `GetBalance(token, dexAccount)` (`:270`). `GetBalance` (`:976-1012`)
  does a `LoadBlock(common.GetHeight())` from the DB per call (`:982-994`) -
  during application that is the PARENT block, so the view's BlockNumber/Time
  differ from the token-registration views'.
None of this gas is declared or counted (`MinGasUsage`,
`transactionsDefinition/transaction.go:95-103`, adds `DexTokenCallGas` only).

E4. Failure handling of views today:
- `name`/`symbol` error -> empty string, still registered (`:568-577`);
- `decimals` error -> `decimals = 0` with `decimalsOK` still true, so the
  token IS registered with 0 decimals (`:584-592`); a decoded value outside
  0..18 is not registered (`:589-596`; `blocks/dexMath.go:79-85`,
  `MaxTokenDecimals`);
- `GetBalance` error (revert, out of gas, beyond int64) -> order skipped,
  fee already paid (`:237-240`, `:270-273`, `:436-446`).
Out-of-gas in a view is an ordinary error (`vm.ErrOutOfGas`), deterministic.

E5. DEX token call: `EvaluateSCDex` with gas `DexTokenCallGas` 210,000
(`:871`; `common/const.go:90`); an EVM execution error skips the order
(`:456-462`), any other error drops the tx and fails the block (`:463-464`).
Contract deploy/call: gas = exactly the declared `GasUsage`, clamped to
`MaxGasUsage` (`evmGasBudget`, `:680-690`); EVM execution errors keep the tx
as failed (`:599-613`); leftover gas is not refunded (`:623-624`).

E6. Gas accounting:
- floor: `Verify` requires `GasUsage >= MinGasUsage()` and
  `<= MaxGasUsage` for regular transactions
  (`transactionsDefinition/transaction.go:535-546`); `MinGasUsage` = 100 x
  len(OptData) + 100 x len(Pubkey) + 30,000 (+ `DexTokenCallGas` for DEX)
  (`:95-103`); wallets declare `GasUsageEstimate` = 10x the floor for EVM
  transactions, capped at `MaxGasUsage` (`:108-117`,
  `EVMGasEstimateHeadroom` `common/const.go:101`);
- block check: `CheckBlockTransfers` sums declared `GasUsage`, rejects a
  single tx above `MaxGasUsage` and a sum above `MaxGasUsagePerBlock`
  (`blocks/processBlock.go:694-711`); `MaxGasUsagePerBlock` =
  5000 x 30,000 = 150,000,000 (`common/const.go:39`) - CLAUDE.md's
  "13,700,000 per block" is the per-transaction cap;
- fee: `GasPrice x GasUsage` declared (`transaction.go:139-149`);
- pool admission: `Verify` (floor/ceiling) and `DexOrderRefusal`
  (`services/transactionServices/onmessage.go:666`); no per-block sum;
- producer: `AssembleCandidate` budgets declared `GasUsage` against
  `MaxGasUsagePerBlock`, skipping what does not fit
  (`blocks/revealLane.go:135-158`). The producer does NOT execute the EVM
  before proposing (no `EvaluateSC*` call outside `blocks/`), so any metering
  it must respect has to be decidable from the transaction alone.
- application: the EVM consumes at most the declared gas; views and
  registration consume up to 13.7M each on top, uncounted.

E7. Check/apply parity (CLAUDE.md "Check/apply parity"): a transaction that
passes `CheckBlockTransfers` must not fail in `ProcessTransaction`; DEX
outcomes that depend on state are skips, not block errors
(`blocks/evaluate.go:436-446`, `:456-462`). A view-gas rule enforced only at
execution must therefore be a skip (registration skipped / order skipped),
and a rule on the declared gas must be added to `Verify`/the check, which
the producer and pool already apply.

E8. SSTORE pricing (Merge rules, `core/evm/eips.go:156`,
`core/evm/operations_acl.go:27-95`, `:218`; `params/protocol_params.go:57-69`):
new slot (original == current == 0, value != 0) = 20,000
(`SstoreSetGasEIP2200`) + 2,100 if cold (`ColdSloadCostEIP2929`); rewrite of
an existing slot 5,000 - 2,100 (+2,100 cold); clearing refunds
`SstoreClearsScheduleRefundEIP3529`; refunds are counted but never applied to
the fee (`methods.go:279-291`). The chain config is
`params.AllEthashProtocolChanges` with chain id 23
(`blocks/evmChainConfig.go:15-19`). Storage growth per QWD: at the minimum gas
price (1) 20,000 gas buys one new slot for 20,000 base units.

## F. Concurrency and the database

F1. `StateMutex` holders:
- exclusive, per EVM run: `EvaluateSC` (`evaluate.go:738`), `EvaluateSCDex`
  (`:848`), `GetViewFunctionReturns` (`:924`), `GetViewFunctionReturnsRPC`
  (`:1068`); short exclusive sections for marks and registration (`:451`,
  `:559`, `:590`), `EvaluateSmartContracts` bookkeeping
  (`processBlock.go:1034`), `CommitEVMState*` (`evaluate.go:160`, `:173`),
  `InitStateDB` (`:146`), `RevertVMToBlockHeight`
  (`services/helperReset.go:38`), startup load
  (`helperLoadBlockchain.go:74`);
- shared: `ComputeStateRoot` EVM section (`stateRoot.go:183`), `LTKN`
  (`server.go:698`), `registeredToken` (`evaluate.go:339`), `:494`.
The mutex is NOT held for a whole block: block-level exclusion is
`common.BlockMutex` (live `nonceService/onmessage.go:321-324` comment, sync
`syncService/onmessage.go:1208`, producer root `blockCreation.go:169`,
rewind `helperReset.go:155-158`). An RPC view can run between two
transactions of a block being applied and sees the intermediate state
(it reverts its own changes).

F2. Database API (`database/DbRocksDB.go`): `Put` (`:247`), `Get` (`:388`),
`IsKey` (`:419`, `GetPinned`), `Delete` (`:444`), prefix scans `LoadAllKeys`
(`:284`), `LoadAll` (`:355`), paged `KeysAfter(prefix, after, limit)`
(`:321`); `Batch` with `Put`/`Delete`/`Count` and atomic `CommitBatch`
(`:173-245`). No `DeleteRange`, no snapshot/iterator-at-snapshot, no
read-your-writes on a batch, no column families. The explorer opens the DB
as a RocksDB secondary (`InitReadOnly`, `:99`). Bloom filters + LRU cache
(`:51-56`).

F3. Atomicity today: only the block's transaction move uses a batch
(`blocks/processBlock.go:1354-1378`) and the kept suffix
(`services/forkSuffix.go:161`, `:174`). State snapshots are separate `Put`s
- accounts, EVM, staking, DEX, then the SC marker last - and crash
consistency relies on the marker (`services/crash_consistency_test.go:1-13`,
`blocks/stateRoot.go:344-351`). `BeginBlockBatch`
(`transactionsPool/poolBodies.go:202-217`) is NOT a DB batch: it only defers
the D0 body sweep to the end of a sync batch / kept-suffix re-application.

## G. Tests and benchmarks pinning current behaviour

- `core/stateDB/persistence_test.go`: `TestStateMarshalRoundTrip` (`:25`),
  `TestStoreAndLoadEVMState` (`:65`).
- `core/stateDB/persistence_gap_test.go`: `TestSnapshotHeightsWithGaps` (`:48`,
  Last/ClosestStoredHeight with gaps), `TestLoadAtOrBelowNothingStored` (`:84`),
  `TestRemoveStoredAbove` (`:97`), `TestChangedSinceStoreLifecycle` (`:123`).
- `core/stateDB/prune_test.go`: `TestEVMSnapshotsToPruneKeepsTheStateOfEveryCheckpoint`
  (`:13`), `TestEVMSnapshotsToPruneNeverDropsWithinWindow` (`:37`).
- `core/stateDB/tokeninfo_json_test.go`: invalid-UTF-8 round trip (`:9`),
  legacy JSON read (`:34`), legacy keys still emitted (`:45`).
- `core/stateDB/audit_preimage_test.go:12` `TestSnapshotCarriesNoPreimages`.
- `core/stateDB/methods_test.go` (journal/revert, access list, native balance
  bridge, refunds: `:19-302`), `core/stateDB/s606_semantics_test.go` (revert of
  create/nonce/code `:10`, committed state `:38`, self-destruct `:60`).
- `blocks/evm_persistence_test.go:12` `TestEVMStatePersistsAcrossReload`.
- `blocks/evm_store_on_change_test.go:15` `TestCommitEVMStateIfChanged`
  (no snapshot without a mark; snapshot after a mark).
- `blocks/audit_1205_evm04_test.go:11` `TestStateRootStableAcrossEVMReload`
  (root equal before Store and after Load with invalid-UTF-8 token names).
- `blocks/audit_1205_web05_test.go`: RPC view gas cap (`:27`), RPC view leaves
  root unchanged (`:69`), busy refusal (`:114`), token template views fit 1M
  gas (`:176`).
- `blocks/stage_b_header_test.go`: `TestStateRootIsDeterministicAndSensitive`
  (`:133`), `TestVerifyStateRootRejectsMismatch` (`:166`).
- `blocks/stateRoot_staking_test.go` (`:68-215`): staking fields of the root,
  map-order independence, producer/validator agreement.
- Root hashes are also compared in `blocks/recovery_test.go:17`,
  `lock_void_test.go:114`, `operator_change_test.go:221,420`,
  `policy_mature_test.go:498,543`, `lock_schedule_test.go:181`,
  `aud5_2c_final_apply_test.go:72,170` (`TestEndOfBlockStepThroughRealBlockApplication`
  `:177`, applies signed blocks with rewind/re-application, stores snapshots
  incl. `CommitEVMState` at `:48`, `:232`).
- `blocks/determinism_test.go:144` `TestStateDeterminismAcrossReplay`.
- `blocks/evm_reset_test.go:20`, `blocks/evm_failure_test.go:15-89`,
  `blocks/sc_endtoend_test.go:91-224` (deploy/mint/transfer on real bytecode,
  token qualification), `blocks/s606_evm_semantics_test.go:14,38`,
  `blocks/evm_balance_test.go:14,51`, `blocks/evm_transfer_test.go:19-128`,
  `blocks/contract_price_lag_test.go:15`, `blocks/evm_hardening_test.go:37-71`,
  `blocks/audit_1205_evm05_test.go:77-207`, `core/evm/audit_1205_evm05_test.go:37`.
- `services/helperResetEVM_test.go`: `TestRevertVMToBlockHeightUsesClosestSnapshot`
  (`:48`, snapshots at 3 and 7, rewind to 5 loads 3 and deletes 7),
  `TestRevertVMToBlockHeightWithoutAnySnapshot` (`:91`).
- `services/state_commit_test.go:57` `TestStartupConsistencyRequiresStateCommit`;
  `services/crash_consistency_test.go:30`
  `TestStartupConsistencyRejectsCrashBeforeDexSnapshot`;
  `services/helperResetRewind_test.go:80-251`; `services/h2_kept_suffix_test.go`.
- Benchmarks: none for state root, EVM persistence or block application
  (`grep '^func Benchmark'` finds only `rlp/` and `common/hexutil/`). The
  only cost figures are in the verification doc (`:116-118`).

## H. Surprises

H1. Zero slots are state. `SetState(k, 0)` keeps the key (`methods.go:331`);
the root hashes it and the slot count includes it (`stateRoot.go:202`,
`:208-212`). Two histories that end in the same logical storage (slot never
written vs. written then zeroed) give different roots. Deterministic, but any
new commitment must decide whether "absent" and "zero" are the same.

H2. `State.Accounts` values are persisted but unhashed (C3); only the key set
is consensus. Precompiles enter that set on the first CALL to them (A8).

H3. A change without a mark is possible. The DEX `GetBalance` views run
before `MarkChanged` (`evaluate.go:237`, `:270` vs `:451-453`); a view that
CALLs a precompile creates a hashed `State.Accounts` entry (A8, EVM-01); if
the order is then skipped (`:436-446`) the block never marks the state, so no
snapshot is written for it and a later `LoadAtOrBelow` can restore a state
whose root differs. Token-registration views run after the deploy's mark
(`:559-561` before `:567`), so they are covered.

H4. Marks without a change: every DEX order that reaches execution and every
OptData-bearing contract transaction marks the state (`:451`, `:559`), even
when it reverts, so blocks with only failed calls still write a full snapshot
(audit interim proposal, verification doc `:90`).

H5. Store-on-change exactness breaks inside sync batches and kept-suffix
re-application (B6): EVM snapshots exist only at batch ends there. Rewind
targets are batch ends (accounts/staking snapshot heights), so rewinds stay
exact; `cmd/scanChain`'s per-height historical reads (D4) are not exact for
intermediate heights of a synced range, nor for pruned heights (B10).

H6. EVM-03 persists: the rewind replays the last transaction's journal
(`balanceChange` -> `account.SetBalance`) on top of the freshly loaded
account snapshot (`helperReset.go:207` then `:247` -> `:50`). No root check
follows a rewind (B8).

H7. Reverted value transfer leaves a native account (C4): the native account
count in the root can change because of a reverted EVM call.

H8. EVM state and account state are written separately (F3); an EVM `Store`
error is logged and the SC marker is still written (B3). If that happens the
in-memory state stays marked, so the NEXT changed height stores it, and a
rewind to the failed height would load a stale EVM snapshot with no check.

H9. Determinism of encodings: map iteration never reaches the hash (sorted,
C1); `encoding/json` sorts map keys; token names/symbols now travel as base64
(`methods.go:37-66`), fixed in AUD5-EVM-04; `[20]byte` fields of
`account.Account` encode as JSON number arrays. `CodeHashes` is persisted but
recomputable; a mismatch between `Codes` and `CodeHashes` after a load would
go unnoticed by the root (only `Codes` is hashed) while `EXTCODEHASH` reads
`CodeHashes` (`methods.go:259-261`).

H10. Dead/unbounded fields: `Balances` (never written), `States` (dropped),
`HeightToSnapShotNum` (one entry per block forever, B11), `ContractsByHeight`
(memory-only, records call targets too, B11), `SnapShotNum`.

H11. `GetBalance` (DEX) and the registration views use different block
contexts (parent vs. applied block, E3); contracts reading `NUMBER`/
`TIMESTAMP`/the 0x100 price in `balanceOf` see the parent's values. Block
execution's views use the package-level `VM` (`evaluate.go:930`), the RPC view
its own (`:1072`).

H12. `IsTokenToRegister` searches the initcode bytes, not the deployed code
(`evaluate.go:563-565`, `:956-974`), so the three registration views run for
any deploy whose initcode contains the five 4-byte selectors anywhere.

---

## Constraints a new design must satisfy

1. The header keeps ONE 32-byte `StateRoot` committing to the state after the
   parent (C7); the producer computes it under `BlockMutex` before building
   (`blockCreation.go:169-185`) and validators before applying
   (`processBlock.go:1265`). Any per-contract or per-section commitment must
   fold into that hash, and the accounts/staking/DEX sections (C2 1-4) are
   rehashed in full today regardless of the EVM change.
2. The root is recomputed at least twice per live block and once per synced
   block plus once per batch (C5): an incremental EVM commitment must be
   cheap to read at those points and must be exactly reproducible after a
   restart (startup `VerifyStateCommit`, B7) and after a rewind (B8).
3. Rewind must restore EVM state to any height a rewind can target: up to 128
   blocks below the tip (`MaxForkRewindDepth`, `MaxStartupRewind`), any
   accounts/staking snapshot height chosen by `consistentRewindTarget`, and
   the kept-suffix fork parent (B8, B9). Today this is satisfied only because
   whole-state snapshots exist at every batch-end/live height that changed;
   a per-key layout needs versioning, per-height undo data or periodic full
   snapshots to replace that, and the journal cannot help (per-transaction,
   A6).
4. Sync batches persist state once per batch at the batch end, inside a defer
   that is skipped after a failed block (`syncService/onmessage.go:1228-1267`);
   a per-key layout must accept that cadence (or change it) and must not
   persist a half-applied block (the panic recovery at
   `processBlock.go:1212-1228` and the reset that follows).
5. Crash consistency is the SC marker written last after separate puts (F3);
   startup accepts a height only when the loaded state hashes to the marker.
   A per-key write set must either commit atomically with the other
   snapshots (one `CommitBatch`) or stay behind the marker rule; the DB has
   batches but no `DeleteRange` (F2).
6. EVM native balances are `account.Accounts` (C4), journalled through
   `account.SetBalance`; any EVM overlay must keep reverting them, and the
   accounts section of the root keeps covering contract balances.
7. Retention: dense window 4320 blocks, checkpoints every 8640, pruning every
   720 blocks on the live path (B10). Disk use must stay proportional to state
   plus activity, not to state x changed heights.
8. Determinism: sorted, prefix-free, count-prefixed encoding (C1); byte-exact
   token metadata (H9); a decision on zero slots (H1) and on what of
   `State.Accounts` is consensus (H2) must be made explicitly, since a new
   genesis lets the rule change.
9. EVM-02: the producer does not execute contracts (E6), so view gas that
   must fit `MaxGasUsagePerBlock` has to be charged in the declared gas
   (`MinGasUsage`, checked by `Verify`, the block check, pool and producer
   alike) and enforced at execution as a deterministic cap whose exhaustion
   is a skip, not a block error (E7). Today: 3 views per token-shaped deploy,
   2 per DEX order, 13.7M gas each (E3); a failed `decimals()` view still
   registers the token with 0 decimals (E4).
10. Readers to keep working: RPC `GTBL`/`VIEW`/`LTKN` on the live state (D1),
    `State.Tokens` lookups in pool admission and block check (D2, D3),
    `cmd/scanChain` historical token-registry reads (D4), plus the tests in D7
    and G that reach into the maps.
11. `StateMutex` is held per EVM run, not per block (F1); RPC views interleave
    with block application between transactions and must see a consistent
    (possibly intermediate) state and revert their own effects.

## Open questions for the owner

1. History depth: must EVM state be readable at arbitrary past heights (for
   `cmd/scanChain`, a future explorer, `VIEW` with a height), or only at
   rewind targets within the dense window plus checkpoints? Today `VIEW`'s
   height selects only the block context (D1) and `scanChain` already gets
   approximate answers for pruned heights (H5).
2. Zero slots: should a slot written to zero be deleted (Ethereum semantics)
   in the new commitment, changing which histories give equal roots (H1)?
3. `State.Accounts`: keep it as a hashed existence set, fold it into the
   per-contract commitment, or drop it (balances already live in
   `account.Accounts`, H2/C4)? Should precompile entries (A8) exist at all?
4. Commitment shape: a per-contract storage root (sorted-hash or a Merkle
   structure allowing proofs) folded into the flat stream, or a full trie
   with inclusion proofs for light clients? Proofs are not consumed anywhere
   today (C7).
5. Should the accounts/staking/DEX sections (still full rehash, C6) move to
   incremental commitments in the same new genesis, or stay as they are in 2D?
6. Rewind data: per-height undo logs, versioned keys, or keep periodic full
   EVM snapshots (at batch ends / checkpoints) alongside per-key current
   state? This decides retention cost and how sync batches persist (B3, B6).
7. EVM-02 numbers: the fixed per-view gas caps, whether a token-shaped deploy
   that does not fit is still deployed but not registered, and whether a
   failed `decimals()` view should stop registration (today: registered with
   0, E4). Also whether to fix EVM-06 (string offset) in the same new genesis,
   since registered names change.
8. Should EVM-03 (rewind replaying the journal, H6) and the unrecorded view
   side effects (H3) be fixed as part of the rebuild, or separately?
9. New-slot pricing: keep 20,000 gas per new slot (E8) or raise it as the
   audit's interim suggested, given that storage then costs disk per slot
   rather than per snapshot?
