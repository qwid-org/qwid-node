# QWIDChain mobile wallet

A wallet for iOS and Android for holders of QWD: create or restore a wallet
from 24 words, receive, send, history. The keys are made on the phone and
never leave it; the app talks to a public QWID API (`cmd/api`,
docs/api-v1.md) and to nothing else.

Design: docs/superpowers/specs/2026-12-13-mobile-wallet-design.md.

## Parts

| Path | What |
|---|---|
| `mobile/core` | Go: phrase -> keys, identity address, recovery commitment, signed transfer and account opening. Imports no node package but `crypto/oqs` and `crypto/blake2b` (`TestCoreImportsNoNodePackage`): package `common` exits at start without `~/.qwid/.env`, and `wallet`/`transactionsDefinition` link RocksDB. Every function it repeats is pinned byte for byte to the node's by the `parity_*_test.go` files. |
| `mobile/bind` | The gomobile surface (`qwidmobile`): what the app calls. |
| `mobile/cmd/qwidcore` | The same core as a desktop tool (`selftest`, `address`, `opening`, `transfer`); `cmd/api/e2e/run.sh` section f drives it against three real nodes. |
| `mobile/app` | The Flutter app. `lib/wallet` holds the rules (below), `lib/screens` the screens, `lib/l10n/app_en.arb` every text. |
| `mobile/build` | Toolchain and build scripts (`mobile/build/README.md`). |

## Rules the app keeps

- **Start-up order.** The core's self-test (liboqs version, known answers of
  the two schemes, the built-in vectors) runs first, then the network check;
  a failure of either blocks the app with its reason. Nothing can be signed
  before both passed.
- **One network.** The chain tag of the first answer is stored; a server
  that later answers another tag is never signed for and the app blocks
  (`NetworkGuard`). Deleting the wallet forgets the binding.
- **https only**, except `localhost`, `127.0.0.1` and `10.0.2.2` in a debug
  build.
- **The phrase** is the only stored secret: in the iOS Keychain (this device
  only, no iCloud) or Android Keystore-encrypted storage, never in a backup,
  read only behind the phone's own biometric or passcode check. A phone
  without a screen lock stores no phrase. The keys exist in memory only while
  a send is being signed.
- **Opening.** An unopened account's first send is two transactions: the
  opening (key, the other key's id as the spare, the recovery commitment),
  then - once the API shows the key in force - the transfer. Both fees are
  shown before the lock check. When the key state cannot be read (503)
  nothing is opened and nothing is sent.
- **No double payment.** A send is recorded before its bytes leave. Bytes
  whose post got no answer may have reached the network: the SAME bytes are
  posted again (5 s doubling to 2 min) and followed by hash; a refusal that
  comes after such a post decides nothing; the payment stays unresolved until
  it is confirmed or no block can include it any more (8,768 blocks above its
  stamped height). While it is unresolved the same recipient and amount
  cannot be signed again, and its amount and fee are held back from the
  spendable balance.
- **What it does not send from:** an escrow or multisig account, an account
  opened with other keys, an account whose opening key's scheme the chain has
  paused (it can receive), a key bound to another identity. Each is said in
  words.
- **Lock.** The screens need the phone's lock check at start and after two
  minutes in the background; a lock closes whatever screen was open.

## Other languages

English only today. Every text the user sees is in
`mobile/app/lib/l10n/app_en.arb`; the core and the API hand the app codes,
never sentences (`lib/l10n/error_texts.dart`). To add a language, add
`app_<code>.arb` beside it with the same keys and rebuild. `test/l10n_test.dart`
fails on a text written into a screen, on a code of the Go core without a
text, and checks that another language's texts reach the screen.

## Build and test

```bash
mobile/build/setup.sh && mobile/build/liboqs-android.sh && mobile/build/bind-android.sh
go test ./mobile/...                      # the core, against the node's own code
. mobile/build/env.sh && cd mobile/app
flutter test && flutter analyze
flutter build apk --release --dart-define=QWID_API=https://<your API>
mobile/build/device-test.sh               # on an emulator, against cmd/api on localhost:8091
```

After a protocol change that moves the encodings, `go test ./mobile/core` fails
until the core follows; regenerate its vectors with
`go test ./mobile/core -run TestVectorsMatchNode -update-mobile-vectors` only for such a
deliberate change, then rebuild the binding.

## Not done, not verified

- **iOS**: `mobile/build/bind-ios.sh` is a sketch that was never run; the
  Swift side of the method channel (`qwidchain/core`, the calls of
  `MainActivity.kt`) is not written. Needs a Mac with Xcode.
- **Real phones**: verified on an x86-64 Android emulator only; the arm64
  build of liboqs is built but was never run.
- Restore has no word completion. No staking, DEX, tokens, escrow, multisig,
  key recovery (bind/reveal), spare-key registration after a pause, QR
  payment requests with amounts, notifications.
- The release build is signed with the debug key; the application id
  `org.qwid.qwidchain` and the launcher icon are placeholders.
- A Dart string holding the phrase while it is shown cannot be wiped from
  memory.
