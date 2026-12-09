# Stage 3F reconnaissance: the native state (accounts, staking, DEX) - store, commitment, persistence, rewind

Base: worktree `feature/audit-1205-stage3f` at dev 7361461 (stage 3E merged). Read-only reconnaissance:
no code changed; the numbers in section I come from throwaway tests that were deleted after the run.
Every claim carries `file:line` evidence from this base. Vocabulary follows stage 2D
(`docs/superpowers/specs/2026-12-06-stage2d-evm-state-design.md`): persist point, E (height of the
stored state), F (journal floor), overlay, undo record, `SC` marker, local fault.

Goal of 3F (owner): accounts, staking accounts and DEX accounts move from "whole maps in memory, a
full snapshot per persist point, a root section hashing everything every block" to the 2D model: a
per-key store over RocksDB, an incremental Merkle commitment costing O(changed x log), an undo journal
for rewinds. Ships with the 3E genesis (fresh database, no migration, no activation height).

Summary of what most constrains the design (detail in the sections):

1. **Blocks are not O(changed) today by construction, independent of storage.** Every block pays the
   producer's reward to EVERY staker of the producing delegated account, recording a staking detail
   even for a zero share (`blocks/processBlock.go:1750`, `:1771-1811`, `recordZero = true`), and each
   counting attestation pays every staker of its account (`:1735`); up to 254 attesting accounts
   (CLAUDE.md "Attestation slots"), so one block can touch every staking entry of the chain. Every DEX
   buy/sell rewrites the balance of EVERY liquidity provider of the pool (`blocks/evaluate.go:543-555`).
   Every block also walks every account and staking entry for the supply invariant
   (`blocks/processBlock.go:1596-1598`). A per-key store alone does not make these O(changed).
2. **The staking detail log is the biggest state, not the accounts.** `Reward` appends one detail per
   staker per block (`account/stakeAccount.go:724-757`), retained 8,640 blocks
   (`common/const.go:451`): 345,697 bytes per staker entry of a producing account (measured, I.1), i.e.
   346 MB per staking shard at 1,000 stakers, written at every persist point; and staking snapshots are
   **never pruned** (bug, C.4, measured). The consensus part of a staker is ~100 bytes plus its deposits
   of the last 36 blocks.
3. **The staking root section depends on the height, not only on the state**: per staker it hashes the
   positive deposits in the window (parentHeight - 36, parentHeight] (`blocks/stateRoot.go:176-181`,
   `account/stakeAccount.go:653-665`), so an entry's committed bytes change when a deposit leaves the
   window with no write to the entry. An incremental tree needs those deposits as their own leaves
   with a scheduled removal, or another commitment of maturity.
4. **Every historical reader of native state needs only per-delegated-account aggregates** (plus, for
   the matured stake, the per-entry deposits of the window): the fork gate, `linkedHeader`, lottery
   evidence and `ProducerEligibleIn` all go through `StakingSnapshot.ViewAt`/`OperatorAt`
   (`account/stakingSnapshot.go:55-105`, `blocks/lottery.go:167-179`, `blocks/lotteryEvidence.go:111,155`,
   `services/syncService/fork_verify.go:142,203-214`). The rewind and start-up need totals
   (`account.SnapshotSupply`, `services/helperReset.go:65-75`) and an `SC` check. No reader needs a whole
   historical account map - except `cmd/checkSupply`'s balance diff (`cmd/checkSupply/main.go:171-185`).
5. **Out-of-band readers see the live maps mid-block today** (RPC under the map RWMutexes only,
   `rpc/server/server.go:886-888,962-964,991-994,1597-1635`; the producer's `LiveView` before it takes
   `BlockMutex`, `services/blockCreation.go:147` vs `:217`; `transactionsDefinition.Verify` reads the live
   account map, `transactionsDefinition/recovery.go:82,133,314,575,595`, `transaction.go:1110`). A
   per-key overlay keeps that behaviour only if every reader goes through the overlay under one lock
   discipline; 2D used `StateMutex` for the EVM and the native maps have three separate RWMutexes.

---

## A. The state today

### A.1 `Account` (`account/baseAccount.go:13-63`)

In memory: `account.Accounts.AllAccounts map[[20]byte]Account` (`account/accountsStates.go:13-20`), guarded
by `account.AccountsRWMutex` (`:20`). Values are copied in and out (value type), so every writer
re-assigns the map entry. The map key is the address; the value carries `Address` again.

| Field | Type | Meaning | Marshal (`baseAccount.go:162-202`) | In root (`blocks/stateRoot.go:84-111`) |
|---|---|---|---|---|
| `Balance` | int64 | native balance | 8 | yes |
| `Address` | [20] | redundant with the key | 20 | no (the key is hashed) |
| `TransactionDelay` | int64 | escrow delay IN FORCE | 8 | yes |
| `MultiSignNumber` | uint8 | multisig threshold IN FORCE | 1 | yes (as i64) |
| `MultiSignAddresses` | [][20] | signers in force | 1 (count byte) + 20 each | yes, counted |
| `TransactionsSender/Recipient` | []Hash | transport only (RPC fills them from `HS`/`HR`) - comment `:19-29` | 8 + 32 each (empty: 8+8) | no |
| `SentCount`, `ReceivedCount` | int64 | lengths of the `HS`/`HR` history index; restored by a rewind so re-applied txs overwrite the index tail (`:30-36`, `account/txHistory.go`) | 8 + 8 | **no**, but node state that a rewind must restore |
| `RecoveryCommit`, `RecoveryPendingCommit` | [20] | recovery commitment, pending one | 20 + 20 | yes |
| `RecoveryPendingHeight` | int64 | shared by the pending recovery and spare commitments | 8 | yes |
| `SpareCommit`, `SparePendingCommit` | [20] | spare key address commitments | 20 + 20 | yes |
| `PendingTransactionDelay`, `PendingMultiSignNumber`, `PendingMultiSignAddresses`, `PolicyPendingHeight` | stage 2C pending policy | 8 + 1 + 1 + 20 each + 8 | yes |

Size: a plain account marshals to **176 bytes**, 200 bytes inside the accounts snapshot (20-byte key +
4-byte length + body); a 3-signer multisig account 236 bytes (measured, I.1). Committed bytes per plain
account in the root: 20 (key) + 16 fixed i64 fields + 5 byte strings, each length-prefixed with 8 bytes
(`rootWriter.bytes`, `blocks/stateRoot.go:308-314`) - ~212 bytes (3E recon section 11).

Recovery commitments mature lazily: `EffectiveRecoveryCommit/EffectiveSpareCommit(height)`
(`account/recovery.go:19-36`) read the pending value once matured; only a scheme break walks all
accounts (`VoidPendingRecoveryCommits`, `:147-163`). Pending policies are promoted eagerly at the end of
their last waiting block (`account/policy.go:146-176`).

Default/empty accounts: nothing ever deletes an account (`grep delete(...AllAccounts` finds none). Many
paths create a zero-balance entry: `SetAccountByAddressBytes` (`baseAccount.go:132-155`, used for the DEX
pseudo-account `blocks/evaluate.go:264`, policy recipients `blocks/processTransaction.go:949,966`, genesis
`genesis/genesis.go:825`), `AddBalance` with any amount including 0 (`blocks/blockAccountState.go:17-29`),
`AddTransactionsSender/Recipient` (`account/accountsStates.go:28-77`), `VoidLocks` credits
(`account/stakeAccount.go:487-502`), and the EVM bridge: `StateAccount.AddBalance` to a fresh address
followed by a revert writes `SetBalance(addr, 0)` (`core/stateDB/methods.go:354-370`,
`core/stateDB/journal.go:62-70`, `SetBalance` creates the entry, `account/accountsStates.go:69-77`). A
zero-balance entry is in the root (count + all fields). There is no native existence rule (2D has one:
a default EVM record has no key). The EVM itself only needs the balance (`Empty`,
`core/stateDB/methods.go:530-533`), so a native existence rule is free to choose.

### A.2 Recovery binds (`account/recovery.go:165-227`)

`Accounts.RecoveryBinds map[[32]byte]RecoveryBind` (`account/accountsStates.go:15-16`), same mutex.
`RecoveryBind{Identity [20], Payload [32], Height int64}`, keyed by `common.RecoveryBindKey(identity,
tag, payload)`. Added by a bind transaction (`blocks/recovery.go:31`), deleted by the reveal
(`:58,88`), pruned after `RecoveryBindExpiryBlocks` = 120,960 (`common/recovery.go:43`) by
`PruneRecoveryBinds`, which walks ALL binds EVERY block (`account/recovery.go:216-227`, called from
`blocks/recovery.go:180`). Marshalled after the accounts in the same snapshot (`accountsStates.go:99-107`):
92 bytes each. In the root: own section `recovery-binds`, sorted, every field
(`blocks/stateRoot.go:112-121`). Bound: one per bind transaction (fee-paid), up to 5,000 per block x
120,960 blocks.

