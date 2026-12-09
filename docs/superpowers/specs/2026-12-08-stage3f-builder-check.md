# Stage 3F builder check

Date: 2026-12-08. Subject: `2026-12-08-stage3f-native-state-design.md` (commit 71670c0), checked against the
worktree code (`feature/audit-1205-stage3f`, base 7361461). Read-only; nothing was run.

Only questions where I would have to guess and a wrong guess matters are listed, most important first.
"Who" says whether the answer needs the OWNER (product/economics) or just the DESIGNER.

## 1. Fees are not paid to the producer today; section 5.2 says they are (DESIGNER, consensus + supply)

Section 5.2: "Producer: pay(n_p, reward share + fees + what payees could not take, ...)", and 5.1's bound
says "every Distribute amount is minted or fee coin". The code pays only `s.Minted`:
`payBlockRewards` (`blocks/processBlock.go:1725-1757`) starts from `producerReward := s.Minted`, and
`Minted` is the reward or the producer's share (`blocks/attestations.go:321-369`). Fees go to
`newBlock.BlockFee = totalFee + lastBlock.BlockFee` (`processBlock.go:1587`), a running sum that the
supply equation counts (`processBlock.go:1602`, `blockAccountState.go:69`): fees are, in effect, burned
into `BlockFee`. Section 9's equation (with `BlockFee`) agrees with the code, so 5.2 contradicts 9.

Scenario: a builder who follows 5.2 credits `totalFee` again through Distribute. The block then credits
coin that `BlockFee` already counts, the supply check fails at the next block, and the chain halts at the
first block that carries a fee. The 5.1 overflow bound also depends on this. Because fees are paid again
and again, the sum of all D over the chain's life is NOT bounded by `MaxTotalSupply` if fees are
included. With a total of a few thousand base units (reachable: a voided third-party lock leaves only
its released part, `VoidLocks`), `acc` grows by up to about 2^95 per block, so it overflows u128 only
after about 2^33 blocks. If fees are excluded, the bound holds as stated.
Needed: delete "fees" from 5.2 and 5.1, or state that 3F starts paying fees, which is an economics
change for the owner.

## 2. Stored bytes depend on WHICH setters run, and "a write" is not defined (DESIGNER, consensus)

Two rules make a record's bytes depend on whether something wrote it, not only on its value:
- THE CUT (4.2): every write drops deposits and schedule items at heights `<= h-1-W`.
- Normalisation-on-write (7.1): a voided pending group disappears at the next write.

So the root depends on the exact set of setter calls in a block, even calls that change no value, and
the design never lists that set. Concrete forks between two correct-looking builds:
- `pay` with amount 0. `GetReward` reaches 0 once the supply is exhausted, and today
  `distributeReward(..., recordZero=true)` still runs for the producer. 5.1 says Distribute "requires
  D > 0", and `credit` requires x > 0. If one build writes the delegated record (applying the cut) and
  another skips the write, their roots differ. The same applies to a payee with `pay_i = 0`.
- `PromoteDueOperators`/`RestartPendingOperatorChanges` "loop over the 255 delegated records". Does an
  id that is not promoted get written (cut applied) or not?
- `RecordTouchedOperatorCandidates` on an account whose candidate is unchanged.
- `Settle` when d = 0, `UpdateAccount` whose `f` changes nothing, and `SetBalance(addr, same value)`.
- The EVM bridge (section 13). `SetBalance` "writes the account record". If that write normalises, a
  REVERTED call into an account that still stores a voided pending group leaves the record re-encoded
  without the group. The record then differs from its base, which contradicts "After a reverted call
  ... every record equals its base" and `TestRevertedTransferLeavesNoRecord`. If the bridge does not
  normalise, `SetBalance` and `UpdateAccount` store different bytes for the same state.

Needed: a rule such as "a setter whose resulting value equals the stored value (after cut and
normalisation) writes nothing", or "every listed call writes", plus an explicit statement of which calls
run per block. The frozen vectors pin encodings, not this.

