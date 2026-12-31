# Public API runbook (cmd/api)

`cmd/api` is the public HTTP API (`docs/api-v1.md`): an indexer that follows one
node over its RPC into a SQLite file, and the `/v1` routes on both. It holds no
wallet and no key.

## Where it runs

Run it on the host of a **dedicated node that does not produce blocks**: every
publicly submitted transaction costs that node a full signature verification,
and the API reads it constantly. The node's RPC stays loopback-only
(`RPC_BIND_ADDRESS` unset); the API connects to `127.0.0.1:19009`.

```bash
go run ./cmd/api [-node 127.0.0.1] [-listen 127.0.0.1:8091] [-db ~/.qwid/api/index.db] \
                 [-genesis ~/.qwid/genesis/config/genesis.json] [-api-keys <file>] \
                 [-non-circulating <file>] [-contract-reads=false]
```

- It binds loopback. Put a TLS reverse proxy in front and set
  `TRUST_PROXY=true` so the limits see the client's address; the proxy must
  append the address it saw to `X-Forwarded-For`. Without a proxy, serving the
  network directly needs `BIND_ADDRESS=0.0.0.0` (it replaces the host of
  `-listen`).
- `CORS_ALLOWED_ORIGINS`: comma-separated origins a browser wallet may call
  from. Default: none.
- The API asks the node for the network tag and numeric chain ID together
  (RPC `CHTG` with payload `ID`). It checks them again after reconnecting.
  The same ID goes into all HTTP responses and the RPC submission header.
- With `-genesis`, the file pins both values before connecting. It also
  supplies `blockInterval`, `maxGasPrice` and the minimum stake. A node
  returning only a tag requires a matching `-genesis` file. Without a trusted
  ID, startup fails instead of assuming 23.
- The node and the API upgrade together: the API needs the node's `TIPS`,
  `BHAT`, `CRED`, `CVEW` and `SIMU` commands.

`docs/systemd/qwid-api.service` runs it under systemd as a user of its own; its
head lists the steps. The program stops without a `~/.qwid/.env` in its user's
home (`Error loading .env file`): one with `DELEGATED_ACCOUNT=1`,
`REWARD_PERCENTAGE=0` and `HEIGHT_OF_NETWORK=0` is enough, and the API uses none
of them. Its log goes to the journal and to `~/.qwid/logs`. On mainnet on its
second day (8,653 blocks) the first indexing took under 10 seconds and the
program 35 MB of memory.

## Start-up refusals

Each is one `FATAL:` line and exit status 1.

| message | what to do |
|---|---|
| `the node at <ip> did not answer its chain tag` | start the node first; check `-node` |
| `the node now answers for another network` or `genesis file <path> is of chain tag X, the node answers Y` | pass the genesis.json the node runs |
| `another cmd/api holds <path>` | one API per index file; stop the other or give this one its own `-db` |
| `index <path> belongs to chain tag X, the node answers Y: start with a new -db file` | the chain restarted from a new genesis: move the old file away, start on a new one |
| `index <path> has schema version ...` | an index of another program version: start with a new file |

An index written before the staking routes (schema version 1) is refused:
start with a new `-db` file. The chain is indexed again from block 0 (minutes
on a chain a few days old); the old file can be deleted once the new one has caught up.

On the first start with the rollback optimization, the API scans the existing
version 2 transaction table once to create `txs_hold_decision`. Allow extra
startup time on large databases. Keep the same database file to preserve
the index ID and deposit cursors. Subsequent starts reuse the index.

## Files

`index.db`, `index.db-wal`, `index.db-shm` (SQLite, write-ahead log) and
`index.db.lock` (held while the process runs). Back up and copy them only with
the service stopped, all together. The index holds nothing that is not on the
chain: deleting it loses nothing but time. A rebuilt index has a new id, and
every deposit cursor issued before answers 409 - tell the exchanges before you
rebuild.

**A new genesis means a new `-db` file.** The start refuses the old one.

First sync reads every block and every transaction through the node's RPC,
one call each (not measured on a long chain yet); `/v1/health` shows its
progress, and the routes answer from the index as far as it is.

## Health

`GET /v1/health`: `node` (the node answers), `indexed`, `nodeHeight`, `lag`,
`stopped`. Alert on `node: false`, on a `lag` that keeps growing, and on a
non-empty `stopped`.

Log lines start `api:` (the HTTP side) or `index:` (the indexer).

- `index: the node's chain changed above block N - rolling back from M`: a
  fork. Normal; credits above N got `revert` events.
- `index: <error>` repeating: a pass failed and is retried every second. `no
  answer` errors mean the node is busy, restarting or rewinding.
