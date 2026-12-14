# Public API (`cmd/api`) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A public HTTPS/JSON API beside a QWID node, with its own index of
transactions by address, for a self-signing mobile wallet first, then exchanges
and developers.

**Architecture:** One new binary, `cmd/api`: an indexer goroutine follows the
node over its loopback RPC (no-wallet commands only) and writes a SQLite
database; HTTP handlers answer history, deposits and blocks from the database
and live state (balance, keys, network, unindexed transactions) from the node.
Nothing outside `cmd/api`, `docs/`, `go.mod`/`go.sum` and `CLAUDE.md` changes.

**Tech Stack:** Go (repo toolchain), `net/http`, `database/sql` with
`modernc.org/sqlite` (pure Go), the repo's `rpc/client`, `blocks`,
`transactionsDefinition`, `account`, `wallet`, `genesis`, `internal/clientip`.

**Spec:** `docs/superpowers/specs/2026-12-13-public-api-design.md`

## Global Constraints

- No change to the protocol, the node or any existing Go package. If one seems
  unavoidable, stop and ask the owner.
- Node access: only commands in `common.ConnectionsWithoutVerification`, built
  with `clientrpc.SignRequest(nil, line)` and sent with `clientrpc.Call`, each
  call wrapped by `clientrpc.EnsureChainTag()` before and after (the saleBot's
  `RPCClient.request`, `cmd/saleBot/qwid/qwid.go:436`).
- One `TRAN` per submission, never resent. "Send again" only after
  `keyactions.DefiniteRefusal(err)`.
- Balances come from the node, never from summing the index.
- A credit event exists only for value that moved. Late is allowed; early or
  missing is not.
- Amounts in JSON are decimal strings of base units. Addresses and hashes are
  lower-case hex without prefix handling beyond what `GetHex()` prints.
- Finality depth = `common.MaxForkRewindDepth` (128). `final` =
  confirmations > 128.
- Multisig window = `common.MaxTransactionInMultiSigPool` (60,480 blocks).
- Deposit query: at most 1000 addresses; raw transaction body at most
  `common.MaxMsgSizeRPC` (1 MiB) hex-decoded.
- Go: use `/usr/local/go/bin/go` with `GOROOT` unset; CGO flags from
  `CLAUDE.md`. Module path `github.com/qwid-org/qwid-node`.
- Commits: `API-<n> <description>` (n = task number). Commit only when the
  owner has said commits are allowed in this run; otherwise leave the work
  staged and say so.

## Review Focus

1. Node answers a non-answer text (read fault, "try again", `Timeout`) in the
   middle of a block pass: nothing of that pass is written, the pass is retried,
   no transaction is recorded as `unknown`. (Task 4)
2. Rewind sequence changes between the two `TIPS` reads while the tip height is
   the same: the pass is discarded. (Task 4)
3. A sender with an escrow policy whose transfer reads `confirmed_db` with bare
   `CR` one block below the tip: no credit yet; credit appears after `CRED`
   names it. (Task 5)
4. A cursor from a previous database file sent to the deposit feed: refused with
   `cursor_from_another_index`, not answered from sequence 0. (Task 9)
5. `POST /v1/transactions` with hex of two concatenated transactions, trailing
   bytes, or a body whose hash does not match: 400, no `TRAN` sent. (Task 8)

---

## File Structure

```
cmd/api/
  main.go                 flags, env, start-up order, shutdown
  node/node.go            Node interface, types, reply parsers
  node/rpc.go             RPC implementation over rpc/client
  node/fake.go            in-memory Node for tests (a scripted chain)
  index/classify.go       Kind, State, Classify, StateOf
  index/store.go          Store interface + record types
  index/sqlite.go         SQLite implementation, schema, pin, lock
  index/follow.go         Indexer: pass, TIPS guard, rollback
  index/credit.go         credit decision, held and deferred resolution
  httpapi/server.go       mux, middleware (limits, keys, CORS, body caps), errors
  httpapi/limits.go       per-source limiter, API keys
  httpapi/network.go      /v1/network, /v1/health, /v1/blocks/*
  httpapi/accounts.go     /v1/accounts/*
  httpapi/transactions.go /v1/transactions*
  httpapi/deposits.go     /v1/deposits/query, cursor codec
docs/api-v1.md            reference
docs/api-runbook.md       operations
```

---

### Task 1: Node client

**Files:**
- Create: `cmd/api/node/node.go`, `cmd/api/node/rpc.go`, `cmd/api/node/fake.go`
- Test: `cmd/api/node/node_test.go`

**Interfaces:**
- Produces:

```go
package node

type Tip struct{ Height int64; Seq uint64 }

type Location string // exactly the node's DETS strings; "" = bare TX (unknown)
const (
    LocMain, LocPoolDB         Location = "memory_main", "pool_db"
    LocMemEscrow, LocMemMulti  Location = "memory_escrow", "memory_multisign"
    LocConfirmed               Location = "confirmed_db"
    LocConfEscrow, LocConfMulti Location = "confirmed_db+escrow", "confirmed_db+multisig"
    LocCancelled, LocExpired   Location = "cancelled", "expired"
)

type Credit struct{ Settled, SettledTime, Included, IncludedTime int64 }

type Scheme struct{ Name string; PubKeyLen, SigLen int; Paused bool }

// ErrNoAnswer wraps every reply that is not a verdict: "Timeout", a text
// reply where a tagged one was expected, a chain-tag guard refusal.
var ErrNoAnswer = errors.New("node gave no answer")

type Node interface {
    Tip() (Tip, error)
    Block(height int64) (b blocks.Block, found bool, err error)
    BlockHash(height int64) (h [32]byte, found bool, err error)
    Tx(hash [32]byte) (Location, transactionsDefinition.Transaction, error)
    Credit(hash [32]byte) (c Credit, found bool, err error)
    Account(addr [20]byte) (a account.Account, sent, received int64, err error)
    Keys(identity [20]byte, keyIDs [][20]byte) (wallet.RegisteredKeys, error)
    ChainTag() ([32]byte, error)
    Schemes() (primary, secondary Scheme, err error) // also applies them to the process, as cmd/explorer/handlers.SyncEncryptionFromNode
    Submit(raw []byte) error // nil = accepted or already known; else the error clientrpc.TransactionAccepted returns
}

func NewRPC() Node               // rpc.go
type Fake struct{ ... }          // fake.go; methods to append blocks, set locations, credits, rewind, inject errors
func NewFake(chainTag [32]byte) *Fake
```

Reply formats (read `rpc/server/server.go` `handleDETS`, `handleCRED`,
`handleBHAT`, `handleTIPS`; mirror, do not import, the parsers in
`cmd/saleBot/qwid`):
- `DETS`+8-byte LE height -> `BL`+block bytes (`blocks.Block{}.GetFromBytes`);
  bare `BL` = not found.
- `DETS`+32-byte hash -> `TX`+len byte+location+tx bytes; bare `TX` = unknown;
  anything not starting `TX` = `ErrNoAnswer`.
- `DETS`+20-byte address -> `AC`+`account.DecodeAccountReply`.
- `CRED` -> `CR` alone (not found) or `CR`+4x8 bytes LE; other = `ErrNoAnswer`.
- `BHAT` -> exactly 32 bytes; a text starting `BHAT: no block is stored` =
  not found; other = `ErrNoAnswer`.
- `TIPS` -> `common.ParseTipReply`.
- `PUBA` -> payload `wallet.PUBAPayload`, parse `wallet.ParsePUBA`.
- `Submit`: decode with `Transaction.GetFromBytes`, require no rest and
  `HashMatchesBody()`, wrap with `transactionServices.GenerateTransactionMsg(
  []Transaction{tx}, []byte("tx"), [2]byte{'T','T'})`, send `TRAN`, return
  `clientrpc.TransactionAccepted(reply)` (as `RPCClient.Broadcast`,
  `cmd/saleBot/qwid/qwid.go:551`). A malformed body returns
  `ErrMalformed` (exported) without sending.

- [ ] **Step 1: Write failing parser tests** in `node_test.go`: one per reply
  format above, built from the server's own encoders where they are exported
  (`common.TipReply`, `account.EncodeAccountReply`), asserting found / not found
  / `errors.Is(err, ErrNoAnswer)` for: bare tag, full reply, `"Timeout"`, the
  text `the node could not read its transaction index - try again`.
  `TestSubmitRefusesMalformed`: two concatenated transactions, one trailing
  byte, a flipped body byte -> `ErrMalformed` and the fake transport saw no
  call.
- [ ] **Step 2: Run** `go test ./cmd/api/node -count=1` - FAIL (undefined).
- [ ] **Step 3: Implement** `node.go` (types, parsers as unexported
  `parseX(reply []byte)` functions) and `rpc.go` (`rpcNode` with an injectable
  `call func([]byte) []byte` and `guard func() error`, defaults `clientrpc.Call`
  and `clientrpc.EnsureChainTag`).
- [ ] **Step 4: Implement `Fake`**: holds `[]blocks.Block`, a map of
  transactions with locations, credits, accounts, a `Seq`, and
  `FailNext(method string, err error)`. `Rewind(toHeight)` bumps `Seq` by 2 and
  truncates.
- [ ] **Step 5: Run tests** - PASS. **Commit** `API-1 Node client for cmd/api`.

---

### Task 2: Classification

