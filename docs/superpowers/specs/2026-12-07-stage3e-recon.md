# Stage 3E reconnaissance: the consensus bundle

Code facts for the design of stage 3E, the changes that alter block or transaction validity or
the state commitment and therefore ship with the next genesis (no activation heights; rules hold
from height 0). Read at dev 80c8fa1 (worktree `feature/audit-1205-stage3e`). Nothing here is a
recommendation; where an option is named, its consequences are stated.

Measurements were made with throwaway tests that are not committed (removed after the run): a
simulation of the lottery and difficulty controller outside the repository, and timing tests in
`account/`, `blocks/` and `crypto/oqs/` on the development machine (24 threads, liboqs reporting
`0.13.0-dev`). Line numbers are at 80c8fa1.

Sources: `docs/superpowers/specs/2026-12-07-stage3-reverification.md` (rows named below),
`docs/superpowers/specs/2026-12-05-audit-1205-verification.md`, `/home/wonabru/qwid-node/FINDINGS.md`
(the audit's summary table; `ENGINEERING_HANDOFF/` is absent).

## Rollout facts (once)

- A new genesis is made per `docs/genesis-procedure.md`: operators make wallet 0 and send their two
  public keys (step 1), the owner assembles `genesis.json` with a new `date` (step 2), the genesis
  operator runs `go run ./cmd/genesisTool sign` (step 3; every run gives a new ChainTag because the
  randomized genesis-transaction signatures are inside the digest), every operator compares
  `genesisTool tag` and starts on an empty `~/.qwid/db` (step 4).
- What it resets: the whole chain database (blocks, accounts, staking, DEX, EVM store, key registry
  `PR/PB/PS/PJ`, pools). Wallet files and identity addresses survive (addresses are derived from the
  keys, not the network). The ChainTag changes, so every signature, recovery secret
  (`wallet.RecoverySecret`) and RANDAO seed of the old network is void on the new one; every
  non-genesis address must open itself again; recovery commitments, policies, locks and binds are
  gone unless genesis sets them; the saleBot store pinned to the old tag refuses to start
  (`store.PinChainTag`); the website's paying wallet must be funded and opened again.
- Compiled constants are NOT part of the ChainTag or the `GB` handshake value except through the
  genesis header bytes (item 12), so a code-only consensus change shipped without a new genesis
  splits silently. Stage 3E must ship with a new genesis and every node upgraded at once.
- Frozen vectors and pinned values any 3E item could invalidate:
  - `core/stateDB/testdata/smt_vectors.json` (`TestVectors`, regenerate only with
    `-update-smt-vectors`): touched only if NETWORK-07 option (b) changes `smt.go`'s shared rules;
    new native trees with their own tags would need NEW vector files, not edits.
  - `docs/chain-tag-vectors.md` (`genesis.TestChainTagVectorsDocumentMatchesCode`) and the pinned
    digest/tag in `genesis/chainTag_test.go:57-58` (`TestChainTagOfPinnedConfig`): change if DOCS-03
    folds a protocol hash into the digest or the ChainTag derivation, or if any `Genesis` field is
    added without `omitempty` (e.g. new attestation parameters for DELTA-02).
  - CRYPTOIMPL-05 (suite ids) changes the 33-byte `ConfigEnc` encoding, hence every genesis header,
    the vote bytes in nonces and the scheme-config tests (`blocks/encryption_vote_test.go`).
  - No golden state-root hash exists in the tests (grep for 64-hex literals finds only
    `genesis/chainTag_test.go`, bip39, hexutil, abi, blake2b); state-root tests compare roots
    relatively (`blocks/stateRoot_prefixfree_test.go`, `stateRoot_staking_test.go`).

---

## 1. DELTA-02: attestation bonus and reward farming

Finding: one party operating many cheap attester accounts raises its lottery odds and takes most of
the attestation reward. Re-verification: OPEN, live on the testnet (`genesis.json` switches it on).

Code today.
- Who attests: `account.IsAttester` (account/accountsStakingStates.go:390): the address is the
  account's operator for the block (`operatorAt`), the account is NOT producer-eligible
  (`eligibleOperatorOf`, :355, i.e. below `MinStakingForNode` or outside the top 128 or no
  operator), its total stake >= `MinStakingForAttester` and its matured stake
  (`MaturedStakeInDelegatedAccount(n, height-1, MinNumberOfBlocksInStake)`) >= the same. Maturity is
  36 blocks (common/const.go:29, compiled). An operational own stake may be as small as
  `MinStakingForAttester` when attestations are on (`blocks.MinOwnStake`, processTransaction.go:1519).
  The first staker of an empty account becomes its operator at once (CLAUDE.md, operator rules).
- Nothing limits how many accounts one address or identity operates. `AuthenticateAttestations`
  (blocks/attestations.go:104) refuses only an attestation for the producer's OWN delegated account
  (:140) and a repeated account (:143); the producer's operator may operate and attest for any number
  of other accounts.
- Bonus: `attestationCount` (attestations.go:50) counts distinct non-producer delegated accounts whose
  fresh nonce (height = block height, `OptData[8:40]` = parent hash) is embedded as an attestation OR
  an oracle proof; `validProofWithAttestations` (blocks/proofOfSynergy.go:23) accepts
  `num^10 * D^10 <= 2^e * (D + min(a, D))^10`, D = `AttestationBonusDenominator`. Consumers:
  `CheckLottery` (blocks/lottery.go:86, called from `checkBaseBlock`, processBlock.go:286),
  `WinningSecond` (lottery.go:106) via `CandidateAttestationCount` (attestations.go:283) in
  `ProducerMayTry` (services/blockCreation.go:59-61) and `CreateBlockFromNonceMessage` (:115-121),
  and the node-local `CheckLotteryEvidence` (blocks/lotteryEvidence.go:61; counts only authenticated,
  authorised nonces on our snapshot, :92-139) used by `linkedHeader` (services/syncService/
  fork_verify.go:212) and the fork gate (`competingBlockValidOn`, :123, evidence at :253; A4 on the
  snapshot at :149).
- Reward: `AttestationRewardSplit` (attestations.go:241): producer gets `AttestationProducerPerMille`,
  each embedded attestation `(R - producer)/AttestationSlots`; `MintedReward` (:252) mints only filled
  slots; `payBlockRewards` (processBlock.go:1641) pays each slot into the attester's delegated account
  with no operator fee (pro rata to its stakers). The producer filter `AuthorizedAttestations`
  (:182/:190) embeds every authorised attestation it holds, account order, up to the slots and
  `MaxAttestationBudgetBytes` (512 KiB, const.go:192).
- Parameters: genesis.json:55-58 `attestation_slots` 255, `attestation_producer_per_mille` 900,
  `attestation_bonus_denominator` 254, `min_staking_for_attester` 1,000,000,000 (10 QWD); applied in
  genesis.go:1197-1205; compiled defaults const.go:58-68 (slots 0 = off).

Numbers with the shipped genesis.
- Block reward at the start: `GetReward` = (2.3e17 - 2.3e16) x 2e-8 = 4.14e9 base units = 41.4 QWD
  (account/reward.go:17). Producer 37.26 QWD; one slot = 4.14e8 / 255 = 1,623,529 = 0.016235 QWD.
  At most 254 slots can be filled (one per non-producer delegated id), so 1/255 of the 10% is never
  minted.
- Maximum bonus: a = 254 distinct accounts. With V validators the non-producer validators' fresh
  oracle proofs count too (V-1), so an attacker needs 255 - V attester accounts; on the one-validator
  testnet 254 accounts x 10 QWD = 2,540 QWD (recoverable stake) plus 254 stake fees, matured 36 blocks.
- What the bonus buys: the THRESHOLD doubles, but `lotteryValue` is the AND of the ticket's halves
  (bits are 1 with probability 1/4), so P(num <= 2T) / P(num <= T) = 4/3. Measured per second at
  difficulty 500..3000: win probability x1.333 at a = 254 (simulation; and 477 vs 354 wins in 100,000
  evaluations at difficulty 2000). The audit table's "2x win threshold" is a 1.33x win probability.
- Reward share: 254 attester accounts take 254/255 of the attestation reward of every block that embeds
  them = 4.12 QWD per block, ~24,600 QWD a day at the measured mean interval (~14.5 s, item 5),
  ~35,600 at 10 s - on 2,540 QWD of stake. Honest producers embed them (the filter takes all).
- Exclusivity trade-off: an attacker who broadcasts its attestations is paid in every block but gives
  every producer the same bonus (then difficulty rises and nobody gains odds); one who withholds them
  gets the 1.33x odds only for its own producing accounts and is paid only in its own blocks.

What a fix must change, everywhere at once.
- Any change to who counts or who is paid touches `attestationCount`, `AuthenticateAttestations`,
  `AuthorizeAttestationSigners`, the producer filter `authorizedAttestations`,
  `CandidateAttestationCount` (follows `attestationCount`), `MintedReward`/`payBlockRewards`/the
  supply in `CreateBlockFromNonceMessage` (blockCreation.go:125) and the check at processBlock.go:1094,
  and the node-local `authenticatedBonusWins` / `AuthorizeAttestationSignersIn` (lotteryEvidence.go:92,
  :151) so the evidence paths never count what validation refuses. The nonce service's role decision
  `nonceSenderRole` (services/nonceService/serviceNonce.go:385) decides which nonces are stored as
  attestations.

Open choices and consequences.
- (a) Raise `min_staking_for_attester` (a genesis field, no code): cost of the full bonus scales
  linearly: 1,000 QWD -> 254,000 QWD; 10,000 -> 2.54M QWD. Reward farming becomes ordinary yield only
  when the per-slot reward is proportional to stake, which (a) alone does not do.
- (b) Pay and count per distinct operator identity: evaded by using 254 identities (an opening each,
  ~one fee); changes little.
- (c) Weight the reward by attester stake instead of per slot: reward share = stake share, so farming
  equals staking; needs a new split rule (consensus, M) and a deterministic stake read in
  `payBlockRewards`.
- (d) Smaller or stake-weighted bonus: a larger `attestation_bonus_denominator` with the same cap only
  slows the ramp; a stake-weighted bonus (bonus from the matured stake of counted accounts / eligible
  stake) removes the account-count lever but needs stake reads in `CheckLottery` (today it reads
  structure only, a property the evidence design relies on).
- (e) Turn attestations off (`attestation_slots` 0): no code; the reward and bonus disappear.

Tests: `account/attester_test.go`, `blocks/attestation_bonus_test.go` (`TestLotteryBonusZeroIsThePlainRule`,
`TestCheckLotteryCountsTheEmbeddedAttestations`, `TestWinningSecondCountsTheAttestationsHeld`),
`blocks/aud5_3a5_lottery_evidence_test.go`, `oracles/attestations_test.go`.

Bigger/smaller than audited: smaller in odds (1.33x, not 2x); the reward farming is the larger effect
(about 10% of issuance for 2,540 QWD). Size: S if only genesis parameters change; M for (c)/(d).

## 2. DELTA-04: the lottery count ignores `ProofCounts`

Finding: the bonus counts validator nonces and attestations whose second-signature rule fails; price,
votes and the producer's proof filter apply that rule. Re-verification: OPEN.

Code today.
- `ProofCounts` (blocks/oracleProofs.go:231): with the primary paused, a proof counts only if
  secondary-signed; with the primary live, a signer holding an eligible spare key
  (`pubkeys.SecondFactorKeysAsOf`, live key older than `SecondFactorKeyAgeBlocks` or not voidable)
  counts only with a primary signature AND a valid second signature (flag byte exactly 1, :262) by one of
  those keys; a signer without one counts with one signature. A registry fault raises a local fault.
- Users: `authenticateOracleProofs` (:64, non-counting proofs stay valid but are left out of the
  price, :85), the vote tallies (blocks/encryptionVote.go:441, :499), the producer's oracle-proof
  filter `filterPausedProofs` (:276, inside `authorizedOracleProofs` :408), and the node-local nonce
  replacement (services/nonceService/onmessage.go:621, KEYS-04).
- `attestationCount` (attestations.go:50) applies only the paused-primary gate (:64). So do
  `AuthenticateAttestations`, `authorizedAttestations` (:211) and `authenticatedBonusWins`
  (lotteryEvidence.go:119). Rewards are paid per embedded attestation (`attestationPayees`,
  :263) regardless of `ProofCounts`.
- Consequence: the producer's own candidate count is exact for oracle proofs (its filter applies
  `ProofCounts`) but counts non-counting attestations; a third party's block may embed non-counting
  oracle proofs AND attestations and both raise its bonus. Practical reach: a forger of the primary
  scheme only (needs to forge the victim's primary signature); gain <= the 1.33x odds of item 1; the
  reward of a forged attestation goes to the victim's account.

What a fix must change: `attestationCount` (and so `CheckLottery` and `CandidateAttestationCount`),
`authenticatedBonusWins`, and the attestation rules themselves. `ProofCounts` reads the registry as of
`lastBlock`; the evidence path reads as of min(parent, our height) (ruling R14) - the two must agree
on what is read. Cost: one `SecondFactorKeysAsOf` read per counted nonce plus at most one MAYO-2
verify (~13 us) when the signer has an eligible spare.

Open choice: what a non-counting ATTESTATION is.
- Refuse it (`AuthenticateAttestations` error): block invalid; the producer filter must drop it;
  simplest invariant ("embedded = counts = paid").
- Keep it valid, not counted for the bonus but paid: reward and bonus diverge; `MintedReward` keeps
  `len(atts)`.
- Keep it valid, neither counted nor paid: `MintedReward(…, k)` must use the counting number, and the
  supply check, `payBlockRewards` and the producer's supply line change with it.
Oracle proofs stay valid when not counting (price/vote design); only their bonus contribution changes.

Tests: `blocks/keys04_proof_counts_test.go` (`TestKEYS04ProofCountsIsTheBlockPredicate`),
`services/nonceService/keys04_replace_test.go`; none covers the bonus with non-counting nonces.
Size S. Smaller than it reads: only a primary forger benefits.

## 3. DELTA-06: `IsAttester` / `delegatedTotalsOf` cost (node-local)

Finding: every eligibility question rescans every staking entry. Re-verification: OPEN, no consensus.

Code today: `delegatedTotalsOf` (account/accountsStakingStates.go:340) sums every entry of all 256
delegated accounts; called once per `IsTop128StakingNode` (:291), `IsEligibleDelegatedAccount` (:327),
`GetStakedInEligibleDelegatedAccounts` (:312) and `IsAttester` (:390), which also runs
`maturedStakeOf` over the account's entries and detail maps (account/stakeAccount.go:581). Per-item
callers: `AuthorizeAttestationSigners` (attestations.go:157, from `VerifyStakeDependent`,
processBlock.go:106), `AuthorizeOracleProofSigners` (oracleProofs.go:358), the producer filter
(attestations.go:224), the nonce service per received nonce (`nonceSenderRole`, serviceNonce.go:386
and :389 - two full scans), `stakeAndOperatorOfDelegated` per id in the quorum checks
(encryptionVote.go:391). The snapshot side already computes totals once per call
(`StakingSnapshot.View`, account/stakingSnapshot.go, AUD5-3A-5).

Measured (throwaway test, entries spread over 254 non-eligible accounts, operator set so the maturity
scan runs): per `IsAttester` 12 us at 1,000 entries, 105 us at 10,000, 1.32 ms at 100,000; 255 calls
3.1 ms / 26.6 ms / 337 ms; `IsTop128StakingNode` the same order (318 ms for 255 at 100,000). Per block
on a validator at 100,000 entries: block check (~254 attestation + proof authorisations) ~0.33 s,
producer filter ~0.33 s, nonce receipt up to 2 x 255 scans ~0.67 s. Cost to create 100,000 entries:
10 QWD each as operational stakers = 1M QWD, recoverable (the audit's figure holds).

Where a cache could sit: a per-block view of the LIVE staking state (totals once, as
`SnapshotView` does) passed from `VerifyStakeDependent` to both authorisation loops and from the
producer to its filters; or a generation counter bumped by every staking mutation with memoized
totals (all mutations go through `account` under `StakingRWMutex`). Neither changes a verdict. If 3E
changes attester rules (item 1) the same view should serve them. Size S-M; not consensus.

## 4. FORKCHOICE-04: the timestamp is any winning second, not the first

Finding: validators accept any second in (parent, now+15] that wins. Re-verification: OPEN; the
audit's motive (grinding via the operator address, GOV-03) is already closed.

Code today: `validateBlockTimestamp` (processBlock.go:26; called :365) requires ts > parent and
ts <= now + `MaxBlockForwardInTime` (15 s), plus the gap rule with `MaxBlockTimeInterval`;
`ValidDifficulty` (proofOfSynergy.go:56, processBlock.go:374) derives the difficulty from the interval;
`CheckLottery` judges the ticket of ts. Producers use `WinningSecond(parent, delegated, h,
now-5, now, a)` (lottery.go:106; blockCreation.go:61, :119): the earliest winning second of the last
`producerLookbackSeconds` (5). `BetterAtEqualHeight` (lottery.go:124) prefers the earlier second, then
the smaller ticket, then the smaller hash; used by `strongerBranch` (fork_verify.go:354) and
`betterTipAtOurHeight` (:437). Live nodes hold a future block until its second and leave one stamped
more than 15 s ago to sync (`liveAdoption`, services/nonceService/onmessage.go:537).

What freedom is left today. The ticket is H(NonceMessage(ts, delegated, parent mix, height))
(lottery.go:48): one ticket per delegated account per second. For equal-height races the earliest
winning second is always the best choice, and a producer may already stamp it (back-dating to its own
first winning second, withheld and released later, is possible WITH or WITHOUT the rule - the rule does
not stop withholding). What the rule removes: choosing a LATER winning second, which (i) lowers the
block's own difficulty by 10 when the interval is >= 14 s or avoids +10 when <= 7 s (AdjustDifficulty
uses the block's own interval), steering the next block's difficulty by one step, and (ii) picks the
block's TIMESTAMP among several winners (EVM TIMESTAMP, escrow/time readers).

The bonus makes "first" ambiguous. Whether a second wins depends on `a`, the count of attestations the
PRODUCER chose to embed. The win set is monotone in `a`, so with the block's own `a` the earliest
winning second is the earliest of its seconds; but by embedding fewer attestations a producer makes
earlier seconds lose and may stamp a later one. Definitions: (1) "no earlier second wins with the
block's own `a`" - the producer still chooses among {first(a) : a <= held}; (2) "no earlier second wins
with a = 0" - refuses less, same residual choice. Neither is choice-free while the bonus exists; with
attestations off (item 1 (e)) both are exact.

Cost per block check: (ts - parent.ts - 1) extra evaluations of `lotteryHash(NonceMessage)` +
`validProofWithAttestations`. Measured ~0.92 us (a = 0) / ~1.08 us (a = 254) each. Typical gap (median
10-11 s, item 5): ~10 evaluations, ~10 us. Worst gap: unbounded after a halt (the gap rule only bounds
blocks stamped in the future); a day = 86,400 evaluations ~ 90 ms, once. The difficulty is constant for
every second >= 14 (one step), so nothing is saved by skipping.

Other places: `linkedHeader` and the fork gate would need the same rule. Evidence counts only
authenticated nonces (<= the structural count); a sound node-local check is "ts wins with the
authenticated count AND no earlier second wins with the STRUCTURAL count `attestationCount`" (a
padded body only hurts its own producer: BodyHash binds it). Producers: `WinningSecond` with
from = parent.ts + 1 instead of now - 5.

Honest producer offline at its first winning second: under the rule its later tickets for that height
are invalid, so it skips the height (others produce). Today it can use any winning second of the last
5 s; with the rule a node whose first winning second lies more than ~5 s back (assembly or delivery
lag) cannot produce that height at all. With one validator a missed first second stalls nothing only if
the validator can still stamp it (it may stamp a past second as long as live nodes adopt it: stamped
more than 15 s ago means sync only). Per-account per-second win probability at steady state is ~0.1/N
(item 5), so first winning seconds are spread and a lag of a few seconds loses roughly the share of
heights whose first win falls in that lag.

Tests: `blocks/lottery_test.go` (`TestWinningSecondIsTheEarliestThatWins`,
`TestLotteryIgnoresWhatTheProducerChooses`), `services/syncService/h2_fork_gate_test.go`.
Size S code, but the definition choice is genuine. Smaller than audited: no grinding remains; the gain
is one difficulty step and timestamp choice.

## 5. DEVNET-05: difficulty adjustment

Code today: `AdjustDifficulty(last, interval)` (proofOfSynergy.go:60): interval > 13.3 s (i.e. >= 14)
-> last - `DifficultyChange`; interval < 7.52 s (<= 7) -> + `DifficultyChange`; else unchanged; clamped
to [1, 0xff00]. `DifficultyChange` = 10 and `BlockTimeInterval` = 10 come from genesis
(genesis.json:6, :10); the 1.33 factor is compiled. The lottery uses `e = 1280 - difficulty/10`
(proofOfSynergy.go:28), so one step of 10 is exactly 0.1 bit of threshold; `difficulty_multiplier`
(genesis.json:9) feeds only the dead `minimalHashProof` (:46, no caller) - the genesis field has no
effect. Above difficulty ~12,809 e < 0 and no ticket wins (only num = 0), so the clamp 0xff00 is a dead
zone. Inputs: parent difficulty and the block's OWN interval - a later second carries an easier
threshold for that very block. Start value: genesis.json:4 `difficulty` 10 (per-second win probability
0.996 per account).

Per-second win probability of one account (computed exactly from the bit distribution): d=500 0.237,
d=800 0.100, d=1000 0.056, d=1500 0.013, d=2000 0.0032; x1.333 with a full bonus.

Simulation (1,000 blocks, every validator one ticket per second, instant propagation):

| validators | first 100 blocks mean | steady mean / median / p90 / max (last 500) | final d |
|---|---|---|---|
| 1 | 3.9 s | 15.2 / 11 / 36 / 115 s | 860 |
| 4 | 2.0 s | 14.7 / 10 / 34 / 73 s | 1380 |
| 32 | 1.0 s | 14.5 / 10 / 33 / 96 s | 2110 |
| 4 -> 2 (half leave) | first 50: 26.1 s | 15.6 / 11 / 34 / 134 s | 1180 |
| 32 -> 16 | first 50: 23.2 s, first 200: 18.4 s | 14.3 / 10 / 33 / 104 s | 1880 |

With a = 254 the steady figures are the same (difficulty absorbs the bonus: 990 / 1460 / 2190).
The audit's "mean ~14.3 s, minute-long gaps routine" holds. Convergence from 10: one +10 step per fast
block, ~85 blocks for one validator, ~210 blocks (~3.5 min at 1 s) for 32. Halving the validators
needs ~24 slow (>= 14 s) blocks to lower d by ~240.

What depends on the declared difficulty: `ValidDifficulty` in `checkBaseBlock` (processBlock.go:374)
and `linkedHeader` (fork_verify.go:224), `CheckLottery` / `CheckLotteryEvidence` (they read
`h.Difficulty`), producers' `WinningSecond`. Fork choice has no cumulative-work rule (length, then
`BetterAtEqualHeight`), so difficulty matters for validity and pacing only.

