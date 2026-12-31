# Website runbook (`cmd/website`)

Operating the multi-user public wallet website. Environment variables are listed in CLAUDE.md
("Service/web env vars").

## Starting it

    go run cmd/website/main.go <node_ip> <port> <wallet_num>
    go run cmd/website/main.go 127.0.0.1 9090 255

- `<wallet_num>` is the paying wallet (welcome payments). Use a dedicated wallet, made with
  `go run cmd/generateNewWallet/main.go` under its own number and funded with the faucet budget only.
  It must not be the node's wallet (wallet 0, which produces and stakes) or the operator of any
  delegated account: the website asks its node (`WALL`, `VALS`) at start and refuses to run
  ("Refusing to start: wallet N is the node's own wallet ..." / "... an operator of delegated account
  D ..."). A node that does not answer both also stops the start. The paying wallet stays in the node's
  wallet directory (`~/.qwid/wallet/<n>/`): the node verifies the website's signed requests against its
  local wallet files. The website first sends a request naming its wallet's address, which makes a node
  that listed its wallets before this one was made list them again; if the start still stops with
  `the node did not answer which wallet it runs (WALL: "Invalid signature")` while the node runs,
  restart the node (wallet made after it started).
- Welcome payments are signed at gas price `WELCOME_GAS_PRICE` (empty: 10; a whole number from 1
  to 100000, anything else stops the start). Raise it when the node's pool is full of transactions
  paying more: the paying wallet must then hold the welcome amount plus that larger fee.
- Run the website against a node of the same release. Before it retries a welcome payment or an
  account opening it reads the node's height and rewind sequence with RPC `TIPS`; an older node does
  not answer `TIPS`, so the website keeps every welcome claim and opening record and retries none
  until the node is upgraded.
- `SALE_DEPLOY_BLOCK` is the Ethereum block of the QwidSale deployment (a decimal number; unset is 0).
  The Buy QWD page scans delivery logs from the later of that block and the purchase's own block,
  at most 10,000 blocks at a time (a range the provider refuses is halved for the next poll, down
  to one block); a range that reached the newest block is scanned again. Set it in
  production: unset, a purchase whose block the page never stored is scanned from block 0. A value
  that is not a decimal block number makes the sale unavailable.
  The other `SALE_*` variables are listed in CLAUDE.md.
- The website listens on 127.0.0.1 and expects a TLS reverse proxy in front (`TRUST_PROXY=true`
  there). Set `WEBSITE_PUBLIC_URL` to the site's public https URL, or have the proxy set
  `X-Forwarded-Proto` and pass the public Host (nginx: `proxy_set_header X-Forwarded-Proto $scheme;`
  and `proxy_set_header Host $host;`): without either, every form POST (login, registration, sends)
  is refused as cross-origin. To serve the network directly set `BIND_ADDRESS=0.0.0.0` and
  `WEBSITE_PUBLIC_URL`. Start-up warns whenever `WEBSITE_PUBLIC_URL` is unset.

## Files

Under `~/.qwid/website/`:

| File | What it is |
|---|---|
| `users.json` | the account registry (login name, password hash, wallet directory, address, email state, the welcome claim and the account opening it sent) |
| `users.json.journal` | the registry changes not yet written into `users.json`: each change is appended here and synced before the site acts on it; `users.json` is rewritten whole, and this file removed, at start, at a clean stop and whenever the journal grows to the size of `users.json` (at least 1 MiB). Absent after a clean stop. It belongs to the `users.json` beside it |
| `users.json.journal.lock` | empty; the website's lock on this directory (below). It stays after a stop and is harmless; a backup need not hold it |
| `users/<address>#g<unix>/wallet0.json` | one user's wallet file, encrypted with the user's password |
| `email_verifications.json` | pending confirmation and release links (SHA-256 of each token) |
| `faucet.json` | the lifetime welcome budget spent so far; at start it is set from the welcome claims in `users.json` (a `WARNING:` names any difference), so restore the two together |
| `device_key` | the trusted-device key (below) |

Back up the whole directory, with the website stopped: a copy taken while it runs can pair `users.json`
with a journal that does not belong to it, and a start on such a pair is refused (below). After a clean
stop the directory holds no `users.json.journal`. To restore, stop the website, put the backup in place
and delete a `users.json.journal` the backup does not hold - the only time that file may be deleted; a
journal left beside a restored `users.json` either replays changes into it or refuses the start. The
wallet files are encrypted with their users' passwords; the server cannot open them and holds no
recovery phrase for them.

Run one website per directory: two processes appending to one journal would damage it, so the website
locks the directory (`users.json.journal.lock`, released with the process), and a second website started
on it stops at once with `Failed to initialize user registry: another process holds .../users.json - run
one website per directory`.

Editing `users.json` by hand (`kyc_approved`, `sale_voucher_usd`): stop the website and check that
`users.json.journal` is absent. If it is there (a kill, a crash, or a stop that logged `WARNING:
users.json: folding its journal failed`), start the website and stop it once first, then edit. A start
after an edit while the journal held changes is refused with `users.json changed while its journal holds
N changes not in it - restore the pair, start and stop once, then edit`: put back the `users.json` the
journal belongs to (undo the edit byte for byte, or restore the backup pair), start and stop once, then
make the edit again. A damaged record in the middle of the journal refuses the start too (`journal
.../users.json.journal: the record at offset N is damaged - restore users.json and its journal together
from a backup`); a record a stop cut short at its end is dropped with a `WARNING:` naming its size.

Registry changes are appended to `users.json.journal` and synced; `users.json` itself (when the journal
is folded into it) and the other files are written to a temporary file, synced and renamed into place.
When the directory cannot be synced after creating the journal or after a rename (a failing disk, a
filesystem that refuses a directory sync), the log shows `WARNING: written, but not yet durable: <file>:
<error> - kept; a power cut before the next save may lose it`. The new content is in place and the site
goes on, except for the three acts it records before doing them, which it withholds:

- a KYC voucher is not signed ("Voucher signing is unavailable"), and its amount stays charged to the
  user's budget;
- a welcome payment is not sent ("The welcome payment could not be recorded"); the claim stays and is
  released, with its budget, about a day later, once the payment can no longer land;
- an account opening is not sent; the account cannot send for about a day, and its pages say the
  registration was sent.

Check the disk. On a filesystem whose directory sync always fails these three never happen.

## Addresses in the files

Users see and type addresses as `qwd2…` (42 characters with a checksum; the pages also
take `0x` and 40 hex digits and refuse bare hex). **`users.json` keeps the `address` of
every account as 40 hex digits**, as before, and so do the wallet files and the logs: when
you edit or compare an account's address by hand you work with hex. The site's replies
carry both (`address` and `addressHex`), and the explorer shows both forms of any address.

## Trusted-device cookies (`device_key`)

A browser that logged in to an account successfully gets the `qwid_device` cookie (180 days, HttpOnly,
SameSite=Strict). It is an HMAC of the account, its password hash, its generation (its creation time)
and the issue time under the 32 random bytes in
`~/.qwid/website/device_key`, which the website makes at its first start (mode 0600). A login carrying
a valid cookie for its account skips the per-source login limiter and the account-wide failure ceiling
(50 failures per 15 minutes, which strangers can fill with wrong passwords) and has its own bounds: 5
failures per 15 minutes per account and cookie, and 10 login attempts per cookie, 20 per account and 60
per source address (IPv6: per /64, 240 per /48) in that window, successful ones included (each is
charged before the password is checked).

- **Revoke every cookie** (key leaked, server copied, or as routine): stop the website, delete
  `device_key`, start it. A new key is made; every browser falls back to the untrusted limits until
  its next successful login.
- A `device_key` that is not exactly 32 bytes stops the start with a message saying to delete it.
- A password change revokes the account's cookies and ends its sessions; the browser that made the
  change goes on with a new session. While a change is not settled (its last write failed or the
  site stopped during it) no cookie of the account counts; its next login settles it. Without a password change there is no per-account revocation. A
  released unconfirmed sign-up's cookies are void for the account registered after it under the same
  address (another generation). Cookies of versions 1 and 2, issued before these rules, are void: each browser
  falls back to the untrusted limits until its next successful login.
  A cookie only relaxes rate limits; it is no credential - every login still needs the password.

## Recovering a website account

Website accounts are created without a 24-word recovery phrase (the phrase would have to cross the
network). The wallet file and its password are the backup. Each website wallet file also holds an
encrypted file recovery root, from which the account's recovery commitment was derived when the account
opened on chain; it opens only with the user's password.

Wallet files are of version 2 (README, "Wallet file version 2"): a user's file moves at the user's
first login with this version, and a copy of it as it was stays next to it as
`wallet0.json.pre-v2-<time>`. The user is told once if the move left something out (it is then only
in that copy). An older website cannot open a version 2 file: every login of a moved account answers
"Your wallet could not be opened" and the server log says "Account1 init failed: wrong password".
Rolling back the website means restoring each moved user's `pre-v2` copy; keys made since are not in it.

The website itself has no recovery flow: when a user's keys must be replaced (a signature scheme of the
chain is broken) or the user wants the account outside the website, the user does it with the web UI
or `recoverKey`, on a copy of their wallet file:

1. Find the account in `users.json` (its login name, or its address) and note its wallet directory
   `users/<address>#g<unix>`.
2. Give the user a copy of `users/<address>#g<unix>/wallet0.json` over a channel you would trust with
   the encrypted file (it is useless without the password, but it is the offline-guessing material).
   Never ask for the password.
3. On the user's machine, with its own node: place the file as wallet `<n>`, a number not used
   there, as `~/.qwid/wallet/<n>/wallet<n>.json` (the file's own `wallet_number` does not matter; the
   file is read and written back under `<n>`).
4. Load it with the user's password: web UI "Load wallet" `<n>` (`go run cmd/webui/main.go`), or
   `go run ./cmd/recoverKey prepare -wallet <n>`. The address shown must be the account's address in
   `users.json`. The web UI's recovery page (bind, then reveal) and `recoverKey prepare|bind|reveal`
   use the file recovery root as they would a phrase.
5. Leave the website's own file untouched.

Walk-through on a copy (2026-12-09, branch `fix/r4-web`): a wallet made as registration makes it
(`EnableFileRecovery`, `GenerateIdentityAccounts`, `StoreJSON` in `users/alice@example.org#g1700000000`)
was copied to `~/.qwid/wallet/7/wallet7.json` of another HOME and loaded with `wallet.LoadJSON(7, ...)`
- what the web UI's "Load wallet" and `recoverKey -wallet 7` call: a wrong password was refused, the
right one gave the same address and the same recovery commitment, the copy signed, and the website's
file was unchanged.

## Network wording (CHAIN_ID)

`CHAIN_ID` is the chain the website signs for and words its page, welcome
messages and mails for: `1` is QWID mainnet, any other id a test network.
Unset, it is the compiled default (23, a test network). On a test
network the texts say "testnet" and "test QWD" and that the funds have no
value; on mainnet they say the funds are real. A value that is not a whole
number 1..32767 stops the start. Set the one
of the node's genesis config (`chain_id`; the mainnet needs `CHAIN_ID=1`): at
start the website compares it with its node's and stops when they differ
("Check CHAIN_ID and the configured node"); when the node is reached only
later, the site stays up and refuses to sign.