`AccountsType.Height` (`accountsStates.go:17`) is marshalled (`:108`) but never set by any writer (only
decoded, `:175`): always 0.

### A.3 Staking (`account/accountsStakingStates.go:12-35`, `account/stakeAccount.go:13-43`)

In memory: `account.StakingAccounts [256]StakingAccountsType` (`accountsStakingStates.go:35`) - one per
delegated id 0..255 (id 0 unused by consensus readers, `delegatedView.go:125`), guarded by
`account.StakingRWMutex` (`account/helper.go:20`). Plus node-local: `operatorTouched [256]bool` and
`stakersBefore [256]map` (`account/operator.go:20-29`, per-block operator triggers), and
`stakingGeneration` (`account/delegatedView.go:51-59`, bumped by every mutation and wholesale replacement).

Per delegated account (`StakingAccountsType`): `AllStakingAccounts map[[20]byte]StakingAccount`,
`StakeChangedAt` (block timestamp of the last total change, top-128 tie-break), `Operator`,
`PendingOperator`, `PendingSince` (stage 2C), `RandCommit [32]`, `RandCommitHeight` (GOV-03). Marshal:
count + per entry (address, length-prefixed body) + 8 + 20 + 20 + 8 + 32 + 8 (`accountsStakingStates.go:38-58`).
Map iteration order in `Marshal`: the snapshot bytes are not canonical (irrelevant: not hashed).

Per staker entry (`StakingAccount`, `stakeAccount.go:13-37`):

| Field | Meaning | In root (`stateRoot.go:155-181`) |
|---|---|---|
| `StakedBalance` | staked coins | yes |
| `StakingRewards` | unpaid rewards (withdrawn by a negative-amount tx to 256..511) | yes |
| `LockedAmount[]`, `ReleasePerBlock[]`, `LockedInitBlock[]` | lock schedules, parallel slices | yes, each counted |
| `LockSender[]`, `LockSlots[]` | payer and slot mask per lock (stage 2C) | yes, counted |
| `DelegatedAccount [20]` | redundant with the shard index | yes |
| `Address [20]` | redundant with the key | key hashed |
| `OperationalAccount`, `OperationalSince` | operator signal and its block time | yes |
| `LastStakeHeight` | own pacing (36 blocks) | yes |
| `StakingDetails map[int64][]StakingDetail` | per height: `{Amount, Reward, LastUpdated}` | **only** the positive `Amount`s at heights in (parentHeight-36, parentHeight], summed per height (`MaturityWindowDeposits`) |

Details are written by `stake` (`stakeAccount.go:281-294`), `Unstake` (`:700-713`, negative amount),
`Reward` (`:735-756`, a detail with `Reward` and `LastUpdated: time.Now().Unix()` - wall clock, node-local
by design, excluded from the root, `stateRoot.go:26-30`), `WithdrawReward` (`:780-794`, also `time.Now()`),
`returnDeposit` on a lock void (`:514-546`), genesis (`genesis/genesis.go:529-536`, key 0). Each write
calls `pruneStakingDetails` (`:54-88`), which folds keys older than `StakingDetailsRetentionBlocks` =
8,640 (`common/const.go:451`) into key 0 - **and iterates the whole detail map on every call** (O(detail
keys) per reward). Entries are never deleted: an unstake to 0 keeps the entry (`stateRoot.go:135-139`;
`grep delete(...AllStakingAccounts` finds none).

Sizes (measured, I.1): entry without details/locks 97 bytes; with one detail 137; plus one lock 182;
**with 8,640 detail keys (a staker of a producing account after one day) 345,697 bytes**.

Locks: `LockedRemainder(i, h)` is computed from the schedule (`stakeAccount.go:138-154`), so release needs
no write; a fully released lock leaves the slices only at the owner's next unstake (`unstakeRefusal`,
`:317-339`) or a void.

How many stakers per delegated account: unbounded. A stake transaction must carry at least
`MinStakingUser` = 1,000 QWD (`common/const.go:57`, `blocks/processTransaction.go:865,1040`), but the entry
stays after an unstake, so entries accumulate: capital C can create C/1,000 QWD entries per 36 blocks
(pacing per entry, `stakeAccount.go:308-313`) and they stay forever. Total supply 2.3e17 base units
(`common/const.go:19`) allows ~2.3 million simultaneously funded entries.

### A.4 DEX (`account/dexAccount.go:9-21`, `account/accountsDexStates.go:13-18`)

`account.DexAccounts.AllDexAccounts map[[20]byte]DexAccount` keyed by token contract address, guarded by
`account.DexRWMutex`. `DexAccount{Balances map[[20]byte]CoinTokenDetails, CoinPool, TokenPool, TokenPrice,
TokenAddress}`; `CoinTokenDetails{CoinBalance, TokenBalance}` per liquidity provider. Marshal: 3 x 8 + 20
+ count + 36 per provider (`dexAccount.go:36-61`; measured: 52 bytes empty pool, 36 bytes per provider).
Root: section `dex`, per pool sorted, `CoinPool`, `TokenPool`, `TokenPrice` (informational, CLAUDE.md),
then per provider sorted both balances (`stateRoot.go:186-203`; `TokenAddress` is not hashed). The DEX
pool's COINS live in the native balance of the DEX pseudo-account (`blocks/evaluate.go:264,502-512`); its
tokens in the token contract (EVM). Pools are never deleted.

### A.5 Other state in package `account` and around it

