# Audit 2026-12-05, stage 2A: network binding (ChainTag)

Status: design, awaiting approval (builder check done)
Findings: GENESIS-01 (Critical), GENESIS-02, GENESIS-03, GENESIS-04 (High),
GENESIS-06, GENESIS-07, GENESIS-08 (Low/Info, closed by the same mechanism)
Source: `AUDIT_2026-12-05_VERIFICATION.md`, lane "keys", "Network binding design"

## Where this sits

Stage 2 is the consensus package that ships with ONE new genesis. It is four
sub-projects, designed and planned one at a time, built on one branch family,
released together:

| Part | Content | Why this order |
|---|---|---|
| 2A | network binding (this document) | 2B's proof of possession signs over ChainTag |
| 2B | keys: KEYS-01, 02, 09, 13, then KEYS-03 as a two-step account opening (own design) | uses 2A |
| 2C | operator and governance: GOV-02, 03 (delayed operator change, RANDAO commitment on the delegated account), GOV-04; the parked staking items; header-batch eligibility and the D0 leftover | independent of 2B |
| 2D | EVM: EVM-02, EVM-08 as per-key storage with an incremental state root (own design) | redefines the state root last, after 2C changed staking state |

## Intent

Every QWID network signs the same bytes today: a transaction's signature
covers its hash, and the hash's only network input is `ChainID` (int16, 23 in
every genesis config). A transaction, a validator nonce, a block header, a
recovery secret and a RANDAO seed made on one network are valid material on
another network that shares keys (testnet and mainnet will). The goal: nothing
signed or derived for one network is usable on another, where "network" means
"the exact genesis.json", so a copied or edited config is a different network
too.

## Goals

1. A transaction, nonce or header signed for network A never verifies on
   network B.
2. A recovery secret or RANDAO seed revealed on A reveals nothing usable on B,
   for the same phrase and keys.
3. A validator nonce embedded in a block is one built on that block's own
   ancestry (GENESIS-03).
4. A nonce cannot carry bytes outside its signature (GENESIS-04, consensus
   part).
5. Signatures of different kinds are not interchangeable (GENESIS-08).

## Non-goals

- Changing `tx.Hash`, the header hash, merkle roots or any DB key.
- Widening or changing `ChainID`: it stays int16 and stays 23.
- P2P handshake transcript binding (GENESIS-05 / KEYS-05): wire version, not
  consensus; stage 3.
- Migration of existing signatures: this ships with a new genesis.

## Anti-goals

- A rule keyed on `Height == 0`. An ordinary transaction may be stamped
  height 0 and is accepted in blocks 1..8640; the genesis exemption is keyed
  on the call site only.
- A wallet that signs when it does not know the network. No silent default
  tag, no fallback to "the compiled-in chain".

## Approaches considered

1. **ChainTag in the signed message, hash unchanged (chosen by the owner).**
   Sign `H(kind ‖ ChainTag ‖ hash)` instead of the bare hash. Storage, merkle
   roots, dedupe, the `bx` hash check and every hash a user sees stay as they
   are; the change is confined to the few sign/verify functions.
2. ChainTag inside the hash preimage. Also binds, but changes every
   transaction and block hash derivation and the wallets' hash displays for no
   extra security. Rejected.
3. A distinct `chain_id` per network. Covers testnet versus mainnet only; a
   copied config, recovery secrets and RANDAO seeds stay shared. Rejected by
   the owner.

## Design

### ChainTag

`ChainTag = BLAKE2b-256( LB("QWID-chain-v1") ‖ GenesisConfigDigest )`, 32 bytes.
`GenesisConfigDigest` already exists (`genesis.GenesisConfigDigest`): the hash
of the whole genesis.json minus its signature, stored as the genesis block's
`StateRoot`. `LB(x)` is the codebase's length-prefixed encoding
(`common.BytesToLenAndBytes`).

The digest is over the canonical re-marshal of the Go `Genesis` struct, not
over the file's bytes: whitespace, key order and unknown fields do not change
it, and a field added to the struct without `omitempty` would change it on
every network. The vectors document prints the canonical JSON in full, and a
test pins the digest of a fixed config so that such a field cannot slip in
unnoticed.

- Node: set once in `setInitParams` (`common.SetChainTag` /
  `common.ChainTag()`), which runs before the pool reloads, the RPC server,
  sync and the nonce service, so before any signature is made or checked.
  Reading it unset is an error, never a zero tag.