**Files:**
- Create: `cmd/api/index/classify.go`
- Test: `cmd/api/index/classify_test.go`

**Interfaces:**
- Consumes: `node.Location`.
- Produces:

```go
type Kind string  // "transfer","contract","staking","registration","recovery","approval","other"
type State string // "pending","held","confirmed","cancelled","expired","unknown"

func Classify(tx transactionsDefinition.Transaction) Kind
func StateOf(loc node.Location) State
func Credits(tx transactionsDefinition.Transaction) bool // Kind transfer, Amount > 0, sender != recipient
```

Rules, first match wins:
1. `blocks.IsStakingTx(tx)` -> `staking` (covers locks to ordinary addresses).
2. recipient `common.KeyRegisterAddress` or `common.RecoveryCommitAddress` ->
   `registration`; `common.IsRecoveryAddress(recipient)` otherwise -> `recovery`.
3. `tx.TxParam.MultiSignTx` non-zero -> `approval`.
4. empty recipient or `len(OptData) > 0` -> `contract`.
5. escrow cancellation (shape per `blocks.validateEscrowCancellation`,
   `blocks/processTransaction.go:61`), policy transaction or
   `transactionsDefinition.IsPolicyCancel` -> `other`.
6. else `transfer`.

`StateOf`: the spec's table ("What a transaction is, to the index").

- [ ] **Step 1: Failing tests**: table test `TestClassify` with one transaction
  per rule plus: lock to an ordinary address -> `staking`; transfer to self ->
  `transfer` and `Credits == false`; amount 0 transfer -> `Credits == false`.
  `TestStateOf` over all ten `Location` values.
- [ ] **Step 2: Run** `go test ./cmd/api/index -run 'Classify|StateOf'` - FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** - PASS. **Commit** `API-2 Transaction kinds and states`.

---

### Task 3: Store

**Files:**
- Create: `cmd/api/index/store.go`, `cmd/api/index/sqlite.go`
- Modify: `go.mod`, `go.sum` (add `modernc.org/sqlite`)
- Test: `cmd/api/index/sqlite_test.go`

**Interfaces:**
- Produces:

```go
type BlockRow struct{ Height int64; Hash, Parent [32]byte; Time int64; Producer [20]byte; TxHashes [][32]byte }
type TxRow struct {
    Hash [32]byte; Height int64; Index int; Sender, Recipient [20]byte
    Amount, Fee int64; Kind Kind; State State; CreditHeight int64 // -1 = none
    Raw []byte
}
type Event struct{ Seq int64; Type string /* "credit"|"revert" */; Address [20]byte; TxHash [32]byte; Amount, Height int64 }
type Waiting struct{ TxHash [32]byte; Reason string /* "escrow"|"multisig"|"deferred" */; Height, DueHeight, DecideBy int64 }

type Store interface {
    Meta() (chainTag [32]byte, indexID string, indexed int64, err error) // indexed -1 when empty
    Pin(chainTag [32]byte) error            // first call stores tag and a random 16-hex indexID; later calls: ErrOtherChain if different
    BlockHash(height int64) ([32]byte, bool, error)
    Block(height int64) (BlockRow, bool, error)
    Tx(hash [32]byte) (TxRow, bool, error)
    History(addr [20]byte, before int64, limit int) ([]TxRow, int64, error) // newest first; before = opaque row cursor, 0 = start; returns next cursor, 0 = end
    Events(addrs [][20]byte, afterSeq int64, limit int) ([]Event, error)
    WaitingDue(height int64, limit int) ([]Waiting, error) // DueHeight <= height or DecideBy <= height
    WaitingNamedBy(txHash [32]byte) (Waiting, bool, error)
    ApprovalsNaming(txHash [32]byte) (lastHeight int64, found bool, err error)

    Apply(c Change) error    // one SQL transaction
    Rollback(toHeight int64) error // one SQL transaction, see below
    Close() error
}
type Change struct {
    Block BlockRow; Txs []TxRow
    Credits []Event           // Type "credit"; Seq assigned by the store
    SetWaiting []Waiting; ClearWaiting [][32]byte
    UpdateTx []TxRow          // state / credit height changes of earlier rows
}
var ErrOtherChain, ErrLocked error
func OpenSQLite(path string) (Store, error) // WAL, single writer, flock on path+".lock" -> ErrLocked
```

