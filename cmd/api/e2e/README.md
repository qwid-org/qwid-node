# End-to-end run of cmd/api

`run.sh` starts three real validator nodes and two `cmd/api` services (beside
nodes 1 and 2) in Docker and checks the API against them. It needs no sudo:
Docker usable by the user, the `ubuntu:22.04` image, `jq`, `python3`, the Go
toolchain and the node's build dependencies (liboqs under `/usr/local/lib`,
which is mounted into the containers).

```bash
cmd/api/e2e/run.sh            # about 6 minutes; removes its containers and network at the end
KEEP=1 cmd/api/e2e/run.sh     # leave everything running to look around
```

It makes its own network from `genesis/testdata/genesis-3e.json` - three
validators, ID 1, block interval 3 s, a new chain tag each run - in a temporary
directory, on the Docker network `qwid-api-e2e` (172.29.77.0/24), containers
`e2e-n1..3`, `e2e-api1`, `e2e-api2`. `tool/` is the client: it makes the
wallets and signs each transfer offline from what `/v1/network` answered (chain
tag, numeric chain ID and height). The script POSTs the bytes to
`/v1/transactions`. API 1 uses `-genesis`. API 2 learns both values from RPC.

The fork (check d): node 1 is disconnected from the network, a transfer is
submitted to it and it includes it on its own branch; node 1 is then frozen
(`docker pause`) so that the other two outgrow it, and reconnected.

## The phone wallet section

Section f runs `mobile/cmd/qwidcore` - the Go core the QWIDChain app binds
(`mobile/core`, `mobile/bind`) - with an empty HOME, as the phone would: the
core's self-test, an address from a 24-word phrase, funding of the unopened
address, the opening the core signs (key in force, the other key's id as the
spare, the recovery commitment set), a transfer, the wallet's balance and
history, the recipient's deposit credit, and the same bytes posted twice. It
does not run the app itself, nor anything on a phone.

## What it does not cover

Not run, here or anywhere against a real node - unit tests with the fake node
only:

- transfers of an **escrow** account (held, settled through `CRED`, cancelled);
- transfers of a **multisig** account (held, approved, expired, and the
  deferred decision for history read late);
- a fork deeper than a few blocks, and the indexer's stop at more than 128;
- a first sync of a long chain, and load;
- a voted signature-scheme change;
- rate limits and API keys over a real proxy.

## Recorded run

2026-12-13, branch `feat/mobile-wallet` (with the phone wallet section), liboqs
0.13.0-dev, Docker on Linux x86-64. Exit status 0.

```
== build (<state dir>)
== wallets and genesis
chain tag: 34605fc5a9f00944a1d35ae64db6fedd19774ff4426e70e41d6d668677015f46
== three nodes and two APIs
== sync
PASS  both APIs indexed their node to its tip
== a. network
PASS  chain tag equals genesisTool's (34605fc5a9f00944a1d35ae64db6fedd19774ff4426e70e41d6d668677015f46)
PASS  validator 2's liquid balance is its genesis grant
PASS  its history is the genesis transfer, credited at block 0
PASS  its two genesis keys are registered
== b. a transfer signed offline and submitted through the API
PASS  submission accepted (202, pending)
PASS  HTTP 202
PASS  status right after: pending, amount and fee as signed
PASS  pending -> confirmed
PASS  confirmed with a credit height and confirmations
PASS  the recipient's history lists it as received
PASS  the recipient's balance is the amount
PASS  the sender's history lists it as sent, newest first
PASS  the deposit feed has exactly one credit
PASS  the API beside node 2 indexed the same transfer
== c. the same bytes again
PASS  a confirmed transaction resubmitted: 202 (already known)
PASS  still one credit
PASS  a trailing byte: 400, nothing sent
== d. a fork: node 1 alone includes a transfer, the other two outgrow it
PASS  submitted to the cut-off node
PASS  the cut-off node included it
PASS  API 1 credited it on its branch
PASS  with its node frozen the API reports node:false and keeps answering
PASS  nodes 2 and 3 are past block 19
PASS  the majority branch does not know the transfer
PASS  after healing the feed continues with a revert of that credit
PASS  blocks 12, 13, 14, 18 are the same on both APIs
PASS  the transfer was included again by itself at block 22 (balance 777)
      status of the orphaned transfer on API 1: 200 {"amount":"777","confirmations":9,"creditHeight":22,"fee":"300000","final":false,"hash":"2e82e27fff349321f7715daea157ca2b09f722fb70f531b9e8c46134d5d741b6","heig
PASS  resent after the fork: a new credit follows the revert
PASS  the whole feed for that address: credit, revert, credit
== e. restart of the API
PASS  the API is back at its node's tip
PASS  the old cursor is accepted and returns nothing new
PASS  same index id, same position (18c48619f8f87f5e.3)
PASS  the feed from the start is the same event with the same seq
== f. a phone wallet: the mobile core (mobile/cmd/qwidcore) opens its account and sends
PASS  the core's self-test passes on an empty HOME
PASS  address from the phrase: 1a78b81c590fd1b259c2fcc6656082bb6dbce63e
PASS  before anything: no key in force, no commitment, nothing bound elsewhere
PASS  funded with 5 QWD (an unopened address receives)
PASS  the opening is accepted (202)
PASS  the opening is confirmed
PASS  after it: the primary key is in force, the other key's id is the spare
PASS  and the recovery commitment is set (in force or pending)
PASS  the transfer of 1.25 QWD is accepted (202)
PASS  the transfer is confirmed
PASS  as signed: amount 125000000, fee 300000
PASS  the recipient holds 1.25 QWD
PASS  the wallet holds 5 - 1.25 - both fees
PASS  its history, newest first: transfer, opening, funding
PASS  the deposit feed credits the recipient once
PASS  the same bytes again: 202
PASS  still one credit
== result: 50 passed, 0 failed (state in <state dir>)
```

Two later sections are not in the listing above: `g` (staking from the phone
core: stake, the pacing refusal, reward withdrawal, unstake) and `h` (the
phone core registers the wallet's committed spare key, signed by itself, and
`/keys` then lists two keys in force). A full run on 2026-12-13 ended
`result: 78 passed, 0 failed`. A pause or a replacement of a signature scheme
cannot be voted on this harness in reasonable time: those paths are covered by
the core's parity tests only.
