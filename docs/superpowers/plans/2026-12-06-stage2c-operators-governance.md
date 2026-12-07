# Stage 2C: operators, policies and locks - Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Close GOV-02, GOV-03, GOV-04, the policy/lock damage a scheme forger can leave, the sync body-store growth, the staking-check items parked in stage 1 and the three findings left open by the 2B final re-review.

**Architecture:** The operator of a delegated account becomes stored state with a delayed, recorded change; account policies get pending fields that mature; stake locks record sender and slot mask so a scheme break can return them. All state additions enter the state root and snapshots. Sync and pool changes are node-local.

**Tech Stack:** Go (run as `unset GOROOT; /usr/local/go/bin/go`), RocksDB, liboqs.

**Spec:** `docs/superpowers/specs/2026-12-06-stage2c-operators-governance-design.md` (authority). Facts about today's code: `docs/superpowers/specs/2026-12-06-stage2c-recon.md`. Task 1's source: `.superpowers/sdd/2026-12-06-stage2b-keys/final-rereview.md`.

## Global Constraints

- `common.OperatorChangeDelayBlocks` = 8640. `common.MaxLockBlocks` = 15768000. Policy maturity and lock-void window = `common.RecoveryCommitMaturityBlocks` (60480).
- Check/apply parity: a block that passes `CheckBlockTransfers` / `VerifyStakeDependent` / `CheckBaseBlock` must not fail or differ in application; every new rule lives in the block check, block application, pool admission and the producer filter, or its failure is non-fatal. State-dependent refusals never charge a peer.
- Every new state field is marshalled append-only, enters `blocks.ComputeStateRoot` prefix-free, is restored by snapshots/rewind, and is set by genesis.
- Never read or write under `~/.qwid`; tests set HOME (`internal/testhome`). Never edit `genesis/config/*.json` or `docs/releases/`. A wallet file is never rewritten without a copy.
- Local commits `AUD5-2C-<task> ...` on `feature/audit-1205-stage2`; never push; no bare `git stash`.
- Tests first; each guard test seen failing before its fix. Before a task's last commit: `go build ./...`, `go vet ./...`, full `go test ./...`.
- CLAUDE.md statements about rules a task changes are updated in that task.

## Review Focus

1. A delegated account or the whole chain left with nobody able to produce (operator "none", promotion heights, new accounts, all operators pending).
2. Rewind, sync batches and kept-suffix re-application across a promotion, a policy maturity, a lock void.
3. The fork gate on a staking snapshot up to 36 blocks below the parent disagreeing with full validation.
4. int64 overflow in every new product or sum (lock remainder, own stake, release bound).
5. A transaction pooled before a state change (policy maturity, lock rule, operator promotion) that breaks the next candidate block.

---

### Task 1: Carry-overs from the 2B final re-review

**Files:** `transactionsDefinition/keyRegistration.go`, `blocks/processTransaction.go`, `transactionsPool/revealProtection.go`, `recoveryplan/plan.go`, `wallet/recovery.go`, `keyactions/keyactions.go`, `cmd/website/handlers/{identity_addresses,payer_check,account_open}.go`, `wallet/identityMigration.go`, `wallet/wallet.go`, `rpc/server/server.go`, `keyactions/pending.go`, CLAUDE.md.

- [ ] I-1: `KeyRegistrationDead` reports a commitment registration dead when its sender is opened as of the parent and the carried key is not in force for it, or when it is signed by a key of a paused slot and is not a valid opening. Guard tests: both probe variants from final-rereview.md (two openings of one identity with its two keys; two openings by the paused-slot key) - after the first applies, the second is gone from the pool of a non-producing node and the next candidate is valid.
- [ ] M-1, M-2: `openedWith`/`registering` recorded only for a transaction that survives both filter rules; the second registration of a key id is held, not dropped. Per-identity key limit: the filter counts new keys per sender and holds back past `MaxKeysPerIdentity`; dead at the limit.
- [ ] I-2: the planner refuses address mode only when the key that would sign the reveal is of a scheme in force; `SignWithAddressKey` prefers an identity key of a retired scheme. `keyactions.AccountOpening` refuses an opening whose key is in a paused slot while the partner key is not a key of a current scheme, with a message naming the address reveal. Tests: one retired + one in-force key plans an address reveal that `Verify` accepts.
- [ ] I-3: `IdentityAddressOfWalletFile` reports the file's scheme names; the website keeps the stored address and sets `KeysIncomplete` when they differ from the node's and the file holds no key of the chain's schemes; nothing is paid to such an account before first login.
- [ ] M-3 (wrong-password message), M-5 (fee in the payer balance test), M-6 (fetch error is unknown, not zero), M-7 (PEND filters by account before the cap of 50), M-9 (documentation).
- [ ] Full suite, commit.

