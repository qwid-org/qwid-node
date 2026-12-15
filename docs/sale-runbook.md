# QWD sale bot runbook

Operating `cmd/saleBot`, the Foundation bot that delivers QWD for purchases
made through the `QwidSale` Ethereum contract (`ethereum/sale`). Design:
`docs/superpowers/specs/2026-12-05-qwd-sale-contract-design.md`.

Roles used below:

- **Safe**: the Foundation's Ethereum multisig, `owner()` and `treasury()` of
  the contract. Every owner call (`ownerRefund`, `setPrice`, `pause`,
  `setConfirmer`, ...) is a Safe transaction.
- **Confirmer**: the bot's Ethereum EOA, `confirmer()`. It can only
  `accept`, `confirm` (payment to the treasury) and `reject` (payment back to
  the buyer).
- **Hot account**: the QWID account deliveries are sent from. An escrow
  account with a delay of exactly 720 blocks (2 hours), holding a bounded
  balance.
- **QWID multisig**: the Foundation's QWID treasury, which tops up the hot
  account.
- **Attesters** (attested mode only): the three Ethereum addresses fixed in
  `QwidAttestedBridge`. Each runs its own QWID node and Ethereum endpoint and
  approves deliveries with `saleBot attest` ("Attester procedure" below). The
  seller holds at most one of the three keys, and none of them is the owner,
  confirmer, treasury, deployer or voucher signer.

## Campaign deployment and accounting

