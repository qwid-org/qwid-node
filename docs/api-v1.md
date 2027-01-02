# QWID public API, version 1

`cmd/api` serves this interface over HTTP beside one QWID node. It reads the
chain and relays transactions a client signed. It holds no key, signs nothing
and builds no transaction for a client. Operation: `docs/api-runbook.md`.

The same interface as an OpenAPI 3.1 description, for tools and AI agents:
`GET /v1/openapi.json` (`cmd/api/httpapi/openapi.json`). It has no top-level
`chainId`, like the plain-text supply figures; any origin may read it.

## Conventions

- Every path starts with `/v1`. Every JSON response has a numeric top-level
  `chainId` (1 for QWID mainnet), including errors, cached data and empty lists.
  For a failed submission it identifies the network served by the API, even
  if the submitted transaction was signed for a different network.
- The API also sends `X-QWID-Chain-ID` in decimal on every response, including
  bodyless `OPTIONS` and `HEAD` responses. Allowed CORS origins can read it.
  Examples below use test network 23.
- Hashes are lowercase hexadecimal without a prefix, 64 characters. Addresses
  and key ids have a checksummed text form: see "Addresses" below.
- **Amounts are decimal strings of base units** (1 QWD = 100,000,000 base
  units), never floats. The one exception is `/v1/supply/{figure}`. Heights and counts are numbers.
- An error is `{"chainId":23,"error":{"code":"...","message":"..."}}`.
  Use `code` in software and show the message to the user.

| HTTP | code | meaning |
|---|---|---|
| 400 | `bad_request` | the request is malformed (also 405: wrong method) |
| 400 | `too_many_addresses` | more than 1,000 addresses in a deposit query |
| 404 | `not_found` | no such route, block or transaction |
| 404 | `disabled` | the operator turned the contract routes off |
| 409 | `cursor_from_another_index` | the deposit cursor is of another index |
| 413 | `body_too_large` | the body or the transaction is too large |
| 422 | `tx_rejected` | the node refused the transaction; it was not taken |
| 429 | `rate_limited` | too many requests; wait `Retry-After` seconds |
| 500 | `internal_error` | the service could not read its index |
| 503 | `node_unavailable` | the node did not answer; try again |
| 503 | `too_slow` | a simulation ran out of the node's time; another try will most likely too |
| 503 | `busy` | a contract call is already running, or the node is applying a block; try again in a moment |
| 504 | `outcome_unknown` | the node did not confirm a submission |

Limits, per source address per minute (an IPv6 source is its /64, and its /48 at
four times the figure): 120 reads, 10 submissions, 60 deposit queries, 30 contract
reads, 10 contract simulations. A request
with header `X-API-Key` naming a key the operator issued is limited per key at
ten times these.

## Confirmations and "final"

The service follows the node into its own index. `indexedHeight` is how far the
index is; `nodeHeight` is the node's height.

`confirmations` of something decided at height h is `indexedHeight - h + 1`.
`final` is true once it has more than 128 confirmations: the node never follows
a fork that removes a block more than 128 below its tip (about 21 minutes).
**The chain has no finality.** `final` means "this node will not rewind below
it", not "no node ever will". Choose the depth you credit at; 129 is the depth
at which this service stops expecting reverts.

## Transaction states and kinds

| state | meaning |
|---|---|
| `pending` | the node holds it in its pool; no block includes it yet (with `"indexing": true`: a block includes it and the index has not reached it) |
| `held` | a block includes it and its value has not moved: it waits in the escrow or multisig pool, or the index has not yet decided whether it was held |
| `confirmed` | a block includes it and any hold has cleared. A transfer reached the recipient at `creditHeight`. For contracts check `executionStatus`. |
| `cancelled` | a held escrow transfer its sender cancelled; the value never moved |
| `expired` | a held multisig transfer that was not approved in time, or could not be paid; the value never moved |

`executionStatus` reports the recorded outcome for contract deployments, calls
and DEX operations. Check it even when `state` is `confirmed` and `final` is true.
A failed transaction can be included in a block and incur a fee.

