# Stage 2D: EVM state storage, commitment and implicit-view gas - design

Status: design, revision 1 (owner's answers, controller's rulings R1-R7 and the builder
check are folded in; see "Changes after builder check" at the end). Last part of stage
2 of the 2026-12-05 audit remediation (2A network binding, 2B keys, 2C
operators/policies/locks are on this branch). Ships with the same new genesis; no old
chain is migrated.
Facts about today's code, with file:line: `2026-12-06-stage2d-recon.md` (same folder,
cited below as "recon A5" etc.). Lines quoted here were re-checked at HEAD b3d29bb.
Audit rows: `2026-12-05-audit-1205-verification.md:89` (EVM-02), `:90` (EVM-08),
`:92` (EVM-03), `:93` (EVM-06), `:88` (EVM-01).

## Why

EVM-08: the node writes the WHOLE EVM state as one JSON value for every height at
which a contract or DEX transaction ran (`core/stateDB/persistence.go:293-294`,
marked before every run whether or not it wrote, `blocks/evaluate.go:451-453`,
`:559-561`), and hashes every slot of every contract at least twice per live block
(`blocks/stateRoot.go:182-222`; callers recon C5). Cost grows with total storage, not
with what a block touched. EVM-02: block execution makes up to three views per
token-shaped deploy and two per DEX order, each with 13.7M gas that nobody declared
or pays for (`blocks/evaluate.go:944`, `:567-579`, `:237`, `:270`). Both are cheap
network-wide liveness attacks. The root cannot be made incremental without
redefining it, which only a new genesis allows.

## Goals

1. The cost of a block's EVM state root, and of persisting it, depends on what the
   block changed (times a log factor), not on the size of the EVM state.
2. Disk use is the current state plus a bounded window of undo data.
3. A rewind restores exactly the state of the target height, and the result is
   checked against a commitment that already exists.
4. Every unit of EVM work a block makes validators do is declared gas, bounded by
   `MaxGasUsagePerBlock`, and visible to `Verify`, the block check, pool admission
   and the producer without running the EVM.
5. Start-up needs no work proportional to the EVM state.

Non-goals: incremental accounts/staking/DEX commitments (O3); gas repricing (EVM-09,
C9); CREATE address derivation (EVM-07); reading EVM state at old heights; inclusion
proofs for clients (the tree allows them; nothing serves them); native accounts left
by reverted transfers (recon H7, deterministic, accounts section).

Anti-goals: a rule that judges a block differently on two nodes (a node-local
database error must never become a deterministic "skip"); a persist step that can
leave the only copy of the state half written; a node that keeps running on EVM
state it knows to be wrong or behind; any migration code.

## Decisions the owner made

- O1. Contract storage is committed by a sparse Merkle tree PER CONTRACT, Blake2b.
  Not chosen: a flat hash per contract recomputed when touched (O(slots of the
  contract) per touch); go-ethereum's Merkle-Patricia trie (RLP, Keccak, nibble
  nodes: a large foreign dependency, imported today only by the sale code, recon A9).
- O2. The database holds the CURRENT state per key plus a per-persist-point undo
  journal; a rewind plays it backwards; journals older than the rewind window are
  pruned; old heights are not readable afterwards. Not chosen: versioned keys;
  journal plus periodic full snapshots.
- O3. Accounts, staking and DEX sections of the root stay full rehash in 2D.
- O4. Each implicit view gets a small fixed gas cap counted in the minimum declared
  gas; a contract whose token views fail or exceed it is deployed but NOT registered
  (today a failed `decimals()` registers with 0, `blocks/evaluate.go:584-592`); a DEX
  order whose balance view fails is skipped, fee paid.
- O5 (revision 1). SELFDESTRUCT follows EIP-6780: the balance moves; code and storage
  stay unless the contract was created in the same transaction. Not chosen: disabling
  the opcode. (Today's "delete everything", `core/stateDB/methods.go:502-511`, was not
  offered: per key it is O(slots) work for 5,000 gas, and the database has no range
  delete, recon F2.)
- O6 (revision 1). The undo journal holds VALUES ONLY - old slot values and old
  records, no tree nodes. A rewind recomputes the touched tree nodes with the same
  code a block uses, and the result is checked against the stored root. Not chosen:
  a byte journal of every key including nodes (pure byte restore, but ~35 MB a block
  in the worst case against ~3 MB).
- O7 (revision 1). `ImplicitViewGas` = 50,000. Not chosen: 100,000; raising
  `MaxGasUsagePerBlock`.

## Controller's calls (the owner may overrule each)

C1 tree shape and hashing (section 1); C2 zero = deleted; C3 a contract tree whose
root is the EVM section, token registry inside the record, `State.Accounts` dropped
(section 2); C4 registration height in the token record; C5 layout and prefixes
(section 3; its "generic journal" is superseded by O6); C6 rewind from the journal
only, checked against `SC` (section 6); C7 implicit views reverted; C8 the view cap is
charged in `MinGasUsage` (section 8); C9 new-slot gas stays 20,000, no migration,
EVM-06 included; C10 journal retention (section 5); C11 O(1) start-up, full check
offline (section 7).
R1 a failed persist commit, a rewind that fails after any state was touched, and a
rewind whose recomputed root mismatches are FATAL; a rewind refused before anything
is touched changes nothing. R2 task order with exactly one switch task. R3 content of
Task 1. R4 `EVMRoot` and persist return errors, never panic; a root variant that does
not take `StateMutex`. R5 the node never writes account snapshots ahead of the EVM
state. R6 accepted overcharges of the view reserve (section 8). R7 the contract tree
has its own node prefix. An empty token name or symbol is not registered (section 8).

## Deviations from the brief

1. C1 "path-compressed": single-leaf subtrees collapse to the leaf at any depth, but a
   chain of inner nodes with one empty child is NOT skipped. With hashed paths such a
   chain is ~2 nodes on average and costs an attacker 2^k hash evaluations for k extra
   levels (at most 256). Skip nodes would add a depth field to every inner hash and a
   second node shape. Root stays order-independent and delete-exact.