### Task 2: Lock rules and lock records

**Files:** `account/stakeAccount.go`, `transactionsDefinition/transaction.go`, `blocks/processTransaction.go`, `blocks/stateRoot.go`, `genesis/genesis.go`, `common/const.go`, tests.

**Interfaces - Produces:** `common.MaxLockBlocks`; `transactionsDefinition.LockScheduleRefusal(locked, release int64) error`; per lock, parallel to `LockedAmount`: `LockSender []common.Address`, `LockSlots []byte`; `(*StakingAccount).LockedRemainder(i int, height int64) int64` (saturating); `(*StakingAccount).OwnStake(height int64) int64` = `StakedBalance` minus remainders of locks whose sender is another address; `account.StakeLockedFor(..., sender common.Address, slots byte)` and the self-lock path record both.

- [ ] Saturating remainder: 0 once age >= ceil(locked/release); test with locked 1e15, release 1e15, age 1e4 (overflows today).
- [ ] `LockScheduleRefusal`: locked > 0 requires release > 0 and release >= ceil(locked/MaxLockBlocks); 0/0 valid. In `verify` (from genesis), block check, pool admission, filter; genesis allocation refused with a message naming the entry.
- [ ] Sender and slot mask recorded for every lock; the mask is the slot of the transaction's signature OR the signing key's inherited slots as of the parent (`pubkeys.InheritedSlots`, as `keyRegistrationSlots` does). Genesis locks: sender = the staker, mask 0. Marshal append-only; state root lists them with the lock.
- [ ] Existing tests that lock with release 0 rewritten (`blocks/audit_2026_11_12_full_test.go`, `rpc/server/submitValidation_test.go`, any other).
- [ ] Full suite, commit.

### Task 3: Stored operator with delayed change

**Files:** `account/accountsStakingStates.go`, `account/stakeAccount.go`, `account/stakingSnapshot.go`, `blocks/processBlock.go`, `blocks/oracleProofs.go`, `blocks/attestations.go`, `blocks/encryptionVote.go`, `blocks/lottery.go`, `blocks/stateRoot.go`, `genesis/genesis.go`, `services/nonceService/*`, `services/blockCreation.go`, `services/syncService/fork_verify.go`, `rpc/server/server.go`, `cmd/mining/main.go`, `cmd/explorer/handlers/validators_handlers.go`, `common/const.go`.

**Interfaces - Produces:** `StakingAccountsType.Operator`, `.PendingOperator`, `.PendingSince`; `account.OperatorAt(n int, height int64) common.Address` and the snapshot method of the same name; `account.RecordOperatorCandidate(n int, height int64)`; `account.PromoteDueOperators(height int64) []int` (called at the end of block `height`, promotes changes with `PendingSince + D - 1 <= height`, returns the accounts promoted); `common.OperatorChangeDelayBlocks`. `IsTop128StakingNode`, `IsAttester`, `GetStakedInDelegatedAccount`, `OperatorOfLocked` take the height they ask about. Consumes Task 2's `OwnStake`.

- [ ] Candidate = operational staker with the largest `OwnStake(height)`, then earlier `OperationalSince`, then smaller address; one function, the inline duplicate removed.
- [ ] Recording exactly as spec section 1 (candidate == operator clears pending; operator "none" takes the candidate at once; clock not restarted while the current operator holds no operational stake and a change is pending; no candidate = pending "none"). Triggers: end of a block that applied a stake, unstake, lock (own or third-party) or lock void to n.
- [ ] Promotion at the end of block `PendingSince + D - 1`. Every consensus reader in the recon's table 1.3 uses `OperatorAt(n, h)` for the block it judges; node-local readers use the next height. Zero address = no operator everywhere.
- [ ] Genesis: operator = candidate of the allocation, nothing pending. State root, marshal, snapshots, rewind.
- [ ] Tests: the builder check's walks (a)-(h) as table tests; fork gate on an older snapshot across a promotion; rewind across a promotion; an operator with zero stake still receives its reward share and satisfies key-quorum readers.
- [ ] RPC VALS and explorer show pending operator and the height it takes effect; `checkOperatorIntent` and `warnIfNotOperator` texts.
- [ ] Full suite, commit.

