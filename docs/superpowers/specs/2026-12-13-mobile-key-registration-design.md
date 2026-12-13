# QWIDChain wallet: spare key, scheme replacement, real-phone preparation - design

Status: draft for the owner's approval (2026-12-13).
Scope decided by the owner: stage 1 of "key recovery" - the committed spare
and a replaced scheme - plus what prepares the app for real phones. English
only. Bind and reveal (recovery through the phrase-derived secret) is the
next project, not this one. No push notifications.

## Why

The phone wallet signs with one key per slot, derived from the phrase for the
schemes the network runs NOW (`mobile/core/wallet.go`, `OpenWallet`). Two
votes of the chain leave it unable to act today:

1. **The primary scheme is paused.** The account was opened with the primary
   key; the secondary key was never published. The app can receive, not send.
2. **A scheme is replaced.** At the next send the app derives keys of the
   new scheme, computes another address than the stored one and refuses
   (`wallet_mismatch`). The coins are safe and cannot be sent from the app.

The chain already has the way out of both; the app does not use it.

## Goals

- After a pause of the primary the user sends again after ONE transaction,
  offered by the app, fee shown first.
- After a replacement of either scheme the wallet still opens ITS address,
  shows balance and history, and - when the chain's rules allow - registers
  its key of the new scheme with one transaction.
- When no registration can work now, the app says exactly that and what
  changes it; it never signs something the node will refuse for this reason.
- Real-phone preparation that can be built and verified here (below).

## Non-goals

- Bind and reveal (`recoverKey`'s two phases), the recovery commitment's use,
  a new commitment after a spare replacement. Next project.
- Address opening for an account that never registered a key under a retired
  scheme (needs a bind).
- iOS and an ARM phone run: not possible on this machine; nothing here may
  make them harder.
- No change to the node, the protocol or `cmd/api`.

## Anti-goals

- The address must never change silently, and a wallet must never be shown
  as "empty" because the schemes moved.
- No transaction that publishes a key without the user's confirmation.
- No key registration that the chain could void without the app saying so.

## What the chain offers (verified in the node's code)

- **Committed spare** (`keyactions.RegisterKey`, kind `CommittedSpare`): the
  opening put `SpareCommit` = the partner key's id in force at once. A pure
  registration of exactly that key - recipient the identity itself, amount 0,
  `Pubkey` = the key, signed BY THAT KEY - is valid whatever is paused, never
  voidable, never held, fee only.
- **Vouched registration** (kind `Vouched`): recipient
  `common.KeyRegisterAddress`, amount 0, `Pubkey` = new key X, `OptData` = X's
  signature (slot byte first) over `KeyPossessionMessage(identity, kid(X))` =
  H(LB("QWID-key-pop-v1") ‖ ChainTag ‖ identity ‖ kid(X)); the node verifies
  the transaction under the sender's newest key in force of the signature's
  slot, of a live scheme. The wallets' convention, kept here: the voucher is
  the key of the OTHER slot. The key is voidable: a break of the
  voucher's slot within `RecoveryCommitMaturityBlocks` (60,480, ~1 week) voids it.
- The secondary slot is live exactly while the primary is paused. So a new
  PRIMARY key can be vouched for only while the primary is paused (by the
  registered secondary key); a new SECONDARY key only while the primary is
  live (by the registered primary key).
- A key's length must be the public-key length of its slot's scheme as of the
  parent; a replaced scheme's key is refused from the next block.

## Approaches considered

1. **Stages: committed spare + vouched registration now, bind/reveal next**
   (chosen by the owner). One transaction covers the pause; one covers a
   replacement while a registered key of the other slot is live. Leaves a gap
   (below) that only bind/reveal closes.
2. Everything at once: adds a new API read (`RBND`), an hour-long process
   with fee ladders and the 231-block bind window. Several times the work and
   the hardest part to test on nodes.
3. Bind/reveal only, as `recoverKey`: one path for everything, but an ordinary
   pause would cost every user an hour instead of one transaction.

## Design

Marked **(call)**: decided by the author after the builder check, for the
owner to overrule.

### 1. The identity is stored, not derived

Today the wallet record holds `{address, primaryKeyId, secondaryKeyId}`;
unlock reads no phrase, and balance and history come from the stored address.
The mismatch appears only when a send reads the phrase, derives under the
network's schemes and gets another address (`wallet_mismatch`).

The record gains the scheme names the identity was created under and, per
scheme pair the network has run since, the key ids the phrase gives for them:
`{address, primaryKeyId, secondaryKeyId, primaryScheme, secondaryScheme,
current: {"<primary>/<secondary>": [kid1, kid2]}}`. The identity keys are the
phrase's keys of the recorded schemes; the address is their
`IdentityAddress`, forever.

- **When the phrase is read (call).** Unlock stays as it is. When the
  network's scheme pair is not the recorded one and its key ids are not
  cached, the app shows "The network changed its signature scheme" and asks
  for one authenticated phrase read, derives the pair's key ids and caches
  them. Until then it shows balance and history and signs nothing.
- **Existing records** (no scheme names): completed at the first
  authenticated phrase read (a send, or the prompt above): derive under the
  network's schemes; if the address matches, record those names; otherwise
  search the protocol roster (`oqs.ProtocolSchemes`, 21) per slot for the
  scheme whose key id is the stored one (at most 42 key generations, once).
  Not found: `wallet_mismatch` as today.
- **Restore from a phrase.** Candidates are the identities of {current,
  default} x {current, default} schemes (the CLI generator's candidate set;
  one when the network runs the defaults). **(call)** Unlike the CLI, which
  takes the first candidate with a registered key, the app asks the API for
  each candidate's keys, commitments AND balance (one `/keys` request per
  identity: the node answers at most 4 key ids a request): exactly one with
  anything on chain is restored; none: the identity of the current schemes;
  several: the user chooses, each shown with its address and balance. Limit:
  an identity created under a scheme the chain replaced twice is not among
  the candidates.