## 3. Genesis stake: today's maturity window excludes height 0, and the 4.2 formula does not (DESIGNER)

`inMaturityWindow` (`account/stakeAccount.go:628-630`) is `h > 0 && h > height-window && h <= height`,
so genesis deposits (key 0) are matured from block 1 on. The 4.2 definition, D_e(p) = deposits in
(p-W, p], would count a height-0 deposit as unmatured for every p < W = 36. Section 14 says "Deposits at
height 0 enter the entries and the schedule exactly as today's height-0 details do". Read literally,
that conflicts with the formula: today's height-0 details are never in the window.

Scenario: a builder who follows the formula records a height-0 deposit. `MaturedAt(n, 0)` is then 0
for every genesis validator, no account passes `ProducerStakeMatured` at height 1, and the chain never
produces block 1 (or waits 36 blocks with no producer).
Needed: "no deposit item is recorded at height 0" (or the h > 0 exclusion stated in the formula).
`TestGenesisStakeMaturityUnchanged` would catch it, but only if it is written against today's code
first.

Otherwise the maturity proof CHECKS OUT, including the per-entry floor. The schedule is the sum of
per-entry steps, and each entry's steps telescope to its own S_e - max(0, S_e - D_e(p)), so the floor
applies per entry, not per account. I found no counterexample with an early-withdrawn third-party lock
(S_e < D_e), nor with stake-to-zero followed by re-entry, nor with cuts at different heights on the
entry and on the delegated record. Precondition: p >= the state's height. In consensus every reader
meets it (view built before the transactions, `processBlock.go:1555`; the fork gate and `linkedHeader`
read at index-1 >= q). Node-local readers that build `LiveView` while a block is half applied (nonce
service, `blockCreation.go:52` without `BlockMutex`) see deposits at p+1 and now count them as
unmatured, where today they count as matured. That difference is harmless, but the proof's "no caller"
statement should mention it.

## 4. R-EX changes the validity of reachable blocks: an account funded in the same block (OWNER for the rule, DESIGNER for parity)

