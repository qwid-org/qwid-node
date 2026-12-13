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
validators, block interval 3 s, a new chain tag each run - in a temporary
directory, on the Docker network `qwid-api-e2e` (172.29.77.0/24), containers
`e2e-n1..3`, `e2e-api1`, `e2e-api2`. `tool/` is the client: it makes the
wallets and signs each transfer offline from what `/v1/network` answered (chain
tag, height), the way a wallet that holds its own keys does; the script then
POSTs the bytes to `/v1/transactions`.

The fork (check d): node 1 is disconnected from the network, a transfer is
submitted to it and it includes it on its own branch; node 1 is then frozen
(`docker pause`) so that the other two outgrow it, and reconnected.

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

2026-12-13, branch `feat/public-api` (after the review fixes), liboqs
0.13.0-dev, Docker on Linux x86-64. Exit status 0.

```
== build (<state dir>)
== wallets and genesis
chain tag: d11f8d1857529292516e9ef16a30a7da271e03026a4e8bf62300843429e8725d
== three nodes and two APIs
== sync
PASS  both APIs indexed their node to its tip
== a. network
PASS  chain tag equals genesisTool's (d11f8d1857529292516e9ef16a30a7da271e03026a4e8bf62300843429e8725d)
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
PASS  nodes 2 and 3 are past block 20
PASS  the majority branch does not know the transfer
PASS  after healing the feed continues with a revert of that credit
PASS  blocks 13, 14, 15, 19 are the same on both APIs
PASS  the node's balance of the recipient is 0 again
      status of the orphaned transfer on API 1: 200 {"amount":"777","confirmations":0,"fee":"300000","final":false,"hash":"3795e8bb5785fcadf6974747fc745c8d1604c6bc17ccdef15589f888e6a9b357","kind":"transfer","reci
PASS  resent after the fork: a new credit follows the revert
PASS  the whole feed for that address: credit, revert, credit
== e. restart of the API
PASS  the API is back at its node's tip
PASS  the old cursor is accepted and returns nothing new
PASS  same index id, same position (cc9f83ff5adb9497.3)
PASS  the feed from the start is the same event with the same seq
== result: 33 passed, 0 failed (state in <state dir>)
```
