# Node go QWID

![CI](https://github.com/qwid-org/qwid-node/actions/workflows/ci.yml/badge.svg)

Builds on Ubuntu 24.04 use Go 1.26.12. The module requires Go 1.26.12 or later.
With `GOTOOLCHAIN=auto` (the default), an older Go downloads Go 1.26.12 and builds with it; with `GOTOOLCHAIN=local` it stops.

Only one network interface should be with external public IP

## Server requirements for a node

Reference measurements from the public test network reset on 2026-11-27:

| | Minimum | Recommended |
|---|---|---|
| OS | Ubuntu 24.04, x86-64 | Ubuntu 24.04, x86-64 |
| CPU | 2 cores | 4 cores |
| RAM | 4 GB | 8 GB (the node uses about 3.5 GB) |
| Disk | 100 GB SSD | 250 GB+ NVMe SSD |
| Network | public IPv4, 10 Mbit/s | public IPv4, 100 Mbit/s |

- **Worst-case blocks:** the table reflects that test network's ordinary load. How
  long a machine takes for a block filled with the most expensive EVM work is
  measured, not read off this table: [docs/node-requirements.md](docs/node-requirements.md)
  gives the measurements, the open owner decision on the criterion and a
  proposed minimum (proposed; the owner decides), and
  `scripts/check-node-machine.sh` checks a candidate machine.
- **Disk growth:** the database reached about 27 GB in the first three days
  of that test network (stress tests included). Plan for several GB a day and watch
  `~/.qwid/db`. Logs take at most 256 MiB in `~/.qwid/logs` (16 parts of
  16 MiB, kept 7 days), plus at most four state-root mismatch dumps
  (`state-<height>-mismatch.txt`, 16 MiB each, kept 7 days); every stop is
  recorded in `~/.qwid/logs/stops.log` with the 200 lines before it.
- **Inbound TCP ports (open them):** 19023 (transactions), 18023 (nonce),
  16023 (sync). 17023 (self-nonce) is bound to 127.0.0.1: leave it closed.
- **Keep closed:** 19009 (wallet <-> node RPC), bound to 127.0.0.1 by
  default. Never expose it.
- **Keys:** the node signs nonces and blocks with the operator wallet in
  `~/.qwid/wallet` on the same machine (encrypted with its password). Generate
  it on the node with `go run cmd/generateNewWallet/main.go`, and keep a copy
  of the recovery phrase offline.
- **Genesis:** obtain the signed `genesis.json` and expected ChainTag from the
  operators of the network you intend to join. Nodes synchronize only with
  peers on the same chain. To create a network, follow the
  [genesis procedure](docs/genesis-procedure.md). The repository ships the
  signed mainnet config, `genesis/config/genesis.json` (`chain_id` 1, protocol
  3G-3); the procedure's "The shipped config" gives the `chain tag` and
  `protocol digest` to compare. Every node starts from a fresh database: this
  version refuses to start on a database of an earlier genesis.
- **Network binding:** every signature (transactions, nonces, block headers,
  signed wallet requests) and every recovery secret and RANDAO seed is bound to
  the network's *ChainTag*, a hash of the exact `genesis.json` (signature
  excluded) and of the binary's compiled protocol constants (sizes,
  delays, gas constants, the EVM gas schedule and fork set) -
  two builds that would judge blocks differently are two networks. Wallets and tools that sign (Qt wallet, web UI, website,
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

**Joining the mainnet?** [docs/run-a-node.md](docs/run-a-node.md) goes from an
empty Ubuntu 24.04 server to a running node, step by step. The rest of this
section is the same build with its reasons.

Install prerequisites

    sudo apt update
    sudo apt install -y git wget build-essential cmake ninja-build pkg-config \
      libssl-dev libsnappy-dev liblz4-dev libzstd-dev libbz2-dev zlib1g-dev

Only for the Qt desktop window (`cmd/gui`):

    sudo apt install -y qtbase5-dev qtchooser qt5-qmake qtbase5-dev-tools qtwebengine5-dev

Install RocksDB v10.4.2 from source (Ubuntu's `librocksdb-dev` is older; do not
install it beside this one):

    git clone --depth 1 --branch v10.4.2 https://github.com/facebook/rocksdb.git
    make -C rocksdb -j$(nproc) static_lib
    sudo make -C rocksdb install-static

Install OQS library - exactly the 0.13.0 release (the tag, not a commit of
`main`): every node of a network must verify signatures the same way. Every
binary that verifies chain signatures (the node, genesisTool, recoverKey,
saleBot, the Qt wallet, the web UI, the website) checks the library at start:
a version below 0.13.0 stops it ("liboqs X is older than the pinned 0.13.0"),
`0.13.0-dev` or a newer release only gives a `WARNING:`, and the known answers
in `crypto/oqs/testdata/kat.json` decide - a scheme in force whose stored
signature does not verify (or whose one-bit-flipped signature does) gives
"this liboqs does not implement <scheme> as the pinned release does - install
liboqs 0.13.0 and restart". The node, genesisTool, recoverKey and saleBot then
stop; the web UI and the Qt wallet stay up but sign nothing; the website stays
up for its open pages without its paying wallet (no login or registration).

    git clone --depth 1 --branch 0.13.0 https://github.com/open-quantum-safe/liboqs.git
    git -C liboqs rev-parse HEAD    # must print 21b3f8b0fadbb19e2c6a5df0f165c953ead164e1
    cmake -S liboqs -B liboqs/build -GNinja -DOQS_BUILD_ONLY_LIB=ON -DBUILD_SHARED_LIBS=ON
    ninja -C liboqs/build
    sudo ninja -C liboqs/build install
    sudo ldconfig

Install Go 1.26.12 if not installed (the minimum `go.mod` requires):

    wget https://go.dev/dl/go1.26.12.linux-amd64.tar.gz
    sudo rm -rf /usr/local/go && sudo tar -C /usr/local -xzf go1.26.12.linux-amd64.tar.gz
    echo 'export PATH=$PATH:/usr/local/go/bin' >> ~/.profile && . ~/.profile
    go version

Tell Go which libraries RocksDB needs. Without this every build ends with
`undefined reference to BZ2_...`. The setting is kept for later builds:

    go env -w CGO_LDFLAGS="-lrocksdb -lstdc++ -lm -lz -lsnappy -llz4 -lzstd -lbz2"

Clone project source code

    git clone https://github.com/qwid-org/qwid-node.git
    cd qwid-node

Download the Go modules pinned by the project

    go mod download

    mkdir -p ~/.qwid/genesis/config

To join an existing network, install its signed configuration and check its
ChainTag before starting the node. Set `GENESIS` to the path of the file supplied
by the network operators.

    cp "$GENESIS" ~/.qwid/genesis/config/genesis.json
    go run ./cmd/genesisTool tag -genesis ~/.qwid/genesis/config/genesis.json

It prints the `chain tag` and the `protocol digest` of the binary it was built
from: compare both with the other operators using the SAME release build - a
different tag means a different file or a different build. The node logs the
same `chain tag` at start-up, and so
does every other node of the network; a node with another config is refused in
the sync handshake. Start on an empty database (`~/.qwid/db`): a node whose
stored block 0 came from another config refuses to start.

To start a network of your own (a devnet, or a restart), build and sign a new
config as `docs/genesis-procedure.md` describes: each operator creates its
node wallet as wallet 0 and prints its identity address and both public keys
with `go run ./cmd/genesisTool keys`, the owner assembles the config with a new
`date`, the genesis operator signs it once with
`go run ./cmd/genesisTool sign -genesis genesis.json`, and every operator
checks that `go run ./cmd/genesisTool tag -genesis genesis.json` gives the
tag of that last signing. Each operator uses the identity address derived from the wallet's two keys.

Copy env file and change accordingly.

    cp .qwid/.env ~/.qwid/.env

Edit ~/.qwid/.env

    DELEGATED_ACCOUNT= the delegated account this node produces for, an integer in 1..255 (1 for the genesis node); the node refuses to start otherwise
    REWARD_PERCENTAGE= an integer 0 <= x <= 500    500 ==> means 50% reward to operator; the node refuses to start otherwise
    NODE_IP= your external IP
    WHITELIST_IP= (optional) an IP to EXEMPT from banning and rate-limiting (it is never banned) — e.g. a trusted peer or your own monitoring host. Leave unset to enforce the limits on every peer. A trusted peer here or on the command line keeps the node working under load attacks (see "Configure at least one trusted peer" below).
    HEIGHT_OF_NETWORK= sync target while the local chain is below it. Set it at or above the true network height: a value that is too low lets the node declare itself synced early and fork

Optional node settings (leave unset for the secure defaults):

    RPC_BIND_ADDRESS= host the internal wallet<->node RPC binds to. Defaults to 127.0.0.1 (loopback only). Only set this if you deliberately run the wallet/UI on a different host than the node, and understand it exposes unauthenticated RPC operations (e.g. TRAN) to that network.
    RPC_ALLOWED_IPS= comma-separated non-loopback addresses the RPC serves (e.g. the wallet/UI host). Loopback is always served; any other source is closed at accept. A non-loopback RPC_BIND_ADDRESS without this list serves only local connections (the node logs a WARNING), so set both to reach the node from another host, and firewall the port to that host.
    NODE_IP_SELF_NONCE= ignored: the node always reaches itself on the self-nonce topic at 127.0.0.1, and that listener (port 17023) is bound to 127.0.0.1. Nothing to set, no hairpin NAT needed.
    P2P_KEMS= comma-separated key-exchange suites this node accepts on peer links, in order of preference (the first is offered). Default: every suite its liboqs can run, the hybrid X25519+ML-KEM-768+BIKE-L3 first, then X25519+ML-KEM-768+sntrup761, X25519+ML-KEM-768, ML-KEM-768. Set it only to stop using a component you no longer trust. A value naming no runnable suite leaves none and the node makes no peer link.


Set `DELEGATED_ACCOUNT` in `.env` to the delegated account your node operates (1–255).
The genesis operator starts with account 1. A successor can sync the chain
with its own wallet and the original signed genesis. The staking state determines
which operator can produce for that account.

### Operators, locks and account policies

- **Becoming the operator takes a day.** A delegated account's operator is
  stored on chain. The candidate is the staker flagged "Intend to be an
  Operator" with the largest OWN stake (stake another address locked into it
  does not count). A new candidate takes over 8,640 blocks (about one day,
  `common.OperatorChangeDelayBlocks`) after it is recorded, so delegators can
  leave first; an operator that withdraws its stake stays the operator for
  that day. Only an account with no operator and no other staker's stake gets
  its first operator at once. A block that marks a signature scheme as broken
  (a pause of the primary, a replacement of the spare) restarts every pending
  change's day. VALS, the explorer and
  the wallets show a pending operator and the height it takes over.
