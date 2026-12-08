# Stage 3E builder check

Design checked: `docs/superpowers/specs/2026-12-07-stage3e-consensus-rules-design.md` (with its recon), against
the code at dev 80c8fa1 (worktree `feature/audit-1205-stage3e`). Read-only except this file. Line numbers are at
80c8fa1. One throwaway simulation of section 4 was run outside the repository (Python, exact per-second win
probability from the bit distribution of the AND of the ticket halves; 25,000 blocks, statistics over the last
20,000).

## Errors

**E1 - Matured stake can be negative; q can exceed 1000 or panic `bits.Div64` (section 1.1, 1.3).**
`maturedStakeOf` (account/stakeAccount.go:588-602) is `sum(StakedBalance) - positive deposits in the window`,
with no floor. A third-party lock (`StakeLockedFor`, `thirdParty = true`) records a positive deposit in the
recipient's entry (stakeAccount.go:280-293) but does NOT move the recipient's `LastStakeHeight`
(stakeAccount.go:268-270), so the recipient is not paced (`stakePacingRefusal`, :307). A lock with
`ReleasePerBlock == LockedAmount` (allowed by `LockScheduleRefusal`) is free after one block, and the recipient
unstakes it the next block: the balance is gone, the deposit stays in the 36-block window, `m_n` goes negative by
the deposit. `validator_n` requires only `total_n >= MinStakingForNode` (accountsStakingStates.go:355-380), not
`m_n >= 0`, so a validator's negative `m_n` enters `E_all`. Then `A <= E_att <= E_all` (claimed in 1.2) fails:
`E_all < A` gives q > 1000 (the threshold more than doubles, the precheck's "q = 1000 is necessary" claim of 1.5
breaks: a block valid in `VerifyStakeDependent` can fail the `CheckBaseBlock` precheck - a split between the
precheck and the binding check); `E_all <= 0` with A > 0 is a negative or huge divisor, and `bits.Div64` panics
whenever `hi >= divisor` (a small positive `E_all`). Cost to the attacker: two fees and capital for 37 blocks.
Correction: define `m_n = max(0, total_n - window deposits)` for the view (E_all, E_att, A, pay), and state
`q = min(1000, floor(A x 1000 / E_all))`, `q = 0` when `E_all <= 0`. `ProducerStakeMatured` and the attester test
keep comparing the raw value (unchanged verdicts).

