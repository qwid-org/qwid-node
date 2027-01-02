# A test chain on your own machine

One command starts a QWID chain with test coins. It needs Docker (Linux, or a
Mac with Docker Desktop or Colima), `git` and `curl`: no Go, no solc, no sync.

```bash
devnet/devnet.sh start           # the first time builds the node, 15 minutes or more
devnet/devnet.sh qwid balance    # wallet 1: 1,000,000 test QWD
devnet/devnet.sh qwid send -to qwd2… -amount 5
devnet/devnet.sh qwid deploy smartContracts/lottery.sol
devnet/test.sh                   # plays the lottery quickstart, about 4 minutes
devnet/devnet.sh stop            # the chain is kept
devnet/devnet.sh reset           # delete it; the next start makes a new one
```

- **Wallets.** Wallet 0 is the validator's. Wallets 1 and 2 hold 1,000,000 QWD
  each and can send at once. `qwid` runs as wallet 1; add `-wallet 2` for the
  other. The password of all three is `devnet`: these keys are for tests only.
- **API.** <http://127.0.0.1:18091>, the public API of
  [api-v1.md](../docs/api-v1.md), reachable from your machine only.
  `DEVNET_PORT` changes the port.
- **Blocks.** `BLOCK_SECONDS` (3) is the interval asked for when a chain is made.
  A single validator makes a block about every 4 to 5 seconds, however low
  you set it.
- **It is a real node.** The same program, rules, fees, 8 decimals, post-quantum
  signatures and RAND oracle as the mainnet, with its own chain ID (1337) and a
  new chain tag each time, so nothing signed here is valid on another network.
- **What it is not.** One validator: no forks, no other peers, no competition for
  blocks. Waiting times that count blocks, such as the week an escrow policy
  takes to start, are as long as on the mainnet.

The image is built from your last commit, so commit a change to the node before
`start`. Your `~/.qwid` is never read or written, and a node already running on
this machine is not disturbed. The chain lives in the Docker volume
`qwid-devnet`.
