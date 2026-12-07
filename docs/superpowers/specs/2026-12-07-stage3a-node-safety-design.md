# Stage 3A: node safety without a new genesis - design

Status: design, awaiting approval (builder check done: `2026-12-07-stage3a-builder-check.md`)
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

**X-4, refused reset after a failed block.** (a) Stop the node with a FATAL like `EVMStateFatal`,
only when the failed application had already changed state; start-up falls back to the last persist
point. (b) Reload the last persist point in place and go on.
(c) Keep running in sync mode and block production with a flag. Chosen: (a). The reset was refused
because the snapshots, the schemes or the EVM journal cannot serve the target - (b) would run the same
refused machinery again inside a process whose in-memory state is already wrong, and (c) leaves a node
that answers RPC and sync from half-applied state. Start-up already has the tested path from a persist
point and its own error classes.

**DEVNET-02, production after a fork rewind.** (a) Apply the winning block inside the handler that
rewound, when the batch holds it. (b) Hold own production until the adopted branch has passed the
height it must pass, or a short window without progress lapses. (c) Both. Chosen: (b). (a) alone does not cover the case where the bodies are still missing, and it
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

**Readers.** No reader in `pubkeys` keeps an answer on a failed read: `registration`, `schemeBreaks`,
`retiredSchemes`, `LoadAddresses`, `LoadPubKey`, `RegistrationRecord`, `IsRegisteredUnder`,
`BoundElsewhereAsOf`, `SecondFactorKeysAsOf`, `HasKeySurvivingBreakAt`, `HasOperatorKeysAsOf` and the
`*AsOf` readers built on them read through `database.GetOptional` (found / not found / error) and
return the error, wrapped in one sentinel `pubkeys.ErrRegistryRead`. "Not found" stays an answer
(genesis and fresh identities depend on it). A registration record that exists but cannot be decoded
is an error, no longer "genesis key, never voidable". Callers that used `err == nil` as "has keys"
are rewritten to the three-way result.

**Writers.** `RecordSchemeBreak`, `RecordRetiredScheme`, the `Drop*Above` pair, `registerPubKey` and
`removeFromKeyList` read before they write; on a read error they write NOTHING and return the error
(today they rewrite the record from an empty read, losing earlier entries), and tell "not found" from
an error by the three-way result, not by the text "key not found". In block application that error is
the local fault below; in a rewind, a failure after the loads is fatal as every such failure already
is.