**E2 - Deeper-fork branch evidence can no longer be linked (section 4 anchor table, row `linkedHeader`).**
The table says `linkedHeader` takes the anchor `ts(h-1-w)` from "the run's earlier headers, then the stored
chain". In the `forkDeeper` case (services/syncService/onmessage.go:1010-1026) the walk is `evidenceFrom(blcks,
indices, i, carried)` -> `branchTipFrom` (fork_verify.go:299-321) starting at a block whose parent is NOT our
block at index-1 - that is what forkDeeper means. For the first 4 headers above it the anchor lies below the run,
and "the stored chain" there is OUR branch, not theirs: an honest header gets a wrong expected difficulty and is
not linked, so `ev.tip` stays near `index`, `ev.tip < h` returns "not looking for its fork point" (onmessage.go:
1012-1016), and a node on a minority branch can no longer find and adopt any fork deeper than one block. Today's
rule reads only the parent and the header itself, so the run is self-contained (the run's first block's own
difficulty is deferred until the answer joins it - `case a == tip+1`, fork_verify.go:315). Correction: a header's
anchor comes from the run, or from our stored chain only when the run's first block links to our stored block at
its height-1; otherwise the header's difficulty is DEFERRED like the anchor block's today: `branchEvidence` carries
the anchor and the up to W headers above it whose anchors lie below it, and the join (`case a >= indices[from]`
and `case a == tip+1`) re-runs `linkedHeader` on those headers with the answer's timestamps before taking
`carried.tip`. Add a test: a 3-deep honest fork is adopted through the forkDeeper round trip.

**E3 - Section 8(b) does not close stage 3A known limit (5) (same-key-length replacement).**
The rule compares the replacement only with the REPLACED scheme (`sameKeyLength(next, cur)`). A -> B -> A' with
len(A') == len(A) != len(B) passes both steps, and keys of the retired A are still recognised as keys of A' by
length: `pubkeys.HasKeySurvivingBreakAt` (spare-replacement guard), `checkUnpauseKeyQuorum` and
`checkPauseLeavesRegisteredKey` judge "a key of the live scheme" by slot and key length (CLAUDE.md, stage 2B known
limit 5); the address reveal's in-force refusal compares names. Correction: refuse a replacement whose
public-key length equals that of the replaced scheme OR of any scheme the slot held before as of the parent
(the `PS` retired-scheme record, already a consensus-read registry record with the 3A fault rules), in
`checkEncryptionChangeShape` and so for producers. Also extend the forbidden list in the text: the CROSS variants
of one family and level share a public-key length too, not only SPHINCS+.

**E4 - Section 8(a) binds msg2 only; msg1 carries the same key with less room.**
msg1 = 15-byte prelude + LB("ML-KEM-768") (14) + LB(pubI) (4 + pub) + nonce (32) + LB(kemPubI) (4 + 1,184)
= pub + 1,253 <= 16,384, i.e. pub <= 15,131 (tcpip/handshake.go:29-48, :92-100); msg2 gives pub + sig <= 15,251.
A primary with sig < 120 bytes and pub in (15,131, 15,251 - sig] passes the designed rule and cannot complete a
handshake. No liboqs 0.13 scheme is in that band today, but the rule and the frame test are what guard a future
one. Correction: two compiled bounds, `MaxPrimarySchemeHandshakeBytes = 15,251` (pub + sig, msg2) and
`MaxPrimaryPubKeyHandshakeBytes = 15,131` (pub, msg1; KEM name length fixed by `selectKEMAlg`'s first choice),
both in the protocol list, and the `tcpip` test encodes msg1 and msg2 at each bound and one byte over.

**E5 - EIP-3860 evidence points at code that does not exist (section 10).**
"geth's `gasCreateEip3860`/`gasCreate2Eip3860` (core/evm/gas_table.go:275-300, jump_table.go:153, :1012)" - those
lines hold `gasCreate = pureMemoryGascost` and the Constantinople `gasCreate2` (gas_table.go:275-300) and the
plain CREATE/CREATE2 entries (jump_table.go:153-160, :1012-1018). No EIP-3860 gas function,
`ErrMaxInitCodeSizeExceeded`, `params.MaxInitCodeSize` or `InitCodeWordGas` exists, and `params.Rules` hard-codes
`IsShanghai: false` (params/config.go:831). The builder must PORT both gas functions, the error and the params,
wire them into the instruction set the chain uses (not behind `IsShanghai`, which stays false), and decide
whether the size check sits in the gas function (geth: exceptional halt, all gas) - the design says yes; keep it.
Correction: replace the citation with "port from geth v1.11+ `gas_table.go` `gasCreateEip3860`,
`gasCreate2Eip3860`, `vm/errors.go`, `params/protocol_params.go`", and add to the frozen/pinned list that
`EVMRules` changes.

**E6 - Section 1.5 names the ends of the settlement, not its path through `ProcessBlockTransfers` and genesis
(minor, but a build break if guessed).**
`payBlockRewards(block, minted)` (processBlock.go:1641) is reached through `ProcessBlockTransfers(block,
lastBlock, reward, tree)` (:1109, :1189), which genesis also calls (genesis/genesis.go:1000) and
`internal/wiredchain/chain.go:334` builds its supply with `MintedReward`. The settlement must travel
`checkBlockProducer` -> `CheckBlockAndTransferFunds` -> `CheckBlockTransfers` (supply) -> `ProcessBlockTransfers`
-> `payBlockRewards`; genesis passes an empty one. The design names the ends, not the chain; state it so the
builder does not recompute weights after the transactions (which 1.4 forbids).

**E7 - `PC` is described as "journalled in `PJ` like `RecordSchemeBreak`" (section 7); `PB` is not journalled.**
`RecordSchemeBreak`/`RecordRetiredScheme` (pubkeys/registryHeight.go:210, :293, called from blocks/recovery.go:185,
:292 in `applyRecoveryMaintenance`, not `ProcessBlockEncryption`) write no `PJ` entry; rewinds and the start-up
sweep cut them by height through `trimSchemeRecordsAbove` (blocks/processPubKey.go:607-630), which reads both
first through `SchemeRecordsReadable`. Journalling `PC` in `PJ` as well would undo it twice (sweep plus trim).
Correction: `PC` follows `PB`/`PS` exactly - no `PJ` entry, written in `applyRecoveryMaintenance` beside
`RecordRetiredScheme`, read in `SchemeRecordsReadable`, dropped in `trimSchemeRecordsAbove`.

**E8 - Section 1.7 (v)/known limit 8 and the evidence test overstate soundness.**
3A required the evidence path never to count what the binding rule would not (fork_verify.go:230-236,
lotteryEvidence.go:13-24). With counts that held structurally (evidence count <= structural count). With weights it
does not: `q_ev = A_ev x 1000 / E_all(snapshot)` exceeds the binding q whenever, between the snapshot (up to 36
blocks below index-1, ruling R23) and the parent, an attester's stake left, a validator joined (E_all grew) or an
account changed class - and an attester can arrange the first itself. The designed test
(`TestEvidenceCountsOnlyAuthenticatedStake`, "never more than the binding rule on the parent's own snapshot")
covers only the exact snapshot. Correction (smallest): state it as a known limit ("on a snapshot older than
index-1 the evidence may over-count by the stake that moved in the gap; node-local, never validity") and fix the
test's wording to "on the parent's own snapshot". Stricter option (owner, Q19): on a snapshot not AT index-1,
count no bonus at all (plain lottery only) - honest bonus-dependent headers then link only through the h+1
fallback, as 3A limit (4) already describes.

## Checked and consistent

- `validProof` today: `num^10 * D^10 <= 2^e * (D + min(a,D))^10` with `big.Int` (blocks/proofOfSynergy.go:23-44);
  the design's form is the same shape with D = 1000, a = q, monotone in q; q = 1000 doubles the threshold
  (x4/3 odds). d = 0 gives e = 1280, every ticket wins, no division; d = 12,800 gives e = 0 (num <= 1).
- Precheck direction: with E1 fixed (q <= 1000), "wins with q = 1000" is necessary for the exact rule, needs no
  staking read, and is sound in batched sync where block k+1 is judged before k is stored.
- E_all/E_att inputs are committed by the parent's root: totals, `operatorAt` fields, `StakeChangedAt` and the
  maturity-window deposits `(h-37, h-1]` (`MaturityWindowDeposits`, stakeAccount.go:633, audit M9). No float, no
  map-order dependence (sums).
- Payee: `distributeReward(n_i, pay_i, s_i, 0, h, false)` pays n_i's stakers pro rata, no operator fee; a signer
  that is not a staker of n_i, or an emptied account, returns the amount to the producer's share
  (processBlock.go:1652-1666, :1694-1720). `cmd/checkSupply`'s invariant (accounts + staked + rewarded + BlockFee
  = Supply) still closes: minted is distributed in full, unminted dust never enters Supply. BlockFee/refund
  arithmetic untouched.
- The producer's operator may attest for another account it operates (only the producer's own id is refused,
  attestations.go:140); unchanged and harmless under stake weights.
- Attack numbers redone: (iii) pay 4.14 x 100k/400k = 1.035 QWD; q 285 -> 214, thresholds x1.285/x1.214, odds
  (1.214/1.285)^0.415 = 0.977 (2.3% fewer wins). (ii) holds. (iv) q = 333, odds 1.333^0.415 = 1.127, +3 points of
  share = +1.1 QWD against ~1.9 QWD forgone - a loss. (i) q = floor(2,540,000/1,002,540) = 2.
- Difficulty controller: simulation reproduced - mean 10.00 s for 1/4/32 validators, median 7, p90 23, p99 49,
  steady d 816 / 1,284 / 2,003; the integral controller forces E[span] = 40 s, so the mean is unbiased except at
  the clamps. Max upward step is 36 for every w (span >= w). Heights 1-2 never read the genesis timestamp; for
  h >= 3 span > 0 because `validateBlockTimestamp` enforces strict increase from block 2 on (processBlock.go:27-37).
  Start 820 = the one-validator steady value.
- Timestamp steering (my simulation, an adversary of share s adding +15 s to its intervals - an upper bound, it
  needs a winning ticket at that second): mean interval stays 10.0 s; steady d falls 1,281 -> 1,221 / 1,057 / 735
  at s = 0.1 / 0.3 / 0.5. Lower difficulty helps every account equally (one ticket per account and second), costs
  only fork rate; one late second stays in 4 windows (-60 total), as the design says.
- Fork gate (`competingBlockValidOn`): the competing block sits on our index-1, its anchors are ours. Kept suffix
  (forkSuffix.go:436-448, :470-500) stores each block before the next is checked. Live `bl` and the own candidate
  read the stored chain. `verifiedAheadTop` starts at h+1 on our block h. Sync batch anchors from `blcks`, then
  storage (onmessage.go:1196-1208).
- Canonical signatures: every listed flag reader exists; extra raw readers found -
  transactionsDefinition/keyRegistration.go:66 (key-possession proof slot), services/transactionServices/
  onmessage.go:366 (bx key probe), message/baseTransactionMessage.go:136 (log only) - all are followed by
  `wallet.Verify` or are logs, so the `wallet.Verify` gate plus `Signature.Init` covers them. Wallets, saleBot,
  website and webui sign through `wallet.Sign`, which prepends 0/1 and returns liboqs' full length.
- Spacing: `LastSchemeChangeAsOf(h-1)` reads only entries <= h-1, so the fork gate (our index-1) and batched sync
  (pre-batch registry: refuses less, never more) are safe; derived from applied blocks like `PB`/`PS`, identical
  on every node.
- Section 9: `checkOneRevealPerIdentity` (processBlock.go:488) sees block order; `withoutRevealsOfRegistrants`
  (processTransaction.go:472) holds either order back.
- Prefix `PC` is free (common/const.go:221-347).
- DOCS-01: every derived size is read at call time except the package-level ones listed in Q12.

## Questions

### Answered by the code

- Q1 Is big.Int used in the lottery? Yes (proofOfSynergy.go:36-43); keep it, bits.Mul64/Div64 only for q and pay.
- Q2 Which function gives matured stake as of the parent? `maturedStakeOf(s, n, h-1, MinNumberOfBlocksInStake)`
  (live: `MaturedStakeInDelegatedAccount`, snapshot: `StakingSnapshot.MaturedStakeInDelegatedAccount`); its input
  is exactly the M9-committed window. With E1's floor.
- Q3 Who receives pay_i? n_i's stakers pro rata, operator fee 0, as today; unpaid part to the producer.
- Q4 Can an attester have m_i = 0? No: attester requires m >= MinStakingForAttester > 0 (genesis refuses 0 when
  slots > 0, genesis.go:1180-1190), so E_att > 0 whenever C is non-empty.
- Q5 What does difficulty mean numerically? Threshold num <= 2^(128 - d/100) (e in 0.1-bit units of num); 100 d =
  1 bit = odds x4/3.
- Q6 Is block 1's timestamp bounded? No - `validateBlockTimestamp` returns for height < 2 (processBlock.go:27);
  not 3E's rule, but the controller's span starts at ts(1). See Q13.
- Q7 Does the spacing ever deadlock? No: a pause is always allowed, every refusal lapses M after the last
  change. Designed rule: pause p -> replace >= p+M -> un-pause >= p+2M -> spare replacement >= p+3M; false-alarm
  pause -> un-pause >= p+M. Narrower rule (Q3 of the design): replace and un-pause as fast as the quorums allow;
  spare replacement >= M after any change - the same protection, since keys vouched by the spare can only
  arrive while it is live, i.e. before the un-pause.

### Minor (a builder could settle - my call)

- Q8 Precheck q when the block carries no attestations or slots = 0: use q = 0 (no weakening of today's
  `CheckBaseBlock` for plain blocks); q = 1000 only when attestations are present.
- Q9 Moving the binding lottery into `VerifyStakeDependent` puts it after `*mutating = true`
  (processBlock.go:1490-1500): a sync-batch block failing it now costs a reset instead of `ErrNothingApplied`.
  Run the exact lottery first inside `checkBlockProducer` but before the mutation mark (it reads parent state
  only), or accept the reset.
- Q10 The one-sort rank must equal `eligibleOperatorOf`'s loop, which ranks over `totals` INCLUDING id 0
  (accountsStakingStates.go:368-377); keep id 0 in the sort or prove it is always empty.
- Q11 The view's staking generation must also bump on wholesale replacement (rewind/snapshot load), not only on
  mutations.
- Q12 DOCS-01's "every size derived from MaxTransactionsPerBlock": package-level ones are `MaxMsgSizeNonce`
  (const.go:189), `GossipVerifyBudget` (:666), `MaxHashesPerBodyRequest` (:675), `RevealLaneGasShare`
  (recovery.go:49, from the per-block gas). Also the escrow/multisig pool capacity is fixed at init from the
  compiled `MaxTransactionInPool` (transactionsPool/poolTx.go:20-22) although genesis sets the variable later
  (genesis.go:1067) - consensus via `FreeSlots` (F-POOL-01). Every node agrees today (same binary), so no split;
  decide whether held pools follow genesis (resize after load) or the field is removed/fixed and listed.
- Q13 Validate at genesis load: `difficulty` in [0, 12,800], `block_time_interval` >= 1 integer. Bounding block
  1's timestamp by the clock (as h >= 2) is cheap and removes a launch-time halt (a future block 1 blocks block 2).
- Q14 EIP-3860 top-level: the 2/word goes into the floor only (`MinGasUsage`), not subtracted from
  `deployGasBudget` - fee = price x declared, and the floor already charges 100/byte. Say so.
- Q15 The coverage test: most listed values are package `var`s (const.go:17-120), not constants, and some live
  in `account` (`MaxActiveStakingNodes`), `core/evm` (`QwidOracleGas`), `blocks`. Scan exported package-level
  consts AND vars of common, params, blocks, account, core/evm, transactionsDefinition, pubkeys, oracles.
  Missing from the list though consensus: `PolicyCancelMarker`, the token selectors (`common/tokenSelectors.go`,
  decide `TokenShaped` and so the gas floor), `KeyRegisterAddress`/recovery addresses (derived - fine under
  `ProtocolVersion`). `MaxTransactionInMultiSigPool`, `MaxTransactionDelay`, `MaxGasUsage`, `MaxGasPrice` come
  from genesis - correctly out.
- Q16 Section 6 for wallets without a chain: check the schemes the node's `ENCR` names, not the compiled
  defaults.
- Q17 Wording: two removed genesis fields are non-`omitempty` (`difficulty_multiplier`, `difficulty_change`);
  `attestation_bonus_denominator` is `omitempty` (genesis.go:60-61, :91).

### Owner's (changes what gets built)

- Q18 MinDifficulty 0: after an outage several slow blocks can drive d to 0 (-120 per block, 7 blocks from 820);
  then every eligible account wins every second for ~23 blocks (fork churn, not a halt). Options: keep 0; or a
  floor (e.g. 100 = 1 bit) - one constant.
- Q19 E8: accept the evidence over-count as a known limit, or restrict the evidence on older snapshots.

## View on the design's open questions

1. Only attestations count (a) - agree. Validators' proofs in A hand a withholding coalition odds at no cost;
   with (a) the bonus is small while validators hold most stake, which is honest.
2. Denominator `E_att` - agree, with the note that the yield per attester coin is 0.1R/E_att against
   0.9R/E_validators, so stake flows to attesting until E_att ~ E_validators/9; the windfall on the testnet is the
   first-mover phase of that. `E_all` would leave most of S unminted and attesting unattractive, killing the
   bonus. If the testnet windfall is unwanted, raise `min_staking_for_attester` rather than change the rule.
3. Spacing scope - the narrower rule (only a spare replacement spaced >= M after any change). It keeps the
   protection (Q7) and does not stretch broken-primary recovery to 14+ days on a lone spare.
4. Variable-length schemes - refuse a replacement outside `FixedLengthSignatureSchemes` (and refuse such
   defaults at genesis); then the `1 <= len <= max` branch and known limit 5 disappear.
