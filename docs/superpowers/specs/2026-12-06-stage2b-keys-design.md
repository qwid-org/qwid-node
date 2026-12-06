# Stage 2B: keys and account opening - design

Audit 2026-12-05, findings KEYS-01, KEYS-02, KEYS-03, KEYS-09, KEYS-13 (consensus)
and KEYS-04 (node-local). Part of stage 2: ships with the one new genesis, on
branch `feature/audit-1205-stage2`, after 2A (ChainTag).

Sources: `docs/superpowers/specs/2026-12-05-audit-1205-verification.md` (rows
KEYS-*), the code reconnaissance of 2026-12-06 (facts with file:line; summarised
in "Today" below), CLAUDE.md (spare rule, voidable keys, recovery).

## Intent

A forger of one signature scheme, acting before the chain pauses that scheme,
must leave nothing behind in a victim's identity, and must not be able to stop
the chain. Today five paths break that:

- **KEYS-03** an opening registration is authorised by the signature of the key
  the address is the hash of, and its commitments apply at once. A forger who
  sees an owner's opening in the mempool sends its own with its own spare and
  recovery commitment at a higher gas price; one block later it registers "its"
  committed spare, which no pause voids. The owner's opening is not lost: it
  becomes a pending change and replaces the forger's a week later - too late.
- **KEYS-01** a takeover moves a key record to a new identity and leaves the key
  in the previous identity's list. The registration record is per key, so the
  stale entry becomes non-voidable: a forger vouches its key X into a victim's
  list, then opens the identity X derives; X stays the victim's key for good and
  counts at once as the victim's second factor.
- **KEYS-02** an unpublished key may register itself while its scheme is paused.
  The exemption also fires for an identity that already holds a key of the
  paused scheme, where the signature is checked against that key with the pause
  cleared.
- **KEYS-09** any key can be vouched into any identity by that identity's key:
  whoever binds a key first owns it, and the loser's registration is included
  and silently dropped.
- **KEYS-13** a block that marks a scheme broken voids every voidable key of the
  last week in both slots, whichever scheme broke; a spare replacement checks
  nobody's keys. If every eligible producer's primary key was vouched by the
  spare within the week (how a new primary key arrives after a primary
  replacement), the chain halts and no transaction can repair it.

## Goals

1. An opening cannot be redirected: the address itself fixes the two keys.
2. A key id belongs to at most one identity, and only a signature by the key
   itself binds it.
3. A paused scheme authorises nothing, without exception.
4. A scheme break voids only what the broken scheme vouched for, and a planned
   replacement that would leave the chain without producers is a refused vote.
5. Honest nodes count a validator's two-signature nonce even when a
   one-signature copy arrived first (KEYS-04).

## Non-goals

- Recovery phrases for web wallets (KEYS-10), reveal priority (KEYS-12, done).
- Changing the signed bytes of ordinary transactions, the ChainTag, or any 2A
  rule.
- Protecting an identity while a forger of a LIVE scheme is active: until the
  pause it can sign as the victim. The goal is what survives the pause.

## Anti-goals

- No rule that makes an emergency pause of a broken primary harder to pass.
- No state that a wallet must fetch from a node to know its own address.
- No silent change of a wallet's address without telling its owner.

## Approaches (KEYS-03)

- **A. Two-step opening through bind + reveal.** Reuses the address-opening
  path. Every new account needs a sponsor's bind and waits 360 blocks (~1 h).
  Rejected by the owner.
- **B. The address commits to the keys.** A forged opening with other
  commitments opens another address. One transaction, no wait. **Chosen by the
  owner (2026-12-06).**

Within B, two calls of mine (to confirm at approval):

- **The recovery commitment C is NOT in the address.** C = H160(S_0) and since
  2A the secret S depends on the ChainTag, which is a hash of genesis.json,
  which lists addresses: an address containing C cannot appear in genesis, and
  every phrase wallet's address would change with every network and every
  testnet restart. Instead the address commits to the two KEYS, and a recovery
  commitment given in the opening matures like any commitment change (a week,
  voided by a break). Cost: an honest owner's recovery commitment is not in
  force for the first week; the address-committed spare is, at once. A forger's
  C in a forged opening is voided by the pause, as any forged change is today.
- **The address is symmetric in use:** `IdentityAddress(first, second)` with
  the wallet's two key ids in fixed order, and an opening may be signed by
  either key. The address no longer depends on which scheme was paused when the
  wallet was created (`SetMainAddressFromLiveScheme` goes away), and an
  unopened account whose first key's scheme is paused opens with the other key
  - no pause exemption and no bind needed.

