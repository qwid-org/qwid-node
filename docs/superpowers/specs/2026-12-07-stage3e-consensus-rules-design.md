# Stage 3E: consensus rules bundle - design

Status: design draft, awaiting approval (no builder check yet)
Date: 2026-12-07
Base: dev 80c8fa1 (stage 3B merged)
Facts: `docs/superpowers/specs/2026-12-07-stage3e-recon.md` (file:line for the code statements below;
"recon N" names its item N)

## Intent

Close the open audit rows that need a change of block or transaction validity: attestation farming and
the attestation bonus (DELTA-02, DELTA-04), the difficulty controller (DEVNET-05, DEVNET-02), signature
encodings (CRYPTOIMPL-02), spacing of scheme changes (KEYS-10 part 2), the opening-then-reveal pair
(KEYS-08 residual), initcode (EVM-09 part), compiled constants outside the network identity (DOCS-03,
DOCS-01) and two scheme-vote guards that today are operating rules. Node-local items that touch the same
code ride along (DELTA-06, CRYPTOIMPL-04/-05 as a start-up check). Native state (NETWORK-07) is stage 3F,
designed separately, shipped in the same genesis.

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
  tag also depends on the binary's protocol constants (section 11), so a differing tag can now mean a
  differing build as well as a differing file.
