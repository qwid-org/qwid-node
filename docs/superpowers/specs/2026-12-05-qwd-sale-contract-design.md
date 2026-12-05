# QWD sale: buy QWD with ETH or USDC through an Ethereum sale contract

Date: 2026-12-05
Status: design, awaiting approval (builder check done)

## Intent

New users must be able to buy QWD with assets they already hold on Ethereum.
The seller is the **QWID Foundation**, which sells from its own QWD allocation
(today held by two people; on mainnet held in a QWID multisig account). The
buyer pays on Ethereum and receives native QWD on their QWID address.

This is a primary sale by the issuer, not a market and not a bridge: the buyer
already trusts the Foundation as the issuer, so the design trades full
trustlessness for very little code and **no change to QWID consensus**. The
buyer is still protected against the Foundation simply not delivering: their
payment stays in the contract until the Foundation proves delivery, and can be
refunded otherwise.

## Decisions (made with the user)

- **Approach A: an Ethereum sale contract plus a Foundation bot.** Rejected:
  - B, atomic swaps (HTLC on both chains): trustless, but needs a QWID-side
    contract and a claim transaction the new buyer must pay QWD fees for; little
    gain when the seller is the issuer.
  - C, wrapped QWD on Ethereum plus a Uniswap pool: a full bridge guarded by an
    ECDSA committee (classical crypto guarding post-quantum funds) and the most
    attacked piece of infrastructure in crypto. Premature with two holders and
    no mainnet. A later step, if a secondary market is wanted.
- **Seller: QWID Foundation**, from a dedicated allocation.
- **Price: a fixed USD price per QWD, set by the Foundation's owner (Safe).**
  USDC pays at 1 USDC = 1 USD; ETH is converted with the **Chainlink ETH/USD**
  feed. A buyer therefore always pays the same dollars for the same QWD.
- **The QWID hot sale account is an escrow account with a 2-day delay**
  (17,280 blocks). Every delivery waits 2 days before it settles and can be
  cancelled until then - the Foundation's window to stop deliveries made with
  a stolen hot key.
- **Buyer recourse after acceptance is off-chain:** if something goes wrong
  after `accept`, the Foundation refunds by hand from the Safe. No challenge
  window in the contract; `confirm` pays the treasury at once.
- **Optional KYC gate in v1, off by default** (the contract is not
  upgradeable, so it ships now to avoid a redeploy and re-audit if counsel
  requires on-chain gating).

## Goals

- A buyer with an Ethereum wallet (MetaMask) and a QWID address gets QWD at the
  posted USD price, paying in ETH or USDC.
- Delivery is automatic, without the Foundation's multisig keys being online.
- A buyer who is not served gets their payment back without anyone's help.
- Every sale is auditable: the Ethereum purchase and the QWID transfer that
  delivered it are linked on-chain.

## Non-goals

- Selling QWD back (QWD -> ETH/USDC), a secondary market, wrapped QWD.
- USDT (not MiCA-compliant in the EU; USDC/EURC are).
- The KYC process itself (provider, data handling). The contract only offers
  the gate (vouchers, per-address cap); see Legal.

## Anti-goals (a failure even if it works)

- Any change to QWID consensus rules or node code paths.
- The QWID multisig treasury, or the Ethereum Safe, having keys online.
- A bot key compromise that can move buyers' payments anywhere except back to
  the buyer or to the Foundation's Safe.
- One purchase delivered twice, or paid for without being delivered and
  without a refund path.

## Constraints

- QWID amounts: int64 base units, 8 decimals. USDC: 6 decimals. Chainlink
  ETH/USD: 8 decimals. All contract arithmetic in integers, rounding against
  the buyer (QWD out rounds down).
- The QWID address is 20 bytes (`common.Address`); in the contract it is
  `bytes20`.
- The bot's QWID hot account is subject to the **spare rule**: it must be
  opened (key registration to `common.RecoveryCommitAddress` with a spare
  commitment) before it can send a transfer. Fund and open it as a setup step.
- QWID transactions carry a random `Nonce`, so re-signing produces a different
  transaction hash: the bot must never re-sign a delivery it may already have
  broadcast (see Bot, idempotency).
- The repository has no go-ethereum dependency today; the bot adds one.

## Design

### Overview

```
buyer (MetaMask)            Ethereum                     Foundation bot           QWID chain
   | buyWithETH/USDC(qwidAddr, minQwd) -> QwidSale holds payment, emits Purchased
   |                                          | (finalized block) ----> sees Purchased
   |                                          | <-- accept(id) --------  |  (refund now blocked)
   |                                          |                          | transfer QWD from hot account --> buyer's QWID address
   |                                          |                          | waits for QWID confirmation
   |                                          | <-- confirm(id, qwidTxHash)  payment -> Foundation Safe
```

### Contract `QwidSale` (Solidity, Ethereum)

Roles:
- `owner` = the Foundation's Safe (multisig). Sets price, limits, cap, the
  confirmer, the treasury; pauses; refunds any non-confirmed purchase.