## Today (reconnaissance, for the planner)

- Address = `common.PubKeyToAddress(key)`; `bootstrapBindsKey` in
  `Transaction.verify` checks H160(key) == sender (transaction.go ~:917).
- Opening: tx to `RecoveryCommitAddress`, OptData spare(20) [‖ C(20)];
  `blocks.opensAccount` + `account.SetCommitments` apply at once when the
  identity has no in-force key as of the parent and no commitments.
- Key record `PM`+key id (JSON with MainAddress), per-identity list `BK`,
  registration record `PR`+key id = height [+1 voidable], journal `PJ`,
  breaks `PB`. Takeover: `registerPubKey` / `takeoverMark` /
  `undoPubKeyTakeover` (blocks/processPubKey.go ~:334-436).
- Vouched path: any transaction of a covered sender may carry a key
  (`ProcessBlockPubKey` registers every enclosed key); "foreign" vouched keys
  are refused in `verify` (~:873) and dropped in `registerPubKey` (~:354).
- Pause exemptions: committed spare (~:832-845), self-registration (~:965-972),
  reveals.
- Breaks: `blocks.schemeBroken`, `pubkeys.voidedBy`,
  `checkPauseLeavesRegisteredKey` (processBlock.go ~:295-341; returns nil for a
  replacement), `checkUnpauseKeyQuorum`, `pubkeys.HasKeySurvivingBreakAt`.

Line numbers are approximate; locate by name.

## Design

### 1. Identity address

```
key id            = common.PubKeyToAddress(pubkey)          (unchanged; names a key)
IdentityAddress   = H160( LB("QWID-identity-v1") ‖ first(20) ‖ second(20) )
```

`H160` is the hash construction `PubKeyToAddress` applies to key bytes; `LB` is
`common.BytesToLenAndBytes`. `first`/`second` are the key ids of the wallet's
slot-1 and slot-2 keys at creation. A key K with a partner id P **proves** an
identity I when `I == IdentityAddress(kid(K), P)` or
`I == IdentityAddress(P, kid(K))`; P must be non-zero and differ from kid(K).

Key ids keep every use they have today (records, lists, `SpareCommit`).
Nothing but the opening, the address reveal and genesis derives an identity
from a key.

### 2. Opening registration

Shape as today: `Recipient = RecoveryCommitAddress`, a key K, signed by K,
`OptData = P(20) [‖ C(20)]`, built by
`transactionsDefinition.CommitmentRegistration`.

It is an **opening** when, as of the parent block, the sender has no in-force
key and no commitments. Then `verify` requires:

- K proves the sender with P (section 1);
- K is bound to no identity (section 4).

The signature is checked with the pause flags off, as for the committed spare:
the authority is the address, which names K, and a forged opening can only open
the owner's address with the owner's keys. So either key opens the account at
any time, and an owner whose first key was squatted (see residuals) opens with
the second at once. An opening signed by a key whose scheme is paused as of the
parent carries exactly P (20 bytes): a paused scheme sets no recovery
commitment, or a forger copying a just-published opening would leave its own C
pending with no further break to void it.

An opening is never held in the escrow or multisig pool and pays no hold fee
(genesis can create unopened accounts with a policy). From such an account its
OptData must be exactly P (20 bytes): a recovery commitment is set afterwards by
a commitment change, which is held as today.

Applying it registers K (never voidable), sets `SpareCommit = P` in force at
once, and, when C is present, records C as a PENDING recovery commitment at this
height (with the same spare), maturing and voidable like any change.

For a sender that has an in-force key or commitments the same shape is a
commitment change, exactly as today (OptData = new spare [‖ C], pending); its
enclosed key must already be registered to the sender.

There is no other self-registration of a first key: the pure registration
(`Recipient == Sender`, empty OptData) of a key that "derives" the sender is
gone. `opensAccount`'s "apply at once" disappears: nothing in OptData applies
at once any more.

### 3. A public key travels only in a registration (KEYS-09)

A transaction with a non-empty `Pubkey` is valid only as one of:

| Shape | Key | Authority | Voidable |
|---|---|---|---|
| opening (section 2) | K proving the sender | K's signature + the address | never |
| commitment change | a key already registered to the sender | as today | - |
| committed spare (pure shape, unchanged) | key id == `SpareCommit` in force | the key's own signature, pause-exempt | never |
| recovery reveal / address reveal | the new key | S + bind (section 6) | never |
| **vouched registration (new)** | any unbound key X | a registered live key of the sender **and** X's proof of possession | yes |

Vouched registration: `Recipient = common.KeyRegisterAddress`
(`recoveryAddress('K')`, added to `IsRecoveryAddress` and to every list of
fixed addresses, the saleBot's included), `Amount` 0, no policy fields,
`OptData` = the proof of possession, a signature by X over

```
H( LB("QWID-key-pop-v1") ‖ ChainTag ‖ sender(20) ‖ kid(X)(20) )
```

verified with the pause flags off, under the scheme in force for X's slot (it
proves possession, not authority; the voucher's signature is the authority and
must be of a live scheme). Build with a new
`transactionsDefinition.VouchedRegistration`. The transaction runs no EVM, is
handled in `processRecoveryTransaction` (fee only, never a transfer to the
reserved address), is never held and pays no hold fee, and counts as a key
registration for the spare rule. A missing or invalid proof is an intrinsic
failure of the transaction (charged to the relaying peer like a bad signature).
An address reveal with a zero spare is refused, so no identity is left with a
key and no spare cover.

Any other transaction carrying a key is refused in `verify`. A block may
register a given unregistered key id in at most one transaction: a second one is
a block error (`CheckBlockTransfers`), and `FilterUnbuildableTransactions` holds
it back. `registerPubKey`'s "include and drop" branch becomes unreachable and
turns into an error.

### 4. One key, one identity (KEYS-01)

A key id is **bound** to an identity when a key record for it exists naming
that identity, whether or not a break voided the registration. It is bound to
the first identity that registers it and never moves; `registerPubKey`'s
"already held" test compares the record's identity as well as the list.
Every key-carrying shape refuses, in `verify` as of the parent, a key whose
record names another identity - openings, committed spares and reveals
included. Takeover is removed (`takeoverMark`, `undoPubKeyTakeover`, the
journal's takeover entry). Squatting, which takeover existed to answer
(F-KEY-01), now needs a forged proof of possession.

A key of the sender that a break voided is still registered again by the
sender, as today. Invariant, tested after every scenario: each entry of an
identity's list has a record naming that identity.

### 5. Pauses and breaks (KEYS-02, KEYS-13)

- **KEYS-02.** Delete the self-registration pause exemption. Exemptions left:
  the committed spare, reveals (signed by the new key), the proof of possession.
  `wallet.SendRefusal` and the Qt wallet open with the live slot's key.
- **Scheme-aware voiding.** The registration record's flag becomes a slot
  mask, 0..3: 0 = never voidable (decided by shape: opening, committed spare's
  pure registration, recovery and address reveal); for a vouched registration
  the slot of the vouching signature (1 or 2) OR the mask of the voucher key's
  own registration, if that key is voidable and was itself registered less
  than `RecoveryCommitMaturityBlocks` before this registration's height. The
  voucher key is the registered key of the sender that the transaction's
  signature verifies under (the key `verify` authenticates it with, as of the
  parent; `Transaction.VoucherKeyAsOf`). Without the inheritance a forger of
  the spare vouches a primary key Kx in (slot 2), uses Kx once its scheme is
  live to vouch Ky in (slot 1), and a spare replacement voids Kx while Ky keeps
  signing (review of Task 5, Important 1). A break record (`PB`) carries the
  slot(s) it broke: a pause of the live primary breaks slot 1, a spare
  replacement breaks slot 2, an unreadable configuration both. A key is voided
  by a break when its mask meets the broken slots and it was registered less
  than `RecoveryCommitMaturityBlocks` before the break (the window counts from
  the NEW key's registration - slightly longer than the voucher's own window,
  which errs to voiding). Pending commitments stay voided by any break
  (conservative; nobody halts on a voided commitment). Honest cost: a
  validator that rotates through a spare-vouched key younger than a week
  carries slot 2 on the new key too, so that key does not count for the
  spare-replacement guard until a week after its own registration; a key
  vouched for by an old (matured) or non-voidable key carries only the
  signature's slot.
- **Spare replacement guard.** A block that replaces slot 2 is valid only if
  (a) its producer's operator and (b) operators of eligible delegated accounts
  holding at least two thirds of `GetStakedInEligibleDelegatedAccounts` each
  hold a slot-1 key of the current primary that survives a slot-2 break at this
  height (`pubkeys.HasKeySurvivingBreakAt`, extended with the broken slot).
  Enforced where the un-pause quorum is: `VerifyEncryptionVotes`,
  `EncryptionChangeRefusal`, and the producer check, which runs in
  `CheckBaseBlock` as a precheck and again in `VerifyEncryptionVotes` against
  the registry after the parent's registrations and breaks (batched sync), for
  a pause, an un-pause and a spare replacement alike. A halt
  becomes a refused vote: governance waits until re-keyed validators' keys are a
  week old or re-registered through a non-voidable path.
- **One slot per block.** A block changes at most one slot's configuration, and
  a spare replacement is valid only when the primary is live in the parent and
  in the block itself. (Today a block may pause the primary and replace the
  spare together: the new spare is then the only live scheme and nobody holds a
  key of it.)
- **Record formats.** Every reader of the registration record treats any
  non-zero mask (1, 2 or 3) as voidable (`registration()` tested `== 1`), and
  the break list moves from 8-byte to 9-byte entries. Both live only in
  `pubkeys`.
- **Pause of the live primary: unchanged** apart from the slot-aware survival
  test - only the producer must hold a surviving spare. My call: an emergency
  pause must stay possible with one third of the stake; the cost is that
  production may rest on few validators until the others register committed
  spares.

### 6. Address reveal

`OptData = next(20) ‖ spare(20) ‖ partner(20) ‖ LB(oldScheme) ‖ LB(oldPub) ‖
LB(oldSig)`. `verifyAddressOpening` requires oldPub to prove the sender with
`partner`. Preconditions, bind, delay, message and effects are unchanged; the
new key must be unbound (section 4). It remains the way to open an account
whose two original schemes are both unusable.

Amended after the final review (C1). The old scheme must be one the chain
RETIRED and not one in force as of the parent (live or paused, either slot;
the rule is about the key that SIGNS the reveal - an address with one retired
and one in-force key opens by a reveal signed with the retired one, stage 2C
task 1, I-2):
an address with a key of a scheme in force opens with an opening registration
(section 2), which is pause-exempt and fixed by the address. And the old key
id must not be bound to another identity as of the parent
(`BoundElsewhereAsOf`). Without these, a forger of an in-force scheme who saw
a victim's opening key in the mempool squatted it (a vouched registration
with a forged proof of possession), waited out the bind delay and opened the
victim's address by an address reveal with its own key - never voidable - and
its own commitments in force at once, also after the pause. Both rules hold in
`Verify`, the block check, pool admission (state, not charged) and
`RevealBindHeight` (reveal lane, pool protection, pruning). Wallets
(`recoveryplan`) choose the address reveal only when both address keys are of
retired schemes, and otherwise tell the user to open with an opening (with the
other key if one is bound elsewhere).

