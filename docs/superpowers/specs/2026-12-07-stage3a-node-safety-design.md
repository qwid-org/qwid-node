# Stage 3A: node safety without a new genesis - design

Status: design, awaiting approval (builder check pending)
Date: 2026-12-07. Base: dev e46537b. Branch: feature/audit-1205-stage3.
Evidence: `docs/superpowers/specs/2026-12-07-stage3-reverification.md` (the re-verification of the
2026-12-05 audit at e46537b; every item below cites its row there).

## Intent

The testnet runs on the stage 2 genesis. Stage 3A closes what can hurt a running node or the network
WITHOUT changing a consensus rule: every node may be upgraded on its own, in any order, and no block
that is valid before 3A is invalid after it (or the reverse) on a node whose disk reads succeed.

## Goals

1. A local storage fault never turns into a verdict on a block, a transaction or a peer, and never
   makes the node accept what it would refuse (X-3).
2. The node never keeps running, let alone producing, on state it knows is half applied (X-4).
3. A fork rewind cannot leave validators looping at one height (DEVNET-02).
4. Evidence the node acts on before full validation counts only what it authenticated (DELTA-03,
   COORD-02).
5. One peer cannot stall a block's application by answering a body request first (CRYPTOIMPL-03).
6. One slow or hostile peer cannot delay what the node sends to the others, hold connections outside
   the per-IP limits, or make it do unbounded work per message (NETWORK-03/04/05/06, X-1, X-2,
   LEDGER-08, NETWORK-02 residual).

## Non-goals

- No consensus rule changes: DELTA-02, DELTA-04, FORKCHOICE-04, DEVNET-05, CRYPTOIMPL-02/05, KEYS-10
  part 2, EVM-09, DOCS-03, NETWORK-07 and the KEYS-08 residual wait for stage 3E (next genesis).
- No change of the P2P wire format or handshake (KEYS-05/06/07, GENESIS-05: stage 3B).
- Front ends, wallets, host, CI, docs: stages 3C and 3D.

## Anti-goals

- A fix that makes an honest lagging node ban honest peers (penalties only for intrinsic failures,
  as today).
- A fix that makes a node stop where it could safely go on: a fatal stop is used only where the
  alternative is running on state the node knows to be wrong.
- New unbounded maps or queues: every structure added names its bound.

## Approaches considered

For the three items where the shape was a real choice:

**X-4, refused reset after a failed block.** (a) Stop the node with a FATAL like `EVMStateFatal`;
start-up falls back to the last persist point. (b) Reload the last persist point in place and go on.
(c) Keep running in sync mode and block production with a flag. Chosen: (a). The reset was refused
because the snapshots, the schemes or the EVM journal cannot serve the target - (b) would run the same
refused machinery again inside a process whose in-memory state is already wrong, and (c) leaves a node
that answers RPC and sync from half-applied state. Start-up already has the tested path from a persist
point and its own error classes.

**DEVNET-02, production after a fork rewind.** (a) Apply the winning block inside the handler that
rewound, when the batch holds it. (b) Hold own production until the block at `ForkHeight` is applied
or a short window lapses. (c) Both. Chosen: (b), with the window `common.CatchUpGrace` (20 s) counted
from the rewind. (a) alone does not cover the case where the bodies are still missing, and it
duplicates the batch-application path inside two handlers; (b) is one check in `ProducerMayTry`. The
kept suffix and its 5-minute restoration are unchanged - the hold only stops the node from producing
a competing block at the fork height in the seconds after it decided to adopt the other one.

**NETWORK-03, sending.** (a) One sender goroutine and one bounded queue per connection. (b) Keep the
serial loop and shorten deadlines. (c) Parallel fan-out per message with a WaitGroup. Chosen: (a).
(b) cuts off honest slow links (mobile uplinks are supported on purpose) and still serialises; (c)
keeps every peer waiting for the slowest one of each message.

Everything else has one sensible shape, stated in its section.

## Design

### 1. Pubkey registry reads are fallible (X-3)

`pubkeys` readers stop mapping a failed read to an answer. `registration()`, `schemeBreaks()`,
`retiredSchemes()`, `LoadAddresses` and the `*AsOf` readers built on them read through
`database.GetOptional` (stage 2D: found / not found / error) and return the error.

Callers, by path:
- **Block application and its prechecks** (`Verify`/`VerifyNonceAsOf` with a parent, proof and
  attestation authentication, `VerifyStakeDependent`, key-quorum checks): a read error surfaces as
  `blocks.ErrLocalStorage`. Exactly the stage 2D behaviour for EVM reads: the block is not applied, the
  state goes back to the parent, nothing judges the block, its transactions or the peer.
