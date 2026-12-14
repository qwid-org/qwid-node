# Crypto-agility, part A (consensus) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Scheme names up to 32 bytes with two SPHINCS+ schemes on the roster, and every key identified by its scheme's name instead of its length - from height 0 of a new genesis.

**Architecture:** One new key-id function and one named-key encoding in `common` replace the length-based helpers; every consumer (transactions, registry, votes, handshake, wallets, tools, phone core, sale prover) moves to them, and a source scan then forbids the old helpers. No transition code: the old rules are deleted, not gated.

**Tech Stack:** Go 1.26 (node, tools, `mobile/core`), liboqs 0.13.0, Flutter/Kotlin/Swift (phone app), Rust (`ethereum/sale/prover`).

**Spec:** `docs/superpowers/specs/2026-12-14-crypto-agility-design.md` (part A; part B, the address text, is a separate plan).

## Global Constraints

- Valid from height 0 of a new genesis: no activation height, no migration of chain data, no code path that still computes a key id or an address the old way.
- `oqs.sigNameLength` = 32; the scheme record is 45 bytes.
- Roster = today's 21 + `SPHINCS+-SHA2-128s-simple`, `SPHINCS+-SHAKE-128s-simple` (public key 32, signature 7,856).
- Key id: `H160( LB("QWID-key-v2") ‖ LB(scheme) ‖ key )`. Identity: `H160( LB("QWID-identity-v2") ‖ first ‖ second )`. `H160` = BLAKE2b-160, `LB` = 4-byte big-endian length prefix.
- An enclosed key travels as `LB(scheme name) ‖ key` inside the existing length-prefixed pubkey field, inside the transaction hash; its name costs 100 gas a byte like the key.
- A key's slot is the slot of the PARENT's configuration that carries its name; never the process configuration, never a length.
- A replacement's scheme name must differ from the replaced scheme, the other slot's scheme and every retired scheme (`PS`); genesis refuses equal default names.
- Unchanged: signature encoding (flag 0/1, exact length), two slots, thresholds, spacing, the primary's handshake bound, voidable keys, the spare rule, recovery payloads, `NonceSignatureBudgetRefusal`.
- `common.ProtocolVersion` = `"3G-1"`. Pinned vectors are regenerated only with their update flags.
- `mobile/core` imports no node package but `crypto/oqs`, `crypto/blake2b`.
- Go: `unset GOROOT; export PATH=/usr/local/go/bin:$PATH`. Commit after each task (`CA-<n> ...`), named paths only, never `git add -A`.
- Between tasks 2 and 8 packages outside the task's own may fail their tests (two derivations coexist while callers move). Each of those tasks ends with `go build ./...` and its own packages' tests green and notes the red packages in the ledger. From task 9 on, `go test ./...` is green at every task end.

## Review Focus

1. Two schemes of one key length in force (SHA2-128s primary, SHAKE-128s spare): a key registered under one name, presented under the other, must get another id and fail verification - never be taken for the registered key. Test in task 3 (Verify) and task 4 (registry).
2. A malformed named key: empty name, a name over 32 bytes, a name with a NUL or outside the roster, bytes after the key, a key of another length than the named scheme's. Each is refused in `Verify` before any registry read and is an intrinsic gossip failure. Task 3.
3. Batched sync across a replacement: block k replaces a scheme, block k+1 encloses a key named for the new scheme - valid as of its parent k, refused as of k-1. Task 4.
4. A retired name returning: A -> B in the primary, then A as the spare, and A -> B -> A in one slot, are refused; un-pause and a pause are not touched by the rule. Task 5.
5. A version 2 wallet file with an archived key of a scheme the chain no longer runs, and a move to version 3 interrupted between the copy and the write: the file still loads, no key is lost. Task 7.

---

### Task 1: oqs - 32-byte names, the two SPHINCS+ schemes

**Files:**
- Modify: `crypto/oqs/encryptSchemes.go`, `crypto/oqs/fixedLength.go`, `crypto/oqs/kat.go` (if it lists names), `crypto/oqs/testdata/kat.json` (by flag), `README.md` (scheme table)
- Test: `crypto/oqs/aud5_3e5_fixed_length_test.go`, the record tests beside `encryptSchemes.go`

