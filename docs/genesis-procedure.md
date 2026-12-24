# Making a genesis config

For the chain owner: how to build, sign and check the `genesis.json` a new
network (or a restart of one) starts from. Since stage 2B every address that
holds keys is an **identity address**, derived from the identity's two public
keys, and genesis registers those keys under it. A config from before stage 2B
does not load, and neither does one from before stage 3E (it carries fields 3E
removed); see "Stage 3E" and "The shipped config" at the end.

The test `cmd/genesisTool` `TestGenesisProcedureEndToEnd` runs these steps in
code (two operator wallets in a temporary HOME, a config built from their keys,
signed, loaded and started), so the procedure and the code cannot drift apart.

## Roles

- **Operators** run validating nodes. Each one has a wallet on its node.
- **The genesis operator** signs the config with the wallet holding
  `operator_pub_key` and `operator_pub_key_2` and initially operates delegated
  account 1. Each node builds block 0 from that same signed file.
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
- A genesis transaction pays its `account`. With BOTH `pub_key` and `pub_key_2`
  set it also registers the recipient's two keys at height 0 (never voidable, as
  a staking entry's); `account` must then be their identity, and the same
  refusals apply as for a staking entry. With `pub_key` alone, or neither, it
  registers no key (`pub_key` alone is ignored; leave it `""`). The recipient owns a bare address and opens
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

