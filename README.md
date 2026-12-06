# Node go QWID

![CI](https://github.com/qwid-org/qwid-node/actions/workflows/ci.yml/badge.svg)

Works for Ubuntu 24.04 and Go 1.26.11. The build toolchain is pinned in `go.mod`
(`toolchain go1.26.11`; the language floor stays at 1.23.6), so with the default
`GOTOOLCHAIN=auto` any installed Go ≥ 1.23.6 fetches 1.26.11 automatically when
building.

Only one network interface should be with external public IP

## Server requirements for a node

Measured on the current public testnet (reset 2026-11-27):

| | Minimum | Recommended |
|---|---|---|
| OS | Ubuntu 24.04, x86-64 | Ubuntu 24.04, x86-64 |
| CPU | 2 cores | 4 cores |
| RAM | 4 GB | 8 GB (the node uses about 3.5 GB) |
| Disk | 100 GB SSD | 250 GB+ NVMe SSD |
| Network | public IPv4, 10 Mbit/s | public IPv4, 100 Mbit/s |

- **Disk growth:** the database reached about 27 GB in the first three days
  of this testnet (stress tests included). Plan for several GB a day and watch
  `~/.qwid/db`. Logs (`-log`) add roughly 1 GB a day in `~/.qwid/logs`; delete
  old ones or run without `-log`.
- **Inbound TCP ports (open them):** 19023 (transactions), 18023 (nonce),
  17023 (self-nonce), 16023 (sync).
- **Keep closed:** 19009 (wallet <-> node RPC), bound to 127.0.0.1 by
  default. Never expose it.
- **Keys:** the node signs nonces and blocks with the operator wallet in
  `~/.qwid/wallet` on the same machine (encrypted with its password). Generate
  it on the node with `go run cmd/generateNewWallet/main.go`, and keep a copy
  of the recovery phrase offline.
- **Genesis:** the live public testnet runs on
  `genesis/config/genesis_internal_tests.json` (see below). A node with any
  other genesis file is on a different chain and cannot sync.
- **Network binding:** every signature (transactions, nonces, block headers,
  signed wallet requests) and every recovery secret and RANDAO seed is bound to
  the network's *ChainTag*, a hash of the exact `genesis.json` (signature
  excluded). Wallets and tools that sign (Qt wallet, web UI, website,
  sendingTransaction, recoverKey, saleBot) take the tag from a reachable node of
  the same network and refuse to sign until they have it; they stop signing if
  their node moves to another network (restart them). The node takes the tag from
  its stored genesis block and **refuses to start when `genesis.json` differs from
  its database** - restore the right file, or delete the database to start a new
  chain. The tag is "this exact genesis config": a network restarted from an
  unchanged `genesis.json`, or a mainnet config equal to a public test config,
  shares the tag and old transactions can be replayed on it - every network and
  every restart must differ in the config (e.g. its `date` field). Test vectors
  for other implementations: `docs/chain-tag-vectors.md`.

Install prerequisites

    sudo apt update
    sudo apt install librocksdb-dev
    sudo apt install libpulse-dev
    sudo apt install libzmq3-dev
    sudo apt install pkg-config
    sudo apt install build-essential
    sudo apt install qtbase5-dev qtchooser qt5-qmake qtbase5-dev-tools
    sudo apt install astyle cmake gcc ninja-build libssl-dev python3-pytest python3-pytest-xdist unzip xsltproc doxygen graphviz python3-yaml valgrind
    sudo apt install nano git
    git config --global credential.helper store

Install RocksDB:

    git clone https://github.com/facebook/rocksdb.git
    cd rocksdb
    git checkout v10.4.2
    make static_lib
    sudo make install-static
    sudo ldconfig

Install OQS library:

    git clone https://github.com/open-quantum-safe/liboqs.git
    cd liboqs/
    git checkout 0.13.0
    
Compile OQS with `-DBUILD_SHARED_LIBS=ON` and install
    
    mkdir build && cd build
    cmake -S liboqs -GNinja -DOQS_BUILD_ONLY_LIB=ON -DBUILD_SHARED_LIBS=ON ..    
    ninja
    sudo ninja install
    cd ~/