`Rollback(h)`: delete blocks and txs above `h`; for every `credit` event with
`Height > h` that has no later `revert`, append a `revert` (same address, hash,
amount, height); every tx at or below `h` with `CreditHeight > h` gets
`CreditHeight = -1`, `State = held` and a `Waiting` row restored (reason from
its sender's pool, stored on the tx row); set indexed = `h`. Events are never
deleted.

Indexes: txs by sender and by recipient with (height desc, index desc); events
by (address, seq); txs by the multisig hash they name (approvals).

- [ ] **Step 1: Failing tests**: `TestPinRefusesOtherChain`,
  `TestApplyIsAtomic` (a `Change` with a duplicate tx hash fails and leaves
  indexed height unchanged), `TestHistoryPaging` (120 rows, limit 50, three
  pages, no row twice, newest first, both directions of one address),
  `TestRollbackAppendsReverts` (credits at 5, 6, 7; rollback to 5 -> two
  reverts with new seqs, credit at 5 untouched, second rollback to 5 appends
  nothing), `TestRollbackRestoresHeld` (escrow tx at 3 credited at 7; rollback
  to 5 -> state held, waiting row back), `TestSecondOpenLocked`.
- [ ] **Step 2: Run** `go test ./cmd/api/index -run 'Pin|Apply|History|Rollback|Locked'` - FAIL.
- [ ] **Step 3: Add the dependency** (`go get modernc.org/sqlite`), implement
  schema (versioned in `meta`) and methods.
- [ ] **Step 4: Run** - PASS. **Commit** `API-3 SQLite index store`.

---

### Task 4: Following the chain

**Files:**
- Create: `cmd/api/index/follow.go`
- Test: `cmd/api/index/follow_test.go`

**Interfaces:**
- Consumes: `node.Node`, `Store`, `Classify`, `StateOf`; `decide` from Task 5
  through the `Crediter` interface below (Task 4 tests use a stub that credits
  nothing).
- Produces:

```go
type Crediter interface {
    // OnBlock is called with the block being written and its decoded
    // transactions; it fills c.Credits, c.SetWaiting, c.ClearWaiting,
    // c.UpdateTx. nodeTip is the first TIPS read of this pass.
    OnBlock(c *Change, locs map[[32]byte]node.Location, nodeTip int64) error
}
type Indexer struct{ ... }
func NewIndexer(n node.Node, s Store, cr Crediter) *Indexer
func (ix *Indexer) Pass() (advanced int, err error) // one pass, at most 256 blocks
func (ix *Indexer) Run(ctx context.Context)         // Pass every second; logs errors at most once a minute per text
func (ix *Indexer) Lag() (indexed, nodeHeight int64)
var ErrRewindTooDeep error // no common block within 128
```

`Pass`, per the spec ("Following the chain"):
1. `t1 := Tip()`; odd `Seq` -> return 0, nil.
2. If indexed >= 0 and `BlockHash(indexed)` differs from the stored hash ->
   rollback: walk down at most 128 heights to the first match, `Store.Rollback`,
   return. No match -> `ErrRewindTooDeep` (Run stops the indexer and health
   reports it).
3. For h = indexed+1 .. min(t1.Height, indexed+256): read block, check
   `PreviousHash` against the stored (or just-read) hash of h-1 - mismatch ends
   the pass (next pass rolls back); read each transaction; fee from
   `tx.CalcFee()`; build the `Change`; call `OnBlock`.
4. `t2 := Tip()`; `t2.Seq != t1.Seq`, odd, or `t2.Height < t1.Height` -> discard
   everything read, return 0, nil.
5. `Store.Apply` each `Change` in order.

Any `ErrNoAnswer`, or a transaction of a block answering `LocUnknown`/pool
locations (the node lists it but cannot place it), aborts the pass with nothing
written.

- [ ] **Step 1: Failing tests** on `node.Fake` + a temp SQLite store:
  `TestSyncFromGenesis` (30 blocks, 3 passes with a 16-block cap injected),
  `TestNoAnswerMidPassWritesNothing` (`FailNext("Tx", ErrNoAnswer)` on the 3rd
  transaction of block 7: indexed stays 6, next pass reaches the tip),
  `TestSeqChangeDiscardsPass` (fake bumps `Seq` by 2, same height, between the
  two `Tip` calls), `TestOddSeqWaits`, `TestRollbackToCommonAncestor` (fake
  rewinds 4 blocks and grows 6 others: indexed chain equals the fake's, block
  rows above the ancestor replaced), `TestRewindTooDeep` (129 blocks differ),
  `TestParentMismatchEndsPass`.
- [ ] **Step 2: Run** `go test ./cmd/api/index -run 'Sync|NoAnswer|Seq|Rollback|Rewind|Parent'` - FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** - PASS. **Commit** `API-4 Indexer pass and rollback`.

---

### Task 5: Credits, held and deferred transfers

**Files:**
- Create: `cmd/api/index/credit.go`
- Test: `cmd/api/index/credit_test.go`

**Interfaces:**
- Consumes: `Crediter` (Task 4), `Credits`, `Store.WaitingDue`,
  `Store.WaitingNamedBy`, `Store.ApprovalsNaming`, `node.Node.Account/Credit/Tx`.
- Produces: `func NewCrediter(n node.Node, s Store) Crediter`

Decision for each transaction `tx` of block `h` with `Credits(tx)`, location
`loc`, sender account `acc` (cache per sender for the pass):

| Condition | Result |
|---|---|
| `loc` = `confirmed_db+escrow` | state held; waiting `escrow`, due `h + acc.TransactionDelay` |
| `loc` = `confirmed_db+multisig` | state held; waiting `multisig`, due = never (0), re-read on approval |
| `loc` = cancelled / expired | that state, no credit |
| `loc` = confirmed, sender has no policy in force (`TransactionDelay == 0 && MultiSignNumber == 0`) | credit at `h` |
| confirmed, sender escrow, `Credit` found | credit at `Credit.Settled` |
| confirmed, sender escrow, `Credit` not found, `nodeTip - h > 128` | credit at `h` (sent before the policy took force) |
| confirmed, sender escrow, `Credit` not found, `nodeTip - h <= 128` | state held; waiting `escrow`, due `h + 1` |
| confirmed, sender multisig | no credit yet; waiting `deferred`, `DecideBy = min(h + 60480, nodeTip)` |

A credit whose height is above the block being written is recorded on the tx
row and emitted in the `Change` of the block at that height or, if that block is
already indexed, in the current `Change` (late `seq`, true `Height`).

Re-checks in `OnBlock` for block `h`:
- every transaction of the block with `Kind == approval` or `other`
  (cancellation): if `WaitingNamedBy(the hash it names)` exists, re-read that
  transfer with `Node.Tx`;
- `WaitingDue(h, 500)`: re-read each; reason `deferred` with `DecideBy <= h`:
  `ApprovalsNaming` found -> credit at that last approval's height, else credit
  at the transfer's own height;
- a background sweep of 50 waiting rows per block in hash order (wraps).

A re-read: `held` -> keep (escrow: due = `h + 1`); `confirmed` -> escrow: credit
at `Credit.Settled` (not found: keep, due `h + 1`); multisig: credit at
`ApprovalsNaming` last height, or `h` when the approval is in this block;
cancelled / expired -> state, clear waiting, no credit.

- [ ] **Step 1: Failing tests** (fake node scripts each case, then the indexer
  runs to the tip; assert `Store.Events` and the tx row):
  `TestPlainTransferCreditsAtInclusion`, `TestEscrowLiveSettles` (held at 10,
  delay 5, settles at 15: no event before 15, one credit with Height 15),
  `TestEscrowCancelledNeverCredits`, `TestEscrowHistoricWithCRED` (indexer
  starts when the node is at 500; transfer at 10 reads confirmed, CRED settled
  15), `TestEscrowSenderPlainBeforePolicy` (bare CR, tip 500 -> credit at 10),
  `TestEscrowBareCRNearTipWaits` (Review Focus 3: tip = h+1, bare CR -> no
  event; next block CRED found -> credit), `TestMultisigLiveSettlesAtApproval`,
  `TestMultisigExpired`, `TestMultisigHistoricDeferred` (confirmed at 10,
  approvals at 12 and 14, tip 500: no credit while indexed < 500 (`DecideBy`);
  then one credit with Height 14), `TestMultisigSenderPlainBeforePolicy`
  (no approvals -> credit Height 10 emitted at `DecideBy`), `TestRollbackUndoesSettlement`
  (settle at 15, fork from 13: a revert; tx held again; settles at 16 on the
  new branch: second credit), `TestContractWithAmountNoCredit`,
  `TestNoCreditIsEverMoved` (property over the scripted cases: no tx hash has
  two credits without a revert between them).
- [ ] **Step 2: Run** `go test ./cmd/api/index -run 'Transfer|Escrow|Multisig|Contract|Credit'` - FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run the whole package** `go test ./cmd/api/... -count=1` - PASS.
  **Commit** `API-5 Credit rules for held and deferred transfers`.

---

### Task 6: HTTP skeleton, limits, network and blocks

**Files:**
- Create: `cmd/api/httpapi/server.go`, `limits.go`, `network.go`
- Test: `cmd/api/httpapi/server_test.go`, `network_test.go`

**Interfaces:**
- Consumes: `node.Node`, `index.Store`, `*index.Indexer` (`Lag`).
- Produces:

```go
type Config struct {
    TrustProxy bool; CORSOrigins []string
    APIKeyHashes map[string]string // sha256 hex of key -> consumer name
    Genesis *GenesisInfo           // nil without -genesis
}
type GenesisInfo struct{ BlockInterval, MaxGasPrice int64 }
func New(n node.Node, s index.Store, ix *index.Indexer, cfg Config) http.Handler
func writeError(w http.ResponseWriter, status int, code, message string) // {"error":{"code","message"}}
func writeJSON(w http.ResponseWriter, v any)
func confirmations(indexed, creditHeight int64) (n int64, final bool) // n = indexed-creditHeight+1; final = n > 128
```

Error codes (fixed list): `bad_request`, `not_found`, `rate_limited`,
`node_unavailable`, `index_behind`, `tx_rejected`, `outcome_unknown`,
`cursor_from_another_index`, `too_many_addresses`, `body_too_large`.

Limits per source key (`clientip.Keys(clientip.FromRequest(r, cfg.TrustProxy))`,
the /48 key at 4x), fixed 60 s windows, 50,000 keys a table, a full table
refuses new keys with 429: reads 120, submissions 10, deposit queries 60. A
request with header `X-API-Key` whose SHA-256 is in `APIKeyHashes` is limited
per key at 10x. Pattern: `cmd/website/handlers/ratelimit.go`.

Routes of this task:
- `GET /v1/health` -> `{"node":bool,"indexed":n,"nodeHeight":n,"lag":n,"stopped":"<error or empty>"}`; 200 always.
- `GET /v1/network` -> chainTag, chainId (`common.GetChainID()`), nodeHeight,
  indexedHeight, tipHash, `schemes.primary/secondary{name,publicKeyBytes,signatureBytes,paused}`,
  finalityDepth 128, defaultGasPrice (`keyactions.DefaultGasPrice`), and
  `blockInterval`, `maxGasPrice` only with `cfg.Genesis`. Cached 1 s.
- `GET /v1/blocks/{height}` and `/v1/blocks/latest` (latest = indexed height) ->
  height, hash, parentHash, time, producer, transactions (hashes),
  confirmations, final. From the store; above the indexed height -> 404
  `not_found`.

- [ ] **Step 1: Failing tests** with `httptest`: `TestErrorShape`,
  `TestRateLimitPerSource` (121st read in a window -> 429 `rate_limited` with
  `Retry-After`), `TestAPIKeyRaisesLimit`, `TestLimiterTableFailsClosed`,
  `TestCORSOnlyListedOrigin`, `TestNetworkWithoutGenesisOmitsFields`,
  `TestNetworkNodeDown` (503 `node_unavailable`), `TestBlockAboveIndex404`,
  `TestConfirmationsFinalAt129`.
- [ ] **Step 2: Run** `go test ./cmd/api/httpapi -count=1` - FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** - PASS. **Commit** `API-6 HTTP skeleton, limits, network and blocks`.

---

### Task 7: Accounts, keys, history

**Files:**
- Create: `cmd/api/httpapi/accounts.go`
- Test: `cmd/api/httpapi/accounts_test.go`

**Interfaces:**
- Consumes: Task 6 helpers; `Node.Account`, `Node.Keys`, `Store.History`.
- Produces: routes registered in `New`; `func txJSON(r index.TxRow, indexed int64, viewer *[20]byte) map[string]any`
  (shared with Task 8): hash, kind, state, sender, recipient, amount, fee,
  height, creditHeight (absent when -1), confirmations, final, and with a
  viewer `direction` ("sent"|"received"|"self") and `counterparty`.

Routes:
- `GET /v1/accounts/{address}` -> address, balance, sentCount, receivedCount,
  `policy{escrowDelay, multisigThreshold, multisigSigners[]}`, `pendingPolicy`
  (same fields + `takesForceAt` = `PolicyPendingHeight +
  common.RecoveryCommitMaturityBlocks - 1`, absent when none), height (node tip
  read with it). 40-hex address else 400.
- `GET /v1/accounts/{address}/keys?keyId=<hex>&keyId=...` (0..32 key ids) ->
  hasPrimary, hasSecondary, anyPrimary, anySecondary, recoveryCommit,
  recoveryPending, spareCommit, sparePending, keys[], and the remaining exported
  fields of `wallet.RegisteredKeys` under lowerCamel names. A `ParsePUBA` error
  -> 503 `node_unavailable`.
- `GET /v1/accounts/{address}/transactions?cursor=&limit=` (limit 1..100,
  default 50) -> `{"transactions":[txJSON...],"next":"<cursor or empty>","indexedHeight":n}`.

- [ ] **Step 1: Failing tests**: `TestAccountBalanceIsString`,
  `TestAccountBadAddress400`, `TestPendingPolicyTakesForceAt`,
  `TestKeysRegistryFault503`, `TestHistoryDirectionAndPaging` (viewer sends 2,
  receives 3, one to self; limit 2 -> three pages), `TestHistoryHeldHasNoCreditHeight`.
- [ ] **Step 2: Run** `go test ./cmd/api/httpapi -run 'Account|Keys|History'` - FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** - PASS. **Commit** `API-7 Account, key state and history routes`.

---

### Task 8: Submitting and reading transactions

**Files:**
- Create: `cmd/api/httpapi/transactions.go`
- Test: `cmd/api/httpapi/transactions_test.go`

**Interfaces:**
- Consumes: `Node.Submit`, `Node.Tx`, `Node.Tip`, `Store.Tx`, `txJSON`,
  `index.Classify`, `index.StateOf`, `keyactions.DefiniteRefusal`.

Routes:
- `POST /v1/transactions` body `{"raw":"<hex>"}` (body cap 2 MiB + 64 bytes;
  decoded cap `common.MaxMsgSizeRPC`):
  - bad JSON, bad hex, `node.ErrMalformed` -> 400 `bad_request`, nothing sent;
  - `Submit` nil -> 202 `{"hash":"..","state":"pending"}`;
  - `keyactions.DefiniteRefusal(err)` -> 422 `tx_rejected`, `"resend": true`,
    message = a fixed sentence per class chosen by substring table (pool full,
    insufficient balance, unknown key / account not opened, banned, other) -
    never the node's own text;
  - any other error -> 504 `outcome_unknown`, `"resend": false`, message "The
    node did not confirm the transaction. Read its status before signing
    another: a second transaction would pay twice."
- `GET /v1/transactions/{hash}`: in the store -> `txJSON`. Otherwise
  `Tip` (t1), `Node.Tx`, `Tip` (t2); t1/t2 seq differ or odd, or height fell ->
  503 `node_unavailable`; `ErrNoAnswer` -> 503; location unknown -> 404
  `not_found`; else decoded fields with `state` from `StateOf` and no heights
  (a confirmed location not yet indexed answers `state: "pending"` with
  `"indexing": true` - the index is the only source of credit heights).

- [ ] **Step 1: Failing tests**: `TestSubmitAccepted202`,
  `TestSubmitMalformedSendsNothing` (Review Focus 5: two transactions, trailing
  byte, hash mismatch, odd-length hex - fake saw zero `Submit` calls),
  `TestSubmitRejected422Resend`, `TestSubmitTimeout504NoResend`,
  `TestSubmitNeverRetries` (fake fails once then would succeed: exactly one
  call), `TestSubmitDoesNotLeakNodeText` (node text names `DELEGATED_ACCOUNT=7`:
  response lacks "7" and "DELEGATED"), `TestStatusFromIndex`,
  `TestStatusPendingFromNode`, `TestStatusSeqChanged503`,
  `TestStatusConfirmedButUnindexed`, `TestStatusUnknown404`.
- [ ] **Step 2: Run** `go test ./cmd/api/httpapi -run 'Submit|Status'` - FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** - PASS. **Commit** `API-8 Transaction submission and status`.

---

### Task 9: Deposit feed

**Files:**
- Create: `cmd/api/httpapi/deposits.go`
- Test: `cmd/api/httpapi/deposits_test.go`

**Interfaces:**
- Consumes: `Store.Meta`, `Store.Events`, `Indexer.Lag`.
- Produces:

```go
func encodeCursor(indexID string, seq int64) string // indexID + "." + decimal seq
func decodeCursor(s, indexID string) (seq int64, err error) // "" -> 0; other index -> errOtherIndex
```

Route `POST /v1/deposits/query` body
`{"addresses":["<hex>",...],"cursor":"","limit":n}` (1..1000 addresses, no
duplicates required; limit 1..1000, default 500):
-> `{"events":[{"seq":"..","type":"credit|revert","address","txHash","amount","creditHeight","confirmations","final"}],"cursor":"..","indexedHeight":n,"nodeHeight":n}`.
`cursor` in the reply is that of the last event returned, or the request's when
none. For a `revert`, confirmations is 0 and final false. More than 1000
addresses -> 400 `too_many_addresses`; a cursor of another index -> 409
`cursor_from_another_index`.

- [ ] **Step 1: Failing tests**: `TestDepositsFromEmptyCursor`,
  `TestDepositsOnlyListedAddresses`, `TestDepositsResumeFromCursor` (two calls
  with limit 2 return each event once, in seq order),
  `TestDepositsRevertFollowsCredit`, `TestCursorOfAnotherIndex409` (Review
  Focus 4: build a cursor against one store, query a freshly created one),
  `TestTooManyAddresses400`, `TestDepositsReportLag`.
- [ ] **Step 2: Run** `go test ./cmd/api/httpapi -run 'Deposits|Cursor|TooMany'` - FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** - PASS. **Commit** `API-9 Deposit feed with index-bound cursor`.

---

### Task 10: Binary, start-up and documentation

**Files:**
- Create: `cmd/api/main.go`, `cmd/api/main_test.go`, `docs/api-v1.md`,
  `docs/api-runbook.md`
- Modify: `CLAUDE.md` (Build & Run Commands: the run line; Service/web env
  vars: the API's variables; Core Packages table: one row)

**Interfaces:**
- Consumes: everything above; `genesis.ChainTagFromFile`,
  `genesis.DecodeConfig` (for the two genesis values), `clientrpc.ConnectRPC`,
  `clientrpc.EnsureChainTag`, `oqs.RequireLibraryVersion`.

Command line: `go run ./cmd/api [-node 127.0.0.1] [-listen 127.0.0.1:8090]
[-db ~/.qwid/api/index.db] [-genesis <file>] [-api-keys <file>]`. Environment:
`BIND_ADDRESS` (overrides the host of `-listen`), `TRUST_PROXY`,
`CORS_ALLOWED_ORIGINS`. API keys file: one `<sha256 hex> <name>` per line.

Start-up order, each failure a one-line fatal message:
1. liboqs version gate; connect to the node; `EnsureChainTag`.
2. `Schemes()` (applies them).
3. `-genesis`: `ChainTagFromFile` must equal the node's tag, else
   `genesis file <path> is of chain tag X, the node answers Y`.
4. Open the store (`ErrLocked` -> `another cmd/api holds <path>`), `Pin` the
   tag (`ErrOtherChain` -> `index <path> belongs to chain tag X, the node
   answers Y: start with a new -db file`).
5. Start `Indexer.Run`; serve. SIGINT/SIGTERM: `http.Server.Shutdown`, stop the
   indexer, `Store.Close`.

A goroutine re-runs `Schemes()` every block interval (a voted scheme change),
as the explorer does.

`docs/api-v1.md`: every route with request, response and error codes; the
state table; the credit rules in an exchange's words (plain, escrow, multisig,
contract value not indexed, reconcile with the balance); confirmations and
"final means this node will not rewind below it; the chain has no finality";
how to consume the deposit feed (cursor, reverts, 409 on a new index).
`docs/api-runbook.md`: deployment beside a dedicated non-producing node, TLS
proxy, the files (`index.db`, `-wal`, `.lock`), new genesis = new `-db`, the
indexer-stopped states and what to do (`ErrRewindTooDeep`, a block that does
not decode after a scheme replacement), limits and API keys.

- [ ] **Step 1: Failing tests** in `main_test.go` (start-up as a function
  `run(ctx, args, deps) error` with injectable node and store):
  `TestStartRefusesGenesisOfOtherChain`, `TestStartRefusesIndexOfOtherChain`,
  `TestStartRefusesSecondInstance`, `TestServesAfterStart` (health 200, then
  the fake node grows and `/v1/blocks/latest` follows).
- [ ] **Step 2: Run** `go test ./cmd/api -count=1` - FAIL.
- [ ] **Step 3: Implement `main.go`.**
- [ ] **Step 4: Run** `go test ./cmd/api/... -count=1` and `go vet ./cmd/api/...` - PASS, clean.
- [ ] **Step 5: Write the two documents and the `CLAUDE.md` additions.**
- [ ] **Step 6: Commit** `API-10 cmd/api binary, reference and runbook`.

---

### Task 11: End-to-end on a real node

**Files:**
- Create: `cmd/api/e2e/README.md`, `cmd/api/e2e/run.sh`
- (uses the Docker three-node harness; find it under `deploy/` or the
  audit 2026-10-07 notes - ask the owner for its path if it is not in the tree)

- [ ] **Step 1: Write `run.sh`**: start the harness, start `cmd/api` beside
  node 1 with a fresh `-db`, wait for `/v1/health` lag 0.
- [ ] **Step 2: Checks, each a `curl` + `jq` assertion in the script:**
  a. `/v1/network` chain tag equals `genesisTool tag` of the harness config;
  b. send a transfer with `cmd/sendingTransaction` from a funded wallet:
     `/v1/transactions/{hash}` goes pending -> confirmed, the recipient's
     `/v1/accounts/{a}/transactions` lists it, `/v1/deposits/query` returns one
     `credit`;
  c. the same raw bytes POSTed to `/v1/transactions` again -> 202 (already
     known), still one credit;
  d. partition node 1, send a transfer there, let the other two outgrow it,
     heal: the feed shows a `revert` for that transfer and
     `/v1/blocks/{h}` hashes equal node 2's `BHAT`;
  e. restart `cmd/api`: same `indexID`, the old cursor continues.
- [ ] **Step 3: Run it; record the output in `cmd/api/e2e/README.md`.** If the
  harness cannot run in this environment, say so in the README and in the
  hand-over, and list which checks were not run - do not mark them passed.
- [ ] **Step 4: Commit** `API-11 End-to-end run of cmd/api on the three-node harness`.