2. C3 "a contract exists iff it has a record": records are per ADDRESS. `create` bumps
   the caller's EVM nonce (`core/evm/evm.go:415-419`), and at depth 0 the caller is
   the sender - so an EOA that deploys gets a record, although the new address comes
   from the TRANSACTION nonce (`evm.go:502-509`). The EVM nonce feeds CREATE inside
   contracts (`core/evm/instructions.go:622-623`) and the collision check
   (`evm.go:426-428`). Rule: an address has EVM state iff its record is non-default.
3. C10 "dense window, checkpoints": journals cover the dense window only; rewinds
   below the journal floor are refused before anything is touched (manual resync, as
   CLAUDE.md already says for a node off the main chain beyond that window). Pruning
   runs at every persist point on every path, not only every 720 live blocks.
4. C5 "generic journal over the prefixes": replaced by O6.

## Approaches considered

Commitment shape under O1: (a) binary sparse Merkle tree with single-leaf collapse -
chosen; (b) full Patricia with skip nodes - deviation 1; (c) fixed-depth 256 tree with
default hashes - 256 hashes per write.
When the root is computed: (a) lazily, when a root is asked for, over the slots
changed since the last one - chosen: roots are asked exactly where needed (recon C5)
and a failed block never pays; (b) per SSTORE - wasted on reverts and overwrites.
Atomicity (C5 asked "same batch or behind the marker"): (a) all snapshots of a height
in one batch; (b) the EVM write set in ONE batch of its own that also carries the `SC`
marker, written after the other snapshots - chosen; (c) separate puts behind the
marker as today. (c) is unsound for in-place state: a half-written set cannot be
ignored the way a half-written snapshot can. (a) needs a batch threaded through
`account.Store*` and an O(accounts) write batch per block for no extra property: with
(b), `SC`(h) exists iff the EVM state of h is committed, and it is written last.
Failure policy (R1): stop the node, against today's "log and carry on"
(`nonceService/onmessage.go:344-346`, recon H8) - with in-place state there is no
older snapshot to fall back to, so a state known to be wrong or behind must not
produce, vote or write further snapshots.

## Design

### 1. The tree (consensus; controller's call C1)

One definition, two instances. H is unkeyed Blake2b-256 (as `blocks/stateRoot.go:54`).
A tree commits to a set S of pairs (path, V): path and V are 32 bytes, paths distinct.

- `path = H(key)`; key is the 32-byte slot key (storage tree) or the 20-byte address
  (contract tree). A path preimage carries no tag; every other hash below starts with
  a tag byte that selects its fixed layout (leaf and inner 65 bytes, record 105, token
  hash 33 + |name| + |symbol|), so two hashes of different kinds are never taken over
  the same bytes on purpose, and a path is only ever used as a position, never as a
  node hash.
- Bit i of a path, i in 0..255, is `(path[i/8] >> (7 - i%8)) & 1`; 0 goes left.
- `EMPTY` = 32 zero bytes. `leaf(path, V) = H(tagL || path || V)`.
  `inner(l, r) = H(tagI || l || r)`.
- `Root(S, d)`, S sharing its first d path bits: `EMPTY` if S is empty; `leaf(path, V)`
  if S has one element (whatever d is); otherwise
  `inner(Root(S0, d+1), Root(S1, d+1))`, S0/S1 the elements with bit d = 0/1.
  The tree root is `Root(S, 0)`.
- Tags: storage tree tagL = 0x00, tagI = 0x01; contract tree tagL = 0x02, tagI = 0x03;
  record hash 0x04; token hash 0x05.

So the empty tree's root is `EMPTY`, a one-leaf tree's root is that leaf's hash, the
root is a function of the set (insertion order cannot matter, a delete restores the
previous root), and a leaf's hash does not depend on its depth.

Storage tree of a contract: S = {(H(slot), value)} over slots with value != 0 (C2:
`SetState(k, 0)` removes the leaf; absent and zero are one state - today the zero stays
and is hashed, `core/stateDB/methods.go:331`, recon H1).

Test vectors are part of the deliverable: `core/stateDB/testdata/smt_vectors.json`,
generated by the naive reference (Root(S, d) as written, over sorted pairs), frozen in
the repository and checked by both implementations. At least: empty; one leaf; two
leaves splitting at bit 0; two sharing 1, 7, 8 and 9 leading bits (paths given
directly, not found by search); three leaves; each with one leaf then deleted; 100
random pairs; one full contract record and the contract-tree root over 3 records.

### 2. Contract records and the EVM root (consensus; C3, C4)

Encodings use the root writer's conventions (`blocks/stateRoot.go:297-333`): `u64` =
8 bytes little-endian; `bytes(b)` = `u64(len(b)) || b`.

```
tokenHash = 32 zero bytes                        if the address is not a registered token
          = H(0x05 || u64(regHeight) || u64(decimals) || bytes(name) || bytes(symbol))
recHash   = H(0x04 || u64(nonce) || codeHash || storageRoot || tokenHash)
evmRoot   = Root({ (H(address), recHash) : record of address is non-default })   tags 0x02/0x03
```

- `nonce`: the EVM nonce (today `State.Nonces`).
- `codeHash`: 32 zero bytes if the account has no code (never set, or empty deployed
  code), else Keccak-256 of the code. Code bytes leave the root stream. EXTCODEHASH
  follows the Merge rule (Task 5 fix round 1, ruling I3): `StateAccount.GetCodeHash`
  answers 0 for an address that does not exist in the EIP-161 sense (`Empty`),
  keccak256("") for an existing account without code (a funded EOA, an account with a
  nonce, a contract that deployed empty code) and the stored hash otherwise; the record
  keeps the zero hash, so the record bytes and the root are unaffected.
