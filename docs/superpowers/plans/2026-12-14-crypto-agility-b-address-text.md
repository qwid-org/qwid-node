# Address text `qwd2…` (crypto-agility part B) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Every place a person reads or types a QWID address shows and accepts the checksummed text form `qwd2…` (42 characters) instead of 40 bare hex digits; key ids read `qwdkey2…` (45 characters).

**Architecture:** One encoder/parser in package `common` and its byte-for-byte mirror in `mobile/core` (parity test, shared vectors). Text exists only at the edges: HTTP handlers, CLI output and input, the Qt views, the phone app. Chain bytes, RPC payloads, database keys and stored files are untouched, so there is no consensus change and no new genesis. Each front end converts in its Go handlers; pages and the Flutter app pass the text through and never compute a checksum themselves (the app asks its Go core).

**Tech Stack:** Go (node packages, `cmd/*`, `mobile/core`, gomobile bind), JavaScript in the served pages (display and pass-through only), Dart/Flutter (`mobile/app`).

**Spec:** `docs/superpowers/specs/2026-12-14-crypto-agility-design.md`, section "Part B - address text (no consensus change)". Part A (protocol 3G-1) is merged in `dev`; this plan starts from `dev`.

## Global Constraints

- **No consensus change.** `common.ProtocolVersion`, the protocol digests, `docs/chain-tag-vectors.md`, transaction bytes, RPC payloads and database keys do not change. `go test ./genesis` must stay green without touching a pin.
- **Form:** `"qwd"` ‖ V ‖ D ‖ C over bech32's alphabet `qpzry9x8gf2tvdw0s3jn54khce6mua7l`, lowercase. V is the one character `2` (alphabet value 10). D is the 20 bytes in 5-bit groups, 32 characters (160 bits, no padding bits). C is the 6-character bech32m checksum (constant `0x2bc830a3`) computed with human-readable part `qwd` over the 33 values of V ‖ D. 42 characters. There is no `1` separator.
- **Key ids:** the same with human-readable part `qwdkey`: `"qwdkey"` ‖ `2` ‖ D ‖ C, 45 characters.
- **Reading:** all-uppercase is read as lowercase; mixed case, a wrong length, a character outside the alphabet, a version other than `2`, or a wrong checksum is refused. A parser decides by length first (42 address, 45 key id), then the prefix.
- **Hex:** `0x` or `0X` followed by exactly 40 hex digits of any case is accepted wherever an address is typed (no EIP-55 check). **Bare 40 hex digits are refused in wallets and in `cmd/api`**; only the explorer's search and CLI flags of development tools accept them (stated per task).
- **Input is trimmed** of leading and trailing ASCII whitespace before it is judged; nothing else is stripped.
- **Stored text stays hex:** `genesis.json`, `users.json`, wallet files, the saleBot store and journal, the API's SQLite index, the app's stored wallet record (its key stays the hex address). Node log lines stay hex.
- **Every reply field holding an account address** carries the text form, and a sibling `<field>Hex` carries the 40 hex digits (`address` / `addressHex`, `sender` / `senderHex`, …). A key id field carries `qwdkey2…` with `<field>Hex` beside it. An empty address stays `""` in both.
- `mobile/core` non-test files import no node package except `crypto/oqs` and `crypto/blake2b`.
- App UI text lives in `mobile/app/lib/l10n/app_en.arb` (English only); errors reach the UI as codes.
- Commits `AT-<n> <summary>`, on branch `feat/address-text`, each ending with the session's `Co-Authored-By` line. Never `git add -A` (untracked audit files): `git add -u` plus the new paths by name. No push, no merge without the owner's word.
- Go: `unset GOROOT; export PATH=/usr/local/go/bin:$PATH`. Flutter: `. mobile/build/env.sh`. Device tests use their own emulator (port 5580) and their own API port - never the owner's `emulator-5554`, API on 8091 or node.

## Review Focus