- The node is **behind the index on the same chain** (it restarted from its
  last persist point, or its database was deleted and it resyncs): the indexer
  waits, `lag` is 0 and `indexed` is above `nodeHeight` until the node is back.
  Nothing is rolled back.
- `index: stopped: the node's chain left the index more than 128 blocks back`:
  the node's chain differs from the index deeper than any rewind the node
  performs - the node's database was replaced by another branch's. The indexer
  does not continue, also after a restart. Check that the node is on the right
  chain, then move the index file away and start on a new one.
- A block or transaction that never decodes (the same `index:` error for one
  height, the node healthy): the block was made under signature schemes the
  node no longer runs - history from before a voted scheme replacement, read
  for the first time after it. The index cannot pass that height. Known limit,
  shared with the explorer; an index built before the replacement is not
  affected.

On SIGINT or SIGTERM the HTTP server drains (5 s), the indexer finishes the
block it is writing, and the index closes.

## Limits and API keys

Per source address per minute: 120 reads, 10 submissions, 60 deposit queries,
30 contract reads, 10 contract simulations (IPv6: per /64, and per /48 at four times). A table holds 50,000 sources and,
full, refuses new ones with 429 until the minute ends.

An API key raises a consumer's limits tenfold and counts it by key instead of
by address. Generate a random key, give it to the consumer, and store only its
hash:

```bash
key=$(openssl rand -hex 24); echo "key for the consumer: $key"
printf '%s' "$key" | sha256sum | cut -d' ' -f1    # the hash for the file
```

`-api-keys <file>`, one `<sha256 hex> <name>` per line, `#` for comments; the
file is read at start (restart to change it). The consumer sends the key as
`X-API-Key`. A key is not a credential for anything but limits: every route is
public.

## Contract reads

`POST /v1/contracts/{address}/read` makes the node run a contract for anybody
who asks. What bounds it: at most 1,000,000 gas a call, one call at a time
across the service (the second of the two public node calls stays free for
ordinary reads, and the indexer has its own), 30 a minute per source, and the
node answers busy instead of running one while it applies a block or a block
waits. While a public call runs, a wallet on the same node reading a contract
can be told the node is busy.

`POST /v1/contracts/simulate` shares those bounds but for two: 10 a minute per
source, and up to three runs of at most 13,700,000 gas each, none
started after 0.1 s. They end after 2 s, or when a block waits,
at the contract's next jump; code without jumps finishes the run it is in
(0.17 s in the test below's Mac). One source sending slow ones back to back can
keep the others at "busy"; wallets then estimate the gas. Neither returns more than 64 KiB. The slowest contract tried took 0.21 s a run on an Apple M4 Pro with warm
caches; a slower machine takes proportionally longer.

`-contract-reads=false` turns the routes off (404
`disabled`); restart to change it. Beside a node without `CVEW` and `SIMU` they
answer 503.

## What the service never does

It never retries a submission, never answers a failed node read as "not
found" or "zero", and never repeats the node's own refusal text to a client
(it goes to the log).

## Circulating supply

`-non-circulating <file>` names the project's own accounts, one `<address>
<label>` per line, `#` for comments, at most 100:

```
qwd2…  Treasury, 2 of 3 signers
qwd2…  Team
```

`/v1/supply` then serves `circulating`, the total supply less the liquid and
staked coins of these accounts. **Addresses and labels become public.** The file
is read at start (restart to change it), and a line that cannot be used stops the
start. Keep the list complete and up to date: listing sites publish the figure.
Coins moved to an address that is not listed count as circulating. Without the
file the API serves no circulating supply.

## Behind nginx on a host that already serves a site

`www/deploy/nginx-wallet-api-location.conf` is a `location /v1/` block for a
server that already has TLS (`wallet.qwid.org`, which serves the
website): the API stays on `127.0.0.1:8091`, runs with `TRUST_PROXY=true`, and
needs no certificate or open port of its own.


## Node calls and the rate table (audit 2026-12-15, S8 and S9)

- The public routes read the node through at most two calls at once; a request
  that finds no slot within 5 s is answered 503 (`node_unavailable`), a
  submission 504 (`outcome_unknown`: the client sends the same bytes again).
  The indexer does not share those slots, so a flood of reads delays reads,
  not the deposit feed.
- One source range - an IPv6 /32 or an IPv4 /16 - holds at most 1/64 of a
  rate table's 50,000 entries per minute. Past that the range's NEW addresses
  get 429 until the minute ends; addresses already seen keep their own limit,
  and other ranges are not affected. A consumer with an API key is outside
  this table.
