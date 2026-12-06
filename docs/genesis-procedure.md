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
  it on chain later with an opening registration (the web UI's "Include public
  key", or the website automatically). The recipient can be the identity address
  of a wallet that is not in the staking list.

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

On its node machine, with this version of the code:

```
go run cmd/generateNewWallet/main.go
```

Choose `[1] create a new wallet`. The generator asks the node at 127.0.0.1 which
signature schemes are in force; with no node running it says so and uses the
default schemes, which is right for a new genesis. Write the 24-word recovery
phrase down. The wallet number you chose (0 by default) is `N` below.

Then print the wallet's genesis keys:

```
go run ./cmd/genesisTool keys -wallet N -out keys-<operator>.json
```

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
   `operational_account`, `locked_amount`, `released_per_block` as decided. The
   genesis operator has an entry for delegated account 1. The amounts are taken
   from `init_supply`; the genesis operator's identity receives the rest.
4. `transactions` (optional): per payment, `account` (the recipient), `amount`
   and the lock or policy fields. Leave `pub_key` and `signature` as `""`. Pay
   ordinary addresses only: a reserved address (a number in the first two
   bytes, zeros after: delegated accounts, reward and DEX accounts) makes the
   transaction fail to verify.
5. Leave the top-level `signature` as `""`.

## Step 3: the genesis operator signs it

On the genesis operator's machine (no node needed, and none should be running
on this config yet):

```
go run ./cmd/genesisTool sign -genesis genesis.json -wallet N
```

It asks for the wallet password and refuses a wallet that does not hold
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

**Any edit after signing invalidates the signatures:** a changed field changes
the ChainTag the header signs, and a changed transaction changes its own
signature. Edit, then sign again.

## Step 4: check before launch

1. Send the signed file to every operator. Each one installs it as
   `~/.qwid/genesis/config/genesis.json` and runs:

   ```
   go run ./cmd/genesisTool tag -genesis ~/.qwid/genesis/config/genesis.json
   ```

   Every operator must see the `chain tag` that `sign` printed. A different tag
   means a different file.
2. The genesis operator starts its node on an **empty database** (a fresh
   `~/.qwid/db`; a node whose stored block 0 came from another config refuses
   to start and names both config digests). At start the node:
   - checks the identities, keys and addresses as listed under "What genesis
     derives", and stops naming the entry at fault;
   - checks that its wallet holds `operator_pub_key` and `operator_pub_key_2`
     when it runs delegated account 1;
   - verifies every genesis transaction and the header signature, and stops if
     one fails (sign the file again with step 3);
   - logs `chain tag: <hex>`, which must be the tag `sign` printed, and
     `genesis block hash: <hex>`.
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

The tests do not load these files for their addresses. They build their own
configs, and only the shipped files' parameters (attestation slots, a ChainTag
from the file) are checked.
