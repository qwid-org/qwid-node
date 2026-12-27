# Listing QWD: integration guide for exchanges

QWD is the native coin of the QWID mainnet, a Layer 1 blockchain with
post-quantum signatures. It is not a token on another chain. This guide covers
what an exchange needs to accept deposits and pay withdrawals.

| | |
|---|---|
| Coin | QWD, 8 decimals (1 QWD = 100,000,000 base units) |
| Mainnet since | 24 December 2026 |
| Chain id | 1 |
| Chain tag | `67b2bae4ecf71ee43360c152cab5456e391f746604e003fb601cb47b1d2dd2a5` |
| Target block time | 10 seconds |
| Consensus | Proof-of-Synergy (proof of stake), no finality |
| Signatures | Falcon-padded-512 active, MAYO-2 as the spare |
| Addresses | `qwd2` and 38 more characters, the last 6 a checksum |
| Memo or tag | **none**: give each customer an address of their own |
| Maximum supply | 2,300,000,000 QWD |
| Explorer | https://explorer.qwid.org |
| Source code | https://github.com/qwid-org/qwid-node (MIT) |
| Contact | support@qwid.org |

## How the parts fit

```
your node (cmd/mining) <- RPC, loopback -> QWID API (cmd/api) <- HTTP -> your systems
                                                                        and your signer
```

Run your own node and your own copy of the API. The public one at
`https://wallet.qwid.org` is the same program: use it to develop against, not
to credit customers. The API holds no key. Signing happens in your signer,
offline if you wish.

1. Build and start a node: [run-a-node.md](run-a-node.md). It needs no stake to
   follow the chain.
2. Start the API beside it: [api-runbook.md](api-runbook.md). Pass `-genesis`,
   so that it refuses any other network.
3. Check `GET /v1/network`: `chainId` must be 1 and `chainTag` the value above.
4. Watch `GET /v1/health`: alert when `node` is false, when `lag` keeps growing
   and when `stopped` is not empty. Stop crediting while any of these holds.

The full interface is in [api-v1.md](api-v1.md), and as OpenAPI 3.1 at
`GET /v1/openapi.json`.

## Addresses

An account is made from a 24-word recovery phrase and has two keys, one for each
signature scheme. Its address is a hash of both. Making one needs no
transaction: an address can receive QWD at once.

`mobile/core` is the signing library in Go, and `mobile/cmd/qwidcore` a small
program on top of it. Both need liboqs 0.13.0. The program works without a
network connection:

```bash
go build -o qwidcore ./mobile/cmd/qwidcore
./qwidcore selftest
./qwidcore address -phrase-file phrase.txt -chain-id 1 \
  -chain-tag 67b2bae4ecf71ee43360c152cab5456e391f746604e003fb601cb47b1d2dd2a5
```

- **One phrase makes one address.** There is no derivation path and no way to
  derive addresses from a public key. Generate and store a phrase for each
  deposit address.
- Store and compare the `addressHex` value. Show customers the `qwd2…` text.
- Accept withdrawal addresses only as `qwd2…` with a valid checksum.

## Deposits

Poll `POST /v1/deposits/query` with up to 1,000 of your addresses per request
and the cursor of the last reply:

```bash
curl -s http://127.0.0.1:8091/v1/deposits/query -H 'Content-Type: application/json' \
  -d '{"addresses":["qwd2…"],"cursor":"","limit":500}'
```

1. Store the returned `cursor` in the same database transaction as the events
   it brought.
2. A `credit` event means the coins reached the address. Credit the customer
   once it has the number of confirmations you chose.
3. A `revert` event undoes an earlier `credit`, because a fork removed its
   block. Never count a credit marked `"reverted": true`.
4. On `409 cursor_from_another_index` start from an empty cursor and compare
   every event by `txHash` with what you already credited.

**Confirmations.** The chain has no finality. A node follows no fork that
removes more than 128 blocks, so `"final": true` appears at 129 confirmations,
about 22 minutes. We recommend waiting for it. The network is young and has few
validators, so be careful with less, above all for large amounts.

**What is not a deposit:**