Install Go 1.26.11 if not installed (matches the toolchain pinned in `go.mod`):

    wget https://go.dev/dl/go1.26.11.linux-amd64.tar.gz
    sudo rm -rf /usr/local/go && sudo tar -C /usr/local -xzf go1.26.11.linux-amd64.tar.gz

Add on the end of ~/.bashrc

    export PATH=$PATH:/usr/local/go/bin

reload shell:

    bash

check instalation of go

    go version

Follow instruction from https://github.com/open-quantum-safe/liboqs-go.git in order to install go wrapper to oqs. Finally

    git clone --depth=1 https://github.com/open-quantum-safe/liboqs-go

Edit: liboqs-go/.config/liboqs-go.pc

and should be like this:

    LIBOQS_INCLUDE_DIR=/usr/local/include
    LIBOQS_LIB_DIR=/usr/local/lib
    
    Name: liboqs-go
    Description: Go bindings for liboqs, a C library for quantum resistant cryptography
    Version: 0.13.0-dev
    Cflags: -I${LIBOQS_INCLUDE_DIR}
    Ldflags: '-extldflags "-Wl,-stack_size -Wl,0x1000000"'
    Libs: -L${LIBOQS_LIB_DIR} -loqs

On the end of ~/.bashrc write this line:

    export PKG_CONFIG_PATH=$PKG_CONFIG_PATH:$HOME/liboqs-go/.config
    

Reload shell and dynamic libraries

    bash
    go clean -cache
    sudo ldconfig -v | grep oqs

Clone project source code

    git clone https://github.com/qwid-org/qwid-node.git
    cd qwid-node

install go modules

    go get ./...

    mkdir -p ~/.qwid/genesis/config

Copy the genesis config of the live public testnet:

    cp genesis/config/genesis_internal_tests.json ~/.qwid/genesis/config/genesis.json