**Transport.** Inside `pubkeys` errors are returned. The verification code (`Verify`, `VerifyAsOf`,
`VerifyNonce*`, proof and attestation authentication, quorum checks) turns a registry read error into
the existing `stateDB.StorageError` panic, so their bool results keep meaning "the signature/rule
holds". Every ENTRY POINT that reaches them runs under one helper, `blocks.GuardLocalFault(func())
error` (recover of that panic only), and handles its error as listed. A missed entry point is a crash
on a disk fault (fail-stop), never a wrong verdict.

| Entry point | On a local fault |
|---|---|
| `CheckBlockAndTransferFunds`, RPC view (recover exists) | as stage 2D: not applied, state to parent, nobody judged |
| live `bl` handler `CheckBaseBlock`, sync verify pass, sync batch application | block left unjudged, peer not charged, retried by the normal paths |
| nonce receipt (`VerifyNonce`, `ProofCounts`) | nonce dropped, sender not charged, replay slot not taken |
| `admitToPool`, `admitSolicited`, `intrinsicVerifyFailure`, the `bx` goroutine | `refusedLocalFault` / body stored as provisional (section 6), source not charged |
| fork gate, `linkedHeader`, `verifiedAheadTop` | refusal on our state (`forkRefused`), nothing armed |
| producer filters, `PruneDead*`, `AuthorizedOracleProofs/Attestations` | item held back, not evicted |
| `services.SigningSlot`, nonce creation, block creation | nothing signed this round, logged at most once a minute |
| RPC `PUBA` and other key answers | error reply, never "no keys" |
| `cmd/registerPubKey` | stops with the error |

**Test seam.** `database` gets a test-only read-fault hook (fail reads of a given 2-byte prefix); the
concrete `*BlockchainDB` stays. Tests: for each reader family, with the fault on, a block signed by a
VOIDED key and a block signed by a valid key both end as a local fault with state at the parent, no
bad-block mark and no penalty; pool admission answers `refusedLocalFault`; a nonce is dropped without
charge; each writer leaves its record byte-identical.

### 2. A refused reset after a state-changing application stops the node (X-4)

`ResetAccountsAndBlocksSync*` gains a bool result (it returns nothing today): false when the rewind
was refused, which happens only before it touches anything. Callers:
- the failed application had ALREADY CHANGED state (`CheckBlockAndTransferFunds` reports whether it
  passed its first mutation; a failure at the header-signature or state-root step has not), in
  `nonceService.applyLiveBlock`, the sync batch application, and kept-suffix re-application
  (`forkSuffix.go`, a failed kept block): `services.StateResetFatal(height, reason)` - `FATAL: the
  state could not be reset to height N after a failed block: <reason>` + `blocks.EVMStateFatalStep`,
  exit as `EVMStateFatal`, nothing persisted first;
- state intact (`RewindForFork`, the sync fork sites, an application that failed before mutating):
  no stop - the refusal is logged and the caller abandons what it was doing, as today.
So a peer cannot stop a node: it would need a block that passes every check up to the first mutation
and then fails, on a node whose own disk read fails in the same moment.

Tests: reset seam forced to refuse - a block failing after mutation ends in the fatal hook and writes
no persist point; a block failing at the signature step, and a refused `RewindForFork`, do not.

### 3. No own production while a fork rewind is being adopted (DEVNET-02)

`services.RewindForFork` records a hold (memory only): `required` = the height the adopted branch must
pass (the kept record's), `until` = now + `common.CatchUpGrace` (20 s). `ProducerMayTry` - the single
entry of production - answers false while the hold stands, and the node sends no own nonce. Each
block of the adopted branch applied renews `until`; the hold ends when our height reaches `required`,
when `until` passes without progress, when 2 minutes have passed since the rewind, or when the kept
suffix is restored or dropped. No deadlock: the equal-height order is total, so the branch's winner
never rewinds and never holds, and every hold is time-bounded.

Tests: after `RewindForFork` production is refused; a block of the branch renews the hold; reaching
`required` ends it; without progress it ends after the grace; the 2-minute cap; a restore clears it.

### 4. Lottery evidence counts only what was authenticated (DELTA-03)

`blocks.CheckLottery` is consensus code and is NOT changed. `linkedHeader` (also behind
`verifiedAheadTop` and the branch comparison) uses a separate, node-local judgement:
1. recompute the header's `BodyHash` from the body it was given (a relay cannot alter the lists);
2. check the lottery counting NO attestations and NO fresh nonces among the embedded proofs; if it
   holds, the header is linked at no further cost;
3. otherwise authenticate the attestations and the fresh nonces as of our registry and the staking
   snapshot near the header's parent and count only those that pass; what cannot be authenticated on
   our state counts as 0.
`competingBlockValidOn` already authenticates signatures through `CheckBaseBlock`; it gains the
attester authorisation on the staking snapshot of index-1 (`StakingSnapshot` learns to answer it); a
failure there is a refusal on our state (`forkRefused`, not charged).

Consequence, accepted: a node whose registry or snapshot cannot authenticate a branch's attesters
does not link that branch's bonus-dependent headers - it follows through the h+1 fallback (about one
block per 15 s per peer) and cannot adopt that branch as a FORK until it can judge it. Never wrong,
sometimes slower.

Tests: an eligible producer's header winning only through unsigned attestations (and one through a
forged fresh nonce) is not linked, arms no verified-ahead record, adds nothing to a branch; with
authentic ones it is linked; a header winning without the bonus is linked without any attestation
check (counter of authentications stays 0); an altered body list is refused.

### 5. The live path judges signature AND producer before applying (COORD-02)

`BaseHeader.Verify` checks the signature against the key of the header's own `OperatorAccount`, and
the lottery does not name the operator - so a signature check alone lets any registered key pass. In
the nonce service's live path, after `CheckBaseBlock` and before `applyLiveBlock`, the node therefore
checks, on the live state (= the parent: the live path already refuses a block not built on our tip):
the producer is eligible for its delegated account at this height with matured stake
(`IsTop128StakingNode`, `ProducerStakeMatured`, the operator named is `OperatorAt`), then the header
signature as of the parent. A failure refuses the block without a state reset and charges the sender
once. A read error is section 1's local fault. Batched sync is unchanged.

Tests: a lottery-valid block for a real producer's second signed by (a) a forged signature, (b) a
valid signature of another registered key naming itself operator - both refused, reset seam count 0,
sender charged; the genuine block applies.

### 6. Provisional sync bodies (CRYPTOIMPL-03; sync path only)

A requested `bx` body that fails `Verify` on the current state is stored as PROVISIONAL: a set of
hashes bounded like the expectations it comes from (the run's `MaxBatchBodies()`, plus one header per
fallback slot), dropped with the body's solicited record.
- A provisional body is never served to others (`st`, `bt`) and never enters a pool.
- A later copy that verifies replaces it and ends the provisional state; one that does not is ignored.
- Block application reports a transaction-signature failure as a typed error carrying the hash. If
  that hash is provisional: its D0 body is deleted WITHOUT the move to the bad-transaction DB and
  WITHOUT a ban count for the hash (today each round pushes the genuine transaction toward a pool
  ban), the bad-DB fallback load must not hand the same bytes back, the expectation is re-armed and
  the hash is requested again, from another connected peer when there is one. The block is retried
  when the body arrives; the peer that served the block is not charged for this failure.
- The supplier is charged only when `intrinsicVerifyFailure` says the body is bad by itself (hash or
  shape); a signature we could not judge when it arrived is not charged - an honest relay cannot
  judge it either.

Tests: A answers with a bad-signature body under a genuine hash; the block fails; the body is gone,
the hash carries no ban count, is not in the bad DB, is requested from B; B's body applies the block;
a body failing `Verify` only because its sender's key registers earlier in the batch stays and
applies; a provisional body is not served.

### 7. Sending: one queue and one sender per connection (NETWORK-03)

`LoopSend` no longer writes: it snapshots the targets as today and enqueues. Each CONNECTION OBJECT
(not map key - connections are rekeyed without closing) owns a sender goroutine and a queue. A frame
is encoded once and shared by the queues it sits in. Bounds: per connection 64 frames and one frame
cap of the topic in bytes; per topic, 8 frame caps of distinct frames queued in total (sync and
transactions: 16 MB caps, so at most 128 MB per topic). A frame that does not fit is dropped for that
peer, counted, logged at most once a minute per peer. Write deadline unchanged (size-based), now per
peer. A failed write, `BanIP`, handle eviction, replacement of the connection and listener shutdown
all stop the sender and free its queue. `SendChannelCongested`, which `st`/`bt` use to skip an answer,
reads the REQUESTER's queue (above half its bound) instead of the global channel.

Tests: one peer never drains - the others receive a broadcast within the deadline, the stalled queue
stops at its bound, its connection closes at the deadline; goroutine count returns after close, ban
and eviction; the per-topic byte budget holds with 70 stalled connections; `st` skips for a congested
requester.

### 8. Connection accounting and cheap-work limits

- **X-1.** Evicting a peer handle - per-IP and global eviction alike - closes every connection held
  under it and stops its sender, after `handleMutex` is released (no liveness test inside
  `HandleForPeer`: that would invert the PeersMutex -> handleMutex order).
- **X-2.** The `sh` handler reads the indices, checks the request and only then decodes the headers.
  An unsolicited batch is dropped without a charge (honest answers arrive after the request's TTL).
- **NETWORK-04.** On the self-nonce topic the handshake's node id must be our own, else the
  connection is closed; `BanIP` closes self-nonce connections too. No bind change (NAT, hairpin).
- **NETWORK-05.** A frame an accepted connection has STARTED must complete within the size-based
  deadline. No idle close: an accepted link that never sends is our send leg to that peer.
- **NETWORK-06.** Ban time doubles per repeated ban of an IP from 60 s up to 1 h and halves per
  ban-free hour; at most 4096 IPs tracked (oldest out). Operator-chosen sources
  (`tcpip.IsOperatorChosenSource`) keep the flat 60 s; `WHITELIST_IP` stays exempt.
- **LEDGER-08.** Per source, at most 2 x `MaxTransactionsPerBlock` signature verifications of gossiped
  transactions per 10 s, counted after de-duplication (known hashes cost nothing); past it the rest
  of the frame is dropped unverified, no penalty. Solicited bodies are outside it.
- **NETWORK-02 residual.** An `st`/`bt` request naming more than `MaxTransactionsPerBlock` hashes is
  answered for the first that many and charges its peer once (honest requests name one block's list,
  `bt` chunks of 500).

Each bullet gets a test of its bound and of the honest case next to it.

## Tasks

1a pubkeys readers, writers, fault seam. 1b consensus callers and recover points. 1c pool, nonce,
sync, RPC, signing callers. 2 sections 2 and 3. 3 section 4. 4 section 5. 5 section 6. 6 section 7.
7 X-1, NETWORK-04/05/06. 8 X-2, LEDGER-08, residual. 9 CLAUDE.md and the verification table. Final
whole-branch review; a 3-node Docker run is recommended before the testnet is upgraded.

## Left to the builder

Names of new functions and files; the queue type; how `CheckBlockAndTransferFunds` reports "mutated";
test fixtures (`internal/wiredchain` exists).

## Rollout

No genesis, no wire change. Nodes upgrade one at a time. New operator-visible behaviour: the FATAL of
section 2 (restart; if it repeats, `go run ./cmd/checkEVMState`); bans that grow with repetition.

## Changes after the builder check

Section 1: error transport by panic with enumerated recover points; writers; more readers; test seam.
Section 2: fatal only after a state-changing application. Section 3: hold until the branch passes the
required height, renewed by progress, 2-minute cap. Section 4: `CheckLottery` untouched, zero-bonus
check first, body hash recomputed, fresh nonces included. Section 5: producer eligibility added.
Section 6: no supplier charge for an unjudgeable signature, provisional bodies never served, no ban
count. Section 7: smaller bounds, shared frames, senders keyed by connection, congestion signal.
Section 8: no idle close, no per-IP assembler cap, self-nonce by node id, no charge for unsolicited
`sh`, eviction closes instead of refusing, operator-chosen sources exempt from escalation.

## Changes during implementation

Controller rulings R1-R24 and the final review's fix wave (ledger `.superpowers/sdd/2026-12-07-stage3a-node-safety/progress.md`)
that change or complete the sections above; the code at the end of the branch is the authority.

- **Section 1.** R12: a registry read fault that persists through the reset to the parent ends in the
  rewind's existing fatal stop (`UnregisterPubKeysAboveHeight` checks `pubkeys.SchemeRecordsReadable`
  before dropping anything), one message - the undo cannot be done without the read. R2: nonce receipt
  evaluates `ProofCounts` before the replay slot is claimed, so a fault leaves neither hash nor slot.
  A record that exists and does not decode is an error too (`PR` not 8/9 bytes or mask outside 1..3,
  `PB` not a multiple of 9, a key list not a multiple of 21). The `bx` row of the table: a fault is
  stored provisional (section 6). Final review I-1: block application writes the registry before the
  block and its persist point, so a fatal stop in between (a failed persist, `StateResetFatal`, the
  rewind's stop of R12) left records of a block never stored, which no rewind removes when the tip is
  consistent. Start-up now undoes every registry record above the height it continues from (every
  outcome) in one sweep of the `PJ` journal (`services.undoRegistryAbove`), before anything reads the
  registry, and stops (`errRegistryRollback`) if it cannot.
- **Section 2.** R3: everything after `VerifyStateRoot` passes counts as "state changed"
  (`blocks.ErrNothingApplied` / `blocks.StateChanged`); the reset answers false only for a refusal
  before it touched anything.
- **Section 3.** R4: the hold sits in `mayEmitNonce` as well as `ProducerMayTry`, so own attestations
  stop too. Progress is seen when the hold is asked (about once a second), bounded by the cap.
- **Section 4.** R13: the evidence rule also covers the fork gate's own competing block -
  `competingBlockValidOn` runs `CheckLotteryEvidence` (under `GuardLocalFault`; a failure is
  `forkRefused`, not charged); "the gate already authenticates through `CheckBaseBlock`" was incomplete,
  since fresh nonces in `OracleProofs` are authorised only in `VerifyStakeDependent`. R14: the evidence
  reads the registry as of min(parent height, our height) and verifies under the judged block's own
  scheme names (with the parent's pause flags), as consensus does. A fresh nonce in `OracleProofs` is
  authorised by `IsTop128StakingNode` on the snapshot (the rule of `AuthorizeOracleProofSigners`), an
  attestation by `IsAttester`; only the first fresh nonce per delegated account is judged. R23 (final
  review I-3): the gate refuses on A4 only when the staking snapshot it read is at the parent's height;
  on an older one (up to `MinNumberOfBlocksInStake` below) the evidence rule judges alone - an attester
  whose role changed in the gap made an honest competing block unadoptable for good.
- **Section 5.** R5: the live precheck checks only the four facts named (eligibility, matured stake,
  operator, signature). R16: the header signature is checked FIRST and its failure is charged directly,
  with no state-root computation. R15: a producer refusal is charged only when the block's declared
  state root matches ours; another root is refused uncharged with a once-a-minute `WARNING:` (our state
  may have diverged). An unreadable tip scheme configuration is a local fault.
- **Section 6.** R6 as amended by R17: a full provisional share stores nothing and re-arms the
  expectation; the supplier's address is recorded with the mark and excluded from the re-request, which
  goes, in turn, to the other sync peers ahead (not the highest claim), falling back to the batch's
  server. The set has two shares: `MaxBatchBodies()` reserved for the verified run (105,000) and
  `maxFallbackClocks()` x `MaxTransactionsPerBlock` for the fallback slots (1,400,000), so fallback
  traffic cannot take a run place. The supplier charge uses a narrower predicate than gossip's,
  `intrinsicBodyFailure` (hash/body mismatch, a signature shorter than 2 bytes, a bad proof of
  possession): `intrinsicVerifyFailure` would charge honest relays whose bodies' keys register earlier
  in the same batch. R7: such a body charges its sender once per frame. Live blocks treat a provisional
  body as absent and fetch it with `st` before trying the block. The first stored provisional copy
  stands; D0 operations that must agree with a mark run under a per-hash stripe.
- **Section 7.** R18: a frame of at most 16 KiB encoded bypasses the per-connection byte bound and the
  per-topic budget (only the 64-frame count applies); below the encryption every raw write must finish
  within 10 s (`writeStallTimeout`). R19: after a 10 s grace from its first byte a frame must keep
  16 KiB/s on average (`writeMinRate`). Corrected figure: records are 16 KiB, so the stall check alone
  guarantees about 1.6 KiB/s (one record per 10 s), not the 6.4 KiB/s first stated; the rate check is
  what bounds a trickler. R10: the global send channels stay; `SendChannelCongested` takes the
  requester's address and reads that requester's queue (a requester with no send path counts as
  congested). Budgets count encoded bytes: the transaction topic's is ~128.5 MiB (its cap is 16 MiB +
  64 KiB), the nonce topics' ~37.7 MiB.
- **Section 8.** X-1: R8 - an evicted handle stays out of reuse until its connections are closed
  (`closingHandles`), no connection registers under a handle no longer its peer's, and eviction takes a
  handle without a registered connection first. NETWORK-04: R20 replaces "`BanIP` closes self-nonce
  connections too" - the node's own self-nonce link is never closed by `BanIP` and a banned source is
  admitted on that topic (blacklist and rate limit still apply), since every self-nonce link is provably
  ours; the id check also runs on our own dial. Under a hairpin NAT that rewrites the source address the
  link R20 protects carries nothing to us; `NODE_IP_SELF_NONCE=127.0.0.1` is still needed there. Final
  review I-2: the self-nonce link is supervised - every 15 s, while no connection to `MyIPSelfNonce` is
  registered and no lifecycle holds its dial, the same subscription a reconnect starts is started again
  (`tcpip.SuperviseSelfNonceLink`), and a self-nonce message with no connection logs one line a minute;
  an outbound loop reading under a key no longer its peer's closes its stream (pointer-checked, no
  penalty). NETWORK-05: the partial-frame deadline is the sender's
  deadline plus max(64 s, half of it) (390 s for 16 MiB), the declared size clamped to the topic cap -
  the sender's bytes may sit in its kernel buffer past its own deadline. NETWORK-06: R9 - a `BanIP`
  while a ban runs neither extends nor escalates it; decay counts from the END of the last ban. R24
  (final review I-4): the connection-RATE ban does not escalate (flat `BannedTimeSeconds`, history
  untouched); every other ban does.
  NETWORK-02 residual: R21 - the cap is the message decoder's existing item cap (more than
  `MaxTransactionsPerBlock` items: dropped whole, sender charged once), not "answer the first 5,000";
  the handler cap stays as a backstop. LEDGER-08: R22 - only pooled and confirmed hashes are "known"; a
  body only in D0 still costs a verification. X-2: the header-request TTL is derived from the transport
  bound, `tcpip.FrameDeliveryBound(MaxMsgSizeSync)` + 1 min = 7.5 min (it was 2 min, shorter than an
  honest large answer under section 7's bounds); the request table holds at most 256 peers, evicting
  peers without a sync connection first.