The check pass refuses a transaction whose sender has no record AS OF THE PARENT
(`processBlock.go:1106-1114`: "no account found in check block transafer"), even though it already
judges funds on the in-block running balance (`processBlock.go:1057-1063`). Today, therefore, address X
funded by tx1 in block h cannot send tx2 in block h: the block is invalid. Under R-EX ("judge the
VALUE") the same block becomes VALID when the running balance covers tx2. That is a new class of valid
blocks, which 2.3 says must "come back to the owner". The design leaves it to the W3 table, but the case
is known now.

It also creates a check/apply parity hazard. `EvaluateSmartContracts` runs BEFORE
`ProcessBlockTransfers` (`processBlock.go:1590` vs 1645), so a contract call, or a DEX order, from X in
block h executes while X's native balance is still the parent's (0). msg.value then fails, or the DEX
order is skipped, and the reserved-spend accounting (`blockReservedSpend`, `evmMoved`) was built on the
assumption that the sender existed at the parent. `EvaluateSCForBlock`'s `!exist -> continue`
(`evaluate.go:435-439`) is the line the design deletes.

Needed: either keep "the sender has a non-default record at the parent" as an explicit validity rule
(the smallest change), or state the new rule and how EVM/DEX evaluation, which runs before native
transfers, judges such a sender.

## 5. Retiring DEX operation 6 "in ParseDexOptData" makes the block invalid, not "skipped" (DESIGNER)

Section 8.2 says operation 6 is "refused at pool admission and by the producer filter (`DexOrderRefusal`),
and skipped in a block", and the Sites line puts the refusal in `ParseDexOptData`. But `ParseDexOptData`
is called from `Transaction.Verify` (`transactionsDefinition/transaction.go:674-679`). A refusal there
fails `Verify`, and a block carrying the order is INVALID, not skipped with its fee paid. The two
readings give different validity for the same block.
Needed: the layer that refuses it. Also needed: the operation 2 and 5 shapes against today's guards in
`GenerateOptDataDEX` (`evaluate.go:219`: operation 2 allows a zero side today; 3F requires c > 0 and
k > 0). If operation 2 or 5 shapes are also moved into `ParseDexOptData`, the same "invalid or
skipped" choice applies to them.

The rest of the DEX math checks out in integers: c' = ceil(zC/Z) <= c, C >= 1 and K >= 1 after any burn
(the floor keeps C - c' >= ceil(C x MIN/Z) >= 1), and 128-bit products.

## 6. The read cache can be poisoned across a Discard, Persist or rewind (DESIGNER)

Section 12.1: "a backend read on a cache miss happens with no lock held and its result is inserted unless
a write got there first". Scenario: an RPC or `Verify` reader misses on key K and reads the backend value
v_E. A rewind's `CommitRewind` (or a `Discard` that "drops the read caches") then runs and changes K in
the backend or empties the cache. The reader then inserts v_E into the now-empty cache. Nothing "got
there first", so the stale value stays. The next block applied on that node reads it, computes a wrong
root and stops following, and `checkState` finds nothing because the disk is right.
Needed: inserts must be fenced, for example by the store generation read before the backend read and
compared under the exclusive lock before the insert. Section 12.2 uses the generation for replies but
not for the cache.

## 7. The work packages cannot each leave the suite green as ordered (DESIGNER / plan)

When W3 moves accounts into the store, the account snapshot disappears, but four things still read it:
- the failed-block reset and the rewind load it (`services/helperReset.go:261-271`);
- `account.CheckSnapshotsLoadable` refuses every rewind target without it;
- start-up loads it (`cmd/mining/main.go:115-200`);
- `GetSupplyInAccounts` walks the map.

All of these are W10 content, so W3 (and likewise W6 for staking, W9 for DEX) must pull forward, per
family, the parts of W10 that touch that family: reset by store rewind/`Discard`, removing that family
from `CheckSnapshotsLoadable` and start-up, and the totals. Otherwise W3 is not green. The transitional
root ("nativeRoot beside the old sections") is stated, but the transitional reset, rewind and start-up
are not.
Needed: whether a combined W3+W6+W9+W10 cut-over is acceptable, or a per-family transitional rule.

Underspecified for a task brief:
- W10: the largest package. Reset, rewind, start-up, NW, supply and persist sites are all in one.
- W5: the list of every reader of pending fields that must go through normalisation. Outside `account`
  these are `rpc/server/server.go` (PUBA reads `RecoveryPendingCommit`/`SparePendingCommit` raw at
  1521-1534), `transactionsDefinition/holdFee.go`, `transactionsDefinition/recovery.go`,
  `blocks/recovery.go`, `keyactions`, `recoveryplan`, `wallet`, `cmd/saleBot/config.go` and
  `cmd/webui/handlers/policy_handlers.go`. The wallet-side ones decode RPC replies, so the server must
  normalise before it marshals.
- W14: the exact STAK/ACCS/ADEX byte layouts and how the old decoders shared with the saleBot and the
  front ends change.
- W12: see item 3.

## 8. Where `nativeMu` lives, and how Persist folds the overlay (DESIGNER)

Section 12.1 puts one `account.nativeMu` "inside the store API" guarding "the overlay maps, the read
cache and the mirrors". But the overlay and read cache are `stateDB.NativeSpace` (section 1), and
`Store.Persist` (in `stateDB`, run under `StateMutex`) must "take the exclusive lock only to fold the
overlay into the read cache". `stateDB` cannot import `account` (the cycle section 15 names).
Needed: two locks (`NativeSpace`'s own, plus `account`'s for the mirrors) with an order between them,
or a callback. The answer decides the lock order the race tests check: `BlockMutex` -> `StateMutex`
-> ? -> ?.

## 9. `HistoricalView(height, ...)`: is `height` the block's height or the parent's? (DESIGNER)

Today `ViewAt(h)` takes the BLOCK height: `OperatorAt(n, h)` and matured at h-1 (`delegatedView.go:68-79`),
and `SettleAttestations` refuses a view whose `Height()` is not the block's (`attestations.go:285-288`).
Section 10.1 calls `HistoricalView(index-1, W)` and says it is "computed for p = height". If `height` is
the parent, then the view's `Height()`, `OperatorAt` (whose pending boundary is PendingSince + D - 1)
and the fork gate's "snapshot AT the parent" test (`fork_verify.go:156`, `snap.Height ==
parent height`) are one block off. That is node-local, but it gives a wrong `forkRefused` or acceptance
exactly at operator-change boundaries.
Needed: the signature, and what `viewHeight` compares with.

## 10. D6: a complete exit resets the 36-block pacing (OWNER, as the design says; here is the concrete scenario)

In block h, staker S unstakes its whole stake in n (paced) and, in the same block, withdraws all of
`Withdrawable` as of the parent. That is allowed: a withdrawal is not an own stake operation
(`ownStakeOp`, `processTransaction.go:707-719`). The unstake's Settle moves exactly that amount into
`rewards`, so the entry ends with stake 0, rewards 0 and no lock, and is deleted. In h+1, S stakes into
n again: there is no `lastStakeHeight`, so there is no pacing. Today `stakePacingRefusal` refuses until
h+36, because entries are never deleted (no `delete(...AllStakingAccounts...)` anywhere).

The gain is a re-entry 35 blocks early, with a fresh `OperationalSince`/`stakeChangedAt`. The new
deposit is still unmatured, and stake can already move to ANOTHER delegated account at once today
(pacing is per entry). Low impact, but it is a rule change the owner should confirm.

## 11. Smaller points, for the designer

- **P5 is real.** `GetViewFunctionReturnsRPC` (`blocks/evaluate.go:973`) holds only `StateMutex`, and its
  EVM `AddBalance`/`SubBalance` call `account.SetBalance` (`core/stateDB/methods.go:354-392`).
  `processBlockTransfers` (`processBlock.go:1205`) changes balances under `BlockMutex` and the account
  map lock, never `StateMutex`. Interleaving: view sets A from 100 to 150, the block adds 10 (160), the
  view's revert sets 100, and the block's credit is lost on that node. The view-mode fix holds as
  designed, provided the implicit views inside block application also use it (the design says so).
- **The accumulator arithmetic CHECKS OUT** (fees excluded, item 1). The invariant
  `unsettled x 2^64 = sum S(acc - accPaid) + rem` holds through Distribute and Settle, nothing is minted
  or burned (supply exact through `unsettled`), and the withdrawal check/apply parity holds (a Settle
  earlier in the block moves exactly floor(S x d / 2^64)).
  Numeric example: A = 3, B = 4, amount 100 per block, perMille 200, 7 blocks.
  - Today: A gets 7 x 34 = 238, B 7 x 45 = 315, the operator 7 x 21 = 147.
  - 3F: 2^64 mod 7 = 2, so rem goes 6, 5, 4, ... and after 7 blocks acc = 80 x 2^64 exactly. A gets
    240, B 320, the operator 140.
  - Both sum to 700. A and B are within "today's + K", and the operator loses its 1 unit of dust per
    block (D9).

  Zero-amount pays are item 2.
- **VALS today has no staker address list** (`rpc/server/server.go:1573-1631`): section 16's "the address
  list is replaced" rests on a misreading. It is harmless, but `VALS` consumers need no change for it.
- **The engine's tags are distinct** (2D uses 0x00-0x05, `core/stateDB/smt.go:41-50`; native uses
  0x06-0x08), and nothing in the design touches the EVM leaf/record formulas.
