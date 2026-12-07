# Stage 3A: node safety without a new genesis - Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Close X-1..X-4, DEVNET-02, DELTA-03, COORD-02, CRYPTOIMPL-03, NETWORK-02 (residual)..06 and LEDGER-08 so that a disk fault, a fork rewind or one hostile peer can no longer make a running node judge wrongly, run on half-applied state, loop at one height or stall its sending - without any consensus or wire change.

**Architecture:** Registry reads become three-way (found / absent / error); verification code turns a read error into the existing `stateDB.StorageError` panic, recovered only at enumerated entry points by `blocks.GuardLocalFault`. A refused reset after a state-changing application stops the node; a fork rewind holds own production; node-local evidence (linked headers, live producer, sync bodies) counts only what it authenticated. Sending moves to one bounded queue and sender per connection, and the cheap-work paths get named bounds.

**Tech Stack:** Go (`unset GOROOT; /usr/local/go/bin/go`), RocksDB, liboqs. Module `github.com/qwid-org/qwid-node`.

**Spec:** `docs/superpowers/specs/2026-12-07-stage3a-node-safety-design.md` (binding). Code facts: `docs/superpowers/specs/2026-12-07-stage3a-builder-check.md`. Evidence rows: `docs/superpowers/specs/2026-12-07-stage3-reverification.md`. Line numbers below are at base 5e98060 and drift as tasks land - search by function name.

## Global Constraints

- No consensus rule change: a block valid before is valid after on a node whose reads succeed, and the reverse; `blocks.CheckLottery` and every `Check*`/`Verify*` verdict on successful reads unchanged. No P2P wire or handshake change.
- Penalties (`ReduceAndCheckIfBanIP`, `penalizeSource`, `penalizeBatchSource`) only for intrinsic failures; a refusal on our state or a local fault (`blocks.ErrLocalStorage`) charges nobody.
- Every structure added names its bound in a constant with a test of the bound. No new unbounded map or queue.
- A fatal stop only where the alternative is running on state the node knows to be wrong (design anti-goal).
- Go: `unset GOROOT; /usr/local/go/bin/go`; never `-mod=mod`. Tests, `go run` and built binaries NEVER run with the real HOME: use a scratch HOME (packages touching wallets/config isolate via `TestMain` + `internal/testhome`; a new test package that may touch HOME gets `os.Exit(testhome.Run(m))`; when in doubt `HOME=$(mktemp -d)` with a minimal `.qwid/.env`). Never read or write `~/.qwid`; never touch real wallets.
- Do not edit `genesis/config/genesis.json`, `docs/releases/`, or anything outside the worktree.
- Commits: local only, never push; no bare `git stash`. Message starts with `AUD5-3A-<n> ` and ends with the line `Co-Authored-By: Claude Fable 5.2 <noreply@anthropic.com>` (use the model that actually writes the commit if different - the controller will say).
- Before a commit: `go build ./...`, `go vet` of the touched packages, tests of the touched packages; the full `go test ./...` at the end of each task (~6-8 minutes).
- Tests first; each guard test is seen failing before its fix.
- Test fixtures to reuse: `internal/wiredchain` (`New`, `Seal`, `ApplyLive`, `Next`, `StopOnFatal`, `RunUntilFatal`), `blocks.WrapEVMBackendForTest`, `blocks.FailStateCommitReadForTest`, `database.SetBatchFaultForTest`, `liveBlockFunds` (services/nonceService/onmessage.go:522), `applyBlockFunds` / `penalizeBatchSource` (services/syncService/onmessage.go:405-409), `penalizeSource` (services/transactionServices/onmessage.go:549), registry helpers in `blocks/s306_historical_registry_test.go` (`withTempRegistry`, `testIdentity`, `testKey`) and `blocks/key_void_test.go` (`applyRegistration`, `pausePrimaryAt`, `plantedSpare`).
- CLAUDE.md statements about a rule a task changes are updated in Task 11, not before (Task 11 owns all prose).

## Review Focus

1. An entry point that reaches a pubkeys reader without `GuardLocalFault`: a disk fault crashes the node (fail-stop) instead of being a local fault. Pinned by `TestRegistryFaultAtEveryServiceEntryPoint` (Task 3) and `TestRegistryFaultAtEveryBlocksEntryPoint` (Task 2): every listed entry point, with the read fault on, returns/answers its local-fault outcome and no panic escapes.
2. A writer that still writes after a failed read (PB/PS/PR/BK records rewritten from an empty read, losing history). Pinned by `TestWritersWriteNothingOnReadFault` (Task 1): every writer, fault on, leaves every record byte-identical and returns `ErrRegistryRead`.
3. The production hold deadlocking or never ending (a winner that holds, a hold not cleared by restore/drop, the clock never advancing). Pinned by `TestProductionHoldTwoMinuteCap`, `TestProductionHoldClearedWithKeptSuffix` and `TestEqualHeightWinnerNeverHolds` (Task 4).
4. A sender goroutine leak on a path that replaces a connection (accepted replacement, outbound re-dial rekey, recycle, eviction, listener shutdown). Pinned by `TestSenderStopsOnEveryReplacementPath` (Task 8) and `TestEvictionStopsSenders` (Task 9).
5. An honest peer charged by a new penalty (an honest relay of a provisional body, a full-block `st`, a 500-hash `bt` chunk, a late `sh` answer, a local fault in the live producer check). Pinned by `TestHonestRelayNotChargedForUnjudgeableBody` (Task 7), `TestFullBlockStAndBtChunkNotCharged` and `TestLateShAnswerNotCharged` (Task 10), `TestLiveProducerCheckLocalFaultChargesNobody` (Task 6).

---

### Task 1: pubkeys readers, writers and the read-fault seam (design 1a)  [L]

**Files:**
- Modify: `pubkeys/registryHeight.go` (whole file: `RegistrationRecord` :73, `registration` :94, `VoucherSlots` :107, `InheritedSlots` :120, `RegistrationHeight` :131, `schemeBreaks` :149, `RecordSchemeBreak` :173, `DropSchemeBreaksAbove` :193, `retiredSchemes` :211, `RecordRetiredScheme` :240, `DropRetiredSchemesAbove` :253, `SchemeRetiredAsOf` :269, `VoidedAsOf` :303, `SurvivesBreakAt` :310, `RegisteredAsOf` :317, `IsRegisteredUnder` :328, `LoadAddressesAsOf` :345, `LoadPubKeyAsOf` :364, `LoadPubKeyWithPrimaryAsOf` :373, `LoadPubKeyWithPrimaryOfLengthAsOf` :388, `HasKeySurvivingBreakAt` :413, `HasOperatorKeysAsOf` :432, `SecondFactorKeysAsOf` :453, `BoundElsewhereAsOf` :489)
- Modify: `pubkeys/pubKeysTrie.go:186` `LoadAddresses`; `pubkeys/pubKeyHelper.go:84` `AddPubKeyToAddress`, `:114` `LoadPubKey`; `pubkeys/invariant.go:15`
- Create: `pubkeys/errors.go` (sentinels)
- Modify: `database/DbRocksDB.go:443` `Get`, `:476` `GetOptional` (consult the hook)
- Modify: `blocks/processPubKey.go` writers: `StorePubKeyInPatriciaTrie` :103 (string test at :117), `registerPubKey` :374, `removeFromKeyList` :556, `UnregisterPubKeysAboveHeight` :494; `blocks/recovery.go:171,277` (callers of `RecordSchemeBreak`/`RecordRetiredScheme`)
- Modify (compile-only adaptation, see Step 5): every other caller listed by `grep -rn "pubkeys\.\(RegistrationRecord\|IsRegisteredUnder\|BoundElsewhereAsOf\|SecondFactorKeysAsOf\|HasKeySurvivingBreakAt\|HasOperatorKeysAsOf\|SchemeRetiredAsOf\|RegisteredAsOf\|VoidedAsOf\|InheritedSlots\|VoucherSlots\|RegistrationHeight\|SurvivesBreakAt\)(" --include=*.go .`
- Test: `pubkeys/aud5_3a1_registry_fault_test.go` (with a `TestMain` binding `database.MainDB` and `GlobalMerkleTree.DB` to `(&database.BlockchainDB{}).InitInMemory()`), `database/aud5_3a1_read_fault_test.go`, `blocks/aud5_3a1_writer_fault_test.go`

