# Stage 2B: keys and account opening - Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Close KEYS-01/02/03/09/13 (consensus) and KEYS-04 (node-local): the address commits to the wallet's two keys, a key binds to one identity by its own signature, a paused scheme authorises nothing, breaks void only what the broken scheme vouched.

**Architecture:** `common.IdentityAddress(first, second)` replaces "address = H160(key)" for identities; key ids stay H160(key). `Transaction.verify` admits a public key only in five registration shapes; `blocks` applies them; `pubkeys` records which slot vouched a key and which slot a break broke. Wallets persist the two creation key ids.

**Tech Stack:** Go, liboqs bindings (`crypto/oqs`), RocksDB (`database`), existing test helpers in `blocks/*_test.go`.

**Spec:** `docs/superpowers/specs/2026-12-06-stage2b-keys-design.md` (binding). Facts about today's code with file:line: the reconnaissance copied to `docs/superpowers/specs/2026-12-06-stage2b-recon.md` and the builder check `docs/superpowers/specs/2026-12-06-stage2b-builder-check.md`.

## Global Constraints

- Work only in this worktree, branch `feature/audit-1205-stage2`. Local commits only, never push. Commit messages start `AUD5-2B-<task> `.
- Go: `unset GOROOT; /usr/local/go/bin/go`. Each task ends with `go build ./...`, `go vet ./...` and the full `go test ./...` green.
- Never write under `~/.qwid`; tests use temp dirs. Do not edit the shipped `genesis/config/*.json` (the owner regenerates them); tests build their own genesis fixtures.
- Consensus rules here are validity rules from height 0 (new genesis): no activation heights, no migration of stored chains.
- Check/apply parity (CLAUDE.md): whatever `ProcessTransaction`/`ProcessBlockPubKey` can refuse, `CheckBlockTransfers`/`verify` refuses first, and `FilterUnbuildableTransactions` holds back what a producer must not embed.
- Do not change 2A: signed bytes (`common.SigningMessage`), ChainTag, `RecoverySecret`, proof ancestry and nonce shape rules.
- Exact values: domain strings `"QWID-identity-v1"`, `"QWID-key-pop-v1"`; `common.KeyRegisterAddress = recoveryAddress('K')`; opening OptData `P(20) [‖ C(20)]`; address reveal OptData `next(20) ‖ spare(20) ‖ partner(20) ‖ LB(oldScheme) ‖ LB(oldPub) ‖ LB(oldSig)`; registration flag 0/1/2; break entries 9 bytes (height ‖ slot mask: 1 = slot 1, 2 = slot 2, 3 = both).
- State-dependent refusals are never charged to peers; only an intrinsic failure is (a missing/invalid proof of possession is intrinsic).
- Update CLAUDE.md where a task changes a rule it describes.

## Review Focus

1. A forged opening (valid signature by K, other partner or other C) for a victim's address: must not verify for that address; with the right partner it leaves `SpareCommit` = the address's partner and C only pending.
2. A key already bound (record naming another identity, voided or not) offered through each of the five shapes: refused in `verify`, never dropped silently in a block.
3. A block that pauses the primary and replaces the spare, and a spare replacement while most producers' primary keys are slot-2-vouched and younger than a week: refused; the same replacement a week later passes.
4. An unopened escrow/multisig account (genesis-created) opening itself, then a break: the address-proven spare stays.
5. A wallet file from before this change, a wallet created while the primary is paused, and the website's stored addresses at start-up: each ends on `IdentityAddress` of its two keys and says so once.

---

### Task 1: Identity address and the opening (KEYS-03, KEYS-02)

**Files:** `common/identity.go` (new), `transactionsDefinition/transaction.go`, `transactionsDefinition/recovery.go`, `blocks/recovery.go`, `blocks/processPubKey.go`, `account/recovery.go`, `wallet/recovery.go`, `wallet/wallet.go`, `wallet/dualKey.go`; tests beside them.

**Interfaces - Produces:**
- `common.IdentityAddress(first, second common.Address) common.Address`
- `common.ProvesIdentity(identity, keyID, partner common.Address) bool` (either order; partner non-zero and != keyID)
- `wallet.(*Wallet).IdentityKeys [2]common.Address` (persisted), `MainAddress = IdentityAddress(IdentityKeys[0], IdentityKeys[1])` at creation/restore
- `wallet.(*Wallet).OpeningData(primaryPaused bool) (key common.PubKey, partner common.Address, recovery *common.Address, err error)` replacing `OpeningCommitments`; callers updated mechanically
- `account.(*Account).SetOpeningSpare(spare common.Address)` (spare in force at once; a later/pending change or break never clears it)

