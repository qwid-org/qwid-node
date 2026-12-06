# Stage 2C reconnaissance: operators and governance

Read-only recon at head 4c77aa1 (feature/audit-1205-stage2; stage 1 d1e40fc and the
scan f355bec are ancestors). File:line are at this head. Facts, not a design. Module
path in this worktree: `github.com/qwid-org/qwid-node`.

Constants used below (common/const.go): `MinNumberOfBlocksInStake` = 36 (:28, a
compiled constant, not from genesis), `RandaoCommitExpiry` = 8640 (:86),
`MaxTransactionDelay` = 60480 (:70), `StakingDetailsRetentionBlocks` = 8640 (:354),
`MaxForkRewindDepth` = `MaxStartupRewind` = 128 (:326), `MinStakingForNode` 1e14
(genesis.go:851 sets it), `MinStakingForAttester` 1e9 (:67).

---

## 1. GOV-02 and GOV-03: operator change and RANDAO commitment

### 1.1 Findings as verified

- GOV-02 (High, OPEN): the operator of a delegated account is the operational staker
  with the largest stake, with no delay and no consent. A stake one base unit above
  the operator's own stake, flagged operational, takes the account's vote weight,
  price weight, lottery ticket and reward share (0..50 %) from the next block. Only
  guard: RPC `checkOperatorIntent`, local to the staker's own node.
- GOV-03 (High, OPEN): `NonceMessage` contains the operator address
  (blocks/lottery.go:45-53). The producer of block h can put into h a stake of a
  prepared identity (or a third-party lock into an identity already flagged
  operational) and so choose, knowing the mix, which operator (ticket) block h+1 uses:
  K identities = K tickets per second. The verification says all three CSV parts are
  needed: (1) operator out of the ticket, (2) delayed operator change, (3) RANDAO
  commitment on the delegated account - a fresh operator holds no commitment, so a
  switch also chooses "reveal or none" and regrinds the mix one block later.
- Owner's decision: an operator change takes effect D blocks after it is recorded in
  state, D > delegators' exit time; the RANDAO commitment moves to the delegated account.

### 1.2 How the operator is determined today

No operator is stored. It is recomputed on every read from the staking state:

- `selectOperatorOf(s, n)` account/accountsStakingStates.go:352-372: among entries
  with `OperationalAccount`, the largest `StakedBalance`, then the earlier
  `OperationalSince`, then the smaller address.
- `eligibleOperatorOf(s, totals, n)` :320-346: account total >= `MinStakingForNode`,
  an operator exists, rank <= 128 (`MaxActiveStakingNodes`, :252) by total, ties by
  `StakeChangedAt` then id.
- DUPLICATE selection code: `GetStakedInDelegatedAccount(n)` account/stakeAccount.go:635-672
  re-implements the same rule inline (:661-667) and returns the operator as its third
  value. Any change must be made in both (or the duplicate removed).
- State fields (account/stakeAccount.go:12-32, `StakingAccount`): `OperationalAccount`
  (bool), `OperationalSince` (block timestamp of the first operator signal),
  `StakedBalance`, `LastStakeHeight`, `LockedAmount/ReleasePerBlock/LockedInitBlock`
  (slices), `StakingDetails`, `RandCommit`, `RandCommitHeight`. Per delegated
  account (`StakingAccountsType`, accountsStakingStates.go:12-17):
  `AllStakingAccounts`, `StakeChangedAt`.
- How the flag is set: `stake()` stakeAccount.go:127-187: `OperationalAccount` set
  only when `lockedAmount == 0 && !acc.OperationalAccount` (:155-160), from
  `operational := len(tx.TxData.OptData) > 0` (blocks/processTransaction.go:828).
  Cleared only when `StakedBalance` reaches 0 on unstake (:362-365). The block check
  requires both keys registered as of the parent for an operational stake
  (processTransaction.go:685, `pubkeys.HasOperatorKeysAsOf`).
- What moves the operator, all immediate (next block):
  - an operational stake larger than the operator's (paced: 36 blocks between the
    staker's own stake/unstake ops, `stakePacingRefusal` :194-199);
  - a partial or full unstake by the operator (paced likewise);
  - a THIRD-PARTY locked stake into an operational staker (`StakeLockedFor`
    :119-121, `thirdParty` skips pacing, :150-154; apply at processTransaction.go:870-871).
    Anyone can raise any operational staker above the operator without its consent
    and without pacing (the FINDINGS reproducer `TestResearchGov03ThirdPartyLockPicksTheOperator`).
- Genesis: genesis/genesis.go:328-364 writes each `StakedBalances` entry with
  `OperationalAccount` from config, `OperationalSince = genesis.Timestamp`, a lock slot
  `[0]/[LockedAmount]/[ReleasedPerBlock]`; operator follows by the same rule.

### 1.3 Every reader of "who operates account n"

