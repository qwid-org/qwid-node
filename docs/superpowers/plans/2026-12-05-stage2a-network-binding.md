# Stage 2A: Network Binding (ChainTag) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Nothing signed or derived for one QWID network (one exact genesis config) is usable on another.

**Architecture:** A 32-byte ChainTag derived from `GenesisConfigDigest` is set once per process. Every chain signature signs `H(LB(kind) ‖ ChainTag ‖ hash)` through one helper; `tx.Hash`, header hashes and DB keys are unchanged. Wallet-side processes fetch the tag from their node over a new RPC command. Recovery secrets and RANDAO seeds take the tag as input. Two consensus rules bind embedded validator nonces to the block's ancestry and to their signed bytes.

**Tech Stack:** Go 1.26 (`unset GOROOT; /usr/local/go/bin/go`), BLAKE2b via `common.CalcHashToByte`, liboqs signatures via `wallet`, RocksDB.

**Spec:** `docs/superpowers/specs/2026-12-05-stage2a-network-binding-design.md` (binding). Background: `docs/superpowers/specs/2026-12-05-audit-1205-verification.md`, lane "keys".

## Global Constraints

- Ships with a new genesis: rules apply from height 0, no activation height, no migration of old signatures.
- `tx.Hash`, the header hash, merkle roots and every DB key stay byte-identical for the same transaction or block.
- `ChainID` stays int16 and stays 23; its literals are not touched.
- No rule keyed on `Height == 0`. The genesis exemption is by call site and covers genesis TRANSACTIONS only; the genesis header signs the tagged message.
- Reading the tag unset is an error. No default tag, no zero tag, no fallback to a constant anywhere.
- Kinds, verbatim: `QWID-chain-v1` (tag derivation), `QWID-tx-v1`, `QWID-nonce-v1`, `QWID-header-v1`, `QWID-rpc-v1`. The nonce second signature keeps its domain `QWID-NONCE-SIG2-v1`.
- `ChainTag = H( LB("QWID-chain-v1") ‖ GenesisConfigDigest )`; `SigningMessage(kind, hash) = H( LB(kind) ‖ ChainTag ‖ hash )`; `H` = `common.CalcHashToByte`, `LB` = `common.BytesToLenAndBytes`.
- Check/apply/producer parity: whatever a block check refuses, the producer's filter leaves out first.
- Tests set the tag through one test helper (`common.SetChainTagForTest`), never by weakening the unset-is-an-error rule.
- Commit messages start with the task id (`AUD5-2A-n`), end with the Co-Authored-By line of the session that writes them. Local commits only, never push.
- Never touch files under `~/.qwid`; tests run with the repo's temporary-HOME isolation where a package has it.

## Review Focus