- saleBot: its store pins the old ChainTag (`store.PinChainTag`) and refuses to start; start it on a NEW
  store file (`-store <new file>`, `-start-block` at the sale contract's current block); the old store is
  archived, never edited.
- Genesis parameters (`genesis.json`), all others unchanged:

| field | 3E | testnet value |
|---|---|---|
| `difficulty` | start difficulty of the controller (section 4) | 820 for one validator at launch; 1,280 for 4; 2,000 for 32 |
| `block_time_interval` | controller target T; type becomes int64 (an integer is required; `10` marshals the same) | 10 |
| `difficulty_multiplier` | removed (dead, recon 5) | - |
| `difficulty_change` | removed (replaced by compiled controller constants) | - |
| `attestation_slots` | kept: switch (0 = off) and cap on attestations per block | 254 |
| `attestation_producer_per_mille` | kept | 900 |
| `attestation_bonus_denominator` | removed (bonus is stake-weighted, section 1) | - |
| `min_staking_for_attester` | kept; must be > 0 when slots > 0 | 100,000,000,000 (1,000 QWD) |
| `max_transactions_per_block` | kept; derived sizes follow it (section 11) | 5000 |

  Removing three non-`omitempty` fields and folding the protocol digest in changes every config's
  digest - intended at a new genesis.

## Goals / non-goals / anti-goals

Goals: DELTA-02, DELTA-04, DELTA-06, DEVNET-05, DEVNET-02, CRYPTOIMPL-02, CRYPTOIMPL-04 and -05 (node-local
form), KEYS-10 part 2, KEYS-08 residual, EVM-09 (EIP-3860 and the benchmark), DOCS-03, DOCS-01, and the
two vote guards of section 8.

Non-goals: the native state tree and snapshots (3F); a new block gas limit (the owner sets
`MaxGasUsagePerBlock` after the benchmark); FORKCHOICE-04 (section 3), FORKCHOICE-02/-03, a fee refund,
receive()/fallback on plain transfers (section 12); a suite id inside `ConfigEnc`.

Anti-goals: a rule a producer can break by accident (every rule below has one function called by the
check, the application and the producer); a float anywhere in consensus; a new per-block walk over all
accounts; a rule that reads state the parent's state root or the block itself does not commit.

## Approaches considered

1. **Minimal: genesis parameters only** (raise `min_staking_for_attester`, turn attestations off, start
   difficulty 800). Closes nothing structurally: farming cost scales linearly, the 14.3 s mean stays
   (recon 1, 5). Rejected by the owner's D1/D3.
2. **Rules bundle on the existing structures (chosen).** Stake weights from one per-block staking view;
   a difficulty controller fed by one ancestor timestamp; canonical signatures in `wallet.Verify`;
   spacing from a new registry record of the same kind as `PB`/`PS`; the protocol digest folded into the
   genesis digest. No header or block format change.
3. **New header fields** (a carried EMA or the last four timestamps for the controller, the last scheme
   change height). Avoids ancestor lookups, but changes header bytes, hashes, the explorer and every
   header test; the lookups below are bounded and every path has the ancestors. Rejected.

## 1. Attestations by stake (DELTA-02, DELTA-04)

### 1.1 Definitions (all read from the parent's staking state)

For a block B at height h on parent P, the per-block staking view (section 2) gives, for each delegated
id n in 1..255, from the staking state after P (the state B's `StateRoot` commits):

- `total_n` = sum of `StakedBalance` over n's entries; `op_n` = `operatorAt(n, h)` (zero = none).
- `validator_n` = `eligibleOperatorOf(n, h)` succeeds (>= `MinStakingForNode`, an operator, rank <= 128).
- `m_n` = `maturedStakeOf(n, h-1, MinNumberOfBlocksInStake)`: `total_n` less the positive deposits at
  heights in (h-1-36, h-1] - exactly what `MaturityWindowDeposits` commits (audit M9).
- `attester_n` = not `validator_n`, `op_n` non-zero, `total_n >= MinStakingForAttester` and
  `m_n >= MinStakingForAttester`. `IsAttester(n, a, h)` = `attester_n` and `op_n == a` (unchanged
  meaning, now answered from the view).
- `E_all` = sum of `m_n` over every n with `validator_n` or `attester_n` - the matured stake of every
  account that may sign a nonce for B, the producer's own included.
- `E_att` = sum of `m_n` over every n with `attester_n`.

Integers: every m_n, E_all, E_att <= `MaxTotalSupply` (2.3e17 < 2^58), int64.

### 1.2 The counting set (DELTA-04)

`C(B)` = the attestations of B that `ProofCounts(tx, P)` accepts (second-signature rule and the
paused-primary gate, blocks/oracleProofs.go:231). Every attestation of a valid block already passed
A1-A5 and A4 (budget, nonce shape and signature, fresh for (h, P), one per account, not the producer's,
signed by `IsAttester`). An attestation outside C stays valid in its block (as an oracle proof that does
not count stays valid), is not counted for the bonus and is not paid. `A` = sum of `m_n` over the
accounts of C. C is a subset of the attesters, so `A <= E_att <= E_all`.

Validators' fresh ORACLE PROOFS no longer count for the bonus (today `attestationCount` counts them,
attestations.go:50). Reason: with stake weights, validators' stake would be most of A in every block;
a coalition of validators sharing its nonces only internally would then gain lottery odds in proportion
to its stake at no cost (validators are not paid for attestations). Open question 1.

### 1.3 Bonus

`q = (A x 1000) / E_all` (128-bit product, `math/bits.Mul64`/`Div64`, floor; `q = 0` when `E_all = 0`),
so `0 <= q <= 1000`. `common.AttestationBonusResolution` = 1000 (compiled, section 11).

Lottery: with `e = 1280 - d/10` (d the block's difficulty, Go integer division, unchanged), the ticket
wins iff `num = 0`, or `e >= 0` and `num^10 x 1000^10 <= 2^e x (1000 + q)^10`
(`validProofWithAttestations` with D = 1000 and a = q). q = 0 is today's plain rule; q = 1000 doubles
the threshold (win probability x4/3, recon 1).

### 1.4 Reward

`R = GetReward(supply(P))`, `Pp = R x AttestationProducerPerMille / 1000` (unchanged),
`S = R - Pp`. Each attestation i in C (account n_i, signer s_i) is paid
`pay_i = (S x m_{n_i}) / E_att` (128-bit product, floor). `minted = Pp + sum(pay_i)`;
`supply(B) = supply(P) + minted`. `sum(pay_i) <= (S x A) / E_att <= S`: dust and the part of S belonging
to attester stake that did not attest is not minted. `E_att >= m_{n_i} >= MinStakingForAttester > 0`
whenever C is non-empty, so no division by zero. Payment as today: `distributeReward(n_i, pay_i, s_i, 0,
h, false)` after the block's transactions, what it cannot pay goes to the producer's share.

The weights are those of 1.1, computed BEFORE the block's transactions apply; the payment loop uses the
stored list `(n_i, s_i, pay_i)`, never a staking read after the transactions.

### 1.5 Where it is decided

| path | what runs |
|---|---|
| `CheckBaseBlock` (stateless precheck, batched sync) | `CheckLottery`: nonce carried and the ticket wins with q = 1000 (necessary for the exact rule; no staking read) |
| `VerifyStakeDependent` (binding, parent state, every apply path) | build the view; A4 on it; C; q; the exact lottery (`CheckLotteryWeighted(B, P, q)`); the settlement `[(n_i, s_i, pay_i)]` and `minted`, returned to `checkBlockProducer`'s caller |
| `CheckBlockTransfers` | supply check `supply(P) + minted == supply(B)` with the settlement's `minted` (processBlock.go:1094) |
| `payBlockRewards` | pays the settlement (processBlock.go:1641); `AttestationRewardSplit`/`MintedReward(reward, k)` are deleted |
| producer (`ProducerMayTry`, `CreateBlockFromNonceMessage`) | `AuthorizedAttestations` (1.6) then `CandidateBonus(view, lastBlock, h, delegated, atts) -> (q, settlement)`; `WinningSecond(..., q, d)`; supply line from the settlement (blockCreation.go:59-61, :115-125) |
| own candidate check (nonceService/onmessage.go:276) | `CheckProofOfSynergy` becomes the exact check with the same settlement, then `CheckBlockTransfers` |
| evidence (node-local: `linkedHeader`, fork gate) | `CheckLotteryEvidence` on the snapshot view: accumulates m_n of attestations that are authorised (`view.IsAttester`), verify, and pass `ProofCountsAsOf(tx, P, asOf)`; `q_ev = A_ev x 1000 / E_all(snapshot)`; stops when the ticket wins; oracle proofs no longer counted |

On the live `bl` path the exact check also runs in `LiveProducerRefusal` (after the producer facts,
before application), under ruling R15's charging rule: charged only when the block's declared state
root equals ours, since the weights are our state.

`ProofCountsAsOf` is `ProofCounts` with the registry read as of `asOf` (ruling R14's min(parent, our
height)); `ProofCounts(tx, P)` = `ProofCountsAsOf(tx, P, P.height)`. A read fault is a local fault on
every path, as today.

### 1.6 Producer selection

Of the stored nonces for height h, `AuthorizedAttestations` keeps those the validator rules accept
(as today: verify as of the parent, fresh, not the producer's, one per account, `IsAttester`) AND that
`ProofCounts` accepts (a non-counting one is valid but pointless), sorts them by `m_n` descending, then
delegated id ascending, and takes them in that order while the count is below `AttestationSlots` and the
encoding fits `MaxAttestationBudgetBytes` (one that does not fit is skipped, the next is tried). The
order inside the block is free for validators; the producer writes them in selection order.

### 1.7 Numbers and attacks (shipped genesis: one validator of 1,000,000 QWD; R = 41.4 QWD,
Pp = 37.26 QWD, S = 4.14 QWD = 414,000,000 base units)

- (i) One party splitting stake over 254 attester accounts of 10 QWD: `E_att` = 2,540 QWD plus honest
  attester stake H. It receives `4.14 x 2,540/(2,540 + H)` QWD per block - exactly what one 2,540-QWD
  account would, less at most 253 base units of rounding (254 floors instead of one). Its bonus:
  `q = 2,540,000 / 1,002,540 = 2` (threshold x1.002). Today: 254 slots = 4.12 QWD per block and the full
  x2 threshold for 2,540 QWD. Splitting gains nothing. While H = 0 the first attesters share the whole
  S (ordinary yield; any staker may join and dilute it - open question 2).
- (ii) A producer embedding only its own attesters: pays only them in its blocks (it would pay them
  anyway by embedding all), loses the bonus of everyone else's stake; others' unpaid share is not
  minted for anybody.
- (iii) A producer withholding a victim's attestation: the victim loses `pay_i` of that block; the
  producer's q falls by `m_i x 1000 / E_all`; other producers still embed the victim. Example: victim
  100,000 QWD of `E_att` 400,000, `E_all` 1.4M (all attesting): the victim loses 1.035 QWD of that block,
  the producer's threshold falls from x1.286 to x1.214 - about 2.4% fewer wins at that height. Nobody
  gains minted value.
- (iv) Stake and odds. Stake enters the lottery today only through eligibility (one ticket per
  delegated account per second; more accounts = more tickets, FORKCHOICE-03). The weighted bonus adds a
  second channel: attester stake W withheld from other producers raises only its owner's threshold by
  W/E_all relative to theirs. Win-probability ratio <= (1 + W/E_all)^0.415. The largest bonus any block
  can carry is `q = 1000 x E_att / E_all` (< 1000: the producer's own stake is in E_all and never in A);
  the x2 threshold (x4/3 odds) is approached only when attester stake dwarfs all validator stake. Cost
  of withholding: `S x W/E_att` per block produced by others. Example: a party with a second 1M-QWD validator and 1M QWD of attester stake (two accounts
  under 1M, since an account of 1M QWD is a validator while fewer than 128 exist) against one honest 1M
  validator: `E_all` = 3M, its blocks x1.333 threshold, honest ones x1.0 - odds x1.127, about +3 points of
  block share = +1.1 QWD per block; forgone attestation pay 4.14 QWD per honest block (~1.9 per block):
  a loss. Compared with today's count rule (254 accounts x 10 QWD buy the x2 threshold), the weighted
  bonus costs stake of the order of all eligible stake, so it is not a new centralising force beyond the
  account-count one that already exists.
- (v) E cannot move inside a block or between check and application: the view is built once from the
  parent's staking state, on every apply path (live, batch, kept suffix); the block's own staking
  transactions apply after it. The evidence paths read a snapshot at or below index-1 (up to
  `MinNumberOfBlocksInStake` lower, ruling R23): node-local, never validity, the same staleness 3A
  accepted for A4.
- (vi) Rounding: floors only, product before division, 128-bit intermediates; `sum(pay_i) <= S`;
  `q <= 1000`. Integer only.

### 1.8 What else must change

`attestationCount` -> `attestationWeight(view, B, P) (A int64, C)`; `CandidateAttestationCount` ->
`CandidateBonus`; `WinningSecond` gets q and d (section 4); `nonceSenderRole` (serviceNonce.go:385) reads
the view (section 2); `common.AttestationBonusDenominator`, `minimalHashProof`, `DifficultyMultiplier`,
`DifficultyChange` deleted; `ChainParamsBytes`/`ApplyChainParams` (the RPC `ENCR` tail) carry 24 bytes
(slots, per-mille, min attester stake) - clients and node ship together; `cmd/scanChain` stops reading
the removed field; the attestation log line at processBlock.go:1547 prints C and q;
`docs/SPEC_attestation_difficulty.md` gets a "superseded by stage 3E section 1" header.

## 2. Per-block staking view (DELTA-06, node-local) and stage 3F (NETWORK-07)

`account.DelegatedView` is built once from a `*[256]StakingAccountsType` (the live state under
`StakingRWMutex.RLock`, or a snapshot - `SnapshotView` becomes this type) for a height h: `total`, `op`,
`StakeChangedAt`, `validator` (one sort of the totals for the top-128 rank instead of a rank loop per
id), `m`, `attester`, `E_all`, `E_att`. Every per-item reader of section 1 and `IsTop128StakingNode`,
`IsEligibleDelegatedAccount`, `GetStakedInEligibleDelegatedAccounts`, `stakeAndOperatorOfDelegated`
(encryptionVote.go:391) answer from it. Consumers: `VerifyStakeDependent` (one view per block, passed to
A4, the oracle-proof authorisation, the price threshold and the scheme-vote quorums), the producer (one
per candidate), the nonce service (`nonceSenderRole`: a view memoised on (h, staking generation); the
generation is a counter every staking mutation bumps under the write lock). Cost: one pass over the
staking entries per block instead of up to ~510 (recon 3: ~0.33 s of scans per block check at 100,000
entries become one scan, ~1.3 ms). Verdicts are unchanged (a parity test compares every answer with the old functions).

Stage 3F (own design document, same genesis) replaces the full native snapshots and the O(accounts)
native root sections with a per-key store, an incremental tree and an undo journal, as 2D did for the
EVM. 3E must not conflict with it:

- 3E adds no state, no state-root section and no snapshot format; the section layout of the state root
  belongs to 3F.
- 3E adds no per-block walk over accounts. The view walks staking entries once per block (it replaces
  the walks done today); its inputs are per-delegated-account aggregates (total, matured stake,
  operator fields, `StakeChangedAt`), which 3F keeps O(1)-readable (a per-account sum of deposits by
  height within the maturity window). The view is built through one constructor so 3F swaps its source.
- The scheme-change record `PC` (section 7) lives in the key registry next to `PB`/`PS`, not in the
  native state.

## 3. FORKCHOICE-04: not changed

Validators keep accepting any winning second in (parent, now + 15]. Why: no grinding remains (the
ticket is fixed per account and second, GOV-03 closed the operator lever); "first winning second" is
ambiguous while the bonus exists (a producer embedding fewer attestations makes earlier seconds lose,
recon 4); and an honest producer offline at its first winning second would lose the height. Section 4
removes the remaining motive (i) of recon 4: a block's difficulty no longer depends on its own
timestamp, so a later second neither eases the block nor steers the next difficulty beyond the one
interval it adds to a 4-interval window. Known limit kept: a producer chooses its timestamp among its
winning seconds within the bounds (EVM `TIMESTAMP`, time readers). The weighted bonus does not make a
clean definition possible: the choice of embedded subset still moves the earliest winning second.

## 4. Difficulty controller (DEVNET-05, DEVNET-02)

Rule. T = `BlockTimeInterval` (genesis, int64, 10). Compiled: `DifficultyWindow` W = 4,
`DifficultyGain` K = 4, `DifficultyMaxStep` = 120, `MinDifficulty` = 0, `MaxDifficulty` = 12,800. For a
block at height h with parent P (height h-1):

- h = 1 or h = 2: `d_h = d_{h-1}` (the genesis timestamp is the config's date, not a block time).
- h >= 3: `w = min(W, h-2)`; `span = ts(h-1) - ts(h-1-w)` (seconds, > 0); `step = K x (T x w - span) / w`
  (int64, Go division truncating toward zero); `step = clamp(step, -120, +120)`;
  `d_h = clamp(d_{h-1} + step, 0, 12,800)`.

With W = K = 4 and T = 10 the step is `40 - span` - one difficulty unit (0.01 bit of threshold; the
lottery reads d/10, so 0.1-bit resolution, the remainder carried in d) per second of deviation of the
last four intervals from 40 s. Since span >= w the step is at most +36; it is clamped
only downward (span > 160 s). The difficulty no longer depends on the block's own timestamp: one value
per block, the same for every second the producer may stamp. The lottery's use of d (`e = 1280 - d/10`)
is unchanged; 12,800 is the largest d with e >= 0 (the old clamp 0xff00 was unreachable dead zone,
recon 5) and 0 is "every ticket wins".

`ValidDifficulty(newD, parent, anchorTs, h)` checks `newD == d_h`. The anchor `ts(h-1-w)` is the only
older input:

| path | anchor source |
|---|---|
| live `bl`, own candidate, kept-suffix re-application (`forkSuffix.go:440`) | stored chain (h-1-w <= h-3) |
| sync batch (`syncService/onmessage.go:1259`) | the batch's earlier blocks, then the stored chain (`blocks.TimeSource` over the batch) |
| fork gate (`fork_verify.go:124`) | stored chain: the competing block sits on our index-1, its anchor is ours |
| `linkedHeader` (`fork_verify.go:224`) | the run's earlier headers, then the stored chain |
| producer (`WinningSecond`, `ProducerMayTry`) | stored chain; `NextDifficulty(lastBlock, h)` computed once per height |
| genesis self-check (`genesis.go:974`), `internal/wiredchain` | h = 0 / their own chain |

A failed read of an anchor is a local fault (`ErrLocalStorage`), never a verdict. `CheckBaseBlock`
gets the `TimeSource` argument; `WinningSecond(parent, delegated, h, from, to, q, d)` no longer calls
`AdjustDifficulty` per second.

Achievable distribution. A ticket is a hash test per (account, second); with a difficulty constant
within a block, block times are geometric (memoryless): median ~0.69 x mean, p90 ~2.30 x mean, p99
~4.61 x mean - for a 10 s mean, about 7 / 23 / 46 s. No controller of the per-block difficulty narrows
that; only a difficulty that eases with the seconds since the parent could (rejected: it brings back the
own-timestamp dependence of section 3). The target is the MEAN.

Simulation (run for this design, outside the repository, exact per-second win probability from the
bit distribution of the AND of the ticket halves; equal validators, one ticket per second each, instant
propagation, no bonus; 25,000 blocks, statistics over the last 20,000; settling = blocks (and seconds)
until d first reaches the new steady mean, median of 40 runs):

| rule | validators | mean | median | p90 | p99 | max | steady d |
|---|---|---|---|---|---|---|---|
| today | 1 / 4 / 32 | 14.34 / 14.41 / 14.32 s | 10 / 10 / 10 s | 32 / 32 / 32 s | 65 / 65 / 64 s | 142 / 144 / 163 s | 943 / 1,423 / 2,140 |
| 3E | 1 / 4 / 32 | 10.00 / 10.00 / 10.00 s | 7 / 7 / 7 s | 23 / 23 / 22 s | 48 / 49 / 49 s | 102 / 146 / 128 s | 819 / 1,283 / 2,003 |

| event | today: first-50 mean, settling | 3E: first-50 mean, settling |
|---|---|---|
| half leave (4 -> 2) | 22.8 s; 114 blocks / 2,394 s | 11.3 s; 15 blocks / 224 s |
| half leave (32 -> 16) | 22.4 s; 132 blocks / 2,779 s | 11.3 s; 14 blocks / 216 s |
| stake doubles (4 -> 8) | 9.6 s; 104 blocks / 1,145 s | 8.9 s; 23 blocks / 164 s |
| stake doubles (32 -> 64) | 9.3 s; 97 blocks / 954 s | 8.9 s; 20 blocks / 118 s |
| 31 of 32 leave | 240.7 s; 222 blocks / 18,305 s | 26.4 s; 16 blocks / 963 s |

Variants tried: window 1 (grandparent only) with K = 2..4 and max step 40..120 gives a mean of
10.25-10.65 s (the downward clamp cuts long intervals and biases the mean up); K = 8, W = 8 settles in
8-10 blocks but its p99 rises to 53-55 s (overshoot). W = 4, K = 4, max step 120 is the chosen point.

Start value (DEVNET-02): `difficulty` in genesis.json; the steady value is about
`820 + 240 x log2(validators)` (one validator 819, 4: 1,283, 32: 2,003). From a start of 10 the controller
rises at most 36 per block, about 23 fast blocks to reach 820; a start above steady lowers it by up to
120 per slow block. Testnet: 820.

## 5. Canonical signatures (CRYPTOIMPL-02)

Rule. A QWID signature is `flag || body`. `flag` must be exactly 0x00 (primary slot) or 0x01 (secondary
slot); any other value makes it invalid. For the scheme s that verifies it (the slot's scheme as of the
parent; for the address reveal the named retired scheme, which carries no flag):

- s in `oqs.FixedLengthSignatureSchemes`: `len(body) == length_signature(s)` (liboqs
  `OQS_SIG.length_signature`);
- otherwise: `1 <= len(body) <= length_signature(s)`.

`oqs.FixedLengthSignatureSchemes` is a compiled, sorted list (liboqs exposes no such property;
`OQS_SIG` has only the maximum length). Of the 56 signature schemes this liboqs build offers, all are
fixed-length except `Falcon-512` and `Falcon-1024`: Dilithium2/3/5, ML-DSA-44/65/87, Falcon-padded-512
and -1024, the 12 SPHINCS+ variants, MAYO-1/2/3/5, the 18 cross-rsdp/rsdpg variants, the 12 OV variants.
A scheme absent from the list and from liboqs cannot be adopted (`VerifyEncConfig` already fails).

One function, `wallet.SignatureEncodingRefusal(sig, sigName, sigName2) error`, applied first in
`wallet.Verify` (wallet.go:1756), and `common.SignatureFlag(sig) (primary, ok bool)` for every reader of
the flag. Sites (all must agree): `wallet.Verify` - which carries transactions, validator nonces, oracle
proofs, attestations, headers (`baseBlock.go:220`), the nonce second signature (oracleProofs.go:262,
already flag 1 only), the key-possession proof, genesis transactions and header
(`verifyGenesisLegacySignature`), signed RPC requests and the P2P handshake; the address-reveal old
signature (`transactionsDefinition/recovery.go:532`, raw liboqs: the length rule only); the flag readers
`common.Signature.Init` (types.go:474: flag >= 2 refused at decode), transaction.go:705 and :1202,
keyRegistration.go:179, recovery.go:272, oracleProofs.go:238/:258, attestations.go:79,
`transactionServices/intrinsic.go:63` (a bad flag or length is an intrinsic failure, charged as today),
`nonceService/replay.go:105`, `nonceService/onmessage.go:110`, `rpc/server/server.go:400`,
`cmd/registerPubKey`. Effect: a Falcon-padded-512 body with trailing zeros removed (recon 6) and the 254
alternative flags of a secondary signature are refused; producers sign canonically already (liboqs
returns the full padded length). Residual: an unpadded Falcon scheme, if ever adopted, keeps whatever
encodings liboqs accepts within the maximum (open question 4).

## 6. liboqs pin and known answers (CRYPTOIMPL-04, -05; node-local)

- `oqs.PinnedRelease` = "0.13.0" (the CI pin, .github/workflows/ci.yml:18). At start every binary
  that verifies chain signatures - `cmd/mining`, `cmd/genesisTool`, the wallets (Qt, webui, website),
  `recoverKey`, `saleBot` - parses `oqs.OQSVersion()`
  (`MAJOR.MINOR.PATCH[-suffix]`): below the pin -> refuse to start ("liboqs X is older than the pinned
  0.13.0"); the pin with a suffix (this host: `0.13.0-dev`) or a newer release -> one `WARNING:` naming
  both, and the known-answer check decides.
- Known answers: `crypto/oqs/testdata/kat.json` holds, per scheme, a public key, a message and a
  signature produced by the pinned release (generated in CI with `-update-oqs-kat`, like the SMT
  vectors). At start the node verifies the vectors of both schemes in force at its tip (the defaults
  without a chain) and that a one-bit-flipped signature fails; after applying a block that installs a
  scheme it verifies that scheme's vector. A failure stops the node: "this liboqs does not implement
  <scheme> as the pinned release does - install liboqs 0.13.0". A scheme without a vector logs a
  `WARNING:` (the producer filter does not vote for it: `ownSchemeVotes` refuses a scheme without a
  vector). Vectors: every scheme of section 5's list whose public key is at most 64 KiB (the OV variants
  excluded).
- Why "warn" for `-dev`: the version string cannot tell a pre-release tree from the release with a
  suffix, while the known answer checks the algorithm itself - the finding (MAYO round 1 vs 2 with equal
  sizes) is caught by the vector, not by the string. Refusing on the string would stop this development
  host and prove nothing.
- No suite id in `ConfigEnc` (owner, P6): the 33-byte encoding, the genesis header and vote bytes stay.

## 7. Spacing of scheme changes (KEYS-10 part 2)

Record. `PC` (new 2-byte registry prefix, one key like `PB`): entries `height (8) || kind (1)`,
ascending, kind 1 = pause of the live primary, 2 = replacement of the primary, 3 = un-pause of the
primary, 4 = replacement of the spare - each block that changes a slot (`checkEncryptionSlotChanges`
reports at most one) appends its entry in `ProcessBlockEncryption`, journalled in `PJ` like
`RecordSchemeBreak`; `DropSchemeChangesAbove(target)` on rewind; `SchemeRecordsReadable` and the start-up
registry sweep (`undoRegistryAbove`) cover it; reads through `GetOptional`, a bad length or kind is
`ErrRegistryRead` (local fault). `pubkeys.LastSchemeChangeAsOf(asOf)` = the highest entry height <= asOf,
0 when none (genesis schemes are not a change).

Rule. M = `SchemeChangeSpacingBlocks` = `RecoveryCommitMaturityBlocks` = 60,480. For a block at height h
whose slot change (if any) is a replacement (either slot) or an un-pause: with
`c = LastSchemeChangeAsOf(h-1)`, the block is refused when `c > 0` and `h - c < M`. A pause of the live
primary is never refused by this rule (it is recorded, and starts a window for the others). Sites: the
check in `checkEncryptionSlotChanges` (CheckBaseBlock precheck - in batched sync the record may miss
changes of earlier batch blocks and then refuses less; binding in `VerifyEncryptionVotes` after the
parent's application), and the producer's `EncryptionChangeRefusal` (encryptionVote.go:470) and
`ownSchemeVotes` (blockCreation.go:370), so producers never propose what validators refuse. Validators'
votes for a spaced change in their nonces stay harmless (counted only when a block proposes it).

Durations. Recovery from a broken primary: pause at p; replacement at >= p + M; un-pause at >= p + 2M
(14 days at 10 s); a spare replacement after that at >= p + 3M (21 days). A spare replacement alone: >= M
after the previous change. No deadlock: every refusal lapses M blocks after the last change, the chain
keeps producing on the live scheme meanwhile, a pause is always available to this rule, and the other
rules (producer key, quorums) are unchanged. Cost: while the primary is paused and its replacement is
spaced, the spare is the only live scheme for at least one week and cannot be paused (stage 2B known
limit 1 lasts longer); if the spare breaks then, no change is possible until the window ends.
Open question 3 proposes the narrower rule (only the spare replacement is spaced), which keeps what the
spacing protects.

What it protects: a spare replacement (slot-2 break) within M of a primary replacement or un-pause would
void the new primary keys vouched by the spare (mask 2); refused. Residual (recon 8): a PAUSE of the
primary within M after a spare replacement still voids the new spare keys vouched by the primary (mask
1); identities without a matured recovery commitment have no exit for those keys. Stage 3C's wallet work
(a commitment for web and website wallets) removes most of it.

## 8. Scheme-vote guards (vote-time consensus; producers included through the same function)

In `checkEncryptionChangeShape` (encryptionVote.go:127), for a replacement (`next.SigName != cur.SigName`):

- (a) Primary slot: `length_public_key(next) + length_signature(next) <= MaxPrimarySchemeHandshakeBytes`
  = 15,251, else refused. The bound is the stage 3B frame arithmetic: msg2 carries the 32-byte nonce, the
  1,088-byte ML-KEM-768 ciphertext, three 4-byte prefixes and the slot byte beside the key and signature
  inside `maxHandshakeFrame` = 16,384 (16,384 - 1,133). A test in `tcpip` encodes msg2 with a key and
  signature summing to the constant and asserts it fits `maxHandshakeFrame`, and with one byte more that
  it does not - a later handshake change that shrinks the room fails the test. Refused as primary today:
  SPHINCS+ 128f, 192s, 192f, 256s, 256f; cross-rsdp-128-fast and every rsdp/rsdpg 192/256 variant; every
  OV variant. The spare is not bounded (the handshake carries only slot 1).
- (b) Either slot: a replacement whose public-key length equals the REPLACED scheme's is refused
  (`sameKeyLength(next, cur)`, beside today's other-slot check, :166). This makes the stage 2B/3A
  operating rule consensus and closes 3A known limit (5). Forbidden as direct steps: Falcon-512 <->
  Falcon-padded-512, Dilithium2 <-> ML-DSA-44, Dilithium3 <-> ML-DSA-65, Dilithium5 <-> ML-DSA-87, and
  SPHINCS+ variants of one level; Dilithium -> ML-DSA needs an intermediate scheme of another length
  (two replacements, each with its spacing).

## 9. Opening, then address reveal, of one sender (KEYS-08 residual)

Rule. In `checkOneRevealPerIdentity` (processBlock.go:488, called from `judgeBlockTransfers` :806, block
order): remember the senders of commitment registrations (`IsCommitmentRegistration`); an address
reveal (`IsAddressReveal`) whose sender sent one EARLIER in the block is refused ("block applies an
opening of X before its address reveal"). The reverse order stays valid (it applies,
`TestRevealFirstBlockStillValid`). Producer: `withoutRevealsOfRegistrants` (processTransaction.go:472)
already holds back such a reveal whatever the order - confirmed - so producers build neither order.

## 10. EVM: EIP-3860 and the worst-case benchmark (EVM-09)

EIP-3860 (consensus):
- `params.MaxInitCodeSize` = 49,152 (2 x `MaxCodeSize`), `params.InitCodeWordGas` = 2.
- A deployment transaction (empty recipient; initcode = `OptData`) with `len(OptData) > 49,152` is
  invalid: `Transaction.Verify` (so pool admission, the block check and the producer filter; intrinsic,
  charged on gossip like an oversized field).
- `MinGasUsage` of a deployment adds `2 x ceil(len(OptData)/32)` (so `GasUsageEstimate`, the block gas
  sum and the wallets follow).
- CREATE and CREATE2: dynamic gas adds `2 x ceil(size/32)`; a size above 49,152 is an exceptional halt
  (`ErrMaxInitCodeSizeExceeded`, all gas consumed) - geth's `gasCreateEip3860`/`gasCreate2Eip3860`
  (core/evm/gas_table.go:275-300, jump_table.go:153, :1012).
- Tests: the EIP's boundary cases (49,152 accepted, 49,153 refused, word gas at 1/32/33 bytes) for the
  transaction and both opcodes.

Benchmark (not consensus): `blocks/aud5_3e_gas_bench_test.go`, `TestWorstCaseBlockSeconds`, runs only
with `QWID_HEAVY_TESTS=1` and not under `-short` (like `TestRootCostIndependentOfTotalSlots`). On a
RocksDB store in a temp dir (or `QWID_BENCH_DB_DIR` for a store larger than RAM), with the EVM store
pre-populated to 10^6 slots, it executes through the block execution path, per class, transactions that
fill `MaxGasUsagePerBlock`: MODEXP (EIP-2565 shapes: 32-byte base/modulus with a 32-byte all-ones
exponent; 1-byte base/modulus; 512-byte modulus), ECRECOVER, BN256 pairing, BLAKE2F at maximum rounds per
gas, SHA256/RIPEMD160 over large input, KECCAK256 over 1 MiB memory, cold SLOAD of distinct slots, SSTORE
of new slots including the root and persist, CREATE with 49,152-byte initcode, cold EXTCODESIZE/
EXTCODECOPY over many contracts, LOG with maximum data, CALL to cold addresses. It prints CPU model,
cores, GOMAXPROCS and per class: gas used, seconds, Mgas/s and seconds per 150M-gas block, and fails
only when a class uses less than 99% of its target gas. It notes that the OS page cache is warm (dropping
it needs root). The owner sets `MaxGasUsagePerBlock` from its output.

## 11. Protocol constants in the genesis digest (DOCS-03, DOCS-01)

Rule. `ProtocolConstantsDigest = H( LB("QWID-protocol-v1") || u32BE(n) || LB(line_1) || ... || LB(line_n) )`,
`line_i = "<name>=<value>"` (ASCII), names sorted bytewise, values: integers in decimal, strings verbatim,
lists comma-joined in sorted order, scheme configs as lowercase hex of their 33-byte encoding. Then

`GenesisConfigDigest = H( LB("QWID-genesis-v2") || H(canonical JSON of the config, signature blanked) || ProtocolConstantsDigest )`

and `ChainTag = H(LB("QWID-chain-v1") || GenesisConfigDigest)` as before. Computed by
`common.ProtocolConstants() []string` (the lines, read from the variables) and
`common.ProtocolConstantsDigest()`; `genesis.GenesisConfigDigest` uses it, so the node, `genesisTool
sign/tag`, `ChainTagFromFile` and every tag check agree for one binary.

The list (compiled values only; what genesis.json sets is already in the JSON): `ProtocolVersion=3E-1`
(bumped by hand with any consensus rule change not captured by a value), `EVMRules=merge+berlin-acl+
eip2565+eip3860+eip6780` (bumped by hand with any change under `params/` or `core/evm`), `MaxBlockTimeInterval=2000`,
`MaxBlockForwardInTime=15`, `MinNumberOfBlocksInStake=36`, `MaxActiveStakingNodes=128`, `DifficultyWindow=4`,
`DifficultyGain=4`, `DifficultyMaxStep=120`, `MinDifficulty=0`, `MaxDifficulty=12800`,
`AttestationBonusResolution=1000`, `MaxAttestationBudgetBytes=524288`, `MaxOracleProofBudgetBytes=4194304`,
`MaxOracleProofSize=1048576`, `MaxGasUsagePerBlock=150000000`, `DexTokenCallGas=210000`,
`ImplicitViewGas=50000`, `TokenViewsPerDeploy=3`, `DexViewsPerOrder=2`, `MaxTokenTextBytes=64`,
`MaxTokenDecimals=18`, `QwidOracleGas=100`, `MaxCodeSize=24576`, `MaxInitCodeSize=49152`,
`InitCodeWordGas=2`, `HeldTxFeePerWeek=100000000`, `MaxTransactionAgeBlocks=8640`,
`RandaoCommitExpiry=8640`, `MaxLockBlocks=15768000`, `OperatorChangeDelayBlocks=8640`,
`StakingDetailsRetentionBlocks=8640`, `MaxKeysPerIdentity=32`, `MaxOraclesHeightDistance=64`,
`RecoveryCommitMaturityBlocks=60480`, `SecondFactorKeyAgeBlocks=60480`, `RecoveryBindDelayBlocks=360`,
`RecoveryBindExpiryBlocks=120960`, `SchemeChangeSpacingBlocks=60480`,
`MaxPrimarySchemeHandshakeBytes=15251`, `DefaultScheme1=<hex>`, `DefaultScheme2=<hex>`,
`FixedLengthSignatureSchemes=<list>`, `SigningDomains=<every domain string of SigningMessage, the nonce
second signature, key possession, identity address, address opening, RANDAO seed, recovery secret, block
nonce and ChainTag, sorted>`. Producer/pool policy (`MaxRevealsPerBlock`, `RevealLaneGasShare`,
`MaxProtectedReveals`) and node-local values (`MaxForkRewindDepth`, `SnapshotRetentionBlocks`) are out.

Changing a constant on purpose: `docs/chain-tag-vectors.md` gains a section with the canonical lines
and a `protocol_constants_digest:` vector; `TestChainTagVectorsDocumentMatchesCode` recomputes both
from the code and fails naming the new digest - the developer updates that one document (and the
pinned digest/tag of `TestChainTagOfPinnedConfig`, which change with it). A guard test
(`TestProtocolConstantsCoverCompiledConsensusValues`) lists the exported constants of `common`,
`params` and `blocks` that are not in the list and not on an explicit exclusion list with a reason, and
fails on a new one.

What an operator sees when two builds differ: `genesisTool tag` prints a different tag (and now also
prints the protocol digest); peers are refused at the handshake ("peer is on another network",
`ErrHandshakeNetwork`, nobody charged); wallets refuse to sign for a node of another tag; a node started
with a new binary on an old database stops at `startChainTag` - its message adds "the binary's protocol
constants or the genesis.json differ (protocol digest <x>)". The rule in `docs/chain-tag-vectors.md`
becomes: "GenesisConfigDigest covers the config AND the binary's protocol constants".

DOCS-01 (IN). `MaxGasUsagePerBlock` becomes its own compiled constant (150,000,000), no longer
`MaxTransactionsPerBlock x 30,000` evaluated at package init from the compiled 5000; `MaxMsgSizeNonce`
and every other size derived from `MaxTransactionsPerBlock` are recomputed in one function called after
genesis applies `max_transactions_per_block` (genesis.go:1065), so a genesis that changes it changes them
on every node alike.

## 12. Other open rows (P11)

| row | decision |
|---|---|
| EVM-10 (plain transfer never runs recipient code) | OUT, not a defect: documented behaviour; text in 3D |
| LEDGER-22 (no gas refund) | OUT, not a defect: fee = price x declared gas is the stated rule; a refund is an economic change for the owner, not this bundle |
| DOCS-01 (derived sizes from the compiled tx count) | IN, section 11 |
| DOCS-02 (a missing genesis field loads as zero) | OUT to 3D: `genesisTool sign` refuses a config with a missing or unknown field (tooling; every node loads the same zero, no split) |
| DEVNET-02 (start difficulty) | IN, section 4 (parameter and controller) |
| FORKCHOICE-02 (no finality / equivocation penalty), -03 (tickets per account) | OUT: design items of size L; known limits |
| EVM-07 (CREATE addresses differ from Ethereum) | OUT to 3D: documentation |

## Frozen vectors and pinned values this bundle changes

- `docs/chain-tag-vectors.md`: the pinned config's marshal line (fields removed), its
  `genesis_config_digest`, `chain_tag_preimage`, `chain_tag`, the new digest rule and the new
  protocol-constants section with its vector; `genesis/chainTag_test.go:57-58` pinned digest and tag.
- New: `crypto/oqs/testdata/kat.json` (`-update-oqs-kat`).
- New pinned test values: the difficulty simulation's expected ranges (Testing), the
  `MaxPrimarySchemeHandshakeBytes` frame test.
- Unchanged: `core/stateDB/testdata/smt_vectors.json` (no tree rule changes); no golden state root
  exists; `ConfigEnc` bytes unchanged.
- `genesis/config/genesis.json` is regenerated by the owner (procedure, step 2-3).

## Testing

Per rule, the guard test and the parity test (check = apply = producer):

- Section 1: `TestAttestationPayIsProRataToMaturedStake` (split over 254 accounts pays what one account
  pays, within the rounding bound; the sum never exceeds S); `TestBonusFromStakeNotCount`;
  `TestNonCountingAttestationNeitherCountedNorPaid` (DELTA-04, block valid, supply follows C);
  `TestWeightsReadBeforeTransactions` (a block whose own transactions unstake an attester pays the
  parent's weights); `TestPrecheckAcceptsWhatBindingAccepts` (q = 1000 bound); parity
  `TestProducerSettlementEqualsValidator` (producer's supply, q and settlement equal
  `VerifyStakeDependent`'s on the same parent, including selection under cap and budget); evidence
  `TestEvidenceCountsOnlyAuthenticatedStake` (never more than the binding rule on the parent's own
  snapshot). Update `attestation_bonus_test.go`, `aud5_3a5_lottery_evidence_test.go`,
  `account/attester_test.go`.
- Section 2: `TestDelegatedViewMatchesOldReaders` (random staking states: every answer equal to the old
  functions); `TestViewBuiltOncePerBlock` (counter).
- Section 4: `TestDifficultyControllerRule` (heights 1-6, clamps both sides, truncation of negative
  steps, max +36); `TestDifficultyAnchorSources` (batch overlay, run overlay, stored chain, local fault);
  `TestDifficultySimulation` (the simulation above, in Go, 20,000 blocks for 1, 4 and 32 validators:
  mean in [9.7, 10.3] s, p90 <= 25 s; half leave and double settle within 40 blocks; skipped under
  `-short`); producer parity `TestWinningSecondUsesBlockDifficulty`.
- Section 5: `TestSignatureFlagMustBeZeroOrOne` (2..255 refused at every listed site),
  `TestTrimmedFalconPaddedRefused`, `TestFixedLengthListMatchesLiboqs` (each listed scheme signs bodies of
  exactly `length_signature` over 20 signatures; Falcon-512/1024 not listed).
- Section 6: `TestKATVectorsVerify`, `TestFlippedKATSignatureFails`, `TestVersionGate` (older refused,
  `-dev` warns).
- Section 7: `TestSchemeChangeSpacing` (replacement and un-pause refused at c + M - 1, accepted at c + M;
  pause accepted at c + 1; record dropped on rewind; read fault = local fault); producer parity in
  `EncryptionChangeRefusal`; existing `keys13_*`, `unpause_gate_test.go` updated to space their
  sequences.
- Section 8: `TestPrimaryReplacementHandshakeBound` + the `tcpip` frame test;
  `TestReplacementWithReplacedKeyLengthRefused`.
- Section 9: `TestOpeningThenAddressRevealRefused` next to
  `TestFilterDropsRevealWhenSenderRegistersInSameCandidate`; `TestRevealFirstBlockStillValid` unchanged.
- Section 10: EIP-3860 boundary tests; `TestWorstCaseBlockSeconds` (heavy, prints only).
- Section 11: `TestChainTagVectorsDocumentMatchesCode` (extended), `TestProtocolConstantsCover...`,
  `TestGenesisDigestChangesWithAConstant`; DOCS-01 `TestDerivedSizesFollowGenesisTxCount`.
- Full suite, `-race` on blocks, services and account; the Docker 3-node harness on a fresh genesis
  (producers keep producing for 1,000 blocks, mean interval 9-11 s, attestations paid).

## Documentation

CLAUDE.md (attestation rules, difficulty rule, canonical signatures, spacing, vote guards, EIP-3860,
protocol digest, start-up liboqs check; the stage 2B (5) and 3B (11) operating rules become rules;
known limits below; rollout), `docs/genesis-procedure.md` (removed and changed fields, start difficulty,
tags compared with one release build), `docs/chain-tag-vectors.md`, `docs/sale-runbook.md` (new store),
README (operators: install liboqs 0.13.0), the verification table rows.

## What is left to the builder

Names of functions and errors not fixed above, the `TimeSource` and view plumbing, log wording, test
fixtures. Every number, formula, list and record layout above is fixed.

## Known limits after 3E

1. Block times stay geometric: p90 ~23 s, p99 ~48 s at a 10 s mean; settling after a large stake loss
   takes minutes to an hour (31 of 32 leave: ~16 min).
2. The first attesters on a chain share the whole attestation share until others stake (pay is pro rata
   to attester stake, open question 2); attester stake withheld from other producers buys at most
   (1 + W/E_all)^0.415 odds for its owner's blocks, at the cost of its pay in theirs.
3. Producers choose their timestamp among their winning seconds (section 3).
4. A pause within a week after a spare replacement still voids spare keys vouched by the primary
   (section 7); recovery from a broken primary takes at least two weeks on the spare alone.
5. Unpadded Falcon, if adopted, keeps several encodings within its maximum length.
6. The protocol constant list is kept by hand; the coverage test catches exported constants only, not a
   changed rule in code (`ProtocolVersion` and `EVMRules` are bumped by hand).
7. The gas limit is still unmeasured against real cost until the owner runs the benchmark; state growth
   stays priced by gas only (EVM-09 rest).
8. Evidence paths judge attestation weights on a snapshot up to 36 blocks old (node-local).
9. Inherited unchanged: FORKCHOICE-02/-03, stage 2B (1)(2), 2C (2)-(5), 2D's limits, 3A/3B limits not
   closed here; native state O(accounts) until 3F.

## Open questions

1. **Validators' fresh oracle proofs in the bonus.** Designed: only attestations count (A over C). (a)
   as designed - a validator coalition gains nothing by withholding its nonces; validators' proofs lose
   their bonus incentive to be embedded (they stay needed for the price). (b) count validators' fresh
   proofs too, by matured stake - in a small network every block then gets nearly the full bonus and a
   coalition of validators withholding its nonces from others gains up to (2/(2-f))^0.415 (f its stake
   share: 1.078 at a third, 1.127 at a half) at no cost. Recommendation: (a).
2. **Reward denominator.** Designed: `E_att` (attesters collectively get the 10% share when all
   attest; a lone attester of 10 QWD on today's testnet earns 4.14 QWD per block until others join).
   Alternative: `E_all` (attester yield per coin fixed at S/E_all, no windfall; with validators holding
   most stake, most of the share is never minted - on the shipped genesis a 2,540-QWD attester set earns
   0.0105 QWD per block instead of 4.14). Recommendation: `E_att`, the owner's 10% intent; choose
   `E_all` if the windfall is unwanted on the public testnet.
3. **Spacing scope (KEYS-10).** As stated by the controller and designed: replacements and un-pauses
   are spaced (broken-primary recovery >= 14 days, spare alone and unpausable meanwhile). Narrower: only
   a spare replacement is spaced (>= M after any change) - it keeps the protection (only a spare
   replacement voids keys vouched in by a recent change; a primary replacement and an un-pause break
   nothing) and lets a broken primary be replaced and un-paused as fast as the quorums allow.
   Recommendation: the narrower rule.
4. **Variable-length schemes.** Designed: allowed with `1 <= len <= max`. Alternative: refuse a
   replacement by a scheme outside `FixedLengthSignatureSchemes` (Falcon-512, Falcon-1024) in
   `checkEncryptionChangeShape`, so every signature has exactly one encoding. Recommendation: refuse
   (nothing uses them; the defaults moved to Falcon-padded for this reason).
