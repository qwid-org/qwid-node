# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Project Overview

QWID-Node is a quantum-resistant blockchain node built with Go 1.26.12. It features post-quantum cryptography (by default Falcon-padded-512 and MAYO-2; a chain vote can replace either), proof-of-synergy consensus, EVM smart contracts, staking, DEX, and voting systems.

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

# Run mining node (requires peer IP); logging is always on (-log is accepted and ignored; parts and stops.log in ~/.qwid/logs, README;
# state-root mismatch dumps state-<h>-mismatch.txt there too: at most 16 MiB each, the newest 4 kept, removed after 7 days, R2-NETWORK-02), -pprof starts
# the loopback-only profiler on 127.0.0.1:6060; -wallet N runs wallet N instead of 0; -password-file=<path> reads the wallet's password from
# an owner-only file instead of the terminal (unattended start, docs/systemd/qwid-node.service)
go run ./cmd/mining <peer_ip>

# Run GUI wallet (requires Qt5)
go run cmd/gui/main.go

# Run Web UI (alternative to Qt GUI)
go run cmd/webui/main.go                    # localhost:8080
go run cmd/webui/main.go <node_ip>          # custom node IP
go run cmd/webui/main.go <node_ip> <port>   # custom node IP and port

# Terminal wallet for a server without a screen (docs/cli-wallet.md): balance, send, stake, unstake,
# withdraw, multisig approve, contracts (deploy, call, read), register (key / account opening), the node's scheme vote; shows the fee, asks y/N (-yes)
# -api URL: a public API in place of a node (cmd/qwid/api.go); signs for the pinned mainnet tag `mainnetTag`, which a changed genesis or protocol digest moves (TestMainnetTagIsTheShippedGenesis)
go run ./cmd/qwid <command> [-wallet N] [-node IP | -api URL] [-gas-price P] [-password-file F] [-yes] ...

# Explorer: check a deployed contract's Solidity source and write the file its page shows (docs/explorer-verified-source.md)
go run ./cmd/verifySource -tx <deployment hash> [-contract Name] [-node IP] -out <dir> <file.sol>

# Run Public Wallet Website (multi-user, prompts for password). <wallet_num> is a
# dedicated wallet funded with the faucet budget, never the node's (wallet 0):
# the website refuses the node's wallet and any operator's (HOSTSUPPLY-12).
# Binds 127.0.0.1 (behind a TLS proxy); BIND_ADDRESS=0.0.0.0 to serve directly.
# Operations: docs/website-runbook.md
go run cmd/website/main.go <node_ip> <port> <wallet_num>
go run cmd/website/main.go 127.0.0.1 9090 255

# Run the public API (docs/api-v1.md, docs/api-runbook.md): an indexer following one node over its RPC into a
# SQLite index, and the /v1 HTTP routes (accounts, history, signed-transaction relay, deposit feed, validators with statistics
# from the index, an account's staking positions). No wallet, no key. An index of an earlier schema version is refused: new -db file.
# Binds 127.0.0.1 (behind a TLS proxy; BIND_ADDRESS replaces the host of -listen). Run it beside a node that does not
# produce blocks. A new genesis needs a new -db file.
go run ./cmd/api [-node 127.0.0.1] [-listen 127.0.0.1:8091] [-db ~/.qwid/api/index.db] [-genesis <genesis.json>] [-api-keys <file>]

# QWIDChain mobile wallet (docs/mobile-wallet.md): the Go core the phone app signs with, its desktop tool, and the Flutter app.
# mobile/core imports no node package but crypto/oqs and crypto/blake2b (package common exits without ~/.qwid/.env); its parity
# tests compare every encoding with the node's own code, so a protocol change that moves one fails them until the core follows.
go test ./mobile/...                                   # core against wallet/transactionsDefinition/keyactions, vectors, bind surface
go run ./mobile/cmd/qwidcore selftest                  # liboqs and the built-in vectors, as the phone checks them at start
mobile/build/setup.sh && mobile/build/liboqs-android.sh && mobile/build/bind-android.sh   # toolchain into ~/mobile-sdk, liboqs.a per ABI, qwidmobile.aar
(. mobile/build/env.sh && cd mobile/app && flutter test && flutter analyze && flutter build apk --debug)
mobile/build/liboqs-ios.sh && mobile/build/bind-ios.sh   # on a Mac with Xcode only (docs/mobile-wallet.md, "iOS"): liboqs.a per target, ios/QwidCore/Qwidmobile.xcframework (liboqs merged into each slice)
mobile/build/liboqs-desktop.sh && mobile/build/bind-desktop.sh   # the same app on Windows, macOS, Linux (docs/desktop-wallet.md): the core as a C shared library; then flutter build linux|macos|windows; installers in mobile/build/package, all of it in .github/workflows/desktop.yml
mobile/build/device-test.sh                            # integration test on its own Android emulator (port 5580; QWID_EMU_PORT) against cmd/api on localhost:8091 (reads only; QWID_API_PORT=<port> for another)

# New genesis config (docs/genesis-procedure.md): an operator's identity and keys,
# signing a config with the operator's wallet, a config's ChainTag
go run ./cmd/genesisTool keys                          # wallet 0: the node always runs wallet 0
go run ./cmd/genesisTool sign -genesis genesis.json    # once: every run gives a new ChainTag; refuses a config no delegated account could produce block 1 under
go run ./cmd/genesisTool tag -genesis genesis.json     # "chain tag:" and this binary's "protocol digest:" (stage 3E) - compare both with the SAME release build

# QWD sale: delivery bot (docs/sale-runbook.md) and the Ethereum contract (ethereum/sale/README.md)
# -eth-witness-rpc: an independent second Ethereum RPC (the bot refuses to start without it or with the same URL);
# -deployment: the approved campaign JSON (eth.Deployment: pinned runtime code hashes and addresses, the Ethereum
# genesis hash, DeliveryBudgetSeconds from eth.BudgetFloorSeconds (9,915; plus ProvingAndRelaySeconds in light-client mode) to 86399; cmd/saleBot/eth/deployment.go)
go run ./cmd/saleBot -eth-rpc <url> -eth-witness-rpc <independent-url> -deployment <approved-manifest.json> -contract 0x<QwidSale> -confirmer-key <file> -store <file> -start-block <n>
# attested mode: an attester's approval of one delivery, checked on the attester's OWN node (docs/sale-runbook.md, "Attester procedure")
go run ./cmd/saleBot attest -eth-rpc <url> -deployment <attested-manifest.json> -contract 0x<QwidSale> -attester-key <file> -id <n> -tx <hash> [-node <ip>] [-dry-run]
# circuit breaker: a delivered purchase still unconfirmed at day 22 stops accept and new deliveries until acknowledged, bot stopped (docs/sale-runbook.md, "Circuit breaker");
# every store command folds <store>.journal into <store> when it ends
go run ./cmd/saleBot ack-breaker -store <file>
(cd ethereum/sale && forge build && forge test)

# Offline checks of a node's database (read-only; scanChain/checkSupply tolerate a running node)
go run ./cmd/scanChain [from to]          # history the 2026-12-05 audit rules judge differently
go run ./cmd/checkSupply [from to]        # checks heights with NW and reports older heights as "not kept"
go run ./cmd/checkState [-db <dir>] [-journal=false] [-journal-depth N]  # Stop the node first. Check both roots, records, indexes and undo journal, and that each durable SC marker names the block BH holds at its height.
# Exit status of scanChain and checkState: 0 nothing found, 2 findings (corruption), 1 could not run or could not read part of the data (incomplete); checkSupply prints its verdict per height (a broken invariant included) and exits 1 only when it cannot run or could not read or decode a height (it applies genesis.json's chain parameters first, as scanChain does)

# Run tests
go test ./...
QWID_HEAVY_TESTS=1 go test ./blocks -run "NativeRootCost|AtMostThreeStakingRecords|TradeWritesThreeRecords|ReadsIndependent|IndependentOfStakers|FollowsYoungLocks" -count=1 -timeout 30m -v
go test ./account         # single package
go test -v ./wallet       # verbose output
QWID_HEAVY_TESTS=1 go test ./blocks -run RootCost   # heavy cases too (10^6-slot EVM store, ~7 s, ~1.2 GB); skipped otherwise and under -short
QWID_HEAVY_TESTS=1 go test ./blocks -run TestWorstCaseBlockSeconds -v   # worst-case block seconds per gas class (RocksDB in a temp dir or QWID_BENCH_DB_DIR, 10^6-slot contract, ~1.5 min, ~4.6 GB; prints only, fails if a class fills < 99% of its gas or a MODEXP class is slower than the slowest other class)