### Task 4: Lottery ticket and RANDAO per delegated account

**Files:** `blocks/lottery.go`, `blocks/randao.go`, `account/accountsStakingStates.go`, `account/stakeAccount.go`, `blocks/stateRoot.go`, `services/blockCreation.go`, `blocks/recovery.go`.

**Interfaces - Produces:** `blocks.NonceMessage(second, delegatedAccount, parentMix, height)` (no operator); `StakingAccountsType.RandCommit/RandCommitHeight`; `account.GetRandCommit(n)`, `account.SetRandCommit(n, commit, height)`, `account.ClearRandCommit(n)`.

- [ ] Operator out of the ticket: `NonceMessage`, `blockNonce`, `WinningSecond`, `CheckLottery`, producer.
- [ ] Commitment on the delegated account; the fields leave `StakingAccount` (marshal, state root). `PromoteDueOperators` clears it for each promoted account.
- [ ] A block that marks a scheme as broken sets `PendingSince` of every pending operator change to its height (in `applyRecoveryMaintenance`, before promotion of the same block).
- [ ] Tests: two operators of one account get the same ticket; reveal not due in the first block after a promotion; a break restarts the clocks; rewind.
- [ ] Full suite, commit.

### Task 5: A scheme break returns young locks

**Files:** `blocks/recovery.go`, `account/stakeAccount.go`, `account/accountsStakingStates.go`, tests.

**Interfaces - Produces:** `account.VoidLocks(brokenSlots byte, height int64) (touched []int, err error)`.

- [ ] At a block that marks slots as broken: every lock with `LockSlots & broken != 0` and `LockedInitBlock > height - RecoveryCommitMaturityBlocks`: third-party lock - its remainder leaves the recipient's `StakedBalance` and is added to the sender's account balance (account created if absent), the lock entry removed; own lock - the entry removed, stake stays. Staking totals, `StakeChangedAt`, maturity-window deposits updated as for an unstake; `RecordOperatorCandidate` for touched accounts. Supply unchanged.
- [ ] Tests: third-party lock returned, own lock unlocked, mask 0 (genesis) untouched, lock older than the window untouched, inherited mask voided, total supply check passes, rewind restores, same result in a sync batch.
- [ ] Full suite, commit.

### Task 6: Account policies mature

**Files:** `account/baseAccount.go`, `account/snapshotDecode.go`, `blocks/processTransaction.go`, `blocks/recovery.go`, `blocks/stateRoot.go`, `transactionsDefinition/transaction.go`, `common/recovery.go` or `common/const.go`, `genesis/genesis.go`, `cmd/saleBot/config.go`, `cmd/saleBot/qwid/qwid.go`, tests.

**Interfaces - Produces:** `Account.PendingTransactionDelay`, `.PendingMultiSignNumber`, `.PendingMultiSignAddresses`, `.PolicyPendingHeight`; `account.PromoteDuePolicies(height int64)`; `account.VoidPendingPolicies(height int64)`; `common.PolicyCancelMarker`; `transactionsDefinition.IsPolicyCancel(tx) bool`.

- [ ] A policy transaction records pending fields and height; a newer one replaces and restarts; the cancel transaction (self, amount 0, no key, no lock or policy fields, OptData exactly the marker) clears pending, no effect and fee paid when nothing is pending. `CanBeModifiedAccount` still refuses an account with a policy in force.
- [ ] End of block `PolicyPendingHeight + RecoveryCommitMaturityBlocks - 1`: pending moves into force. An index of accounts with a pending policy so the per-block step does not walk all accounts (rebuilt from state on load and after rewind).
- [ ] Scheme break: policies due are promoted first, then every pending policy is voided.
- [ ] Policy fields on a staking transaction (recipient a delegated account) refused in `verify`.
- [ ] Genesis transaction policy fields apply to its recipient, in force at height 0.
- [ ] saleBot start-up: a pending policy on the hot account is reported with its maturity height.
- [ ] Tests: maturity boundary, replacement, cancel, void at a break, matured policy untouched by a break, a transfer pooled across maturity dropped by the filter, rewind, state root differs with pending fields.
- [ ] Full suite, commit.