- `storageRoot`: section 1; `EMPTY` for no storage.
- `name`, `symbol`: byte-exact as registered (AUD5-EVM-04), 1..64 bytes each (section
  8); `regHeight`: height of the block whose execution registered the token (C4).
  There is no unregistration, so "registered before block h" is `regHeight <= h-1`
  from the tip state alone.
- A record with nonce 0, zero codeHash, `EMPTY` storageRoot and zero tokenHash is the
  default: it has no leaf and no database key.

Dropped from consensus and from the code: `State.Accounts` (existence set; `Exist(a)`
becomes "record of a is non-default"), `CodeHashes` as a separate map, `Balances`,
`States`, `SnapShotNum`, `HeightToSnapShotNum`, `ContractsByHeight`,
`changedSinceStore` (recon A2, H10). Consequences, all deliberate: `CreateAccount`
(`methods.go:160-176`) writes nothing persistent - a CALL to a precompile or a value
transfer to a fresh address leaves no EVM state (recon A8, H2, H3); a created contract
exists through its nonce 1 (`evm.go:432-434`); the gas rules use `Empty`, not `Exist`
(`core/evm/gas_table.go:335`, `:429`), and `Empty` is unchanged (`methods.go:362`).
Native balances stay in `account.Accounts` (O3, recon C4).

State root after the change: sections `"accounts"`, `"recovery-binds"`, `"staking"`,
`"dex"` byte-for-byte as today (recon C2 1-4), then

```
section("evm")        = bytes("evm")
bytes(evmRoot)        = u64(32) || evmRoot
```

and nothing else. `ComputeStateRoot(parentHeight)` keeps its signature and callers.
Genesis: no genesis path runs the EVM (`genesis/genesis.go:959-980` only calls
`CommitEVMState`), so the genesis EVM state is empty and `evmRoot = EMPTY`. Block 0's
header field stays `GenesisConfigDigest` (recon C7).

### 3. Database layout (node-local; C5, R7)

New prefixes. None collides: the existing E-prefixes are `E0`, `EP`, `EJ`, `EV`
(`common/const.go`) and the message tag `EH` (`services/syncService/serviceSync.go:142`);
the builder adds a test that all prefixes in `common/const.go` are distinct. `EV`
(`common/const.go:285`) is removed.

| Prefix | Key after prefix | Value |
|---|---|---|
| `ES` | address(20) + slot key(32) | 32-byte value, never zero |
| `ER` | address(20) | nonce, codeHash, storageRoot, token fields (regHeight, decimals, name, symbol), root reference of the storage tree |
| `EC` | codeHash(32) | code bytes, non-empty; content-addressed |
| `EN` | address(20) + depth(2) + path prefix (ceil(depth/8) bytes, unused bits 0) | storage-tree node: two child references |
| `EA` | depth(2) + path prefix | contract-tree node (R7: its own prefix) |
| `ET` | address(20) | one byte; index of registered tokens (for `LTKN`) |
| `EU` | height(8, BIG-endian) + chunk(4, big-endian) | undo journal of the persist point at that height (section 5) |
| `EM` | (single key) | height E the stored state is of, evmRoot at E, journal floor F, root reference of the contract tree |

A child reference is empty, a leaf (path + leaf hash) or an inner node (hash). Node and
record value encodings are node-local - only the hashes of sections 1-2 are consensus -
but must be a deterministic function of the committed state: a rewound database must
be byte-equal to one that never applied the blocks (test T4), and after O6 that
equality rests on recomputation, not on restored bytes. Hygiene that follows: a delete
that collapses a subtree deletes every node key below the collapse; a tree that
becomes empty has no node key; an `EC` key exists iff some record names its hash.

Database additions (Task 3). `Get` reports a missing key only as the error "key not
found" (`database/DbRocksDB.go:405-407`), indistinguishable from a failure. The store
needs `GetOptional(key) (value []byte, found bool, err error)`, with "present" kept
apart from "absent" whatever the value's length. `CommitBatch`
(`DbRocksDB.go:215-245`) gets a test-only fault seam (fail before the write, or report
failure after it) for the crash tests.

### 4. In-memory state during a block

`blocks.State` stays the one `StateAccount` behind `StateMutex`
(`blocks/evaluate.go:21-22`) and keeps implementing `vm.StateDB`. Its persistent maps
are replaced by three layers, read top down:

1. transaction layer: the journal as today (`core/stateDB/journal.go`), reset by
   `ResetTransient` before every top-level run (`methods.go:486-495`). `Snapshot` /
   `RevertToSnapshot` keep their meaning and callers (`core/evm/evm.go:177`, `:351`);
   a revert writes the previous value back into layer 2.
2. overlay: records, slots (zero = deleted), code and token registrations changed
   since the last persist point; the set of slots and records whose tree nodes are
   stale; the tree nodes already recomputed.
3. the database, optionally behind a clean read cache, which is cleared whenever the
   overlay is discarded and on every rewind.

- `GetState`: layer 2, else `ES`. `SetState`: journals the previous value, writes layer
  2; `originStorage`/`GetCommittedState` unchanged. A cold SLOAD is one database read;
  its 2,100 gas already prices that.
- Errors (R4). `EVMRoot() (common.Hash, error)` and `PersistEVMState(h) error` return
  database errors; they never panic. Only inside an EVM run, where `vm.StateDB` has no
  error return, a database read error is a typed panic - and EVM runs happen only
  under the recover of block application (`blocks/processBlock.go:1212-1228`; the
  block fails and the node resets, never a skipped view) or under the RPC dispatcher's
  recover (`rpc/server/server.go:410-417`), with `StateMutex` released by defer
  (`evaluate.go:738`, `:924`, `:1068`).
- Root. `EVMRoot()` updates the stale storage trees (insert/update/delete per changed
  slot, compared with the base value, so a slot written back costs nothing), rehashes
  the records of changed addresses, updates the contract tree and caches the root.
  The caller holds `StateMutex` exclusively. Today `computeStateRoot` takes
  `StateMutex.RLock` itself, without defer (`stateRoot.go:183-222`); it becomes: take
  the lock exclusively with defer, call `EVMRoot`, write the section - and a variant
  `computeStateRootLocked` for callers that already hold the mutex (persist, rewind).
  An error reaches the producer (`services/blockCreation.go:175`, which already
  returns it: no block is produced), `VerifyStateRoot` (`stateRoot.go:234`: the block
  fails) and the persist path (fatal, R1). All callers hold `BlockMutex` (recon C5,
  F1), so roots are computed between blocks.