Consensus (block validity / state):
| Reader | Where | What |
|---|---|---|
| `IsTop128StakingNode(n, op)` | accountsStakingStates.go:258 | producer eligibility; header `OperatorAccount` must equal the selected operator |
| `VerifyStakeDependent` | blocks/processBlock.go:97-101 | calls the above for the block producer |
| `CheckBlockAndTransactions` / `CheckBlockAndTransferFunds` | processBlock.go:1040, :1200 | `GetStakedInDelegatedAccount` opAcc must equal header `OperatorAccount` (second, duplicated check) |
| `StakingSnapshot.IsTop128StakingNode` | account/stakingSnapshot.go:54 | fork gate `ProducerEligibleIn` (blocks/lottery.go:146-156), `competingBlockValidOn` (services/syncService/fork_verify.go:106-120), `linkedHeader` (:165-181) |
| `AuthorizeOracleProofSigners` | blocks/oracleProofs.go:351-363 | proof signer must be the operator (`IsTop128StakingNode`) |
| `AuthorizedOracleProofs` (producer filter) | oracleProofs.go:382-384 | same rule, producer side |
| `IsAttester(n, op, h)` | accountsStakingStates.go:378-396 | attester = selected operator of a non-eligible account; used by `AuthorizeAttestationSigners` (blocks/attestations.go:157-170) and `AuthorizedAttestations` (:178-215) |
| attestation payee | processBlock.go:1357 | `distributeReward(pay.id, perSlot, pay.signer, 0, ...)` |
| producer reward share | processBlock.go:1369-1373 -> `distributeReward` :1394 | operator takes `RewardPercentage` per mille (0..500, checked :164) of the producer reward of the whole account |
| vote / quorum weights | blocks/encryptionVote.go:375-385 `stakeAndOperatorOfDelegated` (un-pause and spare-replacement key quorums: operator's keys as of the parent, :342-371, :276-312); `stakeOfDelegated` :394 (whole account weight per proof) |
| `checkPauseLeavesRegisteredKey` | processBlock.go:316-346 | header `OperatorAccount`'s keys (producer of a pause/un-pause/replacement) |
| price weight | oracles/oraclesDefinition.go:188 | `GetStakedInDelegatedAccount(id)` stake per proof id |
| RANDAO | blocks/randao.go:130-153, :158-170 | commitment keyed by (n, header `OperatorAccount`) |
| lottery | blocks/lottery.go:45-58 `NonceMessage`/`blockNonce`, `WinningSecond` :104, `BetterAtEqualHeight` :122 | operator address in the ticket |

Node-local:
| Reader | Where |
|---|---|
| `canProduce`/`canEmit`/`nonceSenderRole` | services/nonceService/serviceNonce.go:265-345 (own wallet MainAddress vs `IsTop128StakingNode`/`IsAttester`) |
| received nonces | nonceService/onmessage.go:428 (`GetStakedInDelegatedAccount`), role via `nonceSenderRole` |
| producer | services/blockCreation.go:47, :103 (`ProducerStakeMatured`), :134; `randaoForBlockOf` :295-319 reads `GetRandCommit(n, w.MainAddress)` |
| `services.SigningSlot` | services/signingSlot.go:31-60 - does NOT ask who operates; it picks a slot for the node's own registered key. Unaffected. |
| `warnIfNotOperator` | cmd/mining/main.go:376 (`OperatorOfLocked`) |
| RPC VALS | rpc/server/server.go:1499 (`OperatorOfLocked`), explorer cmd/explorer/handlers/validators_handlers.go:19,47,111 |
| `checkOperatorIntent` | rpc/server/server.go:987, :1005-1023 (text: "the largest operational stake becomes the account's operator") |
| UIs: "Intend to be an Operator" | cmd/webui/handlers/handlers.go, cmd/webui/static/index.html, cmd/website/handlers/staking_handlers.go, cmd/gui/qtwidgets/staking.go; `common.MinOwnStake`-like helper common/const.go:509-515 |
| saleBot | does not stake or read operators (grep of cmd/saleBot): unaffected |

### 1.4 RANDAO commitment today

- Stored per operator entry: `StakingAccount.RandCommit/RandCommitHeight`
  (stakeAccount.go:30-31), marshalled :507/:599, in the state root
  blocks/stateRoot.go:117-118.
- `GetRandCommit(n, addr)` / `SetRandCommit(n, addr, ...)` stakeAccount.go:607-630.
  `SetRandCommit` errors if the operator has no entry in n.
- Readers: `verifyRandaoReveal` (randao.go:130-153, from `VerifyStakeDependent`
  processBlock.go:125), `applyRandaoCommit` (randao.go:158-170, processBlock.go:916),
  producer `randaoForBlockOf` (services/blockCreation.go:296). `verifyRandaoStateless`
  (randao.go:102, from `CheckBaseBlock` processBlock.go:207) needs no state; the fork
  gate checks only that.
- `RevealDue(commitHeight, h)` = commitHeight > 0 and h - commitHeight <= 8640 (randao.go:94-97).
- Seeds: `wallet.RandaoSeed(height)` from the operator's wallet secret (2A: per
  ChainTag). A new operator CANNOT open the previous operator's commitment.

Consequence for "commitment on the delegated account": move the two fields to
`StakingAccountsType` (Marshal/Unmarshal accountsStakingStates.go:22-89, state root
staking section stateRoot.go:96-125, `GetRandCommit(n)`/`SetRandCommit(n, ...)`,
the 3 readers above). A handover rule is unavoidable: at the height the new operator
takes effect the old commitment is unopenable by it, so the rule must say "commitment
of n is cleared (no reveal due) at the effective height" (or the old operator must
still be able to reveal - impossible without its secret). With a delayed change the
clear happens at a height fixed D blocks in advance, so it is no longer the
producer's choice.

### 1.5 Delegators' exit time in blocks

- Unstake (`Amount < 0` to delegated account 1..255) is applied at once: coins go back
  to the balance in the same block (processTransaction.go:891-899, `AddBalance(-fee-amount)`
  with negative amount). No unbonding period.
- Constraint: `StakeChangeRefusal` (stakeAccount.go:247-262) -> `stakePacingRefusal`:
  `height >= LastStakeHeight + 36`; `unstakeRefusal` :203-226: staked minus still-locked
  must cover the amount.