- **Single-validator devnet:** after an operator change the old operator's
  wallet must keep producing until the change takes effect (about a day);
  if it stops, no block reaches the height of the change and the chain stands.
- **Lottery and RANDAO:** the lottery ticket is drawn per delegated account and
  second, without the operator's address (`blocks.NonceMessage`), and the
  RANDAO commitment belongs to the delegated account; a new operator's first
  block reveals nothing.
- **Locks:** every lock needs a release rate and releases in full within
  15,768,000 blocks (about five years, `common.MaxLockBlocks`); there are no
  permanent locks. A lock records who paid it. A lock made less than a week
  before a break of the signature scheme that signed it is undone: a lock paid
  by someone else returns its unreleased part to the payer (a genuine vesting
  grant too), an own lock is simply unlocked. A staking position (staker and
  delegated account) holds at most 8 unreleased locks, at most 7 of them paid
  by other addresses (`common.MaxActiveLocks`, `common.MaxForeignLocks`);
  fully released locks do not count. An eighth grantor uses another delegated
  account or waits until a lock releases. Holding a position's 7 foreign
  slots for the longest time, 15,768,000 blocks (about five years), costs an
  outsider 7 x max(`min_staking_user`, 15,768,000 base units) (7 x 1,000 QWD
  on the shipped configs) plus fees, paid into the owner's stake: the part
  not locked is the owner's at once, and the locked part is released into
  the owner's stake over time.