Start from the parameters of `genesis/testdata/genesis-3e.json` (the unsigned
config of the shape the owner signs, with the testnet's values and
`"consensus_rules": "v2"`; see "Stage 3E" below for every field), or from the
shipped `genesis/config/genesis.json` (the signed mainnet config: work on a copy)
with its `signature` fields set to `""`, since any change needs new signatures.
Then:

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
   "Stage 2C" below). Leave `signature` as `""`, and `pub_key` as `""` unless the
   recipient's keys are to be registered from block 0: then set `pub_key` and
   `pub_key_2` from its keys file (`account` is that file's `account`). Pay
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

Before signing, the tool checks field names throughout the JSON, including
each transaction and staking allocation. Every `staked_balances[].account`
must contain exactly 40 hexadecimal digits, including for stakers without
registered keys. A validation error names the field and stops the operation
before the output file is written.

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
one paying a reserved address - or if no delegated account could produce block
1 (`genesis.ProducerRefusal`: an operator, `min_staking_for_node` staked and
matured, a place in the top 128; under `consensus_rules` "v2" the operator's
own stake must itself reach `min_staking_for_node`), naming what each staked
account lacks.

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
   - The node, `genesisTool` and the wallets are built against liboqs 0.13.0,
     the release tag (README, "Install OQS library"): at start every one checks
     the library's version and the known answers of the schemes it runs. A
     version that is not exactly the pinned release only WARNS (`WARNING:
     liboqs <v> is not the pinned release 0.13.0 - the known answers of the
     signature schemes decide`; a version older than the pin, or unreadable,
     stops it). A failed known answer of a scheme in force - or of one the
     chain retired - stops the node ("this liboqs does not implement <scheme>
     as the pinned release does - install liboqs 0.13.0 and restart"); a
     roster scheme without a vector fails the same way, and only a scheme
     outside the roster (an OV variant) warns.
   - The node is started as `go run ./cmd/mining <peer_ip>`; it always
     logs to `~/.qwid/logs` (the `GENESIS KEYS` printout, the `chain tag`
     line, the operator warning below), and the reason of a refused start is
     also in `~/.qwid/logs/stops.log`. It then asks for the password of wallet 0 on the
     terminal (`Password:`, read without echo) before it loads anything else,
     so start it in a terminal (or a `tmux`/`screen` session), not detached
     with its standard input closed - or unattended with
     `-password-file=<owner-only file>` (`docs/systemd/qwid-node.service`).
1. Send the signed file to every operator. Each one installs it as
   `~/.qwid/genesis/config/genesis.json` and runs:

   ```
   go run ./cmd/genesisTool tag -genesis ~/.qwid/genesis/config/genesis.json
   ```

   Every operator must see the `chain tag` that the LAST `sign` run printed. A
   different tag means a different file (or one signed by an earlier run) - or,
   since stage 3E, a different build: the tag also covers the binary's compiled
   protocol constants (sizes, delays, gas constants, the EVM gas schedule
   and fork set, signing domains - `genesis/protocolConstants.go`), and `tag`
   prints their digest as `protocol digest: <64 hex>`.
   Every operator runs the SAME release binary, and the `protocol digest`
   lines must match too. The digest depends on the config's rules as well:
   this release prints `34b96b3e...` for a `consensus_rules` "v2" config and
   `df5dd74b...` for a legacy one (in full under "Stage 3F").
2. The genesis operator starts its node on an **empty database** (a fresh
   `~/.qwid/db`; a node whose stored block 0 came from another config refuses
   to start and names both config digests). At start the node:
   - checks the identities, keys and addresses as listed under "What genesis
     derives", and stops naming the entry at fault;
   - verifies every genesis transaction and the header signature, and stops if
     one fails (sign the file again with step 3);
   - logs `chain tag: <hex>`, which must be the tag `sign` printed (a
     running node also answers `go run ./cmd/genesisTool tag -node 127.0.0.1`
     on its machine), and
     `genesis block hash: <hex>`;
   - logs a warning if the loaded staking state names a different operator
     for the next block or has no operator for `DELEGATED_ACCOUNT`. This
     applies to account 1 as well. A successor can sync from block 0 using
     its own wallet and the original signed file. It can produce for that
     account only once the operator change takes effect.
3. The other operators start their nodes on empty databases with the genesis
   operator's IP as peer. Each logs the same `chain tag` and `genesis block
   hash`. A node with another config is refused in the sync handshake (`GB`).
4. Wallets and tools (Qt, web UI, website, sendingTransaction, recoverKey,
   saleBot) fetch the tag and numeric chain ID from their node before signing.
   RPC `CHTG` with payload `ID` returns the 32-byte tag followed by a two-byte
   little-endian chain ID. Bare `CHTG` still returns the 32-byte tag. Upgrade
   the node before its clients. A changed tag or ID after reconnecting stops
   signing until restart. Set the website's `CHAIN_ID` to match the node.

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
  its staker;
- a staking position (staker and delegated account) holds at most 8 locks
  (`common.MaxActiveLocks`, protocol 3F-3; 64 before), counted over
  `staked_balances` and `transactions` together; the ninth is refused and
  named. Every genesis lock is the staker's own, so the chain's bound of 7
  locks paid by other addresses (`common.MaxForeignLocks`) does not arise at
  load.

Example: a lock of 10,000,000,000,000,000 base units (100,000,000 QWD) needs
at least ceil(10^16 / 15,768,000) = **634,195,840 base units (6.3419584 QWD)
per block**, which releases it in exactly 15,768,000 blocks; any larger rate up
to the locked amount is valid. (The example configs shipped before stage 2C
locked that amount at 1 QWD per block, about 31.7 years, and were refused.)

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

## Stage 3E: difficulty, attestations, compiled sizes

Stage 3E's rules hold from height 0 of a genesis made with this version. The
owner regenerates the testnet config once for it (stage 3F, the native state
rebuild, is planned for the same genesis):

1. **Remove five keys.** `difficulty_multiplier`, `difficulty_change`,
   `max_transactions_per_block`, `max_transaction_in_pool` and
   `attestation_bonus_denominator` are no longer genesis fields: the difficulty
   controller's constants, the block size (5,000 transactions), the pool size
   (50,000) and the block gas (150,000,000) are compiled protocol constants,
   and the attestation bonus is stake-weighted. A config that still carries
   any of them is refused at load, at `genesisTool sign` and at `genesisTool
   tag`, naming the key: `... "difficulty_multiplier" is no longer a genesis
   field (...); remove it and sign the config again (docs/genesis-procedure.md)`.
2. **`difficulty`** is the difficulty controller's start value and must lie in
   500..12,800 (`MinDifficulty`..`MaxDifficulty`; a value outside is refused).
   The controller (CLAUDE.md, "Difficulty controller") moves it by at most +36
   a block towards a 10 s mean; the design's estimate of the steady value is
   about 820 + 240 x log2(validators): start at **820** for one validator at
   launch (the testnet), about 1,280 for 4, about 2,000 for 32. Observed in the
   end-to-end run (`audit/AUD5_3E_E2E_EVIDENCE.md`): a mean difficulty of 903
   with one validator (heights 1-38) and 1,045 with two (heights 82-1005), at
   mean block times of 10.18 s and 9.98 s - the controller finds the level, the formula
   only says where to start. A lone validator at the floor of 500
   would make a block about every 4.2 s until the controller raises it.
3. **`block_time_interval`** is the controller's target in whole seconds, an
   integer in 1..3600: keep **10**.
4. **Attestations.** Set `"consensus_rules": "v2"` before signing (the owner's choice for the testnet restart). This selects parent-scheme attestations, a full-participation nonce size bound on the default schemes and a minimum own stake for the operator of a validator-sized account: in a delegated account holding at least `min_staking_for_node`, only an operational staker whose own stake reaches `min_staking_for_node` can be its operator (a stake split so that none does leaves the account without an operator, and `sign` refuses a config with no producer for block 1). It also refuses a `min_staking_for_attester` below 1,000 QWD while attestations are on. Omitting the field keeps the legacy attestation rules. Either way the recovery bind epoch (KEYS-12) applies, and a config signed under an earlier protocol must be signed again (see "Stage 3F"). Keep `attestation_slots` **254** (the switch, 0 or absent
   = off, and the cap per block) and `attestation_producer_per_mille` **900**,
   and set `min_staking_for_attester` to **100000000000** (1,000 QWD, the
   owner's choice). Why: the attestation share (S = 4.14 QWD a block on the
   testnet's supply) is now paid pro rata to the attesters' matured stake, and
   what attester stake that did not attest would have taken is not minted - so
   the first attester of a new chain receives all of S, 4.14 x 8,640 = 35,770
   QWD a day, until others stake. At 10 QWD (the old value) that is 3,577 times
   its stake a day; at 1,000 QWD 35.8 times (accepted for the testnet); 100,000
   QWD would bring it to about 36% a day, close to the genesis validator's.
   The windfall ends as attester stake joins.
5. **Schemes.** The default schemes (Falcon-padded-512, MAYO-2) are fixed-length
   and fit the handshake; genesis refuses a default outside
   `oqs.FixedLengthSignatureSchemes` or a primary beyond the handshake bounds.
6. **New `date`, sign once** (step 3), and compare `chain tag` AND `protocol
   digest` with the same release binary on every node (step 4).
7. **Every node starts on a fresh database** (step 4.0): blocks, accounts,
   staking, DEX, the EVM store, the key registry (`PR`/`PB`/`PS`/`PJ` and the
   new `PC`) and the pools are reset, and so is the ChainTag - every signature,
   recovery secret and RANDAO seed of the old network is void. Wallet files,
   identity addresses and website accounts survive; every address outside the
   genesis staking list opens itself again, and commitments, policies, locks
   and binds exist only where genesis sets them. The website's paying wallet is
   funded and opened again at its unchanged address.
8. **saleBot:** its store pins the old ChainTag and is refused ("store <file>
   belongs to the QWID network with chain tag X, but the node answers Y:
   refusing to deliver on another network"; a store from before the tag was
   pinned, holding records, is refused with "... it belongs to the chain before
   the new genesis ..."); archive it, never edit it, and start
   the bot on a NEW `-store` file with a `-start-block` at the sale contract's
   current block (docs/sale-runbook.md).
9. **Commit the new file** as `genesis/config/genesis.json`. From then on the
   test `TestShippedGenesisIs3E` (which skips while the shipped file is signed
   under an earlier protocol digest) loads and verifies it. CI's provisioning
   step (`.github/workflows/ci.yml`) keeps copying the unsigned fixture
   `genesis/testdata/genesis-3e.json`; it never copies or edits the shipped
   file.

The shipped file is signed under this build's protocol, `3G-3`: it verifies
and a node starts on it (see "The shipped config").

On the live pre-3E testnet (until its restart) a third-party lock released after
one block and unstaked at once can lower a delegated account's matured stake
below the node minimum for 36 blocks - with one validator holding exactly the
minimum, no producer is left and the chain halts. Stage 3E floors matured stake
per staking entry; until then keep every validator's stake above the node
minimum by more than any lock an outsider could place.

## The shipped config

`genesis/config/genesis.json` is the only config in the repository: the owner's
SIGNED config of the mainnet (`chain_id` 1), of the same shape as the fixture
`genesis/testdata/genesis-3e.json`, signed again for each protocol version and
each new genesis. To join that network, copy it to
`~/.qwid/genesis/config/genesis.json` and check its tag (step 4). The owner
replaces it only for a new genesis, with a new `date`. The file in the
repository now was signed on 2026-12-24 under protocol `3G-3`
(`"consensus_rules": "v2"`, `attestation_slots` 254, `date` 1798145481), and
`tag` must print for it:

```
chain tag: 67b2bae4ecf71ee43360c152cab5456e391f746604e003fb601cb47b1d2dd2a5
protocol digest: 34b96b3eb2e0b2acd4f65b270b20604e04da9cd7283f7682e8018838f131841c
```

Do not edit it or sign it again: either makes another network. The `chain_id` 1
config signed on 2026-12-20 (chain tag `b6e83bcb...`) was a rehearsal network's;
never start the mainnet from it.

The example configs shipped before stage 2B (`genesis_1node.json`,
`genesis_2node.json`, `genesis_3nodes.json`, `genesis_internal_tests.json`,
`genesis_qemu.json`, `genesis_test_fusion.json`) were removed: they predate
identity addresses and the lock rules and no longer loaded. For a devnet of
your own, build a config with steps 1-3, starting from the unsigned 3E fixture
`genesis/testdata/genesis-3e.json` (the shipped `genesis/config/genesis.json`
is the owner's SIGNED config of the same shape, signed again for each protocol
version and each new genesis; a copy signed under another protocol does not
start on this build).

The tests do not load the shipped file for its addresses. They build their own
configs; the file's parameters (attestation slots, a ChainTag from a file, the
genesis header's scheme bytes) are checked on `genesis/testdata/genesis-3e.json`,
an unsigned config of the 3E shape, and `TestShippedGenesisIs3E` checks the
shipped file itself once it is a 3E config (it must decode, load and verify as
signed).

## Protocol 3G-1: keys identified by their scheme's name

Protocol `3G-1` changes how a key id and an identity address are computed (the key's
scheme NAME is part of its id: `common.KeyID`, `QWID-key-v2`, `QWID-identity-v2`), so
**every identity address differs from the one the same keys had before**, and a
`genesis.json` written for an earlier protocol names staking accounts this build
refuses ("staking account ... is not the identity of its keys"). For a 3G-1 genesis:

1. Every operator runs `go run ./cmd/genesisTool keys -out keys-<operator>.json` again
   with a wallet loaded by THIS build. The first load moves the wallet file to version 3,
   keeps a copy `wallet<n>.json.pre-v3-<UTC time>` and prints the old and the new address.
   The public keys are unchanged; only `account` is new.
2. The owner replaces each `staked_balances[].account` (and any genesis transaction's
   recipient that is an identity address) by the new address, sets a new `date`, blanks
   the `signature` fields and signs once (Step 3).
3. `go run ./cmd/genesisTool tag` must print the protocol digest of this build:
   `34b96b3eb2e0b2acd4f65b270b20604e04da9cd7283f7682e8018838f131841c` for
   `"consensus_rules": "v2"` (`df5dd74b5a34697f2749094686888bba0bc4c37f39e08b2d1662c08bd24daa6b`
   for a legacy config).

### Protocol 3G-2 (audit 2026-12-15)

Protocol `3G-2` adds three consensus rules and so changes both protocol digests (the
values in step 3 above are those of `3G-3`, below; under `3G-2` they were `a69a6581...`
and `2a523d59...`, under `3G-1` they were `91e789d9...` for
`"consensus_rules": "v2"` and `b19b0a72...` for a legacy config): a pause of the primary
needs operators of two thirds of the eligible stake to hold a key of the scheme that
becomes active which the pause does not void; an operator's two keys must be of the
schemes the two slots run as of the judged block; a commitment change of an opened
account is signed only by the account's current key of its scheme. A config signed under
`3G-1` keeps its addresses - only its signatures are made again: blank the `signature`
fields, sign once with this build (Step 3), compare `genesisTool tag`, and start every
node from a fresh database.

### Protocol 3G-3 (RANDAO at an operator change, lock OptData, DEX transfer result)

Protocol `3G-3` changes three consensus rules and so both protocol digests (the values in
step 3 above are those of `3G-3`; under `3G-2` they were `a69a6581...` for
`"consensus_rules": "v2"` and `2a523d59...` for a legacy config): a delegated account's
RANDAO commitment is cleared whenever a new operator takes the account, also at once
(before, only the delayed promotion cleared it, and an operator that took an abandoned
account at once could not open its predecessor's commitment and produced nothing for
`RandaoCommitExpiry` blocks, about a day); a lock paid into another address's stake that
carries OptData is invalid; and the DEX takes a token's `transfer` as done only when it
returns nothing or a non-zero 32-byte word. A config signed under `3G-2` keeps its
addresses - only its signatures are made again, as for `3G-2`.

The default schemes may now be any two DIFFERENT schemes of the 23-scheme roster, also
two of one public-key length (the two SPHINCS+ 128s variants); the primary must still fit
the handshake (public key <= 15,095 bytes, key + signature <= 15,215).

## Stage 3F

The shipped mainnet config was signed for protocol `3G-3` (above; `3G-2`, `3G-1` and `3F-4` before it) on 2026-12-24; the signing steps in this section are for the next genesis, signed once. The protocol version changes the ChainTag. Protocol `3F-4` (multisig transactions settle once, RF-1; `3F-3` was the recovery bind epoch, KEYS-12) changes the protocol digest of every configuration, legacy ones included - they no longer keep the digest they were signed under - so every network started under an earlier protocol needs a new signed genesis for this release; a node of this build stops at start on a database of the old genesis. For a new genesis take a copy of the shipped config with `"consensus_rules": "v2"`, `attestation_slots` 254 and a new `date`: set `signature` and every transaction's `signature` to `""`, sign it once with this build (`go run ./cmd/genesisTool sign -genesis <copy>`, the genesis operator's wallet 0), and compare `chain tag:` and `protocol digest:` from `go run ./cmd/genesisTool tag -genesis <copy>` with the same release build on every operator's machine. For a `consensus_rules` "v2" config `tag` must print `protocol digest: 34b96b3eb2e0b2acd4f65b270b20604e04da9cd7283f7682e8018838f131841c`; `df5dd74b5a34697f2749094686888bba0bc4c37f39e08b2d1662c08bd24daa6b` is this build's digest for a legacy config (no `consensus_rules`), so seeing it means the field is missing (`TestProtocolDigestsNamedInProcedure` pins both). Then the sale prover follows (`ethereum/sale/prover/README.md`). Its guest pins one protocol digest (`PROTOCOL` in `ethereum/sale/prover/header/src/genesis.rs`, still protocol `3F-2`'s legacy digest) and the ChainTags of the networks it executes, and its fixtures are legacy configs. A v2 network therefore needs the guest to take the digest by the config's `consensus_rules` (or every fixture regenerated as v2), the new ChainTag, and fixtures regenerated from the signed file and the new chain's first blocks - a change of the guest image. Distribute that exact signed file to every node. Startup requires a fresh-format database. Genesis uses the native setters, rejects duplicate staking allocations for the same address and delegated account before writing, and records stake as already mature. A zero lock creates no lock record. Genesis commits the combined root and the hash of block 0 at `SC`+0 and the historical view at `NW`+0. A database whose `SC` records hold the root alone (32 bytes) was written by an older node and is refused at startup: delete the blockchain database, not the wallets, and resync. Check that balances, stake and rewards account for the full genesis supply. After the first day, stop a node and run the offline state and supply checks.

### Reguły nowego genesis 3F-2

Pozycja stakingowa to para adres właściciela i numer konta delegowanego. Na wysokości bloku może mieć 8 aktywnych blokad, w tym 7 opłaconych przez inne adresy (protokół 3F-3; wcześniej 64 i 63). Wczytanie genesis liczy blokady każdej pozycji w `staked_balances` i `transactions` razem i odrzuca dziewiątą. Blokada zwalnia miejsce na pierwszej wysokości, na której jej pozostała kwota wynosi zero. Limit obejmuje wcześniejsze transakcje tego samego bloku. Wypłata odblokowanej części zachowuje dotychczasowe zasady. Indeks 0x85 przechowuje najbliższe pełne uwolnienie każdej pozycji. Koniec bloku usuwa wygasłe wpisy z maksymalnie 64 pozycji w kolejności indeksu. Nowa blokada usuwa wygasłe wpisy swojej pozycji od razu.

Przed pauzą lub zastąpieniem schematu właściciel powinien przygotować i doprowadzić do dojrzałości zobowiązanie odzyskiwania. Poniższe decyzje dotyczą uprawnień wynikających z protokołu.

| Stan | Dowód uprawnienia |
|---|---|
| Konto nieotwarte, własny aktywny klucz tożsamości | Podpis tym kluczem i identyfikator partnera tworzący adres konta. |
| Konto nieotwarte, rejestrowany klucz należy do wstrzymanego schematu | Podpis rejestrowanym kluczem i osobny podpis aktywnym kluczem partnera nad tą samą transakcją. Drugi podpis obejmuje sieć, nadawcę, opłatę, wysokość i nonce. Klucz partnera może być przypisany do innego konta i zachowuje to przypisanie. |
| Konto nieotwarte, drugi klucz pochodzi z wycofanego schematu | Ścieżka ujawnienia klucza adresowego z wiązaniem i wymaganym okresem oczekiwania, jeśli dowód spełnia reguły ujawnienia. |
| Konto otwarte, klucz zapasowy stał się nieważny po kolejnej pauzie | Użycie wcześniejszego dojrzałego zobowiązania odzyskiwania zgodnie z regułami ujawnienia. |
| Konto otwarte bez dojrzałego zobowiązania i bez wcześniejszego weryfikowalnego dowodu właściciela | Odmowa odzyskania. Administrator i fundacja nie mają uprawnienia do przejęcia konta. |

Nowe genesis dopuszcza 21 schematów z wektorami testowymi. Wyklucza rodzinę OV w obu slotach i w głosowaniach o zastąpieniu. Producent wybiera autoryzowane dowody oracle według malejącego dojrzałego stake, następnie rosnącego numeru delegowanego i leksykograficznie według zakodowanego dowodu.

Dla genesis 3F-2 zatwierdzono limit 150 000 000 gazu na blok po pomiarze na maszynie referencyjnej Ryzen 9 7900X. W najwolniejszym zmierzonym przypadku pełny blok z zimnymi odczytami CALL zajął 6,468 s. Przed każdą próbą zsynchronizowano pliki bazy, zastosowano POSIX_FADV_DONTNEED i ponownie otwarto RocksDB. [Wyniki pomiarów B](../audit/2026-12-09/PLAN_NAPRAWY.md)
