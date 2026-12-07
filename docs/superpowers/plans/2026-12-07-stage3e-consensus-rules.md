# Stage 3E: consensus rules bundle - Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Close DELTA-02, DELTA-04, DELTA-06, DEVNET-05, DEVNET-02, CRYPTOIMPL-02, CRYPTOIMPL-04/-05 (node-local form), KEYS-10 part 2, the KEYS-08 residual, EVM-09 (EIP-3860 and the benchmark), DOCS-03, DOCS-01, the two scheme-vote guards and the negative matured stake (design section 0), as rules valid from height 0 of the next genesis.

**Architecture:** The live defect first (matured stake floored per entry), then node-local groundwork (one per-block staking view, `account.DelegatedView`), then each consensus rule WHOLE in one task - one function called by the check, the application and the producer, with a parity test: attestations weighted by matured stake with a settlement computed once before the block's mutation mark; a difficulty controller fed by one ancestor timestamp through `blocks.TimeSource`, deferred on deeper-fork runs; canonical signature encodings and a fixed-length scheme list; scheme-vote guards and the `PC` record for spare-replacement spacing; the opening-then-reveal refusal; EIP-3860; then node-local items (benchmark, liboqs pin and known answers), the compiled block/pool sizes with the protocol-constants digest folded into the genesis digest, documentation, and an end-to-end run of real binaries as the merge gate. No header or block format change, no new state, no state-root change.

**Tech Stack:** Go (`unset GOROOT; /usr/local/go/bin/go`), RocksDB, liboqs 0.13.0 (defaults Falcon-padded-512, MAYO-2). Module `github.com/qwid-org/qwid-node`.

**Spec:** `docs/superpowers/specs/2026-12-07-stage3e-consensus-rules-design.md` (binding: formulas, integer division order, constants, path tables, "Decisions", "Changes after the builder check"). Code facts: `docs/superpowers/specs/2026-12-07-stage3e-recon.md`, `docs/superpowers/specs/2026-12-07-stage3e-builder-check.md` ("Checked and consistent" and the minor calls Q8-Q17 are adopted). Line numbers below are at 80c8fa1 (the code is unchanged at d0a8fc2) and drift as tasks land - search by function name.

## Global Constraints

- **Consensus from height 0 of the next genesis.** No activation height, no transition code, no dual acceptance, no migration. A rule lands WHOLE in one task: no commit in which a producer builds what validators refuse, or validators accept what the binding check refuses.
- **CHECK = APPLY = PRODUCER.** Every validity rule is ONE function, called by every site the task names (precheck `CheckBaseBlock`, the binding check in `checkBlockAndTransferFunds`/`VerifyStakeDependent`, application and reward settlement, the producer's candidate assembly and filters, pool admission where relevant, the fork gate and the node-local evidence paths `CheckLotteryEvidence`/`linkedHeader`/`verifiedAheadTop`, batched sync, kept-suffix re-application, genesis creation and `internal/wiredchain`, `cmd/checkSupply`, `cmd/scanChain`). Every rule task has a PARITY test: a block the producer builds under the rule is accepted by a validator, and the specific violation is refused identically by the check and by application. Node-local evidence never counts more than the binding rule on the same parent state.
- **Integers only in consensus** (no float anywhere on a consensus path; `common.BlockTimeInterval` becomes int64 in Task 4). Fixed forms:
  - bonus: `q = 0` when the counting set C is empty or `E_all <= 0`; else `hi, lo := bits.Mul64(uint64(A), 1000)`; `q = 1000` when `hi >= uint64(E_all)`, else `q = min(1000, int64(bits.Div64(hi, lo, uint64(E_all)) quotient))`.
  - lottery: `e = 1280 - int64(d/10)` (Go int32 division); wins iff `num == 0`, or `e >= 0` and `num^10 * 1000^10 <= 2^e * (1000+q)^10` (big.Int).
  - reward: `R = account.GetReward(supply(P))`, `Pp = R * AttestationProducerPerMille / 1000`, `S = R - Pp`, `pay_i = floor(S * m_i / E_att)` (bits.Mul64 then bits.Div64; `S*m_i < 2^64 * E_att` always holds since `m_i <= E_att`), `minted = Pp + sum(pay_i)`.
  - difficulty (T = `common.BlockTimeInterval`, W = 4, K = 4): h = 1, 2: `d_h = d_{h-1}`; h >= 3: `w = min(4, h-2)`, `span = ts(h-1) - ts(h-1-w)`, `step = 4*(T*w - span)/w` (int64, truncation toward zero), `step = clamp(step, -120, 120)`, `d_h = clamp(d_{h-1} + step, 500, 12800)`.
- **Every consensus read is as of the parent**, from state the parent's state root commits (staking totals, operator fields, `StakeChangedAt`, maturity-window deposits), from the block itself, or from its ancestors' headers. Weights are taken BEFORE the block's transactions apply; payment uses the stored settlement, never a staking read after the transactions.
- **Registry faults follow stage 3A:** every new registry record (`PC`) is read through `database.MainDB.GetOptional`; a failed read or an undecodable record is an error wrapping `pubkeys.ErrRegistryRead`; in verification paths it becomes the `stateDB.StorageError` panic (`transactionsDefinition.RaiseRegistryFault`) under `blocks.GuardLocalFault` - a local fault, never a verdict, nobody charged. A failed read of our own block storage for a difficulty anchor wraps `blocks.ErrLocalStorage`.
- **No new O(accounts) or O(staking entries) walk per block.** The view (Task 2) walks the staking entries once per block, replacing today's up to ~510 walks. 3E adds no state, no state-root section, no snapshot format (stage 3F owns that layout).
- **Genesis fixture (decided once, used by every task).** `genesis/config/genesis.json` is the owner's SIGNED testnet config and is never edited. Task 3 adds `genesis/testdata/genesis-3e.json`: an UNSIGNED config of the 3E shape with the testnet values (difficulty 820, block_time_interval 10, attestation_slots 254, attestation_producer_per_mille 900, min_staking_for_attester 100000000000 (1,000 QWD), the shipped config's public keys and allocations, empty signatures). Tests that read the shipped file (`genesis/internal_tests_config_test.go`, `genesis/gov04_genesis_bytes_test.go`, `genesis/chainTag_test.go` `TestChainTagFromFileMatchesChainTagOf`, `cmd/recoverKey/chain_tag_test.go` `shippedGenesis`, `cmd/recoverKey/send_guard_test.go`) read the fixture instead, and CI's provisioning step copies the fixture (`.github/workflows/ci.yml`). Tests that need a SIGNED config keep building their own with a throwaway wallet (`genesis/sign_config_test.go` `signableConfig`, `cmd/genesisTool/procedure_test.go` `procedureConfig`). The one test of the shipped file, `TestShippedGenesisIs3E` (Task 11), skips with a reason while the file is the pre-3E config; it becomes live when the owner regenerates and signs a new `genesis.json` (docs/genesis-procedure.md steps 1-4).
- **Pinned values** change only in the task whose code changes them, by a documented regeneration step, never by hand-editing a hash: `docs/chain-tag-vectors.md` and the pinned digest/tag of `TestChainTagOfPinnedConfig` change once, in Task 11 (`-update-chain-tag-vectors`); `crypto/oqs/testdata/kat.json` is created in Task 10 (`-update-oqs-kat`); `core/stateDB/testdata/smt_vectors.json` and `ConfigEnc` bytes never change.
- **Go:** `unset GOROOT; /usr/local/go/bin/go`; never `-mod=mod`. Tests, `go run` and binaries NEVER run with the real HOME: `export HOME=$(mktemp -d)` holding `.qwid/.env` with exactly `DELEGATED_ACCOUNT=1`, `REWARD_PERCENTAGE=200`, `NODE_IP=127.0.0.1`, `HEIGHT_OF_NETWORK=0`. Packages that touch wallets keep their `TestMain` with `internal/testhome`.
- **Never touch** `~/.qwid`, `docs/releases/`, `genesis/config/genesis.json`, or anything outside the worktree (the end-to-end run of Task 13 uses scratch directories only).
- **Commits:** local only, never push, no bare `git stash`. Message starts `AUD5-3E-<n> ` and ends with the line `Co-Authored-By: <the model that writes the commit> <noreply@anthropic.com>` (e.g. `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`).
- **Before each commit:** `go build ./...`, `go vet` of touched packages, tests of touched packages; at the end of each task the full `go test ./... -count=1`; `-race` on `./blocks ./account ./services/...` for Tasks 2, 3, 4, 6.
- **Tests first:** each guard test is seen failing (or not compiling) before its implementation.
- **Docs:** CLAUDE.md, README, docs/genesis-procedure.md, docs/sale-runbook.md and the verification table change in Task 12 only; pinned vector files where their value changes (above).

## Review Focus

1. **Block k+1 of a sync batch judged before block k is stored.** The bonus precheck reads no staking (q = 0 without attestations, 1000 with); the difficulty anchor comes from the batch, then the stored chain. Pinned by `TestPrecheckAcceptsWhatBindingAccepts` (Task 3) and `TestBatchAnchorsBeforeStore` (Task 4).
2. **An attester whose stake matured, was unstaked or locked-and-unstaked in the PARENT block.** Weights come from the parent state through one view; the block's own staking transactions come after. Pinned by `TestWeightsReadBeforeTransactions`, `TestAttesterStakeChangedInParentBlock` (Task 3) and `TestThirdPartyLockUnstakeDoesNotUnmatureAccount` (Task 1).
3. **E_att / E_all at 0, a single attester, a non-counting attestation.** Pinned by `TestQIsClampedAndZeroOnEmptyStake`, `TestSingleAttesterTakesWholeShare`, `TestNonCountingAttestationNeitherCountedNorPaid` (Task 3).
4. **The first heights and the first block after a long outage under the controller**; a deeper fork's lowest headers. Pinned by `TestDifficultyControllerRule` (heights 1-6), `TestFirstBlockAfterOutage`, `TestBlock1NotInFuture`, `TestDeferredDifficultyNeverRewinds` (Task 4).
5. **A rewind across a scheme change with the new `PC` record; a deployment exactly at the initcode limit and at its gas floor.** Pinned by `TestPCRecordTrimmedLikePB`, `TestRewindAcrossSpareReplacementRestoresSpacing` (Task 6) and `TestDeploymentAtInitcodeLimitAndFloor` (Task 8).

## Coverage of the design

| design section | task |
|---|---|
| 0 matured stake floor | 1 |
| 1 attestations by stake | 3 |
| 2 per-block staking view | 2 |
| 3 FORKCHOICE-04 not changed | 12 (documented; Task 4 removes the self-easing motive) |
| 4 difficulty controller | 4 |
| 5 canonical signatures | 5 |
| 6 liboqs pin and known answers | 10 |
| 7 spare-replacement spacing, `PC` | 6 |
| 8 scheme-vote guards | 6 |
| 9 opening then address reveal | 7 |
| 10 EIP-3860, benchmark | 8, 9 |
| 11 protocol constants, compiled sizes | 11 |
| 12 other open rows | 12 (documented) |
| Testing: Docker/real-binary run | 13 |

---

### Task 1: matured stake cannot be negative (design section 0, live defect)  [S]

Why first: today a third-party lock released after one block and unstaked the next lowers the victim account's matured stake for 36 blocks; on a one-validator chain with margin 0 no producer is eligible and the window never passes - a permanent halt for two fees.

**Files:**
- Modify: `account/stakeAccount.go` `maturedStakeOf` :588-602 (the only change of logic); its doc comment and `MaturedStakeInDelegatedAccount`'s (:578-586)
- Test: `account/aud5_3e1_matured_floor_test.go`, `blocks/aud5_3e1_matured_floor_test.go`
- Existing tests that change: expected 0. Re-run `account/lock_void_test.go` (the only test file naming `MaturedStakeInDelegatedAccount`); if it asserts a value that relied on a cross-entry subtraction, change only that expectation and say so in the commit.

**Interfaces:**
- Consumes: `inMaturityWindow`, `positiveDeposits` (stakeAccount.go:607-623), `MaturityWindowDeposits` (:633; committed by the state root, unchanged), `StakeLockedFor` (:233), `Unstake` (:654), `blocks.ProducerStakeMatured` (blocks/lottery.go:139), `blocks.ProducerEligibleIn` (:148), `account.StakingSnapshot.MaturedStakeInDelegatedAccount` (stakingSnapshot.go:70), `account.IsAttester` (accountsStakingStates.go:390).
- Produces: `maturedStakeOf(s, n, height, window) = sum over entries e of max(0, e.StakedBalance - windowDeposits_e)`, `windowDeposits_e` = the sum of `positiveDeposits` over `e.StakingDetails` keys in the window - exactly what `MaturityWindowDeposits(e, height, window)` returns summed. Signature unchanged; every reader (live, snapshot, producer, attester) goes through it, so check, application, the fork gate, the evidence paths and the producer agree by construction. No state or root change.

