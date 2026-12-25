# QWIDChain Desktop Wallet Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** The phone wallet (`mobile/app`) as an installable program for Windows, macOS and Linux, with its 24 words encrypted under a password.

**Architecture:** The Flutter app gains three platform folders. Its two device interfaces get a second implementation each: `QwidCore` over a Go shared library (`dart:ffi`), `SecretStore` over a password vault in the same library. `Services.desktop` is the one switch; the phones keep their code paths.

**Tech Stack:** Go 1.26.12 with cgo and static liboqs 0.13.0; Flutter 3.50.3; `package:ffi`; GitHub Actions (Windows, macOS, Ubuntu 22.04); Inno Setup, `hdiutil`, `dpkg-deb`.

**Spec:** `docs/superpowers/specs/2026-12-25-desktop-wallet-design.md`

## Global Constraints

- Branch `feature/desktop-wallet` from `dev`, in its own worktree. Commit only named files; end messages with `Co-Authored-By: Claude Opus 5.6 <noreply@anthropic.com>`. Pushing that branch needs the owner's OK (given once for the branch). Never commit `deploy/aws-mainnet`.
- Go: `unset GOROOT; export PATH=/usr/local/go/bin:$PATH`. Flutter: `. mobile/build/env.sh`.
- `mobile/core` keeps importing no node package. No consensus, API or node code changes.
- Words, password and keys never reach a log, the settings file, JSON, the network or the clipboard.
- Vault: Argon2id, 3 passes, 64 MiB, 4 threads, 16-byte salt; AES-256-GCM.
- Password: at least 10 characters. Idle lock 5 minutes; minimised lock 2 minutes (`backgroundLock`, exists). Wide layout from 900 logical pixels.
- Windows 10/11 x64, macOS 12+ (Apple and Intel), Linux x64 from Ubuntu 22.04.
- Every text a user sees is in `app_en.arb` or `lib/l10n/desktop_texts.dart`; no text on a desktop says "phone".
- The 206 Flutter tests that pass today stay green and unedited, apart from added interface members in `test/fakes.dart`.
- Default server: `--dart-define=QWID_API=https://wallet.qwid.org`.

## Review Focus

1. A password with Polish letters, typed as composed or decomposed characters: opens the same vault (Task 1).
2. A disk that is full or read-only while a new password is saved: the old vault still opens (Task 1).
3. A user folder with non-ASCII letters or spaces (`C:\Users\Żółta Łódź`): library, vault and settings work (Tasks 1, 3).
4. The window closed while a payment is being sent: it is not signed a second time after restart (Task 7).
5. The Send page after a payment: empty, so a second click cannot repeat it (Task 9).

## File map

| File | Responsibility |
|---|---|
| `mobile/vault/vault.go` | the vault file: state, seal, open, change, remove |
| `mobile/desktop/bridge/host.go` | method dispatch over `mobile/bind` and the vault; no cgo |
| `mobile/desktop/main.go` | C exports only |
| `mobile/build/{liboqs,bind}-desktop.sh` | static liboqs and the shared library for the host system |
| `mobile/app/lib/core/native_library.dart` | loads the library; one call at a time off the UI thread |
| `mobile/app/lib/core/ffi_core.dart` | `FfiQwidCore implements QwidCore` |
| `mobile/app/lib/storage/password_store.dart` | `PasswordSecretStore implements SecretStore` |
| `mobile/app/lib/desktop/services.dart` | desktop `Services`, data folder, instance lock, packaged self-test |
| `mobile/app/lib/desktop/password_dialog.dart` | asks for a password or a new one |
| `mobile/app/lib/desktop/shell.dart` | wide layout |
| `mobile/app/lib/l10n/desktop_texts.dart` | texts that differ from the phone's |
| `mobile/app/{windows,macos,linux}/` | Flutter runners |
| `.github/workflows/desktop.yml` | builds, starts and packages on each system |

---

### Task 1: The password vault

**Files:** Create `mobile/vault/vault.go`, `mobile/vault/vault_test.go`. Modify `go.mod` (`golang.org/x/text` becomes direct).

**Interfaces - Produces:**
```go
package vault
type State string // "empty", "sealed", "unreadable", "newer"
var ErrPassword, ErrNewer, ErrMissing, ErrShort error
func StateOf(path string) (State, error)
func Seal(path string, secret, password []byte) error
func Open(path string, password []byte) ([]byte, error)
func Change(path string, old, new []byte) error
func Remove(path string) error
```

