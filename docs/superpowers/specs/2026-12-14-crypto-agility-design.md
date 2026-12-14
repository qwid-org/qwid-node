# Crypto-agility of the protocol: scheme names, keys by name, address text - design

Status: approved by the owner (2026-12-14).

## Intent

The protocol can pause or replace a signature scheme by vote, but three fixed
choices narrow what a vote can reach:

1. A block header's scheme-name field is 20 bytes. Every SPHINCS+ variant has
   a longer name, so the only family that rests on hash functions alone can
   never be in force.
2. A key's scheme is told by the key's LENGTH. So two schemes of one key
   length can never follow one another, nor sit in the two slots together
   (`usedKeyLengthRefusal`, the genesis rule), and every replacement uses a
   length up for good. The hash-based schemes make it worse: SHA2 and SHAKE
   variants of one level share a key length.
3. An address is 40 bare hex characters: no checksum (a typo sends coins
   nowhere), nothing that says "QWID" (an Ethereum address looks the same),
   and nothing that says by which rule the 20 bytes were made.

The owner decided (2026-12-14): widen the name field to 32 bytes, identify a
key by its scheme's name, and give addresses a text form
`qwd` + one version character + data + checksum.

## Goals

- A hash-based scheme can be voted in as the spare (and the smallest as the
  primary).
- Any roster scheme can replace any other, whatever their key lengths.
- A mistyped address is refused by every wallet before anything is signed.
- The address text says which address rules made it, in one character.

## Non-goals

- More than two schemes in force, or two signatures on a user transaction.
- Another hash function than BLAKE2b, or addresses wider than 20 bytes (the
  EVM fixes 20). The version character is where such a change would show; it
  is not made here.
- KEM agility of the P2P handshake.
- Key recovery (bind and reveal) in the phone app.
- Any transition on a running chain: all of part A holds from height 0 of a
  new genesis, like stages 2B-3F.

## Anti-goals

- A second way to compute a key id or an address that some code path still
  uses (two derivations in one binary).
- A text form that some front end accepts without checking its checksum.
- A change of what the 20 address bytes mean to the EVM.

## Approaches considered

Key identification:

1. **The key travels with its scheme's name (chosen).** A key-carrying
   transaction encloses `LB(scheme name) ‖ key`; the name is inside the hash
   and the signature. The key id commits to the name. The registry stores the
   name. Explicit, and what "identify by name" says.
2. Infer the scheme by trial: hash the key under each of the parent's two
   names and see which id fits. No wire change, but the scheme is implied,
   ambiguous for a key no id is known for yet, and every reader repeats the
   trial.
3. A one-byte roster index instead of the name. Shorter, but the roster then
   can never be reordered and a reader needs the roster to read a key.

Address text:

1. **`qwd` + version character + data + checksum, in bech32m's alphabet and
   checksum, without bech32's `1` separator (chosen by the owner).** 42
   characters; detects any 4 wrong characters; libraries for the checksum
   exist in every language the project uses.
2. Plain bech32m `qwd1…` (Cosmos, Bitcoin). The same strength; the owner
   preferred no separator.
3. `qwd2` + hex + a truncated hash. 52 characters, weaker error detection.
4. A version byte inside the 20 address bytes. Takes 8 bits from the hash and
   touches the EVM. Rejected.

## Part A - consensus (new genesis)

### A1. Scheme names up to 32 bytes

