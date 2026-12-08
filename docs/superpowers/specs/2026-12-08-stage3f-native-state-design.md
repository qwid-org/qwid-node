# Stage 3F: native state in the per-key store - design

Status: design, revised after the builder check (see "Changes after the builder check"), awaiting the owner's approval
Date: 2026-12-08
Base: worktree `feature/audit-1205-stage3f` at dev 7361461 (stage 3E merged), recon 438cddf
Facts: `docs/superpowers/specs/2026-12-08-stage3f-recon.md` (file:line for the code statements below;
"recon A.3" names its section). Model: `2026-12-06-stage2d-evm-state-design.md` ("2D"). Previous stage:
`2026-12-07-stage3e-consensus-rules-design.md` ("3E"). Code lines quoted here were re-read at 438cddf.
Audit row: NETWORK-07.

## Open questions for the owner

None blocks the design: nothing the owner or the controller decided fails as stated. Two calls of
mine change what a user can observe and are the ones to overrule, if any (each with its cost in
"Decisions"): D3 (the DEX liquidity operations: deposits are taken in the pool's ratio, withdrawal is by
shares, operation 6 is retired, 1,000 share units of a pool's first deposit are locked for good) and D9
(rounding dust of rewards goes back to the account's stakers, not to the operator). One ruling of the
controller needed a second clause to keep today's behaviour: the sender rule (section 2.3) accepts, for
an unstake or a reward withdrawal, a sender with a staking entry and no account record, because 3F
deletes a zero-balance account and a staker who staked its whole balance must still get out.

## Intent

The native state (accounts, staking, DEX) costs O(total state) per block today: at 10^6 accounts a
state root takes 898 ms and is computed at least twice per live block, every persist point writes a
200 MB accounts snapshot, a block pays every staker of the producing account and of every attesting
account (one staking detail per staker per block: 345 KB per staker per day), every DEX trade rewrites
every provider of its pool, and every block walks all accounts and staking entries for the supply check
(recon summary 1-3, I.2-I.4). Creating an account costs about 0.0003 QWD (recon I.6: 10^6 accounts for
~300 QWD in 33 minutes). Stage 3F makes a block's root, disk writes and rewind cost depend on what the
block CHANGED, by moving the native state into the per-key store of stage 2D, and removes the three
per-block fan-outs (rewards, staking details, DEX providers) that no storage layout can fix.

## Rollout (owner's decisions)

- Same new genesis as stage 3E: every rule holds from height 0, the testnet restarts from a FRESH
  database. No migration, no activation height, no reading of an old database, no dual format.
- Nobody loses funds or a staking position at the changeover, because there is no changeover of state:
  the old chain's state ends with the old chain (as for 3E), and the new chain's state exists only as
  genesis sets it. Wallet files, identity addresses and website accounts survive as 3E's rollout says.
- What the owner does: the 3E procedure (`docs/genesis-procedure.md` steps 1-4), with one release binary
  carrying 3E and 3F. `genesis.json` gains no field and loses none through 3F. `ProtocolVersion` becomes
  `3F-1` (section 18), so the ChainTag of the 3E-only build and of the 3E+3F build differ for the same
  file: compare tags with the release binary.
- `docs/genesis-procedure.md` changes: "delete the blockchain database" stays the only reset step (no
  snapshot directories exist); the note on DEX (none at genesis) stays; a new paragraph says that staking
  rewards are settled when a staker stakes, unstakes or withdraws and that wallets show "settled +
  accrued"; the operator check after start ("`SC`+0 exists") is unchanged.
- 3E's end-to-end evidence: the difficulty controller, canonical signatures, liboqs known answers,
  spare-replacement spacing, EIP-3860/MODEXP/ECRECOVER and the protocol digest are not touched by 3F and
  stay valid. Everything that reads or writes native state must be RE-RUN on real binaries, and that run
  is the merge gate again (Testing, "End to end").

## Goals / non-goals / anti-goals

Goals.
1. State root, persist write and rewind cost O(records the block changed x log(total)), independent of
   the number of accounts, staking entries and DEX providers.
2. A block changes O(its transactions + 1 per paid delegated account) records: rewards through an
   accumulator, trades through pool reserves, no per-staker or per-provider loop.
3. Disk holds the current state per key plus the undo window; no per-height native snapshot.
4. One atomic write per persist point for the whole state (native + EVM + `SC`), one undo chain, one
   E/F, one offline checker.
5. Every per-block maintenance step is O(items due), each with a schedule every node derives from
   committed state; the exceptions are named with a bound (section 6.5).
6. Start-up reads O(1) native keys.

Non-goals: inclusion proofs for light clients (the tree allows them, nothing serves them); pruning old
accounts by rent; the storage of the escrow and multisig pools, the key registry and the transaction
history index (controller's call f; section 11.7 says what that leaves open); rewinds below the journal
floor F; reading the native state of an old height (only the view inputs of section 10 are kept);
changing any staking, policy, recovery or lock RULE beyond what this document names.

Anti-goals: a state root two honest nodes can compute differently (no wall-clock value, map order,
node-local index or lazily computed field may reach a leaf - a leaf is a function of the record's stored
bytes, and the stored bytes are a function of the chain); any O(total state) work hidden in a per-block
path (section 20 lists every loop that remains and its bound); a wallet-visible loss of funds or of a
staking position at the changeover (there is none: the chain restarts); a node-local storage error that
becomes a verdict on a block; a persist step that can leave the only copy of the state half written; a
second copy of the state that must be kept in step with the first (mirrors are caches of store reads).

## Decisions the owner made (binding)

- O1. Rewards through an ACCUMULATOR per delegated account; a staker's share is settled at its next
  operation or withdrawal (section 5).
- O2. The per-block staking detail log leaves consensus state; history is a node-local index like
  `HS`/`HR`; consensus keeps per staker only what rules read (sections 4, 7.4).
- O3. DEX POOL SHARES (section 8), keeping the stage-1 integer trade math and the 2D token-registration
  and implicit-view rules.
- O4 (earlier). Full rebuild like 2D: per-key store, incremental tree, undo journal for accounts,
  staking and DEX.

## Controller's calls, and where this design departs from them

- a. ONE storage engine, one persist batch, one undo record per persist point, one E/F; EVM roots,
  record bytes and `smt_vectors.json` byte-identical. FOLLOWED (section 1). Nuance: the native key space
  has its own reader/writer lock inside the engine and is not under `StateMutex` (section 12), and the node-local bytes of
  `EM` and `EU` change (fresh database; consensus bytes do not).
- b. Existence rule as in 2D. FOLLOWED per record type (section 2.3), with three stated qualifications:
  an account whose only content is a pending commitment or policy that a scheme break has voided still
  has a key until its next commitment or policy operation and reads as a zero account (section 7.1); a
  staking entry that holds only its pacing memory exists until the window has passed (6.6, D6); the
  sender rule alone asks about the key itself (2.3); node-local counter records have a key and no leaf.
- c. Out-of-band readers read the live state. FOLLOWED (section 12).
- d. Per-height native snapshots dropped, supply from running totals. FOLLOWED (sections 9, 11).
- e. Historical readers served by per-persist-point view inputs. FOLLOWED, with a different content:
  per delegated id the aggregates and an "unmaturing schedule" of at most 37 (height, amount) pairs,
  NOT the per-entry deposits of the window. It answers every reader exactly and is bounded by about 170 KB a
  record whatever the number of stakers (sections 4.3, 10.2).
- f. Pools, key registry and transaction history stay outside the root. FOLLOWED. One qualification:
  the history COUNTERS (`SentCount`, `ReceivedCount`, and the new staking-event count) are records of
  the engine without a leaf - overlaid and journalled, so a rewind restores them as the snapshot load
  did (section 7.4). The index entries themselves stay direct writes outside batch and journal.

## Approaches considered

1. **Per-key store + reward accumulator + pool shares (chosen).** Costs a consensus change in three
   places (reward rounding, staking record content, DEX liquidity semantics) and the migration of ~250
   production call sites and 114 test files to a store API. Buys every goal.
2. **Per-key store, per-block payouts kept, with a cap on stakers per delegated account.** No reward
   semantics change, but a block still writes one record per staker of up to 255 paid accounts: with a
   cap of 1,000 stakers, 255,000 entry writes, ~5 million tree hashes and a ~30 MB undo record per block
   in the worst case, every block; a cap is also a new way to be refused (who is evicted when the 1,001st
   stakes?) and an attacker fills the cap of a victim account with minimum stakes. Rejected by O1.
3. **Incremental hashing cache over today's maps, persistence unchanged** (dirty flags per account, a
   Merkle tree in memory, snapshots as now). Fixes the 898 ms root only. The 200 MB snapshot per block,
   the O(state) load at start-up and at every failed block, the never-pruned staking snapshots and the
   per-staker reward writes stay; the tree would have to be rebuilt from the maps at every start
   (10^6 accounts: ~2x10^6 hashes plus the snapshot decode). Rejected by O4.
4. **A second, parallel native store with its own journal and E** (recon H, option i). Less change to
   2D's code, but two undo chains whose heights and floors must agree at every persist, rewind and
   start-up, two checkers and two fatal policies. Rejected by call a; section 1 shows the one-engine form
   leaves every EVM hash untouched.
5. **Three native trees (accounts, staking, DEX) against one tree with typed keys** - section 3.3;
   one tree chosen.

## Design

### 0. Conventions

- H is unkeyed Blake2b-256 (`common.CalcHashToByte`). `||` concatenates.
- Record values use the NATIVE CANONICAL ENCODING: `u8`; `u16`, `u32`, `u64` little-endian; `i64` =
  the `u64` of its two's complement (as `common.GetByteInt64`, which is little-endian - recon B.1 says
  big-endian, the code says otherwise, `common/types.go:545`); `u128` = 16 bytes little-endian;
  `addr` = 20 bytes; `hash` = 32 bytes. A list is its count followed by its items. A decoder accepts
  exactly what the encoder emits: the whole value consumed, no unknown mask bit, lists in their stated
  order, no item the rules exclude (a zero amount, a duplicate height). Anything else is a decode
  error, which is a local storage fault (section 11.6), never "absent".
- Index keys that must sort by a number hold it big-endian (`u64be`).
- h is the height of the block being applied; "the state after h" is what the next block's
  `StateRoot` commits. W = `MinNumberOfBlocksInStake` = 36. M = `RecoveryCommitMaturityBlocks` = 60,480.
- "Record" = one key and its value in the native key space; "leaf" = its entry in the native tree.

### 1. The engine: a native key space in the 2D store (controller's call a)

`stateDB.Store` (`core/stateDB/store.go:145`) gains ONE component, `NativeSpace`, beside its EVM maps.
The EVM side - `Slot`/`SetSlot`/`RecordOf`/`SetNonce`/`SetCode`/`SetToken`, `EVMRoot`, the storage and
contract trees, their tags 0x00-0x05, `RecordHash`, `TokenHash` - is not edited except where it meets
the journal record and `EM` (below). `TestVectors` over the unchanged `smt_vectors.json`,
`FuzzTreeAgainstReference` and `TestStateOpsMatchReference` are the proof that no EVM hash moved; a
change to that file in a 3F commit is a defect.

#### 1.1 Database layout (node-local)

| Prefix | Key after prefix | Value |
|---|---|---|
| `NV` | type(1) + record key | record value (section 2); never empty |
| `NT` | `NodeKeySuffix` (depth(2) + path prefix, as `EA`) | native-tree node: two child references |
| `NW` | height(8, big-endian) | view inputs of the persist point at that height (section 10.2) |
| `HK` | staker(20) + seq(8, big-endian) | staking-history event (section 7.4); direct writes, like `HS`/`HR` |
| `EM` | (single key) | E, F, evmRoot, contract-tree root reference, **nativeRoot, native-tree root reference** |
| `EU` | height(8, BE) + chunk(4, BE) | undo record: the 2D body **followed by the native section** (1.3) |

`NV`, `NT`, `NW`, `HK` are unused today (`common/const.go:246-381`: the only `N` prefix is `NN`, the
transaction Merkle nodes; no `HK`). `AC`, `SA`, `DA` and their `LAST` meta keys are RETIRED: nothing
writes or reads them, and the constants are deleted so a stray use does not compile. The test that all
prefixes in `common/const.go` are distinct (2D) covers the new ones.

Record types (the byte after `NV`), in three classes the engine knows by range:

| Range | Class | In the tree | Overlaid, journalled, rewound |
|---|---|---|---|
| 0x01-0x3F | committed | yes | yes |
| 0x40-0xFF | local (node-local records and derived indexes) | no | yes |

The engine knows nothing else about a type: it stores bytes. Package `account` owns the meaning
(section 2) and reaches the engine through an interface it defines itself (section 15), because
`core/stateDB` imports `account` for the EVM balance bridge and the reverse import would be a cycle.

#### 1.2 Layers during a block

As 2D section 4, per record: (1) the EVM transaction journal for the balance bridge only (section 13);
(2) the OVERLAY - per (type, key) the value in the backend (`base`, bytes or absent), the current value
(`cur`) and the value the overlay's tree holds (`tree`), plus the native-tree nodes already recomputed;
(3) the backend behind a bounded clean read cache (least recently used; default 262,144 records; the
builder sizes it). `Get` reads top down; `Put`/`Delete` write layer 2; a value written back to its base
costs nothing at the next root: an overlay entry whose `cur` equals its `base` is CLEAN - no leaf change,
no batch key, no undo item (this is how a reverted EVM transfer and a setter that restores a value leave
no trace). `Scan(type, prefix, after, limit)` merges layer 2 with a backend
`KeysAfter` in ascending key order (deleted keys skipped) - the only iteration the engine offers, and
every consensus use of it is over a bounded range (section 6.5).

THE READ-CACHE FENCE. The space keeps a generation counter, moved under its exclusive lock by `Discard`,
by the fold at the end of `Persist` and by a rewind. A read that misses overlay and cache notes the
generation under the shared lock, reads the backend with no lock held, and inserts its result under the
exclusive lock ONLY IF the generation is unchanged and the key is still in neither the overlay nor the
cache; otherwise the result is dropped and the read starts again (a write to the key puts it in the
overlay, which shadows the cache until the next fold, and the fold moves the generation). So no value
read before a discard, persist or rewind can enter the cache after it.
`TestReadCacheFencedAcrossDiscardPersistRewind` pauses a reader inside the backend read (a hook of
`MemBackend`), runs each of the three and a `Put` of the same key, releases the reader and requires the
next read to see the new value.

`NativeRoot()` brings the tree up to date for the committed records whose `cur` differs from `tree`
(one `UpdateTree` call with `NativeTreeTags`, section 3.1) and caches the root; local records never
reach it. `Discard()` drops both overlays (EVM and native) and the read caches: the state is E's.

#### 1.3 The undo record and `EM`

One record per persist point, as today, written even when nothing changed. Its body is 2D's
(`store_persist.go:1-21`: prevHeight, prevRoot = the evmRoot at prevHeight, slots, records, created
codes) followed by:

```
prevNativeRoot(32)
u32(nNative) || nNative x ( type(1) || u16(len(key)) || key || 0                          (was absent)
                                                            | 1 || u32(len(old)) || old ) (old value)
```

one item per record of either class whose value differs from the backend's, sorted by (type, key).
VALUES ONLY (2D's O6): no tree node; `NT`, `EM` and the roots follow from the values. Chunking
(`journalChunkBytes`), the prev-height chain, F and `JournalPrunePerPersist` are unchanged and apply to
the whole record. `EM` gains the native root and the native tree's root reference; `OpenStore` still
reads `EM` only.

#### 1.4 Engine calls that change

| Call | Change |
|---|---|
| `Store.Persist(height, extraPuts, extraDeletes)` | also `NativeRoot()`, the changed `NV` and `NT` keys, the native section; `extraDeletes` added (the pruned `NW` keys); still ONE `Write(PersistBatchTag)` |
| `Store.PrepareRewind(target)` | writes the native old values into the overlay too (per key the OLDEST record's value wins), recomputes both roots; returns both |
| `Store.CommitRewind(target, extraDeletes)` | one batch with the `NV`/`NT` changes as well |
| `Store.CanRewind`, `RewindTargets.Check`, `RootAt` | decode the native section too; `Check`/`RootAt` return (evmRoot, nativeRoot) |
| `Store.Discard`, `clearOverlay` | both sides |
| `CheckStore` | section 17 |

`ErrStoreBroken`, `ErrRewindRefused`, `ErrJournalStructure`, `StorageError` keep their meaning for the
whole store.

### 2. Records (consensus for 0x01-0x08)

#### 2.1 Types

| Type | Name | Key | Section |
|---|---|---|---|
| 0x01 | account | addr(20) | 2.2, 7 |
| 0x02 | recovery bind | bind key(32) (`common.RecoveryBindKey`) | 7.3 |
| 0x03 | delegated account | id(1), 1..255 | 4, 5, 6 |
| 0x04 | staking entry | id(1) + staker(20) | 4, 5 |
| 0x05 | DEX pool | token(20) | 8 |
| 0x06 | DEX share | token(20) + provider(20) | 8 |
| 0x07 | supply totals | empty | 9 |
| 0x08 | scheme breaks | empty | 7.1 |
| 0x40 | history counters (local) | addr(20) | 7.4 |
| 0x80 | policy-due index (local) | pendingHeight(u64be) + addr(20) | 7.2 |
| 0x81 | bind-expiry index (local) | bindHeight(u64be) + bind key(32) | 7.3 |
| 0x82 | young-lock index (local) | initBlock(u64be) + id(1) + staker(20) | 6.3 |
| 0x83 | operator-candidate index (local) | id(1) + u64be(2^63-1-stake) + u64be(operationalSince) + staker(20) | 6.1 |
| 0x84 | pacing-expiry index (local) | lastStakeHeight(u64be) + id(1) + staker(20) | 6.6 |

Key lengths are fixed per type, so `type || key` is injective. An index record's value is the one byte
0x01. Every index is a function of the committed records (its membership rule is stated where it is
used); the typed setters of section 15 keep it, the journal rewinds it byte-exactly, the offline checker
verifies it. An index is never hashed: a node whose index is wrong computes a wrong block and sees a
state-root mismatch - a local fault of that node, not a fork.

#### 2.2 Encodings

**0x01 account.**
```
mask u8 || balance i64
 bit0 POLICY          || delay i64 || msNumber u8 || n u8 || n x addr
 bit1 RECOVERY        || recoveryCommit addr
 bit2 SPARE           || spareCommit addr
 bit3 PENDING_COMMIT  || recoveryPendingCommit addr || sparePendingCommit addr || recoveryPendingHeight i64
 bit4 PENDING_POLICY  || pendingDelay i64 || pendingMsNumber u8 || n u8 || n x addr || policyPendingHeight i64
```
Groups in bit order; a bit is set iff ANY field of its group is non-zero (a non-empty signer list
counts), bits 5-7 are zero. The encoding is lossless for the fields the root commits today (recon B.1
item 1); `Address` (the key) and the transport slices are not stored; `SentCount`/`ReceivedCount` move
to type 0x40. A plain account is 9 bytes (today 176).

**0x02 recovery bind.** `identity addr || payload(32) || height i64` (60 bytes).

**0x03 delegated account.**
```
total i64 || stakers u32 || stakeChangedAt i64 || operator addr || pendingOperator addr || pendingSince i64
|| randCommit hash || randCommitHeight i64 || acc u128 || rem u128 || unsettled i64
|| n u16 || n x ( height i64 || amount i64 )          the unmaturing schedule: ascending height, amount > 0
```
150 bytes + 16 per schedule item (at most 37 items, section 4.2: 742 bytes).

**0x04 staking entry.**
```
stake i64 || rewards i64 || accPaid u128 || lastStakeHeight i64 || flags u8 (bit0 operational) || operationalSince i64
|| n u32 || n x ( amount i64 || release i64 || initBlock i64 || sender addr || slots u8 )   locks, in creation order
|| n u16 || n x ( height i64 || amount i64 )          deposits: ascending height, amount > 0
```
55 bytes + 45 per lock + 16 per deposit. `DelegatedAccount` and `Address` (redundant with the key) and
`StakingDetails` are gone. A lock always carries its sender and slot mask (the "fill" of
`fillLockRecords` is applied when the lock is written).

**0x05 DEX pool.** `coinPool i64 || tokenPool i64 || totalShares i64`. **0x06 DEX share.** `shares i64`
(> 0). **0x07 totals.** `balances i64 || staked i64 || rewards i64`. **0x08 breaks.**
`n u32 || n x height i64`, ascending, distinct.

**0x40 counters.** `sent i64 || received i64 || stakeEvents i64`.

#### 2.3 Existence (controller's call b)

A record that equals its type's DEFAULT has no `NV` key and no leaf; a setter that leaves a record
default deletes it. "Exists" = "is not default".

| Type | Default | What "exists" means to the rules |
|---|---|---|
| account | balance 0 and mask 0 | see R-EX below |
| bind | never default: added by a bind transaction, deleted by its reveal or its expiry | as today |
| delegated account | every field zero, schedule empty | an id that never had stake, operator or RANDAO commitment; the old root's "skip ids without entries" (recon B.1 item 3) is gone - the record exists exactly while it says something |
| staking entry | every field zero and both lists empty - `lastStakeHeight` included | a staker with stake 0 and unwithdrawn rewards EXISTS (its rewards are in the record after the settlement that emptied its stake, section 5.1); a staker with nothing left but its pacing memory EXISTS until the pacing window has passed and the end-of-block step `ExpirePacing` zeroes `lastStakeHeight` (section 6.6, D6); then it does not |
| pool | all zero | a pool exists from its first deposit for good (section 8.2) |
| share | 0 | a provider with no share has no record |
| totals, breaks | all zero / empty list | - |
| counters, indexes | all zero / absent | node-local |

Default is a property of the VALUE alone (never of the height), and "default <=> no key" is part of the
encoding: any setter whose result is the default value deletes the key, any setter whose result is not
writes it. Canonical forms that are part of the value: an entry with stake 0 has `accPaid` = 0, flag
operational clear, `operationalSince` = 0 (as `Unstake` already clears the last two,
`stakeAccount.go:689-692`) and no deposits (4.2).

**R-EX (consensus).** Every getter returns the default value for an absent key, and every rule but ONE
judges the value: the boolean some getters return is for displays. The one rule that asks about the key:

**Sender known as of the parent (consensus; today's rule in the new terms).** A transaction in block h is
valid only if, in the state after h-1, its sender has an account record (a stored, non-default 0x01
record), or - for an unstake or a reward withdrawal naming delegated account n - a staking entry
(n, sender). Today's form is "the sender has an account entry as of the parent" (`CheckBlockTransfers`,
`processBlock.go:1106-1114`, "no account found"); the second clause exists because 3F deletes a
zero-balance account, and a staker who staked its whole balance must still be able to unstake or
withdraw (the release pays the fee, 2C) - today that staker's zero account exists, so the clause changes
no verdict. Consequence kept from today: an address first funded in block h cannot send in block h.
Why it must stay: `EvaluateSmartContracts` runs before the native transfers (`processBlock.go:1590` vs
1645), so a contract call or DEX order of such a sender would execute on the parent's balance of 0 while
the check pass judged it on the in-block running balance - a check/apply split - and the reserved-spend
accounting (`blockReservedSpend`) assumes a sender that existed at the parent. Sites: the block check
(the lines above, reading before any write of the block, so the live state IS the parent's), pool
admission (`admitToPool`, against the tip) and the producer filter (`FilterUnbuildableTransactions`,
against the tip); `EvaluateSCForBlock`'s own `!exist -> continue` (`evaluate.go:435-439`) and
`GenerateOptDataDEX`'s (`evaluate.go:259`) become unreachable for a checked block and stay as skips.
Guard tests: `TestSenderFundedInSameBlockRefused` (written against today's code first),
`TestZeroBalanceStakerCanUnstakeAndWithdraw`, `TestSenderRuleAgreesAcrossCheckAdmissionFilter`.

Where "absent" and "present with zero" give different answers TODAY, and what 3F answers:

| Question | Today | 3F | Verdict changes? |
|---|---|---|---|
| EVM `Exist(a)` | the EVM record (`HasState`, 2D) - never the native account | the same | no |
| EVM `Empty(a)`, EXTCODEHASH (2D ruling I3, `methods.go:422-428,530-533`) | nonce, code, native BALANCE value (0 for an absent account) | the same | no |
| may `a` send? | account entry as of the parent | the rule above | no (a zero account with no entry can pay no fee) |
| "opened" (`OpensAccount`, spare rule) | no key in force and `!HasCommitments()`; an absent account has none | the same on the normalised value | no |
| held pool / hold fee (`HeldPoolOf`, `holdFee.go:36-62`, `exists` argument) | `!exists` -> not held; exists without policy -> not held | judged on the policy fields of the value (absent = no policy) | no |
| approval from a default-valued signer | its pool classification depends on physical account existence | classify as multisig, with no additional hold fee for the approval; sender eligibility, fees and signer authorization are checked separately | classification only (owner decision, Task 10) |
| recipient of a transfer of 0 | a zero account is created and stays | nothing is written | state only: no rule reads the difference (the recipient cannot send either way) |
| unstake from / withdraw rewards of an entry (`acc.Address == accb` tests, `stakeAccount.go:570,673,727,762`, `processTransaction.go:1090`) | "no entry" error / "insufficient" error | "insufficient staked balance" / "insufficient rewards" on the value | no (both refuse; the error text differs) |
| settlement of a queued multisig group whose sender is absent | settlement returns a block error | retain the main transaction and approvals through the approval window, then automatically void both in the first block after it, including an empty block | yes (owner decision, Task 9) |
| settlement of a queued escrow transfer whose sender is absent | leave the transfer queued | use the default account and follow the same settlement and removal rules as for a stored zero-balance sender | yes (owner decision, Task 9) |
| a commitment setter on an account without entry (`OpenAccountCommitments`, `SetAccountCommitments`, `ConsumeAccountRecoveryCommit`) | error "no account" | writes the record | no for a checked block: the sender rule guarantees the account at the parent; within the block its record may reach zero balance only AFTER paying the fee, and then the setter must not fail (parity) |
| `DETS`/`ACCT` of an unknown address | not found | a zero account | display |

The remaining uses of `GetAccountByAddressBytes`'s `ok` (`blocks/processTransaction.go` 15,
`transactionsDefinition/recovery.go` 5, `blocks/recovery.go` 3, `blocks/processBlock.go:1060`,
`transactionServices/onmessage.go:881`, `transaction.go:1110`, `rpc/server/server.go:1521`,
`cmd/scanChain/main.go:194`, `account/txHistory.go:67,81`) guard a read of fields that are zero in the
default value; each becomes a read of the value. The builder still lists them one by one in the task
that converts them, and a site that does not fit a row above comes back to the owner before it is
changed.

An account with zero balance and a commitment or policy is not default and keeps its record.
`SetAccountByAddressBytes`
(`baseAccount.go:132`), which creates a zero entry, becomes a read (the DEX pseudo-account,
`evaluate.go:264`; policy recipients; genesis). Zero-balance accounts left by reverted EVM transfers
(recon A.1; 2D non-goal H7) no longer exist.

#### 2.4 The write rule (consensus): stored bytes are a function of the operations of the chain

(i) NO-OP. A setter computes the record its rule produces. If that equals the stored record byte for
byte (or both are absent) it writes nothing: no overlay mark, no leaf change, no undo item, no index
change. (The engine gives the same guarantee one level down: an entry written back to its base is clean,
section 1.2.)

(ii) A setter changes ONLY the fields its rule names and re-emits every other stored byte unchanged:
the balance setters the balance; `Settle`, `credit`, a withdrawal `rewards` and `accPaid`; `Distribute`
`acc`, `rem`, `unsettled`; the operator steps `operator`, `pendingOperator`, `pendingSince`; RANDAO its
two fields. Nothing is tidied "while we are here". The only operations that remove stale content are
these, at these points:

| # | Normalisation | Applied by, and only by |
|---|---|---|
| N1 | the maturity cut: in block h, deposits of entry e and schedule items of its delegated record n at heights <= h - 1 - W are dropped (4.2) | the stake-changing operations on (n, e): `Stake`, `Unstake`, `StakeLockedFor`, and a lock void of e in `VoidLocks` |
| N2 | a pending commitment pair or pending policy that a scheme break voided (7.1) leaves the stored account | a commitment or policy operation on that account (opening, commitment change and its held settlement `settleCommitment`, a reveal's `ConsumeAccountRecoveryCommit`, a policy transaction, a policy cancel) and `PromoteDuePolicies(h)` for the accounts its scan names (7.2) |
| N3 | pacing memory: `lastStakeHeight` of an otherwise empty entry is zeroed, which makes it default | `ExpirePacing(h)` at the end of block h (6.6) |
| N4 | a record equal to its default has no key | every setter, as part of the encoding (2.3) |

The balance setters (`SetBalance`, `AddBalance`, the EVM bridge) NEVER normalise: they rewrite the balance
field of the stored record as it stands, voided group included, and delete the key only if the stored
record becomes balance 0 with mask 0. Hence `SetBalance(a, prev)` after `SetBalance(a, x)` restores the
exact prior bytes, or the prior absence (section 13).

Operations that write nothing, stated because two builds must agree on them: `Distribute(n, 0)` and
`credit(e, 0)` (no entry is created); a payee whose pay is 0; a producer amount of 0 (the reward
exhausted); `Settle(e)` when S_e x (acc_n - accPaid_e) = 0; `SetBalance` to the same value; an
`UpdateAccount` whose function changes nothing on an account without a voided group; `PromoteDueOperators`
for an id with no change due; `RestartPendingOperatorChanges` for an id with no pending change or one
whose `pendingSince` is already h; `RecordTouchedOperatorCandidates` for a touched id whose resulting
(operator, pendingOperator, pendingSince) equals the stored triple; `ClearRandCommit` of an empty
commitment; `VoidLocks` for an entry with no lock to void.

Guard tests: `TestNoOpSettersWriteNothing` (each line above: overlay, root and undo record unchanged),
`TestBalanceSetterPreservesOtherBytes`, `TestStoredBytesAreFunctionOfOperations` (two stores fed the same
block sequence, one of them with extra reads, views, reverted calls and no-op setter calls in between,
must hold identical `NV` bytes).

#### 2.5 The order of native state operations of block h (consensus)

Today's order (`checkBlockAndTransferFunds`), restated so that every write has a place. Steps marked
(-) write no native state.

1. (-) header signature; `VerifyStateRoot` (the roots of the state after h-1); `LiveView(h)`;
   attestation binding and the weighted lottery; `checkBlockProducer`; `CheckBlockTransfers` - the check
   pass reads the state after h-1 and writes nothing.
2. `EvaluateSmartContracts`: the block's transactions in block order; each contract call or deployment
   through the EVM (native writes: balances through the bridge, section 13) and each DEX order (pool,
   share, balances, section 8); implicit views write nothing.
3. (-) the supply equation (section 9).
4. (-) `ProcessBlockPubKey` (the key registry, outside the state).
5. `ProcessBlockTransfers`: the transactions in block order - fee and transfer, staking operations
   (each: `Settle`, then the change, then the delegated record's deltas, N1), reward withdrawals,
   commitment, policy, bind, reveal and multisig operations, the history counters; then
   `payBlockRewards`: the attestation payees in the order of `AttestationSettlement.Payees`, then the
   producer (5.2); then `applyRandaoCommit` (the producer's delegated record); then the escrow
   settlements in their consensus order (`sortEscrowSettlementOrder`).
6. `endOfBlockMaintenance`, in this order: (a) if the block marks a scheme as broken,
   `account.RecordSchemeBreak(h)` (record 0x08); (b) `PromoteDuePolicies(h)`; (c) `PruneRecoveryBinds(h)`;
   (d) on a break: the held commitment voids (pool state), `VoidLocks(slots, h)`,
   `RestartPendingOperatorChanges(h)`; (e) `RecordTouchedOperatorCandidates(h)`, then
   `PromoteDueOperators(h)` with `ClearRandCommit` of each promoted id; (f) `ExpirePacing(h)`;
   (g) local index cleanup (unhashed).

Today's order of (b)-(e) is kept (`processBlock.go:1284-1288`, `blocks/recovery.go:178-241`); (a) and
(f) are new. Genesis runs the allocation and staking setters, then 6(e) alone (section 14).

### 3. The native tree and the state root (consensus)

#### 3.1 Tree

One more instance of 2D's tree (`core/stateDB/smt.go`: same `Root(S, d)`, single-leaf collapse, `EMPTY`
= 32 zero bytes), with its own tags:

```
NativeTreeTags   = { Leaf: 0x06, Inner: 0x07 }
NativeRecordTag  = 0x08
path(type, key)  = H( type || key )
V(type, value)   = H( 0x08 || type || value )            value = the record's bytes of section 2.2
nativeRoot       = Root( { (path(t, k), V(t, v)) : committed record (t, k) -> v exists } )   tags 0x06/0x07
```

Tags 0x00-0x05 are 2D's. A leaf value is a hash, so it is never the 32 zero bytes that mean "delete".
The leaf commits to the key through the path and to every stored byte through V: there is no
"consensus projection" of a committed record - what is stored is what is hashed - which is why
node-local data lives in types of its own.

#### 3.2 State root

```
StateRoot = H( bytes("native") || bytes(nativeRoot) || bytes("evm") || bytes(evmRoot) )
bytes(b)  = u64(len(b)) little-endian || b                       (the root writer's, stateRoot.go:308)
```

The sections `accounts`, `recovery-binds`, `staking`, `dex` are gone. The root is a function of the
STATE ALONE: `ComputeStateRoot()` loses its `parentHeight` argument (today the staking section hashes
the deposits of a window that moves with the height, recon B.1). Consequences: the root a persist point
computes for h is the root `VerifyStateRoot` needs for h+1, and both are the cached roots of the store
unless something was written in between; a block that changes nothing costs no hash. `SC`+h holds this
root. Block 0's header field stays `GenesisConfigDigest`; `SC`+0 is the root after genesis.

#### 3.3 Why one tree with typed keys

Against one tree per family (accounts, binds, staking, DEX, each with a root in the outer hash): one
node prefix, one root reference in `EM`, one updater call per root, one vector set, and a new record
type costs a type byte, not a prefix, a tag pair and a meta field. The two-level shapes (delegated
id -> entries, pool -> providers) need no sub-tree: the composite key is the leaf key, and listing the
entries of an id is a prefix scan of `NV`, not a tree walk. Cost: a path is log2 of ALL native leaves
instead of one family's - at 10^6 accounts and 10^5 entries, 20.1 levels instead of 19.9. Lost: a root
mismatch does not name the family; the state dump (section 17) names the changed records instead.

### 4. Staking state and maturity (consensus)

#### 4.1 What the rules read, and where it lives now

| Read by | Today | 3F |
|---|---|---|
| unstake, lock, pacing (`StakeChangeRefusal`), `LockedRemainder`, `OwnStake` | the entry | the entry (0x04) |
| producer eligibility, top 128, quorums, attesters, E_all/E_att (`DelegatedView`) | a pass over all entries and their details | the delegated record (0x03): `total`, operator fields, `stakeChangedAt`, the schedule |
| matured stake (`ProducerStakeMatured`, 3E m_n) | positive details of the window per entry | the schedule (4.2) |
| RANDAO commitment | account-level fields | the delegated record |
| rewards a staker can withdraw | `StakingRewards` in the entry | `rewards` + the accrued part (section 5) |

`StakingDetails`, the fold into key 0 and `StakingDetailsRetentionBlocks` are gone (O2). The delegated
record is written by every entry write of its id, by a reward and by the operator and RANDAO steps; it is
the only staking record a block that pays an account must write.

#### 4.2 The maturity commitment

Today m_n(p) = sum over the entries e of n of max(0, S_e - D_e(p)), where S_e is the staked balance and
D_e(p) the sum of e's positive deposits at heights h' with h' > 0 and p - W < h' <= p (`inMaturityWindow`,
`stakeAccount.go:628`: a height-0 detail never counts, so genesis stake is matured at once;
`maturedStakeOf`,
`MaturityWindowDeposits`; floored per entry by 3E section 0). The staking root hashes those deposits, so
it moves with p although nothing was written. 3F commits to the same function through stored data only.

Entry e keeps `deposits`: one item (height > 0, amount > 0) per height at which stake was ADDED to it (own
stake, a lock paid in by anybody), amounts at one height summed. NO item is recorded at height 0: stake
set by genesis has no deposit item and no schedule item (a decoder refuses height 0). For its items at heights
h_1 < ... < h_k define the suffix sums u_j = d_j + ... + d_k, u_{k+1} = 0, and

```
step_e(h_j) = max(0, S_e - u_{j+1}) - max(0, S_e - u_j)        (>= 0)
```

the amount of e's stake that matures when h_j leaves the window. The delegated record keeps the
SCHEDULE U_n: for every height h' the sum of step_e(h') over the entries of n, items with sum 0 omitted.

```
MaturedAt(n, p) = total_n - sum of U_n[h'] over h' > p - W          floored at 0 (it cannot be negative)
```

Proof of equality with today's m_n(p). For one entry let j(p) be the smallest j with h_j > p - W (k+1 if
none). D_e(p) = u_{j(p)}, because no deposit is above the state's height. The sum of step_e(h_j) over
j >= j(p) telescopes to max(0, S_e - 0) - max(0, S_e - u_{j(p)}) = S_e - max(0, S_e - D_e(p)). Summing
over the entries: total_n - (sum of U_n[h'], h' > p - W) = sum of max(0, S_e - D_e(p)) = m_n(p). The
equality holds for every p at or above the height the state was written at (the stale reads of the fork
gate, section 10); a p below it would need deposits already dropped and has no caller in consensus:
every consensus reader builds its view before the block's transactions run (`processBlock.go:1555`) or
reads a persist point at or below the parent. Node-local readers that build `LiveView` while a block is
half applied (the nonce service, block creation) see that block's deposits at p + 1 and count them as
unmatured where today they count as matured - a transient, node-local difference that ends with the
block and decides nothing.

Rules that keep the stored bytes a function of the chain (the write rule of 2.4):

- THE CUT (N1). A stake-changing operation on entry e of account n in block h - `Stake`, `Unstake`,
  `StakeLockedFor`, a lock void - drops from e's deposits and from n's schedule every item with height
  <= h - 1 - W. NO other operation does: a reward, a settlement, a withdrawal, an operator or RANDAO
  step re-emits both lists as stored. No read needs the dropped items: the lowest p any reader of the
  state after h-1 or later uses is h - 1. Lists between two such operations keep stale items, which
  readers ignore by the height test above. A stored list holds at most the 37 heights h-W..h of its last
  cut, since items are only added by the operations that cut.
- THE DELTA. The same operation computes step_e over the entry's OLD stored value and over its NEW value
  (both after the cut), and adds new - old per height to U_n, with `total` += dS and `stakers` += the
  change of [S_e > 0]. step_e(h_j) depends only on S_e and the deposits at or above h_j, so cutting old
  deposits changes no remaining step.
- An unstake changes S_e only (deposits stay, as today's negative details never counted). An entry whose
  stake reaches 0 drops its deposits: if any old deposit were still in the window, every later one would
  be too and the entry's term would be max(0, S - (old + later)) = 0 with or without the old ones, since
  S <= the later deposits; if none is, they do not count anyway. Same answers, canonical bytes.
- A voided third-party lock takes the returned amount out of the deposit at the lock's `initBlock` if
  that item is still stored, floored at 0, the item dropped at 0 (`returnDeposit`, unchanged in effect).

Invariants (checked offline, section 17): per id, `total` = sum of S_e, `stakers` = number of entries
with S_e > 0, and for every height above the cut of the record U_n[h'] = sum of step_e(h').

Sites: `account/stakeAccount.go` (`stake`, `Unstake`, `StakeLocked*`, `VoidLocks`, `returnDeposit`,
`maturedStakeOf`, `MaturityWindowDeposits`, `GetStakedInDelegatedAccount`), `account/delegatedView.go:68`
(`NewDelegatedView` reads 255 delegated records, no entry), `blocks/stateRoot.go` (the staking section
goes). Guard tests: `TestMaturedScheduleEqualsWindowDeposits` (random stake/unstake/lock/void histories
against a naive per-entry recomputation at every p in [state height, state height + W]),
`TestMaturityBytesIndependentOfReadHeight`, `TestStakeZeroDropsDeposits`.

#### 4.3 Views

`DelegatedView` (3E section 2) keeps its API and meaning; it is built from the 255 delegated records
(`total`, `OperatorAt` from operator/pendingOperator/pendingSince, `stakeChangedAt`, `MaturedAt`), which
`account` holds in a write-through mirror (section 12.3): O(255 x 37) additions, no staker in sight.
3E's parked "view cost O(detail keys)" is closed. `LiveView(height)` and the generation counter stay.

### 5. Rewards: the accumulator (consensus, O1)

#### 5.1 State and the three operations

Per delegated record: `acc` (u128, reward per base unit of stake scaled by 2^64, never decreases),
`rem` (u128, fractions not yet in `acc`), `unsettled` (i64, base units distributed and not yet in an
entry's `rewards`). Per entry: `rewards` (settled, withdrawable), `accPaid` (the `acc` it is settled to).
All arithmetic is exact integer arithmetic on at least 192 bits (`math/big` or 3 x 64-bit limbs; the
result of each step is range-checked, an out-of-range value is a block error that no reachable state
produces - bounds below).

```
Distribute(n, D)        requires total_n > 0; D = 0 is a no-op (2.4)
    num       = D * 2^64 + rem_n
    acc_n    += num / total_n            (integer division)
    rem_n     = num mod total_n
    unsettled_n += D

Settle(e)               e an entry of n; run by EVERY setter of e before it changes S_e, and by a withdrawal
    r         = S_e * (acc_n - accPaid_e)
    rewards_e   += r >> 64
    unsettled_n -= r >> 64
    rem_n       += r mod 2^64
    accPaid_e    = acc_n          (0 if the setter leaves S_e = 0)

Accrued(e) = floor( S_e * (acc_n - accPaid_e) / 2^64 )         a read; Withdrawable(e) = rewards_e + Accrued(e)
```

Invariant (by induction over the three operations, checked offline):
`unsettled_n * 2^64 = sum over entries of S_e * (acc_n - accPaid_e) + rem_n`. So the unsettled amount is
never short: every staker's accrued part is covered, and `rem` is what the floors left.

ROUNDING RULE. A staker's settlement is rounded DOWN to a base unit; the fraction cut off is not lost
and not the operator's: it enters `rem` and is paid to the stakers of the account at the next
Distribute, pro rata to their stake then (D9). Nobody receives dust outside that. If the stake of an
account drops to 0 while `rem` or `unsettled` is non-zero, they wait in the record for the next stake
and the next reward; the amount (below `stakers`+1 base units in practice, section "Known limits") stays
inside the supply through `unsettled`.

Bounds (units: `acc` in 2^-64 base units per base unit of stake; `rem` and S x (acc - accPaid) in 2^-64
base units; everything else in base units). Every amount that reaches Distribute or credit is MINTED coin
(`AttestationSettlement.Minted` and its parts; fees are never paid out, 5.2), so the sum of all D over the
life of the chain is below `MaxTotalSupply` < 2^58, and `unsettled` < 2^58. Right after a Distribute
rem = num mod total_n < total_n < 2^58; a Settle adds r mod 2^64 < 2^64 only when S_e > 0 and
accPaid_e < acc and then sets accPaid_e = acc, so between two Distributes each entry that held stake at the
last one adds at most once: rem < total_b + stakers_b x 2^64 < 2^97 (total_b, stakers_b of the last
Distribute; in value below stakers_b + 1 base units). num < 2^58 x 2^64 + 2^97 < 2^123. Each Distribute
adds floor(num / total) <= D x 2^64 + 1 + 2^64 to acc (stakers_b <= total_b: every staker holds at least
one base unit), so over B Distributes acc < 2^122 + B x (2^64 + 1) < 2^123 for B < 2^57 (one a block,
~4.6 x 10^10 years). S x (acc - accPaid) < 2^58 x 2^123 = 2^181, its whole part at most `unsettled`.
u128 holds `acc` and `rem`; the products need the wider type (`account.u192`).

#### 5.2 Paying a block (`blocks.payBlockRewards`)

Today (`processBlock.go`, `distributeReward`): the operator of a paid account takes amount x perMille /
1000, the rest is split over the stakers with a balance, pro rata by floor, and the rounding remainder
goes to the operator; payees (attesting accounts, 3E `SettleAttestations`) are paid first with
perMille 0 and what cannot be paid goes to the producer. 3F keeps the split and its order:

```
pay(n, amount, operator, perMille):                       after all transactions of the block
    cut  = amount * perMille / 1000                       (integer; REWARD_PERCENTAGE of the producer's header, 0..500)
    rest = amount - cut
    if total_n > 0:  Distribute(n, rest);  credit(operator's entry in n, cut)
    else:            credit(operator's entry in n, amount)
credit(e, x): rewards_e += x   (x = 0 is a no-op; x > 0 creates the entry if absent - a zero-stake entry with rewards exists, 2.3)
```

- Attestation payee i of `AttestationSettlement.Payees` (3E section 1.2: pay_i = floor(S x m_i / E_att),
  unchanged - m_i and E_att come from the parent's view): if total_{n_i} > 0, Distribute(n_i, pay_i);
  otherwise pay_i joins the producer's amount. (Today's second condition, "the signer has no entry", is
  dropped: nothing is paid to the signer's entry.) Sum(pay_i) + leftover = S as in 3E R5; `Minted` is
  computed as in 3E.
- Producer: pay(n_p, Minted - sum(pay_i) + what payees could not take, OperatorAt(n_p, h), perMille)
  (`payBlockRewards`, `processBlock.go:1725-1757`). FEES ARE NOT PAID TO ANYBODY, exactly as today: a
  block's fees are added to the running `BlockFee` (`processBlock.go:1587`, less the hold-fee refunds),
  which the supply equation counts (section 9); nothing of them reaches Distribute or credit.
  Today a remainder nobody can take is a block error ("left != 0"); here the operator's entry takes it,
  so the path is gone (D8). The producer's account has total > 0 whenever its block is valid (node
  minimum), so the `else` branch is defensive.
- The stake used is the stake AFTER the block's transactions, as today (`distributeReward` reads the
  post-transaction balances): rewards are paid at the end of `ProcessBlockTransfers`.

What a staker s receives against today (ruling R22). Over the Distributes b = 1..N of its account, with
S_b the stake of s and T_b the total at Distribute b (both after the block's transactions, as today's
`distributeReward` reads them) and rem_b the rem that Distribute b leaves (rem_b < T_b, rem_0 = 0), the
3F amount new_s (settled + accrued + withdrawn, the operator's cuts not counted) and today's old_s satisfy

```
old_s - n_s - ceil((Drift_s + B_s) / 2^64)  <=  new_s  <=  old_s + K_s + ceil((F_s + Drift_s) / 2^64)

n_s     = the intervals of constant stake > 0 of s closed by a Settle or by the read (each floors once)
K_s     = the Distributes at which s held stake (today floors once per paid block)
F_s     = sum_b S_b x F_b / T_b       F_b = the fractions (r mod 2^64) settlements put into rem since
                                      Distribute b-1: the share of rem s receives (D9)
Drift_s = sum_{b<N} rem_b x |S_{b+1}/T_{b+1} - S_b/T_b|    the drift of rem across a change of s's share
B_s     = rem_N x S_N / T_N   (< S_N)                       what still waits in rem at the read
```

(F_s, Drift_s, B_s in 2^-64 base units.) Derivation: the 3F amount before its floors is exactly
sum_b S_b x (acc_b - acc_{b-1}) = sum_b S_b x (D_b x 2^64 + rem_{b-1} + F_b - rem_b) / T_b
= 2^64 x E_s + F_s + sum_{b<N} rem_b (S_{b+1}/T_{b+1} - S_b/T_b) - B_s, with E_s = sum_b D_b S_b / T_b
the exact pro-rata share; today pays floor(D_b S_b / T_b) per block (old_s in (E_s - K_s, E_s]) and 3F
floors once per interval (new_s in (real - n_s, real]). The drift term: each change of s's share
between two consecutive Distributes moves s by less than |S_{b+1} T_b - S_b T_{b+1}| / (T_{b+1} x 2^64)
<= T_b / 2^64 < 2^-6 base unit; when only the total moves (S_{b+1} = S_b = S) by less than
S x |T_b - T_{b+1}| / (T_{b+1} x 2^64), which is below S / 2^64 unless the total falls to half or less.
No precondition on the magnitudes. So: at least today's amount minus 1 base unit per own settlement
(and the drift, below a base unit for fewer than 2^6 share changes), at most today's plus K (today's
per-block floors) plus the share of `rem` plus the drift; the operator receives its cut exactly and no
longer the per-block rounding remainder (below `stakers` base units a block). The sum minted is equal
exactly. The parity simulation (Testing; `blocks.TestRewardParityWithPerBlockPayout`, small and
realistic magnitudes, and `FuzzRewardParity`) pins this bound per staker after every check.

#### 5.3 Withdrawal and the in-block check

A reward withdrawal (recipient ids 256..511, account n = id - 256, negative amount) is
`WithdrawReward(staker, n, x)`: Settle(e); require x <= rewards_e; rewards_e -= x; balance += x. The
check pass judges the withdrawals of one (staker, n) in a block cumulatively against
`Withdrawable(e)` AS OF THE PARENT (`blocks.rewardWithdrawals`, unchanged in shape). Check/apply parity
holds because `acc_n` moves only in `payBlockRewards`, after every transaction: a Settle earlier in the
block moves Accrued into `rewards` without changing their sum (floor(S x d / 2^64) is exact for one
settlement; the entry's stake changes only after it), and nothing else can lower Withdrawable but the
staker's own withdrawals. The producer filter keeps its draw-return rule (3B).

#### 5.4 Supply

`rewards` of the totals record (section 9) = sum of entry `rewards` + sum of `unsettled_n`. Distribute
adds D to it, credit adds x, Settle leaves it unchanged, a withdrawal moves x to `balances`. A block
adds exactly `Minted` to it (all payees and the producer together), and its fees move from `balances`
to `BlockFee`. The per-block equation is today's, term for term (section 9).

Sites: `blocks/processBlock.go` (`payBlockRewards`, `distributeReward` removed), `account/stakeAccount.go`
(`Reward`, `WithdrawReward`, every stake setter), `blocks/processTransaction.go:1030-1120`,
`blocks/processTransaction.go:729` (`rewardWithdrawals`), `blocks/attestations.go:281` (`SettleAttestations`: the payee condition). Guard tests:
`TestAccumulatorInvariant` (fuzz), `TestRewardParityWithPerBlockPayout` (Testing), `TestSettleBeforeStakeChange`,
`TestRewardWithZeroTotalGoesToOperator`, `TestWithdrawCheckApplyParity`, `TestAccumulatorBounds` (the
largest supply in one Distribute at total 1, then the largest stake).

### 6. Operators, locks and their maintenance (consensus unless marked)

#### 6.1 Operator candidates

Rule unchanged (2C): the candidate of an account is the operational staker with the largest
`OwnStake(h)`, then the earlier `operationalSince`, then the smaller address; recorded at the end of a
block for the accounts the block staked, unstaked, locked into or voided in. Finding it must not read
every entry. Index 0x83 holds one key per entry with the operational flag:
`id || u64be(2^63-1 - stake) || u64be(operationalSince) || staker`, so a scan of an id's prefix yields
entries by DESCENDING stake. OwnStake_e <= S_e, so:

```
best = none
for each key of the id, in order:
    if best != none and stake(key) < OwnStake(best): stop
    e = entry(key);  if e beats best under the rule: best = e
```

The scan reads the entries whose stake is at least the winner's own stake: 1 in an account whose largest
operational staker holds no unreleased third-party lock, more only where third-party locks sit above the
winner (an attacker pays a lock of at least the winner's stake per extra read, and only touched accounts
are scanned). `account.stakersBefore` (the 2C front-run rule: "no stake but the candidate's own as of
the parent") is answered from the delegated record's `stakers` and the candidate's own stake, both
captured at the account's first touch in the block (the overlay keeps the parent's value of a record
until it is first written; `NativeGetBase` is not needed - the setter captures).

`PromoteDueOperators` and `RestartPendingOperatorChanges` loop over the 255 delegated records in the
mirror: O(255), unchanged.

#### 6.2 Locks

`LockedRemainder`, `LockScheduleRefusal`, `LockRefusal`, `OwnStake`, the payer and slot mask per lock:
unchanged, read from the entry. A lock paid into another staker's entry is a write of that entry: it
settles it first (5.1), adds a deposit, and updates the indexes.

#### 6.3 Voiding locks at a scheme break

`account.VoidLocks(slots, h)` walks every staking entry today. Index 0x82 holds one key per lock with a
non-zero slot mask: `initBlock(u64be) || id || staker` (several such locks of one entry at one height
share the key). At a break at h the scan runs from initBlock = h - M + 1 upward, re-reads each entry
named, and voids its locks as today (third-party: the still-locked remainder leaves the stake and goes
to the sender's balance; own: unlocked in place; `returnDeposit`). Cost: O(locks made in the last week
with a mask), each one entry write and at most one account write. Index upkeep: an entry setter adds
keys for the masked locks it adds and removes the key of a lock it removes; keys older than a week are
deleted lazily, at most 64 per block, oldest first, in `endOfBlockMaintenance` (local, not consensus:
an old key names no voidable lock, since the break test reads the lock itself).

#### 6.4 RANDAO

`RandCommit`/`RandCommitHeight` are fields of the delegated record; `GetRandCommit`/`SetRandCommit`/
`ClearRandCommit` read and write it. Unchanged rules.

#### 6.5 Every end-of-block step, and its cost

| Step | Today | 3F | Schedule |
|---|---|---|---|
| `PromoteDuePolicies` | walks the pending index | scan of index 0x80 up to key height h - M + 1 | committed `policyPendingHeight` |
| void pending policies at a break | walks all pending | nothing eager: read-normalisation (7.1) | the breaks record |
| promote matured recovery commitments | per account on read | unchanged (lazy on read, 7.1) | committed heights |
| void pending commitments at a break | walks all accounts | nothing eager (7.1) | the breaks record |
| `PruneRecoveryBinds` | walks all binds | scan of index 0x81 below h - expiry | committed bind height |
| `VoidLocks` at a break | walks all entries | scan of index 0x82 (6.3) | committed lock records |
| `RestartPendingOperatorChanges`, `PromoteDueOperators` | 255 ids | 255 ids | delegated records |
| operator candidates | touched accounts, all their entries | touched accounts, index scan (6.1) | - |
| fold staking details | per entry | gone | - |
| supply check | walks accounts and entries | 3 additions (9) | totals record |
| escrow settlement, held commitment voids | the pools | unchanged (outside the state, call f) | - |
| `ExpirePacing` | - (entries are never deleted) | scan of index 0x84 up to h - W (6.6) | committed `lastStakeHeight` |

The only steps not O(due items + 255) are a scheme break's lock voids (O(masked locks of the last
week); every such lock paid a transaction fee and at least `MinStakingUser`) and an operator-candidate
scan under stacked third-party locks (6.1). Section 20 gives numbers.

#### 6.6 Pacing memory and the removal of an exited entry (consensus)

Pacing is unchanged: an own stake operation on an entry at height h is refused while
h < `lastStakeHeight` + W (`stakePacingRefusal`, `stakeAccount.go:308`). A staker must not escape it by
leaving completely, so an entry that holds nothing but its pacing memory is KEPT: an entry with stake 0,
rewards 0 and no lock but `lastStakeHeight` > 0 is not default (2.3) and has a leaf.

Index 0x84 holds `lastStakeHeight(u64be) || id || staker` iff the stored entry has stake 0, rewards 0, no
lock and `lastStakeHeight` > 0. `ExpirePacing(h)`, step 6(f) of every block (2.5), scans the keys with
`lastStakeHeight` <= h - W and sets `lastStakeHeight` = 0 in each entry named; the entry is then default
and its key goes (N3/N4). From block h + 1 on, h + 1 >= `lastStakeHeight` + W, so the removed value could
no longer refuse anything: no verdict differs from a chain that kept the entry. An entry that becomes
empty when its pacing window has already passed (e.g. the last reward withdrawn long after the exit) is
removed by the same block's step. Genesis entries have `lastStakeHeight` = 0, as the value today's
`stake` at height 0 stores. Cost: O(entries whose window ends at h).

Guard tests: `TestFullExitKeepsPacing` (unstake everything and withdraw everything in block h; a stake
at h+1..h+35 is refused, at h+36 accepted - written against today's code first),
`TestExpirePacingRemovesEntryAtWindowEnd`, `TestPacingIndexMatchesEntries`.

### 7. Accounts, recovery binds, history

#### 7.1 Scheme breaks without a walk (consensus)

Today a block that marks a scheme as broken walks every account to void pending recovery commitments
(`VoidPendingRecoveryCommits`) and every pending policy (`VoidPendingPolicies`). 3F records the fact
once and lets every reader apply it:

- Record 0x08 lists the heights of the blocks that marked a scheme as broken (any slot - both voids are
  slot-independent today). `applyRecoveryMaintenance` appends h BEFORE the block's policy step runs.
- NORMALISATION. `account.GetAccount(addr, h)` (and every typed reader built on it) returns the stored
  record with this applied: a pending policy with `policyPendingHeight` = t is ABSENT iff the list holds a
  break b with t <= b <= t + M - 1 (today's boundary: a break in the policy's last waiting block voids
  it, a policy set in the break block is voided by it); a pending commitment pair with
  `recoveryPendingHeight` = t is ABSENT iff the list holds a break b >= t at which today's `matured`
  predicate (`account/recovery.go`) was still false for it. The list is sorted; the test is one binary
  search. Promotion of a matured commitment stays what it is today (`promoteMatured`, on read and on
  write).
- The stored bytes keep a voided group until one of the operations of N2 (section 2.4) runs on the
  account: a commitment or policy operation, or `PromoteDuePolicies` at the policy's due block (so a
  voided pending POLICY always leaves at t + M - 1 at the latest; a voided pending COMMITMENT leaves at
  the account's next commitment or policy operation, possibly never). Balance changes never remove it.
  Until then the stored bytes hold it - identically on every node - and no reader sees it.
- EVERY READER GOES THROUGH THE RULE. The raw stored struct is not exported: outside package `account`
  the only way to an account is `account.GetAccount(addr, h)`, which returns the normalised value (the
  raw read is the unexported `storedAccount`, used by the setters). Readers of the pending fields today,
  each of which must be on `GetAccount` or behind a reply the server built from it:
  node side - `account/recovery.go` (`EffectiveRecoveryCommit`, `EffectiveSpareCommit`, `HasCommitments`,
  `promoteMatured`), `account/policy.go` (`PolicyInForce`, the pending getters), `blocks/recovery.go:40,66,109`,
  `blocks/processTransaction.go` (the 15 account reads listed in 2.3), `transactionsDefinition/recovery.go:82,133,314,575,595`,
  `transactionsDefinition/transaction.go:1110`, `transactionsDefinition/holdFee.go` (`HeldPoolOf`,
  `RequiredHoldFee`), `rpc/server/server.go` - PUBA (`:1521-1534`, which today reads
  `RecoveryPendingCommit`/`SparePendingCommit` raw) and ACCT/DETS (the marshal);
  wallet side, which decodes replies and therefore depends on the SERVER normalising before it marshals -
  `transactionsDefinition/holdFee.go:150-158` (`ApplyHoldFeeFromAccount`), `keyactions/keyactions.go`,
  `keyactions/governance.go`, `recoveryplan/plan.go`, `wallet/dualKey.go`, `wallet/recovery.go`,
  `cmd/saleBot/config.go` (the pending-escrow refusal), `cmd/webui/handlers/policy_handlers.go`,
  `cmd/webui/handlers/handlers.go`, `cmd/webui/main.go`, `cmd/gui/qtwidgets/keytx.go`.
  A missed node-side reader is a consensus split; a missed reply is a wrong wallet decision (an opening
  built for an account the wallet believes has a pending commitment). Guards:
  `TestNoRawAccountReadOutsideAccount` (a source scan: `storedAccount` and the record decoder are called
  only in `account`), `TestRepliesAreNormalised` (ACCT, DETS and PUBA of an account with a voided group
  equal those of the same account without it).
- Voids of commitment changes HELD in the escrow or multisig pool (`voidHeldCommitmentRegistrations`)
  are pool state and stay as they are.

The breaks list grows by 8 bytes per break and is never pruned (an account untouched for a year must still
find the break that voided its pending change). Breaks need a two-thirds vote and 3E spaces spare
replacements; "Known limits" bounds it.

Guard tests: `TestLazyBreakVoidEqualsEagerWalk` (random accounts with pending groups, breaks at random
heights, the eager walk of today's code as the oracle, every boundary height), `TestVoidedPendingNotPromoted`,
`TestNormalisedAccountBytesAfterWrite`.

#### 7.2 Policies (consensus rule unchanged)

Index 0x80 holds `policyPendingHeight(u64be) || addr` iff the STORED account has a pending policy with
that height. At the end of block h, `PromoteDuePolicies` scans the keys with height <= h - M + 1, and
for each reads the normalised account: a pending policy still present with that height is moved into
force (one account write); otherwise the key is stale (the write that replaced, cancelled or dropped the
policy removed it - a stale key is a defect the checker reports). A due key whose policy a break voided
(in this block, step 6(a) runs first, or in an earlier one) is cleaned the same way: the account is
rewritten without the group (N2) and the key deleted. So in a break block nothing is promoted, and
pending policies not yet due stay stored until their own due block. Cost O(policies due at h).

#### 7.3 Recovery binds

A bind is record 0x02 under `common.RecoveryBindKey`; index 0x81 holds `height(u64be) || bind key`.
`PruneRecoveryBinds(h)` scans the index below the expiry height today's rule uses and deletes the bind
and its key: O(binds expiring at h) instead of all binds. Lookup by exact key and consumption by a
reveal are point reads and deletes.

#### 7.4 History (node-local, O2)

- `HS`/`HR` (transaction history) are unchanged: direct writes outside batch and journal, the tail
  overwritten by re-applied transactions. Their counters leave the account record: local record 0x40
  holds `sent`, `received`, `stakeEvents` per address, overlaid and journalled, so a failed block and a
  rewind restore them exactly as the snapshot load did, and they reach no leaf.
- `HK` + staker + seq is the staking history: `kind u8 (1 stake, 2 unstake, 3 lock received, 4 lock
  paid, 5 reward withdrawal, 6 lock voided: returned, 7 lock voided: unlocked) || id u8 || height i64 ||
  amount i64 || counterparty addr` (38 bytes), appended by the staking setters when called from block
  application (not from genesis policy checks or views), seq = `stakeEvents`. No reward event per block
  exists any more; rewards show as "settled + accrued" (section 16). A third-party lock void records kind 6 only for the position owner, with the original payer as counterparty. The returned funds credit the payer.
- Nothing in consensus reads 0x40 or `HK`. A node whose index is damaged shows wrong history and
  computes the same blocks.

### 8. DEX: pool shares (consensus, O3)

#### 8.1 State

Pool record 0x05 per registered token: `coinPool` C, `tokenPool` K, `totalShares` Z. Share record 0x06
per (token, provider): z > 0. The per-provider coin and token balances, `dexShareDelta` and `TokenPrice`
are gone. The pool's coins stay where they are today, in the native balance of the DEX account
(`evaluate.go:264`), and its tokens in the token contract under that address; the pool trades on its
RECORDED reserves, never on a `balanceOf`, so coins or tokens sent to the DEX address outside an order
change no price. A trade (operations 3 and 4) reads and writes the pool record, the trader's account
and nothing else of the DEX; `blocks/dexMath.go` (buy pays ceil(C x d / (K - d)), sell receives
floor(C x d / (K + d)), C x K never decreases, coin limits) is unchanged.

#### 8.2 Liquidity in integers

All products on 128 bits; `MIN` = `common.DexMinimumLiquidity` = 1000 share units.

```
Operation 2, add:  Amount = c (coins offered, > 0), OptData[0:8] = k (tokens offered, > 0)
  pool absent (Z = 0):   z0 = isqrt(c * k)                       floor of the square root
                         refuse unless z0 > MIN
                         C = c, K = k, Z = z0; provider's shares += z0 - MIN
                         (MIN units belong to no record: the pool can never be emptied)
  pool present:          z  = min( c * Z / C , k * Z / K )       integer divisions
                         refuse unless z >= 1
                         c' = ceil(z * C / Z),  k' = ceil(z * K / Z)        (c' <= c and k' <= k)
                         C += c', K += k', Z += z; provider's shares += z
                         only c' coins and k' tokens move; the rest of the offer stays with the provider

Operation 5, remove:  OptData[0:8] = z (shares to burn, > 0), Amount = 0
                         refuse unless z <= provider's shares
                         c' = z * C / Z,  k' = z * K / Z                      (floors)
                         C -= c', K -= k', Z -= z; provider's shares -= z; c' coins and k' tokens to the provider

Operation 6: retired.
```

WHICH LAYER REFUSES WHAT (ruling: shape in `Verify`, state as a skip).

- SHAPE, judged from the transaction alone, in `Transaction.Verify` through `ParseDexOptData`
  (`transaction.go:674-679`, extended to see `Amount`; renamed `DexShapeRefusal`): an operation code
  other than 2, 3, 4, 5 (the retired 6 included); operation 2 with `Amount` <= 0 or token amount <= 0;
  operation 3 or 4 with token amount <= 0; operation 5 with shares <= 0 or `Amount` != 0; OptData not 8
  or 16 bytes, a negative limit, a limit on operation 2 or 5 (the last three as today). Such a
  transaction never enters a pool or a candidate, and a block carrying one is INVALID, like any
  transaction failing `Verify`. Today only the OptData length and limit rules are there; the zero-side
  tests sit in `GenerateOptDataDEX` (`evaluate.go:219`, where operation 2 allows a zero side and 3/4/5 a
  zero amount is a skip) - moving them is a consensus change from genesis, and it is what keeps a
  retired or malformed order from buying block space as a paid skip. `GenerateOptDataDEX` keeps the
  same tests as a defence; they are unreachable for a verified transaction.
- STATE, judged in block application, is a SKIP: the order stays in the block, its fee paid, without
  effect - never a block error. That covers: the token is not registered; the pool is absent for
  operation 3, 4 or 5; isqrt(c x k) <= MIN on a first deposit; z < 1; more shares than the provider
  holds; a coin limit broken; a result outside int64; the provider cannot cover c (the block's reserved
  spend rule, `blockReservedSpend`, judged on the OFFERED c, of which c' <= c is taken); a failed or
  empty balance view; a failed token transfer. This is how today's state refusals of a DEX order behave
  (CLAUDE.md: the unregistered token, the limit, an order the pool cannot price); the builder pins each
  with a test on today's code before the branch is edited.
- Check/apply parity: `CheckBlockTransfers` judges a DEX order on shape, fee and reserved spend only -
  nothing of the pool - so no state refusal can fail a block the check accepted. Pool admission and the
  producer filter additionally hold back an order naming an unregistered token (`DexOrderRefusal`,
  unchanged); they do not judge pool state.

Rounding is in the pool's favour: on add, c' x Z >= z x C and k' x Z >= z x K, so C/Z and K/Z do not
decrease; on remove the floors leave C/Z and K/Z no smaller. Hence a share's claim on each reserve never
falls through liquidity operations, and trades only raise C x K. C >= 1 and K >= 1 hold from the first
deposit on (a sell pays strictly less than C, a buy must leave a token, a burn leaves the MIN units'
part). The first-depositor inflation attack (a tiny first deposit, then a donation that prices later
providers out) fails twice: donations do not enter the recorded reserves, and MIN units stay locked.

Unchanged from 2D and stage 1: the token-registration check before any call into the contract
(`registeredToken`, admission, filter, block), the two metered implicit `balanceOf` views per order
(`DexViewsPerOrder`, `ImplicitViewGas`, a failed or empty view skips the order), `DexTokenCallGas`, the
floor of a DEX order. The token call of operation 2 moves k', computed before the call.

Sites: `blocks/evaluate.go` (`GenerateOptDataDEX`, the DEX branch of `EvaluateSCForBlock`),
`blocks/dexMath.go` (new `mintShares`, `burnShares`, `isqrt128`), `account/dexAccount.go` (replaced),
`transactionsDefinition/dexOrder.go` (the shape rule) and `transaction.go:674` (its call in `Verify`), `blocks.GetBalance`,
`rpc/server` ADEX, front ends (section 16). Guard tests: `TestMintBurnNeverLowersShareValue` (fuzz),
`TestFirstDepositLocksMinimum`, `TestDonationDoesNotMovePrice`, `TestTradeTouchesOnlyPool` (write set of
a trade = pool + trader, with 10^4 providers), `TestLiquidityRoundTripNoProfit` (add then remove returns
at most what was put in), `TestDexShapeRefusedInVerify` (each shape above: `Verify` false, a block with it
invalid), `TestDexStateRefusalIsPaidSkip` (each state case: block valid, fee paid, no DEX record changed).

### 9. Supply (controller's call d)

Record 0x07 holds `balances` (sum of account balances), `staked` (sum of S_e), `rewards` (sum of entry
`rewards` + sum of `unsettled_n`). The typed setters are the only writers of those fields and add their
delta with `common.AddInt64Checked` (an overflow is a block error). The totals are a committed leaf: a
node whose totals differ has another state root.

- Per block, at today's place in `checkBlockAndTransferFunds` (after the EVM/DEX pass, before the
  native transfers): `balances + staked + rewards + reward(h) + BlockFee(h-1) == Supply(h)` - three
  reads instead of two walks (`GetSupplyInAccounts`, `GetSupplyInStakedAccounts`).
- After block h: `balances + staked + rewards + BlockFee(h) == Supply(h)`. The view-input record `NW`+h
  (section 10.2) carries the three totals, so `services.SupplyInvariantDelta(h)` and
  `consistentRewindTarget` read one small key instead of three snapshots.
- That the totals equal the sums over the leaves is proved by construction (the setters) and verified
  offline by `CheckStore` (section 17), which recounts every record. Per-height history older than the
  `NW` retention cannot be re-checked from the database; it was checked by every node when the block
  applied, against a committed leaf.

### 10. Historical readers (controller's call e)

#### 10.1 Who reads the past

| Reader | Asks for | Today | 3F |
|---|---|---|---|
| fork gate (`verifyCompetingBlock`): producer eligibility, A4, lottery evidence for the competing block at height `index` | the view for judging block `index`, from state at index-1 or up to W lower | `ReadStakingSnapshotNear(index-1, W)` + `ViewAt(index)` | `account.HistoricalView(index, W)` |
| `linkedHeader`, `verifiedAheadTop`, `CheckLotteryEvidence` for a header at height g | the view for judging block g | the same with g, or the live state when g-1 is the tip | `HistoricalView(g, W)`; `LiveView(g)` when g-1 is the tip |
| `SupplyInvariantDelta`, rewind target checks | totals at a persist point | three snapshots | `NW`+h |

`HistoricalView(blockHeight, maxGap) (*DelegatedView, stateHeight int64, err error)`. The argument is,
as for `LiveView` and today's `ViewAt` (`delegatedView.go:68-79`), the height h of the BLOCK BEING
JUDGED: the view answers `OperatorAt(n, h)`, matured stake as of p = h - 1, and `view.Height()` = h
(what `SettleAttestations` checks, `attestations.go:285-288`). It reads the `NW` record at the highest
stored height q <= h - 1 with (h - 1) - q <= maxGap (one `KeysAfter` seek) and decodes it into the same
`DelegatedView` as `NewDelegatedView` builds (section 4.2: exact for every p >= q). `stateHeight` = q is
what the fork gate compares with the parent's height for ruling R23 ("only on a snapshot AT the parent",
`fork_verify.go:156`: A4 runs iff q == index - 1). No record in range is today's "no staking snapshot near the parent": refused, nobody charged.
A failed read is a local fault. `StakingSnapshot`, `ReadStakingSnapshotNear/At`,
`NearestStakingSnapshotHeight` are deleted; their callers (`blocks.ProducerEligibleIn`,
`AuthorizeAttestationSignersIn`, the lottery evidence, `services/syncService`) take the view.

#### 10.2 The record

```
NW + height(8 BE):
  balances i64 || staked i64 || rewards i64
  || n u16 || n x ( id u8 || total i64 || stakeChangedAt i64 || operator addr || pendingOperator addr
                    || pendingSince i64 || m u16 || m x ( height i64 || amount i64 ) )      ascending id
```

one item per delegated record that is not default, its schedule cut at the persist height. Size: 26
bytes + per id 67 + 16 per schedule item, at most 26 + 255 x (67 + 37 x 16) = 168,071 bytes; 17 KB with 255
active ids and empty schedules; under 300 bytes on a three-validator network. Independent of the number
of stakers.

Written by every persist point inside the persist batch (`extraPuts`), from the mirror of section 12.3.
Retention: `common.NativeViewRetentionBlocks` = `MaxForkRewindDepth` + W +
`MaxBlocksBetweenPersistPoints()` = 128 + 36 + 21 = 185; each persist batch deletes the `NW` keys below
h - 185, oldest first, at most 64 a batch (`extraDeletes`); a rewind deletes those above its target in
its commit batch. Worst case on disk 185 x 168 KB = 31 MB. `NW` is node-local (not hashed, not
journalled): it is a function of committed state at a height the node already validated.

Guard tests: `TestHistoricalViewEqualsLiveViewAtItsHeight`, `TestHistoricalViewStaleUpToW` (against a
store rewound to the height asked), `TestViewRecordSizeBound`, `TestViewRecordsPruned`.

### 11. Persist points, rewind, start-up, failure policy

#### 11.1 A persist point

The persist points are 2D's (every live block, every sync batch end, every `NumberOfHashesInBucket`
blocks, the end of a kept-suffix re-application, genesis). `blocks.StorePersistPoint(h)` loses its
native part - there is no `StoreAccounts`, `StoreStakingAccounts`, `StoreDexAccounts` - and is ONE call,
`blocks.PersistStateOrDie(h)` (today `PersistEVMStateOrDie`), i.e. one `Store.Persist`, one RocksDB
batch:

```
changed ES/ER/EC/EN/EA/ET keys            (2D)
changed NV keys (both classes), changed NT keys
EU + h (all chunks): the 2D body + the native section;   pruned EU keys, F
EM: E = h, evmRoot, nativeRoot, both root references
NW + h;  pruned NW keys
SC + h = StateRoot(h)                      last key of the batch
```

All or nothing. The 2D ordering tests ("the snapshots already written when the EVM batch fails") are
replaced by one per site: a failed batch leaves E, `SC`, `NV` and `NW` exactly as before the call and the
node stops. "A failed store of a native snapshot is only logged", `account.CheckSnapshotsLoadable`,
`account/snapshot*.go`, `heightMeta.go` and the shutdown stores in `cmd/mining/main.go:166-198` are
deleted: the state on disk is the last persist point, a clean shutdown writes nothing.

#### 11.2 Worst cases of one persist point (modelled, not measured; 10^6 native leaves)

| Block | Records changed | Batch | Undo record | Hashes |
|---|---|---|---|---|
| 5,000 transfers from 5,000 senders creating 5,000 accounts | 10,000 accounts, 10,000 counter records, totals, 1 delegated record, 1 entry | ~1.1 MB values + ~9 MB tree nodes (at most 20 MB) | ~0.9 MB | ~10^5 (at most 2x10^5) |
| the same, at 10^3 leaves | the same | ~1.1 MB + ~4 MB | ~0.9 MB | ~5x10^4 |
| full DEX block (439 orders, distinct traders and pools) | 439 pools, 439 accounts, <= 439 shares, the DEX account, totals | < 0.2 MB + ~1.5 MB nodes (EVM token slots as 2D) | < 0.1 MB | ~2x10^4 |
| a block paying 255 delegated accounts | 255 delegated records, <= 256 entries, totals (today: every staker of them) | < 0.5 MB | < 0.3 MB | ~10^4 |
| scheme break voiding L = 10^5 young masked locks (10^8 QWD locked within a week) | 10^5 entries, <= 10^5 accounts, <= 255 delegated records, index keys | ~25 MB values + ~90 MB nodes | ~25 MB | ~10^6 (seconds) |
| ordinary block (50 transfers) | ~100 accounts, 100 counters | ~0.2 MB | ~10 KB | ~2,000 |

Today every one of these costs the 200 MB accounts snapshot and two 898 ms roots at 10^6 accounts.

#### 11.3 Journal retention

2D's rules for the one journal: records at or below h - `SnapshotRetentionBlocks` leave, oldest first,
at most `JournalPrunePerPersist` a batch, F moves in the same batch;
`common.CheckRetentionCoversRewinds` is unchanged. The native part adds, under a sustained attack of
5,000 new accounts in every block, ~0.9 MB x 4,320 = ~4 GB to 2D's ~13 GB worst-case window (each such
block costs its 5,000 fees and leaves 10^4 permanent leaves).

#### 11.4 Rewind and a failed block

`services.resetAccountsAndBlocksSyncLocked` keeps its shape and its "every refusal before anything is
touched" rule. Refusals: the target's schemes; `blocks.CanRewindState(target)` (`SC`+target exists,
target in [F, E], a whole decodable undo chain, native sections included; `NewStateRewindTargets` judges
all candidates in one walk). The three snapshot loads (`helperReset.go:261-271`) become
`blocks.RewindState(target)`: `PrepareRewind` restores EVM and native values in the overlay and
recomputes both roots, the state root must equal `SC`+target, `CommitRewind` writes one batch (values,
nodes, `EM`, the `SC` and `NW` keys above the target deleted), then `account.ReloadMirrors()` (section
12.3). Any failure after the first write is fatal, as today (`EVMRewindError`, operator step (a)).
Cost: the hashes of what is undone; no O(state) load.

A block that fails after it changed state (`ResetAfterFailedBlockLocked`) returns to the last persist
point: on the live path that is the parent and the reset is `Store.Discard()` + `ReloadMirrors()` -
O(changed records), no disk read of the state, no rewind; in a sync batch it is the batch's start, as
today (today: three snapshot loads of everything). The pools, the key registry and the block index are
reset as today.

#### 11.5 Start-up

`blocks.InitStateDB` opens the store (reads `EM`), binds it to `account` (`account.BindStore`), and
`ReloadMirrors()` reads 255 delegated records, the totals and the breaks list: O(1) keys, no
`LoadAccounts`/`LoadStakingAccounts`/`LoadDexAccounts` (`cmd/mining/main.go:115-200`,
`helperLoadBlockchain.go:88-94`). `checkMainChain` walks from min(block tip, E) and compares `SC` with
`EM`'s roots as 2D does with the evmRoot; its fall-through rewind uses 11.4. A database whose only block
is genesis requires `SC`+0. The classes `errEVMStoreUnusable`, `errEVMJournalDamaged`,
`errChainHeightUnreadable` keep their meaning for the whole store.

#### 11.6 Failure policy

As 2D, for the whole state:

- A failed READ, or a stored value that does not decode (section 0), during block application, a view or
  any other reader is a LOCAL fault: the typed getters of `account` panic with the storage-fault value
  (`stateDB.StorageError`, whose definition moves to `common.StorageError` with a type alias left in
  `stateDB`, so `account` can raise it and every existing `recover` keeps working). The entry points of
  stage 3A (`blocks.GuardLocalFault`, application's own recover, `serverrpc.safeDispatch`) already turn
  it into "no verdict": block not applied, state at the parent, nobody charged, pool admission
  `refusedLocalFault`, the producer holds the item back, RPC answers an error. Native reads happen at
  more entry points than EVM reads did (`Verify`, the nonce service, the producer filters, the fork
  gate); `TestNativeFaultAtEveryBlocksEntryPoint` / `...ServiceEntryPoint` extend the 3A tests with a
  faulting backend. An entry point missed crashes on a disk fault (fail-stop), never gives a verdict.
- A failed WRITE of the persist batch or of a rewind's batch breaks the store (`ErrStoreBroken`) and
  the node stops (`EVMStateFatal`, texts say "the state" instead of "the EVM state").
- Operator steps (a)-(f) of CLAUDE.md are unchanged except the tool's name (section 17) and the removal
  of "a native snapshot failed to store / does not load", which can no longer happen.

#### 11.7 What stays outside the root (controller's call f)

The escrow and multisig pools, the key registry (`PK`/`PR`/`PB`/`PS`/`PJ`) and `HS`/`HR`/`HK` are not
in the state root and not in the persist batch, as today. Left open, unchanged by 3F: two nodes whose
pools or registries differ are not told apart by the root until a settlement or a signature check gives
different state or verdicts; the pools and the registry are written before the persist batch, so a stop
in between leaves them ahead of the state (3A's start-up undo of the registry and the pools' own reload
handle it); none of them is covered by `checkState`. Moving them into the store is the natural next
stage and needs no change to the engine (a new record type each).

### 12. Concurrency

#### 12.1 Locks

| Lock | Today | 3F |
|---|---|---|
| `common.BlockMutex` | serialises block application, sync batches, rewinds | the same, and it is THE WRITER ROLE of the native space: every `Put`/`Delete`, `NativeRoot`, `Persist`, `Discard`, rewind runs under it |
| `blocks.StateMutex` | the EVM store, held for the root and the persist commit | the EVM side only, as today |
| `AccountsRWMutex`, `StakingRWMutex`, `DexRWMutex` (143 uses) | the three maps | deleted; two internal locks, never held by a caller: `NativeSpace.mu` in `core/stateDB` and `account.mirrorMu` |

`stateDB` cannot import `account`, so there are two locks, each in the package that owns the data:

- `NativeSpace.mu` (RWMutex, `core/stateDB`) guards the native overlay maps, the read cache and the
  generation counter. `Get` takes it shared; `Put`/`Delete` exclusively for the map update; a backend
  read on a cache miss runs with no lock held and inserts under the fence of section 1.2 (RocksDB reads
  are thread-safe; `MemBackend` gets a mutex). The native tree-node maps are touched only by the writer
  role. `NativeRoot()` collects the dirty list under the shared lock and hashes with no lock.
  `NativeSpace` shares no field with the EVM side of `Store`, so native readers never need `StateMutex`.
- `account.mirrorMu` (RWMutex, `account`) guards the mirrors (12.3). A setter takes it exclusively,
  calls the engine (`Put`, which takes `NativeSpace.mu`), updates the mirror, releases. A mirror reader
  takes it shared and touches no engine lock.
- `Store.Persist` runs under `BlockMutex` and `StateMutex` (as today for the EVM side). It builds the
  batch and writes it holding neither internal lock, then takes `NativeSpace.mu` exclusively only to
  fold the overlay into the read cache and move the generation. It never touches `mirrorMu`: a persist
  changes no value. `Discard` and a rewind change the space under `NativeSpace.mu`, return, and THEN the
  caller in `blocks` runs `account.ReloadMirrors()` (which takes `mirrorMu`, then reads).

LOCK ORDER, outermost first: `common.BlockMutex` -> `blocks.StateMutex` -> `account.mirrorMu` ->
`NativeSpace.mu`. No code path takes them in another order: the engine never calls into `account`
(no callback), and `account` never takes `StateMutex`. EVM execution holds `StateMutex` and reaches
native balances through `account`'s getters and setters, which is the order above. The race tests
(Testing) assert the order with a lock-rank checker in the test build.

Result: no reader of native state waits for a root computation, a persist write or a rewind's hashing;
today readers of the maps are not blocked by a root either (it takes read locks), but every WRITER is,
and RPC views wait for `StateMutex` during the root - that EVM-side wait stays (2D known limit).

Builder's proof obligation: every production caller of a native setter, of `ComputeStateRoot` and of a
persist holds `BlockMutex` (block application, sync batch, kept-suffix re-application, rewind, genesis,
the producer's candidate root). A test build tag makes the setters assert it.

#### 12.2 What readers outside application see (controller's call c)

The live state, record by record, as today: while block h is being applied a reader may see some of its
writes and not others (today's per-map locks give the same). When the block fails, `Discard` removes
them. A reader that needs several records of one instant (the VALS reply, a view construction) reads
the mirror under one shared hold or accepts the same per-record freshness as today; no reply is built
across a `Discard` (the store's generation counter is read before and after, and the reader retries
once). Pool admission and `Verify` judge against the live state as now; the block check re-judges.

#### 12.3 Mirrors

Decoded copies, write-through under `account.mirrorMu`, of: the 255 delegated records, the totals, the breaks
list. They are caches of store reads - rebuilt by `ReloadMirrors()` after `Discard`, a rewind and at
start (257 point reads) - never a second source: a setter writes store and mirror in one exclusive
hold of `mirrorMu`. `DelegatedView` construction, `GetStakedInDelegatedAccount`, `OperatorAt`,
`GetStakedInEligibleDelegatedAccounts`, top-128, RANDAO reads, the supply check and normalisation read
only mirrors: no backend read, O(255) at most.

### 13. The balance bridge to the EVM

Balances stay native (2D). `StateAccount.AddBalance/SubBalance` (`core/stateDB/methods.go:354-392`)
keep their shape: journal `balanceChange{addr, prev}`, then `account.SetBalance(addr, next)`; a revert
replays `SetBalance(addr, prev)` in reverse order. The composition is two layers, the EVM transaction
journal ABOVE the native overlay: the journal holds only previous balances, the overlay holds records.
`SetBalance` is a balance setter in the sense of 2.4: it rewrites the balance field of the STORED record
as it stands (it does not normalise, cut or tidy anything), deletes the key only when the stored record
becomes balance 0 with mask 0, and moves `totals.balances` by the difference. Therefore replaying
`prev` restores the exact prior bytes of the record - or its absence, when it was absent and `prev` is
0 - and the totals; the overlay entries are clean again (`cur` = `base`, 1.2). After a reverted call or
transaction every record equals what it was before it: nothing
reaches the root, the batch or the undo record - 2D's rule that a failed call writes nothing now holds
for balances too (today a reverted transfer to a fresh address leaves a zero account, recon A.1).

VIEWS never write the native store. `StateAccount` gets a view mode (set by `blocks.implicitView` and
`GetViewFunctionReturnsRPC`): balance changes go to a map private to the run, `GetBalance` reads it over
`account.GetBalance`, and it is dropped at the end. Reason: an RPC view runs under `StateMutex` only
(`evaluate.go:973`), without `BlockMutex`; today its transient `account.SetBalance` and the revert that
restores `prev` can interleave with a native transfer of a block being applied and overwrite it (I read
no lock that prevents it; the builder confirms with a race test before and after). With the view mode
the writer role is never needed for a view, and the defect is gone whether or not it was reachable.

Guard tests: `TestRevertedTransferLeavesNoRecord`, `TestViewWritesNoNativeRecord` (overlay empty after
RPC and implicit views that move value), `TestViewBalanceIsolatedFromBlockApplication` (-race).

### 14. Genesis

`genesis/genesis.go` writes through the same setters as block application, under `BlockMutex`:
allocations (`SetBalance`), staking entries (`Stake` at height 0; locks with payer = the staker and mask
0, `StakeLockedFor`), `ApplyGenesisOperatorChanges`, the recipients' policies in force at 0, no pool.
Genesis stake is MATURED AT ONCE, as today (`inMaturityWindow` excludes height 0): a stake set at height
0 adds to `stake` and `total` and records NO deposit item and NO schedule item; `lastStakeHeight` and
`stakeChangedAt` take the values today's `stake` at height 0 gives (0). So `MaturedAt(n, p)` = total_n
for every p >= 0 until a later deposit, and a genesis validator passes `ProducerStakeMatured` at block 1.
`TestGenesisStakeMaturityUnchanged`, written against today's code first, pins `MaturedAt` and producer
eligibility for the first 40 heights. Genesis validation refuses repeated staking allocations for the same decoded
address and delegated id before writing any state. Different delegated ids for one address are allowed.
Order of the genesis writes: allocations in config order, staking
entries in config order (each: stake, then its locks), policies, `RecordTouchedOperatorCandidates(0)` and
`PromoteDueOperators(0)` (step 6(e) alone; no reward, no RANDAO commit, no `ExpirePacing`), then the
persist. `genesis.validateGenesisLocks`/`validateGenesisPolicies` are unchanged. The accumulator fields
start at zero; `stakers` and `total` come from the setters.
Totals arise from the setters and must equal the genesis supply (checked before the persist). Then
`StorePersistPoint(0)`: the batch of 11.1 with `SC`+0 and `NW`+0. A stop during genesis leaves no
`SC`+0: operator step (d), delete the database.

### 15. The store API (what the ~250 call sites move to)

Package `account` keeps its exported function names wherever the meaning is unchanged, so most call
sites change only where they touched a map or a lock. The seam:

```go
// account/store.go - implemented by stateDB.Store's NativeSpace, bound once by blocks.InitStateDB.
type KV interface {
    Get(typ byte, key []byte) (value []byte, found bool, err error)
    Put(typ byte, key, value []byte) error        // value non-empty; error only stateDB.ErrStoreBroken
    Delete(typ byte, key []byte) error
    Scan(typ byte, prefix, after []byte, limit int) (keys, values [][]byte, err error)   // ascending
    Generation() uint64                           // moves at Discard, rewind, persist
}
func BindStore(kv KV)
func ReloadMirrors()
```

Fault behaviour of everything below: a read error or a decode error panics with `common.StorageError`
(11.6); results therefore keep meaning "the answer", booleans "the rule holds". A rule refusal is a
returned `error` as today. Setters must run under `BlockMutex`.

```go
// accounts (types 0x01, 0x40)
func GetAccount(addr [20]byte, height int64) Account            // normalised (7.1); default if absent
func AccountStored(addr [20]byte) bool                           // a 0x01 key exists: the sender rule (2.3) only
func SenderKnown(sender [20]byte, unstakeOrWithdrawFrom int) bool   // the sender rule; 0 = no staking clause
func GetBalance(addr [20]byte) int64
func SetBalance(addr [20]byte, v int64)                          // the EVM bridge; v >= 0
func AddBalance(addr [20]byte, delta int64) error                // checked; refuses a negative result
func UpdateAccount(addr [20]byte, height int64, f func(*Account) error) error
        // read normalised, f edits, write (delete if default), index 0x80 and totals kept; f's error = no write
// kept names, now thin wrappers over UpdateAccount: SetAccountCommitments, OpenAccountCommitments,
// SetOpeningSpare, ConsumeAccountRecoveryCommit, SetPendingPolicy, ClearPendingPolicy, PromoteDuePolicies(h)
func HistoryCounters(addr [20]byte) (sent, received, stakeEvents int64)

// binds (0x02, 0x81)
func GetRecoveryBind(key [32]byte) (RecoveryBind, bool)
func AddRecoveryBind(key [32]byte, b RecoveryBind) (added bool)  // a repeated bind keeps the first
func DeleteRecoveryBind(key [32]byte)
func PruneRecoveryBinds(height int64) int

// staking (0x03, 0x04, 0x82, 0x83)
func GetDelegated(n int) Delegated                               // mirror
func GetStakingEntry(n int, staker [20]byte) StakingEntry        // default if absent
func Stake(staker [20]byte, n int, amount, height int64, operational bool) error
func Unstake(staker [20]byte, n int, amount, height int64) error
func StakeLockedFor(staker, sender [20]byte, n int, amount, locked, release, height int64, slots uint8) error
func Withdrawable(n int, staker [20]byte) int64                  // rewards + accrued
func WithdrawReward(staker [20]byte, n int, amount, height int64) error
func DistributeReward(n int, amount, height int64)               // 5.1; requires total > 0
func CreditReward(n int, staker [20]byte, amount, height int64)
func VoidLocks(slots uint8, height int64)
func RecordTouchedOperatorCandidates(height int64); func PromoteDueOperators(height int64)
func RestartPendingOperatorChanges(height int64)
func GetRandCommit(n int) (hash [32]byte, height int64); func SetRandCommit(...); func ClearRandCommit(n int)
func ScanStakers(n int, after [20]byte, limit int) []StakingEntry        // RPC, tools
func StakingOf(staker [20]byte) []StakingPosition                        // 255 point reads
func LiveView(height int64) *DelegatedView
func HistoricalView(blockHeight, maxGap int64) (v *DelegatedView, stateHeight int64, err error)
        // blockHeight = the block being judged (10.1); err = no record within maxGap below blockHeight-1
func ExpirePacing(height int64)                                           // 6.6

// DEX (0x05, 0x06)
func GetPool(token [20]byte) Pool; func SetPool(token [20]byte, p Pool)
func GetShares(token, provider [20]byte) int64; func SetShares(token, provider [20]byte, z int64)
func ScanPools(after [20]byte, limit int) []PoolOfToken
func ScanProviders(token, after [20]byte, limit int) []ProviderShare

// supply, breaks (0x07, 0x08)
func Totals() SupplyTotals
func RecordSchemeBreak(height int64); func SchemeBreaks() []int64
```

Removed: `Accounts`, `StakingAccounts`, `DexAccounts` (the maps), the three mutexes, `Store*`/`Load*`
snapshot functions, `SnapshotSupply`, `StakingSnapshot`, `SetAccountByAddressBytes` as a creator,
`GetSupplyInAccounts`/`GetSupplyInStakedAccounts`, `Reward` (per staker), `distributeReward`. The plan
writer cuts tasks along the comment groups above.

Tests. No compatibility shim keeps the maps alive, in production or in tests. `blocks.UseMemEVMBackendForTest`
(renamed `UseMemStateBackendForTest`) binds a memory backend for the whole state; `account` gets
`UseMemStoreForTest()` for packages below `blocks`. `account/testhooks.go` offers what the 114 test
files did by writing maps: `SetAccountForTest(Account)`, `SetStakingEntryForTest(n, StakingEntry)` (it
goes through the real setters' bookkeeping: delegated aggregates, schedule, totals, indexes),
`SetPoolForTest`, `SetSharesForTest`, `ResetStateForTest()`, `AllAccountsForTest()`,
`CheckInvariantsForTest(t)` (the offline checker's invariants on the memory store, called at the end of
every converted test file's `TestMain` or in a `t.Cleanup`). Tests that asserted per-block reward
details or per-provider DEX balances are rewritten to the new semantics, not adapted by a shim; tests of
snapshot store/load/prune are deleted with their subject. The hooks are first implemented on the old
maps and the test files converted to them BEFORE any rule or storage changes (work package W4), so
later packages change the hooks' implementation, not the tests.

### 16. RPC and front ends

| Reply | Today | 3F |
|---|---|---|
| `ACCT`, `DETS` (20-byte key) | the account's marshal, pending policy fields | `addr(20) \|\| u32 len \|\| account record of 2.2 \|\| sent i64 \|\| received i64`; the record is the NORMALISED value as of tip + 1 (7.1) and the 9-byte default record for an unknown address |
| `PUBA` | key facts + commitments, pending ones read raw | the same JSON; `recoveryPending`/`sparePending` from the normalised value |
| `STAK` (staker, id) | entry marshal (with details) + locked | one POSITION (below) |
| `ACCS` (staker) | 4-byte count + a blob per id with stake or rewards | `count u32` + count POSITIONs, ascending id, one per id whose entry exists (255 point reads) |
| staking history | inside the entry's details, rewards per block | new no-wallet command `SHIS` (below); no reward-per-block rows |
| `VALS` | JSON: `totalStaked`, per id `id`, `delegatedAddress`, `operatorAddress`, `totalStaked`, `stakerCount`, `isOperational`, `pendingOperatorAddress`, `pendingOperatorFrom` (`server.go:1573-1631`; there is no staker list in it - the first version of this document misread it) | the SAME JSON, field for field, built from the delegated records (`stakerCount` = `stakers`); consumers need no change |
| stakers of a delegated account | not offered | new no-wallet command `STKR` (below) |
| `ADEX` (token) | marshal of the whole pool with every provider | fixed 56 bytes (below) |
| `LTKN`, `GTBL`, `VIEW`, `STAT` | - | unchanged; `STAT`'s supply figures read the totals |

Byte layouts (all integers little-endian, i64 as two's complement, as section 0; the request is the
command's four letters followed by the fields given):

```
POSITION   = id u8 || accrued i64 || locked i64 || u32 len || entry record of 2.2
             (entry.rewards = settled; withdrawable = entry.rewards + accrued; locked = sum of LockedRemainder at tip + 1)
STAK  req  = staker(20) || id u8            reply = POSITION (len 0 and zeros for no entry)
ACCS  req  = staker(20)                     reply = count u32 || count x POSITION
ADEX  req  = token(20) [ || provider(20) ]  reply = coinPool i64 || tokenPool i64 || totalShares i64
                                                    || providerShares i64 || providerCoin i64 || providerToken i64 || spotPrice i64
             providerCoin = providerShares x C / Z, providerToken = providerShares x K / Z (floors; 0 without provider or pool);
             spotPrice = today's TokenPrice definition (coin base units per whole token, saturating), computed on read;
             an unknown token answers 56 zero bytes
SHIS  req  = staker(20) || before i64 (0 = from the newest) || limit u16 (1..100)
      reply = count u16 || next i64 (pass as `before` for older events; 0 = none) || count x ( seq i64 || HK event, 38 bytes of 7.4 )
STKR  req  = id u8 || after staker(20) (zeros = from the start) || limit u16 (1..200)
      reply = count u16 || more u8 || count x ( staker(20) || stake i64 || rewards i64 || accrued i64 || flags u8 )
```

`SHIS` and `STKR` are unused command names today (the builder confirms against the dispatch table and
picks others if not). One decoder per reply lives in package `account` (`DecodeAccountReply`,
`DecodePosition`, `DecodePositions`, `DecodeDexView`, `DecodeStakingEvents`, `DecodeStakers`) and is the
only decoder the web UI, the website, Qt, the explorer, `keyactions`, `recoveryplan`, the wallet's
hold-fee helper (`ApplyHoldFeeFromAccount`) and the saleBot (`cmd/saleBot/config.go`, the ACCT read)
use; `Account.Unmarshal` of a reply is removed with the old marshal, so a consumer that was not moved
does not compile. A reply that does not decode is an error shown to the user, never a zero account or
a zero position (as the GTBL rule).

`keyactions.ReplyCache` keeps sharing `STAT`/`VALS` for a block interval. Every list reply is paged and
bounded; no RPC walks the account space.

Front ends (`cmd/webui/handlers/handlers.go`, `cmd/website/handlers/wallet_handlers.go`,
`dex_handlers.go`, `cmd/gui/qtwidgets/staking.go` and the DEX widgets, `keyactions/governance.go`,
`cmd/explorer`):

- Staking position: "Staked", "Locked", "Rewards: S settled + A accrued = W withdrawable"; the
  withdraw form accepts up to W (the node settles first). The per-block reward list is gone; "History"
  shows stakes, unstakes, locks received and paid, reward withdrawals and lock voids from `SHIS`. Texts
  on operators, locks and policies (2C) are unchanged.
- DEX: "Your pool share: z of Z (p%), worth c QWD + k TOKEN now". Add liquidity keeps its two amount
  fields, labelled as maxima, with the note "taken in the pool's current ratio; the rest stays in your
  account" and, for a token without a pool, "the first deposit sets the price; 1,000 share units stay
  locked in the pool". Withdraw takes shares or a percentage (operation 5); `withdrawQWD` (operation 6)
  is removed from the web UI, the website and Qt (`handlers.go:2185-2210`, `dex_handlers.go:308-310`).
  Trade forms are unchanged.
- Explorer: account and validator pages read the replies above; the rich list, if any, is paged.
- The saleBot reads `DETS`/`STAT`/`PUBA`/`ACCT` only and needs no change beyond the reply decoders it
  shares.

### 17. Tools

- `cmd/checkState` replaces `cmd/checkEVMState` (same flags, same exit codes 0/2/1, node stopped,
  read-only open); it runs `stateDB.CheckStore`, which keeps every EVM check and adds, for the native
  space: (1) every `NV` value decodes and re-encodes to the same bytes, and is not a default record;
  (2) `nativeRoot` in `EM` equals the NAIVE `ReferenceRoot` (tags 0x06/0x07) over all committed records,
  never the incremental code; (3) every `NT` node is re-hashed on a walk from the root - no orphan, no
  node with fewer than two leaves below it; (4) the invariants: totals = the recount of balances, stakes,
  `rewards` and `unsettled`; per id `total`, `stakers`, the schedule above the record's cut (4.2), the
  accumulator invariant (5.1); per pool `totalShares` = MIN + the sum of its share records, a pool only
  for a registered token, the DEX account's balance at least the sum of `coinPool`; (5) indexes 0x80,
  0x81, 0x83, 0x84 equal the sets recomputed from the records, 0x82 holds at least the masked locks of the last
  week; (6) the journal chain from E to F with the native sections, each record undone in memory against
  the roots it names (`-journal`, `-journal-depth`); (7) `NW`+E equals the view inputs recomputed from
  the records, and no `NW` or `SC` key lies above E. One corruption gives one error naming its key.
  Memory: O(contracts) as today plus 64 bytes per native leaf for the reference root (64 MB at 10^6
  accounts); the builder streams it from a sorted temporary file if it wants the bound lower.
- `cmd/checkSupply [from to]`: for each height with an `NW` record, totals + `BlockFee` == `Supply`;
  heights without a record are reported as "not kept", not as a failure. `cmd/scanChain` opens the store
  read-only for the tip state it reads (`main.go:194`); its history rules are unchanged.
- State dump (`QWID_STATE_DUMP_DIR`, `state-<h>-mismatch.txt`): the evmRoot, the nativeRoot, the totals,
  and the native records changed since the last persist point as `type key = value` / `deleted` in hex,
  sorted; the EVM part as 2D.

### 18. Protocol constants (3E section 11)

`ProtocolVersion` = `"3F-1"`. Added to the protocol-constants list (so to `GenesisConfigDigest` v2 and
the ChainTag): `NativeTreeTags` (0x06, 0x07), `NativeRecordTag` (0x08), the committed record type bytes
0x01..0x08 with their names, the state-root section tags `"native"` and `"evm"`,
`RewardAccumulatorScaleBits` (64), `DexMinimumLiquidity` (1000). Removed: `StakingDetailsRetentionBlocks`
(no rule reads it; the constant is deleted). Not in the list, node-local: `NativeViewRetentionBlocks`,
the read-cache size, the local type bytes, the lazy index-cleanup rate. 3E's coverage test (every
consensus constant is in the list) is updated in the same task as each constant. `EVMRules` is
unchanged; `TestEVMSourcesPinned` fires on `blocks/evaluate.go` (the DEX branch) and is re-pinned with
that decision recorded.

### 19. Pre-existing defects this design removes

| # | Defect (source) | How it goes |
|---|---|---|
| P1 | staking snapshots are never pruned (recon C.4) | no snapshots |
| P2 | shutdown stores `StoreAccounts(-1)`/`StoreDexAccounts(-1)`/`StoreStakingAccounts(-1)` write keys at height -1 (recon C.3, `cmd/mining/main.go`) | shutdown writes nothing |
| P3 | the per-block supply walk over all accounts and staking entries (recon B, `processBlock.go` ~1596) | the totals record |
| P4 | a reverted EVM transfer to a fresh address leaves a zero account for good (recon A.1) | existence rule |
| P5 | an RPC view's transient balance writes run without `BlockMutex` (section 13; to be confirmed) | view mode |
| P6 | `PruneRecoveryBinds` walks every bind in every block; the break voids walk every account and entry | indexes, lazy voids |
| P7 | a failed native snapshot store is only logged and makes its height unusable | no separate native write |
| P8 | a producer reward nobody can take is a block error (`left != 0`) | the operator's entry takes it |
| P9 | `ADEX` builds a reply O(providers) and `STAK`/`ACCS` O(staking details) on an unauthenticated RPC | fixed-size replies |
| P10 | recon B.1 states the root's integers as big-endian (document only) | section 0 |

### 20. Every loop that remains, and its bound

| Where | Loop | Bound |
|---|---|---|
| per block | view construction, operator promotion/restart, `NW` record | 255 ids x <= 37 schedule items |
| per block | rewards | 1 + number of attesting accounts (<= 255) delegated records, 1 entry |
| per block | due policies, expiring binds, expiring pacing memory, lazy index cleanup | items due; cleanup <= 64 |
| per touched delegated account | operator-candidate scan | entries with stake >= the winner's own stake (1 without stacked third-party locks) |
| per scheme break | lock voids | masked locks of the last 60,480 blocks |
| per root | tree update | changed committed records x log2(leaves) |
| per persist | journal and `NW` pruning | <= 64 + 64 keys |
| per rewind | undo | records changed above the target |
| start-up | mirrors | 257 point reads |
| RPC | `ACCS` | 255 point reads; lists paged (<= 200 a page) |
| offline only | `checkState` | everything |

Nothing in a per-block path is proportional to the number of accounts, staking entries or providers.

## Frozen vectors

New file `account/testdata/native_vectors.json`, FROZEN like `smt_vectors.json` (regenerate only with
`-update-native-vectors`, only for a deliberate consensus change), checked by `TestNativeVectors`:

1. For each committed type, at least four records (minimal, every optional group, maximal lists, a
   boundary value such as a negative-free i64 maximum): the record as JSON, its bytes, path(type, key),
   V(type, value).
2. Tree vectors: sets of 0, 1, 2, 3, 17 and 1,000 records (seeded) with `nativeRoot`; one set before and
   after a delete that collapses a subtree.
3. `StateRoot` for three (nativeRoot, evmRoot) pairs, the all-empty state included.
4. Accumulator: sequences of Distribute/Settle/withdraw with every intermediate `acc`, `rem`,
   `unsettled`, `rewards`, including total = 1 with the largest amount, a 2^58 stake, and a settlement
   whose fraction is 2^64 - 1.
5. Maturity: a history of deposits, unstakes and a void with the entry bytes, the delegated schedule
   and `MaturedAt` at each of the next 40 heights.
6. DEX: first deposit (isqrt cases: perfect square, one below, a product above 2^64), a later deposit
   off the pool's ratio, a burn, each with c', k', z and the pool after.
7. The lazy break rule: (pending height, breaks list, read height) -> present/absent at every boundary.

`core/stateDB/testdata/smt_vectors.json` must not change. `docs/chain-tag-vectors.md` is regenerated for
`3F-1` (its test already forces it).

## Testing

- **Reference fuzz** (2D's pattern): `FuzzNativeTreeAgainstReference` - random puts/deletes of typed
  records through the real setters against `ReferenceRoot` over a naive map; `TestNativeOpsMatchReference`
  - a seeded 10^4-step run of every setter with roots compared at random points, a persist/rewind/discard
  mixed in.
- **Engine**: persist then rewind restores bytes, roots, indexes and counters exactly
  (`TestRewindRestoresNativeAndLocal`); EVM-only, native-only and mixed persist points; undo chain with
  chunking; `TestEVMVectorsUntouched` (= the existing `TestVectors`, named in the plan as the gate of
  every engine task).
- **Reward parity** (`TestRewardParityWithPerBlockPayout`): a simulation keeps today's `distributeReward`
  (copied into the test as the oracle) beside the accumulator over 10^5 blocks of seeded stakes,
  unstakes, locks, operator percentages, attester payouts and withdrawals; asserts per staker
  |new - old| <= settlements + paid blocks, per account sum(new) + rem-equivalent + unsettled = sum(old),
  the operator's total = the sum of its cuts, and the supply equation at every block.
- **Maturity, breaks, DEX, existence**: the guard tests named in sections 2-10.
- **Root cost** (`TestNativeRootCostIndependentOfTotal`, heavy case under `QWID_HEAVY_TESTS`): a block
  of 50 transfers at 10^3 and at 10^6 accounts: hashes and backend reads within 2.5x, wall time of
  root + persist under 50 ms at 10^6; a block paying a delegated account with 10^5 stakers writes
  <= 3 staking records; a trade in a pool with 10^4 providers writes 2 records.
- **Persist sites**: per site (live commit, sync batch end, bucket boundary, kept-suffix end, genesis) a
  test that fails the batch and requires E, `SC`, `NV`, `NW` untouched and the fatal stop; a crash
  between pools/registry writes and the batch restarts at E.
- **Faults**: the 3A entry-point tests with a backend that fails native reads; a corrupted `NV` value
  is a local fault, never "absent".
- **Check/apply parity**: 2C's parity tests re-run on the new setters; a new one drives random valid
  blocks through `CheckBlockTransfers` and requires application to succeed (R-EX sites).
- **Concurrency**: `-race` runs of RPC readers against block application, a discard and a rewind; the
  writer-role assertion build.
- **Offline checker**: one test per corruption class of section 17, each giving exactly one error.
- **End to end (merge gate)**, real binaries, fresh genesis, three validators plus an attester account
  and a delegator: rewards through the accumulator over at least 500 blocks with stakes and unstakes in
  between, checked against an independent recomputation from the blocks; reward withdrawal; an operator
  change; a third-party lock; DEX first deposit, second provider, trades in both directions, burn; a
  fork resolved by a rewind through the journal with roots equal on all nodes afterwards; a failed block
  (forced) discarded on the live path; restart of every node (start-up time and `SC` continuity);
  `checkState` exit 0 on each stopped node; `checkSupply` over the kept heights. 3E's scenarios that
  touch rewards and attestations are repeated in the same run.

## Documentation

CLAUDE.md: the Database Prefix System (`NV`, `NT`, `NW`, `HK` in; `AC`, `SA`, `DA` out; `EU`/`EM`
content), the state-size invariants paragraph (rewritten: no snapshots, no details, no fold), "EVM state
and persist points" (one batch for the whole state, the native record classes, failure policy, operator
steps, `checkState`), "Block header commitments" (the root's two sections, no height argument; staking
commitment = delegated records and entries; maturity schedule), rewards (accumulator, rounding), DEX
(shares, operation 6 retired, minimum liquidity), the RPC replies, known limits of 3F, the tool
commands. `docs/genesis-procedure.md` as in Rollout. `docs/sale-runbook.md`: no change. The whitepaper's
reward and DEX paragraphs are the owner's to align.

## Work packages (for the plan writer)

The cut: everything new is built and tested BESIDE the running code first (W1-W3); the tests and the
production call sites are moved onto the final API while it still sits on the old maps (W4-W5); the
consensus rules change family by family while persistence keeps its snapshot mechanism (W6-W8); storage
is switched in two steps with a differential test between them (W9-W10). The tree builds and
`go test ./...` is green after EACH package; intermediate commits are not runnable networks only in the
sense that their state roots differ from the final one.

TRANSITIONAL RULES for W6-W8 (the period in which a family has its new records but still lives in a
map): the family's map holds the record structs of section 2.2 keyed as in 2.1; its snapshot blob at a
height is `count u32 || count x (type u8 || u16 len || key || u32 len || value)` sorted by (type, key),
stored, loaded, pruned and checked (`CheckSnapshotsLoadable`) by the EXISTING snapshot code - so the
failed-block reset, the rewind (`helperReset.go:261-271`), start-up (`cmd/mining`,
`helperLoadBlockchain.go:88-94`) and the kept-suffix path keep working unchanged; its section of
`ComputeStateRoot` is `bytes(tag) || u64(count) || count x (type || key || V(type, value))` in the same
order (O(n), transitional; `parentHeight` is dropped when the staking family moves, W7); derived
indexes are in-memory structures rebuilt when the map is loaded; the supply check reads the totals
record, which a test-build assertion compares with the old walk at every block. A family not yet moved
keeps its old struct, marshal, root section and walk.

| # | Package | Consumes -> produces | Files | Guard tests | Reviewable alone because |
|---|---|---|---|---|---|
| W1 | Engine: `NativeSpace` (overlay, fenced read cache, `Scan`, `NativeRoot`, classes, `NativeSpace.mu`), native section of `EU`, `EM` fields, `Persist`/`PrepareRewind`/`CommitRewind`/`CanRewind`/`RootAt`/`Discard` for both spaces, `MemBackend` lock and hooks | 2D store -> store with an empty, unused native space | `core/stateDB/native*.go`, `store*.go`, `backend.go` | `TestVectors` unchanged (gate), engine tests of Testing, `TestReadCacheFencedAcrossDiscardPersistRewind`, tree fuzz with tags 0x06/0x07 | no production caller; the EVM vector file proves the EVM side did not move |
| W2 | `common.StorageError` (alias in `stateDB`), `account.KV` and `BindStore`, codecs of all record types, vectors 1-3, reference fuzz | W1 -> record library | `common/`, `account/native_codec.go`, `account/kv.go`, `account/testdata/native_vectors.json` | `TestNativeVectors` (1-3), round-trip and reject-non-canonical tests | pure encode/decode; nothing calls it |
| W3 | Rule functions without storage: maturity (step, delta, `MaturedAt`), accumulator (`Distribute`, `Settle`, `Accrued`), DEX `mintShares`/`burnShares`/`isqrt128`, the break-void predicate, pacing expiry; vectors 4-7; the parity simulations against today's code | W2 -> rule library | `account/maturity.go`, `account/accumulator.go`, `blocks/dexMath.go`, `account/breaks.go` | `TestMaturedScheduleEqualsWindowDeposits`, `TestAccumulatorInvariant`, `TestRewardParityWithPerBlockPayout`, `TestLazyBreakVoidEqualsEagerWalk`, DEX fuzz | pure functions with today's code as the oracle in the same test binary |
| W4 | Test hooks (`account/testhooks.go`, section 15) implemented on the OLD maps; the 114 test files stop writing maps and taking the mutexes | - -> tests independent of the storage form | `account/testhooks.go`, `*_test.go` across the tree | the suite itself; a scan test that no `_test.go` outside `account` names the maps or mutexes | no production line changes |
| W5 | Production call sites onto the section-15 API, still implemented on the old maps and old structs: maps and the three mutexes unexported, `GetAccount` the only account reader outside `account`, the sender rule as a named function (`SenderKnown`), the "tests written against today's code first" of this document | W4 -> one seam | `account/`, `blocks/`, `services/`, `transactionsDefinition/`, `rpc/server/`, `cmd/scanChain`, `genesis/` | scan tests: no map or mutex use outside `account`, `TestNoRawAccountReadOutsideAccount`; `TestSenderFundedInSameBlockRefused`, `TestFullExitKeepsPacing`, `TestGenesisStakeMaturityUnchanged`, the DEX skip pins | behaviour-preserving refactor: roots and every existing test unchanged |
| W6 | ACCOUNTS family: record 0x01/0x02/0x08/0x40 semantics - existence and deletion, the write rule for accounts, lazy break voids and every reader of 7.1, policy-due and bind-expiry indexes, counters out of the record, totals.balances, the view mode and the P5 race test, ACCT/DETS/PUBA replies and their decoder with every consumer; `ProtocolVersion` "3F-1" and this family's constants | W3, W5 -> accounts in final form on a map (transitional rules above) | `account/baseAccount.go`, `recovery.go`, `policy.go`, `txHistory.go`, `core/stateDB/methods.go`, `blocks/recovery.go`, `blocks/evaluate.go` (views), `rpc/server/server.go`, the consumers listed in 7.1 | 2.3-2.4 and 7 guard tests, `TestRepliesAreNormalised`, `TestViewBalanceIsolatedFromBlockApplication`, check/apply parity run | one family; reset, rewind and start-up untouched |
| W7 | STAKING family: records 0x03/0x04, maturity schedule, accumulator in `payBlockRewards` and withdrawals, operator-candidate, young-lock and pacing indexes, `ExpirePacing`, RANDAO fields, `DelegatedView` from the delegated records, `NW` records written beside the snapshot and `HistoricalView` replacing `StakingSnapshot`, `HK` and `SHIS`, STAK/ACCS/STKR/VALS replies with their decoder and consumers; `ComputeStateRoot` loses `parentHeight` | W6 -> staking in final form on a map | `account/stakeAccount.go`, `operator.go`, `delegatedView.go`, `stakingSnapshot.go` (deleted), `reward.go`, `blocks/processBlock.go`, `processTransaction.go`, `attestations.go`, `stateRoot.go`, `services/syncService/fork_verify.go`, front-end decoders | sections 4, 5, 6, 10 guard tests, `TestNoOpSettersWriteNothing`, 3E's attestation tests re-run | one family; the largest rule change, reviewed with the W3 oracles |
| W8 | DEX family: records 0x05/0x06, operations 2 and 5, the shape rule in `Verify`, operation 6 retired, ADEX and its decoder and consumers, front-end forms | W6 -> DEX in final form on a map | `account/dexAccount.go`, `blocks/evaluate.go`, `dexMath.go`, `transactionsDefinition/dexOrder.go`, `transaction.go`, `rpc/server`, `cmd/webui`, `cmd/website`, `cmd/gui` (DEX parts) | section 8 guard tests; EVM source re-pin | one family, independent of W7 |
| W9 | Store implementation of the section-15 API beside the map one, selected by an unexported switch (map by default): getters/setters on `account.KV`, indexes as record types 0x80-0x84, mirrors and `mirrorMu`, `ReloadMirrors` | W1, W6-W8 -> two implementations of one API | `account/store_*.go` | `TestStoreAndMapImplementationsAgree`: the same seeded 10^4-block run through both; after every block identical record sets, identical V per record, identical totals, views and index contents; `FuzzNativeTreeAgainstReference` through the real setters | production still runs the maps; the differential test is the whole claim |
| W10 | THE SWITCH: store implementation becomes the only one; state root of two sections (3.2); `StorePersistPoint` = one batch with `NW` and `SC` (11.1); `RewindState`/`CanRewindState`/`NewStateRewindTargets`; failed block = `Discard` + `ReloadMirrors`; start-up (11.5); genesis persist with `SC`+0 and `NW`+0; deleted: the map implementation, `account/accountsStates.go`, `accountsStakingStates.go`, `accountsDexStates.go`, `snapshot*.go`, `heightMeta.go`, `SnapshotSupply`, `CheckSnapshotsLoadable`, the shutdown stores, prefixes `AC`/`SA`/`DA` | W9 -> final storage | `blocks/persistPoint.go`, `evmState.go`, `stateRoot.go`, `evaluate.go` (`InitStateDB`), `services/helperReset.go`, `helperLoadBlockchain.go`, `forkSuffix.go`, `syncService` batch end, `cmd/mining/main.go`, `genesis/genesis.go` | persist-site failure tests (one per site), `TestRewindRestoresNativeAndLocal` through `services`, `TestFailedLiveBlockIsDiscard`, start-up tests (tip == E, tip > E, genesis only without `SC`+0), 2D's rewind and start-up suites re-run | no rule and no record changes in it (W9's test fixed them); the diff is persistence, reset and start-up only |
| W11 | Hardening: fault entry-point tests with a faulting native backend, writer-role assertion build, lock-rank checker, `-race` suites, generation-checked multi-record readers | W10 | `blocks/`, `services/`, `rpc/server/` tests, small guards | `TestNativeFaultAtEveryBlocksEntryPoint`, `...ServiceEntryPoint`, race tests | tests and guards only |
| W12 | Tools: `cmd/checkState` with the native checks, `checkSupply`, `scanChain`, state dump | W10 | `core/stateDB/check*.go`, `account/check.go`, `cmd/` | one test per corruption class | offline code |
| W13 | Front ends: wording and views of section 16 (accrued rewards, history, pool shares) in the web UI, website, Qt, explorer | W7, W8 | `cmd/webui`, `cmd/website`, `cmd/gui`, `cmd/explorer`, `keyactions/governance.go` | handler tests | display only; the decoders already moved |
| W14 | Root-cost and heavy tests, chain-tag vectors document, protocol-constants coverage, CLAUDE.md, genesis procedure | W12 | tests, docs | `TestNativeRootCostIndependentOfTotal` | measurements and text |
| W15 | End-to-end run on real binaries (merge gate) | all | - | the scenario list of Testing | - |

What each formerly underspecified package must contain: W5/W6 - the reader list of 7.1 and the site
table of 2.3 are the checklist; W7/W8 - the byte layouts of section 16 are the contract; W10 - its file
list above is exhaustive for production code. Its five concerns (persist sites, rewind, failed-block
reset, start-up, deletion of the map implementation and the snapshot code) are five commits in that
order, each with its tests, but ONE package merged whole: there is no green intermediate point at which
state is persisted one way and loaded another. Genesis needs no package of its own:
it runs through the setters from W5 on and gains its `SC`+0/`NW`+0 persist in W10 (section 14 is its
brief).

Risk: W10 (losing state) and W1 (the engine) get an independent review before anything builds on them;
W7 and W8 (consensus arithmetic) are reviewed against W3's oracles; W6 against the 2.3 table.

## What is left to the builder

- The exact byte of every `EM` field and of the native section's framing inside the chunked `EU` record
  (node-local), and the read-cache size and eviction.
- Whether `ReferenceRoot` for the checker streams from a sorted file or stays in memory.
- Converting the remaining `ok` uses listed under the table of 2.3; a site that fits no row of that
  table comes back to the owner before it is changed.
- Confirming that today's state refusals of a DEX order are paid skips (8.2), with a test per case on
  today's code, before the DEX branch is edited.
- Matching today's boundaries exactly where this document says "as today": `matured` for commitments
  (7.1), the bind expiry comparison (`height > b.Height + RecoveryBindExpiryBlocks`, 7.3), height-0
  deposits at genesis (14), `StakeChangedAt` and `OperationalSince` updates, `MinOwnStake`, the lock
  minimum - each pinned by a test written against today's code BEFORE the function is moved.
- Whether the DEX account's native balance equals the sum of `coinPool` today (then the checker tests
  equality) or only bounds it (section 8.1, 17).
- Confirming P5 (section 13) with a failing race test first, and that every caller of a setter, a root
  and a persist holds `BlockMutex` (12.1).
- The names of the two new RPC commands (unused four-letter codes), the reply of `VALS` consumers that
  used the address list, and the Qt layouts.
- 128/192-bit arithmetic: `math/big` or limbs; the vectors decide equality, not the implementation.
- Renaming `PersistEVMStateOrDie`, `RewindEVMState`, `CanRewindEVMState`, `NewEVMRewindTargets`,
  `EVMStateFatal`, `UseMemEVMBackendForTest` to their state-wide names in one mechanical commit, or
  keeping them with a comment; the fatal TEXTS change either way.
- Measuring: section 11.2's figures are modelled. The root-cost test and the end-to-end run replace them
  with measurements in CLAUDE.md.

## Known limits after 3F

1. Cost per changed record is log2(all native leaves): ~20 hashes and node reads at 10^6 accounts, ~23
   at 10^7. Path grinding is 2D's (2^k hashes buy k levels on one path).
2. State GROWTH is still priced by the fee alone: an account is about 250 bytes of permanent disk on
   every node (value, leaf and its share of inner nodes) for ~0.0003 QWD, 250 MB per 10^6 accounts. What
   changed is that it no longer slows every block. Rent is a non-goal.
3. Block application reads accounts from RocksDB on a cache miss (a map lookup today): a block of 5,000
   transfers between cold accounts is ~10^4 point reads and ~10^5 node reads, tens of milliseconds on an
   SSD, more on a slow disk; modelled, not measured.
4. A scheme break voids locks in O(masked locks of the last week): 10^5 such locks (10^8 QWD locked
   within a week) is a block of seconds and a ~100 MB batch, once.
5. The operator-candidate scan reads every entry of a touched account whose stake is at least the
   winner's own stake: third-party locks of at least that size stacked on other stakers lengthen it, one
   read per such entry.
6. The breaks list grows 8 bytes per break for good. Stored account bytes may hold a voided pending
   group until the account's next commitment or policy operation (a voided commitment possibly for
   good: ~60 bytes); an exited staker's entry stays up to 36 blocks; entries and delegated records may hold up to 37 stale schedule
   items until their next write. Readers ignore both; the bytes are identical on all nodes.
7. Rewards: amounts differ from today's by the bounds of 5.2 (base units); the operator no longer gets
   the per-block rounding remainder; `rem`/`unsettled` of an account whose stake fell to 0 wait for the
   next stake and reward (if none ever comes they stay unclaimed, inside the supply); accrued rewards
   are visible only through `Withdrawable`, not as a stored field; nobody can list "the reward of block
   h for staker s" any more - neither the node nor the explorer.
8. A staker who stakes in block h shares block h's reward, as today (stake after the block's
   transactions); the accumulator does not change it.
9. DEX: 1,000 share units of each pool are locked for good; a first deposit needs isqrt(c x k) > 1000;
   only the in-ratio part of a later deposit is taken; a burn pays the pool's ratio at execution (its
   value at the pool price is unchanged by a sandwich, its composition is not; there is no minimum-out
   field); withdrawal by coin amount is gone; per-provider trade history never existed and does not now.
10. A block failing inside a sync batch resets to the batch's start, as today; there is no per-block
    checkpoint in the overlay.
11. Historical views cover 185 blocks; `checkSupply` re-checks only heights with an `NW` record; older
    history rests on the validation every node did when it applied the block.
12. Readers outside application see a block's writes one record at a time and lose them at a discard,
    as today. RPC views still wait for `StateMutex` during an EVM root or persist (2D).
13. The undo window grows by up to ~4 GB under a sustained account-creation attack, on top of 2D's
    ~13 GB; a rewind costs the hashes of what it undoes; no rewind below F (manual resync).
14. The pools, the key registry and the history indexes are outside the root and the atomic batch
    (11.7). A damaged derived index makes that node compute a wrong root and stop following; `checkState`
    finds it; resync repairs it.
15. `checkState` is O(state): at 10^6 accounts about 2x10^6 hashes for the reference root plus the node
    walk and the journal replay - tens of seconds to minutes, node stopped.
16. Staking and transaction history are node-local: a node shows the history it applied; a node synced
    from genesis has all of it, a restored database has what its index holds.
17. Nothing here was measured on the new code; the only measurements are the recon's (today's costs).

## Decisions (calls made here that the owner did not make)

| # | Decision | If it is wrong |
|---|---|---|
| D1 | One native tree with typed keys; state root = H("native" root, "evm" root), no height argument | three trees: a prefix, tag pair and `EM` field each, new vectors; contained in W1/W2/W10 |
| D2 | Maturity committed as per-entry deposits plus a per-account unmaturing schedule, cut lazily at writes - no per-block expiry pass | an eager expiry pass (O(entries expiring), needs an expiry index) changes record bytes and vectors; answers are equal either way (4.2's proof) |
| D3 | DEX: deposits taken in the pool's ratio, first mint isqrt(c x k) with 1,000 units locked, burn by shares, operation 6 retired, `TokenPrice` not stored | other mint rules change vectors and front ends only; keeping operation 6 would need "burn the shares worth x coins", a rounding rule against the user |
| D4 | Scheme-break voids of pending commitments and policies are lazy, through a committed breaks list | an eager void needs an index of every account with a pending group (commitments have none today) and a walk of it per break |
| D5 | Derived indexes and node-local counters live in the engine as unhashed, journalled record types | outside the engine they need their own rewind (a third undo mechanism) |
| D6 | (revised, controller's ruling 10) Pacing is unchanged: an exited staker's entry survives as pacing memory and is removed by the end-of-block step `ExpirePacing` once the 36-block window has passed, through index 0x84 | without the step every departed staker's entry stays for good (55 bytes and a leaf each) |
| D7 | Accumulator scale 2^64, `acc`/`rem` as u128, fractions carried in `rem` | a smaller scale loses precision for small stakes; the fields are in the frozen vectors |
| D8 | A producer amount nobody can take goes to the operator's entry (no block error); an attester payee is paid iff its account has stake (the "signer has an entry" condition goes) | restoring the block error re-opens a halt condition; restoring the condition is one line and a vector |
| D9 | Reward dust returns to the account's stakers through `rem`; the operator gets its percentage exactly | operators lose under `stakers` base units per paid block against today; giving them `rem` instead is a two-line change and new vectors |
| D10 | Views never write native state (a private balance map per view) | without it, views need the writer role or P5 stays |
| D11 | Native space under its own lock with `BlockMutex` as the writer role, not under `StateMutex` | under `StateMutex` every balance read would wait for EVM roots and persists - a regression for `Verify` and the RPC |
| D12 | View inputs: aggregates + schedule per delegated id, kept 185 blocks (`NativeViewRetentionBlocks`), node-local | a longer retention is a constant; per-entry content would be unbounded in stakers |
| D13 | Absent = default for every rule (R-EX); no setter requires its record to exist | a rule that must distinguish "never seen" from "empty" would need a tombstone record type |
| D14 | `VALS` unchanged; `ADEX` fixed-size; `ACCT`/`STAK`/`ACCS` carry the new records; two new paged commands (`SHIS`, `STKR`); one decoder per reply in `account`; `cmd/checkEVMState` becomes `cmd/checkState` | reply shapes are front-end work only; the tool name is documentation |
| D15 | `stateDB.StorageError` moves to `common` (alias kept) so `account` can raise the same fault | an `account`-own fault type needs every recover site to learn it |
| D16 | No per-height native history beyond `NW`; tests that wrote the maps are converted, no test-only map shim | a shim would keep two sources of truth alive in the test suite |
| D17 | A failed block on the live path is an overlay discard; in a sync batch it resets to the batch start (unchanged behaviour) | a per-block overlay checkpoint is an engine extension, no format change |
| D18 | The write rule (2.4): no-op setters write nothing; the maturity cut runs only in stake-changing operations; a voided pending group leaves only at a commitment or policy operation or the policy's due block; balance setters never normalise | a different normalisation point changes stored bytes, hence roots and vectors - one rule to edit, but every node must have the same one |
| D19 | The sender rule keeps today's "known as of the parent", with a staking-entry clause for unstakes and reward withdrawals (zero-balance accounts are deleted) | without the clause a staker with a zero balance is locked in; with a wider clause an address funded in the same block could send - the split the builder described |
| D20 | DEX shape (unknown or retired operation, a zero side) is refused in `Verify`, so a block carrying it is invalid; today a zero side is a paid skip | leaving shape as a paid skip lets a retired order buy block space; moving it back is one function |
| D21 | Work packages: new code beside the old, API and tests moved first, rules per family on maps with a record-dump snapshot, storage switched last behind a differential test | a single cut-over package would be smaller in total and unreviewable |

## Changes after the builder check

Source: `2026-12-08-stage3f-builder-check.md`. Each item was re-read in the code before the text was
changed. The builder was right on every item; where a ruling of the controller needed an addition it is
said under the item.

- **B1 Fees.** Wrong: 5.2 paid "reward share + fees" to the producer and 5.1's bound said "minted or fee
  coin". The code pays `s.Minted` only (`processBlock.go:1725-1757`); fees go to the running `BlockFee`.
  Now: 5.2 pays Minted minus the payees' pay plus what payees could not take; fees reach nobody; 5.1's
  bound is derived from minted amounts alone (it holds as written once fees are out); 5.4 and 9 state
  the supply equation with `BlockFee` as today. The operator's part is called `cut`, not "fee".
- **B2 Canonical writes.** Wrong: the cut and the removal of a voided group ran "at every write", so
  bytes depended on which setters happened to run. Now: section 2.4 (no-op rule; the four normalisations
  and the only operations that apply them; balance setters never normalise; the list of calls that write
  nothing) and section 2.5 (the ordered state operations of a block). 4.2, 7.1, 7.2 and 13 follow it.
- **B3 Genesis stake.** Wrong: 4.2's window had no h > 0 exclusion and section 14 was ambiguous. Now: no
  deposit item at height 0 (decoder refuses one), genesis stake matured at once, section 14 gives the
  genesis write order; the proof's precondition names the node-local mid-block readers.
- **B4 Sender existence.** Wrong: R-EX judged every site on the value, which made a block valid in which
  an address funded in block h sends in block h. Now: the sender rule is an explicit consensus rule
  (2.3) with its sites and reason, and the table of sites where absent and zero differ today is in the
  document. Addition to the ruling: "a non-default native record" includes, for an unstake or reward
  withdrawal, the sender's staking entry in that account - otherwise a staker whose balance is 0 (its
  account is deleted under 3F, it exists today) could never unstake.
- **B5 DEX layers.** Wrong: operation 6 was "refused in `ParseDexOptData`" and "skipped in a block" at
  once. Now: 8.2 "Which layer refuses what" - shape in `Verify` (block invalid), state as a paid skip,
  parity stated. Verified: `ParseDexOptData` is called from `Verify` (`transaction.go:674`); today's
  zero-side tests are in `GenerateOptDataDEX` (`evaluate.go:219`), so moving them is a rule change (D20).
  Not traced by me: that every state refusal of today is a paid skip - asserted from CLAUDE.md and left
  to the builder as tests on today's code first.
- **B6 Read cache.** Wrong: "inserted unless a write got there first". Now: the generation fence of
  section 1.2 and its test.
- **B7 Work packages.** Wrong: the order could not stay green (a family in the store while reset,
  rewind, start-up and the supply walk still read its snapshot). Now: a different cut (D21) with the
  transitional rules spelled out, and per package what it consumes and produces, files, guard tests and
  why it is reviewable alone; 7.1 lists every reader of the pending fields; section 16 gives the byte
  layouts; section 14 is the genesis brief; W10's content is enumerated and stated to be indivisible.
- **B8 Locks.** Wrong: one `account.nativeMu` guarding data that lives in `stateDB`. Now: `NativeSpace.mu`
  in the engine and `account.mirrorMu`, with the full order `BlockMutex` -> `StateMutex` -> `mirrorMu` ->
  `NativeSpace.mu` and the persist, discard and rewind paths (12.1).
- **B9 `HistoricalView`.** Wrong: called with the parent's height. Now: its argument is the block being
  judged, as `LiveView`/`ViewAt`; it returns the state height the record was taken at, which the fork
  gate's R23 test compares with the parent's height (10.1, 15).
- **B10 Pacing.** Wrong: D6 dropped the pacing memory at a complete exit. Now: section 6.6 - the entry
  survives as pacing memory and `ExpirePacing` removes it when the window has passed (index 0x84); the
  existence table, 2.4 (N3) and D6 are updated.
- **B11 Smaller.** `VALS` has no staker list today: section 16, P9 and D14 corrected (`VALS` is unchanged;
  `STKR` is an addition, not a replacement). Byte order: every encoding in the document names it -
  little-endian for record and reply integers (section 0, 16), big-endian only for index keys, `NW`/`EU`
  key heights and `HK` sequence numbers; the recon's "big-endian" for the root is wrong (P10). P5 is
  confirmed by the builder and stays as designed (views, implicit ones included, use the view mode).

