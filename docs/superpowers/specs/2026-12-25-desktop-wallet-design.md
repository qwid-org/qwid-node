# QWIDChain on the desktop (Windows, macOS, Linux) - design

Date: 2026-12-25. Status: approved by the owner (2026-12-25).

## Intent

Someone who runs no node should be able to hold and move QWD from their own
computer, with the keys on that computer only. Today that person has the
website, which keeps the keys on its server, or the phone app. Most people
use Windows, so Windows counts as much as macOS and Linux.

The desktop wallet is the phone app (`mobile/app`) built for three more
systems. It talks to the public API (`cmd/api`, `docs/api-v1.md`) and to
nothing else, and only signed transactions leave the computer.

## What the owner decided

- Windows, macOS and Linux, all three.
- The existing mobile app is the base, built natively; no phone emulator.
- Opening accounts of wallet.qwid.org or the web UI (they have no 24 words)
  waits for version 2.
- No connection to other sites in the MetaMask manner (stated as an
  assumption, not corrected).
- Qt GUI and web UI stay as they are, for people with their own node.

Everything else below is a proposal.

## Goals (version 1)

1. Install the program without installing anything else by hand and without
   editing a configuration file.
2. Create a wallet from 24 new words, or restore one. The same words give the
   same address as on the phone.
3. Everything the phone app does: balance, receive (text and QR), send,
   history, staking, validators, key registration, settings.
4. The 24 words are stored only encrypted under a password the user chooses.
5. The phone app's rules hold unchanged: one network, no double payment,
   https only, self-test before anything is signed (`docs/mobile-wallet.md`,
   "Rules the app keeps"), with one exception: a backup may contain the
   encrypted words ("The 24 words on disk").
6. The Android and iOS apps behave exactly as before.

## Non-goals (version 1)

Importing a wallet file or a website account (version 2); several wallets in
one program; DEX, tokens, contracts, escrow, multisig; key recovery (bind and
reveal, still `recoverKey`); running or contacting an own node over RPC;
connecting to web pages; automatic updates; Windows on ARM; Linux on ARM;
other languages than the app's English.

## Anti-goals

- The words, the password or a key reach a log, the settings file, a crash
  report, the network or, without the user copying them, the clipboard.
- A second copy of the app's rules or screens that can drift from the phone's.
- A second implementation of signing. The Go core is the only one.
- Two running copies of the program that each send the same payment.

## What is proven, and what is not

A trial (branch `spike/desktop-core`, throwaway, GitHub Actions run
51833144624) built the Go core with static liboqs 0.13.0 and passed its
self-test, vectors and the known answers of all 23 roster schemes on Windows
Server 2022 x64, macOS 15 (Apple and Intel) and Ubuntu 24.04 x64: as a command-line
tool, and as a shared library loaded by another program. The library is 5 to
10 MB.

Not tried: the Flutter app on any desktop system, the password vault,
Windows 10 or 11, installers.

## Approaches

| Way | For | Against |
|---|---|---|
| **A. Flutter app built for the desktop (picked)** | screens, rules, API client and tests exist; one app for five systems | new native bridge, password vault and wide layout |
| B. Qt GUI with a mode without a node | same wallet file, one look with the web UI | links the node's code and RocksDB, which would have to be ported to Windows; trusts its node completely; ships a browser engine |
| C. The Android app in an emulator | no new code | gigabytes to install, often needs system settings changed; no place for money |
| D. Web page or browser extension | nothing, or little, to install | the core would have to be rebuilt for the browser; a page's code can be replaced on the server at any visit |

For the bridge to the Go core: a shared library called through `dart:ffi`
(picked: tried on all systems, one process), rather than a helper program
beside the app (secrets would cross a pipe between two processes) or three
native plugins as on the phones (the same code written three more times).

## Design

### Parts

| Part | What changes |
|---|---|
| `mobile/core`, `mobile/bind` | signing unchanged; `SetHome` also has to work on Windows, where Go reads `USERPROFILE`, not `HOME` |
| `mobile/desktop` (new, Go) | the shared library: the calls `MainActivity.kt` handles, with the same names, arguments and error codes, over `mobile/bind`; plus the vault |
| `mobile/vault` (new, Go) | sealing and opening the words under a password |
| `mobile/app/lib/core` | a second `QwidCore`, over `dart:ffi`; the channel one stays for phones |
| `mobile/app/lib/storage` | a second `SecretStore`, over the vault |
| `mobile/app/lib/screens` | password dialogs, wide layout, no scanner on the desktop |
| `mobile/app/{windows,macos,linux}` (new) | Flutter's platform folders |
| `mobile/build` | build scripts for the library and the installers |