- **One own staking operation per delegated account per block:** a second
  stake, unstake or own lock of the same sender on the same delegated account
  waits for the next block (a lock paid into someone else's stake is not
  counted).
- **Escrow and multi-signature policies take force a week later.** A policy
  transaction is pending for 60,480 blocks (about one week); the wallets show
  the height it takes force at and offer "Cancel pending policy". Until then
  the account is a plain account. A newer policy replaces the pending one and
  restarts the week; a break of a signature scheme voids every pending policy.
  A policy in force never changes. Only a policy set in the genesis config is
  in force at once.

### Node safety

- **Rollback failure.** `FATAL: the state could not be reset to height N after a
  failed block: ...`. The node stops when a block failed after it had
  already changed the node's state and the reset to the previous block was
  refused; it never goes on from a half-applied state. Restart the node: it
  starts again from its last saved state. If the same stop repeats, stop the
  node and run `go run ./cmd/checkState`; exit 2 (corruption) means delete
  the blockchain database (never the wallets) and resync.
- **Start-up cleans the key registry.** Keys and scheme marks written for a
  block the node stopped before saving are undone when it starts again. If
  it says `cannot undo the key registry above the start height`, the disk
  could not be read: check it and start again; if it keeps failing, delete
  the blockchain database (never the wallets) and resync.
- **Bans grow with repetition.** A peer banned again is banned twice as long
  as the last time: 60 s, 2 min, 4 min, ... up to 1 hour; every hour without a
  ban halves the next one. `WHITELIST_IP`, peers given on the command line and
  any peer your node dialled keep a flat 60 s, and `WHITELIST_IP` is never
  banned. A ban for opening connections too fast is always 60 s (two nodes
  behind one address can trip it).
- **Configure at least one trusted peer.** Give an honest node you trust as
  the peer argument of `cmd/mining` or as `WHITELIST_IP`. The node keeps part
  of its budgets for such configured peers (and its own addresses), never for
  a peer it merely found: 10,000 of the 30,000 gossiped transactions it
  verifies per 10 s, and room for one sync batch of transaction bodies beside
  the three batches other peers may fill. Without one: (1) a few peers
  flooding new transactions can keep other peers' new transactions out of the
  pool, 10 s at a time (`gossip verification budget: ... dropped unverified`;
  they still come with their block); (2) nothing changes for what the node
  asks for - each peer it serves is answered at most 1.49 GB of bodies a
  minute; (3) eligible producers serving runs of their own (one fills the
  hashes the node waits for, one fills its own room for bodies, or three fill
  the shared room) can slow its sync to
  about one block per 15 seconds per peer serving it (`no run room for its N
  missing transaction(s) - fetching them through the fallback slot`) for as
  long as they keep serving them. A trusted peer serving the real chain gets
  past all three.
- **Port 17023 (self-nonce) is local.** The node dials itself at 127.0.0.1 and
  listens for that link on 127.0.0.1 only: do not open or forward the port. The
  link carries the node's own nonces and blocks back to it; while it is down the
  node re-dials every 15 s and logs `no self-nonce link` at most once a minute.

### P2P handshake compatibility

- Peers must use the same handshake version. A version mismatch closes the
  connection without a ban. When changing handshake versions, verify that two
  upgraded nodes can connect, then coordinate the upgrade across the network.
- `WARNING: inbound handshake from <ip> refused: handshake: peer speaks
  another handshake version - upgrade it`: the node at that address runs
  another version (your own dials to it fail with `outbound handshake failed
  with <ip:port> : EOF`). Upgrade whichever side is behind.
- `WARNING: inbound handshake from <ip> refused: handshake: peer is on
  another network`: that node runs another genesis config (another chain
  tag); compare its `genesis.json` with yours.
- `handshake: peer uses another key exchange: the peer accepts "...", we accept "..."`: the
  two nodes share no key-exchange suite (`P2P_KEMS` on one side, or a liboqs
  build without a component). Nobody is banned; make the lists overlap.
- Each kind of refusal is logged at most once per address every 10 minutes.
- A wallet action answered with `request was signed before this node
  started - send it again` was signed just before the node restarted:
  repeat it. Transactions are never refused or resent by this.

Ports TCP needed to be opened:

    TransactionTopic: 19023,
    NonceTopic:       18023,
    SelfNonceTopic:   17023,
    SyncTopic:        16023,

Internal port — bound to loopback (127.0.0.1) by default and must NOT be exposed to the public network:

    19009 - wallet <-> node RPC. Loopback-only unless you override RPC_BIND_ADDRESS, and then served only to loopback and the addresses RPC_ALLOWED_IPS lists (see above). Keep it firewalled.

To create account and manage wallet:

    go run cmd/generateNewWallet/main.go

Run Node:

    go run ./cmd/mining 3.224.122.58 18.158.175.188