Since stage 2B the shipped configs no longer load: their addresses predate
identity addresses (an address derived from a wallet's two keys), and the
chain owner regenerates them with the operators' wallets. To build, sign and
check a new genesis config (a new network or a restart), follow
`docs/genesis-procedure.md`: each operator prints its identity address and
both public keys with `go run ./cmd/genesisTool keys -wallet N`, the owner
assembles the config with a new `date`, the genesis operator signs it with
`go run ./cmd/genesisTool sign -genesis genesis.json -wallet N`, and every
operator checks `go run ./cmd/genesisTool tag -genesis genesis.json` gives the
same ChainTag.

Copy env file and change accordingly.

    cp .qwid/.env ~/.qwid/.env

Edit ~/.qwid/.env

    DELEGATED_ACCOUNT= any larger rather than 5 but less than 255
    REWARD_PERCENTAGE= any value 0 <= x <= 500    500 ==> means 50% reward to operator
    NODE_IP= your external IP
    WHITELIST_IP= (optional) an IP to EXEMPT from banning and rate-limiting (it is never banned) — e.g. a trusted peer or your own monitoring host. Leave unset to enforce the limits on every peer.
    HEIGHT_OF_NETWORK= current height of network, to speed up syncing. Can be any > 1 but less than blockchain number of mined blocks

Optional node settings (leave unset for the secure defaults):

    RPC_BIND_ADDRESS= host the internal wallet<->node RPC binds to. Defaults to 127.0.0.1 (loopback only). Only set this if you deliberately run the wallet/UI on a different host than the node, and understand it exposes unauthenticated RPC operations (e.g. TRAN) to that network.
    NODE_IP_SELF_NONCE= IP used for the self-nonce connection; leave unset for the default local behaviour.


In the case you are the first who run blockchain and generate genesis block you need to set in .env: DELEGATED_ACCOUNT=1. In other case if you join to other node which is running you can choose unique DELEGATED_ACCOUNT > 1 and < 255.

Ports TCP needed to be opened:

    TransactionTopic: 19023,
    NonceTopic:       18023,
    SelfNonceTopic:   17023,
    SyncTopic:        16023,

Internal port — bound to loopback (127.0.0.1) by default and must NOT be exposed to the public network:

    19009 - wallet <-> node RPC. Loopback-only unless you override RPC_BIND_ADDRESS (see above). Keep it firewalled.

To create account and manage wallet:

    go run cmd/generateNewWallet/main.go

Run Node:

    go run cmd/mining/main.go 178.182.254.9
 
Run GUI (requires Qt5):

    go run cmd/gui/main.go

Run Web UI (alternative to Qt GUI):

    go run cmd/webui/main.go [node_ip] [port]

Examples:

    go run cmd/webui/main.go                    # connects to 127.0.0.1, serves on port 8080
    go run cmd/webui/main.go 192.168.1.100      # connects to specific node IP
    go run cmd/webui/main.go 192.168.1.100 3000 # custom node IP and port

Then open http://localhost:8080 (or your custom port) in a web browser.

Web UI Features:
- **Wallet**: Load wallet, change password, create a new wallet — note that a wallet created here has **no** 24-word recovery phrase (the phrase never travels over HTTP); its encrypted file is the only backup. See "Wallet backup & recovery" below.
- **Account**: View balances, staking details, network stats
- **Send**: Send QWD with locked amounts, multi-sig, smart contract data
- **Staking**: Stake, unstake, withdraw rewards
- **History**: View sent and received transactions
- **Details**: Search by transaction hash, address, or block height
- **Escrow**: Configure transaction delay and multi-signature settings
- **Smart Contract**: Call smart contract view functions
- **Vote**: Vote on encryption algorithm changes
- **DEX**: Trade tokens, add/remove liquidity

Press Ctrl+C to stop the web server.

Run Public Wallet Website (multi-user):

    go run cmd/website/main.go <node_ip> <port> <wallet_num>

Examples:

    go run cmd/website/main.go 127.0.0.1 9090 0

Then open http://localhost:9090 in a web browser. Users register with username+password and each gets their own wallet.

Website Features:
- **Multi-user**: Each user registers and gets a unique quantum-resistant wallet. These wallets have **no** 24-word recovery phrase (it would have to cross the network) — the server-side encrypted wallet file and the user's password are the only way back in; see "Wallet backup & recovery"
- **Dashboard**: View balance, staking, rewards, network stats, receive address
- **Send**: Send QWD to any address or delegated account
- **Staking**: Stake, unstake, withdraw rewards to any delegated account
- **History**: View sent and received transaction history
- **DEX**: Browse tokens, view pool info, buy/sell tokens, manage liquidity
- **Explorer**: Search by transaction hash, block height, or account address
- **Settings**: Change password (see "Wallet backup & recovery" below)

User wallets are stored at `~/.qwid/website/users/<username>/`. The node operator's wallet (specified via CLI args) is used for RPC message signing.

Public website deployment (security)

When running `cmd/website` on a public host, terminate TLS at a reverse proxy and set:

    BIND_ADDRESS=127.0.0.1                  # bind the HTTP listener to loopback so plaintext HTTP is never exposed directly (put TLS on the proxy). Default: all interfaces.
    TRUST_PROXY=true                        # trust the X-Forwarded-For client IP — ONLY set this when actually behind a trusted proxy, otherwise clients can spoof their IP to evade rate limits.
    CORS_ALLOWED_ORIGINS=https://your.site  # comma-separated allowlist; only these origins are reflected in CORS responses. Default: none.
    COOKIE_INSECURE=true                    # ONLY for local HTTP development. Leave unset in production so the session cookie is marked Secure.
    SMTP_USER=... SMTP_PASS=...             # optional, for email features.

The read-only `cmd/explorer` also honours `BIND_ADDRESS` (defaults to all interfaces); restrict it the same way behind a proxy.

Wallet backup & recovery

Only two creation flows produce a wallet with a recovery phrase. Which flow you
used decides what your backup is:

| Creation flow | Recovery phrase? | Your only backup |
|---|---|---|
| `go run cmd/generateNewWallet/main.go` (CLI) | **yes**, 24 BIP39 words | the phrase (plus, optionally, the wallet file) |
| Qt GUI, "Restore keys from recovery phrase" | **yes** — it restores an existing phrase | the phrase |
| Web UI (`cmd/webui`), "Create New Wallet" button | **no** | the encrypted wallet file + its password |
| Public website (`cmd/website`) registration | **no** | the encrypted wallet file + its password |
| Any wallet created before this feature existed | **no**, and never can | the encrypted wallet file + its password |

- Wallets created by the **CLI generator** are generated **from a 24-word BIP39
  recovery phrase**. The phrase is shown once, before the wallet is created, and
  you must type three of its words back to continue. Keep it offline: it derives
  every key of the wallet, for the current signature schemes and any the chain
  votes in later.
- To restore on a clean machine, run `go run cmd/generateNewWallet/main.go` and
  pick the restore option. The same phrase always rebuilds the same addresses.
  Use a **free wallet number**: the generator refuses to overwrite an occupied
  one unless you type an explicit confirmation naming that wallet number, because
  overwriting destroys the keys in that file for good.
- The phrase is only ever handled by the CLI generator and the Qt GUI. It is
  never served over HTTP, so `/api/wallet/mnemonic` returns an explanation
  instead — and, for the same reason, **wallets created through the Web UI or
  the public website have no recovery phrase at all**. Their keys are random and
  exist in exactly one place: the AES-256-GCM / Argon2id-encrypted wallet file.
  Back that file up, with its password, or the funds are unrecoverable.
- Wallets created before this change have no phrase — a post-quantum secret key
  is far too large to encode as one (CW-M2). Back up their AES-256-GCM /
  Argon2id-encrypted wallet file instead.
- If the chain votes in a new signature scheme, a wallet **with** a phrase
  derives the new key from it automatically. A wallet **without** one refuses,
  loudly, instead of minting a random replacement identity: the node keeps
  following the chain but cannot sign under the new scheme until you restore the
  wallet from a phrase or a wallet-file backup.
- Passwords must be at least 8 characters on password-change and website-registration flows.

Encryption schemes summary:

    ┌───────────────────────────┬───────┬─────────┬───────────┬────────┬─────────┐
    │          schemat          │  pk   │   sig   │ verify µs │ ver/s  │ sign µs │
    ├───────────────────────────┼───────┼─────────┼───────────┼────────┼─────────┤
    │ ML-DSA-44                 │ 1312  │ 2420    │ 10,97     │ 91 183 │ 35,6    │
    ├───────────────────────────┼───────┼─────────┼───────────┼────────┼─────────┤
    │ MAYO-2                    │ 4912  │ 186     │ 13,43     │ 74 438 │ 49,2    │
    ├───────────────────────────┼───────┼─────────┼───────────┼────────┼─────────┤
    │ ML-DSA-65                 │ 1952  │ 3309    │ 17,92     │ 55 800 │ 55,5    │
    ├───────────────────────────┼───────┼─────────┼───────────┼────────┼─────────┤
    │ Falcon-padded-512         │ 897   │ 666     │ 23,71     │ 42 178 │ 138,3   │
    ├───────────────────────────┼───────┼─────────┼───────────┼────────┼─────────┤
    │ Falcon-512                │ 897   │ 752/656 │ 23,87     │ 41 901 │ 140,0   │
    ├───────────────────────────┼───────┼─────────┼───────────┼────────┼─────────┤
    │ ML-DSA-87                 │ 2592  │ 4627    │ 26,17     │ 38 207 │ 62,9    │
    ├───────────────────────────┼───────┼─────────┼───────────┼────────┼─────────┤
    │ SNOVA_37_17_2             │ 9842  │ 124     │ 32,36     │ 30 903 │ 185,3   │
    ├───────────────────────────┼───────┼─────────┼───────────┼────────┼─────────┤
    │ SNOVA_25_8_3              │ 2320  │ 165     │ 36,98     │ 27 044 │ 163,5   │
    ├───────────────────────────┼───────┼─────────┼───────────┼────────┼─────────┤
    │ OV-Ip-pkc                 │ 43576 │ 128     │ 38,58     │ 25 924 │ 13,9    │
    ├───────────────────────────┼───────┼─────────┼───────────┼────────┼─────────┤
    │ MAYO-1                    │ 1420  │ 454     │ 44,15     │ 22 652 │ 91,4    │
    ├───────────────────────────┼───────┼─────────┼───────────┼────────┼─────────┤
    │ SNOVA_24_5_4              │ 1016  │ 248     │ 45,33     │ 22 060 │ 228,2   │
    ├───────────────────────────┼───────┼─────────┼───────────┼────────┼─────────┤
    │ OV-Is-pkc                 │ 66576 │ 96      │ 45,67     │ 21 898 │ 14,8    │
    ├───────────────────────────┼───────┼─────────┼───────────┼────────┼─────────┤
    │ Falcon-1024               │ 1793  │ 1273    │ 46,67     │ 21 429 │ 277,7   │
    ├───────────────────────────┼───────┼─────────┼───────────┼────────┼─────────┤
    │ MAYO-3                    │ 2986  │ 681     │ 94,47     │ 10 585 │ 202,3   │
    ├───────────────────────────┼───────┼─────────┼───────────┼────────┼─────────┤
    │ SNOVA_37_8_4              │ 4112  │ 376     │ 136,28    │ 7 338  │ 643,5   │
    ├───────────────────────────┼───────┼─────────┼───────────┼────────┼─────────┤
    │ MAYO-5                    │ 5554  │ 964     │ 214,33    │ 4 666  │ 467,9   │
    └───────────────────────────┴───────┴─────────┴───────────┴────────┴─────────┘

## Oracles in smart contracts

Every QWID block seals two consensus oracle values: the price, a median of
staked-node submissions verified by oracle proofs, and RAND, the block's RANDAO
value built from the producers' committed-then-revealed seeds
(`docs/oracle-randomness-limitation.md`). Smart contracts read them through two
precompiled contracts:

| Precompile | Address | Value                           |
|---|---|---------------------------------|
| Price oracle | `0x0000000000000000000000000000000000000100` | QWD/USD (raw consensus `int64`) |
| RAND oracle  | `0x0000000000000000000000000000000000000101` | consensus randomness (`int64`)  |

For now every node submits a fixed QWD/USD price of 0.1 USD per QWD (`oracles.FixedQWDUSDPrice` = 10000000 in 8-decimal fixed point), so the oracle reads 0.1 until a market feed replaces it.

Calling convention: input is ignored; the return value is one 32-byte word
holding the value sealed in the block that contains YOUR transaction
(deterministic on every node). A value of 0 means the oracle is not
established yet (e.g. the first blocks after genesis). Each read costs a
fixed 100 gas.

Solidity example:

    function priceQWDUSD() internal view returns (uint256 price) {
        (bool ok, bytes memory out) = address(0x100).staticcall("");
        require(ok && out.length == 32, "price oracle unavailable");
        price = abi.decode(out, (uint256));
    }

    function randomness() internal view returns (uint256 rand) {
        (bool ok, bytes memory out) = address(0x101).staticcall("");
        require(ok && out.length == 32, "rand oracle unavailable");
        rand = abi.decode(out, (uint256));
    }

**Randomness warning:** the RAND value of a block is public the moment the
block exists, and the block producer sees it first. Never settle a bet with
randomness from the same block the bet was placed in — close entries at a
chosen block height and draw only in a strictly LATER block.

A complete worked example — a QWD price-direction game using both oracles with
the commit-first randomness pattern — is in `smartContracts/oracleDemo.sol`
(library `QwidOracles` + contract `BtcUpDown`). A token that the node registers
for the DEX and that uses both oracles (mint/redeem at the oracle price, a prize
draw with RAND) is in `smartContracts/oracleToken.sol`. Compile with the official
static solc release and the `paris` EVM target, exactly as the web UI does:

    solc --evm-version paris --bin --abi smartContracts/oracleDemo.sol

## Tests and CI

With the prerequisites above installed, run the test suite:

    go test ./...

If you don't have Qt5 installed, skip the Qt-based commands (`cmd/gui`,
`cmd/sendingTransaction`), which need a full Qt build toolchain:

    go test $(go list ./... | grep -vE '/cmd/gui|/cmd/sendingTransaction')