# Regenerate pinned vectors (only for a deliberate change, never by hand)
go test ./crypto/oqs -run TestGenerateKAT -update-oqs-kat    # crypto/oqs/testdata/kat.json, on liboqs exactly 0.13.0 (another version needs -oqs-kat-unpinned "<source>")
go test ./genesis -run TestChainTagVectorsDocumentMatchesCode -update-chain-tag-vectors -v   # docs/chain-tag-vectors.md after a protocol constant changed; then update the pinned digest/tag of TestChainTagOfPinnedConfig
```

## Required System Dependencies

- RocksDB v10.4.2 (build from source, install with `make static_lib && sudo make install-static`)
- liboqs 0.13.0 for post-quantum cryptography (release tag, not a commit). CI checks that its clone of the tag is commit `21b3f8b0fadbb19e2c6a5df0f165c953ead164e1` (`LIBOQS_COMMIT` in `.github/workflows/ci.yml`, CRYPTOIMPL-04) and stops otherwise, so a moved tag fails the build. Every binary that verifies chain signatures but `cmd/sendingTransaction` checks it at start (`oqs.RequireLibraryVersion`: `cmd/mining`, `cmd/genesisTool`, `cmd/recoverKey`, `cmd/saleBot`, `cmd/webui`, `cmd/gui`, `cmd/website`, `cmd/generateNewWallet`, `cmd/resetWallet`, `cmd/signSaleRecipient`; `cmd/sendingTransaction` has no version gate and only consults `oqs.KnownAnswerRefusal`) (stage 3E, CRYPTOIMPL-04/-05, node-local; `crypto/oqs/pin.go`, `kat.go`): `oqs.PinnedRelease` = "0.13.0"; `CheckLiboqsVersion` refuses an older or unreadable version (`liboqs X is older than the pinned 0.13.0`, the process stops) and only warns for the pin with a suffix (`0.13.0-dev`) or a newer release (`WARNING: liboqs X is not the pinned release 0.13.0 - the known answers of the signature schemes decide`). The known answers (`crypto/oqs/testdata/kat.json`, embedded, 23 vectors since protocol 3G-1: every scheme of the fixed-length list but the OV variants; a stored signature must verify at the scheme's exact lengths and the same signature with one bit flipped must not) are checked once per process and scheme (memoised, sticky) for the schemes the process RUNS: the node for the tip's two schemes at start-up (`installTipSchemes`, `errLiboqsKnownAnswer`), every scheme a block installs (`blocks.EnsureSchemesKnownAnswers`, before the install, in `ProcessBlockEncryption`) and a rewind's target schemes, the compiled defaults only without a chain (before genesis creation); a scheme it merely verifies (a handshake key, a peer's header) is never checked and never stops it (ruling R12). A failure reads `this liboqs does not implement <scheme> as the pinned release does - install liboqs 0.13.0 and restart`. `cmd/mining`, `cmd/genesisTool` (`keys`, `sign`), `cmd/recoverKey` and `cmd/saleBot` stop (`oqs.StopProcessOnKnownAnswerFailure`, one FATAL line); the wallet front ends never exit (ruling R11): webui and Qt (and `cmd/sendingTransaction`) stay up, install nothing and refuse every chain signature (`oqs.KnownAnswerRefusal`, HTTP 503 with that text, `wallet.Sign` refuses) while read-only views work; the website exits when its node does not answer ENCR (as before) and, on a refusal, runs without its paying wallet - the file is not opened, login, registration and identity completion are refused, `users.json` addresses are not recomputed, welcome payments are deferred (rulings R12, R13). A scheme without a vector (the OV variants) logs a `WARNING:` and producers never vote for it (`services.withoutUncheckedScheme` in `ownSchemeVotes`). Residual (R12): in a sync batch block k+1 is prechecked under block k's new scheme before k is applied and its known answer checked - a wrong library can misjudge k+1 (and charge its peer once) before the stop at k. kat.json in the tree was generated on a `0.13.0-dev` build whose `src/sig` is byte-identical to the 0.13.0 tag (its `source` field says so); CI on the release decides.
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
| `cmd/api/` | Public HTTP API: `node` (RPC client), `index` (SQLite index, credit rules, fork rollback), `httpapi` (`/v1` routes, limits) |
| `mobile/` | QWIDChain phone wallet: `core` (Go: phrase, identity and current keys, signed transfer, opening, staking operations, contract calls and deployments, committed-spare and vouched key registrations, no node package), `bind` (gomobile surface), `desktop` (the surface as a C shared library), `vault` (the desktop password vault), `cmd/qwidcore` (desktop tool), `app` (Flutter; phones, Windows, macOS, Linux), `build` (toolchain scripts) |
| `cmd/genesisTool/` | Genesis preparation: operator keys, signing a config, its ChainTag (docs/genesis-procedure.md) |
| `contracttool/` | Compiling Solidity, encoding contract arguments, a deployment's address; used by `cmd/webui` and `cmd/qwid` |
| `cmd/saleBot/` | QWD sale bot: accepts `QwidSale` purchases, delivers QWD from the escrow hot account, confirms |
| `ethereum/sale/` | `QwidSale` Solidity contract (Foundry): QWD sale for ETH/USDC, settlement, voucher gate |
| `account/` | Account, staking, and DEX state management |
| `blocks/` | Block creation, processing, and proof-of-synergy consensus |
| `core/evm/` | Ethereum Virtual Machine implementation |
| `core/stateDB/` | Contract state persistence |
| `crypto/oqs/` | Post-quantum crypto bindings (liboqs; defaults Falcon-padded-512, MAYO-2) |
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
- **Signature**: one slot flag byte (0x00 primary, 0x01 secondary) followed by exactly `length_signature` bytes of the slot's scheme - one encoding per signature (stage 3E, "Dual Signature System"; defaults: Falcon-padded-512 666 bytes, MAYO-2 186 bytes, so 667 and 187 with the flag)

### Database Prefix System

RocksDB uses 2-byte prefixes: `BI` (blocks), `TT` (transactions), `PK` (public keys), `HB` (headers), `BH` (blocks by height), `ES`/`ER`/`EC`/`EN`/`EA`/`ET`/`EU`/`EM` (the EVM state, stage 2D, `core/stateDB/store*.go`: `ES` address+slot -> non-zero value, `ER` address -> record (nonce, code hash, storage-tree root, token), `EC` code hash -> code, `EN` storage-tree nodes, `EA` contract-tree nodes, `ET` index of registered tokens, `EU` height+chunk -> EVM and native undo sections of a persist point, `EM` the one meta key: E (last persist point), both roots and root references, the journal floor F), `HS`/`HR` (per-account sent/received tx-history index), `SC` (state commit marker, 64 bytes: the state root after a height followed by the hash of the block stored at that height (HOSTSUPPLY-08), written in the joint state batch, which refuses a height with no block stored (every writer stores the block first); startup and every rewind target accept a height only if its marker exists, matches the loaded state and names the block `BH` holds there - another block is `blocks.ErrStateCommitMismatch`, no block there is no target; kept for every persist point, about 32 bytes more each than the root alone, ~100 MB a year at one persist point per 10 s block), `PJ` (pubkey registration journal, entries `"PJ" ‖ LE(height) ‖ keyID(20)`, undone on rewind; two 5-byte meta keys, stage 3B: `PJ`+`TOP` - at least every height holding an entry, raised before any write of a registration at a higher height (`blocks.raisePubKeyJournalTop`; a failed raise is a registry read fault and the registration writes nothing) - and `PJ`+`CUT` - the entries at heights 0..CUT are pruned: every persist point deletes those of at most `pubKeyJournalPruneHeights` (64) heights above CUT, never above the EVM journal floor F, in one batch with the new CUT (`blocks.PrunePubKeyJournal`, run by `PersistStateOrDie` after the persist batch; a failure is a logged `WARNING:`, retried at the next persist point; absent CUT: from height 0)), `PR` (pubkey registration height - the historical key registry: block application reads keys as of the parent block via `pubkeys.*AsOf`, never the live registry - for transactions and for the oracle proofs and attestations a block embeds alike (`Transaction.VerifyNonceAsOf`; their binding authentication runs in `VerifyStakeDependent`, after the parent's registrations and scheme breaks are applied - `CheckBaseBlock`'s run is a precheck that in batched sync sees the pre-batch registry, audit 2026-12-04 H1); no record = height 0; a ninth byte 1..3 marks a voidable registration: the mask of the slots whose break voids it - the vouching signature's slot plus the voucher key's own mask while that key is voidable and younger than `RecoveryCommitMaturityBlocks`), `PB` (the blocks that marked a signature scheme as broken, 9-byte entries: height ‖ mask of the slots broken - 1 a pause of the live primary, 2 a replacement of the spare, 3 an unreadable config; trimmed on rewind), `PS` (signature schemes the chain replaced, with the replacing block's height; trimmed on rewind), `PC` (stage 3E, KEYS-10 part 2, `common.SchemeChangesDBPrefix`: one key, 9-byte entries height ‖ kind, ascending - kind 1 pause of the live primary, 2 replacement of the primary, 3 un-pause of the primary, 4 replacement of the spare (`pubkeys.SchemeChangePausePrimary`..`SchemeChangeReplaceSpare`); written like `PB`/`PS` in `applyRecoveryMaintenance` (`pubkeys.RecordSchemeChange`, no `PJ` entry), read by `pubkeys.LastSchemeChangeAsOf` for the spare-replacement spacing (see "Block header commitments"); a failed read, a length not a multiple of 9 or a kind outside 1..4 is `pubkeys.ErrRegistryRead`; part of `SchemeRecordsReadable`; trimmed on rewind and by start-up's registry rollback beside `PB`/`PS` in `trimSchemeRecordsAbove`, `pubkeys.DropSchemeChangesAbove`), `FK` (kept suffix, node-local: the blocks a fork rewind removed, `FK`+`META` the record, `FK`+height a block; re-applied if the adopted branch does not pass the old height within `services.ForkAdoptionWindow`, dropped once it does - our block at the height to pass is the adopted branch's, or our chain is longer than the old tip; a read fault keeps the record and the hold, as a local fault; a fork rewind that cannot read the record refuses, touching nothing, and a rewind that adopts nothing goes on with a `WARNING:` and leaves it (DEVNET-02); `services/forkSuffix.go`, audit 2026-12-04 H2).

Native values use `NV` followed by a type byte and its key. Types 0x01–0x08 commit the account, recovery bind, delegated account, staking position, DEX pool, provider shares, supply totals and scheme breaks respectively. Type 0x40 stores local history counters and 0x41 escrow credits (RPC `CRED`). Types 0x80–0x84 index due policies, expiring binds, young locks, operator candidates and pacing expiry. The journal covers local records too. `NT` holds native tree nodes and `NW` the bounded historical view inputs and supply totals. Transaction and staking history use `HS`, `HR` and `HK` with journalled counters. No per-height account maps, per-block staking detail rows, folding pass or LAST metadata are needed.

State and persist points. Live commits, sync batch boundaries, kept-suffix checkpoints and genesis call `blocks.PersistStateOrDie`. One batch writes changed native and EVM values, tree nodes, both roots, the undo journal, historical view and the final `SC` marker. Reads and ineffective setters leave stored bytes alone. A stake change cuts the maturity schedule and a policy or commitment operation clears voided pending state. Each committed key exists exactly when its record differs from the canonical default. A sender with a staking entry can qualify even with a zero liquid balance, subject to the transaction's fee rule.

A read failure during application is a local storage fault. A failed live block discards its unpersisted writes. A failed batch write stops the node with “FATAL: persisting the state at height N failed”. On SIGINT or SIGTERM `cmd/mining` takes `common.BlockMutex` before it closes the merkle tree and the database (DEVNET-01): a block or sync batch being applied or persisted finishes first (a batch of up to 21 blocks can outlast systemd's default 90 s stop timeout; the kill then acts as a crash, and the next start continues from the last persist point) and no later one starts; a second signal stops the process at once. `RewindState` checks the target marker and journal chain before undo, verifies the resulting roots and reloads the mirrors. Startup reads `EM` and a bounded set of native records. Tests can install `UseMemStateBackendForTest`. Acquire BlockMutex, StateMutex, the account mirror lock and the store lock in that order. The pubkey registry fails the same way (stage 3A, X-3): every `pubkeys` reader reads through `database.GetOptional` and answers found / not found / error - a failed read, or a record that exists and does not decode (a `PR` record not 8 or 9 bytes long or with a mask outside 1..3, a `PB` length not a multiple of 9, a bad `PS` entry, a key list whose length is not a multiple of 21), is an error wrapping `pubkeys.ErrRegistryRead`, never "not registered", "genesis key, never voidable" or "no break" (it used to be, which could make a node accept a block signed by a voided key); "not found" stays an answer (`ErrKeyNotFound`). The writers (`RecordSchemeBreak`, `RecordRetiredScheme`, the `Drop*Above` pair, `registerPubKey`, the key-list removal, the `PJ` journal undo) read first and write nothing after a failed read. Verification and the registry reads that feed application (`Verify`/`VerifyAsOf`, `VerifyNonce*`, proof and attestation authentication, the quorum checks, `signerSlots`, `opensAccount`, `ProofCounts`, `RegisteredKeyID`) turn that error into the same `stateDB.StorageError` panic (`transactionsDefinition.RaiseRegistryFault`), so their bool results keep meaning "the rule holds", and every entry point runs under `blocks.GuardLocalFault` (or application's recover) and treats it as no verdict: block application, the live `bl` handler and the sync verify pass and batch - not applied, state at the parent, nothing marked bad, nobody charged; nonce receipt - dropped, not charged, neither hash nor replay slot recorded (`ProofCounts` runs before the slot is claimed, ruling R2); `admitToPool`, `admitSolicited`, `intrinsicVerifyFailure` - `refusedLocalFault`, not intrinsic; a `bx` body - stored provisional (see the sync bodies below); the fork gate, `linkedHeader`, `verifiedAheadTop` - `forkRefused` or not linked, nothing armed; the producer filters, `PruneDead*`, `AuthorizedOracleProofs`/`AuthorizedAttestations` - the item held back, never evicted (one log line a minute); `services.SigningSlotChecked`, nonce and block creation - nothing signed that round (`services.ErrSigningKeyUnreadable`); `bt` - nothing served; RPC `PUBA` - the reply `{"error":"the node could not read its key registry - try again"}`, which `wallet.ParsePUBA` turns into the error "node did not answer which keys are registered - try again" wherever a front end plans from PUBA (no opening is built on it; the web UI key-info view also reports an HTTP error); `cmd/registerPubKey` stops; genesis creation's signature checks run under `GuardLocalFault` (stage 3B, `genesis.guardedVerify`): the node stops with `genesis: cannot read the key registry while verifying ... - the node stops; check the disk and start it again`, and `genesisTool` returns the error. An entry point missed would crash on a disk fault (fail-stop), never give a wrong verdict (`TestRegistryFaultAtEveryBlocksEntryPoint`, `TestRegistryFaultAtEveryServiceEntryPoint`). A registry fault that persists into the reset to the parent ends in the rewind's own fatal stop, one message (ruling R12: `UnregisterPubKeysAboveHeight` checks `pubkeys.SchemeRecordsReadable` before dropping anything). Block application writes the key registry before the block and its persist point are stored, so such a stop (or any fatal stop in between) can leave records of a block this node never kept: whatever height start-up continues from - a consistent tip, a start-up rewind's target, genesis alone - it first undoes every registry record above it, registrations, `PB`, `PS` and `PC` (stage 3E), through the `PJ` journal (`services.undoRegistryAbove`, `blocks.ReconcileLegacyRegistrations(h, ...)`, final review I-1; stage 3B: the `PB`/`PS`/`PC` records above h, then the journal's heights h+1..`PJ`+`TOP` one by one - nothing when TOP <= h -, the whole journal when TOP is absent (a database from before 3B, once) or more than `journalPerHeightScanLimit` (2048) above h, then the one-time `PJ/D1` migration below, and then TOP is lowered to h; nothing above writes nothing), before the tip's schemes, the wallet, the pools or a service read it; a failed read there stops start-up (`errRegistryRollback`) - never a start on a registry it could not clean. Two one-time migrations complete there, each marked done by a key holding the byte 1: `PJ/D1` (`blocks.migrateLegacyKeys`, for registrations an older writer left without a journal entry) gives every stored key (`PM`) without a `PR` record at or below h its provenance - a key genesis.json registers (`genesis.RegisteredKeyOwners`, the file checked against block 0's config digest) gets height 0, any other is undone - and stops start-up instead when such a key appears in a transaction of a stored block ("restore from a verified checkpoint") or has no `PR` record while the journal shows no interrupted write above h ("verify its provenance before migrating this database"); `PJ/I1` (in `undoRegistryAbove`, after it) deletes every `IX` mark above h, which an older node wrote before storing its block. A malformed marker or `IX` record, a read fault or a failed write there stops start-up too (`errRegistryRollback`). RPC views drop the clean reads they cached (`DropCleanReads`) and never `Discard` the open window. EXTCODEHASH follows the Merge rule (fix round 1, ruling I3): `StateAccount.GetCodeHash` answers 0 for an address that does not exist in the EIP-161 sense, keccak256("") for an existing account without code (a funded EOA, an account with a nonce, a contract that deployed empty code) and the code's Keccak otherwise; the record keeps a zero code hash for "no code", so record bytes and roots do not depend on the rule.

EVM state tree, records, failure policy and known limits (stage 2D, consensus from height 0, no migration; design `docs/superpowers/specs/2026-12-06-stage2d-evm-state-design.md`). Each contract's storage is a compact sparse Merkle tree over `H(slot key)` (Blake2b-256, leaf and inner nodes domain-tagged, `StorageTreeTags`/`ContractTreeTags`, empty = 32 zero bytes, a single-leaf subtree collapses to its leaf at any depth, a zero value is a delete) and the contract tree maps each address to `stateDB.RecordHash(nonce, codeHash, storageRoot, tokenHash)`; the rules are written once in `core/stateDB/smt.go`, `ReferenceRoot` (`smt_reference.go`) is the naive definition the incremental code is fuzzed against (`FuzzTreeAgainstReference`, `TestStateOpsMatchReference`), and `core/stateDB/testdata/smt_vectors.json` is the FROZEN vector file (`TestVectors`; regenerate only with `-update-smt-vectors`, and only for a deliberate consensus change). Balances are the native accounts (`account.GetBalance`), not EVM state. A record (`ER`) holds nonce, code hash, storage root and the token registration; existence rule: a record with nonce 0, no code, empty storage and no token is the default and has no `ER` key and no leaf (`TestExistenceRule`, `TestDefaultRecordHasNoKey`), so `Exist`/`Empty` answer from the record, a CALL to a precompile or a fresh address writes nothing, and an `EC` key exists iff a record names its code hash (code is set once per address, persisted code is never replaced).  `Store.SetCode`'s refusal to replace persisted code (unreachable from block execution) logs its own line naming the contract and "a caller bug". SELFDESTRUCT (EIP-6780, `StateAccount.FinaliseTx`) only moves the balance, except for an address created in the same transaction (`createdInTx`): its nonce, code and slots written by that transaction are removed and its record returns to the default (`TestCreateAndDestroyInOneTransaction`, `TestSelfDestructKeepsOlderContract`). A contract naming ITSELF beneficiary keeps its balance (`opSelfdestruct` moves nothing), even when created in the same transaction - Ethereum burns it there; here it is supply-neutral, the coins stay at the address (`TestSelfDestructToSelfInCreationKeepsBalance`). After a stop, (a) Read the stop in `~/.qwid/logs/stops.log` (its FATAL line and the 200 lines before it; the daily parts may have rotated it out). Restart, and run `EVM state tree, records, failure policy and known limits (stage 2D, consensus from height 0, no migration; design `docs/superpowers/specs/2026-12-06-stage2d-evm-state-design.md`). Each contract's storage is a compact sparse Merkle tree over `H(slot key)` (Blake2b-256, leaf and inner nodes domain-tagged, `StorageTreeTags`/`ContractTreeTags`, empty = 32 zero bytes, a single-leaf subtree collapses to its leaf at any depth, a zero value is a delete) and the contract tree maps each address to `stateDB.RecordHash(nonce, codeHash, storageRoot, tokenHash)`; the rules are written once in `core/stateDB/smt.go`, `ReferenceRoot` (`smt_reference.go`) is the naive definition the incremental code is fuzzed against (`FuzzTreeAgainstReference`, `TestStateOpsMatchReference`), and `core/stateDB/testdata/smt_vectors.json` is the FROZEN vector file (`TestVectors`; regenerate only with `-update-smt-vectors`, and only for a deliberate consensus change). Balances are the native accounts (`account.GetBalance`), not EVM state. A record (`ER`) holds nonce, code hash, storage root and the token registration; existence rule: a record with nonce 0, no code, empty storage and no token is the default and has no `ER` key and no leaf (`TestExistenceRule`, `TestDefaultRecordHasNoKey`), so `Exist`/`Empty` answer from the record, a CALL to a precompile or a fresh address writes nothing, and an `EC` key exists iff a record names its code hash (code is set once per address, persisted code is never replaced).  `Store.SetCode`'s refusal to replace persisted code (unreachable from block execution) logs its own line naming the contract and "a caller bug". SELFDESTRUCT (EIP-6780, `StateAccount.FinaliseTx`) only moves the balance, except for an address created in the same transaction (`createdInTx`): its nonce, code and slots written by that transaction are removed and its record returns to the default (`TestCreateAndDestroyInOneTransaction`, `TestSelfDestructKeepsOlderContract`). A contract naming ITSELF beneficiary keeps its balance (`opSelfdestruct` moves nothing), even when created in the same transaction - Ethereum burns it there; here it is supply-neutral, the coins stay at the address (`TestSelfDestructToSelfInCreationKeepsBalance`). After a stop, (a) restart after a failed persist or rewind and run `go run ./cmd/checkState` offline if it repeats. (b) On journal damage run the checker with journal replay. Exit 1 means incomplete: investigate storage and access. Exit 2 identifies corruption: restore a sound database backup or resync the blockchain database, preserving wallets. (c) On an unusable store, check the disk and restart. (d) After interrupted genesis with no SC+0, recreate the blockchain database from the signed genesis. A database without block 0's height index (`BH`+0) that still holds a persist point (E >= 0), `SC` markers or stored blocks (`BH`, `BI`) stops start-up at once and runs no genesis over it (`errGenesisBlockMissing`, HOSTSUPPLY-09): restore it from a backup, or delete the blockchain database (not the wallets) and resync; one holding only what an interrupted first genesis writes (bodies, key-registry records) runs genesis again. (e) A target below F requires manual resync. (f) After StateResetFatal, restart at the durable tip and follow (a) on recurrence. (g) A state commit marker naming another block than the block index holds at its height (HOSTSUPPLY-08) stops start-up: `state commit marker disagrees with durable roots at height N: its marker names block X, the block index holds Y - the node stops. Run go run ./cmd/checkState ...`; checkState reports it as a finding (`state commit marker at N names block X, the block index holds Y`, exit 2; a marker whose height has no `BH` record is `missing record`): restore a sound backup, or delete the blockchain database (not the wallets) and resync. A database written before HOSTSUPPLY-08 (32-byte markers, the root alone) stops start-up at the first marker it reads: `... the marker names no block (written by an older node): this database cannot be used - delete the blockchain database (not the wallets) and resync`; checkState reports `state commit marker at N has 32 bytes, want 64`. Implicit views (token registration and DEX balance reads) are metered: `common.ImplicitViewGas` (50,000) each, the declared floor carries the reserve (`Transaction.ImplicitViewReserve`), they run on the applied block's context and are reverted on every exit. `cmd/checkState` and `scanChain` are the offline tools above. Measured (Task 7, `TestRootCostIndependentOfTotalSlots`): a block touching 10 slots costs about 2x the hashes and EN reads at 10^6 total slots as at 10^3, so the EVM root is O(changed slots x log); native root measurements follow below. Known limits (the figures are the design's modelled worst case, not measured): a rewind costs the hashes of what it undoes (up to `MaxForkRewindDepth` blocks of changes, tens of seconds in the worst case); the worst-case journal is ~13 GB per retention window and the worst-case sync batch ~270 MB, only under a sustained maximum-gas attack; state growth is priced by the gas schedule only (a new slot is ~250 B of permanent disk on every node for 22,100 gas, EVM-09, not changed); there is no deep rewind - a target below F (older than `SnapshotRetentionBlocks`, ~12 h) is refused and the node needs a manual resync; an older contract's code and storage cannot be removed (SELFDESTRUCT only moves the balance, EIP-6780); a block holds ~439 DEX orders instead of ~620; hash-path grinding (2^k hashes buy k extra levels on one path, once); `StateMutex` is held for the root and the persist commit, so RPC views wait for it. Worst-case block time per gas class (stage 3E section 10, EVM-09; `QWID_HEAVY_TESTS=1 go test ./blocks -run TestWorstCaseBlockSeconds -v`, not consensus: each class fills a 150,000,000-gas block through the block path - `EvaluateSCForBlock` + `PersistState` on RocksDB with a 10^6-slot contract; measured after the MODEXP repricing on an AMD Ryzen 9 7900X, 24 cores, Go 1.26.11, with the OS page cache WARM - a node whose state is not in RAM is slower, a slower machine scales accordingly), seconds per block: CALL of distinct cold 24 KiB contracts that JUMP to a late JUMPDEST (full JUMPDEST analysis per call) 2.34 - the slowest; BN256 pairing 1.91; MODEXP 32/4/32 at the 500 floor 1.49 (the slowest MODEXP shape; 8/1024/8 fell from 6.84 to 0.08); EXTCODESIZE cold 1.44; CALL cold 1.43; BLAKE2F 1.07; KECCAK256 over 1 MiB 0.98; SSTORE overwrite 0.76; EXTCODECOPY cold 0.73; every other class (SHA256, RIPEMD160, LOG4, SLOAD/SSTORE new, CREATE/CREATE2 of 49,152-byte initcode, oracle precompiles, cold BALANCE) under 0.6. The cold-cache CALL run took 6.468 s at 150M gas on the reference Ryzen 9 7900X. The warm-cache figures above do not bound cold execution. The benchmark fails if a class fills less than 99% of its gas or a MODEXP class is slower than the slowest other class (the repricing's acceptance). `MaxGasUsagePerBlock` stays 150,000,000 (owner's decision). Which machine applies such a block in time, the open owner decision on the criterion (the reference machine's 6.468 s cold fails "cold within half the interval") and the operator's check, `scripts/check-node-machine.sh`: docs/node-requirements.md (OPS-14).

### Block header commitments

The signed header commits the body and the state after the parent block. `blocks.ComputeStateRoot()` computes `H(bytes("native") || bytes(nativeRoot) || bytes("evm") || bytes(evmRoot))`. The delegated records commit eligibility, operator and accumulator data. Staking entries commit stake, locks, rewards and the individual maturity schedule. Genesis stake matures immediately. Operator of a delegated account (stage 2C, GOV-02,
`account/operator.go`): stored state, never recomputed by a reader. At the end
of every block (`blocks.applyOperatorChanges`, in `endOfBlockMaintenance`
after `applyRecoveryMaintenance`, so on every apply path and before the state
commit; genesis: `ApplyGenesisOperatorChanges`) the accounts the block staked, unstaked or locked into record their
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
height)` - judged in integers against the block's difficulty d and its
attestation bonus q (0..`common.AttestationBonusResolution` = 1000, below): with
e = 1280 - d/10 (Go int32 division) the ticket num wins iff num = 0, or e >= 0
and num^10 x 1000^10 <= 2^e x (1000 + q)^10 (`blocks.validProofWithBonus`,
big.Int; q = 0 is the plain rule `validProof`, q = 1000 doubles the threshold,
x4/3 win probability). Nothing the producer chooses (signature, RandCommit, reward
share, transactions, embedded proofs) enters it, nor the operator (stage 2C,
GOV-03: another operator address was another draw): one ticket per delegated
account per second. `BlockHeaderHash` and `BlockHash` exclude the header signature. A
producer stamps the earliest winning second of the last 5 s, never a future one
(`blocks.WinningSecond(parent, delegated, height, from, to, q, d)`: the
candidate's settled q and the one difficulty `NextDifficulty` gives the height,
the same for every second); its delegated account needs the node minimum staked
for `MinNumberOfBlocksInStake` blocks (`ProducerStakeMatured`). Matured stake is
floored PER STAKING ENTRY (stage 3E section 0, consensus from genesis;
`account.maturedStakeOf`, the one function behind `ProducerStakeMatured`,
`MaturedStakeInDelegatedAccount`, `StakingSnapshot.MaturedStakeInDelegatedAccount`,
`IsAttester` and the staking view's `Matured`): the sum over the entries e of
max(0, `StakedBalance`_e - the positive deposits of e in the window
(parent height - `MinNumberOfBlocksInStake`, parent height]), the deposits
`MaturityWindowDeposits` commits - inputs and state root unchanged. A
third-party lock (`StakeLockedFor`) records its deposit in the RECIPIENT's entry
without moving its `LastStakeHeight` (exempt from pacing, else a lock every 36
blocks would stop the owner from ever unstaking), so a lock released after one
block and unstaked at once left a deposit with no balance behind it, and summed
over all entries it lowered the whole delegated account's matured stake for 36
blocks - on a one-validator chain holding exactly the node minimum no producer
was left and the chain halted for good, for two fees. Now such a deposit counts
zero for its own entry only (`TestThirdPartyLockUnstakeDoesNotUnmatureAccount`,
live and on a snapshot; `TestProducerStillMaturedAfterLockUnstake`). A chain
started before stage 3E (the live testnet until its next genesis) still has the
defect: keep every validator's stake ABOVE the node minimum by more than any
lock an outsider could place and unstake. A block's time
may be at most `MaxBlockForwardInTime` (15 s) ahead of the validator's clock on
EVERY path, sync included, from height 1 (`validateBlockTimestamp`; stage 3E: it
used to start at height 2, so a block 1 stamped in the future could hold block 2
back, `TestBlock1NotInFuture`); live nodes hold a block from the near future until
its second and leave one stamped more than 15 s ago to sync
(`nonceService.liveAdoption`; at most 16 held at once, one per height and delegated account - a further one is dropped and left to sync, `nonceService.holdLiveBlock`); the bodies a held block lists are kept from the D0 sweep until 30 s
past its second even if the pool releases them (`nonceService.holdLiveBlock`,
`transactionsPool.HoldBodies`, bounded to 4 x `MaxTransactionsPerBlock` hashes; only for a
hash list passing `blocks.ValidateBlockTxHashes`; a later block listing the same hash may move
its deadline forward, never past its first hold + `heldBodyMaxLifetime` (2 min), and a record
leaves only at a sweep). On the tip the block builds on (a held block is judged when it comes back at its second), the live `bl` handler runs `blocks.LiveProducerRefusal`'s two parts before applying (stage 3A, COORD-02; the four facts application judges, nothing else of `VerifyStakeDependent`, ruling R5): before `CheckBaseBlock`, `blocks.LiveProducerFacts` - the header signature as of the parent FIRST, then the delegated id, node minimum and operator `OperatorAt` (`producerOperatorRefusal`), then `IsTop128StakingNode` and `ProducerStakeMatured` (`producerEligibilityRefusal`); after it (stage 3E), `blocks.LiveLotteryRefusal` - the exact lottery: `SettleAttestations` and `CheckLotteryWeighted` with the settlement's q, on the facts' staking view - the helpers application itself calls, so a block refused here is one application refuses. A key that operates no eligible account thus never makes the node run `CheckBaseBlock`'s proof and attestation checks (R4-CONSENSUS-04); a block failing both a producer fact and `CheckBaseBlock` while declaring another state root is refused by the facts, uncharged. A refused block is not applied and causes no reset: a bad signature (`ErrLiveHeaderSignature`) charges the sender once with no state-root computation (ruling R16 - the signature check alone let any registered key pass, since the lottery does not name the operator); a producer refusal charges only when the block's declared state root equals ours (`blocks.VerifyStateRoot`, `ErrStateRootMismatch`; ruling R15) - another root means our state may have diverged: nobody is charged and a `WARNING:` is logged at most once a minute; a registry fault or an unreadable tip configuration is a local fault. A live block listing a provisional body (below) asks for it with `st` before it is tried (`nonceService.liveMissingBodies`). The sync batch runs the same judgement (`LiveProducerRefusal`, charged as above; `syncService.judgeBatchBlock`) on every block before applying it: on the block at our height+1 before it sets IsSyncing, on each later one after its parent was applied; a refusal stops the batch there and keeps the blocks applied before it (R2-NETWORK-01). Two blocks at one height on the same parent:
earlier second, then smaller ticket, then smaller hash (`BetterAtEqualHeight`);
sync rewinds one block to take a better competing tip. A fork rewind (sync's
equal-height and deeper-fork paths) passes a pre-rewind gate first (audit
2026-12-04 H2, `syncService.verifyCompetingBlock`/`strongerBranch`): the
competing block must pass `CheckBaseBlock` against OUR block index-1 (declared
difficulty, timestamp, body hash, RANDAO, proofs and attestations as of
index-1) and its producer must be eligible (`blocks.ProducerEligibleIn`) in the
parent state from `account.HistoricalView`. Check the returned `stateHeight` against the requested parent and the permitted gap. Under R23 the fork gate applies its binding attestation-signer check only when the view is at the exact parent height. The competing branch must beat ours through authentic
linked headers (`linkedHeader`: signature, link, merkle list, timestamp,
the controller's difficulty (`ValidDifficulty`; deferred for the lowest headers
of a deeper fork's run, below), lottery, and a producer eligible in our historical view
near the header's height-1, which stands in for the branch's state) above our
height, or as high with the fork block winning `BetterAtEqualHeight` against
ours. The common ancestor may lie at most `common.MaxForkRewindDepth` (=
`MaxStartupRewind`, 128 blocks, ~21 min) below our tip, or below the old tip
of a live kept record when that tip is higher; deeper forks are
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
re-targets the record (keeping the old tip's height to pass) when its common
ancestor lies at most `MaxForkRewindDepth` below that old tip, and is refused,
touching nothing, when the ancestor lies further below. A fork rewind
whose record cannot be stored - written, extended or re-targeted, or the
block hash and tip it needs read - is refused before anything is touched
(FORKCHOICE-01, `keepSuffixBeforeRewind`): the node stays on its chain, an
existing record stays as it was, the branch is not marked abandoned and
nobody is charged; a rewind that adopts nothing (start-up, a failed block)
drops the record instead and goes on. A branch given up
on that never delivered a block is refused for an hour (`IsAbandonedFork`);
one that was advancing is not. After a fork rewind the node holds its own production (stage 3A,
DEVNET-02, `services.ProductionHeld`, memory only): `ProducerMayTry` and the nonce service's
`mayEmitNonce` answer false - no own block and no own nonce, own attestations included (ruling R4) -
until our height reaches the height the kept record must pass, `common.CatchUpGrace` (20 s) passes
without a block of the branch applied (each one renews it; progress is seen when the hold is asked,
about once a second), 2 minutes after the rewind whatever happens, or the kept suffix is restored or
dropped; a refused rewind starts none, and the winner of the equal-height order never rewinds, so it
never holds.

Difficulty controller (stage 3E section 4, DEVNET-05/DEVNET-02, consensus from
genesis; `blocks/difficulty.go`): one difficulty per block, from the parent's
difficulty and ONE ancestor timestamp, never from the block's own second. T =
`common.BlockTimeInterval` (genesis `block_time_interval`, int64 in 1..3600;
10), compiled `DifficultyWindow` W = 4, `DifficultyGain` K = 4,
`DifficultyMaxStep` 120, `MinDifficulty` 500, `MaxDifficulty` 12,800 (the
largest d with e >= 0). Heights 1 and 2 keep the parent's difficulty (block 0's
time is the config's date); from h >= 3: w = min(4, h-2), span = ts(h-1) -
ts(h-1-w), step = K x (T x w - span) / w (int64, truncated toward zero), clamped
to +-120, and d_h = clamp(d_{h-1} + step, 500, 12,800) (`DifficultyAt`,
`ValidDifficulty`, `NextDifficulty(parent, times)`; integers only). At W = K = 4,
T = 10 the step is 40 - span: one unit (0.01 bit of threshold; the lottery reads
d/10, the remainder carries) per second the last four intervals deviate from
40 s, at most +36, clamped only downward. The floor: an account wins p(500) =
0.237 of its seconds, so "every account wins every second" cannot be reached; a
lone validator at the floor makes a block about every 4.2 s. Simulated
(`TestDifficultySimulation`, 20,000 blocks, equal validators, no bonus; skipped
under `-short`): mean 10.00 s for 1, 4 and 32 validators (median 7 s, p90
22-23 s, p99 46-49 s - block times stay geometric, only the MEAN is steered),
steady d about 816 / 1,286 / 1,998 (the design's estimate: about 820 + 240 x
log2(validators); observed in the end-to-end run, `audit/AUD5_3E_E2E_EVIDENCE.md`:
mean d 903 with one validator over heights 1-38 and 1,045 with two over 82-1005,
mean block 10.18 s / 9.98 s); after
half the validators leave or the stake doubles the test requires the mean of
blocks 41..140 back in [9.7, 10.3] s (averaged over 100 runs; the design's model
puts the settling at ~15-25 blocks);
ten slow blocks never take d below 500. `checkDeclaredDifficulty` runs in
`CheckBaseBlockWith(nb, lb, force, times)` right after the `PreviousHash` check,
BEFORE the lottery: a local fault reading an anchor is `difficulty anchor of
block N: ...` (`ErrLocalStorage`, no verdict), an anchor that is not on our
chain `difficulty of block N cannot be derived on this chain: ...`
(`blocks.ErrAnchorUnavailable`, never charged: on the fork gate it is
`forkRefused`, in the batch pass it stops the batch as a local fault does), a
mismatch `declared difficulty X does not match the expected difficulty Y`.
Anchors (`blocks.TimeSource`): `StoredTimes(parent)` - the parent must be our
stored block at its height, ancestors are then read by the hash each child
names (`BI` only, never through `BH`, so a rewind racing the read cannot hand
in another branch's timestamp), up to 4 cached per source - on the live `bl`
handler, the own candidate and the producer (`ProducerMayTry`,
`CreateBlockFromNonceMessage`; a failure is logged at most once a minute and no
block is tried, `noteProducerDifficultyFault`), kept-suffix re-application and
the fork gate (our index-1); `ChainTimes(run, below)` - the run, then `below` -
in the sync batch (the batch's earlier blocks above the stored block it starts
on, judged before any of it is stored, `TestBatchAnchorsBeforeStore`),
`verifiedAheadTop` (never defers, ruling R4) and `branchTipFrom` for a verified
fork. Deferral (design 4.2, ruling R4): in a deeper fork's run whose first block
does not sit on our chain (`forkDeeper` -> `evidenceFrom`, `below` = nil) the
anchors of the lowest headers lie on THEIR branch: at most the 4 headers above
the run's first one (which the gate judges itself) are linked with every check
but `ValidDifficulty` (`linkedDeferred`), only when their d lies within one step
of the parent's (`blocks.DifficultyWithinOneStep`: [max(500, pd-120), min(12800,
pd + min(120, 4 x (T-1)))], heights 1-2 equal to the parent's), and travel in
`branchEvidence.deferred`; when the fork request's answer joins the evidence,
`linkedHeader` re-judges each of them in full on the completed chain, the first
failure - or one still undecidable - cuts the carried tip below it, and a
failing carried anchor drops the carried evidence. Every state-moving decision
uses judged difficulty only (`strongerBranch` on the joined evidence, the
rewind after `forkVerified`, every adopted block through `CheckBaseBlock`), so
a made-up deferred difficulty never rewinds anything
(`TestMinorityNodeAdoptsHonestFork3Deep`, `TestDeferredDifficultyNeverRewinds`,
`TestVerifiedAheadNeverDefers`, `TestDeferredDifficultyIsBounded`). The cost: a
node can be made to send one fork header request per batch it serves.
FORKCHOICE-04 is unchanged: validators accept any winning second in (parent,
now + 15]; a producer may choose its timestamp among its winning seconds, which
moves only the next blocks' windows (at most -60 in total for +15 s).

Attestations by stake (stage 3E section 1, DELTA-02/DELTA-04, consensus from
genesis; replaces the per-slot split and the count-based bonus;
`blocks/attestations.go`). Operators of delegated accounts that cannot produce
sign nonces; `attestation_slots` (genesis, 1..255, absent = off) is the switch
and the cap on attestations per block (`AuthenticateAttestations` refuses
`len(atts) > common.AttestationSlots`, audit 2026-12-04 H3). For a block at h on
parent P every weight comes from ONE staking view of P's staking state
(`account.DelegatedView`, below), taken BEFORE the block's transactions apply:
m_n = matured stake of delegated account n (`view.Matured`, the per-entry floor
above); an account is an attester (`view.IsAttester(n, op)`) when it is not a
validator (`IsTop128StakingNode`), has an operator, and both its total and its
matured stake reach `common.MinStakingForAttester` (genesis
`min_staking_for_attester`, > 0 when slots > 0); E_all = the matured stake of
every validator and attester account (the producer's own included,
`view.EAll`), E_att = that of the attesters (`view.EAtt`). The counting set C =
the block's attestations `ProofCounts(tx, P)` accepts (second-signature rule,
paused-primary gate); one outside C stays valid in its block but is neither
counted nor paid (`TestNonCountingAttestationNeitherCountedNorPaid`). ONLY
attestations count: validators' oracle proofs no longer enter the bonus (owner
decision 1). A = the m_n of C; q = 0 when C is empty or E_all <= 0, else min(1000,
A x 1000 / E_all) (`attestationBonus`, `bits.Mul64`/`Div64`, floor). The reward
R = `account.GetReward(supply(P))`, the producer's share Pp = R x
`attestation_producer_per_mille` / 1000, S = R - Pp; each attestation of C is
paid floor(S x m_n / E_att) (`attestationPay`, 128-bit) to its account through
`distributeReward` (the signer as operator); minted = Pp + the pay, supply(B) =
supply(P) + minted. What the attester stake that did not attest would have
taken, and the rounding dust, is NOT minted; what `distributeReward` cannot pay
goes to the producer's share: an attester account emptied by the block itself
(still weighted and paid by its parent state, ruling R5), and an attester
account whose operator - the attestation's signer - holds no staking entry in
it after the block's transactions (the whole pay: `distributeReward` pays
nothing into an account whose operator has no entry there). The decision is one
value, `blocks.AttestationSettlement{Q, Payees, Minted}`: the precheck
(`CheckBaseBlock` -> `CheckLottery`, stateless, batched sync) grants q = 0
without attestations and q = 1000 with any - necessary for the exact rule, no
staking read; the binding check in `checkBlockAndTransferFunds` builds the view
after `VerifyStateRoot` and before the mutation mark, runs `BindAttestations`
(authentication, A4, `settle`) and the exact `CheckLotteryWeighted(B, P, q)` - a
failure is `ErrNothingApplied` (`TestExactLotteryFailureAppliesNothing`);
`CheckBlockTransfers(..., settlement)` checks supply(P) + Minted and
`ProcessBlockTransfers` -> `payBlockRewards(block, settlement)` pays it, never
from a staking read after the transactions (`TestWeightsReadBeforeTransactions`);
genesis passes `GenesisSettlement(reward)`, `internal/wiredchain`
`NoAttestationSettlement(parent)`; the live `bl` handler settles in
`LiveProducerRefusal`. The producer (`CreateBlockFromNonceMessage`) builds one
view on the tip, selects with `AuthorizedAttestations(view, atts, P, h,
producerID)` - the validator rules plus `ProofCounts`, sorted by m_n descending
then delegated id, taken while below the slots and within
`MaxAttestationBudgetBytes` (one that does not fit is skipped, the next tried) -
settles with `CandidateSettlement`, stamps `WinningSecond(..., q, d)` and writes
the supply from it; its own candidate is checked with `services.CheckOwnCandidate`
(fix plan 01 C5, node-local: under `common.BlockMutex`, while its parent is
still our stored tip, `blocks.CheckCandidate` runs `CheckBaseBlock` and block
application's prefix up to its mutating part, `judgeBeforeApply` - header
signature, state root, `BindAttestations`, the exact lottery, the producer
checks, `CheckBlockTransfers` - and requires the bound settlement to equal the
candidate's; refusals are `ErrCandidateBody`, `ErrCandidateTransfers` or
`ErrCandidateStale`, nothing is sent unchecked, and a body refusal rebuilds once
without oracle proofs and attestations, `services.CreateBareBlockFromNonceMessage`).
The header's scheme slots are decided (`ownSchemeVotes`, its own `BlockMutex`
section with the same tip check) BEFORE the attestations are selected, and
`AuthorizedAttestations(..., enc1, enc2)` verifies under those slots' names
(`blocks.AttestationSchemeNames`, the rule `AuthenticateAttestations` and the
lottery evidence use; fix plan 03, R4-CONSENSUS-01 (a)).
`ProducerMayTry` assumes q = 1000 while any attestation for the height is
stored (ruling R2: at worst a wasted attempt). Validators accept any order
inside the block. Parity: `TestProducerSettlementEqualsValidator`. Effects
(shipped testnet numbers: R = 41.4 QWD, Pp = 37.26, S = 4.14 QWD a block):
splitting attester stake over many accounts gains nothing (254 accounts of
1,000 QWD - the testnet minimum - are paid what one 254,000-QWD account is,
less at most 253 base units of rounding, and give q = floor(254,000 x 1000 /
1,254,000) = 202 against a 1,000,000-QWD validator); a producer that
leaves out a victim's attestation only lowers its own bonus; withholding
attester stake W from other producers buys at most (1 + W/E_all)^0.415 odds for
its owner's blocks at the cost of its pay in theirs. The first attesters of a
chain share all of S until others stake: a lone attester of X QWD earns 4.14 x
8,640 = 35,770 QWD a day - 35.8x its stake a day at the testnet's
`min_staking_for_attester` of 1,000 QWD (owner's choice, R6; 36% a day would
need 100,000 QWD) - until attester stake reaches about a ninth of the
validators'. `common.AttestationBonusDenominator` and the genesis field
`attestation_bonus_denominator` are gone; RPC `ENCR`'s chain-parameter tail
(`common.ChainParamsBytes`/`ApplyChainParams`) is 24 bytes - slots,
per-mille, attester minimum - so clients and node ship together.
The older attestation and difficulty spec (`docs/SPEC_attestation_difficulty.md`, not on this branch) is superseded by the stage 3E design, `docs/superpowers/specs/2026-12-07-stage3e-consensus-rules-design.md` (sections 0, 1 and 4), and this paragraph.

Lottery evidence. `CheckLottery` alone grants the precheck's q and trusts the
declared difficulty: never act on it without `CheckBaseBlock`. Before full
validation the node judges a header's lottery with `blocks.CheckLotteryEvidence`
instead (stage 3A, DELTA-03, node-local; stage 3E rules): `linkedHeader`
(so `verifiedAheadTop`, the branch comparison and the fork request's evidence)
and the fork gate's competing block. The body must hash to the header's
`BodyHash` and the header carry the block nonce; a ticket that wins with q = 0
is accepted with nothing authenticated; otherwise a bonus counts ONLY when the
staking snapshot it was given is AT the parent's height (controller decision 5;
on the nearest older one, up to `MinNumberOfBlocksInStake` below, ruling R23,
the header links only if it wins without bonus): over the ATTESTATIONS only, the
m_n of each distinct non-producer delegated account whose first fresh nonce is
signed by its attester on that snapshot (`StakingSnapshot.ViewAt(h).IsAttester`),
verifies under the parent's pause flags and the scheme names selected by genesis
(parent names for `consensus_rules: v2`, candidate names for legacy genesis)
against our registry as of min(parent height, our height) (ruling R14) and
counts (`ProofCountsAsOf`) is added to A, q_ev = `attestationBonus(A, E_all of
the snapshot)`, stopping as soon as the ticket wins - never more than the
binding rule on the same parent state (`TestEvidenceNoBonusOffParentSnapshot`,
`TestEvidenceNeverExceedsBindingOnParentSnapshot`); what cannot be judged on our
state counts 0. The fork gate also requires A4 on the snapshot of index-1
(`blocks.AuthorizeAttestationSignersIn`) - only when the snapshot read is AT
index-1; on an older one an attester whose role changed in the gap would refuse
an honest block for good, so A4 is skipped and the evidence, which then counts
no bonus, judges alone (ruling R23) - and the evidence for the competing block
itself (ruling R13); a failure there, or a local fault, is `forkRefused`, not
charged.

Per-block staking view (stage 3E section 2, DELTA-06, node-local; verdicts
unchanged): `account.DelegatedView` (`NewDelegatedView(s, height)`,
`LiveView(height)` under `StakingRWMutex.RLock`, `StakingSnapshot.ViewAt(height)`
for a snapshot) walks the staking entries once and answers, for ids 0..255,
the total, `OperatorAt`, the rank (one sort of all 256 totals, id 0 included,
ties by `StakeChangedAt` then id), validator / attester, `Matured`, E_all, E_att
and `EligibleStake`; `IsTop128StakingNode`, `IsEligibleDelegatedAccount`,
`GetStakedInEligibleDelegatedAccounts` and `IsAttester` answer from a fresh one.
Block application builds ONE per block (before the mutation mark) for A4, the
settlement and `VerifyStakeDependent`'s proof authorisation, price threshold and
vote quorums (`TestViewBuiltOncePerBlock`; it replaced up to ~510 staking walks
per block), the producer one per candidate, and only the nonce service memoises
one (`roleView`, on (height, `account.StakingGeneration()`), ruling R3). All
staking writes and mirror reloads bump the generation. A view uses at most 255 delegated records and their bounded maturity schedules.

Producers re-verify stored oracle proofs and attestations against the parent's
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
registrations and breaks. Replacement guards (stage 3E sections 5, 7 and 8,
consensus from genesis; one function, `blocks.checkEncryptionChangeShape(newBytes,
parent, primary, height)`, run by `checkEncryptionSlotChanges` - the
`CheckBaseBlock` precheck and the binding `VerifyEncryptionVotes` - and the
producer's `EncryptionChangeRefusal`; a pause or un-pause of the scheme in
force is not a replacement), in this order: (1) the new scheme must be in
`oqs.FixedLengthSignatureSchemes` (`errVariableLengthScheme`; below, "Dual
Signature System"); (2) the primary slot only: `length_public_key <=
common.MaxPrimaryPubKeyHandshakeBytes` (15,095: handshake msg1 is pub + 1,289
bytes since protocol 3G-1, which carries the key's scheme name) and public key + signature `<= common.MaxPrimarySchemeHandshakeBytes`
(15,215: msg2 is pub + sig + 1,169 bytes) within the 16,384-byte
`maxHandshakeFrame` (`blocks.PrimaryHandshakeBoundRefusal`,
`errPrimaryHandshakeBound`; genesis applies it to its default primary,
`genesisSchemesRefusal`); the consensus constants are tied to the handshake by
`tcpip`'s `TestHandshakeFitsPrimaryPubKeyBound` / `TestHandshakeFitsPrimarySchemeBound`
(each bound fits, one byte more does not), so a handshake change that shrinks
the room fails them. Refused as primary: cross-rsdp-128-fast, every
cross-rsdp/rsdpg 192/256 variant and every OV variant (README's table gives the primary fit of each roster scheme); the
spare is not bounded; (3) either slot, BY NAME since protocol 3G-1 ("Protocol 3G-1" below; the
length rule that follows in this paragraph is history): the new scheme's NAME must differ
from the replaced scheme's, the other slot's and every scheme's the chain
retired as of the parent (`blocks.usedSchemeNameRefusal`, `errUsedSchemeName`,
the `PS` names through `pubkeys.RetiredSchemeNamesAsOf`; a `PS` read fault is a
local fault); two schemes of one public-key length may follow each other and may sit in the two slots - the former operating rule "never vote a replacement by a scheme
of the same key length" is consensus, also for A -> B -> A' chains (stage 2B
known limit (5) closed); colliding families never replace one another
(Dilithium2/ML-DSA-44, Dilithium3/ML-DSA-65, Dilithium5/ML-DSA-87, the CROSS
variants of one family and level, OV-x-pkc/OV-x-pkc-skc; MAYO variants all
differ), so Dilithium -> ML-DSA at one level is impossible on a chain that ever
ran Dilithium (`TestCollidingFamiliesRefuseEachOther`,
`TestReplacementWithRetiredKeyLengthRefused`); then a scheme outside the roster `oqs.ProtocolSchemes` (an OV variant) is refused in either slot (`errExcludedScheme`); (4) spacing of spare
replacements (KEYS-10 part 2, owner decision 3): a block at h that REPLACES
THE SPARE is refused when c = `pubkeys.LastSchemeChangeAsOf(h-1)` (the latest
scheme change of any kind up to the parent, from the `PC` record; 0 when none,
genesis schemes are no change) is > 0 and h - c < `common.SchemeChangeSpacingBlocks`
(= `RecoveryCommitMaturityBlocks`, 60,480, ~1 week;
`blocks.ErrSpareReplacementSpaced`, "spare replacement too soon after the
previous scheme change"); a primary pause, a primary replacement and an
un-pause are never spaced. `PB`/`PS` miss the un-pause, which is what must be
visible: the primary keys the spare vouched for after a primary replacement
are registered before it, so a week after it they have matured. In batched
sync the precheck's `PC` may miss earlier batch blocks and refuses less, never
more; a `PC` read fault is a local fault (`TestSpareReplacementSpacing`,
`TestPCRecordTrimmedLikePB`, `TestRewindAcrossSpareReplacementRestoresSpacing`).
No deadlock: only one change kind is ever refused, each refusal lapses M
blocks after the last change (`TestSchemeStatesKeepALegalChange`). Residual
(recon 8): a primary PAUSE within a week after a spare replacement still voids
the new spare keys the primary vouched for (mask 1); identities without a
matured recovery commitment have no exit for those keys. Oracle data must be exactly
the values of the embedded proofs. Producers embed only proofs whose signer
operates its delegated account at the block's height
(`blocks.AuthorizedOracleProofs`, `operatorOfBlockAt`): an operator change
taking effect would otherwise leave a stale proof in every candidate and
halt the chain. A price that cannot be established (proofs
carry at most 2/3 of the stake, or no price has the majority below) is the parent's carried forward, never 0 (`oracles.ErrPriceNotEstablished`; data that does not parse refuses the block). Contracts executing in a block read, through the 0x100
precompile, the price its PARENT established (`Block.withContractPrice`, set by
`EvaluateSmartContracts(bl, lastBlock)`; F-CONS-02): the producer decides
whether its own block updates the price and orders its transactions. RPC views
on a stored block see that block's own price. From block 100,000 (`oracles.NoPriceFrom`, consensus, set by height like `blocks.PolicyFeeActivation` and like it outside the protocol constants) a block's price is 0 whatever its proofs submit, since QWD is not traded; blocks below carry a fixed 0.1 USD, nodes submit none and start no feed, and a listing needs a release that sets the height a price starts at (`oracles.BlockPrice`, one rule for producer and validator). Where there is a price: The price is the submitted price with more than half of the ELIGIBLE stake T
at or below it and more than half of T at or above it - the lowest price L with
2 x W(<= L) > T, established only when 2 x (E - W(< L)) > T, E the embedded
stake (`oracles.PriceFromData`/`majorityPrice`, R2-SALE-07, protocol 3F-3;
one rule for the producer and `VerifyPriceOracle`; an exact half split sets no
price, where the midpoint used to be taken) - weighed by stake (audit 2026-11-12
F-CONS-02: each delegated account no longer counts once, which let a few
minimum-stake accounts set the price) and measured against T, not the embedded
stake: the median of what a producer chose to embed let one holding just over a
third of T set the price. Setting a price outside every honest report now takes
more than half of T. Freezing it takes less, as before: a minority withholding a
third of T or more (offline, not reporting, or proofs that do not count under
`ProofCounts`) keeps every block below the 2/3 bar, and one holding half of T
that reports another price leaves no majority - either way every block, not only
its own, carries the parent's price (price review Low-2).
A dispersed market feed would often freeze the price: a live feed needs a common
price grid before it is enabled (fix plan 04, owner question 5).

From `blocks.policyFeeActivation` (100,000) on, consensus without a new genesis, an account's seeds are a chain
fixed in advance (`blocks/randao_chain.go`, report of 2026-12-31; `docs/oracle-randomness-limitation.md`): `RandaoStepOf`
says whether a block chooses a chain (no reveal), waits (`randaoMaturity` 60 blocks: no reveal, `RandCommit` unchanged)
or reveals the next seed, which must itself be its `RandCommit`; `RandCommitHeight` is then the height the chain was
chosen at, and a chain ends with its account's period of `RandaoCommitExpiry` blocks (`randaoPeriod`, spread by account).
Before, the producer of two blocks in a row could try seeds until it won every later block. The rest of this
paragraph is the rule below that height, except the mix, RAND and the clearing at a promotion, which stay.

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
and the replay records (`services.RegisterRewindHook` / `NotifyRewind`; AUD-M10) - after a receipt in progress has saved: a receipt holds `services.HoldNonceRecords` from reading our tip to its save and the rewind's `DropAbandonedNonceRecords` waits for it (M10); it assembles a candidate only
when it holds a winning second (`services.ProducerMayTry`). Transaction-topic
messages are cut to `MaxTxMessageBytes` (12 MB) by the sender
(`transactionServices.GenerateTransactionMsgs`) and the topic's frame cap is
`MaxMsgSizeTx` (16 MB + 64 KB), no longer the global 151 MB. Produced blocks travel on the nonce topic, whose cap `MaxMsgSizeNonce` counts the transaction hashes plus `MaxOracleProofBudgetBytes` (4 MB) for the embedded oracle proofs; producers rank the authorised proofs - which carry the scheme votes and prices - by their delegated account's matured stake (descending), then delegated id, then proof bytes, and `blocks.FitOracleProofs` keeps that order within the budget (`AuthorizedOracleProofs`); a proof for height H is verified under block H-1's schemes (`sigNamesAtProofHeight`), and a block whose proofs exceed it is invalid (`oracleProofBudgetError`, first check of `AuthenticateOracleProofs`, so on the live and sync paths). Each proof is also at most `blocks.MaxOracleProofSize` (1 MiB) in both - no longer only in the block decoder (GENESIS-04); attestations keep the decoder's per-item cap, and their own budget (`MaxAttestationBudgetBytes`, 512 KiB, `attestationBudgetError`) is below it. That budget, not `attestation_slots`, bounds the attestations of a block once the schemes' signatures are large, and the spare's signature length is not bounded (R4-CONSENSUS-03): a maximal attestation is about 426 bytes plus both signatures (1,278 under the defaults) and floor(524,284 / (its size + 4)) fit - 408 under the defaults, 6 with a cross-rsdp-256-fast spare, 5 at the largest pair a vote can reach (cross-rsdp-128-small primary, cross-rsdp-256-fast spare); the producer leaves the rest out (`AuthorizedAttestations`), which lowers q, never validity. A panic in an RPC
handler becomes an error reply (`serverrpc.safeDispatch`). Contract views for
wallets (RPC `GTBL`, `VIEW`) run through `blocks.RPCViewAt` (its unexported `viewForRPC` is the only other entry; it takes `common.BlockMutex` with TryLock, so a view never runs during a block's application, and answers busy while a due periodic sweep waits for that mutex - `transactionsPool.SweepWaiting`, R2-KEYSEVM-04 - so a stream of views cannot starve the sweep)
(audit 2026-12-05 WEB-05/EVM-01): `common.RPCViewGasLimit` (1M) gas, every
journalled change and the transient state reverted on every exit, and at most
`common.RPCViewConcurrency` (2) running or waiting for `StateMutex` - a further
one is answered `common.RPCViewBusyReply` at once, which clients show as "busy",
never as a zero balance. A revert's message (`Error(string)`, `Panic(uint256)`; `blocks.RevertReason`: one line, printable, at most 256 bytes) is recorded with the transaction (`execution reverted: <message>`, in `OutputLogs`, outside the hash and the state root; the error that decides about the block is unchanged) and shown by `VIEW` and by the API's `executionReason`. RPC `CVEW` (no wallet, in `ConnectionsWithoutVerification`; `blocks.ReadContract`, `rpc/contractreply`): contract(20) ‖ calldata (at most 65,536 bytes), run as `VIEW` is on the tip; reply `CV` ‖ status (0 ok, 1 reverted, 2 other EVM failure) ‖ height ‖ gas used (8 bytes little-endian each) ‖ returned bytes or, for 2, a text; anything else (busy, `CVEW: ...`, a node fault) is a non-answer. RPC `SIMU` (likewise; `blocks.SimulateTransaction`): sender(20) ‖ recipient(20, zero = deployment) ‖ amount ‖ nonce (8 bytes little-endian each) ‖ data, run as the next block would with the real sender and value, on an EVM of its own, everything undone (balances in a view copy, `finishExecution` never called); reply `SM` in the same form, its gas the figure to declare, proven by a run at exactly it (at most 3 runs). It holds `common.BlockMutex` (so one at a time), `StateMutex` for one run, stops when a block waits or after 2 s, and answers status 2 where a block would run no contract (escrow, multisig, no account). The public API serves both as `POST /v1/contracts/{address}/read` and `/v1/contracts/simulate`, one call at a time, off with `-contract-reads=false`. A `VIEW` whose run fails (reverted, out of gas) is answered with a reply starting `common.RPCViewErrorPrefix`, which the web UI and Qt show as an error - never success with empty output (AUD5-FINAL). The views block application makes on its own - a token-shaped deployment's `name()`, `symbol()`, `decimals()`, a DEX order's two `balanceOf()` - run through `blocks.implicitView` (stage 2D, EVM-02; `GetViewFunctionReturns` is gone): exactly `common.ImplicitViewGas` (50,000) each, reserved in the declared floor (see Gas below), everything journalled reverted and the transient state reset on every exit, in the block being applied (its number, time and PREVRANDAO, the parent's price; `blocks.GetBalance(coin, owner, bl)` reads no block from the database). A view that errs or runs out of gas is a skip: the token is not registered, the DEX order is skipped (fee paid) - never a block error. A `balanceOf` return is a balance only as a 32-byte word holding an int64 (`common.Int64FromSCWord`); an EMPTY return, like a short one, is a failed view (the order is skipped), never a balance of 0. Wallet displays of RPC `GTBL` (Qt, web UI, website) likewise accept only a 32-byte reply and otherwise show "token balance unavailable". RPC `GTBL` views only a registered token (WEB-05): the contract is looked up with `blocks.PersistedToken` (the last persist point, no mutex) before the view takes a slot, and anything else is answered `GTBL: <address> is not a registered token` (a read fault: `GTBL: the node could not read its token registry - try again`) - both shown as "token balance unavailable".
The website limits `/api/dex/info` to 30 a minute per account
(`DexViewRateLimit`). `/api/account` is limited to 60 a minute per account (`AccountViewRateLimit`), and the STAT and VALS replies the account views read are shared for one block interval (`keyactions.ReplyCache`; website, web UI, Qt VALS). `/api/history`, `/api/pending` and `/api/dex/tokens` count against that limit too; `/api/history` (about 100 node calls a view) also takes at most 3 a minute per account and 300 a minute site-wide (`HistoryRateLimit`, 429 with `Retry-After`), and one bare PEND reply is shared site-wide for one block interval, decoded once and filtered per session (WEB-06). These four read routes (`handlers.NodeViewRoutes`, with `/api/dex/info`) open only for an established account - address confirmed, or an account from before email registration - and refuse any other with 403 before any node call (`accountEstablished`, R2-WEB-03). An opening's in-flight placeholder is set and cleared under `openingMu`; its node calls run outside it, so one identity's opening never waits for another's, a second request of the same identity sends nothing while it is in flight, and a failed send leaves no record (`openOnce`, WEB-13). The opening's hash and height go into `users.json` (`opening_tx_hash`/`opening_tx_height`) before it is sent, and no second opening is sent while `DETS` finds it pooled or included, or, with no inclusion, until no fork rewind can bring back a block including it - more than `MaxTransactionAgeBlocks + MaxForkRewindDepth` (8,768) blocks after its height (`common.NeverIncludable`: no block more than `MaxForkRewindDepth` below the highest tip of a live kept record comes back, and RPC `TIPS` - the height and the rewind sequence - is read before the status and again after it; a changed or odd sequence, a height that fell, or a node that does not answer `TIPS` is indeterminate and keeps the record; the saleBot's halt rule); a definite refusal clears the record only while it still names the opening that was refused (WEB-14, `pendingOpening`). The record is the session's account's - a released account's under its released id - and an opening is sent only when that account holds the wallet's address; `RecordOpening` writes only while that account still has the generation, address and opening hash checked before the node was read, and refuses an empty or unknown name, so no opening is sent without its record and a name registered again is left untouched. Website rate limits (audit 2026-12-09 WEB-02/WEB-03, `cmd/website/handlers/ratelimit.go`) are sliding-window counters keyed on the account (`a:` + 32 hex of SHA-256 of the login name, `accountKey`) or the source (`internal/clientip.Keys`: an IPv4 address, or an IPv6 /64 at the route limit and its /48 at four times it; under `TRUST_PROXY` every `X-Forwarded-For` line is read, `clientip.FromRequest`); money routes (`FinancialRateLimit`) take 20 a minute per account and per source; a login name over 254 bytes gets the generic 401 before any table, lock or KDF; each table holds at most 50,000 keys and, full of live keys, refuses a new key with 429 "Too many new visitors" (fails closed) while tracked keys go on; one source range (IPv6 /32, IPv4 /16) holds at most 1/64 of a table, here and in the explorer's API and contact tables, as in `cmd/api` (`clientip.KeyRange`); one sweep covers every limiter (`newRateLimiter`). Login allows 10 attempts per 10 minutes per /64 (40 per /48), registration 5 (20). Trusted devices (WEB-01, `cmd/website/handlers/limits.go`): every successful login by the account's own name sets `qwid_device` (HttpOnly, SameSite=Strict, Secure unless `COOKIE_INSECURE`, 180 days; an HMAC of the account, its generation (`CreatedAt`: a release or a new registration under the name voids every older cookie, final review WEB-2), its password hash (a password change voids every older cookie, and ends every other session and token of the account, `SessionStore.Rotate`) and the issue time under the 32-byte `<basePath>/device_key`, made at start - delete it to revoke every cookie); a login carrying it for that account skips the per-source login limiter and the account-wide failure ceiling (50 per 15 minutes, which therefore applies to untrusted browsers only) and has its own bounds, charged before the credential lock and the KDF in one take (final review WEB-1, `takeTrustedAttempt`): 5 failures per 15 minutes per (account, cookie) - each attempt counted as a failure in advance and cleared by a success, so a concurrent burst cannot pass it; a login refused as busy (503) before any password was checked is refunded, one refused after an earlier candidate refused the password stays a failure (also untrusted), and a success on a released id takes back only its own advance failure (delta review DELTA-1) - and 10 attempts per cookie, 20 per account and 60 per source (an IPv4 address or IPv6 /64, 240 per /48) in that window, successes included. KDF slots (WEB-04): 3 general ones, which a caller waits at most 2 s for before 503 "Server busy", and 1 reserved for sessions (`ChangePassword`) and trusted-device logins, which wait up to 15 s; `Users.Create` hashes before taking the registry lock and the one-account-per-mailbox check reads an index (`emailIndex`). Website passwords are at most 72 bytes (bcrypt's bound, `websitePassword`, WEB-10), checked before any lookup, directory or KDF; a longer login password gets the generic 401 at once, and a registration that fails removes the wallet directory it made. RPC connections (`rpc/server/codec.go`; R4-RPC-01/-02, HOSTSUPPLY-05): a
request is at most `common.MaxMsgSizeRPC` (1 MiB; the largest honest one, a
TRAN at the largest scheme pair, is about 290 KB) and must arrive whole within
30 s of its first byte; a connection may sit idle for at most 10 minutes
between requests; at most 4 requests of one connection are read or handled at
once - the next waits unread; a reply must be written within 30 s, else the
connection is closed. At the cap of 64 connections (`common.MaxConcurrentRPCConnections`,
a slot table freed by connection identity; HOSTSUPPLY-04) a new connection evicts
the longest-idle one that has no request read or in flight and was either never
used within 10 s of its accept or has been idle 5 minutes since its last reply
(the client's own redial age, so no client sends on it); otherwise it is
refused. Both refusals at accept (a source outside `RPC_ALLOWED_IPS`, the cap)
log through the process-wide limiter (`logger.Limited`), and RPC `WALL` logs its
request's size and SHA-256, never its bytes (HOSTSUPPLY-14). Limit: a local process that sends a request on every connection more
often than every 5 minutes, or keeps re-opening connections younger than 10 s,
can still hold every slot. RPC `BHAT` (no wallet, in `ConnectionsWithoutVerification`;
gap G2, the saleBot's final-node cross-check): payload the height as 8 bytes
little-endian (`common.GetByteInt64`), reply the 32-byte hash of the block this
node stores at that height, or a text - always longer than 32 bytes - when none
is stored, the read fails or the payload is not 8 bytes. RPC `VOID` (no wallet,
in `ConnectionsWithoutVerification`; R2-SALE-02, the saleBot's void depth and
`saleBot void-status`): payload a 32-byte transaction hash, reply `CX` alone when
the node holds no void record for it, `CX` and the 9-byte `common.VoidedRecord`
(the height of the block that cancelled or expired it, 8 bytes little-endian,
then the reason) when it does, or a text starting `VOID:` - always longer than
a record reply - for a payload that is not 32 bytes or a failed read, which the
bot takes as no answer; it reads the `CX` record alone, under no block or state
mutex. A rewind restores a cancelled or expired transfer and deletes its void record in one batch with its pending-pool journal entry; a failed read or write keeps the entry and stops the rewind (fatal) or start-up. A journal entry above the target whose key is the wrong length, whose body does not decode or has bytes after its transaction, that names no known pool change, or whose restore the pool refuses (a full pool), stops that rewind or start-up the same way, with a message naming the key, and the entry stays, so the next start stops on it again. The undo reads the journal from its newest key backwards, 64 keys a page, and undoes each page before it reads the next. Every persist point deletes entries at or below the EVM journal floor F, which no rewind reaches, at most 20,000 keys a time and reading no key above F (`transactionsPool.PrunePendingPoolJournal`, run by `PersistStateOrDie` after the key-registry journal; a failure is a logged `WARNING:`, retried at the next persist point), so the journal holds about the rewindable window, not the chain's history. `go run ./cmd/checkState` does not read this journal: a clean report leaves the stop in place. Delete the blockchain database (not the wallets) and resync, or restore a sound backup. Node and saleBot upgrade together: the bot moves a delivery to settled, and confirms it, only after VOID's clean `CX`, so beside an older node it confirms nothing. RPC `INCL` (no wallet, in
`ConnectionsWithoutVerification`; the explorer's block height): payload a 32-byte transaction hash, reply `IH` and the height of
the block of our chain that carries it (8 bytes little-endian; 0 for a genesis transaction), `IH` alone when none does, or a text
starting `INCL:` for a bad payload or a failed read; `DETS` gives only the height a transaction was signed for. RPC `CRED` (no wallet, in
`ConnectionsWithoutVerification`; R3-WEB-02, `saleBot attest`): payload a 32-byte
transaction hash, reply `CR` alone when the node's last persist point holds no
settled escrow credit for it, `CR` and four 8-byte little-endian values - the
crediting (settling) block's height and time, the including block's height and
time - when it does; every other reply is a non-answer: a text starting `CRED:`
(always longer than 34 bytes) for a bad payload or a failed read, or the
dispatcher's generic `internal error in CRED` after a handler panic. The record is the local native type 0x41
(`account.EscrowCredit`, `blocks.PersistedEscrowCredit`), journalled and outside
the state root; its times are those of the blocks that wrote it. A settled record
is never pruned: 67 bytes (35-byte key, 32-byte value) per settled escrow transfer
on every node, removed only by a rewind. CRED carries no amount, recipient or
shape (a held self transfer of nothing or one with OptData is credited too): a
consumer binds those through `DETS`, as `saleBot attest` does. RPC `MINE` starts
nothing (HOSTSUPPLY-03: `cmd/mining` starts the nonce service at start-up, and a
second start bound the nonce ports again and panicked the node): it dials the
nonce peer it is given (4 bytes, not all zero) and answers `mining runs from
start-up`. The client takes a new
connection only once the node has answered a HELO on it (`clientrpc.dialWorking`,
5 s; R2-LEDGER-01: the node accepts every TCP connection before it refuses one
over the cap) - at start, after an error, and before a call after 5 minutes idle,
where a redial that fails keeps the old connection - and a `TRAN` is never
resent (AUD-M8).

P2P frames are length-prefixed: `MessageInitialization || uint32 BE length ||
body` (`tcpip.encodeFrame` / `frameAssembler`), never delimiter-based.
Sending (stage 3A, NETWORK-03, `tcpip/sender.go`): `LoopSend` only snapshots the targets, as before,
and enqueues; each CONNECTION object has its own FIFO queue and sender goroutine (running only while
the queue holds frames), so a slow peer delays nobody else. A frame is encoded once and shared by the
queues it sits in. Bounds: per connection `senderQueueFrames` (64) frames and one frame cap of the
topic in bytes (`connByteBound`, the frame being written included); per topic `topicFrameBudget` (8)
frame caps of distinct frames over all connections (128 MiB sync, ~128.5 MiB transactions, ~37.7 MiB
nonce and self-nonce), shared first come first served with no part reserved (R4-NETWORK-03: the reserve
for peers that had taken a large frame quickly is gone - a frame that fits the kernel buffer earned it
without being read); a frame of at most `smallFrameBytes` (16 KiB encoded) is held to the 64-frame
bound only, so control frames are never refused for bytes (ruling R18). A frame that does not fit is
dropped for that peer (counted, logged once a minute). The write deadline stays size-based
(`tcpip.frameWriteDeadline`: 4 s + len/64 KiB s, 260 s for 16 MiB; the receiver's `frameDeadline` adds its
slack to the same formula), and below the encryption (`stallConn`, no wire byte changes) every
raw write must finish within `writeStallTimeout` (10 s) and, `writeRateGrace` (10 s) after the frame's
first byte, the frame must keep the average rate that finishes it by its size-based deadline
(`frameMinRate`: len / `frameWriteDeadline`, at least `writeMinRate`, 16 KiB/s - about 63 KiB/s for a
12-16 MiB frame, 51 KiB/s for 1 MiB, 16 KiB/s up to about 76 KiB; R3-NETWORK-05, rulings R18, R19), so a
reader behind its schedule is cut about 10 s in and its cap returns to the budget; a failed write
closes the connection, no penalty. A failed write, `BanIP`, handle eviction, the replacement or re-dial
of a connection, `Quit` and listener shutdown stop its sender and free its queue. The global
`services.SendChan*` channels stay and drain at once (ruling R10). Connections (stage 3A): evicting a
peer handle - per IP (`maxHandlesPerIP`, 32 node ids) or global - closes every connection held under
it through `CloseAndRemoveConnection`, after `handleMutex` is released; until they are closed the
handle is not handed out again (`closingHandles`, ruling R8) and no connection registers under a
handle no longer its peer's (`handleNotOwnedBy`); eviction takes a handle without a registered
connection first (X-1). The self-nonce topic serves only this node: the peer's key must be
our own, judged inside the handshake on both ends (`ErrHandshakeNotSelf`, stage 3B; the check after the handshake stays), else the link is refused without a ban (NETWORK-04;
no bind change - behind a hairpin NAT our link arrives from the router's address); `BanIP` does not
sever self-nonce links and a temporarily banned source is admitted there (`admitInbound`;
`BLACKLIST_IP` refused, the rate limit applies; ruling R20). R20 keeps our own link up, but under
a hairpin NAT that also rewrites the source address the accepted end of that link carries nothing to
us: such a host must still set `NODE_IP_SELF_NONCE=127.0.0.1`. The self-nonce link is the production
trigger - since stage 3B it also carries the node's own blocks back to it (ruling R18) - and is supervised (final review I-2, `tcpip.SuperviseSelfNonceLink`, started by
`cmd/mining`, stopped when it returns): every 15 s (`SelfNonceSuperviseInterval`), while no
connection to `MyIPSelfNonce` is registered and no lifecycle holds its dial, it starts the same
subscription a reconnect starts (`nonceService.StartSubscribingNonceMsgSelf`; `beginDial` refuses a
second lifecycle racing it), so a lost reconnect notification or a failed first dial is retried
instead of leaving production down until restart; a self-nonce message with no connection to send on
logs `no self-nonce link: the node cannot receive its own nonces` at most once a minute (nor its own
blocks: such a node applies them only through sync). A frame an accepted connection has STARTED
must complete within the sender's deadline plus max(64 s, half of it) (390 s for 16 MiB; an incomplete
header 4 s; a declared size clamped to the topic cap), else the connection is closed without a
penalty; an idle accepted link is never closed - it is our send leg (NETWORK-05, `frameDeadline`,
`tcpip.FrameDeliveryBound`), and, per topic, the partial frames of accepted connections hold at most the
topic's send budget (8 frame caps, `topicByteBudget`; buffers above 16 KiB counted); above it the
connection whose frame started more than 10 s ago and received least in the last full 10 s window is
closed, uncharged, until the topic is within it (`enforcePartialBudget`, fix plan 06; a frame younger
than 10 s is never closed, so memory exceeds the budget at most by what such frames received in their
first 10 s; outbound links are not counted). Bans escalate (NETWORK-06, `tcpip/helper.go`): `BannedTimeSeconds`
(60 s) doubling per repeated ban up to `common.MaxBannedTimeSeconds` (1 h), one level down per
ban-free hour counted from the ban's END; a `BanIP` while the IP's ban runs neither extends nor
escalates it (ruling R9); at most 4,096 IPs keep history (`maxBanHistory`; the one whose ban ended
longest ago leaves, running bans stay); an operator-chosen source (`IsOperatorChosenSource` on the
nonce, transaction or sync topic) keeps a flat 60 s, and `WHITELIST_IP` is never banned. The
connection-RATE ban (`admitPeer`, `banForConnectionRate`) never escalates: a flat `BannedTimeSeconds`,
the escalation history neither read nor advanced (ruling R24) - two honest nodes behind one address
re-dialling three topics exceed the rate limit; a misbehaviour ban of that address escalates as
before.

Handshake v2 (stage 3B, KEYS-05/GENESIS-05, `tcpip/handshake.go`): three frames as before (uint32 BE
length, at most `maxHandshakeFrame` = 16 KiB): msg1 = `"QWP2"` ‖ version 2 ‖ topic (2) ‖ net (8, the
first 8 bytes of the ChainTag) ‖ LB(KEM name) ‖ LB(initiator key) ‖ nonceI (32) ‖ LB(kemPubI); msg2 =
LB(responder key) ‖ nonceR ‖ LB(kemCt) ‖ LB(sigR); msg3 = LB(sigI). The responder judges the hello
before any KEM or signature work, in this order, and closes on the first failure: magic and version
(`ErrHandshakeVersion`, "peer speaks another handshake version - upgrade it": a pre-3B node, whose hello
starts with a key length), topic = the listener's (`ErrHandshakeTopic`), net = ours
(`ErrHandshakeNetwork`, "peer is on another network": another genesis config), KEM name = this build's
(`ErrHandshakeKEM`), the rest parses and the key's length is one liboqs knows
(`ErrHandshakeMalformed`), the self rule - on the self-nonce topic the peer's key must be this node's
own (`ErrHandshakeNotSelf`), on every other topic it must not be (`ErrHandshakeSelf`) - and a KEM key
of the right length (`ErrHandshakeMalformed`); the initiator applies the self rule to the responder's
key before it verifies sigR. None of these, nor a
timeout or a transport error, charges anybody: only a signature that does not verify under the
presented key (`ErrHandshakeSignature`) and a frame declaring more than 16 KiB
(`ErrHandshakeFrameTooLarge`) cost one `BanIP` (`handshakePenalised`; typed errors, never matched by
text). Without a ChainTag nothing is signed (`ErrHandshakeNoChainTag`). Both signatures cover
`common.SigningMessage("QWID-p2p-v2", H(T))` (`common.KindP2P`; the source scan
`TestTcpipSignsOnlySigningMessages` keeps every `Sign`/`Verify` in `tcpip` on a `SigningMessage`) with
T = LB("QWID-P2P-HS-v2") ‖ role ‖ topic ‖ LB(KEM name) ‖ nonceI ‖ nonceR ‖ LB(kemPubI) ‖ LB(kemCt) ‖
idI (20) ‖ idR (20), role the SIGNER's ('I' or 'R') and the ids those of the two presented keys: a
signature verifies on no other network, topic or role, and neither a reflected signature nor a relay
presenting another identity to one side verifies. The session keys are HKDF-SHA256 of the KEM secret
with salt H(T with role 0) and info `QWID-P2P-ENC-v2`. There is still no peer pinning (S1-10): a dialer
accepts any validly signed identity at an address. The node no longer dials itself on the nonce,
transaction and sync topics (`cmd/mining`, and RPC `MINE` no longer dials either): only the self-nonce
link reaches this node - its own nonces AND its own blocks. A live block is applied only by the `bl`
handler, and the produced block used to come back over the nonce-topic self dial; `services.BroadcastBlock`
now sends it to the peers on the nonce topic and to this node over the self-nonce link
(`services.SendSelfNonce(MyIPSelfNonce, ...)`, same frame cap `MaxMsgSizeNonce`, same handler; final
review C1, ruling R18). The `bl` handler sends no block on, so the node gets its block once; a copy at a
height it already holds is ignored. Inbound refusals are logged through one limiter - at most one line per source IP
and refusal class per `handshakeRefusalLogInterval` (10 min, `maxHandshakeRefusalLogEntries` 4,096),
`inbound handshake from <ip> refused: <reason>`, with `WARNING:` for another version or network; a
charged refusal of a source that is banned for it is always logged. So a pre-3B peer shows up as
`WARNING: inbound handshake from <ip> refused: handshake: peer speaks another handshake version -
upgrade it` (its dial) and `outbound handshake failed with <ip:port> : EOF` on every retry of ours;
nobody is banned in either direction. FLAG DAY: a 3B node and an older node cannot connect in either
direction - every node of a network upgrades together. Deadlines (KEYS-07, on the raw connection; a
timeout charges nobody): the responder waits at most `handshakeHelloTimeout` (5 s) for msg1, at most
`handshakeFinishTimeout` (5 s) for msg3 after it wrote msg2 and `handshakeTimeout` (10 s) in all; the
initiator 10 s. Pending inbound handshakes (KEYS-07): `maxPendingHandshakesPerTopic` (32) per topic,
each topic its own (the self-nonce topic included), of which `reservedHandshakeSlots` (8) are left to
privileged sources - `WHITELIST_IP`, CLI peers and the node's own addresses (`MyIP`, `MyIPSelfNonce`,
127.0.0.1; `isConfiguredSource`/`IsSelfIP`, ruling R15: NOT the peers we dialled, which peer discovery
can make us dial), so other sources hold at most 24; `maxPendingHandshakesPerIP` (4) per source IP
across all topics, privileged ones included. A refusal closes the connection ("too many handshakes in
progress"), no charge; every exit releases the slot. Records (KEYS-06, `tcpip/encryptedconn.go`): a
record with an invalid length or a failed AEAD open breaks the connection for good - every later
`Read` returns the same `ErrRecordCorrupt` without touching the socket; a timeout, even inside a
record, resumes (S1-08) and EOF stays EOF. `receiveWithin` reports it as `<-BAD->`: the outbound loop
ends its lifecycle (stream unregistered by pointer, sender stopped, `ChanPeer` notified), so it is
re-dialled only through `cmd/mining`'s 10 s reconnect cooldown, never in place; the accepted loop
closes its connection. Nobody is charged. Send buffer: every peer socket but the self-nonce link
(recognised by its topic, never by address) requests a `peerSendBufferBytes` (512 KiB) `SO_SNDBUF`
before its handshake (`tuneTCPConn`, with a 30 s keepalive on every topic); Linux caps the request at
`net.core.wmem_max` and doubles it (425,984 bytes with the default 212,992), so a peer that stops
reading is cut by the minimum-rate rule after about 30 s (measured on loopback: 490,048 bytes taken,
the cut ~29 s later at 16 KiB/s; 2,612,608 bytes, ~160 s, without the cap). Stale handles
(`tcpip.PeerRef`): a service that may later recycle or drop a connection captures the handle's owner
when it starts (`tcpip.RefOf` - at `OnMessage`'s entry, per entry of the stall watchdog's snapshot);
`RecycleTopicConnection`/`DropTopicConnection` take the ref and act only while the handle still
belongs to that node, checked and closed under one `PeersMutex` hold - a stale ref closes nothing,
pushes no `ChanPeer` notice and charges nobody; a transport-IP key is never stale. The quiet-death
path checks and removes under one hold (`closeQuietOutbound`), and a `syncService.fallbackMissing`
entry of a previous owner is removed. Rate tables (ruling R17): `connRate` and `msgRate`
(`maxRateEntries`) and `cmd/mining`'s reconnect cooldown table (`maxReconnectEntries`) hold at most
4,096 entries - before a new key goes in at the bound, the entries whose window has passed leave, then
the oldest; the write-only `verifiedNodeIDs` table is gone.

### Dual Signature System

Transactions use two post-quantum signature schemes:
1. Primary: Falcon-padded-512 (pub: 897B, sig: 666B fixed)
2. Secondary: MAYO-2 (pub: 4912B, sig: 186B)

These are the defaults (`oqs.NewConfigEnc1/2`, `crypto/oqs/encryptSchemes.go`, which says why: a fixed
signature length, and MAYO-2 verifies about sixteen times faster than MAYO-5); a chain vote can pause
the primary or replace either scheme, and the scheme names a block uses are in its header.

Canonical signatures (stage 3E section 5, CRYPTOIMPL-02, consensus from genesis). Only schemes whose
every signature has exactly `length_signature` bytes may be in force: `oqs.FixedLengthSignatureSchemes`
(`crypto/oqs/fixedLength.go`, compiled and sorted - liboqs exposes no such property), cut to the names a
header's 32-byte scheme-name field (20 before protocol 3G-1) can carry (`oqs.GenerateBytesFromParams` refuses a longer name, ruling
R9): all 54 fixed-length schemes of liboqs 0.13.0 (33 before 3G-1; `TestFixedLengthSchemesFitAHeader`;
the signing sweep of `TestFixedLengthListMatchesLiboqs` runs with `QWID_HEAVY_TESTS=1`). Falcon-512 /
Falcon-1024 (variable length; their padded forms are listed) are out. Only the 23 of `oqs.ProtocolSchemes` - the 21 of
before 3G-1 and the two hash-based `SPHINCS+-SHA2-128s-simple` and `SPHINCS+-SHAKE-128s-simple` (public key 32 bytes,
signature 7,856), without the 12 OV variants, the other SPHINCS+ variants, cross-*-balanced and cross-rsdpg-*-small
(`oqs.ProtocolSchemeAllowed`), README's table (`TestFixedLengthListMatchesReadme`) - may be
in force: genesis refuses another default (`genesisSchemesRefusal`), a replacement by one is `errExcludedScheme`, and a
validator nonce whose scheme vote names one breaks the nonce shape (`oqs.CanonicalVote`, in `nonceShapeError`); the
list still gives each of the 54 its exact signature length (`oqs.SignatureLengthOf`). Genesis refuses a default outside
the list (`genesisSchemesRefusal`) and a vote refuses a replacement by one (`errVariableLengthScheme`,
"Block header commitments"). The roster is a protocol constant: adding a scheme is a consensus change. A
QWID signature is `flag ‖ body`: the flag exactly 0x00 (primary slot) or 0x01 (secondary), `len(body)`
exactly `oqs.SignatureLengthOf` of the slot's scheme as of the parent - one function,
`wallet.SignatureEncodingRefusal(sig, sigName, sigName2)`, the first statement of `wallet.Verify`
(transactions, validator nonces, oracle proofs, attestations, headers, the nonce second signature, key
possession proofs, genesis signatures, signed RPC requests, the P2P handshake, recovery reveals), and
`common.SignatureFlag(sig)` for every reader of the flag (`common.Signature.Init` refuses a flag >= 2
at decode). The address reveal's old signature (raw liboqs, no flag) must have exactly the named
retired scheme's length. A bad flag or length is an intrinsic failure of gossip (charged as before; a
length only once a key of that scheme is known for the sender, and only when no scheme of `oqs.ProtocolSchemes` has that length - another scheme's length may be honest across a replacement one side has not applied, R3-NETWORK-04). So a Falcon-padded-512 signature with its
trailing zeros removed (which liboqs accepts) and the 254 other flags of a secondary signature are
refused (`TestSignatureFlagMustBeZeroOrOne`, `TestTrimmedFalconPaddedRefused`); every signer already
produces the canonical form. The liboqs build itself is checked at start (see "Required System
Dependencies").

### Concurrency Patterns

- RWMutex protects account/state maps
- Package-level singletons: `account.Accounts`, `common.IsSyncing`
- Services run as background goroutines
- P2P messages routed via channels

### Network Ports

Open these TCP ports: 19023 (transactions), 18023 (nonce), 16023 (sync). 17023 (self-nonce) is bound to 127.0.0.1 and is not opened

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
allocation, genesis transactions) and, since stage 3E, of the binary's protocol
constants (see "ChainTag") - so the genesis hash, and with it `GB`, differs
whenever two nodes' genesis configs differ in any byte or their builds differ in
a consensus constant.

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
at `services/syncService/onmessage.go`), so only the `hi` path is guarded. A node of
a version before stage 3B (v0.1.2 and earlier included) exchanges no message
of any type with an upgraded one: handshake v2 refuses it before the first
(see "Handshake v2"). Upgrade every
node in one pass; a gradual rollout partitions the network along version lines
while both halves look healthy from the inside.

The `GB` tag is unauthenticated and a genesis hash is public, so this guards
against accidents and misconfiguration (a testnet reset, the wrong
`genesis.json`) rather than a deliberate attacker, who can simply echo back
whatever hash we send. A rejection is logged at most once per peer address
per ten minutes (`shouldLogRejection` in `onmessage.go`), with a `WARNING:`
prefix — otherwise `hi`'s roughly-once-a-second broadcast, combined with the
peer reconnecting after every drop, would log the same rejection forever.

Since stage 3B a peer of another network is refused one layer lower, in the transport handshake
(the hello's `net` field, the first 8 bytes of the ChainTag; `ErrHandshakeNetwork`, nobody charged), and
the handshake signatures are bound to the ChainTag (`QWID-p2p-v2`), so echoing our `net` does not get it
through; `GB` stays as the second check. Nodes of a version before 3B cannot connect to a 3B node at
all (see "Handshake v2").

Paid QWD campaigns require an EIP-712 voucher, an operator-set cap per Ethereum payer and a verified external QWID recipient. The website verifies signatures from both recipient keys before issuing a one-hour voucher, and charges its `maxUsd` to a per-account budget (`SALE_USER_BUDGET_USD`, `users.json` `sale_voucher_usd`, R3-WEB-03); with the gate on and no budget it signs none, and the Buy QWD page reuses its unexpired voucher on a retry - also after a purchase that reverted on chain; it drops the voucher only once a receipt shows the purchase, including the receipt a wallet speed-up attaches when it replaces the original transaction, or the contract refused the voucher itself (RF-10). The page shows the purchase number before storing it, and when the browser cannot store the number the same message tells the buyer to note it. Paid deployment awaits an independently reviewed proof-program and verifier commitment, or the disclosed attested mode (`QwidAttestedBridge`, manifest `"Mode": "attested"`): a delivery counts once 2 of 3 fixed attesters approved it, each with `saleBot attest` on its own node; the seller holds at most one key, buyers are told in the quote, and an Accepted order refunds from day 22 (`PROOF_GRACE`). One hot account per deployment, never shared. See `docs/sale-runbook.md`.

### ChainTag (network binding, stage 2A)

Test vectors for an independent implementation: `docs/chain-tag-vectors.md`
(kept in step with the code by `genesis.TestChainTagVectorsDocumentMatchesCode`).
`ChainTag = H(LB("QWID-chain-v1") ‖ GenesisConfigDigest)` (`H` =
`common.CalcHashToByte`, BLAKE2b-256; `LB` = `common.BytesToLenAndBytes`, 4-byte
big-endian length prefix), and since stage 3E (section 11, DOCS-03/DOCS-01)
`GenesisConfigDigest = H(LB("QWID-genesis-v2") ‖ H(canonical JSON of the config,
signature blanked) ‖ ProtocolConstantsDigest)` (`genesis.GenesisConfigDigest`).
The JSON part covers Go's re-marshal of the `Genesis` struct with the signature
blanked, not the file's bytes, so whitespace and key order do not matter and a
new `Genesis` field without `omitempty` would change every network's tag
(pinned by `genesis.TestChainTagOfPinnedConfig`). `ProtocolConstantsDigest =
H(LB("QWID-protocol-v1") ‖ u32BE(n) ‖ LB(line_1) ‖ ... ‖ LB(line_n))`
(`common.ProtocolConstantsDigestOf`, which refuses a non-canonical list) over
the binary's compiled consensus values as `<name>=<value>` lines of printable
ASCII, sorted bytewise (integers in decimal, lists comma-joined sorted, scheme
configs as the hex of their 33-byte encoding). The list lives in
`genesis/protocolConstants.go` (`genesis.ProtocolConstants()`,
`genesis.ProtocolConstantsDigest()`; package genesis because it reads params,
core/evm, stateDB, transactionsPool and blocks, which import common), taken
once at package init. It covers mechanically: the block, pool and block-gas
sizes, the time and stake bounds, the difficulty constants, the attestation
resolution and the proof/attestation budgets and caps, the DEX, view, token,
oracle, EIP-3860, MODEXP and ecrecover gas constants, the key-rule, lock,
policy and recovery delays, the spare-replacement spacing, the handshake
bounds, the default schemes, the protocol roster (`oqs.ProtocolSchemes()`, under the line name
`FixedLengthSignatureSchemes`), the header's
scheme-name field (`SchemeNameFieldBytes`), the consensus hash tags outside the
scanned packages (`StorageTreeTags`, `ContractTreeTags`, `RecordHashTag`,
`TokenHashTag`, `TxMerkleTags`), every signing and consensus-hash domain
(`SigningDomains`), and the EVM (ruling R14, `genesis/evmRules.go`):
`EVMGasSchedule`, a hash H(LB("QWID-evm-gas-v1") ‖ u32BE(n) ‖ LB(name=value)...)
over every numeric gas cost, refund and limit of package params, and
`EVMForks`, every field of the chain config execution uses
(`blocks.EVMChainConfig()`) and the `params.Rules` booleans at height 1, by
reflection. Covered ONLY by two hand-bumped strings: `common.ProtocolVersion`
("3G-1") - wire and record layouts and rule literals written inline or as
unexported constants (e.g. `blocks.baseHeaderFixedBytes`,
`transactionsDefinition.nonceHeadLen`, `pubkeys.schemeChangeEntryLen`), any
consensus rule no listed value captures - and `common.EVMRules` (the EVM rule
set by name): everything under `core/evm` - its exported step costs
(`GasQuickStep`..`GasExtStep`), the opcode table, the `PrecompiledContracts*` /
`PrecompiledAddresses*` sets and every interpreter or precompile behaviour - and
the choice of jump table in `blocks/evaluate.go` (`vm.GetGenericJumpTable()`).
`core/evm`'s exported names are excluded in the coverage test as
`whyEVMRules`; the logic and the table choice are guarded by
`genesis.TestEVMSourcesPinned` (ruling R15: a SHA-256 of every non-test
`core/evm` file and `blocks/evaluate.go`, and a second one of the libraries
`core/evm` calls - every non-test `.go`, `.s` and `.h` file of package `crypto`
(Keccak256, CreateAddress) and under `crypto/bn256`, `crypto/blake2b` and
`crypto/bls12381` (gap G15) - pinned beside
the `EVMRules` value they were taken for), which forces a human decision - bump `EVMRules` if behaviour
changed, then `-update-evm-source-pin` - not a digest line. The P2P transcript and
key-derivation tags of `tcpip` are not listed (genesis does not import tcpip):
a mismatch there fails closed, the handshake does not verify. What
genesis.json sets is in the JSON part; producer/pool policy, node-local values
and values derived from listed ones stay out. Guards:
`TestProtocolConstantsCoverCompiledConsensusValues`
(`genesis/aud5_3e11_protocol_coverage_test.go`) scans the exported
package-level consts and vars of common, params, blocks, account, core/evm,
transactionsDefinition, pubkeys and oracles and fails on any that is neither a
listed source nor in its exclusion map (`protocolExclusions`, each with a
reason), and on an exclusion that names nothing; `TestEVMGasScheduleCoversParams`
parses package params and fails on a numeric value neither in the gas-schedule
table nor in `paramsExclusions` (Ethereum network data, Ethash difficulty,
denominations); `TestEVMForksPinned` and `TestEVMForksCoverChainConfigAndRules`
pin the fork line and its struct coverage; `TestHashTagLines`,
`TestProtocolConstantsCanonical`, `TestGenesisDigestChangesWithAConstant`,
`TestEVMGasScheduleChangesDigest`, and
`common.TestProtocolConstantsDigestRefusesNonCanonicalLists` (lines sorted,
line order equal to name order, no name twice). **Maintainer rule: a new
consensus constant goes into the list or into the exclusion map with a reason;
a changed wire layout or inline rule literal bumps `ProtocolVersion`; any
change under `core/evm` or to the jump-table choice bumps `EVMRules`** - no
test catches a missed bump. A changed list changes the digest,
`docs/chain-tag-vectors.md` (regenerated with `-update-chain-tag-vectors`,
never by hand) and the pinned digest/tag of `TestChainTagOfPinnedConfig`. "Network" therefore
means "this exact genesis.json run by this protocol build": a copied or edited
config, or a build that differs in a consensus constant, is another network.
What an operator sees when two builds differ: `genesisTool tag` prints another
`chain tag:` and another `protocol digest:` (compare with the same release
binary); peers refuse each other at the handshake ("peer is on another
network", `ErrHandshakeNetwork`, nobody charged); wallets refuse to sign for a
node of another tag; a node started with a new binary on an old database stops
at `startChainTag` (`chainTagAtStart`): "genesis.json does not match the stored
chain: its config digest is X, block 0 of the database was made from config
digest Y - the binary's protocol constants or the genesis.json differ (protocol
digest Z). Run the release binary the chain was started with and restore the
genesis.json it was started with, or start from an empty database for the new
config". Since stage 3E the block size (5,000 transactions), the pool size
(50,000) and the block gas (`MaxGasUsagePerBlock`, its own 150,000,000, no
longer `MaxTransactionsPerBlock` x 30,000) are compiled constants, so every
size derived from them at package init (`MaxMsgSizeNonce`,
`GossipVerifyBudget`, `MaxHashesPerBodyRequest`, `RevealLaneGasShare`, the
escrow/multisig pool capacity behind `FreeSlots`) agrees on every binary.
Five genesis keys are gone and a config carrying one is refused at load by
`genesis.DecodeConfig` (`ErrRemovedGenesisField`, naming the key and
docs/genesis-procedure.md; also `ChainTagFromFile` and genesisTool):
`difficulty_multiplier`, `difficulty_change`, `max_transactions_per_block`,
`max_transaction_in_pool`, `attestation_bonus_denominator`. This is how signatures are bound to the network, since `ChainID`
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
and this binary's protocol digest (a different build gives a different digest
too)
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
| opening partner witness (`transactionsDefinition.OpeningPartnerMessage`) | `QWID-opening-partner-v1` | `tx.Hash` of the opening with `OptData` cut to P |
| P2P handshake transcript (`tcpip.signTranscript` / `verifyPeer`, stage 3B) | `QWID-p2p-v2` | H(T), T = LB("QWID-P2P-HS-v2") ‖ role ‖ topic ‖ LB(KEM name) ‖ nonceI ‖ nonceR ‖ LB(kemPubI) ‖ LB(kemCt) ‖ idI ‖ idR (see "Handshake v2") |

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
file - unless no delegated account could produce block 1 under the config
(`genesis.ProducerRefusal`, R4-CONSENSUS-05: the staking state genesis leaves,
genesis-transaction locks included, judged by `blocks.ProducerEligibleIn` at
height 1; a signing preflight, the node does not refuse such a config); signatures are randomized and the transaction signatures are in the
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
(`store.PinChainTag`, hex `ChainTag`) before the engine starts (the store is
`<store>` and `<store>.journal`, journalled like `users.json`: each change -
the records, trips, scalars and guard state it touches - is appended and
synced before the bot acts on it, and `<store>` is rewritten whole when the
bot or a store command opens or closes it (`store.Close`, deferred under the
store lock) and when the journal reaches its size; one change writes about
540 bytes whatever the store's size; copy, back up and edit the pair only
with the bot stopped, docs/sale-runbook.md): another tag is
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
DELEGATED_ACCOUNT=1          # Staking account (1-255, use 1 for genesis node; checked at start with REWARD_PERCENTAGE 0-500)
REWARD_PERCENTAGE=200        # Operator reward (0-500, where 500=50%)
NODE_IP=<your_external_ip>
WHITELIST_IP=<optional_ip>   # IP to EXEMPT from banning/rate-limiting (never banned)
                             # It and the CLI peer arguments are the node's CONFIGURED sources (tcpip.IsConfiguredSource,
                             # with its own addresses): the node-wide gossip verification ceiling keeps a reserve and the
                             # sync run bodies a floor for them. Configure at least one trusted peer (a CLI peer argument
                             # or WHITELIST_IP); "Known limits of the network budgets" says what a node without one sees.
ALLOW_PRIVATE_PEERS=true     # Optional, default OFF (NP-H12). Peer addresses learned from other peers' `hi` messages are dialled only
                             # when global unicast (not loopback, private, CGNAT 100.64/10, link-local, multicast, reserved,
                             # documentation) and while at most 3*MaxPeersConnected discovery dials are in flight, of which the
                             # `hi` messages of one advertiser (its transport IP) start at most 3*MaxPeersSharedInHi (9, one `hi`'s
                             # worth; LEDGER-09); a dial keeps its slot until its connection ends. Every outbound TCP connect (these,
                             # CLI peers, re-dials, the self-nonce link) gives up after handshakeTimeout (10 s; it used to wait out
                             # the kernel's SYN retries, ~2 min per attempt, three attempts). Set true for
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
                                    # the serving peer answers - with nothing above our height,
                                    # empty or not - a header request made since the grace
                                    # opened (stage 3B, ruling R16: every answer that ends the
                                    # grace must match such a request; header requests carry
                                    # their time, common.EndCatchUpGraceAnswering; an answer
                                    # matched to an older request is used up and the grace
                                    # keeps running), a new verified batch re-arms the record
                                    # (it ends the grace only when it answers a request made
                                    # since the grace opened, SetVerifiedAhead(requestAt, ...)),
                                    # or the grace expires; other peers' `hi`/`sh` do not end it. The sync loop clears IsSyncing set this way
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
RPC_ALLOWED_IPS=<ips>        # Optional, comma-separated (LEDGER-07). The non-loopback addresses the RPC serves; any other source is
                             # closed at accept, before it takes a connection slot, whatever RPC_BIND_ADDRESS says. Loopback is
                             # always served. With a non-loopback bind and no list the node logs a WARNING and serves only local
                             # connections: list the wallet/UI host here.
NODE_IP_SELF_NONCE=<ip>      # Ignored: the self-nonce link always uses 127.0.0.1 ("Protocol 3G-1", self-nonce item).
STATS_URL=<url>              # Optional, default OFF (docs/explorer-node-reports.md). The node sends its own figures (height, peers,
                             # latency, version), signed with the key it signs nonces with, to this explorer every 10 s; https only
                             # (http for this host or a private address). It tells the explorer the node's address. No consensus rule.
STATS_NAME=<label>           # Optional label of the node on the explorer's Network page, at most 32 characters; default: the delegated account number.
P2P_KEMS=<suites>            # Optional, comma separated, in order of preference: the KEM suites this node accepts on peer
                             # links; the first is offered. Default: every catalogue suite its liboqs can run, the hybrid
                             # X25519+ML-KEM-768+BIKE-L3 first. List only the suites you trust to drop a component
                             # (e.g. P2P_KEMS=X25519+ML-KEM-768+sntrup761,X25519+ML-KEM-768). A setting that names no
                             # runnable suite leaves none: the node makes no peer link.
```

Service/web env vars (read by `cmd/website` / `cmd/explorer` handlers, not from `.env`):
```
BIND_ADDRESS=127.0.0.1               # HTTP listener bind host. cmd/website: default 127.0.0.1 (LEDGER-24) - run it behind a TLS reverse proxy; serving the network directly needs BIND_ADDRESS=0.0.0.0 (and WEBSITE_PUBLIC_URL, else start-up warns). cmd/explorer: default 127.0.0.1 too (OPS-11), its start-up banner naming the address; a host that serves the explorer directly (a forwarded public port, a published container port) must set BIND_ADDRESS=0.0.0.0.
TRUST_PROXY=true                     # Trust X-Forwarded-For (and, in cmd/website without WEBSITE_PUBLIC_URL, X-Forwarded-Proto for the CSRF origin) only when behind a trusted proxy (else clients spoof IPs past rate limits).
CORS_ALLOWED_ORIGINS=<origins>       # Comma-separated allowlist; only these origins are reflected. Default: none. Also governs the explorer's /api/contact (WEB-08): only a listed origin gets Access-Control-Allow-Origin there (list the landing page), the read API stays `*`. A contact POST naming an unlisted origin (403) or not declared `application/json` (415) is refused unread, sends no mail and is not charged to the mail budget (`handlers.ContactRefusal`); its address must be one plain mailbox. The contact form takes 5 mails per 10 min per IPv4 address or IPv6 /64, 20 per /48, 60 an hour site-wide; its table fails closed.
COOKIE_INSECURE=true                 # Local HTTP dev only; unset in prod so the session cookie is Secure.
SMTP_USER / SMTP_PASS                # SES SMTP credentials (IAM, not an email address). Without them the contact form returns 503.
SMTP_HOST=<ses-endpoint>             # Default email-smtp.us-east-1.amazonaws.com (N. Virginia, matches the domain MX). Region-specific — SES SMTP credentials are not portable between regions.
SMTP_PORT=587                        # Default 587 (STARTTLS).
CONTACT_TO=support@qwid.org          # Where the contact form delivers.
CONTACT_FROM=support@qwid.org        # Envelope + From: sender. MUST be an identity verified in SES, or SES rejects the message. Never SMTP_USER — the visitor's address goes in Reply-To.
EXPLORER_SOURCE_DIR=<dir>            # cmd/explorer: directory of the contract sources cmd/verifySource wrote (docs/explorer-verified-source.md), shown on a contract's page; unset = none.
EXPLORER_GEOIP_DB=<path.mmdb>        # cmd/explorer: city database placing reporting nodes on the Network page's map (docs/explorer-node-reports.md); unset = listed without a place.
CHAIN_ID=23                          # cmd/website: the chain it signs for and words its page and mails for; unset = 23; 1 = mainnet wording, any other id testnet wording; not a whole number 1..32767 stops the start. Set the node's genesis chain_id.
WELCOME_GAS_PRICE=10                 # cmd/website: gas price of every welcome payment (COORD-04, keyactions.GasPrice): empty = 10, else 1..100000; another value stops the start. The paying wallet's balance check counts the fee at it.
WEBSITE_PUBLIC_URL=https://<host>    # cmd/website: base URL of the email-confirmation link. Required to send confirmation mails (never taken from the Host header). Without it no welcome QWD is paid.
MAIL_FROM=support@qwid.org           # cmd/website: sender of confirmation mails; defaults to CONTACT_FROM. Same SES rules. cmd/website also uses SMTP_USER/SMTP_PASS/SMTP_HOST/SMTP_PORT.
-api-keys <file>                     # cmd/api: "<sha256 hex of the key> <name>" per line; a request whose X-API-Key hashes to a listed value is limited per key at ten times the per-source limits (120 reads, 10 submissions, 60 deposit queries a minute). cmd/api also reads BIND_ADDRESS, TRUST_PROXY and CORS_ALLOWED_ORIGINS (default none).
SALE_CONTRACT / SALE_CHAIN_ID / SALE_USDC  # cmd/website "Buy QWD" (SALE-8): QwidSale address, its Ethereum chain id, the USDC token. Any unset -> /api/sale/config answers 503. The challenge, checkout and voucher routes refuse an account whose address is not confirmed (not established, as the node views), KYC gate on or off: 403 "Confirm your email address before buying QWD".
SALE_DEPLOY_BLOCK=<n>                # cmd/website: Ethereum block of the QwidSale deployment, a decimal number. Served as deployBlock in /api/sale/config; unset is 0. The Buy QWD page scans Confirmed logs from the later of this block and the purchase's own block, at most 10,000 blocks at a time, and the next poll continues from the block after the one just scanned; a range that reached the newest block is scanned again (a provider can list a log after its block). A range the provider refuses while a one-block query at its first block is served is halved for the next poll, down to one block, and stays at the size the provider served (`scanConfirmed`); a refusal the one-block query shares (the provider down, timing out or rate-limiting) keeps the range and counts as a failed query. Set it in production: unset, a purchase whose block the page never stored is scanned from block 0. A failed query for that purchase waits twice as long, from 15 s up to 10 minutes; only a query the provider answered starts again at 15 s. A value that is not a decimal block number makes the sale unavailable (503), like a bad chain id.
SALE_VOUCHER_KEY_FILE=<path>         # cmd/website: hex secp256k1 key of the contract's voucherSigner; set = KYC gate on (vouchers only for users with "kyc_approved": true in users.json, edited by hand with the website stopped and no users.json.journal beside it, and a confirmed address, line above). It authorises purchases only, moves no funds.
SALE_USER_BUDGET_USD=<usd8>          # cmd/website: per-account voucher budget, USD base units (8 decimals; 200000000000 = 2,000 USD; R3-WEB-03). Required while SALE_VOUCHER_KEY_FILE is set: unset, 0 or malformed -> no voucher (503). Each voucher's maxUsd is charged to the account's "sale_voucher_usd" in users.json before it is returned and never given back; a request above what is left is refused. Reset by editing users.json with the website stopped and no users.json.journal beside it (docs/sale-runbook.md, docs/website-runbook.md).
```

Website registration (`cmd/website`) takes an email address and a password: the normalized address (`normalizeEmail`: a-z 0-9 . _ + - @ only) IS the account name and registry key, and each registration gets a wallet directory of its own (`users/<address>#g<unix>`, R2-WEB-06), and the wallet directory and its parent are synced before the account is recorded; login is by address, case-insensitive (`loginKey`), and accounts from before email registration still log in with their username. One account per mailbox (`emailKey` folds +tags and Gmail dots). It mails a confirmation link (`/api/verify-email`, valid 24 h, stored as a SHA-256 in `email_verifications.json`): a GET of a mailed link changes nothing - it serves a page without script whose button POSTs the token, which confirms (DELTA-07), so a mail gateway that fetches links confirms nothing. Confirming pays the welcome QWD (`welcomeAmountQWD`, 15) once per account, within the hourly cap (50), at most 10 an hour per registrable domain (`domainKey`: `publicsuffix.EffectiveTLDPlusOne`, an IP literal whole; WEB-11 - over either cap the payment is deferred to a later "Claim welcome QWD") and the persisted lifetime budget (`faucet.go`; at start it is set from the durable welcome claims in `users.json`, `FaucetLedger.MatchClaims`, so a reservation a stop stranded comes back, with a `WARNING:` naming the difference - never lowered below what claims from before claim hashes may have spent, M2). Mails share one cap of 200 an hour, of which registrations take at most 150, so resends and release links keep 50 (DELTA-08; about 2 /48s or 5 IPv4 sources still exhaust the registrations' share, whose registrants then resend from their session). A logged-in user can ask for a new link, or retry a payment the hourly cap deferred, with `POST /api/email/resend`. A link confirms only the account generation it was issued for (`MarkEmailVerifiedIfGen`: `CreatedAt` checked under the registry lock). A registration never releases an entry (R2-WEB-01): an address held by a confirmed account gets the generic 400; one held by an unconfirmed sign-up, of any age, creates nothing and mails the address being registered (the reply is the same text as for a new account, `registrationReply` - the detail is only in the mail, and the confirmation mail repeats the no-recovery-phrase warning) - the one the reply names, of the sign-up's mailbox (`emailKey`), so an alias its provider never delivers cannot lock the mailbox out (final review WEB-3) - a release link (`/api/release-email`, token kind `release` - a token works only for its own kind, `takeToken` - bound to the entry's name and generation, 24 h, at most 3 an hour per mailbox); its POSTed button releases the entry if it is still unconfirmed and of that generation, judged under the registry lock: the registry key moves to `<name>#<unix>`, credentials and wallet directory stay (nothing is renamed, so the registry save is the one commit), its sessions and links go, and the address registers normally; login by address tries the newest 3 released entries (read from an index by login name, `releasedIndex`, not a scan), older ones log in by exact id (operator support; the id is logged at release) (AUD-M5). A password change records the new hash as `PendingPasswordHash` before re-encrypting the wallet; until it settles, login accepts either password and the one that opens the wallet commits or abandons the rotation, a login settles it only after the wallet directory synced, and a second change is refused while one is pending (AUD-M3). The pending hash is recorded for that act (`saveForAct`, below): not durable, the wallet is not re-encrypted. A wallet file renamed into place whose directory did not sync is `wallet.ErrNotDurable`, which only `ChangePasswordInPlace` returns (every other wallet writer counts it as written and logs a `WARNING:`): the change then commits nothing, both hashes stay, and the next login settles it. The welcome claim stores the payment's transaction hash and height (`ClaimWelcome`), reconciled through `DETS`: a claim is released for a retry only once the transaction is absent - or only a pool-database body (`pool_db`, pending until then, R2-WEB-02) - once no block can include it and no fork rewind can bring one back - more than `MaxTransactionAgeBlocks + MaxForkRewindDepth` (8,768) blocks after its height (`common.NeverIncludable`; RPC `TIPS` - the height and the rewind sequence - is read before the status and again after it, and a changed or odd sequence, a height that fell, or a node that does not answer `TIPS` is indeterminate and keeps the claim; `common.ExpiryMarginBlocks`, 10, is no longer used by any program) (AUD-M2); a `DETS` reply that is neither a bare `TX` (absent) nor `TX` with a whole location (`common.DETSLocation`, the saleBot's parser too) is no answer, so a truncated reply keeps the claim and the opening record; a voided one (`cancelled`, `expired`) is sent to support, never repaid. A registry change is appended to `users.json.journal` and synced before the site acts on it (`internal/journal`: each record `len(4) ‖ crc32c(len)(4) ‖ crc32c(len‖payload)(4) ‖ payload`, the entries it changed, `{name: entry or null}`; the first record names the SHA-256 of the `users.json` it extends), so a change writes about 400 bytes whatever the registry's size; `users.json` is rewritten whole (`writeFileAtomic`) and the journal removed (and its directory synced) at start, at a clean stop (`Users.Close`, after `Shutdown`) and whenever the journal reaches the size of `users.json` (at least 1 MiB): over many changes at most twice the bytes of their records for updates, about three times for new accounts. A start replays the journal after the last fold the snapshot's hash matches; a damaged record in the middle refuses the start, a torn last record (a header cut short, a record running to the end of the file, trailing zeros) is dropped with a `WARNING:` - a cut that does not reach the disk (truncate or sync failing) refuses the start, which cuts again next time - and a `users.json` edited while the journal holds changes not in it refuses with `users.json changed while its journal holds N changes not in it - restore the pair, start and stop once, then edit`. Edit `users.json` by hand only with the website stopped and no `users.json.journal` beside it, and back up, restore and copy the two together (docs/website-runbook.md, "Files"); a second website on one directory is refused at start (the journal's lock: `internal/journal` takes an exclusive flock on `<snapshot>.journal.lock`, held until the process exits - "another process holds <path> - run one website per directory"). A failed append (write or fsync) is undone - cut back to the last record and synced - and keeps no change in memory either. `email_verifications.json` and the faucet budget are still written whole (`writeFileAtomic`: live tokens are bounded by the mail cap, the budget is one number). A failed directory sync after creating the journal, or after a rename, is `errNotDurable` (RF-9). The record is already in place, so nothing is undone. The four writes that record before an outside act keep the record and withhold the act (`saveForAct`): `SetPendingPasswordHash` re-encrypts no wallet (the change fails, the pending hash stays), `ChargeSaleVoucher` signs no voucher (503) and keeps the charge, `ClaimWelcome` sends no payment and keeps the claim and its reservation, and `RecordOpening` sends no opening; the unsent claim and record wait out their window. Every other save counts as written and logs a `WARNING:` (`written`). A website account opens itself on the chain (spare rule): every transaction handler first calls `requireOpenAccount` (`cmd/website/handlers/account_open.go`), which, while the identity has no spare cover, sends the opening registration built by `keyactions.AccountOpening` (file-backed website wallets with an encrypted recovery root can carry their derived recovery commitment) - and asks the user to repeat after ~20 s. Front ends (stage 2B, `keyactions`): a public key travels only in a key registration, and "Include public key" is gone from every send, stake and escrow form (website, web UI, Qt). One action, "Register key" (website and web UI `POST /api/register-key`, Qt Send tab), sends what `keyactions.RegisterKey` plans from the node's PUBA answer: the opening of an unopened account (`keyactions.AccountOpening`: the identity key of a LIVE slot - the second when the primary is paused -, the partner id, the recovery commitment only with a phrase, an unpaused signing slot and an account without escrow/multisig policy (`keyactions.PolicyAccount` from the node's account record; the node refuses C in such an opening)); for a key the chain lacks, ALWAYS the committed spare's own pure registration when the key is the committed spare in force (never voidable), otherwise a vouched registration (to `common.KeyRegisterAddress` with the proof of possession); the web UI's `/api/registration-recipient` previews it with its real recipient. An opened account of a phrase wallet without a recovery commitment (policy-account or paused-key opening) gets "Set recovery commitment" (web UI `POST /api/set-recovery-commitment`, Qt Send tab; `keyactions.SetRecoveryCommitment`: a commitment change keeping the spare). The web UI sends one opening per identity per minute (`openingInFlight`, as the website). The RPC `CHCK` is retired (it looked keys up under the primary key's id); front ends ask `PUBA`. A commitment change encloses a key already registered to the sender, and its hold fee follows the node's ACCT/PUBA answers (`transactionsDefinition.ApplyHoldFeeFromAccountAndKeys`). Website start-up recomputes every `users.json` address from the public keys of its wallet file (`wallet.IdentityAddressOfWalletFile`, no password, wallet files untouched) before anything is paid; an account whose file holds one key keeps its old address, is marked `keys_incomplete`, gets no welcome QWD and no sale, can log in to see its account but not send, and is completed (`CompleteIdentityKeys`, random key) only on a login carrying the user's consent (`completeWallet`). A legacy file stored under other schemes than the node's (`WalletFileIdentity.AddressMayChangeUnder`; its first load takes the identity of its keys of the chain's schemes, which only the password unlocks) is marked `keys_incomplete` too and keeps its stored address, paid and sold nothing, until a login sets the address (stage 2C I-3). Front ends show `AddressMigration().Notice()` once at login/load (the website without the server path).

Security defaults from the remediation: the wallet<->node RPC binds loopback-only (port 19009, keep firewalled) and serves another source only when `RPC_ALLOWED_IPS` lists it (`serverrpc.acceptRPC`, LEDGER-07); password minimum is 8 chars on password-change, website-registration and CLI wallet-generator flows. Gas: the EVM runs on exactly the declared gas; the sender pays its gas price on every unit it declares (`Transaction.CalcFee` = `GasPrice` x `GasUsage`, debited by `ProcessTransaction` whatever the EVM used, a failed execution included) - unused gas is not refunded (DB-C4, kept by owner decision 2026-12-12, OPS-10: with the wallets' 10x headroom below, a contract call or deployment pays for about ten times its floor's EVM gas whatever it executes; the only refund is the unused part of a held transaction's hold fee, `refundUnusedHold`); `MinGasUsage()` is the validation floor (DEX ops include `DexTokenCallGas`) plus `Transaction.ImplicitViewReserve()` (stage 2D, EVM-02): `common.DexViewsPerOrder` x `ImplicitViewGas` = 100,000 for a DEX order, `common.TokenViewsPerDeploy` x `ImplicitViewGas` = 150,000 for a deployment (empty recipient) of token-shaped OptData (`transactionsDefinition.TokenShaped`: all five `common.Selector*` anywhere in OptData), else 0 - so a DEX order with 16 bytes of OptData has the floor 341,600 (was 241,600; ~439 orders fit `MaxGasUsagePerBlock`, not ~620), and `Verify`, the block check, pool admission and the producer see the reserve without running the EVM. `GasUsageEstimate()` is what wallets declare: reserve + 10 x (floor - reserve) for contract calls/deploys (the headroom multiplies the EVM part only), capped at `MaxGasUsage`; a DEX order declares its floor. A deployment's constructor runs on the declared gas less the reserve (`blocks.deployGasBudget`, saturating at 0), so it and its views never exceed the declaration. EIP-3860 (stage 3E section 10, EVM-09, ported and wired unconditionally - `IsShanghai` stays false): a deployment (empty recipient, `transactionsDefinition.IsContractDeployment`) whose initcode (`OptData`) exceeds `params.MaxInitCodeSize` (49,152 = 2 x `MaxCodeSize`) is invalid in `Verify` (`InitCodeSizeRefusal`, before any signature or registry read: pool admission, block check, producer; an intrinsic failure on gossip and `bx`), and its floor adds `params.InitCodeWordGas` (2) x ceil(len/32) - in the floor only, not taken from `deployGasBudget` - so `GasUsageEstimate`, the block gas sum, the producer and the wallets follow; CREATE and CREATE2 charge the same word gas (`gasCreateEip3860`/`gasCreate2Eip3860` in every instruction set) and halt with `vm.ErrMaxInitCodeSizeExceeded` above the limit, all gas of the frame consumed - an EVM execution failure (fee paid, never a block error; `TestDeploymentAtInitcodeLimitAndFloor`, `TestEIP3860WiredWithoutShanghai`). MODEXP (precompile 0x05) is priced by the stage 3E rule (section 13, owner decision; EIP-7883-like, one configuration in every instruction set): maxLen = max(baseLen, modLen), mc = `params.ModExpSmallComplexity` (16) when maxLen <= 32 else 2 x ceil(maxLen/8)^2, it = max(1, msb(expHead) + `ModExpLongExponentMultiplier` (16) x (expLen - 32) when expLen > 32), gas = max(`ModExpMinGas` (500), mc x it), `MaxUint64` beyond uint64 (`TestModExpGasRule`; 8/1024/8 with an all-ones exponent costs 258,032, was 2,730); a base, exponent or modulus longer than `evm.MaxModExpLen` (1,024 bytes) is still an execution failure. ECRECOVER (0x01) FAILS for every input (section 14, owner decision; `ErrEcrecoverUnavailable`, "ecrecover is not available on this chain", `RequiredGas` stays 3,000): a CALL to it returns 0 and consumes the gas forwarded, a top-level transaction to it is a failed execution (fee paid). It used to succeed with an empty return, so Solidity's `ecrecover` gave `address(0)` for any signature; ECDSA authorises nothing on this chain (`TestEcrecoverCallFails`, `TestEcrecoverInBlock`). CREATE addresses differ from Ethereum's (EVM-07, `core/evm/evm.go` `Create`): `CreateAddress(CreateAddress2(caller, salt, keccak256(initcode)), nonce)` with salt = the value as an int64, 8 bytes little-endian, right-padded with zeros to 32 bytes, and nonce = the transaction's `Nonce` for a top-level deployment, the creating contract's EVM nonce for the CREATE opcode; CREATE2 is Ethereum's. A transaction with empty `OptData` only moves value, also to a contract: the recipient's code - `receive()`, `fallback()` - runs only on a call with data (EVM-10, `blocks/evaluate.go` `EvaluateSC`); Ethereum would run it and revert a plain transfer to a contract without a payable `receive`. The web UI session idles out after 30 min (`POST /api/logout` ends it); requests the page's timers make carry `X-QWID-Background` and are served without renewing it (RF-5: the account and key-info refresh, the DEX view refresh, a sent transaction's inclusion poll), while a user's request and the recovery bind and reveal polls renew it - an idle-out would wipe the wallet and stop the recovery; the unlocked wallet is bound to its session and wiped on logout, idle expiry or replacement by another session (AUD-H4 / WH-M9); the website wipes the wallet a registration creates once it is stored, and a loaded one no session takes (WH-M9). Gas price (COORD-04): every wallet signs at a price from `keyactions.GasPrice` - empty text is `keyactions.DefaultGasPrice` (10), otherwise a whole number 1..`common.MaxGasPrice` (100,000), anything else refused with the range; the source scan `keyactions.TestWalletGasPricesFromHelper` fails on a random or literal `GasPrice` in cmd/website, cmd/webui, cmd/gui, keyactions and cmd/sendingTransaction. The website has a "Gas price" field on its send, stake, DEX and token forms, the web UI one field for every transaction (request field `gasPrice`; register key, set recovery commitment and the policy cancel take it in their body, the keyactions builders through `Action.GasPrice` and `PolicyCancel`'s price, 0 meaning the default); a request with `"quote": true` builds the transaction and answers its price, declared gas and fee (`keyactions.Quote`) without signing, sending or opening anything - for a website account that still needs opening, the opening's fee with `"opening": true` (`openGate`), since the real request sends that registration first - and the pages show that fee and sign only when the user accepts it (web UI register key, set recovery commitment and policy cancel included). The website's automatic opening (`requireOpenAccount`) is signed at the price of the request that triggered it, the welcome payment at `WELCOME_GAS_PRICE`, `cmd/sendingTransaction` at `-gas-price`; the Qt wallet signs at the default (no field yet; Qt is not compiled by CI). A TRAN that did not succeed is answered with `keyactions.SubmitFailure`: `"resend": true` and "you may send it again (at a higher gas price if the pool is full)" only after a definite refusal (`keyactions.DefiniteRefusal`: a `transaction rejected: ...` reply or a request never sent, `clientrpc.NotSent`); after `Timeout` or no answer the outcome is unknown and the text points to Pending - with no replacement by fee a second transaction would pay twice. The web UI serves its own origin only (`cmd/webui` `sameOrigin`, WEB-07): Host must be 127.0.0.1, ::1 or localhost, the Origin - or the Referer's origin - must be exactly `http://` + Host, port included (a page another local program serves on another port is refused), any method but GET/HEAD/OPTIONS needs one of the two, and no `Access-Control-Allow-Origin` is sent; a script POSTing to it sends `Origin: http://<host>`. Its page carries CSP `default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'`, X-Frame-Options DENY, nosniff and `Referrer-Policy: same-origin` (LEDGER-11; not no-referrer, under which a browser sends `Origin: null` on the page's own POSTs). Its script is the served `wallet.js`, with no inline script or `on*=` handler in the page (WEBUI-CSP): an element names its action in `data-click`, `data-change` or `data-enter` (Enter, on keyup), with an optional `data-arg`, bound at load to the top-level function of that name, and an unknown name stops the script at load; `'unsafe-inline'` stays for style alone (the page's style attributes). Node replies reach that page only typed and checked (RF-2, `cmd/webui/handlers/node_views.go`): PEER only IPv4 addresses, the four topic names and recomputed counts, PUBA only its flags and 20-byte hex key addresses, PEND only hex hashes and addresses, a known pool and numbers - a reply with anything else is refused whole - and a DETS location the node does not send is shown as `unknown`; the page writes every value into markup through `escapeHtml` (`static.TestPageWritesValuesIntoMarkupOnlyEscaped`, a line check that refuses any other operand), and the Qt views of node replies are plain text. The website's CSRF check compares scheme and host (WEB-09): the Origin (or Referer's origin) must be WEBSITE_PUBLIC_URL's origin when it is set, else `https://` + Host on TLS to the process or, under `TRUST_PROXY=true`, when the proxy's `X-Forwarded-Proto` (its last element over every line) is https (final review WEB-4), and `http://` + Host otherwise - so behind a TLS proxy without WEBSITE_PUBLIC_URL and without a trusted `X-Forwarded-Proto` every form POST is refused, and start-up prints a `WARNING:` whenever WEBSITE_PUBLIC_URL is unset, whatever the bind; with an https WEBSITE_PUBLIC_URL the page carries `Strict-Transport-Security: max-age=31536000` (LEDGER-11). Browser-entered amounts (web UI and website) travel as the typed text - the pages send the input's text, and the request fields are `common.DecimalText` (a JSON string, or a JSON number kept as its literal text, never a float64) - and are parsed exactly by `common.ParseUnits(text, decimals)`: digits with an optional fractional part (`^[0-9]+(\.[0-9]+)?$`), at most the asset's decimals, within int64; an exponent, a sign, a comma or an empty mandatory amount is refused, never rounded (R2-WEB-04/05; an empty optional field - a DEX limit, a lock - is 0, `DecimalText.Units`). The Qt wallet keeps the float path (`common.CoinToBaseUnitsChecked`, AUD-M6). DEX TOKEN amounts (trade amount, liquidity token amount, displayed token pool and balance) use the token's own decimals from the node's `LTKN` list (`transactionsDefinition.TokenDecimalsFromLTKN`; browsers through `ParseUnits`, Qt through `common.ToBaseUnitsChecked`), as the Qt wallet does - a token the node does not list is refused, never scaled by a guess; DEX coin limits and QWD amounts stay in 8 decimals. An unnamed RPC `CNCL` (a bare hash) verifies only with the active wallet's keys, like `MINE` (AUD-M7). Signed RPC requests carry a replay guard (time + nonce, `common.NewRPCGuard`) between the request and the signature, which signs `wallet.RPCSigningMessage` (bound to the ChainTag); the node accepts each guard once, within 60 s of its clock, and refuses one whose time (whole seconds) is at or before the second its RPC listener started (stage 3B, GENESIS-06: the replay cache is memory-only) with `request was signed before this node started - send it again` - a request signed before a restart and delivered after it, which the user repeats (a `TRAN` carries no guard and is never refused by this) — build requests only through `wallet.SignRPCRequest`. A signed request names no node (GENESIS-06, R3-KEYS-04: no node binding, deliberately), and a replay on a second node changes nothing there: a signed operation from any source but loopback is refused (`Private operations only allowed from localhost`); MINE and VOTE verify only with the target node's active wallet (`nodeLevelOperations`, `handleVOTE`), so another node's wallet fails there; CNCL is a pool removal its owner signed; ACCT, PEND, WALL, VIEW, LTKN, GTBL and PEER only read. A replay needs local access to the second node within the guard's 60 s, and none survives a restart. The node refuses (RPC `TRAN`, `checkOperatorIntent`) a local stake flagged "Intend to be an Operator" into any delegated account other than its own `DELEGATED_ACCOUNT` - the largest own operational stake is recorded as the account's next operator and takes it over `common.OperatorChangeDelayBlocks` (8640 blocks, ~1 day) later (at once only in an account with no operator and no other staker's stake as of the parent, see "Operator of a delegated account" above), so such a stake takes the account from the node producing for it; a local guard, not consensus. DEX arithmetic is in whole base units, never floats (`blocks/dexMath.go`, audit 2026-11-12): a buy of d tokens pays `ceil(coinPool*d/(tokenPool-d))`, a sell receives `floor(coinPool*d/(tokenPool+d))`, so `coinPool*tokenPool` never decreases; an order the pool cannot price (empty side, whole-pool buy, result beyond int64) is skipped. `DexAccount.TokenPrice` is coin base units per ONE WHOLE token (price x 10^8, saturating; it used to be price x 10^(8+token decimals)) and is informational - trades are computed from the pools. Contract return words are read in full (`common.Int64FromSCWord`); a token balance beyond int64 fails the order, and a token declaring more than `blocks.MaxTokenDecimals` (18) decimals is not registered for the DEX. Registration (stage 2D, consensus): after a successful top-level deployment of token-shaped OptData, `name()` and `symbol()` must pass the ABI string rule (`common.TokenTextFromABI`: at least 64 bytes, first word 0x20 in full, second word's top 24 bytes zero and its low 8 a length 1..`common.MaxTokenTextBytes` (64), the text present; the text is `ret[64:64+L]` byte-exact, trailing bytes ignored - EVM-06: the old decoder read the offset word as the length, so every name was 32 bytes) and `decimals()` must return at least 32 bytes whose first word is 0..18; otherwise - a view that errs or exceeds its cap included - the contract is deployed and NOT registered (a failed `decimals()` used to register with 0). No later registration exists. A registered token's name and symbol persist byte-exact (AUD5-EVM-04): the EVM store keeps them as raw bytes in the token's record (`ER`, with the decimals and `reg_height`, the height of the block that registered it); `stateDB.TokenInfo`'s JSON (RPC `LTKN`) carries them as base64 under `name_b64`/`symbols_b64` beside the `name`/`symbols` strings, and `reg_height`; `LTKN` (R4-STATE-02) answers one token (payload: its 20-byte address) or a page of at most 256 (`'P'` ‖ uint16 BE limit 1..256 ‖ optional 20-byte cursor: the tokens above it, ascending; a page shorter than the limit means the end - an index key whose record is gone is skipped and the listing goes on), nil when nothing matches, from the records of the last persist point (`stateDB.PersistedToken`/`PersistedTokensAfter` on the state backend, `blocks.PersistedToken`/`PersistedTokenPage`), read with neither `BlockMutex` nor `StateMutex`; a token appears from its block's persist point (the live commit, a sync batch's end) and a rewind below its registration removes it; any other request, the old empty one included, is answered with the usage text. Wallets walk the pages with `transactionsDefinition.WalkLTKN`: Qt per view; the website and the web UI through one `keyactions.TokenList` per process, walked at most once per block interval and shared by `/api/dex/tokens` and their DEX amount scaling, which asks `LTKN ‖ token` alone only for a token the cached list lacks (registered since the walk, or past its 65,536-token cap); a failed walk is never cached; the saleBot asks `LTKN ‖ recipient` per purchase (`qwid.Client.IsToken`) and decides nothing on an error. RPC `ADEX` reads the token's decimals the same way. `cmd/scanChain` reads the tip registry once: a DEX order at h ran against a registered token iff `reg_height <= h-1`, or `reg_height == h` and the token's deployment (its stored body's `ContractAddress`) comes earlier in the same block. A DEX order naming a contract that is not a registered token (a token record in the EVM store, `State.TokenOf`) is refused at pool admission and dropped by `FilterUnbuildableTransactions` (`blocks.DexOrderRefusal`); in a block it is skipped (fee paid) before any call into the contract - the registration check precedes the first balance view (audit 2026-12-05 EVM-05). Views and the DEX token call warm their caller, callee and the precompiles (`PrepareAccessList`), as `EvaluateSC` does; an SSTORE by an address missing from the access list costs a cold access instead of panicking, and a panic during `CheckBlockAndTransferFunds` is its error (logged with the stack), so the callers' reset to the parent runs and a sync batch stores nothing after it. DEX buy/sell orders may carry a signed coin limit (`transactionsDefinition.DexOrderOptData`, OptData 16 bytes); an order whose limit the trade would break is skipped (fee paid), not a block error. Check/apply parity (audit 2026-11-12 full, F-TX-03/04): a transaction that passes `CheckBlockTransfers` must not fail in `ProcessTransaction` - a failure there invalidates a block every node already received, at no cost to the sender. So: a negative `Amount` is valid only as an unstake (delegated account 1..255) or a reward withdrawal (256..511); `Amount`, `LockedAmount` and `ReleasePerBlock` lie within +-`MaxTotalSupply` (`transactionsDefinition.AmountOutOfRange`, in `Verify`, a validity rule from genesis; audit 2026-12-05 COORD-06 - unbounded, fee+amount wrapped and a stake of MaxInt64 after a spend of the whole balance minted ~2^63), and the block check and pool admission sum fee+amount with `common.AddInt64Checked`; the owner's stake/unstake rules live in one place, `account.StakeChangeRefusal` (pacing, locks, non-zero amount), used by the block check and by `Stake`/`Unstake`, and a second own staking operation of one sender on one delegated account in a block is refused by the check (`blocks.ownStakeOp`; one on each of two delegated accounts applies) - the main pool holds one own operation per staking position and one withdrawal per reward account (`Transaction.StakePosition`, fix plan 01 C2: a second is refused at admission until the first is included or leaves the pool), and the producer filter evicts what `blocks.StakingRefusal` refuses on the tip and holds back only in-candidate conflicts and an operation paced already when it was pooled (C3; one paced by an operation of its position that landed above the tip it was pooled at is evicted); the check judges each staking transaction on an in-block copy keyed by (staker, delegated account) - the recipient's entry for a lock paid into someone else's stake, earlier locks into the entry counting - with the balance left after an unstake judged once on it, and fee+amount against the sender's running in-block balance (`CheckStakingTransaction`, stage 2C), so a release pays its fee out of what it releases; a pooled release (negative amount) is no credit in a sender's pending spend (`transactionsPool.TxSpend`: fee+amount, never below 0); reward withdrawals of one staker and delegated account are judged cumulatively against the parent's rewards (`blocks.rewardWithdrawals`) (a withdrawal the producer filter holds back for a local fault returns its draw, stage 3B), and a second cancellation of one escrow transfer in a block is refused - the producer filter (`FilterUnbuildableTransactions`) holds both back (audit 2026-12-05 STATE-02/03), and evicts a cancellation whose target left the escrow pool and an approval whose main transaction is in neither the multisig nor the main pool (R2-CONSENSUS-03/04); a multisig approval of nothing / of an expired main transaction, a multisig settlement the account can no longer pay, and an escrow/multisig policy change that cannot apply (a policy in force) are NOT block errors - the transaction stays, its fee paid, without effect; a DEX order must leave the sender's other spend of the block covered (`blockReservedSpend`) or it is skipped. When adding a rule to `ProcessTransaction`, add it to the check too or make its failure non-fatal. Where the check judges each transaction against the parent and application does not (audit 2026-12-05 STATE-01/COORD-01), the producer filter leaves it out: an address reveal whose account has been opened since (`transactionsDefinition.AddressOpeningRefusal`) is evicted, and one whose sender also sends a commitment registration in the candidate waits for a later block (`withoutRevealsOfRegistrants`, whatever the order). Since stage 3E (KEYS-08 residual, consensus) the block check refuses an address reveal whose sender sent a commitment registration (an opening) EARLIER in the same block (`checkOneRevealPerIdentity`, block order: "address reveal of <addr> after its commitment registration in the same block"); the reverse order stays valid and applies (`TestOpeningThenAddressRevealRefused`, `TestRevealThenOpeningStillValid`). A transaction that fails the application of the node's OWN block (`blocks.ownBlock`: its delegated account and active wallet) is blocked outright (`RemoveBlockBreakingTransactionByHash`), one failing another producer's block only ban-counted. The producer's loop (fix plan 01 C4, node-local, `nonceService.produceCandidate`): one candidate is built at a time (a `TryLock`: every nonce receive loop reaches it) and one is broadcast per height and parent until that block fails application on this node (`forgetBroadcast` in `applyLiveBlock`: a lone validator builds again at once, without the transaction application blocked) or `MaxBlockForwardInTime` (15 s) passes. A candidate `CheckOwnCandidate` refuses by naming transactions (`blocks.TxRefusal`, which keeps every caller's text and wrapped errors) is built again without them: one invalid on its own (a deployment from a policy account, a lock into no delegated account) is blocked as above, every other named one (a second opening, a key registered twice, a lock past its position's limit, an escrow cancellation, the bad ones the check purged) is left out of the selection for 3 heights (a recovery reveal for this height only; at most 20,000 hashes), and one refused again at a later height logs a `WARNING:` at most once a minute. One re-selection always, more while an attempt and an empty one still fit before the first candidate's second leaves the 5 s lookback (`services.ProducerLookbackSeconds`), then one attempt without transactions; a transfers refusal naming no transaction goes to that attempt at once, with the same `WARNING:` (at most once a minute) - never no block while the transaction stays pooled. Account policies mature (stage 2C, spec section 4): a policy transaction (to the sender itself, escrow delay or multisig signers; `transactionsDefinition.policyRefusal` - never on a lock, stake, reward, DEX, recovery, key-registration or approval, values per `account.PolicyShapeRefusal`: escrow or multisig, delay within `MaxTransactionDelay`, threshold of distinct signers) records the policy PENDING (`Account.PendingTransactionDelay`/`PendingMultiSignNumber`/`PendingMultiSignAddresses`/`PolicyPendingHeight`, append-only marshal, in the state root, also in the ACCT/DETS replies); `account.PromoteDuePolicies` moves it into force at the end of block `PolicyPendingHeight + RecoveryCommitMaturityBlocks - 1` (`blocks.applyPolicyMaintenance`, first step of `endOfBlockMaintenance`), so until then the account is a plain account (transfers not held, no hold fee, may lock). A newer policy replaces the pending one and restarts the week (last in block order wins); a self transfer of 0 with OptData exactly `common.PolicyCancelMarker` and nothing else (`transactionsDefinition.IsPolicyCancel`, an ordinary transaction - spare rule, no EVM) clears it, with nothing pending it only pays its fee, and from an account with a policy in force it is a held self transfer of nothing. A policy in force is never changed (`CanBeModifiedAccount`; the producer filter drops such a pooled policy, `blocks.PolicyChangeRefusal`). A block that marks a scheme as broken promotes NO policy and voids every pending one, also one whose last waiting block is the break block - the boundary of recovery commitments and pending operator changes; a policy survives a break only if it took force at the end of an earlier block (`account.VoidPendingPolicies`; account state, so a rewind restores it from the snapshot). A transfer pooled while the policy was pending owes the hold fee once it is in force: refused at admission, dropped by the filter. The index of accounts with a pending policy is node-local, rebuilt whenever the account map is replaced (`account/policy.go`). A genesis transaction's policy fields apply to its RECIPIENT, in force from height 0 (`genesis.validateGenesisPolicies`: one per recipient, not the operator, no lock). The saleBot refuses a hot account whose escrow is still pending, naming the block it takes force at. An escrow or multisig account creates no locked stake at all, not even in its own staking account (`blocks.LockRefusal`, in the block check, block application and pool admission; F-TX-01): a lock into another account moved its coins at once, past the delay and the approvals, and a lock in its own stake released at one base unit a block froze them for good. Plain stake/unstake stay allowed. Locks (stage 2C, a validity rule from genesis): `LockedAmount > 0` needs `ReleasePerBlock >= ceil(LockedAmount / common.MaxLockBlocks)` (15 768 000 blocks, ~5 years) and `<= LockedAmount`; 0/0 is no lock and a release without a lock is refused - one rule, `account.LockScheduleRefusal` (`transactionsDefinition.LockScheduleRefusal`), in `Verify`, the block check, the apply pass (`account.stake`), the producer filter and genesis load (`genesis.validateGenesisLocks`, naming the entry and the minimum release rate). The remaining locked amount saturates at 0 once the age reaches `ceil(LockedAmount / ReleasePerBlock)` (`StakingAccount.LockedRemainder`; every reader - `GetLockedAmount`, the unstake check - goes through it; `LockedAmount - age*release` wrapped for a large fast lock). A staking position holds at most `common.MaxActiveLocks` (8) unreleased locks, at most `common.MaxForeignLocks` (7) of them paid by other addresses (`account.LockCounts.CanAdd`; R4-STATE-01, 64/63 before protocol 3F-3: a position is one record and every write journals all its locks); released locks do not count. Pool admission judges it on the tip (`blocks.PoolStateRefusal`), genesis load per position over `staked_balances` and `transactions` (`genesis.validateGenesisLocks`); holding the 7 foreign slots for the longest time, `MaxLockBlocks` (~5 years), costs an outsider 7 x max(`MinStakingUser`, `MaxLockBlocks` base units) plus fees (7 x 1,000 QWD on the shipped configs, whose `min_staking_user` is the larger), paid into the owner's stake - the part not locked is the owner's at once and the locked part is released into the owner's stake over time (`TestForeignLockSlotsGriefBound`; lock-cap review L-2); the block check and the producer filter count the block's earlier locks (`blocks.blockLockCounts`), and application refuses a further one with "active stake lock limit on position". At the end of every block `account.CleanReleasedLocks` removes the fully released locks of at most `common.LockExpiryCleanupPerBlock` (64) due entries of the lock-expiry index. All three are protocol constants. Each lock records, parallel to `LockedAmount`, its payer `LockSender` and slot mask `LockSlots` (marshal: an appended section; state root: with the lock): the signature's slot together with its signing key's inherited mask as of the parent (`blocks.signerSlots`, shared with `keyRegistrationSlots`; block application passes the parent through `ProcessBlockTransfers(block, lastBlock, ...)`; `ProcessTransaction` without a parent records both slots). Genesis locks (allocations and genesis transactions) belong to the staker itself, mask 0. `StakingAccount.OwnStake(height)` is the staked balance less the unreleased locks other addresses paid in. A block that marks a slot as broken voids every lock whose mask has that slot and that was made less than `RecoveryCommitMaturityBlocks` before it (the key window, `pubkeys.voidedBy`; `account.VoidLocks`, in `applyRecoveryMaintenance`'s break branch, before the operator step): a third-party lock's still-locked remainder leaves the staker's stake and is credited to the sender's balance (created if absent; what the lock already released stays), an own lock is unlocked in place; the returned part is taken out of the lock's own deposit in the staking details (`account.returnDeposit`; no negative entry), so the account's matured stake is as if it had never been deposited - an outsider's lock just before a break cannot unmature the account; otherwise as an unstake (`StakeChangedAt`, emptied entry not operational; the staker's `LastStakeHeight` untouched) and marked for the operator recording; never fails the block. A genuine third-party lock (a vesting grant) made within a week before a break also returns its unreleased part to the grantor. `account.Stake` takes no lock: locks go through `StakeLocked`/`StakeLockedFor` with their mask. Token templates (`smartContracts/contract.sol`, website, webui) require `amount > 0` in `transfer` and `mint` - balances are `int64` and a negative transfer took the receiver's tokens (F-SC-01); tokens deployed from the old template stay vulnerable. Sync body requests (stage 2C task 9, node-local): the `sh` handler fetches bodies for the header right above our tip (h+1) on `authenticBatchHeader` (signature, link, merkle list) and its producer's eligibility on our LIVE tip state, the state application judges it on (`syncService.fallbackProducer`, R2-NETWORK-04: `blocks.ProducerEligibleIn` on `account.LiveView(h+1)` - the operator, node-minimum, top-128 and maturity rules of `LiveProducerRefusal`; a refusal opens no slot, charges nobody and is logged once a minute per source, a registry fault refuses; it decides what this node fetches, never what is valid, and refuses nothing the batch judge or application accepts, `TestFallbackGateEqualsApplicationProducerRules`) - the stall fallback: our staking snapshots may be unable to judge its lottery or a later producer, and without its bodies we could never advance; as blocks apply the next header becomes h+1, and for headers above it only within the `linkedHeader` run from h+1 (`verifiedAheadTop`: lottery, timestamp, difficulty, producer eligible in our snapshot); a header outside both whose bodies are missing ends the first pass. A header whose list breaks CheckBaseBlock's rule (`blocks.ValidateBlockTxHashes`: at most `MaxTransactionsPerBlock` hashes, none twice) is never requested, cuts the batch and charges its peer once (`penalizeBatchSource`); `authenticBatchHeader` applies the rule too, so `linkedHeader` runs stop there. A `bx` body is stored only for a hash this node expects (audit 2026-12-04 H5; any peer may answer, escalation included); unsolicited bodies are dropped and counted. Expectations come in two kinds. The verified run's hashes (and those of a block that passed `CheckBaseBlock`): `syncService.dueMissingTxRequests` registers them with `transactionServices.ExpectTxBodies`; this set and the `missingTx` bookkeeping each hold at most `common.MaxBatchBodies()` = (`NumberOfHashesInBucket`+1) x `MaxTransactionsPerBlock` = 21 x 5000 hashes, one batch of full blocks, and one batch more - the floor - for hashes a configured server's batch listed (NETWORK-02: `ListRunBodies(payer, floor, hashes)`, floor when the batch server is `tcpip.IsConfiguredSource`, `syncService.configuredServer`; `RunBodyFloor`), so runs of other producers filling the shared part refuse a configured peer's batch nothing - when full a new hash is refused and not asked for this round (the missing set first drops entries whose RUN expectation was consumed or lapsed - judged on the run set alone, `RunBodyExpected`, never on fallback slots), nothing in flight is evicted; an applied block's entries are dropped at once (`dropMissingTxFor`). The fallback header's hashes go to the FALLBACK SLOT of the sender's source IP (`ExpectFallbackBodies`, its bookkeeping `fallbackMissing`): one per IP with a sync connection - all node ids and connections behind one IP share it, `WHITELIST_IP` included (a limit, not a penalty) - one header (<= 5000 hashes) at a time; the source's next fallback header replaces it and ends the sweep window of the old header's bodies that were stored for this slot and claimed by nothing since (a run header renewing them, `RenewRunBodies`, or a live `st` request takes them over); the slot of a source no longer connected, or not renewed for 10 min, is dropped alike. So fallback headers - which any eligible producer can sign, any number per height - never refuse or evict the run's hashes. A fallback header whose bodies are all present is not cut when no slot can be registered for it; one with missing bodies is. A slot takes a DIFFERENT header at most once per 15 s while our tip - height AND hash - is unchanged (`fallbackReplaceInterval`, fix round 3): a new tip of ours lets the next h+1 in at once (one-block-at-a-time catch-up is never delayed), the same header re-sent is a renewal, a source with no record takes its first header, and a different header arriving earlier is ignored - not registered, its bodies not requested, no penalty, the slot's expectations stay. That record (header, tip, since) is the source IP's and outlives its slot, so a reconnect does not reset it (fix round 4); records leave 15 s after their header was taken unless the IP still holds a slot, and at most `maxFallbackClocks()` (4 x (`MaxInboundConnectionsPerTopic` + `MaxPeersConnected`), read when used: 280 with 64 + 6) stand - a further source IP gets no slot until one expires, unless the operator chose it (`tcpip.IsOperatorChosenSource`: a `WHITELIST_IP` address, a CLI peer argument, or a peer the node holds an outbound sync connection to), whose records stand beside the cap; a refusal for the cap is logged as such. Global bound: every header a slot takes needs a record, a record takes a different header at most once per 15 s, so between two sweeps at most (2 + `PeriodicSweepInterval` / 15 s) x `MaxTransactionsPerBlock` x (`maxFallbackClocks()` + E) fallback bodies are stored - the standing header and the 1 + 60 s / 15 s taken per record, E = the source IPs we held an outbound sync connection to within a record's lifetime (15 s) + `WHITELIST_IP` addresses + CLI peers - 6 x 5000 x 280 = 8,400,000 with E = 0, whatever the churn of source IPs; a body's hard lifetime (`MaxSolicitedBodyLifetime`) counts from its first store. A fallback header's request record (`fallbackMissing`) throttles header requests to its own peer only, never the verified run's (`outstandingMissingTxCount` counts the run alone), and lives only while its slot stands and serves its header: replaced, refused, dropped or its block applied, it goes. Every tip move comes with a sweep (after the block, or at the end of its batch), so between two sweeps the tip stands still and a source's slot takes at most 1 + 60 s / 15 s = 5 headers: per source IP what fallback headers make a node store is at most 6 x 5000 = 30,000 bodies (the live header and the 5 taken), the replaced ones gone at the next sweep (at most a minute apart). In bytes (R4-NETWORK-01, `transactionsPool.StoreFallbackBody`), a fallback body is charged to the delegated account whose producer signed the header listing it: the first, by ascending account, of the standing slots listing it whose account has room - at most `transactionsPool.FallbackPayerBytes` each, one maximal block's bodies (5,000 x (6,414 + 1 + the longer signature) bytes plus what the block gas leaves to price: 35,405,000 at the default schemes), and `account.MaxActiveStakingNodes` (128) times that in all (about 4.5 GB); a body no listing account has room for is not stored and stays expected (nobody charged); a verified copy of a charged provisional body is always stored and charged its own size, past the bound if need be; a charge leaves with its body (sweep, inclusion). The verified run's bodies are charged the same way on a tally of their own (NETWORK-02, `transactionsPool.StoreRunBody`): every body `bx` stores for the run, verified or provisional, to the delegated account that produced a run header listing it - recorded with the expectation when the `sh` handler, the fund-failure path or the provisional re-request asks for it (`transactionServices.ListRunBodies`; an expectation no header listed is charged to account 0) - the first such account by ascending id with room, at most `transactionsPool.RunPayerBytes()` = (`NumberOfHashesInBucket`+1) x `FallbackPayerBytes()` each, one sync batch of maximal blocks, which a lone validator produces (743,505,000 bytes at the default schemes), and three times that in all (2,230,515,000), plus one batch more - the floor, 2,974,020,000 bytes (about 3.0 GB) in all - for bodies a configured server's batch listed (`runTotalCap`, `runSharedBatches`; it was 128 times that, 95,168,640,000, about 95.2 GB, before NETWORK-02's total); a provisional body passes over a listing account whose marks are full, as one whose bytes are; when the run cannot take the bodies of the header right above our tip - the expectation set took fewer than it misses, or the run's bytes have room for at most one maximal block (`PoolsTx.RunRoomShort`) - the sync handler gives that header to its server's fallback slot instead (`syncService.runHeadToSlot`: its run expectations forgotten, its bodies charged on the fallback tally of its producer). Before, the run's bodies were bounded by count only. A hash holds one charge, run or fallback, never both (a fallback body the run takes over stays on its fallback payer, and a body block application drops for its signature keeps its charge until its record leaves, so the copy asked for again is not charged twice); refusals, the forced verified copy and release are as for fallback bodies. Filling one account's run budget takes a producer eligible for it that wins the lottery at a height above our tip - the lottery does not cover the transaction list, so variant headers of one winning ticket can list any bodies - and the 95 GB total takes that for each of 128 accounts. Residual, as for a fallback payer: an account whose budget is full of its own variant headers' bodies has the bodies of its real block refused - not stored, re-armed, asked again - until the sweep removes the variants' bodies, `SolicitedBodyWindow` (10 min) after the last header listing them was served, never later than `MaxSolicitedBodyLifetime` (30 min) after their first store, plus up to a minute until the periodic sweep; a producer that keeps serving such headers keeps it up, and other accounts' bodies are unaffected (`TestRunBudgetFullOfVariantBodiesUntilSweep`). Open: the byte budget isolates accounts in bytes only - the run's provisional marks are still one count share of 105,000 for every account, so one such producer can fill it with small bodies that fail `Verify` on our state (a few hundred bytes each, tens of MB, well inside its own byte budget), and every other producer's provisional run bodies then wait, re-armed, until the sweep removes them, on the same clock. `bt` requests are paced per destination (500 hashes per 200 ms) by one sender per peer, outside the sync handler (`syncService.paceBodyRequests`, R2-NETWORK-07: a queue per destination of at most `MaxBatchBodies()` hashes, none twice; a destination without a transaction-topic link when its turn comes drops its queue, and the 30 s missing-tx retry asks again). A sync round with nothing missing clears only the bookkeeping of the hashes it lists and its peer's fallback request (`clearMissingTxFor`). A requested body that fails `Verify` on the CURRENT state (its sender's key or spare commitment is registered by an earlier block of the batch), or cannot be verified here (sender's key unknown, a registry local fault), is stored PROVISIONAL, whatever `IsSyncing` says (stage 3A, CRYPTOIMPL-03; block application verifies it as of its parent, AUD5-FINAL): `PoolsTx.StoreProvisionalBody` marks the hash with its supplier (`ProvisionalOrigin`) and stores it only into an empty D0 record (the first stored copy stands), never over a verified or confirmed body. A provisional body is never served (`st` and `bt` skip it; `PoolsTx.LoadBody` reads bytes and mark under one per-hash stripe) and never pooled; a copy that verifies - gossip, an `st` answer, a later `bx` - replaces it (`StoreVerifiedBody`), a copy that does not is ignored. When a block fails on the signature of a provisional body (`blocks.TxSignatureError`, error text unchanged) application deletes the D0 body WITHOUT the move to BadTransactionDB and without a ban count (`DropProvisionalBody`; the mark stays, so the bad-DB fallback is skipped for that hash), and the sync handler re-arms the expectation and asks another sync peer ahead of us - neither the batch's server nor the body's supplier while another exists, taken in turn (`reRequestProvisional`, `otherSyncPeer`, ruling R17); the peer that served the block is not charged. The dropped body's source IP (`ProvisionalOrigin.SourceIP`, from `tcpip.RealIPForHandle`) is listed in the mark - at most `MaxBadProvisionalSources` (4), oldest out - and a further unverifiable copy of that hash from it is not stored (`ErrRepeatedBadSupplier`; the expectation is re-armed, nobody charged), while a copy that verifies always is (stage 3B). Phase 1's recovery of a body D0 lacks (confirmed DB, BadTransactionDB - never for a provisional hash -, the memory pools) runs under the hash's body stripe and its D0 write ends the hash's provisional mark (`blocks.recoverBodyUnderStripe`, `PoolsTx.WithBodyStripe`, stage 3B), so a racing provisional store finds the validated copy and a later drop cannot delete it. The marks have two shares: the verified run's, reserved - `transactionsPool.ProvisionalRunShare()` = `MaxBatchBodies()` (105,000) per listing account (NETWORK-02: it was one share for all accounts, which one producer's provisional bodies could fill), 315,000 in all and 420,000 with the floor for a configured server's batch - and the fallback slots' `maxFallbackClocks()` x `MaxTransactionsPerBlock` (1,400,000); a full share stores nothing and re-arms the expectation (ruling R6); a mark leaves with a verified copy, at inclusion, or with its body's solicited record at the sweep. A `bx` frame charges its sender once (ruling R7), only for a body bad by itself (`transactionServices.intrinsicBodyFailure`: hash/body mismatch or a bad proof of possession, at most `maxIntrinsicChecksPerFrame` (8) judged per frame; and for every body of the frame `bodyShapeFailure`: a signature shorter than 2 bytes, initcode beyond EIP-3860's limit, or declared gas outside [`MinGasUsage()`, `MaxGasUsage`] - NETWORK-02: `Verify` refuses each in every state (`MinGasUsage()` reads only the body's own bytes and compiled constants, `MaxGasUsage` the genesis config), so no block lists such a body, where it used to be stored provisional), which is not stored and whose expectation is re-armed; a signature failing under our registry is never charged on `bx` - gossip's `intrinsicVerifyFailure` is not used there, since our registry may lag the batch. EVERY stored `bx` body - verified or provisional - is released to the D0 sweep with a window of `common.SolicitedBodyWindow` (10 min, `KeepSolicitedBody`), renewed while a header this node expects bodies for (the run, or the sender's fallback slot) lists it (`RenewSolicitedBodies`, existing entries only), but never past `common.MaxSolicitedBodyLifetime` (30 min) after it was first STORED - then the sweep deletes it and forgets it, and a later need fetches it again. Inclusion (`TT`/`IX`; block application drops its record, `ForgetSolicitedBodies`) or a pool holding it keeps it. Besides the after-block sweeps, the sync loop sweeps at most once a minute (`transactionsPool.PeriodicSweep`, `PeriodicSweepInterval`: under `common.BlockMutex` taken without waiting, never while a block batch is open), so bodies leave on a node where no block applies. At start-up, after the escrow and multisig pools are reloaded and before any service starts, `transactionsPool.SweepOrphanBodies` deletes every D0 body that is not in `TT`, not marked `IX`, and in no pool (the release/solicited sets are in memory and lost on restart); it walks D0 in pages of 1000 keys (`database.KeysAfter`), only deletes, logs one count line, and is not run by read-only tools (`cmd/scanChain`, `cmd/checkSupply`). The main pool is not persisted, so after a restart this sweep also deletes the bodies of the pending transactions the node held before, and `DETS` no longer finds them (accepted). A rewind removes `IX` marks but never `TT`, so the kept fork suffix's bodies survive it. "On our chain" is therefore the `IX` mark, never `TT` (R2-COORD-01): pool admission's "already known" (pooled, or `IX`; a failed `IX` read is `refusedLocalFault`), the escrow/multisig reload and RPC `DETS` read it, so a transaction whose block was rewound - by a fork, or by start-up after a stop between the block and its persist point - is admitted again when resent or relayed, and `DETS` answers it as an unknown hash (a bare `TX`) until it is pooled again. `DETS` says `confirmed_db` for `IX` or a transaction block 0 lists (genesis writes no `IX`), takes the body from `TT` for display only, answers `memory_main` for a pooled transaction (whose D0 body it also finds; `pool_db` is a D0 body in no pool) and, when it cannot read `IX`, block 0 or the transaction's void record (`CX`; a failed read used to count as no void, so a cancelled or expired transfer read `confirmed_db`), a text that is not `TX` (`the node could not read its transaction index - try again`; the explorer answers that, and any other reply that is not `TX`, 503 "try again", never 404). Orphaned transactions are not re-pooled automatically: senders resend (the website's welcome reconciliation does after `MaxTransactionAgeBlocks + MaxForkRewindDepth` (`common.NeverIncludable`: no block more than `MaxForkRewindDepth` below the highest tip of a live kept record comes back, and RPC `TIPS` is read before the status and again after it; a changed or odd sequence, or a node that does not answer `TIPS`, is indeterminate), when no rewind can bring back a block including the original; the saleBot never re-signs a delivery - it halts it for a manual refund after `MaxTransactionAgeBlocks + MaxForkRewindDepth`, when no rewind can bring back a block that included it and the rewind sequence read with that height is still that even value). A gossip copy arriving between application (which archives the body in `TT` and drops the pool entry) and `StoreBlock`'s `IX` is pooled again (`readCandidate` drops pooled entries with `IX`, so no block includes it twice) only until `StoreBlock`, which, once its `IX` batch is committed, removes the block's hashes from the main pool and `D0` (`RemoveAllTransactionsRelatedToBlock`; live, sync and kept-suffix paths); a copy whose insertion comes after that removal takes itself out (`admitVerified` reads `IX` again after the insertion - a failed read there keeps it, answered admitted, and the age-out of `afterBlockPoolCleanup` bounds it; final review POOL-1). Live recovery has its own set (AUD-FINAL I2, capped alike; `SendGT` asks only for the hashes it took): `SendGT(..., "st")` registers the hashes a live block lacks, kept per producing delegated account at the current height (R4-NETWORK-04, `TrackLiveCandidate(id, hash)`: only a block that passed the live producer facts and the exact lottery is tracked; a new block of the same account - one producer's variants - replaces its entry and forgets the hashes no other entry lists, another account's block leaves it alone, `DiscardLiveCandidate(hash)` drops that block's entry alone, a height change clears all); the answer comes back as `tx` under `TT` only (the `st` handler always answers under `TT`), and a `tx` item with an expected hash goes through `admitSolicited` - verified as `admitToPool` verifies, admitted if the pool takes it, otherwise stored in D0 past the full-pool guard; the sweep keeps such a body for the 10-minute expectation window (`KeepSolicitedBody`). Unsolicited `tx` gossip is unaffected. `st` serves pooled (D0) and confirmed (`TT`) bodies only, never BadTransactionDB (stage 2C task 9); `bt` serves BadTransactionDB only when the body verifies (`loadForBt`). `st` and `bt` answers are bounded (audit 2026-12-05 NETWORK-02, `answerBudget`): each requested hash is loaded at most once, bodies are loaded one at a time and the answer stops at `MaxTxMessageBytes` per request (a first body larger than that still goes alone); `st` and `bt` skip the answer when the REQUESTER's send queue is congested - more than half its frames or bytes, or no send path to it (`SendChannelCongested(addr)` = `tcpip.QueueCongested(TransactionTopic, addr)`, stage 3A); a request naming more than `MaxTransactionsPerBlock` hashes over all its fields never reaches them: the message decoder refuses it whole and the transaction topic charges its sender once (`maxMessageItems`, since 8cd476e; ruling R21, the NETWORK-02 residual), `capBodyRequest` (`common.MaxHashesPerBodyRequest`) being the handlers' backstop should that cap rise; and one source IP (`verifyBudgetSource`, `WHITELIST_IP` included) is answered at most 2 x `transactionsPool.RunPayerBytes()` = 1,487,010,000 bytes of bodies per minute, `st` and `bt` together (R2-NETWORK-05, `answerAllowed`/`chargeAnswer`: a fixed window, checked before an answer is built and charged with what was built, so one answer may cross it; past it the request is skipped, nobody charged, one log line a minute; at most 4,096 windows, expired ones leave first, then the oldest) - it was 100 answers of `MaxTxMessageBytes` per 10 s, 7.2 GB a minute, for a requester reading fast enough to stay uncongested; an honest batch is at most one `RunPayerBytes()`, which its requester asks for in 42 s at its pace; the requester asks again for what is still missing (bt: the sync loop's missing-tx retry; st: a later sighting of the block, or sync). `OutputLogs` and a `ContractAddress` outside the hash (every transaction but a DEX order, whose token address is signed) are execution outputs: `Transaction.ClearUnsignedFields` empties them wherever a transaction enters from outside before execution - `admitToPool`/`admitSolicited` (tx gossip, st answers, RPC `TRAN`), `bx`/`bz` bodies, received nonces (`nonceService.firstNonce`, kept as oracle proofs/attestations) - so no peer can store or relay unsigned padding; block execution writes them afresh. Pool admission verifies (audit 2026-12-04 M1): `transactionServices.admitToPool` runs `Verify` with the schemes in force before any pool, pending-spend or `D0` change; it refuses a multisig approval carrying an amount, OptData, a lock or a policy (`blocks.ApprovalShapeRefusal`, the block check's rule, also in the producer filter) and, through `blocks.PoolStateRefusal`, a staking transaction the block check's own rule refuses on the tip (`blocks.StakingRefusal`, `CheckStakingTransaction`'s body moved unchanged: the stake minimum `MinOwnStake(operational)` and the balance an unstake leaves, `MinStakingUser` for a lock, pacing, operator keys, a withdrawal within the rewards, a lock into 1..255; fix plan 01 C1; the refusal text prints both minima), and the main pool holds one own operation per staking position (C2, above); the sender's pooled spend plus the transaction's (`transactionsPool.TxSpend`) must fit its balance - checked early, and binding under the pool lock in one step with the insertion (`PoolsTx.AdmitTransaction`), so two admissions of one sender cannot both pass on the same pooled spend (a recovery reveal does not count the pooled reveal it replaces) - and the insertion itself says why it pooled nothing: a held staking position is `refusedState`, the signer's pooled approval `refusedHeld`, an unaffordable sum `refusedUnpayable`, and only a hash already pooled (or one this node banned) is "already known", which `TRAN` reports as success; `tx` gossip and RPC `TRAN` decode with `message.DecodeTransactionTopic` (unverified, transaction topic `TT` only) - a gossip frame with any other field is dropped and its sender penalised (`ReduceAndCheckIfBanIP`), a `TRAN` carrying one is refused. `GetNonceTransactionsFromBytes`, which returns `NN`/`SS` items unverified, is for the nonce service alone (it applies `VerifyNonce`). D0 holds a pooled transaction's body until block application moves it to TT; an entry that leaves the main pool unincluded (eviction, age-out, held/deployment/cancellation/stale-address-reveal drop in `FilterUnbuildableTransactions`, RPC `CNCL`, `Clear` on a scheme change) goes through `DropTransactionByHash` or the pool's own eviction, which RELEASES its hash, and `PoolsTx.SweepReleasedBodies` deletes the D0 record at the end of `CheckBlockAndTransferFunds` (`transactionsPool.SweepAfterBlock`, under `common.BlockMutex`; a sync batch or kept-suffix re-application opens `BeginBlockBatch` and sweeps once at its end, since a later block of the batch may need such a body), unless it is included (`IX`/`TT`) or pooled again (audit 2026-12-04, D0 leak); `RemoveTransactionByHash` is for inclusion and releases nothing, and the escrow/multisig pools never release. A candidate the pool evicts at once (`AddTransactionEvicting` reports it) is not stored, and a body D0 held before its admission is kept (`KeepBody`) - unless it is a solicited body, whose release stands (stage 2C task 9). Full-pool guard (NP-H9): in `admitToPool`, before `Verify`, a full pool (count >= its capacity) takes only a transaction whose gas price strictly outbids its cheapest entry (`AdmitsPriority`), or a recovery reveal the pool would keep - replacing its identity's worse reveal, always, or protected among the oldest binds (KEYS-12, fix plan 02), so nothing that cannot enter is verified and a better-paying transaction still evicts the cheapest; a pooled or confirmed transaction answers "already known" instead, and a hash this node banned (it broke a block, or was refused more than `MaxNumberOfTxBans` times) is refused (`refusedBanned`: RPC `TRAN` reports it, gossip drops it uncharged; an expected `st` answer keeps "already known", DEVNET-02). Gossip verification budget (stage 3A, LEDGER-08, `transactionServices/verifyBudget.go`): after the full-pool guard and a de-duplication (a pooled or confirmed hash answers "already known" without `Verify` and costs nothing; a body only in D0 still costs one, ruling R22), each verification of a gossiped transaction spends one of `common.GossipVerifyBudget` (2 x `MaxTransactionsPerBlock` = 10,000) per `common.GossipVerifyWindow` (10 s, a fixed window - up to twice that across its edge) of the frame's source IP (every node id behind it shares it; `WHITELIST_IP` and operator-chosen sources too - it is no penalty), and of the node's own ceiling (LEDGER-08/NP-H9, one fixed window for all sources): at most 30,000 (`gossipVerifyCeiling`, 3 x `GossipVerifyBudget`) per window in all, of which the last 10,000 (`configuredVerifyReserve`) only a configured source may use - `tcpip.IsConfiguredSource`: `WHITELIST_IP`, a CLI peer, our own addresses, never a peer discovery made us dial (ruling R15) - so unconfigured sources share 20,000, first come first served, with no fair share among them; past either bound the rest of the frame is dropped unverified (`refusedVerifyBudget`), nobody charged, one log line a minute. Relays send each hash once, so such a transaction stays out of our pool unless another source sends it, until a block includes it (its body then comes by `st`/`bt`). Outside the budget: `bx`/`bz`, expected `st` answers (`admitSolicited`) and RPC `TRAN`. At most 4,096 source windows (`maxVerifyBudgetSources`: expired ones leave first, then the oldest). A `tx` frame charges its source once (`ReduceAndCheckIfBanIP`) only for an INTRINSIC verification failure (`transactionServices.intrinsicVerifyFailure`: hash/body mismatch, empty signature, a vouched registration's missing or invalid proof of possession, or a signature valid under neither the enclosed key nor the sender's newest registered key of its slot, with no key registration of the sender in the last `penaltyKeySettleBlocks`); unknown keys, the spare rule, pauses and other state-dependent refusals are not charged - a lagging node must not ban honest relays. Nothing is judged intrinsic for a transaction stamped above our height or while our state may lag (`uncertainScheme`: syncing, verified headers ahead, `common.IsBehindNetwork` - never a peer's `hi` height claim, R4-NETWORK-02); when only the stamp withheld the verdict the transaction is parked for its source IP (`deferCharge`: the newest per source, at most 128 sources, oldest out, 2 min) and judged again on that source's next `tx` frame once our height reached its stamp - an intrinsic failure then charges once (gossip only, never `bx`; a key registered at that height is still within `penaltyKeySettleBlocks`, so its relays are not charged), unless the chain changed a scheme above its stamp (`pubkeys.LastSchemeChangeAsOf`; a pause or spare replacement may have voided its signing key) or that record cannot be read - then it is dropped uncharged (final review NET-1). A sync `sh` batch must list consecutive ascending heights (`batchIndicesConsecutive`, F-SYNC-01). The `sh` handler reads the `IH` indices, only counts the `HV` items and checks the request (S2-01, `takeHeaderRequestWithEvidence`) before it decodes a header (stage 3A, X-2): a batch we did not ask that peer for is dropped undecoded and uncharged (an honest answer is unsolicited once its record lapsed), an empty or mismatched one is charged as before, without a decode. A request record is accepted for `headerRequestTTL` = `tcpip.FrameDeliveryBound(MaxMsgSizeSync)` + 1 min = 7.5 min (the slowest honest 16 MiB frame - sender deadline plus receiver slack - plus queueing); at most 4 per peer (oldest out) and 256 peers (`maxHeaderRequestPeers`: expired peers leave first, then the stalest one without a sync connection, then the stalest); the TTL governs acceptance only - re-asking keeps its 1 s / 15 s pacing and the 45 s stall watchdog. Header requests (`gh`, routine and fork) are queued synchronously (stage 3B, `tcpip.EnqueueUnicast`): the per-peer throttle is reserved first and released when the frame does not enter the peer's send queue, and the request record - with its time and the handle's owner (`tcpip.RefOf`) - is written only once it did; records and throttle marks of a handle's previous owner count as absent. An answer is matched preferring a fork record, then a routine record made since a catch-up grace waiting for that peer opened (`common.CatchUpGraceStartFor`), then the oldest; only an answer matching a request made since the grace opened ends it (ruling R16). A competing fork block charges its peer only for a failure of its own - hash, header signature, `CheckBaseBlock` (`forkInvalid`); a refusal on our state - a branch given up within the hour, no staking snapshot near the parent, producer eligibility, attester authorisation or lottery evidence on our nearest older snapshot, a local fault (`forkRefused`) - is not charged, and when most live peers serve the refused branch the node logs a `WARNING:` at most every 10 minutes (AUD-FINAL I1). A transaction a block will hold in the escrow or multisig pool pays for the hold (audit 2026-11-13, F-POOL-01): minimum fee + `common.HoldFee(blocks)` (`HeldTxFeePerWeek` = 1 QWD per `MaxTransactionDelay` blocks) - an escrow transfer for the account's delay, a multisig transaction for the whole `MaxTransactionInMultiSigPool` window times (1 + signers), the unused part refunded at settlement (`refundUnusedHold`, BlockFee lowered by `ProcessBlockTransfers`' refund total). Approvals pay no hold fee but must name a pending multisig transaction (in the pool or earlier in the block), come from one of its account's signers, repeat its recipient, once per signer. One rule, `blocks.HeldTxRefusal`, in the block check, pool admission and `FilterUnbuildableTransactions`; wallets set the fee with `transactionsDefinition.ApplyHoldFeeFromAccount` (the sender's ACCT reply). The producer includes the approvals of one multisig transaction only up to its account's threshold, counted as settlement counts them (`CountMultiSignApprovals` over the transaction's group in the multisig pool, the transaction itself and the approvals the candidate keeps; the candidate always takes one); the rest wait in the main pool and leave once the transaction is no longer pending (RF-1, node-local, `blocks.approvalTally`). A multisig transaction settles once (RF-1/RF-13, consensus, protocol 3F-4; `blocks.ProcessTransactionsMultiSign`): its group is the transaction and the approvals naming its FULL hash (`multiSigGroup`; the pool's 8-byte key only finds candidates, and whatever else shares it is another group, neither counted - `CountMultiSignApprovals`, also RPC `PEND` - nor settled, voided or removed); when it settles, is voided (the account cannot pay) or expires, the whole group leaves the multisig pool through the pending-pool journal, so a rewind brings it back. A surplus approval later in the same block (the check judges each approval against the parent's pool) then finds nothing pending: it pays its fee, does nothing (a `VoidedExpired` record of its own), is never a block error and reloads nothing; in a later block the check refuses an approval naming it, as any approval naming no pending transaction. There is no archive fallback (`loadMultiSignMainTx` is gone): the multisig pool is persisted with every change, reloaded at start-up and journalled, and does not drop an entry to make room (a full pool refuses the new transaction; an abandoned group keeps its slot, known limit 19), and the block check refuses an approval naming no pending transaction, so a node holding the chain's pool finds every transaction a valid approval names; the fallback served only the double settlement (a settled transaction put back pending and settled again on the approvals left behind - a second debit, credit and hold refund). A staking, lock or reward transaction (`blocks.IsStakingTx`: recipient a delegated account 1..255 or a reward account 256..511) carries no `MultiSignTx`: one more clause of `ApprovalShapeRefusal`, so the block check refuses it, pool admission refuses it uncharged (RPC `TRAN` included) and the producer filter evicts it (RF-1; it replaced the pool-only `NamedMultiSigTargetRefusal`, RF-1b) - such a transaction skips the held-transaction rules, and the hash it named was read by settlement: naming a settled transaction settled it again, naming a hash sharing the pool key removed another account's group without a void record. The web UI and Qt send forms refuse to sign one, or a multisig hash with a lock, before any node call (`keyactions.ApprovalRefusal`). EVM runs use one interpreter configuration (`blocks.evmExecutionConfig`) with KECCAK256 preimage recording OFF; preimages are not part of the EVM state (F-EVM-01, they grew the state 69 MB per cheap transaction). SELFDESTRUCT follows EIP-6780 (stage 2D, consensus): it clears code, nonce and storage only of a contract created in the same transaction (`createdInTx`, reverted with the creation); an older contract keeps them and only its balance moves. A CALL to a precompile or a fresh address writes no EVM state: an address exists only with a non-default record (`Exist` = `HasState`). The per-identity key limit (`MaxKeysPerIdentity`) is checked in `Verify` and, counting the block's own registrations, in `CheckBlockTransfers`. One key, one identity (stage 2B, KEYS-01): a key is bound to the first identity that registers it - its key record names that identity, voided by a break or not - and never moves. Every registering shape (opening, committed spare, recovery and address reveal, vouched registration) refuses in `Verify`, as of the parent, a key whose record names another identity (`pubkeys.BoundElsewhereAsOf`: the record exists and was first registered by `asOf`); a reveal into one can never apply (`RevealCanNeverApply`), and `recoveryplan` refuses to plan one before the secret is public - PUBA, asked with the wallet's key ids after the identity (`wallet.PUBAPayload`), answers `boundElsewhere`. With the block check's one-registration-per-key-id rule, `registerPubKey` never meets a bound key in an accepted block; if it does, the block fails. Takeover is gone (no `takeoverMark` journal entry); a voided key of the identity registers again for that identity only (its `held` test reads the record's identity as well as the list). Invariant: every entry of an identity's key list has a record naming it (`requireKeyListsNameTheirOwner` in the tests). `cmd/registerPubKey` refuses a key bound elsewhere, and any write on a chain above genesis. The escrow and multisig pools are chain state: local bans do not apply to them, and a persisted entry reloads when a block of our chain carried it (its `IX` mark, R2-COORD-01), without re-verifying its signature (F-POOL-02); a transaction its block would hold in a full pool is refused by the block check (`heldPoolOf`, `FreeSlots`, F-POOL-01). Matured escrow entries settle in an order taken from chain data only - ascending by the transaction's `Height`, then by hash bytes (`blocks.sortEscrowSettlementOrder`, over the due entries only: an entry not due, a transfer to a delegated account and a lock naming no delegated account are set aside first, RF-12), never the pool's heap or DB-key order, which differ between a continuous and a restarted node - and an entry whose settlement fails is skipped (an unpayable transfer leaves the pool as before, other failures stay pooled) while the batch goes on (audit 2026-12-05 STATE-04, a consensus rule). Multisig settlement needs no such rule: it settles the one main transaction each approval in the block names, in block order, once (the group leaves with it, above), and a failure there is a block error or a void, never a partial batch. An embedded oracle proof signed with the PRIMARY scheme does not count when the containing block's parent has the primary paused (`proofPauseFlags`; producers filter with `AuthorizedOracleProofs(proofs, lastBlock)`); the secondary is never gated (F-CONS-06). Second signature on validator nonces (audit 2026-11-14, votes and price only - headers and user transactions keep one signature): with the primary live, a validator holding an eligible spare key (`pubkeys.SecondFactorKeysAsOf`: in force, and not voidable or registered at least `common.SecondFactorKeyAgeBlocks` before the parent) counts only when its nonce also carries a signature by one of those keys - a third length-prefixed field after the votes in `OptData`, signing `H(LB("QWID-NONCE-SIG2-v1") ‖ ChainTag ‖ hash of the nonce with that field empty)` (`transactionsDefinition/nonceSecondSignature.go`); the primary signature covers the whole nonce. A validator without an eligible spare counts with one signature. A proof that does not count stays valid in its block but is left out of the price data and the vote tally (`blocks.ProofCounts`, also the producer filter); nodes add the second signature in `generateNonceMsg` when their own spare is registered. The primary signature covers the second-signature field, so no relay can strip it; but a forger of the primary can send a one-signature nonce of such a validator first, so the nonce service judges every nonce with `blocks.ProofCounts` on its tip before the replay slot (KEYS-04, node-local, `nonceService.acceptNonceFrom`): a nonce that counts replaces a stored one that does not - replay slot (`seenSenders` records whether its nonce counts), oracle proof, price, votes and attestation (`oracles.ReplaceOracleProof`/`ReplacePriceOracle`/`ReplaceAttestation`, `voting.ReplaceVotes`) - once; a counting nonce is final, and a nonce for its slot is refused without being judged. Our own nonces are acted on whatever the slot holds, but a non-counting copy never stays stored over our counting one.

Recovery phrases — exactly which flows produce one:
- **CLI generator** (`go run cmd/generateNewWallet/main.go [-genesis | node_ip]`): creates a wallet **from** a fresh 24-word BIP39 phrase (shown once, three words typed back to confirm), and restores a wallet from an existing phrase. The phrase is read without echo and stored encrypted in the wallet file.
- **Qt GUI** (`cmd/gui`): restores from a phrase, and displays the stored phrase after the wallet password is re-entered (WH-C5) - only when it derives both live keys in their roles (`Wallet.BackupMnemonicWords`, REV5-8; see the wallet file line below).
- **Web UI** (`cmd/webui` "Create New Wallet") and **public website** (`cmd/website` registration): create wallets with **random** keys and **no** recovery phrase — the phrase must never cross HTTP (design decision 3). The encrypted wallet file plus its password is the only backup, and both handlers say so in their creation response. New web wallets also encrypt a random recovery root with the wallet key. An older wallet can opt in with `resetWallet file-recovery` and a new backup.
- Wallets created before this feature have no phrase and never can, since a post-quantum secret key cannot be encoded as one (CW-M2) — back up their encrypted wallet file instead.
- Public-key registration has exactly ONE channel: a registration transaction carrying the pubkey (`TxData.Pubkey`), sent **manually** by the operator; `ProcessBlockPubKey` registers it on every node when its block is applied. **A key travels only in a registration (stage 2B, KEYS-09):** a transaction with a non-empty `Pubkey` verifies only as an opening, a commitment change (its key already in force for the sender), the committed spare's pure registration, a recovery/address reveal, or a **vouched registration** - `Recipient` = `common.KeyRegisterAddress` (`recoveryAddress('K')`, in `IsRecoveryAddress`, refused by the saleBot), `Amount` 0, no policy, `OptData` = the new key X's proof of possession: X's signature (wallet.Sign output, its slot byte first) over `common.KeyPossessionMessage(sender, kid(X))` = H(LB("QWID-key-pop-v1") ‖ ChainTag ‖ sender ‖ kid(X)), verified with the pause flags OFF under the parent's scheme of X's slot; the authority is the transaction's signature by a registered key of a LIVE scheme. Build it with `transactionsDefinition.VouchedRegistration` (front ends: `PrepareKeyRegistration`, which turns a pure registration signed by the other slot into one and refuses a key on anything else). X must be new to the sender and bound to no other identity (`pubkeys.BoundElsewhereAsOf`, voided or not). It runs no EVM (gas = `MinGasUsage`), is fee-only in `processRecoveryTransaction`, never held and pays no hold fee, counts as a key registration for the spare rule, and its key is voidable. A missing or bad proof is an intrinsic failure (`transactionServices.badKeyPossession`). A block registers a given key id at most once, whatever the shapes and senders (two openings of two addresses built from one key included): a second is a block error in `CheckBlockTransfers`, and `FilterUnbuildableTransactions` holds it back, pooled, as it holds a second opening of one identity and a new key past `MaxKeysPerIdentity` (counting the keys held as of the parent and the candidate's) - the first may still not land; only a kept transaction marks its key and opening (`blocks.admitKeyRegistration`, stage 2C I-1/M-1/M-2) (`Transaction.RegisteredKeyID`; a commitment change registers nothing). A pooled key-carrying transaction that can never verify again (`transactionsDefinition.KeyRegistrationDead`, the facts `Verify` reads as of the parent, no signature) - key bound to another identity; (anything but a commitment registration) key already in force for the sender; a commitment registration of an opened identity enclosing a key not in force for it, or signed in a paused slot (an opening signed by a paused key also needs a valid signature from the active partner); a new key at the key limit - is dropped by the producer filter and, after every applied block on every node, by `PruneDeadKeyRegistrations` in `afterBlockPoolCleanup` (at most 1000 judged; final review I1: held back, it broke the next candidate, one wasted block per fee). Every other transaction carrying a key - a transfer, stake, DEX order, contract call, a pure registration of anything but the committed spare - is refused. Nothing self-registers and nonce transactions never carry keys. After a voted scheme change the node derives its new key and logs an operator instruction. Nonces and block headers are signed only with a registered key of a live scheme (`services.SigningSlot`); a node holding none sends no nonces and produces no blocks, but keeps following the chain - an unverifiable signature would read as a forgery and get it banned.
- **Spare rule (consensus, from height 0; replaced the dual-key rule):** until an identity has a way out of a broken scheme - a commitment to its spare key's ADDRESS (`SpareCommit`, in force or pending) or both a primary and a secondary key registered (validators keep the latter: they must sign at once when the primary is paused) - the only transaction it may send is a key registration (`Transaction.IsKeyRegistration`). Publishing both keys up front widened the attack surface for nothing: the spare's public key now stays unpublished until needed. **Identity address (stage 2B, KEYS-03):** an identity's address is `common.IdentityAddress(first, second)` = H160(LB("QWID-identity-v1") ‖ first(20) ‖ second(20)) of its slot-1 and slot-2 key ids (a key id stays `PubKeyToAddress(key)`); a key K with partner id P proves identity I when I is IdentityAddress(kid(K), P) or (P, kid(K)) (`common.ProvesIdentity`, P non-zero and != kid(K)). Opening an account is ONE registration (`transactionsDefinition.OpensAccount`: no key of the identity in force and no commitments as of the parent): either of the address's keys K, `Recipient` = `common.RecoveryCommitAddress` (the explicit marker, audit 2026-11-12 P-05), `OptData` = the partner P (20 bytes) followed by the recovery commitment C (20 bytes, absent without a phrase) - build it with `transactionsDefinition.CommitmentRegistration`. Verify requires K to prove the sender with P, K bound to no other identity as of the parent (a record naming another identity, voided or not - `pubkeys.BoundElsewhereAsOf`), and K's own signature, checked with the pause flags OFF (the address names K, so a forged opening can only open the owner's address with the owner's keys; either key opens whatever is paused). An opening signed by a key of a scheme paused as of the parent carries exactly P: a paused scheme sets no recovery commitment. Applying it registers K (never voidable), puts `SpareCommit` = P in force at once (`account.SetOpeningSpare`; nothing later clears it - a break voids only the pending pair) and records C as a PENDING change with the same spare, maturing and voidable like any (`account.OpenAccountCommitments`). An opening is never held in the escrow or multisig pool and pays no hold fee (`blocks.heldPoolOf`); from an account with such a policy its OptData is exactly P. For an identity that has a key in force or commitments the same shape is a commitment change (pending, held by a policy as before) whose key must already be registered to the sender (audit 2026-11-12 P-02). There is no other way to register a first key: the pure self-registration of the key an address hashed to is gone, and so is its pause exemption (KEYS-02). **Committed spare:** a pure registration of exactly the key whose address was committed, signed by that key itself, is authorised by the match (pause-exempt) - the way out when the identity's registered key belongs to a paused scheme. It is never held, from an escrow or multisig account either, and pays no hold fee (`transactionsDefinition.HeldPoolOf`: a pure registration is never held; block application, block check, pool admission, the producer filter and `keyactions.Build` agree; final fix wave N3): like a reveal it moves nothing, and its key registers when its block applies. **A paused scheme authorises no new key** otherwise: its signature is what a forger makes. **Voidable keys (consensus, audit 2026-11-12 P-01):** a key that joins an identity on ANOTHER key's signature is marked voidable with a slot mask (`blocks.keyRegistrationSlots`, record flag 1..3; KEYS-13): the slot of that signature, plus the mask of the vouching key - the one `Verify` authenticated it with, `Transaction.VoucherKeyAsOf` - while that key is voidable and registered less than `RecoveryCommitMaturityBlocks` earlier (`pubkeys.InheritedSlots`), so a key vouched in by a forged spare cannot launder a key of the primary slot; a block that marks a scheme as broken (`blocks.brokenSlots`: a pause of the live primary breaks slot 1, a spare replacement slot 2, an unreadable config both) voids every such key whose mask meets the broken slots and registered less than `RecoveryCommitMaturityBlocks` before it (`pubkeys.VoidedAsOf`) - the signature may have been forged, exactly the reasoning that voids unmatured commitments (which any break voids, slot or not). Never voidable, decided by shape: the key of an opening, a key registered by a recovery/address reveal, and the committed spare's own pure registration (a vouched registration of the committed spare is voidable). A voided key stays in the address list but no `*AsOf` reader returns it (`pubkeys.LoadAddresses` alone is raw); it can be registered again through a path that needs no broken signature. So a validator should commit to its spare's address when opening its account, or register the spare more than a maturity period before any pause - a spare registered later by the primary's signature does not outlive a pause of that primary, and the pausing block's producer must hold one that does (`checkPauseLeavesRegisteredKey`). The former stranded-identity escape hatch let a forger attach its own spare to a victim and was removed. The only other pause exemptions are the opening, the reveals and a vouched registration's proof of possession (not its voucher's signature). A wallet persists its two key ids at creation or restore (`Wallet.IdentityKeys`, file field `identity_keys`) and its address is their `common.IdentityAddress` (`Wallet.SetIdentityFromAccounts`; webui, website and CLI generator create both keys whatever is paused), never recomputed after a scheme change; it opens with the live slot's identity key and the other one as partner (`Wallet.OpeningData` / `OpeningKey`; a paused slot's key without C; the web UI and Qt through `wallet.OpeningFromPUBA`, which builds no opening for an identity with any commitment). Wallets mirror the rules in `wallet.SendRefusal`, which refuses any key signed by a paused scheme except in an opening carrying P only, and (stage 2C, its `TxShape` argument, `Transaction.WalletShape`) a lock outside `account.LockScheduleRefusal` or a policy outside `account.PolicyShapeRefusal`, in the node's words. The front ends' stage 2C texts and views come from `keyactions/governance.go`: the operator delay, the 5-year lock bound, the third-party lock note (not counted for operatorship, returned to its sender by a break within a week), a pending policy with its maturity height (ACCT), the policy cancel (web UI `POST /api/escrow/cancel-pending`, Qt "Cancel pending policy"), and per staking position (ACCS + VALS) the operator change and whose each lock is. Nodes sign nonces and headers only with THEIR OWN key registered in a live slot (`services.SigningSlot` compares key bytes: Falcon-512 and Falcon-padded-512 share a key length). A key's length is valid when it is the public-key length of its slot's scheme AS OF THE PARENT (`common.IsValidPubKeyLength(n, primary, sigName, sigName2)`, GOV-04): `Verify` and the recovery reveal with the names they are given, `ProcessBlockPubKey`/`StorePubKeyInPatriciaTrie` with the parent header's (`GetSigNames`; in a sync batch block k+1 sees block k's replacement), genesis with its own compiled schemes (`genesisSigNames`) - never the process's configuration, which keeps no "previous" scheme any more. No grace window: a replaced scheme's key is refused from the block after the replacement. An address reveal's old key is judged against the retired scheme it names, not a slot. An enclosed key's SLOT and id come from the parent's schemes too (`common.PubKeyInSlots`: slot 1 when its length is the primary scheme's, else slot 2 when the secondary's, else refused; in `verify`, `ProcessBlockPubKey`, `KeyPossessionRefusal`), never from `pk.Primary` as `PubKey.Init` set it from the process config. So the two slots never run schemes of one public-key length: genesis refuses such defaults (`genesisSchemesRefusal`) and a scheme replacement with the other slot's key length is refused (`checkEncryptionChangeShape`, producers included). Genesis reads its schemes only from `genesisSchemes` (keys, header bytes, signature checks). `ProcessBlockEncryption` installs a block's config at every height (the old `< 3` gate is gone), and a rewind whose target's schemes cannot be read fails (`EncryptionConfigsOfBlock`, read before any state changes). **Genesis (stage 2B, design section 7):** every identity genesis registers keys for is derived from its two keys - the operator's `IdentityAddress(kid(operator_pub_key), kid(operator_pub_key_2))`, a staking entry's `IdentityAddress(kid(pub_key), kid(pub_key_2))` (`genesis.deriveGenesisIdentities`); the second key is required, a staking `account` that is not that identity and two entries of different identities sharing a key are refused at load (`genesis.Load`), no JSON field was added. Both keys register at height 0 through block application's routine, never voidable (`blocks.RegisterGenesisKey`). A genesis transaction registers no key (its `pub_key` is ignored); its recipient is a bare address its owner opens on chain. The registry invariant (every list entry's record names the list's owner) is `pubkeys.KeyListsNameTheirOwner`. A new config is made with `cmd/genesisTool` (docs/genesis-procedure.md).
- **Recovery commitment (hash-only key recovery):** a key registration sent to `common.RecoveryCommitAddress` sets the identity's commitments (P-05: an explicit marker - no other transaction does, and nothing else may be sent there): `OptData` = spare key address (20 bytes) ‖ recovery commitment `C = H160(LB("qwid-recovery-commit-v2") ‖ LB(RecoveryTag(S_n)))` (20 bytes, optional; `common.RecoveryCommitment`, `RecoveryCommitmentOfTag` - computed from the bind's tag since KEYS-12, so a bind names the commitment it is for), where `S_n = H(LB(domain) ‖ ChainTag ‖ LB(seed) ‖ main address ‖ n)` comes from the BIP39 phrase or the independent encrypted root in a web wallet file (`wallet.RecoverySecret`; never from secret keys, never stored; per network - a secret revealed on one network opens nothing on another - and refused while the ChainTag is unset). An eligible opening registration omits C only for a wallet without recovery material (`wallet.ErrNoRecoveryPhrase`); any other derivation failure stops the opening in every front end (`Wallet.OpeningCommitments` returns it), since an account opened without C stays without recovery. The latest commitment wins but matures only after `RecoveryCommitMaturityBlocks`, and a block that marks a scheme as broken (pausing the live primary, or replacing the spare; `blocks.brokenSlots`, any slot) voids unmatured ones - including changes still held in the escrow or multisig pool (`blocks.voidHeldCommitmentRegistrations`, P-04; journalled, so a rewind returns them) - replacing an already-paused primary or un-pausing does not, so commitments set with the live spare right after a break survive the changes that follow it. A paused scheme can never set one. A commitment change is held like a transfer: from an escrow account it takes effect only when the escrow delay ends (cancellable until then), from a multisig account only once approved; its maturity counts from that settlement (`blocks.settleCommitment`). A reveal is never held - its authority is the phrase-derived secret, and an escrow cancellation could be signed by whoever broke the identity's schemes. Recovery runs in two phases, neither of which needs a working signature scheme of the identity:
  1. **bind** to `common.RecoveryBindAddress` from any funded account: `identity ‖ tag(S) ‖ H(identity ‖ newKey ‖ nextC ‖ S)`. Binds are keyed by (identity, tag, payload) (`common.RecoveryBindKey`, audit 2026-11-12 P-03): the tag is public in the mempool, so a bind copied with another payload sits beside the owner's instead of blocking it, and the reveal looks up the bind with exactly its own payload. A repeated bind keeps the first (its age cannot be reset). Someone who learns S from a reveal in the mempool can make a valid bind, but it is `RecoveryBindDelayBlocks` from being usable and lies outside the bind window (below). **Bind epoch (KEYS-12, consensus from the next genesis, under both rule sets - `consensus_rules` absent (legacy) or `v2`):** the first bind whose tag's commitment (`RecoveryCommitmentOfTag`) is the identity's commitment IN FORCE at the bind's block (`EffectiveRecoveryCommit(h)`; a pending one starts nothing) starts the identity's bind epoch - `Account.RecoveryEpochCommit`/`RecoveryEpochHeight`, set by `account.ApplyRecoveryBind` at bind apply on the in-block state, never refusing the bind - unless an epoch of that commitment runs: a new one starts only at h >= start + W + `RecoveryBindExpiryBlocks` (after every bind of the old window expired); a bind of another tag writes nothing, and the reveal that consumes C clears both fields. A bind of the commitment in force included in its epoch's tail (start + W <= h < start + W + `RecoveryBindExpiryBlocks`) pays its fee and is not stored. An identity with commitments (`Account.HasCommitments`: a spare or recovery commitment, in force or pending - the notion that refuses its address reveal) stores only a bind whose tag opens its commitment in force at h: a bind of any other commitment - still pending, a change still held in the escrow or multisig pool, a next commitment a fork has not installed - or of a tag that opens nothing of it pays its fee, is not stored and starts nothing (delta review M1, re-check R1: it could never be revealed). An identity with no commitments - the address reveal's case; one opened by an opening or an address reveal always has `SpareCommit` - stores its binds as before. Only a stored bind starts an epoch (`account.ApplyRecoveryBind`, review F1/F2): so a copy of the owner's payload never sits on chain outside a window, and the owner's bind of the same payload in a later window - or, after a bind made before its commitment was in force, once it is - counts. A commitment reveal counts only with a bind made in the first `common.RecoveryBindWindowBlocks` W = 231 (= `RecoveryBindDelayBlocks` - `MaxForkRewindDepth` - 1, ~38 min) blocks of its commitment's epoch: `revealBind` refuses any other with `transactionsDefinition.ErrRevealBindOutsideEpoch` before the bind's maturity - as of the parent in `Verify` (pool, block check, own candidate), at the tip in `RevealBindHeight` - and `RevealCanNeverApply` includes it (any later epoch starts above that bind), so the pool prunes such a reveal (`PruneDeadReveals`), never protects it and the lane never takes it. Why it narrows the copier's race to consensus: S is public from tip o+359 at the earliest (o >= e the owner's bind, e the epoch start), a branch a node at that tip adopts keeps its blocks up to 128 below it, so a copier's bind lands at o+232 >= e+W+1 - one block of margin (`blocks.TestCopierBindOnForkOutsideWindow`, `TestRewindAcrossRecoveryEpoch`, `syncService.TestForkDepthBoundaryKeepsCopierOutsideRecoveryWindow`, `common.TestBindWindowBelowDelayMinusRewind`). Check and apply agree: a bind of the block changes the epoch only where the parent's had ended or was absent, and the reveal then already fails on the parent; apply re-checks only C. Address reveals keep the old rule (no epoch). Record: account codec group bit 5 (commit(20) ‖ height i64), absent when both are zero, so records, vectors and roots without an epoch are unchanged; `ProtocolVersion` 3F-3. What it does not cover is under "Known limits of the bind epoch" below.
  2. **reveal** to `common.RecoveryRevealAddress` from the identity, signed by the new key (pause-exempt): `S ‖ nextC` plus the new pubkey. It is valid once the bind is at least `RecoveryBindDelayBlocks` old. **Reveal priority (audit 2026-12-05 KEYS-12) - producer and pool POLICY:** for a commitment reveal the bind epoch above narrows the copier's race to consensus (a bind made after S could be public is outside the window, its reveal invalid everywhere); the policy below still orders reveals inside one window and decides the address reveals and the cases the epoch's known limits list. Without the epoch a copier of S could bind and wait the delay, so the owner's head start was those blocks, as long as honest producers made them. Producers (`blocks.AssembleCandidate`, via `nonceService.poolCandidates`, which adds every pooled reveal to the best-paying peek) place reveals that can apply (`transactionsDefinition.RevealBindHeight`: the checks of `Verify` without the signatures, read once per reveal) first - at most `blocks.MaxRevealsPerBlock` (100), together declaring at most `common.RevealLaneGasShare` (a tenth of the block gas), each lane-eligible (`transactionsDefinition.RevealLaneEligible`: declaring at most its own `GasUsageEstimate()` - a reveal runs no EVM; the pool's protection uses the same predicate), one per identity, the reveal the pool keeps (`transactionsDefinition.RevealPreferred`; `chooseReveals`, in `FilterUnbuildableTransactions`, which judges the chosen reveals before the other transactions, so a transaction of the same identity that does not fit beside one - a better-paying transfer, a registration at the key limit - is the one held back) - then fill by price, skipping (not stopping at) what does not fit the count or gas budget; reveals outside the lane compete by price. Pool (`transactionsPool/revealProtection.go`, fix plan 02): ONE reveal per identity on every node, the preferred one (`RevealPreferred`, the producer's rule too): the older bind, then the lane-eligible one, the higher gas price, the later transaction height (an owner's re-signed copy), the smaller hash. A reveal that is not preferred is refused (`RevealSuperseded`); a preferred one replaces the pooled one however full the pool (a replacement keeps the count, so neither protection nor the price guard applies), and admission does not count the replaced reveal's spend (`PendingSpendReplacingReveal`). Protection is decided apart: the `common.MaxProtectedReveals` (1000, at most half the pool) oldest-bind LANE-ELIGIBLE reveals (bind, then hash) are not evicted for price - so every protected reveal is one the lane takes, and the protected places drain as blocks include them; a protected reveal displaced by an older bind is demoted to a priced entry, and the best demoted one is promoted when a place frees; an eligible reveal without a place and an ineligible reveal are priced entries, and at an equal price any other entry is evicted first. Residual: a priced reveal is evicted by a flood that outbids it, and a pool full at its price refuses it until a slot frees (the price guard) - the wallets' re-signing up to `MaxGasPrice` (below) bounds both. The relay (`transactionServices.relayCandidates`) sends every pooled reveal, first, then the best-paying entries. The CLI and web wallet (`recoveryplan.Submission`, polled every 5 s) send the signed reveal once the bind has matured and, while the new key is not registered, sign it again (fix plan 02): at double the gas price after every 3 blocks since the current price was first sent (`escalateBlocks`), up to `MaxGasPrice` (`recoverKey -max-gas-price`) and what the identity's balance pays for the declared gas (ACCT; a node that does not answer it keeps the price, and the status says so), never lower; and at its price 30 blocks before it would age out (`resignMargin`), so the new copy - same bind, later height - replaces the old one in every pool before that one leaves. A new body replaces the current one only once the node accepted it; a refused one leaves the accepted body to be sent again. This runs while the CLI stays open (it wipes the wallet when it ends) or the web UI session holds the wallet (logout, idle expiry or another session stops it); `recoverKey prepare` and the web UI Recovery tab say how much to fund the identity with (`recoveryplan.FundingAdvice`: the reveal's fee at its starting price and, at most, at `MaxGasPrice`), since the identity pays the fee. `RBND`, unsigned (in `ConnectionsWithoutVerification`), reads the public bind by its hash (32 bytes, optionally followed by the identity's 20, which a bind not on chain needs) and answers, beside `exists`/`height`/`readyAt`/`expiresAt`, the identity's state as of the next block (KEYS-12): `identity`, `commit` (the commitment in force), `pendingAt` (the block a different pending commitment takes force, 0 when none), `epochCommit`, `epochStart`, `windowEnd` (start + W), `nextEpochAt` (start + W + `RecoveryBindExpiryBlocks`) and `inWindow`. The wallets decide from it (`recoveryplan.ReadBind`, `BindState.Verdict`: send, hold, counts, burned, notInForce; a node that does not echo the identity is "upgrade it"): `recoveryplan.Prepare` refuses to plan while the identity's only commitment is pending (`ErrCommitmentPending`, naming the block) or when a pending one replaces the one in force before the reveal could apply, and otherwise plans one bind payload, naming C_{n+1} as the next commitment (a bind of it outside a window is not stored, so the same payload binds again in a later window). The bind is signed in advance (`recoveryplan.BindLadder`, `SignBindLadder`): copies at gas prices doubling from `keyactions.GasPrice("")` (10) up to `MaxGasPrice` (`recoverKey -max-gas-price`) while the payer's balance pays all the copies' fees together (pool admission counts the pooled ones, pending spend), all stamped at one height - the tip, or, when the epoch of the commitment has closed its window (`hold`), `nextEpochAt` - and `BindLadder.Poll` sends the next copy every 3 blocks until RBND shows the bind (any copy a block includes pays its fee; the plan prints the worst-case total and the last block a bind still counts), never before its stamped height, and stops on a bind that can no longer count. `recoverKey bind` holds such a ladder for as long as needed (up to ~14 days; it says until when to keep it running); the web UI sends only a bind that counts now and answers a `hold` with the `recoverKey bind` command (409). Neither `recoverKey reveal` nor the web UI signs a reveal whose bind is burned or whose commitment is not in force, and `recoveryplan.Submission` (field `Commit`) sends, re-sends and re-signs nothing once RBND shows its bind outside the window. An identity with 32 active keys cannot start a new recovery registration. After every applied block, on every node, `afterBlockPoolCleanup` drops pooled reveals that can never apply or whose identity no longer holds their fee and amount (`PruneDeadReveals`, `RevealCanNeverApply`, R4-KEYS-03; at most 1000 protected and 1000 unprotected, the best-paying, checked); `Verify` checks a reveal's bind before any signature. The same cleanup drops, at most 1000 a block, main-pool entries no later block can include for their age - the producer filter's rule, stamped below the next height and outside `TransactionHeightInWindow` (`PoolsTx.PruneAged`, final review POOL-1/POOL-2) - so a non-producer's pool ages out too. A block ordering or omitting reveals otherwise stays valid; a consensus "oldest bind wins" rule would not help (bind tags are public, so an attacker could pre-bind a copied tag) - the bind epoch instead admits only binds made before S could be public. `recoverKey reveal` (`-gas-price`) and the web UI start reveals at `common.RecoveryRevealGasPrice` (100), and both start a bind at `keyactions.DefaultGasPrice` (10, `keyactions.GasPrice`, G7), declaring the floor `MinGasUsage()` (`GasUsageEstimate` gives recovery-address transactions no EVM headroom). Rollout: recover keys only with `recoverKey` / the web UI from this version or later - a reveal built by an older tool declares EVM headroom, so it is not lane-eligible, and an eligible reveal of the same identity on the same bind replaces it in the pool.
  The reveal registers the key and installs `nextC` immediately. **Address opening** (`Transaction.IsAddressReveal`, OptData length other than 52 bytes: `next(20) ‖ spare(20) ‖ partner(20) ‖ LB(oldScheme) ‖ LB(oldPub) ‖ LB(oldSig)`, stage 2B): an account with NO registered key and no commitments, whose address key is of a scheme the chain RETIRED, is opened by revealing one of the two keys its address is the identity of - oldPub's key id with `partner` must make the address (`common.ProvesIdentity`, either order; checked in `revealBind`, so also by `RevealBindHeight`), the spare must be non-zero (`ParseAddressReveal`) - with that key's signature over `common.AddressOpenMessage` (checked by scheme name through liboqs) and a matured bind keyed by `tag(oldPub)`; it registers a new key and sets both commitments at once. The old scheme must be one the chain retired (`pubkeys.SchemeRetiredAsOf`, record `PS`, P-08) and NOT one in force, live or paused (`addressRevealSchemeRefusal`, final review C1): an address with a key of an in-force scheme opens with an opening registration, which is pause-exempt - a forger of an in-force scheme who squatted a victim's published opening key used to take the account for good through the reveal (never-voidable key, commitments at once). The old key must not be bound to another identity (`BoundElsewhereAsOf`, in `revealBind`). Both rules hold in `Verify` (pool and block check), `RevealBindHeight` (reveal lane, pool protection, `PruneDeadReveals` - the in-force check there reads the tip's schemes) and are state, never charged to a peer. `recoverKey prepare` / the web UI pick this mode by themselves for an address with a key of a retired scheme and sign with that key (`wallet.SignWithAddressKey` prefers it; stage 2C I-2: one retired and one in-force key opens by a reveal, the in-force key named as partner); for an address whose two keys are both in force they tell the user to open it with an opening registration (with the other key if one is bound elsewhere; `recoveryplan.refuseInForceAddressKey`). `keyactions.AccountOpening` refuses an opening by a paused slot's key whose partner is of a retired scheme (the account would hold only a key that cannot sign) and points to the address reveal. Commitments and binds live in `account.Accounts` (snapshotted, in the state root). CLI: `cmd/recoverKey prepare|bind|reveal`.
- A legacy wallet without a phrase or file recovery root meeting a chain-voted signature-scheme change **refuses** to generate a replacement key, on both the load path (`loadWalletFromStruct`) and the live path (`AddNewEncryptionToActiveWallet`), rather than silently replacing its staked identity with a random one. Block processing continues; the node just cannot sign under the new scheme until the operator restores the wallet.
- The CLI generator refuses to overwrite an occupied wallet number in either mode unless the operator types a confirmation naming that wallet number.
- **Wallet files under identity addresses (stage 2B, design section 8):** every creation path makes both keys whatever is paused (`Wallet.GenerateIdentityAccounts`). A wallet file without `identity_keys` (from before stage 2B) moves to the identity of the two keys the load ENDS with - the keys of the chain's schemes it signs with: its stored keys, or where the chain's schemes differ, the keys its phrase or key archive gives for them (`loadWalletFromStruct` -> `migrateToIdentity`, AFTER the scheme-change branches; final review client I1: the identity of stored keys of schemes the chain does not use could never be opened). A stored key the load replaces stays in the key archive (`keepStoredKeyInArchive`). A legacy file that cannot get both keys of the chain's schemes (phrase-less, no archived key) is neither migrated nor written; the error names the ways forward (restore from the phrase with `generateNewWallet` choice 2, or `resetWallet recreate`). A copy of the file is kept next to it as `wallet<n>.json.pre-identity-<UTC time>[-k]` (created exclusively, never overwriting an earlier copy), the file is rewritten only through `StoreJSON`'s atomic write, nothing else changes (secret keys, phrase and archive kept), and `Wallet.AddressMigration()` reports old -> new once (logged; `InitActiveWallet` prints it, so the node and the CLI tools show it; `cmd/genesisTool` on stderr). A failed backup or write fails the load with the file untouched. A file naming identity keys whose `main_address` is not their identity is refused, not repaired. The public half of a wallet file (addresses, public keys, identity keys) is plain JSON beside the encrypted secret keys, so every load checks it before anything is written (CRYPTOIMPL-07/08, `wallet.decryptSecretKey`, `Wallet.checkHeldKeys`): a secret-key plaintext shorter than its scheme's secret key is "wallet file damaged", never a panic; each unlocked key must make its own address and sign under the public key the file shows, and each identity key must be a held key - live or archived - that does (skipped while liboqs is refused); otherwise the load is refused with "the file was edited or damaged - restore it from a backup or its recovery phrase" and the file is untouched (a wallet whose only copy of an identity key is an archived entry that no longer decrypts is refused too). `wallet.InitActiveWallet` takes the password as bytes and zeroes them (G12, LEDGER-10); the replaced start-up wallet and the generator's wallet are wiped (CRYPTOIMPL-09); a password change zeroes the new key it does not keep and frees the reloaded copy's signers, and a new scheme's key the wallet refuses releases its signer ((d)), and a load that fails after it set the password wipes what it unlocked - password, derived key, seed, secret keys and signers (CRYPTOIMPL-10); a password change leaves out an archived key the wallet key does not open (its `pre-replace` copy keeps it). Known limit: the node, the saleBot and the front ends keep the password and secret keys in memory for their whole run - they sign with them and reload after a scheme change - and copies made through Go strings cannot be zeroed. A legacy file with ONE key is refused (`wallet.ErrWalletMissingKey`) - the load path invents no key; `go run ./cmd/resetWallet complete <n> [-dir <walletDir>] [<sigName> <sigName2>]` (`wallet.CompleteIdentityKeys`) derives the missing key from the phrase, or for a phrase-less wallet generates it after a typed confirmation, then migrates. `wallet.IdentityAddressOfWalletFile` gives a file's address without its password (the node's local-wallet RPC keys use it; for a legacy file, the address a load under the schemes it stores gives). `cmd/resetWallet` reset/realign change only the keys a wallet signs with, never `IdentityKeys`/`MainAddress`; recreate is refused for a phrase wallet; every write keeps a `pre-<mode>` copy. Restoring a phrase (CLI generator) derives the keys of the schemes now in force; with a node it looks the identity of each pair of current/default schemes up on chain (PUBA), and when the schemes differ from the defaults it says that the printed address is not the one a wallet created before the change had - the wallet file is the backup of `IdentityKeys`. `cmd/registerPubKey` is a development tool: it refuses to write once the local database holds a block above genesis (its key would have no registration records and count as a height-0 non-voidable key on that node alone), and on a fresh database while `HEIGHT_OF_NETWORK` > 0 unless `-dev` is passed. No write loses a key: `StoreJSON` keeps a `pre-replace` copy of a file holding a public key or a phrase the new content lacks (the guard compares public keys only, not secret keys; an existing file that cannot be read blocks the write, and content that is not a wallet JSON is copied first) (a phrase restore, a new wallet over an occupied number) and writes nothing if the copy fails; `StoreJSONReplacing(label)` always copies (generator's confirmed overwrite `pre-generate`, resetWallet `pre-<mode>`); the first load of a file without `kdf_salt` re-encrypts every archived key that opens under the legacy AES-CTR scheme (`reencryptLegacyArchive`; one that does not open is named, and the move to version 2 in the same load leaves it out - the `pre-v2` copy keeps it); `CompleteIdentityKeys` takes an archived key of the missing slot's scheme rather than generating one.
- **Wallet file version 2 (field binding, `wallet/fileFormat.go`):** a wallet file carries `"version": 2` and every ciphertext in it - `account_1`, `account_2`, each archived key under `accounts`, `encrypted_mnemonic`, `encrypted_recovery_root` - is AES-256-GCM under the wallet key with associated data LB("QWID-wallet-field-v2") ‖ LB(field) ‖ LB(scheme) ‖ key id (20 bytes, `PubKeyToAddress` of the key's public key; zero for the phrase and the root) ‖ `main_address` (20) (`Wallet.fieldAD`). In memory the ciphertexts stay sealed without associated data: `storeJSON` writes a sealed copy (`sealedFile`; a ciphertext the wallet key does not open fails the write, "does not open under the wallet key; nothing was written", the file as it was), and a version 2 load opens every field at its place before anything reads it (`openFile`): one that does not open there - moved to another field, key or wallet file, even one under the same password - refuses the load with "its <field> does not open at its place; the file was edited or damaged - restore it from a backup or its recovery phrase"; none opening is "wrong password". The loader picks its path by the version alone (`loadWalletFromStruct`): above 2 is refused before the password is derived ("which a newer wallet program wrote - upgrade this one"); 2 runs `openFile`; 0, 1 or no field is the earlier format, which moves on this load (only a load with the password moves it): the phrase must derive at least one held key, live or archived, of its scheme (`storedSeed`, `seedDerivesHeldKey`; a derivation that cannot run judges nothing; skipped while liboqs is refused), the root must be 32 bytes, an archived key must open and make its own public key (`carryV1`; a key of a scheme this liboqs does not know is carried if it opens); what fails is left out of the new file and of memory (else the next write could not seal it), reported once by `AddressMigration().Notice()` (`LeftOut`, `V2Backup`, `LeftOutNotice`; a migration with `Old == New` says only that; the website without the server path) and logged once the move is written, and the file is written through `StoreJSONReplacing("pre-v2")`: a copy `wallet<n>.json.pre-v2-<UTC time>[-k]`, created exclusively, never overwritten or deleted; a failed copy or write fails the load with the file untouched. A version 2 file relabelled 1 or 0, or without the field, takes the earlier path and fails there ("Account1 init failed: wrong password") - never both paths. A file without `kdf_salt` and `identity_keys` moves CTR -> identity -> version 2 in one load, each step with its copy. The password-less readers (`IdentityAddressOfWalletFile`, `StoredSchemesOfWallet`, `LocalWalletPublicKeys`) read both versions; every writer writes version 2. `MigrateFileRecovery` (`resetWallet file-recovery`) refuses a file that is not version 2 ("unlock and save this legacy wallet with the current wallet software first") and seals the root it adds at its place. The Qt wallet's phrase view reads the file with `wallet.MnemonicWordsOfFile` (no load, no write) and, like the Qt widgets view, gives the phrase only through `Wallet.BackupMnemonicWords` (REV5-8): it must derive `Account1` under `SigName` as the primary and `Account2` under `SigName2` as the secondary, else the error is `ErrPhraseRestoresEarlierKeys` ("The recovery phrase stored in this wallet restores an earlier key set, not the keys this wallet uses now. Back up the wallet file instead; it is the only backup of the current keys.") and no words are shown; while liboqs is refused nothing is shown and the error says why. The move to version 2 is unchanged: `seedDerivesHeldKey` accepts a phrase that derives only archived keys - a phrase wallet whose live keys `resetWallet recreate` replaced, until it refused phrase wallets (e0cc77de) - and carries it, since it still restores those keys and dropping it would lose them; only the view refuses it. Concurrency: the website's per-account credential lock (`credLock`, held around the login's load) covers the move's write as it covers the identity move's; between processes there is no file lock, only the atomic rename and the exclusive copies. Known limits: (1) a whole file, or one field, rolled back to an older copy of the same wallet (same place, same address) loads; (2) the fields of an earlier-format file are judged at its move by shape and derivation only (the root by its length), and under a liboqs refusal not by derivation either - whatever sat in each place is then sealed as authentic; (3) the public fields (addresses, public keys) are bound only through the key id and address in the associated data, and checked by `checkHeldKeys` as before; (4) a version 2 file with one damaged ciphertext refuses the whole load (the earlier format dropped a damaged phrase and kept a damaged archived key) - restore the `pre-v2` copy or a backup; (5) two loads of one earlier-format file at once in one web UI process can leave a second `pre-v2` copy holding version 2 content. **Rollout:** older binaries cannot open a version 2 file and write nothing to it - the node, saleBot, recoverKey and sendingTransaction stop with `cannot load wallet <n>: Account1 init failed: wrong password`; an older website refuses every login of a moved account with 500 "Your wallet could not be opened. Please try again later or contact support." (the error in its log) and does not start on a moved paying wallet (`Failed to load node wallet: Account1 init failed: wrong password`); the web UI answers 400 "Failed to load wallet: Account1 init failed: wrong password", the Qt wallet shows that error, its phrase view "cannot decrypt the recovery phrase: wrong password"; genesisTool and resetWallet return the error (resetWallet adds its "could not load the wallet under ..." hint); password-less readers of older binaries still read the file. So the node, website, web UI, Qt wallet and command-line tools upgrade together; to go back, restore the `pre-v2` copy - keys made since the move are not in it.

**Known limits of the key rules (stage 2B).** (1) Spare-only era: while the primary is paused the spare is the only live scheme and cannot itself be paused; keys a forger of the spare vouches into victims then are indistinguishable from validators' own new primary keys, and the replacement guard makes both older than a week before the spare can be replaced - voiding cannot undo that era. (2) Mempool squat: between a key's publication (its opening or registration in the mempool) and its registration, a forger of a live scheme can bind that key to an address of its own (open its own address with a victim's just-published opening key, or bind a validator's just-published committed spare); the victim opens with its other key or commits to a new spare (a week), nobody is locked, and a binding older than a week at the pause stays. (3) A phrase restore after a scheme replacement derives the keys of the schemes now in force, hence another address than the wallet had before; the wallet file (`identity_keys`) is the backup of the old identity. (4) Closed by stage 2C: a policy a forger sets before a pause is still pending at the break (a policy matures in a week) and the break voids it (`account.VoidPendingPolicies`); a lock signed by the broken slot within a week before it is returned (`account.VoidLocks`) - see "Known limits of stage 2C" below for what remains. (5) Same-length scheme replacement: the spare-replacement guard (`checkPauseLeavesRegisteredKey`, `operatorHasKeySurvivingSpareBreak`) and the un-pause key quorum (`checkUnpauseKeyQuorum`) recognise "a key of the live scheme" by slot and key length (`pubkeys.HasKeySurvivingBreakAt`), not by scheme name; after a replacement by a scheme of the same key length (Falcon-512 / Falcon-padded-512, Dilithium2 / ML-DSA-44) an operator's old key of the replaced scheme satisfies them while its new, spare-vouched key may be voided; likewise the address reveal's in-force refusal (`addressRevealSchemeRefusal`) compares scheme NAMES, so a key of the in-force scheme presented under the retired name of a same-length scheme escapes it (the bound-elsewhere rule still holds). Closed by stage 3E (consensus from its genesis): a replacement by a scheme whose public-key length equals the replaced scheme's, the other slot's or that of any scheme the chain retired is refused (`blocks.usedKeyLengthRefusal`, see "Block header commitments"), so no key of a same-length scheme can stand in for a key of the live one. **Rollout:** valid from height 0 of a new genesis, no activation height - every address changes (`IdentityAddress`), every genesis config (the seven shipped `genesis/config/*.json` included) must be regenerated (docs/genesis-procedure.md), website accounts keep their wallets and get new addresses at start-up (so does the website's paying wallet, `cmd/website <wallet_num>`: fund it at its NEW address and open it - until then welcome payments are deferred, `handlers.payerMissing`, checked at start-up and before a payment, cached a minute - a node that does not answer leaves it unknown and uncached -, the balance counted with the payment's fee, and a `WARNING:` names the address and what it lacks), and wallets, `recoverKey` and the front ends must be of this version and run against an upgraded node (an older tool builds an opening or reveal the new node refuses). Every node starts from a FRESH chain database: the `PB` (9-byte entries) and `PR` (slot mask) records changed format without a version guard, and a database written before 2B is read as garbage.

**Known limits of stage 2C (operators, policies, locks, sync bodies).** (1) Under v2, once the delegated account total reaches MinStakingForNode, an incumbent who loses operational status or whose own eligible stake falls below MinStakingForNode loses the role for the following block. Otherwise the delayed handover applies: a delegated account whose operator left (stake withdrawn) keeps it for up to `OperatorChangeDelayBlocks` (8640 blocks, ~1 day): an operator without stake produces for it, takes its reward share and signs its proofs until the change takes effect (owner's decision). (2) An operator handing the account over to its own second address chooses, once per handover (at most once a day), whether to reveal the account's outstanding RANDAO commitment in a block before the promotion or to let the promotion clear it unrevealed (`account.ClearRandCommit`): one bit, like withholding a block. (3) The fork gate reads a staking snapshot up to `MinNumberOfBlocksInStake` (36) blocks below the parent through `OperatorAt`; an operator change cancelled or restarted in between is invisible to it - a refusal that is not charged, or an acceptance the full check then rejects. (4) A forger of a scheme can still stake a victim's coins UNLOCKED (an own stake, not voided); the victim unstakes after the pacing period. (5) A genuine third-party lock (a vesting grant) made less than `RecoveryCommitMaturityBlocks` (60480 blocks, ~1 week) before a break of the slot that signed it returns its unreleased part to the grantor; the grantor locks again. (6) Voiding locks at a break walks every staking entry once (`account.VoidLocks`): a rare block does more work. (7) A new escrow or multisig account on a running chain works only a week after its policy transaction (`account.PromoteDuePolicies`); only a genesis policy is in force at once. A transfer pooled while the policy was pending owes the hold fee once it is in force and is dropped (resend it with the hold fee). (8) The main pool is not persisted: at start-up `transactionsPool.SweepOrphanBodies` deletes the bodies of the pending transactions the node held, and `DETS` no longer finds them; senders resend. (9) A node whose staking snapshot cannot judge the producers above its tip syncs through the h+1 fallback alone, at about one block per 15 s per serving peer: a pending fallback request throttles header requests to its peer to one per `headerRequestFetchingInterval` (15 s; `syncService.allowHeaderRequest`, `fallbackRequestPending`). (10) Fallback bodies under source-IP churn: up to 8,400,000 between two sweeps (the bound above); in bytes, charged to the producing delegated account of the header that listed them: at most one maximal block's bodies each (`FallbackPayerBytes`, 35.4 MB at the default schemes), at most 128 accounts' worth (about 4.5 GB of D0), released by the sweep - so a producer that signs many h+1 headers spends only its own budget; the verified run's bodies are charged likewise on a tally of their own (NETWORK-02): at most `RunPayerBytes` (743,505,000 bytes, one sync batch of maximal blocks) per account, about 95 GB over 128 accounts. Closed by stage 3A: handle eviction closes the evicted handle's connections (X-1), and an `sh` batch is checked against our request before a header is decoded (X-2; an unsolicited batch had been ignored since S2-01, but only after decoding).
**Rollout (stage 2C):** valid from height 0 of a new genesis, like 2B. Owner actions are in docs/genesis-procedure.md ("Stage 2C: locks, policies and operators"): every genesis lock must release within `common.MaxLockBlocks` (the shipped configs that lock 1e16 at 1e8 per block are refused and are regenerated); genesis locks belong to the staker and are never voided; a policy is set through a genesis transaction's policy fields and applies to its RECIPIENT - never the genesis operator's own account, so the sale hot account is another address (docs/sale-runbook.md, "Hot account on a new chain"); on a single-validator devnet the old operator's wallet keeps producing until an operator change takes effect.

**Known limits of stage 3A (node safety, no new genesis).** (1) Sending: a peer must read a frame at the rate its deadline needs (`frameMinRate`, about 63 KiB/s for a 12-16 MiB frame); 8 connections reading at that rate (two source IPs, about 0.5 MiB/s in all) still hold a topic's large-frame budget while they read, and every other large frame on that topic is dropped (frames of at most 16 KiB still pass); a reader that stops behind the kernel send buffer looks like a reader while the kernel takes its bytes and is cut at max(10 s, buffered / the frame's rate) - about 10 s for a large frame with stage 3B's 512 KiB cap (default `wmem_max`; about 20 s with a raised one); a link slower than a frame's rate loses that frame (closed after the 10 s grace; it reconnects and asks again; a mobile uplink below about 63 KiB/s loses 12-16 MiB answers); while a large frame to a peer is in flight a second large one to it is dropped (asked again), and a replaced connection drops what was queued for it. Worst case queued per topic: its byte budget plus 64 small frames per connection (70 MiB for 64 + 6 connections; each further whitelisted connection 1 MiB more), about 612 MiB over the four topics, plus the global send channels. (2) Self-nonce (ruling R20's price): a banned source still reaches the handshake on port 17023 (the connection rate limit applies; since stage 3B a foreign key is refused at its hello, before any KEM or signature work, and the topic's pending-handshake slots bound it). A self-nonce link refused because our address is answered by another node is retried by the supervisor every 15 s, so a persisting misroute keeps the production trigger down - and, since stage 3B, the node's own blocks unapplied but through sync (one log line per attempt - the WARNING, or `outbound handshake failed ... EOF` when a 3B node refuses our hello - and the "no self-nonce link" line once a minute) until `NODE_IP_SELF_NONCE=127.0.0.1` is set as the warning says; under a hairpin NAT that rewrites the source address R20's protected link carries nothing - set it there too. (3) Bans: the escalation exemption follows `IsOperatorChosenSource`, so every peer we hold an outbound connection to, gossip-discovered ones included, keeps the flat 60 s; `bannedIP` itself stays bounded by expiry only. Bans are per transport IP: nodes behind one CGNAT address share a ban and its escalation, and one misbehaving neighbour gets them all banned for up to an hour (NETWORK-06). (4) A node whose registry or staking snapshot cannot authenticate a branch's attesters links none of that branch's bonus-dependent headers: it follows through the h+1 fallback (about one block per 15 s per peer) and cannot adopt that branch as a fork until it can judge it - never wrong, sometimes slower. (5) Gossip dropped past the verification budget is not re-sent by relays; it reaches the pool from another source or with its block. Provisional sync bodies: a BadTransactionDB copy that verifies is not used for a provisional hash (the block waits for the re-request); RPC `DETS` can show the local wallet a provisional body; a `bx` body's proof of possession is judged under this node's schemes, so after a same-length scheme replacement it has not yet applied it can misjudge and charge an honest relay - possible again since protocol 3G-1, which allows a replacement by a scheme of the same key length (once per `bx` frame, ruling R7). (6) The production hold sees progress when it is asked (about once a second), not when a block applies (bounded by its 2-minute cap); a header-request record is accepted for 7.5 min, so a stale answer is taken within that time (since stage 3B it ends the catch-up grace only when it matches a request made since the grace opened, ruling R16). (7) A registry read fault at an entry point no guard covers would crash the node (fail-stop by design, never a verdict), and one that persists through the reset to the parent stops it (R12); start-up then undoes the registry above the height it continues from. (8) RPC `PUBA` on a registry read fault: the web UI's key-info view (`/api/pubkey-info`, `handlers.GetPubKeyInfo`) reports an unavailable key registry and clears the displayed key status (stage 3C); every path that builds a transaction goes through `wallet.ParsePUBA`. (9) Large frames: a frame that makes no progress for 10 s (`writeStallTimeout`; below 16 KiB/s after the 10 s grace) cuts the connection - e.g. a mobile outage during a 12 MB answer: one reconnect and a re-request, nobody charged. (10) Rolling upgrade: a node of an older version stored and serves bodies this version judges bad by themselves (a 1-byte signature, a bad proof of possession, and since NETWORK-02 declared gas outside [`MinGasUsage()`, `MaxGasUsage`]); an attacker can put such a body in its D0, and it is then charged once per `bx` frame that serves it (ruling R7) - this ends when every node runs this version. (11) A registered key that operates nothing is refused uncharged when it declares another state root (ruling R15: our state may have diverged); each such live block costs one header-signature check, the operator and staking reads and at most one root computation per source per second (`refusalCooldown`) - never `CheckBaseBlock` (R3-CONSENSUS-04, R4-CONSENSUS-04). (12) Inbound slots: 16 source IPs (4 inbound connections each) fill a topic's 64 inbound slots with idle links, which are never closed (an accepted link is a peer's send leg); outbound dials (6) and `WHITELIST_IP` still connect (NETWORK-05's slot half). **Rollout (stage 3A):** no new genesis, no consensus rule and no wire or handshake change - a block valid before is valid after on a node whose reads succeed, and the reverse; nodes upgrade one at a time, in any order (stage 3B, below, changes the handshake: a flag day). New operator-visible behaviour: the `StateResetFatal` stop (step (f) above), the start-up stop on a key registry it cannot clean (`errRegistryRollback`: check the disk and start again; if it repeats, delete the blockchain database, never the wallets, and resync), bans that grow with repetition (not the connection-rate ban), and the self-nonce supervisor's re-dials. Design and rulings: `docs/superpowers/specs/2026-12-07-stage3a-node-safety-design.md`.

**Known limits of stage 3B (P2P wire, no new genesis).** (1) Flag day: a 3B node and a node of an earlier version cannot connect in either direction (nobody is banned; each side logs the refusal, see "Handshake v2"); a network where only some nodes upgraded splits along versions. (2) A corrupt record ends the outbound lifecycle and the re-dial goes through `cmd/mining`'s 10 s reconnect cooldown, which drops a reconnect notification arriving inside it (as for any closed link): the link stays down until peer discovery adds the peer again or the peer dials us. (3) Send buffer: the capped socket loses send autotuning, so the rate to a peer is bounded by about the payload half of the buffer per round trip - a sync from a peer 150-200 ms away runs near 1-2 MB/s with the default `net.core.wmem_max` (212,992); raise it to at least 524,288 (`sysctl -w net.core.wmem_max=524288`, kept in `/etc/sysctl.d/`) for the full ~1 MiB buffer and about twice the rate (a larger value adds nothing). An honest peer that stops reading for more than 10 s in the middle of a large frame is cut (it reconnects and asks again; nobody is charged). (4) The owner of a handle is captured when `OnMessage` runs, not when the frame arrived: a message of node A still queued when A's handle is evicted and handed to B is handled (dropped, charged) as B's. (5) Rate tables (ruling R17): with more than 4,096 sources inside their windows at once, evicting the oldest live window forgets an under-limit count, so such a source can exceed its per-window limit once per eviction (a source over the connection limit is banned in `bannedIP`, one over the message limit charged in the violation ledger, both independent of the tables); a source already over the message limit whose entry is evicted starts a new count and can be charged a second time within one window (for its own messages); an evicted reconnect-cooldown key can re-dial early. (6) Pending handshakes: about 6 addresses (4 each) can hold a topic's 24 unreserved slots, 10 s at a time, each well-formed hello costing one KEM encapsulation and one signature; other topics and privileged sources are unaffected. Local processes dialling the loopback address share its 4 pending handshakes. (7) A signed RPC request made before a node restart and delivered after it is refused once (`request was signed before this node started - send it again`); a clock stepped back after the start refuses signed requests until it passes the start second again. (8) Repeated bad supplier: a `bx` frame under a handle already released has no known transport IP and counts as an unknown source (the zero address, `transactionServices.bxSourceIP`: never listed, never refused - so such a source is not remembered either); five or more sources can cycle the 4-entry list. (9) `PJ` pruning on a database from before 3B starts at height 0 (no `PJ`+`CUT`) and catches up 64 heights per persist point (about 15,600 persist points, ~43 h live, on a chain of 10^6 blocks); a rewind leaves `PJ`+`TOP` above the tip until the next start lowers it. (10) Still open from stage 3A: the ban-escalation exemption of gossip-discovered dials (3A limit (3)), a banned source reaching the handshake on 17023 (R20, 3A limit (2)), exported test hooks in production files, the web UI PUBA display issue (closed in 3C). (11) Handshake frame size: msg2 carries the node's PRIMARY public key and its signature (Account1, slot byte first) beside the 32-byte nonce, the KEM ciphertext (1,088 bytes for ML-KEM-768 / Kyber768) and three 4-byte length prefixes inside one `maxHandshakeFrame` (16,384 bytes), and a frame declaring more is charged (`ErrHandshakeFrameTooLarge`, one `BanIP`): public key + signature must stay within 16,384 - 1,133 = 15,251 bytes, and msg1 a key within 15,131. A primary beyond that would make every honest pair refuse and ban each other; it was an operating rule and is consensus since stage 3E (`common.MaxPrimaryPubKeyHandshakeBytes`, `MaxPrimarySchemeHandshakeBytes`, refused at a vote and at genesis, `blocks.PrimaryHandshakeBoundRefusal`; see "Block header commitments"). (12) An on-path attacker corrupting records forces re-dials (`<-BAD->`, one per topic per 10 s cooldown); each goes through `AllowConnectionFromIP`, which shares the `connRate` window (20 a minute per IP) with that peer's own inbound dials, so it can push the honest peer into the flat 60 s connection-rate ban (no escalation; an on-path attacker is a non-goal). **Rollout (stage 3B):** no new genesis, no consensus rule and no database format change - a database written before 3B starts, and its first start sweeps the whole key-registry journal once and writes `PJ`+`TOP`. Every node of a network upgrades together (flag day). Only the node binary (`cmd/mining`) speaks P2P: wallets, the web UI, the website, the explorer and the saleBot talk to their node over RPC and are unaffected. Before a network is upgraded, run two upgraded binaries against each other - ports and HOME are fixed, so on two hosts, in two network namespaces or in the Docker 3-node harness with `ALLOW_PRIVATE_PEERS=true`, each with its own HOME. Design and rulings: `docs/superpowers/specs/2026-12-07-stage3b-p2p-wire-design.md` (its "As built" notes carry rulings R15-R18).

**Known limits of stage 3E (consensus rules bundle, new genesis).** (1) Block times stay geometric: the controller steers the MEAN only (10.00 s simulated) - p90 ~23 s, p99 ~48 s; after a large stake loss it settles in minutes (the design's simulation model: 31 of 32 validators leaving, ~16 blocks, ~16 min), and after a run of slow blocks many returning validators race at equal heights for up to ~1.5 min (same model) (resolved by `BetterAtEqualHeight`, no halt). (2) The first attesters of a chain share the whole attestation share S until others stake (35.8x their stake a day for a lone 1,000-QWD attester on the testnet, owner's choice); attester stake withheld from other producers buys at most (1 + W/E_all)^0.415 odds for its owner's blocks, at the cost of its pay in theirs. (3) A producer chooses its timestamp among its winning seconds within the bounds (FORKCHOICE-04 unchanged: no grinding remains, and "first winning second" is ambiguous while the bonus exists). (4) A primary pause within a week after a spare replacement still voids the new spare keys the primary vouched for (mask 1; recon 8); identities without a matured recovery commitment have no exit for those keys (stage 3C's wallet commitments remove most of it). (5) A node whose staking snapshot AT a header's parent is missing judges that header without bonus and follows through the h+1 fallback (about one block per 15 s per serving peer; 3A limit (4) as before), and the fork gate refuses (uncharged) such a competing block until a snapshot at its parent exists; a deeper fork's lowest 4 headers above its first block are judged only when the fork request's answer joins the evidence, and a fork deep enough to need two or more deeper steps (more than about one bucket, 20 blocks) with deferred headers may be under-counted (the safe direction: never a rewind on unjudged difficulty). (6) The protocol constants catch the listed exported package-level values, the params gas schedule and the EVM fork set mechanically; a changed wire layout or inline rule literal (`ProtocolVersion`) and anything under `core/evm` - step costs `GasQuickStep`..`GasExtStep`, the opcode table, the precompile sets, interpreter and precompile behaviour - and the jump-table choice in `blocks/evaluate.go` (`EVMRules`, the coverage test's `whyEVMRules` exclusions) reach no digest line: both strings are bumped by hand; a change of those EVM sources fails `TestEVMSourcesPinned` until someone decides (R15), a wire-layout change nothing. (7) Gas: `MaxGasUsagePerBlock` (150M) is measured only on one fast machine with warm caches (the benchmark above); state growth stays priced by gas alone (EVM-09 rest, a new slot ~250 B on every node for 22,100 gas). (8) Dilithium -> ML-DSA at one level (and any colliding family) is impossible on a chain that ever ran the other; move to another level or family. (9) The admissible roster contains the 21 schemes with known answers. OV variants cannot be installed by a vote; `kat.json` comes from a `0.13.0-dev` build whose signature sources equal the 0.13.0 tag - CI on the release decides, a mismatch there is a finding, not a fixture fix. (10) Known-answer residuals (R12, R16): the node checks the known answers of the schemes in force and, since the final fix wave, of every scheme the chain retired (an address reveal verifies under a retired scheme by name, the fork gate under the schemes of our block index-1) - at start-up (as of the tip; a registry read fault there stops start-up as `errRegistryRollback` does; the line `liboqs known answers of [...] checked` names them), at every scheme-replacing block and at a rewind target; a failure stops the node as for a scheme in force, a scheme without a vector warns once. In a sync batch block k+1 is prechecked under block k's newly installed scheme before k is applied and that scheme checked - a wrong liboqs can misjudge k+1 and charge its peer once before the node stops at k (after k's TT/IX commit batch, before block k and its persist point are stored; the next start continues from the last persist point, undoes the registry above it and stops again on the same library). The P2P handshake's fallback (`tcpip.verifyPeer`) verifies under any enabled scheme of the presented key's length, which this node may never have checked: on a wrong liboqs, one `BanIP` of an honest peer. (11) Website on a known-answer refusal AT START: only open routes work until liboqs is fixed and the site restarted; an email confirmation still marks the address confirmed and defers the payment. A refusal entered at runtime (a scheme installed later) refuses login, registration and `ChangePassword` alike (closed in the final fix wave). (12) Front ends do not refuse an oversized deployment locally (`wallet.SendRefusal`); the node refuses it at `TRAN`. (12a) Producer-view race (a class older than 3E): the producer's staking view is taken outside `common.BlockMutex`, so a competing block's application resetting the state between the view and the lock can leave it stale - one invalid own block, refused by every validator, nothing worse. (12b) Not exercised end to end (unit tests only): the kept-suffix re-application, forks deeper than 13 blocks, and fork adoption with q > 0 (the end-to-end run healed two partitions of 8 and 13 blocks). (13) Inherited unchanged: FORKCHOICE-02 (no finality, no equivocation penalty) and FORKCHOICE-03 (one ticket per delegated account and second: more accounts, more tickets), stage 2B (1)(2), 2C (2)-(5), 2D's limits, the 3A/3B limits not closed here; native state stays O(accounts) per root until stage 3F. On a chain started before 3E (the live testnet until its next genesis) none of these rules hold: there, keep each validator's stake above the node minimum by more than any lock an outsider could place and unstake (section 0's halt). **Rollout (stage 3E):** valid from height 0 of the NEXT genesis, no activation height, no transition code, no migration; every node of the network upgrades together (a node of another build derives another ChainTag and is refused at the handshake). Stage 3F (the native state rebuild: per-key store, incremental tree and undo journal for accounts, staking and DEX) is planned for the SAME genesis. A pre-3E config (`difficulty` 10, `difficulty_multiplier`, `difficulty_change`, `max_transactions_per_block`, `max_transaction_in_pool`, `attestation_bonus_denominator`) does NOT load on this version - `DecodeConfig` refuses the first removed key it finds - until the owner regenerates and signs a new one (docs/genesis-procedure.md, "Stage 3E"; the shipped `genesis/config/genesis.json` is of the 3E shape and signed for this build): the five keys removed, `difficulty` within 500..12,800 (820 for one validator at launch, ~1,280 for 4, ~2,000 for 32), `block_time_interval` 10, `attestation_slots` 254, `attestation_producer_per_mille` 900, `min_staking_for_attester` 100000000000, a new `date`, signed once; `genesis/testdata/genesis-3e.json` is the unsigned fixture of that shape the tests and CI's provisioning step use, and `genesis.TestShippedGenesisIs3E` skips while the shipped file - the owner's SIGNED config of the same shape, signed again for each protocol version and each new genesis - is signed under an earlier protocol digest, and runs in full once the owner's file is signed with this build. Every operator builds on liboqs 0.13.0 (the release tag) and compares `genesisTool tag` - `chain tag:` and `protocol digest:` - with the same release binary; every node starts from a FRESH database (blocks, state, EVM store, the registry `PR/PB/PS/PJ` and the new `PC`, pools); wallet files, identity addresses and website accounts survive (every non-genesis address opens itself again; the website's paying wallet is funded and opened again at its unchanged address); the saleBot starts on a NEW `-store` file (its old store pins the old ChainTag and is refused: `store <file> belongs to the QWID network with chain tag X, but the node answers Y: refusing to deliver on another network`; archive it, never edit it). Design and rulings: `docs/superpowers/specs/2026-12-07-stage3e-consensus-rules-design.md`; the per-task reports and the rulings ledger (`progress.md`) in `.superpowers/sdd/2026-12-07-stage3e-consensus-rules/`.

**Known limits of fix plan 01 (pool and producer, node-local, no new genesis).** (1) One own operation per staking position and one withdrawal per reward account is pooled: a sender sends the next one after the first is included or leaves the pool - an entry that never lands leaves every node's pool once no block can include it for its age (`MaxTransactionAgeBlocks`, 8,640 blocks, ~1 day; final review POOL-2). (2) A pooled staking operation that becomes invalid on the tip (a balance that fell, an operation of its position that landed through another node) is evicted, not held: the sender sends it again. (3) The producer re-selects after its own check names transactions only while an attempt and an empty one still fit before its first candidate's second leaves the 5 s lookback; then it sends one block without transactions. (4) The pool can still be filled with valid zero-spend operations, one per position, each position holding at least `MinOwnStake(operational)`: on the shipped genesis an operational position needs `min_staking_for_attester` = 10 QWD, so holding all 50,000 places takes 5x10^5 QWD staked over about 196 identities (255 positions each), and refilling the 5,000 a block includes - each paced for 36 blocks - 36 x 5,000 positions, 1.8x10^6 QWD; every inclusion pays its fee. It is priced spam, like transfers (R2-NETWORK-08, documented limit). (5) Third-party locks have no per-position pool key (R4-STATE-01, lock-cap review L-1): every grantor's lock into a position that still has a foreign slot passes admission, and once the position is full the producer filter holds the rest back without evicting them, so they stay pooled - each reserving its sender's pending spend - until they age out (`MaxTransactionAgeBlocks`, ~1 day) or their senders cancel them (RPC `CNCL`); no block is affected.

**Known limits of the network budgets (LEDGER-08/NP-H9, R2-NETWORK-05, NETWORK-02; node-local, no new genesis).** (1) Gossip verification: unconfigured sources share 20,000 verifications per 10 s with no fair share - two source IPs spending their 10,000 each early in a window keep every other unconfigured source's NEW transactions out of our pool (and unrelayed by us) for the rest of it; they still arrive through a configured peer, from another source in a later window, or with their block (`st`/`bt`). A spend is taken just before `Verify`, after the free checks (full-pool guard, height window, de-duplication), so it costs the attacker only distinct transactions and bandwidth: a transaction of an unknown key spends one and is not charged; only an intrinsic failure charges its source, once per frame. A configured source draws on the shared part like any other and keeps the last 10,000 for itself (a floor, not a separate pool). Honest demand is one block's new transactions (5,000) per 10 s; duplicates cost nothing. (2) `st`/`bt` allowance: per source IP - N addresses get N allowances (their sum is bounded only by our upload and each topic's send budget); evicting a live window from the full 4,096-entry table forgets its count; nodes behind one NAT address share one allowance; the fixed window lets up to twice the allowance through across its edge, plus one answer; a requester past it gets silence, so its missing-tx logic escalates after 3 tries and recycles the link after 2 (about a minute); requests naming hashes we do not hold cost lookups but no allowance (bounded by the sync class's message rate and `MaxTransactionsPerBlock` hashes a request). (3) Run bodies: any three eligible producers' runs from our tip fill the shared bytes and marks, and any producer's runs the 105,000-hash shared expectation set (as before); then a non-configured server's batch gets no run room while those runs are served - their bodies are swept 10-30 min after their store and asked for again while their headers are served - and its header right above our tip goes to the server's fallback slot (`runHeadToSlot`), so a node with no configured peer advances at the fallback's pace, about one block per 15 s per serving peer (the slot throttles header requests to its peer, 2C limit (9)), not by batches. A false trigger - the expectation set full of another branch's hashes, or three batches' bodies stored and not yet applied - slows an honest sync the same way while it lasts. The re-route covers a producer's own room as well: when that account cannot take one more maximal block of run bytes, or has no free provisional mark, the header above our tip goes to the server's fallback slot, and a header above that one is not asked for until inclusion or the sweep releases the charge. The tip header stays on the run when the slot refuses it, or when the producer's fallback allowance cannot take one maximal block and the server's slot does not already stand on that header, so it is still asked for; a slot standing on it keeps it after a partial delivery, the delivered bodies' charges counted there. A fallback header, the one above our tip when it is outside the verified run, is still asked for while its fallback allowance is short, and the answer is stored once that charge is released. The floor holds one batch at a time: a configured peer's batch that is never applied (a fork it serves) holds it until its bodies are swept. A peer reaching us from our own public address (behind the same NAT) counts as configured (`IsSelfIP`). Worst case of sync bodies on disk: 2,974,020,000 bytes of run bodies, plus at most 280,140,000 of verified copies forced past the bound (420,000 provisional marks x (1 + 666)), plus the unchanged 4,531,840,000 of fallback bodies (128 x 35,405,000). (4) What a node without a configured peer sees: under (1) its pool may miss new transactions for a window at a time (`gossip verification budget: ... dropped unverified`); under (2) nothing as a requester - the allowance bounds what it serves; under (3) sync slows to about one block per 15 s per serving peer (`no run room for its N missing transaction(s) - fetching them through the fallback slot`) while the attacking runs are served. Remedy for all three: a CLI peer argument or `WHITELIST_IP` naming an honest node.

Genesis config: `~/.qwid/genesis/config/genesis.json`. The repository ships one config, `genesis/config/genesis.json`: the owner's SIGNED config of the MAINNET (chain_id 1, `date` 1798145481, signed 2026-12-24 under protocol 3G-3, chain tag `67b2bae4ecf71ee43360c152cab5456e391f746604e003fb601cb47b1d2dd2a5`; never edit it, any change is another network; the chain_id 1 config signed 2026-12-20, chain tag `b6e83bcb...`, was a rehearsal network's - never start the mainnet from it), of the same shape as `genesis/testdata/genesis-3e.json`, signed again for each protocol version and each new genesis (docs/genesis-procedure.md); the pre-stage-2B example configs were removed. Stage 2C adds lock schedules and genesis policies to what load refuses (`genesis.validateGenesisLocks`, `genesis.validateGenesisPolicies`). Stage 3E adds the difficulty bounds (`difficulty` in 500..12,800, `block_time_interval` in 1..3600, `genesis.validateDifficultyParams`), the attestation parameters (`attestation_slots` 1..255 or absent, `attestation_producer_per_mille` 1..1000, `min_staking_for_attester` > 0, `validateAttestationParams`), the fixed-length and handshake-bound rules for the default schemes (`genesisSchemesRefusal`) and the five removed keys (`DecodeConfig`). Node-local, no tag change: the node's start and `genesisTool sign` (`applyGenesisParams`, before any parameter is set) and the offline tools (`internal/chainparams`) refuse `max_total_supply` outside 1..2^58-1 - the reward accumulator's bound - and `init_supply` outside 0..`max_total_supply` (`common.MaxTotalSupplyRefusal`, R2-SWEEP-01); the node's start and `genesisTool sign` also refuse a missing (it reads as 0), 0 or negative `chain_id`, `max_gas_usage`, `max_gas_price`, `max_peers_connected`, `number_of_hashes_in_bucket`, `number_of_blocks_in_bucket`, `min_staking_for_node`, `min_staking_user`, `voting_height_distance`, `max_transaction_delay` or `max_transaction_in_multi_sig_pool`, naming the key (`validateRequiredParams`, DOCS-02); `genesisTool tag` (`ChainTagFromFile`) only decodes. The shipped file is a signed config of the 3E shape (`difficulty` 500, `attestation_slots` 254, `"consensus_rules": "v2"`, no removed key), signed under protocol 3G-3: its signatures verify under this build's ChainTag and `TestShippedGenesisIs3E` runs in full.

## Network Constants

- Chain ID: 1 on the mainnet (genesis `chain_id`, the shipped config); 23 is the default before a genesis is loaded (`common.chainID`) and of a website without `CHAIN_ID`
- Block interval: 10 seconds (genesis `block_time_interval`, the difficulty controller's target T, an integer in 1..3600)
- Difficulty: genesis start value and every block's in [500, 12,800] (`MinDifficulty`, `MaxDifficulty`); controller window 4 blocks, gain 4, step at most +-120 (`DifficultyWindow`, `DifficultyGain`, `DifficultyMaxStep`); mainnet start 500
- Max transactions per block: 5000 (compiled `common.MaxTransactionsPerBlock`, not a genesis field since stage 3E)
- Max transaction pool: 50,000 (compiled `common.MaxTransactionInPool`, likewise)
- Max gas per transaction / EVM call: 13,700,000 (`common.MaxGasUsage`); per block: `common.MaxGasUsagePerBlock` = 150,000,000 (its own compiled constant since stage 3E)
- Max initcode of a deployment / CREATE / CREATE2: 49,152 bytes (`params.MaxInitCodeSize`), 2 gas per 32-byte word (`params.InitCodeWordGas`)
- Consensus rules (mainnet genesis): `consensus_rules` "v2" (protocol digest `34b96b3e...`; a legacy config's is `df5dd74b...`; protocol 3G-3, "Protocol 3G-3" below)
- Attestations (mainnet genesis): `attestation_slots` 254, `attestation_producer_per_mille` 900, `min_staking_for_attester` 100,000,000,000 (1,000 QWD); bonus resolution 1000 (`AttestationBonusResolution`)
- Spare-replacement spacing: 60,480 blocks (~1 week) after any scheme change (`SchemeChangeSpacingBlocks`)
- Primary scheme handshake bounds: public key <= 15,095 bytes, public key + signature <= 15,215 bytes (protocol 3G-1)
- Max peers: 12 on the mainnet (genesis `max_peers_connected`)
- Decimals: 8
- Minimum staking for node: 100,000,000,000,000 (1,000,000 QWD with 8 decimals)
- Minimum staking for user: 100,000,000,000 (1,000 QWD with 8 decimals)
- Oracles update interval: every 6 blocks (~1 minute)
- Scheme votes: every block counts the votes in the validator nonces it embeds, against the parent's eligible stake (`blocks/encryptionVote.go`; a third pauses the live primary, two thirds for any other change); `voting_height_distance` (60 blocks, ~10 minutes, `common.VotingHeightDistance`) only bounds how long a node keeps a received vote live in its local vote memory (`voting/`), which consensus does not read
- Max transaction delay (escrow): 60,480 blocks (~1 week)
- Operator change delay: 8,640 blocks (~1 day, `OperatorChangeDelayBlocks`)
- Policy and recovery-commitment maturity: 60,480 blocks (~1 week, `RecoveryCommitMaturityBlocks`)
- Longest stake lock: 15,768,000 blocks (~5 years, `MaxLockBlocks`); no permanent locks

## Commit Convention

Use task identifiers in commits (e.g., `OB-55 description`).

## Native staking, rewards and DEX in 3F-2

Own stake changes remember their last height, including after an exit. `ExpirePacing` clears due entries. Genesis deposits have immediate maturity. The accumulator distributes at scale 2^64. Settlement rounds down to base units and returns fractional units to the delegated remainder. The operator receives the agreed cut. With stakes of 3 and 4, a reward of 100, a 20% operator cut and seven blocks, the two stakers and the operator receive 240, 320 and 140 base units (previously 238, 315 and 147). An attestation pays into the named delegated account by eligible matured stake. If that account has no stake at payment, its allocation goes to the producer. Fees pay nobody.

DEX operation 2 deposits liquidity. The first mint reserves `DexMinimumLiquidity` (1,000 shares) permanently. Later deposits take the in-ratio amounts. Operation 5 burns shares for proportional coin and token reserves. Operation 6 is retired. Verify refuses malformed shapes, while a well-formed order failing current pool conditions incurs its fee and skips execution. Trades price the recorded reserves. Donations do not change the quote.

`ACCT` and address `DETS` return address, length-prefixed normalized account and sent/received counters. `STAK` returns the id, accrued rewards, locked amount and length-prefixed entry. `ACCS` returns a count and those positions in id order. `ADEX` returns seven i64 values for pool coin, pool tokens, total shares, provider shares, provider coin, provider tokens and spot price. `SHIS` pages staking events backwards by sequence and `STKR` pages stakers forwards by address. Package `account` owns the shared reply decoders. `VALS` keeps its previous JSON fields. `STAT` exposes integer `balances`, `staked` and `rewards` in base units. RPC `TIPS` (no wallet, in `ConnectionsWithoutVerification`) answers `TS` ‖ the node's rewind sequence (8 bytes little-endian, odd while a rewind runs; read first) ‖ its height (8 bytes little-endian), and nothing else - two atomic reads, no block or supply read (`common.TipReply`, `ParseTipReply`). Callers that pair a height with a transaction status (the website's welcome and opening checks, every saleBot read of the tip) read `TIPS` before the status and again after it; a changed or odd sequence, or a height that fell, is indeterminate. A node without `TIPS` (older) answers `Invalid operation` or `Invalid signature ...`, which `ParseTipReply` refuses: beside it the website keeps every welcome claim and opening record, and the saleBot stamps, settles, voids, halts and confirms nothing (`saleBot: pass incomplete ... upgrade the node` every poll). The node, the website and the sale bot ship together. `NativeViewRetentionBlocks` is 185.

## Known limits of stage 3F

1. Cost per changed record is log2(all native leaves): ~20 hashes and node reads at 10^6 accounts, ~23
   at 10^7. Path grinding is bounded as in stage 2D.
2. State GROWTH is still priced by the fee alone: an account is about 250 bytes of permanent disk on
   every node (value, leaf and its share of inner nodes) for ~0.0003 QWD, 250 MB per 10^6 accounts. What
   changed is that it no longer slows every block. Rent is a non-goal.
3. Block application reads accounts from RocksDB on a cache miss (formerly a map lookup): a block of 5,000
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
7. Rewards: amounts follow the accumulator rounding bounds in section 5.2 of the design (base units); the operator no longer gets
   the per-block rounding remainder; `rem`/`unsettled` of an account whose stake fell to 0 wait for the
   next stake and reward (if none ever comes they stay unclaimed, inside the supply); accrued rewards
   are visible only through `Withdrawable`, not as a stored field; nobody can list "the reward of block
   h for staker s" any more - neither the node nor the explorer.
8. A staker who stakes in block h shares block h's reward, as before (stake after the block's
   transactions); the accumulator does not change it.
9. DEX: 1,000 share units of each pool are locked for good; a first deposit needs isqrt(c x k) > 1000;
   only the in-ratio part of a later deposit is taken; a burn pays the pool's ratio at execution (its
   value at the pool price is unchanged by a sandwich, its composition is not; there is no minimum-out
   field); withdrawal by coin amount is gone; per-provider trade history never existed and does not now.
10. A block failing inside a sync batch resets to the batch's start, as before; there is no per-block
    checkpoint in the overlay.
11. Historical views cover 185 blocks; `checkSupply` re-checks only heights with an `NW` record; older
    history rests on the validation every node did when it applied the block.
12. Readers outside application see a block's writes one record at a time and lose them at a discard,
    as before. RPC views still wait for `StateMutex` during an EVM root or persist (2D).
13. The undo window grows by up to ~4 GB under a sustained account-creation attack, on top of 2D's
    ~13 GB for the EVM workload. A touch of a staking position at the lock cap journals 457 B (`TestJournalPerTouchAtLockCap`, 2,944 B at the former 64), about 9.9 GB raw per retention window at 5,000 touches a block; a rewind costs the hashes of what it undoes; no rewind below F (manual resync).
14. The pools, the key registry and the history indexes are outside the root and the atomic batch.
    `checkState` does not read the escrow or multisig pools, or the pending-pool journal. A failed write of one stops the block
    (a local fault) and a failed reload of either pool stops start-up; resync repairs it. A journal entry above a rewind target that does not decode exactly, names no known pool change, cannot be restored, or whose key is the wrong length, stops the rewind or start-up with a message naming the key and is left in place; a clean `checkState` does not clear that stop, so delete the blockchain database (not the wallets) and resync, or restore a sound backup. A damaged
    key-registry or history index can still make that node compute a wrong root and stop following;
    `checkState` finds that; resync repairs it.
15. `checkState` is O(state): at 10^6 accounts about 2x10^6 hashes for the reference root plus the node
    walk and the journal replay - tens of seconds to minutes, node stopped; its archive pass (`checkArchive`)
    adds O(chain + registry). Once, at the first start of this version, `PJ/D1` reads every stored block's
    transactions for each key without a registration record at or below the start height that genesis.json
    does not register (O(chain) per such key).
18. The state commit marker names its block (HOSTSUPPLY-08, node-local, no consensus or wire change). A
    crash cannot make a marker name another block (every writer stores the block before its persist
    point, and a rewind's state commit precedes the removal of blocks; a kill at every batch of a fork
    rewind and of a kept-suffix restore restarts at a consistent tip). It guards against a block index
    changed apart from the state - a hand repair, a block store copied from another database - which
    start-up used to accept and checkState used to report as sound. Not
    detected: a block index changed at a height without a marker (above the last persist point, inside
    a sync batch or a kept bucket), and blocks, block index, markers and state copied together
    consistently. A database written before it is refused (32-byte markers): start from a fresh one.
16. Staking and transaction history are node-local: a node shows the history it applied; a node synced
    from genesis has all of it, a restored database has what its index holds.
17. Task 28 measured five sets of 50 transfers. At 1,000 and 1,000,000 accounts respectively the mean hashes were 584.4 and 1,561.8, the mean node reads about 484 and 1,461, and median root times 0.506 and 1.641 ms. Every hash corresponded to a changed node in an independent path count. Peak RSS for the heavy run was 1,230,636 KiB. A reward with 100,000 stakers touched one delegated record and one entry. A trade with 10,000 providers touched three records and zero provider shares. A break voiding 1,000 locks wrote 1,000 entries and three delegated records. Startup used 257 native reads at both tested sizes and the three-id view occupied 227 bytes at both sizes. Other scale estimates above remain modelled.
19. Abandoned multisig groups — a stored owner's transfer that nobody approves or cancels — hold their
    pool slots indefinitely. The hold fee is about 1 QWD per slot, so about 50,000 QWD fills the
    50,000-entry pool, after which no new multisig transfer or approval can be included network-wide.
    The escrow pool can be kept full the same way for about 0.83 QWD of hold fee per block. There is
    no per-block expiry (owner's decision, 2026-12-12). Lifting it needs a new genesis.

## Known limits of the bind epoch (KEYS-12)

The epoch narrows the copier's race; it does not close it. Not covered:

1. Renewable delay (review F7 a): the tag is public once a bind carrying it was in a mempool, so
   anyone who saw it can start the next epoch with one junk bind, at a block of its choosing, once the
   previous one ran its course (W + `RecoveryBindExpiryBlocks` blocks); the owner then needs a bind
   included within that epoch's first 231 blocks (~38 min), or waits for its end (~14 days) and races
   the next junk bind. No lockout: a replay of the owner's payload in an epoch's tail is not stored, so
   the owner's bind in a later window always counts. The first epoch is no different: whoever copies
   the tag from the owner's pooled bind can start it at once. The wallets shorten the race (not the
   consensus rule): they re-price the bind until it is on chain, within a total spend per run the user
   sets first (`recoverKey bind -max-bind-spend`, the web UI's confirmed limit; every copy a block
   includes pays its fee, copies of an earlier run still pooled too - only a pool rule keeping one bind
   per key would close that), and `recoverKey bind` keeps a signed bind ready for the epoch boundary -
   only while it runs, its node is online and the payer's signing scheme and balance stay as they were
   when the copies were signed (else run it again); a copier's bind at the boundary then shares the
   window with it. The web UI cannot hold a bind that long.
2. The fork bound is per rewind (`forkTooDeep` judges the ancestor against the height at that rewind):
   a node that rewinds again from a lowered height, lags behind the tip where S became public, or
   rewinds at start-up can adopt a branch forked deeper, on which a copier's bind may lie in the window.
3. Minority branch (review F7 c): if the owner's node reveals S on a minority branch while the majority
   branch holds no bind of the owner (pools differ), a copier's bind carrying the tag starts the epoch on
   the majority branch; the owner's later bind falls in the same window, and ordering is back to the
   reveal priority policy.
4. Publish without apply (review F7 c): a reveal that becomes public but cannot apply - the identity's
   key limit, a forger of a live scheme binding the new key to another identity first (stage 2B limit
   (2)) - leaves the owner to bind again outside that window and race at the next epoch, as before.
5. An owner who binds again after revealing (W2) waits for the epoch's end and then races, as before.
6. A reveal kept out for its bind's whole lifetime (a censoring majority of producers for
   `RecoveryBindExpiryBlocks`) loses, as before.
