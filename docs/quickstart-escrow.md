# Payments you can take back: escrow without a contract

> **Network:** QWID mainnet, chain id 1. Ethereum uses chain id 1 too, so check the
> chain tag, which only QWID mainnet has:
> `67b2bae4ecf71ee43360c152cab5456e391f746604e003fb601cb47b1d2dd2a5`.
> `curl -s https://wallet.qwid.org/v1/network` shows it as `chainTag`.

On most chains a payment is final once it is sent, and a delay needs a smart
contract. On QWID the delay is a setting of the account. Every payment from an
escrow account waits for the time you chose, and until then you can cancel it.

Use it for

- **a savings or company account**: a wrong address or a stolen password shows up
  as a waiting payment, and you have hours to stop it;
- **orders**: the shop sees the payment at once and gets the coins when the delay
  ends.

This guide sets up such an account, sends and cancels a payment, and shows how a
shop watches one from its own program.

## Read this first

- **It is permanent.** Once the delay is in force, it can never be changed or
  removed. Use a separate wallet for it, not the one your node runs with.
- **It takes a week to start.** The setting takes force 60,480 blocks, about 7 days,
  after you send it. Until then the account is an ordinary one, and you can still
  call the setting off.
- **Only the sender can cancel, and nobody has to agree.** There is no arbiter. If a
  third person should decide, use a [multi-signature account](quickstart-multisig.md)
  or write a contract.
- **Staking is not delayed.** The delay covers payments to other accounts. An
  escrow account cannot deploy or call contracts, trade on the DEX or lock coins, so
  move your tokens out before the setting takes force: afterwards they stay there.
- **Fees are not delayed.** Each payment and each cancellation pays its fee at once.
  An escrow account can spend at most about 1,000 QWD on fees a day, so a stolen key
  cannot burn it all at once. From block 100,000 this is a rule of the network. Each
  payment also counts 0.1 QWD towards the limit, for its possible cancellation.

**You need** a node that has caught up ([run-a-node.md](run-a-node.md)) and its web
wallet. The phone and desktop apps cannot send from an escrow account. A shop that
only receives needs neither.

## 1. Make the escrow account

Create a new wallet, here number 5, and open the web wallet on the node's machine:

```bash
~/qwid/generateNewWallet          # wallet number: 5
cd ~/qwid-node && git fetch origin && git checkout origin/main
go build -o ~/qwid/ ./cmd/webui
~/qwid/webui
```

If the node is on a server, run `ssh -L 8080:127.0.0.1:8080 <user>@<server>` on your
own computer first. Open <http://localhost:8080>, unlock wallet `5` and send it some
QWD from another wallet. Then:

1. Press **Register key** in the **Send** tab and wait for the next block. This opens
   the account.
2. In the **Escrow** tab type the delay in blocks and press **Modify Account**. Leave
   the multi-signature fields empty.

| Delay | Blocks | Fee for each payment |
|---|---|---|
| 1 hour | 360 | 0.006 QWD |
| 6 hours | 2,160 | 0.036 QWD |
| 1 day | 8,640 | 0.14 QWD |
| 1 week, the longest | 60,480 | 1.00 QWD |

The wallet now shows the block in which the delay takes force. Changed your mind?
**Cancel Pending Policy** in the same tab calls it off, as long as that block has not
come.

## 2. Send a payment

After the week, send as always: recipient and amount in the **Send** tab. The wallet
adds the fee for the waiting time. The payment is in a block within seconds, and its
state is `held`.

The coins stay in your account while the payment waits, so keep enough for it. If
they are gone when the delay ends, the payment expires and the shop gets nothing.

## 3. Cancel it

In the **Send** tab paste the payment's hash under **Cancel Transaction**, press the
button and accept the fee, 0.035 QWD. The cancellation must be in a block before the
delay ends. After that nobody can take the payment back.

## 4. For the shop: wait for the credit

**Do not ship when you see the payment. Ship when it is credited.** The public API
tells the two apart:

```bash
curl https://wallet.qwid.org/v1/transactions/<hash>
```

| `state` | Meaning |
|---|---|
| `pending` | not in a block yet |
| `held` | in a block; the sender can still cancel |
| `confirmed`, with `creditHeight` | the coins have arrived |
| `cancelled` | the sender took it back |
| `expired` | the sender no longer had the coins |

[`watch_payment.py`](../examples/escrow-payment/watch_payment.py) does the waiting. It
needs Python 3.8, no account and no key:

```bash
wget https://raw.githubusercontent.com/qwid-org/qwid-node/main/examples/escrow-payment/watch_payment.py
python3 watch_payment.py <hash> <your qwd2… address> 5
```

A payment of 5 QWD that arrives:

```
22:04:52 pending: no block includes it yet
22:04:58 held: the coins have not moved yet
22:06:50 credited in block 28, 2 of 129 confirmations
…
PAID
```

And one the buyer took back:

```
22:03:49 pending: no block includes it yet
22:03:55 held: the coins have not moved yet
22:03:57 cancelled: the coins never moved
NOT PAID
```

The script checks what a shop must check, because the hash comes from the buyer:
that it is a payment, to your address, of exactly the agreed amount. After the credit
it waits for 129 confirmations, about 22 minutes: a node may replace its newest 128
blocks. For small amounts use fewer, for example `--confirmations 6`. The exit status
is 0 for paid and 1 for not paid, so another program can use it. Remember which hashes
you have already accepted, or a buyer can show the same payment twice.

For many orders do not start one script for each. Give every order its own address
and read the deposit feed, [`POST /v1/deposits/query`](api-v1.md#post-v1depositsquery).
It lists a payment only once it is credited.

## Next

[Deploy your first contract](quickstart-contract.md): a lottery with on-chain
randomness. Questions: [Telegram](https://t.me/QWIDChain).