- **Pool admission** (`admitToPool`, `admitSolicited`): answered `refusedLocalFault`, source not
  charged; `intrinsicVerifyFailure` treats a read error as "not intrinsic".
- **Producer filters** (`FilterUnbuildableTransactions`, `AuthorizedOracleProofs`,
  `AuthorizedAttestations`, `PruneDead*`): the item is held back (not evicted) for this candidate.
- **Fork gate and `linkedHeader`**: a read error is a refusal on our state (`forkRefused`), never
  `forkInvalid`.
- **RPC (PUBA and friends)**: an error reply, never "no keys".
- **Node-local signing decisions** (`services.SigningSlot`): on a read error the node does not sign
  this round and logs at most once a minute.

How the error travels is the implementer's choice between an added `error` return and the existing
`stateDB.StorageError` panic recovered at `CheckBlockAndTransferFunds` and the RPC view; the
requirement is that NO reader keeps a default answer on error and that every caller above ends in the
listed behaviour. Preference: explicit error returns in `pubkeys`, converted to the panic only inside
block application where the recover already exists.

Tests: a fault-injecting database wrapper (the 2D seam pattern) fails each of the four reader families
in turn; for each, a block signed by a VOIDED key and a block signed by a valid key are applied - both
must end as a local fault with state at the parent, no bad-block mark, no penalty; and a pool admission
answers `refusedLocalFault`.

### 2. A refused reset stops the node (X-4)

`ResetAccountsAndBlocksSync*` returns false when the rewind was refused. Its callers after a failed
block (`nonceService.applyLiveBlock`, the two sync batch sites, the fork path) stop the node through
one function, `services.StateResetFatal(height, reason)`: log `FATAL: the state could not be reset to
height N after a failed block: <reason>` followed by `blocks.EVMStateFatalStep`, then exit like
`EVMStateFatal`. The kept-suffix restoration keeps its own retry (dev 1db3e88): there nothing was
applied yet, so it is not this case.

Before stopping, the function must not persist anything (no snapshot of the half-applied state).
Test: with the reset seam forced to refuse, a failed live block and a failed batch block each end in
the fatal hook (the test replaces the exit, as the EVM fatal tests do) and write no persist point.

### 3. No production at the fork height right after a rewind (DEVNET-02)

`services.RewindForFork` records `forkHold = {height: ForkHeight, until: now + CatchUpGrace}` (memory
only). `ProducerMayTry` answers false while a hold stands and our height is below `forkHold.height`;
the nonce service likewise sends no own nonce for that height. The hold ends when a block at that
height is applied, when `until` passes, or when the kept suffix is restored or dropped.

Test: after `RewindForFork`, `ProducerMayTry` is false; applying the fork block makes it true; without
the block it becomes true after the grace; a restored suffix clears it.

### 4. Attestations count as evidence only when authenticated (DELTA-03)