7. Address reveals keep the old rule: their tag is H(oldPub), which may be public, so anyone could start
   epochs on it; a copier cannot copy one anyway (its authority is the old key's signature over
   `AddressOpenMessage`, which names the new key).
8. The epoch record survives a commitment change (F5): were an earlier commitment committed again
   within `RecoveryBindExpiryBlocks` of its old epoch, its binds in that old epoch's tail would not be
   stored until the tail ends. No wallet re-commits an earlier index, and a forger able to sign
   commitment changes is outside this model (a change matures in a week and any break voids it).
9. An identity with no commitments stores every bind (the address reveal needs it), so its owner's own
   bind of a commitment it has not set yet - an unopened identity's before its opening, or a genesis
   identity's before its first commitment change - is stored, starts nothing, and makes the owner's
   later bind of the same payload a repeat outside every window for one to two `RecoveryBindExpiryBlocks`
   periods (the tag is public once that bind was pooled, so a junk bind can time an epoch to close as
   the copy expires; a bind for another new key counts). Only the owner knows such a tag, and no wallet makes such a
   bind: `prepare`, `bind` and the web UI plan one only for the commitment in force. The exception
   (re-check R2): a wallet's bind of an address reveal's `Next`, made right after the reveal, that a
   reorg (or a re-pooled reveal) places before the reveal is stored the same way and holds its payload
   for X (a copier can extend it); a bind for another new key still works.