Continuous integration (`.github/workflows/ci.yml`) runs `go build`, `go vet`
and `go test` on every push and pull request to `main` and `dev`. It builds
RocksDB v10.4.2 (static) and liboqs 0.13.0 (shared) from source into a cached
prefix, sets the matching `CGO_CFLAGS`/`CGO_LDFLAGS`/`PKG_CONFIG_PATH`, and
excludes the Qt commands.

## Key recovery after a signature-scheme change

Every QWID account has keys of two different post-quantum signature schemes:
a primary key and a spare key. Only one of them is published when you open
the account; the spare is represented on chain by its **address** (a hash of
its public key) until you need it, so an attacker who breaks a scheme has
nothing of your spare to work on. Validators can vote to **pause** a scheme
that is presumed broken and to **replace** it with a new one. A paused scheme
can no longer approve anything, so you need a key of a working scheme,
registered on chain, before you can use your account under it.

### Before anything goes wrong

1. **Create your wallet with a recovery phrase** using the CLI generator, with
   your node running:

       go run cmd/generateNewWallet/main.go [node_ip]

   It asks the node which schemes are in force (default `127.0.0.1`). It signs
   nothing and needs no ChainTag, but the recovery commitment of your account is
   derived later, per network, by a tool that has fetched the tag from its node.
   Write the 24 words down and keep them offline: the phrase is the only backup
   that can recreate your keys for any future scheme. Wallets created in the web
   UI or on the public website have **no** phrase and cannot use the recovery
   below.
