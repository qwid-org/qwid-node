# Stage 2C: operators, policies and locks - design

Status: design, awaiting approval (builder check done; its findings are folded in and marked).
Part of stage 2 of the 2026-12-05 audit remediation (2A network binding and 2B keys
are on this branch; 2D EVM follows). Ships with the same new genesis as 2A/2B/2D.
Facts about today's code, with file:line: `2026-12-06-stage2c-recon.md` (same folder).

## Why

The audit left three High findings in the way a delegated account gets its operator
and in governance (GOV-02, GOV-03, GOV-04). Stage 2B found a fourth problem of the
same family: what a forger of a signature scheme does to a victim's account BEFORE
the chain pauses the scheme is undone for keys and commitments, but not for account
policies and stake locks. Stage 1 and the 2B final review parked smaller items that
need the same code. This stage closes them together, because they all change the
staking and account state that the new genesis starts from.

## Goals

1. Nobody becomes the operator of a delegated account at once, or by someone else's
   action: delegators get a day to leave before a new operator produces, votes, sets
   prices and takes its reward share.
2. A block producer cannot choose its lottery ticket or its RANDAO contribution by
   moving operatorship.
3. A scheme forger cannot leave lasting damage through an account policy or a stake
   lock made shortly before the pause.
4. Key-length validity depends only on chain data, never on a node's restart history.
5. A registered key alone cannot make nodes fetch and keep transaction bodies for good.

Non-goals: stake-weighted lottery (FORKCHOICE-03), finality or checkpoints
(FORKCHOICE-02), the earlier-winning-second rule (FORKCHOICE-04), attester economics
(DELTA-02/04/06), unauthenticated attestation bonus in header checks (DELTA-03),
the per-peer send queue (NETWORK-03). They go to stage 3 or stay design decisions.

Anti-goals: a rule that can leave a delegated account, or the chain, without anyone
able to produce; a rule that judges a block differently on two nodes; anything that
makes an honest account wait without a way to see why.

## Decisions the owner made

- Operator change takes effect 8640 blocks (~1 day) after it is recorded; the clock
  restarts when the candidate changes; an operator who withdraws its stake stays the
  operator until the period ends.
- Stake locked by a third party does not count when choosing the operator.
- A new account policy (escrow, multisig) matures like a recovery commitment: one week;
  a block that marks a scheme as broken voids policies not yet matured. Matured
  policies are never touched.
- Locks: no permanent locks; every lock records its sender; a scheme break returns
  locks younger than a week that the broken scheme signed. The longest lock is ~5 years
  (15 768 000 blocks); shipped genesis configs locking for ~31 years get faster
  schedules when the owner regenerates them.