### 2. The core holds up to four keys

`OpenWallet(net, phrase, identityPrimaryScheme, identitySecondaryScheme)`
derives, per slot, the identity key and, when the network's scheme of that
slot differs, the current key (`KeySeed` is the node wallet's
`DeriveKeySeed`: scheme name and role, no index). `Address()`, `KeyIDs()`:
the identity's. New: `CurrentKeyIDs()`.

Which key signs:

- transfers, staking, the vouching signature: the CURRENT key of the live slot;
- `Opening`: the IDENTITY key of the live slot, partner = the other identity
  key id. Refused (`scheme_replaced`) only when the live slot's scheme is not
  the identity's (the node refuses the key by length). An unopened account
  whose OTHER slot was replaced opens normally **(call: the app allows it)**;
- `RegisterSpare`: the committed spare is an IDENTITY key and signs itself;
  refused (`scheme_replaced`) when its slot's scheme was replaced.

New builders, pinned byte for byte against `keyactions.Build` and added to
the start-up vectors:

- `RegisterSpare(gasPrice, height, sendingTime, nonce)`: recipient the
  identity, amount 0, empty OptData, `Pubkey` = the committed spare,
  `DelegatedAccountForLocking` = delegated account 1, signed in the key's
  own slot.
- `RegisterVouched(slotPrimary, gasPrice, height, sendingTime, nonce)`:
  recipient `KeyRegisterAddress`, `Pubkey` = the current key X of that slot,
  OptData = X's signature (its slot byte first) over the RAW
  `KeyPossessionMessage(identity, kid(X))` (not wrapped in `SigningMessage`),
  transaction signed by the current key of the other slot.
- Gas of both: the floor, 30,000 + 100 x (len(OptData) + len(key)).

### 3. What the app does (planner)

Inputs: `/v1/network` (schemes, pause), `/keys` asked with the two identity
key ids and the two current key ids (keys in force in registration order with
their slot, `spareCommit`, `boundElsewhere`), the account (policy), the
pending records. "Newest key of a slot" is the last key of that slot in the
`/keys` order, as `wallet.NewestKey`.

Two answers, not one state:

**Can the wallet sign now?** As today (`planSend`), with "our key" meaning
the CURRENT key of the live slot, and it must be the newest in force of its
slot. Today's refusals keep their codes: `keys_unavailable`,
`policy_account`, `bound_elsewhere` (any of the wallet's key ids, as today),
`other_keys`, `opening_pending`. `scheme_paused` splits into the offers below.

**Is a registration on offer?** At most one, in this order:

| Offer | Condition | Transaction |
|---|---|---|
| open | unopened and the live slot's scheme is the identity's | the opening, as today (with the first send) |
| register spare | opened; the wallet cannot sign; the live slot's identity key is not in force and its id is `spareCommit`; that slot's scheme is the identity's | `RegisterSpare` |
| register key for the new scheme | opened; the wallet CAN sign; the non-live slot's current key is not in force, is not the committed spare, is not bound elsewhere | `RegisterVouched` for the non-live slot |
| none: stuck | the wallet cannot sign and no row applies | text: why, and that recovery from the phrase (`recoverKey` on a computer now, the app later) is the way |

- **(call)** The spare is NOT offered while the wallet can sign: the spare
  rule's point is that the spare key stays unpublished until needed.
- A registration is never offered while one of the same key is unresolved.
- Replacement happens in one pause state per slot (the vote requires it): the
  primary only while paused, the spare only while the primary is live. So:
  - pause, account opened with the primary: **register spare** -> signs with
    the secondary;
  - primary replaced (during the pause), spare registered: **register key**
    for the new primary, vouched by the secondary; after the un-pause the
    wallet signs with it. This key cannot in practice be voided (its mask is
    the spare's slot, and a spare replacement is spaced a week after the
    un-pause): no warning shown;
  - spare replaced (primary live): **register key** for the new secondary,
    vouched by the primary. A pause of the primary within 60,480 blocks
    (~1 week) of its registration voids it: the app says so and shows the
    block until which that holds;
  - absent for the whole pause, primary replaced and un-paused: **stuck**.

Registrations go through the quote / confirm / track path of a send, with
the gas price field. The pending record's `kind` becomes one string set
(`stake`, `unstake`, `withdraw`, `register_spare`, `register_key`); the
tracker's `StakeKind.values.byName` on every non-null kind is replaced.

Home shows a banner for an offer or for stuck; Settings shows the identity's
and the network's scheme names, the keys in force, and the state.

History: the API classes the spare registration as a self transfer of 0
(`cmd/api/index/classify.go`); changing that would need a re-index.
**(call)** No API change: the app labels its own registration from its
pending record while it has one; older history shows "Sent to yourself, 0".

### 4. Real-phone preparation

- **Phrase bound to the device lock (Android).** The phrase is sealed by an
  Android Keystore key that needs user authentication; StrongBox when
  present. `minSdk` stays 26 **(call)**: on Android 11+ (API 30) the key is
  per-use and unlocked through `BiometricPrompt` with a `CryptoObject`
  (biometric or device credential); on Android 8-10 a per-use key works with
  biometrics only, so there the key is time-bound (valid 5 s after the
  system prompt, biometric or PIN) - weaker, stated in the docs. Whether
  `flutter_secure_storage`'s biometric options do this or own Kotlin is
  needed is the builder's finding; the behaviour above decides.
  `setInvalidatedByBiometricEnrollment(false)`: adding a fingerprint does not
  lose the wallet.
- **(call) Removing the screen lock destroys such a key**, so the app's copy
  of the phrase becomes unreadable - today's storage survives that. The app
  then keeps the wallet record (address, balance, history) and asks for the
  phrase again before it can send ("Enter your recovery phrase again"); the
  set-up screen says the phrase on paper is the only backup, as it does now.
- **Migration**: a record of the current version is moved at the first
  authenticated phrase read (read the old way, write the new way, verify by
  reading back, then delete the old).
- **Decimal comma**: `1,5` is `1.5` in the app's amount fields; both
  separators, or more than one, refused as today. The core keeps the node's
  strict rule.
- **Clock**: the app already has the server's time of each `/v1/network`
  answer (its HTTP `Date` header). When the phone's clock differs by more
  than 60 s the review screen says so. Nothing is refused: the node does not
  judge `sendingTime`, and the height window comes from the API.
- **Activation wait** stops while the app is in the background and resumes
  in front.
- iOS: `docs/mobile-wallet.md` lists what the Swift side must do for the
  above; nothing is built.

## Tests that decide "done"

- Core parity against `keyactions.Build` for both registrations: default
  schemes; a replaced primary (paused); a replaced secondary (primary live).
  Vectors replayed by the phone's self-test.
- Planner: one test per offer row and per bullet of the four scenarios; the
  refusals that keep their codes; "newest of its slot".
- `cmd/api/e2e`: the phone core registers an opened wallet's committed spare
  (the shape is valid whatever is paused) and `/keys` then shows two keys in
  force; then a transfer still works. The app never offers this while the
  primary is live - the run proves the transaction, not the offer. A pause
  or a replacement cannot be voted on the harness in reasonable time: those
  paths rest on parity and planner tests - a stated limit.
- Device test on the emulator: the phrase written the new way survives an app
  restart; the migration from the old record; reading it needs the lock
  (scripted PIN entry into the system prompt if that works headless,
  otherwise asserted at the keystore-parameter level and said so).

## Left to the builder

File layout inside `mobile/`, widget structure, text wording (all in
`app_en.arb`), the store's migration mechanics, how the four signers are
held and wiped.

## Known limits (to be written into docs/mobile-wallet.md)

- **Stuck** cases need bind/reveal: absent during a pause that ends with a
  replacement; a new secondary key voided by a pause within a week of its
  registration; a committed spare whose scheme was replaced before it was
  registered; an account never opened whose live slot's scheme was replaced.
- Restore after two replacements of one slot does not find the identity.
- The spare registration shows in older history as a self transfer of 0.
- On Android 8-10 the phrase key is time-bound, not per-use.
- A scheme replacement is covered by parity tests, not by a run on nodes.
- iOS and ARM phones remain unverified.