- [ ] **Step 1: Write the failing tests**
- `account/aud5_3e1_matured_floor_test.go` `TestThirdPartyLockUnstakeDoesNotUnmatureAccount` (Review Focus 2): staking state with delegated account 5 holding one own entry of exactly `common.MinStakingForNode` staked at height 0 (key-0 details); at height 100 address B receives `StakeLockedFor(B, L, 100, ..., 5, L, L, sender, 1)` with L = `MinStakingUser` (release = locked: free after one block); at height 101 `Unstake(B, -L, 101, ..., 5)` succeeds; then for heights 101..137: `MaturedStakeInDelegatedAccount(5, h, MinNumberOfBlocksInStake) == MinStakingForNode` (before the fix it is `MinStakingForNode - L`); the same on a `StakingSnapshot` stored at 101 (`StoreStakingAccounts`/`ReadStakingSnapshotAt`); `IsAttester` and `IsTop128StakingNode` verdicts for 5 unchanged across the sequence.
- `TestMaturedStakePerEntryFloor`: table - own deposit in the window counts against its own entry only; an entry whose window deposits exceed its balance contributes 0 and does not reduce another entry's contribution; deposits outside the window and key 0 never subtract; the result equals `sum(max(0, balance - sum(MaturityWindowDeposits(e))))` for 200 random states (seeded `math/rand`).
- `blocks/aud5_3e1_matured_floor_test.go` `TestProducerStillMaturedAfterLockUnstake` (parity): the same sequence; `ProducerStakeMatured(5, 102)` true (producer side, `services.ProducerMayTry` calls it) and `ProducerEligibleIn(snapshot at 101, block at 102 for 5)` nil (fork gate side).
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./account ./blocks -run 'ThirdPartyLockUnstake|PerEntryFloor|StillMaturedAfterLockUnstake' -count=1` - FAIL (matured stake drops by L).
- [ ] **Step 3: Implement** the per-entry floor in `maturedStakeOf`; comments say why a third-party lock does not move the recipient's `LastStakeHeight` (pacing exemption, stakeAccount.go:230) and why the floor is per entry.
- [ ] **Step 4: Run** PASS; build, vet, `go test ./account ./blocks -count=1`.
- [ ] **Step 5: Full suite and commit** - `AUD5-3E-1 matured stake floored per staking entry: a third-party lock unstaked the next block no longer unmatures the whole delegated account`.

---

### Task 2: per-block staking view (design section 2, DELTA-06; node-local, no verdict changes)  [M]

**Files:**
- Create: `account/delegatedView.go` (`DelegatedView`, constructors, generation counter)
- Modify: `account/accountsStakingStates.go` `IsTop128StakingNode` :291, `GetStakedInEligibleDelegatedAccounts` :312, `IsEligibleDelegatedAccount` :327, `IsAttester` :390 (become wrappers over `LiveView(height)`); `delegatedTotalsOf` :340 and `eligibleOperatorOf` :355 move into the view's constructor (the old loop is kept as the test's reference, in `account/aud5_3e2_view_test.go`)
- Modify: `account/stakingSnapshot.go` - `SnapshotView` and `View()` :100-136 are replaced by `(*StakingSnapshot).ViewAt(height)` returning `*DelegatedView`; `IsTop128StakingNode`/`IsAttester` on the snapshot :55, :83 delegate to it; `snapshotTotalsComputed` counts views built over snapshots
- Modify: every wholesale replacement of the staking state bumps the generation: `account/accountsStakingStates.go` :176 (`StakingAccounts = *loaded`), every `StakingRWMutex.Lock()` mutation in `account/stakeAccount.go` (7), `account/operator.go` (5), `account/accountsStakingStates.go` (2); outside `account`: `genesis/genesis.go` :473, `cmd/mining/main.go` :136, `internal/wiredchain/chain.go` :158 call `account.BumpStakingGeneration()` after they write
- Modify: `blocks/processBlock.go` `checkBlockAndTransferFunds` :1452 (build `view := account.LiveView(h)` after `VerifyStateRoot`, before `*mutating = true`; pass it to `checkBlockProducer`), `checkBlockProducer` :132, `VerifyStakeDependent` :76 (exported wrapper builds a view; the apply path calls `verifyStakeDependentOn(newBlock, lastBlock, view)`), `producerEligibilityRefusal` :143 (takes the view)
- Modify: `blocks/attestations.go` `AuthorizeAttestationSigners` :157 and `authorizedAttestations` :190 (read `view.IsAttester`); `blocks/oracleProofs.go` `AuthorizeOracleProofSigners` :365 (reads `view.IsTop128StakingNode`); `blocks/encryptionVote.go` `stakeAndOperatorOfDelegated` :388, `stakeOfDelegated` :411, `VerifyEncryptionVotes` :418 and `encryptionChangeRefusal` :479 (totals and eligibility from a view); `blocks/lotteryEvidence.go` :92-169 (`s.ViewAt(h.Height)`); `blocks/lottery.go` `ProducerEligibleIn` :148 (one `s.ViewAt`)
- Modify: `services/nonceService/serviceNonce.go` `nonceSenderRole` :385 (memoised view, below); `services/blockCreation.go` `CreateBlockFromNonceMessage` (one `LiveView(heightTransaction)` per candidate for the filters and `totalStaked`)
- Existing tests that change: 3 - `account/aud5_3a5_snapshot_attester_test.go` and `blocks/aud5_3a5_lottery_evidence_test.go` (`s.View()` -> `s.ViewAt(height)`, `SnapshotView` -> `DelegatedView`; counter assertions keep their meaning: one view per evidence call), `blocks/stakeDependentVerify_test.go` only if it reaches into `checkBlockProducer` arity (`blocks/operator_change_test.go` calls `checkBlockProducer(b, Block{})` 8 times: pattern `checkBlockProducer(b, p, account.LiveView(b.GetHeader().Height))`) - 4 files in all.
- Test: `account/aud5_3e2_view_test.go`, `blocks/aud5_3e2_view_once_test.go`, `services/nonceService/aud5_3e2_role_view_test.go`

**Interfaces:**
- Consumes: Task 1's `maturedStakeOf`; `operatorAt` (account/operator.go); `common.MinStakingForNode`, `common.MinStakingForAttester`, `common.MinNumberOfBlocksInStake`, `MaxActiveStakingNodes` (accountsStakingStates.go:283).
- Produces (account/delegatedView.go):
  - `type DelegatedView struct` (unexported fields: `height int64`; per id 0..255 `total`, `op [20]byte`, `changedAt int64`, `validator bool`, `matured int64`, `attester bool`; `eligibleStake int64`).
  - `func NewDelegatedView(s *[256]StakingAccountsType, height int64) *DelegatedView` - one pass over the entries (totals and per-entry matured stake `maturedStakeOf(s, n, height-1, MinNumberOfBlocksInStake)`), one sort of the 256 ids by (total desc, `StakeChangedAt` asc, id asc) - id 0 INCLUDED in the rank, as `eligibleOperatorOf`'s loop ranks over all 256 totals (builder check Q10); `validator_n` = total >= `MinStakingForNode`, `op_n` non-zero, rank <= 128; `attester_n` = not validator, `op_n` non-zero, total >= `MinStakingForAttester`, matured >= `MinStakingForAttester`. For the live state the caller holds `StakingRWMutex` (read).
  - `func LiveView(height int64) *DelegatedView` (takes `StakingRWMutex.RLock`); `func (s *StakingSnapshot) ViewAt(height int64) *DelegatedView` (nil for a nil snapshot; a nil view answers false/0 to everything).
  - Methods: `Height() int64`, `Total(n int) int64`, `Operator(n int) common.Address`, `IsEligible(n int) bool`, `IsTop128StakingNode(n int, op common.Address) bool`, `Matured(n int) int64`, `IsAttester(n int, op common.Address) bool`, `EligibleStake() int64` (= `GetStakedInEligibleDelegatedAccounts`). Ids outside 1..255 answer false/0, as today.
  - `func StakingGeneration() uint64`, `func BumpStakingGeneration()` (atomic; bumped by every mutation under the write lock and by every wholesale replacement - rewind, snapshot load, start-up, genesis - builder check Q11).
  - The global `IsTop128StakingNode`, `IsEligibleDelegatedAccount`, `GetStakedInEligibleDelegatedAccounts`, `IsAttester` keep their signatures and answer from a fresh `LiveView(height)` (no memo: tests write `StakingAccounts` directly).
- Produces (blocks): `func verifyStakeDependentOn(newBlock, lastBlock Block, view *account.DelegatedView) error`; `checkBlockProducer(newBlock, lastBlock Block, view *account.DelegatedView) error`; `AuthorizeAttestationSigners(view *account.DelegatedView, atts [][]byte) error`; `AuthorizeOracleProofSigners(view *account.DelegatedView, proofs [][]byte) error`; `VerifyStakeDependent(newBlock, lastBlock Block) error` unchanged (builds `LiveView(h)` and calls `verifyStakeDependentOn`).
- Produces (nonceService): `nonceSenderRole(n, sender, height)` reads `roleView(height)`, a view memoised on (height, `account.StakingGeneration()`), one entry, under its own mutex.

- [ ] **Step 1: Write the failing tests**
- `TestDelegatedViewMatchesOldReaders` (`account/aud5_3e2_view_test.go`): 300 seeded random staking states (ids 0..255 incl. id 0 with stake, equal totals with equal and different `StakeChangedAt`, operators set/pending/none, deposits in and out of the window, the attester minimum straddled); for every id and two heights the view's `IsTop128StakingNode`, `IsEligible`, `IsAttester`, `EligibleStake`, `Matured` equal the reference functions copied from today's code into the test file (`refEligibleOperatorOf`, `refDelegatedTotalsOf`, today's `IsAttester` body). Same on a snapshot view.
- `TestViewGenerationBumpsOnRewindAndLoad`: `StakingGeneration` grows after `Stake`, `Unstake`, `StakeLockedFor`, an operator promotion, `LoadStakingAccounts`-style replacement (the function at :176), and `BumpStakingGeneration`.
- `TestViewBuiltOncePerBlock` (`blocks/aud5_3e2_view_once_test.go`): a test counter `account.ViewsBuiltForTest()` (incremented by `NewDelegatedView`); applying one wiredchain block with 2 oracle proofs through `CheckBlockAndTransferFunds` builds exactly 1 view (today's equivalent was ~510 scans).
- `TestNonceRoleViewMemoised` (`services/nonceService/aud5_3e2_role_view_test.go`): two `nonceSenderRole` calls at one height build one view; a `Stake` in between (generation bump) builds a second; verdicts equal `account.IsTop128StakingNode`/`IsAttester`.
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./account ./blocks ./services/nonceService -run 'DelegatedViewMatches|GenerationBumps|ViewBuiltOnce|RoleViewMemoised' -count=1` - FAIL (undefined).
- [ ] **Step 3: Implement** as specified; update the 4 existing test files.
- [ ] **Step 4: Run** PASS (also `-race` on account, blocks, services/nonceService); build, vet, package tests.
- [ ] **Step 5: Full suite and commit** - `AUD5-3E-2 one staking view per block, producer candidate and nonce-role height (DELTA-06): eligibility, attesters and eligible stake from one pass; verdicts unchanged`.

---

### Task 3: attestations by stake - counting set, bonus, settlement, producer selection, evidence (design section 1, DELTA-02, DELTA-04)  [L]

Why one L task: the bonus q enters the lottery that the precheck, the binding check, the producer's `WinningSecond`, the live `bl` refusal and the evidence paths judge, and the settlement enters the supply line that the producer writes and the check/payment verify. Splitting count and pay, or check and producer, leaves a commit where producers build blocks validators refuse. The genesis-fixture switch lands here too because this task first changes `Genesis` (removes `attestation_bonus_denominator`) and the shipped config's 255 slots.