2. **Open your account.** In the web UI, on the Send tab, tick
   **Include Public Key** and send (amount 0, to your own address - both are
   filled in for you). This one registration publishes your first key and
   commits to two things, both taking effect at once:
   - your **spare key's address** (`spareCommit`): the spare's public key
     stays unpublished;
   - your **recovery commitment** (`recoveryCommit`): a hash of a one-time
     secret derived from your phrase.

   Until the account has a spare (committed or registered) it can send
   nothing but key registrations. You can see both commitments in the web
   UI's public-key information.
3. **Later changes wait.** A registration that changes your commitments takes
   effect after 60,480 blocks (about one week); if a scheme is paused as
   broken before then, the change is voided.

On an **escrow** account a commitment change waits for the escrow delay (and
can be cancelled during it); on a **multi-signature** account it needs the
required approvals. Only then does its one-week maturity start.

### Case 1: your key's scheme is paused or replaced, your spare's still works

This is the usual case and needs no recovery tool. In the web UI tick
**Include Public Key** and send. If your registered key belongs to a paused
scheme, the web UI registers your **committed spare** instead, signed by the
spare itself: matching the committed address is what authorises it, so no
paused key has to vouch for it. Then register the key of the new scheme the
same way (tick **Register Paused public key** for a scheme that is still
paused); it is signed by your now-registered spare.

