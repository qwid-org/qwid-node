# Staking in the QWIDChain wallet - Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A QWD holder sees every delegated account with what the chain knows about it, stakes, unstakes and withdraws rewards from the phone, keys on the phone.

**Architecture:** `cmd/api` gains two read routes (validators with statistics from its index, an account's staking positions) and one refusal reason; its index stores each block's reward share and embedded attestations. `mobile/core` builds three more transaction shapes, pinned to the node's code by parity tests. The Flutter app reuses its planner, tracker and confirm screen with an operation kind.

**Tech Stack:** Go 1.26 (`unset GOROOT; export PATH=/usr/local/go/bin:$PATH`), SQLite index, gomobile, Flutter 3.50 (`. mobile/build/env.sh`).

**Spec:** `docs/superpowers/specs/2026-12-13-mobile-staking-design.md`

## Global Constraints

- No change to the node or the protocol: nothing outside `cmd/api/`, `mobile/`, `docs/`, `CLAUDE.md` is edited.
- `mobile/core` imports no node package but `crypto/oqs` and `crypto/blake2b` (`guard_test.go`).
- Amounts are int64 base units; JSON carries them as decimal strings. No float reaches a reply (`VALS` `totalStaked` is a float: never passed on unflagged).
- Delegated account ids 1..255; reward account of n is n+256. Recipient bytes: big-endian uint16 id, then 18 zero bytes.
- Stake: amount > 0 to n. Unstake: amount < 0 to n. Reward withdrawal: amount < 0 to n+256. OptData empty, no lock, `DelegatedAccountForLocking` = delegated account 1, `MultiSignTx` zero. Gas 30,000.
- Pacing 36 blocks (`common.MinNumberOfBlocksInStake`) for stake and unstake only; withdrawals are not paced and may be partial.
- Statistics window: 1,000 blocks below the indexed height; reward share over the account's last up to 50 produced blocks in it.
- Every user-visible app text lives in `lib/l10n/app_en.arb` (`test/l10n_test.dart`); core and API errors are codes.
- The app says attestations "included", never "paid"; the operator share is "in its recent blocks".
- Commits: `ST-<n> <text>`, named paths only (never `git add -A`), ending `Co-Authored-By: Claude Fable 5.2 <noreply@anthropic.com>`.

## Review Focus

1. An unstake or withdrawal while the liquid balance is 0: must quote and send (the fee comes out of what is released), never "insufficient funds".
2. A second stake/unstake on a position while the first is unresolved (or unanswered): must not be signed; a withdrawal on the same account may be.
3. Index roll-back across a block with attestations: the statistics must not count the removed block.
4. A stored `PendingSend` of the shipped app (no kind, no position) must still load.
5. `/v1/validators` when a `STKR` page fails mid-sum: 503, never a partial total presented as exact.

---

### Task 1: Node client reads staking

**Files:** Modify `cmd/api/node/node.go`, `cmd/api/node/rpc.go`, `cmd/api/node/fake.go`; Test `cmd/api/node/node_test.go`.

**Interfaces - Produces** (added to `node.Node`):
```go
type Validator struct {
    ID                  int
    Address, Operator   [20]byte   // Operator zero: none
    PendingOperator     [20]byte
    HasPending          bool
    PendingFrom         int64
    TotalText           string     // VALS decimal QWD text, as sent
    Stakers             int
}
type Staker struct{ Address [20]byte; Stake int64 }
Validators() ([]Validator, error)                                   // VALS
Positions(addr [20]byte) ([]account.Position, error)                // ACCS, account.DecodePositions
Stakers(id int, after [20]byte, limit int) (rows []Staker, more bool, err error) // STKR, account.DecodeStakers
```
Fake: `SetValidators([]Validator)`, `SetPositions(addr, []account.Position)`, `SetStakers(id int, rows []Staker)` (pages by address order, honours limit), `FailNext`/`FailAt` for `"Validators"`, `"Positions"`, `"Stakers"`.

- [ ] Step 1: tests `TestParseValidators` (a VALS JSON with one pending operator, one without; `TotalText` equals the JSON number's literal text, read with `json.Number`), `TestParseValidatorsRefusesGarbage` (non-JSON, an error text → `noAnswer`), `TestPositionsDecodes` (bytes from `account.EncodePositions` round-trip), `TestStakersPages` (fake with 450 rows, limit 200 → 200/200/50, `more` false on the last).
- [ ] Step 2: run `go test ./cmd/api/node/ -run 'Validators|Positions|Stakers'` → FAIL (undefined).
- [ ] Step 3: implement; the builder reads `rpc/server/server.go` `handleVALS`, `handleSTKR` and `account/replies.go` for the exact layouts and uses package `account`'s decoders, never its own.
- [ ] Step 4: run → PASS; `go test ./cmd/api/...` → ok.
- [ ] Step 5: commit `ST-1 API node client: validators, positions, stakers`.

### Task 2: Index stores reward share and attestations; statistics

**Files:** Modify `cmd/api/index/store.go`, `sqlite.go`, `follow.go`; Test `sqlite_test.go`, `follow_test.go`.

**Interfaces - Produces:**
```go
// BlockRow gains: RewardPerMille int16; Change gains: Attesters []int (distinct ids 1..255, ascending)
type ValidatorStats struct {
    Blocks, Attestations             int
    LastBlockHeight, LastBlockTime   int64 // 0: none in the window
    LastAttestationHeight            int64
    ShareBlocks, ShareLast, ShareMin, ShareMax int // per mille; ShareBlocks 0: none
}
// Store gains:
Stats(window int64) (stats map[int]ValidatorStats, indexed int64, err error)
```
Schema: `blocks.reward_per_mille INTEGER NOT NULL`, `CREATE INDEX blocks_producer ON blocks (producer, height)`, `CREATE TABLE attestations (height INTEGER NOT NULL, account INTEGER NOT NULL, PRIMARY KEY (height, account))`, `CREATE INDEX attestations_account ON attestations (account, height)`; `schemaVersion = "2"`. `Rollback` deletes `attestations` above the target. The producer's id comes from the stored producer address (first two bytes, big-endian).

`readBlock` fills `Attesters` from `b.BaseBlock.Attestations`: each item decoded as the node decodes an embedded nonce (the builder finds the decoder `blocks/attestations.go` uses), id = `common.GetIDFromDelegatedAccountAddress(recipient)`, kept when 1..255; an item that does not decode is skipped (the block is on the chain; the index is not a validator).

- [ ] Step 1: tests - `TestSchemaV1Refused` (a file with meta version "1" → the existing "start with a new index file" error); `TestStatsCountsWindow` (blocks 1..1200, account 1 produces even heights with share 200 then 300 for the last 10, account 2 attests in heights 1100..1150 and twice in one block's Attesters input deduplicated: Stats(1000) at indexed 1200 → account 1 Blocks 500, ShareBlocks 50, ShareLast 300, ShareMin 200... exact values computed in the test from its own loop; account 2 Attestations 51, LastAttestationHeight 1150); `TestStatsAfterRollback` (rollback to 1100 → account 2 Attestations 1, LastAttestationHeight 1100) [Review Focus 3]; `TestFollowRecordsShareAndAttesters` (fake node block with `RewardPercentage` 250 and two attestation nonces → row and table).
- [ ] Step 2: run `go test ./cmd/api/index/ -run 'Stats|SchemaV1|FollowRecords'` → FAIL.
- [ ] Step 3: implement. Stats is at most three grouped queries over `height > indexed-window`.
- [ ] Step 4: run → PASS; `go test ./cmd/api/...` → ok (fix the fake's block maker to carry a share and attestations: `Fake.AddBlockWith(share int16, attesters []int, txs...)`).
- [ ] Step 5: commit `ST-2 API index: reward share, attestations, validator statistics`.

### Task 3: Routes `/v1/validators`, `/v1/accounts/{address}/staking`, reason `stake_rule`

**Files:** Create `cmd/api/httpapi/staking.go`, `staking_test.go`; Modify `network.go` (routes), `transactions.go` (refusals), `server.go` (`Config.MinStake int64`, 0 = unknown), `cmd/api/main.go` (`MinStake` from `-genesis` `min_staking_user`); `docs/api-v1.md`, `docs/api-runbook.md`.

**Interfaces - Produces (JSON):**
- `GET /v1/validators` → `{"height","indexedHeight","window":1000,"validators":[{"id","address","operator"("" none),"pendingOperator"?,"pendingOperatorFrom"?,"hasOperator","totalStaked","totalStakedApproximate","stakerCount","stats":{"blocksProduced","attestations","lastBlockHeight","lastBlockTime","lastAttestationHeight","rewardShare"?:{"blocks","last","min","max"}}}]}`. `totalStaked`: sum of `Stakers` pages of 200 while `stakerCount <= 10000`, else `TotalText` converted with `common.ParseUnits(text, 8)` (builder: confirm the helper; a text it refuses → 503) and `totalStakedApproximate` true. Cached for one block interval (10 s when unknown) behind one mutex; a failed build is not cached. Height: `Tip()` before and after; a changed sequence retries up to 3 times, then 503.
- `GET /v1/accounts/{address}/staking` → `{"height","pacingBlocks":36,"minStake"?,"positions":[{"id","address","staked","withdrawable","locked","lastStakeHeight","nextChangeAt","operational","locks":[{"amount","releasePerBlock","height","sender"}]}]}`; `withdrawable` = entry rewards + accrued; `nextChangeAt` = lastStakeHeight + 36, 0 when lastStakeHeight is 0; zero-stake positions included.
- Refusal: node text containing `does not allow this stake change` → reason `stake_rule` (builder confirms the node's exact text in `services/transactionServices/onmessage.go`).

- [ ] Step 1: tests - `TestValidatorsListsExactTotals` (fake: 2 validators, stakers summing to known totals, stats from a filled store → exact strings, `totalStakedApproximate` false); `TestValidatorsApproximateAboveCap` (stakerCount 10001, TotalText "1234567.5" → "123456750000000", flag true, no Stakers call); `TestValidatorsStakerPageFailureIs503` [Review Focus 5]; `TestValidatorsCachedForOneInterval` (two requests, one `Validators` call); `TestStakingPositions` (staked 2000e8, rewards 3 + accrued 4 → "7", last 100 → nextChangeAt 136; a zero-stake entry present); `TestStakingMinStakeOnlyWithGenesis`; `TestStakingNodeDownIs503`; `TestStakeRuleReason`.
- [ ] Step 2: run `go test ./cmd/api/httpapi/ -run 'Validators|Staking|StakeRule'` → FAIL.
- [ ] Step 3: implement; both routes are class "read".
- [ ] Step 4: run → PASS; `go test ./cmd/api/...` → ok; `go build ./...`.
- [ ] Step 5: docs: both routes with one example each, the attestation and share caveats, `stake_rule`, the new index version in the runbook. Commit `ST-3 API: validators and staking positions`.

### Task 4: Core builds stake, unstake, reward withdrawal

**Files:** Modify `mobile/core/tx.go`, `selftest.go`, `testdata/` vectors, `mobile/bind/bind.go`, `mobile/cmd/qwidcore/main.go`; Test `mobile/core/parity_tx_test.go`, `vectors_test.go`, `mobile/bind/bind_test.go`.

**Interfaces - Produces:**
```go
// core; amount > 0 always, the core writes the sign. Codes: "stake_account_range", "amount_range" (amount <= 0 or >= 1<<62)
func (w *Wallet) Stake(n int, amount, gasPrice, height, sendingTime, nonce int64) (*Tx, error)
func (w *Wallet) Unstake(n int, amount, gasPrice, height, sendingTime, nonce int64) (*Tx, error)
func (w *Wallet) WithdrawRewards(n int, amount, gasPrice, height, sendingTime, nonce int64) (*Tx, error)
func DelegatedAddress(n int) [20]byte   // n 1..511
// bind
func (w *Wallet) BuildStake(n int, amount, gasPrice, height, sendingTime, nonce int64) (*SignedTx, error)
func (w *Wallet) BuildUnstake(...same...)    func (w *Wallet) BuildWithdraw(...same...)
```
Fee of each = `TransferFee(gasPrice)`. `qwidcore stake|unstake|withdraw -account n -amount <text>` beside its transfer command, same flags.

- [ ] Step 1: parity tests, each for the primary live and the primary paused: `TestStakeMatchesNode`, `TestUnstakeMatchesNode`, `TestWithdrawMatchesNode` - build the same transaction with `transactionsDefinition` (recipient `common.GetDelegatedAccountAddress`, `DelegatedAccountForLocking` account 1, as `cmd/website/handlers/staking_handlers.go` does), compare with `sameButSignature`, require `Verify` under the node's code, `MinGasUsage() == 30000`, `blocks.IsStakingTx` true, `blocks.ApprovalShapeRefusal` nil, and `StakePosition()` = n (stake, unstake) / n+256 (withdrawal). `TestStakeRefusals` (n 0, 256, amount 0, -1, 1<<62). `TestTransferStillRefusesDelegatedRecipient`.
- [ ] Step 2: run `go test ./mobile/core/ -run 'Stake|Unstake|Withdraw'` → FAIL.
- [ ] Step 3: implement on `build`; add one vector per shape (regenerate the embedded vectors the way `vectors_test.go` documents) and replay them in `SelfTest`.
- [ ] Step 4: `go test ./mobile/...` → ok; `go run ./mobile/cmd/qwidcore selftest` → ok.
- [ ] Step 5: commit `ST-4 Mobile core: stake, unstake, reward withdrawal`.

### Task 5: End to end on three real nodes

**Files:** Modify `cmd/api/e2e/run.sh`, `cmd/api/e2e/README.md`.

- [ ] Step 1: add section g (after the phone-wallet section, reusing its funded, opened wallet; fund it with 1,100 QWD more): wait for height >= 36; `qwidcore stake -account 1 -amount 1000` posted through the API; checks: status confirmed; `/v1/accounts/<a>/staking` shows id 1 staked "100000000000"; history row kind `staking`; `/v1/validators` lists id 1 with `blocksProduced` > 0 and a `rewardShare`; a second stake at once → refused with `stake_rule`; after 36 blocks and a block of account 1: `withdrawable` > 0, withdraw it all (confirmed, balance up by it less the fee), unstake 1000 (confirmed, staked "0", balance back less fees).
- [ ] Step 2: run `cmd/api/e2e/run.sh` → every check passes (record the counts). If the harness cannot run here, say so in the ledger and the final message; do not mark it passed.
- [ ] Step 3: commit `ST-5 e2e: staking through the API from the phone core`.

### Task 6: App reads staking and reaches the core

**Files:** Modify `mobile/app/lib/api/models.dart`, `api_client.dart`, `lib/core/qwid_core.dart`, `android/app/src/main/kotlin/org/qwid/qwidchain/MainActivity.kt`, `test/fakes.dart`; Test `test/api_client_test.dart`.

**Interfaces - Produces:**
```dart
class ValidatorInfo { int id; String address, operator; bool hasOperator, totalApproximate; int totalStaked, stakerCount, blocksProduced, attestations, lastBlockHeight, lastBlockTime, lastAttestationHeight; int? shareLast, shareMin, shareMax, shareBlocks; String? pendingOperator; int? pendingOperatorFrom; }
class ValidatorList { int height, indexedHeight, window; List<ValidatorInfo> validators; }
class StakePosition { int id, staked, withdrawable, locked, lastStakeHeight, nextChangeAt; bool operational; }
class StakingInfo { int height, pacingBlocks; int? minStake; List<StakePosition> positions; }
Future<ValidatorList> validators();           Future<StakingInfo> staking(String address);
enum StakeKind { stake, unstake, withdraw }
Future<SignedTx> buildStakeOp({required StakeKind kind, required int account, required int amount, required int gasPrice, required int height, required int sendingTime, required int nonce});
```
Parsing is strict as for `/keys` (a missing or wrongly typed field throws `ApiException('bad_reply')`); amounts parse from strings with `int.parse`. `FakeCore.buildStakeOp` records its calls; `FakeApi` gets `validatorList`, `stakingInfo` and counters.

- [ ] Step 1: tests `validators parses`, `validators refuses a float total`, `staking parses, minStake optional`, `staking refuses a missing field`.
- [ ] Step 2: `flutter test test/api_client_test.dart` → FAIL. Step 3: implement (Kotlin: methods `buildStake`, `buildUnstake`, `buildWithdraw` on the channel). Step 4: `flutter test && flutter analyze` → all pass, no issues; `mobile/build/bind-android.sh` and `flutter build apk --debug` → built.
- [ ] Step 5: commit `ST-6 App: staking reads and core calls`.

### Task 7: App logic - plan, track, send a staking operation

**Files:** Modify `lib/wallet/send_planner.dart`, `pending_store.dart`, `send_tracker.dart`, `session.dart`; Test `test/send_planner_test.dart`, `send_tracker_test.dart`, `session_test.dart`.

**Interfaces - Produces:**
```dart
// pending_store: PendingSend gains String kind ('transfer' default; 'opening' as today; 'stake','unstake','withdraw') and int? account; fromJson defaults both
// send_tracker
bool blocksStakeOp(StakeKind kind, int account);   // unresolved stake|unstake on account blocks stake|unstake; withdraw blocks withdraw
Future<PendingSend> start({... , String kind = 'transfer', int? account});   // the check runs inside the serialised start, as today
// send_planner
SendPlan planStakeOp({required StakeKind kind, required int amount, required int fee, required int openingFee, required AccountInfo acct, required KeyState keys, required WalletInfo wallet, required StakePosition? position, required StakingInfo staking, required int nextHeight});
// CannotSend reasons added: 'stake_minimum', 'stake_paced', 'unstake_remainder', 'unstake_locked', 'withdraw_too_much', 'no_position'
// session
StakingInfo? staking;  ValidatorList? validators;  Future<void> refreshStaking();
Future<Quote> quoteStakeOp(StakeKind kind, int account, String amountText);   // Quote gains kind, account, and StakeQuoteNote? (nextChangeAt)
Future<PendingSend> sendStakeOp(Quote q, String reason);
```
Rules of `planStakeOp` (node rules, Global Constraints): stake - amount >= minStake when known, position paced (`nextHeight < nextChangeAt`) → `stake_paced`, balance >= amount + fee (+ openingFee when unopened: same two-step path as a transfer); unstake - needs a position, paced likewise, amount <= staked - locked else `unstake_locked`, remainder 0 or >= minStake (when known and not `operational`; an `operational` position allows only a full unstake) else `unstake_remainder`, balance + amount >= fee; withdraw - amount <= withdrawable else `withdraw_too_much`, balance + amount >= fee, not paced. `Session.available` subtracts `max(0, signedAmount + fee)` per unresolved send (signed: negative for unstake and withdraw).

- [ ] Step 1: tests - planner: one per rule above plus `unstake with zero balance pays its fee from the release` and `withdraw with zero balance` [Review Focus 1], `stake from an unopened account is OpenThenSend`; tracker: `second stake on an account is refused while the first is unresolved`, `withdraw is allowed beside a pending stake`, `unstake after an unanswered stake is refused` [Review Focus 2], `a record without kind loads as a transfer` [Review Focus 4]; session: `available ignores a pending unstake's release`, `sendStakeOp builds with the fake core and tracks kind and account`, `a stake_rule refusal surfaces its code`.
- [ ] Step 2: `flutter test` → the new tests FAIL. Step 3: implement. Step 4: `flutter test && flutter analyze` → pass, no issues.
- [ ] Step 5: commit `ST-7 App: staking plan, tracking and send`.

### Task 8: Screens and texts

**Files:** Create `lib/screens/staking.dart` (positions + entry), `validators.dart` (list, detail), `stake_form.dart`; Modify `home.dart` (entry `Key('staking')`), `confirm_send.dart` (kind-aware rows), `tx_detail.dart`, `history.dart` (labels), `lib/l10n/app_en.arb`, `error_texts.dart`; Test `test/screens/staking_test.dart`, `home_test.dart`, `l10n_test.dart`.

Keys: `staking`, `positions`, `position-<id>`, `validators`, `validator-<id>`, `validator-search`, `stats-blocks`, `stats-attestations`, `stats-share`, `stake-action`, `unstake-action`, `withdraw-action`, `stake-amount`, `stake-max`, `stake-review`, `stake-note`. The list is sorted by total stake, descending; search filters by id. Detail shows blocks produced and attestations included "in the last 1,000 blocks", the share as "Operator share in its recent blocks: 20%" (range when min != max), "No blocks produced in the last 1,000 blocks" / "No operator", the approximate-total mark. Fixed notes (ARB): rewards are shared from the block the stake lands in; what an account earns depends on its blocks and attestations; the share is history and can change; a stake can be changed again 36 blocks (about 6 minutes) after the last change. A paced position shows "from block N (in about M min)". History and detail label kind `staking` as Staked / Unstaked / Rewards withdrawn (sign and recipient id >= 256). New refusal and reason texts in `error_texts.dart` with entries in `knownRefusalReasons`.

- [ ] Step 1: widget tests - `home opens staking`; `validators sorted by stake, search by id`; `detail shows blocks, attestations and the share caveat`; `detail of an account that produced nothing`; `stake form refuses below the minimum with its text`; `paced position shows the block and disables unstake, withdraw stays enabled`; `confirm shows the account, amount, fee and total; unstake total is the fee only`; `history labels a staking row`; l10n test still passes (no literal text in the new screens - add them to its file list).
- [ ] Step 2: `flutter test` → new tests FAIL. Step 3: implement in the app's existing look (`Panel`, `Plate`, `Eyebrow`). Step 4: `flutter test && flutter analyze` → pass, no issues.
- [ ] Step 5: commit `ST-8 App: staking screens`.

### Task 9: On the device, documentation

**Files:** Modify `mobile/app/integration_test/device_test.dart`, `docs/mobile-wallet.md`, `CLAUDE.md` (the `cmd/api` and mobile lines: routes, index version), `docs/api-runbook.md` if not done.

- [ ] Step 1: device test `staking transactions build on the device and their fee equals the quote` (stake, unstake, withdraw for account 1 through the real core; fee == `transferFee`; the validators list loads from the local API). Reads only - nothing is submitted.
- [ ] Step 2: `mobile/build/device-test.sh` → all pass (needs the local API rebuilt from this branch and its index rebuilt: the builder starts its own API on another port and a scratch `-db` if the owner's instance on 8091 is still the old build; it never stops the owner's process).
- [ ] Step 3: docs: what staking does in the app, its rules and limits (spec "Known limits"), the index rebuild after upgrading `cmd/api`.
- [ ] Step 4: `go build ./... && go test ./cmd/api/... ./mobile/...`, `flutter test && flutter analyze` → all green. Commit `ST-9 Staking: device test, documentation`.