- Transaction history index `HS`/`HR` (`account/txHistory.go:28-39`): written directly to RocksDB during
  block application (`appendTxHistory`, `database.MainDB.Put`, outside any persist batch); a rewind
  restores the counters and the next application overwrites the index tail (CLAUDE.md "State-size
  invariants"). Not in the root.
- Pending-policy index (`account/policy.go:207-250`): node-local set of addresses with a pending policy,
  identity-checked against the account map (rebuilt when the map is replaced, `:215-234`). Not in root.
- Operator triggers and `stakersBefore` (A.3), `stakingGeneration`, `viewsBuilt`,
  `snapshotTotalsComputed` counters: node-local.
- Chain state that is NOT in package `account` and NOT in the state root (outside 3F's brief, listed so
  the designer decides consciously): the escrow and multisig pools (`EP`, `MP`, journal `EJ`,
  `common/const.go:360-370`; CLAUDE.md: "the escrow and multisig pools are chain state"); the key
  registry (`PR`, `PK`, `PJ`, `PB`, `PS`, `PC`); the token registry is in the EVM store (2D).

---

## B. The state root

### B.1 `ComputeStateRoot` end to end (`blocks/stateRoot.go:47-205`)

`ComputeStateRoot(parentHeight)` takes `StateMutex` exclusively (`:48-50`), asks the EVM store for its
root (`computeStateRootLocked`, `:56-62`), then `computeStateRootWithEVMRoot` (`:69-79`) streams ONE
Blake2b-256 over `writeNativeSections` then `section("evm") || bytes(evmRoot)`. Encoding
(`rootWriter`, `:303-339`): `bytes(b)` = u64 BE length || b; `i64(v)` = 8 bytes BE; `bool` = i64 0/1;
`i64s` = count || values; `section(s)` = `bytes(s)`. Prefix-free (AUD-FINAL M1).

Native sections, exactly:

1. `section("accounts")`, under `AccountsRWMutex.RLock` (`:83-122`): `i64(len(accounts))`; for every
   account, sorted by address (`sortedAddrKeys`, `:341-348`, an O(n log n) sort each root): `bytes(key)`,
   `i64 Balance`, `i64 TransactionDelay`, `i64 MultiSignNumber`, `i64 len(MultiSignAddresses)`,
   `bytes(each)`, `bytes RecoveryCommit`, `bytes RecoveryPendingCommit`, `i64 RecoveryPendingHeight`,
   `bytes SpareCommit`, `bytes SparePendingCommit`, `i64 PendingTransactionDelay`,
   `i64 PendingMultiSignNumber`, `i64 len(PendingMultiSignAddresses)`, `bytes(each)`,
   `i64 PolicyPendingHeight`. Excluded: `Address`, history slices, `SentCount`, `ReceivedCount`.
2. `section("recovery-binds")` (same lock, `:112-121`): count; per bind sorted by key: `bytes(key)`,
   `bytes Identity`, `bytes Payload`, `i64 Height`.
3. `section("staking")`, under `StakingRWMutex.RLock` (`:124-184`): `i64(number of delegated ids with at
   least one entry)`; per such id ascending: `i64 id`, `i64 StakeChangedAt`, `bytes Operator`,
   `bytes PendingOperator`, `i64 PendingSince`, `bytes RandCommit`, `i64 RandCommitHeight`,
   `i64 len(entries)`; per entry sorted by address: `bytes key`, `i64 StakedBalance`,
   `i64 StakingRewards`, `i64s LockedAmount`, `i64s ReleasePerBlock`, `i64s LockedInitBlock`,
   `i64 len(locks)`, per lock `bytes sender` + `i64 slots`, `bytes DelegatedAccount`,
   `bool OperationalAccount`, `i64 OperationalSince`, `i64 LastStakeHeight`, then
   `MaturityWindowDeposits(sa, parentHeight, 36)` as count + (height, amount) pairs ascending
   (`:176-181`; `account/stakeAccount.go:653-665`). Excluded: rewards/withdrawal details, deposits
   outside the window, the key-0 aggregate, `LastUpdated`. A delegated account with no entry is skipped
   entirely - including its operator/RANDAO fields (`:135-142`, safe only because entries are never
   deleted; a design that deletes empty entries must revisit this).
4. `section("dex")`, under `DexRWMutex.RLock` (`:186-203`): count; per pool sorted: `bytes key`,
   `i64 CoinPool`, `i64 TokenPool`, `i64 TokenPrice`, `i64 len(Balances)`, per provider sorted
   `bytes owner`, `i64 CoinBalance`, `i64 TokenBalance`.
5. `section("evm")`, `bytes(evmRoot)` (`:76-77`).

The three native locks are taken one after the other, not together: a writer could slip between
sections. Every root caller holds `common.BlockMutex` (producer `services/blockCreation.go:217-222`;
`VerifyStateRoot` inside block application; persist; rewind; start-up), so in practice no block writes
meanwhile; RPC writers do not exist.

Height dependence: the root over unchanged maps differs between `parentHeight` values (deposits leave
the window). The root is a function of (state, parentHeight).

### B.2 Callers and how often

| Caller | Height hashed | When |
|---|---|---|
| producer `services/blockCreation.go:222` | lastBlock's | once per candidate (every second the node wins) |
| `VerifyStateRoot` (`stateRoot.go:215-230`), from `CheckBlockAndTransferFunds` `blocks/processBlock.go:1550` | block - 1 | every block applied (live, sync, kept suffix) |
| `PersistEVMState` (`blocks/evmState.go:54-62`) -> `SC`+h | h | every persist point (every live block, every sync batch end, every 20 kept blocks, genesis) |
| `RewindEVMState` (`evmState.go:161-189`) | target | every rewind (incl. reset after a failed block) |
| start-up `VerifyStateCommitWithEVMRoot` (`stateRoot.go:369-382`, from `services/helperLoadBlockchain.go:97`) | candidate | once per start-up candidate |
| state dumps `dumpStateIfAsked` (`stateRoot.go:249-297`) | h-1 | mismatch, or every block with `QWID_STATE_DUMP_DIR` |
| `internal/wiredchain/chain.go:313`, `run.go:165-168` | test harness | |

So a live block costs at least two full native roots per node (verify of h over state h-1, persist of
h), and the persist root of h is the verify root of h+1 (same state, same parentHeight = h): it could be
cached (3E recon section 11, option (a)). Not `LiveProducerRefusal`: it compares roots only by calling
`VerifyStateRoot` on refusal (CLAUDE.md, ruling R15).

### B.3 Cost profile

- accounts: O(accounts log accounts) (sort) + O(accounts) hashing. Measured 5.8 ms / 72 ms / 898 ms at
  10^4 / 10^5 / 10^6 plain accounts (I.4).
- recovery binds: O(binds log binds).
- staking: O(entries log entries) + **O(detail keys)**, because `MaturityWindowDeposits` ranges over the
  whole detail map of every entry (`stakeAccount.go:655`). Measured: 1,000 entries without details 0.4 ms;
  1,000 entries with 8,640 detail keys each **71.6 ms**; 100,000 entries without details 58 ms (I.4).
- DEX: O(pools + providers log providers).

---

## C. Persistence

### C.1 Snapshots and keys

| Store | Key | Value | Written by |
|---|---|---|---|
| accounts | `AC` + u64 BE height (10 bytes) | whole `AccountsType.Marshal()` incl. binds (`accountsStates.go:179-196`) | under `AccountsRWMutex.Lock` (exclusive: blocks RPC readers for the marshal) |
| staking | `SA` + height + shard byte 0..255 (11 bytes), and the completeness manifest `SA`+height+`OK` (12 bytes) written last (`accountsStakingStates.go:128-160`) | one `StakingAccountsType.Marshal()` per delegated id | under `StakingRWMutex.Lock`, 257 separate `Put`s, not a batch |
| DEX | `DA` + height | whole `DexAccountsType.Marshal()` (`accountsDexStates.go:90-114`) | under `DexRWMutex.Lock` |
| meta | prefix + `"LAST"` (6 bytes) (`account/heightMeta.go:25-58`) | highest stored height, raised after a store, lowered by the rewind (`SetLastStoredSnapshotHeights`, `:60-67`) | |

Each `Put` is a separate RocksDB write; none is in the EVM persist batch. Sizes: accounts 200 bytes per
plain account (200 MB at 10^6, I.2); staking per shard = sum of entries (346 MB for one shard of 1,000
stakers of a producing account, I.3); DEX 36 bytes per provider.

### C.2 Persist point ordering (stage 2D)

`blocks.StorePersistPoint(h)` (`blocks/persistPoint.go:17-33`): `StoreAccounts(h)`,
`StoreStakingAccounts(h)`, `StoreDexAccounts(h)` (failures only logged unless the caller passes a fatal
handler - genesis does, `genesis/genesis.go:1085`), then `PersistEVMStateOrDie(h)` (`:32`), which
computes the full root and writes the EVM batch with `SC`+h (`blocks/evmState.go:54-84`) and prunes `PJ`.
Callers: live `CommitLiveBlock` (`persistPoint.go:41-56`, from `services/nonceService/onmessage.go:740`),
kept-suffix re-application (`services/forkSuffix.go:455-510`, every `NumberOfHashesInBucket` = 20 blocks
and at the end), genesis (`genesis/genesis.go:1085`); the sync batch end does the same inline and times
it (`services/syncService/onmessage.go:1366-1400`). `MaxBlocksBetweenPersistPoints` = 21
(`common/const.go:406`).

A failed native store leaves that height without a loadable snapshot while `SC`+h is still written; such
a height then fails `CheckSnapshotsLoadable` and is never a rewind target (`persistPoint.go:9-16`).
`Store.Persist(height, extra []KV)` already accepts arbitrary extra keys into its one atomic batch
(`core/stateDB/store_persist.go:351-397`, `d.puts = append(d.puts, extra...)` at `:390`): the native
changes could ride in the SAME batch as the EVM changes and `SC`, which today's design cannot do.

### C.3 Shutdown writes

`cmd/mining/main.go:156-199` defers `StoreAccounts(-1)`, `StoreDexAccounts(-1)`,
`StoreStakingAccounts(-1)` on shutdown (under `BlockMutex`). Accounts and DEX normalize -1 to
`common.GetHeight()` (`accountsStates.go:180-182`, `accountsDexStates.go:96-98`); **`StoreStakingAccounts`
does not** (`accountsStakingStates.go:133-160`): it writes 257 keys under the encoding of height -1 at
every clean shutdown (garbage keys; `raiseLastStoredHeightMeta(-1)` is a no-op). Shutdown snapshots carry
no `SC`, so they overwrite the tip persist point's native snapshots with the same state (harmless only
because the state at shutdown equals that persist point).

Fresh database: `cmd/mining/main.go:119-152` stores empty accounts, DEX and staking (ids 1..255 with
empty maps) at height 0 before genesis runs; genesis then writes its own staking snapshot at 0
(`genesis/genesis.go:548`) and the persist point at 0 (`:1085`).

### C.4 Retention and pruning - staking snapshots are never pruned