| executionStatus | meaning |
|---|---|
| `completed` | Execution succeeded. |
| `failed` | Execution failed, for example because the call reverted or ran out of gas. |
| `unknown` | No recorded outcome is available or applicable. This includes pending and unindexed transactions, older records without an outcome and ordinary transfers. |

A `failed` transaction also carries `executionReason`: `execution reverted: <message>`
when the contract gave a message, `execution reverted` when it gave none, or
another failure such as `out of gas`. The contract writes the message, so show it
as plain text. Transactions executed before the node recorded messages show
`execution reverted` alone. A `completed` deployment carries `contractAddress` (and
`contractAddressHex`), the contract it created. The transaction and the account's
history both have these fields.

| kind | meaning |
|---|---|
| `transfer` | QWD from sender to recipient |
| `contract` | a contract call or deployment (any transaction carrying data to an ordinary address) |
| `staking` | stake, unstake, lock or reward withdrawal (recipient is a delegated or reward account) |
| `registration` | a key registration, account opening or commitment change |
| `recovery` | a recovery bind or reveal |
| `approval` | a multisig approval; `refersTo` is the transfer it approves |
| `other` | a policy change, a policy cancel, an escrow cancellation (`refersTo` its target), or a transaction to delegated account 512, which moves nothing |

A pending transaction is lost when the node restarts (the node's pool is not
persisted), and a fork can remove the block of an included one without the
node pooling it again: its status then answers 404. Submit the same bytes
again - never a newly signed transaction while the first may still be
included.

## What counts as a credit

Only a `transfer` with a positive amount from one address to another credits
its recipient. The index records when the value actually reached the balance:

- **Plain transfer**: at the block that includes it. `creditHeight` = `height`.
- **Transfer from an escrow account**: the block only starts the sender's
  delay. It is `held`, with no `creditHeight`, until the delay ends and the
  node settles it; `creditHeight` is the settling block. The sender may cancel
  it before that: `cancelled`, never a credit.
- **Transfer from a multisig account**: `held` until enough signers approved;
  `creditHeight` is the block of the settling approval. Unapproved in time:
  `expired`, never a credit.
- The index decides nothing about a transfer of an escrow or multisig account
  from a single read of the node. A settlement or a void is recorded when the
  block that made it is indexed, so its credit or its `cancelled`/`expired`
  state appears one block after that block at the earliest. A transfer such an
  account sent before its policy took force was never held; the index shows it
  `held` until it is sure - one block for a multisig account, about 64 blocks
  for an escrow account - and then credits it at its own block. A credit may
  therefore appear **late**; the rules are built so that it is never early and
  never given twice.
- A transfer carrying a lock (its amount goes into the recipient's stake, not
  its balance; kind `staking`) and a transfer to oneself credit nothing.

**Not indexed: QWD a contract moves.** A contract call can send QWD to any
address during execution; that is not a transaction and appears in no history
and no deposit event. A `contract` transaction with an amount is listed with
its kind and credits nobody here. If you accept deposits only as plain
transfers, tell your users; in any case reconcile the sum of your credits with
`balance` from `/v1/accounts/{address}`.

## Routes

### GET /v1/health

`{"chainId":23,"node":true,"indexed":1200,"nodeHeight":1200,"lag":0,"stopped":""}`. Always
200. `node` false: the node does not answer. `stopped` non-empty: the indexer
stopped for good and the operator must act; reads still answer from the index
as it stands.

### GET /v1/network

```json
{"chainTag":"<64 hex>","chainId":23,"nodeHeight":1200,"indexedHeight":1200,
 "tipHash":"<64 hex>","finalityDepth":128,"defaultGasPrice":"10",
 "schemes":{"primary":{"name":"Falcon-padded-512","publicKeyBytes":897,"signatureBytes":666,"paused":false},
            "secondary":{"name":"MAYO-2","publicKeyBytes":4912,"signatureBytes":186,"paused":true}},
 "blockInterval":10,"maxGasPrice":"100000"}
```

