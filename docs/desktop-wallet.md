# QWIDChain wallet for Windows, macOS and Linux

A wallet for people without a node: the phone app (docs/mobile-wallet.md) as a
desktop program. The keys are made on this computer and never leave it; the
program talks to a public QWID API (`cmd/api`, docs/api-v1.md) and to nothing
else. With your own node, use the web UI or the Qt wallet (README).

Design: docs/superpowers/specs/2026-12-25-desktop-wallet-design.md.

## Installing

| System | File |
|---|---|
| Windows 10 or 11, x64 | `QWIDChain-<version>-windows-x64-setup.exe`: for your user, no administrator rights |
| macOS 12 or later, Apple and Intel | `QWIDChain-<version>-macos.dmg`: drag QWIDChain to Applications |
| Ubuntu 22.04 or later, Debian 12 or later, x64 | `QWIDChain-<version>-linux-x64.deb`: `sudo apt install ./QWIDChain-<version>-linux-x64.deb` |
| other Linux, x64, glibc 2.35 or later | `QWIDChain-<version>-linux-x64.tar.gz`: unpack, install GTK 3 and libsecret, start `./qwidchain` |

Download only from <https://github.com/qwid-org/qwid-node/releases> and compare
the file with the release's `SHA256SUMS` before you start it:

```bash
sha256sum QWIDChain-*                      # Linux
shasum -a 256 QWIDChain-*                  # macOS
Get-FileHash .\QWIDChain-*                 # Windows, PowerShell
```

**First start.** The files are not signed with a paid certificate yet. Windows
shows "Windows protected your PC": *More info*, *Run anyway*. macOS blocks the
first start: *System Settings*, *Privacy & Security*, *Open Anyway*. Do this
only for a file whose sum you compared.

A new version is installed over the old one; Settings shows the version and the
address of the releases page. The program does not look for updates itself.

## Your wallet's files

| System | Folder |
|---|---|
| Windows | `%LOCALAPPDATA%\QWIDChain` |
| macOS | `~/Library/Containers/org.qwid.qwidchain/Data/Library/Application Support/org.qwid.qwidchain` |
| Linux | `~/.local/share/org.qwid.qwidchain` |

- `phrase.vault`: the 24 words, encrypted with your password (Argon2id, 3
  passes over 64 MiB; AES-256-GCM).
- `qwidchain.json`: address, public keys, server and pending payments. No
  secret, but who reads it knows your address.
- `qwidchain.lock`: held while the program runs. One copy runs at a time.

Uninstalling leaves the folder in place. The 24 words are the backup: with them
the wallet can be restored on any computer or phone.

## Password and locking

- At least 10 characters. It is asked for at start, after a lock, before every
  payment and to show the words. Nobody can recover it.
- *Forgot password?* on the locked screen takes the 24 words of the same wallet
  and a new password. Address, history and pending payments stay.
- The wallet locks after 5 minutes without keyboard or mouse input and 2 minutes
  after the window was minimised. macOS also counts a fully covered window as
  minimised. Under Wayland a program is not told that it was minimised: only the
  5 minutes count there. A payment being sent finishes first.
- While a payment is being sent the window cannot be closed.

## Limits

- A program running as the same user can record the password or replace the
  wallet. A desktop has nothing like the phone's key store.
- Whoever gets a copy of `phrase.vault`, for example from a backup of the home
  folder, can guess passwords without limit. Only the password's strength
  protects it.
- Text typed into a field, and the words while shown, cannot be wiped from the
  program's memory.
- While the words are shown, the window is kept out of screenshots on Windows
  and macOS. Linux offers no way to do this, and the screen says so.
- Accounts without 24 words (the wallet website's, a random-key wallet file)
  cannot be imported.

## Building

Needs Go and the system's C compiler (on Windows MSYS2 UCRT64), cmake and
ninja; the Flutter version is in the workflow.

```bash
mobile/build/liboqs-desktop.sh && mobile/build/bind-desktop.sh   # libqwidcore for this system, into mobile/app/native
. mobile/build/env.sh && cd mobile/app
flutter test && flutter analyze
flutter build linux --release        # or windows, macos; Linux needs clang, libgtk-3-dev and libsecret-1-dev
../build/package/linux.sh            # or macos.sh; Windows: Inno Setup with windows.iss
```

`--dart-define=QWID_API=https://<your API>` sets another default server than
`https://wallet.qwid.org`. `QWID_SELFTEST=<file>` makes the program check its
core, write `OK` or the reason into the file, and end.

`.github/workflows/desktop.yml` builds, tests, installs and removes the program
on all three systems. It is started by hand, or by a tag `desktop-v<version>`
(the version of `mobile/app/pubspec.yaml`), which also makes a DRAFT release
with the four files and `SHA256SUMS`. Publishing it is done by hand.

`MACOS_SIGN_IDENTITY` names a certificate for `macos.sh`. Notarisation, and
signing in the workflow, are not written: there is no certificate to test them
with. Each needs one bought first.

## Checklist by hand

Once per release, on real computers. The workflow's machines do not replace it.
Write the date and who did it; an empty field was not done.

| | Windows 10 or 11 | macOS | Linux |
|---|---|---|---|
| Install; the warning of the first start is as described above | | | |
| Install and start as a user whose name has Polish letters (ą, ł, ż) | | | |
| Create a wallet, write the words down, type the asked ones back | | | |
| Restore the same words on another system: same address | | 2026-12-26, owner | |
| Receive | | | 2026-12-25, owner (1.0.0) |
| Send a small amount on mainnet | | | 2026-12-25, owner (1.0.0) |
| Stake | | | 2026-12-25, owner (1.0.0), 1,000 QWD |
| Withdraw rewards, unstake | | | |
| Wrong password; forgotten password; changed password | | | |
| Screenshot while the words are shown: black (Linux: the note) | | | |
| Lock by the button, after 5 minutes, 2 minutes after minimising | | | |
| Sleep with the program open, wake it: locked, then works | | | |
| Start a second copy: it says that the wallet is open | | | |
| `phrase.vault` and `qwidchain.json` copied from another system open | | | |
| Window narrow and wide, 100 % and 200 % scaling | | | |
| Keyboard only: create, send, lock | | | |
| Install a newer version over it: the wallet is there | | | |
| Uninstall: the folder is named and still there; install again: it opens | | | |