### Case 2: none of your registered keys works any more

For example, the new scheme was un-paused before you registered its key, so
your spare is paused too. You can still register a key of the current scheme
with the recovery tool, if:

- your wallet has a recovery phrase;
- your account had an effective recovery commitment (see above);
- your account has funds for the fee;
- a node is running, with your wallet file in `~/.qwid/wallet/<N>`.

Recovery takes two transactions, at least one hour apart. Signature schemes
play no part in it: what proves ownership is the secret derived from your
phrase.

**In the web UI**, load the wallet and open the **Recovery** tab. It tells
you whether your account needs recovering and by which route, then walks you
through both steps: **Send bind** (paid by another wallet on the same
machine, whose number and password you enter there; it is opened only to sign)
and, once the bind is old enough, **Send reveal**. Your phrase and the
recovery secret never leave the machine running the web UI.

**From the command line**, the same steps are:

1. **Prepare.** The tool derives your new key and the recovery secret from the
   phrase and prints the bind data:

       go run cmd/recoverKey/main.go prepare -wallet <N>

2. **Bind.** Send the printed data from any funded wallet `<P>` that can
   send under the current schemes: yours if it still can, or a friend's or
   operator's wallet on the same machine. The bind reveals nothing about your
   secret:

       go run cmd/recoverKey/main.go bind -wallet <P> -data <hex from step 1>

3. **Wait** at least 360 blocks (about one hour) after the bind is included
   in a block.