`PruneStateSnapshots(tip)` (`account/snapshotRetention.go:112-133`), from `CommitLiveBlock` every
`SnapshotPruneInterval` = 720 blocks (`persistPoint.go:52-54`, `common/const.go:434`), keeps h <= 0,
h >= tip - `SnapshotRetentionBlocks` (4,320), and h % 8,640 == 0 (`:35-50`). It lists keys with
`LoadAllKeys(prefix)` and **skips any key whose length is not prefix + 8** (`:55-67`). Staking keys are
prefix + 8 + 1 (shards) and + 2 (manifest): none is ever listed, so no staking snapshot is ever deleted
by retention. Measured (I.5): after `PruneStateSnapshots(100000)` the accounts snapshot at height 5 was
gone and the staking snapshot at 5 was still stored, with all 515 staking keys (2 heights x 257 + meta)
present. Only the rewind deletes staking snapshots, above its target (`services/helperReset.go:335-340`).
On the live path every block writes 257 staking keys forever. The test file
`account/snapshotPrune_db_test.go` covers only the accounts prefix (`:30-90`). Also: the `SC` markers
are pruned by the same 10-byte rule (`snapshotRetention.go:121`; `SC` keys are 10 bytes, so they are).

Pruning cost: `LoadAllKeys` of each prefix materialises every key of the prefix (O(snapshots)).

### C.5 `CheckSnapshotsLoadable` and the readers of stored snapshots

`account.CheckSnapshotsLoadable(h)` (`account/snapshotLoadable.go:15-31`) decodes the accounts, all 256
staking shards and the DEX snapshot at exactly h into throwaway values (full O(state) decode).
`SnapshotSupply(h)` (`:35-54`) decodes accounts and staking at h and sums balances, stakes, rewards.
`readStakingShards` (`accountsStakingStates.go:188-205`) is the staking decoder used by load, check and
`ReadStakingSnapshotAt`.

### C.6 Start-up load

`cmd/mining/main.go:156-188` loads accounts, DEX and staking from the `LAST` meta (`LoadAccounts(-1)`,
`accountsStates.go:208-236`), then `checkMainChain` (`services/helperLoadBlockchain.go:202-330`) walks
down from min(block tip, E) at most `MaxStartupRewind` (128) heights; for each candidate
`checkBlockConsistencyWith` (`:32-98`) checks the block links, `AccountsStoredAtHeight` and
`StakingAccountsStoredAtHeight`, the supply invariant from the stored snapshots (`SupplyInvariantDelta`,
decoding accounts + staking again), the EVM chain, then LOADS the three snapshots and verifies `SC`
(full native root). So a clean start decodes the tip snapshots twice and hashes once. Cost scales with
the state: 265 ms to decode the accounts snapshot at 10^6 accounts (I.2), plus staking (with day-old
detail logs, hundreds of MB per busy shard, I.3), plus a 0.9 s root.

`LoadAccounts` also runs `migrateTxHistoryLocked` (`txHistory.go:132-167`, walks every account) and
rebuilds the pending-policy index (walks every account), `accountsStates.go:229-233`.

`LoadDexAccounts` falls back to the nearest snapshot at or below the height within `MaxStartupRewind`
(`accountsDexStates.go:126-156`); `CheckSnapshotsLoadable` requires one at exactly h
(`snapshotLoadable.go:79-88`), so the fallback is reached only by `cmd/mining`'s `-1` load.

---

## D. Rewind and historical readers

### D.1 Paths that restore native state

All restore by LOADING whole snapshots at a persist point; none replays or undoes native changes.

1. `resetAccountsAndBlocksSyncLocked(height, adopt)` (`services/helperReset.go:199-378`) - the one rewind.
   `consistentRewindTarget(height)` (`:94-143`) walks down from height: a candidate needs
   `AccountsStoredAtHeight` and `StakingAccountsStoredAtHeight` (`:102`), the EVM journal check in one walk
   (`:96,108`), `CheckSnapshotsLoadable` (`:122`), and within 128 blocks the supply invariant from the
   stored snapshots (`:131`). Then the target's schemes and known answers (`:224-246`),
   `keepSuffixBeforeRewind` (`:254`), `LoadAccounts`/`LoadStakingAccounts`/`LoadDexAccounts` (`:261-274`),
   `RewindEVMState` (`:297`, recomputes the full root against `SC`), block removal, `UnregisterPubKeysAboveHeight`,
   `UndoPendingPoolsAbove`, deletion of every native snapshot above the target (`:329-349`), meta lowered,
   Merkle trie, oracle/vote/attestation drops, `NotifyRewind`, `SetHeight`. Every failure after the first
   load is fatal (`:258-260`).
2. `RewindForFork(forkParent, adopt)` (`services/forkSuffix.go:254-281`): the same rewind with the
   kept-suffix record; called from sync (`services/syncService/onmessage.go:892,1008`).
3. Reset after a failed block `ResetAfterFailedBlockLocked(parent, err)` (`services/stateResetFatal.go:28-36`):
   the same rewind to the parent. Callers: live path (`services/nonceService/onmessage.go:719`,
   `applyLiveBlock` `:726-`), sync batch (`services/syncService/onmessage.go:1464,1470`), kept suffix
   (`services/forkSuffix.go:480,484`). On the live path the parent is a persist point, so every failed live
   block costs a FULL native load (O(state)); in a sync batch the target walks down to the batch start.
   The native maps are mutated in place during application, with no undo log, which is why a failed
   block must reload (2D gave the EVM a discardable overlay, `Store.Discard`, `core/stateDB/store.go:211`).
4. `ResetAccountsAndBlocksSync(index - ShiftToPastInReset)` from the sync loop
   (`services/syncService/onmessage.go:973`).
5. Kept-suffix re-application (`services/forkSuffix.go:455-504`): applies blocks forward and persists
   every 20 blocks.
6. Start-up fall-back (`helperLoadBlockchain.go:280-325`, `rewindAtStartup` `helperReset.go:172-179`).

Assumptions: the target is a persist point with all three native snapshots AT that exact height
(accounts/staking by key, DEX by `dexSnapshotAt`), an `SC` marker, and an EVM undo chain from E to it
(`blocks/evmState.go:91-152`). Gaps between persist points are tolerated by walking down.
Depth: `MaxForkRewindDepth` = `MaxStartupRewind` = 128 (`common/const.go:151,393`), retention 4,320 >=
128 + 21 checked at init (`:416-428`). The EVM journal floor F follows the same window.

### D.2 Readers of historical native state

| Reader | What it reads | Heights | Staleness tolerated |
|---|---|---|---|
| fork gate `verifyCompetingBlock` (`services/syncService/fork_verify.go:142-170`) | `ReadStakingSnapshotNear(parent, 36)`: nearest staking snapshot at or <= 36 below the competing block's parent; then `ProducerEligibleIn` (`blocks/lottery.go:167-179`, `ViewAt(h).IsTop128StakingNode`, `.Matured`), A4 `AuthorizeAttestationSignersIn` only when `snap.Height == parent` (`fork_verify.go:157`, `lotteryEvidence.go:151-170`), lottery evidence (`lotteryEvidence.go:97-140`, `ViewAt`, `EAll`, `IsAttester`, `Matured`, requires `s.Height == parent`, `:98`) | parent in [tip - 128, tip]; snapshot in [parent - 36, parent] | up to 36 blocks (then the answer is the snapshot's, `operatorAt` projects pending changes) |
| `linkedHeader` / `verifiedAheadTop` / branch comparison (`fork_verify.go:197-214`, `stakeSnapshots.near(height-1)`) | `NearestStakingSnapshotHeight(height-1, 36)` + `ReadStakingSnapshotAt` (cached per branch walk) | headers from the fork point up to 36 above our tip (beyond that, nothing within 36 below - not linked) | 36 blocks |
| `consistentRewindTarget` (`helperReset.go:94-143`) | existence of the three snapshots, decode (`CheckSnapshotsLoadable`), totals (`SnapshotSupply`) | candidates in [height - 128, height], walking lower on refusal | exact height |
| start-up `checkBlockConsistencyWith` (`helperLoadBlockchain.go:32-98`) | existence, totals, full load + root vs `SC` | [tip - 128, min(tip, E)] | exact |
| `rewind`/`RewindEVMState` | full load + root vs `SC` | target | exact |
| `cmd/checkSupply` (`cmd/checkSupply/main.go:96-125,171-185`) | full accounts + staking load at a height; `diffHeights` compares every balance of two heights | any height with a snapshot (dense window + daily checkpoints) | exact; refuses a pruned height and names the nearest |
| `cmd/scanChain` (`cmd/scanChain/main.go:130-137,194`) | the latest accounts snapshot only (escrow delays, check B) | tip | n/a |
| RPC (`ACCT`, `DETS`, `STAK`, `ACCS`, `ADEX`, `VALS`, `RBND`, `rpc/server/server.go`) | LIVE state only; no height parameter | tip (mid-block, G) | - |
| explorer (`cmd/explorer/handlers/*`) | via RPC `DETS`, `ACCS`, `STAT`, `VALS` only (`account_handlers.go:34,55`, `validators_handlers.go`) | live | - |
| `StakingSnapshot.OperatorAt`/`IsTop128StakingNode`/`MaturedStakeInDelegatedAccount`/`IsAttester` (`account/stakingSnapshot.go:55-86`) | the four methods all reduce to `ViewAt` or `operatorAt` | as above | |