- `RegisterNewToken` (`methods.go:182-189`) sets the token fields and `ET` in layer 2,
  with the block height; it stays outside the transaction journal (it runs after the
  deploy finished, `blocks/evaluate.go:591`).
- SELFDESTRUCT (O5): the balance moves as today (`core/evm/instructions.go:846-859`).
  `FinaliseTx` removes the record and restores the slots only of an address CREATED IN
  THE SAME TRANSACTION (a transient set, journalled with the create): such an address
  had no state before (collision check, `evm.go:426-428`), so "its storage" is what
  this transaction's journal wrote, and no code is recorded for it. A constructor that
  self-destructs therefore leaves no code: its token views return nothing and it is
  not registered. Any other self-destruct leaves code, storage and nonce.
- `ForEachStorage` (`methods.go:538-551`) has no caller (recon A7); it leaves the
  interface.
- Failed block, failed batch, panic: every caller already resets to the parent
  (`nonceService/onmessage.go:322-333`, `forkSuffix.go:419-425`, sync). The reset
  (section 6) first DISCARDS layers 1-2 and the read cache. Nothing was written since
  the last persist point, so the state is that persist point's. In a sync batch this
  drops the batch's earlier blocks too - as today, where the rewind lands on the
  batch-start snapshot (recon B6, H5).
- RPC views (`GetViewFunctionReturnsRPC`, `evaluate.go:1036-1089`) are unchanged: own
  EVM, `RPCViewGasLimit`, revert on every exit. They hold `StateMutex` for the run, so
  they see the layers as they are between two transactions of a block (recon F1); the
  persist commit and the overlay reset happen under the same mutex, so a view never
  sees the overlay cleared before the batch is in the database. `LTKN` reads `ET` +
  `ER` merged with layer 2 under the read lock.

### 5. Persist points, undo journal, retention (O6, C10, R1, R5)

Persist points are exactly today's snapshot points, which are the only heights a
rewind can target (`consistentRewindTarget` takes accounts+staking snapshot heights,
`services/helperReset.go:124-147`; recon B3, B6): every block on the live path
(`nonceService/onmessage.go:337-361`); the end of a sync batch, skipped after a failed
block (`syncService/onmessage.go:1228-1267`, `storeSnapshot` `:455-457`); every
`NumberOfHashesInBucket` (20) blocks and the end of a kept-suffix re-application
(`forkSuffix.go:432-460`); genesis. A sync batch is at most 21 blocks
(`common/variables.go:83-88`).

`blocks.PersistEVMState(height) error` replaces `CommitEVMState*` at the four sites
and `StoreStateCommit` at the three non-genesis ones, and is called LAST - after
`StoreAccounts`, `StoreStakingAccounts`, `StoreDexAccounts` (today the EVM write sits
second, `nonceService/onmessage.go:344`). Holding `StateMutex` exclusively it calls
`computeStateRootLocked(height)` and builds ONE `database.Batch`
(`database/DbRocksDB.go:173-245`):

1. the changed `ES`, `ER`, `ET` keys, new `EC` keys, and the changed `EN`/`EA` node
   keys (puts and deletes), `EM` (E = height, the new evmRoot);
2. the journal record `EU`+height, in chunks of at most 1 MiB:
   - previous persist height and the evmRoot at that height;
   - for every slot whose value differs from the database's: address, slot key, OLD
     value (zero = was absent);
   - for every address whose record differs: the OLD record's consensus fields
     (nonce, codeHash, token fields) or "default"; the old storageRoot is not stored,
     it follows from the slots;
   - the code hashes whose `EC` key this persist point created.
   No tree node, no `ET`, no `EM` bytes: all three are functions of the above.
3. `SC`+height (`stateRoot.go:352-358`), the root just computed.

It commits the batch, then clears the overlay. A record is written even when nothing
changed (one small key), so the journal chain names every persist point. Genesis
writes the same batch (empty state, `SC`+0), so height 0 is a checked rewind target
(today it has no marker, recon B7).

Failure (R1, R5): an error from the root, from reading old values or from
`CommitBatch` is FATAL - the node logs what failed and at which height and stops
(`logger.Fatal`, as genesis does for a failed store, `genesis/genesis.go:970-973`).
It does not continue to the next block: account, staking and DEX snapshots of later
heights are never written ahead of the EVM state. On restart the height has no `SC`
and start-up falls back to E (section 7).

Crash semantics. The batch is atomic, so the database is always the complete EVM
state of E, and `SC`(h) exists iff the state of h was committed.
- Crash or stop before the batch: E is the previous persist point; blocks above it
  are stored (a sync batch stores each block), native snapshots of the new height may
  exist without `SC`. Start-up accepts E and removes what is above.
- Crash after the batch: the height is committed in full.
- Between persist points nothing EVM is on disk; a crash costs the open batch.

Retention. At every persist point, on every path, journal records with height <=
E - `SnapshotRetentionBlocks` (4320, `common/const.go:332`) are deleted, oldest first
(big-endian keys; `KeysAfter`, recon F2), at most 64 records a call, and F in `EM`
becomes the highest deleted height. Native snapshots are kept for h >= tip - 4320
(`account/snapshotRetention.go:37-44`, floor inclusive); a rewind to that floor needs
the records ABOVE it, which are kept. So every target inside the dense window, and
in particular every target within 128 blocks (`common/const.go:129`, `:326`), has its
whole chain. `PruneStored` and its call (`nonceService/onmessage.go:376`) go.