4. **Reveal.** This registers the new key under your account, even while its
   scheme is still paused, and sets your next recovery commitment:

       go run cmd/recoverKey/main.go reveal -wallet <N>

5. **Register any further key** in the web UI as in Case 1; it is now signed
   by the key you just recovered.

### Case 3: your account never registered a key, and its scheme is gone

Funds were sent to your address, but you never registered a key, and the
chain no longer uses the scheme of the key your address was made from. The
same tool opens the account by revealing that old key - its hash is your
address - together with its signature; the old scheme is checked once, by
name, and never used again. Run the same three steps:

    go run cmd/recoverKey/main.go prepare -wallet <N>
    go run cmd/recoverKey/main.go bind -wallet <P> -data <hex from prepare>
    # wait at least 360 blocks
    go run cmd/recoverKey/main.go reveal -wallet <N>

The web UI's **Recovery** tab does the same, and `prepare` too recognises
the case by itself (nothing registered, no commitments). The wallet must still hold the old key: from its recovery
phrase, or in its key archive. The reveal opens the account with a key of a
working scheme and sets both commitments, so it can send at once.

All commands accept `-node <ip>` (default `127.0.0.1`) and ask for the wallet
password. Someone who copies your revealed secret from the network cannot
redirect the recovery: only the first bind counts, and it names your new key.

### Restoring a wallet from its phrase

Run the generator with your node reachable and choose "restore":

    go run cmd/generateNewWallet/main.go [node_ip]

It finds the account your phrase already owns on chain, whichever scheme its
address came from, and creates keys for the schemes currently in force.

### Who can attach a key to your account

**Your recovery commitment.** The commitment is `C = H(S)`, where the
one-time secret `S` is derived from your phrase and your address. `S` is never
stored anywhere: it is recomputed from the phrase when needed, and only the
hash `C` is on chain. A recovery reveals `S` once, and the same transaction
sets your next commitment, made from the next secret.

There are exactly five ways a key can be attached to an account:

1. **A normal registration**, signed by a key already registered to the
   account in a scheme that is **not paused**. A paused scheme approves
   nothing.
2. **The first key of an empty account**: only the key whose hash is the
   account's address, and only while nothing is registered for it yet.
3. **Recovery** (`recoverKey`), which needs all four of these:
   - a secret `S` whose hash equals your matured commitment;
   - a bind for exactly that `S`, at least 360 blocks old (only the first bind
     for a given `S` counts);
   - that bind naming exactly this new key and the next commitment;
   - the reveal signed by the new key itself.
4. **The committed spare**: exactly the key whose address the account
   committed to, signed by that key itself.
5. **Opening an account that never registered a key** (Case 3): the old key
   behind the address, its signature, and a matured bind, as in recovery.

What an attacker can and cannot do:

| Attacker | Can they attach their own key? |
|---|---|
| Broke a signature scheme that validators have since **paused** | **No.** A paused scheme approves no keys and sets no commitments, and the pause voids commitments that had not matured, including any an attacker set with forged signatures. |
| Does not know your phrase | **No.** They would have to find `S` from its hash `C`. |
| Saw your `S` on the network during your recovery | **No.** Their bind would come after yours, and yours names your key; your reveal must also be signed with your new key. |
| Broke a scheme **before** it was noticed and paused | **Yes**, but within that window they could take your funds directly anyway. A commitment they set needs a week to mature and is voided if the pause comes first. |
| Stole your **private key** of a working scheme (not the phrase) | **Partly**: they can add a key and, after a week, replace your commitment. On an escrow account you see it during the delay and can cancel it; on a multi-signature account it needs approvals. |
| Has your **phrase** | **Yes, everything.** The phrase is the master key of the account. |

In short: your phrase and your keys of working schemes protect the account.
A broken, paused scheme gives an attacker nothing. No recovery mechanism can
protect against theft of the phrase, or against a key stolen before anyone
noticed.

### Limits

- A wallet without a recovery phrase cannot be recovered this way: back up
  its wallet file.
- Without an effective recovery commitment, the recovery tool cannot help:
  the account must wait until one of its registered keys works again.
- Opening an account that never registered a key (Case 3) needs the old key:
  keep the phrase or the wallet file of every address that may receive funds.