Every staking-snapshot reader consumes only what `NewDelegatedView` computes
(`account/delegatedView.go:68-117`): per delegated id the total, `StakeChangedAt`, `operatorAt(height)`
(from `Operator`, `PendingOperator`, `PendingSince`), and `maturedStakeOf(s, id, height-1, 36)` =
sum over entries of max(0, `StakedBalance` - positive deposits in the window) (`stakeAccount.go:605-626`,
per-entry floor, 3E section 0). So a historical record of "the view inputs" per persist point - per id:
total, changedAt, three operator fields, plus, for the matured stake, the sum of balances of entries with
no deposit at heights > snapshot - 36 and the (balance, deposits by height) of entries with such deposits
- answers every historical staking reader. The matured stake asked for a height above the snapshot's
uses only deposits the snapshot holds (window intersected with heights <= snapshot), so the record must
keep the per-entry deposits of the last 36 blocks, not just a per-account sum. No historical reader needs
an account balance, a lock or a DEX pool, except `checkSupply`'s diff.

---

## E. Mutation sites

### E.1 Through a setter in package `account`

Accounts (`AccountsRWMutex`): `SetBalance` (`accountsStates.go:69-77`; callers: EVM bridge
`core/stateDB/methods.go:369,391` and its revert `journal.go:69`), `SetAccountByAddressBytes`
(`baseAccount.go:132-155`), `ModifyAccountToEscrow/MultiSign` (`:86-130`, no production caller found
beyond the account package), `AddTransactionsSender/Recipient` (`accountsStates.go:28-66`; 5 + 1 + 1
callers `blocks/recovery.go:29,52,84,96,113`, `blocks/processTransaction.go:1005,1007`),
`SetPendingPolicy`/`CancelPendingPolicy`/`PromoteDuePolicies`/`VoidPendingPolicies` (`policy.go:103-205`),
`OpenAccountCommitments`/`SetAccountCommitments`/`ConsumeAccountRecoveryCommit`/`VoidPendingRecoveryCommits`
(`recovery.go:94-163`), `AddRecoveryBind`/`DeleteRecoveryBind`/`PruneRecoveryBinds` (`:189-227`), the
`VoidLocks` credits (`stakeAccount.go:483-503`).

Staking (`StakingRWMutex`): `Stake`/`StakeLocked`/`StakeLockedFor` -> `stake` (`stakeAccount.go:214-304`),
`Unstake` (`:667-722`), `Reward` (`:724-757`), `WithdrawReward` (`:759-797`), `VoidLocks` (`:414-506`),
`SetRandCommit`/`ClearRandCommit` (`:986-1011`), `ResetOperatorTriggers`, `RecordTouchedOperatorCandidates`,
`RecordOperatorCandidate`, `PromoteDueOperators`, `RestartPendingOperatorChanges` (`operator.go:54-212`).

DEX (`DexRWMutex`): `SetDexAccountByAddressBytes` (`accountsDexStates.go:179-185`; one caller
`blocks/evaluate.go:560`).

### E.2 Through `blocks` (`blocks/blockAccountState.go:9-36`, `AddBalance`, raw map write under the account lock)

`AddBalance` callers (production): fees and amounts of every transaction kind
(`blocks/processTransaction.go:1012,1059,1080,1105,1114,1158,1162,1169`), escrow settlement
(`:1351,1365`), multisig settlement (`:1464,1475`), hold-fee refund (`:645`), recovery fees
(`blocks/recovery.go:33,59,89,97,135`), DEX coin moves (`blocks/evaluate.go:502,508`).

### E.3 Block application, by phase (`blocks/processBlock.go`)

- transactions (`processBlockTransfers`, `:1204-1269`): `processTransactionAfter` per tx - transfers,
  fees, stakes/unstakes/locks (`processTransaction.go:1040-1072`), reward withdrawals (`:1101`), policy
  set/cancel (`:949-967`, `:1195`), recovery (`blocks/recovery.go`), multisig approvals/settlement; then
  `payBlockRewards` (`:1724-1752`, `distributeReward` `:1771-1811`: one `Reward` per staker with a
  positive balance of the producing account, zero shares included; per attestation payee one `Reward` per
  staker with a positive share), `applyRandaoCommit` (`blocks/randao.go:183`), escrow settlement.
- contracts: `EvaluateSmartContracts` (EVM bridge `SetBalance`; DEX `evaluate.go:430-565`).
- end of block (`endOfBlockMaintenance`, `:1284-1288`): `applyPolicyMaintenance`
  (`blocks/recovery.go:231-243`), `applyRecoveryMaintenance` (`:177-223`: `PruneRecoveryBinds` every block,
  at a break `VoidPendingRecoveryCommits`, `VoidLocks`, `RestartPendingOperatorChanges`),
  `applyOperatorChanges` (`processBlock.go:1308-1315`).
- genesis: raw writes `genesis/genesis.go:497-500,543-546`, `RecordOperatorCandidate` (`:425`),
  `SetAccountByAddressBytes` (`:825`), `ProcessBlockTransfers` + `ApplyGenesisOperatorChanges`
  (`:1071-1075`).

### E.4 Raw map writes (no setter)

