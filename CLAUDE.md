# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project Overview

QWID-Node is a quantum-resistant blockchain node written in Go 1.23.6. It features post-quantum cryptography (Falcon-512 and MAYO-5), proof-of-synergy consensus, EVM smart contracts, staking, DEX, and voting systems.

## Build & Run Commands

```bash
# Set CGO flags (required for RocksDB on macOS - adjust paths for your system)
export CGO_CFLAGS="-isystem $HOME/local/include"
export CGO_LDFLAGS="-L$HOME/local/lib -L/usr/local/intelpython3/lib -lrocksdb -lstdc++ -lm -lz -lsnappy -llz4 -lzstd -lbz2 -lpthread -ldl"

# Install dependencies
go get ./...

# Generate a new wallet (asks the node at <node_ip>, default 127.0.0.1, which
# signature schemes are in force; without a node it falls back to the defaults,
# right only for a chain that never changed them). -genesis asks no node and
# uses the defaults: the wallet of an operator of a NEW genesis
# (docs/genesis-procedure.md) - a running node of the previous chain would
# answer with that chain's schemes
go run cmd/generateNewWallet/main.go [-genesis | node_ip]

# Run mining node (requires peer IP); -log enables logging, -pprof starts
# the loopback-only profiler on 127.0.0.1:6060
go run cmd/mining/main.go <peer_ip>

# Run GUI wallet (requires Qt5)
go run cmd/gui/main.go

# Run Web UI (alternative to Qt GUI)
go run cmd/webui/main.go                    # localhost:8080
go run cmd/webui/main.go <node_ip>          # custom node IP
go run cmd/webui/main.go <node_ip> <port>   # custom node IP and port

# Run Public Wallet Website (multi-user, prompts for password)
go run cmd/website/main.go <node_ip> <port> <wallet_num>
go run cmd/website/main.go 127.0.0.1 9090 0

# New genesis config (docs/genesis-procedure.md): an operator's identity and keys,
# signing a config with the operator's wallet, a config's ChainTag
go run ./cmd/genesisTool keys                          # wallet 0: the node always runs wallet 0
go run ./cmd/genesisTool sign -genesis genesis.json    # once: every run gives a new ChainTag
go run ./cmd/genesisTool tag -genesis genesis.json

# QWD sale: delivery bot (docs/sale-runbook.md) and the Ethereum contract (ethereum/sale/README.md)
go run ./cmd/saleBot -eth-rpc <url> -contract 0x<QwidSale> -confirmer-key <file> -store <file> -start-block <n>
(cd ethereum/sale && forge build && forge test)

# Offline checks of a node's database (read-only; scanChain/checkSupply tolerate a running node)
go run ./cmd/scanChain [from to]          # history the 2026-12-05 audit rules judge differently
go run ./cmd/checkSupply [from to]        # the per-height supply invariant
go run ./cmd/checkEVMState [-db <dir>] [-journal=false] [-journal-depth N]  # NODE STOPPED (a running node is not detected): every EVM store key against the roots (stateDB.CheckStoreWith); the journal replay costs O(records x contracts) - limit or skip it on a large state
# Exit status of scanChain and checkEVMState: 0 nothing found, 2 findings (corruption), 1 could not run or could not read part of the data (incomplete); checkSupply prints its verdict per height and exits 1 only when it cannot run

# Run tests
go test ./...
go test ./account         # single package
go test -v ./wallet       # verbose output
QWID_HEAVY_TESTS=1 go test ./blocks -run RootCost   # heavy cases too (10^6-slot EVM store, ~7 s, ~1.2 GB); skipped otherwise and under -short
```

## Required System Dependencies

- RocksDB v10.4.2 (build from source, install with `make static_lib && sudo make install-static`)
- liboqs 0.13.0 for post-quantum cryptography (release tag, not a commit)
- Qt5 for GUI (qtbase5-dev) - optional, only for GUI wallet
- ZMQ (libzmq3-dev)
- Compression libs: libsnappy, liblz4, libzstd, libbz2

## Architecture

### Core Packages

| Package | Purpose |
|---------|---------|
| `cmd/mining/` | Mining node entry point |
| `cmd/gui/` | Qt-based wallet GUI |
| `cmd/webui/` | Web-based wallet UI (HTTP server) |
| `cmd/website/` | Multi-user public wallet website (HTTP server, sessions, user registry) |
| `cmd/genesisTool/` | Genesis preparation: operator keys, signing a config, its ChainTag (docs/genesis-procedure.md) |
| `cmd/saleBot/` | QWD sale bot: accepts `QwidSale` purchases, delivers QWD from the escrow hot account, confirms |
| `ethereum/sale/` | `QwidSale` Solidity contract (Foundry): QWD sale for ETH/USDC, settlement, voucher gate |
| `account/` | Account, staking, and DEX state management |
| `blocks/` | Block creation, processing, and proof-of-synergy consensus |
| `core/evm/` | Ethereum Virtual Machine implementation |
| `core/stateDB/` | Contract state persistence |
| `crypto/oqs/` | Post-quantum crypto bindings (Falcon-512, MAYO-5) |
| `database/` | RocksDB abstraction layer |
| `services/transactionServices/` | Transaction validation and P2P distribution |
| `services/syncService/` | Blockchain synchronization with peers |
| `tcpip/` | Custom P2P networking |
| `transactionsPool/` | Memory pool with Merkle tree verification |
| `wallet/` | Wallet creation, encryption, and key management |
| `rpc/` | JSON-RPC interface for wallet-node communication |
| `voting/` | Encryption scheme voting system |
| `oracles/` | Price and randomness oracles |

### Key Data Types (in `common/`)

- **Address**: 20 bytes, account identifier
- **Hash**: 32 bytes (Blake2b), used for txs/blocks/merkle
- **Signature**: Variable (Falcon-512: 752 bytes, MAYO-5: 964 bytes)

### Database Prefix System

