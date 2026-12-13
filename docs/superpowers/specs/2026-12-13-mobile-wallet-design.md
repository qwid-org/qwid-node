# QWIDChain - the QWID mobile wallet (iOS and Android) - design

Date: 2026-12-13. Status: approved by the owner (core without `common`, English only).

## Intent

Ordinary QWD holders get a wallet on their phone whose keys exist only on
that phone. Today the only wallet without an own node is the website, which
keeps the keys on the server and has no recovery phrase. The phone wallet
talks to the chain only through the public API (`cmd/api`, `docs/api-v1.md`),
which never sees a key.

Decided by the owner:

- keys only on the user's phone;
- first version: wallet (create, restore), send, receive, history;
- no change to the protocol or to existing Go code;
- the core is a NEW Go package beside the existing ones (approach 1 below),
  the screens are written once, in Flutter.

## Goals

1. Create a wallet from a fresh 24-word phrase, or restore one from a phrase.
   The same phrase gives the same address as `cmd/generateNewWallet` gives on
   the same chain (same schemes).
2. Show the address as text and QR code (receive needs nothing else).
3. Send QWD: amount, recipient, fee shown before signing, signed on the phone,
   relayed through `POST /v1/transactions`, status followed to `final`.
4. Open the account on chain by itself before the first send, with the
   recovery commitment the phrase gives.
5. History with paging, from `GET /v1/accounts/{address}/transactions`.
6. Every byte that is signed is checked, in this repository's tests, against
   what `wallet` and `transactionsDefinition` produce.

## Non-goals (first version)

Staking, DEX, tokens, contracts, escrow and multisig accounts, key recovery
(bind/reveal), key registration after a scheme change, importing a wallet
file or a website account (those have no phrase), several accounts in one
app, push notifications, fiat prices, buying QWD.

## Anti-goals

- The phrase, a seed or a secret key leaves the phone, reaches a log, a crash
  report, the clipboard without the user asking, or a screenshot.
- A second implementation of the transaction encoding that no test of the node
  repository compares with the node's.
- The wallet signs for a network other than the one its API serves, or with a
  paused scheme.
- A send whose outcome is unknown is silently sent again as a NEW transaction
  (it would pay twice).

## Constraints

- `wallet` and `transactionsDefinition` cannot be linked into a phone app: they
  import `database` (RocksDB), `account`, `pubkeys`, `core/stateDB`.
- `common` cannot be loaded in a phone app either, although it imports none of
  those: its package init (`common/const.go`) prints, loads `$HOME/.qwid/.env`
  and ends the process when the file or `DELEGATED_ACCOUNT` /
  `HEIGHT_OF_NETWORK` are missing. Under the owner's rule (no change to
  existing Go) the core therefore does NOT import `common`: it repeats the few
  pure functions it needs (below) under parity tests.
- `crypto/oqs` is used as it is. It imports `logger`, which on first use
  creates `$HOME/.qwid/logs` and ends the process if it cannot. The app gives
  it a writable HOME: on iOS HOME is the app's sandbox already; on Android the
  plugin sets `HOME` to the app's private files directory (`Os.setenv`) before
  it loads the Go library. The core calls only the non-exiting checks
  (`oqs.CheckLiboqsVersion`, `oqs.KnownAnswerRefusal`), never
  `RequireLibraryVersion` or `StopProcessOnKnownAnswerFailure`. Nothing secret
  is ever passed to a function that logs. **Fallback, the owner's decision if
  the Android HOME step proves impossible on a device:** one small change in
  `logger` (a log directory the embedding program sets before first use).
- Keys derive from the phrase through liboqs with a deterministic random
  stream (`oqs.Signature.GenerateKeyPairFromSeed`). The phone must run the
  same liboqs release (0.13.0) and the same code path, or a phrase restores
  another wallet. The known answers (`crypto/oqs/testdata/kat.json`) are
  checked at start, as every wallet front end does.
- The core holds no process-wide state of its own: chain tag, chain id and
  schemes are values of a `Network` the app builds from `/v1/network`.
- This machine builds Android only. iOS needs the owner's Mac and Apple
  developer account; store publishing needs the owner's accounts.
- The API must be reachable from the phone over HTTPS: a public host with a
  TLS proxy in front of `cmd/api` (runbook). Not part of this project.

## Approaches

1. **A new small Go package depending only on `crypto/oqs`, bound to the phone
   with gomobile (chosen; first written as "`common` and `crypto/oqs`" - the
   builder check found `common` cannot load on a phone, see Constraints).** It repeats a small part of
   `wallet` and `transactionsDefinition`; parity tests in the same repository
   compare it with them byte for byte, so a protocol change the core does not
   follow fails a test. No existing Go file changes.