It runs wallet 0; `-wallet N` runs another one (`go run ./cmd/mining -wallet 12 3.224.122.58 18.158.175.188`).
Never run one wallet on two nodes, and set `DELEGATED_ACCOUNT` to the account that wallet operates.
It asks for the wallet's password on the terminal. To run it unattended - started
at boot and restarted after a stop - use `docs/systemd/qwid-node.service`: it
passes `-password-file=<path>` to the node, which reads the password from that
file and refuses one that anyone but its owner may read or write (`chmod 600`).
The unit reads it from `/etc/qwid/wallet-password`, owned by the node's user
`qwid` with mode 600; root can read it, as root can read the node's memory
anyway. The node writes no core file and is not
dumpable (Linux), and the unit keeps it out of swap (`MemorySwapMax=0`).
 
Run the desktop wallet (Qt 5 WebEngine):

    go run ./cmd/gui [node_ip]

The desktop window has the same wallet tabs as the local Web UI. Use the native
**Recovery words** menu to create a wallet with a 24-word phrase, view its words
with its password, or restore the phrase into an unused wallet number. After
restoration, check the address before using it. The **Create New Wallet** button
in the Wallet tab creates a wallet backed up by its encrypted file.

Without a node of your own, use the QWIDChain wallet for Windows, macOS and Linux
(docs/desktop-wallet.md): it signs on your computer and talks to a public API.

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
- **Session**: the loaded wallet locks, and is wiped from memory, after 30 minutes without use. The page's own refreshes (account, DEX view, a sent transaction's status) do not count as use; a bind or reveal waiting on the Recovery tab does, since an idle-out would stop the recovery.
- **Send**: Send QWD with locked amounts, multi-sig, smart contract data
- **Staking**: Stake, unstake, withdraw rewards
- **History**: View sent and received transactions
- **Details**: Search by transaction hash, address, or block height
- **Escrow**: Configure transaction delay and multi-signature settings (they take force a week after they are sent; a pending policy can be cancelled); step by step: [docs/quickstart-escrow.md](docs/quickstart-escrow.md), [docs/quickstart-multisig.md](docs/quickstart-multisig.md)
- **Smart Contract**: Call smart contract view functions
- **Vote**: Vote on encryption algorithm changes
- **DEX**: Trade tokens, add/remove liquidity

Press Ctrl+C to stop the web server.

Run Public Wallet Website (multi-user):

    go run cmd/website/main.go <node_ip> <port> <wallet_num>

Examples:

    go run cmd/website/main.go 127.0.0.1 9090 255

`<wallet_num>` is a dedicated wallet funded with the faucet budget, never the node's (wallet 0): the website refuses to start with the node's own wallet or an operator's. It listens on 127.0.0.1 for a TLS reverse proxy; set `BIND_ADDRESS=0.0.0.0` to serve the network directly. Operations (account recovery, trusted-device cookies): `docs/website-runbook.md`.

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

    BIND_ADDRESS=127.0.0.1                  # the HTTP listener's host; the website's default since LEDGER-24, so plaintext HTTP is never exposed directly (put TLS on the proxy). Serving the network directly needs BIND_ADDRESS=0.0.0.0.
    TRUST_PROXY=true                        # trust the X-Forwarded-For client IP — ONLY set this when actually behind a trusted proxy, otherwise clients can spoof their IP to evade rate limits.
    CORS_ALLOWED_ORIGINS=https://your.site  # comma-separated allowlist; only these origins are reflected in CORS responses. Default: none.
    COOKIE_INSECURE=true                    # ONLY for local HTTP development. Leave unset in production so the session cookie is marked Secure.
    SMTP_USER=... SMTP_PASS=...             # optional, for email features.

The read-only `cmd/explorer` also honours `BIND_ADDRESS` and, like the website, listens on 127.0.0.1 by default (OPS-11): behind a reverse proxy on the same host nothing needs setting. The host that serves the explorer directly must set `BIND_ADDRESS=0.0.0.0` before running this build - a public port forwarded straight to it, or a container that publishes its port - otherwise the explorer is unreachable. Its start-up banner names the address it listens on.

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
  derives the new key from it automatically. A legacy wallet **without** a phrase or a file recovery root refuses,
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

### Signature schemes a chain may use

The table lists the 23 signature schemes available at genesis and for on-chain
replacement. Each uses fixed-length signatures and has a name that fits the
32-byte block header field. The protocol excludes OV schemes, accepts the
padded variants of Falcon, and of SPHINCS+ (hash-based) takes the two 128s
variants, the only ones whose signature fits a validator nonce's budget. The allowlist is defined in
[`crypto/oqs/fixedLength.go`](crypto/oqs/fixedLength.go).

Sizes in bytes. "Primary" says whether the scheme fits the primary slot: the node's primary key and
signature travel in the P2P handshake, so a primary scheme needs a public key of at most 15,131 bytes
and public key + signature of at most 15,251 bytes. The secondary (spare) slot has no such bound. A
replacement is also refused when its public-key length equals that of the scheme it replaces or of a
scheme the chain retired earlier (e.g. Dilithium2 -> ML-DSA-44, or one CROSS variant for another of the
same family and level), and the two slots never run schemes of one public-key length. A replacement of
the spare is also refused within 60,480 blocks (about a week) after the chain's previous scheme change of
any kind. Every signature is one flag byte (0x00 primary slot, 0x01 secondary) followed by exactly the
scheme's signature length; any other encoding is invalid. Producers require a known-answer test vector for each scheme they propose.