`linkedHeader` (branch evidence, `verifiedAheadTop`, the fork gate's branch comparison) and
`competingBlockValidOn` count a header's attestations for the lottery only after authenticating them
as of our registry and our staking snapshot near the header's parent (`AuthenticateAttestations` and
the signer authorisation `CheckBaseBlock`'s later stage applies). Attestations that cannot be
authenticated on our state count as 0: a header whose lottery holds only with them is not linked.
Consequence, accepted: a node whose registry lags the branch by a key registration judges such a
header "not linked" and syncs it through the h+1 fallback (slower, never wrong). A read error there is
section 1's refusal.

Test: a header by an eligible producer with unsigned attestations that wins only with the bonus is not
linked, does not arm `SetVerifiedAhead`, and does not strengthen a fork branch; the same header with
authentic attestations is linked.

### 5. A forged header signature is refused before application (COORD-02)

In the nonce service's live path, after `CheckBaseBlock` passes and before `applyLiveBlock`, the
header signature is verified as of the parent (our tip - the registry state is exactly the one
application will use). A failure refuses the block WITHOUT a state reset and charges the sending peer
once (`ReduceAndCheckIfBanIP`): on the live path the parent is ours, so the failure is the block's
own. A registry read error is section 1's local fault (no charge). Batched sync is unchanged
(`CheckBaseBlock` there runs before the batch's earlier registrations apply).

Test: a lottery-valid block for a real producer's winning second with a forged signature is refused,
no reset runs (reset seam counts 0), the peer is charged; a genuine block passes.

### 6. Provisional sync bodies (CRYPTOIMPL-03)

A requested `bx` body that fails `Verify` on the current state is still stored (AUD5-FINAL), but as
PROVISIONAL: a record (hash -> supplier source IP), bounded by `common.MaxBatchBodies()`, dropped with
the body's solicited record.
- A later copy of the same hash that VERIFIES replaces a provisional body and ends its provisional
  state (a verified body is final). A later copy that does not verify is ignored, as today.
- When block application fails on the signature of transaction X and X is provisional: the D0 body is
  deleted, its expectation is re-opened, the hash is requested again from a peer other than the
  recorded supplier when one is connected, and the supplier is charged once. The block's failure is
  then not held against the peer that served the block.
- The now pointless `Verify` result in the `bx` handler keeps deciding provisional vs verified - that
  is its use again (LEDGER-02).

Test: peer A answers a body request with a bad-signature body under the genuine hash; the block fails;
the body is gone, A is charged, the hash is requested from B; B's genuine body applies the block. And:
a body that fails `Verify` only because its sender's key registers earlier in the batch stays and
applies (no deletion, no charge).

### 7. Sending: one queue and one sender per connection (NETWORK-03)

`LoopSend` no longer writes. Each connection of a topic owns a sender goroutine and a bounded queue;
`LoopSend` snapshots the targets as today and enqueues. Bounds per connection: at most
`sendQueueMessages` (64) frames and `sendQueueBytes` (2 x the topic's frame cap) bytes. A frame that
does not fit is dropped for that peer only, counted, and logged at most once a minute per peer - gossip
is loss-tolerant and a sync requester asks again. The write deadline stays the existing size-based one
(mobile uplinks), now per peer. A failed write closes that connection as today; closing a connection
stops its sender and frees its queue. `Quit` stops all senders.

Test: with one peer whose connection never drains, a broadcast reaches the other peers within the test
deadline; the stalled peer's queue stops at its bound and its connection is closed by the deadline;
no goroutine remains after the connection closes (count before/after).

### 8. Connection accounting and cheap-work limits

- **X-1.** Evicting a peer handle closes every connection held under it (after `handleMutex` is
  released). Eviction prefers a handle with no live connection; when all 32 handles of an IP are live
  the new node id is refused instead.
- **X-2.** The `sh` handler reads the batch's indices, checks the request
  (`takeHeaderRequestWithEvidence`) and only then decodes the headers; an unsolicited non-empty batch
  charges its peer once.
- **NETWORK-04.** The self-nonce listener binds the address the node dials itself on
  (`NODE_IP_SELF_NONCE`, else as today) and refuses a peer whose source is not one of our own
  addresses; `BanIP` closes self-nonce connections too.
- **NETWORK-05.** An accepted connection must complete a frame it started within the size-based
  deadline used for writes, and one that has never completed a frame is closed after
  `acceptedIdleTimeout` (60 s). Per source IP, the bytes held in frame assemblers are capped at one
  frame cap of the topic.
- **NETWORK-06.** Ban time doubles per repeated ban of an IP from `BannedTimeSeconds` (60 s) up to
  1 h and halves per ban-free hour; the escalation table holds at most 4096 IPs (oldest out).
  `WHITELIST_IP` stays exempt.
- **LEDGER-08.** Transaction gossip has a per-source verification budget: 2 x
  `MaxTransactionsPerBlock` signature checks per block interval (10 s). Past it, the rest of a frame
  is dropped unverified with no penalty. Solicited bodies and `st` answers are outside it.
- **NETWORK-02 residual.** An `st`/`bt` request naming more than `MaxTransactionsPerBlock` hashes is
  answered for the first `MaxTransactionsPerBlock` only and charges its peer once.

Each bullet gets a test of its bound and of the honest case next to it.

## Order of work

1. Section 1 (X-3) - largest, touches most callers. 2. Sections 2 and 3. 3. Sections 4 and 5.
4. Section 6. 5. Section 7. 6. Section 8 (two tasks: connections X-1/NETWORK-04/05/06, work limits
X-2/LEDGER-08/residual). 7. CLAUDE.md and the verification table. Final whole-branch review, then a
3-node Docker run is recommended before the testnet is upgraded (never run so far).

## Left to the builder

Names of new functions and files; how the pubkeys error travels (within section 1's requirement); the
exact queue type; test fixtures (`internal/wiredchain` exists).

## Rollout

No genesis, no wire change. Nodes upgrade one at a time. New operator-visible behaviour: the FATAL of
section 2 (restart; if it repeats, `go run ./cmd/checkEVMState`), bans that grow with repetition.
