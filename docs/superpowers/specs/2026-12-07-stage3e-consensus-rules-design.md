# Stage 3E: consensus rules bundle - design

Status: design, awaiting approval (builder check done: `2026-12-07-stage3e-builder-check.md`)
Date: 2026-12-07
Base: dev 80c8fa1 (stage 3B merged)
Facts: `docs/superpowers/specs/2026-12-07-stage3e-recon.md` (file:line for the code statements below;
"recon N" names its item N)

## Intent

Close the open audit rows that need a change of block or transaction validity: attestation farming and
the attestation bonus (DELTA-02, DELTA-04), a matured-stake defect found on the way (section 0), the
difficulty controller (DEVNET-05, DEVNET-02), signature encodings (CRYPTOIMPL-02), spacing of spare
replacements (KEYS-10 part 2), the opening-then-reveal pair (KEYS-08 residual), initcode (EVM-09 part),
compiled constants outside the network identity (DOCS-03, DOCS-01) and two scheme-vote guards that today
are operating rules. Node-local items that touch the same code ride along (DELTA-06, CRYPTOIMPL-04/-05 as
a start-up check). Native state (NETWORK-07) is stage 3F, designed separately, shipped in the same
genesis.

## Rollout (owner's decisions)

- Every rule holds from height 0 of the NEXT genesis. No activation height, no transition code, no
  migration, no dual acceptance. The owner restarts the whole testnet; every node runs the 3E (+3F)
  binary from the first block.
- New genesis per `docs/genesis-procedure.md` (steps 1-4). Reset: the whole chain database (blocks,
  accounts, staking, DEX, EVM store, key registry `PR/PB/PS/PJ` and the new `PC`, pools) and the
  ChainTag (so every signature, recovery secret and RANDAO seed of the old network is void). Survive:
  wallet files, identity addresses (derived from keys), website accounts and their wallets. Every
  non-genesis address opens itself again; commitments, policies, locks and binds exist only if genesis
  sets them. The website's paying wallet is funded and opened again at its (unchanged) address.
- Operators compare `go run ./cmd/genesisTool tag` (step 4) with the SAME release binary: from 3E the
  tag also depends on the binary's protocol constants (section 11), so a differing tag can mean a
  differing build as well as a differing file.