| Scheme | Public key | Signature | Primary |
|---|---:|---:|:---:|
| SPHINCS+-SHA2-128s-simple | 32 | 7,856 | yes |
| SPHINCS+-SHAKE-128s-simple | 32 | 7,856 | yes |
| cross-rsdp-128-fast | 77 | 18,432 | no |
| cross-rsdp-128-small | 77 | 12,432 | yes |
| cross-rsdp-192-fast | 115 | 41,406 | no |
| cross-rsdp-192-small | 115 | 28,391 | no |
| cross-rsdp-256-fast | 153 | 74,590 | no |
| cross-rsdp-256-small | 153 | 50,818 | no |
| cross-rsdpg-128-fast | 54 | 11,980 | yes |
| cross-rsdpg-192-fast | 83 | 26,772 | no |
| cross-rsdpg-256-fast | 106 | 48,102 | no |
| Dilithium2 | 1,312 | 2,420 | yes |
| Dilithium3 | 1,952 | 3,293 | yes |
| Dilithium5 | 2,592 | 4,595 | yes |
| Falcon-padded-1024 | 1,793 | 1,280 | yes |
| Falcon-padded-512 | 897 | 666 | yes |
| MAYO-1 | 1,420 | 454 | yes |
| MAYO-2 | 4,912 | 186 | yes |
| MAYO-3 | 2,986 | 681 | yes |
| MAYO-5 | 5,554 | 964 | yes |
| ML-DSA-44 | 1,312 | 2,420 | yes |
| ML-DSA-65 | 1,952 | 3,309 | yes |
| ML-DSA-87 | 2,592 | 4,627 | yes |

### Addresses as people write them

An address is 20 bytes. Wallets, the explorer and the public API show it as text:

    qwd2 + 32 characters + 6 checksum characters      42 characters, lowercase
    qwd2qqqqqqqqqqqqqqqqqqqqqqqqqqqqqqqq4c8y4e        the zero address