- `oqs.sigNameLength` 20 -> 32. The scheme record (`GenerateBytesFromParams`:
  name, three int32 lengths, pause byte) grows from 33 to 45 bytes. It is
  used in the block header (two records), a validator nonce's two votes, the
  RPC `ENCR` reply and the protocol constants (`SchemeNameFieldBytes`, the
  default schemes' hex).
- Roster (`oqs.ProtocolSchemes`): the 21 schemes of today plus
  SPHINCS+-SHA2-128s-simple and SPHINCS+-SHAKE-128s-simple (public key 32,
  signature 7,856 bytes; fixed-length in liboqs 0.13.0, signing 88-326 ms,
  verifying under 0.5 ms on the reference machine). They are the only
  SPHINCS+ variants any slot can hold: the nonce signature budget of
  `consensus_rules: v2` (`NonceSignatureBudgetRefusal`: 4 + 255 framed nonces
  within the 4 MiB proof budget) leaves 15,994 bytes for both signatures with
  45-byte records, and a 192s (16,224) or 256s (29,792) signature alone
  exceeds it. Both 128s variants fit as primary (handshake bound) and both
  fit together (15,712). Each needs a known-answer vector in
  `crypto/oqs/testdata/kat.json` (`-update-oqs-kat`), README's table, and the
  phone's liboqs build lists (`liboqs-android.sh`, `liboqs-ios.sh`).
- `FixedLengthSignatureSchemes` lists every fixed-length name that fits the
  32-byte field (the heavy sweep demands it): the SPHINCS+ `f`, 192s and 256s
  variants and the long-named CROSS variants are listed there and excluded
  from `ProtocolSchemes`, as the OV variants are.
- Consequences to state in the docs: with a 128s scheme in force every
  byte budget that scales with the longer signature grows
  (`FallbackPayerBytes`, `RunPayerBytes`, attestations per block); with it
  as the only live scheme a block of 5,000 transfers is about 40 MB, and
  every signature costs a phone or a validator 0.1-0.3 s of CPU. The plan
  computes the exact figures and writes them into CLAUDE.md.

### A2. A key is identified by its scheme's name

- **Key id.** `kid(scheme, key) = H160( LB("QWID-key-v2") ‖ LB(scheme) ‖ key )`.
  One function (`common`), replacing `PubKeyToAddress(key, primary)`. The
  slot flag stays out of the id, as today.
- **Identity address.**
  `IdentityAddress(first, second) = H160( LB("QWID-identity-v2") ‖ first ‖ second )`
  over the new key ids. Every address changes (new genesis, as in 2B).
- **On the wire.** Wherever a transaction encloses a public key
  (`TxData.Pubkey`), it encloses `LB(scheme name) ‖ key` inside the existing
  length-prefixed field - inside the transaction hash. This serves every
  key-carrying shape, the reveals' new key included. The address reveal's
  old key already travels with its scheme name and keeps its field. The
  proof of possession and the recovery payloads cover the key id, which
  commits to the name, so they need no change. Genesis keys take their name
  from their slot's default scheme (no JSON field).
- **Gas:** the enclosed name is charged like key bytes (100 gas a byte, my
  call).
- **Decoding:** `PubKey.Init` no longer picks a slot by comparing the key's
  length with this process's configuration, and `PubKey.GetLength`'s fatal
  stop on equal lengths goes; the slot comes only from the parent's names.
- **Validity of an enclosed key** (replaces `IsValidPubKeyLength`,
  `KeySlotOf`, `PubKeyInSlots`): the name must be the parent's primary or
  secondary scheme name, the key must have exactly that scheme's public-key
  length, and its slot is the slot that carries the name. A name of neither
  slot is refused - as a key of neither length is today.
- **Registry.** A key's record keeps its scheme name. "A key of the live
  scheme" (`SecondFactorKeysAsOf`, `HasKeySurvivingBreakAt`, the un-pause and
  spare-replacement quorums, `services.SigningSlot`) compares names, not
  lengths. This closes stage 2B's known limit (5) by construction.
- **Replacement rules.** `usedKeyLengthRefusal` and genesis's "slots differ in
  key length" go. In their place, by NAME: a replacement's scheme must differ
  from the replaced scheme, from the other slot's scheme and from every
  scheme the chain retired (`PS`) - a retired scheme never returns, since
  keys registered under it would come back to life. Genesis refuses equal
  default names. Colliding families (Dilithium2 / ML-DSA-44, SPHINCS+ SHA2 /
  SHAKE of one level, Falcon-512's key format) may now follow one another or
  sit in the two slots together.
- **Unchanged:** the signature encoding (slot flag 0 or 1, exact length), two
  slots, the pause/replace thresholds, the spacing rule, the handshake bound
  of the primary, voidable keys, the spare rule, recovery.
- **P2P handshake:** the hello and the responder's msg2 carry the scheme
  name beside the key, and the node id is the one key-id function
  (`peerIDOf`), so no second, name-less derivation remains (my call: part A
  is a flag day with a new ChainTag anyway). The verifier uses the presented
  name, which must be a roster scheme; the length fallback goes.
- **PUBA** answers each key with its scheme name.
- `common.ProtocolVersion` is bumped; the pinned chain-tag vectors, the EVM
  pin (untouched) and every pinned key id / address vector are regenerated by
  their update flags, never by hand.

### What follows the node (same release)

- **Wallet files:** version 3 (my call: version 2's associated data binds
  the key id and the address, and nothing else tells old `identity_keys`
  from new). A load of a version 2 file recomputes the key ids from its
  public keys and scheme names, moves the wallet to its new address, writes
  version 3 through `StoreJSONReplacing("pre-v3")` and reports it through
  `AddressMigration`; older binaries cannot open version 3.
- **Front ends** (`keyactions`, web UI, website, Qt, `recoverKey`,
  `genesisTool`, saleBot): build openings and registrations with the named
  key; the website recomputes `users.json` addresses at start as it did for
  2B; the saleBot starts on a new store.
- **`cmd/api`:** parses the 45-byte `ENCR` records; its index is rebuilt.
- **Phone core and app:** `mobile/core` mirrors the key id, the identity
  formula and the key field (its parity tests fail until it does); stored
  wallets get their new address at the next unlock (the app already recomputes
  from the phrase); liboqs for phones gains the six schemes; test vectors are
  regenerated.
- **Genesis:** every config is regenerated and signed (the identities it
  derives change).
- **The QWD sale's prover** (`ethereum/sale/prover`, Rust: the identity
  domain, the 20-byte names, the default key lengths, its fixtures; and its
  `export` tool) follows in the same plan - it re-executes genesis.