File: JSON `{"version":1,"kdf":"argon2id","time":3,"memoryKiB":65536,"threads":4,"salt","nonce","data"}`, the last three base64. Associated data: the domain `QWID-phrase-vault-v1`, then version, time, memory, threads as big-endian uint32, then the salt. Accepted on reading: time 1..10, memory 8192..1048576 KiB, threads 1..16, salt 16 bytes, nonce 12. The password is normalised to NFC before Argon2id.

- [ ] **Step 1: Failing tests.** Package variables `params` (tests use 1 pass, 8 MiB) and `writeFile` (fault injection).
  - `TestSealOpenRoundTrip`: opens to the same bytes; file mode 0600 on Unix; the file contains neither secret nor password.
  - `TestDefaultParameters`: a file sealed with the defaults names 3, 65536, 4.
  - `TestWrongPassword`: `errors.Is(err, ErrPassword)`, also when any one byte of `data`, `nonce` or `salt` is changed (loop over every byte).
  - `TestPasswordNormalised`: seal with `"zażółć gęślą"` composed, open with its NFD form.
  - `TestShortPassword`: 9 characters `ErrShort`, 10 pass; `"żółćżółćżó"` is 10.
  - `TestStateOf`: no file `empty`; `{` and memory 2097152 `unreadable`; version 2 `newer`; sealed `sealed`.
  - `TestSealKeepsUnreadable`: Seal over an unreadable file leaves it as `<path>.damaged-<UTC>` and succeeds; over a `newer` file it returns `ErrNewer` and changes nothing.
  - `TestFailedWriteKeepsOld`: with `writeFile` failing, Seal and Change return an error and the old password still opens the old secret; no temporary file is left.
  - `TestChange`: old password refused afterwards, new one opens; a wrong old one changes nothing.
  - `TestPathWithSpacesAndLetters`: works under `Żółta Łódź/`.
- [ ] **Step 2:** `go test ./mobile/vault` - FAIL (undefined).
- [ ] **Step 3: Implement.** Write to `<path>.tmp`, sync, read back and open, compare, rename, sync the folder on Unix. Zero the derived key and the normalised password.
- [ ] **Step 4:** `go test ./mobile/vault -count=1` - PASS; `go vet ./mobile/vault`.
- [ ] **Step 5:** Commit "Desktop wallet: password vault for the recovery phrase".

### Task 2: The shared library

**Files:** Create `mobile/desktop/bridge/host.go`, `host_test.go`, `mobile/desktop/main.go`, `mobile/build/liboqs-desktop.sh`, `mobile/build/bind-desktop.sh`. Modify `mobile/bind/bind.go` (`SetHome`), `mobile/core/roster_build_test.go`.

**Interfaces:**
- Consumes: Task 1.
- Produces:
```go
package bridge
type Host struct{ /* mutex, network, wallet, schemes */ }
func (h *Host) Call(method string, args []byte, secret1, secret2 []byte) ([]byte, error)
```
```c
// NULL on success, else "<code>: <detail>" to free with QwidFree. Overwrites both secrets.
char* QwidCall(const char* method, const uint8_t* args, int64_t argsLen,
               uint8_t* secret1, int64_t len1, uint8_t* secret2, int64_t len2,
               uint8_t** out, int64_t* outLen);
void  QwidFree(void* p);
```
`args` and results are JSON. Exceptions: `newPhrase` and `vaultOpen` return raw bytes; a transaction returns `{"hash","fee","gas","height","bytes"}` with bytes in base64. Method names, argument names and result fields are those of `MainActivity.kt`; a phrase is always `secret1`. A single value (`wordsWithPrefix`, `openingFee`, `parseAmount`, ...) is the JSON value itself.

Added methods: `setHome {"dir"}`; `vaultState {"path"}`; `vaultSeal {"path"}` (secret1 words, secret2 password); `vaultOpen {"path"}` (secret1 password); `vaultChange {"path"}` (old, new); `vaultClear {"path"}`. Codes: `vault_password`, `vault_newer`, `vault_missing`, `password_short`, `vault_fault` for the rest.