1. A signature made with the tag of network A verifies on network B through some path that still checks the bare hash (the intrinsic-failure check, the RPC server, a cmd tool, the fork gate's header check). Every verify path must fail across tags.
2. A wallet-side process signs or derives before it fetched the tag (start-up order, reconnect, node restarted on another network): it must refuse, not sign for a stale or empty tag.
3. A phrase wallet opens its account without a recovery commitment because the derivation failed for a reason other than "no phrase".
4. The proof-ancestry rule refuses an honest block on some path (sync batch precheck, heights 1..6, kept-suffix re-application, a node that sent an empty parent hash) or charges a peer for a proof it could not check.
5. A node whose genesis.json was edited after the chain started signs under the file's tag instead of refusing to start.

---

### Task 1: ChainTag in the node and over RPC

**Files:**
- Create: `common/chainTag.go`, `common/chainTag_test.go`, `genesis/chainTag.go`, `genesis/chainTag_test.go`
- Modify: `genesis/genesis.go` (`setInitParams`, genesis validation), `common/const.go` (`ConnectionsWithoutVerification`), `rpc/server/server.go` (command `CHTG`), `rpc/client/` (fetch helper), `cmd/mining/main.go` only if the start-up comparison needs a call there
- Test: the two new test files, `rpc/server/` test for `CHTG`

**Interfaces:**
- Produces: `common.SetChainTag(tag [32]byte)`, `common.ChainTag() ([32]byte, error)` (error while unset), `common.SetChainTagForTest(t testing.TB, tag [32]byte)` (restores the previous state at test end), `common.SigningMessage(kind string, hash []byte) ([]byte, error)`, constants `common.KindTx = "QWID-tx-v1"`, `KindNonce = "QWID-nonce-v1"`, `KindHeader = "QWID-header-v1"`, `KindRPC = "QWID-rpc-v1"`; `genesis.ChainTagOf(g Genesis) ([32]byte, error)`, `genesis.ChainTagFromFile(path string) ([32]byte, error)` (no wallet, no database); RPC command `CHTG` (no wallet) replying the 32 bytes; `clientrpc.FetchChainTag() ([32]byte, error)` which also calls `common.SetChainTag`; `common.MaxOraclesHeightDistance = 64`.

- [ ] **Step 1:** Failing tests: `TestChainTagUnsetIsError`; `TestSigningMessageDiffersByKindAndTag` (same hash: different kinds differ, different tags differ, equal inputs are equal); `TestChainTagOfPinnedConfig` (a fixed small `Genesis` literal in the test: its digest and tag equal constants written in the test, so a struct field added without `omitempty` fails it); `TestChainTagFromFileMatchesChainTagOf`; `TestChainTagIgnoresHeaderSignatureAndWhitespace`; `TestCHTGRepliesTag` and `TestCHTGNeedsNoWallet`; `TestGenesisRefusesOraclesHeightDistanceAboveBound`.
- [ ] **Step 2:** Run; expect FAIL (undefined).
- [ ] **Step 3:** Implement the interfaces. `setInitParams` sets the tag from the loaded config. `ChainTagFromFile` must not call `genesis.Load` (it loads a wallet): decode the file itself into `Genesis`.
- [ ] **Step 4:** Start-up comparison: when block 0 is stored, its `StateRoot` is the digest the chain was started with. If the digest of genesis.json differs, the node logs both and exits; the tag is derived from the stored digest. Tests `TestStartRefusesGenesisFileDifferingFromStoredChain` and `TestStartAcceptsMatchingGenesisFile` on the function that does the comparison (extract it so it is testable without `Fatal`).
- [ ] **Step 5:** Genesis validation refuses `oracles_height_distance` < 1 or > `MaxOraclesHeightDistance`.
- [ ] **Step 6:** Run `go test ./common ./genesis ./rpc/...`; expect PASS. `go build ./...`.
- [ ] **Step 7:** Commit `AUD5-2A-1 ChainTag: derivation, node start-up check, CHTG`.

### Task 2: Every chain signature signs the tagged message

**Files:**
- Modify: `transactionsDefinition/transaction.go` (`Sign`, `verify`, `VerifyGenesis`), `transactionsDefinition/nonceSecondSignature.go`, `transactionsDefinition/recovery.go` (reveal and address-opening checks as far as they take the message), `common/recovery.go` (`AddressOpenMessage`), `blocks/baseBlock.go` (`BaseHeader.Sign`/`Verify`), `blocks/oracleProofs.go` (second-signature check), `services/transactionServices/intrinsic.go`, `services/nonceService/serviceNonce.go`, `genesis/genesis.go` (genesis preparation signing), `wallet/rpcSign.go`, `rpc/server/server.go` (signed-request check), every caller of `tx.Sign` under `cmd/` and `services/`
- Test: `transactionsDefinition/chainTag_sign_test.go`, `blocks/chainTag_header_test.go`, `services/transactionServices/` test, `genesis/` test, `sigguard_test.go` at the repo root package or in `common/` (source scan)

**Interfaces:**
- Consumes: Task 1's `common.SigningMessage`, kinds, `SetChainTagForTest`.
- Produces: `(*Transaction).SignTx(w *wallet.Wallet, primary bool) error`, `(*Transaction).SignNonce(w *wallet.Wallet, primary bool) error`, `(*Transaction).SignGenesisLegacy(w *wallet.Wallet, primary bool) error` (bare hash; genesis preparation only). `Transaction.Sign` is removed, so every caller is forced to choose. `AddressOpenMessage` keeps its signature and takes the tag in place of the chain id. `wallet.SignRPCRequest` keeps its signature.

- [ ] **Step 1:** Failing tests, each built with two tags A and B via `SetChainTagForTest`:
  - `TestTxSignedUnderTagADoesNotVerifyUnderTagB`, `TestNonceSignedUnderTagADoesNotVerifyUnderTagB`, `TestHeaderSignedUnderTagADoesNotVerifyUnderTagB`, `TestSecondSignatureBoundToTag`, `TestAddressOpenMessageBoundToTag`, `TestRPCRequestBoundToTag`;
  - `TestTxSignatureDoesNotVerifyAsNonce` and the reverse (kinds are not interchangeable);
  - `TestTxHashUnchangedByTag` (same transaction, tags A and B: equal `Hash` and equal `GetBytes` apart from the signature);
  - `TestGenesisTransactionVerifiesLegacyOnlyThroughVerifyGenesis` (a legacy-signed transaction passes `VerifyGenesis` and fails `Verify`/`VerifyNonce`; a tagged one fails `VerifyGenesis`);
  - `TestGenesisHeaderSignsTaggedMessage`;
  - `TestIntrinsicFailureUsesTaggedMessage` (an honest tagged transaction is not an intrinsic failure; a bare-hash signature is);
  - `TestNoBareHashSignOrVerify`: a source scan (go/parser over non-test `.go` files outside `.claude/`) that fails when `wallet.Verify(` or `.Sign(` receives a transaction or header hash directly anywhere except an allowlist of exactly: `Transaction.SignGenesisLegacy`, the legacy branch of `VerifyGenesis`. Implement the scan so that the allowlist is explicit in the test.
- [ ] **Step 2:** Run; expect FAIL.
- [ ] **Step 3:** Implement. The role comes from the caller (`txKind` on verify, the method on sign); never from fields. `intrinsicVerifyFailure` goes through the same helper with the tx kind. The second signature's message becomes `H( LB(domain) ‖ ChainTag ‖ hash )`. `SignRPCRequest` signs `SigningMessage(KindRPC, H(request ‖ guard))` and the server verifies the same.
- [ ] **Step 4:** Update every caller of the removed `Sign` (wallet tools, website, webui, Qt, saleBot, nonce service, tests). Nonce service → `SignNonce`; genesis preparation → `SignGenesisLegacy` for transactions and the tagged header message for the header signature it prints.
- [ ] **Step 5:** Existing tests that sign or verify get the tag from `SetChainTagForTest` (a package `TestMain` where a package has many). The shipped genesis configs carry header signatures made for the old bytes: no test may depend on a shipped config's header signature verifying; list in the report every genesis config file whose `signature` the owner must regenerate at release, and what command prints it.
- [ ] **Step 6:** Run `go test ./...`; expect PASS. `go build ./...`, `go vet ./...`.
- [ ] **Step 7:** Commit `AUD5-2A-2 transactions, nonces, headers and RPC requests sign H(kind, ChainTag, hash)`.

### Task 3: Wallet-side processes fetch the tag; saleBot pins it

**Files:**
- Modify: `cmd/gui/` (start-up), `cmd/webui/main.go` and handlers' node-connect path, `cmd/website/main.go`, `cmd/sendingTransaction/main.go`, `cmd/recoverKey/` (with the genesis.json fallback), `cmd/saleBot/` (`qwid/qwid.go`, `store/store.go`, `config.go`/`main.go`), `rpc/client/` (refresh after a redial)
- Test: `rpc/client/` test, `cmd/saleBot/store/` and `cmd/saleBot/` tests, `cmd/recoverKey/` test, one handler test each in `cmd/webui/handlers` and `cmd/website/handlers`

**Interfaces:**
- Consumes: `clientrpc.FetchChainTag`, `genesis.ChainTagFromFile`.
- Produces: store field `ChainTag` (hex) in the saleBot store; `store.PinChainTag(tag [32]byte) error`.

- [ ] **Step 1:** Failing tests: `TestSigningRefusedBeforeTagFetched` (webui and website handler: a send before the tag is known answers an error naming the node, signs nothing); `TestTagRefreshedAfterRedial` (the client refetches after a reconnect; a changed tag is logged with a `WARNING:` and replaces the old one only at start, a change mid-run makes signing refuse until restart); `TestRecoverKeyTagFromGenesisFileWhenNoNode`; `TestSaleBotPinsTagOnFirstRun`, `TestSaleBotRefusesOtherTag`, `TestSaleBotRefusesUntaggedStoreWithRecords`, `TestSaleBotAdoptsUntaggedEmptyStore`.
- [ ] **Step 2:** Run; expect FAIL.
- [ ] **Step 3:** Implement. Each process fetches at start, before it can sign; a process that cannot reach its node keeps running and refuses to sign until it can. No process other than recoverKey reads genesis.json for the tag. generateNewWallet, explorer, registerPubKey, scanChain, checkSupply, resetWallet are not touched.
- [ ] **Step 4:** Run `go test ./cmd/... ./rpc/...`; expect PASS. `go build ./...`.
- [ ] **Step 5:** Commit `AUD5-2A-3 wallets and services take the ChainTag from their node; saleBot pins it`.

### Task 4: Recovery secrets and RANDAO seeds are per network

**Files:**
- Modify: `wallet/recovery.go` (`RecoverySecret`, `OpeningCommitments`), `wallet/randao.go` (`RandaoSeed`), callers that ignore errors of either (`cmd/website/handlers/account_open.go`, `cmd/webui/handlers/handlers.go`, `cmd/gui/qtwidgets/send.go`, `services/blockCreation.go`)
- Test: `wallet/chainTag_derive_test.go`, handler tests

**Interfaces:**
- Consumes: `common.ChainTag`.
- Produces: `RecoverySecret` = `H( LB(domain) ‖ ChainTag ‖ LB(seed) ‖ main ‖ n )`; `RandaoSeed` = `H( LB(domain) ‖ ChainTag ‖ LB(secret) ‖ height )`; exported sentinel `wallet.ErrNoRecoveryPhrase`.

- [ ] **Step 1:** Failing tests: `TestRecoverySecretDiffersPerTag`, `TestRandaoSeedDiffersPerTag`, `TestRecoverySecretRefusedWithoutTag`, `TestRandaoSeedRefusedWithoutTag`, `TestOpeningCommitmentsOmitsRecoveryOnlyWithoutPhrase` (phrase-less wallet: no recovery commitment, no error; phrase wallet with the tag unset: error, no commitments returned), and one handler test per wallet front end that an opening is not sent when the derivation fails.
- [ ] **Step 2:** Run; expect FAIL.
- [ ] **Step 3:** Implement. `OpeningCommitments` returns an error for every derivation failure except `ErrNoRecoveryPhrase`; its callers stop on it. A block producer whose seed cannot be derived produces no block and logs why (it does not commit to a zero seed).
- [ ] **Step 4:** Run `go test ./wallet ./services/... ./cmd/...`; expect PASS.
- [ ] **Step 5:** Commit `AUD5-2A-4 recovery secrets and RANDAO seeds take the ChainTag`.

### Task 5: Embedded nonces name the block's ancestry (consensus)

**Files:**
- Modify: `blocks/oracleProofs.go` (`AuthenticateOracleProofs`, `AuthorizedOracleProofs`), `blocks/processBlock.go` (`VerifyStakeDependent`), `services/syncService/fork_verify.go` only if the fork gate needs the ancestor passed in, `services/nonceService/serviceNonce.go` (no nonce without a tip hash)
- Test: `blocks/chainTag_proof_ancestry_test.go`, `services/nonceService/` test

**Interfaces:**
- Produces: `blocks.ProofAncestryRefusal(proof transactionsDefinition.Transaction, containing Block, ancestorHash func(height int64) ([]byte, bool)) error` used by the check and by the producer filter; the lookup returns `ok=false` when the ancestor is not available.

- [ ] **Step 1:** Failing tests: `TestProofNamingOtherBranchRefused` (parent hash differs from the stored ancestor at proof.Height-1: block refused in `VerifyStakeDependent`); `TestProofNamingAncestorAccepted` for proof heights equal to the block height and the oldest allowed; `TestProofHeightBelowOneRefused`; `TestPrecheckSkipsProofWhoseAncestorIsNotStoredYet` (`CheckBaseBlock` on block h+2 of a batch whose h+1 is not stored: not refused, and the apply pass then decides); `TestPrecheckRefusesFoundAndDifferentAncestor`; `TestProducerLeavesOutOffBranchProof` (`AuthorizedOracleProofs` drops it; the candidate passes its own check); `TestNoNonceSentWithoutTipHash`.
- [ ] **Step 2:** Run; expect FAIL.
- [ ] **Step 3:** Implement. Binding check where every ancestor is stored (`VerifyStakeDependent`: live, sync apply, kept-suffix re-application; the fork gate against our own blocks). The precheck skips only "not found". A skipped proof charges nobody. Attestations are already parent-bound (`freshNonceAccountOf`): add no second rule for them, and say so in a comment at the new check.
- [ ] **Step 4:** Run `go test ./blocks ./services/...`; expect PASS.
- [ ] **Step 5:** Commit `AUD5-2A-5 an embedded nonce must name the containing block's ancestor (GENESIS-03)`.

### Task 6: Nonce shape and per-proof size (consensus)

**Files:**
- Modify: `transactionsDefinition/transaction.go` (`nonceShapeError`), `blocks/oracleProofs.go` (`FitOracleProofs`, `oracleProofBudgetError`)
- Test: `transactionsDefinition/nonce_shape_test.go` (extend), `blocks/oracle_proof_budget_test.go` (extend)

**Interfaces:**
- Consumes: existing `common.MaxOracleProofSize`.

- [ ] **Step 1:** Failing tests: `TestNonceWithOutputLogsRefused`, `TestNonceWithContractAddressRefused`, `TestOversizedProofRefusedByBudgetCheck` (one proof above `MaxOracleProofSize`, total within the budget), `TestFitOracleProofsDropsOversizedProof`, `TestProducerCandidateWithPaddedProofPassesOwnCheck` (a stored proof with padding is left out, the block is valid).
- [ ] **Step 2:** Run; expect FAIL.
- [ ] **Step 3:** Implement.
- [ ] **Step 4:** Run `go test ./transactionsDefinition ./blocks ./services/...`; expect PASS.
- [ ] **Step 5:** Commit `AUD5-2A-6 nonces carry nothing outside their signature; per-proof size enforced (GENESIS-04)`.

### Task 7: Vectors and documentation

**Files:**
- Create: `docs/chain-tag-vectors.md`, `genesis/chainTag_vectors_test.go`
- Modify: `CLAUDE.md` (genesis handshake section: ChainTag, what is signed, the genesis exemption, `CHTG`, the start-up refusal, per-network recovery secrets, the proof-ancestry rule), `README.md` where it describes signing or genesis preparation, `docs/sale-runbook.md` (the pinned tag)

- [ ] **Step 1:** `TestChainTagVectorsDocumentMatchesCode`: parses the hex values out of `docs/chain-tag-vectors.md` and recomputes them (digest and tag of the pinned config, the signing message of one transaction hash, one nonce hash and one header hash, the second-signature message). Fails first because the document does not exist.
- [ ] **Step 2:** Write the document: the canonical JSON of the pinned config in full, then the values. Write the documentation changes.
- [ ] **Step 3:** Run `go test ./genesis`; expect PASS. Full `go test ./...` and `go build ./...`.
- [ ] **Step 4:** Commit `AUD5-2A-7 ChainTag vectors and documentation`.