RocksDB uses 2-byte prefixes: `BI` (blocks), `TT` (transactions), `AC` (accounts), `SA` (staking), `DA` (DEX), `PK` (public keys), `HB` (headers), `BH` (blocks by height), `ES`/`ER`/`EC`/`EN`/`EA`/`ET`/`EU`/`EM` (the EVM state, stage 2D, `core/stateDB/store*.go`: `ES` address+slot -> non-zero value, `ER` address -> record (nonce, code hash, storage-tree root, token), `EC` code hash -> code, `EN` storage-tree nodes, `EA` contract-tree nodes, `ET` index of registered tokens, `EU` height+chunk -> undo journal of a persist point, `EM` the one meta key: E (last persist point), its evmRoot, the journal floor F), `HS`/`HR` (per-account sent/received tx-history index), `SC` (state commit marker: state root after a height, written in the EVM persist batch, the last write of a persist point; startup accepts a height only if it exists and matches the loaded state), `PJ` (pubkey registration journal, undone on rewind), `PR` (pubkey registration height - the historical key registry: block application reads keys as of the parent block via `pubkeys.*AsOf`, never the live registry - for transactions and for the oracle proofs and attestations a block embeds alike (`Transaction.VerifyNonceAsOf`; their binding authentication runs in `VerifyStakeDependent`, after the parent's registrations and scheme breaks are applied - `CheckBaseBlock`'s run is a precheck that in batched sync sees the pre-batch registry, audit 2026-12-04 H1); no record = height 0; a ninth byte 1..3 marks a voidable registration: the mask of the slots whose break voids it - the vouching signature's slot plus the voucher key's own mask while that key is voidable and younger than `RecoveryCommitMaturityBlocks`), `PB` (the blocks that marked a signature scheme as broken, 9-byte entries: height ‖ mask of the slots broken - 1 a pause of the live primary, 2 a replacement of the spare, 3 an unreadable config; trimmed on rewind), `PS` (signature schemes the chain replaced, with the replacing block's height; trimmed on rewind), `FK` (kept suffix, node-local: the blocks a fork rewind removed, `FK`+`META` the record, `FK`+height a block; re-applied if the adopted branch does not pass the old height within `services.ForkAdoptionWindow`, dropped once it does; `services/forkSuffix.go`, audit 2026-12-04 H2).

State-size invariants: account snapshots must stay O(number of accounts) — per-account transaction history lives in the `HS`/`HR` index (`account/txHistory.go`) with only `SentCount`/`ReceivedCount` counters in state (a rewind restores the counters; re-applied txs overwrite the index tail). Staking detail entries older than `common.StakingDetailsRetentionBlocks` fold into one aggregate at key 0. Accounts/staking snapshots are written once per sync batch (per block on the live path), so snapshot heights have gaps — the highest stored height comes from a `prefix+"LAST"` meta key (`account/heightMeta.go`), never from contiguity-assuming search.

EVM state and persist points (stage 2D): the EVM state lives in a per-key store (`stateDB.Store`, overlay over RocksDB; `blocks.InitStateDB` binds it to the database and reads `EM` only, and stops the node without a database - tests opt into memory through `blocks.UseMemEVMBackendForTest` in their `TestMain`). A persist point is every block on the live path, every sync batch end, every `NumberOfHashesInBucket` blocks and the end of a kept-suffix re-application, and genesis: `StoreAccounts`, `StoreStakingAccounts`, `StoreDexAccounts`, then `blocks.PersistEVMStateOrDie(h)` LAST - one batch with the changed `E*` keys, the undo record `EU`+h and `SC`+h (`blocks.StorePersistPoint`, used by the live commit `blocks.CommitLiveBlock`, the kept-suffix re-application and genesis; the sync batch end does the same inline, timed per phase; each site has an ordering test that stops at a failed EVM batch and requires the snapshots already written). Any failure there is fatal (`blocks.EVMStateFatal`, R1/R5): no later height is written ahead of the EVM state; on restart the height has no `SC` and start-up falls back to E. Genesis stores its own DEX snapshot at 0 and persists at 0. Journal retention: inside its persist batch the store deletes the `EU` records at or below h - `SnapshotRetentionBlocks`, oldest first, at most `stateDB.JournalPrunePerPersist` (64) records a call - a backlog (sync gaps, a long idle time) drains over later persist points - and moves F in `EM` to the highest deleted height in the same batch, so the lowest kept record names F as its previous height and nothing is rewound below F; `common.CheckRetentionCoversRewinds` (checked at init) keeps the window at least `MaxForkRewindDepth` and `MaxStartupRewind`. Nodes may differ in F, never in roots. A rewind (`services.resetAccountsAndBlocksSyncLocked`) targets only persist points (`consistentRewindTarget` requires `blocks.CanRewindEVMState`: `SC`+h, h within [F, E], a whole undo chain) and runs every refusal BEFORE anything is touched - the target's schemes, `account.CheckSnapshotsLoadable` (accounts, staking and DEX snapshots decode), the EVM journal chain - logged with sync mode set; the candidates of one rewind, and of start-up's fall-through in `checkMainChain`, are judged by ONE walk of the journal (`blocks.NewEVMRewindTargets` / `stateDB.RewindTargets`, each record read once, refused if the store moved), never a chain walk per candidate; after the native loads, `blocks.RewindEVMState` rebuilds the store from the undo records (no transaction journal is replayed, EVM-03) and must reproduce `SC`+target, deleting the markers above; any failure after the loads is fatal. Start-up walks from min(block tip, E) and reads the evmRoot of a height from `EM` or the undo record above it (O(1) EVM reads); recomputing the trees is an offline check: `cmd/checkEVMState` (node stopped, read-only open) runs `stateDB.CheckStore`, the ONLY detector of a corrupted EVM key - the node trusts the tree nodes it reads. It recomputes every storage root from `ES` and the contract root with the naive `ReferenceRoot` (never the incremental tree code), re-hashes every stored `EN`/`EA` node on a walk from its root (no orphan, no node with fewer than two leaves below it), checks `ET` and `EC` against the records (`EC` exists iff a record names it, Keccak of the bytes = the key) and the journal chain from E to F (every record present and canonical, no stray `EU` key, each record undone in memory against the root it names); one corruption gives one error naming its key. It streams one address at a time and holds O(contracts) in memory overall. The state dump (`QWID_STATE_DUMP_DIR`, and `state-<h>-mismatch.txt`) writes the evmRoot and the slots and records changed since the last persist point, sorted, not every slot. A failed read of the EVM state during block application or a view is a LOCAL fault (`blocks.ErrLocalStorage`, a `stateDB.StorageError` panic recovered at `CheckBlockAndTransferFunds` and the RPC view): the block is not applied and the state goes back to the parent, but nothing judges the block, its transactions or the peer; pool admission answers `refusedLocalFault` without charging the source and the producer filter holds the order back. RPC views drop the clean reads they cached (`DropCleanReads`) and never `Discard` the open window. A failed store of a NATIVE snapshot (accounts, staking, DEX) is only logged, as before; the EVM persist batch with `SC` is still written, and that height then fails `account.CheckSnapshotsLoadable` - it is never a rewind target, and start-up, whose check loads the snapshots, falls back to the persist point below it. A start-up whose only block is genesis requires `SC`+0: a stop during genesis is reported and the operator deletes the database. EXTCODEHASH follows the Merge rule (fix round 1, ruling I3): `StateAccount.GetCodeHash` answers 0 for an address that does not exist in the EIP-161 sense, keccak256("") for an existing account without code (a funded EOA, an account with a nonce, a contract that deployed empty code) and the code's Keccak otherwise; the record keeps a zero code hash for "no code", so record bytes and roots do not depend on the rule.

EVM state tree, records, failure policy and known limits (stage 2D, consensus from height 0, no migration; design `docs/superpowers/specs/2026-12-06-stage2d-evm-state-design.md`). Each contract's storage is a compact sparse Merkle tree over `H(slot key)` (Blake2b-256, leaf and inner nodes domain-tagged, `StorageTreeTags`/`ContractTreeTags`, empty = 32 zero bytes, a single-leaf subtree collapses to its leaf at any depth, a zero value is a delete) and the contract tree maps each address to `stateDB.RecordHash(nonce, codeHash, storageRoot, tokenHash)`; the rules are written once in `core/stateDB/smt.go`, `ReferenceRoot` (`smt_reference.go`) is the naive definition the incremental code is fuzzed against (`FuzzTreeAgainstReference`, `TestStateOpsMatchReference`), and `core/stateDB/testdata/smt_vectors.json` is the FROZEN vector file (`TestVectors`; regenerate only with `-update-smt-vectors`, and only for a deliberate consensus change). Balances are the native accounts (`account.GetBalance`), not EVM state. A record (`ER`) holds nonce, code hash, storage root and the token registration; existence rule: a record with nonce 0, no code, empty storage and no token is the default and has no `ER` key and no leaf (`TestExistenceRule`, `TestDefaultRecordHasNoKey`), so `Exist`/`Empty` answer from the record, a CALL to a precompile or a fresh address writes nothing, and an `EC` key exists iff a record names its code hash (code is set once per address, persisted code is never replaced). Failure policy: a failed READ of the store during application or a view is a local fault (`blocks.ErrLocalStorage`, above); a failed WRITE of the persist batch breaks the store for good (`stateDB.ErrStoreBroken` until it is reopened, no retry that could lose the journal's created list) and the node stops (`blocks.EVMStateFatal`: "FATAL: persisting the EVM state at height N failed", "no database for the EVM state", "cannot open the EVM state"); start-up stops with its own classes on an unusable store (`errEVMStoreUnusable`, also when start-up's own rewind is refused - it never goes on at a height the rewind did not produce) or a damaged journal (`errEVMJournalDamaged`, pointing to `cmd/checkEVMState`) instead of rewinding deeper, and a failed read of block 0 stops it (`errChainHeightUnreadable`) - only a database without block 0 runs genesis. A rewind's target selection moves lower only on a refusal (`stateDB.ErrRewindRefused`); a failed read of the store or of an `SC` marker ends it with no rewind (a local fault drops no block). The FATAL texts of a persist and a rewind end with `blocks.EVMStateFatalStep` (operator step (a)), and the rewind's names the E from before the rewind (`blocks.EVMRewindError`), never the broken store's `Height()`. `Store.SetCode`'s refusal to replace persisted code (unreachable from block execution) logs its own line naming the contract and "a caller bug". SELFDESTRUCT (EIP-6780, `StateAccount.FinaliseTx`) only moves the balance, except for an address created in the same transaction (`createdInTx`): its nonce, code and slots written by that transaction are removed and its record returns to the default (`TestCreateAndDestroyInOneTransaction`, `TestSelfDestructKeepsOlderContract`). A contract naming ITSELF beneficiary keeps its balance (`opSelfdestruct` moves nothing), even when created in the same transaction - Ethereum burns it there; here it is supply-neutral, the coins stay at the address (`TestSelfDestructToSelfInCreationKeepsBalance`). Operator steps when the node stops on the EVM state: (a) a fatal stop during a persist or rewind (`EVMStateFatal`): restart the node - start-up falls back to the last persist point E; if the same stop repeats, stop the node and run `go run ./cmd/checkEVMState` - exit 2 means delete the blockchain DATABASE (never the wallets) and resync; (b) damaged journal at start-up: stop the node and run `go run ./cmd/checkEVMState` - "could not read" (exit 1, which a running node beside the tool can also cause) means fix the disk or restore the database and start again, "corruption found" (exit 2) means delete the blockchain DATABASE (never the wallets) and resync, or restore a backup; (c) unusable store (`errEVMStoreUnusable`): check the disk and restart, no deletion; (d) a genesis without `SC`+0 (a stop during genesis): delete the database; (e) a rewind refused below the journal floor F: manual resync. Implicit views (token registration and DEX balance reads) are metered: `common.ImplicitViewGas` (50,000) each, the declared floor carries the reserve (`Transaction.ImplicitViewReserve`), they run on the applied block's context and are reverted on every exit. `cmd/checkEVMState` and `scanChain` are the offline tools above. Measured (Task 7, `TestRootCostIndependentOfTotalSlots`): a block touching 10 slots costs about 2x the hashes and EN reads at 10^6 total slots as at 10^3, so the EVM root is O(changed slots x log); the accounts, staking and DEX sections of the state root are still O(accounts) (the native sections are 99.25% of the root at 50,000 accounts, 32.7 ms per root). Known limits (the figures are the design's modelled worst case, not measured): a rewind costs the hashes of what it undoes (up to `MaxForkRewindDepth` blocks of changes, tens of seconds in the worst case); the worst-case journal is ~13 GB per retention window and the worst-case sync batch ~270 MB, only under a sustained maximum-gas attack; state growth is priced by the gas schedule only (a new slot is ~250 B of permanent disk on every node for 22,100 gas, EVM-09, not changed); there is no deep rewind - a target below F (older than `SnapshotRetentionBlocks`, ~12 h) is refused and the node needs a manual resync; an older contract's code and storage cannot be removed (SELFDESTRUCT only moves the balance, EIP-6780); a block holds ~439 DEX orders instead of ~620; hash-path grinding (2^k hashes buy k extra levels on one path, once); `StateMutex` is held for the root and the persist commit, so RPC views wait for it.

### Block header commitments

`BaseHeader` carries `BodyHash` (timestamp, reward percentage, supply, oracle
values and proofs) and `StateRoot` (`blocks.ComputeStateRoot`: canonical hash
of accounts, staking, DEX and EVM state **after the parent block**; prefix-free -
every variable-length list is preceded by its count, AUD-FINAL M1; its EVM
section is `bytes("evm") || u64(32) || evmRoot`, the root of the EVM store's
contract tree, stage 2D), both
covered by the producer's signature. The staking commitment includes every
input of producer eligibility (audit 2026-12-04 M9): each non-empty delegated
account's `StakeChangedAt` (the tie-break of equal totals), its stored
`Operator`, `PendingOperator` and `PendingSince`, and, per staker, the
positive deposits per height in the maturity window (parent height -
`MinNumberOfBlocksInStake`, parent height] (`account.MaturityWindowDeposits`,
what `ProducerStakeMatured` subtracts); `ComputeStateRoot(parentHeight)` takes
that height (producer: lastBlock's, validator: block height - 1, `SC` marker:
the committed height). `LastUpdated`, rewards, withdrawals and the folded key-0
aggregate stay out. Operator of a delegated account (stage 2C, GOV-02,
`account/operator.go`): stored state, never recomputed by a reader. At the end
of every block (`blocks.applyOperatorChanges`, in `endOfBlockMaintenance`
after `applyRecoveryMaintenance`, so on every apply path and before the staking
snapshot; genesis: `ApplyGenesisOperatorChanges`) the accounts the block staked, unstaked or locked into record their
candidate - the operational staker with the largest `OwnStake` (staked
balance less the still-LOCKED remainder of third-party locks: the released
part of such a lock, and all of it once fully released, counts as the
staker's own), then the earlier `OperationalSince`, then the smaller address
(`RecordTouchedOperatorCandidates`; rewards and time are no trigger): equal to
`Operator` clears a pending change; at genesis, or with no operator in an
account that held no stake but the candidate's own entry before this block
(as of the parent: stake others put in during the same block - a front-run -
does not count, stake they held before does even if they leave in it; a
third-party lock into the candidate's entry is that entry's;
`account.stakersBefore`, taken at an account's first mark in the block), it
becomes the operator at once; otherwise (a first operator among delegators'
stake included) it becomes
`PendingOperator` with `PendingSince` = this height, except that the clock
keeps running while the current operator is none or holds no operational
stake and a change is already pending;
no candidate is a pending change to none (zero address). Then
`PromoteDueOperators` makes current every change with `PendingSince +
common.OperatorChangeDelayBlocks` (8640, ~1 day) `- 1 <=` this height, and the
promoted account's RANDAO commitment is cleared (`account.ClearRandCommit`).
A block that marks a scheme as broken restarts the clock of every pending
change (`PendingSince` = its height, `account.RestartPendingOperatorChanges`
in `applyRecoveryMaintenance`, before the block's operator step: a change due
at its end is not promoted). Every
reader takes the height of the block it judges and reads `account.OperatorAt(n,
h)` (pending from `PendingSince + D`, else `Operator`; also on a
`StakingSnapshot`): producer eligibility (`IsTop128StakingNode`, the two
`GetStakedInDelegatedAccount` checks of block application, the fork gate),
proof and attestation signers, eligible stake and key quorums; node-local
readers (nonce service, block creation, `warnIfNotOperator`, RPC VALS - which
appends `pendingOperatorAddress`/`pendingOperatorFrom`) ask about the next
height. The zero address is no operator everywhere. An operator with no stake
left keeps operating (reward share, proofs, quorums) until its change takes
effect; `ProducerStakeMatured` judges the account's stake, not the operator's.
Validators recompute `BlockHeaderHash`,
`BodyHash` and `StateRoot` before applying a block. Proof-of-synergy (whitepaper 3.3.3, audit 2026-11-12 F-CONS-01): the lottery
is the hash of the BLOCK NONCE, carried in `SignatureMessage` -
`blocks.NonceMessage(block second, delegated account, parent's RandMix,
height)` - checked by `blocks.CheckLottery` against the difficulty in integers
(`validProof`). Nothing the producer chooses (signature, RandCommit, reward
share, transactions, embedded proofs) enters it, nor the operator (stage 2C,
GOV-03: another operator address was another draw): one ticket per delegated
account per second. `BlockHeaderHash` and `BlockHash` exclude the header signature. A
producer stamps the earliest winning second of the last 5 s, never a future one
(`blocks.WinningSecond`); its delegated account needs the node minimum staked
for `MinNumberOfBlocksInStake` blocks (`ProducerStakeMatured`). A block's time
may be at most `MaxBlockForwardInTime` (15 s) ahead of the validator's clock on
EVERY path, sync included; live nodes hold a block from the near future until
its second and leave one stamped more than 15 s ago to sync
(`nonceService.liveAdoption`); the bodies a held block lists are kept from the D0 sweep until 30 s
past its second even if the pool releases them (`nonceService.holdLiveBlock`,
`transactionsPool.HoldBodies`, bounded to 4 x `MaxTransactionsPerBlock` hashes; only for a
hash list passing `blocks.ValidateBlockTxHashes`; a later block listing the same hash may move
its deadline forward, never past its first hold + `heldBodyMaxLifetime` (2 min), and a record
leaves only at a sweep). Two blocks at one height on the same parent:
earlier second, then smaller ticket, then smaller hash (`BetterAtEqualHeight`);
sync rewinds one block to take a better competing tip. A fork rewind (sync's
equal-height and deeper-fork paths) passes a pre-rewind gate first (audit
2026-12-04 H2, `syncService.verifyCompetingBlock`/`strongerBranch`): the
competing block must pass `CheckBaseBlock` against OUR block index-1 (declared
difficulty, timestamp, body hash, RANDAO, proofs and attestations as of
index-1) and its producer must be eligible (`blocks.ProducerEligibleIn`) in the
staking snapshot of index-1, read without touching the live state
(`account.ReadStakingSnapshotNear`; the nearest one below, refused more than
`MinNumberOfBlocksInStake` lower); and its branch must beat ours - authentic
linked headers (`linkedHeader`: signature, link, merkle list, timestamp,
`ValidDifficulty`, lottery, and a producer eligible in OUR staking snapshot
near the header's height-1, which stands in for the branch's state) above our
height, or as high with the fork block winning `BetterAtEqualHeight` against
ours. The common ancestor may lie at most `common.MaxForkRewindDepth` (=
`MaxStartupRewind`, 128 blocks, ~21 min) below our tip; deeper forks are
neither adopted nor walked to. Honest forks are a few blocks deep, the cap
bounds what one eligible producer can make us drop per fork block and keeps
our snapshots close to the branch. **A node left on a minority branch for
longer than that (and in any case beyond the ~12 h dense snapshot window)
needs a manual resync.** The answer to a fork request lies
below our height, so the branch evidence from the batch that caused it travels
with the request (`branchEvidence`). An adopted fork rewinds through
`services.RewindForFork`, which keeps the removed blocks (`FK`) and re-applies
them, with full validation (snapshots every `NumberOfHashesInBucket` blocks),
if the branch stops advancing - our height along it (block `ForkHeight` =
`ForkBlock`) does not grow for `ForkAdoptionWindow` (5 min; the sync loop's
`settleKeptSuffix`) - before it passes the old height. The window counts from
the last progress and is re-armed when the node starts; a later fork rewind
re-targets the record (keeping the old tip's height to pass). A branch given up
on that never delivered a block is refused for an hour (`IsAbandonedFork`);
one that was advancing is not. `CheckLottery` alone
trusts the declared difficulty: never act on it without `CheckBaseBlock`.
Attestation slots (audit 2026-12-04 H3): the attestation reward share is split into `attestation_slots` parts, so a block with more attestations than slots would mint more than its reward. The shipped genesis (`genesis/config/genesis.json`) carries 255 (the genesis maximum; at most 254 delegated ids besides the producer's), and regardless of genesis `AuthenticateAttestations` refuses `len(atts) > common.AttestationSlots` and `AuthorizedAttestations` stops at the slot count. A validity rule from genesis, no activation height. Producers re-verify stored oracle proofs and attestations against the parent's
registry before embedding them (`AuthorizedOracleProofs`,
`AuthorizedAttestations`, audit 2026-12-04 H1b). An embedded oracle proof must name, as its parent
(`OptData[8:40]`), the containing block's ancestor at `proof.Height - 1`
(`blocks.ProofAncestryRefusal`, GENESIS-03, consensus from genesis; a proof for
the block's own height names its `PreviousHash`, an older one the stored block
at that height; `proof.Height < 1` is refused). The binding check runs in
`VerifyStakeDependent`, where every ancestor is stored - one it cannot read
refuses the block; `CheckBaseBlock` reads our stored chain only up to
min(parent height, our height), skips a proof naming a block above it (a sync
batch's block not stored yet, charging nobody) and refuses a hash found and
different. On the live path, the fork gate and kept-suffix re-application every
ancestor is found there, so it decides as the binding check does (the precheck
still skips an ancestor it cannot read). The lookup reads each height once per
check or filter call. Producers leave such proofs out (`AuthorizedOracleProofs`),
and a node that cannot read its tip's hash sends no nonce (`errNoTipHash`,
logged at most once a minute).
Attestations are parent-bound already (`freshNonceAccountOf`). Signature-scheme votes are
counted from the signed nonces embedded in the block (`OracleProofs`) against
the parent's stake (`blocks/encryptionVote.go`). Every consensus threshold (price, pause,
replace, un-pause) divides by the stake that can vote -
`account.GetStakedInEligibleDelegatedAccounts`, the delegated accounts
`IsTop128StakingNode` admits - never by all staked coins, which counted stake
below the node minimum or outside the top 128 as a permanent vote against. Un-pausing a scheme (which
makes it active and pauses the other) additionally needs two thirds of the
stake held by operators with a key of it registered by the parent block
(`checkUnpauseKeyQuorum`), and the producer must hold one too
(`checkPauseLeavesRegisteredKey`); producers apply the same rules before
proposing (`EncryptionChangeAuthorised`). A block changes at most one slot
(`checkEncryptionSlotChanges`, in `CheckBaseBlock` and `VerifyEncryptionVotes`;
KEYS-13), and a spare replacement is valid only while the primary is live in
the parent and unchanged in the block - pausing the primary and replacing the
spare at once left the new spare the only live scheme with no key of it.
Producers propose at most one change, the primary's first
(`services.ownSchemeVotes`). Replacing the spare breaks slot 2, voiding the
primary keys the spare vouched for within a maturity period (how new primary
keys arrive after a primary replacement), so it needs the producer
(`checkPauseLeavesRegisteredKey`) and operators of two thirds of the eligible
stake (`checkSpareReplacementKeyQuorum`) to hold a key of the live primary,
in force as of the parent, that a slot-2 break at this block does not void
(`pubkeys.HasKeySurvivingBreakAt`); until then the vote is refused, never
the chain halted. A key vouched for by a young spare-vouched key carries
slot 2 too, so it counts only a week after its own registration. The
producer check runs in `CheckBaseBlock` as a precheck and again in
`VerifyEncryptionVotes`, against the registry after the parent's
registrations and breaks. Oracle data must be exactly
the values of the embedded proofs. Producers embed only proofs whose signer
operates its delegated account at the block's height
(`blocks.AuthorizedOracleProofs`, `operatorOfBlockAt`): an operator change
taking effect would otherwise leave a stale proof in every candidate and
halt the chain. A price that cannot be established (proofs
carry at most 2/3 of the stake) is the parent's carried forward, never 0. Contracts executing in a block read, through the 0x100
precompile, the price its PARENT established (`Block.withContractPrice`, set by
`EvaluateSmartContracts(bl, lastBlock)`; F-CONS-02): the producer decides
whether its own block updates the price and orders its transactions. RPC views
on a stored block see that block's own price. Nodes currently submit a fixed QWD/USD price of 0.1 USD per QWD (`oracles.FixedQWDUSDPrice` = 10000000, the default of `oracles.StartPriceFeed`; `FetchBTCUSD` is the old test-network market feed). The price is the STAKE-weighted median of the embedded
submissions (`oracles.stakeWeightedMedian`, audit 2026-11-12 F-CONS-02; at an
exact half split, the midpoint of the two prices) - each delegated account no
longer counts once, which let a few minimum-stake accounts set the price.

RAND is a RANDAO accumulator (`blocks/randao.go`, S4-06), not the validators'
proposals: each block carries its producer's `RandReveal` (the seed behind the
commitment its delegated account's previous block made, required while that is younger than
`RandaoCommitExpiry`), a new `RandCommit`, and `RandMix` = hash of the parent's
mix, the height and the reveal; `RandOracle` derives from `RandMix`. The live
commitment is the DELEGATED ACCOUNT's staking state
(`StakingAccountsType.RandCommit/RandCommitHeight`, `account.GetRandCommit(n)`
/ `SetRandCommit` / `ClearRandCommit`, in the state root; stage 2C, GOV-03 -
it used to be the operator's staking entry's), so a block reveals what the
account's previous block committed; the promotion of a new operator clears
it (the new operator cannot open it), so the new operator's first block
reveals nothing. Seeds are derived, never stored: `wallet.RandaoSeed(height)`
= H(LB(domain) ‖ ChainTag ‖ LB(secret) ‖ height), the secret the BIP39 seed (or
the primary secret key) - per network and refused while the ChainTag is unset;
a producer that cannot derive one produces no block (logged once a minute,
`services.ErrRandaoSeedUnavailable`). `RandOracleData` must be empty
and the nonce's rand slot is zero and ignored.

A validator nonce has one shape (`transactionsDefinition.nonceShapeError`, in
`VerifyNonce`, so also for embedded oracle proofs and attestations): nonce number, gas, key and
policy fields zero, the rand slot zero, nothing after the two votes (and the
optional second signature), and nothing outside its signature - empty
`OutputLogs` and an all-zero `ContractAddress` (GENESIS-04, consensus from
genesis: the nonce topic clears both on receipt, but a nonce embedded in a
block is under its body hash; the producer filters, which re-verify stored
nonces, leave a padded one out). A node acts
on one nonce per validator and height (`nonceService.acceptNonceFrom`; its own
nonces, the once-a-second production trigger, are exempt; a nonce that counts
replaces one that does not, once - KEYS-04, see the second signature below) and only on nonces
sent within `MaxBlockForwardInTime` of its clock; another node's nonce whose
parent (`OptData[8:40]`) is not our tip is dropped, without penalty, before the
replay slots (own nonces exempt), and a rewind drops attestations above tip+1
and the replay records (`services.RegisterRewindHook` / `NotifyRewind`; AUD-M10); it assembles a candidate only
when it holds a winning second (`services.ProducerMayTry`). Transaction-topic
messages are cut to `MaxTxMessageBytes` (12 MB) by the sender
(`transactionServices.GenerateTransactionMsgs`) and the topic's frame cap is
`MaxMsgSizeTx` (16 MB + 64 KB), no longer the global 151 MB. Produced blocks travel on the nonce topic, whose cap `MaxMsgSizeNonce` counts the transaction hashes plus `MaxOracleProofBudgetBytes` (4 MB) for the embedded oracle proofs; producers keep the proofs within that budget (`blocks.FitOracleProofs`, in `AuthorizedOracleProofs`), and a block whose proofs exceed it is invalid (`oracleProofBudgetError`, first check of `AuthenticateOracleProofs`, so on the live and sync paths). Each proof is also at most `blocks.MaxOracleProofSize` (1 MiB) in both - no longer only in the block decoder (GENESIS-04); attestations keep the decoder's per-item cap, and their own budget (`MaxAttestationBudgetBytes`, 512 KiB, `attestationBudgetError`) is below it. A panic in an RPC
handler becomes an error reply (`serverrpc.safeDispatch`). Contract views for
wallets (RPC `GTBL`, `VIEW`) run through `blocks.GetViewFunctionReturnsRPC`
(audit 2026-12-05 WEB-05/EVM-01): `common.RPCViewGasLimit` (1M) gas, every
journalled change and the transient state reverted on every exit, and at most
`common.RPCViewConcurrency` (2) running or waiting for `StateMutex` - a further
one is answered `common.RPCViewBusyReply` at once, which clients show as "busy",
never as a zero balance. A `VIEW` whose run fails (reverted, out of gas) is answered with a reply starting `common.RPCViewErrorPrefix`, which the web UI and Qt show as an error - never success with empty output (AUD5-FINAL). The views block application makes on its own - a token-shaped deployment's `name()`, `symbol()`, `decimals()`, a DEX order's two `balanceOf()` - run through `blocks.implicitView` (stage 2D, EVM-02; `GetViewFunctionReturns` is gone): exactly `common.ImplicitViewGas` (50,000) each, reserved in the declared floor (see Gas below), everything journalled reverted and the transient state reset on every exit, in the block being applied (its number, time and PREVRANDAO, the parent's price; `blocks.GetBalance(coin, owner, bl)` reads no block from the database). A view that errs or runs out of gas is a skip: the token is not registered, the DEX order is skipped (fee paid) - never a block error. A `balanceOf` return is a balance only as a 32-byte word holding an int64 (`common.Int64FromSCWord`); an EMPTY return, like a short one, is a failed view (the order is skipped), never a balance of 0. Wallet displays of RPC `GTBL` (Qt, web UI, website) likewise accept only a 32-byte reply and otherwise show "token balance unavailable".
The website limits `/api/dex/info` to 30 a minute per account
(`DexViewRateLimit`). `/api/account` is limited to 60 a minute per account (`AccountViewRateLimit`), and the STAT and VALS replies the account views read are shared for one block interval (`keyactions.ReplyCache`; website, web UI, Qt VALS). The RPC server sets a
10-minute read deadline per Read, freeing idle slots; the client redials before
a call after 5 minutes idle and answers "Timeout" if that redial fails - a
`TRAN` is never resent (AUD-M8).

P2P frames are length-prefixed: `MessageInitialization || uint32 BE length ||
body` (`tcpip.encodeFrame` / `frameAssembler`), never delimiter-based.

### Dual Signature System

Transactions use two post-quantum signature schemes:
1. Primary: Falcon-512 (pub: 897B, sig: 752B)
2. Secondary: MAYO-5 (pub: 5554B, sig: 964B)

### Concurrency Patterns

- RWMutex protects account/state maps
- Package-level singletons: `account.Accounts`, `common.IsSyncing`
- Services run as background goroutines
- P2P messages routed via channels

### Network Ports

Open these TCP ports: 19023 (transactions), 18023 (nonce), 17023 (self-nonce), 16023 (sync)

Internal ports (localhost only): 19009 (wallet-node RPC), 8000 (Qt requirements)

### Genesis handshake

Sync peers exchange their genesis block hash in the `hi` message under the `GB`
tag, and a node refuses to sync with a peer whose hash differs — the peer is
dropped, its advertised peers are not dialled, and, most importantly, its height
claim is not recorded (an unrecorded claim cannot inflate `networkHeight()`
and keep the node syncing toward a height that does not exist, its stall
watchdog sending blind header requests and recycling sync links; the watchdog
no longer rewinds).

The genesis block's `StateRoot` holds `GenesisConfigDigest` - a hash of the
whole `genesis.json` minus its signature (consensus parameters, staking
allocation, genesis transactions) - so the genesis hash, and with it `GB`,
differs whenever two nodes' genesis configs differ in any byte.

`ChainID` (int16, 23) is checked one layer down in `message.BaseMessage`, but it
only says "some QWID chain": two networks started from different genesis configs
share it. `ChainID` cannot itself be widened to the genesis hash — most
importantly, it is part of the signed bytes of every transaction
(`transactionsDefinition/baseTransaction.go`), so changing its width invalidates
every existing signature. The ChainTag (below) is how signatures are bound to the
network instead. The EVM's CHAINID opcode answers the same number
(`blocks.evmChainConfig`, S6-06; it used to be the development id 1337). The EVM
runs the Merge instruction set and `params.Rules` reports every fork through
the Merge as active, matching it.

**A peer that sends no `GB` tag is rejected in the `hi` sync message.** The
genesis check does not run in other sync message types (`gh`, `sh`
at `services/syncService/onmessage.go`), so only the `hi` path is guarded. Nodes
running v0.1.2 or earlier will not sync via `hi` with upgraded ones, but might
exchange other sync messages if an upgraded node initiates them. Upgrade every
node in one pass; a gradual rollout partitions the network along version lines
while both halves look healthy from the inside.

The `GB` tag is unauthenticated and a genesis hash is public, so this guards
against accidents and misconfiguration (a testnet reset, the wrong
`genesis.json`) rather than a deliberate attacker, who can simply echo back
whatever hash we send. A rejection is logged at most once per peer address
per ten minutes (`shouldLogRejection` in `onmessage.go`), with a `WARNING:`
prefix — otherwise `hi`'s roughly-once-a-second broadcast, combined with the
peer reconnecting after every drop, would log the same rejection forever.

QWD sale: the `QwidSale` KYC voucher gate is NOT compliance-grade (no proof of control of the QWID address, no per-user cap) and must not be enabled until those exist.

### ChainTag (network binding, stage 2A)

Test vectors for an independent implementation: `docs/chain-tag-vectors.md`
(kept in step with the code by `genesis.TestChainTagVectorsDocumentMatchesCode`).
`ChainTag = H(LB("QWID-chain-v1") ‖ GenesisConfigDigest)` (`H` =
`common.CalcHashToByte`, BLAKE2b-256; `LB` = `common.BytesToLenAndBytes`, 4-byte
big-endian length prefix). The digest covers Go's re-marshal of the `Genesis`
struct with the signature blanked, not the file's bytes, so whitespace and key
order do not matter and a new `Genesis` field without `omitempty` would change
every network's tag (pinned by `genesis.TestChainTagOfPinnedConfig`). "Network"
therefore means "this exact genesis.json": a copied or edited config is another
network. This is how signatures are bound to the network, since `ChainID`
cannot be widened (below). Release checklist: a network restarted from an
UNCHANGED genesis.json, or a mainnet config equal to a public test config,
shares the tag, and old transactions replay on it - every network and every
restart must differ in the config (e.g. its `date` field).

**In the process.** Set once (`common.SetChainTag`: the same tag again is a no-op,
another one or the zero tag is refused); `common.ChainTag()` while unset is an
error - there is no default, no zero tag and no constant fallback anywhere. The
node sets it in `setInitParams` (before pools, RPC, sync and nonces); with a
stored block 0 the tag comes from its `StateRoot`, and **a genesis.json whose
digest differs from the stored block 0 stops the node**, naming both digests
(`startChainTag`: the oracle-distance check and `chainTagAtStart` on the stored
block 0) - the file alone decides only while the genesis block is
being created, so an edited file can never make the node sign for a network
that does not exist. Offline tools compute it with `genesis.ChainTagFromFile`
(no wallet, no database); the explorer, scanChain, checkSupply, registerPubKey,
resetWallet and generateNewWallet need none (the generator creates the key that
goes INTO genesis.json). Genesis refuses `oracles_height_distance` outside
1..`common.MaxOraclesHeightDistance` (64).

**What is signed.** `common.SigningMessage(kind, hash) = H(LB(kind) ‖ ChainTag ‖ hash)`;
the signature covers that message, never the bare hash. The role comes from the
caller, never from fields the sender chooses. `tx.Hash`, the header hash, merkle
roots and every DB key are unchanged.

| Signature | Kind | `hash` |
|---|---|---|
| transaction (`Transaction.SignTx` / `Verify`; `Sign` is gone) | `QWID-tx-v1` | `tx.Hash` |
| validator nonce, oracle proof, attestation (`SignNonce` / `VerifyNonce`) | `QWID-nonce-v1` | `tx.Hash` |
| block header (`BaseHeader.HeaderSigningMessage`, `Sign` / `Verify`) | `QWID-header-v1` | H(header bytes without the signature) |
| signed RPC request (`wallet.RPCSigningMessage`) | `QWID-rpc-v1` | H(LB(line) ‖ guard) |
| nonce second signature | own domain `QWID-NONCE-SIG2-v1` | `H(LB(domain) ‖ ChainTag ‖ hash)` |
| address opening (`common.AddressOpenMessage`) | own domain | carries the tag where it carried the chain id |

The intrinsic-failure check of `tx` gossip (`transactionServices.intrinsicVerifyFailure`)
verifies the tx-kind message; with the tag unset it is "not intrinsic" (our
state, nobody is charged). `SignRPCRequest` signs nothing without a tag and the
server refuses an unsigned request. A source scan (`common/sigguard_test.go`,
`TestNoBareHashSignOrVerify`) fails on any other bare transaction or header hash
passed to a `Sign`/`Verify`. Tests set the tag with `common.SetChainTagForTest`
(`ClearChainTagForTest` for the unset case) or once per package in `TestMain`
with `common.SetChainTag`.

**Genesis exemption.** Only genesis TRANSACTIONS sign the bare hash (their
signatures are inside the digest and cannot cover it): `SignGenesisLegacy`
(genesis preparation) and the legacy branch of `VerifyGenesis`
(`verifyGenesisLegacySignature`), called from `genesis/genesis.go` alone (the
scan above fails on any other caller). The genesis HEADER signs the tagged
message like every header - no rule keyed on `Height == 0`. After changing a
config its signatures must be made again: `go run ./cmd/genesisTool sign
-genesis <file>` with the genesis operator's wallet 0 signs every
genesis transaction and then the header (`genesis.SignConfig`, which then
verifies the result as the node will, `verifyAsNode`) and writes them into the
file; signatures are randomized and the transaction signatures are in the
digest, so each run gives a new ChainTag - sign once (docs/genesis-procedure.md; the digest blanks the header
`signature`, so it does not change the tag, while the transaction signatures
are part of it).

**CHTG and wallet-side processes.** `CHTG` is a no-wallet RPC (in
`ConnectionsWithoutVerification`) answering the 32 bytes, or an error text while
the node's tag is unset. Every process that signs or verifies QWID signatures
other than the node (Qt wallet, webui, website, sendingTransaction, recoverKey,
saleBot) takes its tag from its node through `clientrpc.EnsureChainTag`
(`rpc/client/chainTagGuard.go`, the only fetch path): at start and again after every
(re)connection (`connectDirect`, the RPC loop's redials). With no tag yet the
answer is adopted; a different answer mid-run is never followed - the process
keeps its tag, logs one `WARNING:` and refuses to sign until restarted
(`ErrNodeOnAnotherNetwork`). A node unreachable at start does not stop a UI:
every signing handler answers "network tag not known yet: node unreachable"
(webui/website `chainTagReady`, Qt `signTxForNode`) and the next attempt fetches
again. RPC requests are built with `clientrpc.SignRequest`; one carrying a chain
signature (a signed op, or `TRAN`) is not built without the tag, and
`Call`/the RPC loop answer that nil request with the reason
(`clientrpc.RequestNotSentPrefix`, `NotSent`: a definite non-send, so the
website's welcome claim is released at once), sending nothing. recoverKey alone
falls back to genesis.json (`-genesis`, default
`~/.qwid/genesis/config/genesis.json`) when no node answers, and prints the
source; such a tag is unconfirmed (`clientrpc.MarkChainTagUnconfirmed`): it
serves `prepare`, which sends nothing, while `bind` and `reveal` (`signAndSend`,
`EnsureChainTag` first) send only once the node answers the same tag - never to
an unreachable node or one of another network, since a reveal carries the
recovery secret in clear. The wallet-node RPC is loopback and unauthenticated: a wallet trusts its
node for the tag as it does for balances. saleBot pins the tag in its store
(`store.PinChainTag`, hex `ChainTag`) before the engine starts: another tag is
refused, a store without one is adopted only while it holds no purchase records
and no hot-account sent-history state ("refusing to start: store ... belongs
to the chain before the new genesis"); its QWID client (`qwid.RPCClient.request`, also the
PUBA read) uses an answer only when the guard passes before AND after the call,
so no state is decided from another network's DETS/STAT; a node that moves to
another network mid-run stops the bot (sendingTransaction exits likewise). The
website's welcome reconciliation (`lookupWelcomeTx`) guards its DETS/STAT reads
the same way.

**Derived secrets.** `wallet.RecoverySecret` = `H(LB("qwid-recovery-secret") ‖
ChainTag ‖ LB(seed) ‖ main ‖ uint32 n)` and `wallet.RandaoSeed` = `H(LB("QWID-RANDAO-seed-v1")
‖ ChainTag ‖ LB(secret) ‖ height)` are per network - a secret or seed revealed on
one is useless on another - and refused while the tag is unset. Only
`ErrNoRecoveryPhrase` lets an account open without a recovery commitment
(`Wallet.OpeningCommitments`); any other derivation error, the unset tag above
all, stops the opening - and so does a PUBA reply the web UI or Qt wallet
cannot parse ("node did not answer which keys are registered - try again"), which
used to open the account without commitments (an account opened without C stays without recovery). A producer that cannot derive a RANDAO seed produces no
block (`services.ErrRandaoSeedUnavailable`).

**Consensus rules that go with it** (valid from genesis, no activation height;
described where the block rules are): proof ancestry (every embedded oracle proof
must name the containing block's ancestor at `proof.Height - 1`,
`blocks.ProofAncestryRefusal`, GENESIS-03), and the nonce shape and per-proof
size rules (`nonceShapeError`, `oracleProofBudgetError`, GENESIS-04).

## Configuration

Runtime config in `~/.qwid/.env`:
```
DELEGATED_ACCOUNT=1          # Staking account (1-254, use 1 for genesis node)
REWARD_PERCENTAGE=200        # Operator reward (0-500, where 500=50%)
NODE_IP=<your_external_ip>
WHITELIST_IP=<optional_ip>   # IP to EXEMPT from banning/rate-limiting (never banned)
ALLOW_PRIVATE_PEERS=true     # Optional, default OFF (NP-H12). Peer addresses learned from other peers' `hi` messages are dialled only
                             # when global unicast (not loopback, private, CGNAT 100.64/10, link-local, multicast, reserved,
                             # documentation) and while at most 3*MaxPeersConnected discovery dials are in flight. Set true for
                             # LAN/devnet setups (e.g. the Docker 3-node harness). WHITELIST_IP addresses and the CLI peer
                             # arguments are always dialled; NODE_IP / NODE_IP_SELF_NONCE are operator dials, never scoped.
BLACKLIST_IP=<optional_ips>  # Comma-separated IPs to PERMANENTLY ban (no inbound/outbound/discovery connections; overrides whitelist)
HEIGHT_OF_NETWORK=<current_height>  # Sync target while the local chain is BELOW it: this value
                                    # overrides the height derived from peers. Once the local
                                    # height reaches it, the live peer view takes over
                                    # (common.GetSyncTarget / IsBehindNetwork), so a stale value
                                    # cannot pin the target below the real network height. Set it
                                    # at or above the true network height - a value that is too
                                    # low lets the node declare itself synced early and fork.
                                    # Peer height claims up to this value also count as
                                    # operator-confirmed: they skip the multi-peer consensus
                                    # throttle in shouldSyncToHeight, so a node with a single
                                    # peer syncs toward it at full speed (blocks are still
                                    # fully verified).
                                    # Production gate (audit 2026-12-05 NETWORK-01):
                                    # common.IsBehindNetwork - which stops nonces and block
                                    # production - is true only below this value, while
                                    # headers the node VERIFIED above its tip are live, or
                                    # during the catch-up grace. Verified: an `sh` batch whose
                                    # headers link to our block and pass linkedHeader
                                    # (signature, lottery, eligible producer;
                                    # syncService.verifiedAheadTop -> common.SetVerifiedAhead;
                                    # the `sh` handler then sets IsSyncing, only if the
                                    # record is live after the call). The record lapses
                                    # common.VerifiedAheadTTL (90 s) after it was set or last
                                    # renewed by progress: a block of the batch applied
                                    # (RenewVerifiedAhead), or a bx body stored whose hash
                                    # those VERIFIED headers list (RenewVerifiedAheadForBody;
                                    # bodies a merely signed header listed renew nothing).
                                    # Body arrivals alone keep it at most
                                    # common.VerifiedBodyFetchLimit (5 min) after it was armed
                                    # or its last block applied. It is not
                                    # re-armed by headers no higher than it while our height
                                    # stands still. Applying a batch up to the record's top
                                    # opens the catch-up grace (common.CatchUpGrace, 20 s, once
                                    # per record that made the node behind): still behind until
                                    # the serving peer answers our next header request with
                                    # nothing above our height, a new verified batch re-arms the
                                    # record, or the grace expires; other peers' `hi`/`sh` do
                                    # not end it. The sync loop clears IsSyncing set this way
                                    # once record and grace lapse (releaseLapsedSyncMode). Peer
                                    # height claims (`hi`) only make the node ask for headers;
                                    # they neither set nor keep IsSyncing and never stop
                                    # production - so a node on a minority fork keeps producing
                                    # until the fork path moves it.
COMPRESS_BX=true             # Optional, default OFF. Enables flate compression of large bx sync answers (sent as
                             # bz messages) on the SERVING node; receivers always understand bz. ~25% fewer wire
                             # bytes for a few ms CPU per answer.
MIN_PEERS_FOR_LARGE_SYNC=3   # Optional, integer >= 1, default 3. How many live peers must confirm a large height
                             # claim before syncing straight to it (claims within HEIGHT_OF_NETWORK skip the check).
                             # The effective quorum is capped at the number of actually connected sync peers, so a
                             # two-node network syncs at full speed with the default; set 1 to always trust a single
                             # peer's claim (blocks are fully verified regardless — this only rate-limits sync).
RPC_BIND_ADDRESS=<host>      # Optional. wallet<->node RPC bind host; default 127.0.0.1 (loopback only, NP-C4). Override only if wallet/UI runs on a different host — exposes unauthenticated RPC (e.g. TRAN).
NODE_IP_SELF_NONCE=<ip>      # IP the node uses to connect to ITSELF on the self-nonce topic (port 17023).
                             # UNSET DOES NOT MEAN LOOPBACK: it falls back to NODE_IP, i.e. the node dials its
                             # own EXTERNAL address (tcpip/recieverTcpService.go:90). That only works where the
                             # router supports hairpin NAT. Behind CGNAT — mobile internet in particular — the
                             # connection can never be made and the node never receives its own nonce. Set it to
                             # 127.0.0.1 on any host that cannot reach its own public address.
```

Service/web env vars (read by `cmd/website` / `cmd/explorer` handlers, not from `.env`):
```
BIND_ADDRESS=127.0.0.1               # HTTP listener bind host; default all interfaces. Set loopback behind a TLS reverse proxy (WH-M6/M12).
TRUST_PROXY=true                     # Trust X-Forwarded-For only when behind a trusted proxy (else clients spoof IPs past rate limits).
CORS_ALLOWED_ORIGINS=<origins>       # Comma-separated allowlist; only these origins are reflected. Default: none.
COOKIE_INSECURE=true                 # Local HTTP dev only; unset in prod so the session cookie is Secure.
SMTP_USER / SMTP_PASS                # SES SMTP credentials (IAM, not an email address). Without them the contact form returns 503.
SMTP_HOST=<ses-endpoint>             # Default email-smtp.us-east-1.amazonaws.com (N. Virginia, matches the domain MX). Region-specific — SES SMTP credentials are not portable between regions.
SMTP_PORT=587                        # Default 587 (STARTTLS).
CONTACT_TO=support@qwid.org          # Where the contact form delivers.
CONTACT_FROM=support@qwid.org        # Envelope + From: sender. MUST be an identity verified in SES, or SES rejects the message. Never SMTP_USER — the visitor's address goes in Reply-To.
WEBSITE_PUBLIC_URL=https://<host>    # cmd/website: base URL of the email-confirmation link. Required to send confirmation mails (never taken from the Host header). Without it no welcome QWD is paid.
MAIL_FROM=support@qwid.org           # cmd/website: sender of confirmation mails; defaults to CONTACT_FROM. Same SES rules. cmd/website also uses SMTP_USER/SMTP_PASS/SMTP_HOST/SMTP_PORT.
SALE_CONTRACT / SALE_CHAIN_ID / SALE_USDC  # cmd/website "Buy QWD" (SALE-8): QwidSale address, its Ethereum chain id, the USDC token. Any unset -> /api/sale/config answers 503.
SALE_VOUCHER_KEY_FILE=<path>         # cmd/website: hex secp256k1 key of the contract's voucherSigner; set = KYC gate on (vouchers only for users with "kyc_approved": true in users.json, edited by hand with the website stopped). It authorises purchases only, moves no funds.
```

Website registration (`cmd/website`) takes an email address and a password: the normalized address (`normalizeEmail`: a-z 0-9 . _ + - @ only) IS the account name, registry key and wallet directory (`users/<address>`); login is by address, case-insensitive (`loginKey`), and accounts from before email registration still log in with their username. One account per mailbox (`emailKey` folds +tags and Gmail dots). It mails a confirmation link (`GET /api/verify-email`, valid 24 h, stored as a SHA-256 in `email_verifications.json`). Confirming pays the welcome QWD (`welcomeAmountQWD`, 15) once per account, within the hourly cap and the persisted lifetime budget (`faucet.go`). A logged-in user can ask for a new link, or retry a payment the hourly cap deferred, with `POST /api/email/resend`. A link confirms only the account generation it was issued for (`MarkEmailVerifiedIfGen`: `CreatedAt` checked under the registry lock). An unverified signup older than the link's validity is released when its address registers again: renamed to `<name>#<unix>`, keeping its credentials; login by address tries the newest 3 released entries, older ones log in by exact id (operator support; the id is logged at release) (AUD-M5). A password change records the new hash as `PendingPasswordHash` before re-encrypting the wallet; until it settles, login accepts either password and the one that opens the wallet commits or abandons the rotation (AUD-M3). The welcome claim stores the payment's transaction hash and height (`ClaimWelcome`), reconciled through `DETS`: a claim is released for a retry only once the transaction is absent after `MaxTransactionAgeBlocks + common.ExpiryMarginBlocks` (10, shared with the saleBot's expiry rule) (AUD-M2). `users.json`, `email_verifications.json` and the faucet budget are written atomically (`writeFileAtomic`). A website account opens itself on the chain (spare rule): every transaction handler first calls `requireOpenAccount` (`cmd/website/handlers/account_open.go`), which, while the identity has no spare cover, sends the opening registration built by `keyactions.AccountOpening` (below; website wallets have no phrase, so it never carries a recovery commitment) - and asks the user to repeat after ~20 s. Front ends (stage 2B, `keyactions`): a public key travels only in a key registration, and "Include public key" is gone from every send, stake and escrow form (website, web UI, Qt). One action, "Register key" (website and web UI `POST /api/register-key`, Qt Send tab), sends what `keyactions.RegisterKey` plans from the node's PUBA answer: the opening of an unopened account (`keyactions.AccountOpening`: the identity key of a LIVE slot - the second when the primary is paused -, the partner id, the recovery commitment only with a phrase, an unpaused signing slot and an account without escrow/multisig policy (`keyactions.PolicyAccount` from the node's account record; the node refuses C in such an opening)); for a key the chain lacks, ALWAYS the committed spare's own pure registration when the key is the committed spare in force (never voidable), otherwise a vouched registration (to `common.KeyRegisterAddress` with the proof of possession); the web UI's `/api/registration-recipient` previews it with its real recipient. An opened account of a phrase wallet without a recovery commitment (policy-account or paused-key opening) gets "Set recovery commitment" (web UI `POST /api/set-recovery-commitment`, Qt Send tab; `keyactions.SetRecoveryCommitment`: a commitment change keeping the spare). The web UI sends one opening per identity per minute (`openingInFlight`, as the website). The RPC `CHCK` is retired (it looked keys up under the primary key's id); front ends ask `PUBA`. A commitment change encloses a key already registered to the sender, and its hold fee follows the node's ACCT/PUBA answers (`transactionsDefinition.ApplyHoldFeeFromAccountAndKeys`). Website start-up recomputes every `users.json` address from the public keys of its wallet file (`wallet.IdentityAddressOfWalletFile`, no password, wallet files untouched) before anything is paid; an account whose file holds one key keeps its old address, is marked `keys_incomplete`, gets no welcome QWD and no sale, can log in to see its account but not send, and is completed (`CompleteIdentityKeys`, random key) only on a login carrying the user's consent (`completeWallet`). A legacy file stored under other schemes than the node's (`WalletFileIdentity.AddressMayChangeUnder`; its first load takes the identity of its keys of the chain's schemes, which only the password unlocks) is marked `keys_incomplete` too and keeps its stored address, paid and sold nothing, until a login sets the address (stage 2C I-3). Front ends show `AddressMigration().Notice()` once at login/load (the website without the server path).

Security defaults from the remediation: the wallet<->node RPC binds loopback-only (port 19009, keep firewalled); password minimum is 8 chars on password-change, website-registration and CLI wallet-generator flows. Gas: the EVM runs on exactly the declared gas; `MinGasUsage()` is the validation floor (DEX ops include `DexTokenCallGas`) plus `Transaction.ImplicitViewReserve()` (stage 2D, EVM-02): `common.DexViewsPerOrder` x `ImplicitViewGas` = 100,000 for a DEX order, `common.TokenViewsPerDeploy` x `ImplicitViewGas` = 150,000 for a deployment (empty recipient) of token-shaped OptData (`transactionsDefinition.TokenShaped`: all five `common.Selector*` anywhere in OptData), else 0 - so a DEX order with 16 bytes of OptData has the floor 341,600 (was 241,600; ~439 orders fit `MaxGasUsagePerBlock`, not ~620), and `Verify`, the block check, pool admission and the producer see the reserve without running the EVM. `GasUsageEstimate()` is what wallets declare: reserve + 10 x (floor - reserve) for contract calls/deploys (the headroom multiplies the EVM part only), capped at `MaxGasUsage`; a DEX order declares its floor. A deployment's constructor runs on the declared gas less the reserve (`blocks.deployGasBudget`, saturating at 0), so it and its views never exceed the declaration. The web UI session idles out after 30 min (`POST /api/logout` ends it); the unlocked wallet is bound to its session and wiped on logout, idle expiry or replacement by another session (AUD-H4 / WH-M9). Browser-entered amounts (web UI and website) go through `common.CoinToBaseUnitsChecked` (AUD-M6); DEX TOKEN amounts (trade amount, liquidity token amount, displayed token pool and balance) use the token's own decimals from the node's `LTKN` list (`transactionsDefinition.TokenDecimalsFromLTKN`, `common.ToBaseUnitsChecked`, exact via the float's shortest decimal form), as the Qt wallet does - a token the node does not list is refused, never scaled by a guess; DEX coin limits and QWD amounts stay in 8 decimals. An unnamed RPC `CNCL` (a bare hash) verifies only with the active wallet's keys, like `MINE` (AUD-M7). Signed RPC requests carry a replay guard (time + nonce, `common.NewRPCGuard`) between the request and the signature, which signs `wallet.RPCSigningMessage` (bound to the ChainTag); the node accepts each guard once, within 60 s of its clock — build requests only through `wallet.SignRPCRequest`. The node refuses (RPC `TRAN`, `checkOperatorIntent`) a local stake flagged "Intend to be an Operator" into any delegated account other than its own `DELEGATED_ACCOUNT` - the largest own operational stake is recorded as the account's next operator and takes it over `common.OperatorChangeDelayBlocks` (8640 blocks, ~1 day) later (at once only in an account with no operator and no other staker's stake as of the parent, see "Operator of a delegated account" above), so such a stake takes the account from the node producing for it; a local guard, not consensus. DEX arithmetic is in whole base units, never floats (`blocks/dexMath.go`, audit 2026-11-12): a buy of d tokens pays `ceil(coinPool*d/(tokenPool-d))`, a sell receives `floor(coinPool*d/(tokenPool+d))`, so `coinPool*tokenPool` never decreases; an order the pool cannot price (empty side, whole-pool buy, result beyond int64) is skipped. `DexAccount.TokenPrice` is coin base units per ONE WHOLE token (price x 10^8, saturating; it used to be price x 10^(8+token decimals)) and is informational - trades are computed from the pools. Contract return words are read in full (`common.Int64FromSCWord`); a token balance beyond int64 fails the order, and a token declaring more than `blocks.MaxTokenDecimals` (18) decimals is not registered for the DEX. Registration (stage 2D, consensus): after a successful top-level deployment of token-shaped OptData, `name()` and `symbol()` must pass the ABI string rule (`common.TokenTextFromABI`: at least 64 bytes, first word 0x20 in full, second word's top 24 bytes zero and its low 8 a length 1..`common.MaxTokenTextBytes` (64), the text present; the text is `ret[64:64+L]` byte-exact, trailing bytes ignored - EVM-06: the old decoder read the offset word as the length, so every name was 32 bytes) and `decimals()` must return at least 32 bytes whose first word is 0..18; otherwise - a view that errs or exceeds its cap included - the contract is deployed and NOT registered (a failed `decimals()` used to register with 0). No later registration exists. A registered token's name and symbol persist byte-exact (AUD5-EVM-04): the EVM store keeps them as raw bytes in the token's record (`ER`, with the decimals and `reg_height`, the height of the block that registered it); `stateDB.TokenInfo`'s JSON (RPC `LTKN`) carries them as base64 under `name_b64`/`symbols_b64` beside the `name`/`symbols` strings, and `reg_height`; the node serves `LTKN` from a cached reply rebuilt only when `stateDB.TokenListGeneration` moved (a persist point, a rewind, a discard, a token registered - also in the open overlay of a sync batch), holding `StateMutex` only while rebuilding (Task 5 review M5: one record read per token under the exclusive lock per call). `LTKN` reads the open overlay, so it may list a token registered by a block still being applied or not yet persisted; the token disappears from the list if that block fails (the discard moves the generation), and the decimals of a listed token are never wrong. `cmd/scanChain` reads the tip registry once: a DEX order at h ran against a registered token iff `reg_height <= h-1`, or `reg_height == h` and the token's deployment (its stored body's `ContractAddress`) comes earlier in the same block. A DEX order naming a contract that is not a registered token (a token record in the EVM store, `State.TokenOf`) is refused at pool admission and dropped by `FilterUnbuildableTransactions` (`blocks.DexOrderRefusal`); in a block it is skipped (fee paid) before any call into the contract - the registration check precedes the first balance view (audit 2026-12-05 EVM-05). Views and the DEX token call warm their caller, callee and the precompiles (`PrepareAccessList`), as `EvaluateSC` does; an SSTORE by an address missing from the access list costs a cold access instead of panicking, and a panic during `CheckBlockAndTransferFunds` is its error (logged with the stack), so the callers' reset to the parent runs and a sync batch stores nothing after it. DEX buy/sell orders may carry a signed coin limit (`transactionsDefinition.DexOrderOptData`, OptData 16 bytes); an order whose limit the trade would break is skipped (fee paid), not a block error. Check/apply parity (audit 2026-11-12 full, F-TX-03/04): a transaction that passes `CheckBlockTransfers` must not fail in `ProcessTransaction` - a failure there invalidates a block every node already received, at no cost to the sender. So: a negative `Amount` is valid only as an unstake (delegated account 1..255) or a reward withdrawal (256..511); `Amount`, `LockedAmount` and `ReleasePerBlock` lie within +-`MaxTotalSupply` (`transactionsDefinition.AmountOutOfRange`, in `Verify`, a validity rule from genesis; audit 2026-12-05 COORD-06 - unbounded, fee+amount wrapped and a stake of MaxInt64 after a spend of the whole balance minted ~2^63), and the block check and pool admission sum fee+amount with `common.AddInt64Checked`; the owner's stake/unstake rules live in one place, `account.StakeChangeRefusal` (pacing, locks, non-zero amount), used by the block check and by `Stake`/`Unstake`, and a second own staking operation of one sender on one delegated account in a block is refused by the check and held back by the producer filter (`blocks.ownStakeOp`; one on each of two delegated accounts applies); the check judges each staking transaction on an in-block copy keyed by (staker, delegated account) - the recipient's entry for a lock paid into someone else's stake, earlier locks into the entry counting - with the balance left after an unstake judged once on it, and fee+amount against the sender's running in-block balance (`CheckStakingTransaction`, stage 2C), so a release pays its fee out of what it releases; a pooled release (negative amount) is no credit in a sender's pending spend (`transactionsPool.TxSpend`: fee+amount, never below 0); reward withdrawals of one staker and delegated account are judged cumulatively against the parent's rewards (`blocks.rewardWithdrawals`), and a second cancellation of one escrow transfer in a block is refused - the producer filter (`FilterUnbuildableTransactions`) holds both back (audit 2026-12-05 STATE-02/03); a multisig approval of nothing / of an expired main transaction, a multisig settlement the account can no longer pay, and an escrow/multisig policy change that cannot apply (a policy in force) are NOT block errors - the transaction stays, its fee paid, without effect; a DEX order must leave the sender's other spend of the block covered (`blockReservedSpend`) or it is skipped. When adding a rule to `ProcessTransaction`, add it to the check too or make its failure non-fatal. Where the check judges each transaction against the parent and application does not (audit 2026-12-05 STATE-01/COORD-01), the producer filter leaves it out: an address reveal whose account has been opened since (`transactionsDefinition.AddressOpeningRefusal`) is evicted, and one whose sender also sends a commitment registration in the candidate waits for a later block; the block check still accepts the pair, which applies when the reveal comes first. A transaction that fails the application of the node's OWN block (`blocks.ownBlock`: its delegated account and active wallet) is blocked outright (`RemoveBlockBreakingTransactionByHash`), one failing another producer's block only ban-counted. Account policies mature (stage 2C, spec section 4): a policy transaction (to the sender itself, escrow delay or multisig signers; `transactionsDefinition.policyRefusal` - never on a lock, stake, reward, DEX, recovery, key-registration or approval, values per `account.PolicyShapeRefusal`: escrow or multisig, delay within `MaxTransactionDelay`, threshold of distinct signers) records the policy PENDING (`Account.PendingTransactionDelay`/`PendingMultiSignNumber`/`PendingMultiSignAddresses`/`PolicyPendingHeight`, append-only marshal, in the state root, also in the ACCT/DETS replies); `account.PromoteDuePolicies` moves it into force at the end of block `PolicyPendingHeight + RecoveryCommitMaturityBlocks - 1` (`blocks.applyPolicyMaintenance`, first step of `endOfBlockMaintenance`), so until then the account is a plain account (transfers not held, no hold fee, may lock). A newer policy replaces the pending one and restarts the week (last in block order wins); a self transfer of 0 with OptData exactly `common.PolicyCancelMarker` and nothing else (`transactionsDefinition.IsPolicyCancel`, an ordinary transaction - spare rule, no EVM) clears it, with nothing pending it only pays its fee, and from an account with a policy in force it is a held self transfer of nothing. A policy in force is never changed (`CanBeModifiedAccount`; the producer filter drops such a pooled policy, `blocks.PolicyChangeRefusal`). A block that marks a scheme as broken promotes NO policy and voids every pending one, also one whose last waiting block is the break block - the boundary of recovery commitments and pending operator changes; a policy survives a break only if it took force at the end of an earlier block (`account.VoidPendingPolicies`; account state, so a rewind restores it from the snapshot). A transfer pooled while the policy was pending owes the hold fee once it is in force: refused at admission, dropped by the filter. The index of accounts with a pending policy is node-local, rebuilt whenever the account map is replaced (`account/policy.go`). A genesis transaction's policy fields apply to its RECIPIENT, in force from height 0 (`genesis.validateGenesisPolicies`: one per recipient, not the operator, no lock). The saleBot refuses a hot account whose escrow is still pending, naming the block it takes force at. An escrow or multisig account creates no locked stake at all, not even in its own staking account (`blocks.LockRefusal`, in the block check, block application and pool admission; F-TX-01): a lock into another account moved its coins at once, past the delay and the approvals, and a lock in its own stake released at one base unit a block froze them for good. Plain stake/unstake stay allowed. Locks (stage 2C, a validity rule from genesis): `LockedAmount > 0` needs `ReleasePerBlock >= ceil(LockedAmount / common.MaxLockBlocks)` (15 768 000 blocks, ~5 years) and `<= LockedAmount`; 0/0 is no lock and a release without a lock is refused - one rule, `account.LockScheduleRefusal` (`transactionsDefinition.LockScheduleRefusal`), in `Verify`, the block check, the apply pass (`account.stake`), the producer filter and genesis load (`genesis.validateGenesisLocks`, naming the entry and the minimum release rate). The remaining locked amount saturates at 0 once the age reaches `ceil(LockedAmount / ReleasePerBlock)` (`StakingAccount.LockedRemainder`; every reader - `GetLockedAmount`, the unstake check - goes through it; `LockedAmount - age*release` wrapped for a large fast lock). Each lock records, parallel to `LockedAmount`, its payer `LockSender` and slot mask `LockSlots` (marshal: an appended section; state root: with the lock): the signature's slot together with its signing key's inherited mask as of the parent (`blocks.signerSlots`, shared with `keyRegistrationSlots`; block application passes the parent through `ProcessBlockTransfers(block, lastBlock, ...)`; `ProcessTransaction` without a parent records both slots). Genesis locks (allocations and genesis transactions) belong to the staker itself, mask 0. `StakingAccount.OwnStake(height)` is the staked balance less the unreleased locks other addresses paid in. A block that marks a slot as broken voids every lock whose mask has that slot and that was made less than `RecoveryCommitMaturityBlocks` before it (the key window, `pubkeys.voidedBy`; `account.VoidLocks`, in `applyRecoveryMaintenance`'s break branch, before the operator step): a third-party lock's still-locked remainder leaves the staker's stake and is credited to the sender's balance (created if absent; what the lock already released stays), an own lock is unlocked in place; the returned part is taken out of the lock's own deposit in the staking details (`account.returnDeposit`; no negative entry), so the account's matured stake is as if it had never been deposited - an outsider's lock just before a break cannot unmature the account; otherwise as an unstake (`StakeChangedAt`, emptied entry not operational; the staker's `LastStakeHeight` untouched) and marked for the operator recording; never fails the block. A genuine third-party lock (a vesting grant) made within a week before a break also returns its unreleased part to the grantor. `account.Stake` takes no lock: locks go through `StakeLocked`/`StakeLockedFor` with their mask. Token templates (`smartContracts/contract.sol`, website, webui) require `amount > 0` in `transfer` and `mint` - balances are `int64` and a negative transfer took the receiver's tokens (F-SC-01); tokens deployed from the old template stay vulnerable. Sync body requests (stage 2C task 9, node-local): the `sh` handler fetches bodies for the header right above our tip (h+1) on `authenticBatchHeader` alone (signature, link, merkle list - the stall fallback: our staking snapshot may be unable to judge its producer, and without its bodies we could never advance; as blocks apply the next header becomes h+1), and for headers above it only within the `linkedHeader` run from h+1 (`verifiedAheadTop`: lottery, timestamp, difficulty, producer eligible in our snapshot); a header outside both whose bodies are missing ends the first pass. A header whose list breaks CheckBaseBlock's rule (`blocks.ValidateBlockTxHashes`: at most `MaxTransactionsPerBlock` hashes, none twice) is never requested, cuts the batch and charges its peer once (`penalizeBatchSource`); `authenticBatchHeader` applies the rule too, so `linkedHeader` runs stop there. A `bx` body is stored only for a hash this node expects (audit 2026-12-04 H5; any peer may answer, escalation included); unsolicited bodies are dropped and counted. Expectations come in two kinds. The verified run's hashes (and those of a block that passed `CheckBaseBlock`): `syncService.dueMissingTxRequests` registers them with `transactionServices.ExpectTxBodies`; this set and the `missingTx` bookkeeping each hold at most `common.MaxBatchBodies()` = (`NumberOfHashesInBucket`+1) x `MaxTransactionsPerBlock` = 21 x 5000 hashes, one batch of full blocks - when full a new hash is refused and not asked for this round (the missing set first drops entries whose RUN expectation was consumed or lapsed - judged on the run set alone, `RunBodyExpected`, never on fallback slots), nothing in flight is evicted; an applied block's entries are dropped at once (`dropMissingTxFor`). The fallback header's hashes go to the FALLBACK SLOT of the sender's source IP (`ExpectFallbackBodies`, its bookkeeping `fallbackMissing`): one per IP with a sync connection - all node ids and connections behind one IP share it, `WHITELIST_IP` included (a limit, not a penalty) - one header (<= 5000 hashes) at a time; the source's next fallback header replaces it and ends the sweep window of the old header's bodies that were stored for this slot and claimed by nothing since (a run header renewing them, `RenewRunBodies`, or a live `st` request takes them over); the slot of a source no longer connected, or not renewed for 10 min, is dropped alike. So fallback headers - which any registered key can sign - never refuse or evict the run's hashes. A fallback header whose bodies are all present is not cut when no slot can be registered for it; one with missing bodies is. A slot takes a DIFFERENT header at most once per 15 s while our tip - height AND hash - is unchanged (`fallbackReplaceInterval`, fix round 3): a new tip of ours lets the next h+1 in at once (one-block-at-a-time catch-up is never delayed), the same header re-sent is a renewal, a source with no record takes its first header, and a different header arriving earlier is ignored - not registered, its bodies not requested, no penalty, the slot's expectations stay. That record (header, tip, since) is the source IP's and outlives its slot, so a reconnect does not reset it (fix round 4); records leave 15 s after their header was taken unless the IP still holds a slot, and at most `maxFallbackClocks()` (4 x (`MaxInboundConnectionsPerTopic` + `MaxPeersConnected`), read when used: 280 with 64 + 6) stand - a further source IP gets no slot until one expires, unless the operator chose it (`tcpip.IsOperatorChosenSource`: a `WHITELIST_IP` address, a CLI peer argument, or a peer the node holds an outbound sync connection to), whose records stand beside the cap; a refusal for the cap is logged as such. Global bound: every header a slot takes needs a record, a record takes a different header at most once per 15 s, so between two sweeps at most (2 + `PeriodicSweepInterval` / 15 s) x `MaxTransactionsPerBlock` x (`maxFallbackClocks()` + E) fallback bodies are stored - the standing header and the 1 + 60 s / 15 s taken per record, E = the source IPs we held an outbound sync connection to within a record's lifetime (15 s) + `WHITELIST_IP` addresses + CLI peers - 6 x 5000 x 280 = 8,400,000 with E = 0, whatever the churn of source IPs; a body's hard lifetime (`MaxSolicitedBodyLifetime`) counts from its first store. A fallback header's request record (`fallbackMissing`) throttles header requests to its own peer only, never the verified run's (`outstandingMissingTxCount` counts the run alone), and lives only while its slot stands and serves its header: replaced, refused, dropped or its block applied, it goes. Every tip move comes with a sweep (after the block, or at the end of its batch), so between two sweeps the tip stands still and a source's slot takes at most 1 + 60 s / 15 s = 5 headers: per source IP what signed-only headers make a node store is at most 6 x 5000 = 30,000 bodies (the live header and the 5 taken), the replaced ones gone at the next sweep (at most a minute apart); in bytes, at most the IP's bandwidth over that minute. A sync round with nothing missing clears only the bookkeeping of the hashes it lists and its peer's fallback request (`clearMissingTxFor`). A requested body that fails `Verify` on the CURRENT state (its sender's key or spare commitment is registered by an earlier block of the batch) is stored all the same, whatever `IsSyncing` says - block application verifies it as of its parent, and nothing enters the pool (AUD5-FINAL; keyed on `IsSyncing`, a lapsed verified-ahead record stalled the batch until restart). EVERY stored `bx` body - verified, failed, or not verifiable here (sender's key unknown) - is released to the D0 sweep with a window of `common.SolicitedBodyWindow` (10 min, `KeepSolicitedBody`), renewed while a header this node expects bodies for (the run, or the sender's fallback slot) lists it (`RenewSolicitedBodies`, existing entries only), but never past `common.MaxSolicitedBodyLifetime` (30 min) after it was first STORED - then the sweep deletes it and forgets it, and a later need fetches it again. Inclusion (`TT`/`IX`; block application drops its record, `ForgetSolicitedBodies`) or a pool holding it keeps it. Besides the after-block sweeps, the sync loop sweeps at most once a minute (`transactionsPool.PeriodicSweep`, `PeriodicSweepInterval`: under `common.BlockMutex` taken without waiting, never while a block batch is open), so bodies leave on a node where no block applies. At start-up, after the escrow and multisig pools are reloaded and before any service starts, `transactionsPool.SweepOrphanBodies` deletes every D0 body that is not in `TT`, not marked `IX`, and in no pool (the release/solicited sets are in memory and lost on restart); it walks D0 in pages of 1000 keys (`database.KeysAfter`), only deletes, logs one count line, and is not run by read-only tools (`cmd/scanChain`, `cmd/checkSupply`). The main pool is not persisted, so after a restart this sweep also deletes the bodies of the pending transactions the node held before, and `DETS` no longer finds them (accepted). A rewind removes `IX` marks but never `TT`, so the kept fork suffix's bodies survive it. Live recovery has its own set (AUD-FINAL I2, capped alike; `SendGT` asks only for the hashes it took): `SendGT(..., "st")` registers the hashes a live block lacks; the answer comes back as `tx` under `TT` only (the `st` handler always answers under `TT`), and a `tx` item with an expected hash goes through `admitSolicited` - verified as `admitToPool` verifies, admitted if the pool takes it, otherwise stored in D0 past the full-pool guard; the sweep keeps such a body for the 10-minute expectation window (`KeepSolicitedBody`). Unsolicited `tx` gossip is unaffected. `st` serves pooled (D0) and confirmed (`TT`) bodies only, never BadTransactionDB (stage 2C task 9); `bt` serves BadTransactionDB only when the body verifies (`loadForBt`). `st` and `bt` answers are bounded (audit 2026-12-05 NETWORK-02, `answerBudget`): each requested hash is loaded at most once, bodies are loaded one at a time and the answer stops at `MaxTxMessageBytes` per request (a first body larger than that still goes alone); `st` also skips when the send channel is congested, as `bt` does; the requester asks again for what is still missing (bt: the sync loop's missing-tx retry; st: a later sighting of the block, or sync). `OutputLogs` and a `ContractAddress` outside the hash (every transaction but a DEX order, whose token address is signed) are execution outputs: `Transaction.ClearUnsignedFields` empties them wherever a transaction enters from outside before execution - `admitToPool`/`admitSolicited` (tx gossip, st answers, RPC `TRAN`), `bx`/`bz` bodies, received nonces (`nonceService.firstNonce`, kept as oracle proofs/attestations) - so no peer can store or relay unsigned padding; block execution writes them afresh. Pool admission verifies (audit 2026-12-04 M1): `transactionServices.admitToPool` runs `Verify` with the schemes in force before any pool, pending-spend or `D0` change; `tx` gossip and RPC `TRAN` decode with `message.DecodeTransactionTopic` (unverified, transaction topic `TT` only) - a gossip frame with any other field is dropped and its sender penalised (`ReduceAndCheckIfBanIP`), a `TRAN` carrying one is refused. `GetNonceTransactionsFromBytes`, which returns `NN`/`SS` items unverified, is for the nonce service alone (it applies `VerifyNonce`). D0 holds a pooled transaction's body until block application moves it to TT; an entry that leaves the main pool unincluded (eviction, age-out, held/deployment/cancellation/stale-address-reveal drop in `FilterUnbuildableTransactions`, RPC `CNCL`, `Clear` on a scheme change) goes through `DropTransactionByHash` or the pool's own eviction, which RELEASES its hash, and `PoolsTx.SweepReleasedBodies` deletes the D0 record at the end of `CheckBlockAndTransferFunds` (`transactionsPool.SweepAfterBlock`, under `common.BlockMutex`; a sync batch or kept-suffix re-application opens `BeginBlockBatch` and sweeps once at its end, since a later block of the batch may need such a body), unless it is included (`IX`/`TT`) or pooled again (audit 2026-12-04, D0 leak); `RemoveTransactionByHash` is for inclusion and releases nothing, and the escrow/multisig pools never release. A candidate the pool evicts at once (`AddTransactionEvicting` reports it) is not stored, and a body D0 held before its admission is kept (`KeepBody`) - unless it is a solicited body, whose release stands (stage 2C task 9). Full-pool guard (NP-H9): in `admitToPool`, before `Verify`, a full pool (count >= its capacity) takes only a transaction whose gas price strictly outbids its cheapest entry (`AdmitsPriority`), or a recovery reveal the pool would keep - replacing its identity's younger-bind reveal or protected among the oldest binds (KEYS-12), so nothing that cannot enter is verified and a better-paying transaction still evicts the cheapest; a pooled or confirmed transaction answers "already known" instead. A `tx` frame charges its source once (`ReduceAndCheckIfBanIP`) only for an INTRINSIC verification failure (`transactionServices.intrinsicVerifyFailure`: hash/body mismatch, empty signature, a vouched registration's missing or invalid proof of possession, or a signature valid under neither the enclosed key nor the sender's newest registered key of its slot, with no key registration of the sender in the last `penaltyKeySettleBlocks`); unknown keys, the spare rule, pauses and other state-dependent refusals are not charged - a lagging node must not ban honest relays. A sync `sh` batch must list consecutive ascending heights (`batchIndicesConsecutive`, F-SYNC-01). A competing fork block charges its peer only for a failure of its own - hash, header signature, `CheckBaseBlock` (`forkInvalid`); a refusal on our state - a branch given up within the hour, no staking snapshot near the parent, producer eligibility on our nearest older snapshot (`forkRefused`) - is not charged, and when most live peers serve the refused branch the node logs a `WARNING:` at most every 10 minutes (AUD-FINAL I1). A transaction a block will hold in the escrow or multisig pool pays for the hold (audit 2026-11-13, F-POOL-01): minimum fee + `common.HoldFee(blocks)` (`HeldTxFeePerWeek` = 1 QWD per `MaxTransactionDelay` blocks) - an escrow transfer for the account's delay, a multisig transaction for the whole `MaxTransactionInMultiSigPool` window times (1 + signers), the unused part refunded at settlement (`refundUnusedHold`, BlockFee lowered by `ProcessBlockTransfers`' refund total). Approvals pay no hold fee but must name a pending multisig transaction (in the pool or earlier in the block), come from one of its account's signers, repeat its recipient, once per signer. One rule, `blocks.HeldTxRefusal`, in the block check, pool admission and `FilterUnbuildableTransactions`; wallets set the fee with `transactionsDefinition.ApplyHoldFeeFromAccount` (the sender's ACCT reply). EVM runs use one interpreter configuration (`blocks.evmExecutionConfig`) with KECCAK256 preimage recording OFF; preimages are not part of the EVM state (F-EVM-01, they grew the state 69 MB per cheap transaction). SELFDESTRUCT follows EIP-6780 (stage 2D, consensus): it clears code, nonce and storage only of a contract created in the same transaction (`createdInTx`, reverted with the creation); an older contract keeps them and only its balance moves. A CALL to a precompile or a fresh address writes no EVM state: an address exists only with a non-default record (`Exist` = `HasState`). The per-identity key limit (`MaxKeysPerIdentity`) is checked in `Verify` and, counting the block's own registrations, in `CheckBlockTransfers`. One key, one identity (stage 2B, KEYS-01): a key is bound to the first identity that registers it - its key record names that identity, voided by a break or not - and never moves. Every registering shape (opening, committed spare, recovery and address reveal, vouched registration) refuses in `Verify`, as of the parent, a key whose record names another identity (`pubkeys.BoundElsewhereAsOf`: the record exists and was first registered by `asOf`); a reveal into one can never apply (`RevealCanNeverApply`), and `recoveryplan` refuses to plan one before the secret is public - PUBA, asked with the wallet's key ids after the identity (`wallet.PUBAPayload`), answers `boundElsewhere`. With the block check's one-registration-per-key-id rule, `registerPubKey` never meets a bound key in an accepted block; if it does, the block fails. Takeover is gone (no `takeoverMark` journal entry); a voided key of the identity registers again for that identity only (its `held` test reads the record's identity as well as the list). Invariant: every entry of an identity's key list has a record naming it (`requireKeyListsNameTheirOwner` in the tests). `cmd/registerPubKey` refuses a key bound elsewhere, and any write on a chain above genesis. The escrow and multisig pools are chain state: local bans do not apply to them, and a persisted entry reloads when its signed original is in the confirmed DB, without re-verifying its signature (F-POOL-02); a transaction its block would hold in a full pool is refused by the block check (`heldPoolOf`, `FreeSlots`, F-POOL-01). Matured escrow entries settle in an order taken from chain data only - ascending by the transaction's `Height`, then by hash bytes (`blocks.sortEscrowSettlementOrder`), never the pool's heap or DB-key order, which differ between a continuous and a restarted node - and an entry whose settlement fails is skipped (an unpayable transfer leaves the pool as before, other failures stay pooled) while the batch goes on (audit 2026-12-05 STATE-04, a consensus rule). Multisig settlement needs no such rule: it settles the one main transaction each approval in the block names, in block order, and a failure there is a block error or a void, never a partial batch. An embedded oracle proof signed with the PRIMARY scheme does not count when the containing block's parent has the primary paused (`proofPauseFlags`; producers filter with `AuthorizedOracleProofs(proofs, lastBlock)`); the secondary is never gated (F-CONS-06). Second signature on validator nonces (audit 2026-11-14, votes and price only - headers and user transactions keep one signature): with the primary live, a validator holding an eligible spare key (`pubkeys.SecondFactorKeysAsOf`: in force, and not voidable or registered at least `common.SecondFactorKeyAgeBlocks` before the parent) counts only when its nonce also carries a signature by one of those keys - a third length-prefixed field after the votes in `OptData`, signing `H(LB("QWID-NONCE-SIG2-v1") ‖ ChainTag ‖ hash of the nonce with that field empty)` (`transactionsDefinition/nonceSecondSignature.go`); the primary signature covers the whole nonce. A validator without an eligible spare counts with one signature. A proof that does not count stays valid in its block but is left out of the price data and the vote tally (`blocks.ProofCounts`, also the producer filter); nodes add the second signature in `generateNonceMsg` when their own spare is registered. The primary signature covers the second-signature field, so no relay can strip it; but a forger of the primary can send a one-signature nonce of such a validator first, so the nonce service judges every nonce with `blocks.ProofCounts` on its tip before the replay slot (KEYS-04, node-local, `nonceService.acceptNonceFrom`): a nonce that counts replaces a stored one that does not - replay slot (`seenSenders` records whether its nonce counts), oracle proof, price, votes and attestation (`oracles.ReplaceOracleProof`/`ReplacePriceOracle`/`ReplaceAttestation`, `voting.ReplaceVotes`) - once; a counting nonce is final, and a nonce for its slot is refused without being judged. Our own nonces are acted on whatever the slot holds, but a non-counting copy never stays stored over our counting one.

Recovery phrases — exactly which flows produce one:
- **CLI generator** (`go run cmd/generateNewWallet/main.go [-genesis | node_ip]`): creates a wallet **from** a fresh 24-word BIP39 phrase (shown once, three words typed back to confirm), and restores a wallet from an existing phrase. The phrase is read without echo and stored encrypted in the wallet file.
- **Qt GUI** (`cmd/gui`): restores from a phrase, and displays the stored phrase after the wallet password is re-entered (WH-C5).
- **Web UI** (`cmd/webui` "Create New Wallet") and **public website** (`cmd/website` registration): create wallets with **random** keys and **no** recovery phrase — the phrase must never cross HTTP (design decision 3). The encrypted wallet file plus its password is the only backup, and both handlers say so in their creation response.
- Wallets created before this feature have no phrase and never can, since a post-quantum secret key cannot be encoded as one (CW-M2) — back up their encrypted wallet file instead.
- Public-key registration has exactly ONE channel: a registration transaction carrying the pubkey (`TxData.Pubkey`), sent **manually** by the operator; `ProcessBlockPubKey` registers it on every node when its block is applied. **A key travels only in a registration (stage 2B, KEYS-09):** a transaction with a non-empty `Pubkey` verifies only as an opening, a commitment change (its key already in force for the sender), the committed spare's pure registration, a recovery/address reveal, or a **vouched registration** - `Recipient` = `common.KeyRegisterAddress` (`recoveryAddress('K')`, in `IsRecoveryAddress`, refused by the saleBot), `Amount` 0, no policy, `OptData` = the new key X's proof of possession: X's signature (wallet.Sign output, its slot byte first) over `common.KeyPossessionMessage(sender, kid(X))` = H(LB("QWID-key-pop-v1") ‖ ChainTag ‖ sender ‖ kid(X)), verified with the pause flags OFF under the parent's scheme of X's slot; the authority is the transaction's signature by a registered key of a LIVE scheme. Build it with `transactionsDefinition.VouchedRegistration` (front ends: `PrepareKeyRegistration`, which turns a pure registration signed by the other slot into one and refuses a key on anything else). X must be new to the sender and bound to no other identity (`pubkeys.BoundElsewhereAsOf`, voided or not). It runs no EVM (gas = `MinGasUsage`), is fee-only in `processRecoveryTransaction`, never held and pays no hold fee, counts as a key registration for the spare rule, and its key is voidable. A missing or bad proof is an intrinsic failure (`transactionServices.badKeyPossession`). A block registers a given key id at most once, whatever the shapes and senders (two openings of two addresses built from one key included): a second is a block error in `CheckBlockTransfers`, and `FilterUnbuildableTransactions` holds it back, pooled, as it holds a second opening of one identity and a new key past `MaxKeysPerIdentity` (counting the keys held as of the parent and the candidate's) - the first may still not land; only a kept transaction marks its key and opening (`blocks.admitKeyRegistration`, stage 2C I-1/M-1/M-2) (`Transaction.RegisteredKeyID`; a commitment change registers nothing). A pooled key-carrying transaction that can never verify again (`transactionsDefinition.KeyRegistrationDead`, the facts `Verify` reads as of the parent, no signature) - key bound to another identity; (anything but a commitment registration) key already in force for the sender; a commitment registration of an opened identity enclosing a key not in force for it, or signed in a paused slot (an opening is pause-exempt, a commitment change is not); a new key at the key limit - is dropped by the producer filter and, after every applied block on every node, by `PruneDeadKeyRegistrations` in `afterBlockPoolCleanup` (at most 1000 judged; final review I1: held back, it broke the next candidate, one wasted block per fee). Every other transaction carrying a key - a transfer, stake, DEX order, contract call, a pure registration of anything but the committed spare - is refused. Nothing self-registers and nonce transactions never carry keys. After a voted scheme change the node derives its new key and logs an operator instruction. Nonces and block headers are signed only with a registered key of a live scheme (`services.SigningSlot`); a node holding none sends no nonces and produces no blocks, but keeps following the chain - an unverifiable signature would read as a forgery and get it banned.
- **Spare rule (consensus, from height 0; replaced the dual-key rule):** until an identity has a way out of a broken scheme - a commitment to its spare key's ADDRESS (`SpareCommit`, in force or pending) or both a primary and a secondary key registered (validators keep the latter: they must sign at once when the primary is paused) - the only transaction it may send is a key registration (`Transaction.IsKeyRegistration`). Publishing both keys up front widened the attack surface for nothing: the spare's public key now stays unpublished until needed. **Identity address (stage 2B, KEYS-03):** an identity's address is `common.IdentityAddress(first, second)` = H160(LB("QWID-identity-v1") ‖ first(20) ‖ second(20)) of its slot-1 and slot-2 key ids (a key id stays `PubKeyToAddress(key)`); a key K with partner id P proves identity I when I is IdentityAddress(kid(K), P) or (P, kid(K)) (`common.ProvesIdentity`, P non-zero and != kid(K)). Opening an account is ONE registration (`transactionsDefinition.OpensAccount`: no key of the identity in force and no commitments as of the parent): either of the address's keys K, `Recipient` = `common.RecoveryCommitAddress` (the explicit marker, audit 2026-11-12 P-05), `OptData` = the partner P (20 bytes) followed by the recovery commitment C (20 bytes, absent without a phrase) - build it with `transactionsDefinition.CommitmentRegistration`. Verify requires K to prove the sender with P, K bound to no other identity as of the parent (a record naming another identity, voided or not - `pubkeys.BoundElsewhereAsOf`), and K's own signature, checked with the pause flags OFF (the address names K, so a forged opening can only open the owner's address with the owner's keys; either key opens whatever is paused). An opening signed by a key of a scheme paused as of the parent carries exactly P: a paused scheme sets no recovery commitment. Applying it registers K (never voidable), puts `SpareCommit` = P in force at once (`account.SetOpeningSpare`; nothing later clears it - a break voids only the pending pair) and records C as a PENDING change with the same spare, maturing and voidable like any (`account.OpenAccountCommitments`). An opening is never held in the escrow or multisig pool and pays no hold fee (`blocks.heldPoolOf`); from an account with such a policy its OptData is exactly P. For an identity that has a key in force or commitments the same shape is a commitment change (pending, held by a policy as before) whose key must already be registered to the sender (audit 2026-11-12 P-02). There is no other way to register a first key: the pure self-registration of the key an address hashed to is gone, and so is its pause exemption (KEYS-02). **Committed spare:** a pure registration of exactly the key whose address was committed, signed by that key itself, is authorised by the match (pause-exempt) - the way out when the identity's registered key belongs to a paused scheme. It is never held, from an escrow or multisig account either, and pays no hold fee (`transactionsDefinition.HeldPoolOf`: a pure registration is never held; block application, block check, pool admission, the producer filter and `keyactions.Build` agree; final fix wave N3): like a reveal it moves nothing, and its key registers when its block applies. **A paused scheme authorises no new key** otherwise: its signature is what a forger makes. **Voidable keys (consensus, audit 2026-11-12 P-01):** a key that joins an identity on ANOTHER key's signature is marked voidable with a slot mask (`blocks.keyRegistrationSlots`, record flag 1..3; KEYS-13): the slot of that signature, plus the mask of the vouching key - the one `Verify` authenticated it with, `Transaction.VoucherKeyAsOf` - while that key is voidable and registered less than `RecoveryCommitMaturityBlocks` earlier (`pubkeys.InheritedSlots`), so a key vouched in by a forged spare cannot launder a key of the primary slot; a block that marks a scheme as broken (`blocks.brokenSlots`: a pause of the live primary breaks slot 1, a spare replacement slot 2, an unreadable config both) voids every such key whose mask meets the broken slots and registered less than `RecoveryCommitMaturityBlocks` before it (`pubkeys.VoidedAsOf`) - the signature may have been forged, exactly the reasoning that voids unmatured commitments (which any break voids, slot or not). Never voidable, decided by shape: the key of an opening, a key registered by a recovery/address reveal, and the committed spare's own pure registration (a vouched registration of the committed spare is voidable). A voided key stays in the address list but no `*AsOf` reader returns it (`pubkeys.LoadAddresses` alone is raw); it can be registered again through a path that needs no broken signature. So a validator should commit to its spare's address when opening its account, or register the spare more than a maturity period before any pause - a spare registered later by the primary's signature does not outlive a pause of that primary, and the pausing block's producer must hold one that does (`checkPauseLeavesRegisteredKey`). The former stranded-identity escape hatch let a forger attach its own spare to a victim and was removed. The only other pause exemptions are the opening, the reveals and a vouched registration's proof of possession (not its voucher's signature). A wallet persists its two key ids at creation or restore (`Wallet.IdentityKeys`, file field `identity_keys`) and its address is their `common.IdentityAddress` (`Wallet.SetIdentityFromAccounts`; webui, website and CLI generator create both keys whatever is paused), never recomputed after a scheme change; it opens with the live slot's identity key and the other one as partner (`Wallet.OpeningData` / `OpeningKey`; a paused slot's key without C; the web UI and Qt through `wallet.OpeningFromPUBA`, which builds no opening for an identity with any commitment). Wallets mirror the rules in `wallet.SendRefusal`, which refuses any key signed by a paused scheme except in an opening carrying P only, and (stage 2C, its `TxShape` argument, `Transaction.WalletShape`) a lock outside `account.LockScheduleRefusal` or a policy outside `account.PolicyShapeRefusal`, in the node's words. The front ends' stage 2C texts and views come from `keyactions/governance.go`: the operator delay, the 5-year lock bound, the third-party lock note (not counted for operatorship, returned to its sender by a break within a week), a pending policy with its maturity height (ACCT), the policy cancel (web UI `POST /api/escrow/cancel-pending`, Qt "Cancel pending policy"), and per staking position (ACCS + VALS) the operator change and whose each lock is. Nodes sign nonces and headers only with THEIR OWN key registered in a live slot (`services.SigningSlot` compares key bytes: Falcon-512 and Falcon-padded-512 share a key length). A key's length is valid when it is the public-key length of its slot's scheme AS OF THE PARENT (`common.IsValidPubKeyLength(n, primary, sigName, sigName2)`, GOV-04): `Verify` and the recovery reveal with the names they are given, `ProcessBlockPubKey`/`StorePubKeyInPatriciaTrie` with the parent header's (`GetSigNames`; in a sync batch block k+1 sees block k's replacement), genesis with its own compiled schemes (`genesisSigNames`) - never the process's configuration, which keeps no "previous" scheme any more. No grace window: a replaced scheme's key is refused from the block after the replacement. An address reveal's old key is judged against the retired scheme it names, not a slot. An enclosed key's SLOT and id come from the parent's schemes too (`common.PubKeyInSlots`: slot 1 when its length is the primary scheme's, else slot 2 when the secondary's, else refused; in `verify`, `ProcessBlockPubKey`, `KeyPossessionRefusal`), never from `pk.Primary` as `PubKey.Init` set it from the process config. So the two slots never run schemes of one public-key length: genesis refuses such defaults (`genesisSchemesRefusal`) and a scheme replacement with the other slot's key length is refused (`checkEncryptionChangeShape`, producers included). Genesis reads its schemes only from `genesisSchemes` (keys, header bytes, signature checks). `ProcessBlockEncryption` installs a block's config at every height (the old `< 3` gate is gone), and a rewind whose target's schemes cannot be read fails (`EncryptionConfigsOfBlock`, read before any state changes). **Genesis (stage 2B, design section 7):** every identity genesis registers keys for is derived from its two keys - the operator's `IdentityAddress(kid(operator_pub_key), kid(operator_pub_key_2))`, a staking entry's `IdentityAddress(kid(pub_key), kid(pub_key_2))` (`genesis.deriveGenesisIdentities`); the second key is required, a staking `account` that is not that identity and two entries of different identities sharing a key are refused at load (`genesis.Load`), no JSON field was added. Both keys register at height 0 through block application's routine, never voidable (`blocks.RegisterGenesisKey`). A genesis transaction registers no key (its `pub_key` is ignored); its recipient is a bare address its owner opens on chain. The registry invariant (every list entry's record names the list's owner) is `pubkeys.KeyListsNameTheirOwner`. A new config is made with `cmd/genesisTool` (docs/genesis-procedure.md).
- **Recovery commitment (hash-only key recovery):** a key registration sent to `common.RecoveryCommitAddress` sets the identity's commitments (P-05: an explicit marker - no other transaction does, and nothing else may be sent there): `OptData` = spare key address (20 bytes) ‖ recovery commitment `C = H160(S_n)` (20 bytes, optional), where `S_n = H(LB(domain) ‖ ChainTag ‖ LB(seed) ‖ main address ‖ n)` comes from the BIP39 phrase (`wallet.RecoverySecret`; never from secret keys, never stored; per network - a secret revealed on one network opens nothing on another - and refused while the ChainTag is unset). An opening registration omits C only for a wallet without a phrase (`wallet.ErrNoRecoveryPhrase`); any other derivation failure stops the opening in every front end (`Wallet.OpeningCommitments` returns it), since an account opened without C stays without recovery. The latest commitment wins but matures only after `RecoveryCommitMaturityBlocks`, and a block that marks a scheme as broken (pausing the live primary, or replacing the spare; `blocks.brokenSlots`, any slot) voids unmatured ones - including changes still held in the escrow or multisig pool (`blocks.voidHeldCommitmentRegistrations`, P-04; journalled, so a rewind returns them) - replacing an already-paused primary or un-pausing does not, so commitments set with the live spare right after a break survive the changes that follow it. A paused scheme can never set one. A commitment change is held like a transfer: from an escrow account it takes effect only when the escrow delay ends (cancellable until then), from a multisig account only once approved; its maturity counts from that settlement (`blocks.settleCommitment`). A reveal is never held - its authority is the phrase-derived secret, and an escrow cancellation could be signed by whoever broke the identity's schemes. Recovery runs in two phases, neither of which needs a working signature scheme of the identity:
  1. **bind** to `common.RecoveryBindAddress` from any funded account: `identity ‖ tag(S) ‖ H(identity ‖ newKey ‖ nextC ‖ S)`. Binds are keyed by (identity, tag, payload) (`common.RecoveryBindKey`, audit 2026-11-12 P-03): the tag is public in the mempool, so a bind copied with another payload sits beside the owner's instead of blocking it, and the reveal looks up the bind with exactly its own payload. A repeated bind keeps the first (its age cannot be reset). Someone who learns S from a reveal in the mempool can make a valid bind, but it is `RecoveryBindDelayBlocks` from being usable and the owner's reveal consumes the commitment first.
  2. **reveal** to `common.RecoveryRevealAddress` from the identity, signed by the new key (pause-exempt): `S ‖ nextC` plus the new pubkey. It is valid once the bind is at least `RecoveryBindDelayBlocks` old. **Reveal priority (audit 2026-12-05 KEYS-12) - producer and pool POLICY, not a consensus guarantee:** a copier of S can bind and wait the delay, so the owner's head start is those blocks, as long as honest producers make them. Producers (`blocks.AssembleCandidate`, via `nonceService.poolCandidates`, which adds every pooled reveal to the best-paying peek) place reveals that can apply (`transactionsDefinition.RevealBindHeight`: the checks of `Verify` without the signatures, read once per reveal) first - at most `blocks.MaxRevealsPerBlock` (100), together declaring at most `common.RevealLaneGasShare` (a tenth of the block gas), each lane-eligible (`transactionsDefinition.RevealLaneEligible`: declaring at most its own `GasUsageEstimate()` - a reveal runs no EVM; the pool's protection uses the same predicate), one per identity, the OLDEST bind, ties by hash (`chooseReveals`, in `FilterUnbuildableTransactions`) - then fill by price, skipping (not stopping at) what does not fit the count or gas budget; reveals outside the lane compete by price. Pool (`transactionsPool/revealProtection.go`): ONE reveal per identity on every node - a lane-eligible reveal beats an ineligible one of the identity whatever the binds, and between two of a kind a reveal whose bind is younger than the pooled one's is refused (`RevealSuperseded`), an older one replaces it; the `common.MaxProtectedReveals` (1000, at most half the pool) oldest-bind LANE-ELIGIBLE reveals are not evicted for price - so every protected reveal is one the lane takes, and the protected places drain as blocks include them; an ineligible reveal is an ordinary priced entry (`protected`, `minQueue`), when one leaves the best unprotected one takes its place, and every other reveal is an ordinary priced entry, so a full pool always admits a transaction outbidding its cheapest priced entry (`AdmitsPriority`, `AdmitsReveal`). After every applied block, on every node, `afterBlockPoolCleanup` drops pooled reveals that can never apply (`PruneDeadReveals`, `RevealCanNeverApply`, at most 1000 checked); `Verify` checks a reveal's bind before any signature. A block ordering or omitting reveals otherwise stays valid; a consensus "oldest bind wins" rule would not help (bind tags are public, so an attacker could pre-bind a copied tag). `recoverKey reveal` (`-gas-price`) and the web UI send reveals at `common.RecoveryRevealGasPrice` (100), declaring the floor `MinGasUsage()` (`GasUsageEstimate` gives recovery-address transactions no EVM headroom). Rollout: recover keys only with `recoverKey` / the web UI from this version or later - a reveal built by an older tool declares EVM headroom, so it is not lane-eligible and an eligible reveal of the same identity replaces it in the pool.
  The reveal registers the key and installs `nextC` immediately. **Address opening** (`Transaction.IsAddressReveal`, OptData length other than 52 bytes: `next(20) ‖ spare(20) ‖ partner(20) ‖ LB(oldScheme) ‖ LB(oldPub) ‖ LB(oldSig)`, stage 2B): an account with NO registered key and no commitments, whose address key is of a scheme the chain RETIRED, is opened by revealing one of the two keys its address is the identity of - oldPub's key id with `partner` must make the address (`common.ProvesIdentity`, either order; checked in `revealBind`, so also by `RevealBindHeight`), the spare must be non-zero (`ParseAddressReveal`) - with that key's signature over `common.AddressOpenMessage` (checked by scheme name through liboqs) and a matured bind keyed by `tag(oldPub)`; it registers a new key and sets both commitments at once. The old scheme must be one the chain retired (`pubkeys.SchemeRetiredAsOf`, record `PS`, P-08) and NOT one in force, live or paused (`addressRevealSchemeRefusal`, final review C1): an address with a key of an in-force scheme opens with an opening registration, which is pause-exempt - a forger of an in-force scheme who squatted a victim's published opening key used to take the account for good through the reveal (never-voidable key, commitments at once). The old key must not be bound to another identity (`BoundElsewhereAsOf`, in `revealBind`). Both rules hold in `Verify` (pool and block check), `RevealBindHeight` (reveal lane, pool protection, `PruneDeadReveals` - the in-force check there reads the tip's schemes) and are state, never charged to a peer. `recoverKey prepare` / the web UI pick this mode by themselves for an address with a key of a retired scheme and sign with that key (`wallet.SignWithAddressKey` prefers it; stage 2C I-2: one retired and one in-force key opens by a reveal, the in-force key named as partner); for an address whose two keys are both in force they tell the user to open it with an opening registration (with the other key if one is bound elsewhere; `recoveryplan.refuseInForceAddressKey`). `keyactions.AccountOpening` refuses an opening by a paused slot's key whose partner is of a retired scheme (the account would hold only a key that cannot sign) and points to the address reveal. Commitments and binds live in `account.Accounts` (snapshotted, in the state root). CLI: `cmd/recoverKey prepare|bind|reveal`.
- A phrase-less wallet meeting a chain-voted signature-scheme change **refuses** to generate a replacement key, on both the load path (`loadWalletFromStruct`) and the live path (`AddNewEncryptionToActiveWallet`), rather than silently replacing its staked identity with a random one. Block processing continues; the node just cannot sign under the new scheme until the operator restores the wallet.
- The CLI generator refuses to overwrite an occupied wallet number in either mode unless the operator types a confirmation naming that wallet number.
- **Wallet files under identity addresses (stage 2B, design section 8):** every creation path makes both keys whatever is paused (`Wallet.GenerateIdentityAccounts`). A wallet file without `identity_keys` (from before stage 2B) moves to the identity of the two keys the load ENDS with - the keys of the chain's schemes it signs with: its stored keys, or where the chain's schemes differ, the keys its phrase or key archive gives for them (`loadWalletFromStruct` -> `migrateToIdentity`, AFTER the scheme-change branches; final review client I1: the identity of stored keys of schemes the chain does not use could never be opened). A stored key the load replaces stays in the key archive (`keepStoredKeyInArchive`). A legacy file that cannot get both keys of the chain's schemes (phrase-less, no archived key) is neither migrated nor written; the error names the ways forward (restore from the phrase with `generateNewWallet` choice 2, or `resetWallet recreate`). A copy of the file is kept next to it as `wallet<n>.json.pre-identity-<UTC time>[-k]` (created exclusively, never overwriting an earlier copy), the file is rewritten only through `StoreJSON`'s atomic write, nothing else changes (secret keys, phrase and archive kept), and `Wallet.AddressMigration()` reports old -> new once (logged; `InitActiveWallet` prints it, so the node and the CLI tools show it; `cmd/genesisTool` on stderr). A failed backup or write fails the load with the file untouched. A file naming identity keys whose `main_address` is not their identity is refused, not repaired. A legacy file with ONE key is refused (`wallet.ErrWalletMissingKey`) - the load path invents no key; `go run ./cmd/resetWallet complete <n> [-dir <walletDir>] [<sigName> <sigName2>]` (`wallet.CompleteIdentityKeys`) derives the missing key from the phrase, or for a phrase-less wallet generates it after a typed confirmation, then migrates. `wallet.IdentityAddressOfWalletFile` gives a file's address without its password (the node's local-wallet RPC keys use it; for a legacy file, the address a load under the schemes it stores gives). `cmd/resetWallet` reset/realign change only the keys a wallet signs with, never `IdentityKeys`/`MainAddress`; recreate is refused for a phrase wallet; every write keeps a `pre-<mode>` copy. Restoring a phrase (CLI generator) derives the keys of the schemes now in force; with a node it looks the identity of each pair of current/default schemes up on chain (PUBA), and when the schemes differ from the defaults it says that the printed address is not the one a wallet created before the change had - the wallet file is the backup of `IdentityKeys`. `cmd/registerPubKey` is a development tool: it refuses to write once the local database holds a block above genesis (its key would have no registration records and count as a height-0 non-voidable key on that node alone), and on a fresh database while `HEIGHT_OF_NETWORK` > 0 unless `-dev` is passed. No write loses a key: `StoreJSON` keeps a `pre-replace` copy of a file holding a public key or a phrase the new content lacks (the guard compares public keys only, not secret keys; an existing file that cannot be read blocks the write, and content that is not a wallet JSON is copied first) (a phrase restore, a new wallet over an occupied number) and writes nothing if the copy fails; `StoreJSONReplacing(label)` always copies (generator's confirmed overwrite `pre-generate`, resetWallet `pre-<mode>`); the first load of a file without `kdf_salt` re-encrypts every archived key that opens under the legacy AES-CTR scheme (`reencryptLegacyArchive`; one that does not open is kept and named); `CompleteIdentityKeys` takes an archived key of the missing slot's scheme rather than generating one.

**Known limits of the key rules (stage 2B).** (1) Spare-only era: while the primary is paused the spare is the only live scheme and cannot itself be paused; keys a forger of the spare vouches into victims then are indistinguishable from validators' own new primary keys, and the replacement guard makes both older than a week before the spare can be replaced - voiding cannot undo that era. (2) Mempool squat: between a key's publication (its opening or registration in the mempool) and its registration, a forger of a live scheme can bind that key to an address of its own (open its own address with a victim's just-published opening key, or bind a validator's just-published committed spare); the victim opens with its other key or commits to a new spare (a week), nobody is locked, and a binding older than a week at the pause stays. (3) A phrase restore after a scheme replacement derives the keys of the schemes now in force, hence another address than the wallet had before; the wallet file (`identity_keys`) is the backup of the old identity. (4) Closed by stage 2C: a policy a forger sets before a pause is still pending at the break (a policy matures in a week) and the break voids it (`account.VoidPendingPolicies`); a lock signed by the broken slot within a week before it is returned (`account.VoidLocks`) - see "Known limits of stage 2C" below for what remains. (5) Same-length scheme replacement: the spare-replacement guard (`checkPauseLeavesRegisteredKey`, `operatorHasKeySurvivingSpareBreak`) and the un-pause key quorum (`checkUnpauseKeyQuorum`) recognise "a key of the live scheme" by slot and key length (`pubkeys.HasKeySurvivingBreakAt`), not by scheme name; after a replacement by a scheme of the same key length (Falcon-512 / Falcon-padded-512, Dilithium2 / ML-DSA-44) an operator's old key of the replaced scheme satisfies them while its new, spare-vouched key may be voided; likewise the address reveal's in-force refusal (`addressRevealSchemeRefusal`) compares scheme NAMES, so a key of the in-force scheme presented under the retired name of a same-length scheme escapes it (the bound-elsewhere rule still holds) - an operating rule: never vote a replacement by a scheme of the same key length. **Rollout:** valid from height 0 of a new genesis, no activation height - every address changes (`IdentityAddress`), every genesis config (the seven shipped `genesis/config/*.json` included) must be regenerated (docs/genesis-procedure.md), website accounts keep their wallets and get new addresses at start-up (so does the website's paying wallet, `cmd/website <wallet_num>`: fund it at its NEW address and open it - until then welcome payments are deferred, `handlers.payerMissing`, checked at start-up and before a payment, cached a minute - a node that does not answer leaves it unknown and uncached -, the balance counted with the payment's fee, and a `WARNING:` names the address and what it lacks), and wallets, `recoverKey` and the front ends must be of this version and run against an upgraded node (an older tool builds an opening or reveal the new node refuses). Every node starts from a FRESH chain database: the `PB` (9-byte entries) and `PR` (slot mask) records changed format without a version guard, and a database written before 2B is read as garbage.

**Known limits of stage 2C (operators, policies, locks, sync bodies).** (1) A delegated account whose operator left (stake withdrawn) keeps it for up to `OperatorChangeDelayBlocks` (8640 blocks, ~1 day): an operator without stake produces for it, takes its reward share and signs its proofs until the change takes effect (owner's decision). (2) An operator handing the account over to its own second address chooses, once per handover (at most once a day), whether to reveal the account's outstanding RANDAO commitment in a block before the promotion or to let the promotion clear it unrevealed (`account.ClearRandCommit`): one bit, like withholding a block. (3) The fork gate reads a staking snapshot up to `MinNumberOfBlocksInStake` (36) blocks below the parent through `OperatorAt`; an operator change cancelled or restarted in between is invisible to it - a refusal that is not charged, or an acceptance the full check then rejects. (4) A forger of a scheme can still stake a victim's coins UNLOCKED (an own stake, not voided); the victim unstakes after the pacing period. (5) A genuine third-party lock (a vesting grant) made less than `RecoveryCommitMaturityBlocks` (60480 blocks, ~1 week) before a break of the slot that signed it returns its unreleased part to the grantor; the grantor locks again. (6) Voiding locks at a break walks every staking entry once (`account.VoidLocks`): a rare block does more work. (7) A new escrow or multisig account on a running chain works only a week after its policy transaction (`account.PromoteDuePolicies`); only a genesis policy is in force at once. A transfer pooled while the policy was pending owes the hold fee once it is in force and is dropped (resend it with the hold fee). (8) The main pool is not persisted: at start-up `transactionsPool.SweepOrphanBodies` deletes the bodies of the pending transactions the node held, and `DETS` no longer finds them; senders resend. (9) A node whose staking snapshot cannot judge the producers above its tip syncs through the h+1 fallback alone, at about one block per 15 s per serving peer: a pending fallback request throttles header requests to its peer to one per `headerRequestFetchingInterval` (15 s; `syncService.allowHeaderRequest`, `fallbackRequestPending`). (10) Fallback bodies under source-IP churn: up to 8,400,000 between two sweeps (the bound above), in bytes at most what those sources deliver in that minute. Open, for stage 3: `tcpip` handle eviction past 32 node ids leaves connections outside the per-source caps and slots, and an unsolicited `sh` batch is accepted without a request check.
**Rollout (stage 2C):** valid from height 0 of a new genesis, like 2B. Owner actions are in docs/genesis-procedure.md ("Stage 2C: locks, policies and operators"): every genesis lock must release within `common.MaxLockBlocks` (the shipped configs that lock 1e16 at 1e8 per block are refused and are regenerated); genesis locks belong to the staker and are never voided; a policy is set through a genesis transaction's policy fields and applies to its RECIPIENT - never the genesis operator's own account, so the sale hot account is another address (docs/sale-runbook.md, "Hot account on a new chain"); on a single-validator devnet the old operator's wallet keeps producing until an operator change takes effect.

Genesis config: `~/.qwid/genesis/config/genesis.json`. The repository ships one config, `genesis/config/genesis.json`: the signed config of the live public testnet, replaced by the owner at every restart (docs/genesis-procedure.md); the pre-stage-2B example configs were removed. Stage 2C adds lock schedules and genesis policies to what load refuses (`genesis.validateGenesisLocks`, `genesis.validateGenesisPolicies`).

## Network Constants

- Chain ID: 23
- Block interval: 10 seconds
- Max transactions per block: 5000
- Max transaction pool: 50,000
- Max gas per transaction / EVM call: 13,700,000 (`common.MaxGasUsage`); per block: `common.MaxGasUsagePerBlock` = `MaxTransactionsPerBlock` x 30,000 = 150,000,000
- Max peers: 6
- Decimals: 8
- Minimum staking for node: 100,000,000,000,000 (1,000,000 QWD with 8 decimals)
- Minimum staking for user: 100,000,000,000 (1,000 QWD with 8 decimals)
- Oracles update interval: every 6 blocks (~1 minute)
- Voting window: every 60 blocks (~10 minutes)
- Max transaction delay (escrow): 60,480 blocks (~1 week)
- Operator change delay: 8,640 blocks (~1 day, `OperatorChangeDelayBlocks`)
- Policy and recovery-commitment maturity: 60,480 blocks (~1 week, `RecoveryCommitMaturityBlocks`)
- Longest stake lock: 15,768,000 blocks (~5 years, `MaxLockBlocks`); no permanent locks

## Commit Convention

Use task identifiers in commits (e.g., `OB-55 description`).