## Protocol 3G-1 (crypto-agility, part A)

Design `docs/superpowers/specs/2026-12-14-crypto-agility-design.md`, plan
`docs/superpowers/plans/2026-12-14-crypto-agility-a-consensus.md`. Consensus from the NEXT genesis, no
activation height. **Where an earlier section of this file identifies a key by its LENGTH, names
`PubKeyToAddress`, `KeySlotOf`, `IsValidPubKeyLength`, `PubKeyInSlots`, `usedKeyLengthRefusal`, a 20-byte
scheme name, a 33-byte scheme record, handshake v2, `QWID-identity-v1` or wallet file version 2 as current,
this section replaces it.**

- **Scheme name field: 32 bytes** (`oqs.SchemeNameFieldBytes()`); a scheme record in a header, a vote and
  the `ENCR` reply is 45 bytes (name 32, three uint32 lengths, pause byte). Roster: 23 schemes (above).
- **A key is identified by its scheme's NAME, never by its length.** `common.KeyID(scheme, key)` =
  H160(LB("QWID-key-v2") ‖ LB(scheme) ‖ key) (`common/keyid.go`, `KeyIDDomain`); the identity is
  H160(LB("QWID-identity-v2") ‖ id1 ‖ id2). So every address and key id differs from those of 3F-4. An
  enclosed key travels as LB(scheme name) ‖ key (`common.EncodeNamedKey`/`DecodeNamedKey`,
  `PubKey.Scheme`, `PubKey.WireBytes()`), and the name's bytes are priced like the key's. A key's slot is
  the slot whose scheme, AS OF THE PARENT, has that name (`common.SlotOfScheme`, `NamedKeyInSlots`: the
  name must be the slot's and the key exactly that scheme's public-key length). The registry selects by
  name (`pubkeys.LoadPubKeyOfScheme`, `LoadPubKeyOfSchemeAsOf`, `HasKeySurvivingBreakAt(identity, scheme,
  ...)`, `SecondFactorKeysAsOf(identity, scheme, asOf)`); a stored key without a scheme is a registry read
  fault. RPC `PUBA` lists `scheme` per key; `cmd/api` `/v1/accounts/{a}/keys` returns it.
