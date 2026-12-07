# Making a genesis config

For the chain owner: how to build, sign and check the `genesis.json` a new
network (or a restart of one) starts from. Since stage 2B every address that
holds keys is an **identity address**, derived from the identity's two public
keys, and genesis registers those keys under it. A config from before stage 2B
does not load; see "The shipped configs" at the end.

The test `cmd/genesisTool` `TestGenesisProcedureEndToEnd` runs these steps in
code (two operator wallets in a temporary HOME, a config built from their keys,
signed, loaded and started), so the procedure and the code cannot drift apart.

## Roles

- **Operators** run validating nodes. Each one has a wallet on its node.
- **The genesis operator** is the operator whose node creates block 0 and runs
  delegated account 1. Its keys are the config's `operator_pub_key` and
  `operator_pub_key_2`, and its wallet signs the config.
- **The chain owner** assembles the config. It needs no wallet of its own and
  never sees a secret key: operators send only public data.

## What genesis derives

- The operator's identity is `IdentityAddress(key id of operator_pub_key, key id
  of operator_pub_key_2)`. A staking entry's identity is `IdentityAddress(key id
  of pub_key, key id of pub_key_2)` (`common.IdentityAddress`; a key id is
  `common.PubKeyToAddress` of the key). No JSON field holds these addresses
  except a staking entry's `account`, which must equal its identity.
- Both keys of the operator and of every staking entry are registered at height
  0 under that identity: key record, list entry, never voidable.
- A genesis transaction pays its `account`. It registers no key: its `pub_key`
  field is ignored (leave it `""`). The recipient owns a bare address and opens
  it on chain later with an opening registration (the web UI's "Register Key" on the Send tab, or the website
  automatically). The recipient can be the identity address of a wallet that
  is not in the staking list.

The node refuses to load a config (it stops at start-up and names the entry)
when:

- `operator_pub_key_2` is missing, or a staking entry has a `pub_key` but no
  `pub_key_2` (or a `pub_key_2` without a `pub_key`);
- a key is not hex, or does not have the length of the slot's scheme (the first
  key is a primary-scheme key, the second a secondary-scheme key);
- a staking entry's `account` is not the identity of its two keys;
- two entries of different identities share a key (one key belongs to one
  identity). The operator and its own staking entry repeat the same two keys,
  which is fine.

A staking entry with neither `pub_key` nor `pub_key_2` stakes for a bare
address: genesis registers no key for it.

## Step 1: every operator makes a wallet and sends its keys

On its node machine, with this version of the code. **Stop the previous
chain's node first** (if one runs on this machine): the wallet tools ask a
running node for its signature schemes, and the old chain's node would answer
with the old chain's.

**The genesis wallet is wallet 0.** The mining node always signs with wallet 0
(`~/.qwid/wallet/0/wallet0.json`), whatever other wallets the machine holds.
Keys of another wallet in the config are keys the node never uses: it would
run an identity with no stake and produce nothing for the staked one. If the
machine's wallet 0 already holds an older identity you want to keep, back it
up first, then create the new one in its place:

```
cp -a ~/.qwid/wallet/0 ~/.qwid/wallet-0-backup-$(date +%s)
```

Create the wallet:

```
go run cmd/generateNewWallet/main.go -genesis
```

Enter wallet number `0` (the generator asks you to type a confirmation before
it overwrites an existing wallet 0, and keeps a copy of the old file) and
choose `[1] create a new wallet`. `-genesis` makes the generator ask no node
and use the default signature schemes, the schemes a new genesis starts with.
(Without it the generator asks the node at 127.0.0.1, which is right for a
wallet on a running chain, not for a new one.) Write the 24-word recovery
phrase down.

Then print the wallet's genesis keys:

```
go run ./cmd/genesisTool keys -out keys-<operator>.json
```

(`-wallet` defaults to 0. For any other number `keys` prints a warning that
the node signs with wallet 0.)

It asks for the wallet password and writes:

```json
{
    "account": "<identity address, 40 hex>",
    "pub_key": "<first public key, hex>",
    "pub_key_2": "<second public key, hex>"
}
```

`keys` refuses a wallet whose address is not the identity of its two keys.
Send the file to the chain owner, together with the delegated account number
(1-254) the node will run and the stake. All three values are public. The
mining node prints the same values at start-up, under `GENESIS KEYS`.

## Step 2: the owner assembles genesis.json

Start from the parameters of an existing config in `genesis/config/`. Then:

1. Set `date` to a new value, the Unix time at which you prepare the config.
   The ChainTag is a hash of the whole config, so a config equal to one already
   used (an unchanged restart, or a mainnet config equal to a test config) is
   the same network, and its old transactions can be replayed. **Every network
   and every restart needs a config that differs**; the `date` is the simplest
   difference.
2. `operator_pub_key` and `operator_pub_key_2`: the genesis operator's `pub_key`
   and `pub_key_2`.
3. `staked_balances`: one entry per operator, with `account`, `pub_key` and
   `pub_key_2` copied from its keys file, and `amount`, `delegated_account`,
   `operational_account`, `locked_amount`, `released_per_block` as decided
   (a lock needs a release rate, see "Stage 2C" below). The
   genesis operator has an entry for delegated account 1. The amounts are taken
   from `init_supply`; the genesis operator's identity receives the rest.
4. `transactions` (optional): per payment, `account` (the recipient), `amount`
   and the lock or policy fields (a policy applies to the recipient, see
   "Stage 2C" below). Leave `pub_key` and `signature` as `""`. Pay
   ordinary addresses only: a reserved address (a number in the first two
   bytes, zeros after: delegated accounts, reward and DEX accounts) makes the
   transaction fail to verify.
5. Leave the top-level `signature` as `""`.

## Step 3: the genesis operator signs it

On the genesis operator's machine (no node needed, and none should be running
on this config yet):

```
go run ./cmd/genesisTool sign -genesis genesis.json
```

It uses wallet 0, the wallet the genesis operator's node runs. It asks for
the wallet password and refuses a wallet that does not hold
`operator_pub_key` and `operator_pub_key_2`. It signs every genesis transaction
(their signatures are part of the config digest, so they sign the bare
transaction hash: the stage 2A genesis exemption). It then signs the header
over the tagged message of the network the completed config makes, as every
header is signed since stage 2A. It writes the signed config back to the file
(`-out other.json` writes elsewhere) and prints:

```
chain tag: <64 hex>
```

`sign` rewrites the file in Go's formatting (for example
`message_initialization` becomes a base64 string). The ChainTag hashes the
decoded config, not the file's bytes, so the formatting does not matter.

It then checks the signed config the way the node will check it at start
(every genesis transaction and the header verified against the operator's keys)
and refuses, writing nothing, if a transaction would not verify - for example
one paying a reserved address.

**Any edit after signing invalidates the signatures:** a changed field changes
the ChainTag the header signs, and a changed transaction changes its own
signature. Edit, then sign again.

**Sign once, distribute the last signed file.** Signatures are randomized, and
the genesis transactions' signatures are part of the config digest. Every
`sign` run on a config with genesis transactions therefore gives a NEW ChainTag,
even with nothing edited. Only the file of the last run is the network: send
exactly that file, and compare its tag on every node (step 4). A copy signed by
an earlier run is another network.

## Step 4: check before launch

0. Every operator prepares its node:
   - `~/.qwid/.env` holds at least

     ```
     HEIGHT_OF_NETWORK=0
     DELEGATED_ACCOUNT=<the number sent to the owner in step 1>
     NODE_IP=<the node's external IP>
     ```

     (`HEIGHT_OF_NETWORK` left at the previous chain's height would make the
     node wait for blocks that do not exist; see CLAUDE.md "Configuration" for
     the other keys.)
   - The previous chain's database is set aside, the node stopped. This moves
     only `~/.qwid/db` (blocks and state); the wallets in `~/.qwid/wallet`,
     the `.env` and the genesis config stay where they are:

     ```
     mv ~/.qwid/db ~/.qwid/db-before-$(date +%s)
     ```

     (Delete the moved directory once the new chain runs.)
   - The node is started with `-log`, e.g. `go run cmd/mining/main.go -log
     <peer_ip>`: without it the `GENESIS KEYS` printout, the `chain tag` line,
     the operator warning below and the reason of a refused start are not
     written anywhere.
1. Send the signed file to every operator. Each one installs it as
   `~/.qwid/genesis/config/genesis.json` and runs:

   ```
   go run ./cmd/genesisTool tag -genesis ~/.qwid/genesis/config/genesis.json
   ```

   Every operator must see the `chain tag` that the LAST `sign` run printed. A
   different tag means a different file (or one signed by an earlier run).
2. The genesis operator starts its node on an **empty database** (a fresh
   `~/.qwid/db`; a node whose stored block 0 came from another config refuses
   to start and names both config digests). At start the node:
   - checks the identities, keys and addresses as listed under "What genesis
     derives", and stops naming the entry at fault;
   - checks that its wallet holds `operator_pub_key` and `operator_pub_key_2`
     when it runs delegated account 1;
   - verifies every genesis transaction and the header signature, and stops if
     one fails (sign the file again with step 3);
   - logs `chain tag: <hex>`, which must be the tag `sign` printed (a
     running node also answers `go run ./cmd/genesisTool tag -node 127.0.0.1`
     on its machine), and
     `genesis block hash: <hex>`;
   - logs a `WARNING:` when wallet 0's identity is not the operator of its
     `DELEGATED_ACCOUNT` in the staking state (genesis included). Only the
     genesis operator's wallet is checked against the config (above); for
     every other operator this warning is the only sign that wallet 0 is not
     the wallet of its staking entry or that `DELEGATED_ACCOUNT` is wrong. Such
     a node follows the chain but produces nothing. The warning never stops
     the node.
3. The other operators start their nodes on empty databases with the genesis
   operator's IP as peer. Each logs the same `chain tag` and `genesis block
   hash`. A node with another config is refused in the sync handshake (`GB`).
4. Wallets and tools (Qt, web UI, website, sendingTransaction, recoverKey,
   saleBot) fetch the tag from their node with the `CHTG` RPC and sign nothing
   until they have it. A tool that already holds a tag refuses to sign when its
   node answers another one.

Operators do not need to open their accounts: genesis registered both keys of
every staking identity. Every other address opens itself on chain with an
opening registration.

## Stage 2C: locks, policies and operators

These rules hold from height 0 of a genesis made with this version; the node
refuses to load a config that breaks them and names the entry.

**Locks need a schedule that ends within about five years.** For every
staking entry and genesis transaction (`genesis.validateGenesisLocks`, the
same rule as on chain, `account.LockScheduleRefusal`):

- `locked_amount` 0 with `released_per_block` 0 is no lock; a release without
  a lock is refused;
- `locked_amount` L > 0 needs `released_per_block` between
  ceil(L / `common.MaxLockBlocks`) and L. `MaxLockBlocks` is 15,768,000 blocks
  (about 5 years at 10 s a block); there are no permanent locks. The refusal
  names the minimum rate (`account.MinLockRelease`);
- a lock never names the DEX pool account (`common.GetDexAccountAddress`) as
  its staker.

The shipped `genesis_1node.json`, `genesis_2node.json`, `genesis_3nodes.json`,
`genesis_qemu.json` and `genesis_test_fusion.json` lock 10,000,000,000,000,000
base units (100,000,000 QWD) at 100,000,000 (1 QWD) per block - fully released
after 100,000,000 blocks, about 31.7 years - and are refused. For that amount
the minimum is ceil(10^16 / 15,768,000) = **634,195,840 base units (6.3419584
QWD) per block**, which releases it in exactly 15,768,000 blocks; any larger
rate up to the locked amount is valid. Their smaller locks (10^15 and 5 * 10^14
at 10^8 per block, 10,000,000 and 5,000,000 blocks) are valid as they are.
The owner regenerates these configs with steps 1-3 (they need regenerating for
stage 2B anyway); they are not edited by hand.

**Genesis locks belong to the staker.** A lock in a genesis staking entry or
genesis transaction is recorded as paid by the staker itself with slot mask 0
(`genesis.go`, `LockSender` = the staker): it counts as the staker's own stake
when the operator is chosen, and no scheme break ever voids it. A lock made on
chain records its payer and the slots of its signature; a break voids those
made less than a week before it.

**Policies: set them through a genesis transaction.** A genesis transaction's
`escrow_transactions_delay`, or `multi_sign_number` with `multi_sign_addresses`
(comma-separated hex addresses), makes its RECIPIENT (`account`) an escrow or
multisig account, in force from height 0 (`genesis.validateGenesisPolicies`).
On a running chain the same policy is pending for 60,480 blocks (about one
week, `RecoveryCommitMaturityBlocks`) before it takes force, so an account that
must be an escrow account on the first day - the sale's hot account - gets its
policy here. The load refuses:

- a policy outside `account.PolicyShapeRefusalWithin` (escrow or multisig,
  never both; a delay within 1..the config's `max_transaction_delay`; a
  multisig threshold of at least 1 and at most its signers, none named
  twice);
- a policy on a transaction that also locks (give the lock its own
  transaction);
- a policy for a reserved address (delegated, reward, DEX, recovery or zero);
- two transactions setting the same account's policy;
- a policy for the **genesis operator's own account**: that account would
  hold the operator's later genesis transactions. So the sale hot account is
  an address of its own, never the genesis operator's identity.

The recipient opens its account on chain as any genesis recipient does; from
an escrow or multisig account the opening carries the spare key's address only
(no recovery commitment; set that later with a commitment change, which the
policy holds like a transfer).

**Operators.** Each delegated account's first operator is the candidate of the
genesis allocation - the entry flagged `operational_account` with the largest
own stake, then the earlier `OperationalSince`, then the smaller address - in
force from height 0, nothing pending
(`blocks.ApplyGenesisOperatorChanges`). Every later change takes effect
8,640 blocks (about one day, `common.OperatorChangeDelayBlocks`) after it is
recorded.

**Single-validator devnet.** With one producing node, an operator change
(for example moving delegated account 1 to a new wallet) is applied by blocks
alone: the promotion happens at the end of the block 8,639 blocks after the
change was recorded. Until then only the OLD operator may produce. Keep the
old wallet producing for that day; if it stops, no block reaches the
promotion height and the chain stands still.

## The shipped configs

All seven configs in `genesis/config/` predate stage 2B and are refused at
load: their staking `account` is the first key's id rather than the identity
of the two keys, six of them have no `operator_pub_key_2`, and their signatures
cover the old addresses. The owner regenerates each one with steps 1-3, with
the operators' wallets, and a new `date`:

| File | Operator `operator_pub_key_2` | Staking entries | Genesis transactions |
|---|---|---|---|
| `genesis.json` | present | 1 (delegated 1) | none |
| `genesis_1node.json` | missing | 1 (delegated 1) | none |
| `genesis_2node.json` | missing | 2 (delegated 1, 2) | 1 |
| `genesis_3nodes.json` | missing | 3 (delegated 1, 2, 3) | 2 |
| `genesis_internal_tests.json` | missing | 1 (delegated 1) | none |
| `genesis_qemu.json` | missing | 2 (delegated 1, 3); the second has no `pub_key_2` | 2 |
| `genesis_test_fusion.json` | missing | 1 (delegated 1) | 2 |

All seven have the same `date` (1662296251), so configs that otherwise agree
would share a ChainTag: give each a date of its own. The `pub_key` of their
genesis transactions is ignored now. In `genesis_2node.json` and
`genesis_3nodes.json` it was the operator's key and in
`genesis_test_fusion.json` another account's, which genesis used to write as
the recipient's key record.

Five of them also carry a genesis lock that stage 2C refuses (see "Stage 2C"
above: 10^16 at 10^8 per block); give those entries a release rate of at
least 634,195,840 per block when regenerating.

The tests do not load these files for their addresses. They build their own
configs, and only the shipped files' parameters (attestation slots, a ChainTag
from the file) are checked.