`main.dart` picks the phone or desktop services once, at start. No screen or
rule asks which system it runs on, except where the scanner, password
dialogs and texts naming "this phone" differ.

**The bridge.** One exported call takes a method name and its arguments and
returns a result or `<code>: <detail>`. The library keeps the network and the
open wallet, as `MainActivity.kt` does, and handles one call at a time. The
words and the password travel as byte buffers, never inside JSON, and the
library overwrites them after use. Calls run off the UI thread: deriving keys
and opening the vault take a noticeable moment. Closing the program closes
the wallet.

Keeping the window out of screenshots (`setSecure`) is not a core call: it
needs a few lines in Flutter's Windows and macOS window code.

### The 24 words on disk

A file `phrase.vault` beside the settings file, in the user's application
data folder, readable by that user only. On Windows this is the local folder,
never the roaming one that a company network copies to its server. The place
is fixed from the first release, since moving it later means moving wallets.

- key = Argon2id(password, random 16-byte salt), 3 passes, 64 MiB, 4 threads,
  the wallet files' parameters; contents AES-256-GCM with a random nonce. The
  version, the parameters and the salt are bound as associated data.
- Parameters outside fixed bounds are refused before any work.
- Written to a temporary file, synced, opened again and compared, then renamed.
- A wrong password and a damaged file cannot be told apart by the cipher; the
  text says both: "Wrong password, or the wallet file is damaged."

**Password rules.** At least 10 characters, typed twice. No upper limit a
person would meet, no required symbols. It can be changed in Settings with the
old one. Nobody can recover it, and the program says so when it is chosen.