- [ ] **Step 1: Failing tests** in `host_test.go`:
  - `TestMethodsMatchAndroid`: the `"name" ->` cases inside `handle(` of `MainActivity.kt` equal `Host`'s methods without the six added; `setSecure` is not among them.
  - `TestCallMatchesBind`: for the first wallet of `core.EmbeddedVectors()`, `openWallet` then `buildTransfer`, `buildOpening`, `buildStake` give the vectors' address and hashes.
  - `TestSecretsOverwritten`: after `openWallet`, `checkPhrase`, `findIdentitySchemes`, `vaultSeal` and `vaultOpen`, also when they fail, the secret slices are all zero.
  - `TestErrorsCarryCodes`: `buildTransfer` without a wallet `wallet_closed: ...`; an unknown method `internal: ...`; a wrong vault password `vault_password: ...`.
  - `TestSetNetworkClosesWallet`: a build after `setNetwork` is `wallet_closed`.
  - `TestConcurrentCalls`: 20 goroutines of `transferFee` under `-race`.
  - In `roster_build_test.go`, `TestRosterBuiltForDesktop`: the same comparison for `liboqs-desktop.sh`.
- [ ] **Step 2:** `go test ./mobile/desktop/... ./mobile/core -run 'Method|Call|Secret|Error|Network|Concurrent|Roster'` - FAIL.
- [ ] **Step 3: Implement.** `main.go` copies nothing secret: it wraps the caller's buffers with `unsafe.Slice` and recovers a panic into `internal: ...`. `SetHome` sets `USERPROFILE` too when `runtime.GOOS == "windows"`.
- [ ] **Step 4: Scripts**, for the system they run on, from the trial's workflow (`git show spike/desktop-core:.github/workflows/spike-desktop-core.yml`): pinned tag and commit, static, position independent, roster only. Output `$MOBILE_SDK/liboqs/desktop/<os>-<arch>/` and `mobile/app/native/<os>/{qwidcore.dll,libqwidcore.dylib,libqwidcore.so}` (ignored by git). Windows links with `-extldflags=-static`; macOS builds arm64 and amd64 and joins them with `lipo`, `MACOSX_DEPLOYMENT_TARGET=12.0`.
- [ ] **Step 5:** `go test -race ./mobile/... -count=1` - PASS; `mobile/build/liboqs-desktop.sh && mobile/build/bind-desktop.sh`; `nm -D mobile/app/native/linux/libqwidcore.so | grep ' T Qwid'` lists both functions.
- [ ] **Step 6:** Commit "Desktop wallet: the signing core as a shared library".

### Task 3: The Dart side of the library

**Files:** Create `mobile/app/lib/core/native_library.dart`, `ffi_core.dart`, `test/ffi_core_test.dart`. Modify `pubspec.yaml` (`ffi`), `lib/core/qwid_core.dart` (share the `WalletInfo` and `SignedTx` decoding).

**Interfaces:**
- Consumes: `QwidCall`, `QwidFree`.
- Produces:
```dart
class NativeLibrary {
  NativeLibrary(String path);
  static String defaultPath(); // beside the executable; macOS: ../Frameworks; Linux: lib/
  Future<Uint8List> call(String method, {Object? args, Uint8List? secret1, Uint8List? secret2});
}
class FfiQwidCore implements QwidCore { FfiQwidCore(NativeLibrary lib); }
```
Failures are `CoreError(code, detail)`; a library that does not load is `CoreError('internal', ...)`.

- [ ] **Step 1: Failing tests** against the real library at `native/linux/`, skipped with a message naming `bind-desktop.sh` when absent, and failing instead of skipping when `CI` is set:
  - self-test passes; vector address and transfer hash equal `../core/testdata/vectors.json`;
  - `buildTransfer` on a closed wallet throws code `wallet_closed`;
  - two calls started together finish in the order they were started;
  - a timer keeps ticking while `vaultSeal` runs (the UI thread is free);
  - the caller's `secret1` is all zero after the call;
  - the library loads from a copy under `Żółta Łódź/`.
- [ ] **Step 2:** `flutter test test/ffi_core_test.dart` - FAIL.
- [ ] **Step 3: Implement.** Secrets go into native memory on the calling side, only addresses cross to `Isolate.run`; calls are chained on one future.
- [ ] **Step 4:** `flutter test && flutter analyze` - all pass.
- [ ] **Step 5:** Commit "Desktop wallet: dart:ffi core".

### Task 4: The password store

**Files:** Create `mobile/app/lib/storage/password_store.dart`, `test/password_store_test.dart`. Modify `lib/l10n/error_texts.dart`, `app_en.arb`.

**Interfaces - Produces:**
```dart
class PasswordPrompt { final String reason; final bool choose; final bool wrong; }
typedef AskPassword = Future<Uint8List?> Function(PasswordPrompt p); // null: cancelled
abstract class VaultCalls { state(); seal(words, password); open(password); change(old, next); clear(); }
class VaultNewer implements Exception {}
class PasswordSecretStore implements SecretStore {
  PasswordSecretStore(VaultCalls vault, AskPassword ask);
  Future<void> changePassword(String reason);
}
```
`NativeVault implements VaultCalls` over `NativeLibrary` and a path.

