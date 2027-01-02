# Deploy your first contract: a lottery with on-chain randomness

> **Network:** QWID mainnet, chain id 1. Ethereum uses chain id 1 too, so check the
> chain tag, which only QWID mainnet has:
> `67b2bae4ecf71ee43360c152cab5456e391f746604e003fb601cb47b1d2dd2a5`.
> `curl -s https://wallet.qwid.org/v1/network` shows it as `chainTag`.

You will compile a Solidity contract, deploy it on QWID, sell tickets and draw a
winner with the chain's own random number. No oracle service, no extra keys:
the random value is part of every block.

The contract is [`smartContracts/lottery.sol`](../smartContracts/lottery.sol).
A ticket costs 1 QWD. Tickets sell for 30 blocks, about 5 minutes. Two blocks
later anyone can draw, and the winner collects the whole pot.

**You need**

- a running node that has caught up: [run-a-node.md](run-a-node.md),
- about 2 QWD in its wallet: deploying costs about 0.11 QWD, a call at most 0.01
  QWD, and a ticket 1 QWD.

No node, or no coins to spend yet? Start a
[test chain on your own machine](../devnet/README.md) with one command and use
[the terminal](#the-same-from-a-terminal). It is the same node software, with
free coins and faster blocks.

This runs on the mainnet, with real QWD. A lottery open to the public may need a
licence where you live. Treat this one as an example.

## 1. Install the compiler and the web wallet

On the machine that runs the node:

```bash
wget -O solc https://github.com/ethereum/solidity/releases/download/v0.8.24/solc-static-linux
sha256sum solc
sudo install -m 755 solc /usr/local/bin/solc

cd ~/qwid-node
git fetch origin && git checkout origin/main
go build -o ~/qwid/ ./cmd/webui
~/qwid/webui
```

`sha256sum` must print
`fb03a29a517452b9f12bcf459ef37d0a543765bb3bbc911e70a87d6a37c30d5f`.

The wallet listens on this machine only. If the node is on a server, open a
tunnel from your own computer and leave it running:

```bash
ssh -L 8080:127.0.0.1:8080 <user>@<server>
```

Open <http://localhost:8080> and unlock wallet `0` in the **Wallet** tab.

A new wallet can send nothing until its account is open. If you have not run
`~/qwid/qwid register` before, press **Register key** in the **Send** tab and wait
for the next block.

## 2. Compile and deploy

1. Open the **Smart Contract** tab. Replace the sample source with the content of
   `smartContracts/lottery.sol` and press **Compile Solidity**.
2. Press **Review deployment**. The wallet fills in the **Send** form: recipient
   `0` and the compiled code. Press the send button and accept the fee.
3. Find the transaction in the [explorer](https://explorer.qwid.org). Copy its
   **Contract Address**.

## 3. Buy a ticket

1. Back in **Smart Contract**, paste the contract address. The ABI is already
   there from the compilation; after a restart paste it and press **Load ABI**.
2. Choose `enter()`, press **Encode Input**, then **Review write transaction**.
3. In the **Send** form change the amount to `1` and send.

The first ticket starts the clock. Buy more from this wallet or another one:
every ticket is one chance. To read the state, choose `ticketsSold()` or
`closeBlock()`, press **Encode Input** and **Read contract**. Reading is free. The
answer appears under **Result**.

## 4. Draw and claim

Wait until the chain is two blocks past `closeBlock()`. Then send two more
transactions the same way, with amount `0`:

1. `draw()` picks the winner. `lastWinner()` shows who it is.
2. `claim()`, sent by the winner, pays out the pot.

The wallet tries every call before it asks you to sign. For one that comes too
early it warns with the contract's own words, `execution reverted: too early`:
press **Cancel** and it costs nothing. Sent all the same, it costs the fee.

## The same from a terminal

Without a browser, on the machine that runs the node (`solc` installed as above):

```bash
cd ~/qwid-node && go build -o ~/qwid/ ./cmd/qwid
~/qwid/qwid register                                       # once per wallet
~/qwid/qwid deploy smartContracts/lottery.sol              # prints the contract address
~/qwid/qwid call -amount 1 <contract> "enter()"
~/qwid/qwid read <contract> "ticketsSold()(uint256)"
~/qwid/qwid read <contract> "closeBlock()(uint256)"
~/qwid/qwid call <contract> "draw()"                       # two blocks past closeBlock
~/qwid/qwid read <contract> "lastWinner()(address)"
~/qwid/qwid call <contract> "claim()"                      # by the winner
```

Each command tries the contract first, shows the fee and asks before it sends,
then waits for the result. On the test chain write `devnet/devnet.sh qwid` in
place of `~/qwid/qwid` and leave out `register`, its wallets are ready; `devnet/test.sh` there plays this whole page by itself.
No node? Add `-api https://…`: see
[cli-wallet.md](cli-wallet.md#without-a-node). All options: [cli-wallet.md](cli-wallet.md#contracts).

## How the draw works

```solidity
(bool ok, bytes memory out) = address(0x101).staticcall("");
uint256 rand = abi.decode(out, (uint256));
```

The address `0x101` returns the random value of the block that includes your
transaction. Every block producer adds a secret that it committed to earlier, so
it cannot choose the result. Keep three rules in your own contracts:

- **Close first, draw later.** Never take a bet and settle it in the same block.
- **Let accounts draw, not contracts.** A contract can call `draw()`, look at the
  winner and cancel the call if it lost. `require(msg.sender == tx.origin)` stops
  that.
- **Keep the pot small next to a block reward.** The producer of a block sees its
  value first. It can leave a draw out of its block or give the block up, and
  then the next block draws. More in
  [oracle-randomness-limitation.md](oracle-randomness-limitation.md).

## What differs from Ethereum

- QWD has 8 decimals: 1 QWD is `1e8` in `msg.value`, not `1 ether`.
- A plain transfer without data does not run the contract's code, `receive()`
  included. Take payments in a function such as `enter()`.
- `ecrecover` always fails: accounts here sign with post-quantum keys, not ECDSA.
- Unused gas is not refunded: you pay for what is declared. The wallets try the
  transaction first and declare a little more than it used. If the contract's
  state changes before the block, it can need more and fail; set `-gas` higher
  when others call it at the same time.
- There is no Ethereum JSON-RPC, so MetaMask, Hardhat and Foundry cannot send
  transactions here. Test your logic with them, then deploy with this wallet, or
  from Hardhat with [hardhat-qwid](../tools/hardhat-qwid/README.md).
- Compile with `--evm-version paris`, as the wallet does.

Two larger examples are in [`smartContracts/`](../smartContracts): a token with
its own prize draw and a game that also reads the price oracle. Questions:
[Telegram](https://t.me/QWIDChain).