**Forgotten password.** The locked screen offers "Forgot password?": the user
types the 24 words and a new password. Only the words of the same wallet are
accepted (the phone's way of entering lost words again), and the old file is
replaced only once the new one is written and checked. The address, history
and pending payments stay. The locked screen also offers to remove the wallet
from this computer, after a warning and a typed confirmation; it needs no
password, because anyone at the computer could delete the files anyway.
Pending payments are remembered, as on the phone.

**A missing or unreadable file.** If the settings name a wallet but the vault
file is missing or its header cannot be read, the program goes to the same
screen: words and a new password. An unreadable file is renamed, not deleted.
A file of a newer version asks for a newer program and is left alone.

**When it is asked for.** Where the phone asks for its lock check: at start,
after a lock, before every signature, and to show the words. The program
keeps neither the password nor the words between these moments.

**Locking.** By the Lock button, after 5 minutes without keyboard or mouse
input, and after 2 minutes minimised. A send in progress finishes first, as on
the phone.

**Honest limits.** A program running as the same user can record the password
as it is typed or replace the wallet program; a desktop has no equivalent of the
phone's key store. Backups of the home folder can contain the encrypted file,
and whoever gets a copy can guess passwords without limit: the password's
strength is what protects it. Text typed into a field and the words while shown cannot be
wiped from the program's memory. While the words are shown the window is kept
out of screenshots where the system offers it (Windows, macOS); Linux does
not, and the screen says so there.

### One copy at a time

The program takes a lock on a file in its data folder at start and holds it.
A second copy says that the wallet is already open and ends. Without this,
two copies would each keep their own list of pending payments.

### Look

The phone app's colours, type and texts. From about 900 pixels of width a
fixed navigation stands on the left and the content keeps a readable column;
narrower, the phone layout is used.

```
+------------------------------------------------------------------+
| QWID                                                             |
|              +------------------------------------------------+  |
|  Home        |  BALANCE                         BLOCK 12 345  |  |
|  Send        |  1 250.00 QWD                                  |  |
|  Receive     +------------------------------------------------+  |
|  Staking     [ Send ]  [ Receive ]                               |
|  History                                                         |
|              Pending                                             |
|              - 20.00 QWD to qwd2qy...   waiting for a block      |
|              History                                             |
|  Settings    + 100.00 QWD from qwd2p...            24 Dec        |
|  Lock        - 5.00 QWD to qwd2x...                23 Dec        |
+------------------------------------------------------------------+
```

Sending: the form, then the existing review screen with the fee, then the
password in that same step:

```
  Send 20.00 QWD to qwd2qy...7k3f      Fee 0.003 QWD
  Password  [..................]       [ Cancel ]  [ Send ]
```

Enter confirms, Esc goes back, Tab order follows the screen. The address can
be pasted; the camera scanner is absent on all three systems. The words have
no copy button.

### The public API

The program needs `cmd/api` reachable at `https://wallet.qwid.org/v1/`, the
name chosen earlier for the phone app; it does not run on mainnet today.
`cmd/api` and its nginx block (`www/deploy/nginx-wallet-api-location.conf`)
exist. No API change is needed. The user can change the server as on the phone; a
server of another network is refused, and "Use the new network" asks for the
password. The fee is always shown before the password is typed.

Proposal: start it on the Virginia machine, which has room (about 3.2 GB of
memory and 92 GB of disk free on 2026-12-25), and move it to its own
machine with a node that produces no blocks before the wallet is announced
widely. The runbook recommends the latter from the start, since every
submitted transaction costs that node a verification and Virginia produces
blocks. Moving later changes no address in the program.

Setting it up is a separate step the owner approves on its own.

### Installers

| System | Package | Built on |
|---|---|---|
| Windows 10 and 11, x64 | setup `.exe`, per user, no administrator rights | GitHub Actions, Windows |
| macOS 12 or later | `.dmg`, one program for Apple and Intel | GitHub Actions, macOS |
| Linux x64, Ubuntu 22.04 or later and relatives | `.deb` and `.tar.gz` | GitHub Actions, Ubuntu 22.04 |

A workflow of its own builds them, started by hand or by a release tag, never
by an ordinary push. Files are published on the GitHub release with their
SHA-256 sums. Uninstalling leaves the wallet's data folder in place and the
uninstaller says where it is.

Without paid signing certificates Windows warns about an unknown publisher
and macOS blocks the first start until the user allows it in the system
settings. A download page for a wallet that teaches people to ignore such
warnings is a poor start, so signing is recommended before the public
release. Test builds need none.

Version and a link to the releases page are in Settings. The program does not
look for updates itself: it talks to the API only.

## Testing

- **Go:** the vault (round trip, wrong password, every changed byte, parameter
  bounds, an interrupted write), the library's calls against `mobile/bind`,
  and a test that its method list equals `MainActivity.kt`'s, `setSecure` aside.
- **Dart:** all existing tests stay green; new ones for the FFI core, the
  vault store, locking, a forgotten password, a missing or damaged file, the
  second copy, both layouts, and a screen test that
  no text says "phone" on a desktop.
- **Compatibility:** one phrase gives the same address and the same transaction
  hash on Android and on each desktop system (the core's vectors).
- **Vault across systems:** a file sealed on one system opens on the others.
- **On each system in CI:** the packaged program starts and its self-test
  passes.
- **By hand, on real Windows 10 or 11, macOS and Linux:** install, create,
  restore, receive, send a small amount on mainnet, stake, lock, restart,
  uninstall. CI machines do not replace this. The mainnet transfer uses the
  owner's coins and happens only with the owner.

## Order of work

1. Library, vault and FFI bridge; the unchanged phone screens running on
   Windows, macOS and Linux. This ends the technical risk.
2. Password dialogs, locking, one copy at a time.
3. Wide layout and desktop texts.
4. Installers and the release workflow.
5. Public API on mainnet (independent of 1-4; needed before the manual tests).
6. Tests on real computers, signing, release.

## Left to the builder

The exact form of the exported call and its memory handling; the installer
tool; how the wide layout is composed from the present screens; the names of
new files. Dependencies the desktop does not use (`local_auth`,
`mobile_scanner`, `flutter_secure_storage`) may stay if they add no package a
user must install by hand; otherwise they are kept out of the desktop builds.

## Owner's decisions still open

1. The API: Virginia first (proposed), or its own machine from the start.
2. Signing certificates for Windows and macOS before the public release
   (proposed), or a first release without them.

Neither holds up steps 1 to 3.

## Version 2, for later

Importing a wallet file with its password, and a way for a website user to
take theirs out of wallet.qwid.org. The vault carries a version number so
that another kind of secret can be added without moving existing wallets.