- [ ] **Step 1: Failing tests** with a fake vault:
  - `readPhrase`: wrong password asks again with `wrong: true`; cancel throws `NotAuthenticated`; no attempt limit.
  - `authenticate` opens the vault and overwrites the words it got.
  - `savePhrase` asks with `choose: true`; cancel throws `NotAuthenticated` and seals nothing.
  - `phraseLost` is true for `unreadable`, false for `empty` and `sealed`; `newer` throws `VaultNewer` from every method, `delete` included.
  - `hasPhrase` false only for `empty`; `deviceLockSet` always true.
  - `changePassword`: current (again when wrong), then new.
  - Every password buffer is zero afterwards.
- [ ] **Step 2:** run - FAIL. **Step 3:** implement; `Session._code` maps `VaultNewer` to `vault_newer`. New texts: `errVaultNewer` "This wallet was saved by a newer version of the program. Install the latest version.", `errVaultPassword` "Wrong password, or the wallet file is damaged.", `errPasswordShort` "Use at least 10 characters."
- [ ] **Step 4:** `flutter test && flutter analyze`. **Step 5:** Commit "Desktop wallet: password store".

### Task 5: The app starts on three systems

**Files:** Create `mobile/app/{windows,macos,linux}/` (`flutter create --platforms=windows,macos,linux --org org.qwid --project-name qwidchain .`, reverting changes to any other file), `lib/desktop/services.dart`, `test/desktop_services_test.dart`, `.github/workflows/desktop.yml`. Modify `lib/main.dart`, `lib/wallet/session.dart` (`Services.desktop`), `.gitignore`.

**Interfaces - Produces:** `Services.desktop` (`bool`, default false);
```dart
Directory desktopDataDir(Map<String, String> env, Directory support); // Windows: %LOCALAPPDATA%\QWIDChain
class InstanceLock { static Future<InstanceLock?> take(Directory dir); } // null: another copy holds it
Future<Services> desktopServices(AskPassword ask, Directory dir);
Future<int> packagedSelfTest(File report); // 0 and "OK", else 1 and the error
```

- [ ] **Step 1: Failing tests:** Windows uses `LOCALAPPDATA`, never `APPDATA`; a second `InstanceLock.take` from a child Dart process returns null and succeeds after the first process is killed; `packagedSelfTest` writes `OK`; phone `deviceServices` unchanged.
- [ ] **Step 2:** run - FAIL. **Step 3:** Implement. The desktop start takes the lock, calls `setHome` with the data folder, and with `QWID_SELFTEST=<file>` in the environment runs only the self-test and exits. A second copy shows "QWIDChain is already open." with a Close button. Until Task 6 `ask` is a plain dialog. The runners bundle the library: CMake `install(FILES ...)` on Windows and Linux, a signed copy into `Frameworks` on macOS. macOS keeps the sandbox with `com.apple.security.network.client`, minimum 12.0. Title "QWIDChain", icons from `mobile/build/icon.py`, first window 1100 x 760, minimum 420 x 640.
- [ ] **Step 4: Workflow.** Jobs `windows-2022`, `macos-15`, `ubuntu-22.04`: cached liboqs, library, `flutter test`, `flutter build <os> --release`, start with `QWID_SELFTEST` (Linux under `xvfb-run`), require `OK`, upload the bundle. Triggers: `workflow_dispatch`, tags `desktop-v*`, and, until the merge only, pushes to `feature/desktop-wallet`. Actions pinned as in `ci.yml`.
- [ ] **Step 5:** `flutter test && flutter analyze` locally; push the branch; all three jobs green. **Checkpoint: report to the owner; the technical risk ends here.**
- [ ] **Step 6:** Commit "Desktop wallet: Windows, macOS and Linux runners".

### Task 6: Passwords on screen

**Files:** Create `lib/desktop/password_dialog.dart`, `test/screens/desktop_password_test.dart`. Modify `lib/app.dart`, `lib/wallet/session.dart`, `lib/screens/{unlock,restore,settings}.dart`, `app_en.arb`.

**Interfaces:** Produces `AskPassword passwordDialog(GlobalKey<NavigatorState> nav)`; `Session.changePassword(String reason)`; `Session.canForgetPassword` (`desktop && wallet != null`).