- A node with a stored chain takes the tag from block 0's `StateRoot` in its
  database and refuses to start when the digest of genesis.json differs from
  it. Today nothing compares the two; with the tag taken from an edited file
  the node would sign everything for a network that does not exist and be
  banned by its peers. The file alone decides only when the genesis block is
  being created.
- Offline tools: `genesis.ChainTagFromFile(path)` computes it from
  genesis.json without a wallet or a database.
- Processes that sign or verify QWID signatures, other than the node: the Qt
  wallet, webui, website, sendingTransaction, recoverKey and saleBot. Each
  fetches the tag from its node over a new no-wallet RPC command `CHTG`
  (reply: the 32 bytes; added to `ConnectionsWithoutVerification`) at start
  and after a reconnect, and sets it in its process. recoverKey falls back to
  genesis.json when no node answers; nothing falls back to a constant.
- Processes that need no tag: the explorer, registerPubKey, scanChain,
  checkSupply, resetWallet (none signs or verifies) and generateNewWallet,
  which signs nothing and derives no recovery secret. The generator must not
  need one: it creates the operator wallet whose key goes INTO genesis.json.

The wallet-node RPC is loopback and unauthenticated today; a wallet trusts its
node for the tag exactly as it trusts it for balances and scheme names.

### What is signed

One helper, `common.SigningMessage(kind string, hash []byte) ([]byte, error)`
= `BLAKE2b-256( LB(kind) ‖ ChainTag ‖ hash )`.

| Signature | Kind | Today signs | Will sign |
|---|---|---|---|
| transaction (`Transaction.Sign` / `Verify`) | `QWID-tx-v1` | `tx.Hash` | `SigningMessage(kind, tx.Hash)` |
| validator nonce (same functions, nonce role) | `QWID-nonce-v1` | `tx.Hash` | same, nonce kind |
| block header (`BaseHeader.Sign` / `Verify`) | `QWID-header-v1` | hash of the header bytes | `SigningMessage(kind, that hash)` |
| nonce second signature | existing domain `QWID-NONCE-SIG2-v1` | `H(LB(domain) ‖ hash)` | `H(LB(domain) ‖ ChainTag ‖ hash)` |
| address opening (`AddressOpenMessage`) | existing domain | ... ‖ ChainID | ... ‖ ChainTag |
| signed RPC request (`SignRPCRequest`, GENESIS-06) | `QWID-rpc-v1` | request ‖ guard | `SigningMessage(kind, H(request ‖ guard))` |

The role (transaction or nonce) comes from the caller, as `txKind` already
does; it is never inferred from fields the sender chooses. `Transaction.Sign`
has no role today and nonces use it too: it becomes `SignTx` and `SignNonce`.

Every verification goes through the helper. One sits outside
`Transaction.verify` today: `transactionServices.intrinsicVerifyFailure`
calls `wallet.Verify` on the bare hash. Left alone it would judge every
honest transaction an intrinsic failure and make nodes ban their honest
peers. A test asserts that no non-genesis code passes a bare transaction or
header hash to `wallet.Verify` or `Wallet.Sign`.

Attestations are validator nonces already bound to the block's parent
(`freshNonceAccountOf`); they get the nonce kind and need no rule of their
own. The P2P handshake signs its own domain-tagged transcript and the website
voucher and saleBot's Ethereum transactions are secp256k1 under Ethereum's
chain id: none is a QWID chain signature and none changes.

### Genesis exemption

Only the genesis TRANSACTIONS are exempt: their signatures are inside the
digest, so they cannot sign over it. They are verified by `VerifyGenesis`
(it exists) against the legacy bytes, and genesis preparation, which prints
the signature an operator must put in the file, signs them with a legacy
signer. Both functions are exported for package `genesis`, so visibility
cannot fence them; a test fails when anything outside the genesis-block path
calls either.

The genesis HEADER is not exempt. The digest blanks the top-level signature,
which is the header's, so the header signs the tagged message like every
other header and `BaseHeader.Verify` needs no legacy branch.

### Derived secrets (GENESIS-02, GENESIS-07)

- `wallet.RecoverySecret`: `H(LB(domain) ‖ ChainTag ‖ LB(seed) ‖ main ‖ n)`.
- `wallet.RandaoSeed`: `H(LB(domain) ‖ ChainTag ‖ LB(secret) ‖ height)`.

Both refuse to derive while the tag is unset. The same phrase therefore
commits to different recovery commitments on each network; a secret revealed
on one is useless on the other.