`qwd` is the prefix, `2` the version of the address rules, the rest the 20 bytes and a
checksum (bech32's alphabet and the bech32m checksum, without the `1` separator). A
mistyped address is refused before anything is signed. A key id is written the same way
under `qwdkey` (45 characters) and cannot be used as an address.

- **Typing an address:** the text form (lowercase or all capitals), or `0x` and its 40
  hex digits - for contracts and EVM tools. Bare 40 hex digits are refused: they carry no
  checksum. Search boxes and the explorer also take bare hex, so old links work.
- **Files keep hex:** `genesis.json`, `users.json`, wallet files and the saleBot store hold
  40 hex digits, as before. `go run ./cmd/genesisTool keys` prints both forms.
- **Contracts:** an address inside EVM call data is still `0x…`.

Nothing on the chain changed: this is how the same 20 bytes are written (CLAUDE.md,
"Address text").

## Oracles in smart contracts

Every QWID block seals two consensus oracle values: the price, which a majority
of the eligible validator stake must support among the staked-node
submissions verified by oracle proofs (more than half of that stake reports it
or lower and more than half reports it or higher; a block without such a
majority carries its parent's price), and RAND, the block's RANDAO
value built from the producers' committed-then-revealed seeds
(`docs/oracle-randomness-limitation.md`). Smart contracts read them through two
precompiled contracts:

| Precompile | Address | Value                           |
|---|---|---------------------------------|
| Price oracle | `0x0000000000000000000000000000000000000100` | QWD/USD (raw consensus `int64`) |
| RAND oracle  | `0x0000000000000000000000000000000000000101` | consensus randomness (`int64`)  |

QWD is not traded yet, so there is no price. From block 100,000 on every block carries the price 0, "not established" (`oracles.NoPriceFrom`); blocks below it carry a fixed 0.1 USD per QWD (10000000 in 8-decimal fixed point), never a market price. A price needs a later release, once QWD is listed.

Calling convention: input is ignored; the return value is one 32-byte word
(deterministic on every node). The price oracle returns the price established
by the PARENT of the block that contains YOUR transaction (that block's own
price takes effect for the next one); the RAND oracle returns the value sealed
in the block that contains your transaction. A value of 0 means the oracle is not
established: a contract must refuse to use it, as the example below does. A carried price looks
the same as a fresh one: the precompile returns only the value, so a contract
cannot tell how many blocks ago it was established. Each read costs a
fixed 100 gas.

Solidity example:

    function priceQWDUSD() internal view returns (uint256 price) {
        (bool ok, bytes memory out) = address(0x100).staticcall("");
        require(ok && out.length == 32, "price oracle unavailable");
        price = abi.decode(out, (uint256));
        require(price > 0, "no QWD price yet");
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

**First contract?** [docs/quickstart-contract.md](docs/quickstart-contract.md) deploys
a small lottery (`smartContracts/lottery.sol`) from the local web wallet, step by step.

A larger example — a QWD price-direction game using both oracles with
the commit-first randomness pattern — is in `smartContracts/oracleDemo.sol`
(library `QwidOracles` + contract `BtcUpDown`). A token that the node registers
for the DEX and that uses both oracles (mint/redeem at the oracle price, a prize
draw with RAND) is in `smartContracts/oracleToken.sol`. Compile with the official
static solc release and the `paris` EVM target, exactly as the web UI does:

    solc --evm-version paris --bin --abi smartContracts/oracleDemo.sol

### EVM differences that matter to contracts

- **`ecrecover` fails.** The precompile at address `0x01` returns an error
  for every input ("ecrecover is not available on this chain"): a call to it
  returns 0 (failure) and consumes the gas forwarded to it, so Solidity's
  `ecrecover` reverts. ECDSA is not quantum-resistant and authorises nothing
  on this chain - contracts must not rely on it (on Ethereum-ported code that
  checks signatures, replace that check).
- **Initcode limit (EIP-3860).** A deployment's initcode, and the initcode
  of CREATE/CREATE2, is at most 49,152 bytes and pays 2 gas per 32-byte word;
  a larger deployment transaction is refused by the node, a larger
  CREATE/CREATE2 fails its frame.
- **MODEXP (`0x05`) is priced higher than on Ethereum** (an EIP-7883-like
  rule): at least 500 gas, complexity 16 for operands up to 32 bytes, else
  2 x ceil(len/8)^2 (len = the longer of base and modulus), multiplied by
  the iteration count - msb of the exponent's first 32 bytes, plus 16 x
  (exponent length - 32) when the exponent is longer than 32 bytes, at least
  1; no divisor. Operands longer than 1,024 bytes fail.
- **Unused gas is not refunded** (owner decision, 2026-12-12). A transaction
  pays its gas price on all the gas it declares, whatever the EVM uses - a
  failed execution included; Ethereum refunds the unused part. Wallets
  declare ten times the EVM part of a contract call's or deployment's floor
  (capped at 13,700,000), so such a transaction pays for about ten times the
  EVM gas of its floor even when it executes less. Tooling that declares
  less must declare what the call needs: the EVM runs on exactly the
  declared gas, and a run that exceeds it fails with its fee paid.

## Tests and CI

With the prerequisites above installed, run the test suite:

    go test ./...

If you don't have Qt5 installed, skip the Qt-based commands (`cmd/gui`,
`cmd/sendingTransaction`), which need a full Qt build toolchain:

    go test $(go list ./... | grep -vE '/cmd/gui|/cmd/sendingTransaction')

Continuous integration (`.github/workflows/ci.yml`) runs `go build`, `go vet`,
`go test`, `go test -race` and `govulncheck` on every push and pull request to
`main` and `dev`, in parallel parts; the check `test` passes only if every part
did. A newer push to a pull request cancels its older run. It builds
RocksDB v10.4.2 (static) and liboqs 0.13.0 (shared) from source into a cached
prefix, sets the matching `CGO_CFLAGS`/`CGO_LDFLAGS`/`PKG_CONFIG_PATH`, and
builds the desktop wallet with Qt WebEngine and skips packages using the legacy therecipe/qt bindings. It installs solc 0.8.24, so the test that compiles
`smartContracts/contract.sol` runs there (under `CI` a missing solc fails it;
locally it skips). Another job scans every pushed range of commits for
secrets with gitleaks (`.gitleaks.toml`: the default rules, less the public
test vectors).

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

   It asks the node which schemes are in force (default `127.0.0.1`); for an
   operator of a NEW genesis use `-genesis` instead, which asks no node and
   takes the default schemes (docs/genesis-procedure.md). It signs
   nothing and needs no ChainTag, but the recovery commitment of your account is
   derived later, per network, by a tool that has fetched the tag from its node.
   Write the 24 words down and keep them offline: the phrase is the only backup
   that can recreate your keys for any future scheme. Wallets created in the web
   UI or on the public website use their encrypted wallet file and password for recovery.
2. **Open your account.** In the web UI, on the Send tab, press
   **Register Key** ("Check what will be sent" shows the transaction and its
   recipient first). This one registration publishes one of the two keys
   your address is the identity of - the live scheme's - and commits to two
   things, both taking effect at once:
   - your **spare key's address** (`spareCommit`): the spare's public key
     stays unpublished;
   - your **recovery commitment** (`recoveryCommit`): a hash of a one-time
     secret derived from your phrase or file recovery root.

   Until the account has a spare (committed or registered) it can send
   nothing but key registrations. You can see both commitments in the web
   UI's public-key information.
3. **Later changes wait.** A registration that changes your commitments takes
   effect after 60,480 blocks (about one week); if a scheme is paused as
   broken before then, the change is voided.

An **escrow** or **multi-signature** account opens with the spare's address
only (the node refuses a recovery commitment in such an opening); set the
recovery commitment afterwards with **Set Recovery Commitment** in the web
UI, the website or the Qt wallet’s Send tab.

New web wallets keep a random 32-byte recovery root encrypted in the wallet file.
The root also derives replacement signing keys if the network changes schemes.
The original identity keys and the root travel together in a wallet-file backup.

For an existing phrase-less web wallet, stop the application that uses the file.
To opt in, run the following command locally and enter its current password at the prompt.

```sh
go run ./cmd/resetWallet file-recovery /path/to/wallet0.json /backup/new-wallet0.json
```

Choose a new backup filename in an existing private directory. The tool writes and
syncs the upgraded backup before replacing the original. Both files keep the same
identity, password and recovery root. Keep the new backup offline. Earlier copies
lack this root. Reopen the wallet. An unopened account attaches the commitment on
registration when eligible. For an already opened account, choose **Set recovery
commitment** and wait for confirmation and maturity. Migration alone changes only
the local wallet files.

On an **escrow** account a commitment change waits for the escrow delay (and
can be cancelled during it); on a **multi-signature** account it needs the
required approvals. Only then does its one-week maturity start.

### Case 1: your key's scheme is paused or replaced, your spare's still works

This is the usual case and needs no recovery tool. In the web UI press
**Register Key**: it registers your **committed spare**, signed by the spare
itself - matching the committed address is what authorises it, so no paused
key has to vouch for it, and no later scheme break can void it. Then register the key of the new scheme the same way; it is
a vouched registration (to the key-register address, with the new key's
proof of possession), signed by your now-registered spare.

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
and, once the bind is old enough, **Send reveal**. It also shows where your
bind window (step 3 below) stands. Keep the tab open while the bind is sent:
it raises the bind's gas price until a block includes it. When the window has
closed and a new bind must wait for the next one (about 14 days), the web UI
sends nothing and gives you the `recoverKey bind` command that waits for it.
Your phrase and the recovery secret never leave the machine running the web UI.

**From the command line**, the same steps are:

1. **Prepare.** The tool derives your new key and the recovery secret from the
   phrase, says where your bind window (step 3) stands and prints the bind
   data:

       go run cmd/recoverKey/main.go prepare -wallet <N>

   It refuses while your recovery commitment is still maturing and names the
   block from which recovery is possible.

2. **Bind.** Send the printed data from any funded wallet `<P>` that can
   send under the current schemes: yours if it still can, or a friend's or
   operator's wallet on the same machine. The bind reveals nothing about your
   secret:

       go run cmd/recoverKey/main.go bind -wallet <P> -data <hex from step 1> -max-bind-spend <QWD> [-max-gas-price M]

   It signs the bind in advance at gas prices doubling from 10 up to `M`
   (default 100,000) while all copies of this run together cost at most
   `-max-bind-spend` QWD and `<P>`'s balance pays them: each copy is its own
   transaction, and every copy a block includes pays its fee - copies of an
   earlier run still waiting in the pool too. Without `-max-bind-spend` it
   signs nothing and prints what the copies could cost (up to about 63 QWD).
   It prints what they cost within your limit and the last block by which the
   bind must be included, and sends it until a block includes it: at double
   the price after every 3 blocks. The web UI asks for the same limit and shows
   that cost before it sends anything. **Keep it
   running until it says the bind is on chain.** When the window of your
   commitment has closed, it holds the signed bind and sends it at the block
   the next window can open (it prints that block: up to about 14 days later)
   - keep it running and online until then, or run it again before that
   block. It refuses a bind that could no longer count.

3. **Wait** at least 360 blocks (about one hour) after the bind is included
   in a block. The bind must also lie in your commitment's **bind window**:
   the first bind for your commitment in force opens a window of 231 blocks
   (about 38 minutes), and only a bind included inside it can be revealed.
   A bind included after the window closed is not stored (its fee is paid)
   and can never be revealed: every node refuses the reveal, and your secret
   stays private. Bind again once that window has run its course (231 +
   120,960 blocks, about 14 days after it opened) - the same bind data counts
   then; `bind` waits for that block. A bind of a commitment that is not in
   force yet (still maturing, or a change still waiting in escrow or for its
   approvals) is not stored (its fee is paid) and counts for nothing: bind
   once the commitment is in force (`prepare`, `bind` and the web UI refuse
   to plan it before then). One case slips through: if you recover again right after
   an address opening and a reorganisation places your new bind before that
   opening, the bind is stored but can never be revealed, and its bind data
   is held for about 14 days or more; a bind for another new key still
   works.

4. **Reveal.** This registers the new key under your account, even while its
   scheme is still paused, and sets your next recovery commitment:

       go run cmd/recoverKey/main.go reveal -wallet <N> [-gas-price P] [-max-gas-price M]

   It signs nothing for a bind outside its window. Keep it running until it
   reports the key registered. While the reveal
   waits, the tool signs it again at double the gas price every 3 blocks, from
   `P` (default 100) up to `M` (default 100,000) and what your account's
   balance pays - your account pays the fee, so fund it first with the amount
   `prepare` prints. The web UI does the same while you stay logged in.

5. **Register any further key** in the web UI as in Case 1; it is now signed
   by the key you just recovered.

### Case 3: your account never registered a key, and its scheme is gone

Funds were sent to your address, but you never registered a key, and the
chain no longer uses the schemes of the keys your address was made from (both
were replaced). The same tool opens the account by revealing one of those old
keys - your address is the identity of that key and its partner's id - together
with its signature; the old scheme is checked once, by name, and never used
again. The key revealed must be of a retired scheme: when only ONE of your
address keys was replaced, `prepare` reveals that one (the other, of a scheme
in force, becomes the spare). When both keys are of schemes in force (live or
paused), the account opens with an opening registration instead ("Register
key", Case 1), and `prepare` says so: an address reveal signed with a key of a
scheme in force, or with an old key bound to another identity, is refused by
every node. "Register key" in turn refuses to open such an account with a key
of the paused slot when the other address key is of a retired scheme - the
account would hold only a key that cannot sign - and points here. Run the
same three steps:

    go run cmd/recoverKey/main.go prepare -wallet <N>
    go run cmd/recoverKey/main.go bind -wallet <P> -data <hex from prepare> -max-bind-spend <QWD>
    # wait at least 360 blocks
    go run cmd/recoverKey/main.go reveal -wallet <N>

The web UI's **Recovery** tab does the same, and `prepare` too recognises
the case by itself (nothing registered, no commitments, an address key of a
retired scheme). The wallet must still hold the old key: from its recovery
phrase, or in its key archive. The reveal opens the account with a key of a
working scheme and sets both commitments, so it can send at once.

All commands accept `-node <ip>` (default `127.0.0.1`) and ask for the wallet
password. Someone who copies your revealed secret from the network cannot
redirect the recovery to a key of theirs: your bind names your new key and
next commitment, and a reveal counts only with a bind of exactly its own
content. They can bind their own content beside yours - binds are kept per
account, secret and content, not "first one wins" - but a bind made after
your secret became public lies outside your bind window (your reveal is
possible 360 blocks after your bind at the earliest, the window closes 231
blocks after it opened, and a node never rewinds more than 128 blocks), so
every node refuses their reveal. This narrows the race, it does not close it:
someone who has seen your bind's tag can open the next window when a window
has run its course, at a moment you are offline, so your new bind misses it
and you wait another two weeks - `recoverKey bind`, left running with the
bind signed in advance, sends it at the first block of the next window; an address reveal (Case 3) still relies on
nodes preferring the reveal with the older bind; the known limits of the bind
epoch in CLAUDE.md list the other cases. Send your reveal once your bind has
matured and keep the tool running.

### Restoring a wallet from its phrase

Run the generator with your node reachable and choose "restore":

    go run cmd/generateNewWallet/main.go [node_ip]

It finds the account your phrase already owns on chain, whichever scheme its
address came from, and creates keys for the schemes currently in force. After
a scheme replacement the keys, and so the address, differ from the wallet's
earlier ones (the generator says so); the wallet file is the backup of the old
identity.

### Who can attach a key to your account

**Your recovery commitment.** The commitment is `C = H(tag(S))`, a hash of
the tag your bind carries, where the one-time secret `S` is derived from your
phrase and your address. `S` is never
stored anywhere: it is recomputed from the phrase when needed, and only the
hash `C` is on chain. A recovery reveals `S` once, and the same transaction
sets your next commitment, made from the next secret.

There are exactly five ways a key can be attached to an account:

1. **A vouched registration**, signed by a key already registered to the
   account in a scheme that is **not paused**, together with the new key's own
   proof of possession (a signature by the new key). A paused scheme approves
   nothing. A key already bound to another account is refused.
2. **The opening of an empty account**: one of the two keys the account's
   address is the identity of, sent with the id of the other key, and only
   while nothing is registered for the account yet. A forged opening naming
   another partner opens another address.
3. **Recovery** (`recoverKey`), which needs all four of these:
   - a secret `S` whose hash equals your matured commitment;
   - a bind for exactly that `S`, at least 360 blocks old (several binds for
     one `S` may stand, each with its own content; the reveal uses the one
     with exactly its own);
   - that bind naming exactly this new key and the next commitment;
   - the reveal signed by the new key itself.
4. **The committed spare**: exactly the key whose address the account
   committed to, signed by that key itself.
5. **Opening an account that never registered a key** (Case 3): one of the two keys
   behind the address with its partner's key id, its signature, and a matured bind, as in recovery.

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

### Migrating wallet files without identity keys

A wallet file written before address identities (no `identity_keys`) moves to
the identity address of its two keys the first time it is opened with its
password: a copy is kept next to it as `wallet<N>.json.pre-identity-<time>`,
the old and the new address are shown once, and nothing else changes. A file
with only one key is refused until `go run ./cmd/resetWallet complete <N>`
adds the missing one (derived from the phrase; a wallet without a phrase
generates it after a typed confirmation). Every write that would drop a key or
a phrase first keeps a `pre-replace`, `pre-generate` or `pre-<mode>` copy, and
an existing wallet file that cannot be read blocks the write. Website users
keep their wallets; their addresses are recomputed at start-up, and a
one-key website wallet is completed only on a login that carries the user's
consent.

### Wallet file version 2

Every encrypted field of a wallet file - the secret keys, the archived keys,
the phrase and the recovery root - is sealed to its place: its AES-GCM
associated data names the field, the key's scheme and public key, and the
wallet's address. A ciphertext moved to another field, another key or another
wallet file, even one under the same password, makes the wallet refuse to
load ("the file was edited or damaged - restore it from a backup or its
recovery phrase"). Files written by this version carry `"version": 2`.

A file of the earlier format moves to version 2 the first time it is opened
with its password (with the identity move above, in the same load). A copy of
the file as it was is kept next to it as `wallet<N>.json.pre-v2-<time>` (never
overwritten; a second move adds a suffix). Whatever does not open with the
password or does not belong to the wallet - an archived key of another
password, a phrase that derives none of the wallet's keys, a recovery root that
is not one - is left out of the new file, said once when the wallet is opened,
and kept only in that copy. A failed copy or write leaves the file untouched.
Readers that need no password (the address of a file, its stored schemes, the
node's local wallet keys) read both versions.

The Qt wallet shows a stored phrase only when it derives both keys the wallet
uses now. A phrase wallet whose keys were replaced by new ones beside its
phrase (`resetWallet recreate` did that until it refused phrase wallets) still
holds the earlier keys in its archive, and the phrase restores those: the move
keeps it, but the phrase view says instead that it restores an earlier key set
and that the wallet file is the only backup of the current keys. While liboqs
is refused the view shows no phrase.

Older programs cannot open a version 2 file: they report a wrong password
("Account1 init failed: wrong password"). Upgrade the node, the website, the
web UI, the Qt wallet and the command-line tools together. To go back to an
older program, restore the `pre-v2` copy; keys made since the move are not in
it. `resetWallet file-recovery` needs a version 2 file: open the wallet once
with this version first.

### Limits

- Wallets, `recoverKey` and front ends must use the same identity address
  format and ChainTag as the node.
- While the primary scheme is paused the spare is the only live scheme; keys a
  forger of the spare vouches in that era cannot be told from your own new
  primary key, and the spare can be replaced only a week after both.
- Between the publication of a key (in the mempool) and its registration a
  forger of a live scheme can bind that key to an address of its own; nobody is
  locked: open with your other key or commit to a new spare (a week).
- Before a pause a forger can turn an account into a multisig of its own
  addresses or lock its coins into stake; a policy is pending for a week and
  a lock signed by the broken scheme in the week before the pause is undone,
  so the pause voids both. A forger can still stake your coins without a
  lock: unstake them once the staking pacing allows.
- A wallet without a recovery phrase cannot be recovered this way: back up
  its wallet file.
- Without an effective recovery commitment, the recovery tool cannot help:
  the account must wait until one of its registered keys works again.
- Opening an account that never registered a key (Case 3) needs the old key:
  keep the phrase or the wallet file of every address that may receive funds.

## Checking network state

For an offline integrity check, stop the node and run `go run ./cmd/checkState` to verify both roots and the undo journal. Exit 0 means the check passed, 1 means incomplete and 2 means corruption. Preserve wallets when restoring or rebuilding the blockchain database. `checkSupply` verifies retained heights and reports older heights as “not kept”.

`PersistStateOrDie` commits native records (`NV`), tree nodes (`NT`) and historical view inputs (`NW`) alongside EVM state. `HistoricalView` reads retained inputs, and `HK` indexes local staking history. Withdrawable staking rewards include settled and accrued amounts. DEX liquidity is held in pool shares, with `DexMinimumLiquidity` of 1,000 permanently reserved on the first deposit. A liquidity withdrawal burns shares for the corresponding fractions of both reserves.
