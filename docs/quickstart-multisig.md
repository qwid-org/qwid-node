# A shared treasury: payments that need several signatures

> **Network:** QWID mainnet, chain id 1. Ethereum uses chain id 1 too, so check the
> chain tag, which only QWID mainnet has:
> `67b2bae4ecf71ee43360c152cab5456e391f746604e003fb601cb47b1d2dd2a5`.
> `curl -s https://wallet.qwid.org/v1/network` shows it as `chainTag`.

A company, a club or a family often wants one account that no single person can
empty. On QWID this is a setting of the account, not a contract: you name the
signers and how many of them must agree. A payment then waits until enough have
signed.

This guide sets up a treasury that needs 2 of 3 signatures, sends a payment from it
and collects the signatures.

## Read this first

- **It is permanent.** Once the setting is in force, neither the signers nor the
  number can be changed. Choose more signers than you need, such as 2 of 3, so that
  one lost wallet does not freeze the money.
- **The treasury has a wallet of its own, and you need it for every payment.** Only
  that wallet can propose a payment. Signers alone cannot move anything, so back it
  up as carefully as theirs.
- **It takes a week to start.** The setting takes force 60,480 blocks, about 7 days,
  after you send it. Until then one signature moves the money, so fund the treasury
  after that, and first check the signers' addresses.
- **It holds and pays QWD only.** The treasury cannot deploy or call contracts, trade
  on the DEX or lock coins. Do not send tokens to it: it could not move them again.
- **Staking is not covered.** Whoever holds the treasury's wallet can stake its coins
  without asking. They stay the treasury's own, but are not free to spend meanwhile.
- **Fees are not covered either.** A fee is paid at once, before anyone signs, and it
  does not come back except for the unused part of the waiting fee. Whoever holds the
  treasury's wallet can waste coins this way, at most about 1,000 QWD a day, but not
  take them. From block 100,000 this limit is a rule of the network. Give that wallet
  only to someone you trust.

**You need** a node that has caught up ([run-a-node.md](run-a-node.md)), one for each
person who signs. The phone and desktop apps can receive from a treasury, but not
propose or sign.

## 1. Collect the signers' addresses

Every signer opens an ordinary account on their own node and keeps a little QWD in it:
a signature costs 0.003 QWD.

```bash
~/qwid/qwid register     # opens the account
~/qwid/qwid balance      # shows its address, qwd2…
```

## 2. Make the treasury

Create a new wallet for it, here number 5, and open the web wallet:

```bash
~/qwid/generateNewWallet          # wallet number: 5
cd ~/qwid-node && git fetch origin && git checkout origin/main
go build -o ~/qwid/ ./cmd/webui
~/qwid/webui
```

If the node is on a server, run `ssh -L 8080:127.0.0.1:8080 <user>@<server>` on your
own computer first. Open <http://localhost:8080>, unlock wallet `5` and send it about
1 QWD from another wallet for fees. Then:

1. Press **Register key** in the **Send** tab and wait for the next block.
2. In the **Escrow** tab leave the delay at `0`, type `2` as the number of approvals
   and paste the three addresses, separated by commas. Press **Modify Account**.

The wallet shows the block in which the setting takes force. **Cancel Pending Policy**
in the same tab calls it off before that block.

## 3. Propose a payment

After the week, unlock the treasury's wallet and send as always: recipient and amount.
The payment gets into a block and waits there. Copy its hash and give it to the
signers.

The wallet asks for a larger fee than usual, 1 QWD for the treasury and 1 for each
signer: here 4 QWD. It pays for a week of waiting. What is not used comes back with
the last signature. In our test the payment was signed after ten blocks and cost
0.001 QWD in the end.

## 4. Look, then sign

A signature names the payment only by its hash. Never sign a hash you were just sent.
See first what it stands for:

```bash
wget https://raw.githubusercontent.com/qwid-org/qwid-node/main/examples/multisig-treasury/treasury.py
python3 treasury.py <treasury address>
```

[`treasury.py`](../examples/multisig-treasury/treasury.py) reads the public API and
needs no key. It lists every waiting payment and who has signed it:

```
95.9995 QWD, 2 of 3 signatures

25 QWD to qwd2eu328hdv4jfv70rjkjent04hvlt8jq65846c6v
  hash b9afffd4b834f76b698d2aba40a6be83c06ee37a0b381ae3d68540a6d9b7be55, block 4, 1 of 2 signatures
  [x] qwd24lqp5axmmj93am3majv054llz0stcujundsc0g
  [ ] qwd2cuwev5nnwjeprj6j6j5c3vps9e9qwnkr8jsnge
  [ ] qwd2vf59gx9gjjpgm6hvz926708cwscdrwa9p7sgth
```

If the amount and the recipient are right, each signer signs from their own wallet:

```bash
~/qwid/qwid approve -tx <hash> -to <the payment's recipient>
```

The web wallet does the same: in the **Send** tab type the payment's recipient, amount
`0`, and the hash in **Multi-Sig Transaction Hash**.

With the second signature the money moves, in the same block. A signature from anyone
who is not a signer is refused.

## When a payment is not signed

It expires after about a week, and the coins never leave the treasury. Nobody can
cancel it earlier, but without enough signatures nothing happens. The fee for the
waiting is then used up.

The coins are not set aside while a payment waits. If the treasury cannot pay when the
last signature arrives, the payment expires as well.

## For whoever is paid

A waiting payment is visible at once, but it is not money yet. Wait for the credit with
[`watch_payment.py`](quickstart-escrow.md#4-for-the-shop-wait-for-the-credit).

## Next

[Payments you can take back](quickstart-escrow.md): an account whose payments wait
and can be cancelled. [Deploy your first contract](quickstart-contract.md). Questions:
[Telegram](https://t.me/QWIDChain).