**Interfaces:**
- Consumes: `database.(*BlockchainDB).GetOptional` (exists, :476).
- Produces:
  - `pubkeys.ErrRegistryRead` (`errors.New("key registry read failed")`): every failed read or undecodable record is returned as `fmt.Errorf("%w: <what>: %v", ErrRegistryRead, err)`.
  - `pubkeys.ErrKeyNotFound` (`errors.New("key not found")`, same text as today so log lines do not change): "absent", wrapped by every "no such key / no key as of h / no key of length n" answer.
  - New signatures (absent is never an error for the bool/slice readers):
    `RegistrationRecord(derived common.Address) ([]byte, error)` (nil,nil when absent);
    `VoucherSlots(derived []byte) (byte, error)`; `InheritedSlots(voucher []byte, height int64) (byte, error)`; `RegistrationHeight(derived []byte) (int64, error)`;
    `SchemeRetiredAsOf(name string, asOf int64) (bool, error)`; `VoidedAsOf(derived []byte, asOf int64) (bool, error)`; `SurvivesBreakAt(derived []byte, breakHeight int64, brokenSlots byte) (bool, error)`; `RegisteredAsOf(derived []byte, asOf int64) (bool, error)`; `IsRegisteredUnder(mainAddress, derived common.Address) (bool, error)`;
    `HasKeySurvivingBreakAt(...) (bool, error)`; `HasOperatorKeysAsOf(mainAddress common.Address, asOf int64) (bool, error)`; `SecondFactorKeysAsOf(...) ([]common.PubKey, error)`; `BoundElsewhereAsOf(derived, identity common.Address, asOf int64) (bool, error)`.
    Unchanged signatures, new error kinds: `LoadAddresses`, `LoadAddressesAsOf`, `LoadPubKey`, `LoadPubKeyAsOf`, `LoadPubKeyWithPrimary*`, `LoadPubKeyWithPrimaryOfLength*` (absent -> wraps `ErrKeyNotFound`; read/decode failure -> wraps `ErrRegistryRead`; `LoadPubKeyWithPrimaryOfLengthAsOf` no longer `continue`s past a failed `LoadPubKey` - it returns the read error).
    Writers return `ErrRegistryRead` and write nothing: `RecordSchemeBreak`, `RecordRetiredScheme`, `DropSchemeBreaksAbove`, `DropRetiredSchemesAbove`, `AddPubKeyToAddress`.
  - `database.FailReadsForTest(prefixes ...[2]byte) (restore func())` and `database.ErrInjectedReadFault`: while installed, `Get` and `GetOptional` on ANY `*BlockchainDB` return `ErrInjectedReadFault` for a key whose first two bytes equal one of the prefixes (atomic hook, nil outside tests, like `batchFaultHook` :218). `IsKey` and the iterators are not hooked.

- [ ] **Step 1: Write the failing tests**

`database/aud5_3a1_read_fault_test.go`:
- `TestFailReadsForTest`: put `PRkey`, `XXkey`; with `FailReadsForTest([2]byte{'P','R'})`: `Get(PRkey)` and `GetOptional(PRkey)` return `errors.Is(err, ErrInjectedReadFault)`, `found==false`; `XXkey` reads normally; after `restore()` `PRkey` reads normally.

`pubkeys/aud5_3a1_registry_fault_test.go` (one key registered under identity I with a PR record of 9 bytes, slot 1, and one PB break voiding it):
- `TestRegistrationRecordThreeWay`: absent -> `(nil, nil)`; present -> bytes; PR fault -> `ErrRegistryRead`; stored record of 7 bytes, and of 9 bytes with 9th byte 4 -> `ErrRegistryRead` (no longer "genesis, never voidable").
- `TestReadersNeverAnswerOnReadFault`: table over prefixes `PR`, `PB`, `PS`, `PM` (PubKeyMarshalDBPrefix), `BK` (PubKeyBytesMerkleTrieDBPrefix); for each prefix every reader in the Produces list that reads it returns `errors.Is(err, ErrRegistryRead)` and a zero answer (`false`, `nil`, `0`). In particular, with `PB` failing, `VoidedAsOf(voidedKey)` errs (today: false = in force) and `LoadAddressesAsOf(I, h)` errs (today: lists the voided key); with `PR` failing, `RegisteredAsOf` errs (today: height 0, in force).
- `TestAbsentIsNotAnError`: fresh identity: `LoadAddresses` -> `errors.Is(err, ErrKeyNotFound)` and `!errors.Is(err, ErrRegistryRead)`; `IsRegisteredUnder`, `HasOperatorKeysAsOf`, `BoundElsewhereAsOf` -> `(false, nil)`; `SecondFactorKeysAsOf` -> `(nil, nil)`; `RegistrationHeight` of a key without record -> `(0, nil)`; no PB/PS record -> `SchemeRetiredAsOf` `(false, nil)`.
- `TestAnswersUnchangedOnSuccessfulReads`: the S3-06/KEYS-13 fixtures (voided, matured, not voidable, retired scheme) give exactly the answers of today's readers (assert literal values per case).