- **Replacement rule by name:** a replacement by the name of the replaced scheme, of the other slot or of
  any scheme the chain retired is refused (`blocks.usedSchemeNameRefusal`, `errUsedSchemeName`): a retired
  scheme never returns. Two schemes of one public-key length may follow each other
  (Dilithium2 -> ML-DSA-44) and may hold the two slots at once (the SPHINCS+ pair, 32-byte keys both;
  `TestChainRunsOnSphincsPair`). Genesis refuses only one scheme in both slots. This closes stage 2B's
  limit (5) by construction and replaces stage 3E limit (8).
- **Handshake v4** (`tcpip/handshake.go`; v3 was 3G-1 before the KEM suites below and never ran on a network): version byte 4, msg1 and msg2 carry LB(scheme name) before the
  presented key, the peer id is `KeyID(scheme, key)` (a name outside the roster or a key of another length
  is `ErrHandshakeMalformed`), the signature is verified under the named scheme only (no fallback by key
  length), kind `QWID-p2p-v3`, transcript tag `QWID-P2P-HS-v4`, key-derivation label `QWID-P2P-ENC-v4`. Bounds for a primary scheme: public key
  <= 15,095 bytes, key + signature <= 15,215. A v4 node and any older node refuse each other as "another handshake version", nobody charged (flag day).
  The KEM and the self-nonce link: next two items.