Production, outside the decoders: `account/baseAccount.go:101,127,147`, `accountsStates.go:45,66,76`,
`policy.go:122,138,165,190`, `recovery.go:105,127,139,160,198`, `txHistory.go:159`,
`stakeAccount.go:301-302,472,502,719-720,755,794`, `blocks/blockAccountState.go:28,34`,
`blocks/evaluate.go:555` (the provider loop writes the pool's `Balances` map in place before the setter),
`genesis/genesis.go:500,543-544`, wholesale replacements `cmd/mining/main.go:127,136,145`,
`accountsStakingStates.go:178` (load), `internal/wiredchain/chain.go:159,163` (test harness).

### E.5 Count of sites a store API must replace

- Production references to native-state functions/maps outside package `account`: **~250** (`grep -Eo
  "account\.[A-Z]\w*"` minus pure helpers/types: 276 hits, of which ~25 are comments/types), in
  `blocks` (~150: `processTransaction.go` 15 `GetAccountByAddressBytes` + setters, `stateRoot.go` 19,
  `processBlock.go` ~25, `recovery.go` ~25, `evaluate.go` ~10, `blockAccountState.go` 11),
  `rpc/server/server.go` (~30), `services` (~45, mostly persistence/rewind), `transactionsDefinition` (~8),
  `cmd/mining` (~20), `genesis` (~10), `core/stateDB` (5), `cmd/checkSupply`, `cmd/scanChain`, `oracles`,
  `internal/wiredchain`.
- Raw writes inside package `account`: ~20 lines (E.4).
- Tests (`*_test.go`): **114 files** reference a native map; **43 files / 112 lines** write
  `StakingAccounts` directly (assignment to an entry, `StakeChangedAt`, operator/RANDAO fields or the whole
  array), **78 files / 184 lines** write `Accounts` directly, **15 files / 30 lines** write `DexAccounts`
  directly; 41 test files use the setters. Most are in `blocks` (~65 files), `account` (~20), `services`
  (~20), `rpc/server` (5), `genesis` (4).

---

## F. Readers and iteration

| Walk | Code | How often | Per-key store needs |
|---|---|---|---|
| state root accounts/binds/staking/DEX | `blocks/stateRoot.go:82-205` | 2+ per block (B.2) | replaced by the incremental tree |
| supply invariant | `GetSupplyInAccounts` + `GetSupplyInStakedAccounts` (`blockAccountState.go:38-61`) in `CheckBlockAndTransferFunds` (`processBlock.go:1596-1598`) | **every block, consensus check** (64 ms at 10^6 accounts, I.4) | running totals (balances, staked, rewards) maintained by the setters and journalled, or committed in the tree |
| `NewDelegatedView` (`delegatedView.go:68-117`) | every staking entry and, through `maturedStakeOf`, every detail key of every entry | per block (`processBlock.go:87,231,1555`), per producer candidate (`blockCreation.go:147`), nonce service memoised per (height, generation) (`services/nonceService/serviceNonce.go:418`), `LiveProducerRefusal`, oracle authorisation (`oracleProofs.go:369,415`), encryption votes (`encryptionVote.go:534,617`), `IsTop128StakingNode` callers (`serviceNonce.go:289`); snapshots per `ViewAt` | per-id aggregates kept incrementally; matured stake needs the per-entry window deposits (3E parked "view cost O(detail keys)": 70 ms at 1,000 day-old stakers, I.3) |
| `GetStakedInDelegatedAccount(n)` | walks n's entries (`stakeAccount.go:1017-1042`) | twice per block: `producerOperatorRefusal` (`processBlock.go:186`) and every `distributeReward` (`:1775`, producer + each payee) | per-id total; the reward loop needs the staker list unless rewards become lazy |
| `StakedInDelegatedAccount(n)` | walks n (`:1044-1055`) | per nonce (`nonceService/onmessage.go:556`), per price computation (`oracles/oraclesDefinition.go:188`) | per-id total |
| `markOperatorTouched` | walks n's entries once per block per touched id (`operator.go:35-52`) | per staking op | a per-id "stakers before" set or a count of foreign stakers |
| `operatorCandidateOf`, `onlyStakeIsOwn` | walk n (`operator.go:253-276,132-149`) | per touched id per block | an ordered index by (own stake, since, address) per id, or accept O(stakers of touched ids) |
| `VoidLocks` | every entry of every id (`stakeAccount.go:427-480`) | only at a scheme break | a lock index (by init height / slot) or accept a rare O(entries) block |
| `RestartPendingOperatorChanges`, `PromoteDueOperators` | 255 ids (`operator.go:161-212`) | every block (promote) / break | fine (256 records) |
| `PromoteDuePolicies`, `VoidPendingPolicies` | pending-policy index (`policy.go:146-205`) | every block | the index must become persistent or derivable (it is rebuilt by walking all accounts on load, `policy.go:222-234`) |
| `VoidPendingRecoveryCommits` | every account (`recovery.go:147-163`) | at a break only | index of accounts with a pending commitment, or lazy voiding by height |
| `PruneRecoveryBinds` | every bind (`recovery.go:216-227`) | every block | index by expiry height |
| DEX trade provider loop | every provider of the pool (`evaluate.go:543-555`) | every buy/sell | LP shares (pool-level reserves + per-provider share) or accept O(providers) per trade |
| `GetCoinLiquidityInDex` | all pools | unused (commented out, `processBlock.go:1597`) | - |
| `migrateTxHistoryLocked`, pending-policy rebuild | every account | each `LoadAccounts` | gone with snapshots |
| RPC `VALS` | `GetStakedInAllDelegatedAccounts` (all entries) + every entry of every id (`server.go:1592-1635`) | per call (cached a block interval by front ends, CLAUDE.md `keyactions.ReplyCache`) | per-id total and active-staker count |
| RPC `ACCS` | 255 point reads (`server.go:1004-1030`), marshals each entry WITH its detail map | per call | point reads; reply size grows with details |
| RPC `ADEX` | marshals the whole pool with every provider (`server.go:778-787`) | per call | unbounded reply |
| `cmd/checkSupply` | all accounts, all entries | offline | iteration over the store |

---

## G. Concurrency

- `common.BlockMutex` (`common/variables.go:109`): block application (live `nonceService/onmessage.go:294`,
  sync batch `syncService/onmessage.go:1347`, kept suffix `forkSuffix.go:255,321`), rewind
  (`helperReset.go:157,173`), the producer's root (`blockCreation.go:217`), D0 sweep (`poolBodies.go:898`,
  TryLock), shutdown (`cmd/mining/main.go:51`).
- `blocks.StateMutex` (`blocks/evaluate.go:23`, RWMutex): the EVM store - every store call needs it
  exclusively (stage 2D contract); the root and persist hold it; RPC views take it
  (`evaluate.go:972-973`). Native maps are NOT under it.
- `account.AccountsRWMutex`, `StakingRWMutex`, `DexRWMutex`: per-call locking inside setters/getters,
  never across a block. `AddBalance` holds the account lock for its read-check-write (`blockAccountState.go:14-15`).
  `StoreAccounts` holds the account lock EXCLUSIVELY during marshal (513 ms at 10^6, I.2), blocking RPC and
  pool admission readers.
- Readers outside block application, all seeing the live maps, possibly mid-block:
  - RPC `ACCT`, `DETS`, `STAK`, `ACCS`, `VALS`, `ADEX`, `RBND`, `GTBL`/`VIEW` (EVM, `StateMutex`),
    `PUBA` (registry), `STAT` (`rpc/server/server.go`).
  - pool admission (`services/transactionServices/onmessage.go:881`, sender account) and
    `transactionsDefinition.Verify` (`recovery.go:82,133,314,575,595`, `transaction.go:1110`): state checks
    described as "as of the parent" read the live map; during application of a block they see that
    block's partial effects; the block check runs inside application on the parent state as it stands.
  - producer: `LiveView` (`blockCreation.go:147`), `ProducerStakeMatured` (`:138`), filters - all BEFORE
    it takes `BlockMutex` at `:217`; only the root is under the lock.
  - nonce service: `LiveView` memoised by `StakingGeneration` (`serviceNonce.go:418`),
    `StakedInDelegatedAccount` (`onmessage.go:556`), `OperatorAt`.
  - oracles: `StakedInDelegatedAccount` (`oraclesDefinition.go:188`).
  - fork gate: reads stored snapshots only (D.2), never the live maps.
- Consistency needed: consensus readers run inside block application (under `BlockMutex`); node-local
  readers tolerate a mid-block view today (no reader takes `BlockMutex`). A 2D-style overlay that reads
  through to RocksDB with an open window means: (1) every native read becomes a possible local fault
  (`StorageError`), so the native readers outside application need the same guard treatment the
  registry got in 3A (CLAUDE.md, `GuardLocalFault`); (2) if the overlay is shared, out-of-band readers
  see uncommitted writes as today; if it is per-block, readers see the last persist point - a behaviour
  change for RPC (balances lag by one block on the live path, by a batch in sync).

---

## H. What 2D offers for reuse

Reusable as is (generic over tags and leaf values):

- `core/stateDB/smt.go`: the compact sparse Merkle tree - `TreeTags{Leaf, Inner}` (`:37-44`),
  `PathOf(key)` = Blake2b(key) (`:71`), `LeafHash`/`InnerHash` (`:84-101`), `Ref` and its node-local
  encoding (`:138-225`), the `NodeStore` interface (`:227-235`) with its read-your-writes contract,
  `NodeKeySuffix` (`:237-251`), `UpdateTree(t, ns, root, changes)` (`:275-293`), batch update in path
  order, collapse of single-leaf subtrees. Leaf values are 32 bytes, so a native leaf is a record hash
  (as `RecordHash`, `:127-135`). New `TreeTags` values (e.g. 0x06/0x07 accounts, 0x08/0x09 staking, ...)
  and new record-hash tags must not collide with 0x00-0x05 (`:39-51`).
- `smt_reference.go` `ReferenceRoot` (`:21-52`) and the fuzz harness (`smt_fuzz_test.go:223`
  `FuzzTreeAgainstReference`); the frozen vector file `core/stateDB/testdata/smt_vectors.json`
  (regenerated only with `-update-smt-vectors`, `smt_vectors_gen_test.go:4-7`) - native trees would
  add their own vectors, not touch these.
- `Backend` (`backend.go:18-168`: `GetOptional`, `KeysAfter`, atomic `Write`; `MemBackend` with fault
  injection) - generic.
- Failure policy: `StorageError` panic (`methods.go:322`, `mustStore` `:131`), `ErrStoreBroken`
  (`store.go:164`), `ErrRewindRefused`/`ErrJournalStructure` (`store_rewind.go:22,29`),
  `blocks.EVMStateFatal`/`EVMStateFatalStep` (`blocks/evmState.go:42-47`), `ErrLocalStorage`.

EVM-specific (needs generalising or a second implementation):

- `Store` (`store.go:145-160`) hard-codes the EVM shape: per address a record (`recFields`: nonce,
  code hash, token) plus a storage tree with its own nodes (`EN`), code (`EC`), token index (`ET`), one
  contract tree (`EA`), meta `EM` (`storeMeta{height, floor, root, contract}`, `:114-121`), keys from
  fixed prefixes (`:310-327`). A native store has three keyed collections (accounts, staking entries
  keyed (id, address) plus 255 per-id records, DEX pools plus per-(pool, provider) balances) - two-level
  shapes resembling "record + sub-tree" (delegated id -> entries; pool -> providers).
