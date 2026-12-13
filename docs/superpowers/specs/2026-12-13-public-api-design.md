# Public API with its own index (`cmd/api`) - design

Date: 2026-12-13. Status: awaiting the owner's approval.

## Intent and why

QWID has no interface a program outside the node's own host can use. The
wallet-node RPC (port 19009) is loopback-only and unauthenticated; the website
keeps its users' keys on the server; the web UI and the Qt wallet need a node on
the same machine. So no mobile wallet, no exchange and no third-party program
can connect to the network today.

This project adds that interface: a public HTTPS/JSON API served by a new
process beside a node. Its consumers, in the order they arrive:

1. the QWID mobile wallet (keys only on the phone; ordinary holders: balance,
   send, receive, history),
2. exchanges (deposit detection, withdrawals they sign themselves),
3. third-party developers.

The owner chose to build the indexed variant at once, so that exchanges do not
force an interface change later.

## Goals

- A phone that signs its own transactions can do everything an ordinary holder
  needs through this API alone: learn the network (chain tag, signature schemes),
  read its account and key state, submit a signed transaction, follow its status,
  page through its history.
- An exchange can detect deposits to many addresses from a cursor, learn how deep
  each is, and learn when a deposit it already saw was undone by a fork.
- Every answer about value is true: a transaction reported as a credit moved its
  value on the chain the node holds.
- The interface is versioned (`/v1`) and can stay stable while the node's RPC
  changes underneath.

## Non-goals (first version)

- Keys, signing or building transactions for the client. The API accepts only
  finished signed transaction bytes.
- User accounts, sessions, e-mail, faucet (that is `cmd/website`).
- Pending-pool listing, tokens, DEX, contract views (`PEND`, `LTKN`, `GTBL`,
  `VIEW` need the node wallet's signature today).
- Staking, rewards, DEX and token activity in the index. Such transactions are
  indexed as transactions with their kind, but nothing is derived from them.
- Webhooks, WebSocket push. Clients poll with cursors.
- Ethereum-style JSON-RPC (`eth_*`).
- An SDK or the mobile wallet itself (separate projects).

## Anti-goals

- Reporting as a deposit something whose value did not move: a held transfer not
  yet settled, a cancelled or expired one, a transaction of a block a fork
  removed.
- Sending one `TRAN` to the node twice, or telling a client "send again" when the
  outcome is unknown (no replacement by fee exists: a second transaction pays
  twice).
- Any change to the protocol, the node, or existing Go packages. If the builder
  finds one is unavoidable, stop and bring it to the owner.
- Summing the index to answer a balance. Balances always come from the node.

## Constraints

- Data source: the node's RPC only, and only the commands that need no wallet
  signature (`common.ConnectionsWithoutVerification`): `TRAN`, `STAT`, `ENCR`,
  `DETS`, `PUBA`, `CHTG`, `TIPS`, `BHAT`, `VOID`, `CRED`, `VALS`, `HELO` (and
  `STAK`, `ACCS`, `SHIS`, `STKR`, `ADEX`, `RBND`, unused in v1).
- The service runs on the node's host (the RPC serves loopback; another host
  needs `RPC_ALLOWED_IPS` and exposes unauthenticated `TRAN`).
- Node RPC limits: 64 connections, 4 requests in flight per connection, 1 MiB
  per request, `rpc/client` is one shared connection per process. The indexer
  and the HTTP handlers share that budget.
- A wallet-side process takes its chain tag through `clientrpc.EnsureChainTag`
  and never follows a node that changes network mid-run.
- The chain has no finality. A node never rewinds more than
  `common.MaxForkRewindDepth` (128 blocks, ~21 min) below its tip.
- The testnet restarts from a new genesis at will: a new chain tag means a new
  index.
- Transactions and blocks decode under the process's scheme configuration, which
  the explorer syncs from `ENCR` (`cmd/explorer/handlers/helper.go`).

## Approaches

1. **Thin proxy, no database.** Each HTTP request becomes node calls, with short
   caches. Smallest; enough for the wallet. History is the node's last 50 sent
   and 50 received hashes plus one `DETS` each; an exchange can scan blocks but
   cannot ask for deposits to a set of addresses.