- **KEM suites** (`tcpip/kemsuite.go`, node-local, no consensus rule): the session keys of a peer link come from a
  SUITE of key exchanges joined by "+", each with its own ephemeral key; the session secret is all component secrets
  together (HKDF, salt = H(transcript), which binds the suite name, every public key and ciphertext), so a link stays
  confidential while one component stands. Compiled catalogue, in order of preference: `X25519+ML-KEM-768+BIKE-L3`
  (classical + module lattice + code-based; the default), `X25519+ML-KEM-768+sntrup761` (where liboqs builds no BIKE:
  32-bit ARM, Windows), `X25519+ML-KEM-768`, `ML-KEM-768`. HQC is not used: liboqs 0.13.0 disables it for a security
  flaw. A node ACCEPTS the catalogue suites its liboqs can run - or those of `P2P_KEMS` (.env, comma separated, in its
  order; a name outside the catalogue or not runnable is left out with a `WARNING:`, and a setting that leaves nothing
  leaves NO suite: `cmd/mining` stops at start, `FATAL: P2P_KEMS="..." names no key-exchange suite this node can run`,
  `tcpip.RequireKEMSuites`) - and OFFERS the first. Peers whose lists differ agree without a new connection:
  a responder answers a hello naming a suite it does not accept with `"QWKR"` ‖ LB(its list), once, and the initiator
  sends a second hello with its first suite of that list (no common suite: `ErrHandshakeKEM`, nobody charged). msg2 is
  LB(schemeR) ‖ LB(pubR) ‖ nonceR ‖ LB(kemCt) ‖ LB(kemList) ‖ LB(sigR), and the transcript carries LB(kemList) after
  LB(kem): the responder SIGNS what it accepts, and the initiator refuses a suite that is not its first of that list
  (`TestForgedSuiteHintIsRefused`: a forged list on the path cannot talk an initiator below its own first common suite;
  the INITIATOR's order decides, so a node that lists plain `ML-KEM-768` first gets it from any responder). A hello may
  be as long as the heaviest accepted suite needs (`helloFrameCap`, 19,514 bytes with the default list) and msg2 as its
  suite needs (`responseFrameCap`); more is `ErrHandshakeFrameTooLarge`, charged, as over 16,384 bytes was. A KEM key or
  ciphertext must have exactly its suite's length (else malformed), and the suite's KEM part is not counted against the
  16,384 bytes the node's key and signature have (`helloWithinFrame`, `responseWithinFrame`), so the primary-scheme
  bounds hold for every suite (`TestIdentityRoomIsTheSameForEverySuite`, `TestOversizedHandshakeFramesAreStillCharged`). The KEM gives confidentiality only - peer
  identity rests on the signatures - so a broken KEM lets an eavesdropper read links, never forge a peer, a block or
  a transaction. Cost: the default suite adds about 3.1 KB each way and one BIKE and one X25519 operation per
  handshake. A node that must drop a component lists the suites it still trusts in `P2P_KEMS`; a new suite needs a
  new build, which still connects to builds of handshake v4 through the common suites.
- **Self-nonce link on loopback only** (`tcpip.selfNonceAddress`, `listenIPOf`): the node dials itself at 127.0.0.1
  and its self-nonce listener binds 127.0.0.1, whatever `NODE_IP_SELF_NONCE` says (accepted and ignored, one log line
  when it names another address). Port 17023 is not reachable from outside and need not be opened; no hairpin NAT is
  needed and CGNAT does not matter. Everything this file says elsewhere about dialling the public address on that
  topic, hairpin NAT and `NODE_IP_SELF_NONCE=127.0.0.1` is history; the self rule of the handshake stays.
- **Wallet file version 3** (`wallet/fileFormat.go`): the associated data of every ciphertext is
  LB("QWID-wallet-field-v3") ‖ LB(field) ‖ LB(scheme) ‖ BLAKE2b-160(key bytes) ‖ `main_address`. A version 2
  (or earlier) file moves at its first load with the password: its keys are re-identified by scheme name,
  `identity_keys` and `main_address` become the new ids and identity, a copy
  `wallet<n>.json.pre-v3-<UTC time>` is kept, and `AddressMigration()` reports old -> new once
  (`KeyRule`). A file whose identity keys are not the old ids of its own keys is refused; a failed copy or
  write leaves the file untouched. Older binaries cannot open a version 3 file.
- **Header key by name** (`blocks.headerKeyAsOf`): a header is verified with the operator's key of the signing
  slot's scheme, by name, and no other - there is no fallback to the operator's newest key of the slot, which
  after a same-length replacement could be a key of the retired scheme (`TestHeaderKeyIsOfTheSlotsSchemeByName`).
  An operator without a key of the new scheme produces nothing until it registers one.
- **Gossip charges:** an enclosed key naming no roster scheme, or of another length than its named scheme's, is
  an intrinsic failure of `tx` gossip and of a `bx` body (`transactionsDefinition.NamedKeyShapeRefusal`); a roster
  scheme merely not in force is state. A right-length signature failing the sender's keys is intrinsic only when
  the transaction is stamped at or after the chain's last scheme change (`pubkeys.LastSchemeChangeAsOf`): a
  signature's length no longer identifies its scheme.
- **Source guard:** `common.TestNoLengthBasedKeyIdentification` fails on any non-test use of the removed
  helpers or of `QWID-identity-v1`. Tests build keys through `internal/testkeys`.
- **Sizes at a SPHINCS+ 128s pair** (signature 7,856 bytes): a transfer is about 7.9 KB;
  `transactionsPool.FallbackPayerBytes()` 71,355,000 and `RunPayerBytes()` 1,498,455,000 (35,405,000 and
  743,505,000 at the defaults), so every byte bound derived from them about doubles. The larger SPHINCS+
  variants are not in the roster: two of their signatures do not fit a validator nonce's budget.
- **Phone core** (`mobile/core`): same formulas, parity-tested; the phone's liboqs builds the 23 roster
  schemes (`mobile/build/liboqs-android.sh`). A wallet record the app stored under 3F-4 names the old
  address: remove the wallet and restore it from its phrase.
- **Sale prover** (`ethereum/sale/prover`): the Rust and the exporter follow 3G-1; the four genesis fixture
  tests are `#[ignore]` and `TestGenesisContextMatchesRiscZeroFixture` skips until the fixtures are
  regenerated from the owner's re-signed genesis - the Rust genesis path is unverified until then.
- **Rollout (superseded by 3G-2, "Audit 2026-12-15 fixes"):** `ProtocolVersion` "3G-1"; protocol digests legacy
  `b19b0a7292566db31140e23e88226c63bb167011993c5915e916235092ae4a95`, `consensus_rules: "v2"`
  `91e789d9057f37a2d240cf0f46d4dd9edf61e14964031185e531836ec4a42ae3`. Every identity address changes, so a
  genesis config must name the NEW addresses of its staking keys (`go run ./cmd/genesisTool keys`) before
  it is signed again. Every node starts from a fresh database, all nodes together; wallets move to
  version 3; the website's `users.json` addresses are recomputed at start; the saleBot needs a new store;
  the phone app is rebuilt. The address TEXT format `qwd2…` is part B: "Address text" below.

## Audit 2026-12-15 fixes (protocol 3G-2)

Report `audit/2026-12-15/AUDYT_GOTOWOSCI_MAINNET.md`, decisions `audit/2026-12-15/fixes.md` (what was fixed, what
was left: B2, B6, S1, S10 and the closed items are NOT changed). **Where an earlier section of this file says
otherwise, this one stands.**

**Consensus (from the NEXT genesis; `ProtocolVersion` "3G-2", protocol digests legacy
`2a523d591c598b26dac07523f46295316d0ef93a7bae3682b8e1ad7e7f0fceac`, `consensus_rules: "v2"`
`a69a65813ee71db8f0e58eb245e84184dcd64b2a04eb8ebaffcdf83cde3ba1d5`; addresses unchanged from 3G-1; superseded by 3G-3 below):**

- **Pause key quorum (B5, `blocks.checkPauseKeyQuorum`, in `checkSchemeChangeKeyQuorums`, so producer and
  validator):** a block that pauses a live scheme needs operators of two thirds of the ELIGIBLE stake (the view
  every scheme quorum uses) to hold, as of the parent, a key of the scheme that becomes active which the pause
  does not void (`pubkeys.HasKeySurvivingBreakAt` with the slots the pause breaks - the producer's own test).
  Exactly two thirds passes. The vote threshold stays a third; the producer check and the week of voidability are
  unchanged. Until the quorum holds the pause is refused. It closes: a third of the stake pausing right after a
  spare replacement, keeping the only spare keys that outlive the pause.
- **Operator keys by scheme name:** `pubkeys.HasOperatorKeysAsOf(identity, sigName, sigName2, asOf)` wants a key
  in the primary slot of scheme `sigName` and one in the secondary slot of `sigName2` - the names of the judged
  block's parent (`Verify`'s arguments; the block check's `lastBlock.GetSigNames()`, `checkStakingTransactionUnder`;
  pool admission and the producer filter judge on the tip with the installed names). It is the operational-staking
  requirement and the "both keys" arm of the spare rule (`hasSpareCover`). `LoadPubKeyWithPrimaryAsOf(identity,
  primary, scheme, asOf)` takes the scheme too. After a spare replacement B -> C an old B key, still listed as a
  secondary key, counts for neither; an identity whose only cover was "both keys" sends key registrations only
  until its C key is registered (a vouched registration is one).
- **Commitment change by the current key:** a commitment change of an opened account verifies only when the key it
  encloses is the account's newest key in force of that key's scheme as of the parent
  (`pubkeys.LoadPubKeyOfSchemeAsOf`) - the key a keyless transaction verifies under. A change signed by a replaced
  key, also one pooled before the rotation, is refused and leaves the pool (`KeyRegistrationDead`); a block before
  the rotation is judged by the key current then. Openings are not affected.

**Node-local (no genesis needed):**

- **Fork-walk hold (B1, `services/forkWalkHold.go`):** the hold belongs to the source (transport IP) whose fork
  request started it; only that source's answer or a rewind ends it; at most 3 min from its FIRST step (steps do
  not extend it); every end without a rewind starts a 10-min cooldown for that source, and all sources together
  hold production at most 10 min per 30 min. A source whose first request was never answered loses one trust point.