- [ ] **Step 1: Failing widget tests:**
  - Entering: field `password`, obscured, Enter confirms, Esc cancels; `wrong` shows `errVaultPassword`.
  - Choosing: two fields; 9 characters or a mismatch keep the button off; the text says nobody can recover the password.
  - Locked screen on a desktop: `forgot-password` opens `RestoreScreen(reenter: true)`; the right words and a new password lead to `Stage.ready`; other words give `errWalletMismatch` and `seal` was not called; pending sends are still there.
  - Locked screen: `remove-wallet` asks for DELETE as in Settings, then `Stage.noWallet`; pending sends stay stored under the address.
  - `phraseLost` at start on a desktop: the re-entry screen at once, without a password; without a server it shows the server's error and changes nothing.
  - `VaultNewer` at start: blocked with `errVaultNewer`; neither re-entry nor removal offered.
  - Settings: `change-password`, version, and the releases address with a copy button; on a phone none of these, and the locked screen has only Unlock.
  - Sending asks for the password over the review screen; cancelling sends nothing and stays there.
- [ ] **Step 2:** run - FAIL. **Step 3:** Implement. `reenterPhrase` called while locked ends in `Stage.ready`; the delete dialog moves from Settings into a shared function. Releases address: `https://github.com/qwid-org/qwid-node/releases`.
- [ ] **Step 4:** `flutter test && flutter analyze`. **Step 5:** Commit "Desktop wallet: password screens".

### Task 7: Locking and closing

**Files:** Modify `lib/app.dart`. Test: `test/screens/desktop_lock_test.dart`.

**Interfaces:** Produces `const desktopIdleLock = Duration(minutes: 5)`; `Session.sending` (`bool` getter).

- [ ] **Step 1: Failing tests** with the harness clock: no input for 5 minutes locks; a key or a mouse move at 4:59 starts the time again; a clock that jumps 8 hours (sleep) locks at the next tick; an idle send is not cut and the lock follows once it ends; phones never lock by idleness; an exit request while `sending` is refused with the text "A payment is being sent. Wait until it finishes."; an exit request otherwise calls `closeWallet` once. A send recorded before its first post and then abandoned is, after a new `Session` on the same store, posted again with the same bytes and refused as a new signature.
- [ ] **Step 2:** run - FAIL. **Step 3:** Implement with a `Listener`, a `HardwareKeyboard` handler, the present 10-second timer and `AppLifecycleListener.onExitRequested`, comparing times, not counting ticks. **Step 4:** `flutter test`. **Step 5:** Commit "Desktop wallet: idle lock and safe closing".

### Task 8: Desktop texts, no scanner, screenshots

**Files:** Create `lib/l10n/desktop_texts.dart`, `test/desktop_texts_test.dart`. Modify `lib/app.dart` (delegates), `lib/screens/send.dart`, `lib/screens/create_phrase.dart`, `lib/core/ffi_core.dart`, `windows/runner/flutter_window.cpp`, `macos/Runner/MainFlutterWindow.swift`.

**Interfaces:** Produces `class DesktopTextsEn extends AppLocalizationsEn`; channel `qwidchain/window`, method `setSecure(bool)`.

- [ ] **Step 1: Failing tests:** every key of `app_en.arb` whose text matches `phone|screen lock|fingerprint|\bPIN\b|[Tt]ap |[Ss]can` is overridden, and no override matches it; the app with `desktop: true` uses these texts, with false the phone's; no `scan` button on a desktop; `FfiQwidCore.setSecure` calls the channel on Windows and macOS and nothing on Linux; on Linux the words screen shows "This system cannot block screenshots. Make sure nobody and no program is recording your screen."
- [ ] **Step 2:** run - FAIL. **Step 3:** Implement: `SetWindowDisplayAffinity(WDA_EXCLUDEFROMCAPTURE)`, falling back to `WDA_MONITOR`; `window.sharingType = .none`. "Phone" becomes "computer", the lock check "password", "Tap" "Click". **Step 4:** `flutter test && flutter analyze`; workflow green. **Step 5:** Commit "Desktop wallet: its own texts, no scanner, screenshots blocked where possible".

### Task 9: Wide layout

**Files:** Create `lib/desktop/shell.dart`, `test/screens/desktop_shell_test.dart`. Modify `lib/app.dart`, `lib/screens/{confirm_send,home}.dart`.

**Interfaces:** Produces `class DesktopShell extends StatefulWidget { const DesktopShell(this.session); static DesktopShellState? maybeOf(BuildContext c); }` with `void goHome()`.