Use `chainId` in the transaction body and check `chainTag` against the
expected genesis before signing. Different genesis files can share a numeric
ID. Only this route returns the tag. A block hash, an address or a tag alone
cannot tell a client the numeric ID.

`schemes` lists the active signature configuration. A chain vote can change
it. `paused` on the secondary is the normal state: it is the spare, held in
reserve while the primary is live; sign transactions with the scheme that is
not paused. `blockInterval` and `maxGasPrice` appear only when the operator started
the service with the network's genesis file. Cached for one second.
`nodeHeight` is the height to stamp a new transaction with.

### GET /v1/stats/daily

```
{"chainId":1,"height":66258,"time":1798808061,"blocks":8642,"transactions":38,
 "senders":9,"fees":"412000000"}
```

What the blocks of the last 24 hours hold, counted back from the time of the newest
indexed block (`height`, `time`). `senders` are different accounts; `fees` is what
all these transactions paid, in base units. Read at most once a minute; 404 while no
block is indexed.

### GET /v1/supply

```json
{"chainId":1,"height":17831,"decimals":8,"total":"23066503420113152","circulating":"1066503420113152",
 "max":"230000000000000000",
 "nonCirculating":[{"address":"qwd2…","addressHex":"…","label":"Treasury","balance":"21800000000000000","staked":"200000000000000"}]}
```

`total` is the supply recorded in the block at `height`. `circulating` is `total`
less what the accounts in `nonCirculating` hold: `balance`, and `staked`, which
includes rewards not yet withdrawn. The operator of the service names these
accounts (`-non-circulating`). If none is named, `circulating` is absent and the
list is empty. `max` is a genesis value and appears only when the service runs
with `-genesis`. All figures are of one block, read at most once a block
interval. If one of them cannot be read, the answer is 503, never a partial sum.

### GET /v1/supply/total, /v1/supply/circulating and /v1/supply/max

One figure as plain text and **in QWD, not in base units**, for example
`230665034.20113152`: the form coin listing sites read. `circulating` and `max`
answer 404 when the service does not know them. Any origin may read the supply
routes.

### GET /v1/blocks/{height} and /v1/blocks/latest

`{"chainId","height","hash","parentHash","time","producer","transactions":["<hash>",...],"confirmations","final"}`.
`time` is the block's Unix second, `producer` its delegated account's address.
`latest` is the highest indexed block. Above the index: 404.

### Addresses

An address is 20 bytes. People read and type it as text:

    qwd2 + 32 characters + 6 checksum characters     (42 characters, lowercase)
    e.g. qwd2qqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqq4c8y4e  (the zero address)

`qwd` is the prefix, `2` the version of the address rules, the rest is the 20
bytes in 5-bit groups over bech32's alphabet `qpzry9x8gf2tvdw0s3jn54khce6mua7l`
and a bech32m checksum computed with the prefix `qwd` (there is no `1`
separator, so a standard bech32 decoder does not read it: insert `1` after
`qwd` to check one with a bech32m library). A key id is written the same way
under the prefix `qwdkey` (45 characters), so it cannot be used as an address.

- **In requests** (paths, query values, JSON bodies) an address is the text
  form - all-lowercase or all-uppercase - or `0x` followed by 40 hex digits. A
  `keyId` is the `qwdkey2…` form or `0x` + 40 hex. Bare 40 hex digits are
  refused (400 `bad_request`, the message says to put `0x` in front): they
  carry no checksum. A mistyped text form is 400 naming the checksum.
- **In replies** every field holding an address carries the text form, and a
  sibling `<field>Hex` the 40 hex digits: `address`/`addressHex`,
  `sender`/`senderHex`, `recipient`/`recipientHex`,
  `counterparty`/`counterpartyHex`, `operator`/`operatorHex`,
  `pendingOperator`/`pendingOperatorHex`, `producer`/`producerHex`, the list
  `multisigSigners`/`multisigSignersHex`. Key ids likewise: `keyId`/`keyIdHex`,
  `spareCommit`/`spareCommitHex`, `sparePending`/`sparePendingHex`, the list
  `boundElsewhere`/`boundElsewhereHex`. An address that is absent is `""` in
  both. `recoveryCommit` and `recoveryPending` are commitment hashes, not
  addresses: 40 hex digits, as before. Hashes stay hex.

