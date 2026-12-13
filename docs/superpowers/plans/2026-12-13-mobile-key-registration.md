# QWIDChain: spare key, scheme replacement, real-phone preparation - Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The phone wallet keeps its address across a scheme replacement, registers its committed spare after a pause and its key of a new scheme when the chain allows, and is prepared for real Android phones.

**Architecture:** The Go core derives up to four keys (identity and current, per slot) and builds two new transactions pinned to `keyactions.Build`. The app stores the identity's scheme names and the current key ids, a planner turns `/v1/network` + `/keys` into "can sign" and "one registration on offer", and registrations travel the existing quote/confirm/track path. The phrase is sealed by an authentication-bound Android Keystore key.

**Tech Stack:** Go (mobile/core, gomobile bind), Flutter/Dart, Kotlin (Android Keystore, BiometricPrompt).

**Spec:** `docs/superpowers/specs/2026-12-13-mobile-key-registration-design.md`

## Global Constraints

- Nothing outside `mobile/`, `docs/`, `CLAUDE.md` and `cmd/api/e2e/` changes. No node, protocol or `cmd/api` code change.
- `mobile/core` non-test files import no node package but `crypto/oqs`, `crypto/blake2b` (`guard_test.go`).
- Every UI text in `mobile/app/lib/l10n/app_en.arb`; English only; every core error code has a text (`test/l10n_test.dart`).
- The address never changes silently; no key is published without the user's confirmation.
- `minSdk` stays 26.
- Test files are not run through `dart format`.
- Commits `KR-<n> ...` on branch `feat/mobile-key-registration`, ending with the Co-Authored-By line; only named paths are added.

## Review Focus

1. A wallet record written by the current app (no scheme names) on a network whose schemes already differ: must end with the SAME address or `wallet_mismatch`, never a new one. (Task 4)
2. A registration offered twice (one unresolved, got no answer): a second must not be signed. (Task 5)
3. Phrase migration interrupted between "write new" and "delete old" (app killed): the phrase must still be readable at the next start. (Task 7)
4. `RegisterVouched` built when the "other slot" key is not the newest in force (another key registered later): the planner must not offer it. (Task 5)
5. Restore where two candidate identities hold something on chain: neither is taken silently. (Task 6)

---

### Task 1: Core - identity and current keys

**Files:** Modify `mobile/core/wallet.go`, `mobile/core/tx.go`, `mobile/core/encoding.go`; Test `mobile/core/identity_test.go` (new), existing tests adapted.