**Interfaces:**
- Produces: `oqs.SchemeNameFieldBytes() == 32`, `oqs.EncryptionConfigBytes() == 45`; `oqs.ProtocolSchemes()` of 23 names; `oqs.FixedLengthSignatureSchemes` extended by every fixed-length liboqs 0.13.0 name of at most 32 bytes (the 12 SPHINCS+ `simple` variants and the 9 long-named CROSS variants: 54 in all); `oqs.ProtocolSchemeAllowed(name)` true for the 21 + the two 128s names only.

- [ ] **Step 1: Failing tests.** `TestSchemeRecordIs45Bytes` (a 32-byte name round-trips through `GenerateBytesFromParams` / `GenerateParamsEncryptionSchemesFromBytes`; a 33-byte name is refused); `fixedLengthSchemeCount = 54`; `TestProtocolRosterHasSphincs128s` (exactly 23 names; both 128s names in; `SPHINCS+-SHA2-128f-simple`, `SPHINCS+-SHA2-192s-simple`, `cross-rsdp-128-balanced` listed fixed-length but not allowed); `TestSphincs128sFitsBothSlots` (`blocks.PrimaryHandshakeBoundRefusal` nil for 32/7,856 - put this one in `blocks`); `CanonicalVote` true for a 45-byte record of a 128s scheme, false for a 33-byte one.
- [ ] **Step 2: Run** `go test ./crypto/oqs -count=1` - Expected: FAIL on the new tests.
- [ ] **Step 3: Implement.** `sigNameLength = 32`; extend the list (sorted); `ProtocolSchemeAllowed` = today's rule for names of at most 20 bytes, plus the two 128s names by an explicit set (comment: the nonce signature budget excludes the larger SPHINCS+ variants).
- [ ] **Step 4: Known answers.** `go test ./crypto/oqs -run TestGenerateKAT -update-oqs-kat -oqs-kat-unpinned "0.13.0-dev, src/sig identical to the 0.13.0 tag"` (the flag text the file's `source` already uses); 23 vectors.
- [ ] **Step 5: Run** `go test ./crypto/oqs -count=1` and `QWID_HEAVY_TESTS=1 go test ./crypto/oqs -run TestFixedLengthListMatchesLiboqs -count=1` - Expected: PASS. Update README's table; `TestFixedLengthListMatchesReadme` PASS.
- [ ] **Step 6: Commit** `CA-1`.

### Task 2: common - key id by name, named key, identity v2

**Files:**
- Create: `common/keyid.go`, `common/keyid_test.go`
- Modify: `common/identity.go` (domain `QWID-identity-v2`), `common/types.go` (`PubKey` gains `Scheme string`)
- Test: `common/identity_test.go`

**Interfaces:**
- Produces:
  - `common.KeyID(scheme string, key []byte) (Address, error)` - error for an empty or over-long name or an empty key.
  - `common.EncodeNamedKey(scheme string, key []byte) []byte` = `LB(scheme) ‖ key`; `common.DecodeNamedKey(b []byte) (scheme string, key []byte, err error)` - refuses a short buffer, a name of 0 or more than 32 bytes, a name with a byte outside printable ASCII, an empty key.
  - `common.SlotOfScheme(name, sigName, sigName2 string) (primary bool, ok bool)`.
  - `common.NamedKeyInSlots(scheme string, key []byte, sigName, sigName2 string) (PubKey, error)` - name must be one of the two, `len(key)` must be `oqs.PubKeyLength(name)`; returns `PubKey{ByteValue, Scheme, Primary, Address: KeyID}`.
  - `common.KeyIDDomain = "QWID-key-v2"`.
- The old `PubKeyToAddress`, `KeySlotOf`, `IsValidPubKeyLength`, `PubKeyInSlots` stay until task 8.

- [ ] **Step 1: Failing tests** in `keyid_test.go`: a pinned vector (scheme `Falcon-padded-512`, key = 897 bytes of 0x01: the id computed independently in the test with `blake2b.New160`); the same key under `Falcon-512` gives another id; `DecodeNamedKey(EncodeNamedKey(n,k))` round-trips; each malformed case of Review Focus 2 is refused; `SlotOfScheme` for primary, secondary, neither; `NamedKeyInSlots` refuses a 32-byte key named `Falcon-padded-512`; `IdentityAddress` pinned vector under the v2 domain.
- [ ] **Step 2: Run** `go test ./common -run 'KeyID|NamedKey|SlotOfScheme|Identity' -count=1` - Expected: FAIL (undefined).
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./common -count=1` - Expected: PASS (fix the pinned identity vectors of `identity_test.go` to v2).
- [ ] **Step 5:** `go build ./...`; **Commit** `CA-2`.

### Task 3: transactionsDefinition - the key travels with its name

**Files:**
- Modify: `transactionsDefinition/tx.go` (encode/decode of `TxData.Pubkey`), `transaction.go` (`Verify`, gas, `RegisteredKeyID`, `VoucherKeyAsOf`), `keyRegistration.go`, `recovery.go`, `openingPartner.go`
- Test: the package's key-registration, opening, reveal and gas tests; new `named_key_test.go`

**Interfaces:**
- Consumes: task 2's functions.
- Produces: every builder (`CommitmentRegistration`, `VouchedRegistration`, the reveal builders, a pure registration) takes the key as `common.PubKey` with `Scheme` set and encodes it named; `Transaction.Verify(...)` judges an enclosed key with `NamedKeyInSlots(parent names)`; `MinGasUsage` counts `len(EncodeNamedKey)` x 100; the address reveal's new key is named, its old key keeps its own scheme field; `RegisteredKeyID()` is `KeyID(scheme, key)`.

- [ ] **Step 1: Failing tests** (`named_key_test.go`): a signed opening round-trips bytes -> transaction -> bytes with the name inside the hash (changing the name changes `tx.Hash`); Review Focus 1 (two same-length schemes in force) and each case of Review Focus 2 refused by `Verify` with no registry read (use the package's registry-fault hook to prove none happened); gas of a named key; the proof of possession of a vouched registration verifies over the new key id.
- [ ] **Step 2: Run** `go test ./transactionsDefinition -run NamedKey -count=1` - Expected: FAIL.
- [ ] **Step 3: Implement**; delete the package's uses of `PubKeyInSlots` / `IsValidPubKeyLength` / `PubKeyToAddress`.
- [ ] **Step 4: Run** `go test ./transactionsDefinition -count=1` - Expected: PASS (existing fixtures move to named keys).
- [ ] **Step 5:** `go build ./...`; ledger the red packages; **Commit** `CA-3`.

### Task 4: registry and block application - names, not lengths

**Files:**
- Modify: `pubkeys/pubKeyHelper.go`, `pubkeys/registryHeight.go`, `pubkeys/pubKeysTrie.go`, `blocks/processPubKey.go`, `blocks/processBlock.go`, `blocks/baseBlock.go`, `blocks/oracleProofs.go`, `blocks/registryMigration.go`, `genesis/genesis.go` (key registration at height 0), `services/` `SigningSlot`
- Test: `pubkeys/*_test.go`, `blocks` key-registration, proof and quorum tests

**Interfaces:**
- Consumes: tasks 2-3.
- Produces: the stored key record (`PM`) carries the scheme name (layout: the builder's, appended and length-prefixed; a record without a name is `pubkeys.ErrRegistryRead`); `pubkeys.LoadPubKeyOfScheme(id, scheme)` and `...AsOf` replace `LoadPubKeyWithPrimaryOfLength*`; `SecondFactorKeysAsOf`, `HasKeySurvivingBreakAt`, the un-pause and spare-replacement quorums and `services.SigningSlot` select "a key of scheme NAME"; genesis registers each key under its slot's default scheme name.

- [ ] **Step 1: Failing tests:** a key registered under `SPHINCS+-SHA2-128s-simple` is not returned as a key of `SPHINCS+-SHAKE-128s-simple` by any `*AsOf` reader (Review Focus 1); Review Focus 3 through the batch path (`blocks` sync-batch helper); a record without a name reads as `ErrRegistryRead`; the quorum tests re-stated with two same-length schemes.
- [ ] **Step 2: Run** `go test ./pubkeys ./blocks -run 'Scheme|NamedKey|Registry' -count=1` - Expected: FAIL.
- [ ] **Step 3: Implement**; delete `LoadPubKeyWithPrimaryOfLength*` and `PubKey.GetLength`'s equal-length fatal.
- [ ] **Step 4: Run** `go test ./pubkeys -count=1` - Expected: PASS. `go test ./blocks -count=1` - Expected: PASS except tests owned by task 5 (ledger them by name).
- [ ] **Step 5:** `go build ./...`; **Commit** `CA-4`.

### Task 5: replacement rules by name

**Files:**
- Modify: `blocks/encryptionVote.go` (`checkEncryptionChangeShape`, remove `usedKeyLengthRefusal`, `sameKeyLength`), `genesis/genesis.go` (`genesisSchemesRefusal`)
- Test: `blocks` replacement tests (`TestCollidingFamiliesRefuseEachOther`, `TestReplacementWithRetiredKeyLengthRefused` are rewritten), `genesis` scheme tests

**Interfaces:**
- Produces: `blocks.usedSchemeNameRefusal(next, cur, other string, asOf int64) error` with `errUsedSchemeName` ("replacement scheme %q: it is the replaced scheme / the other slot's scheme / a scheme this chain retired"); genesis refuses equal default names and no longer refuses equal key lengths.

- [ ] **Step 1: Failing tests:** `TestCollidingFamiliesMayFollowEachOther` (Dilithium2 -> ML-DSA-44; SHA2-128s primary with SHAKE-128s spare at genesis); `TestRetiredSchemeNameNeverReturns` (Review Focus 4, both shapes); `TestPauseAndUnpauseNotNameChecked`; a `PS` read fault is a local fault.
- [ ] **Step 2: Run** `go test ./blocks ./genesis -run 'Colliding|Retired|NameChecked' -count=1` - Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./blocks ./genesis -count=1` - Expected: PASS apart from pinned digests (task 9; ledger them).
- [ ] **Step 5: Commit** `CA-5`.

### Task 6: P2P handshake carries the scheme name

**Files:**
- Modify: `tcpip/handshake.go`
- Test: `tcpip/handshake_test.go`

**Interfaces:**
- Produces: hello version 3 (`"QWP2"` ‖ 3 ‖ ...): msg1 and msg2 carry `LB(scheme name)` before each key; `peerIDOf(scheme, pub)` = `common.KeyID`; the transcript tag `QWID-P2P-HS-v3` and signing kind `QWID-p2p-v3` (ids differ, so the transcript differs); `verifyPeer` verifies under the presented name only; a name outside `oqs.ProtocolSchemes()` or a key of another length is `ErrHandshakeMalformed` (no charge); `maxHandshakeFrame` and the two primary bounds keep their values (`TestHandshakeFitsPrimaryPubKeyBound` / `...SchemeBound` re-derived with the name's bytes - if the room shrinks, lower `common.MaxPrimary*HandshakeBytes` by the name field's 36 bytes and say so in the ledger as a ruling).

- [ ] **Step 1: Failing tests:** two nodes with a SPHINCS+-128s primary complete the handshake; a version 2 hello is `ErrHandshakeVersion`; a wrong name for the key's length is malformed and uncharged; a signature valid under another scheme of the same key length does not verify.
- [ ] **Step 2: Run** `go test ./tcpip -run Handshake -count=1` - Expected: FAIL.
- [ ] **Step 3: Implement.** **Step 4: Run** `go test ./tcpip -count=1` - Expected: PASS.
- [ ] **Step 5: Commit** `CA-6`.

### Task 7: wallet - key ids by name, file version 3

**Files:**
- Modify: `wallet/dualKey.go`, `wallet/keyKeeping.go`, `wallet/identityMigration.go`, `wallet/fileFormat.go`, `wallet/wallet.go` (as needed)
- Test: `wallet/*_test.go`

**Interfaces:**
- Produces: every wallet key id is `common.KeyID(scheme, key)`; `Wallet.OpeningKey()` / registration keys return `common.PubKey` with `Scheme`; wallet file `"version": 3` (associated data domain `QWID-wallet-field-v3`, same fields); a version 2 load opens with v2 associated data, recomputes `identity_keys` and `main_address`, writes version 3 through `StoreJSONReplacing("pre-v3")`, reports `AddressMigration`; a version above 3 is refused; password-less readers read 2 and 3.

- [ ] **Step 1: Failing tests:** a version 2 fixture (made by the test with the current writer before the change - keep a copy under `wallet/testdata/wallet-v2.json` with its password in the test) loads, moves to version 3, keeps every key and the phrase, leaves a `pre-v3` copy and has the address `IdentityAddress` v2 gives; Review Focus 5 (archived key of an unknown scheme carried; a failed write leaves the v2 file loadable); a version 3 file relabelled 2 fails to open.
- [ ] **Step 2: Run** `go test ./wallet -run 'V3|Version3' -count=1` - Expected: FAIL.
- [ ] **Step 3: Implement.** **Step 4: Run** `go test ./wallet -count=1` - Expected: PASS.
- [ ] **Step 5: Commit** `CA-7`.

### Task 8: the sweep - every other caller, then the scan

**Files:**
- Modify: `keyactions/`, `recoveryplan/plan.go`, `rpc/server/server.go` (`PUBA` adds each key's scheme; `ENCR` unchanged in shape), `rpc/client/`, `wallet.ParsePUBA`, `services/transactionServices/intrinsic.go`, `internal/wiredchain/chain.go`, `cmd/registerPubKey`, `cmd/generateNewWallet`, `cmd/resetWallet`, `cmd/recoverKey`, `cmd/genesisTool`, `cmd/explorer`, `cmd/webui`, `cmd/website` (incl. `handlers/sale_handlers.go`), `cmd/gui`, `cmd/saleBot/qwid/qwid.go`, `cmd/sendingTransaction`
- Delete from `common/types.go`: `PubKeyToAddress`, `KeySlotOf`, `IsValidPubKeyLength`, `PubKeyInSlots`
- Create: `common/keyid_scan_test.go`

**Interfaces:**
- Produces: `TestNoLengthBasedKeyIdentification` - a source scan over the module's non-test `.go` files failing on the four removed names, on `LoadPubKeyWithPrimaryOfLength`, and on `QWID-identity-v1`.

- [ ] **Step 1:** write the scan; **run** `go test ./common -run TestNoLengthBased -count=1` - Expected: FAIL, listing the remaining files.
- [ ] **Step 2:** move each listed caller; delete the four functions.
- [ ] **Step 3: Run** `go build ./...` and the scan - Expected: PASS. `go vet ./...` clean for the touched packages.
- [ ] **Step 4: Commit** `CA-8`.

### Task 9: protocol version, constants, vectors - the whole suite green

**Files:**
- Modify: `common/protocolConstants.go` (`ProtocolVersion = "3G-1"`), `genesis/protocolConstants.go` (the list: `KeyIDDomain`, the signing-domain list with `QWID-p2p-v3`), `genesis/testdata/genesis-3e.json` only if a test requires other default names (it should not), `docs/chain-tag-vectors.md` (by flag), pinned digests in `genesis` tests, `genesis/keyVectors_test.go`

- [ ] **Step 1: Run** `go test ./... 2>&1 | grep -a FAIL` - list every failure in the ledger.
- [ ] **Step 2:** regenerate: `go test ./genesis -run TestChainTagVectorsDocumentMatchesCode -update-chain-tag-vectors -v`; update the pinned digest/tag of `TestChainTagOfPinnedConfig` and `TestProtocolDigestsNamedInProcedure` (and the two digests in `docs/genesis-procedure.md` and CLAUDE.md); fix each remaining failure at its cause (a fixture built with the old key id, a test asserting a 33-byte record).
- [ ] **Step 3: Run** `go test ./... -count=1` - Expected: PASS (the tests that skip on the owner's unsigned genesis still skip, naming it). `QWID_HEAVY_TESTS=1 go test ./blocks -run "TestWorstCaseBlockSeconds" -count=1 -timeout 30m` is NOT required.
- [ ] **Step 4: Commit** `CA-9`.

### Task 10: cmd/api

**Files:**
- Modify: `cmd/api/node/` (the `ENCR` and `PUBA` readers, the fake node), `cmd/api/httpapi/accounts.go` (key state lists each key's scheme), `docs/api-v1.md`; bump the index schema version only if a stored column changes (it should not)
- Test: `cmd/api/...`

- [ ] **Step 1: Failing tests:** the node client reads a 45-byte record pair and a `PUBA` reply with scheme names; `/v1/accounts/{a}/keys` returns `scheme` per key.
- [ ] **Step 2-4:** run (FAIL), implement, `go test ./cmd/api/... -count=1` (PASS). **Commit** `CA-10`.

### Task 11: phone core and app

**Files:**
- Modify: `mobile/core/address.go` (key id, identity v2), `mobile/core/tx.go` (named key in opening and both registrations, gas), `mobile/core/wallet.go`, `mobile/core/testdata/vectors.json` (regenerated by the package's generator), `mobile/core/selftest.go`, `mobile/build/liboqs-android.sh` (`ALGS` + the two SPHINCS+ options `SIG_sphincs_sha2_128s_simple;SIG_sphincs_shake_128s_simple`), `mobile/app/lib/` only where a key id or a scheme list is assumed, `mobile/app/test/`
- Test: `go test ./mobile/...`, `flutter test`

- [ ] **Step 1: Run** `go test ./mobile/... -count=1` - Expected: FAIL (the parity tests compare with the node's new encodings; `TestRosterBuiltForPhones` wants 23).
- [ ] **Step 2: Implement** until parity passes; regenerate vectors; `go run ./mobile/cmd/qwidcore selftest` -> `SELFTEST ok`.
- [ ] **Step 3:** `mobile/build/liboqs-android.sh && mobile/build/bind-android.sh`; `(cd mobile/app && flutter test && flutter analyze && flutter build apk --debug)` - Expected: all pass.
- [ ] **Step 4:** `mobile/build/device-test.sh` against a `cmd/api` of this branch on its own port (never the owner's on 8091, never `emulator-5554`) - Expected: all pass; if no node of this branch is running yet, run it after task 13's harness and say so.
- [ ] **Step 5: Commit** `CA-11`.

### Task 12: the sale prover

**Files:**
- Modify: `ethereum/sale/prover/header/src/genesis.rs` (identity domain, name width, no fixed 897/4912 pair), `ethereum/sale/prover/genesis/execution.rs`, `ethereum/sale/prover/export/main.go`, `export/context.go`, its fixtures (regenerated by `export`)
- Test: the prover's own tests; `TestProverGenesisExecution`, `TestGenesisContextMatchesRiscZeroFixture`

- [ ] **Step 1:** find how the prover's tests run (`ethereum/sale/prover/README*`, `Cargo.toml`); run them - record the result.
- [ ] **Step 2:** move the Rust and the exporter to the new formulas; regenerate fixtures from `genesis/testdata/genesis-3e.json`.
- [ ] **Step 3: Run** the prover's tests and the two Go tests - Expected: PASS, or skip naming the owner's unsigned genesis exactly as before. If no Rust toolchain is installed here, change the code, leave the fixtures, and ledger `Task 12: Ruling: prover not compiled here` - it then goes into the final message as not verified.
- [ ] **Step 4: Commit** `CA-12`.

### Task 13: end to end, and the documents

**Files:**
- Modify: `cmd/api/e2e/run.sh` (if it names key lengths or ids), `CLAUDE.md` (Dual Signature System, the replacement guards, Database prefixes `PM`, Handshake, wallet file version 3, Known limits: 2B (5) closed by construction, the byte budgets at a SPHINCS+ scheme - computed with `transactionsPool.FallbackPayerBytes()` / `RunPayerBytes()` under a 128s pair -, Rollout: `ProtocolVersion` 3G-1, new digests), `docs/genesis-procedure.md`, `docs/mobile-wallet.md`, `README.md`

- [ ] **Step 1:** the three-node harness: `cmd/api/e2e/run.sh` - Expected: every check passes (opening, transfer, staking, spare registration, fork) on a genesis signed for this build by the harness.
- [ ] **Step 2:** a second harness run whose genesis defaults are `SPHINCS+-SHA2-128s-simple` (primary) and `SPHINCS+-SHAKE-128s-simple` (spare), if the harness takes scheme names from its genesis config; otherwise ledger why not and cover it by `internal/wiredchain` in a test `TestChainRunsOnSphincsPair` (blocks produced, a transfer applied).
- [ ] **Step 3:** write the documents; `go test ./genesis -run 'Readme|Procedure|ChainTagVectors' -count=1` - Expected: PASS.
- [ ] **Step 4:** `go test ./... -count=1`, `go mod tidy -diff` - Expected: PASS, no diff. **Commit** `CA-13`.

---

## After the plan

The owner signs a new genesis with this build (docs/genesis-procedure.md), every node starts from a fresh database, wallets move to version 3 at their first load, and the phone app is rebuilt. Part B (the `qwd2…` address text) has its own plan.