Compare and store the `…Hex` value; show the text form.

### GET /v1/accounts/{address}

```json
{"chainId":23,"address":"qwd2…","addressHex":"<40 hex>","balance":"1500000000","sentCount":3,"receivedCount":7,"height":1200,
 "policy":{"escrowDelay":0,"multisigThreshold":0,"multisigSigners":[]},
 "pendingPolicy":{"escrowDelay":8640,"multisigThreshold":0,"multisigSigners":[],"takesForceAt":61000}}
```

`balance` is the node's liquid balance at `height` (staked and locked coins are
not in it). An address the chain never saw answers a balance of `"0"`.
`pendingPolicy` is present only while a policy waits to take force.

### GET /v1/accounts/{address}/keys?keyId=<key id>&keyId=...

What a wallet needs before it builds an opening or a key registration:
`hasPrimary`, `hasSecondary`, `anyPrimary`, `anySecondary`, `recoveryCommit`,
`recoveryPending` (commitment hashes, hex, `""` when none), `spareCommit`, `sparePending` (key ids, `""` when none),
`keys` (`[{"keyId","keyIdHex","primary","scheme"}]`, the keys in force, in registration order; `scheme` is the
key's signature scheme, which is part of its id: `keyId` = H160(LB("QWID-key-v2") ‖ LB(scheme) ‖ key)) and
`boundElsewhere` (those of the up to 32 `keyId` values that are bound to another
identity). When the node cannot read its key registry the answer is 503, never
"no keys": do not open an account on a 503.

### GET /v1/accounts/{address}/transactions?cursor=&limit=

History from the index, newest first. `limit` 1..100, default 50.

```json
{"chainId":23,"transactions":[{"hash","kind","state","executionStatus","sender","recipient","amount","fee","height",
                  "creditHeight","confirmations","final","direction","counterparty"}],
 "next":"<cursor or empty>","indexedHeight":1200}
```

`direction` is `sent`, `received` or `self`. `creditHeight` is absent while
there is no credit. Pass `next` as `cursor` for the following page; an empty
`next` is the end. Pending transactions are not in the history (read them by
hash).

### GET /v1/accounts/{address}/staking

The account's staking positions as the node holds them at `height`, ascending
by delegated account.

```json
{"chainId":23,"height": 5600, "pacingBlocks": 36, "minStake": "100000000000",
 "positions": [{"id": 1, "address": "qwd2…", "addressHex": "0001000000000000000000000000000000000000",
   "staked": "200000000000", "withdrawable": "4140000", "locked": "0",
   "lastStakeHeight": 5500, "nextChangeAt": 5536, "operational": false, "locks": []}]}
```

- `withdrawable` is the settled plus the accrued rewards: the most a reward
  withdrawal may take.
- `locked` is what an unstake may not take now; `locks` lists each lock
  (`amount`, `releasePerBlock`, `height`, `sender`).
- `nextChangeAt` is the first block height at which an own stake or unstake on
  the position is accepted (`lastStakeHeight + pacingBlocks`); 0 when nothing
  paces it. Reward withdrawals are not paced.
- `minStake` (the least a stake transaction stakes, and the least an unstake
  leaves unless it leaves nothing) is a genesis value: served only when the
  service runs with `-genesis`.
- A position with `staked` "0" is listed while it still holds rewards or
  paces a new stake.
- 503 when the node does not answer; never an empty list for a reply that
  could not be read.

A stake is a transaction to delegated account `id` (address: the id as two
big-endian bytes, then 18 zero bytes) with a positive amount; an unstake the
same with a negative amount; a reward withdrawal a negative amount to the
address of `id + 256`.

### GET /v1/validators

Every delegated account that holds stake, ascending by id, with what the
indexed blocks say about it. Built at most once a block interval.

```json
{"chainId":23,"height": 5600, "indexedHeight": 5600, "window": 1000,
 "validators": [{"id": 1, "address": "qwd2…", "addressHex": "0001000000000000000000000000000000000000",
   "operator": "qwd2…", "operatorHex": "9c0f...", "hasOperator": true,
   "totalStaked": "100000000000000", "totalStakedApproximate": false, "stakerCount": 3,
   "stats": {"blocksProduced": 998, "lastBlockHeight": 5600, "lastBlockTime": 1797000000,
     "attestations": 0, "lastAttestationHeight": 0,
     "rewardShare": {"blocks": 50, "last": 200, "min": 200, "max": 200}}}]}
```

- `stats` cover the `window` blocks up to `indexedHeight` (block 0 never
  counts); everything else is the node's view at `height`.
- `blocksProduced`: blocks of the window this account produced.
  `attestations`: blocks of the window that EMBED an attestation of this
  account. Whether the chain counted and paid each one (its second-signature
  and pause rules) is not judged here: "included", not "paid".
- `rewardShare`: the operator's share, per mille (0..500), that the producer
  wrote into this account's last up to 50 blocks of the window. It is history:
  the producer sets it per block and may change it in the next one. It applies
  to produced blocks only; attestation pay has no operator share. Absent when
  the account produced no block in the window.
- `totalStaked` is the exact sum of the account's stakers. For an account of
  more than 10,000 stakers, and for the accounts left once one build of the
  list has read 120 pages of stakers (24,000 stakers summed, in ascending
  account order), it is the node's own decimal figure, which the node makes
  from a float, and `totalStakedApproximate` is true.
- `operator` is "" and `hasOperator` false when the account has none;
  `pendingOperator` / `pendingOperatorFrom` appear while a change is recorded.
- There is no "eligible" flag: the node exposes neither the rank nor the
  matured stake its rule needs. What an account did is in `stats`.
- An account without stake is not listed; it can still be staked into.

### POST /v1/transactions

Body `{"raw":"<hex of exactly one signed transaction>"}`.

- **202** `{"chainId":23,"hash":"...","state":"pending","executionStatus":"unknown"}`: the node took it (or already had
  it).
- **400**: not one well-formed transaction whose hash matches its body. Nothing
  was sent.
- **422 `tx_rejected`**, `"resend": true`: the node refused it and did not take
  it. `reason` is one of `pool_full` (sign again at a higher gas price),
  `insufficient_funds`, `height_window` (stamp it with the current height),
  `not_verified` (bad signature, unregistered key, or an account not opened
  yet), `banned`, `hold_fee`, `stake_rule` (the chain does not allow this
  staking operation now: 36 blocks after the position's last stake change,
  the minimum, a withdrawal above the rewards, or an operation of the
  position already pending - the node does not say which), `busy` (send it
  again later), `refused`.
  Sign a **new** transaction (a higher gas price, a new height) only if no
  earlier submission of the refused bytes ended in `outcome_unknown`: such a
  submission may have reached other nodes.
- **504 `outcome_unknown`**, `"resend": false`: the node did not confirm it. It
  may be pending. **Do not sign another**: there is no replacement by fee, and a
  second transaction would pay twice. Read `GET /v1/transactions/{hash}` until
  it is known or absent for longer than your tolerance.

The service sends each submission once and never retries.

### GET /v1/transactions/{hash}

From the index: the history fields without `direction`. Not yet indexed: the
node's view, `state` `pending`, no heights (`"indexing": true` when a block
already includes it). Unknown to both: 404.