- Staking transactions are never held, also from escrow and multisig accounts:
  `HeldPoolOf` transactionsDefinition/holdFee.go:55-61 returns `HeldNone` when the
  target is a delegated account.
- So an unlocked delegator's exit = at most 36 blocks (~6 min) after its own last
  stake op + inclusion latency. Reward withdrawals (256..511) have no pacing.
- Locked stake: `LockedAmount - (h - LockedInitBlock)*ReleasePerBlock`; `ReleasePerBlock`
  may be 0 (checks only >= 0, processTransaction.go:714-721), i.e. locked forever.
  Genesis entries carry config locks. Locked delegators cannot exit at all until release.
- `MinNumberOfBlocksInStake` also is the producer maturity window (`ProducerStakeMatured`
  lottery.go:137) and the attester maturity (accountsStakingStates.go:395).

### 1.6 What the owner's fix would change

State (consensus, state root, snapshots):
- `StakingAccountsType` gains: current operator (address), pending operator, pending
  since height (or effective height), RandCommit, RandCommitHeight. Marshal/Unmarshal
  (append after `StakeChangedAt`, :35/:86), state root staking section (stateRoot.go:96-125),
  genesis initial values (genesis.go:362-363: operator effective from 0).
- Snapshots: staking snapshot per sync batch/per block already carries
  `StakingAccountsType`, so rewind (`LoadStakingAccounts`) and the fork gate's
  `ReadStakingSnapshotNear` get the new fields for free once marshalled.
- A recompute hook after every staking change in block application (stake, unstake,
  third-party lock, reward? no) - or once at the end of the block - that compares
  `selectOperatorOf` with the stored current/pending and records/cancels a pending
  change. Must run identically in apply on every path (live, sync batch, kept-suffix
  re-application); check needs nothing new except the producer comparison.
- A "promotion" step at the start of block application (or in the reader) that makes
  pending current when h >= recorded + D, clearing the RANDAO commitment.
  Simplest: readers compute "effective operator at height h" from (current, pending,
  since) without mutating, so the parent state answers for block h; then
  `IsTop128StakingNode`, `eligibleOperatorOf`, `IsAttester`, `OperatorOfLocked`,
  `GetStakedInDelegatedAccount`'s third value and the snapshot variant all need a
  height (today they take none).
- Lottery: drop `operator` from `NonceMessage` (lottery.go:45-53; callers `blockNonce`
  :55, `WinningSecond` :112, producer services/blockCreation.go:56). Changes every ticket.
- RANDAO: as 1.4.
- `checkOperatorIntent` (server.go:1005-1023): the text and possibly the rule change
  (the takeover now happens after D and is visible in state); the guard can stay as a
  local warning.
- VALS / explorer / UIs: show pending operator and effective height; UIs' operator
  checkbox texts.

What could break:
- Check/apply parity: the operator comparison is in `VerifyStakeDependent` and twice
  more (processBlock.go:1040, :1200); all must read the same effective operator.
- Producers: `canProduce` etc. must use the effective operator for the NEXT height, or
  a node produces blocks nobody accepts during the pending window.
- Oracle proofs and attestations already stored in the nonce store across the effective
  height: `AuthorizedOracleProofs` re-filters at production, so OK if it uses the
  effective operator for the candidate height.
- Key quorums and `checkPauseLeavesRegisteredKey` read the operator's keys: during a
  pending window the old operator stays the one counted.
- Attesters (`IsAttester`): same delay applies, or attesters stay instant - owner choice.
- Fork gate: `ProducerEligibleIn` on a snapshot up to 36 blocks older than the parent
  (fork_verify.go:112, :139). With D > 36 the effective operator at the parent height is
  derivable from the older snapshot only if the reader takes the target height (pending
  recorded before the snapshot, effective later). A pending change recorded between
  snapshot and parent is invisible - harmless if D > 36 (it cannot be effective yet).
- Rewind across an effective height: state restored from snapshot, fine.
- Genesis: every genesis config must still name operators; nothing else.

### 1.7 Open questions for the owner (GOV-02/03)

1. D: exit time is 36 blocks for unlocked stake; locked stake may never exit
   (ReleasePerBlock 0). Is D = some multiple of 36 (e.g. 360 = 1 h, 8640 = 1 day)?
   Should a pending takeover be refused/void while any delegator is locked?
2. What counts as "a change recorded": any time `selectOperatorOf` differs from the
   current operator? Does the clock restart when the candidate changes during the
   window, or when the candidate's lead disappears and returns?
3. Operator leaves (unstakes to 0 or loses the flag): does the account go without an
   operator (cannot produce, vote, attest) for D blocks, or does the next-largest take
   over at once (an exit is not a capture)?
4. Third-party locks: keep them able to raise a candidate (then delayed), or exclude
   locked third-party stake from operator ranking?
5. Should the delay apply to attester operators too?
6. RANDAO at handover: clear the commitment at the effective height (new operator's
   first block reveals nothing) - acceptable?
7. Keep `OperationalSince` tie-break or replace by "first to be pending"?
8. Reward share: should the new operator's `RewardPercentage` be capped/announced, or
   is D the only protection?

### 1.8 Parked staking items (stage 1)

From AUDIT_2026-12-05_STAGE1_LEDGER.md:24, :30 and STAGE1_FINAL_REVIEW.md:119, :196-197, :215:
1. In-block staking copy keyed by address alone (blocks/processBlock.go:729-745: map
   `stakingAccounts[stakingAcc.Address]`): a sender staking in two delegated accounts in
   one block has the second judged against the first's entry. Fixing it changes block
   validity both ways (ruling: consensus package).