- **Outbound links (B3, B4, `tcpip/outboundScope.go`, `cmd/mining`):** an outbound connection's frames have the
  accepted side's deadline (from the frame's first byte) and are counted in the same per-topic partial-frame
  budget. Discovery dials are reserved before they start, at most `3 x MaxPeersConnected` for peers that are not
  configured; the thresholds that stop discovery and re-dialling count ESTABLISHED OUTBOUND links to distinct
  non-configured peers, never accepted connections. An accepted connection triggers no dial-back: the node dials a
  peer only when it is configured (CLI peer, `WHITELIST_IP`) or was chosen by discovery within 30 min
  (`tcpip.MayDial`). CLI and whitelisted peers are re-dialled per topic with a back-off of 15 s to 5 min
  (`keepOperatorPeersLinked`).
- **Bans (S2):** a ban closes the dialled and the accepted-only connections of the address on the three peer
  topics, and no link to a banned address is registered or re-dialled in place.
- **`bz` (S3):** a compressed body answer is inflated only when this node asked that peer for bodies within 10 min;
  otherwise it is dropped unread, uncharged.
- **API (S4, S8, S9, docs/api-v1.md, docs/api-runbook.md):** a reverted credit in the deposit feed has
  `confirmations` 0, `final` false and `"reverted": true`; one source range (IPv6 /32, IPv4 /16) holds at most 1/64
  of a rate table; public routes use at most 2 node calls at once (`node.Throttled`), the indexer is outside that
  bound; one build of `/v1/validators` reads at most 120 staker pages, the remaining totals are the node's figure
  flagged approximate.