**Files:**
- Modify: `account/delegatedView.go` (add `EAll()`, `EAtt()`: sums of `Matured(n)` over validators+attesters, over attesters)
- Rewrite: `blocks/attestations.go` - delete `attestationCount` :50, `CandidateAttestationCount` :283, `AttestationRewardSplit` :241, `MintedReward` :252, `attestationPayees` :263; keep `freshNonceAccountOf`, `attestationBudgetError`, `AuthenticateAttestations` (signatures; A1-A3, A5 unchanged); add the settlement (below); `authorizedAttestations` :190 selects as section 1.6
- Modify: `blocks/proofOfSynergy.go` - `validProofWithAttestations` :23 -> `validProofWithBonus(hash common.Hash, difficulty int32, q int64) bool` (D = 1000 fixed); delete `minimalHashProof` :46
- Modify: `blocks/lottery.go` - `CheckLottery` :86 (precheck q: 0 without attestations, 1000 with - builder check Q8); add `CheckLotteryWeighted`; `WinningSecond` :106 takes q
- Modify: `blocks/oracleProofs.go` - add `ProofCountsAsOf` beside `ProofCounts` :231 (`ProofCounts(tx, P) = ProofCountsAsOf(tx, P, P.Height)`)
- Modify: `blocks/processBlock.go` - `checkBlockAndTransferFunds` :1452 (after `VerifyStateRoot`, before `*mutating = true`: view, `BindAttestations`, exact lottery - a failure is `ErrNothingApplied`); `verifyStakeDependentOn` (no longer runs `AuthenticateAttestations`/A4 - done in `BindAttestations`; the exported `VerifyStakeDependent` runs `BindAttestations` first so it stays complete); `CheckBlockTransfers` :651 / `checkBlockTransfers` / `judgeBlockTransfers` :715 (supply check :1094 from the settlement); `ProcessBlockTransfers` :1109, `processBlockTransfers` :1142, `payBlockRewards` :1641 (pay the settlement); `LiveProducerRefusal` :197 (exact lottery after the producer facts); the attestation log line :1547 prints |C| and q
- Modify: `blocks/lotteryEvidence.go` (whole evidence rule, below)
- Modify: `blocks/Block.go` `CheckProofOfSynergy` :135 stays the precheck (`CheckLottery`)
- Modify: `services/blockCreation.go` `ProducerMayTry` :41 and `CreateBlockFromNonceMessage` :65 (returns the settlement); `services/nonceService/onmessage.go` own-candidate check :259-286 (exact lottery + `CheckBlockTransfers` with the candidate's settlement)
- Modify: `services/syncService/fork_verify.go` `competingBlockValidOn` :123 (A4 via the snapshot view at index-1 only, unchanged rule R23) - evidence through the new `CheckLotteryEvidence`
- Modify: `genesis/genesis.go` - drop `AttestationBonusDenominator` from `Genesis` :91, `validateAttestationParams` :1174 (slots in 0..255; slots > 0 needs per-mille 1..1000 and `min_staking_for_attester` > 0), `applyAttestationParams` :1196; `InitGenesis` :1000 passes `blocks.GenesisSettlement(reward)`
- Modify: `common/const.go` - delete `AttestationBonusDenominator` :63-65; add `AttestationBonusResolution int64 = 1000`; `ChainParamsBytes`/`ApplyChainParams` :582-611 carry 24 bytes (slots, per-mille, attester minimum; `ApplyChainParams` refuses fewer than 24)
- Modify: `cmd/scanChain/main.go` :83-101 (stop reading the removed field); `internal/wiredchain/chain.go` :334 (`Supply` from `blocks.NoAttestationSettlement(parent).Minted`)
- Create: `genesis/testdata/genesis-3e.json` (the fixture of Global Constraints; also carries `difficulty_multiplier` 10, `difficulty_change` 10, `max_transactions_per_block` 5000, `max_transaction_in_pool` 50000 until Task 11 removes those fields); modify `.github/workflows/ci.yml` provisioning step (copy the fixture; comment says why)
- Existing tests that change: about 47 files (`grep -rlE "CheckBlockTransfers\(|ProcessBlockTransfers\(|MintedReward|AttestationRewardSplit|CandidateAttestationCount|WinningSecond|attestationCount|AuthorizedAttestations|AuthorizeAttestationSigners|validProofWithAttestations|AttestationBonusDenominator|ChainParamsBytes|ApplyChainParams|CheckLotteryEvidence|IsAttester|nonceSenderRole|CreateBlockFromNonceMessage|config/genesis.json|shippedGenesis|VerifyStakeDependent" --include=*_test.go`). Patterns: (a) 21 callers of `CheckBlockTransfers` and 3 of `ProcessBlockTransfers` (`blocks/balanceTiming_test.go`, `blocks/qwid37_spec_test.go`, `genesis/policy_test.go`) only gain the settlement argument `blocks.NoAttestationSettlement(lastBlock)` (inside package blocks: `NoAttestationSettlement(lastBlock)`); (b) `MintedReward(R, 0)` -> `NoAttestationSettlement(parent).Minted`; (c) bonus tests (`blocks/attestation_bonus_test.go`, `blocks/attestation_reward_test.go`, `blocks/h3_attestation_slots_test.go`, `blocks/aud5_3a5_lottery_evidence_test.go`, `services/syncService/aud5_3a5_linked_header_test.go`) are rewritten to the stake rule - counts become weights, `AttestationBonusDenominator` assignments are deleted; (d) `common/attestation_test.go`, `rpc/server/encr_chain_params_test.go`, `cmd/saleBot/qwid/qwid_test.go`: 24-byte chain params; (e) `genesis/attestation_params_test.go` loses the denominator cases; (f) shipped-file readers -> fixture (`genesis/internal_tests_config_test.go`: slots 254, `genesis/gov04_genesis_bytes_test.go`, `genesis/chainTag_test.go`, `cmd/recoverKey/chain_tag_test.go`, `cmd/recoverKey/send_guard_test.go`).
- Test: `blocks/aud5_3e3_attestation_stake_test.go`, `blocks/aud5_3e3_settlement_parity_test.go`, `blocks/aud5_3e3_evidence_test.go`, `services/aud5_3e3_producer_settlement_test.go`

**Interfaces:**
- Consumes: Task 2's `account.DelegatedView`, `LiveView`, `(*StakingSnapshot).ViewAt`, `verifyStakeDependentOn`, `checkBlockProducer(B, P, view)`; Task 1's per-entry `Matured`; `account.GetReward(supply int64) int64`; `distributeReward(n, amount, operator, perMille, height, recordZero) (int64, error)` (processBlock.go:1700); `proofPauseFlags`, `primarySigned`, `decodeProof`, `freshNonceAccountOf`.
- Produces:
  - `type AttestationPayee struct{ ID int; Signer [common.AddressLength]byte; Pay int64 }`; `type AttestationSettlement struct{ Q int64; Payees []AttestationPayee; Minted int64 }`.
  - `func BindAttestations(view *account.DelegatedView, bl, parent Block) (AttestationSettlement, error)`: `AuthenticateAttestations(bl, parent, parent.Height)`, A4 (every attestation's signer `view.IsAttester(id, signer)`, else error), then `settle`. The ONE function that decides C, q and pay - called by application, by `VerifyStakeDependent`, by `LiveProducerRefusal` (through `SettleAttestations`), by the producer (through `CandidateSettlement`).
  - `func SettleAttestations(view *account.DelegatedView, bl, parent Block) (AttestationSettlement, error)` (A4 + settle, no signature authentication - used where `CheckBaseBlock` on the same parent already authenticated). settle: C = attestations with `ProofCounts(tx, parent)`; A = sum of `view.Matured(id)` over C; q per Global Constraints; R, Pp, S, `pay_i`; payees in block order; `Minted = Pp + sum(pay_i)`; with attestations off or none embedded: `Q 0`, no payees, `Minted = Pp` (on) or `R` (off).
  - `func CandidateSettlement(view *account.DelegatedView, lastBlock Block, height int64, delegated common.Address, atts [][]byte) (AttestationSettlement, error)`; `func NoAttestationSettlement(parent Block) AttestationSettlement`; `func GenesisSettlement(reward int64) AttestationSettlement` (`Minted: reward`, producer takes all).
  - `func CheckLotteryWeighted(bl, parent Block, q int64) error` (nonce carried; `validProofWithBonus(ticket, d, q)`); `CheckLottery(bl, parent)` = `CheckLotteryWeighted(bl, parent, 0 or 1000)` by whether attestations are embedded.
  - `func WinningSecond(parent Block, delegated common.Address, height, from, to, q int64) (int64, int32, bool)` (difficulty per second as today until Task 4).
  - `func CheckBlockTransfers(block, lastBlock Block, tree *transactionsPool.MerkleTree, onlyCheck bool, s AttestationSettlement) (reward, fee int64, err error)` - `reward` is `s.Minted`; the supply rule is `supply(P) + s.Minted == supply(B)`.
  - `func ProcessBlockTransfers(block, lastBlock Block, s AttestationSettlement, tree *transactionsPool.MerkleTree) (int64, error)`; `payBlockRewards(block Block, s AttestationSettlement) error`: producer gets `Minted - sum(pay_i)` plus every `left` of `distributeReward(p.ID, p.Pay, p.Signer, 0, h, false)`; never reads staking to compute amounts.
  - `func ProofCountsAsOf(tx *transactionsDefinition.Transaction, parent Block, asOf int64) bool`.
  - `func AuthorizedAttestations(view *account.DelegatedView, atts [][]byte, lastBlock Block, height int64, producerID int) [][]byte`: the validator rules + `ProofCounts`, sorted by `view.Matured(id)` desc then id asc, taken while count < `AttestationSlots` and the encoding fits `MaxAttestationBudgetBytes` (one that does not fit is skipped, the next tried).
  - `func CheckLotteryEvidence(bl, parent Block, s *account.StakingSnapshot, asOf int64) error`: body hash; nonce; wins with q = 0 -> nil; bonus ONLY when `s != nil && s.Height == parent height`: over attestations only (oracle proofs no longer count), `view := s.ViewAt(h)`, accumulate `Matured(id)` of those that are fresh, not the producer's, first per id, `view.IsAttester`, verify (`verifyEvidenceNonce`) and pass `ProofCountsAsOf(tx, parent, asOf)`; `q_ev` by the bonus formula with `view.EAll()`; stop at the first win. `AuthorizeAttestationSignersIn(s, atts, height)` uses `s.ViewAt(height)`.
  - `services.CreateBlockFromNonceMessage(...) (blocks.Block, blocks.AttestationSettlement, error)`; `ProducerMayTry` uses q = 1000 when any attestation for the height is stored, else 0 (an upper bound; the candidate is exact).
  - `common.AttestationBonusResolution int64 = 1000`; 24-byte `ChainParamsBytes`.

- [ ] **Step 1: Write the failing tests** (`blocks/aud5_3e3_attestation_stake_test.go` and siblings; attester states built in the staking map as `blocks/attestation_reward_test.go` does, attestations signed as `blocks/attestation_validation_test.go` does):
- `TestAttestationPayIsProRataToMaturedStake`: 254 attester accounts of 10 QWD vs one account of 2,540 QWD, S = 414,000,000: the split pays in total what the single account is paid minus at most 253 base units; `sum(pay_i) <= S`.
- `TestBonusFromAttesterStakeOnly`: a block embedding validators' fresh oracle proofs and no attestations has q = 0.
- `TestNonCountingAttestationNeitherCountedNorPaid` (DELTA-04, Review Focus 3): an attestation failing `ProofCounts` (signer holds an eligible spare, no second signature) stays valid; it is not in C, not paid, and `Minted` excludes it; the block applies.
- `TestWeightsReadBeforeTransactions` (Review Focus 2): the block itself unstakes an attester's whole stake; settlement and payment use the parent's weight (the unpaid part goes to the producer through `distributeReward`'s `left`).
- `TestAttesterStakeChangedInParentBlock` (Review Focus 2): stake that matured AT the parent counts; stake unstaked in the parent does not; a third-party lock-and-unstake in the parent leaves the account's weight unchanged (Task 1).
- `TestQIsClampedAndZeroOnEmptyStake` (Review Focus 3): C empty -> 0; `E_all = 0` -> 0; A = E_all -> 1000; a hand-made view with A > E_all -> 1000, no panic in `bits.Div64`.
- `TestSingleAttesterTakesWholeShare`: one attester, E_att = its stake: `pay = S` exactly, `Minted = R`.
- `TestPrecheckQZeroWithoutAttestations` and `TestPrecheckAcceptsWhatBindingAccepts` (Review Focus 1): for 2,000 random tickets/difficulties/weights, binding-accepts implies precheck-accepts; a plain block is judged with q = 0.
- `TestExactLotteryFailureAppliesNothing`: a block winning only with q = 1000 whose real q is 0 fails `CheckBlockAndTransferFunds` with `errors.Is(err, ErrNothingApplied)` and `StateChanged(err) == false`.
- `TestProducerSettlementEqualsValidator` (parity, `blocks/aud5_3e3_settlement_parity_test.go`): on one parent state, `CandidateSettlement(view, P, h, del, AuthorizedAttestations(view, stored, P, h, id))` equals `BindAttestations(LiveView(h), built block, P)` (Q, payees, Minted); with 300 stored attestations, slots 254 and a budget that fits 200, the selection is the 200 heaviest by `Matured` then id; the built block applies.
- `TestSettlementPathGenesisAndWiredChain`: genesis applies with `GenesisSettlement`; a wiredchain block's supply equals `NoAttestationSettlement(parent).Minted`; `cmd/checkSupply`'s invariant (accounts + staked + rewarded + BlockFee = Supply) holds after a block with attestations (call its checker function on the test state).
- `TestLiveProducerRefusalRunsExactLottery`: a live block winning only with a q its real settlement does not reach is refused by `LiveProducerRefusal` (charged only when its state root equals ours - existing R15 handling unchanged).
- Evidence (`blocks/aud5_3e3_evidence_test.go`): `TestEvidenceNoBonusOffParentSnapshot` (snapshot one block below the parent: a bonus-dependent header fails; at the parent: passes); `TestEvidenceNeverExceedsBindingOnParentSnapshot` (random states: q_ev <= binding q); `TestEvidenceIgnoresOracleProofs`.
- `services/aud5_3e3_producer_settlement_test.go` `TestOwnCandidateCheckedWithItsSettlement`: `CreateBlockFromNonceMessage` returns a block whose supply is `parent + settlement.Minted`, and the own-candidate path accepts it.
- `genesis`: `TestFixtureIs3EShape` (the fixture decodes, `validateAttestationParams` passes, slots 254, no `attestation_bonus_denominator` key); `common`: `TestChainParams24Bytes`.
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./blocks ./services/... ./genesis ./common -run 'ProRata|FromAttesterStakeOnly|NonCountingAttestation|WeightsReadBefore|StakeChangedInParent|QIsClamped|SingleAttester|Precheck|ExactLotteryFailure|SettlementEquals|SettlementPath|LiveProducerRefusalRunsExact|Evidence|OwnCandidateChecked|FixtureIs3E|ChainParams24' -count=1` - FAIL (undefined).
- [ ] **Step 3: Implement** as specified, then update the existing tests by the patterns above.
- [ ] **Step 4: Run** PASS (also `-race` on blocks, account, services); build, vet, package tests; `go build ./cmd/...`.
- [ ] **Step 5: Full suite and commit** - `AUD5-3E-3 attestations by matured stake: only counting attestations (ProofCounts) weigh the bonus, pay pro rata over attester stake, one settlement from the parent state for check, payment and producer; evidence counts a bonus only on the parent's snapshot; genesis test fixture`.

---

### Task 4: difficulty controller with ancestor anchors on every path; deferral for deeper forks (design section 4, DEVNET-05)  [L]

Why one L task: the declared difficulty is judged by `CheckBaseBlock` (precheck and binding, every path), produced by `WinningSecond`, and re-judged by `linkedHeader`; the rule, its anchor source per path and the producer change together or producers build blocks validators refuse.

**Files:**
- Create: `blocks/difficulty.go` (constants, `DifficultyAt`, `ValidDifficulty`, `NextDifficulty`, `AnchorHeight`, `TimeSource`, `StoredTimes`, `ChainTimes`)
- Modify: `blocks/proofOfSynergy.go` - delete `AdjustDifficulty` :56 and the old `ValidDifficulty` :79
- Modify: `blocks/processBlock.go` - `checkBaseBlock` :262 (difficulty check :374 through `TimeSource`; `validateBlockTimestamp` :26 adds block 1's forward-time rule, which is today skipped for height < 2); `CheckBaseBlock(newBlock, lastBlock, force)` :250 keeps its signature (stored anchors); add `CheckBaseBlockWith`
- Modify: `blocks/lottery.go` `WinningSecond` :106 (one `NextDifficulty` for all seconds: the difficulty no longer depends on the stamped second)
- Modify: `services/blockCreation.go` `CreateBlockFromNonceMessage` (declares `NextDifficulty(lastBlock, StoredTimes(lastBlock))`)
- Modify: `services/syncService/onmessage.go` batch check :1259 (`CheckBaseBlockWith(block, oldBlock, false, ChainTimes(batch[:i], StoredTimes(...)))`) and the deeper-fork branch :1010-1026 (carries deferral evidence)
- Modify: `services/syncService/fork_verify.go` - `linkedHeader` :212 returns `linkState` (`notLinked`, `linked`, `linkedDeferred`); `branchEvidence` gains `deferred []blocks.Block`; `branchTipFrom` :299-321 accepts `linkedDeferred` only for the lowest `common.DifficultyWindow` headers of a deeper-fork run (its anchors lie below the fork point) and re-judges them at the join with `ChainTimes(run, StoredTimes(ancestor))`; `verifiedAheadTop` :272 treats `linkedDeferred` as `notLinked` (no deferral on our own chain); `competingBlockValidOn` :123 anchors from our stored chain below index
- Modify: `services/forkSuffix.go` :440 (stored anchors: the suffix re-applies on our chain - unchanged call)
- Modify: `common/const.go` :25-29 - delete `DifficultyMultiplier`, `DifficultyChange`; `BlockTimeInterval int64 = 10`; add `DifficultyWindow int64 = 4`, `DifficultyGain int64 = 4`, `DifficultyMaxStep int64 = 120`, `MinDifficulty int32 = 500`, `MaxDifficulty int32 = 12800`
- Modify: `genesis/genesis.go` - `Genesis.BlockTimeInterval int64` :57; `applyGenesisParams` :1036 stops assigning `DifficultyMultiplier`/`DifficultyChange` (the struct fields stay, ignored, until Task 11 deletes them with the vector regeneration); `Load` :1088 refuses `difficulty` outside [500, 12800] and `block_time_interval < 1`; update the fixture `genesis/testdata/genesis-3e.json` (difficulty 820, block_time_interval 10 integer)
- Modify: `keyactions/viewcache.go` :14, `keyactions/governance.go` :23 (int64 arithmetic)
- Modify: `internal/wiredchain/chain.go` - base blocks get difficulty `MinDifficulty`; `Seal` :323 searches seconds from parent+1 for a winning ticket at `NextDifficulty(parent, StoredTimes(parent))` (bounded loop, `t.Fatal` after 10^6 seconds)
- Test: `blocks/aud5_3e4_difficulty_test.go`, `blocks/aud5_3e4_simulation_test.go`, `services/syncService/aud5_3e4_deferred_test.go`, `genesis/aud5_3e4_difficulty_params_test.go`
- Existing tests that change: about 29 files (`grep -rlE "AdjustDifficulty|ValidDifficulty|WinningSecond|NonceMessage\(|CheckBaseBlock\(|Difficulty:|DifficultyMultiplier|DifficultyChange|BlockTimeInterval|validateBlockTimestamp|linkedHeader|branchTipFrom|evidenceFrom|verifiedAheadTop" --include=*_test.go`). Patterns: (a) `blocks/proofOfSynergy_test.go` (8 sub-tests of the float band) is replaced by the controller tests; (b) header fixtures with `Difficulty: 1..100` that reach `CheckBaseBlock` get `Difficulty: blocks.DifficultyAt(...)` or `common.MinDifficulty` with timestamps spaced `BlockTimeInterval`; (c) tests that mine a winning second keep looping over seconds: at d = 500 a ticket wins when the top 5 bits of the 128-bit AND are zero, (3/4)^5 = ~24 % per second, so a loop of a few dozen seconds suffices (no lottery hook is needed); (d) `linkedHeader` callers compare to `linked`; (e) `cmd/genesisTool/procedure_test.go` and `genesis/chainTag_test.go` keep `DifficultyMultiplier`/`DifficultyChange` literals until Task 11 (fields still exist), `BlockTimeInterval: 10` stays valid as int64.

**Interfaces:**
- Consumes: `blocks.ErrLocalStorage`; `LoadHashOfBlock`/`LoadBlock` (stored chain); Task 3's `WinningSecond(parent, delegated, height, from, to, q)`, `validProofWithBonus`.
- Produces (blocks/difficulty.go):
  - `type TimeSource interface{ TimestampAt(height int64) (int64, error) }`; `var ErrAnchorUnavailable = errors.New("difficulty anchor not available")`.
  - `func StoredTimes(parent Block) TimeSource` - answers heights <= parent height from our stored chain, refusing with `ErrAnchorUnavailable` when the stored block at parent height is not `parent` (hash compare); a read failure wraps `ErrLocalStorage`.
  - `func ChainTimes(run []Block, below TimeSource) TimeSource` - heights inside `run` from it, others from `below`.
  - `func AnchorHeight(h int64) int64` (= `h-1-min(4, h-2)` for h >= 3, else -1).
  - `func DifficultyAt(parentD int32, parentTs, anchorTs, h int64) int32` (pure, Global Constraints formula); `func ValidDifficulty(newD, parentD int32, parentTs, anchorTs, h int64) bool` (== `DifficultyAt`); `func NextDifficulty(parent Block, times TimeSource) (int32, error)`.
  - `func CheckBaseBlockWith(newBlock, lastBlock *Block, force bool, times TimeSource) error` (`CheckBaseBlock` = `CheckBaseBlockWith(..., StoredTimes(*lastBlock))`); an `ErrAnchorUnavailable` from the stored source is a refusal of the block (it does not extend our stored chain), an `ErrLocalStorage` a local fault.
  - Block 1: `ts(1) <= now + MaxBlockForwardInTime` (now from the validator's clock; ts(0) is the genesis timestamp; no lower bound beyond `> ts(0)`).
- Produces (syncService): `type linkState int` with `notLinked`, `linked`, `linkedDeferred`; `linkedHeader(block, index, parent, snaps, times blocks.TimeSource) linkState`; `branchEvidence.deferred []blocks.Block`.

- [ ] **Step 1: Write the failing tests**
- `TestDifficultyControllerRule` (Review Focus 4): table over h = 1..6 incl. h = 3 (w = 1), h = 4 (w = 2), h = 6 (w = 4): `d1 = d0`, `d2 = d1`; span exactly T*w -> unchanged; h = 4 with the least span 2 (timestamps strictly increase, so span >= w) -> step = 4*(20-2)/2 = +36, the maximum rise (any h: 4*(10w-w)/w = 36); h = 6 with span 400 -> 4*(40-400)/4 = -360 -> -120 (clamp); every expected value is written next to its formula in the test; negative step truncates toward zero (`-7/2 = -3`); clamps at 500 and 12800.
- `TestFirstBlockAfterOutage` (Review Focus 4): parent ts 3 days after the anchor -> step = -120, d floors at 500; the next 4 blocks at T recover by the formula.
- `TestBlock1NotInFuture`: block 1 stamped now+16 s refused; now+15 accepted; previously accepted at any time.
- `TestBatchAnchorsBeforeStore` (Review Focus 1): a 6-block batch judged with `ChainTimes(batch[:i], StoredTimes(tip))` before any is stored: accepted; the same block 5 judged with `StoredTimes` alone -> `ErrAnchorUnavailable`.
- `TestDifficultyAnchorSources`: one table over the sources - batch (`ChainTimes`), fork run (`ChainTimes` over the run above the stored ancestor), stored chain (`StoredTimes`), and a stored read fault (test hook of the block store) -> `errors.Is(err, ErrLocalStorage)`, no verdict.
- `TestWinningSecondUsesBlockDifficulty` (producer parity): `CreateBlockFromNonceMessage`'s declared difficulty equals `NextDifficulty`; a block declaring d+1 is refused by `CheckBaseBlock` and by `CheckBlockAndTransferFunds` (via its `CheckBaseBlock` precheck in the live handler / sync) with the same error class.
- `TestWinningSecondDifficultyIndependentOfSecond`: every candidate second gets the same difficulty, the one `NextDifficulty` gives.
- `TestDifficultySimulation` (`blocks/aud5_3e4_simulation_test.go`, design section 4's simulation): seeded, 1, 4 and 32 validators, 20,000 blocks each, the lottery at q = 0 modelled by its exact win probability per second at d (one ticket per validator per second): mean block time in [9.7, 10.3] s and p90 <= 25 s; half the validators leaving, and their number doubling, settle within 40 blocks (mean of the next 100 within the band); 10 consecutive slow blocks never take d below 500; skipped under `-short`.
- `services/syncService/aud5_3e4_deferred_test.go`: `TestMinorityNodeAdoptsHonestFork3Deep` (an honest branch forking 3 below our tip, whose lowest headers' anchors lie below the fork point and are not ours: `branchTipFrom` reaches the tip with deferral, the join re-judges and adopts); `TestDeferredDifficultyNeverRewinds` (a branch whose deferred header fails the re-judge at the join: no rewind, `forkRefused`, nobody charged); `TestVerifiedAheadNeverDefers` (on our own chain `linkedDeferred` stops the run).
- `genesis/aud5_3e4_difficulty_params_test.go` `TestGenesisRefusesDifficultyOutsideBounds`: 499 and 12801 refused at `Load`, 500 and 12800 accepted; `block_time_interval` 0 refused; the fixture loads.
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./blocks ./services/syncService ./genesis -run 'DifficultyController|AfterOutage|Block1NotInFuture|BatchAnchors|AnchorSources|WinningSecondUses|IndependentOfSecond|DifficultySimulation|Adopts.*3Deep|DeferredDifficulty|VerifiedAheadNeverDefers|OutsideBounds' -count=1` - FAIL.
- [ ] **Step 3: Implement** as specified (no lottery override hook: d >= 500 still wins ~24 % of seconds). Update the existing tests by the patterns.
- [ ] **Step 4: Run** PASS (also `-race` on blocks, services/syncService); build, vet, package tests.
- [ ] **Step 5: Full suite and commit** - `AUD5-3E-4 difficulty controller (W=4, K=4, step 120, 500..12800) from one ancestor timestamp on every path; batch and fork anchors; deeper-fork headers deferred and re-judged at the join; block 1 not in the future; genesis bounds`.

---

### Task 5: canonical signatures and the fixed-length scheme list (design section 5, CRYPTOIMPL-02)  [M]

**Files:**
- Create: `crypto/oqs/fixedLength.go` (`FixedLengthSignatureSchemes`, `IsFixedLengthSignatureScheme`, `SignatureLengthOf`)
- Create: `common/signatureFlag.go` (`SignatureFlag`)
- Modify: `wallet/wallet.go` `Verify` :1756 (first statement: `SignatureEncodingRefusal`; `primary := sig[0] == 0` becomes `SignatureFlag`); add `SignatureEncodingRefusal`
- Modify: `common/types.go` `Signature.Init` :474 (flag >= 2 refused at decode)
- Modify: the flag readers (each switches to `common.SignatureFlag` and treats `ok == false` as the refusal it already has for an empty signature): `transactionsDefinition/transaction.go` :705, :1202; `transactionsDefinition/keyRegistration.go` :66 (possession proof through `wallet.Verify`), :179; `transactionsDefinition/recovery.go` :272, :532 (address-reveal old signature: raw liboqs, the length rule `len(oldSig) == SignatureLengthOf(oldScheme)` and the scheme in the fixed list); `blocks/oracleProofs.go` :238, :258; `blocks/attestations.go` :79; `services/transactionServices/intrinsic.go` :63 (a bad flag or length is intrinsic - charged as today's empty signature); `services/transactionServices/onmessage.go` :366; `services/nonceService/replay.go` :105; `services/nonceService/onmessage.go` :110; `rpc/server/server.go` :400; `cmd/registerPubKey/main.go`; `message/baseTransactionMessage.go` :136 (log only, unchanged behaviour)
- Modify: `blocks/encryptionVote.go` `checkEncryptionChangeShape` :127 (a replacement by a scheme outside the list is refused); `genesis/genesis.go` `genesisSchemesRefusal` :156 (defaults outside the list refused)
- Existing tests that change: about 26 files use `"Falcon-512"`/`"Falcon-1024"`; those that VOTE or install one as a replacement (`blocks/encryption_vote_test.go`, `blocks/s309_vote_encryption_test.go`, `blocks/keys13_*_test.go`, `blocks/unpause_gate_test.go`, `blocks/address_reveal_scheme_test.go`, `services/*scheme*`, `pubkeys/*` - grep `-l '"Falcon-512"\|"Falcon-1024"'` and keep only the ones that reach `checkEncryptionChangeShape` or `genesisSchemesRefusal`) switch the replacement to `"Falcon-padded-1024"` (pub 1,793) or `"ML-DSA-44"` (pub 1,312), choosing one whose public-key length differs from both slots' schemes (Task 6 will also refuse retired lengths: pick a family not used earlier in the same test). Tests that only sign/verify with Falcon-512 keys outside votes are unchanged. Expect about 12 to change.
- Test: `wallet/aud5_3e5_canonical_sig_test.go`, `crypto/oqs/aud5_3e5_fixed_length_test.go`, `blocks/aud5_3e5_scheme_list_test.go`, `services/transactionServices/aud5_3e5_intrinsic_flag_test.go`

**Interfaces:**
- Consumes: liboqs `Signature.Details()` (`LengthSignature`), `oqs.PubKeyLength(sigName)` (encryptSchemes.go:171).
- Produces:
  - `var FixedLengthSignatureSchemes = []string{...}` (sorted, the 54 names of design section 5: Dilithium2/3/5, ML-DSA-44/65/87, Falcon-padded-512/-1024, the 12 SPHINCS+, MAYO-1/2/3/5, the 18 cross-rsdp/rsdpg, the 12 OV; exact strings as liboqs 0.13.0 `SupportedSigs()` spells them); `func IsFixedLengthSignatureScheme(name string) bool`; `func SignatureLengthOf(sigName string) (int, error)`.
  - `func SignatureFlag(sig []byte) (primary bool, ok bool)` - ok iff `len(sig) >= 1 && sig[0] <= 1`.
  - `func SignatureEncodingRefusal(sig []byte, sigName, sigName2 string) error` - nil iff the flag is 0 or 1 and `len(sig)-1 == SignatureLengthOf(slot scheme)`; error texts name the flag or the two lengths.

- [ ] **Step 1: Write the failing tests**
- `TestFixedLengthListMatchesLiboqs` (crypto/oqs): every listed name is supported; for each, 20 signatures over different messages all have length `length_signature`; `Falcon-512` and `Falcon-1024` are absent; the list is sorted and has 54 entries.
- `TestTrimmedFalconPaddedRefused` (wallet): a valid Falcon-padded-512 signature with its trailing zero bytes removed (recon 6), and with one zero byte appended -> `Verify` false and `SignatureEncodingRefusal` non-nil; the canonical form verifies.
- `TestSignatureFlagMustBeZeroOrOne` (parity, table over the sites, flags 2..255 of a valid secondary signature): transaction `Verify`, `VerifyNonce` (nonce, oracle proof, attestation), header `Verify`, key-possession proof, RPC request verification, handshake `verifyPeer` - each refuses flag 2 and a short body; `common.Signature.Init` refuses flag 2.
- `TestBadFlagIsIntrinsic` (transactionServices): a gossiped transaction with flag 2 -> `intrinsicVerifyFailure` true (charged); a valid transaction from an unknown key -> false.
- `TestVariableLengthSchemeRefused` (blocks): a vote replacing the spare with `Falcon-512` is refused by `checkEncryptionChangeShape`, by `EncryptionChangeRefusal` (producer) and by `VerifyEncryptionVotes` (binding) - same error class; `genesisSchemesRefusal` refuses `Falcon-512` defaults.
- `TestAddressRevealOldSignatureLength`: an address reveal whose old signature is one byte short is refused by `Verify`.
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./crypto/oqs ./wallet ./blocks ./services/transactionServices ./transactionsDefinition -run 'FixedLengthList|TrimmedFalconPadded|SignatureFlagMustBe|BadFlagIsIntrinsic|VariableLengthScheme|OldSignatureLength' -count=1` - FAIL.
- [ ] **Step 3: Implement**; update the existing vote tests (pattern above).
- [ ] **Step 4: Run** PASS; build, vet, package tests.
- [ ] **Step 5: Full suite and commit** - `AUD5-3E-5 canonical signatures: flag 0 or 1 and the scheme's exact length at every verify site; only fixed-length schemes in genesis and votes`.

---

### Task 6: scheme-vote guards and spare-replacement spacing with the `PC` record (design sections 7, 8; KEYS-10 part 2)  [M]

**Files:**
- Modify: `common/const.go` (prefix `SchemeChangesDBPrefix = "PC"` beside PB :286 / PS :291); `common/recovery.go` (`SchemeChangeSpacingBlocks int64 = RecoveryCommitMaturityBlocks`, `MaxPrimaryPubKeyHandshakeBytes = 15131`, `MaxPrimarySchemeHandshakeBytes = 15251`)
- Modify: `pubkeys/registryHeight.go` - add `schemeChanges`, `RecordSchemeChange`, `DropSchemeChangesAbove`, `LastSchemeChangeAsOf`, built like `schemeBreaks` :178 / `RecordSchemeBreak` :210 / `DropSchemeBreaksAbove` :234; `SchemeRecordsReadable` :331 also reads `PC`
- Modify: `blocks/recovery.go` `applyRecoveryMaintenance` :178 (one `RecordSchemeChange(h, kind)` for the slot change of the block, beside :185 / :292); `blocks/processPubKey.go` `trimSchemeRecordsAbove` :609 (adds `DropSchemeChangesAbove`)
- Modify: `blocks/encryptionVote.go` - `checkEncryptionChangeShape` :127 gains guard (a) (primary bounds) and guard (b) (key length equal to the replaced scheme's, the other slot's - today's `sameKeyLength` :166 - or any retired `PS` scheme's as of the parent) and the spacing (spare replacement with `c > 0 && h-c < SchemeChangeSpacingBlocks` refused, `c = pubkeys.LastSchemeChangeAsOf(h-1)`); the function now takes the height (sites: `checkEncryptionSlotChanges` :232 precheck, `VerifyEncryptionVotes` :418 binding, `encryptionChangeRefusal` :479 producer); `services/blockCreation.go` `ownSchemeVotes` :370 goes through `EncryptionChangeRefusal` (already does - confirm, no new call)
- Modify: `pubkeys/registryHeight.go`: add `RetiredSchemeNamesAsOf(h int64) ([]string, error)` over `retiredSchemes` :257 (names retired at heights <= h; fault rules as `SchemeRetiredAsOf` :341)
- Create: `tcpip/aud5_3e6_handshake_bound_test.go` (the two frame-size tests); Modify: `tcpip/handshake.go` (extract `encodeResponse`, no wire change)
- Existing tests that change: ~6 - vote tests that replace a scheme by one whose public-key length equals a retired scheme's or that replace the spare twice within 60,480 blocks (`blocks/keys13_spare_guard_test.go`, `blocks/encryption_vote_test.go`, `blocks/s309_vote_encryption_test.go`, `blocks/unpause_gate_test.go`, `blocks/address_reveal_scheme_test.go`, `services/*scheme_vote*`): pick schemes from distinct families, and space spare replacements by `SchemeChangeSpacingBlocks` (heights are free in these fixtures). `pubkeys` tests that enumerate prefixes in `SchemeRecordsReadable` gain `PC`.
- Test: `pubkeys/aud5_3e6_pc_record_test.go`, `blocks/aud5_3e6_vote_guards_test.go`, `blocks/aud5_3e6_spacing_test.go`, `services/aud5_3e6_rewind_pc_test.go`

**Interfaces:**
- Consumes: Task 5's `oqs.SignatureLengthOf`, `oqs.PubKeyLength`; `pubkeys.ErrRegistryRead`, `database.MainDB.GetOptional`; `transactionsDefinition.RaiseRegistryFault`; `blocks.GuardLocalFault`; `slotChangeBreaks` (recovery.go:337) to classify the change.
- Produces:
  - `const (SchemeChangePausePrimary byte = 1; SchemeChangeReplacePrimary = 2; SchemeChangeUnpausePrimary = 3; SchemeChangeReplaceSpare = 4)` in `pubkeys`.
  - `func RecordSchemeChange(height int64, kind byte) error`; `func DropSchemeChangesAbove(height int64) error`; `func LastSchemeChangeAsOf(height int64) (int64, error)` (0 when none; a length not a multiple of 9 or a kind outside 1..4 -> error wrapping `ErrRegistryRead`). No `PJ` entry.
  - `checkEncryptionChangeShape(newBytes []byte, parent Block, primary bool, height int64) (bool, error)`.

- [ ] **Step 1: Write the failing tests**
- `TestPCRecordReadWrite` (pubkeys): record kinds 1..4 ascending, `LastSchemeChangeAsOf` at, below and above them; no `PJ` entry is written.
- `TestPCReadFaultIsLocal`: a 10-byte record, kind 5 and a `GetOptional` fault (the 3A test hook) -> `errors.Is(err, ErrRegistryRead)`; `SchemeRecordsReadable` fails; through `CheckBaseBlock` on a spare-replacement block the fault is a local fault (`ErrLocalStorage`, nothing charged), never a refusal.
- `TestPCRecordTrimmedLikePB` (Review Focus 5): after `trimSchemeRecordsAbove(h)` (rewind) and after the start-up sweep `UnregisterPubKeysAboveStart(h)` the `PC` entries above h are gone, those at or below stay - as for `PB`/`PS`.
- `TestSpareReplacementSpacing` (parity): for c of each kind 1..4 (e.g. an un-pause at c), a spare replacement at c+60,479 is refused by precheck (`checkEncryptionSlotChanges`), binding (`VerifyEncryptionVotes`) and producer (`EncryptionChangeRefusal`) alike, at c+60,480 accepted by all three; a primary pause, a primary replacement and an un-pause at c+1 are never spaced; no earlier change (c = 0) never spaced.
- `TestRewindAcrossSpareReplacementRestoresSpacing` (Review Focus 5, services): apply a spare replacement at h, rewind to h-1 (`resetAccountsAndBlocksSyncLocked` through a test chain), `LastSchemeChangeAsOf` answers the earlier change, and a replacement at h is accepted again.
- `TestPrimaryReplacementHandshakeBounds`: a primary replacement by a scheme with pub 15,132 (or the real `SPHINCS+-SHA2-128f-simple`, pub + sig over 15,251) refused; spare not bounded.
- `TestReplacementWithRetiredKeyLengthRefused` (A -> B -> A'): A -> B then a replacement by a scheme with A's public-key length (`Dilithium2` after `ML-DSA-44` retired) refused in either slot; the replaced scheme's own length and the other slot's refused.
- `tcpip`: `TestHandshakeFitsPrimaryPubKeyBound` (msg1 with a 15,131-byte key fits `maxHandshakeFrame`, 15,132 does not) and `TestHandshakeFitsPrimarySchemeBound` (msg2 with pub + sig = 15,251 fits, one more does not), msg1 through `encodeHello` (handshake.go:153); msg2 through `encodeResponse(pub, nonceR, kemCt, sig []byte) []byte`, extracted from `HandshakeResponder` :460 in this task (no byte change - `TestHandshake*` of stage 3B pin it).
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./pubkeys ./blocks ./services ./tcpip -run 'PCRecord|PCReadFault|SpareReplacementSpacing|RewindAcrossSpare|PrimaryReplacementHandshake|RetiredKeyLength|HandshakeFitsPrimary' -count=1` - FAIL.
- [ ] **Step 3: Implement**; update the existing tests.
- [ ] **Step 4: Run** PASS (also `-race` on blocks, pubkeys); build, vet, package tests.
- [ ] **Step 5: Full suite and commit** - `AUD5-3E-6 scheme votes: primary bounded by the handshake frame, no replacement with a used key length, spare replacements spaced 60,480 blocks after the last scheme change (PC record, trimmed on rewind)`.

---

### Task 7: no address reveal after an opening of the same sender in one block (design section 9, KEYS-08 residual)  [S]

**Files:**
- Modify: `blocks/processBlock.go` `checkOneRevealPerIdentity` :488 (called from `judgeBlockTransfers` :806, block order)
- Producer (unchanged, confirmed by a test): `blocks/processTransaction.go` `withoutRevealsOfRegistrants` :472 holds back such a reveal whatever the order
- Existing tests that change: 0 expected (`blocks/recovery_test.go`, `blocks/audit_1205_state01_test.go` `TestRevealFirstBlockStillValid` must pass unchanged)
- Test: `blocks/aud5_3e7_opening_then_reveal_test.go`

**Interfaces:**
- Consumes: `Transaction.IsCommitmentRegistration()`, `Transaction.IsAddressReveal()`, `GetSenderAddress()`.
- Produces: `checkOneRevealPerIdentity` keeps its signature; while walking the block in order it records the senders of commitment registrations and refuses an address reveal whose sender is recorded (error text: "address reveal of <addr> after its commitment registration in the same block"). No new exported name.

- [ ] **Step 1: Write the failing tests**
- `TestOpeningThenAddressRevealRefused` (parity): a block [opening of A, address reveal of A] is refused by `CheckBlockTransfers(..., onlyCheck=true)` and by `CheckBlockAndTransferFunds` with the same error; state at the parent after the latter.
- `TestRevealThenOpeningStillValid`: [reveal of A, opening of A] is accepted (as `TestRevealFirstBlockStillValid`).
- `TestProducerBuildsNeitherOrder`: both pooled -> `FilterUnbuildableTransactions` keeps the opening and holds back the reveal; the built block applies.
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./blocks -run 'OpeningThenAddressReveal|RevealThenOpening|ProducerBuildsNeitherOrder|RevealFirstBlockStillValid' -count=1` - the first FAILS.
- [ ] **Step 3: Implement**.
- [ ] **Step 4: Run** PASS; build, vet, `go test ./blocks -count=1`.
- [ ] **Step 5: Full suite and commit** - `AUD5-3E-7 an address reveal after its sender's commitment registration in the same block is refused`.

---

### Task 8: EIP-3860 - initcode limit and word gas, unconditional (design section 10, EVM-09)  [M]

**Files:**
- Modify: `params/protocol_params.go` (beside `MaxCodeSize` :126: `MaxInitCodeSize = 2 * MaxCodeSize` (49,152), `InitCodeWordGas uint64 = 2`)
- Modify: `core/evm/errors.go` :38 (`ErrMaxInitCodeSizeExceeded = errors.New("max initcode size exceeded")`)
- Modify: `core/evm/gas_table.go` :275-300 (port go-ethereum v1.11 `gasCreateEip3860`, `gasCreate2Eip3860`: memory gas + `InitCodeWordGas` x words; CREATE2 also `Keccak256WordGas` x words; size > `MaxInitCodeSize` -> `ErrMaxInitCodeSizeExceeded`)
- Modify: `core/evm/jump_table.go` CREATE :1012-1018 and CREATE2 :153-160 `dynamicGas` -> the new functions in EVERY instruction set the chain uses (not behind `IsShanghai`, params/config.go:831 stays false)
- Modify: `transactionsDefinition/transaction.go` - `MinGasUsage` :97 adds `common.InitCodeWordGas * ceil(len(OptData)/32)` for a deployment; `verify` :492 refuses a deployment with `len(OptData) > params.MaxInitCodeSize` (intrinsic: listed in `transactionServices.judgeIntrinsicFailure` intrinsic.go:52 like an oversized field). Deployment = `Recipient == common.EmptyAddress() && len(OptData) > 0` - the predicate of `blocks.isContractDeployment` (processTransaction.go:143); move it to `transactionsDefinition.IsContractDeployment(tx)` and make the blocks helper call it, so the floor, `Verify` and `EvaluateSC`'s routing to `VM.Create` share one predicate
- Unchanged by design: `blocks/evaluate.go` `deployGasBudget` :694 (word gas is in the floor only, Q14)
- Existing tests that change: ~4 - deployment floors asserted in `transactionsDefinition/implicit_view_reserve_test.go`, `blocks/aud5_2d1_implicit_view_test.go`, `blocks/stage_b_tx_test.go`, `blocks/audit_2026_10_07_test.go` (expected floor += `2*ceil(len/32)`); EVM tests deploying more than 49,152 bytes of initcode, if any (grep `MaxCodeSize` in `core/evm` tests).
- Test: `core/evm/aud5_3e8_eip3860_test.go`, `transactionsDefinition/aud5_3e8_initcode_test.go`, `blocks/aud5_3e8_initcode_parity_test.go`

**Interfaces:**
- Produces: `params.MaxInitCodeSize`, `params.InitCodeWordGas`; `evm.ErrMaxInitCodeSizeExceeded`; `func IsContractDeployment(tx Transaction) bool`; `common.InitCodeWordGas int64 = 2` only if `transactionsDefinition` cannot import `params` (check the import graph; prefer `params`).

- [ ] **Step 1: Write the failing tests**
- `TestEIP3860WiredWithoutShanghai` (core/evm): with the chain's `params.Rules` (`IsShanghai` false), CREATE and CREATE2 of 49,153 bytes of initcode halt with `ErrMaxInitCodeSizeExceeded` consuming all gas; 49,152 bytes runs; the jump table's CREATE/CREATE2 `dynamicGas` are the new functions.
- `TestInitCodeWordGas`: CREATE gas at 1, 32, 33 bytes differs from today's by 2, 2, 4; CREATE2 additionally by the Keccak word gas.
- `TestDeploymentAtInitcodeLimitAndFloor` (Review Focus 5, parity, blocks): a deployment of exactly 49,152 bytes declaring exactly its new floor is admitted to the pool, kept by the producer filter, accepted by `CheckBlockTransfers` and applied; 49,153 bytes is refused by `Verify` (pool, block check and application alike); declaring floor-1 is refused everywhere.
- `TestOversizedInitcodeIsIntrinsic`: a gossiped 49,153-byte deployment -> `intrinsicVerifyFailure` true.
- `TestDeployGasBudgetUnchanged`: `deployGasBudget` equals declared - reserve as before.
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./core/evm ./transactionsDefinition ./blocks ./services/transactionServices -run 'EIP3860|InitCodeWordGas|InitcodeLimit|OversizedInitcode|DeployGasBudgetUnchanged' -count=1` - FAIL.
- [ ] **Step 3: Implement**; update the floor expectations.
- [ ] **Step 4: Run** PASS; build, vet, package tests.
- [ ] **Step 5: Full suite and commit** - `AUD5-3E-8 EIP-3860 ported and wired unconditionally: initcode at most 49,152 bytes, 2 gas per word in CREATE/CREATE2 and in a deployment's floor`.

---

### Task 9: worst-case block benchmark (design section 10, not consensus)  [S]

**Files:**
- Create: `blocks/aud5_3e_gas_bench_test.go` (`TestWorstCaseBlockSeconds`)
- Existing tests that change: 0

**Interfaces:**
- Consumes: Task 8's initcode limit; the RocksDB-backed EVM store (`blocks.InitStateDB` on a temp dir; `QWID_BENCH_DB_DIR` overrides); `blocks.EvaluateSmartContracts` / the block execution path the `RootCost` heavy test uses (`blocks/*root_cost*_test.go` - reuse its store population helper for 10^6 slots).
- Produces: nothing exported.

- [ ] **Step 1: Write the test** - skipped unless `QWID_HEAVY_TESTS=1` and not under `-short` (`t.Skip` with the reason). Populates 10^6 slots, then per class fills `common.MaxGasUsagePerBlock` with transactions through the block path: MODEXP (three EIP-2565 shapes), ECRECOVER, BN256 pairing, BLAKE2F max rounds per gas, SHA256 and RIPEMD160 over large input, KECCAK256 over 1 MiB memory, cold SLOAD of distinct slots, SSTORE of new slots with root and persist, CREATE with 49,152-byte initcode, cold EXTCODESIZE/EXTCODECOPY, LOG with maximum data, CALL to cold addresses. Prints CPU model (`/proc/cpuinfo`), cores, `GOMAXPROCS`, per class gas used, seconds, Mgas/s and seconds per 150M-gas block, and the note that the OS page cache is warm. Fails only when a class uses less than 99 % of its target gas.
- [ ] **Step 2: Run** `unset GOROOT; QWID_HEAVY_TESTS=1 /usr/local/go/bin/go test ./blocks -run WorstCaseBlockSeconds -count=1 -v -timeout 60m`; record the printed table in the commit message body (it feeds the documentation task). Without the variable: SKIP.
- [ ] **Step 3: Full suite and commit** - `AUD5-3E-9 worst-case block benchmark per gas class (heavy, QWID_HEAVY_TESTS=1)`.

---

### Task 10: liboqs version pin and known-answer check at start-up (design section 6, CRYPTOIMPL-04/-05; node-local)  [M]

**Files:**
- Create: `crypto/oqs/pin.go` (`PinnedRelease`, `CheckLiboqsVersion`), `crypto/oqs/kat.go` (`CheckKnownAnswers`, `HasKnownAnswer`, embedded `testdata/kat.json` via `//go:embed`), `crypto/oqs/kat_gen_test.go` (`TestGenerateKAT`, only under `-update-oqs-kat`, as `core/stateDB/smt_vectors_gen_test.go` does), `crypto/oqs/testdata/kat.json` (generated, committed)
- Modify: start-up of every binary that verifies chain signatures: `cmd/mining/main.go` (before the wallet loads: version, then the known answers of the tip's two schemes - the defaults without a chain), `cmd/genesisTool/main.go`, `cmd/gui`, `cmd/webui/main.go`, `cmd/website/main.go`, `cmd/recoverKey`, `cmd/saleBot` (after `clientrpc.EnsureChainTag`: the schemes its node's `ENCR` names, Q16; unreachable node -> the defaults, re-checked when the node answers)
- Modify: `blocks/processEncryption.go` `ProcessBlockEncryption` :36 (a block that installs a scheme: `oqs.CheckKnownAnswers(name)`; a failure is FATAL for the process with the design's text - node-local, never a block verdict); `services/blockCreation.go` `ownSchemeVotes` :370 (a scheme with no vector is not proposed; one `WARNING:` a minute)
- Existing tests that change: 0 expected (the check is called from `main` and from `ProcessBlockEncryption`; vote tests use schemes that have vectors - every fixed-length scheme except the OV variants)
- Test: `crypto/oqs/aud5_3e10_pin_test.go`, `blocks/aud5_3e10_install_kat_test.go`

**Interfaces:**
- Consumes: `oqs.OQSVersion()` (oqs.go:37); Task 5's `FixedLengthSignatureSchemes`.
- Produces:
  - `const PinnedRelease = "0.13.0"`; `func CheckLiboqsVersion(v string) (warning string, err error)` - parses `MAJOR.MINOR.PATCH[-suffix]`; below the pin -> error "liboqs X is older than the pinned 0.13.0"; the pin with a suffix or newer -> a warning naming both; exactly the pin -> "", nil.
  - `func CheckKnownAnswers(schemes ...string) error` - per scheme: the vector verifies and the vector with one bit flipped in the signature does not; failure text "this liboqs does not implement <scheme> as the pinned release does - install liboqs 0.13.0"; a scheme without a vector -> nil plus a logged `WARNING:`.
  - `func HasKnownAnswer(scheme string) bool`.
  - kat.json: `{"liboqs": "<version>", "vectors": [{"scheme", "pub_hex", "msg_hex", "sig_hex"}]}`, one per fixed-length scheme with public key <= 64 KiB (OV excluded), sorted by scheme. Regeneration: `unset GOROOT; /usr/local/go/bin/go test ./crypto/oqs -run TestGenerateKAT -update-oqs-kat` on a host with liboqs exactly 0.13.0 (CI's pin) - see Open point 3.

- [ ] **Step 1: Write the failing tests**
- `TestVersionGate`: "0.12.9" -> error; "0.13.0" -> no warning; "0.13.0-dev" and "0.14.0" -> warning, no error; "garbage" -> error.
- `TestKATVectorsVerify`: every vector in kat.json verifies; every fixed-length scheme except OV has a vector; `kat.json`'s schemes are a subset of the list.
- `TestFlippedKATSignatureFails`: each vector with one bit flipped in its signature fails, and `CheckKnownAnswers` on a tampered table reports the scheme.
- `TestKATDetectsWrongAlgorithm`: a vector whose signature is from another scheme of the same sizes (simulated: swap the vector's message) -> `CheckKnownAnswers` error naming the scheme.
- `TestInstallingSchemeRunsKAT` (blocks): `ProcessBlockEncryption` of a block installing `ML-DSA-44` calls the check (test counter `oqs.KnownAnswerChecksForTest()`).
- `TestNoVoteForSchemeWithoutVector` (services): `ownSchemeVotes` drops an OV scheme.
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./crypto/oqs ./blocks ./services -run 'VersionGate|KATVectors|FlippedKAT|KATDetects|InstallingSchemeRunsKAT|NoVoteForSchemeWithoutVector' -count=1` - FAIL.
- [ ] **Step 3: Implement**; generate kat.json with `-update-oqs-kat`; record the liboqs version string of the generating host in the commit body.
- [ ] **Step 4: Run** PASS; build, vet, package tests; start `cmd/mining` with a scratch HOME up to the KAT log line and stop it.
- [ ] **Step 5: Full suite and commit** - `AUD5-3E-10 liboqs pinned at 0.13.0 and known answers of the schemes in force checked at start and on every scheme install`.

---

### Task 14: MODEXP repricing and a failing ECRECOVER (design sections 13, 14; runs BEFORE Task 11)  [M]

Added after the benchmark (Task 9) by the owner's decisions of 2026-12-07. Runs before Task 11 so the new constants are in the protocol-constants list.

**Files:**
- Modify: `core/evm/contracts.go` - `bigModExp.RequiredGas` (the rule of design section 13, replacing the `eip2565` branch for every instruction set: find every `&bigModExp{...}` in the precompile maps and make them one configuration); `ecrecover.Run` returns `ErrEcrecoverUnavailable`
- Modify: `core/evm/errors.go` (`ErrEcrecoverUnavailable = errors.New("ecrecover is not available on this chain")`); `params/protocol_params.go` (`ModExpMinGas uint64 = 500`, `ModExpSmallComplexity uint64 = 16`, `ModExpLongExponentMultiplier uint64 = 16`)
- Modify: `blocks/evaluate.go` `isEVMExecutionError` only if a precompile failure at top level is not already an execution failure (fee paid, never a block error) - check first
- Modify: `blocks/aud5_3e_gas_bench_test.go` - remove the ECRECOVER class; add MODEXP 16/1024/16 and 32/1024/32 (odd and even modulus); the closing line FLOORS the 2 s / 5 s block gas to whole millions; a final assertion (only under `QWID_HEAVY_TESTS`) that no MODEXP class is slower per 150M-gas block than the slowest non-MODEXP class
- Test: `core/evm/aud5_3e14_modexp_test.go`, `core/evm/aud5_3e14_ecrecover_test.go`, `blocks/aud5_3e14_precompile_block_test.go`
- Existing tests that change: grep `bigModExp`, `modexp`, `ecrecover`, `EcrecoverGas` in `*_test.go` (go-ethereum's precompile vector tests under core/evm, if present, pin EIP-2565 gas: their expected gas changes to the new rule, their expected OUTPUT must not change)

**Interfaces:**
- Consumes: Task 8's interpreter behaviour for dynamic errors; Task 9's benchmark harness.
- Produces: nothing exported beyond the constants and the error.

- [ ] **Step 1: Write the failing tests** - `TestModExpGasRule`: table with the exact expected gas beside its formula: 8/1024/8 all-ones = 258,032; 1/32/1 with exponent 0xff..ff = max(500, 16*255) = 4,080; 1/1/1 = 500 (floor); 32/32/32 all-ones = 16*255 = 4,080; 33/32/33 = 2*5^2*255 = 12,750; expLen 33 with all-ones head = mc*(16*1+255); zero lengths = 500; lengths giving a product beyond uint64 = MaxUint64. `TestModExpOutputUnchanged`: outputs of 20 seeded inputs equal `new(big.Int).Exp`. `TestEcrecoverCallFails` (core/evm): STATICCALL to address 1 with a valid Ethereum (hash, v, r, s) returns 0 on the stack, return data empty, the forwarded gas consumed. `TestEcrecoverInBlock` (blocks): a contract call that reaches ecrecover through an inner call and checks the flag succeeds as a transaction (the block applies); a top-level transaction to address 1 is included with its fee paid and no effect, identical in check and application.
- [ ] **Step 2: Run** - FAIL (old gas; ecrecover succeeds).
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** PASS; then the benchmark for real (`QWID_HEAVY_TESTS=1`, scratch HOME, nothing else running) - its acceptance assertion must pass; the full table goes into the commit body and the report. If a MODEXP shape is still slower than the slowest non-MODEXP class: STOP, report NEEDS_CONTEXT with the table - do not change the constants.
- [ ] **Step 5: Full suite and commit** - `AUD5-3E-14 MODEXP repriced (floor 500, complexity 16 / 2*words^2, long-exponent multiplier 16, no divisor); ecrecover fails instead of returning nothing`.

---

### Task 11: compiled block and pool sizes; protocol constants in the genesis digest (design section 11, DOCS-03, DOCS-01)  [L]

Why last of the rules: the list must carry every constant Tasks 1-10 added (`DifficultyWindow`, `DifficultyGain`, `DifficultyMaxStep`, `MinDifficulty`, `MaxDifficulty`, `AttestationBonusResolution`, `SchemeChangeSpacingBlocks`, the two handshake bounds, `MaxInitCodeSize`, `InitCodeWordGas`, `FixedLengthSignatureSchemes`), and the pinned ChainTag vectors change once - here - together with the removal of the four dead `Genesis` fields.

**Files:**
- Create: `common/protocolConstants.go` (`ProtocolVersion`, `EVMRules`, `ProtocolConstants`, `ProtocolConstantsDigest`); `common/aud5_3e11_protocol_coverage_test.go`
- Modify: `common/const.go` - `MaxTransactionsPerBlock int16 = 5000` :42 and `MaxTransactionInPool = 50000` :43 become `const`; `MaxGasUsagePerBlock int64 = 150000000` :40 (its own value)
- Modify: `genesis/genesis.go` - delete `DifficultyMultiplier`, `DifficultyChange`, `MaxTransactionsPerBlock`, `MaxTransactionInPool` from `Genesis` :52-93 and their assignments in `applyGenesisParams` :1058-1067; `Load` :1088 refuses a config carrying any of the four keys (decode into `map[string]json.RawMessage` first; error names the key and points to docs/genesis-procedure.md); `GenesisConfigDigest` :104 = `H(LB("QWID-genesis-v2") || H(json) || common.ProtocolConstantsDigest())`
- Modify: `genesis/chainTag.go` `startChainTag` :108 / `chainTagAtStart` :84 (mismatch message adds "the binary's protocol constants or the genesis.json differ (protocol digest <x>)"); `cmd/genesisTool/main.go` `tag` :75 prints the protocol digest too
- Modify: `genesis/chainTag_test.go` (`pinnedGenesis` loses the four fields; `pinnedDigestHex`/`pinnedChainTagHex` :57-58 regenerated), `genesis/chainTag_vectors_test.go` (adds `-update-chain-tag-vectors`: rewrites the vectors section of `docs/chain-tag-vectors.md` and prints the new pinned values; also checks the new `protocol_constants_digest:` vector), `docs/chain-tag-vectors.md` (regenerated by that flag ONLY), `genesis/testdata/genesis-3e.json` (the four keys removed)
- Create: `genesis/aud5_3e11_shipped_test.go` (`TestShippedGenesisIs3E`)
- Existing tests that change: ~6 - `cmd/genesisTool/procedure_test.go` (:67-72 literals deleted), `genesis/chainTag_test.go`, `genesis/chainTag_vectors_test.go`, tests assigning `common.MaxTransactionsPerBlock`/`MaxTransactionInPool` (grep `common.MaxTransactionsPerBlock = \|common.MaxTransactionInPool = `: none today, re-check), and any test relying on `MaxGasUsagePerBlock` being derived (`grep -rn MaxGasUsagePerBlock --include=*_test.go`; values are equal, 150,000,000, so only derivation-shaped assertions change).

**Interfaces:**
- Consumes: every constant above; `common.CalcHashToByte`, `common.BytesToLenAndBytes`; `oqs.FixedLengthSignatureSchemes`, `oqs.NewConfigEnc1/2` (33-byte encodings, lowercase hex); the signing domains (grep `"QWID-` in `common`, `transactionsDefinition`, `wallet`, `blocks`, `tcpip`).
- Produces:
  - `const ProtocolVersion = "3E-1"`; `const EVMRules = "merge+berlin-acl+eip2565+eip3860+eip6780"`.
  - `func ProtocolConstants() []string` - `"<name>=<value>"` lines exactly as design section 11 lists them (integers decimal, lists comma-joined sorted, scheme configs lowercase hex), sorted bytewise; `func ProtocolConstantsDigest() [32]byte` = `H(LB("QWID-protocol-v1") || u32BE(n) || LB(line_1) || ... || LB(line_n))`. `common` must not import `oqs`/`params` if that creates a cycle: then the list is assembled in `genesis` (`genesis.ProtocolConstants()`), and the coverage test lives there - decide by `go list -deps`, state it in the commit.
  - Coverage test `TestProtocolConstantsCoverCompiledConsensusValues`: parses (go/parser) the exported package-level consts AND vars of `common`, `params`, `blocks`, `account`, `core/evm`, `transactionsDefinition`, `pubkeys`, `oracles`; fails on any name neither in the list nor on the in-test exclusion map `name -> reason` (genesis-set, node-local, policy, derived).

- [ ] **Step 1: Write the failing tests**
- `TestProtocolConstantsCoverCompiledConsensusValues` (above).
- `TestProtocolConstantsCanonical`: lines sorted, unique names, ASCII, the digest of a hand-built two-line list equals the formula computed in the test.
- `TestGenesisDigestChangesWithAConstant`: `GenesisConfigDigest` of the fixture with a stubbed constants list differing in one value differs (test seam `setProtocolConstantsForTest`).
- `TestGenesisHasNoTxCountOrPoolSize`: `Load` refuses each of the four removed keys with an error naming it; the fixture loads; `common.MaxTransactionsPerBlock == 5000`, `MaxTransactionInPool == 50000`, `MaxGasUsagePerBlock == 150000000` after `applyGenesisParams`.
- `TestStartChainTagNamesProtocolDigest`: a stored block 0 of another digest -> the error text contains "protocol constants" and the digest hex.
- `TestShippedGenesisIs3E`: if `genesis/config/genesis.json` contains `"difficulty_multiplier"` -> `t.Skip("shipped genesis.json is the pre-3E testnet config; becomes live when the owner regenerates and signs it (docs/genesis-procedure.md)")`; else it loads, `applyGenesisParams` passes, its ChainTag computes, and `verifyAsNode` accepts its signatures.
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./common ./genesis ./cmd/genesisTool -run 'ProtocolConstants|DigestChangesWithAConstant|NoTxCountOrPoolSize|NamesProtocolDigest|ShippedGenesisIs3E|ChainTag' -count=1` - FAIL.
- [ ] **Step 3: Implement**. Then regenerate the pinned values - never by hand: `unset GOROOT; /usr/local/go/bin/go test ./genesis -run TestChainTagVectorsDocumentMatchesCode -update-chain-tag-vectors` rewrites `docs/chain-tag-vectors.md` and prints `pinnedDigestHex`/`pinnedChainTagHex`; paste the printed pair into `genesis/chainTag_test.go` and quote the command in the commit body.
- [ ] **Step 4: Run** PASS; build (`go build ./...` and `./cmd/...`), vet, package tests; `go run ./cmd/genesisTool tag -genesis genesis/testdata/genesis-3e.json` (scratch HOME) prints tag and protocol digest.
- [ ] **Step 5: Full suite and commit** - `AUD5-3E-11 block, pool and block-gas sizes compiled; the binary's protocol constants enter GenesisConfigDigest (v2); four dead genesis fields refused; chain-tag vectors regenerated`.

---

### Task 12: documentation (design "Documentation", section 3 and section 12 rows)  [S]

**Files:**
- Modify: `CLAUDE.md` - matured-stake floor (staking paragraph); attestation rules (replace the "Attestation slots" paragraph: counting set = `ProofCounts`, bonus q from matured attester stake over `E_all`, pay pro rata over `E_att`, settlement before the mutation mark, producer selection by stake, evidence bonus only on the parent's snapshot, `attestation_bonus_denominator` gone); difficulty controller and floor (replace "`CheckLottery` alone trusts the declared difficulty" context with the controller, anchors on every path, deferred difficulty in fork evidence, block 1 forward-time); canonical signatures and the fixed-length list ("Dual Signature System"); spare-replacement spacing and `PC` (Database Prefix System gains `PC`); vote guards (the stage 2B known limit (5) and stage 3B limit (11) become rules - rewrite both as closed); EIP-3860 (Gas paragraph); protocol digest and compiled sizes ("ChainTag" section: `GenesisConfigDigest` v2, what an operator sees); start-up liboqs check; the per-block staking view; a "Known limits of stage 3E" paragraph (design "Known limits", incl. FORKCHOICE-02/-03 and the recon-8 residual of section 7) and "Rollout (stage 3E)" (new genesis, the shipped config regenerated, every node upgrades together, owner step below); Network Constants list gains the difficulty bounds and the initcode limit
- Modify: `docs/genesis-procedure.md` - removed keys (`difficulty_multiplier`, `difficulty_change`, `max_transactions_per_block`, `max_transaction_in_pool`, `attestation_bonus_denominator`; a config carrying one is refused), changed fields (`difficulty` in [500, 12800], start value 820 for the testnet; `block_time_interval` an integer >= 1), the recommended attestation values (`attestation_slots` 254, `attestation_producer_per_mille` 900, `min_staking_for_attester` 100,000,000,000 = 1,000 QWD) and why (rollout windfall), tags compared with one release build (the protocol digest), and the OWNER STEP: regenerate and sign a new `genesis/config/genesis.json` with these values (steps 1-4 of the procedure), after which `TestShippedGenesisIs3E` runs and CI's provisioning step may copy the shipped file again
- Modify: `docs/chain-tag-vectors.md` - PROSE only: "GenesisConfigDigest covers the config AND the binary's protocol constants" (the vectors were regenerated in Task 11; `TestChainTagVectorsDocumentMatchesCode` must still pass)
- Modify: `docs/sale-runbook.md` (a new chain needs a new saleBot store: the pinned ChainTag changes), `README.md` (install liboqs 0.13.0 exactly; the start-up check), `docs/superpowers/specs/2026-12-05-audit-1205-verification.md` (rows DELTA-02, -04, -06, DEVNET-02, -05, CRYPTOIMPL-02, -04, -05, KEYS-08, KEYS-10, EVM-09, DOCS-01, -03, FORKCHOICE-04, EVM-10, LEDGER-22: status FIXED with commit and guard tests, or OUT with the design's reason); the benchmark table from Task 9's commit body goes into CLAUDE.md's EVM known limits
- Existing tests that change: 0 (`TestChainTagVectorsDocumentMatchesCode` reads the doc; keep its vector lines byte-identical)

- [ ] **Step 1:** Write the changes; every number quoted is checked against the code (`grep` each constant).
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./genesis -run ChainTagVectors -count=1` PASS.
- [ ] **Step 3: Full suite and commit** - `AUD5-3E-12 docs: stage 3E rules, known limits, rollout and the owner's genesis step`.

---

### Task 13: end-to-end run of real binaries on a throwaway genesis (merge gate; no code)  [M]

Unit tests missed whole-path defects in stage 3B's final review; this task's evidence decides the merge. Nothing is committed but the evidence file; if a defect shows, stop, report it, and fix it in a new numbered task (`AUD5-3E-14 ...`) before re-running.

**Feasibility (checked on the build host):** listeners bind 0.0.0.0 on fixed ports (`tcpip/listenerTcpService.go:204`), so two nodes cannot share one network namespace. Unprivileged user namespaces work (`unshare -rnm`, `kernel.apparmor_restrict_unprivileged_userns = 0`), and inside one, `mount -t tmpfs none /run; ip netns add a; ip netns add b; ip link add va netns a type veth peer name vb netns b` gives two namespaces linked by a veth pair (verified: ping 10.77.0.1 -> 10.77.0.2). Three namespaces on a bridge (`ip link add br0 type bridge` in a fourth namespace, one veth per node) carry three nodes; `ip link set <veth> down` partitions. Docker (`/usr/bin/docker`) and the owner's 3-node harness (`~/qwid-audit-harness/run.sh`, outside the repo) are the fallback if namespaces fail.

**Files:**
- Create: `audit/AUD5_3E_E2E_EVIDENCE.md` in the worktree (log excerpts, heights, balances, the commands); scripts live in the scratchpad, never in the repo
- Never touched: `~/.qwid`, `genesis/config/genesis.json`

- [ ] **Step 1: Build** `go build -o $S/bin/ ./cmd/mining ./cmd/generateNewWallet ./cmd/genesisTool ./cmd/explorer` (`S` = a scratch directory).
- [ ] **Step 2: Throwaway genesis.** Three scratch HOMEs `$S/h1..h3`, each `.qwid/.env` with `DELEGATED_ACCOUNT=<1|2|3>`, `REWARD_PERCENTAGE=200`, `NODE_IP=10.77.0.<i>`, `NODE_IP_SELF_NONCE=127.0.0.1`, `HEIGHT_OF_NETWORK=0`, `ALLOW_PRIVATE_PEERS=true`. In each, `generateNewWallet -genesis` (passwords through `script -qc` since `ReadPassword` needs a tty) and `genesisTool keys`. Start from `genesis/testdata/genesis-3e.json`; set operator = h1's keys; staking: delegated 1 (h1) and 3 (h3) at `MinStakingForNode`, delegated 2 (h2) at 2,000 QWD (an attester: above `min_staking_for_attester` = 1,000 QWD, below the node minimum); `date` = now; `genesisTool sign -genesis` with h1's wallet; copy the signed file to each HOME's `.qwid/genesis/config/genesis.json`. Record `genesisTool tag` (tag and protocol digest).
- [ ] **Step 3: Validator + attester (two namespaces).** Node 1 (validator) and node 2 (attester) in namespaces a/b. Gates: node 1 reaches height >= 20; node 2's log shows its attestations sent; node 1's log shows blocks with |C| >= 1 and q > 0 (the Task 3 log line); delegated account 2's rewards (RPC `ACCS`/explorer `/api/account`) grow by `pay` per attested block and equal `S * m_2 / E_att` for the blocks checked by hand (two blocks, arithmetic in the evidence file); `cmd/checkSupply` on node 1's stopped database prints the invariant held for every height; `cmd/checkEVMState` exits 0. Difficulty: the declared difficulties of heights 1..20 follow the controller (`/api/block`), starting at 820.
- [ ] **Step 4: Two validators (three namespaces on a bridge).** Start node 3 (validator 3). Gates: both validators produce (blocks of producer 1 and 3 in the explorer), heights agree within 2, mean interval over the last 100 blocks within 9-11 s. Partition node 3 from nodes 1 and 2 (`ip link set` its veth down); each side has a validator and produces: let each side build >= 3 blocks (a 3-block fork, the design's gate), heal, and require the node on the losing branch to adopt the other (`fork rewind` log line, same tip hash on all nodes within 2 minutes, `FK` kept-suffix log). Run 1,000 blocks in total if time allows (~3 h); otherwise >= 200 and say so.
- [ ] **Step 5: Restart.** Stop node 1, restart it from its database: it continues from its tip (start-up log), resyncs and produces again.
- [ ] **Step 6: Evidence and commit** - `audit/AUD5_3E_E2E_EVIDENCE.md` with the commands, log lines (grep output, not paraphrase), heights, balances, intervals, the tag; commit `AUD5-3E-13 end-to-end evidence: validator, attester paid by stake, two validators, fork adopted after a partition, restart`.

---

## Open points for the controller

1. **Dead genesis fields leave in Task 11, not with their rules.** Task 3 removes `attestation_bonus_denominator` (omitempty: no vector change); Task 4 stops READING `difficulty_multiplier`/`difficulty_change` but deletes the struct fields only in Task 11, together with `max_transactions_per_block`/`max_transaction_in_pool`, so the pinned ChainTag vectors and `docs/chain-tag-vectors.md` are regenerated ONCE. Alternative: delete them in Task 4 and regenerate twice.
2. **Producer's first guess of q.** `ProducerMayTry` uses q = 1000 when any attestation is stored (an upper bound, cheap); the candidate then computes the exact settlement and may lose the second - a wasted attempt, never an invalid block. Alternative: the exact settlement per second (one view + `ProofCounts` per attestation per try).
3. **KAT generation host.** This host runs liboqs `0.13.0-dev`; Task 10's `kat.json` must be generated (or re-verified) in CI against the 0.13.0 release - if the two differ for any scheme, the CI-generated file wins and the difference is itself a finding.
4. **View memo scope.** Only the nonce service memoises (keyed by height and generation); block application builds one view per block, and the global wrappers build a fresh view per call (tests write `account.StakingAccounts` directly without bumping). Alternative: a global generation-keyed memo, which needs every direct write in ~40 test files to bump the generation.
5. **Deferral scope.** Only the lowest `DifficultyWindow` headers of a deeper-fork run may be `linkedDeferred`; `verifiedAheadTop` never defers (our own chain has all anchors). Matches section 4; the alternative (defer any header whose anchor is missing) widens what an unauthenticated run can carry.
6. **Where the protocol list lives.** `common` if it can import `oqs`/`params` without a cycle, else `genesis` (Task 11 decides by `go list -deps`); the digest formula is the same either way.
7. **End-to-end harness.** The design names "the Docker 3-node harness"; Task 13 uses three network namespaces on a bridge inside `unshare -rnm` (verified feasible here, no root, scratch HOMEs, nothing outside the worktree) and keeps the owner's Docker harness as the fallback. "A lone validator with an attester" needs two NODES (the attester signs through its own node), hence two namespaces from the start.
8. **Test replacement schemes.** Vote tests that install `Falcon-512`/`Falcon-1024` (variable length) or a retired key length move to `Falcon-padded-1024`/`ML-DSA-44`/a distinct family (Tasks 5, 6); about 12 + 6 files.
9. **An attester emptied in the block itself** is paid from the parent's weight; `distributeReward` then finds no stake in its account and the share goes to the producer as `left` (Task 3, `TestWeightsReadBeforeTransactions`). The design says weights are as of the parent; where the unpaid amount goes follows `distributeReward`'s existing rule - confirm.