- [ ] **Step 1: Failing tests:** at 1100 x 760 the entries Home, Send, Receive, Staking, History, Settings, Lock are shown and each opens its screen; content is at most 720 wide; at 899 wide and on a phone at any width `HomeScreen` is shown without navigation; resizing across 900 keeps typed form text; after a send, Done shows Home, and Send opened again has empty fields; while a payment is sent the navigation is disabled; Esc goes one screen back but not while sending; Tab follows the screen's order; locking removes the shell.
- [ ] **Step 2:** run - FAIL. **Step 3:** Implement with one nested `Navigator` keyed by a `GlobalKey`; choosing an entry replaces its stack. In the shell, Home hides the buttons the navigation already has except Send and Receive. **Step 4:** `flutter test && flutter analyze`; send the owner screenshots of Home, Send, the password dialog and Staking. **Step 5:** Commit "Desktop wallet: wide layout".

### Task 10: Installers

**Files:** Create `mobile/build/package/{windows.iss,macos.sh,linux.sh}`, `mobile/build/package/qwidchain.desktop`. Modify `.github/workflows/desktop.yml`.

- [ ] **Step 1: Windows:** Inno Setup, per user (`PrivilegesRequired=lowest`), into `{localappdata}\Programs\QWIDChain`, Start menu entry, Visual C++ runtime files beside the program. The uninstaller keeps `%LOCALAPPDATA%\QWIDChain` and names it.
- [ ] **Step 2: macOS:** universal `.dmg` with a link to Applications; ad-hoc signed unless a signing identity is in the workflow's secrets.
- [ ] **Step 3: Linux:** `.deb` (depends on `libgtk-3-0`, `libsecret-1-0`) into `/opt/qwidchain`, and a `.tar.gz` of the same bundle with a README naming those two packages.
- [ ] **Step 4: Workflow:** after packaging, install silently, start the INSTALLED program with `QWID_SELFTEST`, require `OK`, uninstall, and check that a file placed in the data folder is still there. `lipo -archs` on program and library prints both architectures. A `desktop-v*` tag creates a DRAFT release with the four files and `SHA256SUMS`; publishing stays with the owner.
- [ ] **Step 5:** workflow green on the branch. Commit "Desktop wallet: installers".

### Task 11: Documentation and tests by hand

**Files:** Create `docs/desktop-wallet.md`. Modify `docs/mobile-wallet.md`, `README.md`, `CLAUDE.md` (build commands and one row of the package table).

- [ ] **Step 1:** Write the guide: installing, checking `SHA256SUMS`, the first-start warnings, where the data lies on each system, forgotten password, honest limits (from the spec), building.
- [ ] **Step 2:** Add the checklist from the spec's "By hand", for Windows 10 or 11, macOS and Linux, with a column for who ran it and when; include a vault file copied from one system to another, a user name with Polish letters, and sleep with the program open.
- [ ] **Step 3:** Remove the `feature/desktop-wallet` trigger from the workflow.
- [ ] **Step 4:** `go test ./mobile/... && (cd mobile/app && flutter test && flutter analyze)`; an Android build and `mobile/build/device-test.sh` still pass (goal 6). Commit "Desktop wallet: guide and checklist".
- [ ] **Step 5 (with the owner):** the checklist, with a small mainnet payment from the owner's coins. Needs Task 12.

### Task 12: The public API on mainnet (independent; separate OK before Step 3)

**Files:** Create `docs/systemd/qwid-api.service`. Modify `docs/api-runbook.md`.

- [ ] **Step 1:** The unit: own user, `TRUST_PROXY=true`, `-node 127.0.0.1 -listen 127.0.0.1:8091 -db /var/lib/qwid-api/index.db -genesis <the mainnet genesis.json>`, restart on failure, `MemoryMax=1G`, the hardening lines of `qwid-node.service`.
- [ ] **Step 2:** Try it on this computer against a local node: `/v1/health` answers, `/v1/network` shows `chainId` 1. Commit "API: systemd unit".
- [ ] **Step 3 (owner's OK for the machine, Virginia proposed):** install the binary and unit, start, wait until `lag` is 0, add `www/deploy/nginx-wallet-api-location.conf` above `location /`, `nginx -t`, reload. The node process is not touched.
- [ ] **Step 4:** From outside: `/v1/health` and `/v1/network` answer 200 over https with chain tag `67b2bae4...`; the wallet site still works; port 8091 is closed; the node's block times and memory are unchanged after an hour.
