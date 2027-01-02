# Node reports: nodes on the explorer's Network page and map

The explorer's Network page shows what the chain shows. A node can add its own
figures - whether it is up, its height, peers, latency, block propagation,
version - and a dot on the world map, by reporting to the explorer. Reports are
off unless the operator switches them on.

## Operator: switch reports on

In `~/.qwid/.env` of the node, then restart it:

```
STATS_URL=https://explorer.qwid.org/api/node-report
STATS_NAME=<a label for the page, optional, at most 32 characters; default: the delegated account number>
```

- `STATS_URL` must be `https://`. Plain `http://` is accepted only for this
  host or a private address (a devnet); anything else logs
  `WARNING: node reports are off: STATS_URL: ...` and nothing is sent.
- The node logs `node reports: sending to <url> every 10s as delegated account N`.
- Only a node that operates a delegated account can report: the report is
  signed with the key the node signs nonces with, and the explorer shows it
  only when the chain names that key's owner as the account's operator. A node
  without such a key sends nothing.
- What is sent every 10 s: the delegated account and name, the operator
  address and the signing public key, height, tip hash and when the tip was
  applied, peer counts, syncing flag, pending transactions, protocol version
  (and the commit, when the binary carries it), uptime, and the round-trip time
  of the previous report.
- **What it discloses:** the explorer sees the address the report comes from
  and places the node at city level from it. It does not store or show the
  address. Do not set `STATS_URL` on a node whose location must stay private.
- A report is sent from its own goroutine with a 5 s timeout. An explorer that
  is down, slow or refuses is logged at most once a minute
  (`node report not delivered: ...`) and changes nothing else in the node.

## Explorer operator

- `POST /api/node-report` takes the reports; `GET /api/network` lists them with
  the producers (`producers[].node`).
- `EXPLORER_GEOIP_DB=<path to a city database in .mmdb format>` (GeoLite2-City,
  DB-IP City Lite) places reporting nodes on the map. Without it they are
  listed without a dot. The lookup uses the address the rate limiter uses
  (`TRUST_PROXY` included); behind a proxy without `TRUST_PROXY=true` every node
  appears where the proxy is.
- `EXPLORER_STATS_API=<address of the public API>` is where the figures of the last 24
  hours come from (`/api/stats/daily`; default `http://127.0.0.1:8091`, the API on the
  same host). Without an answer the explorer leaves them out.
- Reports are kept in memory only: after a restart of the explorer the nodes
  are back within 10 s. A node is "online" for 30 s after a report, shown
  silent after that and removed after 10 minutes.

## What the explorer checks

A report is shown only when all of these hold; a refusal answers its reason
and keeps nothing:

1. At most 32 KiB, well-formed, its send time within 60 s of the explorer's
   clock and later than the account's last accepted report; at most one report
   per account per 3 s.
2. The explorer's node (RPC `VALS`) names the report's operator address as the
   operator of the delegated account, and (RPC `PUBA`) the enclosed key is a
   key in force of that address under the named scheme. The chain's answer
   (operator and its key list) is remembered for one minute per account, so
   reports with wrong keys do not multiply the node calls.
3. The signature - by that key, of the slot the key is registered in, under a
   scheme that is not paused - verifies for
   `H(LB("QWID-node-report-v1") ‖ ChainTag ‖ H(report bytes))`. The domain is
   used for nothing else and is no consensus signing domain.

Everything else in a report (name, height, peers, latency, version) is the
operator's own word about its own node.

## Figures

- **Latency:** the round trip of the node's previous report to the explorer.
- **Propagation:** how long after the first node that reported a block this
  node applied it. It compares the nodes' clocks. A node times its tip by
  looking at its height every 100 ms. A time counts only for a block the
  explorer's node holds at that height, not earlier than 2 s before the
  block's own timestamp and not in the future; any other time gives "-" for
  that node and moves nobody else's figure.
- **Height (−k):** how far the node's reported height is behind the explorer's
  best block; a report is up to 10 s old.

## Limits

- A node behind NAT or a VPN is placed where its public address is.
- Nodes that operate no delegated account are not shown.
- A report is at most 32 KiB. A node signing with a spare scheme whose
  signature is larger than about 12 KB (primary paused, a large cross-rsdp
  spare) gets 413 and is not shown; the default schemes are far below it.
- The node's reports go straight to `STATS_URL`, never through a proxy named
  in the environment.
- The page's target block time is the build's default (10 s); the explorer does
  not read the genesis `block_time_interval`.
- `cmd/explorer/e2e/run.sh` runs three real validators with reports on and
  checks the page's data (no city database there: private addresses).