- `confirmer` = the bot's EOA. May only `accept`, `confirm` and `reject`.
- `treasury` = where confirmed payments go (the Safe).

State and parameters:
- `priceUsd` - USD per 1 QWD, 8 decimals.
- `usdc`, `ethUsdFeed` (Chainlink AggregatorV3), `maxFeedAge` (e.g. 1 h).
- `minPurchaseUsd`, `maxPurchaseUsd` per purchase.
- `remainingQwd` - QWD still for sale; each purchase reserves its amount, a
  refund/reject releases it. The owner sets it to the allocation it has funded.
- `refundTimeout` - 24 h.
- `paused`.
- KYC gate, both off by default: `voucherSigner` (address; zero = off) and
  `perAddressCapUsd` (0 = off; cumulative USD bought per Ethereum buyer
  address, refunds released).
- `purchases[id]`: buyer, qwidAddress, asset (ETH/USDC), amountPaid,
  qwdAmount, createdAt, status (Pending, Accepted, Confirmed, Refunded).

Functions:
- `buyWithETH(bytes20 qwid, uint64 minQwd) payable` and
  `buyWithUSDC(bytes20 qwid, uint256 usdcAmount, uint64 minQwd)` (after
  `approve`): compute `qwdAmount` from `priceUsd` (and the feed for ETH),
  require the feed answer > 0 and fresher than `maxFeedAge`, the USD value
  within limits, `qwdAmount >= minQwd` (protects against a price change between
  quote and inclusion), `qwdAmount <= remainingQwd`, qwid != zero address.
  Both take a trailing `bytes voucher`, ignored while `voucherSigner` is zero;
  otherwise it must be an EIP-712 signature by `voucherSigner` over (buyer,
  qwid, maxUsd, expiry, voucher nonce), unexpired, unused, and the purchase's
  USD value <= maxUsd. The per-address cap applies when set.
  Store as Pending, emit `Purchased(id, buyer, qwid, asset, amountPaid, qwdAmount)`.
- `accept(id)` (confirmer): Pending -> Accepted, only while
  `createdAt + refundTimeout` has not passed. From here the buyer cannot
  self-refund, so the bot never sends QWD for a purchase the buyer could still
  refund (closes the "delivered and refunded" race). An Accepted purchase stays
  Accepted for the ~2-day escrow settlement; there is deliberately no buyer
  timeout on it (Foundation refunds by hand).
- `confirm(id, bytes32 qwidTxHash)` (confirmer): Accepted -> Confirmed, sends
  the payment to `treasury`, emits `Confirmed(id, qwidTxHash)`. A
  `qwidTxHash` already used by another purchase is refused.
- `reject(id)` (confirmer, Pending only) / `ownerRefund(id)` (owner, Pending
  or Accepted - see the manual procedure under Bot) -> Refunded, payment back
  to the buyer. Used for a QWID address the bot refuses to pay: every fixed or
  special QWID address - zero/precompile addresses, delegated accounts (1..255
  staking, 256..511 reward withdrawal, >= 512 DEX operations), the DEX account
  `common.GetDexAccountAddress()`, the recovery addresses, registered DEX
  tokens, and the hot account itself. A plain transfer to any of these would
  stake, withdraw, trade or vanish instead of delivering.
- `refund(id)` (buyer): Pending -> Refunded after `refundTimeout`.
- Owner setters, `pause/unpause`. No upgradeability, no arbitrary withdraw:
  funds leave only to the buyer or to `treasury`.

