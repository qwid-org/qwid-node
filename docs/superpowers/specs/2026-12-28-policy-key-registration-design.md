# New keys of multi-signature and escrow accounts

Status: approved by the owner on 28 December 2026. Answers GHSA-cx8j-22c5-582f (High).
Planned: a node-local rule at once, the consensus rule in `mainnet-v1.1.0` from block
100,000 (`policyFeeActivation`). Confidential until released.

## 1. The defect

A registered key can vouch for another key of its account. That registration is never
held: an escrow account's does not wait out the delay, a multi-signature account's needs
no approval. A transaction is verified under the NEWEST key of its scheme, and an
identity holds at most 32 keys.

So whoever holds ONE key of such an account can, in one block and for about 0.06 QWD:

1. register a newer key of their own, after which the owner's key verifies nothing;
2. fill all 32 places, after which neither the committed spare nor the recovery phrase
   can register a key.

**Escrow:** the thief sends everything out and the owner can no longer cancel.
**Multi-signature:** the thief still needs the approvals to move coins, but the owner is
locked out for good.

On mainnet this concerns 10 genesis accounts with 175.99M QWD (76.5% of the initial
supply). Checked on 28 December through the public API: each still holds exactly its two
genesis keys, so nobody has used the defect against them.

## 2. The rule

For a sender whose policy is in force as of the parent block:

1. **A vouched registration is refused while the account holds a key in force of the new
   key's scheme** (as of the parent; a key voided by a scheme break does not count).
2. **A block registers at most one new key of the account**, whatever the shape.

Ordinary accounts and accounts whose policy is still pending are not affected.

Rule 1 stops the replacement, and with it the filling of the 32 places. Rule 2 is needed
because rule 1 reads the parent: without it one block could carry 30 such registrations.
It counts all shapes, not only vouched ones as the report proposes. Otherwise a thief's
key placed after the owner's committed spare in one block would be the newer of the two,
and rule 1 would then keep it there.

**What still works**

| Action | Why |
|---|---|
| First key of the second scheme | no key of that scheme yet |
| New key after the network replaces a scheme | the same |
| Committed spare registering itself | not vouched; it becomes the newest key |
| Recovery with the phrase | not vouched, and there is always a free place |
| Opening, commitment change | unchanged; a commitment change is held as today |

**What no longer works:** replacing a key by another of the same scheme with only the old
key's signature. The owner uses the recovery phrase, or moves the coins to a new account.

## 3. Where it is judged

- **Block check** (`judgeBlockTransfers`), beside `checkPolicyFees`: the parent's account
  and `pubkeys.LoadPubKeyOfSchemeAsOf(sender, scheme, parent)`. NOT in
  `Transaction.Verify`, where the report puts it: a sync batch verifies signatures ahead,
  when the parent's account state is not there yet.
- **Pool and producer:** the same function at every height, before 100,000 too. A vouched
  registration that breaks rule 1 is refused and leaves the pool; one that only breaks
  rule 2 waits for the next block. Reveals are chosen first, as today.
- **After each block:** the pool cleanup drops what rule 1 now refuses.
- A failed registry read is a local fault: no verdict, nobody charged.
- **Wallets:** `keyactions.RegisterKey` refuses with a reason that names the recovery
  phrase.

No record, state root, chain tag or protocol digest changes. The activation height is the
one already approved, so there is one flag day, not two.

## 4. Two steps

1. **Now, node-local.** All producers are ours. Once they refuse such registrations, none
   enters a block. Same protection as 1.0.1 gave against the fee attack.
2. **From block 100,000, consensus.** Needed before the first outside producer, who could
   otherwise include one.

## 5. Alternatives rejected

| Alternative | Why not |
|---|---|
| Hold the registration like a transfer (delay or approvals) | the key would register at settlement, days later: new paths in the pools, the registry journal, scheme breaks and rewinds. The thief could also cancel the owner's. Can be added later if co-signers should be able to replace a key |
| Accept any key in force, not only the newest | the old key of an ordinary account would stay valid after a rotation; changes every account |
| Keep some of the 32 places for recovery | the replacement itself stays possible |
| Refuse every vouched registration | after a scheme replacement these accounts could not get a key of the new scheme |

## 6. What remains

1. **Someone holding a key can still sign.** On an escrow account thief and owner can
   cancel each other's transfers until the owner recovers with the phrase.
2. **None of the 10 accounts has a recovery commitment today.** Without one the phrase
   cannot replace a stolen key. Their owners should set it: it is held by the policy and
   then matures in about a week. This is worth doing whatever happens to this design.
3. **Race after a scheme replacement.** A thief may register the first key of the new
   scheme before the owner. The owner then needs the phrase or the committed spare.
4. **Before the policy is in force** (its first week) the account is an ordinary one, and
   keys added then stay. Look at the account's keys before funding it.

## 7. Tests

- The report's attack on both account kinds: refused by the pool, the producer and, from
  A, the block check. The owner can still cancel, propose and recover.
- A - 1, A and A + 1: below A a block with the attack stays valid.
- Every row of "what still works" from such an account, each in a block of its own.
- Committed spare and vouched key in one block, both orders: refused from A; the producer
  sends them in two blocks and the spare ends up current.
- Reveal and vouched key pooled together: the reveal goes first.
- A key voided by a break does not block a new one. A pending policy does not bind.
- Rewind across A and a sync batch crossing A: same roots, same verdicts.
- A registry fault gives no verdict.
- Replay of the mainnet: same state as 1.0.1.