- saleBot: its store pins the old ChainTag (`store.PinChainTag`) and refuses to start; start it on a NEW
  store file (`-store <new file>`, `-start-block` at the sale contract's current block); the old store is
  archived, never edited.
- Genesis parameters (`genesis.json`), all others unchanged:

| field | 3E | testnet value |
|---|---|---|
| `difficulty` | controller start value; load refuses a value outside [500, 12,800] (section 4) | 820 for one validator at launch; 1,280 for 4; 2,000 for 32 |
| `block_time_interval` | controller target T; type int64, load refuses < 1 (`10` marshals the same) | 10 |
| `difficulty_multiplier` | removed (dead, recon 5) | - |
| `difficulty_change` | removed (compiled controller constants) | - |
| `max_transactions_per_block` | removed: compiled 5,000 (section 11, DOCS-01) | - |
| `max_transaction_in_pool` | removed: compiled 50,000 (section 11) | - |
| `attestation_slots` | kept: switch (0 = off) and cap on attestations per block | 254 |
| `attestation_producer_per_mille` | kept | 900 |
| `attestation_bonus_denominator` | removed (bonus is stake-weighted, section 1) | - |
| `min_staking_for_attester` | kept; > 0 when slots > 0 | 100,000,000,000 (1,000 QWD, the owner's choice 2026-12-07) - see below |

  Four removed fields are non-`omitempty` (`difficulty_multiplier`, `difficulty_change`,
  `max_transactions_per_block`, `max_transaction_in_pool`), `attestation_bonus_denominator` is
  `omitempty`; with the protocol digest folded in (section 11) every config's digest changes - intended.
- `min_staking_for_attester` and the first-attester windfall (owner decision 2). The attestation share
  S = 4.14 QWD per block (shipped genesis) is shared pro rata among attester stake E_att, so a lone first
  attester of stake X receives all of it: 4.14 x 8,640 = 35,770 QWD a day, a daily yield of 35,770 / X.
  At X = 10 QWD (today's value) 3,577x a day; 1,000 QWD 35.8x; 10,000 QWD 3.6x; 100,000 QWD 0.36 (36%)
  - about the genesis validator's 37.26 x 8,640 / 1,000,000 = 32% a day. The windfall ends as attester
  stake joins (yield per attester coin S/E_att against the producers' 0.9 R over their stake, so stake
  flows to attesting until E_att is about a ninth of validator stake). The owner set the
  testnet value to 1,000 QWD (2026-12-07; equal to `min_staking_user`, so `blocks.MinOwnStake` asks no
  more of an "Intend to be an Operator" stake than of any stake): a lone first attester of 1,000 QWD
  earns 35.8x its stake a day until others join - accepted. 100,000 QWD would bring that to 36% a day.

## Goals / non-goals / anti-goals

Goals: DELTA-02, DELTA-04, DELTA-06, DEVNET-05, DEVNET-02, CRYPTOIMPL-02, CRYPTOIMPL-04 and -05 (node-local
form), KEYS-10 part 2, KEYS-08 residual, EVM-09 (EIP-3860 and the benchmark), DOCS-03, DOCS-01, the two
vote guards of section 8, and the negative matured stake of section 0.

Non-goals: the native state tree and snapshots (3F); a new block gas limit (the owner sets
`MaxGasUsagePerBlock` after the benchmark); FORKCHOICE-04 (section 3), FORKCHOICE-02/-03, a fee refund,
receive()/fallback on plain transfers (section 12); a suite id inside `ConfigEnc`.

Anti-goals: a rule a producer can break by accident (every rule below has one function called by the
check, the application and the producer); a float anywhere in consensus; a new per-block walk over all
accounts; a rule that reads state the parent's state root, the block or its ancestors' headers do not
commit; a node-local judgement that counts more than the binding rule.

## Approaches considered

1. **Minimal: genesis parameters only** (raise `min_staking_for_attester`, turn attestations off, start
   difficulty 800). Closes nothing structurally: farming cost scales linearly, the 14.3 s mean stays
   (recon 1, 5). Rejected by the owner's D1/D3.
2. **Rules bundle on the existing structures (chosen).** Stake weights from one per-block staking view;
   a difficulty controller fed by one ancestor timestamp; canonical signatures in `wallet.Verify` and a
   fixed-length scheme list; spacing from a registry record of the same kind as `PB`/`PS`; the protocol
   digest folded into the genesis digest. No header or block format change.
3. **New header fields** (a carried EMA or the last four timestamps for the controller, the last scheme
   change height). Avoids ancestor lookups, but changes header bytes, hashes, the explorer and every
   header test; the lookups below are bounded and every path has the ancestors or defers (section 4.2).
   Rejected.

## 0. Matured stake cannot be negative

Defect, live today. `maturedStakeOf` (account/stakeAccount.go:588-602) is, over ALL entries of delegated
account n, `sum(StakedBalance) - sum(positive deposits at heights in the window)`. A third-party lock
(`StakeLockedFor`, stakeAccount.go:233) records its deposit in the RECIPIENT's entry but does not move the
recipient's `LastStakeHeight` (:268-270), so the recipient is not paced. An outsider holding L (>=
`MinStakingUser`) locks L for its own second address B into victim account n with `ReleasePerBlock =
LockedAmount` (allowed: released after one block), and B unstakes it all at the next block (no pacing,
the lock released). B's balance is 0, its deposit L stays in the 36-block window, and n's matured stake
falls by L for 36 BLOCKS. `ProducerStakeMatured` (blocks/lottery.go, also `ProducerEligibleIn` on a
snapshot) then refuses n while its margin over `MinStakingForNode` is below L; `IsAttester` likewise.
The window is counted in blocks: on the shipped testnet (one validator holding exactly 1,000,000 QWD,
margin 0) a 1,000-QWD lock-and-unstake leaves no eligible producer, no block is made, the window never
passes - a permanent halt for two fees. With several validators the attacker repeats it per account
within 36 blocks, reusing L.

Rule (consensus, from genesis). Matured stake is floored PER ENTRY:
`maturedStakeOf(n, h, window) = sum over entries e of max(0, StakedBalance_e - windowDeposits_e)`, with
`windowDeposits_e` exactly what `MaturityWindowDeposits` commits. An entry's own deposits are paced (an
own unstake comes at least 36 blocks after its own last stake, so its deposit has left the window) and
never go below zero; only third-party deposits withdrawn early did, and they now count zero for that
entry without touching the other entries. The single function serves every reader: `ProducerStakeMatured`,
`MaturedStakeInDelegatedAccount`, `StakingSnapshot.MaturedStakeInDelegatedAccount`, `IsAttester`, the
view's m_n (section 1). Inputs unchanged (committed by M9), so the state root is unchanged.

Not in pacing: making a third-party lock move the recipient's `LastStakeHeight` would let anyone stop an
owner from ever unstaking by a lock every 36 blocks - the reason it is exempt today (stakeAccount.go:230).

Guard test: `TestThirdPartyLockUnstakeDoesNotUnmatureAccount` (the sequence above leaves the victim
account's matured stake and `ProducerStakeMatured` unchanged, live and on a snapshot); producer parity
through the same function.

## 1. Attestations by stake (DELTA-02, DELTA-04)

### 1.1 Definitions (all read from the parent's staking state)

For a block B at height h on parent P (height h-1), the per-block staking view (section 2) gives, for
each delegated id n in 1..255, from the staking state after P (the state B's `StateRoot` commits):

- `total_n` = sum of `StakedBalance` over n's entries; `op_n` = `operatorAt(n, h)` (zero = none).
- `validator_n` = `eligibleOperatorOf(n, h)` succeeds (>= `MinStakingForNode`, an operator, rank <= 128;
  the rank compares over all 256 totals, id 0 included, as the code does).
- `m_n` = `maturedStakeOf(n, h-1, MinNumberOfBlocksInStake)` (section 0: >= 0 by construction).
- `attester_n` = not `validator_n`, `op_n` non-zero, `total_n >= MinStakingForAttester` and
  `m_n >= MinStakingForAttester`. `IsAttester(n, a, h)` = `attester_n` and `op_n == a`.
- `E_all` = sum of `m_n` over every n with `validator_n` or `attester_n` (the producer's own included).
- `E_att` = sum of `m_n` over every n with `attester_n`.

Integers: each sum <= `MaxTotalSupply` (2.3e17 < 2^58), int64.

### 1.2 The counting set (DELTA-04; owner decision 1)

`C(B)` = the attestations of B that `ProofCounts(tx, P)` accepts (second-signature rule and the
paused-primary gate, blocks/oracleProofs.go:231). Every attestation of a valid block already passed
A1-A5 and A4 (budget, nonce shape and signature, fresh for (h, P), one per account, not the producer's,
signed by `IsAttester`). An attestation outside C stays valid in its block, is not counted for the bonus
and is not paid. `A` = sum of `m_n` over the accounts of C. ONLY attestations count: validators' fresh
oracle proofs no longer enter the bonus (today `attestationCount` counts them, attestations.go:50) - a
validator coalition sharing its nonces only internally would otherwise buy odds with its stake at no
cost (validators are not paid for attestations).

### 1.3 Bonus

`q = 0` when C is empty or `E_all <= 0`; otherwise `q = min(1000, (A x 1000) / E_all)` (128-bit product,
`math/bits.Mul64`, floor; the division only when `hi < E_all`, else q = 1000). C is a subset of the
attesters and m_n >= 0, so `A <= E_att <= E_all` and the `min` is a guard, not a rule that binds.
`common.AttestationBonusResolution` = 1000 (compiled, section 11).

Lottery: with `e = 1280 - d/10` (d the block's difficulty, Go integer division, unchanged), the ticket
wins iff `num = 0`, or `e >= 0` and `num^10 x 1000^10 <= 2^e x (1000 + q)^10` (`validProofWithAttestations`
with D = 1000, a = q, big.Int as today). q = 0 is today's plain rule; q = 1000 doubles the threshold
(win probability x4/3, recon 1).

### 1.4 Reward (owner decision 2: denominator E_att)

`R = GetReward(supply(P))`, `Pp = R x AttestationProducerPerMille / 1000` (unchanged), `S = R - Pp`.
Each attestation i in C (account n_i, signer s_i) is paid `pay_i = (S x m_{n_i}) / E_att` (128-bit
product, floor). `minted = Pp + sum(pay_i)`; `supply(B) = supply(P) + minted`. `sum(pay_i) <= (S x A) /
E_att <= S`: dust and the share of attester stake that did not attest are not minted. `E_att >=
m_{n_i} >= MinStakingForAttester > 0` whenever C is non-empty. Payment as today:
`distributeReward(n_i, pay_i, s_i, 0, h, false)`; what it cannot pay goes to the producer's share.

The weights are those of 1.1, taken BEFORE the block's transactions apply; payment uses the stored
settlement, never a staking read after the transactions.

### 1.5 Where it is decided; the settlement's path (E6)

The settlement is `AttestationSettlement{q, payees [(n_i, s_i, pay_i)], minted}`. Its path:

| step | function | what it does |
|---|---|---|
| precheck (stateless, batched sync) | `CheckBaseBlock` -> `CheckLottery` | nonce carried; the ticket wins with q = 0 when B carries no attestations (today's rule for plain blocks), with q = 1000 otherwise (necessary for the exact rule, no staking read) |
| binding, before the mutation mark | `checkBlockAndTransferFunds`: after `VerifyStateRoot`, before `*mutating = true` (processBlock.go:1490-1500) | build the view on the parent state; A4 on it; C; the settlement; the exact lottery `CheckLotteryWeighted(B, P, q)` - a failure is `ErrNothingApplied` |
| stake-dependent checks | `checkBlockProducer` -> `VerifyStakeDependent(B, P, view)` | the remaining parent-state checks on the same view (oracle-proof authorisation, price threshold, vote quorums) |
| supply | `CheckBlockTransfers(B, P, tree, onlyCheck, settlement)` | `supply(P) + settlement.minted == supply(B)` (replaces processBlock.go:1094) |
| payment | `ProcessBlockTransfers(B, P, settlement, tree)` -> `processBlockTransfers` -> `payBlockRewards(B, settlement)` | pays `Pp` (with the producer's leftovers) and each `pay_i` (replaces :1189, :1641) |
| genesis | `genesis.go:1000` `ProcessBlockTransfers(genesisBlock, genesisBlock, settlement{minted: reward}, tree)` | no attestations; the producer takes all, as today |
| test chain | `internal/wiredchain/chain.go:334` | supply from `blocks.SettlementFor(nil attestations)` (`MintedReward` is deleted) |
| producer | `ProducerMayTry`, `CreateBlockFromNonceMessage` (blockCreation.go:59-61, :115-125) | view on the tip (= parent); `AuthorizedAttestations` (1.6); `CandidateSettlement(view, lastBlock, h, delegated, atts)`; `WinningSecond(..., q, d)`; supply line from it |
| own candidate check | nonceService/onmessage.go:276 | the exact lottery and `CheckBlockTransfers` with the candidate's settlement |
| live `bl` | `LiveProducerRefusal` | also runs the exact lottery after the producer facts, under ruling R15 (charged only when the declared state root equals ours) |
| evidence (node-local) | `CheckLotteryEvidence` (`linkedHeader`, fork gate) | see below |

`AttestationRewardSplit` and `MintedReward(reward, k)` are deleted.

Evidence (controller decision 5). `CheckLotteryEvidence` counts a bonus only when the staking snapshot
it was given is AT the judged block's parent height (index-1). Then it accumulates, over attestations
only, the `m_n` of those that are authorised (`view.IsAttester`), verify, and pass `ProofCountsAsOf(tx,
P, asOf)` (`ProofCounts` with the registry read as of R14's min(parent, our height)); `q_ev =
min(1000, A_ev x 1000 / E_all(snapshot))`, stopping as soon as the ticket wins. On an older snapshot
(the nearest within `MinNumberOfBlocksInStake` below, ruling R23) it counts q = 0: a header then links
only if its ticket wins without bonus. The evidence stays an under-estimate of the binding rule on the
same parent state. Cost: a node whose snapshots have a gap at index-1 does not link bonus-dependent
headers there and follows through the h+1 fallback (about one block per 15 s per serving peer), as 3A's
known limit (4) already describes; the fork gate refuses (uncharged) such a competing block until a
snapshot at its parent exists. Oracle proofs no longer count in the evidence either.

### 1.6 Producer selection

Of the stored nonces for height h, `AuthorizedAttestations` keeps those the validator rules accept
(verify as of the parent, fresh, not the producer's, one per account, `IsAttester`) AND that
`ProofCounts` accepts, sorts them by `m_n` descending, then delegated id ascending, and takes them in
that order while the count is below `AttestationSlots` and the encoding fits
`MaxAttestationBudgetBytes` (one that does not fit is skipped, the next is tried). Validators accept any
order inside the block.

### 1.7 Numbers and attacks (shipped genesis: one validator of 1,000,000 QWD; R = 41.4 QWD, Pp = 37.26 QWD, S = 4.14 QWD = 414,000,000 base units)

- (i) One party splitting stake over 254 attester accounts of 10 QWD: it receives `4.14 x 2,540 /
  (2,540 + H)` QWD per block (H = other attester stake) - what one 2,540-QWD account would receive, less
  at most 253 base units of rounding. Bonus `q = 2,540,000 / 1,002,540 = 2` (threshold x1.002). Today:
  4.12 QWD per block and the full x2 threshold for the same 2,540 QWD. Splitting gains nothing; while
  H = 0 the first attesters share all of S (rollout: windfall and `min_staking_for_attester`).
- (ii) A producer embedding only its own attesters: pays only them in its blocks (it would pay them
  anyway), loses everyone else's bonus; the others' share is not minted for anybody.
- (iii) A producer withholding a victim's attestation: victim 100,000 QWD of E_att 400,000, E_all
  1,400,000 (all attesting): the victim loses 1.035 QWD of that block; the producer's q falls 285 -> 214
  (threshold x1.285 -> x1.214), about 2.3% fewer wins at that height. Other producers still embed the
  victim. Nobody gains minted value.
- (iv) Stake and odds. Stake enters the lottery today only through eligibility (one ticket per
  delegated account and second; more accounts, more tickets - FORKCHOICE-03). The weighted bonus adds
  one channel: attester stake W withheld from other producers raises its owner's threshold by W/E_all
  relative to theirs; win-probability ratio <= (1 + W/E_all)^0.415. The largest bonus a block can carry
  is `1000 x E_att / E_all` (< 1000: the producer's stake is in E_all, never in A). Withholding costs
  `S x W / E_att` per block produced by others. Example: a second 1M-QWD validator plus 1M QWD of
  attester stake (two accounts under 1M) against one honest 1M validator: E_all 3M, its blocks x1.333,
  honest ones x1.0, odds x1.127, about +3 points of block share = +1.1 QWD per block, against ~1.9 QWD
  per block of forgone attestation pay - a loss. Today 2,540 QWD in 254 accounts buys the x2 threshold;
  under 3E the same odds need attester stake of the order of all eligible stake: no new centralising
  force beyond the account count.
- (v) E cannot move inside a block or between check and application: one view, from the parent's
  staking state, on every apply path; the block's own staking transactions apply after it. The evidence
  paths count a bonus only on the snapshot AT the parent (1.5).
- (vi) Rounding: floors only, product before division, 128-bit intermediates; `sum(pay_i) <= S`;
  `0 <= q <= 1000`.

### 1.8 What else must change

`attestationCount` -> `attestationWeight(view, B, P) (A, C)`; `CandidateAttestationCount` ->
`CandidateSettlement`; `WinningSecond` takes q and d (section 4); `nonceSenderRole` (serviceNonce.go:385)
reads the view; `common.AttestationBonusDenominator`, `minimalHashProof`, `DifficultyMultiplier`,
`DifficultyChange` deleted; `ChainParamsBytes`/`ApplyChainParams` (the RPC `ENCR` tail) carry 24 bytes
(slots, per-mille, attester minimum) - clients and node ship together; `cmd/scanChain` stops reading the
removed field; the attestation log line (processBlock.go:1547) prints C and q;
`docs/SPEC_attestation_difficulty.md` gets a "superseded by stage 3E section 1" header.

## 2. Per-block staking view (DELTA-06, node-local) and stage 3F (NETWORK-07)

`account.DelegatedView` is built once from a `*[256]StakingAccountsType` (the live state under
`StakingRWMutex.RLock`, or a snapshot - `SnapshotView` becomes this type) for a height h: `total`, `op`,
`StakeChangedAt`, `validator` (one sort of the 256 totals, id 0 included, ties by `StakeChangedAt` then
id - the order of `eligibleOperatorOf`'s loop), `m`, `attester`, `E_all`, `E_att`. Every reader of section
1 and `IsTop128StakingNode`, `IsEligibleDelegatedAccount`, `GetStakedInEligibleDelegatedAccounts`,
`stakeAndOperatorOfDelegated` (encryptionVote.go:391) answer from it. Consumers: block application (one
view per block, built before the mutation mark, passed to A4, the settlement, `VerifyStakeDependent`'s
oracle-proof authorisation, price threshold and vote quorums), the producer (one per candidate), the
nonce service (`nonceSenderRole`: a view memoised on (h, staking generation)). The generation is a
counter bumped by every staking mutation under the write lock AND by every wholesale replacement of
`StakingAccounts` (rewind, snapshot load, start-up). Cost: one pass over the staking entries per block
instead of up to ~510 (recon 3: ~0.33 s of scans per block check at 100,000 entries become one, ~1.3 ms).
Verdicts unchanged (parity test).

Stage 3F (own design document, same genesis) replaces the full native snapshots and the O(accounts)
native root sections with a per-key store, an incremental tree and an undo journal, as 2D did for the
EVM. 3E must not conflict with it:

- 3E adds no state, no state-root section and no snapshot format; the state root's section layout is
  3F's. Section 0 changes a reader, not the committed data.
- 3E adds no per-block walk over accounts. The view walks staking entries once per block (replacing
  today's walks); its inputs are per-delegated-account aggregates (total, matured stake per section 0,
  operator fields, `StakeChangedAt`), which 3F keeps O(1)-readable (per entry: balance and the deposits
  by height within the window). The view is built through one constructor so 3F swaps its source.
- The scheme-change record `PC` (section 7) lives in the key registry beside `PB`/`PS`.

## 3. FORKCHOICE-04: not changed

Validators keep accepting any winning second in (parent, now + 15]. Why: no grinding remains (the ticket
is fixed per account and second, GOV-03 closed the operator lever); "first winning second" is ambiguous
while the bonus exists (embedding fewer attestations makes earlier seconds lose, recon 4); an honest
producer offline at its first winning second would lose the height. Section 4 removes recon 4's motive
(i): a block's difficulty no longer depends on its own timestamp; a late second only adds to the 4-interval
windows of the next blocks (bounded: -60 in total for +15 s). Known limit kept: a producer chooses its
timestamp among its winning seconds within the bounds. The weighted bonus does not make a clean definition
possible: the embedded subset still moves the earliest winning second.

## 4. Difficulty controller (DEVNET-05, DEVNET-02)

### 4.1 Rule

T = `BlockTimeInterval` (genesis, int64, >= 1; 10). Compiled: `DifficultyWindow` W = 4, `DifficultyGain`
K = 4, `DifficultyMaxStep` = 120, `MinDifficulty` = 500, `MaxDifficulty` = 12,800. For a block at height h
with parent P (height h-1):

- h = 1 or h = 2: `d_h = d_{h-1}` (block 0's timestamp is the config's date, not a block time).
- h >= 3: `w = min(W, h-2)`; `span = ts(h-1) - ts(h-1-w)` (> 0, timestamps increase from block 1);
  `step = K x (T x w - span) / w` (int64, Go division truncating toward zero);
  `step = clamp(step, -120, +120)`; `d_h = clamp(d_{h-1} + step, 500, 12,800)`.

With W = K = 4, T = 10 the step is `40 - span`: one difficulty unit (0.01 bit of threshold; the lottery
reads d/10, the remainder is carried in d) per second the last four intervals deviate from 40 s. span >=
w, so the step is at most +36; it is clamped only downward (span > 160 s). One value per block, the same
for every second the producer may stamp. 12,800 is the largest d with e >= 0 (the old 0xff00 clamp was
unreachable).

Floor (controller decision 6). `MinDifficulty` = 500: per-account win probability per second
p(500) = 0.237, so "every account wins every second" (p -> 1 below ~d 100: p(100) = 0.75, p(10) = 0.996)
cannot be reached; a lone validator at the floor makes a block every 1/0.237 = 4.2 s on average (one
ticket per account and second, whatever its stake). 500 sits below the one-validator steady band (steady
~816; the floor is hit in 0.01% of blocks, mean unchanged at 10.0 s) - 600 already bit 0.45% of blocks,
and 800 raised a lone validator's mean to 11.3 s. Genesis load refuses `difficulty` outside [500, 12,800]
(Q13). The floor was chosen for T = 10; it is a protocol constant (section 11).

Block 1 (Q13): `validateBlockTimestamp`'s rule 2 (not more than `MaxBlockForwardInTime` ahead of the
clock) applies from height 1 (today it returns for height < 2), so a block 1 stamped in the future cannot
hold block 2 back.

`ValidDifficulty(newD, parentD, anchorTs, h)` checks `newD == d_h` (`anchorTs` = `ts(h-1-w)`).
`WinningSecond(parent, delegated, h, from, to, q, d)` no longer calls `AdjustDifficulty` per second;
the producer computes `NextDifficulty(lastBlock, anchorTs, h)` once per height.

### 4.2 Where the anchor comes from, and deferral on deeper forks (E2)

`blocks.TimeSource` answers `ts(x)` for the heights a judgement needs; a failed read of our storage is a
local fault (`ErrLocalStorage`), never a verdict.

| path | anchor source | can every header be judged? |
|---|---|---|
| live `bl`, own candidate, producer | stored chain | yes (anchor <= h-3, ours) |
| kept-suffix re-application (forkSuffix.go:440) | stored chain (each block stored before the next) | yes |
| sync batch (syncService/onmessage.go:1259) | the batch's earlier blocks, then the stored chain | yes (the batch is consecutive above our block) |
| fork gate `competingBlockValidOn` (fork_verify.go:124) | stored chain: the block sits on our index-1, its anchor is ours | yes |
| `verifiedAheadTop` (starts at h+1 on our block h) | the run, then the stored chain | yes |
| `branchTipFrom`, run that starts at a block whose parent IS our block at its height-1 | the run, then the stored chain | yes |
| `branchTipFrom`, run that starts at a block whose parent is NOT ours (`forkDeeper`, onmessage.go:1010-1026) | the run only | headers at run heights a..a+W (a = the run's first height) cannot: their anchors lie below the run, on THEIR branch |

Deferral. In a run of the last kind, a header whose anchor lies below the run is linked with every
`linkedHeader` check except `ValidDifficulty`, and marked deferred; at most W + 1 = 5 headers (a..a+4)
are. The walk's tip counts them provisionally. `branchEvidence` carries, besides `anchor` and `tip`, the
deferred headers (up to 5, with their timestamps, ~5 x a header). `sendForkHeaderRequest` asks from
`from` <= index-1-... as today; when the answer joins the carried evidence (`case a >= indices[from] && a
<= tip` and `case a == tip+1`, fork_verify.go:315-321), `branchTipFrom` re-runs `ValidDifficulty` (and
the lottery, which depends on d) on each deferred header with the answer's run as `TimeSource`; the
carried tip is taken only up to the last header that passes - one that fails cuts the carried tip below
it (`max(tip, cut)`), and the carried evidence is dropped if the carried anchor itself fails. A header still
undecidable at the join (the answer does not reach W below the anchor) counts as failed.

What deferral lets an attacker do: make a node send ONE fork header request per batch it serves (the
anchor block's own link is already deferred today, `case a == tip+1`); nothing more. Every decision that
moves state uses judged difficulty only: (1) `strongerBranch` takes `peerTip` from the joined evidence,
whose deferred headers were re-judged at the join; (2) the rewind happens only after
`verifyCompetingBlock` returns `forkVerified`, i.e. `CheckBaseBlock` on our index-1 with our stored
anchors; (3) every block of the adopted branch is applied through full `CheckBaseBlock` (the sync batch's
anchors) and `VerifyStakeDependent`. A header with a made-up difficulty therefore fails at (1) or (2) and
the node never rewinds; the kept suffix restores anything a later failure abandons (unchanged).

Guard test: `TestMinorityNodeAdoptsHonestFork3Deep` (two chains split at height x, the minority node at
x+3 receives the majority's batch from x+2 up, goes through `forkDeeper`, the fork request and the join,
re-judges the deferred headers and rewinds to x); `TestDeferredDifficultyNeverRewinds` (the same with a
made-up difficulty in a deferred header: no rewind, nobody charged beyond today's rules).

### 4.3 Achievable distribution and simulation

A ticket is a hash test per (account, second); with one difficulty per block, block times are geometric
(memoryless): median ~0.69 x mean, p90 ~2.30 x mean, p99 ~4.61 x mean - for a 10 s mean about 7 / 23 / 46
s. No controller of the per-block difficulty narrows that; the target is the MEAN.

Simulation (outside the repository; exact per-second win probability from the bit distribution of the
AND of the ticket halves; equal validators, one ticket per second each, instant propagation, no bonus;
25,000 blocks, statistics over the last 20,000; settling = blocks (and seconds) until d first reaches
the new steady mean, median of 40 runs):

| rule | validators | mean | median | p90 | p99 | steady d |
|---|---|---|---|---|---|---|
| today | 1 / 4 / 32 | 14.34 / 14.41 / 14.32 s | 10 s | 32 s | 65 / 65 / 64 s | 943 / 1,423 / 2,140 |
| 3E, floor 0 | 1 / 4 / 32 | 10.00 s | 7 s | 23 s | 48-49 s | 816 / 1,284 / 2,000 |
| 3E, floor 500 | 1 / 4 / 32 | 10.01 / 10.00 / 10.00 s | 7 s | 23 s | 49 / 47 / 49 s | 816 / 1,284 / 2,000 |

| event | today: first-50 mean, settling | 3E: first-50 mean, settling |
|---|---|---|
| half leave (4 -> 2 / 32 -> 16) | 22.8 / 22.4 s; 114 / 132 blocks | 11.3 s; 15 / 14 blocks (~220 s) |
| stake doubles (4 -> 8 / 32 -> 64) | 9.6 / 9.3 s; 104 / 97 blocks | 8.9 s; 23 / 20 blocks |
| 31 of 32 leave | 240.7 s; 222 blocks / 18,305 s | 26.4 s; 16 blocks / 963 s |

Outage and fork churn (multi-winner blocks = blocks whose first winning second has two or more winners -
equal-height competitors; baseline 0% for 1, 3.8% for 4, 5.2% for 32 validators; 30-40 runs):

| scenario | floor 0: min d, extra multi-winner blocks, low-d window | floor 500 |
|---|---|---|
| 32 validators, no block for 1,800 s | 1,524; none; 36 s | the same (floor not reached) |
| 31 of 32 offline for 10 blocks, then back | 894; 8.6; 68 s | the same |
| 10 slow blocks (+200 s each), 1 validator | 0; 0; 48 s | 500; 0; 26 s |
| 10 slow blocks, 4 validators | 0; 17.9; 71 s | 500; 5.2; 56 s |
| 10 slow blocks with 4, then 32 come back | 0; 39.8; 94 s | 500; 26.5; 86 s |

So a churn window remains after a long run of slow blocks followed by many validators: about 26 extra
equal-height races within ~1.5 minutes in the worst scenario (resolved by `BetterAtEqualHeight`, no halt);
the floor removes the "every account wins" regime and roughly a third of the races.

Variants tried: window 1 (grandparent only) with K = 2..4 and max step 40..120 gives a mean of 10.25-10.65 s
(the downward clamp cuts long intervals); K = 8, W = 8 settles in 8-10 blocks but its p99 rises to 53-55 s.

Start value (DEVNET-02): `difficulty` in genesis.json; the steady value is about `820 + 240 x
log2(validators)`. From a start of 820 a larger launch set raises it by at most 36 per block. Testnet: 820.

## 5. Canonical signatures (CRYPTOIMPL-02; controller decision 4)

Fixed-length schemes only. `oqs.FixedLengthSignatureSchemes` is a compiled, sorted list of the liboqs
schemes whose signature always has exactly `length_signature` bytes (liboqs exposes no such property;
`OQS_SIG` has only the maximum). Of the 56 signature schemes of this liboqs build, 54: Dilithium2/3/5,
ML-DSA-44/65/87, Falcon-padded-512 and -1024, the 12 SPHINCS+ variants, MAYO-1/2/3/5, the 18
cross-rsdp/rsdpg variants and the 12 OV variants; `Falcon-512` and `Falcon-1024` (variable length) are
not in it. `checkEncryptionChangeShape` refuses a replacement by a scheme outside the list (producers
included), and genesis refuses default schemes outside it (`genesisSchemesRefusal`). So every scheme in
force has exactly one signature length. The list is in the protocol digest (section 11): adding a scheme
is a deliberate consensus change.

Rule. A QWID signature is `flag || body`. `flag` must be exactly 0x00 (primary slot) or 0x01 (secondary
slot), else the signature is invalid; `len(body)` must equal `length_signature(s)` of the scheme s that
verifies it (the slot's scheme as of the parent; for the address reveal the named retired scheme, which
carries no flag and was itself in the list when it was in force).

One function, `wallet.SignatureEncodingRefusal(sig, sigName, sigName2) error`, applied first in
`wallet.Verify` (wallet.go:1756), and `common.SignatureFlag(sig) (primary, ok bool)` for every reader of
the flag. Sites (all agree): `wallet.Verify` - transactions, validator nonces, oracle proofs, attestations,
headers (`baseBlock.go:220`), the nonce second signature (oracleProofs.go:262, flag 1 only already), the
key-possession proof (keyRegistration.go:66), genesis transactions and header
(`verifyGenesisLegacySignature`), signed RPC requests and the P2P handshake; the address-reveal old
signature (`transactionsDefinition/recovery.go:532`, raw liboqs: the length rule); the flag readers
`common.Signature.Init` (types.go:474: flag >= 2 refused at decode), transaction.go:705 and :1202,
keyRegistration.go:179, recovery.go:272, oracleProofs.go:238/:258, attestations.go:79,
`transactionServices/intrinsic.go:63` (a bad flag or length is an intrinsic failure, charged as today),
`transactionServices/onmessage.go:366` (bx key probe, followed by `wallet.Verify`),
`nonceService/replay.go:105`, `nonceService/onmessage.go:110`, `rpc/server/server.go:400`,
`cmd/registerPubKey`; `message/baseTransactionMessage.go:136` only logs. Effect: a Falcon-padded-512 body
with trailing zeros removed (recon 6) and the 254 alternative flags of a secondary signature are refused;
every signer already produces the canonical form (`wallet.Sign` prepends 0/1, liboqs returns the full
length).

## 6. liboqs pin and known answers (CRYPTOIMPL-04, -05; node-local)

- `oqs.PinnedRelease` = "0.13.0" (the CI pin, .github/workflows/ci.yml:18). At start every binary that
  verifies chain signatures - `cmd/mining`, `cmd/genesisTool`, the wallets (Qt, webui, website),
  `recoverKey`, `saleBot` - parses `oqs.OQSVersion()` (`MAJOR.MINOR.PATCH[-suffix]`): below the pin ->
  refuse to start ("liboqs X is older than the pinned 0.13.0"); the pin with a suffix (this host:
  `0.13.0-dev`) or a newer release -> one `WARNING:` naming both, and the known answers decide.
- Known answers: `crypto/oqs/testdata/kat.json` holds, per scheme of the fixed-length list whose public
  key is at most 64 KiB (the OV variants excluded), a public key, a message and a signature produced by the
  pinned release (generated in CI with `-update-oqs-kat`, like the SMT vectors). The node verifies the
  vectors of both schemes in force at its tip (the defaults without a chain) and that a one-bit-flipped
  signature fails, at start and after applying a block that installs a scheme. A wallet or tool checks
  the schemes its node's `ENCR` names (Q16), not the compiled defaults. A failure stops the process:
  "this liboqs does not implement <scheme> as the pinned release does - install liboqs 0.13.0". A scheme
  without a vector logs a `WARNING:`, and the producer does not propose it (`ownSchemeVotes`).
- Why "warn" for `-dev`: the version string cannot tell a pre-release tree from the release with a
  suffix, while the known answer checks the algorithm itself - the finding (MAYO round 1 vs 2 with equal
  sizes) is caught by the vector, not by the string.
- No suite id in `ConfigEnc` (owner, P6): the 33-byte encoding, the genesis header and vote bytes stay.

## 7. Spacing of spare replacements (KEYS-10 part 2; owner decision 3)

Rule. M = `SchemeChangeSpacingBlocks` = `RecoveryCommitMaturityBlocks` = 60,480. A block at height h that
REPLACES THE SPARE is refused when `c > 0` and `h - c < M`, with `c = pubkeys.LastSchemeChangeAsOf(h-1)`,
the height of the latest scheme change of any slot up to the parent (0 when none; genesis schemes are not
a change). A primary pause, a primary replacement and an un-pause are never spaced.

Why `PB`/`PS` do not suffice. A spare replacement is valid only while the primary is live, so the change
before it is an un-pause (the primary went from paused to live) or an earlier spare replacement; the
un-pause is what must be visible - the mass of new primary keys vouched by the spare (mask 2) after a
primary replacement are registered before the un-pause, so M after it they have matured. `PB` records
breaks (pause of the live primary, spare replacement), `PS` replacements; an un-pause is in neither, and
reading it from the headers is a walk of up to M blocks.

Record. `PC` (new 2-byte registry prefix, one key, like `PB`): entries `height (8) || kind (1)`, ascending;
kind 1 pause of the live primary, 2 replacement of the primary, 3 un-pause of the primary, 4 replacement
of the spare. Built exactly like `PB`/`PS` (E7): written in `applyRecoveryMaintenance` beside
`RecordSchemeBreak`/`RecordRetiredScheme` (blocks/recovery.go:185, :292) for the one slot change
`checkEncryptionSlotChanges` reports; no `PJ` entry; read through `GetOptional` with the `ErrRegistryRead`
rules (a length not a multiple of 9 or a kind outside 1..4 is a read error); included in
`SchemeRecordsReadable`; dropped by height in `trimSchemeRecordsAbove` (blocks/processPubKey.go:607) with
`DropSchemeChangesAbove`, so rewinds and the start-up registry sweep cut it as they cut `PB`/`PS`.

Sites: `checkEncryptionSlotChanges` (the `CheckBaseBlock` precheck - in batched sync the record may miss
changes of earlier batch blocks and then refuses less, never more; binding in `VerifyEncryptionVotes`
after the parent's application), the producer's `EncryptionChangeRefusal` (encryptionVote.go:470) and
`ownSchemeVotes` (blockCreation.go:370). Validators' votes for a spaced replacement stay harmless.

Durations. Broken primary: pause, replacement and un-pause as fast as the quorums allow (unchanged); a
spare replacement afterwards at >= un-pause + M (one week). Two spare replacements: >= M apart. No
deadlock: only one change kind is ever refused, every refusal lapses M blocks after the last change, and
the chain keeps producing meanwhile.

Residual (recon 8): a primary PAUSE within M after a spare replacement still voids the new spare keys
vouched by the primary (mask 1); identities without a matured recovery commitment have no exit for those
keys. Stage 3C's wallet work (a commitment for web and website wallets) removes most of it.

## 8. Scheme-vote guards (in `checkEncryptionChangeShape`, producers included)

For a replacement (`next.SigName != cur.SigName`), besides section 5's fixed-length rule:

- (a) Primary slot, two compiled bounds, consensus constants separate from the P2P ones (E4):
  `length_public_key(next) <= MaxPrimaryPubKeyHandshakeBytes` = 15,131 (msg1: 15-byte prelude, LB of the
  KEM name "ML-KEM-768" 14, LB(pub) 4, nonce 32, LB(kemPub) 4 + 1,184 = pub + 1,253 <= 16,384) and
  `length_public_key(next) + length_signature(next) <= MaxPrimarySchemeHandshakeBytes` = 15,251 (msg2:
  LB(pub) 4, nonce 32, LB(kemCt) 4 + 1,088, LB(sig) 4 + slot byte 1 = pub + sig + 1,133 <= 16,384; msg3
  carries only LB(sig)). Two `tcpip` tests encode msg1 at the first bound and msg2 at the second and
  assert each fits `maxHandshakeFrame`, and one byte more does not: a handshake change that shrinks the
  room fails them. Refused as primary: cross-rsdp-128-fast and every rsdp/rsdpg 192/256 variant; every OV
  variant. (SPHINCS+ 128f, 192s, 192f, 256s and 256f would be too, but no SPHINCS+ name fits a header's
  20-byte scheme field: they are unreachable and left out of the fixed-length list, ruling R9.) The spare is not bounded (the handshake carries only
  slot 1).
- (b) Either slot (E3): refused when `length_public_key(next)` equals that of the REPLACED scheme, of the
  other slot's scheme (today's rule, :166), or of ANY scheme the chain retired as of the parent (the `PS`
  names, lengths from liboqs; a `PS` read fault is a local fault). This makes the stage 2B/3A operating
  rule consensus and closes 3A known limit (5) also for A -> B -> A' chains. Colliding families (same
  public-key length), never a direct or later replacement of one another: Falcon-512 / Falcon-padded-512
  (897); Falcon-1024 / Falcon-padded-1024 (1,793); Dilithium2 / ML-DSA-44 (1,312); Dilithium3 / ML-DSA-65
  (1,952); Dilithium5 / ML-DSA-87 (2,592); SPHINCS+ sha2/shake x f/s per level (32, 48, 64); CROSS per
  family and level, fast/balanced/small (rsdp 77, 115, 153; rsdpg 54, 83, 106); OV-x-pkc / OV-x-pkc-skc
  (43,576, 66,576, 189,232, 446,992). The MAYO variants all differ. Consequence: the Dilithium -> ML-DSA
  step is impossible at that level on a chain that ever used Dilithium; move to another level or family.

## 9. Opening, then address reveal, of one sender (KEYS-08 residual)

Rule. In `checkOneRevealPerIdentity` (processBlock.go:488, called from `judgeBlockTransfers` :806, block
order): remember the senders of commitment registrations (`IsCommitmentRegistration`); an address reveal
(`IsAddressReveal`) whose sender sent one EARLIER in the block is refused. The reverse order stays valid
(`TestRevealFirstBlockStillValid`). Producer: `withoutRevealsOfRegistrants` (processTransaction.go:472)
already holds back such a reveal whatever the order - confirmed - so producers build neither order.

## 10. EVM: EIP-3860 and the worst-case benchmark (EVM-09)

EIP-3860 (consensus) is PORTED - none of it exists here (no gas function, error or parameter;
`params.Rules` hard-codes `IsShanghai: false`, params/config.go:831):
- Add `params.MaxInitCodeSize` = 49,152 (2 x `MaxCodeSize`) and `params.InitCodeWordGas` = 2
  (params/protocol_params.go); `ErrMaxInitCodeSizeExceeded` (core/evm/errors.go); port geth v1.11+
  `gasCreateEip3860` and `gasCreate2Eip3860` into core/evm/gas_table.go (memory gas + 2 x words, CREATE2 also
  the Keccak word gas; a size above 49,152 returns the error - an exceptional halt consuming all gas).
- Wire them unconditionally into the instruction set the chain uses: the `dynamicGas` of CREATE
  (jump_table.go:1012-1018) and CREATE2 (:153-160), NOT behind `IsShanghai`, which stays false.
- A deployment transaction (empty recipient; initcode = `OptData`) with `len(OptData) > 49,152` is
  invalid in `Transaction.Verify` (pool admission, block check, producer filter; intrinsic, charged on
  gossip like an oversized field).
- The top-level word gas `2 x ceil(len(OptData)/32)` goes into the floor only (Q14): `MinGasUsage` of a
  deployment adds it, so `GasUsageEstimate`, the block gas sum, the producer and the wallets follow (check
  = apply = producer). It is not subtracted from `deployGasBudget` (blocks/evaluate.go:694): the
  constructor runs on declared gas less `ImplicitViewReserve()` as today; fee = price x declared gas and
  the floor already charges 100 per OptData byte (the word gas adds at most 3,072).
- `EVMRules` in the protocol list changes (section 11).
- Tests: 49,152 accepted, 49,153 refused (transaction and both opcodes); word gas at 1/32/33 bytes;
  `TestEIP3860WiredWithoutShanghai`.

Benchmark (not consensus): `blocks/aud5_3e_gas_bench_test.go`, `TestWorstCaseBlockSeconds`, runs only with
`QWID_HEAVY_TESTS=1` and not under `-short`. On a RocksDB store in a temp dir (or `QWID_BENCH_DB_DIR` for
a store larger than RAM), the EVM store pre-populated to 10^6 slots, it executes through the block path,
per class, transactions filling `MaxGasUsagePerBlock`: MODEXP (32-byte base/modulus with a 32-byte all-ones
exponent; 1-byte base/modulus; 512-byte modulus; 1,024-byte exponents with small and large operands, odd and
even modulus; the most work at the floor - the shapes and prices of section 13), BN256 pairing, BLAKE2F at
maximum rounds per gas, SHA256/RIPEMD160 over large input, KECCAK256 over 1 MiB memory, cold SLOAD of
distinct slots, SSTORE of new slots with root and persist, CREATE with 49,152-byte initcode, cold
EXTCODESIZE/EXTCODECOPY over many contracts, LOG with maximum data, CALL to cold addresses. It prints CPU
model, cores, GOMAXPROCS and per class gas used, seconds, Mgas/s and seconds per 150M-gas block, notes
that the OS page cache is warm, and fails only when a class uses less than 99% of its target gas.

## 11. Protocol constants in the genesis digest (DOCS-03, DOCS-01)

Rule. `ProtocolConstantsDigest = H( LB("QWID-protocol-v1") || u32BE(n) || LB(line_1) || ... || LB(line_n) )`,
`line_i = "<name>=<value>"` (ASCII), whole `name=value` lines sorted bytewise, values: integers in decimal, strings verbatim,
lists comma-joined in sorted order, scheme configs as lowercase hex of their 33-byte encoding. Then

`GenesisConfigDigest = H( LB("QWID-genesis-v2") || H(canonical JSON of the config, signature blanked) || ProtocolConstantsDigest )`

and `ChainTag = H(LB("QWID-chain-v1") || GenesisConfigDigest)` as before. Computed by
`common.ProtocolConstants() []string` and `common.ProtocolConstantsDigest()`; `genesis.GenesisConfigDigest`
uses it, so the node, `genesisTool sign/tag`, `ChainTagFromFile` and every tag check agree for one binary.

The list (compiled values; what genesis.json sets is in the JSON): `ProtocolVersion=3E-1` (bumped by
hand with a consensus rule change not captured by a value), `EVMRules=merge+berlin-acl+eip2565+eip3860+
eip6780` (bumped by hand with any change under `params/` or `core/evm`), `MaxBlockTimeInterval=2000`,
`MaxBlockForwardInTime=15`, `MinNumberOfBlocksInStake=36`, `MaxActiveStakingNodes=128`,
`MaxTransactionsPerBlock=5000`, `MaxTransactionInPool=50000`, `DifficultyWindow=4`, `DifficultyGain=4`,
`DifficultyMaxStep=120`, `MinDifficulty=500`, `MaxDifficulty=12800`, `AttestationBonusResolution=1000`,
`MaxAttestationBudgetBytes=524288`, `MaxOracleProofBudgetBytes=4194304`, `MaxOracleProofSize=1048576`,
`MaxGasUsagePerBlock=150000000`, `DexTokenCallGas=210000`, `ImplicitViewGas=50000`, `TokenViewsPerDeploy=3`,
`DexViewsPerOrder=2`, `MaxTokenTextBytes=64`, `MaxTokenDecimals=18`, `TokenSelectors=<the five, hex>`,
`QwidOracleGas=100`, `MaxCodeSize=24576`, `MaxInitCodeSize=49152`, `InitCodeWordGas=2`,
`HeldTxFeePerWeek=100000000`, `MaxTransactionAgeBlocks=8640`, `RandaoCommitExpiry=8640`,
`MaxLockBlocks=15768000`, `OperatorChangeDelayBlocks=8640`, `StakingDetailsRetentionBlocks=8640`,
`MaxKeysPerIdentity=32`, `MaxOraclesHeightDistance=64`, `PolicyCancelMarker=<hex>`,
`RecoveryCommitMaturityBlocks=60480`, `SecondFactorKeyAgeBlocks=60480`, `RecoveryBindDelayBlocks=360`,
`RecoveryBindExpiryBlocks=120960`, `SchemeChangeSpacingBlocks=60480`,
`MaxPrimaryPubKeyHandshakeBytes=15131`, `MaxPrimarySchemeHandshakeBytes=15251`, `DefaultScheme1=<hex>`,
`DefaultScheme2=<hex>`, `FixedLengthSignatureSchemes=<list>`, `SigningDomains=<every domain string of
SigningMessage, the nonce second signature, key possession, identity address, address opening, RANDAO
seed, recovery secret, block nonce and ChainTag, sorted>`. Out: producer/pool policy
(`MaxRevealsPerBlock`, `RevealLaneGasShare`, `MaxProtectedReveals`), node-local values
(`MaxForkRewindDepth`, `SnapshotRetentionBlocks`), and values derived from listed ones (the recovery and
key-register addresses, covered by `ProtocolVersion`).

Coverage test (Q15): `TestProtocolConstantsCoverCompiledConsensusValues` scans the exported package-level
consts AND vars of `common`, `params`, `blocks`, `account`, `core/evm`, `transactionsDefinition`,
`pubkeys` and `oracles`, and fails on any not in the list and not on an exclusion list with a reason
(genesis-set, node-local, policy, derived).

Changing a constant on purpose: `docs/chain-tag-vectors.md` gains a section with the canonical lines and a
`protocol_constants_digest:` vector; `TestChainTagVectorsDocumentMatchesCode` recomputes both and fails
naming the new digest - the developer updates that document and the pinned digest/tag of
`TestChainTagOfPinnedConfig`, which change with it.

What an operator sees when two builds differ: `genesisTool tag` prints a different tag (and now prints
the protocol digest too); peers are refused at the handshake ("peer is on another network",
`ErrHandshakeNetwork`, nobody charged); wallets refuse to sign for a node of another tag; a node started
with a new binary on an old database stops at `startChainTag`, whose message adds "the binary's protocol
constants or the genesis.json differ (protocol digest <x>)". The rule in `docs/chain-tag-vectors.md`
becomes: "GenesisConfigDigest covers the config AND the binary's protocol constants".

DOCS-01 and derived sizes (Q12, my decision). Rule: no consensus quantity is derived from a genesis value
after package init unless this design names where it is recomputed on every binary. The sizes fixed at
init from compiled values - `MaxMsgSizeNonce` (const.go:189), `GossipVerifyBudget` (:666),
`MaxHashesPerBodyRequest` (:675), `RevealLaneGasShare` (recovery.go:49), the escrow/multisig pool capacity
behind `FreeSlots` (transactionsPool/poolTx.go:20-22, consensus via F-POOL-01) - all come from
`MaxTransactionsPerBlock`, `MaxTransactionInPool` or `MaxGasUsagePerBlock`. Clean way: those three become
compiled protocol constants - `max_transactions_per_block` and `max_transaction_in_pool` leave
`Genesis` (genesis.go:1065-1067 stop assigning them) and `MaxGasUsagePerBlock` is its own 150,000,000, no
longer `MaxTransactionsPerBlock x 30,000`. Every init-time derivation then agrees on every binary, the
node and offline tools alike, and a change is a protocol-digest change. Other genesis-set values feed
only call-time readers (`MaxBatchBodies()`, `maxFallbackClocks()`), unchanged.

## 12. Other open rows (P11)

| row | decision |
|---|---|
| EVM-10 (plain transfer never runs recipient code) | OUT, not a defect: documented behaviour; text in 3D |
| LEDGER-22 (no gas refund) | OUT, not a defect: fee = price x declared gas is the stated rule; a refund is the owner's economic change |
| DOCS-01 (derived sizes from the compiled tx count) | IN, section 11 (Q12) |
| DOCS-02 (a missing genesis field loads as zero) | OUT to 3D: `genesisTool sign` refuses a config with a missing or unknown field (tooling; every node loads the same zero) |
| DEVNET-02 (start difficulty) | IN, section 4 |
| FORKCHOICE-02 (no finality / equivocation penalty), -03 (tickets per account) | OUT: design items of size L; known limits |
| EVM-07 (CREATE addresses differ from Ethereum) | OUT to 3D: documentation |

## 13. MODEXP pricing (owner decision 2026-12-07, after the benchmark of section 10)

Measured (Task 9, Ryzen 9 7900X, warm caches): a 150M-gas block of MODEXP with base and modulus of at
most 8 bytes and a 1,024-byte all-ones exponent takes 6.84 s (2,730 gas a call); every other class
takes at most 2.51 s (cold CALL with JUMPDEST analysis). The owner chose to reprice MODEXP and keep
`MaxGasUsagePerBlock` at 150,000,000.

Rule (consensus from height 0; modelled on EIP-7883, stated here in full - this text is the spec):
with `maxLen = max(baseLen, modLen)`, `words = ceil(maxLen / 8)`,
- multiplication complexity `mc = 16` when `maxLen <= 32`, else `mc = 2 * words^2`;
- iteration count `it = max(1, adj)`, `adj = msb(expHead)` when `expLen <= 32` (0 for a zero head),
  else `adj = 16 * (expLen - 32) + msb(expHead)` (the multiplier was 8), `expHead` the first 32 bytes
  of the exponent as today;
- `gas = max(500, mc * it)` - no division by 3; a result beyond uint64 is `MaxUint64` as today.
The precompile's `Run` is unchanged. The rule applies in every instruction set (one `bigModExp`
configuration, not a fork flag). Acceptance, measured by the benchmark and recorded in the commit: no
MODEXP class (the shapes of Task 9 plus 16/1024/16 and 32/1024/32, odd and even modulus) is slower per
150M-gas block than the slowest non-MODEXP class on the same run. If a shape still is, the builder
STOPS and reports the numbers - the constants above are then the owner's to change, not the builder's.
Example: 8/1024/8 all-ones costs `16 * (16 * 992 + 255) = 258,032` gas (was 2,730).
Lengths: `Run` already refuses a base, exponent or modulus longer than 1,024 bytes (`MaxModExpLen`,
an execution failure) and keeps doing so - the cap of EIP-7823 exists here already, unchanged.
Sites: `core/evm/contracts.go` `bigModExp.RequiredGas` only - contracts pay through the EVM; no
transaction floor depends on it. Guard tests: `TestModExpGasRule` (table incl. the example, the 500
floor, `expLen` 32 and 33, `maxLen` 32 and 33, zero lengths, overflow) and the benchmark's acceptance.

## 14. ECRECOVER fails (owner decision 2026-12-07)

Today the precompile at address 1 charges 3,000 gas, succeeds and returns nothing, so Solidity's
`ecrecover` yields `address(0)` for every input - a ported contract that does not reject `address(0)`
accepts any signature as the zero address's. Rule (consensus from height 0): `ecrecover.Run` returns
an error (`ErrEcrecoverUnavailable`, "ecrecover is not available on this chain") for every input, in
every instruction set. As for any failing precompile, the CALL returns 0 and consumes the gas
forwarded to it; `RequiredGas` stays 3,000. ECDSA is not quantum-resistant and authorises nothing on
this chain. The benchmark's ECRECOVER class is removed. Guard tests: `TestEcrecoverCallFails` (a
contract that STATICCALLs address 1 with a valid Ethereum signature gets success flag 0 and an empty
return; the block applies, the transaction's fee is paid) and a top-level transaction whose recipient
is address 1 behaves as any failed execution (fee paid, never a block error). Documentation: README's
smart-contract section and CLAUDE.md say that `ecrecover` reverts.

## Frozen vectors and pinned values this bundle changes

- `docs/chain-tag-vectors.md`: the pinned config's marshal line (fields removed), its
  `genesis_config_digest`, `chain_tag_preimage`, `chain_tag`, the new digest rule and the
  protocol-constants section with its vector; `genesis/chainTag_test.go:57-58` pinned digest and tag.
- The protocol list's `EVMRules` and `ProtocolVersion` values (EIP-3860, 3E).
- New: `crypto/oqs/testdata/kat.json` (`-update-oqs-kat`).
- New pinned test values: the difficulty simulation's ranges (Testing), the two handshake-bound tests.
- Unchanged: `core/stateDB/testdata/smt_vectors.json`; no golden state root exists; `ConfigEnc` bytes.
- `genesis/config/genesis.json` is regenerated by the owner (procedure, steps 2-3).

## Testing

Per rule, the guard test and the parity test (check = apply = producer):

- Section 0: `TestThirdPartyLockUnstakeDoesNotUnmatureAccount` (live and snapshot; producer eligibility
  and attester eligibility unchanged by the sequence).
- Section 1: `TestAttestationPayIsProRataToMaturedStake` (split over 254 accounts pays what one account
  pays within the rounding bound; sum <= S); `TestBonusFromAttesterStakeOnly` (validators' fresh proofs add
  nothing); `TestNonCountingAttestationNeitherCountedNorPaid` (DELTA-04; block valid, supply follows C);
  `TestWeightsReadBeforeTransactions`; `TestQIsClampedAndZeroOnEmptyStake`; `TestPrecheckQZeroWithoutAttestations`
  and `TestPrecheckAcceptsWhatBindingAccepts`; `TestExactLotteryFailureAppliesNothing` (`ErrNothingApplied`);
  parity `TestProducerSettlementEqualsValidator` (q, settlement and supply equal on the same parent, incl.
  selection under cap and budget); `TestSettlementPathGenesisAndWiredChain`; evidence
  `TestEvidenceNoBonusOffParentSnapshot` and `TestEvidenceNeverExceedsBindingOnParentSnapshot`. Update
  `attestation_bonus_test.go`, `aud5_3a5_lottery_evidence_test.go`, `account/attester_test.go`.
- Section 2: `TestDelegatedViewMatchesOldReaders` (random staking states, id 0 in the rank);
  `TestViewBuiltOncePerBlock`; `TestViewGenerationBumpsOnRewindAndLoad`.
- Section 4: `TestDifficultyControllerRule` (heights 1-6, both clamps, the floor, truncation of negative
  steps, max +36); `TestGenesisRefusesDifficultyOutsideBounds`; `TestBlock1NotInFuture`;
  `TestDifficultyAnchorSources` (batch, run, stored chain, local fault); `TestMinorityNodeAdoptsHonestFork3Deep`;
  `TestDeferredDifficultyNeverRewinds`; `TestDifficultySimulation` (the simulation in Go, 20,000 blocks for
  1, 4 and 32 validators: mean in [9.7, 10.3] s, p90 <= 25 s; half leave and doubling settle within 40
  blocks; 10 slow blocks never take d below 500; skipped under `-short`); producer parity
  `TestWinningSecondUsesBlockDifficulty`.
- Section 5: `TestSignatureFlagMustBeZeroOrOne` (2..255 refused at every listed site),
  `TestTrimmedFalconPaddedRefused`, `TestFixedLengthListMatchesLiboqs` (each listed scheme signs exactly
  `length_signature` over 20 signatures), `TestVariableLengthSchemeRefused` (replacement and genesis).
- Section 6: `TestKATVectorsVerify`, `TestFlippedKATSignatureFails`, `TestVersionGate`.
- Section 7: `TestSpareReplacementSpacing` (refused at c + M - 1 for c of each kind, accepted at c + M;
  pause, primary replacement and un-pause never refused); `TestPCRecordTrimmedLikePB` (rewind and start-up
  sweep, no `PJ` entry); `TestPCReadFaultIsLocal`; producer parity in `EncryptionChangeRefusal`.
- Section 8: the two `tcpip` frame tests; `TestPrimaryReplacementHandshakeBounds`;
  `TestReplacementWithRetiredKeyLengthRefused` (A -> B -> A').
- Section 9: `TestOpeningThenAddressRevealRefused`; `TestRevealFirstBlockStillValid` unchanged.
- Section 10: the EIP-3860 tests; `TestWorstCaseBlockSeconds` (heavy, prints only).
- Section 11: `TestChainTagVectorsDocumentMatchesCode` (extended), `TestProtocolConstantsCover...`,
  `TestGenesisDigestChangesWithAConstant`, `TestGenesisHasNoTxCountOrPoolSize`.
- Full suite, `-race` on blocks, services and account; the Docker 3-node harness on a fresh genesis
  (1,000 blocks, mean interval 9-11 s, attestations paid, a 3-block fork adopted after a partition).

## Documentation

CLAUDE.md (matured-stake floor, attestation rules, difficulty rule and floor, deferred difficulty in fork
evidence, canonical signatures and the fixed-length list, spare-replacement spacing and `PC`, vote guards,
EIP-3860, protocol digest, start-up liboqs check; the stage 2B (5) and 3B (11) operating rules become rules;
known limits below; rollout), `docs/genesis-procedure.md` (removed and changed fields, start difficulty,
`min_staking_for_attester` choice, tags compared with one release build), `docs/chain-tag-vectors.md`,
`docs/sale-runbook.md` (new store), README (install liboqs 0.13.0), the verification table rows.

## What is left to the builder

Names of functions and errors not fixed above, the `TimeSource` and view plumbing, log wording, test
fixtures. Every number, formula, list and record layout above is fixed.

## Known limits after 3E

1. Block times stay geometric: p90 ~23 s, p99 ~48 s at a 10 s mean; settling after a large stake loss
   takes minutes (31 of 32 leave: ~16 min); after a run of slow blocks many returning validators race at
   equal heights for up to ~1.5 min (section 4.3).
2. The first attesters on a chain share the whole attestation share until others stake (rollout);
   attester stake withheld from other producers buys at most (1 + W/E_all)^0.415 odds for its owner's
   blocks, at the cost of its pay in theirs.
3. Producers choose their timestamp among their winning seconds (section 3).
4. A pause within a week after a spare replacement still voids spare keys vouched by the primary
   (section 7).
5. A node whose staking snapshot at a header's parent is missing judges that header without bonus and
   follows through the h+1 fallback (section 1.5); a deeper fork's lowest 5 headers are judged only once
   the fork request's answer arrives (section 4.2).
6. The protocol constant list is kept by hand; the coverage test catches exported values only, not a
   changed rule in code (`ProtocolVersion` and `EVMRules` are bumped by hand).
7. The gas limit is unmeasured against real cost until the owner runs the benchmark; state growth stays
   priced by gas only (EVM-09 rest).
8. Dilithium -> ML-DSA at one level is impossible on a chain that used Dilithium (section 8b).
9. Inherited unchanged: FORKCHOICE-02/-03, stage 2B (1)(2), 2C (2)-(5), 2D's limits, 3A/3B limits not
   closed here; native state O(accounts) until 3F.

## Decisions

1. Owner: only attestations count for the bonus; validators' oracle proofs no longer do (1.2).
2. Owner: the reward denominator is E_att; `min_staking_for_attester` on the testnet is 1,000 QWD
   (owner, 2026-12-07; rollout).
3. Owner: only a spare replacement is spaced, M after any scheme change; `PC` kept for the un-pause (7).
4. Controller: variable-length schemes refused at replacement and genesis; one encoding per signature (5).
5. Controller: the evidence counts no bonus off the parent's own snapshot (1.5).
6. Controller: `MinDifficulty` = 500 (4.1).
7. Controller: matured stake floored per entry, q clamped and 0 on empty stake (0, 1.3).
8. Controller: deeper-fork difficulty deferred and re-judged at the join (4.2).
9. Controller: E3-E7 folded in (8, 10, 1.5, 7); Q8-Q17 as the builder check proposed.
10. Mine (Q12): `max_transactions_per_block` and `max_transaction_in_pool` become compiled protocol
    constants and `MaxGasUsagePerBlock` its own constant, so no consensus size is derived from genesis
    after init (11).

No question is still open.

## Changes after the builder check

- E1: matured stake can go negative - confirmed, and a live defect today (a third-party lock unstaked
  the next block lowers a whole account's matured stake for 36 blocks; permanent halt on the one-validator
  testnet); new section 0 floors it per entry everywhere; q clamped, 0 when E_all <= 0.
- E2: deeper-fork runs cannot judge the difficulty of their lowest W + 1 headers; they are deferred,
  carried in `branchEvidence` and re-judged at the join; no rewind on unjudged difficulty (4.2).
- E3: the same-length refusal also covers every retired scheme of the chain (`PS`); colliding families
  listed (8b).
- E4: a second bound for msg1 (public key <= 15,131) with its own frame test (8a).
- E5: EIP-3860 is a port; functions, constants, error and wiring named, outside `IsShanghai` (10).
- E6: the settlement's path through `checkBlockAndTransferFunds`, `CheckBlockTransfers`,
  `ProcessBlockTransfers`, `payBlockRewards`, genesis and `internal/wiredchain` stated (1.5).
- E7: `PC` follows `PB`/`PS` exactly - written in `applyRecoveryMaintenance`, no `PJ` entry, trimmed in
  `trimSchemeRecordsAbove` (7).
- E8: the evidence counts no bonus unless the snapshot is at the parent (controller decision 5) (1.5).
- Also: owner decisions 1-3 (only attestations, E_att, narrower spacing), variable-length schemes
  refused, `MinDifficulty` 500 with a re-run simulation, Q8-Q17 adopted, Q12 decided.