- A transfer from an escrow or multi-signature account is `held` until its delay
  ends or its signers approve. The sender can still cancel an escrow transfer.
  The feed reports it only when the coins arrive, so follow the feed and not the
  blocks.
- QWD sent by a smart contract, and any transfer that carries data, appears in
  no deposit event. Tell customers to use plain transfers, and compare the sum of
  credits with `balance` from `GET /v1/accounts/{address}`.
- Tokens issued by contracts on QWID are not QWD.

## Withdrawals

**An address must be opened before its first payment.** Opening is a transaction
that registers its key and sets its recovery commitment. It is needed once for
each address that sends, so also for each deposit address you sweep.

| At the default gas price of 10 | Fee |
|---|---|
| Opening an address | 0.01258 QWD |
| Plain transfer | 0.003 QWD |

The fee is taken from the sender on top of the amount. So the first sweep of a
deposit address costs 0.01558 QWD: set your minimum deposit well above it.

Step by step:

1. Read `GET /v1/network` for `nodeHeight` and `schemes`, and
   `GET /v1/accounts/{address}/keys` to see whether the address is opened. On a
   503 wait: it does not mean "no keys".
2. Not opened: sign with `qwidcore opening`, submit, and wait until the key is
   listed under `keys`.
3. Sign the payment offline:

   ```bash
   ./qwidcore transfer -phrase-file phrase.txt -chain-id 1 \
     -chain-tag 67b2bae4ecf71ee43360c152cab5456e391f746604e003fb601cb47b1d2dd2a5 \
     -height <nodeHeight> -to qwd2… -amount 12.5
   ```

   It prints `HASH`, `FEE` in base units and `BYTES`.
4. **Store the hash and the bytes before you send them.**
5. Submit with `POST /v1/transactions` and the body `{"raw":"<BYTES>"}`.
6. Follow `GET /v1/transactions/{hash}` until it is `confirmed` and `final`.

**Never pay twice.** There is no replacement by fee and no account sequence
number: two signed payments are two payments.

- `202`: the node took it.
- `422`: refused and not taken. Sign a new one only if no earlier submission of
  the same bytes ended without an answer.
- `504 outcome_unknown`, a timeout or a lost connection: it may have been taken.
  Submit **the same bytes** again and look the hash up. The node takes the same
  bytes only once.
- A transaction can be included for 8,640 blocks after its `-height`. Only when
  the chain is more than 8,768 blocks (about a day) above that height and the
  hash is still unknown is it safe to sign a replacement.

**Protecting the hot wallet.** The chain itself offers two protections. An
escrow delay holds every payment of an account for a time in which you can cancel
it. A multi-signature account needs the approval of several signers. Either takes
force a week after it is set and cannot be changed afterwards. They suit a cold
or warm wallet; `qwidcore` does not send from such accounts.

## Changes of the signature scheme

Validators can vote to pause a signature scheme or replace it. Watch `schemes`
in `GET /v1/network` and stop withdrawals when `primary.paused` turns true or a
name changes. Deposits continue. Each account then registers its spare key
(`qwidcore register-spare -primary-paused`) and signs with that
(`qwidcore transfer -primary-paused`). The coins stay at the same
address.

An account that stays without its phrase cannot do this. Back up the phrases,
not just the keys.

## Supply and market data

| Route | Reply |
|---|---|
| `GET /v1/supply` | JSON: total, circulating and maximum supply, and the accounts left out of circulation |
| `GET /v1/supply/total` | a bare number of QWD |
| `GET /v1/supply/circulating` | a bare number of QWD |
| `GET /v1/supply/max` | a bare number of QWD |

The price shown by the on-chain oracle is a fixed value and not a market price.
Do not use it as one.

## Before you go live

- [ ] `chainId` and `chainTag` match on your own node
- [ ] a deposit reaches a test customer and is credited once, also after your
      service restarts in the middle
- [ ] a `revert` event takes the credit back (simulate one)
- [ ] a deposit address is opened and swept
- [ ] a withdrawal whose reply is lost is not paid twice
- [ ] alerts on `/v1/health` work
- [ ] phrases are backed up, and a restored one gives the same address