Disk bound: current state (per live slot ~90 B in `ES` and about one inner node,
~160 B, in `EN`) + the journal of the window. A journal entry is ~90 B per changed
slot per persist point; 150M gas a block (`common/const.go:39`) buys at most ~30,000
rewrites of existing slots (5,000 gas each), so at most ~3 MB of journal a block and
~13 GB over the window, under a sustained attack costing 1.5 QWD a block at gas
price 1. Node keys are rewritten in place and are not multiplied by heights.

### 6. Rewind (C6, O6, R1; closes EVM-03)

`RevertVMToBlockHeight` (`services/helperReset.go:37-76`) is replaced by two calls in
`resetAccountsAndBlocksSyncLocked`.

A. `blocks.CanRewindEVMState(target) error`, BEFORE the native loads at `:207`. It
touches nothing. It refuses when: target > E; target < F; the `EU` records followed
from E by their previous-height links do not reach `target` exactly, or one is missing
or does not decode; `SC`+target does not exist. A refusal is reported like today's
(`:208-211`: logged, `IsSyncing` set, return) - the native state has not been loaded,
so nothing is half done. `consistentRewindTarget` (`:124-147`) additionally requires
`SC`+h and h >= F, so it does not propose such a height in the first place.

B. `blocks.RewindEVMState(target) error`, where the old call is (`:247`), after
`LoadAccounts`, `LoadStakingAccounts`, `LoadDexAccounts` (`:207-224`):

1. `ResetTransient`; discard the overlay and the read cache. No journal replay
   (today's `RevertToSnapshot(lastNum)` replays the last transaction onto freshly
   loaded balances, recon H6), no `CleanupContractsAfterHeight`.
2. target == E: done. Otherwise read the records from E down to the one above target
   and write their old values into the overlay as ordinary changes - per key the
   OLDEST record's value wins: slots (zero deletes), records, token fields.
3. Run `EVMRoot()`: the same tree code a block uses recomputes the touched nodes,
   deleting node keys that collapse. The root must equal the evmRoot the lowest record
   names for target, and `computeStateRootLocked(target)` over the loaded native state
   must equal `SC`+target (`stateRoot.go:360-373`).
4. One batch: the changed `ES`/`ER`/`ET` keys, the recomputed and deleted `EN`/`EA`
   keys, deletion of the `EC` keys the undone records created, of the `EU` records
   and of the `SC` markers above target (today these are left behind, recon B8), `EM`
   with E = target. Commit; clear the overlay. No journal record is written.

Any failure in B - unreadable record, root mismatch, commit error - is FATAL (R1): the
native state is already the target's while the EVM state on disk is still the tip's
(steps 1-3 change memory only, so the database itself is intact and consistent at E).
The node stops with a message naming target, E and both roots; on restart, start-up
finds E with its marker and continues from the old tip, or the operator resyncs.
(The first draft compared this to a failed staking load; that was wrong - the staking
load fails before anything of the EVM is involved.)

Crash after the batch of step 4 but before the blocks above target are removed
(`helperReset.go:251-256`): E = target, the markers above are gone, blocks and native
snapshots above still exist. Start-up begins its walk at min(block tip, E) - nothing
above E can be consistent - accepts target and removes the rest (section 7). A crash
before the batch leaves the old tip, fully consistent: the rewind did not happen.

A rewind to 0 loads the DEX state through `LoadDexAccounts`' closest-at-or-below
fallback (`helperReset.go:224-227`): genesis itself stores no DEX snapshot
(`genesis/genesis.go:969-980`); the empty one at 0 comes from the fresh-database
initialisation (`cmd/mining/main.go:124-131`).

### 7. Start-up (C11)

`InitStateDB` (`blocks/evaluate.go:145-153`) reads `EM` and nothing else; no `EM`
means the empty state before genesis. `checkMainChain`
(`services/helperLoadBlockchain.go:117-140`) starts its walk at min(block tip, E)
instead of the block tip, still at most `MaxStartupRewind` heights.
`checkBlockConsistency(h)` (`:25-81`) replaces `LoadAtOrBelow` (`:74-79`) with
`CanRewindEVMState(h)` and takes the evmRoot of h from `EM` when h == E, else from the
journal record above h; then `VerifyStateCommit(h)` as today, with that root. The EVM
share is O(1) reads; the accounts, staking and DEX share stays O(their size) (O3). If
the accepted height is below E, the existing `ResetAccountsAndBlocksSync(good)`
(`:144`) runs section 6.

Start-up thus verifies that the marker of the height matches the loaded native state
and the STORED evmRoot. It does not verify that `ES`/`ER`/`EN`/`EA` hash to that
root. That is the offline tool `cmd/checkEVMState` (node stopped): recompute every
storage root from `ES` with the naive reference, compare with `ER` and `EN`,
recompute the contract root against `EA` and `EM`, check `ET` and `EC` against `ER`,
check the journal chain down to F. `dumpStateIfAsked` (`stateRoot.go:257-291`) writes
the evmRoot and the overlay's changed keys instead of every slot.

### 8. EVM-02: implicit views (consensus; O4, O7, C7, C8, C9, R6)

Constants (`common/const.go`): `ImplicitViewGas = 50_000` (O7), `TokenViewsPerDeploy
= 3`, `DexViewsPerOrder = 2`, `MaxTokenTextBytes = 64`. A view of a plain token is a
dispatch and one to three cold SLOADs (2,100 each); the repository's template is
pinned only below 50,000 per view (`blocks/audit_1205_web05_test.go:213-215`), which
is now the cap itself. The builder measures and records the template's five view
costs and REPORTS any above half the cap (25,000) instead of raising the constant.
The cap does not bound a block (the declared-gas sum does); it prices the reserve:
100,000 gas per DEX order, 150,000 per token deploy.

Token-shaped is decidable exactly, from the transaction alone: `IsTokenToRegister` is
a byte search of raw `OptData` for five selectors (`blocks/evaluate.go:956-974`),
called only for a successful top-level deploy with an empty recipient (`:562-565`).
The predicate moves to `transactionsDefinition` (`TokenShaped(optData)`; the selectors
move from `core/stateDB/const.go:7-11` to `common`, since `transactionsDefinition`
does not import `core/stateDB`). A deploy declares nothing new. A contract created by
another contract is never registered and never viewed: no reserve.