- **Web UI cancel (S6):** `/api/cancel` reads the transaction's place first (DETS). A quote changes nothing; a
  removal from this node's pool needs `confirmLocal` after the page showed that another node may still include the
  transaction; escrow cancellations are as before.
- **Pool (S7, `PoolsTx.PruneUncovered`):** after every applied block, on every node, pooled transactions whose
  sender's balance no longer covers their own fee and amount (the producer filter's rule) are dropped, at most
  `MaxTransactionsPerBlock` judged per block, round the pool.
- **BLOCKHASH (`blocks.evmBlockHash`, all four EVM contexts):** zero only outside the instruction's range (decided
  by the instruction); inside it an unreadable or missing block hash is a local storage fault (no verdict, nothing
  persisted, nobody charged; a view answers an error). `genesis.TestEVMSourcesPinned` was re-pinned without an
  `EVMRules` bump: behaviour on a readable database is unchanged. One execution reads a height from the index once
  (`blocks.evmBlockHashes`, a memory that ends with the execution, since a rewind can replace the block at a height;
  node-local, re-pinned the same way): a block full of BLOCKHASH took 6.3 s on the reference machine, warm.
- **Registry rewind (`blocks.UnregisterPubKeysAboveHeight`):** scans up to `PJ`+`TOP` as well as the caller's top,
  so the registrations of a block that failed before it was stored are undone by the rewind itself; without the
  marker the journal is swept whole.
- **RPC `TRAN` budget (`rpc/server/tranBudget.go`):** one budget for all RPC connections, apart from gossip's:
  `2 x MaxTransactionsPerBlock` (10,000) transactions per 10 s, a batch charged whole before any costly check
  (a transaction that then fails has spent its unit), a batch that does not fit refused whole with
  `transaction rejected: the node is checking too many submitted transactions - nothing was taken; send it again
  later (in about N s)` - a definite refusal (wallets may resend), which `cmd/api` answers as reason `busy`. The
  value is the gossip budget's scale; it was not measured under website load.
- **Website wording (`CHAIN_ID`, `cmd/website/handlers/network_text.go`, docs/website-runbook.md):** `CHAIN_ID`
  (unset = 23) is the chain the website signs for (its transactions no longer hard-code 23) and words its page,
  welcome messages and confirmation mail for: 1 is mainnet (real funds), any other id a test network ("testnet",
  "test QWD", no value). `index.html` carries markers (`{{net:coin}}`, `{{net:notice}}`, `{{net:register}}`,
  `{{net:move}}`) the server fills (`handlers.RenderPage`); a test fails on network wording written into the page.
  The web UI, Qt, the explorer and the phone app are not covered.

## Delegated account 512

DEX operation 0 does not exist, yet a transaction to delegated account 512 passed `Verify` (it checks an order's shape from 513 on) and application took its fee and moved nothing: a confirmed payment that never happened. `blocks.UnusedAccountRefusal` refuses one at pool admission and in the producer filter at every height, and from `policyFeeActivation` (block 100,000) a block carrying one is invalid (`checkUnusedAccount`, in `checkBlockTransfers`). `cmd/api` classifies one as `other`, never a credit. A scheme config is judged by its lengths alone (`oqs.VerifyEncConfig` generates no key).

## Protocol 3G-3 (RANDAO at an operator change, lock OptData, DEX transfer result)

**Where an earlier section says the 3G-2 digests are current, this one stands.** Consensus from the NEXT genesis:
`ProtocolVersion` "3G-3", protocol digests legacy
`df5dd74b5a34697f2749094686888bba0bc4c37f39e08b2d1662c08bd24daa6b`, `consensus_rules: "v2"`
`34b96b3eb2e0b2acd4f65b270b20604e04da9cd7283f7682e8018838f131841c`. The shipped genesis, the
mainnet's, is signed under it (addresses unchanged from 3G-2) and `TestShippedGenesisIs3E` runs in full.

- **Rule (`account.recordLiveOperatorCandidate`):** whenever the stored operator of a delegated account becomes a NEW
  address in the end-of-block operator step - the immediate cases: genesis, an account with no operator and no other
  staker's stake as of the parent, and under `v2` an incumbent that lost its role in this very block - the account's
  RANDAO commitment is cleared, as the delayed promotion always cleared it (`applyOperatorChanges`). The new operator's
  first block reveals nothing and commits afresh.
- **Why:** on the testnet (delegated account 8) the operator left and the next staker took the account at once; it
  inherited a commitment only the old wallet can open, every block must reveal a commitment younger than
  `RandaoCommitExpiry` (8,640 blocks), so it produced nothing for a day (`cannot open this node's RANDAO commitment
  ... it can produce again from height N`).
- **Cost:** an operator that loses and regains its role at once (A -> none -> A) has its own commitment cleared too:
  one skipped reveal, the bit stage 2C limit (2) already grants per handover.
- **A third-party lock carries no OptData (`transactionsDefinition.LockDataRefusal`, in `Verify`):** a transaction
  with `LockedAmount > 0`, non-empty `OptData` and a recipient other than its sender is invalid - pool, block check
  and producer alike (audit 2026-12-19 round 4, E1). Its recipient is an ordinary address, so the EVM stage ran it as
  a contract call and moved the amount, and the native stage staked it and debited the sender again: with a balance
  under twice the amount the block failed on application everywhere, at no cost to the sender. An own lock keeps
  its OptData (the operator flag). `blocks.LockDataRefusal` is the same rule for pool admission's reason and the
  producer filter's eviction.
- **DEX token call result (`blocks.EvaluateSCDex`, `dexTransferSucceeded`; `EVMRules` gained `+dex-transfer-result`):**
  a token's `transfer` that does not revert must return nothing, or at least 32 bytes whose first word is not zero.
  Anything else (`false`, a short return) is a failed execution, `ErrDexTokenCallRefused`: the call's changes are
  reverted and the order is skipped, its fee paid - never a block error. Before, a token answering `false` moved
  nothing and the seller was still paid from the pool. Not covered: a fee-on-transfer token (the pool books the
  nominal amount) and a token that returns nothing without moving anything.
- **Genesis transactions may register their recipient's keys (`genesis.deriveGenesisIdentities`,
  `registerGenesisTransactionIdentities`):** a `transactions[]` entry with BOTH `pub_key` and `pub_key_2` registers
  the two keys at height 0 under `account`, which must be their identity - never voidable, the staking entries'
  rules and refusals (a key of two identities, a stated address that disagrees, `pub_key_2` without `pub_key`). So a
  paid account that stakes nothing holds both keys, and with them its spare cover, from block 0. `pub_key` alone is
  still ignored; `pub_key_2` is `omitempty`, so a config without it keeps its digest. `RegisteredKeyOwners` lists
  these keys too. The Rust sale prover's genesis path (`ethereum/sale/prover/header/src/genesis.rs`) does NOT know
  this field: it is unverified since 3G-1 anyway and must follow before light-client mode is used.
- **On a chain started before 3G-3** such an operator waits out the expiry, or the previous operator's wallet
  produces one block for the account while it still can; there is no node-local way around it.

## Address text (crypto-agility, part B)

Design `docs/superpowers/specs/2026-12-14-crypto-agility-design.md` (Part B), plan
`docs/superpowers/plans/2026-12-14-crypto-agility-b-address-text.md`. **No consensus rule, no wire, RPC or
file change, no new genesis:** an address is the same 20 bytes everywhere a program stores, signs or sends it.
Only what a PERSON reads and types changed. `go test ./genesis` passes with no pin changed.

- **The form** (`common/addrtext.go`, vectors `common/testdata/addrtext_vectors.json`, regenerate only with
  `go test ./common -run TestAddressTextVectors -update-addrtext-vectors`): `qwd` ‖ version `2` ‖ 32 characters
  (the 20 bytes in 5-bit groups) ‖ 6 checksum characters = 42 characters, lowercase, over bech32's alphabet
  `qpzry9x8gf2tvdw0s3jn54khce6mua7l`; the checksum is bech32m (constant `0x2bc830a3`) computed with the
  human-readable part `qwd` over version and data. There is NO `1` separator, so it is not a standard bech32
  string (a bech32m library checks it after `1` is inserted behind `qwd`). The version names the address rules
  (`QWID-identity-v2`, `QWID-key-v2`), not the protocol version; another version character is refused
  (`ErrAddressVersion`). A key id is written the same way under `qwdkey` (45 characters, `KeyIDText`), so a key
  id is never taken for an address (`ErrAddressIsKeyID` / `ErrKeyIDIsAddress`). The constants
  `AddressTextLen`, `KeyIDTextLen`, `AddressTextVersion` are display values, excluded from the protocol
  constants with that reason.
- **Reading** (one rule per kind of input): `common.ParseAddressInput` - what a person types, pastes or scans
  into a wallet or the public API: the text form, all lowercase or all uppercase (a QR may hold capitals;
  mixed case is refused), or `0x` and 40 hex digits; surrounding white space is cut; BARE 40 hex digits are
  refused (`ErrAddressBareHex`, "an address is written qwd2… (42 characters); to give 40 hex digits put 0x in
  front") - they carry no checksum. `common.ParseAddressAny` also takes bare hex: only for look-ups and
  developer flags (the explorer's account and search routes, the website's and web UI's search box, staker
  cursors, the Qt details lookup, `qwidcore -to`), where an old link must keep working and nothing is paid.
  `ParseKeyIDInput` is the same for key ids.
- **Writing:** a reply or a screen shows the text form; where a script needs the bytes a sibling field
  `<name>Hex` carries the 40 hex digits (`address`/`addressHex`, `sender`/`senderHex`, `recipient`,
  `counterparty`, `operator`, `pendingOperator`, `producer`, `delegatedAddress`, lists likewise; key ids
  `keyId`/`keyIdHex`, `spareCommit`, `sparePending`, `boundElsewhere`). An absent address is `""` in both.
  A command-line tool prints `common.AddressForCopy` - `qwd2… (0x<hex>)` - for an address a person will copy
  (`generateNewWallet`, `recoverKey`, `resetWallet`, `genesisTool keys`, saleBot's hot-account messages,
  `AddressMigration.Notice()`); `keyactions` and `recoveryplan` sentences name addresses as text and key ids
  as `qwdkey2…`.
- **What stays hex:** `genesis.json` (`genesisTool keys` writes the hex `account`; its summary line shows both
  forms), `users.json`, wallet files, the saleBot store, the API index, the phone app's wallet record and
  pending store, RPC replies of the node (`PEND`, `PUBA`, `VALS` JSON - front ends convert), logs,
  transaction dumps (`tx.GetString`), diagnostics that say a wallet file is damaged, `cmd/registerPubKey`,
  commitment hashes (`recoveryCommit`, `recoveryPending`), every hash. Operators still edit hex in
  `users.json` and the store.
- **Where:** `cmd/api` (docs/api-v1.md "Addresses": requests take text or `0x…`, bare hex is 400; `keyId`
  query values take `qwdkey2…` or `0x…`); `cmd/website`, `cmd/webui`, `cmd/explorer`, `cmd/gui` (built, its
  views not exercised), the command-line tools; the phone core (`mobile/core/addrtext.go`, a hand-written
  mirror with parity tests against the node's codec and the same vectors in its self-test; codes
  `address_bare_hex`, `address_checksum`, `address_key_id`, `address_version`) and the app, which keeps hex
  inside, sends `0x…` in API paths and never computes a checksum in Dart - every conversion is a core call
  (`addressText`, `keyIdText`, `parseAddress`), the QR on Receive holds the lowercase text form.
- **Typed node views** (web UI PEND, PUBA): text and `…Hex` are both written from the checked bytes, so a
  node-supplied `…Hex` field cannot pass through (the markup tests cover it).
- **Buy QWD:** the buyer types `qwd2…`; `sale.js` decodes it (`qwidAddressHex`, its own small decoder, run
  against the node's vectors by `TestSaleJSAddressDecoderMatchesVectors` where `node` is installed, skipped
  otherwise) into the `bytes20` the contract takes - the same 20 bytes as before (`TestSaleRecipientBytesUnchanged`);
  the page sends `0x` and the hex it decoded; what guards a wrong decode is the recipient proof (the buyer's own
  wallet signs for the address the challenge names and the website checks both keys make it), so it
  refuses a purchase, never misdirects one. The token pickers of the website and the web UI hand on `0x` and
  the hex key of the node's token list (final review C1: bare hex there broke the DEX tab).
- **Known limits.** (1) EVM call data: a contract-call PARAMETER that is an address is still written `0x…`
  (web UI encoder; a `qwd…` parameter is refused with that advice), and a contract shows both forms.
  (2) `cmd/sendingTransaction -to` refuses bare hex. (3) The web UI's and the website's page scripts and the
  Qt views are not exercised by tests beyond the Go handlers behind them. (4) An app or API of before part B
  does not work with the other of after it (`address` was hex): they ship together; programs talking RPC to a
  node are unaffected. (5) A 6-character bech32m checksum detects up to 4 wrong characters for certain;
  beyond that about one in 10^9 random changes passes.

## Rollout of stage 3F

Deploy 3E and 3F together from a fresh genesis. **This release needs a new signed genesis on every network, the live testnet included** (protocol 3G-3 now: "Protocol 3G-3" above gives the current digests; the mainnet config was signed under it on 2026-12-24, so the 3G-1 values and the signing steps in this paragraph are history, kept for the next genesis). `ProtocolVersion` 3G-1 ("Protocol 3G-1" above; 3F-4 before it, RF-1, the multisig rules above: settle once, the group leaves together, no archive fallback, staking, lock and reward transactions name no multisig transaction) changes the protocol digests (legacy `b19b0a72...`, was `5321aef0...` under 3F-4; `consensus_rules: "v2"` `91e789d9...`, was `0c492529...`) and so every ChainTag, again; under 3G-1 the owner also replaces each staking `account` by the identity its two keys make now (`go run ./cmd/genesisTool keys`). The owner's steps for a new genesis: set `"consensus_rules": "v2"`, `attestation_slots` 254 and a new `date` (the owner's decision for the restart; `genesis/testdata/genesis-3e.json` is that shape, unsigned), set its `signature` fields to `""`, sign it once with this build (`go run ./cmd/genesisTool sign -genesis genesis/config/genesis.json`, the genesis operator's wallet 0), check that `go run ./cmd/genesisTool tag -genesis genesis/config/genesis.json` prints `protocol digest: 34b96b3eb2e0b2acd4f65b270b20604e04da9cd7283f7682e8018838f131841c` (the v2 digest of 3G-3; `df5dd74b5a34697f2749094686888bba0bc4c37f39e08b2d1662c08bd24daa6b` is a legacy config's, so the field is missing; `TestProtocolDigestsNamedInProcedure` pins both and requires docs/genesis-procedure.md to name them) and the same `chain tag:` on every operator's machine with the same release build, distribute that exact file, and start every node from a fresh database. `TestShippedGenesisIs3E` skips a shipped file signed under the previous protocol digest, naming it; a file that verifies under neither digest fails it. The bind epoch (KEYS-12, `ProtocolVersion` 3F-3) applies under both rule sets, and its constant line `RecoveryBindWindowBlocks` and the recovery commitment's new domain `qwid-recovery-commit-v2` enter the base protocol constant list that the legacy and the `consensus_rules: "v2"` digests both build on. So every configuration's protocol digest and ChainTag change: the promise of `Genesis.ProtocolDigest` that legacy configurations retain their original compiled digest no longer holds from this release. A running network cannot upgrade in place - its nodes stop at `startChainTag` on their database ("genesis.json does not match the stored chain"), and nodes of the two builds refuse each other at the handshake ("peer is on another network"). The owner re-signs the genesis config with this build, the prover fixtures are regenerated from it (until then `TestProverGenesisExecution` and `TestGenesisContextMatchesRiscZeroFixture` skip, naming that action), and every node starts from a fresh database. Older database formats are refused at startup by the EM length check. The network owner regenerates and signs the production genesis as described in `docs/genesis-procedure.md`. Upgrade all nodes, wallets, explorer and offline tools together. After the first day stop a node and run `go run ./cmd/checkState` with journal replay.

## Before mainnet launch

Search the entire repository for `testnet` (case-insensitive) and review every occurrence, including the website, faucet and email templates.

Prepare a pool of public bootstrap IPs across independent operators, providers and regions.
Start with 8–12 addresses and give each new node a varied subset of 3–4.
These are deployment recommendations. Nodes keep reconnecting to every CLI and
`WHITELIST_IP` peer, so using the same list everywhere can exhaust inbound slots.
Before launch, start a node with an empty database while some configured peers
are offline and others have full inbound slots. Verify that it reaches the
remaining peers, discovers additional peers and syncs to a known block hash.
Check peer advertisements from outside each provider's private network. Public
nodes should advertise reachable public addresses and omit private VPC addresses.
