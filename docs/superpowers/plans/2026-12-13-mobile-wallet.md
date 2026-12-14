# QWIDChain mobile wallet Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A phone wallet (Android built and tested here, iOS buildable on the owner's Mac) that creates or restores a QWID wallet from 24 words, shows its address, sends QWD and shows history through the public API, with keys only on the phone.

**Architecture:** A new Go package `mobile/core` (pure, imports `crypto/oqs` but never `common`) repeats the few functions a transfer and an account opening need and is pinned byte for byte to the node's packages by parity tests. `mobile/bind` exposes it through gomobile; a Flutter app (`mobile/app`) holds the phrase in the platform secure store, talks to `cmd/api` and owns the send state machine.

**Tech Stack:** Go 1.26 + liboqs 0.13.0 (cgo), `golang.org/x/mobile` (gomobile bind), Flutter (Dart), Android NDK; packages `flutter_secure_storage`, `local_auth`, `http`, `qr_flutter`, `mobile_scanner`.

**Spec:** `docs/superpowers/specs/2026-12-13-mobile-wallet-design.md`

## Global Constraints

- No existing Go file changes. Allowed outside `mobile/`: `go.mod`/`go.sum` (`golang.org/x/mobile`), `CLAUDE.md` (additions), `docs/` (new files), `cmd/api/e2e/` (additions to the script and its README).
- `mobile/core` and `mobile/bind` never import `common`, `database`, `account`, `wallet`, `transactionsDefinition`, `pubkeys`, `tcpip`, `keyactions`, `rpc/...` (non-test files). Test files may.
- Only two transaction shapes: plain transfer, account opening.
- The phrase, seeds and secret keys: never logged, never in an error text, never returned as `string` from Go; `[]byte` zeroed by `Close`.
- liboqs exactly 0.13.0 (commit `21b3f8b0fadbb19e2c6a5df0f165c953ead164e1`); only non-exiting checks (`oqs.CheckLiboqsVersion`, `oqs.KnownAnswerRefusal`).
- App name **QWIDChain**; theme dark, background `#1a1a2e`, accent `#00d4ff`.
- Languages: English only, ready for more. Every user-visible text comes from `mobile/app/lib/l10n/app_en.arb` through Flutter `gen-l10n` (`AppLocalizations`); no screen holds a literal sentence. Errors from the Go core and refusals from the API reach the UI as codes (`CoreError.code`, the API's `reason`) mapped to ARB keys, with a generic text for an unknown code. Adding a language = one more `app_<code>.arb`.
- Go commands: `unset GOROOT; export PATH=/usr/local/go/bin:$PATH`. Never `git add -A` (untracked audit files live in the tree); add named paths. Commits `MW-<n> <summary>`, ending with `Co-Authored-By: Claude Fable 5.2 <noreply@anthropic.com>`.
- Tooling (Flutter, Android SDK/NDK, gomobile) installs under `~/mobile-sdk/`, no sudo. Nothing is pushed.

## Review Focus

1. A refusal (422) that arrives on a REPOST after an unanswered first post: the send stays unresolved, no new transaction may be signed for it (Task 7 test `refusalAfterUnknownStaysUnresolved`).
2. `/v1/network` answers another chain tag than the one stored at first run: nothing is signed, also not after a retry (Task 6 test `otherNetworkBlocksSigning`).
3. `/keys` answers 503 or cannot be parsed: no opening is built and no send (Task 7 test `keysUnavailablePlansNothing`).
4. Phrases a person actually types: upper case, extra spaces and newlines restore the same wallet; 23 words, a word outside the list, a bad checksum are refused with no secret in the message (Task 2 tests).
5. Amount text: `1.123456789` (9 decimals), `1e3`, `-1`, `,` separators, a value above int64, amount + fee + opening fee above the balance - each refused before signing (Task 1 `TestParseAmount`, Task 7 `insufficientForOpeningAndSend`).

---

### Task 1: `mobile/core` encodings, addresses, amounts, import guard

**Files:**
- Create: `mobile/core/encoding.go`, `mobile/core/address.go`, `mobile/core/amount.go`, `mobile/core/network.go`
- Test: `mobile/core/guard_test.go`, `mobile/core/parity_encoding_test.go` (package `core_test`; has `TestMain` calling `common.SetChainTagForTest` as other packages' tests do)

**Interfaces - Produces:**
```go
type Scheme struct{ Name string; PubKeyLen, SigLen int }
type Network struct{ ChainTag [32]byte; ChainID int16; Primary, Secondary Scheme; PrimaryPaused bool; MaxGasPrice int64 }
func NewNetwork(chainTag []byte, chainID int64, primaryName, secondaryName string, primaryPaused bool, maxGasPrice int64) (*Network, error)
func Hash(b []byte) [32]byte            // BLAKE2b-256
func LB(b []byte) []byte                // 4-byte big-endian length ‖ b
func KeyID(pub []byte) [20]byte         // BLAKE2b-160 of the public key
func IdentityAddress(first, second [20]byte) [20]byte
func SigningMessage(kind string, chainTag [32]byte, hash []byte) []byte
func RecipientRefusal(to, sender [20]byte) string   // "" = allowed
func ParseAddress(hex string) ([20]byte, error)     // exactly 40 hex digits
func ParseAmount(text string) (int64, error)        // 8 decimals
func FormatAmount(units int64) string               // no trailing zeros, at least "0"
```
`NewNetwork` refuses: chain tag not 32 bytes or zero, chain id outside 1..32767, a scheme outside `oqs.ProtocolSchemes()`, two schemes of one public-key length; `maxGasPrice <= 0` becomes 100000. Scheme lengths come from liboqs through `crypto/oqs`. `RecipientRefusal` refuses the zero address, the four recovery addresses (18 bytes `0xFF`, then `'R'` and the kind byte, as `common/recovery.go`), every delegated-account address (first 2 bytes any id, remaining 18 zero - as `account.IntDelegatedAccountFromAddress` accepts), and `to == sender`.

- [ ] **Step 1: Write the failing tests.** `TestCoreImportsNoNodePackage`: `go list -deps ./mobile/core ./mobile/bind` (non-test) contains none of the forbidden import paths of Global Constraints. `TestHashAndLB`, `TestKeyIDEqualsPubKeyToAddress` (both slots, random keys of the default lengths; equal to `common.PubKeyToAddress(...).ByteValue`), `TestIdentityAddressEqualsCommon`, `TestSigningMessageEqualsCommon` (kind `common.KindTx`), `TestRecipientRefusal` (table: `common.RecoveryBindAddress`, `RecoveryRevealAddress`, `RecoveryCommitAddress`, `KeyRegisterAddress`, `common.GetDelegatedAccountAddress(1|255|256|511|513|1000)`, zero, self refused; a random address allowed; each agrees with `common.IsRecoveryAddress` / `account.IntDelegatedAccountFromAddress`), `TestParseAmount` (equal to `common.ParseUnits(text, 8)` for: `"1"`, `"0.00000001"`, `"92233720368.54775807"`, and errors for `"1.123456789"`, `"1e3"`, `"-1"`, `"1,5"`, `""`, `"92233720368.54775808"`, `" 1"`), `TestFormatAmount` (`150000000`->`"1.5"`, `1`->`"0.00000001"`, `0`->`"0"`), `TestNewNetworkRefusals`.
- [ ] **Step 2: Run** `go test ./mobile/core/ -count=1` - Expected: FAIL (package does not compile: undefined).
- [ ] **Step 3: Implement** the four files. Use the repository's `crypto/blake2b` as `common` does.
- [ ] **Step 4: Run** `go test ./mobile/core/ -count=1` - Expected: `ok`.
- [ ] **Step 5: Commit** `mobile/core` as `MW-1 Mobile core: encodings, addresses, amounts`.

### Task 2: Phrase, keys, identity, recovery commitment

**Files:**
- Create: `mobile/core/phrase.go`, `mobile/core/wallet.go`
- Test: `mobile/core/parity_wallet_test.go`

**Interfaces - Consumes:** Task 1. **Produces:**
```go
func NewPhrase() ([]byte, error)                    // 24 words
func SeedFromPhrase(phrase []byte) ([]byte, error)  // normalises case and whitespace; 24 words; checksum
func KeySeed(seed []byte, scheme string, primary bool) []byte
type Wallet struct{ /* unexported */ }
func OpenWallet(net *Network, phrase []byte) (*Wallet, error)
func (w *Wallet) Address() [20]byte
func (w *Wallet) KeyIDs() (primary, secondary [20]byte)
func (w *Wallet) PublicKeys() (primary, secondary []byte)
func (w *Wallet) RecoveryCommitment() ([20]byte, error)   // C_0
func (w *Wallet) Close()                                   // wipes seed and secret keys; later calls return ErrClosed
var ErrClosed error
```
Constants repeated from `wallet/mnemonic_seed.go` and `wallet/recovery.go`: HKDF salt `"qwid-wallet-v1"`, info `name ‖ 0x00 ‖ "primary"|"secondary"`, 64-byte key seed, recovery secret `H(LB("qwid-recovery-secret") ‖ ChainTag ‖ LB(seed) ‖ identity(20) ‖ u32BE(0))`, then `common.RecoveryCommitment` (read `common/recovery.go` for its two hashes and domains). Key pairs: `oqs.Signature.GenerateKeyPairFromSeed`.

Lower-casing the phrase is the one deliberate difference from `wallet.SeedFromMnemonic` (which only normalises whitespace); BIP39 English words are lower case.

- [ ] **Step 1: Write the failing tests.** `TestPhraseParity`: for 3 fixed phrases, `SeedFromPhrase` = `wallet.SeedFromMnemonic`, `KeySeed` = `wallet.DeriveKeySeed` for both default schemes and roles. `TestPhraseAsTyped`: upper case, double spaces, newlines and leading/trailing space give the same seed. `TestPhraseRefusals`: 23 words, 25 words, a non-list word, a valid-word phrase with a bad checksum; each error text contains none of the phrase's words. `TestWalletParity`: `OpenWallet` on the default schemes gives the public keys, key ids and address of the node wallet restored from the same phrase (build the node wallet the way `cmd/generateNewWallet`'s restore does; `wallet.GenerateNewAccountFromSeed`, `SetIdentityFromAccounts`), and `RecoveryCommitment()` equals `common.RecoveryCommitment(w.RecoverySecret(0))`. `TestNewPhraseRoundTrips` (24 words, passes `SeedFromPhrase`, two calls differ). `TestCloseWipes` (after `Close`, `RecoveryCommitment` returns `ErrClosed`).
- [ ] **Step 2: Run** `go test ./mobile/core/ -run 'Phrase|Wallet|Close' -count=1` - Expected: FAIL (undefined).
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./mobile/core/ -count=1` - Expected: `ok`.
- [ ] **Step 5: Commit** `MW-2 Mobile core: phrase, keys, identity, recovery commitment`.

### Task 3: Transfer and opening - bytes, hash, gas, signature

**Files:**
- Create: `mobile/core/tx.go`
- Test: `mobile/core/parity_tx_test.go`

**Interfaces - Consumes:** Tasks 1-2. **Produces:**
```go
type Tx struct{ Bytes []byte; Hash [32]byte; Gas, Fee int64; Height int64 }
func (w *Wallet) Transfer(to [20]byte, amount, gasPrice, height, sendingTime, nonce int64) (*Tx, error)
func (w *Wallet) Opening(gasPrice, height, sendingTime, nonce int64) (*Tx, error)
var ErrSigningPaused error   // not used by Opening
```
Layout to reproduce (read, do not import): `TxParam.GetBytes` and `TxData.GetBytes` (`transactionsDefinition/baseTransaction.go`, `tx.go` - note the "omit the tail when all zero" rule and the flag byte of every address in signed bytes), `GetBytesWithoutSignature`, `hashPreimage`, `GetBytes` (`transaction.go:321-411`), `MinGasUsage` (30,000 + 100 x (OptData + key bytes)), `wallet.Sign` (`wallet/wallet.go:1990`: slot byte, then the liboqs signature over `SigningMessage("QWID-tx-v1", hash)`). The signer is the live slot (primary unless `PrimaryPaused`). Opening: recipient the recovery commit address, amount 0, key = live slot's key with `MainAddress` = sender, OptData = partner id (20) ‖ C (20); when the primary is paused the key is the secondary's, the partner the primary's id, and OptData is the partner alone. `Fee = Gas x gasPrice` (refuse overflow). Refusals: `RecipientRefusal`, `amount <= 0`, `gasPrice` outside 1..`MaxGasPrice`, `height < 0`, nonce outside 0..64999.

- [ ] **Step 1: Write the failing tests.** `TestTransferParity`: table over 2 phrases x amounts {1, 150000000, 9223372036854775807-fee excluded} x 2 recipients x gas price {1, 10, 100000}: build the node's `transactionsDefinition.Transaction` with the same fields (`GasUsage = tx.GasUsageEstimate()`), `CalcHashAndSet`; core `Hash`, `Gas`, `Fee` (`CalcFee`) and `Bytes` with the signature field replaced are equal to the node's; the core's signature verifies through the node's decode + `wallet.Verify` (decode `Tx.Bytes` with the node's transaction decoder, check `HashMatchesBody` and the signature under the wallet's public key). `TestOpeningParity`: against `keyactions.AccountOpening` for an unopened account without policy, primary live (OptData 40 bytes) and primary paused (20 bytes). `TestTransferRefusals` (each refusal above; `ErrSigningPaused` never returned while a live slot exists). `TestClosedWalletSignsNothing`.
- [ ] **Step 2: Run** `go test ./mobile/core/ -run 'Transfer|Opening|Closed' -count=1` - Expected: FAIL (undefined).
- [ ] **Step 3: Implement** `tx.go`.
- [ ] **Step 4: Run** `go test ./mobile/core/ -count=1` and `go vet ./mobile/...` - Expected: `ok`, no output.
- [ ] **Step 5: Commit** `MW-3 Mobile core: transfer and opening, parity with the node`.

### Task 4: Vectors, self-test, gomobile surface, desktop tool

**Files:**
- Create: `mobile/core/vectors.go` (embed), `mobile/core/testdata/vectors.json`, `mobile/core/selftest.go`, `mobile/bind/bind.go`, `mobile/cmd/qwidcore/main.go`
- Modify: `go.mod`, `go.sum` (`golang.org/x/mobile`)
- Test: `mobile/core/vectors_test.go`, `mobile/bind/bind_test.go`

**Interfaces - Produces** (package `qwidmobile`, gomobile-safe types only):
```go
func NewNetwork(chainTagHex string, chainId int64, primaryName, secondaryName string, primaryPaused bool, maxGasPrice int64) (*Network, error)
func NewPhrase() ([]byte, error)
func CheckPhrase(phrase []byte) error
func OpenWallet(net *Network, phrase []byte) (*Wallet, error)
func (w *Wallet) Address() string                 // 40 hex
func (w *Wallet) KeyIDs() string                  // "primary,secondary" hex
func (w *Wallet) BuildTransfer(recipientHex string, amount, gasPrice, height, sendingTime, nonce int64) (*SignedTx, error)
func (w *Wallet) BuildOpening(gasPrice, height, sendingTime, nonce int64) (*SignedTx, error)
func (w *Wallet) Close()
func (t *SignedTx) Bytes() []byte ; Hash() string ; Fee() int64 ; Gas() int64 ; Height() int64
func SelfTest() error
func ParseAmount(text string) (int64, error) ; FormatAmount(units int64) string ; ValidRecipient(hex, senderHex string) string   // "" or a code
```
Every error the bind surface returns starts with a stable code and a colon (`phrase_word_count:`, `phrase_unknown_word:`, `phrase_checksum:`, `recipient_reserved:`, `recipient_self:`, `amount_format:`, `amount_range:`, `gas_price_range:`, `wallet_closed:`, `selftest_liboqs:`, `selftest_vectors:`, `network_invalid:`, `internal:`); `mobile/core` defines them as `type Code string` constants and `bind_test.go` checks each. The app translates the code and shows the rest only in a details view.

`vectors.json`: for 2 phrases and a fixed chain tag: address, key ids, C, and one transfer and one opening with fixed fields -> hash, gas, bytes with the signature blanked. Written only by `go test ./mobile/core -run TestVectors -update-mobile-vectors`. `core.SelfTest()`: `oqs.CheckLiboqsVersion` (an older or unreadable version is an error), `oqs.KnownAnswerRefusal` for both default schemes, then replays the embedded vectors. `qwidcore` (desktop, for the end-to-end run): `qwidcore address|transfer|opening -phrase-file F -chain-tag H -chain-id N ...` printing hex on stdout.

- [ ] **Step 1: Write the failing tests.** `TestVectorsMatchNode` (the vectors equal what the node packages compute - so a stale file fails), `TestSelfTestPasses`, `TestSelfTestFailsOnAlteredVector` (inject), `bind_test.go`: `OpenWallet`+`BuildTransfer` through the bind surface equals core; a bad hex recipient is an error; `Close` then `BuildTransfer` is an error.
- [ ] **Step 2: Run** `go test ./mobile/... -count=1` - Expected: FAIL (undefined / no vectors file).
- [ ] **Step 3: Implement**; generate the vectors with the update flag; `go get golang.org/x/mobile/bind`.
- [ ] **Step 4: Run** `go test ./mobile/... -count=1`, `go build ./...`, `go vet ./mobile/...` - Expected: `ok`, clean.
- [ ] **Step 5: Commit** `MW-4 Mobile core: vectors, self-test, gomobile surface, desktop tool` (named paths plus `go.mod`, `go.sum`).

### Task 5: End to end on real nodes with the core

**Files:**
- Modify: `cmd/api/e2e/run.sh`, `cmd/api/e2e/README.md` (additions)

A new section of the existing three-node script, after its transfer checks: write a fixed phrase, `qwidcore address` -> fund that address from the script's funded wallet through the API; read `/v1/accounts/{a}/keys` (unopened); `qwidcore opening` -> `POST /v1/transactions` -> wait until `/keys` shows the key in force and `recoveryCommit` or `recoveryPending` equals the core's C; `qwidcore transfer` to a second address -> confirmed; history of the wallet shows the credit, the opening and the transfer; the deposit feed credits the recipient; posting the transfer's bytes again answers 202 and still one credit.

- [ ] **Step 1: Add the checks** (each a `check` line of the script's own style) and the README section.
- [ ] **Step 2: Run** `cmd/api/e2e/run.sh` with `E2E_DIR` in the scratchpad - Expected: `0 failed`, exit 0, with the new checks listed. (About 7 minutes; it removes its containers.)
- [ ] **Step 3: Record** the run's tail in the README; **commit** `MW-5 End-to-end: phrase wallet opens itself and sends through the API`.

If Docker cannot run here, record the task as NOT run in the README and the final report - never as passed.

### Task 6: Toolchain, Android library, Flutter plugin and app shell

**Files:**
- Create: `mobile/build/setup.sh` (Flutter stable, Android cmdline-tools, platform + build-tools + NDK, `gomobile` into `~/mobile-sdk`), `mobile/build/liboqs-android.sh` (liboqs 0.13.0 at the pinned commit, static, per ABI `arm64-v8a`, `armeabi-v7a`, `x86_64`, `-DOQS_BUILD_ONLY_LIB=ON`, KEMs off, signature algorithms limited to `oqs.ProtocolSchemes`), `mobile/build/bind-android.sh` (`gomobile bind -target=android -androidapi 26` with `CGO_CFLAGS/LDFLAGS` per ABI -> `mobile/app/android/libs/qwidmobile.aar`), `mobile/build/bind-ios.sh` (same for iOS; documented as unverified here), `mobile/build/README.md`
- Create: `mobile/app/` (Flutter project `qwidchain`, application id `org.qwid.qwidchain` - builder's placeholder, an owner item), `mobile/app/android/.../QwidCorePlugin.kt` (sets `HOME` to `context.filesDir` with `Os.setenv` BEFORE the first reference to the Go library, then a method channel `qwidchain/core`), `mobile/app/lib/core/qwid_core.dart` (typed Dart wrapper of the channel), `mobile/app/lib/api/api_client.dart`, `mobile/app/lib/api/models.dart`, `mobile/app/lib/storage/secret_store.dart`, `mobile/app/lib/storage/app_store.dart`
- Test: `mobile/app/test/api_client_test.dart`, `mobile/app/test/network_guard_test.dart`

**Interfaces - Produces (Dart):**
```dart
abstract class QwidCore { Future<void> selfTest(); Future<void> setNetwork(NetworkInfo n);
  Future<Uint8List> newPhrase(); Future<void> checkPhrase(Uint8List p);
  Future<WalletInfo> openWallet(Uint8List phrase);   // address, primaryKeyId, secondaryKeyId
  Future<SignedTx> buildTransfer({required String to, required int amount, required int gasPrice, required int height, required int sendingTime, required int nonce});
  Future<SignedTx> buildOpening({required int gasPrice, required int height, required int sendingTime, required int nonce});
  Future<void> closeWallet(); }
class SignedTx { final Uint8List bytes; final String hash; final int fee; final int gas; final int height; }
class ApiClient { ApiClient(Uri base, {http.Client? client});
  Future<NetworkInfo> network(); Future<AccountInfo> account(String a); Future<KeyState> keys(String a, List<String> keyIds);
  Future<HistoryPage> history(String a, {String? cursor}); Future<SubmitResult> submit(Uint8List bytes); Future<TxStatus?> status(String hash); }
sealed class SubmitResult {}  // Accepted | Refused(reason, message) | Busy(retryAfter) | Unknown
class NetworkGuard { Future<NetworkInfo> check(); }   // throws OtherNetwork when the chain tag differs from the stored one
abstract class SecretStore { Future<void> savePhrase(Uint8List p); Future<Uint8List> readPhrase(); Future<bool> hasPhrase(); Future<void> delete(); }
```
`ApiClient` field names and codes come from `docs/api-v1.md`; amounts arrive as decimal strings and are parsed to `int` base units. Mapping: 202 -> `Accepted`; 400/413/422 with a `reason` -> `Refused`; 429 -> `Busy(Retry-After)`; timeout, socket error, 5xx, `outcome_unknown` -> `Unknown`; status 404 -> `null`. Base URL must be `https://` unless a debug build and host `localhost`/`10.0.2.2`. `SecretStore` implementation: `flutter_secure_storage` with Android `encryptedSharedPreferences` + biometric/passcode gate through `local_auth` before every read; iOS accessibility `unlocked_this_device`.

- [ ] **Step 1: Write the scripts; run** `mobile/build/setup.sh` then `liboqs-android.sh` and `bind-android.sh` - Expected: `mobile/app/android/libs/qwidmobile.aar` exists and `unzip -l` shows `jni/arm64-v8a/libgojni.so`, `jni/x86_64/libgojni.so`.
- [ ] **Step 2: Write the failing Dart tests.** `api_client_test.dart` with `MockClient`: each mapping above; a non-https base refused in release mode; `network()` parses the reference's example including absent `maxGasPrice`. `network_guard_test.dart`: first run stores the tag; `otherNetworkBlocksSigning` - a later different tag throws `OtherNetwork` on every call, and the stored tag is unchanged.
- [ ] **Step 3: Run** `flutter test` in `mobile/app` - Expected: FAIL (classes undefined).
- [ ] **Step 4: Implement** the plugin, wrapper, client, stores.
- [ ] **Step 5: Run** `flutter test` and `flutter analyze` - Expected: all pass, no issues. **Run** `flutter build apk --debug` - Expected: `app-debug.apk` built.
- [ ] **Step 6: Commit** `MW-6 QWIDChain: toolchain scripts, Android core plugin, API client` (the `.aar` and liboqs build output are git-ignored through `mobile/.gitignore`).

### Task 7: Send planner and send tracker (pure Dart)

**Files:**
- Create: `mobile/app/lib/wallet/send_planner.dart`, `mobile/app/lib/wallet/send_tracker.dart`, `mobile/app/lib/wallet/pending_store.dart`
- Test: `mobile/app/test/send_planner_test.dart`, `mobile/app/test/send_tracker_test.dart`

**Interfaces - Produces:**
```dart
sealed class SendPlan {}   // Send | OpenThenSend(openingFee) | CannotSend(reason) | TryAgain
SendPlan planSend({required NetworkInfo net, required AccountInfo acct, required KeyState? keys,
                   required WalletInfo wallet, required int amount, required int fee, required int openingFee,
                   required PendingOpening? opening});
enum SendState { sending, pending, confirmed, finalized, refused, expired }
class PendingSend { String hash; Uint8List bytes; int height; int amount; String to; SendState state; bool everUnanswered; String? reason; int confirmations; }
class SendTracker { SendTracker(ApiClient api, PendingStore store, {Clock clock});
  Future<PendingSend> start(SignedTx tx, {required String to, required int amount});  // stores BEFORE the first post
  Future<void> tick(int nodeHeight);       // one round for every unresolved send
  bool blocksNewSendTo(String to, int amount); }
```
Rules (spec "Opening the account", "Sending and the unknown outcome rule"): `keys == null` (503 / parse error) -> `TryAgain`; one of our key ids in `boundElsewhere` -> `CannotSend`; policy or pending policy -> `CannotSend`; no key in force and no commitments -> `OpenThenSend` unless an opening is pending (then `TryAgain`); live slot's key of ours in force -> `Send`; otherwise `CannotSend`; `amount + fee (+ openingFee) > balance` -> `CannotSend("insufficient")`. Tracker: `Accepted` -> pending; `Refused` with `everUnanswered == false` -> refused; `Refused` with `everUnanswered == true` -> stays unresolved (polled); `Unknown` -> `everUnanswered = true`, repost the SAME bytes after 5 s doubling to 120 s; `Busy` -> wait `Retry-After`; status `null` after acceptance -> repost same bytes; `nodeHeight > height + 8768` and status `null` -> expired; `final` -> finalized. A pending opening is a `PendingSend` with `to` = the commit address, same rules.

- [ ] **Step 1: Write the failing tests** with a fake `ApiClient` and fake clock: `keysUnavailablePlansNothing`, `unopenedPlansOpening`, `pendingOpeningPlansNoSecondOpening`, `pausedKeyCannotSend`, `policyAccountCannotSend`, `boundElsewhereCannotSend`, `insufficientForOpeningAndSend`, `storedBeforeFirstPost` (the store holds the send when the fake API's `submit` is first called), `unknownRepostsSameBytes` (bytes identical across posts, delays 5/10/20 s), `refusalOnFirstPostIsRefused`, `refusalAfterUnknownStaysUnresolved`, `notFoundAfterAcceptReposts`, `expiresOnlyPastBound` (8768 -> still pending, 8769 -> expired), `busyHonoursRetryAfter`, `blocksNewSendWhileUnresolved`.
- [ ] **Step 2: Run** `flutter test test/send_planner_test.dart test/send_tracker_test.dart` - Expected: FAIL (undefined).
- [ ] **Step 3: Implement.** `PendingStore` persists JSON in app storage (bytes as base64); it holds no secret.
- [ ] **Step 4: Run** `flutter test` and `flutter analyze` - Expected: pass, clean.
- [ ] **Step 5: Commit** `MW-7 QWIDChain: send planner and tracker`.

### Task 8: Screens

**Files:**
- Create: `mobile/app/l10n.yaml`, `mobile/app/lib/l10n/app_en.arb`, `mobile/app/lib/l10n/error_texts.dart` (`String coreErrorText(AppLocalizations l, String code)`, `String refusalText(AppLocalizations l, String reason)`)
- Create: `mobile/app/lib/main.dart`, `lib/app.dart`, `lib/theme.dart`, `lib/screens/{welcome,create_phrase,confirm_phrase,restore,unlock,home,receive,send,confirm_send,tx_detail,history,settings}.dart`, `lib/wallet/session.dart`
- Test: `mobile/app/test/screens/{onboarding,send_flow,home}_test.dart`, `mobile/app/test/l10n_test.dart`

**Interfaces - Consumes:** `QwidCore`, `ApiClient`, `NetworkGuard`, `SecretStore`, `planSend`, `SendTracker`. **Produces:** `Session` (holds `WalletInfo`, closes the Go wallet on lock and after 2 minutes in background).

Behaviour (spec "mobile/app"): the phrase is shown once on a screen with the secure flag (Android `FLAG_SECURE`), then three randomly chosen word positions are typed back; restore takes 24 words with word-list completion; start-up runs `selfTest()` and `NetworkGuard.check()` before anything can be signed, and a failure of either shows a blocking screen with the reason; send shows fee and total (and the activation fee when `OpenThenSend`) before the biometric confirmation; after an opening is accepted the screen waits until `/keys` shows the key, then signs the transfer; status polls every 10 s only while the app is in front; settings: show phrase (after biometrics), API address, delete wallet (typed confirmation).

- [ ] **Step 1: Write the failing widget tests** with fakes: onboarding create (wrong word typed back -> cannot continue; right words -> home with the address), restore with a bad phrase shows the core's error, send flow for `Send`, `OpenThenSend` (two fees shown; the transfer is built only after keys show in force), `CannotSend` (no confirm button), self-test failure blocks the app, other-network blocks the app. `l10n_test.dart`: `noLiteralTextInScreens` (no file under `lib/screens/` matches `Text\(\s*['"]` or `(labelText|hintText|title|tooltip):\s*['"]`), `everyRefusalReasonHasText` (the eight API reasons of `docs/api-v1.md` and every core error code map to a non-generic text), `unknownCodeGetsGenericText`, and the app built with a second, test-only locale file shows that locale's welcome title.
- [ ] **Step 2: Run** `flutter test` - Expected: the new tests FAIL.
- [ ] **Step 3: Implement** the screens.
- [ ] **Step 4: Run** `flutter test`, `flutter analyze`, `flutter build apk --debug` - Expected: pass, clean, APK built.
- [ ] **Step 5: Commit** `MW-8 QWIDChain: screens`.

### Task 9: On-device check, documentation

**Files:**
- Create: `mobile/app/integration_test/core_test.dart`, `docs/mobile-wallet.md`
- Modify: `CLAUDE.md` (a "Mobile wallet" run/build line and a Core Packages row), `mobile/build/README.md`

- [ ] **Step 1: Write** the integration test: on a device, `selfTest()` passes; a fixed phrase and the vectors' chain tag give the vectors' address; `buildTransfer` with the vectors' fields gives the vectors' hash. (This is what proves the Android `HOME` step and liboqs on the phone.)
- [ ] **Step 2: Run** it on an Android emulator (`x86_64` image, `flutter test integration_test`) - Expected: pass. If no emulator can run here (no KVM), run nothing, and write in `docs/mobile-wallet.md` and the final report that the on-device check is NOT done and how the owner runs it on a phone (`flutter test integration_test -d <device>`). If it runs and the `HOME` step fails, stop: that is the spec's owner decision (a change in `logger`).
- [ ] **Step 3: Manual run** against the local testnet API (`adb reverse tcp:8091 tcp:8091`, base `http://localhost:8091` in a debug build), if a device or emulator exists: create a wallet, see balance 0 and the address; record what was and was not exercised.
- [ ] **Step 4: Write** `docs/mobile-wallet.md` (what the app does, build for Android, build for iOS on a Mac - marked unverified, the three owner items, known limits from the spec) and the `CLAUDE.md` lines.
- [ ] **Step 5: Run** `go test ./mobile/... ./cmd/api/... -count=1`, `go build ./...`, `flutter test`, `flutter analyze` - Expected: all pass. **Commit** `MW-9 QWIDChain: on-device check and documentation`.