2. `CheckStakingTransaction(tx, sumAmount, sumFee, block)` (processTransaction.go:629-760)
   is called with `sumAmount = copy.StakedBalance` (already parent stake + amount,
   :741-752) and then adds `accStaking.StakedBalance + sumAmount` again (:743, :750):
   the parent staked balance is double counted in the "sum" minima. `sumFee` =
   `StakingRewards + fee` (rewards mixed into a fee sum, :742) compared against the
   STORED `acc.Balance` (:648-655), not the running in-block balance. The running
   balance check later in `CheckBlockTransfers` (:780ff, `AddInt64Checked`) still bounds spending.
3. Pool: `txSpend` = fee + amount (transactionsPool/poolTx.go:101-108); a pooled unstake
   or reward withdrawal (negative amount) lowers `PendingSpend` (:129), so admission
   (services/transactionServices/onmessage.go:647) lets a sender pool spends counting on
   an unstake that may fail pacing. `addPendingLocked` (:112-115) sums unchecked
   (bounded now by |Amount| <= MaxTotalSupply).
4. No apply-level test of a second cancellation (ledger :32).
5. Escrow reload quarantine divergence (FINAL_REVIEW "Declined to judge"): an entry
   missing only on a restarted node; pre-existing.
Fix sizes: (1) and (2) together = key the copy by (address, n), compute the minima from
`copy.StakedBalance` once, and judge the fee against the running balance; consensus
(validity both ways), new genesis makes it free. (3) node-local: count negative amounts
as 0 in `txSpend`.

---

## 2. GOV-04 and other open GOV / FORKCHOICE rows

### 2.1 GOV-04 (High, latent, OPEN)

- `common.SetEncryption` (common/types.go:86-105) copies BOTH current slots into the
  process-global `encryptionConfigInstanceOld` on every call, then sets one slot.
- `PubKeyLength(true)` :188-198 / `PubKeyLength2(true)` :200-210 return the LARGER of
  current and old; `SignatureLength(true)` :240-250 likewise.
- `IsValidPubKeyLength(n, primary)` :218-226: n equals current or that max.
- Consensus callers: `Verify` enclosed key transactionsDefinition/transaction.go:768;
  recovery reveal transactionsDefinition/recovery.go:236; `StorePubKeyInPatriciaTrie`
  blocks/processPubKey.go:104 (apply). Genesis key check genesis/genesis.go:141.
  No consensus caller of `SignatureLength(true)` remains (transaction.go:158 comment).
- Writers of Old on the node: `SetEncryptionFromBlock` (blocks/processEncryption.go:113-132,
  two calls) at start-up (services/helperLoadBlockchain.go:145, :160) and every reset /
  rewind (services/helperReset.go:232); `SetEncryptionFromBytes` (:134-152) from
  `ProcessBlockEncryption` (:29-80) on a slot change. Old is therefore process history.
- Verify already gets the parent's scheme names (`Block.GetSigNames` processEncryption.go:88-111;
  `VerifyAsOf` path). The PS record `pubkeys.SchemeRetiredAsOf(name, asOf)` exists
  (pubkeys/registryHeight.go:269).
