# RAND oracle: from subset-grinding to RANDAO

**Status:** Fixed (S4-06, 2026-10-02) by a producer commit-reveal accumulator
(RANDAO). Changed again from block 100,000
(report of 31 December 2026, below). Residual bias: one bit per block (a producer may decline to produce).
**Source:** whitepaper-vs-implementation review (`review_2.txt`, finding #6) and
audit S4-06 / S3-08 (`audit/AUDIT_S4_tx_state_2026-10-02.md`).

## The problem that was

RAND used to be `Blake2b(concat(rand proposals))[24:]` over the validator
proposals (signed nonce transactions) the producer chose to embed. Any subset
carrying more than 2/3 of the stake verified, so a producer could grind subsets
for the value it liked, or embed too little and publish 0. No verification rule
could force completeness: nodes receive different gossip, so a validator cannot
prove the producer omitted a proposal it never saw.

## Why not commit-reveal among the validators

The original remediation sketch had every validator commit in one nonce and
reveal in a later one. That moves the grinding, it does not remove it: the
producer would still choose which REVEALS to embed, for exactly the reason
above. Commit-reveal only helps when the party that publishes a value is the
party that committed to it.

## RANDAO (implemented, `blocks/randao.go`)

Every block mixes exactly one contribution, its producer's own:

| Field (block body, under `BodyHash`) | Rule |
|---|---|
| `RandReveal` | The seed behind the commitment recorded by the last block of the producer's delegated account. Required (and must open that commitment) while the commitment is at most `RandaoCommitExpiry` (8640) blocks old; empty when the account has none or it lapsed. |
| `RandCommit` | Commitment `H("QWID-RANDAO-commit-v1", seed)` to the seed of the delegated account's next block. Non-zero. |
| `RandMix` | `H("QWID-RANDAO-mix-v1", parentMix, height, RandReveal)`; block 1 mixes onto the genesis block hash. |
| `RandOracle` | 63 bits of `H("QWID-RAND-v1", RandMix)`, non-negative. |
| `RandOracleData` | Must be empty. |

The live commitment is consensus state of the delegated account (`RandCommit`,
`RandCommitHeight`), covered by the state root and rewound with the rest of the
staking state. When the account gets a new operator, the commitment is cleared:
the new operator cannot open it, so its first block reveals nothing and commits
afresh. Checks: field shapes, mix and RAND
in `CheckBaseBlock` (stateless, works ahead of application during batched
sync); the reveal against the parent state's commitment in
`VerifyStakeDependent`; the new commitment recorded in `ProcessBlockTransfers`.

Seeds are derived, never stored: `wallet.RandaoSeed(h)` hashes the wallet's
BIP39 seed (or, without a recovery phrase, its primary secret key) with the
commitment height, so a restart or rewind never loses them.

### From block 100,000: seeds fixed in advance (`blocks/randao_chain.go`)

The rules above leave one free choice. The producer of block H picks the seed of
its next block when it already knows the mix of H. If it also wins H+1, that seed
decides the lottery of H+2, so it can try seeds until it wins again, and keep
every block from then on. One eligible account is enough.

From block 100,000 on an account chooses a whole chain of seeds at once, each the
commitment to the one below it:

| Block of the account | `RandReveal` | `RandCommit` |
|---|---|---|
| The first one of a period | empty | the top of a new chain |
| In the next 60 blocks of the network | empty | unchanged |
| After that | the next seed down the chain | that same seed |
| The first one above 99,999, with a commitment from below | opens that commitment | the top of a new chain |

While a chain waits, other accounts reveal seeds its owner cannot know, so it
cannot be chosen for an effect. A period lasts 8,640 blocks and begins at a
different height for every account. The record in the state keeps its format: the
stored height is the one the chain was chosen at.

### What a producer can still do

- **Decline to produce** (last-revealer bias): it sees `RandOracle` before
  publishing and can withhold the block. One bit per block, paid for with the
  block reward. Removing it needs a VDF over the mix.
- **Know its own next seeds**: it can compute the mix ahead for as long as only
  its own blocks follow. It cannot change it.
- **Choose a chain that meets no other seed**: only if no other account reveals
  one in the 60 blocks a chain waits, so with accounts of one owner only.

A block that reveals nothing has a `RandOracle` that anyone can compute from its
parent: about 60 blocks a day for each account, and for the first minutes after
block 100,000 many blocks in a row. A contract should use the value of a block
several blocks after the bet.

### Operational notes

- A node whose wallet secret changes (a phrase-less wallet meeting a key
  change) cannot open its commitment and cannot produce until it lapses
  (8640 blocks, ~1 day); `randaoForBlock` says so in the log.
- A candidate block that loses a fork race publishes the producer's reveal
  early; the next block it produces must reveal the same seed, so that block's
  RAND is computable by anyone once its parent exists. It cannot be biased
  further, only predicted slightly earlier.
- Contracts must still consume RAND from a block AFTER the one that fixed the
  bet (see `core/evm/contracts_qwid.go`).

## The price oracle

The price is set by stake. T is the stake of all delegated accounts that can
vote. A block sets a price only when the validator submissions it embeds carry
more than 2/3 of T, and only to a price with more than half of T at or below it
and more than half of T at or above it. Otherwise the parent's price is carried
forward, never 0. The data must be exactly the embedded submissions.

The halves are measured against T, not against the stake a producer chose to
embed, so choosing a subset cannot move the price: a price outside every honest
report takes more than half of T. Freezing it takes less: a third of T that does
not report keeps the parent's price in force.

QWD is not traded yet. From block 100,000 on blocks carry no price: the value is 0,
whatever is submitted, and nodes submit none. A contract reads the price of the block
before its own, so it reads 0 from block 100,001 on. Blocks below it carry a fixed 0.1 USD
per QWD. The rules above apply again once a later release sets the block a price
starts at.