### POST /v1/contracts/{address}/read

Runs a read-only call on the node's current state, without a transaction or a
fee. Body `{"data":"0x<calldata>"}`, at most 65,536 bytes of calldata.

```json
{"chainId":23,"status":"ok","output":"0x000...2a","reason":"","gasUsed":"2431","height":1204}
```

- `status`: `ok`; `reverted` (the contract refused: `output` is its revert data
  and `reason` reads `execution reverted: <message>`); `failed` (`reason` says
  why: `out of gas`, `write protection`, ..., or that the contract returned more
  than 65,536 bytes). All three are HTTP 200.
- The caller seen by the contract is the zero address, the gas at most
  1,000,000, and a write fails. An address without code answers `ok` with
  `"output":"0x"`.
- `height` is the block whose state and time the call saw. A fork can still
  replace that block.
- One contract call runs at a time across the service: another one is answered
  503 `busy` at once.

### POST /v1/contracts/simulate

Runs a contract call or a deployment as the next block would, undoes all of it
and answers the gas to declare. Nothing is sent. Body:

```json
{"sender":"qwd2…","recipient":"qwd2…","amount":"0","nonce":"0","data":"0x<calldata or initcode>"}
```

Omit `recipient` to simulate a deployment (at most 49,152 bytes of initcode;
calldata at most 65,536). `amount` is in base units; `amount` and `nonce` may be
omitted.