Deploy a new contract and use a fresh SaleBot store and dedicated hot wallet. Existing orders must settle under their original contract. **One hot account serves exactly one deployment and is never shared**: QwidSale refuses a QWID transaction hash it already confirmed, but only within its own deployment, so a hot account shared by two sales could have one delivery confirmed in both. The trustless deployment requires the QWID light client, proof generator and bridge settlement relayer described in [the bridge design](qwid-delivery-bridge.md). Until those pass independent review a campaign may run in the disclosed attested mode instead ([Attested mode](qwid-delivery-bridge.md#attested-mode)): 2 of 3 fixed attesters approve each delivery, and buyers are told before they buy (the sale page names the attesters in its quote). The mock verifier is for local tests.

The campaign accepts purchases in the half-open interval [campaignStart, campaignEnd). Its fixed cap is 500,000 USD, in units of 1e-8 USD. Both feeds quote USD at purchase time. Pending, Accepted and Confirmed orders count once. Refunds release the original booked amount. Sale close stops new purchases and external bookings. Existing orders keep their cancellation, settlement and refund windows. `reservedQwd` tracks obligations in base units. The Safe must fund the dedicated native wallet to cover them plus fees. The Ethereum inventory counter cannot freeze native funds in that wallet.

Before concluding an external sale, the Safe calls `recordExternalSale(uniqueReferenceHash, usd8)` and waits for finality. Record opening commitments before opening on-chain inventory. After an actual full external refund call `recordExternalRefund(referenceHash)` once. The contract can enforce only the sales and reversals it receives. Reconcile those events with external receipts and bank records. An external booking affects USD capacity only. If it uses the same native stock, set aside the external inventory separately before offering it.

## Buyer calls when the website or SaleBot is offline

Use the verified sale address on the original Ethereum network and the wallet that paid. Read `purchases(id)` and the timestamp of the latest Ethereum block. Before `createdAt + 14 days`, send `cancelPurchase(id)`. At or after `createdAt + 15 days`, send `refund(id)` if the order is still Pending; an Accepted order refunds from `createdAt + 22 days`. Both return the exact original ETH or USDC amount. The caller pays network gas. Wallets can use a block explorer's write-contract interface or a local signer, for example:

```sh
cast send "$SALE" 'cancelPurchase(uint256)' "$ID" --rpc-url "$ETH_RPC" --account buyer
# For an expired unconfirmed order:
cast send "$SALE" 'refund(uint256)' "$ID" --rpc-url "$ETH_RPC" --account buyer
```

## How addresses are written

On the Buy QWD page the buyer types the delivery address as people write it, `qwd2…`
(42 characters, with a checksum; `0x` and 40 hex digits is also read, bare hex is
refused). The page and the website turn it into the same 20 bytes the contract's
`bytes20 qwid` has always taken, so nothing changes on Ethereum, in the signed challenge
or in the bot. **The bot's store, the manifest, the contract's events and every log keep
40 hex digits**, and so do the values you edit by hand. The bot's messages about the hot
account show both forms, `qwd2… (0x<hex>)`. To turn one form into the other: the explorer
shows both for any address, and `GET /v1/accounts/0x<hex>` of the public API answers
`address` and `addressHex`.

## How a purchase flows

1. The buyer pays on Ethereum; the purchase is `Pending`. The buyer can take
   the full payment back with `cancelPurchase(id)` before day 14, paying Ethereum gas. From day 15 the buyer can call `refund(id)` for a Pending purchase, and from day 22 for an Accepted one: accepting an order locks the payment for the 7-day proof grace after the delivery window. Both calls work directly on Ethereum while paused.
2. Once the purchase's block is **finalized** (~13-15 min), the bot sees it.
   If the QWID address is one it must never pay (zero/precompile, delegated
   accounts, the DEX account, recovery addresses, DEX tokens, the hot account
   itself) it calls `reject` (buyer refunded). Otherwise it waits until day 14 and calls `accept` if
   the purchase is at least `-accept-margin` (default 4 h) plus 20 minutes
   away from its day-15 refund timeout (the 20 minutes let `accept` become
   final before the delivery deadline, `-accept-margin` before day 15), the hot balance covers it plus every outstanding
   delivery plus `-delivery-fee` (default 1 QWD) each, and the hot account
   can sign (it has a registered key of the signature scheme in force; see
   "After a primary-scheme pause"). If not, it leaves the purchase `Pending`
   and raises an alert. Before sending `accept` the bot stores its intent
   (`accept-sent`); only a purchase with that intent is ever adopted as
   accepted when the contract already says `Accepted`.
3. A delivery is built only once `accept()` is itself **finalized** (another
   ~15 min): one plain QWID transfer per purchase, stored (hash and bytes)
   before it is broadcast, stamped with the current QWID height. The bot
   never signs a second delivery for a purchase; it only re-broadcasts the
   same bytes. A QWID block includes a transaction only while its stamped
   height is at most 8640 blocks (~1 day) below the block (S4-01,
   `common.MaxTransactionAgeBlocks`), and a fork rewind of up to 128 blocks
   can still bring back a block that included it on a branch this node does
   not follow: a delivery still not on chain once the QWID height passes
   stamp + 8640 + 128 can never be included, and the bot then marks it
   `halted` ("delivery expired unincluded - safe to ownerRefund") and
   alerts. It never re-signs it automatically.
4. The delivery enters the escrow pool and **settles about 2 hours later**
   (720 blocks). The buyer gets the QWD only then; the website says so.
   The bot never counts a delivery as settled before the QWID height reaches
   its stamped height + 720, whatever the node reports.
5. `-confirmations` (default 6) QWID blocks after settlement the bot calls
   `confirm(id, deliveryHash)`. A delivery the bot ever read voided (a
   cancellation a rewind undid) waits 129 blocks after settlement instead:
   a rewind back to the cancellation's branch voids it again. This holds
   also when the node did not say in which block it was voided. The bot
   moves a delivery to `settled`, and sends `confirm`, only after the
   node's RPC `VOID` answers that it holds no void record for it; any other
   answer (a read fault, an older node) moves and confirms nothing and
   alerts. `confirm` pays the treasury only for a delivery the bridge recognizes: in light-client mode a permissionless relayer has published a verified receipt and the bridge still recognizes its anchor; in attested mode 2 of the 3 attesters approved its exact statement ("Attester procedure"). Either way the transfer must have been included at or after creation + 14 days and credited by its escrow settlement strictly before creation + 15 days, and `confirm` must be mined strictly before creation + 22 days.
   The store says `confirmed` only once the `-eth-witness-rpc` endpoint reads the purchase Confirmed at its finalized block, about 15 minutes after `confirm` is mined. Until then the record stays `settled`. The primary endpoint's status or receipt alone never makes it `confirmed`.
   - If the primary reads `confirm` mined but the witness does not see it, even at its latest block, the bot alerts and sends `confirm` again through the witness checks. This applies to a purchase that reads Confirmed on the primary, and to a receipt the witness has not seen 2 minutes after the bot's first `confirm` (or after a `confirm` it sends again because a reorg dropped one the witness had seen).
   - The bot halts a delivered purchase, or stops re-broadcasting its delivery, as refunded only when the witness reads it Refunded at its finalized block too. When only the primary reads Refunded it alerts once and keeps the record.
   - The bot does not read `isSettled` at the witness's finalized block, because `confirm` checks it on chain. Before sending, the bot simulates `confirm` with the exact arguments at the witness's latest block.

Store states (`-store` file): `seen -> accept-sent -> accepted -> signed ->
settled -> confirmed`, plus `rejected`, `halted` (needs a human: the delivery
was voided, expired unincluded, or settled for a refunded purchase) and
`foreign` (the contract says `Accepted` but this store never sent the
`accept`: a lost or restored store; the bot never delivers it, see "Restoring
the store"). A `foreign` record refunded on Ethereum becomes `rejected`.

## Requirements and placement

- **The hot wallet must live on the QWID node's host**, and the bot runs
  there too. The node's wallet RPC (port 19009) is loopback-only, `LTKN`
  (DEX token list) is answered only for a request signed by a wallet on the
  node's machine, and `PEND` only for one signed with the hot key itself.
- **Upgrade the QWID node together with the bot.** The bot reads the block
  that voided a delivery through RPC `VOID`, which an older node does not
  answer: it replies `Invalid signature with length 0` to the bot on its
  host (`Private operations only allowed from localhost` to a request from
  another host). The bot then halts no voided delivery, moves no delivery
  to `settled` and confirms nothing, and alerts once per purchase (`reads
  voided but the node does not say in which block`, `reads settled but the
  node gives no clean "no void record" answer`), and `saleBot void-status`
  fails. Attesters likewise need a node that answers `CRED` and `TIPS`;
  `saleBot attest` refuses on an older one, and `saleBot void-status` reads
  the height through `TIPS` too. The bot reads the node's height and rewind
  sequence through RPC `TIPS`; an older node does not answer it, and every
  pass ends with `saleBot: pass incomplete, retrying in ...: the node does
  not report its rewind sequence ... - upgrade the node`: the bot then signs,
  settles, voids, halts and confirms nothing until the node is upgraded.
- **The bot trusts its one QWID node** for every QWID fact: a delivery's
  location, the block that voided it and the height. A node on a minority
  branch can show a cancellation the rest of the network never saw. Before
  an owner refund, check the delivery on a second, independent node too
  (`saleBot void-status` on that node's host, "Manual refund" below).
- The confirmer EOA pays gas for every `accept`, `confirm` and `reject`
  (two transactions per completed purchase). **Monitor its ETH balance** and
  keep enough for a few days of sales; when it runs dry every call fails and
  the bot logs the error each poll, while purchases drift toward their
  refund deadlines (day 15 for a purchase not yet accepted, day 22 for an
  accepted one, which then trips the circuit breaker).
- The confirmer key file holds the hex private key (with or without `0x`)
  and must be mode `0600` (or `0400`); the bot refuses anything readable by
  group or others.
- **The witness endpoint (`-eth-witness-rpc`) must be run by another operator
  than the primary.** The bot refuses only an identical URL, and both
  endpoints must serve the deployment's pinned Ethereum genesis.
  - Some pairs pass that check but are one witness: `localhost` and `127.0.0.1`, a URL with and without a trailing slash, or two API keys at one provider. Both checks then come from one party.
  - The URL check is a floor, not proof of independence. Choosing the endpoints is the operator's responsibility.
- At startup the bot refuses to run unless: the hot account exists on the
  node, is an escrow account with delay exactly 720, and is open (has spare
  cover, so a plain transfer passes the spare rule); and the confirmer key's
  address equals the contract's `confirmer()`.

## Running the bot

```bash
go run ./cmd/saleBot \
  -eth-rpc https://<provider>/<key> \
  -contract 0x<QwidSale> \
  -confirmer-key /etc/qwid-sale/confirmer.key \
  -eth-witness-rpc <independent Ethereum RPC URL> \
  -deployment <approved campaign JSON file> \
  -store /var/lib/qwid-sale/store.json \
  -start-block <contract deployment block> \
  -node 127.0.0.1 -wallet <hot wallet number>
```

Optional: `-poll 15s`, `-accept-margin 4h`, `-confirmations 6`,
`-delivery-fee 100000000` (base units), `-gas-price 10` (the least gas price
a delivery is signed at; the escrow hold fee raises it to 41, so only a
higher value changes anything - raise it when deliveries wait in a full pool;
the bot refuses to start when `-delivery-fee` does not cover a delivery's fee
at it, 30,000 gas times the price), `-block-range 2000`. The bot also
refuses to start when the host clock is more than 60 s behind the Ethereum
head block's time (it names both): a block's time never runs ahead of real
time, and the bot's own clock decides the circuit breaker and the deadline
alerts - fix the clock (NTP). Every flag can
also be given in the environment as `SALEBOT_<NAME>` (for example
`SALEBOT_ETH_RPC`, useful to keep a provider key out of the process list); a
flag on the command line wins.

The QWID wallet password is read from the terminal without echo, so run the
bot in `tmux`/`screen` (or another session with a TTY). `SIGINT`/`SIGTERM`
stop it after the current pass; a pass can take minutes while it waits for
Ethereum receipts, so give it time. Killing it harder is safe (every step is
resumed from the store) but not necessary.

The store is bound to one QWID network: on its first run the bot records
the ChainTag its node answers (`CHTG`) in the store (`ChainTag`, hex), and
it refuses to start against a node with another tag - a testnet store must
never drive deliveries on mainnet (use a new `-store` file per network). A
store written before the tag existed is adopted only while it holds no
purchase records and no hot-account sent-history state; one with either is
refused at start with "... it belongs to the chain before the new genesis"
(exit code 1). That store is the record of deliveries on the OLD chain: do not
edit it to make the bot start. Settle its open purchases with the bot version
that wrote it, keep it as the archive, and start the new network with a new
`-store` file (and a `-start-block` at or after the new contract's
deployment). A node that answers another tag while the bot runs stops it (exit
code 1); no answer it gave after the switch (reads included) is acted on, so
after a node is moved to another network, check which store belongs to it before
restarting. The tag is a hash of the node's exact `genesis.json` and, since
stage 3E, of its binary's compiled protocol constants; the node itself refuses
to start when either differs from its database. The stage 3E genesis is such a
new network: start the bot on a NEW `-store` file with a `-start-block` at the
sale contract's current block, and archive the old store (docs/genesis-procedure.md,
"Stage 3E").

At start the bot checks the linked liboqs (stage 3E): a version below 0.13.0,
or a signature scheme its node names (`ENCR`) whose known answer fails ("this
liboqs does not implement <scheme> as the pinned release does - install liboqs
0.13.0 and restart"), stops it with one FATAL line (exit code 1) before it
signs anything. Build it against the liboqs 0.13.0 release, as the node.

The bot takes an exclusive lock on `<store>.lock` before opening the store
and refuses to start while another process holds it: two bots on one store
would each sign their own delivery for the same purchase. The lock file stays
on disk after the bot exits; that is harmless (the lock is released with the
process).

Exit codes: 2 for a bad command line, 1 for a refused startup check or a
fatal error. A failed store write is fatal: the bot logs it and exits rather
than risk paying a buyer twice. Fix the disk and restart. Every other error
(RPC down, a call refused) is logged and retried at the next poll.

**The store is the only record of which deliveries were signed. Back it up,
and never delete it.** The store is two files: `<store>` and
`<store>.journal`, the changes not yet written into `<store>`. Each change
is appended to the journal and synced before the bot acts on it (signs,
broadcasts, accepts); `<store>` is rewritten whole, and the journal removed,
when the bot or a store command starts, when it stops cleanly and whenever
the journal grows to the size of `<store>` (at least 1 MiB). A stop that
could not do so logs `WARNING: store <store>: folding its journal failed`.
Copy, move and back up the store only with the bot stopped and no store
command running (they hold the store lock, `<store>.lock`, which covers the
journal too; the journal takes its own lock beside it, `<store>.journal.lock`,
which never refuses where the store lock was taken - both files stay on disk
and are harmless), and always both files: after a clean stop there is no
journal. A store write the bot cannot make durable - the journal written but
its directory not synced (`written, but not yet durable`) - is withheld like
any failed store write: no act follows it and the bot stops; the clean stop
then drops that record, which never had an act behind it, and the bot
re-derives from the chain at its next start. Moving the bot means moving the store with it. A start on a
`<store>` whose journal holds changes it lacks - a hand edit, or a copy taken
while the bot ran - is refused (`<store> changed while its journal holds N
changes not in it - restore the pair, start and stop once, then edit`), and
so is a journal damaged in the middle (`journal <store>.journal: the record
at offset N is damaged - ...`); a record a kill cut short at its end is
dropped with a `WARNING:`. Before editing `<store>` by hand, stop the bot
and check that `<store>.journal` is absent; if it is there, start and stop
the bot once (its start folds the journal before its first pass), then
edit.
An empty or older store does not make the bot pay twice for a purchase it
finds `Accepted` on the contract without its own `accept-sent` record: it
parks it as `foreign` and alerts. A restored backup's own `accept-sent` and
`accepted` records may already have been delivered by the later store, so
**`park-restored` is MANDATORY after any restore** (below), before the bot
starts. The **restored-store guard** is only a backstop: `PEND` lists only
the first 50 transactions of the whole pool, so a pending delivery the lost
store broadcast may be invisible to it, and a delivery may also sit only in
another node's pool, to be included later. Each pass the bot reads the
hot account's on-chain sent history (its `SentCount` and last 50 sent
hashes, RPC `DETS`) and its pending transactions (`PEND`), and while any of
them is neither a delivery in the store nor acknowledged by an operator it
accepts nothing and builds nothing (settling and confirming known deliveries
go on). The store remembers how far that history was checked, so a backup is
behind the chain, and the deliveries signed after it are unknown to it. The
guard starts counting the first time a store runs this version: a backup
from an older version has no such record and is not protected - park it by
hand (below) before starting. The guard's index belongs to one hot account
(the store records its address). If the node reports fewer sent hot-account
transactions than the store has checked, a drop of up to 3 is taken for a
reorg and followed; a larger one raises `the node reports N sent hot-account
transactions, below the store's checked M` and blocks accepts and deliveries
until the node catches up (a node still syncing, or one that lost its
history: use a synced node).

### Restoring the store

Restoring a backup (or starting with an empty store) **parks every purchase
accepted after the backup**: the bot cannot tell whether the lost store
already signed a delivery for it.

1. With the bot stopped, put the backup in place - `<store>` and, if the
   backup holds one, `<store>.journal`; delete a `<store>.journal` the
   backup does not hold (the only time it may be deleted: left beside a
   restored `<store>`, it would replay the lost store's changes into it or
   refuse the start) - and run
   `go run ./cmd/saleBot park-restored -store <store>`. **Never skip this
   step**, even if the guard raises no alert. It moves every
   `accept-sent` and `accepted` record of the backup to `foreign` and prints
   their ids. (Records accepted after the backup are not in it; the bot
   parks those itself when it meets them.) It refuses to run while the bot
   holds the store lock.
2. Start the bot. Each parked purchase raises `purchase N: Accepted on chain
   without our intent - possible lost/restored store` or `purchase N parked
   (...)`. Each delivery the lost store had signed raises `restored-store
   guard: hot account transaction H is on QWID but unknown to this store`
   (or the `watchdog:` alert while it is still pending), and the bot accepts
   and builds nothing until all are acknowledged. Stop the bot and, for each
   H, run `go run ./cmd/saleBot ack-hot-tx -store <store> -hash H -note
   "delivery of purchase N, lost store"` (it refuses while the store still
   holds `accept-sent` or `accepted` records, printing their ids: that is a
   store not yet parked; `-confirm` overrides it only for a store that was
   NOT restored); note which purchase each one paid
   (its recipient and amount) for step 3. If more transactions were sent
   than the node lists (alert `... more than the node lists`), verify all of
   them on the explorer and then run `saleBot hot-checked -store <store>
   -count <SentCount>`. Restart.
3. For each one, find out on QWID whether a delivery exists: look at the hot
   account's outgoing transactions to the purchase's QWID address
   (`purchases(id).qwid`) for the purchase's `qwdAmount` since the purchase
   time, on the explorer **and** on a second, independent node (a pending or
   escrowed delivery is a delivery). Remember a broadcast delivery can still
   be included until its stamped height + 8640, and a rewind can bring such
   a block back for 128 blocks more: if the lost store may have signed one
   in the last day, wait a day and look again.
   - **A delivery exists**: leave the record `foreign`. Once that delivery
     has settled, `confirm(id, thatHash)` by hand with the confirmer key
     (bot stopped); if it was cancelled, `ownerRefund(id)` from the Safe
     only once `saleBot void-status` says so on both nodes (the wait of
     the manual refund below).
   - **No delivery exists**: stop the bot, run
     `go run ./cmd/saleBot release -store <store> -id N` (moves it from
     `foreign` to `accepted`), and restart: the bot builds and sends one
     delivery. Or `ownerRefund(id)` from the Safe instead; the record then
     becomes `rejected`.

## Alerts

Alerts are log lines starting `ALERT:`. Route the bot's log to whatever pages
a human. They are de-duplicated **in memory only**: each fires once per run,
and fires again after every restart for a condition that still holds. The
witness-down clock (5 minutes) is kept in memory too: a restart starts it
again.

| Alert | Meaning | Response |
| --- | --- | --- |
| `purchase N waiting: hot balance ...` | Not enough QWD in the hot account | Top up (below) before the purchase gets within `-accept-margin` of its refund timeout |
| `purchase N not accepted: within ... of the refund timeout` | Too late to accept safely: `accept` is sent only until `-accept-margin` plus 20 minutes before day 15, so that it is final (about 15 minutes) before the delivery deadline | Nothing; the buyer refunds from day 15 |
| `purchase N: accepted on Ethereum but past its delivery deadline (... before day 15) with no delivery built` | The purchase is Accepted, no delivery was signed, and the delivery deadline (`-accept-margin` before day 15) has passed: an `accept` final too late (slow finality) or a bot that was down. The bot never delivers it, and the buyer can refund it only from day 22. Raised once per purchase, also while the bot cannot deliver (circuit breaker, no key of the live scheme, hot account not clean) | "Manual refund of an Accepted purchase", case "No delivery signed": stop the bot, `ownerRefund(id)` from the Safe |
| `purchase N not accepted: qwdAmount ... does not fit int64` | Amount outside int64 | Nothing; the buyer refunds from day 15 |
| `purchase N: contract status S for an unaccepted purchase` / `stored accepted but contract status S` / `accept sent but contract status S` | Someone else changed the purchase (a manual confirm or refund) | Check it matches a manual procedure below |
| `purchase N: Accepted on chain without our intent - possible lost/restored store` / `purchase N parked (...)` | The contract says `Accepted` but this store never sent the `accept`; record `foreign`, never delivered by the bot | "Restoring the store", step 3: verify on QWID, then release or refund |
| `purchase N: accept() sent but not mined, and now within ... of the refund timeout` | Our `accept` never mined in time; the bot does not resend it | Nothing; the buyer refunds from day 15 (the record becomes `rejected`) |
| `purchase N: refunded on Ethereum (...); record rejected, nothing delivered` | A purchase with no delivery signed (not yet accepted, `accept-sent`, `accepted` or parked) reads Refunded at the witness's finalized block too; the record is `rejected`. While only the primary reads it Refunded the record stays as it is (the "primary Ethereum RPC reads it refunded" row) | Nothing |
| `cannot sign deliveries: the hot account has no registered key of the signature scheme in force` | The wallet's own key of the scheme in force is not registered for the hot account as the newest key of its slot (the primary is paused and the spare is not registered, or a newer key was registered after it): nothing is accepted or built | "After a primary-scheme pause" |
| `cannot sign deliveries: signature scheme replaced since the bot started: restart the bot (and register the new key)` | The chain replaced the scheme in force while the bot ran; the wallet still holds the old scheme's signer: nothing is accepted or built | "After a scheme replacement" |
| `purchase N accepted but its recipient is now refused` | The recipient became a DEX token after acceptance; no delivery was built | Owner refund (case "no delivery signed") |
| `purchase N was refunded on Ethereum while its delivery ... is ...` | Owner refund of a purchase whose delivery is pending or in escrow; the bot stops re-broadcasting it. Raised only when the witness reads the purchase Refunded at its finalized block too | Should not happen if the refund procedure below was followed (it refunds only after a cancel or an expiry). Cancel the delivery now if it is in escrow; if it is not on chain it expires by itself |
| `purchase N: delivery ... expired unincluded ...; halted, safe to ownerRefund` | The delivery can never be included; record `halted` | Refund: case "signed but never included" below |
| `purchase N: delivery ... reads voided in QWID block C (tip T)` | The delivery was cancelled or expired in block C, and a rewind can still undo that. Raised again when the node reports another block C (the void was undone and redone): the count starts again from it | While the bot runs: do not refund yet; it halts the record at height C + 129 if it stays voided (`saleBot void-status -hash H` prints the same numbers). In the manual refund below the bot is stopped until `ownerRefund` is mined, so this alert and the `halted` one come after the refund: nothing to do |
| `purchase N: delivery ... is ... again after reading voided in QWID block C` | A rewind undid the void; the delivery is back and can settle | If you still mean to refund: the cancellation is gone from the chain and no node sends it again by itself, so send a new escrow cancellation before the delivery leaves escrow, then wait as below. The new cancellation is a hot-account transaction the store does not know: the guard pauses new accepts and deliveries until you stop the bot, `ack-hot-tx` it and restart. Otherwise nothing: if it settles, the bot confirms it 129 blocks after settlement, not `-confirmations` |
| `purchase N: delivery ... reads voided but the node does not say in which block` | The node does not answer RPC `VOID` (it is older than the bot), cannot read its void record, or its two answers disagree. Nothing is halted; the bot remembers that the delivery read voided, so a settlement that follows is confirmed only 129 blocks after it | Upgrade the node together with the bot; otherwise check the node's disk. The bot retries every poll |
| `purchase N: delivery ... reads voided, but VOID names block C, above the node's tip T` | The node names a void block above the height the bot read just before. Once, while the node syncs: a batch applied block C and more between the two reads. Repeated for one C on a synced node: a node bug. Nothing is halted, remembered as for the row above; raised once per C | While the node syncs, nothing: the next poll reads the higher tip and counts from C. On a synced node, check `saleBot void-status -hash H` and the node's version |
| `purchase N: delivery ... reads settled but the node gives no clean "no void record" answer` | The node does not answer RPC `VOID` (it is older than the bot), cannot read its void record, or holds a void record its `DETS` answer did not show. The delivery is not moved to `settled`, or `confirm` is not sent. The record stays `signed` (or `settled`) although the delivery may already have settled on QWID | Upgrade the node together with the bot; otherwise check the node's disk (`saleBot void-status -hash H`). The bot retries every poll. For a `signed` record the deadline alert that follows reads `settled on QWID but held as signed` (row "signed but not settled on QWID" below): do not cancel or refund on it; check the delivery's location on the explorer and fix the node's `VOID` |
| `purchase N: delivery ... was voided in QWID block C (tip T); halted` | The void is final on this node (the tip is more than 128 blocks above C) | Expected after a cancel below; otherwise investigate, then owner refund |
| `purchase N: the primary Ethereum RPC reads confirm() mined, the witness does not` | The witness does not see a `confirm` the primary reports. Raised at once for a purchase that reads Confirmed on the primary, or 2 minutes after the bot's own `confirm` (counted again from a `confirm` sent after a reorg dropped one the witness had seen). Raised once per purchase; the other witness alerts of the purchase do not hide it. The bot sends `confirm` again through the witness checks, every pass, and the record stays `settled` | Check the purchase on a block explorer. Not Confirmed there: the primary endpoint is faulty or dishonest, so replace it before day 22. Confirmed there: the witness is faulty, so replace it. The record stays `settled` until a witness reads it Confirmed at its finalized block |
| `purchase N: the witness Ethereum RPC reads confirm() at its head but not at its finalized block, M minutes on` | One hour after the bot's `confirm`, measured on the bot's own clock, which is kept in the store across restarts. Ethereum finality has stalled, or the witness's `finalized` block is stale. Funds are safe: `confirm` is mined | Check finality on an explorer. If Ethereum finalizes normally, replace the witness |
| `purchase N: the primary Ethereum RPC reads confirm() mined, the witness reads status S at its finalized block` | The witness's final status is neither Accepted (2) nor Confirmed (3), for example Refunded (4). The record stays `settled` | Check the explorer. If the purchase was refunded after the QWID delivery, recover off-band and replace the primary endpoint |
| `purchase N: delivered and settled but not stored as confirmed; the buyer can refund in M minutes` | Raised once, within a minute of the day before the buyer can refund the Accepted purchase (creation + 22 days), by the bot's clock, for any reason the record is still `settled`: a refusing witness, a confirmer without ETH, a delivery proof not relayed, attesters not approving, the QWID node down or stalled (the bot checks the deadline even on a pass it skips, and before each record of a slow pass). The day is one of the seven of the proof grace: a delivery settles before day 15, and an honest one is stored confirmed within a day after that (attested mode: within a day of its credit being 129 blocks deep). A delivery alerted as `signed but not settled` that then settles gets `purchase N: delivery H settled on QWID ...; disregard the earlier "signed but not settled" alert - do not cancel or refund on it` at once, and this alert still at its time | Read the bot's log for the failing step and fix it: top up the confirmer, restore the witness, relay the proof, ask the attesters to run `saleBot attest`. Unconfirmed at day 22, it trips the circuit breaker |
| `purchase N: delivery H signed but not settled on QWID; it can be confirmed only if it settles within M minutes (the settlement deadline)` | Raised once, within a minute of the hour before the settlement deadline (creation + 15 days), by the bot's clock, for a delivery the node last read pending or in escrow: the QWID node down or stalled, the delivery not included. The bridge never recognizes a delivery credited at or after that deadline, while the buyer keeps the QWD and refunds the purchase from day 22. The bot checks it as the row above. A delivery the node last read settled that stays `signed` gets `purchase N: delivery H settled on QWID but held as signed: <why>; the buyer can refund in M minutes ...` instead, a day before day 22 like the row above: the VOID check (row "reads settled but the node gives no clean "no void record" answer" above) or a refund only the primary reads (row "the primary Ethereum RPC reads it refunded" below). A delivery that settles after this alert went out gets a correction at once (`... settled on QWID ...; disregard the earlier "signed but not settled" alert`) | If the delivery cannot settle before the deadline, follow "Manual refund of an Accepted purchase" for where it is (in escrow: cancel it before it leaves escrow); otherwise restore the QWID node. `held as signed`: never cancel or refund on this alert - the delivery has settled; follow the row it names before day 22 |
| `purchase N: delivery H (stamped at QWID height S) is not included at height T, K blocks after its stamp` | Raised once when a delivery is still pending or unknown to the node 180 blocks (about 30 minutes) after its stamp: the delivery budget (`DeliveryBudgetSeconds`, at least 9,915 s) allows no more for its inclusion, so once included its 720-block escrow may end after the settlement deadline. The bot keeps re-broadcasting it until `-accept-margin` before day 15 | Find why it is not included (the node's peers and pool, the hot account's fee balance). Nothing to cancel while it is not on chain: once it is included the bot judges its settlement time and raises the next row if it is late; if it is never included it expires ("expired unincluded") |
| `purchase N: delivery H is in escrow and settles at QWID height M (...), which may be after the settlement deadline` | Raised once while the delivery is in escrow and its settlement height, at 10 s a block plus three standard deviations and 15 s, comes at or after creation + 15 days by the bot's clock. The height is the node's escrow list (`PEND`, exact) or, for a delivery the list does not name (it names 50), "at the latest": the tip when this run first read it in escrow plus 720 - never too low, so after a restart it can come early. Such a delivery can never be confirmed, and the buyer keeps the QWD and refunds from day 22 | Cancel the delivery in its 720-block escrow window, then `ownerRefund`: "Manual refund of an Accepted purchase", case "Delivery in a block, still in its 2-hour escrow window" (stop the bot and pause the sale first; refund only once `void-status` says it is safe on two nodes; `ack-hot-tx` the cancellation before the restart). If it settles before you cancel, the buyer has the QWD: do not `ownerRefund` (the buyer can still refund from day 22; recover off-band); the purchase trips the circuit breaker at day 22 |
| `circuit breaker tripped by purchase(s) [N ...] (N: cause; ...): the QWD possibly delivered for a purchase that will not be confirmed` | Each purchase is named with its unacknowledged causes. `unconfirmed at day 22`: a delivery signed or settled is not stored as confirmed at creation + 22 days, when the buyer can refund the Accepted purchase and may keep the QWD. `settled late`: a delivery credited after the settlement deadline, or read settled after it with no credit time from the node for an hour (row below). `refunded after settlement`: a delivery settled and the purchase's refund is final on the witness (halted). The trip is kept in the store: no purchase is accepted and no delivery built, across restarts, until acknowledged; settling, confirming and re-broadcasting deliveries already signed go on. Raised once per run for each set of trips | "Circuit breaker" below |
| `purchase N: halted (NOTE) with no circuit breaker trip in the store (written by an earlier version); tripped now (runbook)` | The store holds purchase N halted because its refund became final after its delivery settled (NOTE `delivery settled but the purchase was refunded on Ethereum` or `payment refunded after native delivery settled`), and no `refunded after settlement` trip for it, left by an earlier bot version: the oldest did not trip the breaker for this case at all, a later one wrote the halt and the trip in two store writes and a stop between them left the trip out. Either way that version accepted purchases again. The bot trips the breaker for each such purchase at its first pass (before any purchase is accepted), once: an acknowledged trip stays acknowledged. A purchase acknowledged only as `cause not recorded` (the breaker's first format) gets this trip once too. The bot writes the halt and its trip in one store write now | "Circuit breaker" below: the QWD were delivered and the payment refunded - recover off-band, then `ack-breaker` |
| `purchase N: delivery H credited on QWID at T (block B), after the settlement deadline (creation + 15 days): the bridge will not recognize it ...` or `purchase N: delivery H first read settled on QWID after the settlement deadline (creation + 15 days) and the node holds no credit for it (CRED): unless its credit is earlier, the bridge will not recognize it ...` (`... and the node did not answer for its credit (...)` when `CRED` failed) | When the bot first reads a delivery settled, its node's credit record (RPC `CRED`) decides, by the attesters' rule: credited before creation + 15 days, the delivery is in time - no alert, and an earlier `signed but not settled` alert gets its correction. The first form: the credit is at or after day 15, the bridge never recognizes it, and the buyer can refund from day 22 and keep the QWD. The second form: the node gave no credit time (none recorded at its last persist point, a node older than `CRED`, a read fault) for an hour since the bot's clock first read it settled at or after day 15 - a bot down or stalled across day 15, or a clock running ahead (the waiting row below). The first form trips the circuit breaker at once, the second after that hour (cause `settled late`). Raised once per purchase | First form: a loss - recover off-band; "Circuit breaker" below. Second form: find the credit time. Attested mode: `saleBot attest -dry-run` for the purchase ("Attester procedure"; it loads no key) - `every check holds` means in time, `credited at T (block N), not before the settlement deadline` a loss. In either mode the bot keeps confirming the delivery: Confirmed on Ethereum means it was in time. Then `ack-breaker`. Acknowledging before it is confirmed, to resume sales, does not disarm the purchase: still unconfirmed at day 22, it trips the breaker again (`unconfirmed at day 22`) |
| `purchase N: delivery H reads settled on QWID after the settlement deadline (creation + 15 days) by the bot's clock, and the node holds no credit for it (CRED): the bot cannot tell whether it settled before the deadline (it is settled: do not cancel or refund on it). Retrying each poll; the circuit breaker trips on the bot's clock after 1 h without a credit time, and in any case at day 22 if the purchase is unconfirmed` (`... and the node did not answer for its credit (...)` when `CRED` failed) | The bot first read the delivery settled at or after day 15 by its clock and the node gave no credit time. The record stays `signed` (not moved to settled, no `confirm`), and every poll asks `CRED` again: a credit before day 15 settles it with no trip (and corrects an earlier `signed but not settled` alert), one at or after day 15 trips at once (row above), and an hour without one trips on the bot's clock (row above, second form). Raised once per purchase per run under its own alert key, `late-settled-unknown:N` - the trip after the hour still raises the row above (`late-settled:N`); the hour starts again after a restart | Check that the node answers `CRED` (it is up, synced, of this version; its log shows no read fault) and find the credit time: attested mode, `saleBot attest -dry-run` for the purchase ("Attester procedure"). Do not cancel or refund on it: the delivery is settled |
| `purchase N: confirm()'s pre-send check has failed for M minutes, last because the witness Ethereum RPC, which answers, refused or failed the confirm() simulation` | One hour after the first failed pre-send check of `confirm`, on the bot's own clock, kept in the store across restarts; the last failure was the simulation at the witness, whose status reads work. No `confirm` is sent, the record stays `settled`. Either the delivery proof has not been relayed to Ethereum yet, or the witness's `eth_call` alone fails. Raised once per purchase. **Attested mode**: the message says "2 of the 3 attesters have not approved the delivery", and it comes 24 hours and 1,605 s after the first failed check, not one hour: no attester approves before the credit is 129 blocks deep (123 blocks after the bot's first check, 1,605 s with margin), and the attesters are allowed a day after that | The `last:` error says which. Proof not relayed: check the relayer. Attested: ask the attesters to run `saleBot attest` for the purchase ("Attester procedure"); each prints why it refuses. `eth_call` failing: replace the witness. Purchases near day 22 are at risk |
| `purchase N: confirm()'s pre-send check has failed for M minutes, last at the primary Ethereum RPC reading the purchase's finalized delivery intent` | As the row above (one clock for both), but the last failure was the primary's read of `acceptIntent` at its finalized block: the read failed, or the intent differs from the store's. The witness is not blamed and not read for it. Raised once per purchase, one hour after the first failed check also in attested mode: one failed primary read after a longer wait for the attesters raises it at once | `last:` a read error: restore or replace the primary endpoint. `intent changed`: the purchase's acceptance on chain is not this store's; investigate by hand ("Restoring the store") |
| `purchase N: the primary Ethereum RPC reads it refunded, the witness reads status S at its head` | The primary reads the purchase Refunded; the witness reads it so neither at its finalized block nor at its head. Nothing is halted and no `confirm` is sent while the primary reads Refunded; the record stays `signed` or `settled`. (A witness whose head reads Refunded but not yet its finalized block raises nothing: the bot waits for finality, about 15 minutes.) | Check the purchase on a block explorer. Not refunded there: the primary endpoint is faulty, so replace it before day 22. Refunded there: the witness is faulty, so replace it; the bot then halts as for a refund. A delivery already settled on QWID stays `signed` meanwhile, and its deadline alert reads `settled on QWID but held as signed` (row "signed but not settled on QWID" above): do not cancel or refund on it |
| `the witness Ethereum RPC reads have failed for D` | Every witness read, and every pre-send check failing at the witness, has failed for 5 minutes; one success ends the outage, so a witness that fails most but not all reads raises none (the per-purchase alerts still come). No `confirm` is sent and none is stored as confirmed, so records stay `settled`. Raised once per outage | Restore the witness, or restart with `-eth-witness-rpc` pointing at another independent endpoint. Each witness read times out after 1 minute. Purchases near day 22 are at risk |
| `purchase N: delivery ... settled but the purchase was refunded` / `purchase N: payment refunded after native delivery settled` | QWD reached a buyer who was also refunded; record `halted`. Only when the witness reads the purchase Refunded at its finalized block too | Recover off-band; find how the refund happened |
| `purchase N: delivery ... in unexpected state` / `was settled, now ...` / `delivered but contract status` | A state the bot cannot resolve; it waits and never re-signs | Investigate by hand |
| `restored-store guard: hot account transaction H is on QWID but unknown to this store` | The store is a restored or older copy, or someone else used the hot key; nothing is accepted or built | A restored store: "Restoring the store". Otherwise: "Watchdog alert" |
| `restored-store guard: the hot account sent N transactions since this store last checked ..., more than the node lists` | The bot was down while more than 50 hot-account transactions were sent; nothing is accepted or built | Verify them on the explorer, `ack-hot-tx` every one not in the store, then `hot-checked -count` |
| `restored-store guard: the node reports N sent hot-account transactions, below the store's checked M` | The node is behind (syncing) or lost its history; nothing is accepted or built | Wait for the node to sync, or point the bot at a synced node; it resumes by itself once the count is back |
| `hot account changed: restored-store guard restarted for the new account` | The bot runs with another hot wallet than the store's guard counted for (expected after "Set up a new hot account") | None if expected; otherwise check `-wallet` |
| `watchdog: hot account key registration H pending: if you sent it, ack-hot-tx it` | A pending amount-0 transaction from the hot account to itself or to the commitment marker - the spare or new-key registration of the procedures below; nothing is accepted or built until acknowledged | If you sent it: stop the bot, `ack-hot-tx -hash H`, restart. Otherwise: "Watchdog alert" |
| `watchdog: hot account transaction ... is not a sale delivery` | A pending transfer from the hot account the bot did not make; nothing is accepted or built | See "Watchdog alert" |

## Circuit breaker

The bot trips its circuit breaker when a purchase whose delivery it signed is
still not stored as confirmed at creation + 22 days: the buyer can now refund
the Accepted purchase, while the QWD may already be theirs. It trips at once
for a delivery credited after the settlement deadline (day 15) - or, when
its node gives no credit time for an hour, first read settled after it - and for a
delivery that settled while the purchase's refund is final (halted). Each
trip is written to the store with its cause (`Trips`, purchase id -> cause ->
acknowledged; a store of the breaker's first format, `Breaker`, loads as
`cause not recorded`), so a restart keeps it. A halt for a refund is written
in the same store write as its trip; a store an earlier version left halted
without the trip is tripped at the first pass after the upgrade (the alert
`... with no circuit breaker trip in the store ...`), so the upgrade itself can
stop sales until you acknowledge it. While any trip is unacknowledged the bot accepts no purchase and
builds no delivery; it keeps settling, confirming and re-broadcasting the
deliveries it already signed. Accepted purchases that wait undelivered stay
locked for their buyers until day 22, so do not leave the breaker tripped:
acknowledge it, or `ownerRefund` those purchases ("Manual refund of an
Accepted purchase", case "No delivery signed").

For each purchase the alert names:

1. Read the bot's log for why it was never confirmed (the alerts above).
2. Read `purchases(id)` on Ethereum. Refunded with the QWD delivered: recover
   off-band, and find what failed - the witness, the confirmer, the relayer
   or the attesters. Still Accepted and the delivery credited before day 15:
   `confirm` can no longer be mined (its window ended at day 22), so the
   buyer can refund at will; recover off-band. Delivery never credited (in
   escrow, pending, expired, voided): follow "Manual refund of an Accepted
   purchase" for where it is.
3. Fix the cause before more purchases are delivered.

A `confirm()` mined in the last minutes before day 22 can trip the breaker:
the bot stores a purchase confirmed only once the witness's finalized block
reads it so (about 15 minutes). Check that the purchase reads Confirmed on
Ethereum, then run `ack-breaker`.

Then acknowledge, with the bot stopped (the command takes the store lock):

```bash
go run ./cmd/saleBot ack-breaker -store /var/lib/qwid-sale/store.json
```

It prints the purchases and causes it acknowledged, and the bot accepts and
delivers again after the restart. An acknowledgement covers only the causes
it printed: an acknowledged cause never trips again, another cause of the
same purchase does. A purchase acknowledged for `settled late` that is still
unconfirmed at day 22 trips the breaker as `unconfirmed at day 22`; any other
purchase that reaches day 22 unconfirmed does too.

A bot version from before the circuit breaker does not know `Trips` and drops
it at its first store write, and that older binary then sees no trip: before
rolling the bot back past the breaker, resolve and acknowledge every trip, or
do not roll back past it.

## Hot account setup

Do this once per hot account. **An escrow delay cannot be changed once set**
(a mistake means a new hot account), so check the number before sending.

1. Create the wallet **on the node host** with the CLI generator, which
   gives a 24-word recovery phrase (store it offline, like any Foundation
   key): `go run cmd/generateNewWallet/main.go 127.0.0.1`.
2. From the QWID multisig send a small amount (a few QWD) to its address to
   pay the setup fees.
3. **Open the account** (spare rule: until it is open the only thing it can
   send is a key registration): in the web UI (`go run cmd/webui/main.go`,
   on the node host) load the hot wallet and press "Register Key" on the Send tab.
   That sends the opening registration to `common.RecoveryCommitAddress`,
   carrying the spare key's address and the recovery commitment. Wait for
   the block; the web UI's key info should then show the spare commitment.
4. **Set the escrow delay to 720** (web UI, escrow form: delay 720,
   multisig number 0, no addresses). Wait for the block and check the
   account's escrow delay reads 720.
5. Fund it from the QWID multisig (see "Top-up").
6. Start the bot with this wallet number. Its startup check confirms all of
   the above.

## Hot account on a new chain

Since stage 2C an escrow policy sent on a running chain is **pending for
60,480 blocks (about one week)** before it takes force
(`account.PromoteDuePolicies`); until then the account is a plain account. The
bot refuses to start while the hot account's escrow is pending and names the
block it takes force at ("hot account ... has its escrow delay of N blocks
still pending: it takes force at block H; start the bot from then"). A pending
delay other than the hot account's escrow delay (`qwid.EscrowDelayBlocks`) is
refused with the same height: send the right one, which replaces the pending
policy and restarts the week. A signature-scheme break before the policy takes
force voids it; send it again. On a running chain, plan step 4 of "Hot account
setup" a week ahead.

On a **new chain**, make the hot account an escrow account in genesis instead,
so it works from the first block:

1. Create the hot wallet before the config is assembled (step 1 of "Hot
   account setup", with `-genesis` instead of the node IP while the new
   chain's node is not running) and give its address to the chain owner.
2. The owner adds a genesis transaction paying the hot address (a few QWD for
   the setup fees) with `escrow_transactions_delay` set to the hot account's
   escrow delay (`qwid.EscrowDelayBlocks`); it is in force from height 0
   (docs/genesis-procedure.md, "Stage 2C"). The hot account must be an address
   of its own: genesis refuses a policy for the genesis operator's identity.
3. Open the account (step 3 of "Hot account setup"). From an escrow account
   the opening carries the spare key's address only; set the recovery
   commitment afterwards with "Set Recovery Commitment" (held for the escrow
   delay like a transfer). Skip step 4.
4. Fund it and start the bot as in steps 5-6.

## Top-up

The hot account holds only a bounded balance (a few days of expected sales);
the multisig never sends it the whole allocation. To top up, send a plain
transfer from the QWID multisig to the hot address. Incoming transfers do not
trip the watchdog. Each delivery costs the amount plus about 0.012 QWD in fees
(minimum fee plus the escrow hold fee); the bot reserves `-delivery-fee`
(1 QWD) per outstanding delivery. Keep the contract's `remainingQwd` in step
with what the Foundation is actually willing to deliver (`setRemainingQwd`
via the Safe).

## Manual refund of an Accepted purchase

A buyer can refund an Accepted purchase from day 22. The following procedure is for an earlier operator-assisted refund to the buyer.

**First stop the bot (`SIGTERM`, wait for it to exit) and `pause()` the sale
from the Safe.** A running bot keeps accepting, signing and broadcasting while
the Safe collects signatures: with no delivery signed yet it could build and
send one in that time, and the buyer would get both the refund and the QWD.
Restart the bot only after `ownerRefund` is mined, and unpause when you are
done.

Then find out where the delivery is: the purchase's record in the store
(`QwidTxHash`, all zero when none was signed) and that hash on the node (web
UI "Details" or the explorer; RPC `DETS`). The store keeps the hash as a JSON
array of 32 numbers; this prints it in hex (N the purchase id):
`jq -r '.Records["N"].QwidTxHash | map(. as $b | "0123456789abcdef" as $h | $h[($b/16|floor):($b/16|floor)+1] + $h[$b%16:$b%16+1]) | join("")' <store>`.
The bot's alerts about a delivery print the same hash, and it is the hot
account's transfer of the purchase's `qwdAmount` to `purchases(id).qwid` in
the web UI or explorer history.

- **No delivery signed** (store state `accept-sent`, `accepted` or `foreign`, zero hash): `ownerRefund(id)`
  from the Safe, with the bot stopped. After the restart the bot moves the
  record to `rejected` and never builds a delivery for it.
- **Delivery in a block, still in its 2-hour escrow window**: cancel it with an
  escrow cancellation transaction from the hot account. In the web UI (on the
  node host, hot wallet loaded) press Cancel on that hash: the web UI asks the
  node through the `CNCL` RPC, which for an escrowed transfer only answers
  "escrow cancellation transaction required", and then builds, signs and sends
  the escrow cancellation transaction (a transaction from the hot account to
  itself whose OptData names the delivery). Then run
  `go run ./cmd/saleBot void-status -hash <delivery hash> [-node IP]` (pass
  the bot's own `-node` when the bot runs with one; it reads the node's RPCs
  `TIPS`, `DETS` and `VOID` only - unsigned, no wallet -, runs beside the bot
  and opens no store; it reads the tip and rewind sequence before and after
  the two status reads, and a rewind between them prints `the node rewound
  while the delivery was read ...: run it again`, no verdict): it prints
  the block c the node holds the cancellation in, the node's height and the
  earliest safe refund height c + 129 (about 22 minutes after c). The
  explorer's "height" of the delivery is its signing height, not c. Refund
  with `ownerRefund(id)` only once it prints `safe to refund: yes` on this
  node AND on a second node you run independently of it (run the command on
  that node's host): the bot and this check trust the node they ask, and a
  node on a minority branch can show a cancellation the network never saw.
  A fork rewind or a start-up rewind to a consistent tip removes at most 128
  blocks below the tip; until then it can undo the cancellation and the
  delivery can still settle, so an earlier refund can pay the buyer twice.
  129 is no hard bound: two fork rewinds in a row, or a start-up that finds
  no consistent tip within 128 blocks, can go deeper - both need an
  attacker who out-produces the network. If the delivery reads in escrow
  again, the cancellation was undone: send a new one before the escrow ends
  and start again. After the restart the bot counts the same 129 blocks
  from c, then marks the record `halted` and alerts. The cancellation is
  itself a hot-account transaction the store does not know: before the
  restart run `go run ./cmd/saleBot ack-hot-tx -store <store> -hash
  <cancellation hash> -note "cancel of purchase N"` (add `-confirm` if it
  refuses over in-flight `accept-sent`/`accepted` purchases: this store was
  not restored), or the guard stops new accepts and deliveries until you do.
- **Delivery signed but never included** (the node does not have it on chain:
  unknown, or only in the pending pool): until it expires anyone holding the
  bytes can still get it included, and a fork rewind of up to 128 blocks can
  bring back a block that included it. Wait until the QWID height is above
  its stamped height + 8640 + 128 (the bot's "expired unincluded" alert
  gives both numbers; it fires at + 8640 + 129), confirm with `DETS` on this
  node and a second, independent node that the hash is not on chain, then
  `ownerRefund(id)`. No balance sweep is needed. The record is
  `halted` (or becomes so after the restart).
- **Delivery settled**: the buyer has the QWD. No refund.

### Alternative refund recipient

The purchasing wallet may use `cancelPurchaseTo(id, recipient)` during withdrawal or `refundTo(id, recipient)` after the delivery deadline. This lets a contract wallet that rejects incoming ETH select a payable recipient. Token transfers remain subject to the USDC contract. The Safe and bot may initiate refunds only to the original buyer.

## After a primary-scheme pause

When the chain votes the primary signature scheme paused, every delivery
must be signed with the secondary scheme. The hot account was opened with a
**commitment** to its spare key's address, not with the spare key itself, so
until the spare is registered the node would refuse every delivery. The bot
checks this each pass (RPC `PUBA`: the wallet's OWN key of the scheme in
force is registered as the newest key of its slot - its address, the hash
of the key bytes, is the last key in force of that slot, since the node
verifies a key-less transaction with the newest one; a different key of the
same length does not count) and,
while it fails, accepts nothing and builds nothing; purchases stay
`Pending` (buyer refund from day 15 if it lasts) or `accepted` (waiting), and
it alerts once.

To resume, register the committed spare. The registration is itself a
hot-account transaction the store does not know, so the restored-store guard
would block on it; acknowledge it:

1. Stop the bot (`SIGTERM`, wait for it to exit).
2. On the node host, in the web UI with the hot wallet loaded, press
   "Register Key": with the primary paused, the web UI registers the
   committed spare key, signed by that key itself. The committed spare's own
   (pure) registration is exempt from the pause. Note its hash.
3. `go run ./cmd/saleBot ack-hot-tx -store <store> -hash <registration hash>
   -note "spare registration"`. If it refuses because of `accept-sent` or
   `accepted` records (normal while purchases are in flight) and this store
   was not restored, add `-confirm`.
4. Restart the bot. Once the registration's block is applied, `PUBA` (the
   web UI's key info) shows the spare as the newest key of the live scheme
   and the bot resumes within one poll.

## After a scheme replacement

When the chain replaces a signature scheme, the hot wallet's keys and
signers are those it loaded at startup: the bot alerts `signature scheme
replaced since the bot started: restart the bot (and register the new key)`
and accepts and builds nothing. Stop the bot, restart it (the wallet then
derives the new scheme's key from its recovery phrase), and register that
key: stop the bot again, send it from the web UI with "Register Key"
(hot wallet loaded), `ack-hot-tx` the registration hash (with `-confirm`
if it names in-flight purchases of a store that was not restored), and
restart. Until
the new key is registered the bot alerts `cannot sign deliveries` and waits.

## Watchdog alert

The watchdog compares every pending transaction from the hot account with
the stored deliveries and acknowledged transactions; the restored-store
guard does the same for the hot account's on-chain history. The pending
check is best-effort (the node lists at most 50 entries per pool). While
either finds an unknown transaction the bot accepts nothing and builds
nothing. On an alert:

1. Check whether it is one of ours: an escrow cancellation from the refund
   procedure above, or a transfer the Foundation made from the hot account
   by hand. If so, stop the bot, run `go run ./cmd/saleBot ack-hot-tx
   -store <store> -hash H -note "<what it was>"` (with `-confirm` if it
   refuses over in-flight purchases and the store was not restored), and
   restart. (To avoid the
   pause, acknowledge a Foundation transaction as soon as its hash is
   known, before or right after sending it.)
2. Otherwise treat the hot key as compromised. Every transfer from the hot
   account waits out the 2-hour escrow delay, which is your time to act.
   - Stop the bot and `pause()` the sale (Safe), so nothing new is accepted
     or signed from the compromised account.
   - Cancel the foreign transfer with an escrow cancellation transaction from
     the hot account (web UI, Cancel). An escrow cancellation applies in its
     block and cannot itself be cancelled, so the thief cannot undo it.
   - Move the remaining balance to the QWID multisig. That transfer is itself
     held in escrow for 2 hours, and the thief, holding the same key, can
     cancel it (and any later sweep); keep watching, and repeat or cancel
     the thief's transfers as needed.
   - Set up a new hot account (above) and restart the bot with it, keeping
     the same store. Deliveries already signed from the old account keep
     being tracked by hash; let them settle, or cancel and owner-refund them
     (procedure above, bot stopped). The restored-store guard restarts for
     the new account at its current sent count (alert `hot account changed:
     restored-store guard restarted for the new account`); the old
     account's later transactions are no longer watched by the bot, so keep
     watching it by hand. The new account's own setup transactions (opening
     registration, escrow delay) are below that count and need no
     acknowledgement.
   - Unpause when the new account is funded.

## Price change and pause

Both are Safe transactions on the contract:

- `setPrice(priceUsd)`: USD per whole QWD with 8 decimals
  (`10000000` = 0.10 USD). Buyers are protected by their `minQwd`: a purchase
  quoted before the change and mined after it reverts rather than giving
  fewer QWD.
- `setLimits(minUsd, maxUsd)`, `setRemainingQwd(amount)`: as at deployment.
- `pause()` / `unpause()`: pausing stops new purchases only. Settlement
  (`accept`, `confirm`, `reject`, refunds) keeps working, so the bot finishes
  what is in flight.

## Confirmer key rotation

1. Generate a new key and write it to a file with mode `0600`. Fund the new
   address with ETH for gas.
2. Stop the bot (`SIGTERM`; it finishes the current pass).
3. From the Safe: `setConfirmer(newAddress)`. Wait until it is mined.
4. Restart the bot with `-confirmer-key` pointing at the new file. It
   refuses to start while the key does not match `confirmer()`.
5. Move any ETH left on the old address out, and destroy the old key file.

In-flight purchases are unaffected: the store carries over and the contract
does not care which confirmer accepted a purchase.

## Campaign deployment and buyer claims

The paid deployment script requires an independently reviewed campaign artifact commitment in source. It currently refuses to broadcast. The checkout-only Sepolia script remains available. The paid campaign requires a `BUYER_CAP_USD` below the campaign hard cap and above zero (USD with 8 decimals). The owner can adjust it within that range.

For the funded light-client deployment set `VOUCHER_SIGNER`, `BRIDGE_CODEHASH`, `CLIENT_CODEHASH`, `VERIFIER_CODEHASH`, `PROOF_BACKEND_CODEHASH`, `QWID_GENESIS_PROGRAM`, `QWID_BLOCK_PROGRAM`, `QWID_BATCH_PROGRAM`, `QWID_SETTLEMENT_PROGRAM`, `QWID_GENESIS`, `QWID_GENESIS_CONTEXT`, `QWID_CONFIRMATIONS`, `QWID_CHAIN_TAG` and `QWID_HOT_ACCOUNT` from the reviewed campaign artifacts. A funded deployment requires recipient vouchers for the life of the contract. The sale bot reads an approved JSON file containing `"Mode": "light-client"`, `ChainGenesis` (Ethereum genesis block hash), `SaleCode`, `BridgeCode`, `ClientCode`, `VerifierCode`, `ProofBackendCode` (Keccak-256 hashes of the deployed runtimes including immutables), `Bridge`, `Client`, `Verifier`, `ProofBackend` (addresses), and the durations `DeliveryBudgetSeconds` and `ProvingAndRelaySeconds`. Measure proof generation, relay and mining time for the campaign. The total budget must also cover the 720-block escrow, bridge confirmation depth and client contest interval. The second Ethereum endpoint must have an independent operator. The bot checks its finalized order and the client's liveness before signing a delivery.

An attested deployment runs `DeployAttested` (`ethereum/sale/script/Deploy.s.sol`) with the sale's variables and `DEPLOYER`, `ATTESTER_0`..`ATTESTER_2`, `QWID_CHAIN_TAG` and `QWID_HOT_ACCOUNT`. It refuses until `APPROVED_ATTESTED_COMMITMENT` in its source holds the owner's approval of exactly that chain, attester set, chain tag and hot account, and it refuses an attester that holds a seller role. Its manifest carries `"Mode": "attested"`, `ChainGenesis`, `SaleCode`, `BridgeCode`, `Bridge`, `Attesters` (the three addresses, in the bridge's order `attester0`..`attester2`), `DeliveryAccount` (the QWID hot account, `QWID_HOT_ACCOUNT`, 20-byte hex) and `ChainTag` (`QWID_CHAIN_TAG`, 32-byte hex) - the values the approved commitment names - and `DeliveryBudgetSeconds` (at least 9,915 s: the 720-block escrow, a 180-block inclusion allowance and their variance), and no light-client field: a manifest mixing the two modes is refused. At start the bot checks the bridge's code, its three attesters, its `deliveryAccount()` and `qwidChainTag()` against the manifest and that no attester is the sale's owner, pending owner, confirmer, treasury or voucher signer; before each acceptance and delivery it checks the bridge's code, attesters, delivery account and chain tag again. Attesters take the delivery account and chain tag from the manifest, so give each attester the approved manifest, not one rebuilt from an Ethereum endpoint.

The website's sale routes (`/api/sale/challenge`, `/api/sale/checkout`, `/api/sale/voucher`) open only for an account whose email address is confirmed, whether `SALE_VOUCHER_KEY_FILE` is set (KYC gate on) or not; any other gets 403 "Confirm your email address before buying QWD".

Set `SALE_DEPLOY_BLOCK` to the Ethereum block of the QwidSale deployment (a decimal number). The website serves it as `deployBlock` in `/api/sale/config`. Unset is 0. A value that is not a decimal block number makes the sale unavailable, the same as a bad chain id. The Buy QWD page scans Confirmed logs from the later of that block and the purchase's own block, at most 10,000 blocks at a time (a range the Ethereum provider refuses is halved for the next refresh, down to one block, and stays at the size the provider served), and the next refresh continues from the block after the one just scanned; a range that reached the newest block is scanned again, since a provider can list a delivery log a little after its block. Set it in production: unset, a purchase whose block the page never stored is scanned from block 0, 10,000 blocks per refresh. After a failed query of one block that purchase waits twice as long, from 15 seconds up to 10 minutes.

The website signs vouchers only within `SALE_USER_BUDGET_USD`, a budget per KYC-approved website account in USD base units (8 decimals: `200000000000` is 2,000 USD).
- While `SALE_VOUCHER_KEY_FILE` is set and the budget is unset, zero or malformed, no voucher is signed (503).
- Each voucher's `maxUsd` is charged to the account's `sale_voucher_usd` in `users.json` and saved before the voucher is returned. The page asks for the quoted price plus 2%, and only for an order within the contract's purchase limits: it reads `minUsd`, `maxUsd` and `priceUsd` from the contract at every quote and refuses an amount surely outside them before it asks for a voucher or a USDC approval. When it cannot read them it says so and goes on; the contract decides at the purchase. The website server does not check the limits: it does not read the contract, so a client that skips the page's check can still spend its own account's budget on a voucher the contract will refuse. A request above what is left is refused, with the amount left. The charge checks the account's `kyc_approved` again.
- The website never gives budget back. A voucher that expired or was never used, a voucher withheld because `users.json` could not be made durable (docs/website-runbook.md, "Files"), and a cancelled or refunded purchase, all stay charged. The page says so, and a retry from the same page (same wallet and recipient, an amount the voucher covers) uses its last voucher again while it has more than 5 minutes left - also after the purchase reverted on chain (outside the limits, slippage, a pause, the cap), which leaves the voucher unused. The page drops it once a mined receipt carries the purchase, including the receipt a wallet speed-up attaches when it replaces the original transaction, or the contract refused the voucher itself (expired, used, wrong signer or amount). It shows the purchase number before storing it. When the browser cannot store the number, the same message tells the buyer to note it.
- Because of the 2% headroom, about the last 2% of a budget cannot be spent.
- To grant more: stop the website, lower the account's `sale_voucher_usd` (a whole number of USD base units, quoted or not) or delete it, or raise `SALE_USER_BUDGET_USD` for every account, then start it again. Any other value refuses that account's vouchers as unreadable.
- Before rolling the website back to a version without the budget, keep a copy of `users.json`: that version drops `sale_voucher_usd` at its first save. After rolling forward again, stop the website and restore each account's `sale_voucher_usd` from the copy.
- The budget bounds the vouchers of one website account. It does not bound one person with several approved accounts, so approve one account per person.
- Approve only confirmed accounts. The sale routes refuse an account whose email address is not confirmed (above), so an approval of an unconfirmed sign-up signs nothing. An unconfirmed sign-up can be released and its address registered by someone else.

To cancel before day 14 call `cancelPurchase(id)` from the buying wallet. From day 15 call `refund(id)` for a Pending purchase, from day 22 for an Accepted one. The caller pays Ethereum gas. Check `refundDue(id)` after the receipt. A positive value is the original asset still owed to the buyer. From that same wallet call `claimRefund(id, receivingAddress)` directly on Ethereum to collect it. The receiving address must be able to receive the original ETH or USDC. Neither a backend nor a treasury signature is needed.

## Attester procedure

Attested mode only. Each attester keeps its key, its QWID node and its Ethereum endpoint to itself, and never takes another attester's or the seller's word for a delivery. Run your own QWID node of this version (it must answer `CRED`) on the same network as the bridge, synced, on the host where you run the command. Keep the attester key in a file of mode `0600` holding the hex private key, and keep a little ETH on its address for gas.

For a purchase the bot has delivered (its id, and the delivery's QWID transaction hash from the bot's log, the store or the hot account's history):

```bash
go run ./cmd/saleBot attest \
  -eth-rpc <your Ethereum RPC> \
  -deployment <the approved attested manifest> \
  -contract 0x<QwidSale> \
  -attester-key /path/to/attester.key \
  -id <purchase id> -tx <delivery hash, 64 hex digits> \
  [-node 127.0.0.1] [-dry-run]
```

It reads the statement it signs from Ethereum, never from the command line: the purchase at Ethereum's finalized block (it must be Accepted), its recipient, amount and `createdAt`, after checking the manifest against the deployed code. The delivery account and QWID chain tag it checks your node against are the manifest's (`DeliveryAccount`, `ChainTag`), compared with the bridge's: the bridge puts its own into the statement, so an Ethereum endpoint that answered others could make you approve another sale's delivery. Then it asks your node, and approves only when all of these hold:

- your node is on the network the bridge names;
- the node holds a settled escrow credit for the hash (`CRED`): the transfer included in a block stamped at or after `createdAt + 14 days`, credited by its escrow settlement in a block stamped before `createdAt + 15 days`;
- the node stores the crediting block, and it is at least 129 blocks below the node's tip (one more than any rewind removes);
- the transaction is on chain (`confirmed_db`), hashes to the given hash, and is a plain transfer of exactly the purchase's amount to its recipient, from the bridge's delivery account, with the purchase id as nonce;
- the node holds no cancellation or expiry for it;
- the credit and the crediting block read the same a second time.

Any other answer, or no answer, is a refusal that names the reason (for example `only 37 below the tip 1797: run it again from height 1889`).

The tool checks the depth only against your own node, which cannot tell whether it is synced or on the network's majority branch. So run it first with `-dry-run`: it runs every check and, instead of approving, prints the crediting block S, its hash and your node's tip; it never loads the attester key (`-attester-key` may be left out) and sends nothing. Compare them with a second, independent QWID node (another operator's, or a public explorer of the network): the block at S must have the same hash there, and its tip must be close to yours (not far above: then your node is behind or on another branch). Do not approve until they agree; then run the command again without `-dry-run`. The approval is simulated first: one that would revert, such as a second approval by the same attester, sends nothing. It prints the Ethereum transaction once it is mined. Two approvals of the same statement let the confirmer's `confirm` pay the treasury. An approval is final: it cannot be withdrawn.

When an attester is lost or compromised, the attester set cannot change: deploy a new campaign. Two attesters acting together can release a payment for QWD that was never delivered; this is the trust buyers are told about.

## Restore a hosted welcome wallet

The website keeps the signing wallet for the 15 welcome QWD. The customer should transfer these QWD to a wallet they control. Purchased QWD go to the separately verified external address. For a hosted account the encrypted wallet file and its unlock password are required for restoration. The operator should restore a copy of the account directory into an isolated directory and unlock the copy using the original wallet number, password and chain settings. Compare the main address and the derived recovery commitment at the on-chain index against the original. Preserve the encrypted recovery root when rotating keys or changing the password. A pre-migration file requires an offline migration with `resetWallet file-recovery SOURCE NEW_BACKUP` before an opening that uses its new commitment. Preserve the new backup. The regression test `TestFileRecoveryMigrationAndBackups` restores a separate file and checks the address, commitment and replacement signing key.