2. **API with its own index (chosen by the owner).** The service follows the
   chain, stores transactions by address in its own database and handles
   rewinds. Gives paged history, deposit queries over many addresses and a
   revert signal. Several times the work; rewind correctness is the risk.
3. **Ethereum-compatible JSON-RPC.** Rejected: signatures are not ECDSA,
   `ecrecover` fails, CREATE addresses differ - existing Ethereum tools would not
   work and the compatibility would mislead.

The owner picked 2 over the recommended "1 now, 2 behind the same paths later",
to build the exchange-grade interface once.

## Design

### Shape

One new binary, `cmd/api`, in this repository (it decodes blocks and
transactions with the node's own packages). Two parts in one process:

- **Indexer**: one goroutine that follows the node and writes the database.
- **HTTP server**: read handlers answer from the database and, for live state
  (balance, key state, network, a transaction not yet indexed), from the node.

Start-up: connect to the node, `EnsureChainTag`, sync schemes from `ENCR`, open
the database, compare the stored chain tag (below), start the indexer, serve.

### Database (designer's call)

SQLite, one file, WAL mode, a single writer (the indexer). Reason: no server to
run, and a testnet restart is "delete the file". This adds one module dependency
(a pure-Go SQLite driver is preferred, to add no cgo beyond liboqs). The storage
layer sits behind a small Go interface so Postgres can replace it if an exchange
needs it.

The database pins the chain tag it was built for. A node answering another tag
stops the service with a message naming both tags and saying to start with a new
database file (the saleBot's rule for its store).

Tables (names for the builder to settle):

- `blocks(height, hash, parent_hash, time, producer)` - the indexed chain.
- `txs(hash, height, index_in_block, sender, recipient, amount, fee, kind,
  state, credit_height, raw)`.
- `events(seq, type, address, tx_hash, amount, height)` - append-only; the
  cursor feed (below).
- `held(tx_hash, pool, due_height)` - held transfers still waiting.
- `meta` - chain tag, schema version, indexed height.

### Following the chain

Loop, about once a second:

1. Read `TIPS` (rewind sequence, height). An odd sequence means a rewind is
   running: wait.
2. For each height above the indexed one: `DETS(height)` for the block, then
   `DETS(hash)` for each transaction.
3. Before writing a block, check that its parent hash equals the stored hash of
   the height below. If not, roll back (below).
4. Read `TIPS` again. A changed or odd sequence, or a height that fell, discards
   what was read in this pass; nothing is written.
5. Write the block, its transactions and its events in one database
   transaction.

Rollback: walk down from the indexed height comparing the stored hash with
`BHAT(height)` until they match; in one database transaction delete the blocks
and transactions above that height, restore held transfers whose settlement was
above it, and append a `revert` event for every `credit` event above it. If no
match is found within 128 blocks the indexer stops with an error (the node
itself would need a resync).

Block 0: its transactions are indexed at height 0 and never reverted.

Initial sync costs one RPC per block and one per transaction. No bulk RPC is
added to the node.

### What a transaction is, to the index

`kind`, decided from the transaction's own bytes:

- `transfer`: recipient an ordinary address, empty `OptData`, no lock
  (`LockedAmount` 0).
- `contract`: `OptData` present or empty recipient (call or deployment).
- `staking`: recipient a delegated account 1..255 or a reward account 256..511,
  or any transaction carrying a lock (`LockedAmount > 0`): a lock paid to an
  ordinary address goes into the recipient's stake, not its balance.
- `registration`, `recovery`: recipients `KeyRegisterAddress`,
  `RecoveryCommitAddress`, `RecoveryBindAddress`, `RecoveryRevealAddress`.
- `approval`: a multisig approval (names a multisig transaction).
- `other`: anything else.

`state`, from the node's `DETS` location:

| DETS location | state |
|---|---|
| `memory_main`, `pool_db` | `pending` |
| `confirmed_db+escrow`, `confirmed_db+multisig`, `memory_escrow`, `memory_multisign` | `held` |
| `confirmed_db` | `confirmed` |
| `cancelled` | `cancelled` |
| `expired` | `expired` |
| bare `TX` | `unknown` |
| any other reply | no answer: HTTP 503, the indexer retries |

### What counts as a credit

Only a `transfer` whose sender and recipient differ produces a `credit` event
(and so appears in the deposit feed):

- not held: credited at its block's height;
- held by escrow: credited at the height `CRED` names as the crediting block,
  once `DETS` reports `confirmed`; never while `held`, never when cancelled;
- held by multisig: credited at the block of the last approval naming it, once
  `DETS` reports `confirmed`; never when expired or voided.

**Was it held?** `DETS` gives a transaction's location now, not at inclusion,
and the node keeps no "policy in force since" height. At the tip the indexer
sees `confirmed_db+escrow` / `+multisig` when the block arrives. Deep in history
(builder review, checked against `rpc/server/server.go` and
`blocks/processTransaction.go`) a settled held transfer reads plain
`confirmed_db`. The index resolves it without a node change (designer's call):

- The sender's account (`DETS(address)`, cached per sender) has no policy in
  force now: the transfer was never held (a policy in force is never removed).
  Credit at inclusion.
- The sender has an escrow policy now: `CRED` with a record means held, credit at
  its crediting height. A bare `CR` for a block well below the node's last
  persist point means it was sent before the policy took force: credit at
  inclusion. A bare `CR` near the tip is undecided (settled, not yet at a
  persist point): the transfer waits in `held` and is read again next pass.
- The sender has a multisig policy now and the transfer already reads
  `confirmed_db`: its credit is DEFERRED until the indexer has either indexed an
  approval naming it (held: credit at the last such approval's block, emitted
  when the indexer is `common.MaxTransactionInMultiSigPool` blocks past it or
  `DETS` no longer changes) or passed the multisig window after its block with
  no approval (never held: credit at inclusion). A deferred credit is emitted
  late in `seq` order with its true `creditHeight`; nothing is ever emitted and
  then moved.

The rule errs toward a late credit, never an early or a missing one. If the
builder finds a case it cannot decide from RPC alone, the fallback is a small
read-only node RPC ("held and settlement heights of a transaction") - an owner
decision, not a builder one.

A `contract` transaction with an amount is listed in history with its kind but
produces no credit event: the index cannot tell whether its execution moved the
value. QWD moved inside a contract's execution is not a transaction and is not
indexed at all. The documentation says both plainly and tells an exchange to
reconcile with the account's balance.

Held transfers are re-read when their due height is reached, when a block
contains a cancellation or an approval naming them, and in a slow background
pass (builder's choice of rate), never all of them every block: the escrow and
multisig pools hold up to 50,000 entries each.

### Confirmations and finality

Every answer about a confirmed transaction carries `creditHeight` and
`confirmations` = indexed height - credit height + 1, and `final` = confirmations
> 128. "Final" means "this node will not rewind below it"; the documentation
says the chain itself has no finality.

### Interface `/v1`

JSON. Amounts are decimal strings of base units (8 decimals), never floats.
Addresses and hashes are hex as the node prints them. Errors are
`{"error": {"code": "...", "message": "..."}}` with a fixed list of codes.

- `GET /v1/network` - chain tag, chain id, node height, indexed height, tip
  hash, both signature schemes (name, key and signature lengths, paused),
  finality depth, default gas price. Block interval and the gas price bound are
  genesis values no RPC carries: they are served only when the operator starts
  the service with `-genesis <file>`, which must give the node's chain tag
  (`genesis.ChainTagFromFile` against `CHTG`), else the service refuses to
  start; without the flag the fields are absent.
- `GET /v1/accounts/{address}` - balance, sent and received counts, policy in
  force and pending, the height it was read at. From the node.
- `GET /v1/accounts/{address}/keys?keyId=...&keyId=...` - the node's `PUBA`
  answer, typed (which keys are registered, commitments, `boundElsewhere`). A
  registry read fault is 503.
- `GET /v1/accounts/{address}/transactions?cursor=&limit=` - history from the
  index, newest first, each with direction, counterparty, amount, fee, kind,
  state, heights, confirmations.
- `POST /v1/transactions` body `{"raw": "<hex>"}` - decodes (size and shape
  only), sends one `TRAN`, answers:
  - 202 with the hash when the node accepted it or already knew it,
  - 422 with the node's reason and `"resend": true` on a definite refusal
    (`keyactions.DefiniteRefusal`),
  - 504 with `"outcome": "unknown"` on a timeout: the client polls the status
    and does not sign another.
- `GET /v1/transactions/{hash}` - decoded fields, kind, state, heights,
  confirmations. Indexed transactions from the database; others (pending,
  unknown) from the node. The same `TIPS`-before-and-after rule applies to any
  status read from the node.
- `GET /v1/blocks/{height}` and `/v1/blocks/latest` - hash, parent, time,
  producer, transaction hashes.
- `POST /v1/deposits/query` body `{"addresses": [... up to 1000], "cursor": n,
  "limit": m}` - events with `seq > cursor` touching those addresses, in order:
  `credit` and `revert`, each with address, transaction hash, amount, credit
  height. The reply carries the next cursor, the indexed height and the node's
  height (the consumer sees the lag). An exchange credits at its own
  confirmation depth and reacts to a `revert` of something it saw. A cursor is
  an opaque string naming the index it came from (a random id made with the
  database file) and the sequence: a cursor of another index - a rebuilt
  database, a new genesis - is refused with `cursor_from_another_index`, never
  answered from the new sequence.
- `GET /v1/health` - node reachable, indexer lag in blocks.

### Access and operations

- Binds 127.0.0.1 by default, behind a TLS reverse proxy; `BIND_ADDRESS` and
  `TRUST_PROXY` as `cmd/website`. Client address through `internal/clientip`.
- Open, rate-limited per source (IPv4 address, IPv6 /64) with separate budgets
  for reads, submissions and deposit queries; tables bounded and failing closed,
  as the website's limiter.
- Optional API keys (a file of key hashes, edited by the operator) raise the
  limits for named consumers. No self-service.
- CORS: an allowlist (`CORS_ALLOWED_ORIGINS`), default none; mobile apps need
  none.
- Request bodies capped (a raw transaction at the node's own 1 MiB request cap).
- Deployment: beside a dedicated node that produces no blocks (public `TRAN`
  costs the node a full signature verification per submission, outside its
  gossip budget). Submissions get the strictest limit of the three budgets, and
  a node refusal is returned as an error code with a fixed text per class, not
  the node's own sentence (some name the node's configuration).
- One instance per database file (a lock file, as `internal/journal`).
- A runbook, `docs/api-runbook.md`, and a reference, `docs/api-v1.md`, written
  with the code; `CLAUDE.md` gains the run command and the environment
  variables.

### Testing

- Unit tests against a fake node RPC: every state mapping, the credit rules
  (plain, escrow settled, escrow cancelled, multisig settled and expired), the
  rewind at each step of a pass, a `TIPS` change mid-pass, a node on another
  chain tag, `TRAN` accepted / refused / timed out.
- One end-to-end run on the Docker three-node harness: sync from block 0, a
  transfer seen as `credit`, a fork that removes it seen as `revert`.

## Known limits (accepted)

- History before a signature-scheme replacement may not decode under the schemes
  now in force (the explorer has the same limit); indexing then stops at that
  block with a clear error. Decoding each block under its header's schemes is
  left as a follow-up unless the builder finds it cheap.
- Value moved by contract execution is invisible to the index.
- A pending incoming transaction is visible only by its hash, not by address.
- The node's sent/received index and this index are separate; only this one is
  paged.

## Left to the builder

Table and column names, the SQLite driver, cache lifetimes, exact rate limits,
the held-transfer re-check schedule, the error code list, whether the HTTP
handlers and the indexer use one RPC connection or a small pool inside `cmd/api`
(no change to `rpc/client`), package layout under `cmd/api`.