`Wallet.OpeningCommitments` ignores every error of the commitment derivation
today and opens the account without a recovery commitment. That must hold
only for "this wallet has no phrase": any other error, the unset tag
included, aborts the opening. Otherwise a phrase wallet whose process has not
fetched the tag yet would open its account without recovery, silently and
for good.

### Embedded nonces (GENESIS-03, consensus)

Every embedded proof must name, as its parent (`OptData[8:40]`), the hash of
the containing block's ancestor at `proof.Height - 1`.

- The binding check runs where every ancestor is stored: in
  `VerifyStakeDependent` (live path, sync apply pass, kept-suffix
  re-application) and in the fork gate, whose ancestors are our own blocks.
- The `CheckBaseBlock` precheck of a sync batch may meet a proof whose
  ancestor is a block of the same batch, not stored yet. It refuses a hash
  that is found and differs and skips one it cannot find; the apply pass
  decides. Nobody is charged for a skipped proof.
- `proof.Height < 1` is refused: the ancestor of height 0 does not exist.
- `oracles_height_distance` gets an upper bound in the genesis validation, so
  "a few parents back" is a fact and not a habit of the configs.
- A node that cannot read its tip's hash sends no nonce. Today it sends one
  with an empty parent hash, which the rule would refuse.
- Producers apply the same filter before embedding
  (`AuthorizedOracleProofs`), so an honest producer never builds a block the
  rule refuses.

### Nonce shape (GENESIS-04, consensus part)

- `nonceShapeError` refuses a nonce with non-empty `OutputLogs` or a non-zero
  `ContractAddress` (both sit outside the signature).
- `FitOracleProofs` and `oracleProofBudgetError` apply the per-proof
  `MaxOracleProofSize`, which only the decoder enforces today.

The node-local half (clearing those fields on every wire decode) landed in
stage 1 for both the transaction and the nonce topic. What it cannot reach is
a proof inside a received block, which is covered by the block's body hash:
that is what the consensus rule is for. No node-local work remains here.

### saleBot

The bot records the ChainTag of the node it first ran against in its store and
refuses to start against a node with another tag: a store from the testnet
must never drive deliveries on mainnet. A store without a tag is adopted only
while it holds no purchase records; one with records is refused (it belongs
to the chain before the new genesis).

### Test vectors

`docs/chain-tag-vectors.md`: for a fixed small genesis config, the digest, the
ChainTag, and the signed message of one transaction, one nonce and one header.
An independent wallet implementation can check itself against them.

## Constraints

- Ships only with a new genesis: every existing signature, recovery
  commitment and RANDAO commitment changes. Rules apply from height 0, no
  activation height.
- Check/apply/producer parity: whatever the block check refuses (proof
  ancestry, nonce shape, proof size), the producer filter leaves out first.
- `tx.Hash` and every stored key stay byte-identical for the same transaction.
- Phrase-less wallets are unaffected (they have no recovery secret); their
  RANDAO seed comes from the primary secret key and gains the tag too.

## Decided by the owner

- Full ChainTag (approach 1), not a per-network `chain_id`.

## My calls (correct me)

1. ChainTag is derived from `GenesisConfigDigest`, not from the genesis block
   hash: a tool can compute it from the file alone.
2. `ChainID` is left exactly as it is (23, literals included). The
   verification suggested also reading it from the node; with ChainTag binding
   every signature that adds work and no security.
3. A new RPC command `CHTG` rather than a new field in `ENCR` or `STAT`: no
   existing client's parsing changes.
4. The signed-RPC-request guard gets the tag too (GENESIS-06, Low): a few
   lines in the same helper.
5. saleBot pins the tag in its store.
6. recoverKey may take the tag from genesis.json when no node answers; every
   other signing tool requires its node. The CLI generator needs no tag.
7. The tag covers the canonical re-marshal of the genesis struct, as the `GB`
   handshake hash already does, not the file's raw bytes.
8. A node whose genesis.json disagrees with its stored block 0 refuses to
   start.
9. saleBot refuses a store that has records and no pinned tag.

## Left to the builder

- Where exactly the tag is cached in each wallet process and how a reconnect
  refreshes it.
- The batch-aware ancestor lookup for the proof rule.
- Names of unexported helpers and the layout of the vectors file.

## What the owner must do at release

- New genesis for every network; the testnet restarts once for all of stage 2.
- Rebuild every binary; older wallets produce signatures the new chain
  refuses.
- Website: users' wallets keep their keys; accounts must be opened again on
  the new chain (as after any restart).