A compromised confirmer key can therefore only accept, confirm (to the
Foundation's own Safe) or refund - griefing, not theft.

### Bot `cmd/saleBot` (Go, this repository)

- Follows `Purchased` events from the Ethereum **finalized** block tag only.
- Durable store (crash-safe, one record per purchase id) with states:
  `seen -> acceptSent -> accepted -> signed(txHash, txBytes) -> settled -> confirmed`,
  plus `rejected`, `halted` (delivery voided/expired, needs a human) and
  `foreign` (Accepted on chain without our recorded accept intent - e.g. a
  lost or restored store; never delivered automatically, released by an
  operator after checking QWID). The accept intent is persisted before
  `accept()` is sent (final review I1).
- **Idempotency:** the signed QWID transaction and its hash are written to the
  store *before* broadcasting. On restart a purchase in `qwidSigned` is resolved
  by looking up that hash on QWID (RPC `DETS`) and re-broadcasting the same
  bytes. **An unincluded QWID transaction expires after 8,640 blocks (~1 day)**
  (S4-01 `blocks.TransactionHeightInWindow`, `common.MaxTransactionAgeBlocks`:
  a block may include a transaction only if its stamped `Height` is at most
  8,640 below the block; corrected 2026-12-05 - an earlier version of this
  spec said transactions never expire). Until then a broadcast delivery can be
  included at any time. Therefore *(design call)*: once a delivery is signed,
  the bot never signs a second one for that purchase and never calls `reject`;
  it re-broadcasts the same bytes until they are included. If the QWID height
  passes stamp + 8,640 (+ a small margin) and the delivery is still not on
  chain, it can never be included: the bot marks the record Halted and alerts
  ("delivery expired unincluded - safe to ownerRefund"); it does not re-sign
  automatically.
- **Owner refund of an Accepted purchase is a manual procedure** *(design
  call)*, written as a runbook next to the bot. **First stop the bot and
  `pause()` the sale**, so the bot cannot accept or sign while the Safe
  collects signatures; restart only after the refund is mined.
  - delivery included in a block and still within its 2-day escrow window:
    cancel it (escrow cancellation transaction, signed by the hot account; the
    delivery's hash is then on chain and voided, so it can never be included
    again), then `ownerRefund`;
  - delivery signed but never included: wait until the QWID height exceeds its
    stamped height + 8,640, confirm via DETS that the hash is not on chain,
    then `ownerRefund` (no balance sweep needed);
  - no delivery signed yet (record Accepted without a hash): with the bot
    stopped, `ownerRefund` directly;
  - delivery settled: QWD was delivered; no refund.
- **One QWID transfer per purchase** *(design call)*: no batching. The contract
  records each `qwidTxHash` and refuses a reused one in `confirm`. The delivery
  carries no `OptData`: on a plain transfer to a non-delegated recipient it
  would run the EVM (`isContractCallTx`, verified 2026-12-05), so the link
  lives on the Ethereum side only.
- Accepts a purchase only if the hot account balance covers it plus all other
  accepted-but-undelivered purchases, and the purchase is younger than
  `refundTimeout` minus a margin. Otherwise it leaves it Pending (the buyer can
  refund) and alerts.
- Sends QWD from a **hot sale account** with a bounded balance. The Foundation's
  QWID multisig tops it up by hand; it never holds the whole allocation. The
  account is an **escrow account with a 2-day delay**: each delivery pays the
  escrow hold fee (minimum fee + `common.HoldFee(17280)`, about 0.29 QWD; set
  with `transactionsDefinition.ApplyHoldFeeFromAccount`), and the bot handles a
  full escrow pool (`FreeSlots`) by retrying later, not by re-signing.
- Calls `confirm(id, qwidTxHash)` only when the delivery has **settled** (left
  the escrow pool as a completed transfer, not cancelled) plus N blocks - so
  the payment moves to the treasury only once the buyer holds the QWD.
- **Watchdog** *(design call)*: the bot (or a separate checker run by the
  Foundation) compares every transfer the hot account has in the escrow pool
  against accepted purchases and alerts on any it did not make; the Foundation
  cancels those within the 2 days (runbook). Note: cancellation is signed with
  the hot account's own key, so a thief holding that key can also cancel the
  Foundation's sweeps - the watchdog alerts, humans decide.
- Signs QWID transactions with the live scheme (`!common.IsPaused()`), as
  `cmd/sendingTransaction` does, and through the node's local RPC.
- Config: Ethereum RPC URL, contract address, confirmer key file, QWID node IP,
  wallet number/password, confirmations, margin.

### Website (`cmd/website`)

A "Buy QWD" view: connects the user's Ethereum wallet (injected provider),
shows the price and the QWD for an amount, prefills the logged-in user's QWID
address, calls `buyWithETH`/`buyWithUSDC` (with `approve`), then shows the
purchase status from the contract (Pending / Accepted / Confirmed with the QWID
tx linking to the explorer / Refunded) and a Refund button once eligible. It
tells the buyer plainly that QWD arrive about 2 days after acceptance (escrow
delay). Static JS + ABI. The website server holds no key that can move funds;
when the KYC gate is on it holds the `voucherSigner` key, which can only
authorise purchases (it signs a voucher for a logged-in user after KYC).

### Rollout

1. Contract with Foundry tests (pricing, rounding, feed staleness, limits, cap,
   every state transition, refund race, roles, vouchers: wrong signer,
   expired, replayed, over maxUsd; per-address cap).
2. Sepolia (Chainlink Sepolia ETH/USD feed, Circle's Sepolia USDC) + QWID
   testnet, bot and website end to end.
3. External audit of the contract before mainnet.
4. Mainnet deploy once the QWID mainnet and its multisig treasury exist.

## Legal (not engineering, but blocks launch)

A sale of QWD by the Foundation to the public is an offer to the public under
MiCA: a crypto-asset white paper and a Foundation legal entity are needed before
launch; AML/KYC obligations for buyers must be confirmed with counsel (Polish
competent authority: KNF).

## Left to the builder

- Solidity version, Foundry vs Hardhat (Foundry suggested), OpenZeppelin
  (`SafeERC20`, `Ownable2Step`, `ReentrancyGuard`) usage.
- Bot store technology, logging/alerting channel, Ethereum RPC provider.
- Number of QWID confirmations and the accept margin (sensible defaults).
- Website UI layout, consistent with the existing dark theme.