Open choices: (a) proportional step (size from the deviation) - one function, parent-only inputs kept;
(b) EMA or window controller - needs older timestamps: the grandparent is available in validation and
in a consecutive sync batch, but the fork gate judges a competing block with our block index-1 as
parent; a header field holding the EMA avoids lookups but changes the header format; (c) take the
difficulty from the PARENT's interval instead of the block's own: removes the self-easing that produces
the 14.5 s mean and makes the difficulty constant over seconds (simplifies item 4) but needs the
grandparent timestamp. A start value near the expected steady state (e.g. ~800 for one validator,
~2,000 for 32) is a genesis parameter (DEVNET-02's low-difficulty loop is worst at 10). Tests:
`blocks/proofOfSynergy_test.go` (`TestAdjustDifficulty`, `TestValidDifficulty`). Size M.

## 6. CRYPTOIMPL-02: flag byte and exact signature length

Finding: one signature has several accepted encodings. Re-verification: OPEN.

Code today.
- Encoding: `Wallet.Sign` (wallet/wallet.go:1708) prefixes 0 (primary) or 1 (secondary).
- `wallet.Verify` (:1756): `primary := sig[0] == 0` (:1770) - ANY non-zero flag selects the secondary;
  the rest goes to liboqs; the public-key length must match the scheme; no signature-length check.
- The same flag reading: `common.Signature.Init` (common/types.go:474-483), `Transaction.Verify`
  (transactionsDefinition/transaction.go:705), `SignatureSlot` (:1202, slot 2 for any non-zero),
  transactionsDefinition/keyRegistration.go:179, transactionsDefinition/recovery.go:272, blocks/baseBlock.go:220 (header), oracleProofs.go:238/:258,
  attestations.go:79. The nonce second signature requires flag exactly 1 (oracleProofs.go:262).
- liboqs behaviour (measured, liboqs `0.13.0-dev`): Falcon-padded-512 verifies a signature with its
  trailing zero bytes removed (sample: 666 bytes with 11 trailing zeros; the 655-byte form verifies;
  an appended byte is refused "incorrect signature size"); MAYO-2 needs exactly 186 bytes. So a
  primary signature has (k + 1) accepted encodings (k = its trailing zeros) and a secondary one 255
  (the flag byte).

Malleability today: `tx.Hash` is computed over `GetBytesWithoutSignature` (+ ContractAddress for DEX)
(transaction.go:269, :305) - the signature is NOT in the hash; `BlockHash`/`BlockHeaderHash` exclude
the header signature; merkle roots, `D0`/`TT`/`IX`/`BT` keys are hashes. Embedded nonces are bytes
under `BodyHash`, but the producer fixes them before signing. So a relay can re-encode a transaction,
nonce or header signature without changing any hash or any consensus state: nodes may store different
body bytes for one hash (pool de-duplication keeps the first copy; `DETS`/explorer bytes may differ),
and a relayed nonce re-encoded before a producer embeds it is still valid. Signatures inside OptData
(address-opening signature, proof of possession, the nonce second signature) are covered by the hash.
No double-spend, replay or state divergence found.

What a fix changes: `wallet.Verify` (flag in {0, 1}; length == the scheme's signature length for
fixed-length schemes) and every flag reader above (they must agree, or a transaction passes one reader
and fails another); the P2P handshake verifies through the same `Verify` (tcpip/handshake.go, msg2/
msg3) - a flag day already exists there. Open: what "exact length" means for a variable-length scheme
(Falcon-512 unpadded, max 752, measured 654): require the canonical compressed length liboqs produced
(no padding accepted) or refuse such schemes in `checkEncryptionChangeShape`; padded Falcon needs
"exactly 666", which then rules out the trimmed forms. Tests: none for flag values 2..255 or trimmed
Falcon. Size S (~15 lines + tests); consensus because it narrows the accepted set.

## 7. CRYPTOIMPL-05 (and -04): schemes identified by name and lengths

Code today: `ConfigEnc` (crypto/oqs/encryptSchemes.go:23): name (20 bytes), public-key, secret-key and
signature lengths, pause byte; 33 bytes exactly (`totalLength`, :19; parser :92). It travels in every
header (`Encryption1/2`, in the header hash and so in the genesis hash `GB`), in every validator nonce's
votes, and is validated by `VerifyEncConfig` (:135: a keypair generation, the lengths compared).
`checkEncryptionChangeShape` (blocks/encryptionVote.go:127) compares names and key lengths
(`sameKeyLength`, :511). Nothing binds the implementation: two liboqs builds with one name and one set
of lengths but different algorithms (MAYO round 1 vs 2) agree on every config byte.
CRYPTOIMPL-04: `oqs.OQSVersion()` (crypto/oqs/oqs.go:37) has no caller; CI pins liboqs "0.13.0"
(.github/workflows/ci.yml:18) while this development machine reports `0.13.0-dev` - whether its MAYO-2
is round 1 or 2 cannot be told from sizes (4,912 / 186 in both), which is the finding itself.

What a suite id would be bound into: the `ConfigEnc` bytes (header slots, vote payloads, genesis
header), hence the genesis hash and every signature-scheme vote; optionally a known-answer digest
(H(pk || msg || sig) of a fixed vector) that `VerifyEncConfig` checks against the local liboqs, so a
node with another implementation refuses the config instead of forking on the first signature.
Consequences: a format change of the 33-byte encoding (parser, cache, `GenerateBytesFromParams` in
rpc/server/server.go:528,655 and the Qt/web vote builders, `encryption_vote_test.go`); every genesis
signs it. The node-local alternative (version pin + per-scheme KAT at start-up) catches a wrong library
without consensus change but cannot stop a network-wide vote naming an ambiguous scheme. Size: KAT +
pin S (node-local); suite id in consensus M.

## 8. KEYS-10 part 2: spacing between scheme changes

Finding: after a spare replacement, the new spare keys of ordinary identities are vouched by the
primary (voidable, slot-1 mask) for `RecoveryCommitMaturityBlocks` (60,480 blocks, ~1 week); a primary
pause inside that week voids them, and an identity without a matured recovery commitment C has no exit.
Re-verification: OPEN (design).

Rules today (blocks/encryptionVote.go, processBlock.go):
- Thresholds (`voteThresholdMet`, :86): pausing the live primary 1/3 of eligible stake; every other
  change (replacement, un-pause) 2/3.
- Shape (`checkEncryptionChangeShape`, :127): one slot per block (`checkEncryptionSlotChanges`,
  :232); a replacement only of a paused scheme, starting paused; the spare replaceable only while the
  primary is live.
- Pause: only the PRODUCER must hold a key of the scheme that becomes active that this pause does not
  void (`checkPauseLeavesRegisteredKey`, processBlock.go:425/:461-477). No stake quorum of surviving keys.
- Spare replacement: producer rule (:447) plus `checkSpareReplacementKeyQuorum` (:282): operators of
  2/3 of the eligible stake hold a primary key a slot-2 break does not void.
- Un-pause: producer key (:436) plus `checkUnpauseKeyQuorum` (:351), 2/3 holding a key of it.
- Breaks and voiding: `brokenSlots` / `slotChangeBreaks` (blocks/recovery.go:313, :337): pause of the
  live primary = slot 1, spare replacement = slot 2; `pubkeys.voidedBy` (pubkeys/registryHeight.go:362)
  voids voidable keys whose mask meets the slot and registered < 60,480 blocks before; break heights
  in `PB` (`RecordSchemeBreak`, :210), replaced schemes in `PS` (`RecordRetiredScheme`, :293).

What the existing rules already guarantee: a spare replacement cannot strand 2/3 of the validator
stake's primary keys; an un-pause cannot activate a scheme 2/3 hold no key of. Nothing protects
ordinary identities. A pause within a week of a spare replacement is ALREADY hard for validators: the
producer needs a non-voidable key of the new spare (an opening or reveal after the replacement, or a
committed-spare registration whose commitment was set by an opening) - an old validator's new spare
key, vouched by the primary, does not qualify. So a spacing rule mostly formalises what the producer
rule makes rare, but it also binds the producers that do hold such keys.

A spacing rule "no second scheme change within M blocks of the last" must decide:
- Direction 1 (this finding): a primary pause within M of a spare replacement. The conflict: that pause
  is the emergency response to a broken primary; refusing it leaves forgeable primary signatures live
  for up to M blocks (a week). Allowing it strands phrase-less identities and validators whose new spare
  is voidable.
- Direction 2 (audit's third sequence): a spare replacement within M of a primary replacement/un-pause
  (new primary keys were vouched by the spare, slot-2 mask) - the 2/3 quorum covers validators only.
- Exceptions to consider: un-pause and the second half of "pause, replace, un-pause" sequences (they
  break nothing - `slotChangeBreaks` returns 0); a pause when the spare-break was itself an emergency.
- Inputs exist: the last break height per slot is in `PB` as of the parent (registry read, local-fault
  semantics apply); replacement heights in `PS`. The rule would sit in `checkEncryptionSlotChanges` (both
  `CheckBaseBlock` and `VerifyEncryptionVotes`) and in the producer's `EncryptionChangeRefusal` (:470),
  so producers never propose what validators refuse.
The wallet half (web/website wallets deriving C from a random secret in the wallet file) is not
consensus and removes most of the stranding; with C matured an identity recovers by reveal (pause-exempt).
Tests: `blocks/keys13_*_test.go`, `blocks/unpause_gate_test.go`. Size S for the rule; the exception set
is the design question.

## 9. KEYS-08 residual: opening, then address reveal, of one sender

Confirmed. `checkOneRevealPerIdentity` (processBlock.go:488, called in `judgeBlockTransfers` :806)
counts only `IsRecoveryReveal` transactions (recipient `RecoveryRevealAddress`, which includes address
reveals, transactionsDefinition/recovery.go:171/:611); an opening is a commitment registration to
`RecoveryCommitAddress` and is not counted. Sequence: an address whose identity is
IdentityAddress(K1, K2) with K1 of a RETIRED scheme and K2 of an in-force scheme, no key registered,
no commitments, a matured bind for tag(K1). Both verify as of the parent: an opening by K2 (partner
kid(K1)) and an address reveal by K1 (partner kid(K2), new key X != K2 - else the one-registration-
per-key-id rule refuses the block). Order opening then reveal: the opening applies (`SetOpeningSpare`
puts SpareCommit in force), then the reveal fails at blocks/recovery.go:40-41 ("opened before its
address reveal applied") and the whole block fails application. Order reveal then opening applies
(`TestRevealFirstBlockStillValid`, blocks/audit_1205_state01_test.go:95).

Who pays: nobody's state changes - the block is not applied and the state returns to the parent. In the
node's own block the failing transaction is blocked outright (`removeFailedTransaction` ->
`RemoveBlockBreakingTransactionByHash`, processBlock.go:1121); in another producer's block it is
ban-counted. Honest producers never build the pair: `withoutRevealsOfRegistrants`
(processTransaction.go:472) holds the reveal back. Only a producer that assembles the pair itself loses
its block, and both transactions need the identity's own keys.

Closing rule (one condition): in `checkOneRevealPerIdentity`, remember senders of commitment
registrations and refuse an address reveal whose sender sent one EARLIER in the block. The filter then
becomes a mirror of the check (it can keep holding the reveal back). Tests to add next to
`TestFilterDropsRevealWhenSenderRegistersInSameCandidate`. Size S.

## 10. EVM-09: gas limits against real cost

Constants: `MaxGasUsage` 13.7M per transaction / EVM call (common/const.go:32; genesis `max_gas_usage`);
`MaxGasUsagePerBlock` = `MaxTransactionsPerBlock` x 30,000 = 150M (:40), computed at package init from
the COMPILED 5000 (DOCS-01: genesis changes `MaxTransactionsPerBlock` but not this); block interval 10 s.
The block check sums declared gas (processBlock.go:941); the reveal lane takes a tenth
(`RevealLaneGasShare`, common/recovery.go:49; blocks/revealLane.go:162).

Gas schedule facts: Merge rules with Berlin access lists (cold SLOAD 2,100, params/protocol_params.go:62;
core/evm/operations_acl.go); MODEXP priced by EIP-2565 (`bigModExp{eip2565: true}`,
core/evm/contracts.go:86), not the later repricing; no EIP-3860 initcode limit or initcode word gas (no
`MaxInitCodeSize` in params); `MaxCodeSize` 24,576 (:126) for deployed code only; the price/rand
precompiles cost 100 gas (core/evm/contracts_qwid.go:50) and read an atomic (cheap); SSTORE of a new
slot 22,100 gas for ~250 B of permanent state plus SMT nodes and an undo record (stage 2D known limits).

Existing numbers: audit - 150M of the slowest operations takes 6-9 s on fast hardware; a MODEXP-looping
view runs at ~23 Mgas/s (0.6 s per 13.7M; FINDINGS.md EVM-01/WEB-05 text). Stage 2D:
`TestRootCostIndependentOfTotalSlots` / `BenchmarkRootAndPersist10Slots*`
(blocks/aud5_2d7_bench_test.go:181-255): a 10-slot block's EVM root + persist ~0.25 ms on a 10^5-slot
store, ~2x the hashes at 10^6 vs 10^3 slots. No benchmark exists for cold SLOAD against RocksDB, large
KECCAK, CREATE with large initcode, or MODEXP at block scale.

What must be measured to choose a block gas limit: Mgas/s per worst opcode class (MODEXP shapes,
cold SLOAD/SSTORE-new against a large on-disk `ES`/`EN` store with a cold page cache, KECCAK over
memory, CREATE/CREATE2 initcode analysis, calls to precompiles, LOG data) on a stated minimum machine
(cores, SSD random-read IOPS, RAM vs state size), plus the per-block fixed costs that share the 10 s:
the native state root (item 11, ~0.9 s per root at 10^6 accounts), snapshot writes, signature checks of
5,000 transactions, and propagation. Example at 150M: 150M / 2,100 = 71,000 cold SLOADs; at 10-50 us per
random SSD read that alone is 0.7-3.5 s.

What scales with the constant: transfers per block (a plain transfer declares 30,000, transaction.go:97-
100; a 50M cap admits 1,666 transfers instead of 5,000); DEX orders per block (floor 341,600 -> ~439 at
150M, ~146 at 50M); key registrations (100 gas per pubkey and OptData byte: a MAYO-2 key alone ~521,200, <= 287 per
block at 150M); the reveal lane (a tenth); contract calls declare 10x their floor. Not tied to gas:
`MaxMsgSizeNonce` (const.go:189), `GossipVerifyBudget`, `MaxBatchBodies`, `MaxHashesPerBodyRequest`
(all from `MaxTransactionsPerBlock`). Open: lower the block cap (and accept fewer transfers) or decouple
it from the transfer count (price transfers below 30,000 or exempt the floor) or reprice the slow
operations (MODEXP per EIP-7883, EIP-3860 initcode). Size: code S, measurement M.

## 11. NETWORK-07: native sections of the state root are O(accounts)

Code today: `computeStateRootWithEVMRoot` (blocks/stateRoot.go:69) streams one BLAKE2b over
`writeNativeSections` (:81): every account sorted by address (`sortedAddrKeys`, :340), ~17 small
length-delimited writes per account (`rootWriter`, :303), ~212 bytes per plain account; the recovery
binds; every non-empty staking account with every entry (incl. per-entry maturity-window deposits that
depend on `parentHeight`, so the staking bytes change every block); every DEX pool and balance; then
`evm || 32 || evmRoot`. Roots per block per node: `VerifyStateRoot` (:219, root after the parent) and the
persist point's `SC` (blocks/evmState.go:57, root after the block - the same value the next block's
verify recomputes), plus the producer's (services/blockCreation.go:179).

Measured (throwaway test on this machine; accounts only, empty staking/DEX): 50,000 accounts 33 ms
(sort alone 8 ms; the committed `BenchmarkStateRootNativeSections`: 31.6 ms, 99.2% native), 200,000
154 ms (sort 35 ms), 1,000,000 876 ms (sort 198 ms). Projection ~0.9 us per account: 10M ~9 s per root,
x2-3 roots per block - beyond the 10 s interval. Account creation is a minimum-fee transfer to a fresh
address; 5,000 per block means 10^6 new accounts in 200 blocks.

Snapshot model (bigger than the root): every persist point (every block on the live path) writes the
full accounts snapshot (`StoreAccounts`, account/accountsStates.go:179; `Accounts.Marshal`, :87;
~209 bytes per plain account incl. key and length), staking and DEX alike; retention keeps every
height within `SnapshotRetentionBlocks` = 4,320 (const.go:365) plus daily checkpoints
(account/snapshotRetention.go:35). At 10^6 accounts: ~209 MB written per block (~21 MB/s) and ~900 GB
in the dense window before compression. Rewinds and start-up load whole snapshots.

(a) Node-local cache keeping the flat format: the root is ONE hash over the concatenated fields, not a
hash of leaf hashes, so cached 32-byte leaf hashes cannot be used without changing the bytes. A cache
can keep each account's encoded bytes in address order (dirty set re-encoded per block) and stream
them: saves the sort and encoding, still hashes every byte: at ~1.09 GB/s BLAKE2b, ~10 ms at 50k,
~200 ms at 1M, ~2 s at 10M per root - a 3-4x gain, still O(accounts). Halving the root count (reuse the
`SC` root of height h as the verify root of block h+1) is another node-local gain. Staking bytes depend
on `parentHeight` (maturity window), so staking entries with deposits in the window re-encode each block.
(b) Incremental commitment like stage 2D: reusable as is - `stateDB.UpdateTree` (core/stateDB/smt.go:275)
over `TreeTags` (:37) with a `NodeStore` (:227), leaf values are 32-byte hashes (so a record hash per
account / staking entry / DEX pool), `ReferenceRoot` and the fuzz harness. EVM-specific and not reusable
without work: the store with its `E*` prefixes, persist batch, undo journal and rewind
(store_persist.go, store_rewind.go, journal.go), `CheckStore`. Two depths: (b1) tree in memory, rebuilt
from the loaded snapshot at start-up and after a rewind (~2 hashes per leaf: ~2M hashes at 10^6
accounts, about a second), snapshots unchanged - the root becomes O(changed x log n) but the O(accounts)
snapshot writes stay; (b2) per-key native store with tree nodes and undo journal, replacing full
snapshots - fixes both, but rewrites account/staking/DEX persistence, rewind (`CheckSnapshotsLoadable`,
`consistentRewindTarget`), start-up, `cmd/checkSupply`/`scanChain` readers: L, comparable to stage 2D.
The staking maturity-window deposits (M9) must become leaf data that changes only when deposits enter or
leave the window, or a per-block O(stakers) re-hash remains. Tests that pin the layout:
`stateRoot_prefixfree_test.go`, `stateRoot_staking_test.go`, operator/lock/RANDAO coverage tests; no
golden hashes. Size: (a) M node-local; (b1) M-L consensus; (b2) L.

## 12. DOCS-03: compiled consensus constants outside the digest

Code today: `GenesisConfigDigest` (genesis/genesis.go:104) hashes the JSON re-marshal of `Genesis`
minus its signature; ChainTag = H(LB("QWID-chain-v1") || digest) (genesis/chainTag.go). Genesis sets
from the file: reward ratio, block interval, supply, difficulty fields, `MaxGasUsage`, `MaxGasPrice`,
`MaxTransactionsPerBlock`, pool sizes, peers, bucket sizes, stake minima, oracle/voting distances,
`MaxTransactionDelay`, `MaxTransactionInMultiSigPool`, message init/size (genesis.go:1055-1081) and the
four attestation fields (:1197-1205). The genesis HEADER carries the default scheme configs, so the
schemes are in the genesis hash (`GB`) but not in the ChainTag.

Consensus-relevant compiled constants NOT in genesis.json (common/const.go unless noted):
`MaxBlockTimeInterval` 2000 (:28), `MinNumberOfBlocksInStake` 36 (:29), `MaxBlockForwardInTime` 15
(:30), `MaxGasUsagePerBlock` (:40, derived from the compiled tx count), `HeldTxFeePerWeek` (:75),
`MaxTransactionAgeBlocks` 8640 (:80), `RandaoCommitExpiry` 8640 (:87), `DexTokenCallGas` (:91),
`ImplicitViewGas`, `TokenViewsPerDeploy`, `DexViewsPerOrder` (:98-102), `MaxTokenTextBytes` 64 (:105),
`MaxOracleProofBudgetBytes` 4 MiB and `MaxAttestationBudgetBytes` 512 KiB (:192-196), `MaxKeysPerIdentity`
32 (:259), `MaxLockBlocks` (:624), `OperatorChangeDelayBlocks` (:632), `MaxOraclesHeightDistance` (:637),
`StakingDetailsRetentionBlocks` (:417, only while > the maturity window), the 1.33 band and `/10` units of
the lottery (blocks/proofOfSynergy.go:28, :61), `MaxActiveStakingNodes` 128
(account/accountsStakingStates.go:284), `RecoveryCommitMaturityBlocks`, `SecondFactorKeyAgeBlocks`,
`RecoveryBindDelayBlocks`, `RecoveryBindExpiryBlocks` (common/recovery.go:16-25), `blocks.MaxOracleProofSize`
1 MiB (blocks/baseBlock.go:69), `blocks.MaxTokenDecimals` 18 (blocks/dexMath.go:24), `QwidOracleGas`
(core/evm/contracts_qwid.go:50), the whole EVM gas schedule and chain rules (params/), the default scheme
configs (crypto/oqs/encryptSchemes.go:42-84; in `GB` only), and every domain string of `SigningMessage`.
Producer/pool policy only (not validity): `MaxRevealsPerBlock`, `RevealLaneGasShare`, `MaxProtectedReveals`.
Node-local: `MaxForkRewindDepth`, `SnapshotRetentionBlocks`.

What a "protocol constants hash" would do: fold H(canonical encoding of the list above + a protocol
version) into the digest or the ChainTag derivation. Two builds that differ in one listed constant then
get different ChainTags, and since stage 3B the handshake's `net` field (first 8 bytes of the ChainTag)
refuses the connection before `hi` (`ErrHandshakeNetwork`, nobody charged); wallets refuse to sign for a
node of another tag (`EnsureChainTag`). A node started with a new binary on an old database stops at
start (`startChainTag`: stored block 0 digest differs). Costs: the list must be kept complete by hand (a
forgotten constant still splits silently; a test can at least pin the encoding); every constant edit
changes the tag (that is the purpose) and the pinned vectors (`genesis/chainTag_test.go:57-58`,
`docs/chain-tag-vectors.md`); `genesisTool sign/tag` and `ChainTagFromFile` compute it with the tool's
binary. Open: digest vs tag derivation (digest also changes `GB` via block 0's `StateRoot`); which
constants. Size M.

## 13. Handshake frame size vs scheme votes (stage 3B final review m1)

Code today: `maxHandshakeFrame` = 16 KiB (tcpip/handshake.go:48); `readFrame` (:280) returns
`ErrHandshakeFrameTooLarge`, which is charged one `BanIP`. msg2 carries the node's `Account1` key and its
primary-flagged signature (:582, :591) - always slot 1, even while it is paused. CLAUDE.md stage 3B
known limit (11): public key + signature must stay within 16,384 - 1,133 = 15,251 bytes (msg1 allows a key
of 15,131). Only a PRIMARY-slot replacement can break it.

Sizes of the schemes this liboqs offers (public key + max signature, bytes): fit - Falcon-512 1,649,
Falcon-padded-512 1,563, Falcon-1024 3,255, Falcon-padded-1024 3,073, ML-DSA-44 / Dilithium2 3,732,
ML-DSA-65 5,261 (Dilithium3 5,245), ML-DSA-87 7,219 (Dilithium5 7,187), MAYO-1 1,874, MAYO-2 5,098, MAYO-3
3,667, MAYO-5 6,518, SPHINCS+-*-128s 7,888, CROSS rsdp-128-small 12,509 / -balanced 13,229, CROSS rsdpg-128
small/balanced/fast 9,014 / 9,174 / 12,034. Do not fit - SPHINCS+-*-128f 17,120, -192s 16,272, -192f
35,712, -256s 29,856, -256f 49,920; CROSS rsdp-128-fast 18,509 and every rsdp/rsdpg 192/256 variant
(20,535-74,743); every OV variant (public keys 43,576-2,869,440 bytes).

A consensus rule in `checkEncryptionChangeShape` (primary slot) refusing pub + sig > 15,251 would protect
the network layer; the producer's `EncryptionChangeRefusal` follows automatically (same function). Other
size couplings a large scheme meets even if it fits the handshake: `MaxAttestationBudgetBytes` 512 KiB
(254 attestations of a 7,856-byte SPHINCS+ signature need ~2 MB: only ~60 fit), `MaxOracleProofBudgetBytes`
4 MiB, key-registration gas at 100 per key byte, `MaxTxMessageBytes`. Open: bind the rule to the
handshake constant (a later handshake change then moves a consensus bound) or state an explicit
maximum in consensus. Size S.

## 14. Other consensus-relevant open items and "operating rule" limits

Still open in the verification tables, consensus if changed (one line each):
- EVM-10: a transfer with empty OptData never runs the recipient's code (blocks/evaluate.go:56-58);
  documenting is non-consensus, a receive()/fallback call is consensus (M).
- LEDGER-22: fee = price x declared gas, no refund (transaction.go:145-155), now incl. the implicit-view
  reserve; a refund is consensus (M).
- DOCS-01: `MaxGasUsagePerBlock` and `MaxMsgSizeNonce` computed from the compiled 5000, not the genesis
  value (const.go:40, :189); a genesis that changes `max_transactions_per_block` diverges (S).
- DOCS-02: a missing genesis field loads as zero (genesis.go:1019-1025, no DisallowUnknownFields);
  validation of the config, decided before signing (M).
- DEVNET-02 calibration: genesis difficulty 10 (item 5); a parameter.
- FORKCHOICE-02 (no finality, no equivocation penalty) and FORKCHOICE-03 (one ticket per account per
  second, not stake-weighted; splitting stake into 1M-QWD accounts maximises blocks): design items, L.
- EVM-07 (CREATE addresses differ from Ethereum): documentation only.

Known limits documented in CLAUDE.md that a consensus rule could replace:
- Stage 2B (5) same-key-length replacement: `checkEncryptionChangeShape` refuses a replacement with the
  OTHER slot's key length (encryptionVote.go:166) but not with the REPLACED scheme's. Adding
  `sameKeyLength(next, cur)` (one condition) replaces the operating rule; consequence: Falcon-512 <->
  Falcon-padded-512 (897), Dilithium2 <-> ML-DSA-44 (1,312), Dilithium3 <-> ML-DSA-65 (1,952),
  Dilithium5 <-> ML-DSA-87 (2,592) and SPHINCS+ variants of one level become impossible as direct
  replacements - including the natural Dilithium -> ML-DSA migration; the 3A known limit (5) proof-of-
  possession misjudgement goes with it.
- Stage 3B (11) handshake frame size: item 13.
- Stage 2B (1) spare-only era and (2) mempool squat, stage 2C (2) RANDAO bit at handover, (3) fork-gate
  snapshot staleness, (4) unlocked stake by a forger, (5) vesting grants returned at a break: inherent to
  the design or node-local; no small consensus rule found.
- Stage 2D: SELFDESTRUCT (EIP-6780), storage priced by gas only (EVM-09, item 10), no deep rewind (node-
  local), ~439 DEX orders per block (follows the gas cap).