**Interfaces:**
- Produces: `OpenWallet(net *Network, phrase []byte, identityPrimary, identitySecondary string) (*Wallet, error)` (empty names = the network's); `(*Wallet) KeyIDs()` identity ids; `(*Wallet) CurrentKeyIDs() (primary, secondary [20]byte)`; `(*Wallet) IdentitySchemes() (string, string)`; `FindIdentitySchemes(phrase []byte, primaryKeyID, secondaryKeyID [20]byte) (string, string, error)` (roster search, `CodeWalletMismatch = "wallet_mismatch"` when none); `CodeSchemeReplaced = "scheme_replaced"`.

- [ ] Tests: (a) empty identity names on default network: address and ids equal today's vectors; (b) identity Falcon-padded-512/MAYO-2 on a network with primary `ML-DSA-44`: `Address()` unchanged, `CurrentKeyIDs().primary` = `KeyID` of the phrase's ML-DSA-44 primary key, equal to the node wallet's `DeriveKeySeed` key (parity test in `parity_identity_test.go`, node packages allowed in tests); (c) `Transfer` on that network with primary live is signed by the current primary key (verify with oqs under ML-DSA-44); (d) `Opening` with the live slot's scheme replaced returns `scheme_replaced`; with only the other slot replaced it equals `keyactions.Build`'s opening for a node wallet of the same identity; (e) `FindIdentitySchemes` finds default names from ids, returns `wallet_mismatch` for foreign ids; (f) `Close` wipes all four signers (second `Transfer` → `wallet_closed`).
- [ ] Run: `go test ./mobile/core/ -run Identity` → FAIL (undefined).
- [ ] Implement. `signer`/`pub`/`id` become per-slot pairs `{identity, current}` (current aliases identity when the scheme is unchanged). `build` signs with the current key of the live slot.
- [ ] Run: `go test ./mobile/...` → ok. Commit `KR-1`.

### Task 2: Core - RegisterSpare, RegisterVouched, vectors, bind, tool

**Files:** Modify `mobile/core/tx.go`, `selftest.go`, `testdata/vectors.json` (regenerated with `-update-mobile-vectors`), `mobile/bind/bind.go`, `mobile/cmd/qwidcore/main.go`; Test `mobile/core/parity_register_test.go` (new), `mobile/bind/bind_test.go`.

**Interfaces:**
- Consumes: Task 1.
- Produces: `(*Wallet) RegisterSpare(slotPrimary bool, gasPrice, height, sendingTime, nonce int64) (*Tx, error)` - the pure registration of the IDENTITY key of that slot (the caller names the slot whose key id the account committed to), signed by that key in its own slot; `scheme_replaced` when that slot's scheme is not the identity's. `(*Wallet) RegisterVouched(slotPrimary bool, ...) (*Tx, error)` - current key of that slot, proof by it over the raw `KeyPossessionMessage(identity, kid)`, transaction signed by the current key of the other slot. `(*Wallet) RegistrationGas(vouched, slotPrimary bool) int64`. Bind: `BuildRegisterSpare(slotPrimary bool, gasPrice, height, sendingTime, nonce int64)`, `BuildRegisterVouched(...)`, `RegistrationFee(vouched, slotPrimary bool, gasPrice int64) int64`, `OpenWallet(net, phrase, identityPrimary, identitySecondary string)`, `(*Wallet) CurrentKeyIDs() string` ("p,s" hex), `(*Wallet) IdentitySchemes() string`, `FindIdentitySchemes(phrase []byte, primaryKeyIdHex, secondaryKeyIdHex string) (string, error)`. Tool: `qwidcore register-spare -slot primary|secondary`, `register-vouched -slot ...`, `-identity-schemes P,S` on every wallet command.

- [ ] Tests (node packages in tests): for a node wallet and the core on the same phrase, bytes and hash equal `keyactions.Build` of `Action{Kind: CommittedSpare}` (secondary spare, primary live; and primary paused) and of `Action{Kind: Vouched}` for (i) new primary under a replaced, paused primary, voucher secondary; (ii) new secondary under a replaced secondary, voucher primary. Signatures are randomized: compare everything but signature bytes, then `tx.Verify`-equivalent checks: transaction signature verifies under the expected key; the proof verifies under X over `common.KeyPossessionMessage`. Gas = 30,000 + 100 x (len(OptData)+len(key)).
- [ ] Run → FAIL; implement; run `go test ./mobile/...` → ok.
- [ ] Vectors: `Vector` gains `RegisterSpare`, `RegisterVouched` (default network, deterministic fields; replay checks hash/body, verifies signatures). Regenerate, `go run ./mobile/cmd/qwidcore selftest` → `SELFTEST ok`. Commit `KR-2`.

### Task 3: End-to-end on three nodes

**Files:** Modify `cmd/api/e2e/run.sh`, `cmd/api/e2e/README.md`.

- [ ] Section "h. committed spare from the phone core": the opened phone wallet `$MW` posts `qwidcore register-spare -slot secondary`; expect 202, confirmed; `/v1/accounts/$MW/keys` lists two keys in force (one `primary:false` with the wallet's secondary key id); a following transfer of 1 QWD is confirmed; a second `register-spare` is refused 422 (key already in force).
- [ ] Run `cmd/api/e2e/run.sh` → `result: N passed, 0 failed`. If the harness cannot run, record it as not run. Commit `KR-3`.

### Task 4: App - stored identity, core calls, Kotlin channel

**Files:** Modify `mobile/app/lib/storage/app_store.dart`, `lib/api/models.dart` (`WalletInfo`), `lib/core/qwid_core.dart`, `android/.../MainActivity.kt`, `test/fakes.dart`; Test `test/app_store_test.dart`, `test/session_test.dart`.

**Interfaces:**
- Produces: `WalletInfo{address, primaryKeyId, secondaryKeyId, primaryScheme?, secondaryScheme?, current: Map<String, List<String>>}` with `currentIds(NetworkInfo) → (String, String)?` and `identityMatches(NetworkInfo)`; `QwidCore.openWallet(phrase, {identityPrimary, identitySecondary})` returning `OpenedWallet{address, primaryKeyId, secondaryKeyId, currentPrimaryKeyId, currentSecondaryKeyId, primaryScheme, secondaryScheme}`; `findIdentitySchemes(phrase, primaryKeyId, secondaryKeyId)`; `buildRegistration({required bool vouched, required bool slotPrimary, gasPrice, height, sendingTime, nonce})`; `registrationFee(...)`. `Session.ensureKeys(reason)`: one authenticated phrase read that completes a legacy record (derive under network schemes; on mismatch `findIdentitySchemes`; still none → `wallet_mismatch`) and caches the network pair's current ids. `Session.needsKeyRefresh` (bool).

- [ ] Tests: a v1 record JSON loads with null schemes; after `ensureKeys` on the default network the record has names and `current`; legacy record + network with another primary: address unchanged, names found by the search, current ids cached; foreign phrase → `wallet_mismatch` and the record untouched; `_send` passes the recorded identity schemes to `openWallet` and no longer throws `wallet_mismatch` after a replacement.
- [ ] Run → FAIL; implement; `flutter test && flutter analyze` → pass. Commit `KR-4`.

### Task 5: App - planner, session, tracker

**Files:** Modify `lib/wallet/send_planner.dart`, `send_tracker.dart`, `pending_store.dart`, `session.dart`, `lib/l10n/app_en.arb`, `error_texts.dart`; Test `test/key_planner_test.dart` (new), `test/send_tracker_test.dart`, `test/session_test.dart`.

**Interfaces:**
- Produces: `KeyOffer` sealed: `NoOffer`, `OfferSpare(slotPrimary)`, `OfferNewKey(slotPrimary, voidableUntilNote: bool)`, `Stuck(reason)`; `KeyOffer planKeys({net, keys, wallet, acct, pendingKinds})`; `planSend` uses current ids and "newest in force of its slot"; new `CannotSend` reasons `key_not_registered`, `scheme_replaced`; `Session.keyOffer`, `Session.quoteRegistration(gasPriceText)`, kinds `register_spare`, `register_key` on `Quote`/`PendingSend` (`Quote.kind` becomes `String?`; `StakeKind` derived where needed); `SendTracker.blocksRegistration(kind)`.

- [ ] Planner tests, one per spec row/scenario: unopened + live scheme unchanged → open as today; opened with primary, primary paused, secondary id == spareCommit → `OfferSpare(false)` and `planSend` → `CannotSend('key_not_registered')`; same with spare registered → can send, `NoOffer`; primary replaced & paused, spare in force, new primary id not in force → `OfferNewKey(true, false)`; spare replaced, primary live → `OfferNewKey(false, true)`; primary replaced and live, new primary not in force → `Stuck`; voucher not newest of its slot (a later key of that slot in `/keys`) → no offer for vouching, send refused `other_keys`; key to register `boundElsewhere` → `Stuck('bound_elsewhere')`; committed spare's scheme replaced → `Stuck`; primary live and everything in force → `NoOffer`, spare NOT offered; policy account → `NoOffer` + existing `policy_account`; unresolved `register_spare` record → `NoOffer`.
- [ ] Tracker tests: `register_*` kinds load, never go through `StakeKind.values.byName`, block a second registration while unresolved, do not block transfers' recipient rule; an old record with `kind: 'stake'` still loads.
- [ ] Session tests: registration quote fee = `registrationFee`; `send` builds with `buildRegistration`; after it confirms and `/keys` shows the key, a transfer signs (fake core records slot); `DuplicateSend` → code `registration_pending`.
- [ ] Run → FAIL; implement; `flutter test && flutter analyze` → pass. Commit `KR-5`.

### Task 6: App - screens, restore candidates

**Files:** Create `lib/screens/key_status.dart`; Modify `home.dart` (banner `Key('key-banner')`), `settings.dart` (entry `Key('key-status')`), `confirm_send.dart` (registration rows, voidable note `Key('voidable-note')`), `onboarding` restore flow, `session.dart` (`restoreCandidates(phrase)`), ARB; Test `test/screens/key_status_test.dart`, `test/screens/onboarding_test.dart`.

**Interfaces:**
- Consumes: Tasks 4-5. Produces: `Session.restoreCandidates(phrase) → List<RestoreCandidate{schemes, address, balance, onChain}>` (one `/keys` + one account read per candidate; default network → one candidate, no extra reads); keys `key-banner`, `key-action`, `refresh-keys`, `candidate-<i>`.

- [ ] Widget tests: banner shows for spare offer, tap → review with fee → confirm → `register_spare` built; "network changed its scheme" banner → `refresh-keys` authenticates once and the offer appears; stuck text names recovery on a computer; voidable note only for a new secondary key; key status screen lists identity and network scheme names and keys in force; restore with two on-chain candidates shows both with balances and restores the tapped one; with exactly one on chain restores it without asking; none → current schemes.
- [ ] Run → FAIL; implement; `flutter gen-l10n`; `flutter test && flutter analyze` → pass. Commit `KR-6`.

### Task 7: Android - phrase sealed by an authentication-bound key

**Files:** Modify `lib/storage/secret_store.dart`, `android/.../MainActivity.kt` (or new `PhraseVault.kt`), `android/app/build.gradle.kts` (androidx.biometric if needed), `test/fakes.dart`; Test `test/secret_store_test.dart` (new, migration logic against a fake channel), `integration_test/device_test.dart`.

**Interfaces:**
- Produces: `SecretStore` unchanged for callers, plus `phraseLost()` (key permanently invalidated) → `Session` state "enter your phrase again" (`Key('reenter-phrase')`, reuses restore with the stored address as the required result; another address → `wallet_mismatch`). Storage id `qwidchain.phrase.v2`.
- Builder first checks whether `flutter_secure_storage` 11.2's `AndroidOptions.biometric(...)` gives: auth-bound key, per-use with `CryptoObject` on API 30+, `setInvalidatedByBiometricEnrollment(false)`, StrongBox when present. If all four: use it. Otherwise own Kotlin: AES-256-GCM Keystore key, API 30+: `setUserAuthenticationParameters(0, AUTH_BIOMETRIC_STRONG or AUTH_DEVICE_CREDENTIAL)` + `BiometricPrompt` with `CryptoObject`; API 26-29: `setUserAuthenticationValidityDurationSeconds(5)` after the system prompt. Ciphertext in the app's files dir, excluded from backup.

- [ ] Tests (Dart, fake channel): migration order is read v1 → write v2 → read v2 back and compare → delete v1; a failure after "write v2" leaves v1 readable and the next read retries; with both present v2 wins and v1 is deleted; `KeyPermanentlyInvalidated` → `phraseLost()` true, wallet record kept.
- [ ] Device test: save → restart app process → read needs authentication (scripted `adb shell input text 1234; input keyevent 66` if the prompt can be driven headless; otherwise assert the key's `KeyInfo.isUserAuthenticationRequired` through a debug-only channel method and note it); v1 record migrates.
- [ ] Run `flutter test && flutter analyze`; `mobile/build/bind-android.sh && flutter build apk --debug`; `QWID_API_PORT=<port> mobile/build/device-test.sh` against an own API instance. Commit `KR-7`.

### Task 8: App - decimal comma, clock note, activation wait; docs

**Files:** Modify `lib/screens/send.dart`, `stake_form.dart` (amount normalisation in one helper `normalAmount(String)` in `common.dart`), `confirm_send.dart` (clock note `Key('clock-note')`), `session.dart` (wait loop pauses while backgrounded: `Session.inFront`), `app.dart`, ARB; `docs/mobile-wallet.md`, `CLAUDE.md` (mobile lines); Test `test/screens/send_flow_test.dart`, `test/session_test.dart`.

- [ ] Tests: `1,5` → 150000000 base units; `1.234,5`, `1,2,3`, `,5` refused with the amount-format text; clock note shown when `serverTime` differs from the injected clock by > 60 s, absent at 59 s; activation wait makes no API call and signs nothing while `inFront` is false and resumes when true.
- [ ] Run → FAIL; implement; `flutter test && flutter analyze` → pass.
- [ ] Docs: `docs/mobile-wallet.md` gains "Keys and scheme changes" (states, offers, stuck cases, the week of a new secondary key, restore candidates), "Phrase storage" (API 30+ per-use, 26-29 time-bound, lock removal → re-enter phrase, migration), the iOS to-do list, and the limits of the spec; CLAUDE.md's mobile lines mention the registrations.
- [ ] Final: `go build ./... && go test ./cmd/api/... ./mobile/...`; `flutter test && flutter analyze && flutter build apk --debug`. Commit `KR-8`.
