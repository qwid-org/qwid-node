# Node reports and a world map in the explorer - design

Status: draft for the owner's approval (2026-12-17).

## Intent

The explorer's Network page shows what the chain shows. The owner wants what
eth-netstats adds: per node, whether it is up, its height, peers, latency and
block propagation, and a world map with a dot per node labelled with its
delegated account number. The chain holds none of that, so nodes report it
themselves, switched on by a parameter in `.env`.

## Goals

- A node operator sets one line in `~/.qwid/.env` and the node appears on the
  explorer's Network page and map.
- Nobody can put a dot on the map, or figures in the table, for a delegated
  account it does not operate.
- No consensus rule, no wire change between nodes, no new genesis.

## Non-goals

- Nodes that operate no delegated account (they have no key the explorer can
  check): not shown.
- History of reports, charts per node, alerts.
- Showing or storing a node's IP address.

## Anti-goals

- A reporting failure (explorer down, slow, wrong URL) must never delay or stop
  the node.
- The report must not be on by default: it tells the explorer the node's
  address.

## Approaches

1. **Nodes report themselves (chosen by the owner).** Signed report from each
   node to the explorer. Complete for those who switch it on, gives liveness
   and figures, operators consent by configuring it.
2. Explorer reads its own node's peer list. No consent, only direct peers, needs
   a new unauthenticated read in the node.
3. A hand-written list of locations. Stale, no liveness.

## Design

### Node (`services/nodeReport`, started by `cmd/mining`)

`.env`:

```
STATS_URL=https://explorer.qwid.org/api/node-report   # unset = no reports
STATS_NAME=<label shown on the page, optional, at most 32 characters>
```

`STATS_URL` must be `https://`, or `http://` to a loopback or private address
(devnets). Anything else: a `WARNING:` at start and no reports.

Every 10 s, in its own goroutine, the node POSTs one JSON report with a 5 s
timeout: delegated account (`DELEGATED_ACCOUNT`), name, the operator address
and the public key it signs with (scheme name and key), height, tip hash, the
local time (ms) the tip block was applied, peer counts (nonce, transaction and
sync topics), syncing flag, pending transactions, the build's protocol version,
uptime, the round-trip time of its previous report (the "latency"), and the
send time. It signs `SigningMessage("QWID-node-report-v1", H(body))` with the
key `services.SigningSlot` picks - the key it signs nonces with - so a report
is bound to the network (ChainTag) and to this one purpose. The domain is
defined in the new package; it is not a consensus signing domain and enters no
protocol digest.

A node that holds no registered signing key sends nothing. Failures are logged
at most once a minute. Nothing in the report path takes `BlockMutex`.

### Explorer (`POST /api/node-report`, `GET /api/network`)

A report is accepted when: the body is at most 16 KiB; its send time is within
60 s of the explorer's clock and later than the account's last accepted one;
the explorer's node says (VALS) the named address operates the named account,
and (PUBA) the enclosed key is a registered key of that address; and the
signature verifies under that key for the explorer's ChainTag. At most one
report per account per 3 s; the route is rate-limited per source like the
others. Refusals answer a short reason; nothing is stored for them.

Kept in memory only, one record per delegated account: the last report, when
it arrived, and the location. Location: the source address (as the rate
limiter reads it, `TRUST_PROXY` included) looked up in a city database
(`EXPLORER_GEOIP_DB=<path to a .mmdb>`), giving city, country and coordinates
rounded to one decimal degree. The address itself is dropped after the lookup.
Without the database the node is listed without a dot.

Block propagation: for each block hash the explorer remembers the earliest
"applied at" time any node reported; a node's propagation is its own time
minus that (0 for the first). It rests on the nodes' clocks, as in eth-netstats.

`/api/network` adds per producer: `node` = name, online (reported within
30 s), height, peers, latency ms, propagation ms, version, syncing, city,
country, lat, lon. A node silent for 10 minutes is dropped.

### Page

- Producers table: columns Node (name and online dot), Height (and how far
  behind the best block), Peers, Latency, Propagation, Version, Location.
- A map card above the table: a world outline (Natural Earth 110m land, public
  domain, simplified and embedded in the explorer as one SVG path file - no
  request to a third party), one dot per located node with its account number;
  dots in one place fan out. Colour: online green, late orange, silent grey.

## Left to the builder

- The mmdb reader (a small pure-Go dependency in `go.mod`).
- Projection (equirectangular) and label placement.
- Exact JSON field names.

## Known limits

- A node behind NAT or a VPN is placed where its public address is.
- An operator can report any name and any figures for its OWN account; only
  the identity is checked.
- Clocks: propagation and "applied at" are as good as each node's clock.
- The explorer forgets all reports when it restarts; nodes reappear within 10 s.