- `Persist` (`store_persist.go:351-397`) and the journal record (`:1-21`, values only: slots, records,
  created codes) encode EVM types; the chunking (`journalChunkBytes` 1 MiB), prev-height chain, floor F
  and `JournalPrunePerPersist` (64) logic is generic in spirit. `Persist(height, extra)` already accepts
  foreign keys into its batch.
- `store_rewind.go` (`PrepareRewind`, `CommitRewind`, `RewindTargets`, `walkChain`, `RootAt`) walks EVM
  records.
- `check.go` (`CheckStore`, 1,003 lines) walks `ES`/`ER`/`EN`/`EA`/`EC`/`ET`/`EU`: a native
  `CheckStore` is a new walker over the same tree helpers.

Two architectural options for the reuse (the designer's call): (i) a second, parallel store
(`NativeStore`) with its own `NM` meta/E/F and `NU` journal, persisted in the same batch as the EVM
store via `extra` - two journals and two E values that must move together; (ii) generalise `Store` to
hold several "trees" (EVM contract tree, accounts tree, staking tree, DEX tree) under one meta, one
journal record per persist point and one E/F - one rewind chain, one `CheckStore`, one fatal policy, but
a larger refactor of 2D code that is consensus-frozen by tests (`TestVectors`, `TestStateOpsMatchReference`).

---

## I. Size of the problem, measured

Machine: AMD Ryzen 9 7900X (24 threads). Go from `/usr/local/go/bin/go`, throwaway tests in `account/` and `blocks/` (deleted). Synthetic data, addresses spread by a
multiplicative hash.

### I.1 Bytes per entry, as marshalled today

| Entry | Bytes |
|---|---|
| plain account (`Account.Marshal`) | 176 (200 in the snapshot with key + length) |
| account with a 3-signer multisig | 236 |
| staking entry, no details, no locks | 97 |
| + one detail key with one detail | 137 |
| + one lock | 182 |
| staking entry with 8,640 detail keys (one reward detail per block for a day - every staker of a producing account) | **345,697** |
| DEX pool without providers | 52 |
| per DEX provider | 36 |

### I.2 Accounts snapshot (`AccountsType.Marshal/Unmarshal`)

| Accounts | Snapshot | Marshal | Unmarshal |
|---|---|---|---|
| 10^4 | 2.0 MB | 5.5 ms | 2.2 ms |
| 10^5 | 20.0 MB | 58 ms | 14 ms |
| 10^6 | 200.0 MB | 514 ms | 265 ms |

Written at every persist point (every live block): 200 MB/block at 10^6 accounts (~20 MB/s), and the
dense window keeps 4,320 of them (~860 GB before compression) plus daily checkpoints.

### I.3 Staking with detail logs (one delegated account, every staker with 8,640 reward details)

| Stakers | `Reward` to all (one block's producer payout) | `LiveView` | shard marshal |
|---|---|---|---|
| 100 | 7.3 ms | 6.7 ms | 34.6 MB in 90 ms |
| 1,000 | 70 ms | 70 ms | **345.8 MB in 1.23 s** |

The shard is written at every persist point and, being a staking snapshot, never pruned (C.4).
`Reward` cost is `pruneStakingDetails`' full map walk per staker.

### I.4 Native root (`computeStateRootWithEVMRoot`, best of 3) and the per-block supply walk

| State | Root | `GetSupplyInAccounts` |
|---|---|---|
| 10^4 plain accounts | 5.8 ms | 0.12 ms |
| 10^5 | 72 ms | 4.5 ms |
| 10^6 | **898 ms** | 64 ms |
| 1,000 staking entries over 255 ids, no details | 0.41 ms (LiveView 0.04 ms) | |
| 1,000 entries with 8,640 detail keys each | **71.6 ms** (LiveView 69.5 ms) | |
| 10^4 entries, no details | 4.9 ms (LiveView 0.25 ms) | |
| 10^5 entries, no details | 58 ms (LiveView 5.3 ms) | |

Consistent with the 3E recon (33 ms at 50k, 154 ms at 200k, 876 ms at 10^6) and the committed
`BenchmarkStateRootNativeSections` (`blocks/aud5_2d7_bench_test.go:276`, 31.6 ms at 50k). For comparison
the 2D EVM root for a 10-slot block is O(changed x log) (`TestRootCostIndependentOfTotalSlots`,
`blocks/aud5_2d7_bench_test.go:255`: ~2x the hashes at 10^6 slots as at 10^3).

### I.5 Staking snapshot retention

`StoreStakingAccounts(5)`, `StoreStakingAccounts(100000)`, `StoreAccounts` at both, then
`PruneStateSnapshots(100000)`: accounts snapshot at 5 deleted, staking snapshot at 5 still present,
515 staking keys in the database (2 x 257 + `LAST`). Confirms C.4.

### I.6 Worst-case native entries one block changes (analysis)

- Plain transfers: floor 30,000 gas (`transactionsDefinition/transaction.go:128-137`), block 150,000,000
  (`common/const.go:241`), so 5,000 transfers, each to a fresh address: **5,000 accounts created**,
  up to 10,000 accounts touched, 10,000 `HS`/`HR` index keys, at a minimum fee of 30,000 base units each
  (gas price >= 1, `transaction.go:574`): ~1.5 QWD per block, 10^6 new accounts in 200 blocks (~33 min)
  for ~300 QWD.
- Rewards: the producer's account pays every staker with a positive balance (zero shares recorded,
  `processBlock.go:1786-1800`), every counting attestation (one per distinct non-producer delegated
  account, at most 254) pays every staker of its account with a positive share (`:1735`). **A block can
  change every staking entry of the chain** (bounded by ~2.3M funded entries by supply).
- Scheme break: `VoidPendingRecoveryCommits` walks every account (`recovery.go:151`), `VoidLocks` every
  staking entry (`stakeAccount.go:427`); changed entries: those with a pending commitment / a young lock
  of the broken slot - up to all of them.
- `PromoteDuePolicies`: the policies set exactly `RecoveryCommitMaturityBlocks` - 1 blocks earlier - at
  most one block's worth (<= 5,000).
- DEX: ~439 orders per block (CLAUDE.md), each rewriting every provider of its pool: up to 439 x
  providers entries.
- `PruneRecoveryBinds`: binds made 120,960 blocks earlier (<= 5,000 deleted; but the walk covers all).

---

## J. Consensus surface and open questions

### J.1 What changes in consensus (all from height 0 of the 3E genesis)

- The state root's native part: today one stream of sections; 3F replaces it. Options: (a) three (or
  four, with binds) tree roots written into the existing outer hash as fixed-size sections
  (`bytes("accounts") || u64(32) || accountsRoot`, ...), like the EVM section; (b) one native tree over
  typed keys (accounts, binds, staking per id, DEX) with a tag per type; (c) per-type trees combined in a
  small top-level record. The outer hash already concatenates sections, so (a) is the smallest change.
- Leaf definitions (what is committed): which account fields (the current set, B.1), whether
  `SentCount`/`ReceivedCount` stay out (they must still be journalled: a rewind restores them, A.1),
  `TokenPrice` and the redundant `DelegatedAccount`/`Address` fields, the staking details (out except
  the window deposits), the existence rule (A.1: does a zero account have a leaf?).
- The maturity-window deposits (B.1, summary 3): they make the commitment depend on the height. Options:
  (1) leaves keyed (id, staker, height) for every positive deposit, deleted at the end of block
  height + 36 by a schedule (cost O(deposits that expire)); (2) commit per entry a fixed-size ring of the
  last 36 per-height deposit sums (rewritten only when it changes, but the leaf still changes when a
  deposit ages out - unless the ring is keyed by height mod 36 and the reader filters by stored height);
  (3) stop committing the window deposits and commit per entry "matured since height" or the last deposit
  heights (a rule change in how maturity is computed). Needs the owner's view on how much the M9 rule may
  change.
- The supply invariant (`processBlock.go:1596-1617`) is a block-validity check computed from walks: keep
  it as a check over incrementally maintained totals (node-local, same verdict) or commit the totals.
- Determinism traps already present: `Reward`/`WithdrawReward` write `time.Now()` into details
  (`stakeAccount.go:744,784`) - harmless only because details are not committed; a store that hashes
  records must hash a consensus projection, not the stored bytes.

### J.2 Questions for the owner (each: options and costs)