```json
{"chainId":23,"status":"ok","output":"0x","reason":"","gas":"559947","height":1204}
```

- `status`, `output` and `reason` as for a read. `gas` is `"0"` unless `status`
  is `ok`. A sender without an account, with too little for `amount`, or with an
  escrow or multi-signature policy (a block runs no contract for those) is
  `failed`, with the reason.
- 503 `too_slow`: the node ran out of its 2 s. That says nothing about the
  contract, and trying again will most likely not help.
- `gas` includes a margin of at least 25% and was proven by a run on exactly
  that declaration; where no smaller figure was proven, or the runs took
  over 0.1 s, it is the maximum of one transaction. The whole declared gas is paid for, used or not. The fee is not
  part of the simulation: check that the balance covers it beside `amount`.
- The contract sees the next block's number, PREVRANDAO and price, the current
  time, and the random oracle value of the tip: the next block's does not exist
  yet. State, time and random value can differ when the transaction is included,
  so a quote is no guarantee.
- It has a limit of its own and shares the one-call-at-a-time rule of contract reads.

### POST /v1/deposits/query

Body `{"addresses":["qwd2…" or "0x…",...],"cursor":"<from the last reply>","limit":500}`:
1..1,000 addresses, `limit` 1..1,000.

```json
{"chainId":23,"events":[{"seq":"41","type":"credit","address":"qwd2…","addressHex":"...","txHash":"...","amount":"500",
            "creditHeight":1180,"confirmations":21,"final":false,"reverted":false}],
 "cursor":"9f3c2a17b6d04e55.41","indexedHeight":1200,"nodeHeight":1200}
```

The feed is append-only and ordered by `seq`. Two event types:

- `credit`: `amount` reached `address` at `creditHeight`.
  A credit that a fork has undone since is listed with `"reverted": true`,
  `"confirmations": 0` and `"final": false` - whenever you read it, also from
  an empty cursor - and its `revert` event follows at a higher `seq`,
  possibly on a later page. Never count a credit marked `reverted`.
- `revert`: a credit you were given earlier (same `txHash`, `amount`,
  `creditHeight`) was undone by a fork. The transfer may be credited again
  later by a new `credit` event.

How to consume it:

1. Start with an empty cursor. Store the reply's `cursor` together with what
   you did for its events, atomically.
2. Poll with the stored cursor. Each event is delivered once per cursor
   position; a reply with no events returns the same position.
3. Credit a user when a `credit` reaches the depth you chose (`confirmations`
   grows with `indexedHeight`: recompute it as `indexedHeight - creditHeight +
   1`, or query again). Undo on `revert`.
4. **409 `cursor_from_another_index`**: the operator rebuilt the index or the
   chain restarted from a new genesis. Sequence numbers of the old index mean
   nothing now. Start from an empty cursor and reconcile every event against
   what you already credited, by `txHash`.
5. If `indexedHeight` stays behind `nodeHeight`, the index is catching up or
   stopped (`/v1/health`); events are late, not lost.