`blocks/aud5_3a1_writer_fault_test.go` - `TestWritersWriteNothingOnReadFault` (table; snapshot every `PB`, `PS`, `PR`, `PM`, `BK`, `RK`, `PJ` key's bytes before, compare after):
- `RecordSchemeBreak(h, Slot1)` with `PB` failing -> `ErrRegistryRead`, PB record byte-identical (two earlier breaks still there after restore);
- `RecordRetiredScheme`, `DropRetiredSchemesAbove` with `PS` failing; `DropSchemeBreaksAbove` with `PB` failing -> same;
- `registerPubKey` (via `registerPubKeyAtHeight`) with `PM`, then `BK`, then `PR` failing -> error, no record written, no `PJ` journal entry;
- `removeFromKeyList` with `BK` failing -> returns the error, list unchanged;
- `UnregisterPubKeysAboveHeight` with `PB` failing -> returns the error (signature change below) and touches nothing.

- [ ] **Step 2: Run them to verify they fail**

Run: `unset GOROOT; /usr/local/go/bin/go test ./database ./pubkeys ./blocks -run 'TestFailReadsForTest|TestRegistrationRecordThreeWay|TestReadersNeverAnswerOnReadFault|TestAbsentIsNotAnError|TestAnswersUnchangedOnSuccessfulReads|TestWritersWriteNothingOnReadFault' -count=1`
Expected: build failure (undefined `FailReadsForTest`, `ErrRegistryRead`, wrong arity).

- [ ] **Step 3: Implement the seam and the readers**

`database`: the hook as specified. `pubkeys`: every read goes through `GetOptional` (both `database.MainDB` and `GlobalMerkleTree.DB`); `registration(derived []byte) (int64, byte, error)` refuses a length other than 8/9 and a 9th byte outside 1..3; `schemeBreaks() ([]schemeBreak, error)` refuses a length not a multiple of 9; `retiredSchemes() ([]retiredScheme, error)` refuses trailing bytes or a bad LB entry. `LoadPubKey` does not cache a failed or undecodable read. `KeyListsNameTheirOwner` propagates `ErrRegistryRead`.

- [ ] **Step 4: Implement the writers**

`RecordSchemeBreak`/`RecordRetiredScheme`/`Drop*Above`/`AddPubKeyToAddress`: read first; on `ErrRegistryRead` return it before any `Put`. `blocks/processPubKey.go`: `StorePubKeyInPatriciaTrie` and `AddPubKeyToAddress` test `errors.Is(err, pubkeys.ErrKeyNotFound)` instead of `err.Error() != "key not found"`; `registerPubKey` takes `prev, err := pubkeys.LoadPubKey(...)` three-way (absent -> new key; `ErrRegistryRead` -> return it before any write), `IsRegisteredUnder`, `VoidedAsOf` and `RegistrationRecord` errors returned before any write; `removeFromKeyList(derived, mainAddr common.Address) error`; `unregisterPubKey(...) error`; `UnregisterPubKeysAboveHeight(target, top int64) error` returns the first `ErrRegistryRead` of its drops/undo (its caller in the rewind treats a non-nil error like the other "after the checks passed" failures: `blocks.EVMStateFatal(... ) + EVMStateFatalStep`, services/helperReset.go:226 pattern) - a rewind failure after the loads is fatal as every such failure already is. `blocks/recovery.go:171,277`: the returned error fails the block (already returned today).

- [ ] **Step 5: Compile-only adaptation of the other callers**

Every caller outside `pubkeys` and the writers above takes the new results with ONE rule for this task: an error of any kind goes down the branch that refuses (bool positive readers -> `false`; `BoundElsewhereAsOf` -> `true`; `SchemeRetiredAsOf` -> `false`; `SecondFactorKeysAsOf` -> none; `RegistrationHeight` in `intrinsicVerifyFailure` -> "not intrinsic", return false). This is today's fail-closed behaviour of `LoadAddresses` errors; Tasks 2 and 3 replace it with the designed handling. Each such site gets the comment `// AUD5-3A: read error handled in task 2|3` naming its task, and Tasks 2/3 remove every one (`grep -rn "AUD5-3A: read error handled" .` is empty after Task 3).

- [ ] **Step 6: Run the tests**

Run the command of Step 2. Expected: PASS. Then `go build ./... && go vet ./pubkeys ./database ./blocks && go test ./pubkeys ./database ./blocks ./transactionsDefinition -count=1`.

- [ ] **Step 7: Full suite and commit**

`unset GOROOT; /usr/local/go/bin/go test ./... -count=1` (scratch HOME as in Global Constraints). Commit `AUD5-3A-1 pubkeys registry reads are three-way; writers write nothing after a failed read; database read-fault test seam`.

---

### Task 2: consensus callers and recover points (design 1b)  [M]

**Files:**
- Create: `blocks/localFault.go` (`GuardLocalFault`)
- Create: `transactionsDefinition/registryFault.go` (`RaiseRegistryFault`)
- Modify (raise instead of refuse): `transactionsDefinition/transaction.go:582,732,741,802,825,988,1165`, `transactionsDefinition/recovery.go:65,282,466,515,535`, `transactionsDefinition/keyRegistration.go:168,178`, `blocks/baseBlock.go:238,243`, `blocks/encryptionVote.go:323,401`, `blocks/oracleProofs.go:248`, `blocks/processBlock.go:358,369,387,669,671`, `blocks/processTransaction.go:400,797`, `blocks/recovery.go:147`, `blocks/processPubKey.go:152,331` (`keyRegistrationSlots`/`signerSlots`)
- Modify (guards in blocks entry points whose contract is "item held back, not evicted"): `blocks/processTransaction.go:210` `FilterUnbuildableTransactions`, `blocks/revealLane.go:135` `AssembleCandidate`, `:165` `afterBlockPoolCleanup` (around `PruneDeadReveals`/`PruneDeadKeyRegistrations`, transactionsPool/revealProtection.go:289,326), `blocks/oracleProofs.go:390` `AuthorizedOracleProofs`, `blocks/attestations.go:178` `AuthorizedAttestations`
- Modify: `blocks/processBlock.go:1146` `CheckBlockAndTransferFunds` (already recovers `StorageError`; add nothing but the test) and `blocks/evaluate.go:940` RPC view (exists)
- Modify: `transactionsPool/poolTx.go:469` add `BanCount`
- Test: `blocks/aud5_3a2_registry_local_fault_test.go`, `transactionsDefinition/aud5_3a2_raise_test.go`

**Interfaces:**
- Consumes: Task 1's `pubkeys.ErrRegistryRead`, `database.FailReadsForTest`.
- Produces:
  - `transactionsDefinition.RaiseRegistryFault(err error)`: panics `stateDB.StorageError{Err: err}` iff `errors.Is(err, pubkeys.ErrRegistryRead)`; otherwise returns. (transactionsDefinition may import `core/stateDB`: no cycle - stateDB imports account, common, core/types, crypto, database, logger.)
  - `blocks.GuardLocalFault(f func()) (err error)`: runs f; recovers ONLY a `stateDB.StorageError` panic (`storageErrorOf`, blocks/evmState.go:26) and returns `fmt.Errorf("%w: %v", ErrLocalStorage, se.Err)`; any other panic is re-panicked unchanged; nil when f returns.
  - `(*transactionsPool.TransactionPool).BanCount(hash []byte) int` (read accessor of `bannedTransactions`).
  - Contract for every `Verify*`, `VerifyNonce*`, `Authenticate*`, `Authorize*`, `KeyRegistrationDead`, `RevealBindHeight`, quorum check: a registry read error panics through `RaiseRegistryFault`; their results keep meaning "the signature/rule holds" on successful reads.

- [ ] **Step 1: Write the failing tests**

`transactionsDefinition/aud5_3a2_raise_test.go`:
- `TestRaiseRegistryFaultOnlyOnReadErrors`: `RaiseRegistryFault(nil)` and `(pubkeys.ErrKeyNotFound)` return; `(fmt.Errorf("%w: x", pubkeys.ErrRegistryRead))` panics with a value of type `stateDB.StorageError` whose `Unwrap()` is `ErrRegistryRead`.
- `TestVerifyRaisesOnRegistryFault`: a correctly signed transfer of a registered sender; with `PR` failing `tx.Verify(...)` panics `StorageError`; with no fault it returns true (unchanged verdict).

`blocks/aud5_3a2_registry_local_fault_test.go` (wiredchain chain; for each prefix in `PR`, `PB`, `PS`, `PM`, `BK`):
- `TestBlockOfVoidedKeyIsLocalFaultUnderReadFault`: a block whose header is signed by a key a break voided (use `pausePrimaryAt` + `plantedSpare` shape) and, separately, a block signed by a valid key; fault on: `CheckBlockAndTransferFunds` returns `errors.Is(err, ErrLocalStorage)` for both; after the caller's reset `ComputeStateRoot(parent)` equals the value before; no tx hash of the block in `BadTransactionDBPrefix` (`CheckFromDBPoolTx`), `PoolsTx.BanCount(h) == 0` for each; fault off: the voided-key block is refused (not `ErrLocalStorage`) and the valid one applies (unchanged verdicts).
- `TestGuardLocalFault`: returns nil for a normal f; `ErrLocalStorage` for `panic(stateDB.StorageError{...})`; re-panics `panic("x")` (assert with `require.PanicsWithValue`).
- `TestRegistryFaultAtEveryBlocksEntryPoint` (Review Focus 1): fault on `PR`; `FilterUnbuildableTransactions` and `AssembleCandidate` on a pool holding a key registration and a reveal return without panicking and return those transactions NOT (held back) while `PoolsTx.TransactionExists` stays true for each (not evicted); `afterBlockPoolCleanup(h)` evicts nothing; `AuthorizedOracleProofs`/`AuthorizedAttestations` return an empty list without panicking; no `// AUD5-3A: read error handled in task 2` comment remains (`TestNoTask2Markers`: source scan of `blocks/`, `transactionsDefinition/`).

- [ ] **Step 2: Run them to verify they fail**

Run: `unset GOROOT; /usr/local/go/bin/go test ./transactionsDefinition ./blocks -run 'TestRaiseRegistryFault|TestVerifyRaisesOnRegistryFault|TestBlockOfVoidedKeyIsLocalFaultUnderReadFault|TestGuardLocalFault|TestRegistryFaultAtEveryBlocksEntryPoint|TestNoTask2Markers' -count=1`
Expected: FAIL (undefined helpers; voided block refused instead of local fault).

- [ ] **Step 3: Implement**

Helpers as specified. Each listed consensus call site: `if err != nil { RaiseRegistryFault(err); <today's refusal> }` (blocks code calls `transactionsDefinition.RaiseRegistryFault`). Filters: run each item's judgement inside `GuardLocalFault`; on a local fault the item is held back (kept pooled, not marked, not dropped) and one line `LOCAL STORAGE FAULT in the producer filter - <n> transaction(s) held back` is logged at most once a minute.

- [ ] **Step 4: Run the tests** - command of Step 2, expected PASS; then `go build ./... && go vet ./blocks ./transactionsDefinition ./transactionsPool && go test ./blocks ./transactionsDefinition ./transactionsPool -count=1`.

- [ ] **Step 5: Full suite and commit** - `AUD5-3A-2 registry read errors in verification are local faults; GuardLocalFault; producer filters hold back on a fault`.

---

### Task 3: pool, nonce, sync, RPC and signing callers (design 1c)  [M]

**Files:**
- Modify: `services/nonceService/onmessage.go:84-100` (nonce receipt: `VerifyNonce`, the `LoadPubKeyWithPrimary` probe at :94, `countsOnTip` -> `ProofCounts`), `:308-312` (live `bl` `CheckBaseBlock`), `services/nonceService/replay.go:198` (`admitNonce` takes the counts result, see Step 3)
- Modify: `services/nonceService/serviceNonce.go:281,307` (`canProduce`, `canEmit`), `:533` (`ownKeyRegistered`), `:119` `generateNonceMsg`; `services/signingSlot.go:30-60` `SigningSlot`; `services/blockCreation.go:41` `ProducerMayTry` and `CreateBlockFromNonceMessage`
- Modify: `services/transactionServices/onmessage.go:584` `admitToPool`, `:707` `admitSolicited`, `:300-334` bx worker (`canVerify` probe :306-310, `t.Verify` :312), `services/transactionServices/intrinsic.go:38` `intrinsicVerifyFailure`
- Modify: `services/syncService/onmessage.go:1158-1190` (verify pass `CheckBaseBlock`, charge at :1184), `:1300-1316` (batch application), `services/syncService/fork_verify.go:106` `competingBlockValidOn`, `:165` `linkedHeader`, `:192` `verifiedAheadTop`
- Modify: `rpc/server/server.go:1445-1480` (PUBA) and every other `pubkeys.` reader in `rpc/server/server.go`; `cmd/registerPubKey/main.go:126,140,164,214,224,249,259`
- Test: `services/nonceService/aud5_3a3_registry_fault_test.go`, `services/transactionServices/aud5_3a3_registry_fault_test.go`, `services/syncService/aud5_3a3_registry_fault_test.go`, `services/aud5_3a3_signing_fault_test.go`, `rpc/server/aud5_3a3_puba_fault_test.go`

**Interfaces:**
- Consumes: Task 2's `blocks.GuardLocalFault`, `blocks.ErrLocalStorage`; Task 1's `database.FailReadsForTest`.
- Produces: `services.ErrSigningKeyUnreadable` (`errors.New("cannot read this node's registered keys")`); `SigningSlot` keeps its signature and answers "no slot" on a fault (`(false, false)`), logging `ErrSigningKeyUnreadable` at most once a minute (one shared limiter `services.noteLocalSigningFault()`); `admission` `refusedLocalFault` (exists, onmessage.go:525) is now also returned by `admitToPool`/`admitSolicited` when `Verify` raises.

Outcomes, exactly the design table:
| Entry point | On a local fault |
|---|---|
| live `bl` `CheckBaseBlock` (nonceService :308) | block left unjudged: no `ReduceAndCheckIfBanIP`, no reset, return (normal paths retry) |
| sync verify pass (sync :1158) | stop the batch at this block exactly like `verifiedUpTo > h` / return; no charge at :1184 |
| sync batch application (sync :1300) | as a `fundsErr` today: reset to parent, no charge |
| nonce receipt (`VerifyNonce`, `ProofCounts`) | nonce dropped, sender not charged, replay slot not taken |
| `admitToPool`, `admitSolicited` | `refusedLocalFault`, source not charged |
| `intrinsicVerifyFailure` | false (not intrinsic) |
| bx goroutine | body stored as today (Task 7 later makes it provisional); a local fault never drops it and never charges |
| fork gate (`competingBlockValidOn`), `linkedHeader`, `verifiedAheadTop` | `forkRefused` / false / stop the run; nothing armed |
| `SigningSlot`, nonce creation, block creation | nothing signed this round, logged at most once a minute |
| RPC `PUBA` and other key answers | error reply `{"error":"the node could not read its key registry - try again"}`, never "no keys" |
| `cmd/registerPubKey` | stops with the error (exit 1, message names `ErrRegistryRead`) |

- [ ] **Step 1: Write the failing tests** (each with `FailReadsForTest([2]byte{'P','R'})` and again with `{'B','K'}`)

- `TestRegistryFaultAtEveryServiceEntryPoint` (nonceService, Review Focus 1): a valid nonce and a valid live block from a peer: nonce -> not stored (`oracles` proof count unchanged), `nonceAlreadyProcessed(hash) == false`, penalty counter 0 (swap `tcpip.ReduceAndCheckIfBanIP` through a new `var penalizePeer = tcpip.ReduceAndCheckIfBanIP` in nonceService); block -> not applied, `liveBlockFunds` not called, penalty 0; after `restore()` both succeed.
- `TestAdmissionLocalFault` (transactionServices): `admitToPool(valid)` == `refusedLocalFault`; a `tx` frame of it charges nothing (`penalizeSource` counter 0); `admitSolicited` == `refusedLocalFault`; `intrinsicVerifyFailure(forged) == false`; a bx answer of an expected body stores it (`CheckFromDBPoolTx(D0)` true) and charges nothing.
- `TestSyncLocalFaultChargesNobody` (syncService): a solicited `sh` batch of valid headers: verify pass stops, `penalizeBatchSource` and `tcpip.ReduceAndCheckIfBanIP` (through a new `var penalizePeer`) counters 0; `verifiedAheadTop` returns h; `competingBlockValidOn` returns `forkRefused`.
- `TestSigningSlotFault` (services): `SigningSlot` -> `(false,false)`; `ProducerMayTry` false; no panic.
- `TestPUBAFaultIsAnError` (rpc/server): reply contains `"error"` and no `"hasPrimary":false`.
- `TestNoTask3Markers`: source scan of `services/`, `rpc/`, `cmd/` finds no `AUD5-3A: read error handled`.

- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./services/... ./rpc/server -run 'RegistryFault|AdmissionLocalFault|SyncLocalFault|SigningSlotFault|PUBAFault|NoTask3Markers' -count=1` - Expected: FAIL (panic escapes / penalty charged).

- [ ] **Step 3: Implement** each row above with `blocks.GuardLocalFault` at the entry point. Nonce receipt: evaluate `countsOnTip(...)()` under the guard BEFORE `admitNonce` (which claims the replay slot first, replay.go:202) and pass `func() bool { return counted }` - accepted cost: one `ProofCounts` per received nonce. `cmd/registerPubKey`: each reader's `ErrRegistryRead` -> `log.Fatalf`.

- [ ] **Step 4: Run** Step 2 command, PASS; `go build ./... && go vet ./services/... ./rpc/... ./cmd/registerPubKey && go test ./services/... ./rpc/... -count=1`.

- [ ] **Step 5: Full suite and commit** - `AUD5-3A-3 registry faults at pool, nonce, sync, RPC and signing entry points are local: nobody charged, nothing signed`.

---

### Task 4: refused reset stops the node; production hold after a fork rewind (design sections 2 and 3)  [M]

**Files:**
- Modify: `services/helperReset.go:151` `ResetAccountsAndBlocksSync`, `:159` `ResetAccountsAndBlocksSyncLocked` (both gain a bool result: the result of `resetAccountsAndBlocksSyncLocked`, :182)
- Create: `services/stateResetFatal.go` (`StateResetFatal`), `services/productionHold.go`
- Modify: `blocks/processBlock.go:1146-1216` (`CheckBlockAndTransferFunds`/`checkBlockAndTransferFunds`: report "nothing applied")
- Modify callers: `services/nonceService/onmessage.go:530-550` `applyLiveBlock`; `services/syncService/onmessage.go:1314,1319` (batch application), `:876` (rewind after `LoadHashOfBlock` failed), `:799` and `:907` (`RewindForFork`); `services/forkSuffix.go:247` `RewindForFork` (gains bool), `:370`, `:462,466` (`reapplyKept`), `:171` `clearKeptSuffix`
- Modify: `services/blockCreation.go:41` `ProducerMayTry`; `services/nonceService/serviceNonce.go:289` `mayEmitNonce`
- Test: `services/aud5_3a4_reset_fatal_test.go`, `services/aud5_3a4_production_hold_test.go`, `services/nonceService/aud5_3a4_live_reset_test.go`, `services/syncService/aud5_3a4_batch_reset_test.go`, `blocks/aud5_3a4_nothing_applied_test.go`

**Interfaces:**
- Consumes: `blocks.EVMStateFatal` (hookable var, blocks/evmState.go:42), `blocks.EVMStateFatalStep` (:46), `common.CatchUpGrace` (20 s, common/variables.go:73), `keptSuffixMeta.Required` (forkSuffix.go).
- Produces:
  - `blocks.ErrNothingApplied` (`errors.New("refused before any state change")`) and `blocks.StateChanged(err error) bool` (false for nil or an error wrapping `ErrNothingApplied`, true otherwise - a recovered panic included unless it happened before the mark). `checkBlockAndTransferFunds` sets a mutation mark right after `VerifyStateRoot` passes (processBlock.go:1209); every error returned or panic recovered before the mark wraps `ErrNothingApplied` (header signature :1201, state root :1207, and a local fault in either). Everything after the mark counts as state-changing (conservative, design: "a failure at the header-signature or state-root step has not").
  - `func ResetAccountsAndBlocksSync(height int64) bool`, `func ResetAccountsAndBlocksSyncLocked(height int64) bool` (false: refused before touching anything).
  - `func StateResetFatal(height int64, reason string)`: calls `blocks.EVMStateFatal(fmt.Sprintf("FATAL: the state could not be reset to height %d after a failed block: %s", height, reason) + blocks.EVMStateFatalStep)`; persists nothing first.
  - `func RewindForFork(forkParent int64, adopt ForkAdoption) bool`.
  - `func ProductionHeld(now time.Time) bool`; constants `productionHoldGrace = common.CatchUpGrace`, `productionHoldCap = 2 * time.Minute`; unexported `startProductionHold(required int64, now time.Time)`, `clearProductionHold()`.

Section 2 rule per caller:
| Caller | Reset refused and `blocks.StateChanged(err)` | Otherwise |
|---|---|---|
| `applyLiveBlock` (funds error, and `CommitLiveBlock` error - always state-changing) | `StateResetFatal(parent, err.Error())` | as today |
| sync batch application :1314/:1319 | `StateResetFatal(parent, ...)` | as today |
| `reapplyKept` :462/:466 (failed kept block) | `StateResetFatal(parent, ...)` | as today |
| `RewindForFork`, sync :876, :799, :907, `restoreKeptSuffixLocked` :370 | never fatal: log the refusal and abandon (the callers return) | as today |

Section 3 hold: `RewindForFork` that succeeded calls `startProductionHold(required, now)` with `required` = the kept record's `Required` after the rewind (`loadKeptMeta`), else `adopt.Required`. State (memory only, one mutex): `required`, `until = now + productionHoldGrace`, `capAt = now + productionHoldCap`, `lastHeight = common.GetHeight()`. `ProductionHeld(now)`: no hold -> false; `common.GetHeight() >= required` or `now > capAt` -> clear, false; height above `lastHeight` (a block of the adopted branch applied - after the rewind every applied block is on it) -> `lastHeight` = height, `until = now + productionHoldGrace`; `now > until` -> clear, false; else true. `clearKeptSuffix` (restore or drop) calls `clearProductionHold()`. `ProducerMayTry` returns false while held; `mayEmitNonce` returns false while held (the node sends no own nonce, attestations included).

- [ ] **Step 1: Write the failing tests**

- `TestNothingAppliedBoundary` (blocks): a block with a bad header signature and one with a wrong `StateRoot` -> `errors.Is(err, ErrNothingApplied)`, `StateChanged(err)==false`; a block failing at the supply check (after `EvaluateSmartContracts`) -> `StateChanged(err)==true`; `StateChanged(nil)==false`.
- `TestRefusedResetAfterMutationIsFatal` (nonceService, wiredchain + `wiredchain.StopOnFatal`): `liveBlockFunds` returns `fmt.Errorf("supply")` (state-changing); force the reset to refuse with `blocks.FailStateCommitReadForTest` (makes `consistentRewindTarget` return -1); assert one fatal message starting `FATAL: the state could not be reset to height ` containing `after a failed block: supply` and ending with `blocks.EVMStateFatalStep`; `wiredchain.SCHeights` unchanged (no persist point written).
- `TestRefusedResetBeforeMutationIsNotFatal` (nonceService): `liveBlockFunds` returns `fmt.Errorf("%w: sig", blocks.ErrNothingApplied)`, reset refused -> no fatal, `applyLiveBlock` false.
- `TestRefusedForkRewindIsNotFatal` (services): `RewindForFork` with the reset refused -> returns false, no fatal, no hold (`ProductionHeld(now)==false`).
- `TestBatchAndKeptSuffixRefusedResetFatal` (syncService and services): same as the live case for the batch (`applyBlockFunds` failing after mutation) and for `reapplyKept` (`applyKeptBlock` failing).
- `TestProductionHoldAfterForkRewind`: after a successful `RewindForFork(h-1, {Required: h+2})`: `ProducerMayTry(...)` false and `mayEmitNonce()` false.
- `TestProductionHoldRenewedByProgress`: at now+15 s set height +1 -> held at now+30 s; at now+51 s without progress -> not held.
- `TestProductionHoldEndsAtRequired`: height reaches `required` -> not held at once.
- `TestProductionHoldTwoMinuteCap` (Review Focus 3): progress every 10 s, `required` never reached -> held at now+119 s, not held at now+121 s.
- `TestProductionHoldClearedWithKeptSuffix` (Review Focus 3): `restoreKeptSuffixLocked` and the drop branch of `RestoreKeptSuffixIfDue` (h >= Required) both clear it.
- `TestEqualHeightWinnerNeverHolds` (Review Focus 3): the node whose tip wins `BetterAtEqualHeight` receives the losing block: no `RewindForFork`, `ProductionHeld==false`.

- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./blocks ./services/... -run 'NothingApplied|RefusedReset|RefusedForkRewind|BatchAndKeptSuffix|ProductionHold|EqualHeightWinner' -count=1` - Expected: FAIL.

- [ ] **Step 3: Implement** as specified. Every existing caller of the two reset functions that ignores the result compiles unchanged (Go allows an ignored result) - grep them and decide per the table; those not in the table keep today's behaviour with an explicit `_ =`.

- [ ] **Step 4: Run** Step 2 command, PASS; build, vet, package tests.

- [ ] **Step 5: Full suite and commit** - `AUD5-3A-4 a refused reset after a state-changing block stops the node; no own production while a fork is adopted`.

---

### Task 5: lottery evidence counts only what was authenticated (design section 4)  [M]

**Files:**
- Create: `blocks/lotteryEvidence.go`
- Modify: `account/stakingSnapshot.go:55-80` (add `IsAttester`)
- Modify: `services/syncService/fork_verify.go:106` `competingBlockValidOn`, `:165` `linkedHeader` (`verifiedAheadTop` :192, `branchTipFrom` :224 and `strongerBranch` :266 use it unchanged)
- Do NOT modify: `blocks/lottery.go:86` `CheckLottery`, `blocks/attestations.go:50` `attestationCount`
- Test: `blocks/aud5_3a5_lottery_evidence_test.go`, `account/aud5_3a5_snapshot_attester_test.go`, `services/syncService/aud5_3a5_linked_header_test.go`

**Interfaces:**
- Consumes: Task 2's `GuardLocalFault`; `validProofWithAttestations` (blocks/proofOfSynergy.go:23), `lotteryHash`, `blockNonce`, `freshNonceAccountOf` (attestations.go:26), `proofPauseFlags`, `decodeProof`.
- Produces:
  - `func (s *StakingSnapshot) IsAttester(delegatedAccount int, operator common.Address, height int64) bool` - `account.IsAttester` (accountsStakingStates.go:390) over the snapshot's accounts and its own `MaturedStakeInDelegatedAccount`.
  - `func blocks.AuthorizeAttestationSignersIn(s *account.StakingSnapshot, atts [][]byte, height int64) error` - rule A4 (`AuthorizeAttestationSigners`, attestations.go:157) on a snapshot.
  - `func blocks.CheckLotteryEvidence(bl, parent Block, s *account.StakingSnapshot, asOf int64) error` - node-local, in order: (1) `bl.BaseBlock.CalcBodyHash()` (baseBlock.go:464) must equal the header's `BodyHash`, else error; (2) block nonce == header `SignatureMessage` and `validProofWithAttestations(ticket, difficulty, 0)` -> nil, no authentication; (3) otherwise count the distinct non-producer delegated accounts whose fresh nonce (same filter as `attestationCount`, incl. the paused-primary rule) in `Attestations` or `OracleProofs` passes `VerifyNonceAsOf(sigNames of parent, pause flags of parent, asOf)` AND is authorised on `s` (attestation: `s.IsAttester(id, sender, height)`; oracle proof: `s.OperatorAt(id, height) == sender`); a signature or authorisation that cannot be judged counts 0; `validProofWithAttestations(ticket, difficulty, n)` decides. A registry read error panics (Task 2 contract) - callers guard.
  - `func blocks.EvidenceAuthenticationsForTest() int64` (atomic counter of step-3 signature checks).

- [ ] **Step 1: Write the failing tests**
- `TestSnapshotIsAttesterMatchesLive` (account): for an attester, a validator, an under-stake and an unmatured account, the snapshot written from the live state answers what `account.IsAttester` answers.
- `TestEvidenceIgnoresUnsignedAttestations` (blocks): an eligible producer's block that wins only with 3 bonus attestations whose signatures are garbage -> `CheckLotteryEvidence` errs while `CheckLottery` passes (consensus code unchanged).
- `TestEvidenceIgnoresForgedFreshNonce`: the same with the bonus from an oracle proof (fresh nonce) whose signature is forged -> errs.
- `TestEvidenceCountsAuthenticBonus`: with genuine, authorised attestations -> nil.
- `TestEvidenceWithoutBonusAuthenticatesNothing`: a block winning at bonus 0 carrying 5 attestations -> nil and `EvidenceAuthenticationsForTest()` unchanged.
- `TestEvidenceRefusesAlteredBody`: one attestation removed from the body after signing -> body-hash error.
- `TestLinkedHeaderUsesEvidence` (syncService): the unsigned-bonus header is not linked, `verifiedAheadTop` returns h, `common` verified-ahead record not armed, `branchTipFrom` does not pass it; the authentic one is linked.
- `TestForkGateAuthorizesAttestersOnSnapshot`: `competingBlockValidOn` of a block whose attestation signer is not the snapshot's attester -> `forkRefused` (not `forkInvalid`).

- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./account ./blocks ./services/syncService -run 'SnapshotIsAttester|Evidence|LinkedHeaderUsesEvidence|ForkGateAuthorizes' -count=1` - FAIL.
- [ ] **Step 3: Implement** as specified. `linkedHeader` replaces `blocks.CheckLottery(block, parent) == nil` (:180) by `GuardLocalFault`-wrapped `CheckLotteryEvidence(block, parent, snap, common.GetHeight())` == nil (the snapshot it already reads); a local fault is false. `competingBlockValidOn` adds `AuthorizeAttestationSignersIn(snap, block.BaseBlock.Attestations, h)` -> `forkRefused`.
- [ ] **Step 4: Run** Step 2 command, PASS; build, vet, package tests.
- [ ] **Step 5: Full suite and commit** - `AUD5-3A-5 linked headers count only authenticated attestations and fresh nonces; snapshot A4 in the fork gate`.

---

### Task 6: the live path judges producer and signature before applying (design section 5)  [S]

**Files:**
- Modify: `blocks/processBlock.go` (new exported function next to `checkBlockProducer` :139 and `verifyBlockHeaderSignature` :1078)
- Modify: `services/nonceService/onmessage.go:308-325` (between `CheckBaseBlock` and `applyLiveBlock`)
- Test: `services/nonceService/aud5_3a6_live_producer_test.go`

**Interfaces:**
- Consumes: Task 2 `GuardLocalFault`; Task 3's `penalizePeer` var in nonceService; Task 4's reset-call counting (wrap `services.ResetAccountsAndBlocksSyncLocked` through a nonceService var `resetToParent`).
- Produces: `func blocks.LiveProducerRefusal(newBlock *Block, lastBlock Block) error`: on the live state (= the parent), in order: delegated id valid (1..255); `account.IsTop128StakingNode(id, header.OperatorAccount, h)`; `ProducerStakeMatured(id, h)`; `account.OperatorAt(id, h)` equals `header.OperatorAccount` and is not zero; then `verifyBlockHeaderSignature(newBlock, lastBlock)`. Nothing else (not the whole `VerifyStakeDependent`). Batched sync unchanged.

Handler: `err := GuardLocalFault(func(){ refusal = LiveProducerRefusal(...) })`; local fault -> return, no charge; refusal -> log, `penalizePeer(addr)` once, return without any reset; nil -> `applyLiveBlock`.

- [ ] **Step 1: Write the failing tests** (wiredchain; a real producer's winning second and a lottery-valid block):
- `TestLiveForgedSignatureRefusedAndCharged`: header signature bytes flipped -> not applied, `liveBlockFunds` not called, reset count 0, penalty 1.
- `TestLiveOtherKeyNamingItselfOperatorRefused`: header re-signed by another registered key whose identity is set as `OperatorAccount` -> same assertions.
- `TestLiveGenuineBlockApplies`: penalty 0, height +1.
- `TestLiveProducerCheckLocalFaultChargesNobody` (Review Focus 5): `FailReadsForTest({'P','M'})` -> not applied, penalty 0, reset 0.
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./services/nonceService -run 'TestLive' -count=1` - FAIL (forged block reaches `applyLiveBlock` and reset).
- [ ] **Step 3: Implement** as specified.
- [ ] **Step 4: Run** PASS; build, vet, `go test ./blocks ./services/nonceService -count=1`.
- [ ] **Step 5: Full suite and commit** - `AUD5-3A-6 live blocks: producer eligibility and header signature checked before application; forger charged, no reset`.

---

### Task 7: provisional sync bodies (design section 6)  [L]

**Files:**
- Modify: `transactionsPool/poolBodies.go` (provisional set next to the solicited records; `ForgetSolicitedBodies` :433 and the sweep's deletion of a solicited record also drop the provisional mark)
- Modify: `transactionsPool/helper.go:12` (new drop path beside `RemoveBadTransactionByHash`)
- Modify: `blocks/processBlock.go:536-570` (phase 1: BT fallback), `:605-625` (phase 3 `!verified[i]`), new typed error
- Modify: `services/transactionServices/onmessage.go` bx worker :255-334, `admitVerified` :621, `admitSolicited` :707, `loadForBt` :874, `loadForSt` (end of file); `services/transactionServices/expectedbodies.go` (cap function)
- Modify: `services/syncService/onmessage.go:1300-1316` (fundsErr branch), `services/syncService/missingtx.go:302` `requestMissingTxs` (used to re-request)
- Test: `transactionsPool/aud5_3a7_provisional_test.go`, `services/transactionServices/aud5_3a7_provisional_test.go`, `services/syncService/aud5_3a7_provisional_test.go`

**Interfaces:**
- Consumes: Task 3 (bx local-fault handling), `takeExpectedFrom` (expectedbodies.go:163), `ExpectTxBodies` (:111), `maxFallbackClocks()` (:240), `common.MaxBatchBodies()` (common/variables.go:86), `intrinsicVerifyFailure`, `maxIntrinsicChecksPerFrame` (8).
- Produces:
  - `func (tp *TransactionPool) MarkProvisional(hash []byte, limit int) bool` (false when `limit` marks exist: the body is then NOT stored and its expectation re-armed); `IsProvisional(hash []byte) bool`; `ClearProvisional(hash []byte)`; `ProvisionalCount() int`. A mark stays after its body is dropped, until a verifying copy clears it or its solicited record goes.
  - `func transactionsPool.DropProvisionalBody(hash []byte)`: deletes the D0 body only - no BadTransactionDB copy, no `BanTransactionByHash`, no pool removal of other kinds.
  - `transactionServices.maxProvisionalBodies() int` = `common.MaxBatchBodies() + maxFallbackClocks()*common.MaxTransactionsPerBlock` (one batch of full blocks plus one header per fallback slot; 105,000 + 280 x 5000 at today's values).
  - `blocks.TxSignatureError{Height int64; Hashes [][]byte}` with `Error()` "transaction(s) fail signature verification as of block <h>"; `CheckBlockTransfers` returns it (wrapped as today's `badTxErr`) listing every `!verified[i]` hash and the BT-fallback failure hash (:566).
  - `func syncService.otherSyncPeer(exclude [4]byte) ([4]byte, bool)` - a connected sync peer other than `exclude` (from `peersAhead`/the live claims), false when none.

Rules (verbatim from the design, mapped to code):
- bx worker: a requested body that fails `Verify` on the current state: if `intrinsicVerifyFailure(t)` (at most `maxIntrinsicChecksPerFrame` checks per frame) -> not stored, its expectation re-armed (`ExpectTxBodies` for a run hash; the slot keeps its header), and the frame's sender charged ONCE per frame; otherwise stored and `MarkProvisional(h, maxProvisionalBodies())` - nobody charged.
- A bx body whose hash `IsProvisional` is accepted without an expectation: if it verifies it overwrites D0 and `ClearProvisional`; if not it is ignored (counted, not charged unless intrinsic).
- Never served: `loadForSt` and `loadForBt` skip a D0 body that `IsProvisional` (TT and BT lookups unchanged). Never pooled: `admitVerified` and `admitSolicited` treat a provisional D0 body as absent, and a verifying copy they store clears the mark.
- `CheckBlockTransfers` phase 3: a `!verified[i]` hash that `IsProvisional` -> `DropProvisionalBody` instead of `RemoveBadTransactionByHash`; phase 1 skips the BadTransactionDB fallback for a provisional hash (it is missing, so `IsAllTransactions` lists it).
- Sync batch fundsErr with `errors.As(err, &TxSignatureError)`: for its provisional hashes re-arm `ExpectTxBodies` and `requestMissingTxs(peer, hashes, h)` with `peer` = `otherSyncPeer(addr)` or `addr` when none; the block's server is not charged (no charge exists there today - keep it so); the block is retried when the body arrives.

- [ ] **Step 1: Write the failing tests**
- `TestProvisionalBound` (transactionsPool): `MarkProvisional` with limit 3 accepts 3, refuses the 4th; `ClearProvisional` frees a place; `ForgetSolicitedBodies` and the sweep of an expired solicited body clear the mark.
- `TestDropProvisionalBodyNoBanNoBT`: after `DropProvisionalBody(h)`: D0 gone, `CheckFromDBPoolTx(BadTransactionDBPrefix, h)` false, `PoolsTx.BanCount(h) == 0`.
- `TestProvisionalNotServed` (transactionServices): a provisional body is not in an `st` answer nor a `bt` answer; a confirmed one is.
- `TestHonestRelayNotChargedForUnjudgeableBody` (Review Focus 5): an expected body signed with a key this node does not know yet -> stored provisional, `penalizeSource` 0; an expected body whose hash does not match -> not stored, charged once for the frame.
- `TestVerifyingCopyReplacesProvisional`: genuine copy arrives after a bad-signature one -> D0 holds the genuine bytes, mark cleared; a second bad copy is ignored.
- `TestProvisionalRoundTrip` (syncService, wiredchain): peer A answers a genuine hash with a bad-signature body; the block fails with `TxSignatureError`; the body is gone, `BanCount==0`, not in BT, the hash is requested from B (`requestMissingTxs` stub records `B`); B's body stored -> the block applies on retry.
- `TestBatchKeyRegistrationBodyStaysAndApplies`: a body that fails `Verify` only because its sender's key registers in an earlier block of the batch is stored provisional and the batch applies (no drop, no re-request).
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./transactionsPool ./services/transactionServices ./services/syncService -run 'Provisional|HonestRelay|VerifyingCopy|BatchKeyRegistrationBody' -count=1` - FAIL.
- [ ] **Step 3: Implement** as specified (bounds and messages above; one log line per bx answer gains `; %d stored provisional` and `; %d provisional replaced`).
- [ ] **Step 4: Run** PASS; build, vet, package tests incl. `./blocks`.
- [ ] **Step 5: Full suite and commit** - `AUD5-3A-7 sync bodies failing Verify are provisional: never served or pooled, dropped without a ban and re-requested when their block fails`.

---

### Task 8: one bounded queue and one sender per connection (design section 7)  [L]

**Files:**
- Create: `tcpip/sender.go` (queue, sender goroutine, registry, budgets)
- Modify: `tcpip/listenerTcpService.go:162-229` `LoopSend` (snapshot targets as today, enqueue, no write), `:100` `closeAndRemovePeerTopic`, `:123-160` `StartNewListener` close loop, `:560-600` outbound re-dial rekey, `:665` `CloseAndRemoveConnection`
- Modify: `tcpip/recieverTcpService.go:429` `Send` (split: `writeFrame(conn, frame)` writes an already encoded frame with the unchanged deadline `4*time.Second + time.Duration(len(frame)/(64*1024))*time.Second`), `:614` `publishAcceptedConn` (replacement stops the old sender)
- Modify: `tcpip/helper.go:66` `BanIP` (stops senders via `CloseAndRemoveConnection`)
- Modify: `services/transactionServices/serviceTransaction.go:324` `SendChannelCongested`, its callers in `onmessage.go` (`st`, `bt`)
- Test: `tcpip/aud5_3a8_sender_test.go`, `services/transactionServices/aud5_3a8_congestion_test.go`

**Interfaces:**
- Consumes: `MaxMessageSizeForTopic` (helper.go:219), `encodeFrame` (peerHandle.go:270).
- Produces:
  - Constants: `senderQueueFrames = 64`; per connection at most `senderQueueFrames` frames AND at most `MaxMessageSizeForTopic(topic)` bytes queued; `topicFrameBudget = 8` -> per topic at most `8 * MaxMessageSizeForTopic(topic)` bytes of DISTINCT frames queued in total (a shared frame counts once).
  - `type sharedFrame struct{ b []byte; refs atomic.Int32 }` - encoded once per message, released from the topic budget when its last queue sends or drops it.
  - `func enqueue(topic [2]byte, key [4]byte, conn net.Conn, f *sharedFrame) bool` (false: dropped for that peer; counted; logged at most once a minute per peer: `send queue to <PeerLabel> full - dropped <n> frame(s) in the last minute`).
  - `func stopSender(conn net.Conn)` - idempotent; frees the queue (releases its frames). Senders are keyed by the `net.Conn` object, never by map key (connections are rekeyed without closing).
  - `func QueueCongested(topic [2]byte, key [4]byte) bool` - the connection under key holds more than half of its frame or byte bound.
  - `services/transactionServices`: `func SendChannelCongested(addr [4]byte) bool` = `tcpip.QueueCongested(tcpip.TransactionTopic, addr)` (sync-topic `bt` answers use `tcpip.QueueCongested(topic, addr)` with the answer's topic).
  - `func SenderCountForTest() int`.

Sender: one goroutine per connection, started at first enqueue; writes frames FIFO with `writeFrame`; a failed write -> under `PeersMutex` `CloseAndRemoveConnection(conn)`, the deleted ids go to `ChanPeer` as `LoopSend` does today, and the sender exits. `CloseAndRemoveConnection`, `closeAndRemovePeerTopic` (each closed conn), `BanIP`, `publishAcceptedConn` replacing a distinct old conn, the outbound re-dial replacing its conn, `StartNewListener`'s shutdown loop and `Quit` all call `stopSender`. Per-peer FIFO only; no cross-peer order.

- [ ] **Step 1: Write the failing tests** (pairs of `net.Pipe` / loopback TCP conns registered in `tcpConnections` and `validPeersConnected`)
- `TestStalledPeerDoesNotDelayOthers`: one peer never reads; 3 broadcasts reach the 2 others within 1 s each; the stalled queue holds at most 64 frames and at most one frame cap of bytes; its connection is closed after the write deadline (use a small frame so the deadline is ~4 s).
- `TestTopicBudgetWith70StalledConnections`: 70 stalled conns on `SyncTopic`, broadcast frames of 1 MiB until drops: queued distinct bytes never exceed `8 * MaxMsgSizeSync` (128 MiB); a broadcast frame is encoded once (`sharedFrame` refs == targets).
- `TestSenderStopsOnEveryReplacementPath` (Review Focus 4): baseline `runtime.NumGoroutine()`; for each of: write failure, `CloseAndRemoveConnection`, `closeAndRemovePeerTopic`, `BanIP`, `publishAcceptedConn` replacing an old accepted conn, the outbound rekey path, listener shutdown - `SenderCountForTest()` drops to its prior value and the goroutine count returns to baseline within 2 s.
- `TestSendChannelCongestedReadsRequesterQueue` (transactionServices): requester A's queue above half -> `st` from A is skipped (`noteDroppedSend` counted), `st` from B answered.
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./tcpip ./services/transactionServices -run 'StalledPeer|TopicBudget|SenderStops|SendChannelCongested' -count=1 -race` - FAIL.
- [ ] **Step 3: Implement** as specified.
- [ ] **Step 4: Run** PASS (also `-race`); build, vet, `go test ./tcpip ./services/... -count=1`.
- [ ] **Step 5: Full suite and commit** - `AUD5-3A-8 per-connection send queue and sender with per-topic byte budget; congestion read from the requester's queue`.

---

### Task 9: handle eviction, self-nonce, partial frames, ban escalation (X-1, NETWORK-04/05/06)  [M]

**Files:**
- Modify: `tcpip/peerHandle.go:76-105` `HandleForPeer`, `:122` `freeHandleLocked`, `:154` `evictHandleLocked`, `:278-355` `frameAssembler`, `:368` `acceptedReceiveLoop`
- Modify: `tcpip/recieverTcpService.go:323` `completeInboundHandshake` (self-nonce check after `storeVerifiedNodeID`)
- Modify: `tcpip/helper.go:12` (ban state), `:47` `IsIPBanned`, `:66` `BanIP` (topic list :98 gains `SelfNonceTopic`)
- Modify: `common/const.go:126` (next to `BannedTimeSeconds`)
- Test: `tcpip/aud5_3a9_eviction_test.go`, `tcpip/aud5_3a9_selfnonce_test.go`, `tcpip/aud5_3a9_partial_frame_test.go`, `tcpip/aud5_3a9_ban_escalation_test.go`

**Interfaces:**
- Consumes: Task 8's `stopSender`; `IsOperatorChosenSource(topic, ip)` (peerscope.go:103); `selfNodeID()` (peerHandle.go:199).
- Produces:
  - X-1: `evictHandleLocked(h [4]byte)` also records h in `closingHandles map[[4]byte]struct{}` (bounded by `handleSpace`); `freeHandleLocked` never returns a closing handle; `HandleForPeer` collects the evicted handles, releases `handleMutex`, then under `PeersMutex` closes every `tcpConnections`/`acceptedConnections`/`outboundConns` entry keyed by them (`CloseAndRemoveConnection`, which stops senders), then under `handleMutex` deletes them from `closingHandles`. Precondition documented on `connKeyFor`/`HandleForPeer`: the caller does not hold `PeersMutex` (true for all three callers: listenerTcpService.go:336,563, recieverTcpService.go:383). Per-IP (:87) and global (:92-99) eviction alike.
  - NETWORK-04: on `SelfNonceTopic` an inbound handshake whose `peerID` is not `selfNodeID()` closes the connection, returns `fmt.Errorf("self-nonce connection from another node %x refused", ...)`, no ban; nothing published. No bind change.
  - NETWORK-05: `func (fa *frameAssembler) overdue(now time.Time) bool` - a frame has started (buffered bytes or `skip > 0`) and `now` is past its start plus `frameDeadline(size)` = `4*time.Second + time.Duration(size/(64*1024))*time.Second` (size from the header; 4 s while the header is incomplete). `acceptedReceiveLoop` checks it after every `Receive` (also a nil/timeout return) and on true closes the connection (`CloseAndRemoveConnection` under `PeersMutex`), logs once, no trust reduction. No idle close: a connection that never starts a frame stays open.
  - NETWORK-06: `common.MaxBannedTimeSeconds int64 = 3600`; `tcpip.maxBanHistory = 4096`; `banRecord{level int; last int64}`. On a NEW ban at now (an IP whose ban is still running is not re-escalated - `BanIP` then only severs connections): `level = max(0, level - (now-last)/3600)`; duration = `min(BannedTimeSeconds << level, MaxBannedTimeSeconds)`; then `level++` (capped at 6), `last = now`. History over 4096 IPs evicts the smallest `last`. An operator-chosen source (`IsOperatorChosenSource` for any of Nonce/Transaction/Sync topics, evaluated before `bannedIPMutex` is taken) keeps the flat `BannedTimeSeconds` and gets no record; `WHITELIST_IP` stays exempt.

- [ ] **Step 1: Write the failing tests**
- `TestEvictionClosesConnections` (X-1): one IP with 32 handles, 4 of them holding live conns; a 33rd nodeID evicts the oldest live one -> its conn is closed and gone from all three maps, `inboundPerSourceCapReached` counts correctly, `BanIP(ip)` severs every remaining conn.
- `TestEvictedHandleNotReusedBeforeClose`: while a handle is in `closingHandles`, `freeHandleLocked` returns another.
- `TestEvictionStopsSenders` (Review Focus 4): the evicted conn's sender exits (`SenderCountForTest`, goroutine count back to baseline).
- `TestGlobalEvictionClosesConnections`: with `handleSpace` lowered in the test, the global path closes the evicted handle's conn.
- `TestSelfNonceRefusesOtherNode` / `TestSelfNonceAcceptsSelf`; `TestBanIPClosesSelfNonceConnections`.
- `TestPartialFrameDeadline`: a frame header declaring 1 MiB then silence -> closed after 4 s + 16 s (fake clock via injected `now`); `TestSilentAcceptedLinkStaysOpen`: no bytes for 10 minutes -> still open.
- `TestBanEscalatesAndDecays`: successive bans after expiry: 60, 120, 240, 480, 960, 1920, 3600, 3600; a ban-free hour after the 3rd ban -> next ban 240 (not 480); a repeated `BanIP` during a running ban leaves its expiry unchanged; `TestBanHistoryBound`: 4097 IPs -> 4096 records, the oldest gone; `TestOperatorChosenSourceFlatBan`: a CLI peer IP banned 5 times gets 60 s each.
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./tcpip -run 'Eviction|EvictedHandle|SelfNonce|BanIPClosesSelfNonce|PartialFrame|SilentAccepted|Ban' -count=1 -race` - FAIL.
- [ ] **Step 3: Implement** as specified.
- [ ] **Step 4: Run** PASS; build, vet, `go test ./tcpip ./services/... -count=1`.
- [ ] **Step 5: Full suite and commit** - `AUD5-3A-9 evicted handles close their connections; self-nonce by node id; partial-frame deadline; escalating bans`.

---

### Task 10: `sh` decode order, gossip verification budget, request hash cap (X-2, LEDGER-08, NETWORK-02 residual)  [S-M]

**Files:**
- Modify: `services/syncService/onmessage.go:713-766` (`sh` handler)
- Modify: `services/transactionServices/onmessage.go:126-160` (`tx` frame loop), `:584` `admitToPool`, `:428-447` (`st`), `:448-470` (`bt`)
- Create: `services/transactionServices/verifyBudget.go`
- Modify: `common/const.go` (constants)
- Test: `services/syncService/aud5_3a10_sh_order_test.go`, `services/transactionServices/aud5_3a10_budget_test.go`

**Interfaces:**
- Consumes: `takeHeaderRequestWithEvidence` (serviceSync.go:370), `tcpip.RealIPForHandle`, `penalizeSource`.
- Produces:
  - X-2: the `sh` handler reads the `IH` items and counts the `HV` items without decoding them; when both counts are equal and non-zero it runs the request check (`takeHeaderRequestWithEvidence`) and only then decodes `HV`. An unsolicited batch is dropped without a charge (as today: honest answers arrive after the request's TTL); the empty/mismatched-count penalty (:768-770) is unchanged.
  - LEDGER-08: `common.GossipVerifyBudget = 2 * MaxTransactionsPerBlock` (10,000), `common.GossipVerifyWindow = 10 * time.Second`, `transactionServices.maxVerifyBudgetSources = 4096` (expired windows pruned first, then the oldest window evicted). `func takeVerifySlot(src [4]byte, now time.Time) bool` keyed by the transport source (`tcpip.RealIPForHandle`). `admitToPool(t, spend func() bool)` calls `spend` immediately before `t.Verify` - after the height window, the reveal/full-pool guards and de-duplication (a known hash costs nothing); `spend == nil` means unlimited (RPC `TRAN` via `AdmitLocalTransactions`). A false spend returns new `refusedVerifyBudget`; the `tx` loop then stops and drops the rest of the frame unverified, no penalty, one summary log line a minute. Solicited bodies (`admitSolicited`, bx) are outside it.
  - NETWORK-02 residual: `common.MaxHashesPerBodyRequest = MaxTransactionsPerBlock`; an `st` or `bt` request naming more hashes (counted over all its topics) is answered for the first `MaxHashesPerBodyRequest` and charges its peer once (`penalizeSource(addr)`).

- [ ] **Step 1: Write the failing tests**
- `TestUnsolicitedShNotDecoded`: an unsolicited `sh` whose `HV` items are undecodable garbage -> no decode error logged/charged, handler returns before decoding (a decode counter var), no charge.
- `TestLateShAnswerNotCharged` (Review Focus 5): an answer arriving after the request's TTL -> dropped, `tcpip.ReduceAndCheckIfBanIP` counter 0.
- `TestSolicitedShStillApplies`: solicited batch processed as before.
- `TestGossipVerifyBudget`: one source sends 10,000 distinct valid transactions in 10 s -> all verified; the 10,001st and the rest of its frame are not verified (Verify counter via a var) and nobody is charged; a second source is unaffected; after the window the source verifies again; re-sent known hashes do not consume the budget.
- `TestVerifyBudgetSourcesBound`: 4097 sources -> 4096 windows.
- `TestRPCTranNotBudgeted`: `AdmitLocalTransactions` of 10,001 transactions verifies all.
- `TestOversizedBodyRequestCappedAndCharged`: `st` naming 5,001 hashes -> answer covers the first 5,000 only (load counter), penalty 1.
- `TestFullBlockStAndBtChunkNotCharged` (Review Focus 5): `st` of 5,000 hashes and `bt` of 500 -> penalty 0.
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./services/syncService ./services/transactionServices -run 'Sh|GossipVerifyBudget|VerifyBudgetSources|RPCTranNotBudgeted|BodyRequest|FullBlockSt' -count=1` - FAIL.
- [ ] **Step 3: Implement** as specified.
- [ ] **Step 4: Run** PASS; build, vet, package tests.
- [ ] **Step 5: Full suite and commit** - `AUD5-3A-10 sh checks the request before decoding; per-source gossip verification budget; body requests capped at one block`.

---

### Task 11: documentation and the verification table  [S]

**Files:**
- Modify: `CLAUDE.md`, `README.md` (operator section near line 179), `docs/superpowers/specs/2026-12-05-audit-1205-verification.md`

- [ ] **Step 1: CLAUDE.md** - state each new rule where its subject is described, with the names of Tasks 1-10: registry reads three-way and the local-fault transport (`pubkeys.ErrRegistryRead`, `RaiseRegistryFault`, `GuardLocalFault`, the entry-point table outcomes) beside the stage 2D local-fault paragraph; `StateResetFatal` text and operator step (restart; if it repeats `go run ./cmd/checkEVMState`) beside the EVMStateFatal operator steps; the production hold (`ProductionHeld`, 20 s renewed by progress, 2-minute cap, cleared with the kept suffix) beside the fork rewind paragraph; `CheckLotteryEvidence` (linked headers, `CheckLottery` unchanged) beside `linkedHeader`; `LiveProducerRefusal` beside the live path; provisional bodies beside the bx paragraph (replacing "stored all the same"); per-connection send queues (64 frames, one frame cap per connection, 8 frame caps per topic) and `SendChannelCongested(addr)`; X-1/NETWORK-04/05/06 (eviction closes, self-nonce by node id, partial-frame deadline, bans 60 s doubling to 1 h, halving per ban-free hour, 4096 IPs, operator-chosen sources flat); `sh` request check before decode; `GossipVerifyBudget`; `MaxHashesPerBodyRequest`. Remove statements these contradict.
- [ ] **Step 2: README.md** - operator-visible behaviour: the new FATAL after a failed block and what to do; bans that grow with repetition.
- [ ] **Step 3: Verification table** - for X-3, X-4, DEVNET-02, DELTA-03, COORD-02, CRYPTOIMPL-03, NETWORK-03, X-1, NETWORK-04, NETWORK-05, NETWORK-06, X-2, LEDGER-08, NETWORK-02 (residual) and LEDGER-02 (now meaningful again: the bx `Verify` decides provisional): set the status column to `FIXED (<short hash> "AUD5-3A-<n> ...")` with the guard test names; X-1..X-4 have no rows today - add them in a "Stage 3A additions" table with the reverification doc's evidence. Hashes from `git log --oneline feature/audit-1205-stage3`.
- [ ] **Step 4:** `go build ./...`; `go test ./... -count=1` once more (docs-only, but `genesis.TestChainTagVectorsDocumentMatchesCode`-style doc tests exist).
- [ ] **Step 5: Commit** - `AUD5-3A-11 CLAUDE.md, README and the verification table for stage 3A`.

After Task 11: final whole-branch review; a 3-node Docker run is recommended before the testnet is upgraded (design, Tasks).

---

## Open points for the controller

1. **Task 1 cannot leave callers untouched.** Changing the bool readers' signatures (design section 1) breaks ~60 call sites; the 1a/1b/1c split is kept by an interim compile-only rule in Task 1 (any error -> the refusing branch, marked `AUD5-3A: read error handled in task 2|3`, removed by Tasks 2-3 with a source-scan test). Between Tasks 1 and 3 a disk fault is fail-closed (today's `LoadAddresses` behaviour), no longer fail-open.
2. **Nonce receipt "replay slot not taken"** needs `ProofCounts` evaluated before `admitNonce`, which claims the slot first (services/nonceService/replay.go:198-206). Plan evaluates it eagerly under the guard: one `ProofCounts` per received nonce.
3. **Section 2 boundary.** Design: "a failure at the header-signature or state-root step has not [mutated]". `checkBlockProducer` and `CheckBlockTransfers` (blocks/processBlock.go:1215-1224) may not mutate either, but the plan counts everything after `VerifyStateRoot` as state-changing (conservative; a reset refused there is fatal).
4. **Section 3 also silences attestations**: "the node sends no own nonce" - plan gates `mayEmitNonce` (services/nonceService/serviceNonce.go:289), which also stops attestations during the hold.
5. **Section 5 scope**: the design names IsTop128/ProducerStakeMatured/OperatorAt + signature, not the whole `VerifyStakeDependent` that `checkBlockProducer` (processBlock.go:139) runs; plan adds the narrow `LiveProducerRefusal` only.
6. **Section 6 bound and "another peer"**: the provisional bound is `MaxBatchBodies() + maxFallbackClocks() x MaxTransactionsPerBlock` (~1.5 M hashes); behaviour when full is not in the design - plan: body not stored, expectation re-armed. The bx supplier of a hash is not recorded (`takeExpectedFrom`, expectedbodies.go:163), so "another connected peer" means another than the batch's peer.
7. **Section 6 charge**: plan charges an intrinsically bad bx body once per frame (design: "charged only when `intrinsicVerifyFailure` says..."); today bx charges nothing for a bad signature.
8. **X-1 handle reuse race**: closing after `handleMutex` is released lets a concurrent `HandleForPeer` reuse the evicted handle and have its fresh connection closed; plan reserves evicted handles (`closingHandles`) until closed.
9. **NETWORK-06**: `ReduceAndCheckIfBanIP` bans an untrusted IP on every charge (tcpip/helper.go:115-121); plan makes a `BanIP` during a running ban non-escalating, else one burst would jump straight to 1 h.
10. **Section 7 LoopSend semantics**: the global send channels (`services.SendChanTx` etc.) still exist and now drain at once; `noteDroppedSend` counts per-peer drops instead. `SendChannelCongested` gains an `addr` argument (all callers in transactionServices).
11. **Verification table** has no X-1..X-4 rows (docs/superpowers/specs/2026-12-05-audit-1205-verification.md); Task 11 adds them.