- `Transaction.ImplicitViewReserve()`: `DexViewsPerOrder x ImplicitViewGas` for a DEX
  operation (`isDexOperation`, `transactionsDefinition/transaction.go:327-330`) - both
  balance views sit in `GenerateOptDataDEX` after the parse and the registered-token
  check (`evaluate.go:237`, `:270`), so at most two run per order;
  `TokenViewsPerDeploy x ImplicitViewGas` for an EVM transaction (`runsEVM`, `:123`)
  with an empty recipient and token-shaped `OptData`; else 0.
- Accepted overcharges (R6): a token-shaped deploy that never runs the EVM (escrow or
  multisig sender, `evaluate.go:413-420`) still pays the reserve; constructor
  arguments are part of `OptData` and can make a non-token token-shaped - it pays the
  reserve and gets the views, identically on every node.
- `MinGasUsage` (`:95-103`) adds the reserve. `Verify` already enforces the floor
  (`:535`), so the block check, pool admission and the producer's budget over
  declared gas (`blocks/revealLane.go:147-155`; block sum `blocks/processBlock.go:
  694-711`) see it with no further change. DEX floor: 241,600 -> 341,600 gas (16
  bytes of OptData), ~439 orders a block instead of ~620.
- `GasUsageEstimate` (`:108-117`) = reserve + 10 x (floor - reserve), capped: the
  headroom multiplies the EVM part only. `runsEVM` is false for delegated recipients,
  so a DEX order's estimate equals its floor. Every wallet sets `GasUsage =
  GasUsageEstimate()` and none hard-codes gas (website, webui, Qt,
  `cmd/sendingTransaction/main.go:115`, `cmd/recoverKey/main.go:255`,
  `cmd/saleBot/qwid/qwid.go:217`), so no client changes.
- The deploy runs on `evmGasBudget(GasUsage) - reserve` (`evaluate.go:680-690`, `:768`),
  so deploy plus views never exceed the declaration. The DEX token call keeps its
  fixed `DexTokenCallGas` (`:871`).
- One function `implicitView(contract, input, bl)` replaces `GetViewFunctionReturns`
  for block execution: `StaticCall` with `ImplicitViewGas`, snapshot before and
  `RevertToSnapshot` + `ResetTransient` after on every exit (C7), and the block being
  applied as context for ALL five views. `GetBalance` loses its `LoadBlock` of the tip
  (`evaluate.go:982-994`): a database read on the consensus path, and another block
  context than the registration views (recon H11). The price served stays the
  parent's (`blocks/Block.go:31-44`); only NUMBER, TIMESTAMP and PREVRANDAO change.
- ABI string rule (consensus; replaces `common/typesVM.go:69-88`, EVM-06, which reads
  the offset word as the length so every name is 32 bytes today). For the return
  data `ret` of `name()` and of `symbol()`: (1) `len(ret) >= 64`; (2) the first
  32-byte word equals 0x20 in full (31 zero bytes, then 0x20); (3) in the second word
  the top 24 bytes are zero and the low 8 bytes, big-endian, give a length L with
  1 <= L <= `MaxTokenTextBytes`; (4) `len(ret) >= 64 + L`. The text is `ret[64:64+L]`,
  byte-exact; padding and any trailing bytes are ignored. L = 0 fails (controller's
  call: no token with an empty name or symbol).
- Registration, after a successful token-shaped deploy: `name()` and `symbol()` pass
  the rule above and `decimals()` returns a word in 0..18 (`MaxTokenDecimals`). Any
  view that errs, exceeds its cap or fails to decode: the contract stays deployed and
  is NOT registered. Without the length rule 50,000 gas returns ~140 KB of "name"
  into every node's state. No later registration exists; the deployer deploys again.
- DEX order: a balance view that fails skips the order, fee paid, as today
  (`evaluate.go:237-240`, `:270-273`, `:436-446`).
- New-slot gas stays 20,000 (C9).

### 9. Readers and writers (recon D, E) - what each becomes

| Today | Becomes |
|---|---|
| RPC `GTBL`, `VIEW` (`rpc/server/server.go:660-692`, `:724-757`) | unchanged; storage read through the layers |
| RPC `LTKN` (`:694-711`) | `ET`/`ER` + overlay; same JSON keys, plus the registration height |
| `registeredToken`, `DexOrderRefusal` (`blocks/evaluate.go:338-359`), pool admission (`transactionServices/onmessage.go:666`), producer filter (`blocks/processTransaction.go:307`), `EvaluateSCForBlock` `:492-501` | record lookup (overlay, else one `ER` read) |
| `EvaluateSC`, `EvaluateSCDex` (`:692`, `:808`) | unchanged entry points; no `MarkChanged` (`:451-453`, `:559-561`) |
| `GetViewFunctionReturns`, `GetBalance` (`:882`, `:976`) | `implicitView` (section 8); `GetBalance` takes the block |
| `EvaluateSmartContracts` bookkeeping (`blocks/processBlock.go:1034-1039`) | removed (`SetSnapShotNum`, `RecordContractCreation`); `O0`/`C0` writes stay |
| `ComputeStateRoot` EVM walk, `StoreStateCommit`, `VerifyStateCommit` | sections 2, 4, 5, 7 |
| `Store`/`Load`/`LoadAtOrBelow`/`LastStoredHeight`/`RemoveStoredAbove`/`PruneStored` (`core/stateDB/persistence.go`) | deleted with the JSON form; sections 5-7 |
| persist sites: live block, sync batch end, kept suffix, genesis (`nonceService/onmessage.go:344`, `syncService/onmessage.go:1244`, `forkSuffix.go:448`, `genesis/genesis.go:974`) | `PersistEVMState`, last, fatal on error |
| fresh-database initialisation (`cmd/mining/main.go:119-138`: empty accounts, DEX, staking at 0) | unchanged; no EVM write - `InitStateDB` (`:194`) finds no `EM`, genesis persists height 0 |
| shutdown defers (`cmd/mining/main.go:150-190`: `StoreAccounts/DexAccounts/StakingAccounts(-1)`) | unchanged; no EVM persist. Harmless: the height has no `SC`, so it is never a rewind or start-up target, and the EVM state on disk is E's |
| `cmd/scanChain` historical registry (`cmd/scanChain/main.go:106-132`, `:248-266`) | one read of the tip registry; "registered before h" = `regHeight <= h-1` - exact, where today's answer is approximate inside synced or pruned ranges (recon H5) |
| `cmd/explorer`, `cmd/checkSupply` | no EVM state read today (recon D5); Task 7 confirms they build and run on the new layout |
| tests of recon D7 and G that touch the maps or `EV` | ported to the accessors; `evm_store_on_change`, `persistence_gap`, `prune`, `helperResetEVM` rewritten against sections 5-6 |

### 10. Check/apply parity

| Rule | Verify | Block check | Pool admission | Producer | Application |
|---|---|---|---|---|---|
| declared gas >= floor incl. view reserve | yes (`transaction.go:535`) | through Verify and the gas sum | through Verify | budgets declared gas | runs on declared - reserve |
| view fails / exceeds cap / ABI string rule / decimals > 18 | - | - | - | - | skip: not registered, never a block error |
| DEX balance view fails | - | - | - | - | skip, fee paid |
| DEX order names an unregistered contract | - | - | refused (existing) | dropped (existing) | skipped before any call (existing) |
| zero = deleted, record default = absent, EIP-6780 | - | - | - | - | state representation; only the root sees it |
| state root | - | `VerifyStateRoot` (`processBlock.go:1265`) | - | stamps it; no block on a root error | - |

No rule added here can make a transaction pass the check and fail in application. The
only new ways for a block to be invalid are a declared gas under the new floor (seen
by all four gates) and a state-root mismatch. A node-local storage failure is a
failed block and a reset (inside a run), no block (producer) or a stopped node
(persist, rewind) - never a verdict about the chain.

### 11. Cost

Let n = live slots of a contract, C = addresses with a record, k = slots changed in
it since the last root (net), A = addresses changed.

| Step | Hashes | Database |
|---|---|---|
| SSTORE | none | first touch of a cold slot: one `ES` read |
| root, per block | ~k x (log2(n/k) + 2) per contract (~log2 n + 2 for one slot), one per changed record, ~A x (log2(C/A) + 2) in the contract tree | the same number of node reads on a cold cache; no write |
| block changing nothing | none (cached root) | none |
| persist point | none beyond the root | one batch: k `ES` + changed nodes + A `ER` + journal (k old values, A old records) + `EM` + `SC`; k `ES` reads for old values |
| rewind | the root cost of the undone changes, once | reads of the journal records; one batch like a persist point without a journal |
| start-up | none for the EVM | `EM` and at most the journal headers walked |

Worst-case sizes for one sync batch or kept-suffix bucket (21 blocks, each rewriting
30,000 distinct slots of one contract of 10^6 slots - about 31 QWD of gas):
630,000 slots, and with two thirds of the leaves changed nearly every inner node,
~10^6. Batch: ~57 MB `ES` + ~57 MB journal + up to ~160 MB nodes, ~270 MB in one
write. Overlay memory: ~100 MB of slots + up to ~250 MB of nodes. The journal alone
is the ~60 MB figure; the nodes are the larger part and are transient, not retained.
A live block is a twentieth of that.

Still O(accounts + stakers + DEX providers) per block (O3), unchanged by 2D: the
accounts, staking and DEX sections are rehashed in full on every root - at least
twice per live block, once per synced block and once per batch (recon C5) - and
their snapshots are written whole per live block. After 2D these dominate.

## Tests (each pins consensus or a guard)

- T1 reference equality: random sequences of set / overwrite / set-to-zero / delete /
  transaction revert / block discard over several contracts; after every step the
  tree root and evmRoot equal the naive recomputation from sorted maps. Fuzz target.
- T2 vectors: `smt_vectors.json` checked by tree and reference; order independence
  (all permutations of 6 inserts); delete restores the exact previous root; after a
  collapse no node key remains below it.
- T3 zero/absent: never-written, written-then-zeroed and deleted slots give one root;
  a default record gives none; a CALL to a precompile and a value CALL to a fresh
  address leave evmRoot unchanged; an EOA that deploys has a record with its nonce.
- T4 rewind = never applied: apply blocks P+1..P+m (live cadence, batch cadence, kept
  suffix), rewind to P: state root equal AND every key of `ES ER EC EN EA ET EM EU SC`
  byte-equal to a database that stopped at P; re-apply gives the original tip root.
  Includes a token registered, a contract created, a slot zeroed and a storage tree
  emptied above P.
- T5 crash points, through the `CommitBatch` fault seam: before and after the persist
  batch on the live and batch paths; before and after the rewind batch, the latter
  with blocks still stored above the target; start-up lands on a height whose marker
  verifies and re-sync reaches the same root.
- T6 failure policy: `CanRewindEVMState` refusals (target above E, below F, journal
  gap, no marker) leave every key and the in-memory native state untouched; a
  tampered journal value (root mismatch) and a failing commit reach the fatal path
  (a hook the test replaces) and leave the database at E.
- T7 benchmark: root and persist cost of one block changing 10 slots with 10^3, 10^5
  and 10^6 total slots; fails if time or hash count grows more than log-proportionally.
  A second benchmark records the O(accounts) share (section 11).
- T8 EVM-02 guards, each failing if its rule is removed: a DEX order / token-shaped
  deploy declaring the old floor fails `Verify`; a view looping forever consumes
  exactly `ImplicitViewGas` and the block stays valid; failing `decimals()`; each
  clause of the ABI rule (offset 0x21, a set bit in the length's top 24 bytes, L = 0,
  L = 65, data one byte short; L = 64 with trailing bytes registers): deployed, not
  registered, block valid on two nodes; a view that CALLs a precompile leaves the
  root unchanged; deploy gas is declared - reserve; balance views see the applied
  block's number and time and the parent's price; template view costs recorded.
- T9 EIP-6780: self-destruct of an older contract keeps code and storage; create and
  destroy in one transaction leaves no record, no `EC` key and no registration.
- T10 start-up reads O(1) EVM keys (counted) with 10^5 slots stored; `checkEVMState`
  detects a flipped `ES` value, a flipped node and a missing `ET` entry.
- T11 the 2C integration test (`blocks/aud5_2c_final_apply_test.go:177`) and
  `TestStateDeterminismAcrossReplay` (`blocks/determinism_test.go:144`) pass on the new
  store with a contract and a DEX order in the applied blocks.

## Risks and limits

- A storage failure now stops the node (R1) where it used to log and continue. That
  is the intent; operators see a clear message and restart or resync.
- A rewind costs the hashes of what it undoes: up to 128 live blocks of changes, in
  the worst case ~4 million slots, tens of seconds. Typical rewinds undo a few blocks.
- Worst-case journal ~13 GB per window and worst-case batch ~270 MB (sections 5, 11),
  both only under a sustained maximum-gas attack.
- State growth is priced by C9 only: a new slot is ~250 B of permanent disk on every
  node for 22,100 gas; a full block adds ~1.7 MB, about 900 QWD per GB at gas price
  1. EVM-09 territory; not changed here.
- No deep rewind: a target below the journal floor (older than ~12 h) is refused
  where today the checkpoint snapshot would load. Manual resync.
- Contracts cannot be removed; self-destruct only moves the balance (O5).
- A block holds ~439 DEX orders instead of ~620 (O7).
- Hash-path grinding: 2^k hashes buy k extra levels on one path, once.
- `StateMutex` is held for the root and the persist commit; RPC views wait for it.

## Open questions for the owner

None. (Revision 1 answered the three of the first draft: O5, O6, O7.)

## Left to the builder

Node and record value encodings (within section 3's constraint); the clean read
cache and its size; the journal chunk format; how `EVMRoot` schedules node updates;
the transient "created in this transaction" set; names of the new functions; the
`LTKN` field name for the height; fixtures; whether a per-block overlay layer is worth
adding so a failed block in a batch keeps the batch's earlier blocks.

## Tasks, roughly (R2: exactly one switch)

1. 2C carry-over (R3): `TransactionPool.HoldBodies`
   (`transactionsPool/poolBodies.go:153`) records a hold only after
   `ValidateBlockTxHashes`, for at most `MaxTransactionsPerBlock` hashes per block,
   never extends an existing hold past its first `until`, and renewals of held hashes
   do not count against the cap; `fetchRecovered` (`keyactions/viewcache.go:84`) logs
   the recovered panic with its stack; CLAUDE.md states the sync body bound once (the
   superseded 2,100,000 figure dropped, E defined as sources we held outbound
   connections to within the record lifetime); the 2C spec section 6 gets one
   sentence on `HoldBodies`.
2. EVM-02 and EVM-06 on the OLD state layout: constants, `TokenShaped`, reserve in
   `MinGasUsage`/`GasUsageEstimate`, `implicitView` (capped, reverted, applied-block
   context), the ABI string rule and text cap, registration rules; T8.
3. Database additions: `GetOptional`, the `CommitBatch` fault seam; their tests.
4. The tree as a pure library over an abstract node store: sections 1-2 hashing, the
   naive reference, vectors, T1 (tree level), T2, T7 (tree level).
5. The new store as a library NEXT TO the old state, not wired: layout of section 3,
   the three layers, records, code by hash, `ET`, zero = delete, `EVMRoot`,
   `PersistEVMState` and the values-only journal, `CanRewindEVMState` /
   `RewindEVMState`; T1 (store level), T3, T4 and T6 against the library.
6. THE SWITCH - one integration task, the largest, reviewed on the most capable
   model: `StateAccount` fields replaced and `vm.StateDB` re-based, existence rule,
   EIP-6780, the `"evm"` root section and the locked root variant, persist at the
   four sites (last, fatal), rewind (both calls) and start-up, genesis, removal of
   `EV`/JSON, `MarkChanged`, the per-height bookkeeping and `PruneStored`; the tests
   of recon D7/G ported; T9, T11.
7. Tools and readers: `LTKN`, `cmd/scanChain`, `cmd/checkSupply` and `cmd/explorer`
   checked, `cmd/checkEVMState`, the state dump; T10.
8. Retention and pruning; crash-point and rewind-equality tests on the wired node
   (T4, T5, T6 end to end: sync batches, kept suffix, a fork rewind); benchmarks T7.
9. Documentation: CLAUDE.md (prefixes, root definition, gas floor, failure policy,
   SELFDESTRUCT), the audit verification rows.

## Changes after builder check (revision 1)

- Owner: EIP-6780 (O5); values-only journal (O6) - sections 3, 5, 6, 11 and the disk
  bounds reworked; `ImplicitViewGas` 50,000 (O7). Open questions: none left.
- R1/R5 fatal failure policy, refusals before the native loads; R4 error-returning
  `EVMRoot`/persist and the locked root variant (deadlock and unrecovered-panic errors
  removed); R7 `EA`; R2/R3 task list and Task 1; R6 overcharges stated.
- Corrected: the preimage-length claim; batch and overlay sizes (21 blocks, nodes
  included); the database API claim (`GetOptional`, fault seam); the "like a failed
  staking load" comparison.
- Added: the facts and minors of the builder check - sections 3 (hygiene, prefixes),
  5 (retention floor), 6 (crash walk, genesis DEX), 7 (walk from min(tip, E)), 8
  (decidability, wallets, price, exact ABI rule), 9 (init and shutdown writers).
