# Staking in the QWIDChain wallet - design

Status: draft for the owner's approval (2026-12-13); builder check done.
Builds on: docs/superpowers/specs/2026-12-13-mobile-wallet-design.md,
docs/superpowers/specs/2026-12-13-public-api-design.md, docs/mobile-wallet.md,
docs/api-v1.md.

## Intent

A holder of QWD can, from the phone and with keys that never leave it: see
every delegated account (validator) with the facts the chain has about it,
stake into one of their choice, see their positions and rewards, withdraw
rewards, and unstake. Staking is the main reason to hold QWD for longer; today
it needs a node on the same machine (web UI, Qt) or the custodial website.

## Goals

- The full list of delegated accounts, no recommendation: the user chooses
  (owner, 2026-12-13).
- Per account, what a person needs to choose: total stake, number of stakers,
  operator, whether it can produce, how many of the recent blocks it produced
  and when the last one, and the operator's reward share IN ITS RECENT BLOCKS.
- Stake, unstake, withdraw rewards; each shows its fee and the rule that
  applies before the phone's lock check signs it.
- The same no-double-payment rules as for a transfer.

## Non-goals

- Locked stake with a release schedule (vesting grants), staking for another
  address, "intend to be an operator" (OptData non-empty). The core never
  builds them.
- A staking-event history view (`SHIS`); staking transactions already appear
  in the account history.
- Recommendations, rankings by "quality", yield forecasts (APY). The app shows
  facts of the chain, not predictions.
- Auto-compounding, notifications.
- Any change to the node or the protocol.

## Anti-goals

- A number shown as a promise: the operator's share is whatever the producer
  writes into each block header (0..500 per mille) and can change with the
  next block. It is always labelled as "in its recent blocks".
- A stake the user cannot get back for a reason the app did not say before
  signing (pacing, minimum left, locked remainder).
- Amounts as floats anywhere (the node's `VALS` reply carries `totalStaked` as
  a float: the API must not pass it on).

## Constraints (from the node, consensus)

- A staking transaction is an ordinary transaction whose recipient is a
  delegated account address (`common.GetDelegatedAccountAddress(n)`):
  n in 1..255 with a positive amount stakes, with a negative amount unstakes;
  n + 256 (256..511 are the reward accounts) with a negative amount withdraws
  rewards of delegated account n. OptData empty (non-empty means "operator"),
  no lock, no policy fields, no `MultiSignTx`.
- Minimum: a stake transaction's amount is at least `MinStakingUser`
  (1,000 QWD); after an unstake the position holds 0 or at least that much.
- Pacing: an own stake or unstake on a position is refused until
  `MinNumberOfBlocksInStake` (36 blocks, ~6 min) after the position's last own
  stake change. The pool holds one own operation per position and one
  withdrawal per reward account at a time.
- A staker shares rewards from the block its stake lands in. Only the
  ACCOUNT's eligibility and attestation weight wait 36 blocks for a deposit.
- A reward withdrawal is not paced and may be partial. A first-ever stake is
  not paced (but every stake is refused below chain height 36).
- The operator's share (`RewardPercentage`, in the block body) applies to a
  produced block's reward only; attestation pay has no operator cut.
- A withdrawal is at most `Withdrawable` (settled + accrued) of the position.
- The fee is gas price x gas as for a transfer (no EVM); an unstake or a
  withdrawal may pay its fee out of what it releases (node rule: fee + amount
  against the running balance).
- The sender must be an opened account (spare rule); an escrow or multisig
  account is outside the app, as today.
- No-wallet node RPCs give the reads: `VALS` (accounts, operator, pending
  operator), `ACCS` (a staker's positions: staked, rewards, locks, last stake
  height), `STAK`, `STAT`.

## Approaches

1. **Node reads through the API plus validator statistics from the API's
   index (chosen by the owner).** The index already reads every block; it
   additionally stores each block's `RewardPercentage` and answers, per
   delegated account, blocks produced in a recent window, the last block and
   the reward share of its recent blocks.
2. Node reads only. Least work; the user would choose without knowing whether
   an account produces or what its operator takes. Rejected: those two decide
   whether a staker earns anything.
3. The phone computes statistics from blocks. Rejected: hundreds of requests
   per screen.

## Parts

### cmd/api