- **Also in the sweep:** `cmd/explorer`, `cmd/generateNewWallet`,
  `cmd/resetWallet`, `cmd/registerPubKey`, `internal/wiredchain`,
  `blocks/registryMigration.go`, the gossip intrinsic checks
  (`services/transactionServices/intrinsic.go`), and every caller of
  `PubKeyToAddress` (38 in 24 files), `PubKeyInSlots`, `IsValidPubKeyLength`
  and `LoadPubKeyWithPrimaryOfLength*`; a source scan fails on any of them
  left.

## Part B - address text (no consensus change)

- **Form.** `"qwd"` ‖ V ‖ D ‖ C, all in bech32's alphabet
  (`qpzry9x8gf2tvdw0s3jn54khce6mua7l`), lowercase:
  - V: one character, the version of the address rules. `2` for this
    release's rules (`QWID-identity-v2`, `QWID-key-v2`); the character `2` is
    in the alphabet (value 10). A later change of how addresses are made -
    another hash, a new protocol generation - takes another character.
  - D: the 20 bytes in 5-bit groups, 32 characters.
  - C: 6 characters, the bech32m checksum computed as bech32m does with the
    human-readable part `qwd` over the values of V ‖ D.
  - 42 characters. All-uppercase is read as lowercase (QR codes); mixed case,
    a wrong length, a character outside the alphabet, an unknown version or a
    wrong checksum is refused.
- **Key ids** use `qwdkey` as the checksum's prefix the same way (45
  characters), so a key id cannot be pasted as a recipient. A parser decides
  by length first (42 or 45), then the prefix; `k` is never a version
  character.
- The encoder is written in the project (about 40 lines in `common`, the
  same in `mobile/core`): standard bech32 decoders expect the `1` separator.
- **What takes `qwd…`:** accounts, contracts, delegated and reward accounts,
  the reserved recovery addresses - everything a transaction can name as
  sender or recipient.
- **Hex stays** for the EVM's view: a 20-byte value written `0x` + 40 hex is
  accepted wherever an address is typed (any case, no EIP-55 check), and
  shown beside the text form for contracts. Bare 40 hex characters without `0x` are
  refused in wallets (my call: the reason for the change is the checksum).
- **Where it lives:** one encoder/parser in `common` (the node's packages and
  front ends), one mirrored in `mobile/core` with a parity test and vectors.
  Chain bytes, RPC payloads and database keys stay raw bytes.
- **Who shows and reads it:** website (Buy QWD included: the page takes the
  recipient as `qwd…` and hands the contract its 20 bytes), web UI, Qt
  wallet, explorer, saleBot's operator output, CLI tools (printing both
  forms), `cmd/api` (paths and bodies accept `qwd…` and `0x…`; replies carry
  `address` in the text form and `addressHex` - my call: the index is rebuilt
  for the new genesis and no consumer of the feed exists yet; docs/api-v1.md
  changes with it), the phone app (display, QR, paste, scan).
- **Stored text stays hex:** genesis.json (it is inside the config digest),
  users.json, wallet files, the saleBot store.

## Order of work

Two plans, in this order:

1. Part A with everything that follows the node. One genesis, one flag day.
2. Part B. It can ship with part A's release or right after it; it needs no
   genesis.

## Left to the builder

- The exact byte layout of the registry record that keeps the scheme name.
- Whether `PubKey` keeps its `Primary` field as a cache or derives it.
- The test list; each consensus rule above gets a refusal test and a parity
  test between check and apply, as in earlier stages.

## Risks

- Part A touches the transaction hash of every key-carrying transaction and
  every address: a missed call site is a consensus split between check and
  apply. The parity tests and the source scan for the removed functions are
  the guard.
- `kat.json` is generated on this machine's liboqs `0.13.0-dev`; CI on the
  release decides, as today.
- A SPHINCS+ spare makes blocks and sync budgets several times larger while
  the primary is paused.
