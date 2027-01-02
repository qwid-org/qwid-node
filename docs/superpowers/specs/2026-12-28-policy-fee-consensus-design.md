# Fee limits of multi-signature and escrow accounts as a consensus rule

Status: approved by the owner on 28 December 2026, with A = 100,000. Planned release: `mainnet-v1.1.0`.
Follows GHSA-9mf4-xj55-c58m and the node-local rules of `mainnet-v1.0.1`
(`blocks/policyFees.go`).

## 1. Why

The policy of a multi-signature or escrow account holds back a transaction's amount,
not its fee. Since 1.0.1 a node neither pools nor produces a transaction with an
oversized fee from such an account, but it accepts another producer's block that
carries one. Someone who holds both a policy account's wallet and a producing node
(1,000,000 QWD staked) can still burn that account, up to 150,000 QWD a block.
Today every producer belongs to the project. The rule must be in force before the
first outside producer.

**Goal:** no valid block burns more than a fixed amount a day from a policy account.
**Non-goals:** stopping the slow burn within the limit; refunds of unused gas; any
change for ordinary accounts; a new genesis.

## 2. The rule

From block `policyFeeActivation` (A) on, a block is invalid if it carries a
transaction whose sender has a policy in force as of the parent block, and which

1. is a DEX operation (recipient id 512 or higher), or
2. declares more gas than its cap, or
3. takes the sender's fees of the current window over the limit of its class.

**Gas cap:** 100,000. For a key registration, a recovery bind or reveal and an escrow
cancellation: what wallets declare for it today, if that is more. Always enough to pay
the hold fee at the highest gas price.

**Classes and limits** (each 500 QWD a window, as in 1.0.1):

| Class | Transactions |
|---|---|
| ordinary | transfers, approvals, stakes, unstakes, reward withdrawals, everything else |
| rescue | key registrations, commitment changes, recovery binds, cancellations with a fee over 0.1 QWD |
| not counted | recovery reveals; cancellations with a fee of at most 0.1 QWD |

A transfer held in escrow counts as its fee plus 0.1 QWD: its one possible cheap
cancellation, paid for in advance. Without that, sending and cancelling in turn would
burn coins nobody counts (found in the review; the 1.0.1 limit of 2,000 transactions a
day had covered it).

**Window:** 8,640 blocks, starting at the first counted fee. A fee in a block at
`start + 8640` or later starts a new one with both sums at zero.

The gas price stays free, so these accounts compete for a full pool on equal terms.

## 3. The counter

All nodes must reach the same sum, also after a rewind, so it lives in the account
record and thus in the state root. New optional group of record 0x01, mask bit 6:

    window start i64 | ordinary fees i64 | rescue fees i64      (24 bytes)

Absent while all three are zero. No other record changes, so every state root below A
stays what it is, and no database is converted. The undo journal and `RewindState`
cover it, as they cover the rest of the record.

`processTransactionAfter` adds the fee before anything else, for a policy account from
A on. The block check judges the same sum on a copy within the block (parent state plus
the block's earlier transactions). A policy takes force only at the end of a block, so
"as of the parent" is the same for the check and for application. Application never
refuses for this rule: what the check passed must apply.

The pool and the producer use the same function from A - 1 on. The history sum of
1.0.1 serves below A and is removed in a later release. Its limit of 2,000
transactions a day goes with it: it only bounded the reading.

The gas a wallet declares (`GasUsageEstimate`) becomes part of the rule for the rescue
class. The rule gets its own frozen copy, so a later change in the wallets cannot
change consensus.

## 4. Activation without a new genesis

- A is a compiled constant: **100,000**, about 8 days from now (height 26,700 on 28
  December, about 8,600 blocks a day), so around 5 January 2027. It is set for good
  at release.
- `ProtocolVersion` is **not** raised, and A goes into the exclusion list of the
  protocol constants with this reason: either would change the ChainTag, and every
  node would stop on its database. Chain tag and protocol digest stay the same.
- The price: an old node is not recognised at the handshake. It stays connected and
  falls off later.

**What an old node does after A.** It does not write the counter. So the first block
after A with ANY fee-paying transaction of a policy account, a normal one included,
gives it another state root, and it refuses the next block. It must be upgraded before
A, or resynced after. An upgraded database that has passed A cannot be opened by an
older version (unknown record bit).

**Programs that read accounts** decode the same record and refuse an unknown bit:
website, API, explorer, web wallet, Qt wallet, `cmd/qwid`, `recoverKey`, `saleBot`,
`checkState`. They must be
upgraded before A as well. The phone and desktop apps read the public API and need no
update.

New log line on every start and once an hour below A: the height at which the rule
begins. An operator can see from it that the node knows the rule.

## 5. Alternatives rejected

| Alternative | Why not |
|---|---|
| Gas cap alone | many transactions at the highest price burn the same amount |
| Limit per block, no counter | a producer with a quarter of the blocks repeats it 2,000 times a day |
| Sum from the chain's history | every check would read a day of blocks; the history index is outside the state root |
| Refund unused gas | declared gas reserves block space, so filling blocks would be nearly free |
| Hold the fee until approval | the producer's work and the block space would be unpaid if nobody approves |
| New genesis | discards the running mainnet |

## 6. What remains

0. Recovery reveals are not counted. Whoever holds the recovery secret, and so the
   account, can pay up to about 530 QWD with each, at most 32 keys per identity.
1. The holder of the wallet can still burn about 1,000 QWD a day. Around the edge of a
   window it can be twice that within a short time.
2. The same person can use up the ordinary limit and so block payments until the
   window ends. Today they can simply refuse to propose any.
3. More than about 100 payments a day at three signers (4 QWD waiting fee each) do not
   fit. The unused part that comes back is not credited to the sum.

## 7. Tests

- Vectors for the record with and without the group; every existing vector unchanged.
- Below A: a block with the reported attack stays valid, and the roots of a replayed
  chain equal those of 1.0.1.
- At A - 1, A and A + 1: each of the three rules, both account kinds, edge values.
- The check and application agree on random blocks of policy accounts, with settling
  approvals and cancellations in the same block.
- Rewind and fork across A and across a window's edge give the same root as a direct
  sync. The kept suffix is applied again.
- A sync batch that crosses A.
- An ordinary account is never touched: no group in its record, ever.
- Known answer of the frozen gas function against today's wallets.
- **Isolated network, low A:** one modified producer that ignores the rule. Honest
  nodes refuse its block and go on. One 1.0.1 node: record when it falls off and what
  its log says. A fresh node syncs from genesis across A.
- Before the release: a copy of the real mainnet database up to the present height,
  replayed with the new build, ends at the same state root.

## 8. Rollout

1. Approve this design. Write the code and tests, then an independent review of the
   change.
2. Isolated network, then the replay of the mainnet copy.
3. Release `mainnet-v1.1.0`, with a notice on Telegram, in the release notes and to
   every operator directly.
4. Upgrade the three producers one at a time, then the attester, website, API,
   explorer and wallets. All before A.
5. Two days before A: check the version of every known node. If a producer is missing,
   release a later A while the chain is still below the old one.
6. Watch the chain at A. Afterwards update CLAUDE.md, the two guides and the advisory.