1. **A pasted address with noise:** a trailing newline or spaces (trimmed, accepted); a `qwd2…` with one wrong character, two swapped characters, or one character dropped (refused with a checksum or length message, never sent). Test in task 1 (exhaustive single substitution on one address; transposition of every adjacent pair).
2. **A key id used as a recipient, and an address used as a key id:** `qwdkey2…` in a recipient field is refused naming the reason; `qwd2…` in a `keyId` parameter likewise. Tasks 1 and 3.
3. **The old habit:** bare 40 hex digits typed or pasted into a wallet. Refused with a message that says to prefix `0x` or use the `qwd2…` form - never silently accepted, never a generic "invalid". Tasks 1, 4, 5, 9.
4. **A text address of a later version** (`qwd3…`, or any other version character with a valid checksum for that string): refused as "made by a newer version", distinct from a checksum failure. Task 1.
5. **QR codes:** an all-uppercase `QWD2…` (alphanumeric QR mode), a QR made by an app build of before this change (40 bare hex digits), and a `0x…` QR. The first and third are accepted by the app's scanner; the second gets the task-3 message. Task 9.
6. **The sale page:** the Buy QWD flow shows the recipient as `qwd2…` and hands the Ethereum contract exactly the same 20 bytes as before (`recipientHex`). A purchase made with the page must name the bytes of the address shown. Task 4.

---

### Task 1: the codec in `common`

**Files:**
- Create: `common/addrtext.go`, `common/addrtext_test.go`, `common/testdata/addrtext_vectors.json` (written by the test with `-update-addrtext-vectors`)

**Interfaces:**
- Produces:
  - `const AddressTextLen = 42`, `KeyIDTextLen = 45`, `AddressTextVersion = '2'`
  - `func AddressText(a [AddressLength]byte) string`
  - `func (a Address) Text() string` (the same, for an `Address`)
  - `func KeyIDText(id [AddressLength]byte) string`
  - `func ParseAddressText(s string) ([AddressLength]byte, error)` - the `qwd…` form only
  - `func ParseKeyIDText(s string) ([AddressLength]byte, error)` - the `qwdkey…` form only
  - `func ParseAddressInput(s string) ([AddressLength]byte, error)` - trims; `qwd…` or `0x` + 40 hex
  - `func ParseKeyIDInput(s string) ([AddressLength]byte, error)` - trims; `qwdkey…` or `0x` + 40 hex
  - `func ParseAddressAny(s string) ([AddressLength]byte, error)` - `ParseAddressInput` plus bare 40 hex (explorer search, development CLI flags only)
  - errors, matched with `errors.Is`: `ErrAddressBareHex`, `ErrAddressIsKeyID`, `ErrKeyIDIsAddress`, `ErrAddressChecksum`, `ErrAddressVersion`, `ErrAddressForm` (length, alphabet, mixed case, anything else). Messages, exact: bare hex - `an address is written qwd2… (42 characters); to give 40 hex digits put 0x in front`; key id - `this is a key id (qwdkey…), not an address`; checksum - `the address has a mistyped character (its checksum does not match)`; version - `this address was made by a newer version of QWID`.

- [ ] **Step 1: Write the failing tests** in `common/addrtext_test.go`:
  - `TestAddressTextShape`: for the zero address, `0xff…ff` and a pseudo-random address: 42 characters, prefix `qwd2`, only alphabet characters, `ParseAddressText` returns the bytes; `KeyIDText` gives 45 characters with prefix `qwdkey2` and round-trips; `AddressText(a) != KeyIDText(a)[3:]`.
  - `TestAddressTextIsBech32mWithoutSeparator`: a reference bech32m verifier written in the test file from BIP-350 (polymod, hrp expansion, constant `0x2bc830a3`) first accepts the BIP-350 valid vector `a1lqfn3a` and `abcdef1l7aum6echk45nj3s0wdvt2fg8x9yrzpqzd3ryx` and rejects `a1lqfn3q`; then for 100 addresses `"qwd" + "1" + AddressText(a)[3:]` verifies under it with hrp `qwd`, and `"qwdkey" + "1" + KeyIDText(a)[6:]` with hrp `qwdkey`.
  - `TestAddressTextDetectsMistakes`: on one address, every single-character substitution (42 positions x 31 other alphabet characters) and every transposition of two different adjacent characters is refused; one character dropped or added is `ErrAddressForm`.
  - `TestAddressTextCase`: all-uppercase parses to the same bytes; one uppercase letter in a lowercase text is `ErrAddressForm`.
  - `TestAddressTextVersion`: the text re-encoded with version character `3` and its own valid checksum is `ErrAddressVersion`; with a broken checksum it is `ErrAddressChecksum`.
  - `TestParseAddressInput`: accepts `"  qwd2…\n"`, `0x` + lower, `0X` + mixed-case hex; bare 40 hex is `ErrAddressBareHex`; a key id text is `ErrAddressIsKeyID`; `0x` + 39 or 41 digits, `0x` + a non-hex digit, the empty string are `ErrAddressForm`. `ParseKeyIDInput` mirrors it (`ErrKeyIDIsAddress` for an address text). `ParseAddressAny` accepts bare hex and nothing else new.
  - `TestAddressTextVectors`: reads `common/testdata/addrtext_vectors.json` (`{"addresses":[{"hex","text","keyId"}], "refused":[{"text","error"}]}`, 16 addresses including zero and all-ones, 12 refused texts covering every error) and checks every entry; with `-update-addrtext-vectors` it writes the file instead.
