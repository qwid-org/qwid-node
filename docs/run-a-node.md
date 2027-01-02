# Run a QWID node

> **Network:** QWID mainnet, chain id 1. Ethereum uses chain id 1 too, so check the
> chain tag, which only QWID mainnet has:
> `67b2bae4ecf71ee43360c152cab5456e391f746604e003fb601cb47b1d2dd2a5`.
> Step 2 compares it with your `genesis.json`.

From an empty Ubuntu 24.04 server to a node on the QWID mainnet. Copy each block
into the terminal as it is. Work as an ordinary user with `sudo`, not as root.

You need an x86-64 server with 4 cores, 8 GB of RAM and 250 GB of NVMe disk (at
least 2 cores, 4 GB and 100 GB SSD) and a public IPv4 address. Open TCP ports
16023, 18023 and 19023. Keep 19009 closed to the internet: it is the node's own
wallet connection.

## 1. Install the tools and libraries

Building the two libraries takes a few minutes on 16 cores and much longer on a
small server.

```bash
cd ~
sudo apt update
sudo apt install -y git wget tmux build-essential cmake ninja-build pkg-config \
  libssl-dev libsnappy-dev liblz4-dev libzstd-dev libbz2-dev zlib1g-dev

wget https://go.dev/dl/go1.26.12.linux-amd64.tar.gz
sudo rm -rf /usr/local/go && sudo tar -C /usr/local -xzf go1.26.12.linux-amd64.tar.gz
echo 'export PATH=$PATH:/usr/local/go/bin' >> ~/.profile && . ~/.profile

git clone --depth 1 --branch v10.4.2 https://github.com/facebook/rocksdb.git
make -C rocksdb -j$(nproc) static_lib
sudo make -C rocksdb install-static

git clone --depth 1 --branch 0.13.0 https://github.com/open-quantum-safe/liboqs.git
git -C liboqs rev-parse HEAD
cmake -S liboqs -B liboqs/build -GNinja -DOQS_BUILD_ONLY_LIB=ON -DBUILD_SHARED_LIBS=ON
ninja -C liboqs/build && sudo ninja -C liboqs/build install && sudo ldconfig
```

`rev-parse` must print `21b3f8b0fadbb19e2c6a5df0f165c953ead164e1`. If the
RocksDB build is killed, the server ran out of memory: use `-j2`.

## 2. Build the node

```bash
cd ~
go env -w CGO_LDFLAGS="-lrocksdb -lstdc++ -lm -lz -lsnappy -llz4 -lzstd -lbz2"
git clone --branch mainnet-v1.1.0 https://github.com/qwid-org/qwid-node.git
cd qwid-node && mkdir -p ~/qwid
go build -o ~/qwid/ ./cmd/mining ./cmd/generateNewWallet ./cmd/genesisTool ./cmd/qwid

mkdir -p ~/.qwid/genesis/config
cp genesis/config/genesis.json ~/.qwid/genesis/config/
cp .qwid/.env ~/.qwid/.env
~/qwid/genesisTool tag -genesis ~/.qwid/genesis/config/genesis.json 2>&1 | tail -2
```

The last command must print:

```
chain tag: 67b2bae4ecf71ee43360c152cab5456e391f746604e003fb601cb47b1d2dd2a5
protocol digest: 34b96b3eb2e0b2acd4f65b270b20604e04da9cd7283f7682e8018838f131841c
```

Another value means another network. Never edit `genesis.json`.

## 3. Fill in the settings

`nano ~/.qwid/.env`:

| Setting | Value |
|---|---|
| `NODE_IP` | your server's public IPv4 address |
| `DELEGATED_ACCOUNT` | a number from 1 to 255 that nobody operates yet: see the [list](https://wallet.qwid.org/v1/validators). If you want to attest or produce blocks, ask for a number on [Telegram](https://t.me/QWIDChain), so that nobody else gets it |
| `HEIGHT_OF_NETWORK` | the height the [explorer](https://explorer.qwid.org) shows now |
| `REWARD_PERCENTAGE` | your share of the rewards of those who stake with you, in tenths of a per cent: 200 is 20%, at most 500 |
| `STATS_URL` | leave it to show your node on the explorer's network page, with its address; empty to stay off it |

## 4. Create the node's wallet

```bash
~/qwid/generateNewWallet
```

Answer `0` for the wallet number, choose a password of at least 8 characters and
option `1`. Write the 24 words on paper; it asks for three of them. The warning
`no node RPC at 127.0.0.1:19009` is expected here, because the node does not run
yet.

## 5. Start

Start the node inside `tmux`, so that it goes on when you close the connection:

```bash
tmux new -s node
~/qwid/mining 3.224.122.58 18.158.175.188
```

Type the wallet's password (nothing shows while you type). Leave `tmux` with
Ctrl+B, then D; come back with `tmux attach -t node`. Ctrl+C stops the node
cleanly; a last line saying `database is closed` is harmless. Run one wallet on one node only.

To start it at boot instead, see `docs/systemd/qwid-node.service`.

## 6. Check that it follows the network

In another terminal:

```bash
~/qwid/qwid balance
```

It asks for the same password and prints the node's `height`. Compare it with
the explorer: the node first catches up (16,000 blocks took 12 minutes in our
test), then stays within a block or two. The
log is in `~/.qwid/logs`.

The node now follows and checks the chain. That needs no QWD.

## 7. Earn rewards

Attesting needs 1,000 QWD staked, producing blocks 1,000,000 QWD on your
delegated account, your own and your delegators' together. The foundation gives
the attesting stake to the [first 50 operators](https://qwid.org/operator.html).
Send QWD to the address `qwid balance` prints, 1,001 for a stake of 1,000: the
keys and the stake cost about 0.1 QWD in fees. Then:

```bash
~/qwid/qwid register                                # opens the account
~/qwid/qwid register                                # a minute later: the second key
~/qwid/qwid stake -account <DELEGATED_ACCOUNT> -amount 1000 -operator
```

Repeat `register` until it says there is nothing to register: an operator needs
both keys. New stake counts after 36 blocks, about six minutes. In an account
where others already stake, the operator changes after about a day.

## When something goes wrong

| You see | Do this |
|---|---|
| `undefined reference to BZ2_...` or similar while building | run the `go env -w CGO_LDFLAGS=...` line of step 2 |
| `cannot find -lrocksdb` | RocksDB is not installed: repeat its lines in step 1 |
| `peer is on another network` | compare the chain tag of step 2 |
| `connection refused` from `qwid` | the node does not run, or has not asked for its password yet |
| the height stands still | check that `HEIGHT_OF_NETWORK` is not above the real height and that outgoing connections are allowed |
| the node stopped | the reason is in `~/.qwid/logs/stops.log` |

Settings, upgrades and recovery: [README](../README.md) and
[node-requirements.md](node-requirements.md). Questions:
[Telegram](https://t.me/QWIDChain).