### 7. Genesis

Every identity genesis registers a key for is derived by section 1 from its two
public keys: `operator_pub_key` + `operator_pub_key_2`, and per staking entry
`pub_key` + `pub_key_2`; the second key becomes required. Where the config also
states the address, the loader refuses a mismatch. Genesis keys stay
non-voidable. Bare-address allocations are unchanged; their owners open them
with an opening registration. `GenesisTransaction` no longer writes a key
record for the `pub_key` of a genesis transaction (today it names the
recipient, with no list entry, and in the shipped configs the key is often
someone else's); no genesis field is added.

All shipped genesis configs become invalid (addresses, genesis transaction
signatures, header signature) and are regenerated by the owner with the
operator wallets. This design adds a documented, tested procedure for that;
nothing in the repository signs with the owner's keys, and tests build their
own genesis fixtures.

### 8. Wallets and front ends

- `wallet.Wallet` persists `IdentityKeys` (the two key ids at creation);
  `MainAddress = IdentityAddress(IdentityKeys)`, set at creation and restore and
  never recomputed after a scheme change. A wallet file without `IdentityKeys`
  takes them from its current keys on first load and tells the operator once
  that the address changed (old → new). Amended after the final review
  (client I1): "current" is the keys the load ENDS with, after it followed the
  chain's schemes (phrase or archive); a legacy file that cannot get both keys
  of the chain's schemes is neither migrated nor rewritten. Every creation path generates both
  keys, whatever is paused (website and web UI creation can leave the first
  empty today). Restoring a phrase after a scheme replacement derives the keys
  of the schemes now in force, as today, and so another address: unchanged
  limitation, the wallet file is the backup of `IdentityKeys`.
- `SetMainAddressFromLiveScheme` and its callers go. `OpeningCommitments`
  returns the key of the live slot, the partner id and C. `RecoverySecret` is
  unchanged (it takes the identity, which no longer depends on C).
- Opening, "Include public key", adding a key (vouched + proof of possession)
  and address reveal are rebuilt on the new shapes in the website, web UI, Qt,
  `sendingTransaction`, `recoverKey`/`recoveryplan`; `generateNewWallet` prints
  the address without a node. The Qt staking and escrow forms stop attaching a
  key; `cmd/resetWallet` derives the address by section 1. The website
  recomputes every stored address at start-up from the public keys in the
  wallet files (the welcome payment goes to the stored address before any
  login).
- `docs/chain-tag-vectors.md` gains identity-address, opening and
  proof-of-possession vectors.

### 9. KEYS-04 (node-local)

`nonceService` judges a received nonce with `blocks.proofCounts` against the
tip before it claims the sender's slot for the height: a nonce that counts
replaces a stored one that does not (replay slot, saved oracle proof,
attestation store: `seenSenders`, `SaveOracleProof`, `SaveAttestation`); a
second counting nonce stays a replay. `proofCounts` is exported for this. No
consensus change.

## What a forger of a live scheme can still do

- Sign as any identity until the pause. Its registrations into victims are
  voidable and voided by the pause; its forged openings can only open the
  owner's own address with the owner's own keys.
- Bind a published but unregistered key of the broken scheme to its own
  identity with a forged proof of possession. If that binding is older than a
  week at the pause it stays, and the key's holder must generate another key of
  that scheme. No identity is lost: the committed spare is of the other scheme
  and unpublished.

- Squat a key in the blocks between its publication and its registration:
  open its own address with a victim's just-published opening key, or bind a
  validator's just-published committed spare. The victim opens with its other
  key, or commits to a new spare (a week); nobody is locked. The squat no
  longer lets the forger open the victim's address by an address reveal
  (section 6, amended after C1). Residual: if BOTH of an address's keys are
  squatted (two forged proofs of possession, one per scheme) the account can
  be opened neither by an opening nor by a reveal and stays unopened; before
  the amendment the forger could take it instead.
- **Not solved here:** while the primary is paused the spare is the only live
  scheme and cannot itself be paused. Keys a forger of the spare vouches into
  victims in that era are indistinguishable from the validators' own new
  primary keys, and the replacement guard makes both older than a week before
  the spare can be replaced. Voiding cannot undo that era.
- **Outside the key rules (new, for 2C):** before the pause a forger can turn a
  victim's account into a multisig of its own addresses or lock its coins into
  slowly released stake; no break voids a policy.

## Rollout

With the stage 2 genesis; every node, wallet and tool from this version. Every
address changes. Owner: regenerate each genesis config (this replaces 2A's
"re-sign six header signatures"); website accounts keep their wallets and get
new addresses. The website's paying wallet moves too: fund and open it at its
new address (the site defers welcome payments and logs a WARNING naming what it
lacks until then). Every node starts from a fresh chain database: `PB` (9-byte
entries) and `PR` (slot mask) changed format without a version guard, and a
database written before 2B is read as garbage (final review M2).

Known limit (final review M1): the spare-replacement guard and the un-pause key
quorum recognise a key of the live scheme by slot and key length, not by scheme
name. After a replacement by a scheme of the same key length (Falcon-512 /
Falcon-padded-512, Dilithium2 / ML-DSA-44) an operator's old key of the replaced
scheme satisfies them while its new spare-vouched key may be voided. Operating
rule: no replacement by a scheme of the same key length.

## Testing

Per rule, a test that fails without it. In particular: a forged opening with
other commitments does not verify for the victim's address; two openings of one
identity leave the address-committed spare in force; a vouched registration
without / with a wrong proof of possession is refused; no sequence of
registrations leaves a list entry whose record names another identity; the
identity-with-registered-key case of the old pause exemption is refused; a
spare replacement that would void two thirds of the producers' primary keys is
refused, and one a week later passes; a primary-vouched key survives a spare
replacement; an account opens with its second key while the first key's scheme
is paused; a legacy wallet file loads with its new address and says so.

## Left to the builder

File layout of the new helpers; exact error texts; how the pending pair in
`account` records "spare in force, recovery pending"; migration of test
helpers that derive identities as H160(key).
