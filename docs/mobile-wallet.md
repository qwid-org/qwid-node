# QWIDChain mobile wallet

A wallet for iOS and Android for holders of QWD: create or restore a wallet
from 24 words, receive, send, history. The keys are made on the phone and
never leave it; the app talks to a public QWID API (`cmd/api`,
docs/api-v1.md) and to nothing else.

Design: docs/superpowers/specs/2026-12-13-mobile-wallet-design.md.

The same app runs on Windows, macOS and Linux: docs/desktop-wallet.md.

## Parts

| Path | What |
|---|---|
| `mobile/core` | Go: phrase -> keys, identity address, recovery commitment, signed transfer and account opening. Imports no node package but `crypto/oqs` and `crypto/blake2b` (`TestCoreImportsNoNodePackage`): package `common` exits at start without `~/.qwid/.env`, and `wallet`/`transactionsDefinition` link RocksDB. Every function it repeats is pinned byte for byte to the node's by the `parity_*_test.go` files. |
| `mobile/bind` | The gomobile surface (`qwidmobile`): what the app calls. |
| `mobile/desktop`, `mobile/vault` | The same surface as a C shared library for the desktop app; the password-encrypted file it keeps the phrase in. |
| `mobile/cmd/qwidcore` | The same core as a desktop tool (`selftest`, `address`, `opening`, `transfer`, the staking operations, key registrations, `deploy`, `call`); `cmd/api/e2e/run.sh` section f drives it against three real nodes. |
| `mobile/app` | The Flutter app. `lib/wallet` holds the rules (below), `lib/screens` the screens, `lib/l10n/app_en.arb` every text; `lib/desktop` is the desktop program's part. |
| `mobile/build` | Toolchain and build scripts (`mobile/build/README.md`). |

## Rules the app keeps

- **No server at start.** With a wallet on the phone the app still opens:
  address and receive work, the balance shows as unknown with the reason.
  Nothing is signed until a later network read passed the same checks (chain
  tag, schemes). Without a wallet the app stays blocked: creating one needs
  the network's schemes.
- **Start-up order.** The core's self-test (liboqs version, known answers of
  the two schemes, the built-in vectors) runs first, then the network check;
  a failure of either blocks the app with its reason. Nothing can be signed
  before both passed.
- **One network.** The chain tag of the first answer is stored; a server
  that later answers another tag is never signed for and the app blocks
  (`NetworkGuard`). Deleting the wallet forgets the binding.
- **https only**, except `localhost`, `127.0.0.1` and `10.0.2.2` in a debug
  build.
- **The phrase** is the only stored secret, never in a backup; see "Phrase
  storage" below. A phone without a screen lock stores no phrase. The keys
  exist in memory only while a transaction is being signed - for a first
  send, from the activation until its transfer is signed (up to three
  minutes; while the app is in the background the wait asks the server
  nothing and signs nothing, and once the three minutes have passed it ends
  and the keys are closed).