2. The existing packages unchanged, RocksDB compiled for iOS and Android and
   shipped in the app. No repetition, but a heavy, fragile build for a
   database the wallet never opens.
3. Cutting `wallet` and `transactionsDefinition` loose from the database. The
   cleanest end state, but a refactor of node code, which the owner does not
   want.

Rejected earlier: a core rewritten in Dart or Kotlin (the repetition would
live where no node test guards it), and a browser app (no Keychain/Keystore).

## Parts

```
mobile/core/        Go, package core: pure functions, no I/O, no globals of its own
mobile/bind/        Go, package qwidmobile: the gomobile surface (strings, bytes, int64 only)
mobile/app/         Flutter app (Dart): screens, storage, API client
mobile/build/       scripts: liboqs for Android/iOS, gomobile bind, parity vectors
```

### mobile/core (Go)

Imports: `crypto/oqs`, `crypto/blake2b` (the repository's), `golang.org/x/crypto/hkdf`,
`github.com/wonabru/bip39`, standard library. A test (`go list -deps`) fails
if it ever imports `common`, `database`, `account`, `wallet`,
`transactionsDefinition`, `pubkeys`, `tcpip`, `keyactions` or `rpc/...`.

What it does, each with the function of the node it must equal:

| Core | Equal to |
|---|---|
| new 24-word phrase; phrase -> seed (checksum checked) | `wallet.NewMnemonic24`, `SeedFromMnemonic` |
| seed -> per-key seed (scheme name, role) | `wallet.DeriveKeySeed` |
| per-key seed -> key pair | `oqs.GenerateKeyPairFromSeed` (called, not repeated) |
| hash, length prefix `LB`, integer encodings | `common.CalcHashToByte`, `BytesToLenAndBytes`, `GetByteInt16/64` |
| key ids, identity address | `common.PubKeyToAddress`, `common.IdentityAddress` |
| recovery secret S_0 and commitment C | `wallet.RecoverySecret(0)`, `common.RecoveryCommitment` |
| transaction bytes, hash | `Transaction.GetBytesForHash` / `CalcHashAndSet`, wire bytes of `GetBytes` |
| signing message, signature with its slot byte | `common.SigningMessage("QWID-tx-v1", hash)`, `wallet.Sign` |
| declared gas of a plain transfer and of an opening | `MinGasUsage` / `GasUsageEstimate` for those two shapes (30,000; 30,000 + 100 x (OptData + key bytes)) |
| opening registration (key, partner P, C) | `keyactions.AccountOpening` for an unopened account without policy: recipient `common.RecoveryCommitAddress`, amount 0, OptData P(20) ‖ C(20) |
| recipient rules, amount text | `common.IsRecoveryAddress`, delegated-address test, `common.ParseUnits(text, 8)` |

Every row but the key pair is REPEATED in the core (a few dozen lines each)
and pinned by the parity tests. Addresses inside signed bytes carry their flag
byte (`GetBytesWithPrimary`); a 20-byte recipient is encoded as `Address.Init`
does (flag true), pinned in the vectors.

Only two transaction shapes exist in the core: a plain transfer (recipient,
amount, no OptData, no key) and an account opening. Anything else is not
buildable.

Parity tests (`mobile/core/parity_test.go`, an external test package that
imports `wallet` and `transactionsDefinition`): for fixed phrases, both scheme
slots, several amounts, recipients, heights and gas prices, the core's
address, commitment, transaction bytes, hash, declared gas and fee equal the
node packages', and a transaction signed by the core passes
`Transaction.Verify`-level signature checks of the node packages. The same
vectors are written to `mobile/build/vectors.json` and replayed on a device
(below).

### mobile/bind (Go, gomobile)

A flat API the app calls; everything is `string`, `[]byte`, `int64`, `bool`
or an error. Secret material crosses the boundary only as `[]byte` the caller
zeroes.

```
NewNetwork(chainTagHex string, chainId int64, primaryName, secondaryName string, primaryPaused bool, maxGasPrice int64) (*Network, error)
NewPhrase() ([]byte, error)
CheckPhrase(phrase []byte) error
OpenWallet(net *Network, phrase []byte) (*Wallet, error)   // derives both keys; holds them in memory
(*Wallet) Address() string
(*Wallet) KeyIDs() string                        // "primaryId,secondaryId" hex, for /keys
(*Wallet) BuildTransfer(recipientHex string, amount, gasPrice, height, sendingTime, nonce int64) (*SignedTx, error)
(*Wallet) BuildOpening(gasPrice, height, sendingTime, nonce int64) (*SignedTx, error)
(*Wallet) Close()                                // wipes keys and seed
(*SignedTx) Bytes() []byte ; Hash() string ; Fee() int64 ; Gas() int64
SelfTest() error                                 // liboqs version + known answers + vectors.json
ParseAmount(text string) (int64, error)          // common.ParseUnits(text, 8)
FormatAmount(units int64) string
ValidAddress(hex string) bool
```

`NewNetwork` refuses a scheme outside `oqs.ProtocolSchemes` and two schemes of
one public-key length. `maxGasPrice` is the API's value, or 100,000
(`common.MaxGasPrice`'s compiled bound) when the API was started without
`-genesis` and does not serve it. `BuildTransfer` refuses: the zero address,
a recovery / key-register address, EVERY delegated-account address (staking,
reward and DEX ids), the sender itself, an amount <= 0, a gas price outside
1..`maxGasPrice`. Both builders sign with the live slot's key.

### mobile/app (Flutter)

Screens: welcome (create / restore), phrase shown once with three words typed
back, restore (24 words, word-list completion), unlock, home (balance,
address, last transactions), receive (QR + copy), send (recipient by paste or
QR scan, amount, gas price under "advanced", fee and total shown, confirm
with biometrics), transaction detail (state, confirmations, hash), history
(paged), settings (show phrase after biometrics, API address, language,
delete wallet).

Languages: English only for now, built so that others can be added (owner,
2026-12-13): every text the user sees comes from a translation file
(Flutter `gen-l10n`, `lib/l10n/app_en.arb`), none is written in a screen's
code; adding a language is adding one `app_<code>.arb` file. Texts that come
from the Go core or the API reach the screen as codes the app translates
(a refusal reason, a phrase error), not as English sentences.

Storage:

- The phrase is the only secret stored. It is kept in the platform secure
  store (iOS Keychain, `WhenUnlockedThisDeviceOnly`; Android Keystore-wrapped
  key, `setUserAuthenticationRequired`), released only after device
  biometrics or the device passcode. No app password of its own, no cloud
  backup of this item.
- Keys are derived at unlock and held in memory by the Go side; `Close` on
  background after 2 minutes and on lock.
- Not secret, in app storage: address, key ids, API base URL, chain tag seen
  at first run, pending sends (below), a cache of the last history page.
- Screens showing the phrase set the platform's "secure" flag (no
  screenshots, hidden in the app switcher).

API client (all calls to one base URL, HTTPS only except `localhost` in debug
builds):

- start: `GET /v1/network` -> `NewNetwork`. If the chain tag differs from the
  one stored at first run, the app stops with "this server serves another
  network" and signs nothing.
- limits: the API allows 120 reads and 10 submissions a minute per source
  address, and phones behind one carrier share an address. A 429 is a normal
  state ("busy, retrying"), honouring `Retry-After`. Status polls: every 10 s
  while a send is pending and the app is in front, never in the background.
  Reposts of the same bytes: after 5 s, then doubling to at most 2 min.
- home: `GET /v1/accounts/{a}`, `GET /v1/accounts/{a}/transactions`.
- before a send: `GET /v1/network` (height, schemes, maxGasPrice),
  `GET /v1/accounts/{a}`, `GET /v1/accounts/{a}/keys?keyId=..&keyId=..`.
- send: `POST /v1/transactions`; then `GET /v1/transactions/{hash}`.

### Opening the account

An address receives without being opened. Before the first send the app reads
`/keys`:

- a 503 or any error: no opening, no send ("try again");
- `boundElsewhere` names one of our key ids: stop, explain, send nothing;
- no key in force and no commitments: the account is unopened. The app shows
  "Activate account" with the opening's fee, builds the opening (the live
  slot's identity key, the partner id, C from the phrase), posts it and waits
  until `/keys` shows the key in force (about two blocks), then goes on with
  the send the user asked for, which is signed only then;
- `/v1/accounts/{a}` shows a policy or a pending policy (escrow, multisig):
  the app does not send from such an account (non-goal) and says so;
- the live slot's key of ours is in force: send;
- keys or commitments exist, but the live slot's key of ours is NOT in force
  (the chain paused the scheme our registered key belongs to, or the account
  was opened elsewhere with other keys): the app shows "this wallet cannot
  send now" with the reason and sends nothing. Registering the committed
  spare is a third transaction shape, left to a later version (Known limits).

One opening per wallet is in flight at a time: its hash and height are stored
before it is posted, and no second opening is built while the first is
pending, included, or not yet past the point where it can no longer be
included (the rule the website uses: `MaxTransactionAgeBlocks +
MaxForkRewindDepth` = 8,768 blocks after its height).

### Sending and the "unknown outcome" rule

The signed bytes, hash, height and time of every send are stored BEFORE the
POST. Then:

- 202 accepted / already known: pending; poll the status.
- a refusal with a `reason` on the FIRST post of these bytes: shown in words;
  the stored send is marked refused, and the user may send again (a new
  transaction).
- a refusal that arrives on a REPOST, after an earlier post of the same bytes
  ended without an answer: the earlier post may have reached other nodes
  (`docs/api-v1.md`, "Sign a new transaction only if..."). The send stays
  unresolved - polled, not replaced - until it is confirmed or past the
  8,768-block bound.
- timeout, 5xx, `outcome_unknown`, no network: the SAME bytes are posted
  again (safe: one hash), with back-off, until the API answers; the UI shows
  "sending...". The user cannot create a replacement while one is unresolved
  for the same amount and recipient without an explicit warning.
- status `404` after acceptance: resend the same bytes (the API's rule).
- a send is dropped from "pending" as failed only when it is past 8,768
  blocks after its height and still unknown to the API.

States shown: sending, pending, confirmed (n confirmations), final, refused,
expired.

Height stamped into a transaction: `nodeHeight` from `/v1/network` read just
before signing. Nonce: random in 0..64999 as the node's wallets do.
Sending time: the phone's clock; if it differs from the HTTP `Date` of the
API's answer by more than 60 s the app warns before signing.

### Fee

Fee = gas price x declared gas, shown with the total before the user
confirms. Default gas price `defaultGasPrice` from `/v1/network`; "advanced"
lets the user raise it up to `maxGasPrice`. Balance check before signing:
amount + fee (+ the opening's fee when one is needed) <= balance.

## Build and test

- `mobile/build/liboqs.sh`: liboqs 0.13.0 (the pinned commit of CI) as a
  static library for Android arm64-v8a, armeabi-v7a, x86_64 and, on a Mac, iOS
  arm64 + simulator; only the signature schemes of `oqs.ProtocolSchemes`.
- `gomobile bind` of `mobile/bind` -> `qwidmobile.aar` / `Qwidmobile.xcframework`,
  wrapped by a small Flutter plugin (method channel).
- Go tests: parity, the import guard, refusals. Run in the repository's
  `go test ./...`.
- On-device self-test (`SelfTest`, also run by an integration test on the
  Android emulator): liboqs version, known answers, and `vectors.json` -
  phrase -> address and transaction bytes equal the vectors made on the
  desktop.
- End to end: the `cmd/api/e2e` three-node network, extended with a run of the
  core as a desktop binary: create a wallet from a phrase, fund it, open it,
  send, see history and the deposit credit.
- Flutter widget tests for the send flow's states with a fake API.

## What is left to the builder

Visual design (a dark theme matching the explorer: `#1a1a2e`, accent
`#00d4ff`), state management library, exact wording, back-off timings, the
plugin's channel names.

## Open for the owner (not blocking the plan)

1. The public HTTPS address of the API the released app points at (until
   then: a setting, default empty in debug builds).
2. Bundle id / application id and icon. The app's name is **QWIDChain**
   (owner, 2026-12-13).
3. iOS: build and test on the owner's Mac; nothing here verifies it.

## Known limits

- After a chain vote replaces a scheme, the phrase derives keys of the new
  scheme and the app cannot yet register them (non-goal): such a wallet can
  receive and show, not send, until a later version.
- While the chain has the primary scheme paused, a wallet opened with its
  primary key can receive and show, not send (its spare's registration is not
  built yet). A wallet first opened during the pause opens with the secondary
  key and carries no recovery commitment.
- `mobile/core` repeats about ten small functions of `common`; only the parity
  tests keep them equal.
- `go.mod` gains `golang.org/x/mobile` (gomobile needs it in the module that
  holds `mobile/bind`; a nested module would take the parity tests out of
  `go test ./...`).
- A wallet whose account was opened elsewhere without a recovery commitment
  stays without one (setting it later is a non-goal).
- The phone trusts its API for balances, history and the chain tag at first
  run, as a desktop wallet trusts its node. A lying API cannot move funds; it
  can show wrong balances or withhold transactions.
- A lost phone and a lost phrase lose the wallet.