Q1. **Reward distribution: per staker per block, or lazy?** Today every block writes every staker of the
producing account and of every attesting account (I.6), so a block's writes are O(stakers), not
O(changed transactions). Options: (a) keep it - the store and journal grow by one record per paid staker
per block (journal per block ~ stakers x record size; at 10^5 stakers ~10 MB per block of journal, ~43 GB
per retention window), root cost O(stakers x log); (b) lazy accumulator (reward per unit of stake per
delegated account, F1/Cosmos-style: a staker's rewards are settled when its entry is touched or withdrawn)
- blocks O(changed), but `StakingRewards` stops being a stored per-staker number, rounding changes (pro
rata per block today), the supply invariant needs the accumulator, RPC/wallets show computed values, and
3E's settlement ("each attestation pays its account pro rata to the account's stakers", ruling R5) must
be re-expressed; (c) pay only the operator per block and let delegators claim (an economic change).

Q2. **Staking detail log.** Consensus needs only `LastStakeHeight` and the deposits of the last 36
blocks; the per-block reward details (345 KB per staker per day) are wallet history. Options: (a) move
the log out of state into a node-local index like `HS`/`HR` (rewind-tolerant, not journalled
values-only); (b) drop reward details entirely and keep only deposits/withdrawals; (c) keep it in the
store (it then dominates the journal and disk). Wallets showing staking history (Qt, web UI, explorer via
`ACCS`) are affected by (a)/(b).

Q3. **DEX provider balances.** Every trade rewrites every provider of the pool (`evaluate.go:543-555`).
Options: (a) keep (O(providers) per trade, bounded only by the number of providers); (b) LP shares - the
pool holds reserves and a total share count, a provider holds shares, balances are computed on read: a
consensus and wallet change (rounding moves from per-provider `dexShareDelta` to share arithmetic).

Q4. **Historical staking state for the fork gate and `linkedHeader`.** Options: (a) keep a dense
per-persist-point "view inputs" record (D.2: per id aggregates + per-entry window deposits; ~256 x 120
bytes + O(recent depositors)) - small, exact for every current reader; (b) versioned keys (key || height)
for staking entries - general but every reader becomes a range scan and pruning is per key; (c) build the
view by undoing the journal into a throwaway overlay (cost O(changes over up to 164 blocks) per fork
check). (a) is the cheapest if the owner accepts that only view questions can be asked of history.

Q5. **Rewind targets and failed blocks.** With an overlay, a failed live block can DISCARD the overlay
(as the EVM does) instead of reloading full snapshots (today O(state) per failed block, D.1 item 3).
This requires every native write of a block to go through the overlay - including `HS`/`HR` index
writes and the escrow/multisig pool journal, which today write to RocksDB directly. Should 3F also bring
those into the batch? (Cost: more scope; benefit: one atomic persist point instead of today's
non-atomic native snapshots + EVM batch + direct index writes.)

Q6. **One store or two** (H): generalise 2D's `Store` (one E/F, one journal, one `CheckStore`, one
rewind chain; touches consensus-frozen 2D code) or a parallel native store persisted in the same batch
(two journals that must agree; duplicated machinery). Either way: one atomic batch per persist point.

Q7. **Existence rule for native records**: zero/default accounts and staking entries deleted (no key,
no leaf) or kept as today (A.1, A.3). Deleting empty staking entries changes `operatorCandidateOf`
inputs (none: it skips non-operational/zero own stake), the `stateRoot` skip of empty ids (B.1 item 3),
and `ACCS`/`VALS` displays; keeping them leaves the entry-creation spam of A.3 permanent.

Q8. **Out-of-band readers' view.** Keep "live, possibly mid-block" (shared overlay, reads under a
native lock) or "last persist point" (readers bypass the overlay). Affects RPC balances, pool admission
and `Verify`'s "as of the parent" reads (G).

Q9. **Snapshots' fate.** Remove the full native snapshots (`AC`/`SA`/`DA`) entirely (then `checkSupply`
needs a store walk at E or a journal-based historical reader, and the daily checkpoints disappear - a
deep rewind below F stays a manual resync, as for the EVM), or keep sparse ones for tools.

Q10. **The escrow/multisig pools and the key registry** are chain state outside the root (A.5). Not in
3F's brief; confirm they stay out.

### J.3 Tools

- `cmd/checkSupply`: today loads full snapshots per height; needs either the store at E plus maintained
  totals, or historical totals per persist point (cheap to record in the meta or the journal record).
- `cmd/scanChain`: reads only the latest accounts snapshot (escrow delays): becomes a store read.
- `cmd/checkEVMState` -> a native `CheckStore` (recompute every native tree from leaves with
  `ReferenceRoot`, nodes, journal chain), or one checker if the store is unified (Q6). Exit codes as today.
- Explorer and RPC lists: `VALS` (all stakers per call), `ADEX` (all providers), `ACCS` (details in the
  reply) need per-id aggregates and bounded replies.

### J.4 Tests that write maps directly

114 test files reference the maps; direct writes: 43 files for staking, 78 for accounts, 15 for DEX
(E.5; the sets overlap). A store API needs a test fixture layer (e.g. `account.SetStateForTest(...)`
over the overlay) and a mechanical migration; `internal/wiredchain` (`chain.go:159-171,224`, `run.go:105`)
builds chains from raw maps and snapshot stores. Determinism/marshal tests
(`account/determinism_marshal_test.go`, `qwid14_snapshot_decode_test.go`,
`qwid15_staking_checkpoint_test.go`, `dexPersistence_test.go`, `snapshotPrune_db_test.go`,
`stakeLastHeightPersistence_test.go`) pin the snapshot formats that 3F removes.

### J.5 Honest estimate

Comparable to 2D (11 tasks) plus the semantic questions 2D did not have. A plausible split, assuming
Q1(b) lazy rewards, Q2(a) detail log out of state, Q3 kept as (a) or (b), Q4(a), Q6 one store:

1. Native record formats and leaf hashes, tree tags, frozen vectors (consensus spec + `ReferenceRoot`
   parity).
2. Store generalisation (or second store): overlay for accounts, binds, staking (per id record + entries),
   DEX (pool + providers); read-through with `StorageError`; read cache.
3. Incremental roots and the new state-root sections; maturity-window deposit leaves with expiry schedule.
4. Persist batch (native + EVM + `SC` in one write), journal records (values-only), retention/floor.
5. Rewind/undo, `RewindTargets` over both, discard on failed block; remove snapshot loads from
   `resetAccountsAndBlocksSyncLocked`, `consistentRewindTarget`, start-up.
6. Running totals (supply), per-id aggregates for `DelegatedView`, historical view-input records for the
   fork gate (Q4).
7. Lazy reward accumulator and the 3E settlement re-expressed (Q1) - consensus, with parity/rounding tests.
8. Staking detail log out of state (Q2); `ACCS`/wallet history.
9. Indexes for end-of-block walks: pending policies (persistent), pending recovery commitments, binds by
   expiry, locks for voids, operator candidate ordering; DEX shares if Q3(b).
10. Mutation-site migration in `blocks`, `genesis`, `cmd/mining`, `core/stateDB` bridge (~250 sites).
11. Readers: RPC (`VALS`, `ACCS`, `ADEX`, `STAK`, `ACCT`, `DETS`), nonce service, oracles, out-of-band lock
    discipline and local-fault guards (G).
12. Tools: native `CheckStore` (or unified), `checkSupply`, `scanChain`.
13. Test migration (114 files) and fixture API; `internal/wiredchain`.
14. Cost tests (root and persist O(changed) independent of 10^3..10^6 accounts, like
    `TestRootCostIndependentOfTotalSlots`), crash/ordering tests per persist site, e2e devnet.

**14-18 tasks**; without Q1(b)/Q2(a) about 12, but then blocks stay O(stakers) and the journal is
dominated by reward details, which defeats the goal for staking.

### J.6 Unsure, and what would settle it

- Whether any wallet or front end depends on `StakingDetails` content from `ACCS`/`STAK` beyond totals:
  grep `cmd/gui`, `cmd/webui`, `cmd/website`, `keyactions/governance.go` for `StakingDetails` (not done
  exhaustively here).
- Whether the per-entry floor of the matured stake (3E section 0) could be computed from fewer inputs
  (e.g. only third-party locks can push an entry below zero, per `maturedStakeOf`'s comment,
  `stakeAccount.go:594-604`) - would shrink Q4(a)'s record and the window leaves.
- Real staker counts on the testnet (one validator, few stakers) vs the adversarial bounds above: the
  design should state which it targets.
- `ModifyAccountToEscrow/MultiSign` (`baseAccount.go:86-130`) appear unused in production (policies go
  through `SetPendingPolicy`); confirm and delete in 3F.