- An account with no operator gets its first one at once - amended in Task 3 fix
  round 1 (controller's ruling): only when it holds no stake besides the candidate's
  own; with other stakers' stake in it the first operator waits the day too. Amended
  in Task 4: "holds" is judged as of the parent block, so a stake someone else places
  in the same block (a front-run) does not delay it. While
  the current operator holds no operational stake (or there is none), a change of
  candidate does not restart the clock.

## Approaches considered

Operator: (a) stored operator with a delayed, recorded change - chosen; (b) keep the
computed operator but require the candidate's stake to be older than D - simpler state,
but an operator's own partial unstake would still hand the account over at once and the
ticket would still depend on a recomputed value; (c) explicit "claim operatorship"
transaction - clearest consent, but a new transaction type and UI for something the
stake flag already expresses.

Policies: (a) maturity before effect - chosen by the owner; (b) retroactive voiding -
must decide the fate of every pending escrow transfer and multisig main and stops the
saleBot; (c) leave.

## Design

### 1. Operator of a delegated account (GOV-02, GOV-03)

State, per delegated account (`StakingAccountsType`), in the state root and snapshots:
`Operator`, `PendingOperator`, `PendingSince` (height), `RandCommit`, `RandCommitHeight`
(the last two move here from the operator's own staking entry).

- **Candidate.** Recomputed for delegated account n at the end of every block that
  applied a stake, unstake, lock or lock-void to n (these triggers only - not rewards,
  not the passing of time; between triggers the recorded values stand, so every node
  and every snapshot agree). The candidate is the operational staker with the largest
  OWN stake - staked balance minus the still-locked remainder of locks whose recorded
  sender is another address - then the earlier `OperationalSince`, then the smaller
  address (today's order). Only the still-locked remainder is foreign: the part of a
  third-party lock already released, and all of it once the lock is fully released,
  counts as the staker's own (the staker could withdraw and re-stake it anyway, and
  must already be flagged operational). One function; the duplicate in
  `GetStakedInDelegatedAccount` goes.
- **Recording.** candidate == `Operator`: pending is cleared. `Operator` is "none"
  (zero address) AND the account held no stake other than the candidate's own entry
  before this block - judged on the parent's state, so stake another address places
  in the same block (a front-run of the candidate's first stake) does not count,
  while stake others held before it does even if they leave in it (Task 4, from the
  Task 3 re-review) - so the largest of the same-block stakers takes a fresh account
  at once; a third-party lock into the candidate's entry counts as that
  entry (a new or fully abandoned account), or the block is the genesis: the candidate
  becomes `Operator` at once, nothing pending - there is nobody to protect. With any
  other staker's stake in the account (delegators, locked or not) the first operator
  is a normal pending change: `ProducerStakeMatured` judges the account's stake, not
  the operator's, so with matured delegator stake an operator taking it at once could
  produce from the next block and command its reward share, proofs and the account's
  whole vote weight (fix round 1, I-1). Otherwise, if the candidate differs from
  `PendingOperator` (or nothing is pending): `PendingOperator` = candidate, and
  `PendingSince` = this height UNLESS a change is already pending and the current
  operator is "none" or holds no operational stake (then the clock keeps running:
  whoever leads when the day ends takes over, so leapfrogging candidates cannot keep a
  departed operator in place, and nobody is operating to be protected). No candidate at
  all is recorded as a pending change to "none"; every reader treats the zero address
  as "no operator".
- **Effect.** `OperatorAt(n, h)`: `PendingOperator` if set and
  `h >= PendingSince + common.OperatorChangeDelayBlocks` (8640), else `Operator`.
  The promotion is written at the END of the block before (height
  `PendingSince + D - 1`, with the other end-of-block maintenance): pending becomes
  current and the account's RANDAO commitment is cleared, so the parent state every
  check of the next block reads is already right (builder check: a promotion at the
  start of the block would leave the pre-application checks on the old operator and
  commitment). The new operator cannot open the old one's commitment; the height is
  fixed a day ahead. Known and accepted: an operator handing over to its own second
  address can choose, once a day, between revealing and not - one bit, like
  withholding a block. The fork gate reads a snapshot up to 36 blocks below the parent
  through `OperatorAt`; a cancellation or restart between snapshot and parent is
  invisible to it - a refusal that is not charged, or an acceptance the full check
  then rejects. Every reader
  of "who operates n" takes the height it asks about: producer eligibility (all three
  checks and the snapshot variant of the fork gate), oracle-proof and attestation
  signers, reward share and attestation payee, key quorums,
  `checkPauseLeavesRegisteredKey`, the nonce service and block creation (for the NEXT
  height), RPC VALS, explorer.
- **Attesters** use the same stored operator and delay (builder's call: one rule).
- **Lottery.** The operator address leaves `NonceMessage`: one ticket per delegated
  account and second.
- **RANDAO.** Commitment and reveal are the delegated account's; rules otherwise as
  today (`RevealDue`, expiry).
- **Scheme break.** A block that marks a scheme as broken restarts the clock of every
  pending operator change (`PendingSince` = that height): a stake a forger placed gets
  no head start over the owners' reaction.
- **Genesis.** `Operator` is the candidate of the genesis staking allocation, effective
  from height 0; nothing pending.
- **Local guard.** `checkOperatorIntent` stays (a node refuses to relay a local
  operational stake into another account than its own); its text describes the delay.
- Reward share of a new operator is not capped: the day's notice is the protection.

### 2. Staking check items parked in stage 1

- The in-block staking copy is keyed by (address, delegated account); the minima are
  computed from the copy once (today the parent's staked balance is counted twice);
  the fee is judged against the running in-block balance.
- Pool: a sender's pending spend counts `TxSpend` = max(fee+amount, 0) per
  transaction: a release (unstake, reward withdrawal; negative amount) pays its
  fee out of what it releases and is never a credit against other spends.
- Tests: second cancellation of one escrow transfer at block application; the escrow
  pool reloaded after a restart equals the continuous node's. If it does not, the
  reload is fixed in this stage, as a consensus change if the settlement set is
  affected (builder's call: the new genesis makes it free now and expensive later).
- Existing tests that lock with release 0 are rewritten.

### 3. Key length from chain data (GOV-04)

A key's length is valid when it is the length of the scheme in its slot as of the
parent block. The process-wide "old configuration" leaves every consensus path
(`Verify`, recovery reveal, key storage at block application). No grace window for a
superseded scheme's keys (builder's call: pools are flushed on a scheme change anyway,
and an address reveal's old key has its own scheme check). The key's slot is told by its length against the parent's
schemes, so the two slots never run schemes of one public-key length: genesis
refuses such defaults and a replacement with the other slot's key length is
refused (fix round 1).

### 4. Account policies mature (policy lock)

- A policy transaction (self-addressed, escrow delay or multisig fields) records the
  policy as PENDING on the account with its height, in separate pending fields. At the
  end of the block `RecoveryCommitMaturityBlocks` (60480, one week) later it is moved
  into the fields in force (builder check: a lazily read policy would change about
  forty readers and every client; an eager move leaves them reading the fields they
  read today). Until then the account is a plain account. A transfer of that account
  still pooled when the policy matures has no hold fee and is dropped by the existing
  rules; wallets warn about it.
- A newer policy transaction replaces the pending one and restarts the week. A
  self-addressed transaction with amount 0, no key, no lock or policy fields and
  OptData exactly `common.PolicyCancelMarker` cancels it (with nothing pending: no
  effect, fee paid). The marker differs from the escrow-cancellation prefix.
- A block that marks a scheme as broken voids every pending policy (beside
  `VoidPendingRecoveryCommits`) and promotes none - amended in Task 6 fix round 1
  (controller's ruling): also a policy whose last waiting block is the break block
  is voided, the boundary of recovery commitments (a commitment recorded at the same
  height is voided) and of pending operator changes (restarted, not promoted, at the
  end of the break block). A policy that took force at the end of an earlier block
  stays one-way and untouched, as today.
- Policy fields on a staking transaction are refused (a policy rides only on its own
  transaction).
- Genesis may set a policy: the policy fields a genesis transaction already carries
  (`escrow_transactions_delay`, `multi_sign_*`, ignored today) apply to its RECIPIENT,
  in force from height 0. This is how a sale hot
  account is an escrow account on the first day of a new chain.
- saleBot: its start-up check reads the policy in force and, when the policy is still
  pending, says at which height it matures.
- Wallet UIs show a pending policy with its maturity height and offer the cancel.

### 5. Locks

- `LockedAmount > 0` requires `ReleasePerBlock > 0` and full release within
  `common.MaxLockBlocks` (15 768 000 blocks, ~5 years; owner's decision):
  `ReleasePerBlock >= ceil(LockedAmount / MaxLockBlocks)`. A validity rule from genesis,
  genesis allocations included; the empty 0/0 slot genesis writes stays valid.
- The remaining locked amount saturates: 0 once the lock's age reaches
  `ceil(LockedAmount / ReleasePerBlock)` (builder check: today's
  `LockedAmount - age * ReleasePerBlock` overflows int64 for a large fast lock after
  about a day and can read as locked again).
- Every lock records its sender and a slot MASK, beside the existing `LockedInitBlock`:
  the slot of the signature that made it, plus the slots the signing key itself
  inherits while it is young and voidable (the mask 2B computes for key registrations) -
  otherwise a lock signed by a key the forger planted survives the break that voids the
  key. In the state root.
- Genesis locks (staking allocation and genesis transactions) belong to the staker
  itself - they count as its own stake for the operator ranking - and carry mask 0:
  never voided.
- A block that marks slot s as broken voids every lock made by a signature of slot s
  less than `RecoveryCommitMaturityBlocks` before it: the still-locked remainder of a
  third-party lock leaves the recipient's stake and returns to the sender's balance; a
  lock in the sender's own stake is simply unlocked (the coins stay staked and can be
  unstaked). What a lock already released is not taken back. The staking totals,
  `StakeChangedAt` and the operator candidate are updated as for an unstake; the
  returned part is taken out of the lock's own deposit in the staking details (its
  height's positive deposit, or the folded aggregate), not recorded as a withdrawal,
  so the account's matured stake is exactly what it would be had that part never been
  deposited (fix round 1: otherwise an outsider's lock made just before a break pushes
  the account under the matured minimum for `MinNumberOfBlocksInStake` blocks after
  it, at no cost). A genuine third-party lock - a vesting grant, say - made within a
  week before a break returns its unreleased part to the grantor too (Task 10 shows
  this in wallets).
- The escrow/multisig rule (`LockRefusal`) is unchanged.

### 6. Sync: bodies only for verified headers; D0 does not grow (node-local)

- Bodies are requested only for the headers of the run that passes `linkedHeader`
  (signature, link, lottery, eligible producer) and the 5000-hash / no-duplicate rule.
  When eligibility changes inside a batch the run stops there, the prefix applies and
  the next round continues - at most one extra round. The FIRST header above our tip
  is always requested on the signature-and-link check alone, as today (builder check:
  with no staking snapshot near the tip, or one that ranks producers differently, that
  header could fail the eligibility check for an honest reason, nothing would apply and
  the node would wait for ever). So a registered key can still make a node fetch one
  block's bodies per round - swept as below - instead of twenty-one.
- Every solicited body - verified, failed, or unverifiable (sender's key unknown) - is
  released to the sweep for the expectation window, renewed while its batch is being
  fetched; inclusion in a block ends it. A body the pool evicts at admission no longer
  cancels that release.
- Start-up sweeps D0 of bodies that are neither stored as confirmed transactions (`TT`,
  which the kept fork suffix relies on) nor in a pool, after the escrow and multisig
  pools are reloaded.
- The expected and missing-transaction sets are capped (one batch: 21 x 5000 hashes).
- `st` no longer serves BadTransactionDB.
- Fix round 1 (task 9 review): the first header's (fallback) expectations are held per
  connected sync peer - one header (<= 5000 hashes) at a time, replaced by that peer's
  next fallback header (ending the sweep window of the old header's bodies no other
  expectation holds), dropped when the peer disconnects - apart from the run's capped
  set, which fallback hashes never refuse or evict; the missing-transaction bookkeeping
  is split alike. A solicited body is renewed only while an expected header (run or the
  sender's fallback slot) lists it, and never past 3 expectation windows (30 min) after
  it was first stored. The sync loop sweeps released bodies at most once a minute under
  `common.BlockMutex`, not while a block batch is open. A header whose hash list breaks
  the 5000 / no-duplicate rule charges its peer once. A batch with nothing missing clears
  only its own bookkeeping. Accepted: the main pool is not persisted, so the start-up
  sweep deletes the bodies of pre-restart pending transactions.
- Fix round 2: the slot is per source IP (all node ids and connections of one IP share
  it). The run's bookkeeping is judged on the run set alone (fallback slots never keep
  run entries alive) and an applied block's entries are dropped at once. Ending a
  replaced slot's windows touches only bodies first stored for that slot and claimed by
  nothing since (no run header, no live request). The hard lifetime counts from the
  first store. A complete fallback header is not cut for want of a slot. (Its bound of
  1,285,000 bodies per source IP is replaced by fix round 3's.)
- Fix round 3: a source IP's slot takes a DIFFERENT header at most once per 15 s while
  our tip is unchanged (`fallbackReplaceInterval`); a tip change lets the next header in
  at once, the same header re-sent is a renewal, an empty or lapsed slot takes its first
  header, and an early different header is ignored without penalty (not registered, not
  requested). Every tip move comes with a sweep, so between two sweeps (at most a minute
  apart) a slot takes at most 1 + 60/15 = 5 headers. Bound per source IP: the live
  header and the 5 taken, 6 x 5000 = 30,000 bodies, the replaced ones gone at the next
  sweep.
- Fix round 4: the 15 s record (header, tip as height and hash, since) is the source
  IP's and outlives its slot - a reconnect does not reset it; records expire 15 s after
  their header was taken unless the IP holds a slot, at most 4 x (64 + 6) = 280 stand.
  A fallback request record throttles header requests to its own peer only (the run's
  count no longer includes it) and goes when its slot is replaced, refused, dropped or
  its block applies. (Its global bound of 70 x 30,000 = 2,100,000 assumed stable source
  IPs; the final fix wave replaces it.)
- Final fix wave (task 9 a-e): the record cap is computed when used,
  `maxFallbackClocks()` = 4 x (`MaxInboundConnectionsPerTopic` + `MaxPeersConnected`),
  since genesis sets `MaxPeersConnected` after package initialisation. Sources the
  operator chose (`tcpip.IsOperatorChosenSource`: `WHITELIST_IP`, the CLI peer
  arguments, peers with an outbound sync connection) are exempt, so records number at
  most `maxFallbackClocks()` + E, E = outbound sync peers + `WHITELIST_IP` addresses +
  CLI peers. A refusal for the cap is logged as such. Global bound, whatever the churn
  of source IPs: every header a slot takes needs a record and a record takes a
  different header at most once per 15 s while our tip stands still, so between two
  sweeps at most (2 + `PeriodicSweepInterval` / 15 s) x `MaxTransactionsPerBlock` x
  (`maxFallbackClocks()` + E) fallback bodies are stored (per record its standing header
  and the 1 + 60/15 = 5 taken): 6 x 5000 x 280 = 8,400,000 with E = 0. The hard
  lifetime of a solicited body counts from its first store.
- Carry-over item 1: a live block held until its second (`liveAdoption`) keeps its
  bodies from the sweep (`HoldBodies`) until 30 s past that second - only if its hash
  list passes `ValidateBlockTxHashes` (at most 5000, none twice), at most 4 x 5000
  hashes held in all (beyond that a new block's bodies are left to the sweep, as
  before). A hash already held does not count against the bound. Its record keeps the
  time of the first hold: a later block listing the same hash (the next honest block,
  when a held one never applied) may move the deadline forward, never past first hold +
  `heldBodyMaxLifetime` (2 minutes), an expired record not yet swept included; a record
  leaves only at a sweep, after its body was dealt with. So re-sent blocks keep a body
  at most 2 minutes plus one sweep interval.

### 7. Task 0: carried from the 2B final re-review

- I-1: a commitment registration that can no longer verify (its sender is opened and
  the key is not in force for it; or signed by a paused-slot key) is dead: dropped by
  the producer filter and the after-block sweep. Guard tests for both variants.
- I-2: the recovery planner refuses address mode only when the key that would SIGN the
  reveal is of a scheme in force; it prefers an identity key of a retired scheme. An
  opening that would leave the account with only a paused-slot key and an
  unregistrable partner is refused with a pointer to the address reveal.
- I-3: the website keeps a legacy wallet's stored address, marks it incomplete and
  pays nothing until first login, when the file's scheme names differ from the chain's.
- Minors M-1..M-7 and the per-identity key limit in the producer filter, as the recon
  lists; M-9 documented.

## What changes for people

- Delegators: a new operator is announced a day ahead (VALS, explorer).
- Operators: taking over an account takes a day; leaving keeps you operator for a day.
- A new escrow or multisig account works after a week; the UI shows the height.
- Lock forms require a release rate; "locked forever" is gone.
- Chain owner: genesis configs may set policies for accounts; every lock in a genesis
  allocation needs a release rate.

## Left to the builder

Field encodings and marshal order; where the per-block operator recording hooks in;
how pending policies are stored (mirror pending commitments); the cancel marker's
bytes; how clients display the new fields; test fixtures.

## Risks and limits

- A delegated account whose operator left and has no candidate for a day is produced
  for by an operator without stake. Accepted (owner's decision 1).
- A forger of a scheme can still stake a victim's coins UNLOCKED; the victim unstakes
  after the pacing period.
- Voiding locks at a break walks every staking entry once: a rare block does more work.
- New escrow accounts on a running chain wait a week; only genesis is immediate.