- [ ] **Step 2: Run** `go test ./common -run 'AddressText|ParseAddressInput' -count=1` - Expected: FAIL to build (`undefined: AddressText`).
- [ ] **Step 3: Implement** `common/addrtext.go`: the polymod over 5-bit values with generators `0x3b6a57b2, 0x26508e6d, 0x1ea119fa, 0x3d4233dd, 0x2a1462b3`, hrp expansion (high bits, 0, low bits), 20 bytes to 32 groups big-endian, checksum = polymod(hrp expansion ‖ data ‖ six zeros) XOR `0x2bc830a3`. Parsing order: trim (inputs only) → case rule → length → prefix → alphabet → checksum → version (so a later version with a valid checksum is told apart from a typo).
- [ ] **Step 4: Generate the vectors** `go test ./common -run TestAddressTextVectors -update-addrtext-vectors -count=1`, then run `go test ./common -count=1` - Expected: PASS.
- [ ] **Step 5: Commit** `AT-1 Address text qwd2…: codec, vectors`.

### Task 2: the mirror in `mobile/core`

**Files:**
- Create: `mobile/core/addrtext.go`, `mobile/core/addrtext_test.go`
- Modify: `mobile/core/address.go` (`ParseAddress`), `mobile/core/encoding.go` (codes), `mobile/bind/bind.go`, `mobile/cmd/qwidcore/main.go`, `mobile/core/testdata/vectors.json` (by the package's generator), `mobile/core/selftest.go`

**Interfaces:**
- Consumes: task 1's functions (tests only) and `common/testdata/addrtext_vectors.json`.
- Produces:
  - `core.AddressText(a [20]byte) string`, `core.KeyIDText(id [20]byte) string`
  - `core.ParseAddress(text string) ([20]byte, error)` now reads `qwd…` or `0x…` (trimmed) with codes `recipient_format` (form), `address_bare_hex`, `address_checksum`, `address_key_id`, `address_version`
  - bind: `func AddressText(addressHex string) (string, error)`, `func KeyIdText(keyIdHex string) (string, error)`, `func ParseAddress(text string) (string, error)` returning the 40 hex digits; `ValidRecipient(recipientText, senderHex string) string` returns the new codes; `(*Wallet).Address()` keeps returning hex (the app's storage key) and `(*Wallet).AddressText()` is added; `BuildTransfer`, `BuildStake*` keep taking hex.
  - `qwidcore address <hex|text>` prints both forms.

- [ ] **Step 1: Failing tests** in `mobile/core/addrtext_test.go` (package `core_test`): `TestAddressTextEqualsNode` - for the 16 vector addresses and 500 random ones `core.AddressText == common.AddressText` and `core.KeyIDText == common.KeyIDText`; `TestParseAddressEqualsNode` - every `refused` vector gives the mapped code and the node gives the mapped error; every accepted input form parses to the same bytes; `TestSelfTestCoversAddressText` - the self test fails when the built-in address vector is altered (it carries two vectors copied from the node's file).
- [ ] **Step 2: Run** `go test ./mobile/core -run 'AddressText|ParseAddress' -count=1` - Expected: FAIL to build.
- [ ] **Step 3: Implement**; no node import in non-test files (`TestCoreImportsNoNodePackage` must stay green). Regenerate `vectors.json` with `-update-mobile-vectors`.
- [ ] **Step 4: Run** `go test ./mobile/... -count=1` and `go run ./mobile/cmd/qwidcore selftest` - Expected: PASS, `SELFTEST ok`.
- [ ] **Step 5: Commit** `AT-2 Phone core: address text, parity with the node`.

### Task 3: `cmd/api`

**Files:**
- Modify: `cmd/api/httpapi/accounts.go` (`parseAddress`, `addressOf`, `zeroIsEmpty`, `addressList`, the reply builders), `transactions.go`, `staking.go`, `deposits.go`, `server.go`; `cmd/api/httpapi/*_test.go`; `cmd/api/e2e/tool/main.go` and `cmd/api/e2e/run.sh` (read the `…Hex` fields where they compare bytes); `docs/api-v1.md`

**Interfaces:**
- Consumes: `common.ParseAddressInput`, `ParseKeyIDInput`, `AddressText`, `KeyIDText`.
- Produces (the `/v1` contract): path and query addresses accept `qwd…` or `0x…`; a bare-hex address answers 400 `bad_request` with task 1's bare-hex message; `keyId` query values accept `qwdkey…` or `0x…`; POST bodies naming addresses (the deposit query) likewise. Replies: `address`/`addressHex`, `sender`/`senderHex`, `recipient`/`recipientHex`, `operator`/`operatorHex`, `refersTo`/`refersToHex`, `spareCommit`…: text and hex siblings; `keyId`/`keyIdHex`, `boundElsewhere` (text list) with `boundElsewhereHex`. Deposit cursors and the index schema do not change.

- [ ] **Step 1: Failing tests:** `TestAddressesInRepliesAreText` (each route's reply: the text field matches `^qwd2[qpzry9x8gf2tvdw0s3jn54khce6mua7l]{38}$`, the `Hex` sibling is the old value, and the two name the same bytes); `TestAddressInputForms` (path with `qwd…`, with `0x…`, with uppercase text: 200; bare hex: 400 with the message; a key id text in the path: 400; a wrong checksum: 400); `TestKeyIdQueryForms`; update the existing tests' expectations.
- [ ] **Step 2: Run** `go test ./cmd/api/... -count=1` - Expected: FAIL on the new tests.
- [ ] **Step 3: Implement** with two helpers in `httpapi` - `addrFields(name string, a [20]byte) (text, hex)` applied through one `putAddress(m map[string]any, name string, a [20]byte)` - so no reply builder formats an address by hand.
- [ ] **Step 4: Run** `go test ./cmd/api/... -count=1` - Expected: PASS. Update `docs/api-v1.md` (every route's fields, the input rule, one worked example of the form).
- [ ] **Step 5: Commit** `AT-3 API: addresses as qwd2… with hex siblings`.

### Task 4: the public website (`cmd/website`)

**Files:**
- Modify: `cmd/website/handlers/*.go` (every handler that reads a recipient, delegated or token address from a request, or writes an address into a reply - find them with `grep -n "GetHex()\|hex.DecodeString" cmd/website/handlers/*.go`), `cmd/website/static/index.html` (labels, placeholders, any client-side length or hex check), `cmd/website/static/sale.js`; tests beside the handlers; `docs/website-runbook.md`

**Interfaces:**
- Consumes: task 1.
- Produces: request fields naming an address accept `qwd…` or `0x…` (bare hex: 400 with the message); replies carry the text form, and `…Hex` where a script needs bytes. The sale routes return `recipient` (text, shown) and `recipientHex` (handed to the contract and compared with the signed request). `users.json` keeps hex.

- [ ] **Step 1: Failing tests:** `TestWebsiteShowsAddressText` (`/api/account` and the registration reply: text form); `TestWebsiteSendAcceptsTextAndRefusesBareHex` (a send to `qwd…` and to `0x…` builds the same transaction bytes as the hex recipient did; bare hex is 400 with the message; a one-character typo is 400 and no node call is made - use the handlers' existing fake node); `TestSaleRecipientBytesUnchanged` (Review Focus 6: the voucher/challenge the handler signs covers the same 20 bytes for a recipient given as text as it did for hex; `recipientHex` equals them).
- [ ] **Step 2: Run** `go test ./cmd/website/... -count=1` - Expected: FAIL on the new tests.
- [ ] **Step 3: Implement.** One parse helper and one render helper in `handlers` (as task 3); `sale.js` reads `recipientHex` where it builds the contract call or compares with `'0x' + …`, and shows `recipient`.
- [ ] **Step 4: Run** `go test ./cmd/website/... -count=1` - Expected: PASS.
- [ ] **Step 5: Commit** `AT-4 Website: address text`.

### Task 5: the web UI (`cmd/webui`)

**Files:**
- Modify: `cmd/webui/handlers/*.go` (`node_views.go`'s typed replies: PEND, PUBA, PEER keep their checks and render addresses as text, key ids as `qwdkey…`), `cmd/webui/static/wallet.js` (line ~1284 strips and accepts 40 hex digits: replace by pass-through), `cmd/webui/static/index.html` (placeholders), the page tests in `cmd/webui/static/*_test.go`

**Interfaces:** as task 4, for the web UI's routes (send, stake, DEX, escrow, register key, recovery, registration-recipient preview, key info).

- [ ] **Step 1: Failing tests:** `TestWebUIShowsAddressText` (account, key info - key ids as `qwdkey…` -, pending list); `TestWebUISendAcceptsTextAndRefusesBareHex`; the existing `TestPageWritesValuesIntoMarkupOnlyEscaped` must still pass unchanged.
- [ ] **Step 2: Run** `go test ./cmd/webui/... -count=1` - Expected: FAIL on the new tests.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `go test ./cmd/webui/... -count=1` - Expected: PASS.
- [ ] **Step 5: Commit** `AT-5 Web UI: address text`.

### Task 6: the explorer (`cmd/explorer`)

**Files:**
- Modify: `cmd/explorer/handlers/*.go`, `cmd/explorer/static/app.js` (routes `#/account/<address>`, the validator and staker tables, the `/^0+$/` test on a pending operator - compare with the `Hex` sibling or an empty text), tests

**Interfaces:**
- Produces: `/api/account?address=` and `/api/search?q=` accept `qwd…`, `0x…` and bare hex (`common.ParseAddressAny`: the explorer is read-only, old links keep working); replies carry the text form in the fields the page shows and `…Hex` siblings; a contract's page shows both forms.

- [ ] **Step 1: Failing tests:** `TestExplorerAccountByEveryForm` (the three forms return the same account; the reply's `address` is text); `TestExplorerSearchFindsTextAddress`; `TestExplorerRefusesMistypedText` (a wrong checksum is 400 with the checksum message, not "not found").
- [ ] **Step 2-4:** run (FAIL), implement, `go test ./cmd/explorer/... -count=1` (PASS).
- [ ] **Step 5: Commit** `AT-6 Explorer: address text`.

### Task 7: the Qt wallet (`cmd/gui`)

**Files:**
- Modify: `cmd/gui/**/*.go` where an address is shown or read (`grep -n "GetHex()\|hex.DecodeString" -r cmd/gui`)

- [ ] **Step 1:** route every address input through `common.ParseAddressInput` and every address shown through `common.AddressText` (key ids `KeyIDText`); a refusal shows the error's text in the view's existing error label.
- [ ] **Step 2: Build** `go build ./cmd/gui/...` (Qt5 is installed on the build machine; CI does not compile it) - Expected: builds. If a view has logic worth a test that does not need Qt (a pure helper), add it; otherwise ledger `Task 7: Qt views changed by reading, built, not exercised`.
- [ ] **Step 3: Commit** `AT-7 Qt wallet: address text`.

### Task 8: command-line tools, saleBot output, wallet notices

**Files:**
- Modify: `cmd/generateNewWallet/main.go`, `cmd/genesisTool/*.go` (`keys` prints `address (text)` beside the hex `account` the config needs - the JSON it writes keeps hex), `cmd/recoverKey/*.go`, `cmd/resetWallet/*.go`, `cmd/sendingTransaction/main.go`, `cmd/registerPubKey/main.go`, `cmd/saleBot` (operator-facing output and the `attest`/`void-status` commands; the store keeps hex), `wallet/identityMigration.go` (`AddressMigration.Notice()` prints both forms of the old and new address), `recoveryplan` and `keyactions` texts that print an address for a person

**Interfaces:**
- Rule: a tool PRINTS `qwd2… (0x<hex>)` for an address a person will copy; a tool READS a flag or argument with `common.ParseAddressAny` (bare hex allowed here: scripts and the genesis file hand hex around) except `cmd/sendingTransaction`'s recipient, which is a wallet input (`ParseAddressInput`).

- [ ] **Step 1: Failing tests:** `wallet`: `TestAddressMigrationNoticeShowsBothForms`; `keyactions`/`recoveryplan`: the tests that pin a printed address expect `qwd2…`; `cmd/genesisTool`: `TestKeysFileKeepsHexAccount` (the written JSON's `account` is 40 hex, the printed line carries the text form).
- [ ] **Step 2-4:** run (FAIL), implement, `go test ./wallet ./keyactions ./recoveryplan ./cmd/... -count=1` (PASS).
- [ ] **Step 5: Commit** `AT-8 CLI tools and notices: address text`.

### Task 9: the phone app

**Files:**
- Modify: `mobile/app/android/app/src/main/kotlin/org/qwid/qwidchain/MainActivity.kt` and `mobile/app/ios/Runner/AppDelegate.swift` (three new channel methods: `addressText`, `keyIdText`, `parseAddress`), `mobile/app/lib/core/qwid_core.dart` (+ the fake core in `test/fakes.dart`), `lib/api/models.dart` and `api_client.dart` (read `address`/`addressHex` pairs; send text in paths), `lib/screens/receive.dart` (text form shown, copied and in the QR), `send.dart`, `confirm_send.dart`, `history.dart`, `tx_detail.dart`, `validators.dart`, `staking.dart`, `key_status.dart` (key ids as `qwdkey…`), `settings.dart`, the QR scanner's handler, `lib/l10n/app_en.arb` and `error_texts.dart` (codes `address_bare_hex`, `address_checksum`, `address_key_id`, `address_version`; the old "40 hex digits" text goes), tests in `mobile/app/test/`, `integration_test/device_test.dart`

**Interfaces:**
- Consumes: task 2's bind surface, task 3's API fields.
- Produces: the stored wallet record and the pending-send store keep the HEX address as their key (no migration). The QR on Receive holds the lowercase text form.

- [ ] **Step 1: Failing tests:** receive screen shows and copies `qwd2…` and its QR data equals it; send accepts a pasted text address, `0x…`, an uppercase text; refuses bare hex, a key id, a typo, a later version - each with its own message from the arb file (Review Focus 3, 4); the scanner path accepts `QWD2…` uppercase and `0x…` and refuses an old bare-hex QR with the bare-hex message (Review Focus 5); history and transaction detail show text; the l10n completeness test knows the four new codes.
- [ ] **Step 2: Run** `(. mobile/build/env.sh && cd mobile/app && flutter test)` - Expected: FAIL on the new tests.
- [ ] **Step 3: Implement.** The Dart side never computes a checksum: every conversion is a core call.
- [ ] **Step 4: Run** `flutter test && flutter analyze`; rebuild `mobile/build/bind-android.sh`; `flutter build apk --debug` - Expected: all pass. The Swift file is changed by reading (not compiled here): ledger it.
- [ ] **Step 5:** `mobile/build/device-test.sh` on its own emulator against a `cmd/api` of this branch on its own port, if a node of this protocol is running locally in the harness; otherwise ledger `Task 9: device test not run` and say so in the final message.
- [ ] **Step 6: Commit** `AT-9 Phone app: address text`.

### Task 10: end to end and documents

**Files:**
- Modify: `cmd/api/e2e/run.sh` (addresses given to the API as text in at least the phone-wallet and deposit sections; comparisons through the `Hex` siblings), `CLAUDE.md` (a section "Address text" after "Protocol 3G-1": the form, where it applies, what stays hex, the input rule), `README.md`, `docs/api-v1.md` (if anything is left), `docs/mobile-wallet.md`, `docs/sale-runbook.md` and `docs/website-runbook.md` (operators still edit hex in `users.json` and the store)

- [ ] **Step 1:** `cmd/api/e2e/run.sh` on the three-node harness - Expected: every check passes; at least one transfer is sent to a recipient given as `qwd2…` through the phone core and one deposit query names its addresses as text.
- [ ] **Step 2:** write the documents; `go test ./genesis -count=1` - Expected: PASS with no pin changed (the no-consensus-change proof).
- [ ] **Step 3:** `go test ./... -count=1`, `go vet ./...`, `go mod tidy -diff` - Expected: PASS, clean, no diff.
- [ ] **Step 4: Commit** `AT-10 Address text: end to end, documents`.

---

## After the plan

One independent review of the whole branch, one fix pass, then the owner decides on the merge into `dev`. Nothing here needs a new genesis: it can ship with the 3G-1 release or after it. Programs of before this change keep working against a node (RPC is bytes); an old phone app build stops working against a new `cmd/api` only where it reads `address` as hex - app and API ship together, as before.