- Index (owner, 2026-12-13: count attestations too): a table
  `attestations(height, account)` with one row per delegated account whose
  attestation a block embeds (the account as the node derives it from the
  embedded nonce; duplicates of one account in a block count once), deleted
  with its block on a roll-back. `attestations` in the statistics is the
  number of blocks of the window that embed one of the account. It counts
  EMBEDDED attestations: whether each was paid (the node's counting set)
  is not re-derived, and the docs and the app say "included", not "paid".
- Index: `blocks` gains `reward_per_mille INTEGER` (the block body's
  `RewardPercentage`); `producer` is already stored; an index on
  `(producer, height)` is added. `schemaVersion` becomes "2": an older index
  is refused at start by the existing check ("start with a new index file";
  the chain is re-indexed in minutes).
- `GET /v1/validators`: every delegated account that holds stake (the node's
  `VALS` rule; an empty id can still be staked into by number), ascending by id:
  `{"id","address","operator","pendingOperator","pendingOperatorFrom",
    "totalStaked" (base-unit string),"totalStakedApproximate" (bool),
    "stakerCount","hasOperator",
    "stats":{"window":1000,"blocksProduced","attestations","lastAttestationHeight","lastBlockHeight","lastBlockTime",
             "rewardShare":{"blocks":n,"last","min","max"}}}`
  `rewardShare` is in per mille over the account's last up to 50 blocks inside
  the window; absent when it produced none. `stats` come from the index and
  carry `indexedHeight`; the rest is the node's view at `height`. Cached for
  one block interval. `totalStaked` is the sum of the account's `STKR` pages
  (exact); past a page cap (builder's call, e.g. 50 pages = 10,000 stakers)
  it is the `VALS` decimal text converted, flagged approximate - `VALS` has
  no integer (builder check; author's call). There is no "eligible" flag:
  no RPC exposes top-128 rank, matured stake or the node minimum, so the
  app shows what the account DID (blocks, attestations - owner question
  below), not a guess of what it may do. Roll-back of the index (fork) needs nothing new: the
  statistics are queries over the indexed blocks.
- `GET /v1/accounts/{address}/staking`:
  `{"height","positions":[{"id","staked","withdrawable","locked",
    "lastStakeHeight","nextChangeAt","operational","locks":[{"amount","releasePerBlock",
    "height","sender"}]}],"minStake","pacingBlocks"}` - amounts base-unit
  strings; `nextChangeAt` = lastStakeHeight + pacing (the first height an own
  stake change is accepted). 503 when the node does not answer; never an
  empty list for an unreadable reply.
- `pacingBlocks` is the compiled protocol constant. `minStake` is a genesis
  value no RPC exposes: served only when the API runs with `-genesis`
  (as block interval and max gas price already are), otherwise absent and
  the app skips its own minimum check, leaving it to the node (author's
  call). Heights come from `TIPS` read before and after, as other reads.
  Zero-stake positions are returned (they carry rewards and pacing).
- Submission: the node's staking refusal maps to a new reason `stake_rule`
  (pacing, minimum or an operation already pooled - the node does not say
  which).
- Limits: both routes count as reads. docs/api-v1.md and the runbook follow.

### mobile/core, mobile/bind, qwidcore

- `Stake(n, amount)`, `Unstake(n, amount)`, `WithdrawRewards(n, amount)` on
  the wallet: amount positive in the API of the core; the core writes the
  sign and builds the recipient from n (the transfer's `RecipientRefusal`
  stays). `DelegatedAccountForLocking` is delegated account 1, as the
  website and web UI write it. Amounts at or above 2^62 are `amount_range`. Refusals as codes: `stake_account_range` (n outside 1..255),
  `amount_range`. Gas as a transfer's.
- Parity tests against `transactionsDefinition` (bytes, hash, gas, fee,
  signature verifies with `wallet.Verify`) and acceptance by the node's own
  rule (`blocks.StakingRefusal` or the narrowest node function that judges the
  shape), for both the primary live and the primary paused.
- Vectors and self-test extended; `qwidcore stake|unstake|withdraw`.

### mobile/app

- A "Staking" entry on the home screen. Screens: my positions (staked,
  rewards, next change possible at), the list of delegated accounts (sorted by
  total stake, descending; search by id), an account's detail with the
  statistics and their caveat, stake / unstake / withdraw forms, the shared
  confirm screen.
- History rows of kind `staking` are labelled stake / unstake / reward
  withdrawal (by sign and recipient id); today they would read "Opening".
- The send machinery is reused: `planSend` gets an operation kind; an
  unopened account is activated first (same two-step flow); `SendTracker`
  records carry the kind and the position (optional fields, so stored
  records of the shipped app still load); `available` subtracts
  max(0, amount + fee), as the node's pool does; a stake or unstake blocks
  a stake or unstake on the same account, a withdrawal a withdrawal; while an operation on a position
  is unresolved a second one on it is not signed (the node's pool rule and
  the no-double-payment rule at once).
- Rules checked before signing, each with its text (the node stays the
  authority; a refusal by the node is shown with its reason):
  amount >= minStake; unstake leaves 0 or >= minStake and at most
  staked - locked; withdrawal <= withdrawable; height >= nextChangeAt for a
  stake change (the screen says from which block, and roughly when);
  balance covers amount + fee (stake) or fee less what is released.
- Texts: all in app_en.arb. Fixed notes: rewards are shared from the block the stake lands in; what an account earns
  depends on its blocks and attestations; the operator's
  share shown is history and can change; unstaking is possible again 36
  blocks after the last change.

### End to end

`cmd/api/e2e/run.sh` gains a section: the phone wallet (desktop core) is
funded, stakes 1,000 QWD into delegated account 1, the API shows the position
and the account's statistics, after the pacing period it withdraws a reward
and unstakes everything, balances agree with fees. The on-device test builds
the three transactions and compares fees with the app's quote.

## Left to the builder

- Which node reply gives exact integers for an account's total stake and
  staker count (not the float in `VALS`), and the exact layout of `ACCS`
  (package `account` owns the decoders).
- Whether "eligible" is best taken from `VALS`'s `isOperational` or needs the
  node minimum / top-128 rule; it must mean "the node would accept its block".
- Index queries and their cost at 10^6 blocks (an index on producer, height).
- Screen layout within the app's existing look.

## Known limits (to be written into the docs)

- An attestation counted here was embedded in a block; one the node did not
  count (second-signature rule, paused primary) was embedded and not paid.
- The reward share and "blocks produced" are history of the indexed chain;
  an account that never produced shows none.
- The API is trusted for the list and the statistics, as for balances; it
  cannot make the wallet stake into another account than the one shown on the
  confirm screen.
- Rewards withdrawn or stake released arrive as balance, not as a "deposit"
  event of the exchange feed (unchanged API behaviour).