- Fix touches: replace `IsValidPubKeyLength(n, primary)` in the three consensus callers
  by a check against the parent's slot config (lengths from the parent header's
  Encryption1/2 via `FromBytesToEncryptionConfig`, or a name->length lookup from the
  sig names `Verify` already has); optional grace via `SchemeRetiredAsOf` as of the
  parent. `StorePubKeyInPatriciaTrie` runs in apply and has no parent at hand today: it
  needs the block height or a parent config parameter. Remove Old from consensus;
  website/webui/Qt/tools call `SetEncryption` too (cmd/*/helper.go) but only locally.
- Breakage risks: pools are flushed on a scheme change (processEncryption.go:41-48), so
  dropping the "superseded" allowance only refuses old-length keys after a replacement;
  an address reveal's OLD key goes through its own scheme-name check, not this one.
  Genesis check (genesis.go:141) runs with the compiled defaults before any block: keep it.
- Owner question: any grace window for registering the superseded scheme's key length
  after a replacement (none / N blocks from the PS record)?

### 2.2 FORKCHOICE rows

| Row | Status at head | Facts | For 2C |
|---|---|---|---|
| FORKCHOICE-01 | FIXED (H2) | gate fork_verify.go:106-120; residuals: (a) eligible producer's state-invalid block still forces a rewind (bounded by 5 min `ForkAdoptionWindow`, 128 cap, 1 h abandoned memory); (b) DELTA-03: `linkedHeader` (:165-181) calls `CheckLottery`, which counts the block's attestations for the bonus without authenticating them, and `competingBlockValidOn` does not run `AuthorizeAttestationSigners` (A4) | (b) is node-local: authenticate attestations, or count 0 attestations, in `linkedHeader` |
| FORKCHOICE-02 | PARTLY FIXED, Info | 128-block reorg cap for online nodes; no finality/checkpoint for fresh sync; no equivocation penalty | nothing unless owner wants checkpoints |
| FORKCHOICE-03 | OPEN (design), Info | one ticket per (operator, account, second), not stake-weighted (lottery.go:45-53); after GOV-03 one per (account, second) | owner: keep linear-in-accounts economics? |
| FORKCHOICE-04 | OPEN, Low | `validateBlockTimestamp` processBlock.go:25-60 checks parent < ts <= now+15 only; `WinningSecond` (lottery.go:104-117) is producer-only (services/blockCreation.go:56). Back-dating to an earlier winning second wins equal-height races (`BetterAtEqualHeight` earlier second first, :122-130). After GOV-03 the ticket per second is fixed, so the gain is only that | Fix = validators refuse a block when `WinningSecond(parent, ..., parent.ts+1, ts-1)` finds an earlier winner (<= MaxBlockTimeInterval hashes). Owner question: honest producers stamp the earliest winning second of the LAST 5 s; a mandatory "earliest since parent" rule makes a late-starting producer's block invalid unless it back-dates - the two rules must be reconciled. Consensus. |

GOV-01 fixed (1ab3c52). No other GOV row exists (GOV-01..04 only).

DELTA rows touching operators (not GOV, for awareness): DELTA-02 (one key operating
many 10-QWD attester accounts), DELTA-04 (`attestationCount` ignores `ProofCounts`),
DELTA-06 (`delegatedTotalsOf` walk per `IsAttester`) - all Medium/Low, OPEN, unassigned.

---

## 3. Sync header authority and D0 growth (stage-1 final review leftover)

Source: AUDIT_2026-12-05_STAGE1_LEDGER.md:102-104 ("authenticBatchHeader needs no
lottery/eligibility so any registered key can fill the expected set, and verified bx
bodies are never swept from D0").

### 3.1 Gates (services/syncService/fork_verify.go)
- `authenticBatchHeader` :292-310: height and `PreviousHash` against the parent,
  recomputed `BlockHash`, `merkleRoot(TransactionsHashes) == RootMerkleTree`, producer
  signature `header.Verify(parent.GetSigNames())` (blocks/baseBlock.go:203-260, key of
  `OperatorAccount` read `*AsOf(height-1)`: above our tip = our current registry). No
  lottery, difficulty, timestamp, eligibility, `OperatorAccount`<->`DelegatedAccount`
  tie, nor `validateBlockTxHashes` (5000 cap, duplicates; only in `CheckBaseBlock`,
  blocks/processBlock.go:141).
- `linkedHeader` :165-181 = the above + `ProducerEligibleIn` on our snapshot
  `snaps.near(index-1)` (<= 36 below, account/stakingSnapshot.go:35) + timestamp
  (parent < ts <= now+15) + `ValidDifficulty` + `CheckLottery` (attestation bonus
  counted unauthenticated: DELTA-03).
- `verifiedAheadTop` :192-218: a `linkedHeader` run from h+1; its hashes only renew the
  verified-ahead record (common/variables.go:232), they are not the request list.
- Fork path: `verifyCompetingBlock` :62-94 / `competingBlockValidOn` :106-120,
  `branchTipFrom`/`evidenceFrom` :224-254, `strongerBranch` :266-284.
- `sh` handler (services/syncService/onmessage.go): body requests use ONLY
  `authenticBatchHeader` (:938) -> `IsAllTransactions` (:942) -> `requestMissingTxs`
  (:974). `verifiedAheadTop` at :961. `CheckBaseBlock` (:1064) only when all bodies are
  present; failure penalises the peer (:1090), cleans nothing.
- `sh` accepted only as an answer to our request (`takeHeaderRequestWithEvidence`,
  serviceSync.go:367); <= 21 heights (`headerRequestRange` :102); a claim within
  `MaxHeightJumpWithoutConsensus` = 4 from one peer suffices (onmessage.go:84, :246).

### 3.2 Expected set, bx store, sweep
- `dueMissingTxRequests` (missingtx.go:60-96): one request per hash per 30 s, registers
  with `transactionServices.ExpectTxBodies`; `requestMissingTxs` (:124) sends `bt` in
  chunks of 500; expected set (expectedbodies.go:22-91) and `missingTx` forget after
  10 min, no size cap; `clearMissingTx` (:110).
- `bx` (services/transactionServices/onmessage.go ~255-381): hash==body,
  `ClearUnsignedFields`, skip if in TT/D0, `takeExpected` (:283), non-empty signature,
  then `canVerify` (:304-307: key embedded or sender has a registered key):
  - canVerify and Verify ok -> D0 (:340), NO release: never swept.
  - canVerify and Verify fails -> D0 + `KeepSolicitedBody(now+10 min)` (:353): swept.
  - canVerify false -> D0 with NO verification and no release: never swept (new; the
    review did not name it).
  - every stored hash -> `RenewVerifiedAheadForBody` (:381).
- Sweep (transactionsPool/poolBodies.go): `releaseLocked` :39-47 (main pool only, cap
  4*50000+1024), `DropTransactionByHash` :53-68, `SweepReleasedBodies` :80-128 (deletes a
  released D0 record when the solicited window passed, not IX/TT, not in escrow/multisig
  pool, not pooled), `KeepBody` :141-147, `BeginBlockBatch`/`SweepAfterBlock` :157-174 via
  `afterBlockPoolCleanup` (blocks/revealLane.go:165-169, processBlock.go:1315).
  `released`/`solicited` are in memory (poolTx.go:92-96); no D0 scan at start-up
  (cmd/mining/main.go loads only escrow/multisig pools): releases pending at a restart
  are lost. BadTransactionDB is never trimmed.
- "Pooled and evicted loses its release": a failed-verify solicited body later gossiped
  and verified -> `admitVerified` `hadBody` (:666) -> pool evicts at once -> `KeepBody`
  (:678) withdraws the release; never swept.

### 3.3 Exposure
- Who: any address with a key registered by our tip (one opening fee, once), being a
  sync peer we request headers from. 21 headers per batch, arbitrary hash lists (no
  per-header cap at decode, blocks/Block.go:99-123; only the 16 MB `sh` frame,
  `MaxMsgSizeSync` const.go:181: ~500k hashes vs 105k under the block cap). Bodies:
  canVerify-false junk and own-key-signed transactions are stored permanently at no fee
  (they never execute); withholding one body keeps `CheckBaseBlock` from ever running,
  so no penalty. Bound: bandwidth only; `bx` frame `MaxMsgSizeTx` 16 MB+64 KB
  (const.go:190), no per-transaction size cap at decode.
- An eligible producer's block that passes `CheckBaseBlock` but fails
  `CheckBlockTransfers` moves its bodies to BadTransactionDB for good (processBlock.go:585-801, :853).
- `st` serves D0, TT, then BadTransactionDB without verification (`loadForSt`
  onmessage.go:926-934); `bt` serves TT and D0 unverified (`loadForBt` :858-877),
  BadTransactionDB only if Verify passes (:469-471). Requesters accept only expected hashes.

### 3.4 What a fix touches (node-local, no consensus)
- (a) Request bodies only for headers of the `verifiedAheadTop`/`linkedHeader` run
  (onmessage.go:938 -> use the run already computed at :961). False negatives: a
  producer that becomes eligible inside the same batch, or whose key is registered
  inside it (already the case today for keys): the run stops, the prefix applies, the
  next round judges on the new snapshot - at most one extra round. Kept-suffix
  re-application reads bodies from TT (forkSuffix.go:372-377): unaffected. Fork
  adoption already uses `linkedHeader`/`CheckBaseBlock`. Optionally apply
  `validateBlockTxHashes` in `authenticBatchHeader`.
- (b) Give verified solicited bodies and canVerify-false bodies the same release window
  as failed-verify ones (`KeepSolicitedBody`), longer than a slow batch fetch (expected
  set forgets at 10 min, re-requests renew); fix the `KeepBody` withdrawal at :678 for
  solicited bodies; a start-up D0 sweep (or persisted releases).
- Interacts with: verified-ahead record (`SetVerifiedAhead`, `RenewVerifiedAheadForBody`:
  reads hashes only), `admitSolicited` live path (onmessage.go:706-738, bounded).

### 3.5 Open questions (owner)
1. Store canVerify-false bodies at all, or only with a release window?
2. Release window length for verified solicited bodies (slow fetches, re-requests)?
3. Apply the 5000/dedup rule to headers before requesting bodies?
4. Start-up sweep / retention for D0 and BadTransactionDB?
5. Accept one extra round when eligibility changes inside a batch?
6. Should `st` stop serving BadTransactionDB and unverified D0 bodies? Caps on the
   expected and `missingTx` sets?

---

## 4. Policy lock (found in 2B)

### 4.1 How policies are set
- Fields `TxData.EscrowTransactionsDelay`, `MultiSignNumber`, `MultiSignAddresses`
  (transactionsDefinition/tx.go:13-24). No marker: any transaction with Recipient ==
  Sender carrying them (builders send Amount 0: Qt `policyTxData`
  cmd/gui/qtwidgets/keytx.go:41-52, webui `ModifyEscrow` cmd/webui/handlers/handlers.go:1659-1760).
  Also rides on a lock-to-self (`applyAccountPolicy` on the staking path,
  blocks/processTransaction.go:905).
- `verify` (transactionsDefinition/transaction.go): not both kinds :520-526; self only
  :582-586; account must exist with no policy (`CanBeModifiedAccount`
  account/baseAccount.go:58-66) :588-593; delay <= `MaxTransactionDelay` :596-605;
  threshold <= addresses :607-612; signer addresses unchecked (up to 255).
- Apply: `applyAccountPolicy` (processTransaction.go:1004; called :993, :905) ->
  `ProcessMultiSignAndEscrow` :775-818 -> `ModifyAccountToEscrow/ToMultiSign`
  (baseAccount.go:70-117). Failure non-fatal (fee paid).
- State: `Account.TransactionDelay`, `MultiSignNumber`, `MultiSignAddresses`
  (baseAccount.go:13-18), marshal :143-200 (append-only), state root
  blocks/stateRoot.go:63-68, `AC` snapshots. No height stamp.
- Policies are ONE-WAY and immediate: a plain account becomes escrow/multisig in the
  block that carries the change (`HeldPoolOf` holdFee.go:36-71 -> HeldNone), not
  cancellable (cancellations target only escrow-pool entries,
  `validateEscrowCancellation` processTransaction.go:39-66), and can never be changed or
  removed (comment processTransaction.go:157-160).
- Held today for policy accounts: transfers (:956-968; settle escrow
  `ProcessTransactionsEscrow` :1179ff, multisig `ProcessTransactionsMultiSign`
  :1023-1176) and commitment changes (blocks/recovery.go:98-133, `settleCommitment` :155).
  Staking ops are never held (holdFee.go:56-62).

### 4.2 Locks
- `LockRefusal` (processTransaction.go:569-579): refuses `LockedAmount > 0` only from
  escrow/multisig senders (called :668 check, :860 apply). Plain senders may lock freely.
- `verify` :550-570: 0 <= locked <= Amount, 0 <= release <= locked: `ReleasePerBlock = 0`
  is a permanent lock.
- Apply :847-888: to self -> `account.Stake` with lock; to another address ->
  `StakeLockedFor` (third-party lock, `isThirdPartyLock` :559): coins go into the
  RECIPIENT's staking entry; the sender's address is not stored per lock.
- Storage `StakingAccount.LockedAmount/ReleasePerBlock/LockedInitBlock`
  (stakeAccount.go:15-17; `LockedInitBlock` is already a height stamp); release is lazy
  (`GetLockedAmount` :85-108, `unstakeRefusal` :203-226); state root stateRoot.go:107-109.
- Genesis configs carry locks (genesis.go:346-356; e.g. genesis_1node/2node/3nodes).

### 4.3 What the victim can do today
- Policy: nothing; neither a recovery reveal nor the committed spare touches it.
- Forged escrow: owner keeps control with delay; can cancel pending transfers with a
  live key (cancellations not held, holdFee.go:53-55). Before the pause the forger can
  cancel the owner's transfers too.
- Forged multisig of the forger's addresses: every main needs the forger's approvals
  (their keys are live, no pause touches them) - funds frozen/held to ransom.
- Lock: no unlock; release 0 = forever; a third-party lock is a transfer to the
  forger's stake paid out over time.

### 4.4 2B's voiding, to mirror
- `applyRecoveryMaintenance` (blocks/recovery.go:164-185, after transfers,
  processBlock.go:1269); `schemeBroken` :242 (`brokenSlots` :253-276, `slotChangeBreaks`
  :281-294).
- Eager on accounts: `account.VoidPendingRecoveryCommits(h)` (account/recovery.go:147-163),
  rewind via `AC` snapshots, no journal.
- Held pools: `voidHeldCommitmentRegistrations` (blocks/recovery.go:194-224) with the
  `EJ` journal (`ResumePendingPoolJournal`/`EndPendingPoolJournal`
  transactionsPool/pendingJournal.go:68/75; undo `UndoPendingPoolsAbove` :101).
- Lazy on keys: `PB` record (`pubkeys.RecordSchemeBreak` pubkeys/registryHeight.go:173,
  `DropSchemeBreaksAbove` :193), `PR` mask, `voidedBy` :277-288, `VoidedAsOf` :303; mask
  from `keyRegistrationSlots` (blocks/processPubKey.go:274-305).
- `RecoveryCommitMaturityBlocks` = 60480 (common/recovery.go:16).

### 4.5 What voiding policies/locks would touch
- `Account`: policy height (+ signing slot mask) appended to marshal, state root,
  snapshot decoders (account/snapshotDecode.go), and every client `Account.Unmarshal` of
  ACCT/DETS replies (keyactions/keyactions.go:64, saleBot cmd/saleBot/config.go:187-205,
  webui handlers.go:474-480, website wallet_handlers.go:134-138,
  transaction_handlers.go:182, explorer). Set in `ModifyAccountTo*`.
- Pending pools at void time: delay 0 makes `ProcessTransactionsEscrow`'s else-branch
  (:1264-1285) settle every remaining entry at once (forged ones included); threshold 0
  lets a multisig main settle on its next approval (:1104-1123). Removal must go through
  the `EJ` journal.
- Locks: a slot mask as a 4th parallel slice (marshal ~460-475/~530-540, state root);
  voiding a third-party lock needs a sender per lock; removing a lock changes
  `StakedBalance`, supply checks (processBlock.go ~1226), maturity deposits and
  producer eligibility.
- Parity: the void runs after transfers; next block's `HeldPoolOf`, `RequiredHoldFee`,
  `LockRefusal`, `ValidateContractDeployment` (:161-178), `CanBeModifiedAccount` read
  the new state; `FilterUnbuildableTransactions` drops held transactions whose hold fee
  was for the old delay (:258-266).
- Builders: Qt escrow (escrow.go:105), webui `ModifyEscrow`; locks: Qt send (send.go:48-53,
  239-240), webui send/stake (handlers.go:560-648, 958-959), website third-party stake
  (staking_handlers.go:115-141), genesis (genesis.go:346-356, 519-524); readers
  `wallet.SendRefusal`, cmd/scanChain/main.go:169-225.
- saleBot: requires its hot account to be escrow with delay exactly 17280
  (cmd/saleBot/qwid/qwid.go:58, config.go:22-26, 194-199): a voided policy stops the bot
  and settles its pending deliveries at once, skipping the cancellation window.

### 4.6 Open questions (owner)
1. Void (revert to plain) or delay new policies by a maturity period, as commitments?
   Delay avoids touching pending entries and the saleBot.
2. If void: only policies set by a key of the broken slot (needs the slot stored) or any
   set within the maturity window? What happens to pending escrow transfers and
   multisig mains (void all / leave for the owner to cancel)?
3. Should an owner be able to change or remove a policy at all?
4. Locks: forbid `ReleasePerBlock = 0`? Hold or mature third-party and long locks?
   Return voided third-party locks to the sender (needs a sender per lock)?
5. Order with `voidHeldCommitmentRegistrations`/`VoidPendingRecoveryCommits`.
6. Multisig of forger signers after a pause: is voiding the remedy, or a recovery-reveal
   override?
7. Does the same reasoning extend to staking ops the forger signed (operator stakes)?
   With GOV-02's delay, an operator change signed by a forger is pending for D blocks:
   should a break void pending operator changes too?

---

## 5. Task 0 (2B final re-review) at head 4c77aa1

Every item still holds (read, not run). All smallest fixes are node-local or client-only.

| Item | Holds | Evidence | Smallest fix | Kind |
|---|---|---|---|---|
| I-1 V1/V2 dead opening stays pooled | yes | `KeyRegistrationDead` transactionsDefinition/keyRegistration.go:122-141 (exempts commitment registrations :138); Verify refuses after opening transaction.go:841, :850-857; paused-slot sig :699, :1004; filter blocks/processTransaction.go:291-321; prune transactionsPool/revealProtection.go:326-349 via blocks/revealLane.go:165-169; block refused processBlock.go:1092/:1107 | In `KeyRegistrationDead`: commitment registration with key not in force for the sender and sender no longer unopened -> dead (V1); commitment registration whose own key's slot is paused -> dead (V2; safe because a pause/scheme change flushes the pool, processEncryption.go:41-47). Alternative: re-verify key-carrying candidates `VerifyAsOf(parent)` in the filter (also covers key limit). Tests: the reviewer's two probes in blocks/stale_key_registration_test.go; keep `TestSecondOpeningWithTheSameKeyWaits` (:102) | node-local |
| I-2 client refuses valid mixed-scheme address reveal | yes | recoveryplan/plan.go:122, `refuseInForceAddressKey` :201-228; consensus refuses only an in-force signing scheme transactionsDefinition/recovery.go:463-471; signer re-check plan.go:152-155; `SignWithAddressKey` wallet/recovery.go:209-226 prefers the live slot | Refuse only when the signing key's scheme is in force (drop the blanket check when exactly one identity key is current); `SignWithAddressKey` prefers an identity key of a retired scheme; warn before a paused-slot opening. Docs (spec §6 amendment, README Case 3, CLAUDE.md) change with it. Needs the controller's ruling | client |
| I-3 website pays to an address the wallet will not have | yes | cmd/website/handlers/identity_addresses.go:36-71 -> `IdentityAddressOfWalletFile` wallet/identityMigration.go:257-278 (ignores scheme names; `walletFileDoc` wallet/localWallets.go:45-65 does not parse them); pay email_verify.go:348-356 | Parse `sig_name`/`sig_name_2`; when they differ from the node's (non-empty) names and the file has no chain key, keep the stored address and set `KeysIncomplete` (read at email_verify.go:348, sale_handlers.go:95, wallet_handlers.go:55); reword its message | website |
| M-1 `openedWith` set before the registering rule | yes | processTransaction.go:300-310 vs :311-321 | Record `openedWith`/`registering` only for a transaction that survives both rules | node-local |
| M-2 second registration dropped before the first lands | yes | processTransaction.go:316-319 | `continue` without `DropTransactionByHash`; prune/filter dead check (:293) removes it later | node-local |
| M-3 wrong password -> "no phrase, use resetWallet" | yes | wallet/wallet.go:1127-1131, :1198-1200, :1226-1228; text identityMigration.go:192-202 | If `EncryptedMnemonic` non-empty, return "wrong password or phrase not decryptable; file unchanged" | client |
| M-4 archive entry skip | yes | identityMigration.go:177-185 (:181) | None needed (pre-identity copy wallet.go:1350 keeps the key); optionally log | client |
| M-5 payer check ignores fee | yes | cmd/website/handlers/payer_check.go:38, cache :44, :59-67 | Compare against 15 QWD + the welcome payment's fee | website |
| M-6 fetch error read as balance 0 | yes | payer_check.go:85-89; account_fetch.go:19-31 | On timeout return nil and do not stamp `payerCheckedAt` | website |
| M-7 PEND first 50 before filtering | yes | rpc/server/server.go:1228-1235, :1239, :1260; keyactions/pending.go:17-35 | Filter over the whole pools when an account is named, cap matches at 50 | node RPC |
| M-8 "Set recovery commitment" names the spare in force | yes, as ruled | keyactions/keyactions.go:330-338, :343 | Optional: use `SparePending` when it is the wallet's own key | client |
| M-9 N1(a) by scheme name | yes | transactionsDefinition/recovery.go:464; defaults Falcon-padded-512/MAYO-2 crypto/oqs/encryptSchemes.go:53, :82 | Documentation: add to CLAUDE.md known limit (5) | docs |
| Key limit (out of scope) | yes | Verify transaction.go:822-831; block check processBlock.go:632-650; filter does not count | Filter counts new keys per sender (held + candidate) and holds back past `MaxKeysPerIdentity`; `KeyRegistrationDead` dead at the limit | node-local |
| Website wallets of other schemes | by code | wallet.go:1198-1200, :1226-1228; CLAUDE.md says Falcon-512/MAYO-5, build defaults Falcon-padded-512/MAYO-2 | Operational: check one real `users/*/wallet0.json` `sig_name` before rollout (not read: ~/.qwid off-limits) | ops |
| Paused-slot opening freezes the account | yes | wallet/recovery.go:163-190 `OpeningKey`; keyactions.go:168-176; partner-only opening recovery.go:101-102 | In `AccountOpening`, refuse/warn when the key is in a paused slot and the partner is not a current key; point to the address reveal. Website `requireOpenAccount` then shows a message instead | client |

---

## 6. Critical/High rows of the verification document vs stages

All Critical/High rows are assigned to a stage:
- Stage 1 (merged, ancestor of head): COORD-06, STATE-01, STATE-02, STATE-03, STATE-04,
  COORD-01, EVM-04, EVM-05 (= LEDGER-21), EVM-01/WEB-05, NETWORK-01, NETWORK-02
  (= LEDGER-01), KEYS-12, KEYS-08 (= STATE-01).
- 2A: GENESIS-01 (= LEDGER-06), GENESIS-02, GENESIS-03, GENESIS-04.
- 2B: KEYS-01, 02, 03, 04, 09, 13.
- 2C: GOV-02, GOV-03, GOV-04.
- 2D: EVM-02, EVM-08 (open at head, by plan).
- Stage 3: NETWORK-03 (known).
- Fixed before: GOV-01, FORKCHOICE-01.
No Critical/High row is unassigned. Closure of the stage-1/2A/2B rows is taken from the
ledgers, not re-verified row by row here. Unassigned and open below High that touch
2C's area: FORKCHOICE-04 (Low), DELTA-02/04/06 (Medium/Low), DELTA-03 (Low, residual
of FORKCHOICE-01, see 2.2 and 3.1).
