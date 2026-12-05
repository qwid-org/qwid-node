# QWD Sale Contract Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** New users buy QWD from the QWID Foundation with ETH or USDC through an Ethereum sale contract; a Foundation bot delivers QWD from a 2-day escrow hot account.

**Architecture:** A non-upgradeable Solidity contract `QwidSale` holds each payment until the bot confirms delivery (or the buyer/owner refunds). A Go bot `cmd/saleBot` follows finalized `Purchased` events, accepts, delivers QWD with one signed escrow transfer per purchase (stored before broadcast, never re-signed), and confirms once the transfer has settled. The website gets a "Buy QWD" view (static JS, the user's own Ethereum wallet) and an optional voucher endpoint for the KYC gate. No QWID node/consensus change.

**Tech Stack:** Solidity ^0.8.24 + Foundry (forge, OpenZeppelin v5: `SafeERC20`, `Ownable2Step`, `ReentrancyGuard`, `EIP712`, `ECDSA`, `Pausable`); Chainlink `AggregatorV3Interface`; Go (repo toolchain) + `github.com/ethereum/go-ethereum` (ethclient, abigen bindings, `crypto`, `ethclient/simulated` for tests); vendored `ethers` v6 UMD in the website static dir.

**Spec:** `docs/superpowers/specs/2026-12-05-qwd-sale-contract-design.md`

## Global Constraints

- No change to QWID consensus, node, RPC server or transaction rules. The bot is a client only.
- Contract is not upgradeable and has no arbitrary withdraw: funds leave only to the buyer or to `treasury`.
- Roles: `owner` = Foundation Safe (`Ownable2Step`); `confirmer` = bot EOA (only `accept`, `confirm`, `reject`); `treasury` = Safe.
- Decimals: QWD 8 (int64 base units, must be <= 2^63-1), USDC 6, Chainlink ETH/USD 8, `priceUsd` = USD per 1 QWD with 8 decimals. Integer math, QWD out rounds down.
- `refundTimeout` = 24 h. `maxFeedAge` owner-set, default 3600 s.
- Escrow hot account delay = 17,280 blocks (2 days). Delivery fee via `transactionsDefinition.ApplyHoldFeeFromAccount`.
- One QWID transfer per purchase, no `OptData` (a plain transfer with OptData to a non-delegated recipient runs the EVM - `Transaction.runsEVM`). Link lives on Ethereum (`Confirmed(id, qwidTxHash)`).
- A signed delivery is persisted before broadcast and never re-signed; after signing, the only automatic exit is `confirm` (QWID transactions never expire).
- `confirm` only after DETS reports the delivery at location exactly `confirmed_db` (not `confirmed_db+escrow`, not `cancelled`) and N more QWID blocks.
- KYC gate off by default: `voucherSigner == address(0)` and `perAddressCapUsd == 0`.
- USDT is not supported. Commit messages use task identifiers (e.g. `SALE-1 ...`); never commit without the user's explicit OK.

## Review Focus

1. A purchase too small to buy one QWD base unit, or above `remainingQwd`, or whose QWD exceeds int64 - expect a revert, never a Pending purchase the bot cannot pay (Task 1).
2. A buyer's QWID address that is any fixed/special QWID address - zero or precompile, delegated staking (1..255), reward (256..511) or DEX-operation (>= 512) account, the DEX account, a recovery address, a registered DEX token, the hot account - expect the bot to `reject` (refund) while Pending, never deliver (Task 5).
3. Bot crash between signing and broadcasting, or between broadcast and store update - expect the same bytes re-broadcast on restart, never a second signature (Tasks 4, 6).
4. A Chainlink answer that is stale, zero or negative - expect ETH purchases to revert and USDC purchases to keep working (Task 1).
5. A delivery cancelled in escrow (by the Foundation, or a thief holding the hot key) - expect the bot to stop and alert, never `confirm`, never re-sign (Task 6).

---

### Task 1: `QwidSale` - pricing and purchases

**Files:**
- Create: `ethereum/sale/foundry.toml`, `ethereum/sale/src/QwidSale.sol`, `ethereum/sale/test/QwidSale.t.sol`, `ethereum/sale/test/mocks/MockFeed.sol`, `ethereum/sale/test/mocks/MockUSDC.sol`, `ethereum/sale/README.md` (build/test/deploy commands)
- Dependencies: `forge install OpenZeppelin/openzeppelin-contracts@v5.1.0 smartcontractkit/chainlink-brownie-contracts` into `ethereum/sale/lib`

**Interfaces:**
- Produces:
  - `constructor(address owner, address confirmer, address treasury, IERC20 usdc, AggregatorV3Interface ethUsdFeed, uint256 priceUsd)`
  - `enum Asset { ETH, USDC }`, `enum Status { None, Pending, Accepted, Confirmed, Refunded }`
  - `struct Purchase { address buyer; bytes20 qwid; Asset asset; uint256 amountPaid; uint64 qwdAmount; uint64 createdAt; Status status; }`
  - `function purchases(uint256 id) external view returns (Purchase memory)`; ids start at 1, `nextId`.
  - `function buyWithETH(bytes20 qwid, uint64 minQwd, bytes calldata voucher) external payable returns (uint256 id)`
  - `function buyWithUSDC(bytes20 qwid, uint256 usdcAmount, uint64 minQwd, bytes calldata voucher) external returns (uint256 id)` (the `voucher` is ignored until Task 3)
  - `function quoteETH(uint256 weiAmount) external view returns (uint64 qwd)`, `function quoteUSDC(uint256 usdcAmount) external view returns (uint64 qwd)`
  - `event Purchased(uint256 indexed id, address indexed buyer, bytes20 qwid, Asset asset, uint256 amountPaid, uint64 qwdAmount)`
  - owner setters: `setPrice(uint256)`, `setLimits(uint256 minUsd, uint256 maxUsd)`, `setRemainingQwd(uint64)`, `setMaxFeedAge(uint256)`, `setConfirmer(address)`, `setTreasury(address)`, `pause()`, `unpause()`
  - errors: `ZeroQwidAddress()`, `StaleFeed()`, `BadFeedAnswer()`, `OutsideLimits(uint256 usd)`, `Slippage(uint64 qwd, uint64 minQwd)`, `SoldOut(uint64 qwd, uint64 remaining)`, `ZeroQwd()`

- [ ] **Step 1: Write failing tests** in `QwidSale.t.sol` (feed answer 3000e8, price 0.10 USD = 1e7):
  - `test_quoteUSDC`: 100 USDC (100e6) -> `quoteUSDC == 1000e8`.
  - `test_quoteETH`: 1 ether -> USD 3000e8 -> `30000e8` QWD.
  - `test_buyWithETH_storesPendingAndEmits`: status Pending, `qwdAmount == 30000e8`, `remainingQwd` reduced, event matches, contract balance 1 ether.
  - `test_buyWithUSDC_pullsTokens`: after `approve`, contract USDC balance = amount.
  - `test_revert_staleFeed` (`updatedAt = block.timestamp - 3601`), `test_revert_nonPositiveFeed` (answer 0 and -1) - ETH only; `test_usdcWorksWithStaleFeed`.
  - `test_revert_zeroQwidAddress`, `test_revert_outsideLimits` (below min, above max), `test_revert_slippage` (minQwd one above quote), `test_revert_soldOut`, `test_revert_zeroQwd` (1 wei), `test_revert_whenPaused`.
- [ ] **Step 2:** `cd ethereum/sale && forge test` -> FAIL (contract missing).
- [ ] **Step 3: Implement.** USD value (8 dec): USDC `usdcAmount * 100`; ETH `wei * answer / 1e18`. `qwd = usd * 1e8 / priceUsd`, require `> 0` and `<= type(int64).max`. Order: whenNotPaused, qwid != 0, USD within limits, qwd >= minQwd, qwd <= remainingQwd, then effects, then (USDC) `safeTransferFrom`. `nonReentrant` on both buys.
- [ ] **Step 4:** `forge test` -> all PASS.
- [ ] **Step 5: Commit** `SALE-1 QwidSale pricing and purchases`.

### Task 2: `QwidSale` - settlement state machine

**Files:** Modify `ethereum/sale/src/QwidSale.sol`; Test `ethereum/sale/test/QwidSaleSettlement.t.sol`

**Interfaces:**
- Consumes: Task 1 storage, `Status`.
- Produces:
  - `accept(uint256 id)` (confirmer; Pending -> Accepted; require `block.timestamp < createdAt + REFUND_TIMEOUT`)
  - `confirm(uint256 id, bytes32 qwidTxHash)` (confirmer; Accepted -> Confirmed; `usedQwidTx[qwidTxHash]` must be false, then set; pay `treasury`)
  - `reject(uint256 id)` (confirmer; Pending only), `ownerRefund(uint256 id)` (owner; Pending or Accepted), `refund(uint256 id)` (buyer; Pending and `block.timestamp >= createdAt + REFUND_TIMEOUT`) - all -> Refunded, pay buyer, add `qwdAmount` back to `remainingQwd`
  - `uint256 public constant REFUND_TIMEOUT = 24 hours`
  - events `Accepted(uint256 indexed id)`, `Confirmed(uint256 indexed id, bytes32 qwidTxHash)`, `Refunded(uint256 indexed id, address indexed by)`
  - errors `BadStatus(Status)`, `TooLate()`, `TooEarly()`, `QwidTxReused(bytes32)`, `NotConfirmer()`
  - Payouts: ETH via `call` (revert on failure), USDC via `safeTransfer`. Settlement functions work while paused.

- [ ] **Step 1: Write failing tests:** happy path (buy -> accept -> confirm -> treasury got ETH/USDC, status Confirmed, event with hash); `test_accept_afterTimeout_reverts`; `test_buyerRefund_beforeTimeout_reverts`; `test_buyerRefund_afterTimeout`; `test_buyerRefund_afterAccept_reverts` (race closed); `test_reject_onlyPending`; `test_ownerRefund_accepted`; `test_confirm_reusedHash_reverts`; `test_roles` (stranger cannot accept/confirm/reject/ownerRefund; confirmer cannot ownerRefund or set anything); `test_refund_restoresRemaining`; `test_noPathPaysThirdParty` (fuzz: any caller, any id - balances only move to buyer or treasury); reentrancy test with a malicious buyer contract re-entering `refund`.
- [ ] **Step 2:** `forge test` -> new tests FAIL.
- [ ] **Step 3:** Implement as above (checks-effects-interactions, `nonReentrant`).
- [ ] **Step 4:** `forge test` -> PASS; `forge coverage` shows every branch of the settlement functions covered.
- [ ] **Step 5: Commit** `SALE-2 QwidSale settlement`.

### Task 3: `QwidSale` - optional KYC gate

**Files:** Modify `ethereum/sale/src/QwidSale.sol`; Test `ethereum/sale/test/QwidSaleGate.t.sol`

**Interfaces:**
- Produces:
  - `EIP712("QwidSale", "1")`; typehash `Voucher(address buyer,bytes20 qwid,uint256 maxUsd,uint64 expiry,uint256 nonce)`; voucher bytes = `abi.encode(uint256 maxUsd, uint64 expiry, uint256 nonce, bytes signature)`
  - `setVoucherSigner(address)`, `setPerAddressCapUsd(uint256)`; `mapping(uint256 => bool) usedVoucherNonce`; `mapping(address => uint256) boughtUsd` (incremented on buy, decremented on refund/reject)
  - errors `VoucherRequired()`, `BadVoucher()`, `VoucherExpired()`, `VoucherUsed()`, `VoucherAmount()`, `CapExceeded(uint256 bought, uint256 cap)`
  - Off-chain signers (Task 8) need exactly this domain and typehash.

- [ ] **Step 1: Failing tests:** gate off -> empty voucher accepted; gate on -> empty voucher `VoucherRequired`; wrong signer, other buyer, other qwid -> `BadVoucher`; expired; replayed nonce; purchase USD > maxUsd; cap off/on, cumulative across two buys, refund releases cap.
- [ ] **Step 2:** `forge test` -> FAIL. **Step 3:** implement (`ECDSA.recover` on `_hashTypedDataV4`). **Step 4:** `forge test` -> PASS.
- [ ] **Step 5: Commit** `SALE-3 QwidSale optional KYC gate`.

### Task 4: Bot store

**Files:** Create `cmd/saleBot/store/store.go`, `cmd/saleBot/store/store_test.go`

**Interfaces:**
- Produces:
  - `type State string` with `StateSeen`, `StateAccepted`, `StateSigned`, `StateSettled`, `StateConfirmed`, `StateRejected`, `StateHalted` (cancelled/voided delivery or unexpected state - needs a human)
  - `type Record struct { ID uint64; Buyer string; Qwid [20]byte; QwdAmount int64; CreatedAt int64; State State; QwidTxHash [32]byte; QwidTxBytes []byte; SettledHeight int64; Note string }`
  - `func Open(path string) (*Store, error)`; `(*Store) Get(id uint64) (Record, bool)`; `(*Store) Put(r Record) error` (durable when it returns); `(*Store) ByState(s State) []Record`; `(*Store) LastEthBlock() uint64`; `(*Store) SetLastEthBlock(uint64) error`
  - Format: one JSON file written to `path.tmp`, `fsync`, `rename`, `fsync` dir. No new dependency.

- [ ] **Step 1: Failing tests:** `TestPutGetRoundTrip`; `TestReopenKeepsRecords` (Put, reopen, Get); `TestTmpLeftoverIgnored` (a stray `path.tmp` does not corrupt `Open`); `TestByState`; `TestPutRejectsBackwardTransition` (e.g. Signed -> Accepted returns error; Signed record's `QwidTxBytes` can never be replaced).
- [ ] **Step 2:** `go test ./cmd/saleBot/store/` -> FAIL. **Step 3:** implement. **Step 4:** PASS.
- [ ] **Step 5: Commit** `SALE-4 saleBot store`.

### Task 5: Bot QWID side

**Files:** Create `cmd/saleBot/qwid/qwid.go`, `cmd/saleBot/qwid/qwid_test.go`

**Interfaces:**
- Consumes: `clientrpc.Call`, `wallet.SignRPCRequest` (LTKN needs the signed form), `transactionsDefinition`, `transactionServices.GenerateTransactionMsg`, `clientrpc.SubmitTransaction` (as in `cmd/website/handlers/transaction_handlers.go:300-365`).
- Produces:
  - `type Location int` = `LocUnknown | LocPending (pool_db, memory_main) | LocInEscrow (confirmed_db+escrow, memory_escrow) | LocSettled (confirmed_db) | LocVoided (cancelled, expired) | LocOther`
  - `func ParseDETSLocation(reply []byte) (Location, error)` - DETS 32-byte reply: `"TX" + len + location + tx bytes`; `"TX"` alone = `LocUnknown`.
  - `func RecipientRefusal(addr, hot common.Address, tokens map[common.Address]bool) string` - non-empty (reason) for every fixed/special QWID address a plain transfer must never go to:
    - the zero address and every address whose first 18 bytes are zero (EVM precompiles, e.g. the 0x100 price precompile);
    - any delegated-account address `account.IntDelegatedAccountFromAddress` accepts (2-byte big-endian n >= 1, then 18 zero bytes): n 1..255 = staking (a transfer would stake), 256..511 = reward withdrawal, >= 512 = DEX operations (`blocks/processTransaction.go:674,722,747`);
    - the DEX account `common.GetDexAccountAddress()` (0x0123456789012345678901234567890123456789);
    - the recovery addresses `common.IsRecoveryAddress` (Commit, Bind, Reveal: 0xFF..FF 'R' 'C'/'B'/'R');
    - every token contract registered for the DEX (`tokens`, from RPC `LTKN`, refreshed each step);
    - the hot sale account itself.
    Arbitrary EVM contract addresses that are not registered tokens cannot be detected through today's RPC; accepted residual risk (the buyer typed their own address; the website prefills the logged-in user's wallet address).
  - `type Client interface { Height() (int64, error); Balance(common.Address) (int64, error); Location(hash [32]byte) (Location, error); Broadcast(txBytes []byte) error; PendingFrom(common.Address) ([]PendingTx, error); Tokens() (map[common.Address]bool, error) }` with an RPC implementation (`STAT`, `DETS`, `TRAN`, `PEND`, `LTKN`).
  - `func BuildDelivery(w *wallet.Wallet, to common.Address, amount int64, height int64, senderAccount []byte) (hash [32]byte, txBytes []byte, err error)` - plain transfer, `OptData` nil, live scheme (`!common.IsPaused()`), hold fee applied, refused by `sendRefusalFor`-equivalent `wallet.SendRefusal`.

- [ ] **Step 1: Failing tests:** `TestParseDETSLocation` table for every string in `rpc/server/server.go` `txLocation` plus `cancelled`, `expired`, bare `"TX"`; `TestRecipientRefusal` table: zero, `0x...0100` precompile, delegated n = 1, 255, 256, 511, 512, 65535, `GetDexAccountAddress()`, each recovery address, a registered token, the hot address -> refused with a reason; an ordinary address and an address with n >= 1 but a non-zero tail -> ""; `TestBuildDeliveryHasNoOptDataAndHoldFee` (escrow sender account bytes with delay 17280 -> fee includes `common.HoldFee(17280)`, OptData empty, hash matches bytes).
- [ ] **Step 2:** `go test ./cmd/saleBot/qwid/` -> FAIL. **Step 3:** implement. **Step 4:** PASS.
- [ ] **Step 5: Commit** `SALE-5 saleBot QWID client`.

### Task 6: Bot Ethereum side and engine

**Files:**
- Create: `cmd/saleBot/eth/bindings.go` (abigen from `ethereum/sale/out/QwidSale.sol/QwidSale.json`; regenerate command in `ethereum/sale/README.md`), `cmd/saleBot/eth/eth.go`, `cmd/saleBot/engine/engine.go`, `cmd/saleBot/engine/engine_test.go`
- Modify: `go.mod`, `go.sum` (add go-ethereum)

**Interfaces:**
- Produces:
  - `eth.Chain interface { FinalizedPurchases(from, to uint64) ([]Purchase, uint64, error); Status(id uint64) (uint8, error); Accept(id uint64) error; Confirm(id uint64, qwidTx [32]byte) error; Reject(id uint64) error; Now() (int64, error) }` - `FinalizedPurchases` reads only up to the `finalized` block tag; writes wait for the receipt.
  - `engine.Config{ HotAddress common.Address; AcceptMargin time.Duration (default 4h); SettleConfirmations int64 (default 6) }`
  - `func (e *Engine) Step() error` - one pass, idempotent:
    1. ingest new finalized `Purchased` into store as Seen;
    2. Seen: `RecipientRefusal(qwid, hot, Tokens()) != ""` -> `Reject` -> Rejected (reason in `Note`); else accept only if `now < createdAt + 24h - AcceptMargin` and hot balance >= this + every Accepted/Signed not yet Settled; otherwise leave (alert once);
    3. Accepted: `BuildDelivery`, `Put` State Signed with hash+bytes, then `Broadcast`;
    4. Signed: `Location` - Pending/Unknown -> re-`Broadcast` same bytes; InEscrow -> wait; Settled -> record height, State Settled; Voided -> State Halted + alert;
    5. Settled: when QWID height >= SettledHeight + SettleConfirmations -> `Confirm` -> Confirmed;
    6. watchdog: every hot-account transfer in `PendingFrom` whose hash is not a stored delivery -> alert (no automatic action).
  - `type Alerter interface { Alert(msg string) }` (log implementation; channel left to builder).

- [ ] **Step 1: Failing tests** with fakes for `Chain` and `qwid.Client`:
  - `TestHappyPath` (Seen -> Accepted -> Signed -> Settled -> Confirmed after 6 blocks);
  - `TestCrashAfterPutBeforeBroadcast` (new Engine over same store re-broadcasts identical bytes, `BuildDelivery` not called again);
  - `TestNeverResignsWhenUnknown` (location Unknown for many steps -> same bytes re-broadcast, one signature total);
  - `TestRejectsDelegatedRecipient`; `TestDoesNotAcceptNearTimeout`; `TestDoesNotAcceptWithoutBalance` (counts outstanding deliveries);
  - `TestCancelledDeliveryHalts` (no Confirm, alert);
  - `TestWatchdogAlertsOnForeignTransfer`;
  - `TestConfirmWaitsForSettledNotEscrow` (InEscrow for long -> no Confirm).
- [ ] **Step 2:** `go test ./cmd/saleBot/...` -> FAIL. **Step 3:** implement. Add one `eth` test against `ethclient/simulated` with the compiled contract and a mock feed: buy, read via `FinalizedPurchases`, `Accept`, `Confirm`.
- [ ] **Step 4:** `go test ./cmd/saleBot/... && go build ./...` -> PASS.
- [ ] **Step 5: Commit** `SALE-6 saleBot engine`.

### Task 7: Bot entry point and runbook

**Files:** Create `cmd/saleBot/main.go`, `cmd/saleBot/config.go`, `cmd/saleBot/config_test.go`, `docs/sale-runbook.md`

**Interfaces:**
- Config flags/env: `-eth-rpc`, `-contract`, `-confirmer-key` (file, `0600` required), `-node` (QWID node IP, default 127.0.0.1), `-wallet` (number), `-store`, `-poll` (default 15s), `-accept-margin`, `-confirmations`; QWID wallet password read without echo (as `cmd/sendingTransaction`).
- Startup checks: hot account exists, is escrow with delay 17280, is open (has spare cover - `wallet.SendRefusal` returns "" for a transfer); confirmer address equals the contract's `confirmer()`.

- [ ] **Step 1: Failing tests** `TestConfigRejectsWorldReadableKey`, `TestConfigDefaults`. **Step 2:** FAIL. **Step 3:** implement main loop (`Step` every `-poll`, graceful SIGTERM). **Step 4:** PASS, `go build ./cmd/saleBot`.
- [ ] **Step 5:** Write `docs/sale-runbook.md`: hot-account setup (open account with spare commitment, set escrow delay 17280, fund from multisig), top-up, manual refund of an Accepted purchase (three cases from the spec: in escrow -> cancel (CNCL) then `ownerRefund`; never included -> move hot balance out first, then `ownerRefund`; settled -> no refund), watchdog alert response, price change and pause via Safe, confirmer key rotation (`setConfirmer`).
- [ ] **Step 6: Commit** `SALE-7 saleBot main and runbook`.

### Task 8: Website "Buy QWD"

**Files:**
- Create: `cmd/website/handlers/sale_handlers.go`, `cmd/website/handlers/sale_handlers_test.go`, `cmd/website/static/vendor/ethers.umd.min.js` (pinned v6, SRI hash noted in the README), `cmd/website/static/sale.js`
- Modify: `cmd/website/main.go` (routes), `cmd/website/static/index.html` (Buy QWD view), CSP in the static handler (allow `connect-src` to the configured Ethereum RPC only if the page needs it; the injected wallet needs none), `cmd/website/handlers/users.go` (`KycApproved bool` on the user record, default false, set by an admin by hand)

**Interfaces:**
- `GET /api/sale/config` (logged in) -> `{contract, chainId, usdc, qwidAddress, gateOn}` from env `SALE_CONTRACT`, `SALE_CHAIN_ID`, `SALE_USDC`; 503 when unset.
- `POST /api/sale/voucher {buyer, maxUsd}` (logged in, gate on, `KycApproved`) -> `{voucher}` = Task 3 encoding, `qwid` = the session's own address (never from the request), expiry now+1h, random 256-bit nonce; key from `SALE_VOUCHER_KEY_FILE`. 403 if not approved, 404 if gate off.
- `sale.js`: connect injected wallet, switch to `chainId`, quote via `quoteETH`/`quoteUSDC`, `minQwd` = quote minus 1%, `approve` + `buyWithUSDC` or `buyWithETH`, then poll `purchases(id)` and show Pending / Accepted ("QWD arrive about 2 days after acceptance") / Confirmed (explorer link to the QWID tx) / Refunded, Refund button when Pending and 24 h passed. All DOM writes via `textContent`.

- [ ] **Step 1: Failing tests:** `TestSaleConfigRequiresLogin`; `TestSaleConfigUsesSessionAddress`; `TestVoucherRefusedWithoutKyc`; `TestVoucherSignatureRecoversToSigner` (decode, rebuild EIP-712 digest with go-ethereum `apitypes`, recover == key address; same digest as the contract test vector from Task 3 - add that vector to `QwidSaleGate.t.sol`); `TestVoucherQwidIsSessionNotRequest`; extend `qwid27_csp_test.go` so the CSP still has no `unsafe-inline`.
- [ ] **Step 2:** `go test ./cmd/website/...` -> FAIL. **Step 3:** implement. **Step 4:** PASS.
- [ ] **Step 5: Commit** `SALE-8 website Buy QWD`.

### Task 9: Sepolia end-to-end

**Files:** Create `ethereum/sale/script/Deploy.s.sol`, append "Sepolia E2E" checklist with results to `ethereum/sale/README.md`

- [ ] **Step 1:** `Deploy.s.sol` reads owner/confirmer/treasury/usdc/feed/price from env; deploy to Sepolia with Chainlink Sepolia ETH/USD and Circle Sepolia USDC; owner = a Sepolia Safe.
- [ ] **Step 2:** QWID testnet: create hot account per runbook, run `saleBot`, run website with `SALE_*` set.
- [ ] **Step 3:** Execute and record: ETH buy delivered and confirmed after settlement; USDC buy same; buyer refund after 24 h with bot stopped; delegated-account QWID address rejected; bot killed between sign and broadcast -> one delivery only; delivery cancelled via CNCL -> bot halts and alerts, `ownerRefund` done per runbook; gate on -> buy without voucher fails, with voucher succeeds.
- [ ] **Step 4: Commit** `SALE-9 Sepolia deployment script and E2E record`.

External audit of `QwidSale` and the MiCA white paper are launch prerequisites outside this plan.