- **Opening.** An unopened account's first send is two transactions: the
  opening (key, the other key's id as the spare, the recovery commitment),
  then - once the API shows the key in force - the transfer. Both fees are
  shown before the lock check. When the key state cannot be read (503)
  nothing is opened and nothing is sent.
  The recovery commitment goes in only for a wallet this app made and whose
  account it has not yet seen open (`created.<address>` in the app store). Any
  other - restored, or recorded by an earlier version - is activated without
  one, for 2,000 gas less, and the review screen says so: the chain takes an
  activation of an account that is already open as a change of its
  commitments, whether it is open is the server's word, and the account may
  have a later commitment than the wallet's first
  (`TestActivationOfAnOpenAccountKeepsItsCommitment`). An account activated
  this way has no recovery commitment until its owner sets one with a node of
  their own ("Set recovery commitment" in the web wallet). Once the app has
  seen the account open (`opened.<address>.<chain tag>`) it signs no
  activation on that network again (`was_open`): one would drop a commitment
  that has not taken force yet. Deleting and restoring the wallet lifts that,
  for a server that was wrong when it said "open"; the message says what it
  can cost. Not covered: a restored wallet whose server hides that its
  account is open, nor a wallet made here and activated in another program
  that changed its commitment since. A native core
  without `buildOpeningWithoutRecovery` fails the send: build the core and
  the app together.
- **No double payment.** A send is recorded before its bytes leave. Bytes
  whose post got no answer may have reached the network: the SAME bytes are
  posted again (5 s doubling to 2 min) and followed by hash; a refusal that
  comes after such a post decides nothing; the payment stays unresolved until
  it is confirmed or no block can include it any more (8,768 blocks above its
  stamped height). While it is unresolved the same recipient and amount
  cannot be signed again, and its amount and fee are held back from the
  spendable balance. One send runs at a time, and the check for "the same
  payment is already on its way" is made in one step with recording the new
  one. A send that was recorded but whose first post never came back (the
  app was closed in the middle) is posted again when the app is next open.
  Unresolved sends are kept per address and survive "Delete wallet", so the
  same phrase restored later still knows them.
- **A repeat is said.** A server can say "refused", "expired" or "failed" of a
  send it passes on all the same. While an earlier one for the same purpose,
  on its way or said not to have happened,
  (a payment to the same recipient whatever the amount, the same contract, a
  stake or unstake, a reward withdrawal, activation, key registration) may
  still be carried out, the review screen says so, and a new
  one is signed only after the user ticked that both may be; the tracker
  checks it again as it records the new one. "Send the same transaction again"
  posts the bytes signed before, which are carried out at most once. A record
  removed from the list is kept until it can no longer land. On the mainnet
  that is judged by the device's clock from the height stamped into it, with
  the room of "Block height" below (about two days in the
  chain's first months, six after a year, since the room grows with its age);
  elsewhere it is 25 hours.
  Sends are kept per network: a server that names another one and later the
  first again does not clear them. Sends an earlier version of the app kept
  without a network belong to the one bound at the upgrade; on any other they
  only warn. Not covered: a server that says "final" of
  a send no block has, a payment to another recipient instead, and a user who
  ticks the box.
- **What it does not send from:** an escrow or multisig account, an account
  opened with other keys, an account whose opening key's scheme the chain has
  paused (it can receive), a key bound to another identity. Each is said in
  words.
- **Lock.** The screens need the phone's lock check at start and after two
  minutes in the background; a lock closes whatever screen was open (a send
  in progress finishes first).
- **Blocked.** When the app cannot start it says why and offers "Try again"
  and "Change server"; a new server address is stored only if it answers
  with the network the wallet is bound to. After the network was started
  anew (a new genesis) the blocked screen also offers "Use the new network",
  behind the lock check: phrase and address stay, and the old network's
  sends stay with it.
- **Block height.** On the mainnet a height the chain cannot have reached by
  the device's clock is refused (`NetworkGuard`): nothing is signed with it.
  The room is a day of blocks and 1% of the chain's age, so a height too high
  by less than that, or too low, is not noticed; for another network the app
  does not know the chain's age and only the next point holds. On every network
  a send counts as expired or cancelled only 25 hours after it was signed,
  whatever height or status the server gives; on the mainnet also only once
  the device's clock is past the window of the height stamped into it, which
  may have been ahead (`heightPassed`).
- **The height is also bounded by time passed** (`wallet/height_guard.dart`),
  on every network. The first height seen is believed; after that it may grow
  5% faster than one block per block interval, plus 720 blocks. Nothing is
  signed above that, and such a height ends no send. Saving a server address in
  Settings believes its height anew: the way out when the first server seen was
  far behind the chain, or when this device's clock was wrong. Not covered: a
  false first height within the bounds above.
- **Settings file.** `qwidchain.json` in the app's private directory holds
  the server address, the bound chain tag, the address and key ids, and the
  pending sends - nothing secret. Writes are serialised and atomic; a file
  that exists and does not parse blocks the app instead of being read as
  empty.

## Keys and scheme changes

A wallet's address is the identity of two keys: the phrase's keys of the two
signature schemes the network ran when the wallet was made. The address never
changes. The app stores, beside the address, the names of those schemes and,
for every other scheme pair it has met, the ids of the phrase's keys under
them (`WalletInfo`: `primaryScheme`, `secondaryScheme`, `current`). A record
of an earlier app version has no names: the first authenticated phrase read
completes it (the keys under the network's schemes, else a search of the
protocol's roster; a phrase that gives the stored keys under none is
`wallet_mismatch` and the record stays).

The app makes or restores a wallet only while the server names
the two schemes this release knows (`knownSchemes`: Falcon-padded-512 and
MAYO-2); any other pair is `schemes_unknown`, before a key is derived. The
pair decides the address, and a server must not choose it. After the chain
votes a replacement the pinned names no longer match: creating and restoring
then need an app release that knows the new pair. A wallet already in the app
goes on as below. The rule holds on every network, since which one it is, is
the server's word too.
A build for test networks (`--dart-define=QWID_OTHER_SCHEMES=true`) takes
other schemes there, never on the mainnet.

What the wallet can do follows from the account's key state on chain
(`planSend`, `planKeys` in `lib/wallet/send_planner.dart`):

| State | What the app does |
|---|---|
| The wallet's key of the live scheme is the newest in force of its slot | sends |
| The network runs a scheme pair whose keys were never derived | home notice; "Prepare keys" asks the lock check once, sends nothing |
| Primary paused, account activated with the primary key, spare committed | offers **Register spare key**: one transaction signed by the spare key itself, valid whatever is paused, never voided. Then the wallet signs with the spare |
| A scheme was replaced, the wallet can still sign with its other key | offers **Register key for the new scheme**: the signing key vouches for the new key (which proves itself in the transaction) |
| None of the above | **stuck**: says the coins are safe and names `recoverKey` on a computer |

- The spare key is not offered while the wallet can sign: it stays unpublished
  until it is needed.
- A new **spare** key vouched for by the primary is voided by the network if
  the primary is paused within 60,480 blocks (about a week) of the
  registration; the review screen says so. A new primary key is registered
  while the primary is paused and is not affected in practice.
- One registration at a time: while one is unresolved no second is signed.
- Stuck cases (recovery from the phrase, bind and reveal, is not in the app):
  the user was away for a whole pause that ended in a replacement of the
  primary; the committed spare's scheme was replaced before the spare was
  registered and the primary is paused; an account never activated whose
  activating scheme was replaced; a key of the wallet bound to another
  identity; a later key of the slot registered by another program.
- **Restore** on a network that replaced a scheme: the phrase may be the
  identity of the current schemes or of the default ones, per slot (at most
  four). The app asks the API for each one's keys, commitments and balance:
  one with something on chain is restored, none gives a new wallet of the
  current schemes, several are shown with their balances and the user
  chooses. A key state that cannot be read restores nothing.
- History: the app's own registrations are labelled from their pending
  record; in the API's history an older one reads as a transfer to self of 0.

Checked on three real nodes (`cmd/api/e2e/run.sh`, section h): the spare
registration from the phone core is accepted, both keys are then in force and
a second one is refused. A pause or a replacement cannot be voted on that
harness: every other path here rests on the core's parity tests against the
node's code and on the app's unit tests.

## Phrase storage

**Android** (`PhraseVault.kt`, channel `qwidchain/vault`): the phrase is
encrypted with AES-256-GCM under a key of the Android Keystore that the
keystore itself releases only after the device's lock check.

- Android 11 and later: every use of the key needs its own check (biometric or
  the PIN, pattern or password), bound to the operation.
- Android 8 to 10: the key works for 5 seconds after a check. Weaker: code
  running as the app could use the key inside that window.
- Enrolling a new fingerprint does not invalidate the key. StrongBox is used
  when the phone has one.
- Storing the phrase needs the check too (the key is symmetric): one prompt
  when a wallet is created or restored.
- **Removing the phone's screen lock destroys the key** (Android does). The
  wallet, its address and history stay; the home screen asks for the phrase
  again, and only this wallet's phrase is accepted. Until then nothing is
  signed.
- A phrase stored by an earlier app version (`qwidchain.phrase.v1`, readable
  without the keystore's check) moves at its first read: read the old copy,
  seal, open and compare, and only then delete the old copy. Whatever
  interrupts it, one readable copy remains; on Android 11+ the move asks for
  the check twice, once.

**iOS** (written, never compiled or run - see "iOS" below): the same channel,
answered by `AppDelegate.swift`. The phrase is one Keychain item with
`kSecAttrAccessibleWhenPasscodeSetThisDeviceOnly` (in no backup, on no other
device) and `SecAccessControl` `.userPresence`: every read asks for Face ID,
Touch ID or the passcode, and enrolling a new face or finger does not
invalidate it (as the Android key). Storing asks for the check too. iOS
deletes the item when the passcode is removed: the app then reports the
phrase lost and asks for it again, as on Android. The Keychain outlives an
uninstall, so the first launch of an install removes an earlier install's
item.

## Staking

The app stakes into a delegated account of the user's choice, unstakes and
withdraws rewards (design: `docs/superpowers/specs/2026-12-13-mobile-staking-design.md`).

- **The list** (`GET /v1/validators`) shows every delegated account that holds
  stake, largest first, with what the chain shows about it over the last 1,000
  indexed blocks: blocks produced, attestations included, and the operator's
  share in its recent blocks. There is no recommendation and no "eligible"
  mark. The share is history - a producer sets it per block - and applies to
  block rewards only; an attestation counted here was embedded in a block,
  which is not the same as paid.
- **The three operations** are transactions to the delegated account (the
  reward account, id + 256, for a withdrawal) with a signed amount; the core
  builds them (`Wallet.Stake`, `Unstake`, `WithdrawRewards`), pinned to the
  node's encoding by `mobile/core/parity_stake_test.go` and by vectors the
  phone replays at start. Each costs a transfer's fee.
- **Rules checked before signing** (`planStakeOp`, the node stays the judge):
  a stake is at least the minimum (when the API runs with `-genesis`; without
  it the app leaves the minimum to the node); a stake or unstake waits 36
  blocks after the position's last stake change, a withdrawal does not; an
  unstake takes at most the unlocked stake and leaves nothing or at least the
  minimum; a withdrawal takes at most the rewards; an unstake or withdrawal
  may pay its fee out of what it releases, so it works with a zero balance.
- **One operation per position at a time**: while a stake or unstake of an
  account is unresolved (also one that got no answer) the app signs no other
  stake or unstake on it; a withdrawal is a position of its own. A pending
  release is not counted as balance.
- An unstake or withdrawal from an account that is not opened yet needs the
  opening's fee in the balance: the opening is a transaction of its own.
- A lock another address paid into the wallet's stake shows in the history as
  "Locked stake received"; it is stake, not balance.
- A staking operation that got no answer once and was refused later keeps its
  position closed to a new stake or unstake until it can no longer be included
  (about a day), as an unresolved transfer does.
- A node refusal of a staking operation is one text (`stake_rule`): the node
  does not say which rule refused.
- Not in the app: locked stake with a release schedule, staking for another
  address, operator mode, yield forecasts.

## Contracts

The **Contracts** screen (from the home screen; an entry of its own in the
desktop side bar) has three tabs:

- **Read** asks a contract something through `POST /v1/contracts/{address}/read`.
  It costs nothing and signs nothing; the answer is the server's word, like
  every other figure in the app.
- **Call** and **Deploy** try the transaction first (`POST
  /v1/contracts/simulate`). One that fails there is not offered: the contract's
  reason is shown and nothing is paid. One that passes goes to the review with
  the gas the trial run named.

What the user types (`mobile/core/abi.go`, checked against `contracttool` and
the terminal wallet's own reading by `parity_abi_test.go`):

- A function as `transfer(address,uint256)` with its arguments one per line; to
  read, what it returns in a second pair of brackets,
  `balanceOf(address)(uint256)`. A deployment takes the compiled bytecode and
  the constructor's types. The app does not compile Solidity.
- Types: address, bool, string, bytes, bytesN, intN, uintN. Lists and structs
  are refused; ready call data (`0x…`, at most 65,536 bytes) works for any type.

Rules:

- All declared gas is paid for, used or not, and also when the contract fails;
  the review says so.
- A server that does not run contracts (`-contract-reads=false`, an older
  version) or runs out of time gives no trial run: the gas is then a guess from
  the size alone, which can be too low, and the review says that it was not
  tried. The user can name the gas, within the least the transaction needs and
  13,700,000.
- The review shows the data whole, byte for byte as it is signed. The app does not
  decode ready call data.
- A server busy with another contract or a block is asked again, six times in
  all, a second apart.
- An escrow or multisig account runs no contract, and is refused before
  anything is tried; an account not activated yet is activated first, as before
  a transfer.
- One unresolved transaction per contract, and one unresolved deployment: a
  second one signed meanwhile could do the same thing twice.
- Refused before signing: empty data, data the node reads as an escrow
  cancellation, and a target that is no contract (the wallet itself, staking,
  reward and DEX accounts, the DEX pool, the recovery and key-registration
  addresses). Whether another address holds a contract the core cannot know; a
  read that returns nothing says so.
- A call that failed in its block is shown as failed, with the contract's
  reason in quotes. A deployment's page shows the new contract's address as the
  core computed it when it signed (`deployedAddress`), never the server's; one
  this device has no record of (signed elsewhere, or over a week ago) shows the
  server's, with a note that says so.

The transactions are built by `mobile/core/contract.go`, pinned to the node's
encoding and gas rules by `parity_contract_test.go` and by vectors the core
replays at start. Contract data crosses to the app as hex digits.

## Look

The app follows the QWID website (`www2/design.css`, `www2/brand.css`): paper
ground, cream cards with a hairline border, ink text, clay for the main
action, pill buttons, the gridded "plate" for the balance, the QWID word mark
and dot mark. Its typefaces are the site's (Bricolage Grotesque, Inter,
JetBrains Mono, Orbitron; SIL Open Font License), converted from
`www2/fonts/*.woff2` to TrueType in `mobile/app/assets/fonts`. Everything is
in `mobile/app/lib/theme.dart`.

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
flutter build appbundle --release --dart-define=QWID_API=https://<your API>   # the Play Store bundle; see "Release build"
mobile/build/device-test.sh               # on its OWN emulator (port 5580, never one you have open), against cmd/api on localhost:8091
mobile/build/run-emulator.sh              # an emulator WINDOW with the app, against cmd/api on localhost:8091 (PIN 1234)
```

After a protocol change that moves the encodings, `go test ./mobile/core` fails
until the core follows; regenerate its vectors with
`go test ./mobile/core -run TestVectorsMatchNode -update-mobile-vectors` only for such a
deliberate change, then rebuild the binding.

The on-device test needs an API with the staking routes: `QWID_API_PORT=<port>
mobile/build/device-test.sh` runs it against an API on another local port.

## Release build

- `flutter build appbundle --release --dart-define=QWID_API=https://<your API>`
  makes `build/app/outputs/bundle/release/app-release.aab`; `flutter build apk
  --release ...` a single package holding all three ABIs (about 85 MB; the
  store delivers one ABI, about a third).
- **Signing.** `mobile/app/android/key.properties` (ignored by git) names the
  release keystore, which lies outside the repository:
  `storeFile=/absolute/path/qwidchain-release.jks`, `storePassword=`,
  `keyAlias=`, `keyPassword=`. Without the file the build is signed with the
  debug key and is good for testing only.
- The Java/Kotlin side is shrunk by R8; `android/app/proguard-rules.pro` keeps
  the Go core's binding (`go.**`, `org.qwid.core.**`), which its native library
  reaches by name. Checked on the emulator: the shrunk release package starts
  and the core's self-test passes in it.
- A release build takes only an `https://` server; `QWID_API` is the address
  it starts with, and the blocked screen lets the user change it.
- **liboqs on the phone** holds the signature schemes of the protocol's roster
  only (`mobile/build/liboqs-android.sh`, `ALGS`; `TestRosterBuiltForPhones`
  keeps the list equal to `oqs.ProtocolSchemes`), is rebuilt whenever its
  commit or options change (the `BUILD` stamp beside each library), and the
  app's self-test refuses to start on a library that lacks a roster scheme.

## Protocol 3G-1

The core follows protocol 3G-1 (CLAUDE.md, "Protocol 3G-1"): a key id is
H160(LB("QWID-key-v2") ‖ LB(scheme name) ‖ key), the identity uses `QWID-identity-v2`, and
a key enclosed in an opening or a registration travels as LB(scheme name) ‖ key. Every
address therefore differs from the one the same phrase gave under 3F-4, and an app built
before 3G-1 cannot use a 3G-1 network (and the reverse). A wallet record stored by an
earlier build names the old address: remove the wallet in the app and restore it from its
recovery phrase. The phone's liboqs (`mobile/build/liboqs-android.sh`,
`liboqs-ios.sh`) builds the 23 roster schemes, the two SPHINCS+ 128s variants included;
`TestRosterBuiltForPhones` keeps the Android list equal to the node's roster.

## Address text

The app shows and takes addresses as people write them: `qwd2…`, 42 characters with a
checksum (CLAUDE.md, "Address text"). Receive shows the text form, copies it and puts it,
lowercase, in the QR. Send takes what is typed, pasted or scanned - the text form in
either case, or `0x` and 40 hex digits - and refuses with its own message a bare-hex
address of before the text form (`address_bare_hex`), a mistyped one
(`address_checksum`), a key id (`address_key_id`) and a later version
(`address_version`). Nothing is signed for a refused recipient.

Inside, the app keeps the 40 hex digits: the wallet record, the pending-send store and
every comparison are unchanged, so no stored data moves. It sends `0x…` in API paths and
reads the API's `…Hex` fields for logic and its text fields for display. **No Dart code
computes the text or its checksum:** every conversion is a call into the Go core
(`addressText`, `keyIdText`, `parseAddress`, `validRecipient`; `mobile/core/addrtext.go`,
kept equal to the node's codec by parity tests and by vectors the core replays in its
self-test at every start). Until the core has answered, a screen may show `0x…` for a
frame. The three channel methods exist in `MainActivity.kt` and in `AppDelegate.swift`;
the Swift side was written by reading and is not compiled on Linux. App and API ship
together: an API of before address text answers `bad_answer`.

## iOS

The iPhone app is the same Flutter app: every screen, text and rule is the
Dart code Android runs. Three native parts stand in for Android's:

| Android | iOS |
|---|---|
| `qwidmobile.aar` (`liboqs-android.sh`, `bind-android.sh`) | `ios/QwidCore/Qwidmobile.xcframework` (`liboqs-ios.sh`, `bind-ios.sh`), linked through the local Swift package `ios/QwidCore` |
| `MainActivity.kt`: channel `qwidchain/core` | `AppDelegate.swift`, `CoreChannel`: the same methods, arguments and error codes |
| `PhraseVault.kt`: channel `qwidchain/vault` | `AppDelegate.swift`, `PhraseVault`: the Keychain item of "Phrase storage" |
| `FLAG_SECURE` while the phrase is shown | `PrivacyCover`: the window is covered while the app is not in front (the app switcher's snapshot) and while the screen is recorded or mirrored |

One difference cannot be closed: iOS lets no app refuse a screenshot the user
takes, so the phrase screen can be photographed there.

Bundle id `org.qwid.qwidchain`, iOS 15 or later, the same icon
(`mobile/build/icon.py` writes the asset catalog too).

**Status (2026-12-13): built and run on a Mac** (Intel, Xcode 26.5, Flutter
3.50.3, Go 1.26.12): `liboqs-ios.sh` and `bind-ios.sh` run as they are, the
simulator build and the release device build (`--no-codesign`) succeed, and
`integration_test/device_test.dart` passes on an iPhone 17 Pro simulator
(iOS 26.5): the core's self-test, the vector address, the fees, the staking
transactions, a phrase sealed in the Keychain and read back through Face ID,
and the app restoring the wallet and showing its balance from the API. Not yet
run on a physical iPhone (that needs a signing team). `SignedTx.Hash` became
`TxHash` because an Objective-C class already has `hash`.

What the first build on a Mac changed:

- gomobile makes a static framework that does not contain liboqs (cgo's
  `-loqs` is not carried into a static library), so every `OQS_*` symbol was
  undefined in `Qwidmobile.xcframework`. `bind-ios.sh` now merges each
  target's `liboqs.a` into its slice with `libtool` and checks the result.
- The core's logger writes under `$HOME/.qwid/logs` and stops the process if
  it cannot. Android sets `HOME` before the library loads; on iOS the core is
  linked in and its runtime copied the environment at launch, and the
  container's root is not writable on a phone. `qwidmobile.SetHome(dir)` sets
  it inside the core; `CoreChannel` calls it with Application Support first.
- The host overwrites its copy of a phrase after the core used it and closes
  the wallet when the app terminates, as `MainActivity.kt` does.
- Xcode 26 needs its iOS platform installed even for a simulator build
  (`xcodebuild -downloadPlatform iOS`, ~10 GB); without it `flutter build ios`
  says only "No Xcode build settings have been found".

On a Mac with Xcode, Go (the version of `go.mod`), Flutter 3.50.3 and cmake:

```bash
mobile/build/liboqs-ios.sh        # liboqs.a for the iPhone and both simulators
mobile/build/bind-ios.sh          # ios/QwidCore/Qwidmobile.xcframework
cd mobile/app
flutter build ios --simulator --dart-define=QWID_API=https://wallet.qwid.org
flutter run --dart-define=QWID_API=https://wallet.qwid.org     # on a simulator or a phone
# device test on a simulator: enrol Face ID first (Features > Face ID >
# Enrolled, or: xcrun simctl spawn <udid> notifyutil -s com.apple.BiometricKit.enrollmentChanged 1
# and -p of the same name), and answer each prompt with Features > Face ID >
# Matching Face (notifyutil -p com.apple.BiometricKit_Sim.pearl.match)
flutter test integration_test/device_test.dart -d <simulator udid> --dart-define=QWID_API=https://wallet.qwid.org
```

Where the first build is most likely to stop, and what to do:

- `liboqs-ios.sh`: liboqs's `.CMake/apple.cmake` may want other option names
  than `PLATFORM` / `DEPLOYMENT_TARGET`, or refuse a scheme's assembly for a
  target; the script's cmake line is the place.
- `bind-ios.sh`: cgo finds liboqs through `pkg-config-ios.sh`, which tells
  the simulator from the phone by the word "simulator" in gomobile's
  `CGO_CFLAGS`. "no liboqs at ..." or a link error naming the wrong
  architecture means that test needs another variable.
- Xcode cannot resolve the package `QwidCore`: the xcframework is missing
  (run `bind-ios.sh`), or the six lines added to
  `Runner.xcodeproj/project.pbxproj` (ids starting `51D0C0DE`) need redoing:
  remove them and add the folder `ios/QwidCore` in Xcode with "Add Package
  Dependencies... > Add Local...", product `Qwidmobile` on the Runner target.
- Swift errors in `AppDelegate.swift`: the names Swift gives the core's
  methods are in the xcframework's `Qwidmobile.objc.h`; the calls were written
  from that header by hand.
- The simulator has no passcode: enrol Face ID (Features > Face ID >
  Enrolled) or the vault answers "set a screen lock".
- Signing: a team in Xcode (Runner > Signing & Capabilities) and an Apple
  Developer account; a release goes through Xcode's Archive or
  `flutter build ipa`.

Once it runs, the checks to repeat are those of the Android device test
(`integration_test/device_test.dart`): the core's self-test, the vector
address, the fees, and a phrase stored and read back through the lock check.

## Not done, not verified

- **iOS**: built and tested on a simulator (see "iOS"); never run on a
  physical iPhone, and no signed build or App Store submission was made.
- **Real phones**: verified on an x86-64 Android emulator only; the arm64
  build of liboqs is built but was never run.
- The review screen warns when the phone's clock is more than a minute off
  the server's; it does not stop the send.
- Key recovery from the phrase (bind and reveal) is not in the app: the stuck
  cases of "Keys and scheme changes" need `recoverKey` on a computer.
- The amount field reads one decimal comma as a point (`1,5`); grouping
  separators are refused.
- The gas price is the server's `defaultGasPrice` unless the user sets one
  under "Advanced" on the send and staking forms (`Session.gasPriceFor`: a
  whole number from 1 to the network's maximum; the account's activation, when
  one is needed, is signed at the same price). The review screen shows the
  fee before anything is signed; a hostile server can raise the default, so a
  price over 100 or a total fee over 1 QWD is pointed out (`Quote.highFee`). The
  price is chosen before sending only: the chain has no replacement by fee,
  so a transaction already sent cannot be sped up - a second one would pay
  twice - and a send refused as `pool_full` can be signed again at a higher
  price after the warning above.
- No DEX, tokens, escrow, multisig,
  key recovery (bind/reveal), QR
  payment requests with amounts, notifications.
- Without `android/key.properties` the release build is signed with the
  debug key. The application id is `org.qwid.qwidchain` (the owner's choice,
  2026-12-13: it carries the product name because another, unrelated app is
  already called QWID); the iOS bundle id is to be the same. It cannot change
  once the app is published.
- The launcher icon is the website's mark alone (no word mark), on the
  site's paper ground: `mobile/build/icon.py` draws it (adaptive icon, a
  monochrome layer for themed icons, `mobile/app/store/icon-512.png` for the
  store listing).
- A Dart string holding the phrase while it is shown cannot be wiped from
  memory.