- [ ] Tests first (fail before the change): `TestIdentityAddressVector` (fixed bytes, both orders differ); `TestOpeningNeedsTheAddressPartner` (wrong partner refused, either key with the right partner accepted, pause flags ignored); `TestForgedOpeningCannotChangeTheSpare`; `TestOpeningRecoveryCommitmentIsPending` (in force only after `RecoveryCommitMaturityBlocks`, voided by a break while `SpareCommit` stays); `TestTwoOpeningsLeaveTheAddressSpare`; `TestPureSelfRegistrationOfAFirstKeyIsRefused`; `TestPausedSchemeKeyOfAnIdentityWithAKeyIsRefused` (the old exemption's case ii); `TestOpeningFromPolicyAccountIsNeverHeld` (escrow and multisig; OptData of 40 bytes refused there; survives a break).
- [ ] Implement spec sections 1, 2 and the KEYS-02 bullet of 5: replace `bootstrapBindsKey`, delete the self-registration pause exemption, `opensAccount`/`settleCommitment` per section 2, `keyRegistrationVoidable` (opening never voidable), first-key list creation in `StorePubKeyInPatriciaTrie`, `ProcessBlockPubKey` no longer defaults `MainAddress` to the key id.
- [ ] Wallet: `IdentityKeys`, `MainAddress`; remove `SetMainAddressFromLiveScheme` (callers: website auth, webui, CLI generator - drop the call); `SendRefusal` first-key rule; `SignWithAddressKey` uses the live slot's key. Keep every existing front-end test green by adapting its fixtures.
- [ ] Migrate test helpers that derive identities as H160(key) (`stageBKey`, `freshPrimaryKey`, `newRecoveryFixture`, ...), without weakening what the tests assert.
- [ ] Full suite, commit.

### Task 2: Address reveal with the partner id

**Files:** `transactionsDefinition/recovery.go`, `common/recovery.go`, `recoveryplan/plan.go`, `cmd/recoverKey/main.go`, tests.

**Consumes:** `common.ProvesIdentity`, `Wallet.IdentityKeys`.

- [ ] Tests: `TestAddressRevealNeedsThePartner`, `TestAddressRevealWithZeroSpareIsRefused`, existing `TestAddressReveal*` adapted; `recoveryplan` builds the new format.
- [ ] Implement spec section 6 (format, `verifyAddressOpening`, `AddressOpeningRefusal`, `RevealBindHeight` parsing, `recoveryplan`), keeping bind key, delay and `AddressOpenMessage` unchanged.
- [ ] Full suite, commit.

### Task 3: A key travels only in a registration; vouched registration with proof of possession (KEYS-09)

**Files:** `common/recovery.go`, `transactionsDefinition/keyRegistration.go` (new), `transactionsDefinition/transaction.go`, `transactionsDefinition/holdFee.go`, `blocks/recovery.go`, `blocks/processBlock.go`, `blocks/processTransaction.go`, `blocks/processPubKey.go`, `services/transactionServices/intrinsic.go`, `cmd/saleBot/qwid/` (fixed-address list), tests.

**Produces:**
- `common.KeyRegisterAddress`; `IsRecoveryAddress` includes it
- `common.KeyPossessionMessage(identity, keyID common.Address) ([]byte, error)`
- `transactionsDefinition.VouchedRegistration(key common.PubKey, proof []byte) (recipient common.Address, optData []byte)`
- `(*Transaction).IsVouchedRegistration() bool`

- [ ] Tests: `TestKeyOutsideARegistrationIsRefused` (transfer, stake, DEX order, contract call carrying a key); `TestVouchedRegistrationNeedsProofOfPossession` (none, wrong key, wrong identity, right); `TestProofOfPossessionIgnoresPause`; `TestVouchedRegistrationIsFeeOnly` (no transfer, not held, no hold fee, passes the spare rule); `TestBlockRegisteringOneKeyTwiceIsRefused` and the producer filter holding the second back; `TestBadProofIsIntrinsic`; saleBot refuses `KeyRegisterAddress` as a delivery target.
- [ ] Implement spec section 3. The commitment-change shape requires its enclosed key to be registered to the sender as of the parent.
- [ ] Full suite, commit.

### Task 4: One key, one identity (KEYS-01)

**Files:** `blocks/processPubKey.go`, `transactionsDefinition/transaction.go`, `transactionsDefinition/recovery.go`, `pubkeys/`, tests (`blocks/audit_2026_11_12_round2_test.go` takeover tests are rewritten to the new rule).

- [ ] Tests: `TestBoundKeyIsRefusedInEveryShape` (opening, committed spare, recovery reveal, address reveal, vouched; bound = record names another identity, also when voided); `TestForgedVouchThenOpeningCannotLaunder` (the recon's B8 sequence); `TestVoidedKeyRegistersAgainForItsIdentity`; `TestKeyListsNameTheirOwner` (invariant helper run after each scenario); rewind of a registration still restores the registry.
- [ ] Implement spec section 4: remove `takeoverMark`/`undoPubKeyTakeover` and the journal's takeover entry; `registerPubKey` held test compares the record's identity; a bound key reaching `registerPubKey` is a block error.
- [ ] Full suite, commit.

### Task 5: Scheme-aware voiding, one slot per block, spare replacement guard (KEYS-13)

**Files:** `pubkeys/registryHeight.go`, `blocks/processPubKey.go`, `blocks/recovery.go`, `blocks/encryptionVote.go`, `blocks/processBlock.go`, `services/blockCreation.go`, `cmd/scanChain` (if it reads the records), tests.

**Produces:** `pubkeys.StoreRegistration(addr, height, voucherSlot byte)`; `pubkeys.RecordSchemeBreak(height, slots byte)`; `pubkeys.HasKeySurvivingBreakAt(main, primary, length, asOf, breakHeight, brokenSlots)`; `blocks.checkSpareReplacementKeyQuorum`.

- [ ] Tests: `TestPrimaryVouchedKeySurvivesASpareReplacement`; `TestSpareVouchedKeyIsVoidedByASpareReplacement`; `TestPauseVoidsOnlyPrimaryVouchedKeys`; `TestUnreadableConfigBreaksBothSlots`; `TestBlockChangingBothSlotsIsRefused`; `TestSpareReplacementWhilePrimaryPausedInTheBlockIsRefused`; `TestSpareReplacementNeedsSurvivingProducerKeys` (below two thirds refused, producer without one refused, a week later passes; un-pause then replacement covered); producers apply the same rule (`EncryptionChangeRefusal`); rewind trims 9-byte break entries.
- [ ] Implement the KEYS-13 bullets of spec section 5.
- [ ] Full suite, commit.

### Task 6: Genesis

**Files:** `genesis/genesis.go`, `genesis/*_test.go`, `docs/genesis-procedure.md` (new), `README.md`.

- [ ] Tests on a fixture built in the test: identities derive from the two keys; a stated address that disagrees refuses to load; a missing second key refuses; `GenesisTransaction` writes no key record; the ChainTag pinned-digest test still passes (no new JSON field).
- [ ] Implement spec section 7. Write `docs/genesis-procedure.md`: how the owner regenerates a config (addresses from `generateNewWallet`, genesis transaction signatures, header signature) and list the six shipped configs that must be regenerated. Tests that load a shipped config move to fixtures.
- [ ] Full suite, commit.

### Task 7: Wallet files and tools

**Files:** `wallet/wallet.go`, `wallet/main_test.go` area, `cmd/generateNewWallet/main.go`, `cmd/resetWallet/main.go`, `cmd/registerPubKey/main.go`, tests.

- [ ] Tests: a wallet file without `IdentityKeys` loads with `IdentityAddress` of its keys and reports old -> new once; `MainAddress` is not recomputed after a scheme change; every creation path yields both keys with the primary paused; the generator prints the address without a node.
- [ ] Implement the wallet bullets of spec section 8.
- [ ] Full suite, commit.

### Task 8: Front ends

**Files:** `cmd/website/handlers/` (account_open.go, auth.go, users.go, email_verify.go), `cmd/webui/handlers/`, `cmd/gui/qtwidgets/` (send.go, helper.go, staking.go, escrow.go), `cmd/sendingTransaction/`, tests.

**Consumes:** `Wallet.OpeningData`, `VouchedRegistration`, `KeyPossessionMessage`.

- [ ] Tests: website start-up recomputes stored addresses from the wallet files' public keys before any welcome payment; opening built with the live slot's key and the partner id; "Include public key" sends the opening or a vouched registration with a proof, never a key on another transaction; Qt staking/escrow attach no key; web UI adds a key through a vouched registration.
- [ ] Implement the front-end bullets of spec section 8.
- [ ] Full suite, commit.

### Task 9: KEYS-04 - a counting nonce replaces a non-counting one

**Files:** `blocks/oracleProofs.go` (export `ProofCounts`), `services/nonceService/replay.go`, `services/nonceService/onmessage.go`, `oracles/`, tests.

- [ ] Tests: a one-signature copy first, then the validator's two-signature nonce: the second is kept in `seenSenders`, `SaveOracleProof` and `SaveAttestation`; a second counting nonce is a replay; a non-counting one never replaces a counting one.
- [ ] Implement spec section 9.
- [ ] Full suite, commit.

### Task 10: Vectors and documentation

**Files:** `docs/chain-tag-vectors.md`, `genesis/chainTag_vectors_test.go` (or a new vectors test), `CLAUDE.md`, `README.md`.

- [ ] Vectors, each checked by a test against the production functions: identity address, opening OptData, address reveal OptData, proof-of-possession message.
- [ ] CLAUDE.md and README describe the new rules where they described the old (spare rule paragraph, voidable keys, address opening, DB prefixes `PM`/`PR`/`PB`), and the residuals of the spec.
- [ ] Full suite, commit.