### Task 7: Staking check items from stage 1

**Files:** `blocks/processBlock.go`, `blocks/processTransaction.go`, `transactionsPool/poolTx.go`, tests.

- [ ] In-block staking copy keyed by (address, delegated account); minima computed from the copy once; fee judged against the running in-block balance passed into `CheckStakingTransaction`.
- [ ] `txSpend` counts a negative amount as 0.
- [ ] Tests: one sender staking in two delegated accounts in a block; second cancellation of one escrow transfer at block application; escrow pool after a simulated restart equals the continuous node's pool and settlement order - if it does not, fix the reload and report it as a consensus change in the task report.
- [ ] Full suite, commit.

### Task 8: Key length from the parent's schemes (GOV-04)

**Files:** `common/types.go`, `transactionsDefinition/transaction.go`, `transactionsDefinition/recovery.go`, `blocks/processPubKey.go`, `genesis/genesis.go`.

- [ ] The three consensus callers of `IsValidPubKeyLength` check the key's length against the scheme of its slot as of the parent (names `Verify` already has; `StorePubKeyInPatriciaTrie` gets the parent's names). The "old configuration" is read by no consensus path; test: two nodes with different `SetEncryption` histories judge one transaction alike; a superseded scheme's key length is refused after the replacement.
- [ ] Full suite, commit.

### Task 9: Sync body requests and the body store

**Files:** `services/syncService/onmessage.go`, `services/syncService/fork_verify.go`, `services/syncService/missingtx.go`, `services/transactionServices/onmessage.go`, `services/transactionServices/expectedbodies.go`, `transactionsPool/poolBodies.go`, `cmd/mining/main.go`.

- [ ] Bodies requested for header h+1 on `authenticBatchHeader`, and above it only for the `linkedHeader` run; the 5000-hash / no-duplicate rule applied to every header before any request.
- [ ] Every solicited body (verified, failed, unverifiable) released to the sweep for the expectation window, renewed while re-requested; `KeepBody` no longer withdraws a solicited body's release.
- [ ] Start-up sweep of D0 after the escrow/multisig pools reload: delete bodies not in `TT` and in no pool.
- [ ] Expected and missing-transaction sets capped at 21 x `MaxTransactionsPerBlock`; `st` does not serve BadTransactionDB.
- [ ] Tests: a signed, ineligible header above h+1 causes no body request; bodies of a batch that never applies are gone after the window; a kept-suffix body in `TT` survives the start-up sweep; an honest batch still syncs when h+1's producer fails eligibility on our snapshot.
- [ ] Full suite, commit.

### Task 10: Wallets and front ends

**Files:** `cmd/webui/handlers/handlers.go`, `cmd/webui/static/index.html`, `cmd/website/handlers/staking_handlers.go`, `cmd/website/static/index.html`, `cmd/gui/qtwidgets/{staking,escrow,send}.go`, `wallet/dualKey.go`.

- [ ] Lock forms require a release rate and show the 5-year bound; a third-party operator lock is described as not counting for operatorship.
- [ ] Operator checkbox texts describe the one-day delay; staking views show pending operator and height.
- [ ] Escrow/multisig forms show a pending policy with its maturity height, warn that transfers pooled across maturity are dropped, and offer the cancel.
- [ ] `wallet.SendRefusal` mirrors the lock schedule rule.
- [ ] Full suite, commit.

### Task 11: Documentation

**Files:** CLAUDE.md, README.md, `docs/genesis-procedure.md`, `docs/sale-runbook.md`.

- [ ] CLAUDE.md and README consistent with tasks 1-10 (operator, ticket, RANDAO, policies, locks, GOV-04, sync); known limits from the spec's "Risks and limits"; rollout: genesis locks need schedules within 5 years, genesis policies, the sale hot account as a genesis escrow account.
- [ ] Full suite, commit.
