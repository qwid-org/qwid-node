# Stage 2B recon: key registration and account opening (KEYS-01/02/03/09/13)

Tree: worktree `audit-stage2`, branch `feature/audit-1205-stage2`, HEAD ef860a3 (stage 2A ChainTag merged).
All paths are relative to the worktree root. Line numbers are at this HEAD. Several of them moved since
the verification notes (192ba16), see the last section.

Address derivation, used everywhere below: `common.PubKeyToAddress(pb, primary)` (common/types.go:320-331) is
Blake2b-160 of the raw public-key bytes. The `primary` flag only sets `Address.Primary` (a leading 0/1 byte that
`Address.Init` strips, types.go:300-306). `ByteValue` is H160(pub) whatever the slot.
`PubKey.Init` (types.go:356-392) picks `Primary` from the key length and sets `Address = PubKeyToAddress(b)`.

---------------------------------------------------------------------------------------------------
## A. Account opening today (KEYS-03)

### A1. Flow of an opening registration

**Building it (wallets).**
- `wallet.(*Wallet).OpeningCommitments(keys, registerPrimary)` (wallet/recovery.go:93-109). If PUBA shows any
  commitment it returns ok=false (:94-96). Otherwise spare = the address of the wallet's key in the OTHER slot
  (`Account2.Address` when the primary is registered, else `Account1.Address`) (:97-100). recovery = C_0 =
  `RecoveryCommitmentAddress(0)`, nil only on `ErrNoRecoveryPhrase` (:101-107).
- `transactionsDefinition.CommitmentRegistration(spare, recovery)` (transactionsDefinition/recovery.go:52-58)
  returns Recipient = `common.RecoveryCommitAddress` and OptData = spare(20) ‖ C(20, optional).
- The transaction is Amount 0. It carries the key whose address is the identity (Pubkey) and is signed by that
  same key. Callers: website `openingRegistrationData` (cmd/website/handlers/account_open.go:40-91), webui
  `SendTransaction` (cmd/webui/handlers/handlers.go:686-697, through `openingCommitments` :1497-1512 and
  `planRegistration` :1528-), Qt (cmd/gui/qtwidgets/send.go:250-262, helper.go:140-148).

**Verify** (`Transaction.verify`, transactionsDefinition/transaction.go:453-1004), for an opening:
- Spare rule (:542-550). An opening passes it because `IsKeyRegistration()` (:1090-1092) is true: it carries a
  key and `IsCommitmentRegistration()` (recovery.go:26-31) holds.
- The shape check for a tx to `RecoveryCommitAddress` with zero MultiSignTx is `verifyCommitmentShape`
  (:633-641 → recovery.go:35-47): a key, `noPolicyFields`, OptData exactly 20 or 40 bytes, spare non-zero.
- Key branch (:740-996). `LoadPubKeyAsOf(pkAddr, asOf)` (:806). The key is unregistered, so resolved=false and
  foreign=false. `isCommittedSpare` is false (no commitments). The identity has no registered key in the
  signing slot, so `authorised` stays false (:863-871). That gives the bootstrap branch:
  `addressMatch = bootstrapBindsKey(pkAddr, sender)`, i.e. H160(key) == sender (:917, :1102-1104). Then
  `keyNamesSender` (:930). The signature is checked against the ENCLOSED key (pkb unchanged).
- Pause: **no** exemption for an opening. Both pause exemptions (:832-845, :965-972) require
  `isPureRegistration()` = `pureShape()` (empty OptData) plus Recipient == Sender (:1070-1084). A commitment
  registration has Recipient = RecoveryCommitAddress and 20/40 bytes of OptData. While the key's scheme is
  paused, an opening therefore fails `wallet.Verify` with the real pause flags (:1003).

**Block application** (`checkBlockAndTransferFunds`, blocks/processBlock.go:1100-1284):
1. `CheckBlockTransfers` (:413-777). Every tx is verified as of the parent (`verifyBlockTransactions`, :541).
   The per-identity key cap is checked (:585-605). The sender account must exist (:716-724) and pay the fee
   (:737-751).
2. `ProcessBlockPubKey` (:1204 → blocks/processPubKey.go:222-286). It registers the key through
   `registerPubKey(pk, height, keyRegistrationVoidable(...))` (:276). `keyRegistrationVoidable` is false
   because pk.Address == sender (processPubKey.go:300-303). `registerPubKey` (:334-381) runs
   StorePubKey + StorePubKeyInPatriciaTrie + `StoreRegistration(addr, h, false)` + a journal entry.
3. `ProcessBlockTransfers` (:1214) → `processRecoveryTransaction` (blocks/recovery.go:20-121), case
   `IsCommitmentRegistration` (:90-118). The account must exist (:97-100). For an escrow account the tx goes to
   the escrow pool (:103-107), for a multisig account to the multisig pool (:108-112). Otherwise
   `settleCommitment(tx, height, opensAccount(sender, height))` (:114). Then the fee is debited.
4. `opensAccount` (recovery.go:126-129): `pubkeys.LoadAddressesAsOf(sender, height-1)` returns an error, i.e.
   no in-force (non-voided) key of the identity as of the parent block.
5. `account.SetAccountCommitments` → `(*Account).SetCommitments` (account/recovery.go:68-75, 87-97).

**The exact "at once" condition.** Commitments are set as active (`SpareCommit`, `RecoveryCommit`) iff all of
these hold:
- (a) the sender account has no escrow delay and no multisig, so the registration is not held. Settlements
  from the escrow and multisig pools always pass opening=false (processTransaction.go:1098-1101, :1201-1204).
- (b) `opensAccount`: the identity's in-force key list as of height-1 is empty (LoadAddressesAsOf filters
  voided keys and does not check MainAddress, see B8).
- (c) `!a.HasCommitments()` at the moment of application. This includes commitments set by an earlier tx of
  the same block (account/recovery.go:69).

Otherwise the registration goes through `promoteMatured` and is stored as **pending**: `SparePendingCommit`,
`RecoveryPendingCommit`, `RecoveryPendingHeight = height`. It matures after `RecoveryCommitMaturityBlocks` =
60480 (common/recovery.go:16; `matured` account/recovery.go:13-15). The latest pending change wins.
`hasSpareCover` counts pending commitments (transactionsDefinition/recovery.go:389-397), so a pending change
gives spare cover at once. A scheme break voids unmatured pending changes (`VoidPendingRecoveryCommits`,
account/recovery.go:115-132, called from `applyRecoveryMaintenance`, blocks/recovery.go:145-162).

### A2. Two different openings of one identity (same deriving key, different commitments)

- **Pool**: both are admitted. `admitToPool` (services/transactionServices/onmessage.go:585-611) and
  `admitVerified` (:615-692) have no per-identity rule for registrations. Hashes differ, both verify, and the
  only constraint is cumulative affordability (`PendingSpend` + fee ≤ balance, :639-649). The website
  de-duplicates its own sends for 2 min (`openingInFlight`, account_open.go:93-121) and nothing else does.
- **FilterUnbuildableTransactions** (blocks/processTransaction.go:209-307): no rule on commitment
  registrations, except that it holds back an address reveal next to a commitment registration of the same
  sender (`withoutRevealsOfRegistrants` :326-).
- **Block check** (`CheckBlockTransfers`): no refusal. `checkOneRevealPerIdentity` (processBlock.go:349-364)
  looks at reveals only. The key-cap accounting de-duplicates by key address (`newKeys` map, :594-597).
- **Both in one block.** Both verify against the parent. In `ProcessBlockPubKey` the first registers the key.
  The second finds it `held` and not voided, so it only re-stores the same record (processPubKey.go:337-343),
  with no journal. In the transfers, in block order, the first gets opening=true and no commitments, so its
  commitments apply AT ONCE. The second still gets opening=true (the parent registry is unchanged), but
  `HasCommitments()` is now true, so its commitments become PENDING at this height.
- **In later blocks.** A later opening of the same key is verified with the key now registered under the
  sender (`resolvedFromRegistry`, :806-810). It passes with the deriving key's signature, and
  `opensAccount` = false, so it is PENDING.
- **Who wins.** The first applied wins immediately. Block order is the producer's: `AssembleCandidate`
  (blocks/revealLane.go:135-158) runs over `PeekTransactions` (services/nonceService/onmessage.go:477-489),
  which is price order. The higher gas price lands first.
- **What happens to the loser.** It is **not dropped**. It stays as a pending change and, if nothing replaces
  it and no break voids it, it **matures after 60480 blocks and replaces the winner's commitments** (latest
  pending wins, `promoteMatured` :44-56). The loser's fee is paid either way.
- **What the attacker gains in the meantime.** An attacker whose opening lands first gets `SpareCommit` in
  force at once. It can then immediately register "its" spare through the committed-spare path, which is
  pause-exempt and non-voidable (transaction.go:832-845; `keyRegistrationVoidable` → `IsCommittedSpare`,
  processPubKey.go:308).
- **Precondition for the attacker.** The deriving key is unpublished until the owner's opening reaches the
  mempool, so the attacker must forge within that window, or use a key published elsewhere.

### A3. Every place that assumes address == H160(pubkey) or checks "derives the identity"

- Derivation: `common.PubKeyToAddress` (types.go:320); `PubKey.Init` (types.go:383-388).
- `blocks.StorePubKey` refuses pk.Address != derived (processPubKey.go:72-79).
- `StorePubKeyInPatriciaTrie` first-key branch: if derived == MainAddress, `CreateAddressFromFirstPubKey`
  (processPubKey.go:139-152; pubkeys/pubKeyHelper.go:113-140). List entries are always derived addresses
  (:170, :190).
- `ProcessBlockPubKey` fills a zero pk.Address from the key and defaults MainAddress := Address
  (processPubKey.go:243-256).
- Verify: `bootstrapBindsKey` pkAddr == sender (transaction.go:917, 1102-1104); self-registration pause
  exemption `pkAddr == senderAddr` (:965-966).
- `keyRegistrationVoidable` pk.Address == sender means non-voidable (processPubKey.go:302).
- Reveal: `revealedKey` requires pk.Address == H160(pk) (transactionsDefinition/recovery.go:199-205).
- Address opening: `verifyAddressOpening` requires PubKeyToAddress(OldPub) == sender (recovery.go:349-355).
- Wallet: `Account.Address = PublicKey.GetAddress()` (wallet/wallet.go:385-388, 424-428). On restore
  `MainAddress = Account1.Address` (wallet.go:732). `normalizeAccountRoles` (:773-786).
  `SetMainAddressFromLiveScheme(primaryPaused)` makes MainAddress = Account2.Address while the primary is paused
  (wallet/recovery.go:128-135). Callers: website auth.go:314, webui handlers.go:319, CLI generator
  cmd/generateNewWallet/main.go:194, :268, :273. `SignWithAddressKey` looks for the key whose address ==
  MainAddress (wallet/recovery.go:143-178).
- Website `openingRegistrationData`: the first key must be the Account whose address == MainAddress
  (account_open.go:43-53). webui `planRegistration` does the same (handlers.go:1535-1548). Qt is equivalent
  (send.go:240-262).
- Genesis: `storeGenesisPubKey` makes identity = PubKeyToAddress(operator_pub_key / staking pub_key, true)
  (genesis/genesis.go:114-143, used at :184 and :255). Spares are registered by `storeGenesisSecondaryKey`
  with MainAddress = owner (:152-177, :188, :257). `GenesisTransaction` stores a record naming the recipient
  without adding it to any list (:366-381). Nothing checks that a staking entry's `Account` equals its
  pub_key's derived address (:224-256).
- recoverKey: `recoveryplan.Make` picks address mode when PUBA shows no key and no commitments
  (recoveryplan/plan.go:51-55). `planAddressOpening` signs with the key hashing to MainAddress (:106-143).
- Website user wallets: random keys (no phrase), identity per `SetMainAddressFromLiveScheme`.

### A4. The address-opening path (bind + address reveal)

- Recognition: `IsAddressReveal` = Recipient `RecoveryRevealAddress` and OptData length != 52
  (transactionsDefinition/recovery.go:431-433). Format: next(20) ‖ spare(20) ‖ LB(scheme) ‖ LB(oldPub) ‖
  LB(oldSig), with 4-byte length prefixes (:435-471; common/helper.go:131).
- Preconditions (`AddressOpeningRefusal`, recovery.go:375-383): `LoadAddressesAsOf(sender, asOf)` must fail
  (no in-force key) **and** `!acc.HasCommitments()`. In addition:
  - the sender account must exist (`revealedKey` :213-216, `ErrRevealNoAccount`);
  - the enclosed new key names the sender, its Address derives from it, and it is not already registered to
    the sender (:192-218). A key registered to another identity does not block it.
  - `verifyAddressOpening` (:339-370): OldScheme ∈ {current sigName, sigName2 (paused or not)} or
    `SchemeRetiredAsOf` (P-08). H160(OldPub) == sender. OldSig verifies by liboqs over
    `common.AddressOpenMessage(identity, newKey, next, spare)` = H("qwid-address-open", identity, newKey,
    next, spare, ChainTag) (common/recovery.go:151-158). Pause flags are ignored here.
  - a matured bind (`revealBind`, recovery.go:248-307) with key `RecoveryBindKey(sender, tag(OldPub),
    AddressOpenPayload(sender, newKey, next, spare, OldPub))` (common/recovery.go:137-142, 162-170). It needs
    height ≥ bind.Height + `RecoveryBindDelayBlocks` (360, ~1 h; common/recovery.go:24) and ≤ bind.Height +
    `RecoveryBindExpiryBlocks` (120960; :25).
  - the reveal is signed by the NEW key, with pause flags false (recovery.go:179-185). It is exempt from the
    spare rule (transaction.go:542).
- Who sends the bind: any account. `verifyRecoveryBindShape` (recovery.go:122-134): no policy, no pubkey,
  OptData exactly 84 bytes, identity non-zero. A bind is not a key registration or a reveal, so **the payer must
  have spare cover** (transaction.go:542-550). An unopened identity therefore cannot bind for itself. The bind
  payer pays the bind's fee (blocks/recovery.go:23-32). `AddRecoveryBind` keeps the first bind per key
  (account/recovery.go:157-169). Binds are in the state root.
- What the reveal installs (blocks/recovery.go:34-58):
  - `SetAccountCommitments(sender, Spare, Next, height, opening=true)`: at once, since there are no
    commitments;
  - deletes the bind; fee from the identity's balance;
  - `ProcessBlockPubKey` registers the new key as non-voidable (processPubKey.go:305-307). The deriving
    (old) key itself is **not** registered: OldPub is only data, but it becomes **public** in the mempool.
- Producer-side: `addressRevealStale` evicts once the account is opened (processTransaction.go:311-324).
  Reveal lane: ≤ `MaxRevealsPerBlock` = 100 (revealLane.go:31), ≤ `RevealLaneGasShare` = 15M gas.
- **Can an account that received coins but never registered a key send ANY transaction itself?** Only:
  - (a) a pure self-registration of its deriving key (OptData empty, Recipient = self). This is also
    pause-exempt (transaction.go:965-972);
  - (b) an opening commitment registration with the deriving key. It is not pause-exempt;
  - (c) an address reveal, which needs a bind from a covered third party.

  Everything else is refused by the spare rule (:542-550). A recovery reveal is impossible without a
  commitment. Also, if the deriving key's scheme has been replaced, `IsValidPubKeyLength` and current-scheme
  verification refuse (a) and (b), so only (c) remains.

### A5. How accounts are opened today, per front end

- **Website** (`cmd/website`):
  - Registration creates random keys with no phrase; the identity comes from `SetMainAddressFromLiveScheme`
    (auth.go:290-314).
  - Welcome QWD: 15 (`welcomeAmountQWD`, auth.go:543) is sent only after email confirmation (`tryPayWelcome`,
    email_verify.go:329-; `buildWelcomeTransaction` auth.go:574-640). It is signed by the site's
    `NodeWallet` and creates the account.
  - Nothing opens the account at registration. Every transaction handler calls `requireOpenAccount`
    (account_open.go:167-184; callers in transaction_handlers.go:254, staking_handlers.go:33,
    dex_handlers.go:181, :280, token_handlers.go:98), or the user ticks "Include public key"
    (transaction_handlers.go:237-251).
  - `ensureAccountOpen` (:111-162) asks PUBA. If there is no spare cover it builds the opening (signed by the
    deriving key, gas price rand 1..15, GasUsage = estimate) and submits it. The user's action is answered
    409 "Wait about 20 seconds ... then repeat".
  - The fee comes from the user's own balance, so the welcome payment must already be in a block. Otherwise
    pool admission returns `refusedUnpayable` (onmessage.go:643-649) and the block check returns "no account"
    (processBlock.go:716-724).
  - No recovery commitment (no phrase): `OpeningCommitments` returns recovery=nil, so the opening commits to
    the spare address only.
  - Wait: ~1 block for the welcome payment after confirmation, then ~1-2 blocks (10 s each) for the opening,
    and the user must repeat the action.
  - Refused while the deriving key's scheme is paused (account_open.go:62-65).
- **Web UI** (`cmd/webui`): "Create New Wallet" (random keys, `SetMainAddressFromLiveScheme`, handlers.go:319)
  sends nothing. The user funds the address, then sends with "Include Public Key", amount 0, to self. This is
  rewritten into a commitment registration when the signing slot is live (handlers.go:686-697).
  `planRegistration` refuses a first registration whose key's scheme is paused (:1549-1557).
- **Qt** (`cmd/gui`): same manual flow (send.go:240-262). `sendRefusalGUI` → `wallet.SendRefusal`
  (dualKey.go:141-158) ALLOWS a key-carrying send from a paused slot when nothing is registered (firstKey).
  Under pause Qt sends a pure self-registration without commitments, relying on the transaction.go:965 pause
  exemption. It is the only front end found that does.
- **CLI generator** (`cmd/generateNewWallet`): creates or restores only and sends no transaction (only ENCR and
  PUBA reads, main.go:437-466). The `cmd/registerPubKey` tool writes the local DB directly (operator repair
  tool, not consensus).
- **recoverKey**: `prepare` / `bind` (from a funded payer wallet) / `reveal` (cmd/recoverKey/main.go:171-225).
  For a never-opened account this is the address-opening flow.

### A6. Bind fields and cost

- Fields: Sender = payer, Recipient = `RecoveryBindAddress` (common/recovery.go:47), OptData = identity(20) ‖
  tag(32) ‖ payload(32) = 84 bytes, Amount 0, no key, no policy (recovery.go:82-98, 122-134).
- Gas: `MinGasUsage` = 100·len(OptData) + 100·len(Pubkey) + 30000 (transaction.go:62-70), so a bind is
  84·100 + 30000 = **38,400 gas**. `GasUsageEstimate` adds no EVM headroom for recovery addresses
  (`runsEVM` :90-96). Fee = GasPrice × GasUsage:
  - at price 1 = 38,400 base units = 0.000384 QWD;
  - at 15 (the website's max random) ≈ 0.00576 QWD;
  - at 100 = 0.0384 QWD.

  No hold fee: `HeldPoolOf` returns HeldNone for binds and reveals (transactionsDefinition/holdFee.go:28-30).
- Capacity: block ≤ `MaxTransactionsPerBlock` 5000 and ≤ `MaxGasUsagePerBlock` = 5000·30000 = 150M gas
  (common/const.go:39-41), so ≤ 3906 binds per block by gas. Pool: 50,000 (const.go:42). The bind store has no
  count cap; it is pruned at expiry (`PruneRecoveryBinds`, account/recovery.go:191-203).
- For comparison:
  - an opening commitment registration with a Falcon-padded-512 key (897 B) and 40 B of OptData costs
    (937·100) + 30000 = **123,700 gas**;
  - an address reveal (OptData 40 + 21 + 901 + 670 = 1632 B, plus an 897 B new key) costs about
    **282,900 gas**. recoverKey sends it at gas price 100 by default (common/recovery.go:32), about 0.283 QWD.
- **If every new account needed a sponsor bind before opening**: 38,400 gas per bind, paid by a covered
  sponsor, plus a 360-block (~1 h) wait before the reveal/opening can apply, and the bind must not expire
  (120960 blocks).

---------------------------------------------------------------------------------------------------
## B. Key lists and takeover (KEYS-01, KEYS-09)

### B7. Data model

- **Key record**: prefix `PM` (`PubKeyMarshalDBPrefix`, common/const.go:210) + derived address. The value is
  the JSON `common.PubKey` {bytes, Address, MainAddress, Primary}. It is written by `blocks.StorePubKey`
  (processPubKey.go:72-95) and read by `pubkeys.LoadPubKey` (pubkeys/pubKeyHelper.go:143-201, cached).
  `PK` (`PubKeyDBPrefix`, const.go:209) is **not used** (only commented code at processPubKey.go:80, :210).
  CLAUDE.md's "PK (public keys)" is out of date.
- **Per-identity list**: `BK` (`PubKeyBytesMerkleTrieDBPrefix`, const.go:222) + mainAddress, holding the
  concatenated 21-byte addresses (flag ‖ H160). `MK` holds the merkle nodes and `RK` the root
  (pubKeysTrie.go:150-184). `LoadAddresses` (pubKeysTrie.go:186-204) is RAW: every entry in list order,
  voided ones included. There is **one record per key address, not per (identity, key)**.
- **Registration record**: `PR` + derived address = height(8) [+ 1 byte 1 = voidable]
  (pubkeys/registryHeight.go:30-78). It is per key address, so a takeover's write is visible from every list
  holding that address.
- **Journal**: `PJ` + height(8) + derived(20) → mainAddress(20) [‖ replaced PR record]. A takeover entry is
  main(20) ‖ 0xFF ‖ prevMain(20) ‖ prevRec (processPubKey.go:383-436).
- **Scheme breaks**: `PB` (registryHeight.go:88-133). **Retired schemes**: `PS` (:135-209).
- Readers:
  - `RegisteredAsOf(derived, asOf)` (:244-250): PR height ≤ asOf and not voided.
  - `LoadAddressesAsOf(main, asOf)` (:272-287): the raw list filtered by RegisteredAsOf. **No MainAddress
    check.** "key not found" when empty.
  - `LoadPubKeyAsOf(a, asOf)` (:291-296): RegisteredAsOf + LoadPubKey.
  - `LoadPubKeyWithPrimaryAsOf` (:300-311) and `LoadPubKeyWithPrimaryOfLengthAsOf` (:315-334): the
    **newest** (last in list) entry of the slot (and length).
  - `HasKeySurvivingBreakAt(main, primary, len, asOf, breakHeight)` (:339-353): some in-force key of that
    slot and length that is non-voidable or registered outside [break-maturity, break].
  - `HasOperatorKeysAsOf` (:358-372).
  - `SecondFactorKeysAsOf` (:379-398): in force, in the slot and length, and non-voidable or at least
    `SecondFactorKeyAgeBlocks` (60480) old.
  - `IsRegisteredUnder(main, derived)` (:255-266) uses RAW LoadAddresses: voided entries count, no MainAddress
    check.
- `VoidedAsOf(derived, asOf)` (:230-233): voidable and some break b with regH ≤ b < regH + 60480 and b ≤ asOf
  (`voidedBy` :217-224). `SurvivesBreakAt` (:237-240).
- **What a takeover writes** (`registerPubKey`, processPubKey.go:346-378). It happens when the key is not in the
  new identity's list, its record names another identity, and the registration is non-voidable (deriving key,
  recovery or address reveal, or committed spare).
  - It writes the record with MainAddress = new identity (StorePubKey), appends to the new list, and writes PR
    = (height, **voidable=false**), overwriting the old PR record. It then journals a takeover entry with the
    old PR record.
  - **The previous identity's list is not touched.** The key stays in prevMain's BK list. Because PR is per
    key, that stale entry is now non-voidable with the new height.
  - `undoPubKeyTakeover` (:398-413) removes the key from the NEW list, restores the record's MainAddress =
    prevMain and the old PR record (or deletes PR). The previous list was never changed, so it is consistent
    after undo.
- **Re-registration through the stale entry.** Because the stale entry remains, `IsRegisteredUnder(prevMain,
  key)` stays true. A later registration of that key naming prevMain goes down the `held` branch (:337-343):
  StorePubKey rewrites the record's MainAddress back to prevMain with **no journal entry, no takeover
  handling and no PR update**. Verify refuses this as "foreign" for a vouched registration (:873-879). It is
  reachable through a self-signed non-voidable path, e.g. prevMain committing to the key's address and
  registering it as its committed spare. A rewind of that block would not restore the binding.

### B8. Readers that join a list with key records without checking MainAddress, and the consensus decisions on them

None of the pubkeys readers above compares `LoadPubKey(a).MainAddress` with the list owner. Consensus uses:
- Signing key for a tx without an enclosed key: `LoadPubKeyWithPrimaryOfLengthAsOf` / `...PrimaryAsOf`
  (transaction.go:709, :718).
- Authorising key on the vouched path (:865), and the signer when the enclosed key has a different length
  (:985).
- Block header signer (blocks/baseBlock.go:238, :243).
- Oracle proofs and attestations (VerifyNonceAsOf, same `verify`).
- Max keys per identity: Verify `LoadAddressesAsOf` length (:818); `CheckBlockTransfers` IsRegisteredUnder +
  LoadAddressesAsOf (processBlock.go:587-605); apply-time cap in `StorePubKeyInPatriciaTrie` counts
  RegisteredAsOf over the raw list (processPubKey.go:180-189).
- Operator staking needs both keys: `HasOperatorKeysAsOf` in Verify (:529) and in application
  (processTransaction.go:638). Spare cover: `hasSpareCover` → HasOperatorKeysAsOf (recovery.go:396).
- `checkPauseLeavesRegisteredKey`: HasKeySurvivingBreakAt (processBlock.go:335); un-pause producer
  LoadPubKeyWithPrimaryOfLengthAsOf (:318).
- `checkUnpauseKeyQuorum` via `operatorHasKeyAsOf` (encryptionVote.go:264-269).
- Second factor: `SecondFactorKeysAsOf` in `proofCounts` (oracleProofs.go:248).
- `opensAccount` (blocks/recovery.go:127) and `AddressOpeningRefusal` (transactionsDefinition/recovery.go:376).
- `registerPubKey` held check (processPubKey.go:335) and `removeFromKeyList` (raw).

Node-local, not consensus: `services.SigningSlot` (services/signingSlot.go:47-58) and `ownKeyRegistered`
(nonceService/serviceNonce.go:532-545) compare key bytes but not MainAddress. `intrinsicVerifyFailure`
(transactionServices/intrinsic.go:55-62). RPC PUBA (rpc/server/server.go:1427-1446).

**Two concrete consequences of a stale entry.**
- **Laundering voidability.** A forger of the live primary vouches its own key X into victim V's list
  (voidable, forged V signature). X is unregistered elsewhere, so Verify allows it. The forger then opens its
  own identity F = H160(X) with X. That is the bootstrap path: `foreign` is true but the bootstrap branch does
  not refuse it (:913-918), and the registration is non-voidable because pk.Address == sender. This is a
  takeover: X's PR record becomes non-voidable. X stays in V's list, still served by every V reader, now
  surviving a break, and counting at once as V's second factor.
- **Shadowing.** The newest-first scan means a stale entry appended after the owner's own key of the same slot
  and length shadows it. Only that one key is tried, so the owner's own signatures stop verifying.

### B9. Foreign keys in Verify and registerPubKey; OptData constraints per registration kind

- Verify: `foreign` = the record as of asOf names another identity (transaction.go:806-812).
  - Vouched path with foreign: refused, "can take it only by signing with it" (:873-879).
  - Committed spare with foreign: allowed, but without the pause exemption (:832-845).
  - Bootstrap (deriving key) with foreign: allowed, no exemption.
  - Self-registration exemption: requires !foreign (:965).
  - Recovery reveal: a foreign key does not block (recovery.go:206-212).
- `registerPubKey` same-block case: a voidable registration of a key whose record names another identity is
  dropped silently. The tx stays in the block and its fee is paid; it is logged only (processPubKey.go:354-360).
  There is no block-check refusal.
- OptData per registration kind:
  - **Pure registration** (`pureShape`, transaction.go:1070-1075): OptData MUST be empty, Recipient ==
    Sender, Amount 0, no lock, escrow, multisig or MultiSignTx. Both pause exemptions and the committed-spare
    path require it (:832, :965).
  - **Commitment registration**: OptData exactly 20 or 40 bytes (recovery.go:40-42).
  - **Recovery reveal**: exactly 52 bytes (:104-111). **Address reveal**: exact LB format, no trailing bytes
    (:442-471).
  - **Any other transaction may carry a key** if the sender has spare cover. Nothing requires a registration
    shape for the vouched path (:846-919); `ProcessBlockPubKey` registers the key of every tx with a non-empty
    Pubkey (processPubKey.go:223-284). On such a tx OptData already has a meaning: EVM input for a
    non-delegated recipient (`runsEVM` :90-96; `isContractCallTx` blocks/evaluate.go:48-68), the operator
    flag for staking (:528), DEX data (:618-623).
  - A self-addressed tx with OptData is a contract call. So "relax pureShape to carry a PoP in OptData" would
    make a pure registration with a PoP an EVM call unless that case is special-cased. Places where a PoP could
    live without such a clash: the 20/40 commitment shape (extend it), a new reserved recipient like
    `RecoveryCommitAddress`, or the signed TxData fields of the key itself.

---------------------------------------------------------------------------------------------------
## C. Pause exemptions and breaks (KEYS-02, KEYS-13)

### C10. Self-registration pause exemption

Code: transaction.go:951-972 (comment at :951-964, code at :965-972).

```go
if !resolvedFromRegistry && !foreign && tx.isPureRegistration() && primary == pkPrimary &&
    bytes.Equal(pkAddr.GetBytes(), senderAddr.GetBytes()) {
    if primary { effPaused = false } else { effPaused2 = false }
}
```

It lets through a pure registration (empty OptData, Recipient == Sender, Amount 0, no policy) that encloses the
key deriving the sender. The signature flag is in the key's slot. The key is not registered as of asOf (under
the sender, and not under anyone else: !foreign). It is NOT conditioned on "the identity has no key". Two
shapes pass:
- **(i) Identity with no key registered in the signing slot** (bootstrap branch). The signature is verified
  against the enclosed key, with the pause cleared. This is the incident 2026-09-08 case: a front end (Qt)
  sends it under pause.
- **(ii) Identity that already holds a registered key K in the same slot and length** (authorised branch,
  :863-871, which sets pkb = K), whose deriving key D is not registered. Example: an account opened by address
  reveal, whose OldPub = D was published in that reveal. The signature is verified **against K with the pause
  cleared**. The comment "No pause exemption on this path" (:880-893) is contradicted by this later block:
  a forger of the paused scheme can forge K's signature to register D, non-voidable (pk.Address == sender,
  processPubKey.go:302).

The address-opening path covers (i) only partly. It applies only with no in-force key and no commitments. It
registers a NEW key chosen in the payload (it may equal D), not just D. It requires a covered sponsor's bind
and the 360-block delay, and the identity's account must exist to pay the reveal. It does not cover (ii),
because AddressOpeningRefusal refuses any registered key.

### C11. Break and scheme-change checks

- `schemeBroken(new, last)` (blocks/recovery.go:224-247): true if slot 1 changes to the same name with paused
  && !cur.paused (a **pause of the live primary**), or if **slot 2's name changes** (a spare replacement), or
  if either config is unreadable. Not a break: replacing an already-paused primary, an un-pause.
- `applyRecoveryMaintenance` (:145-162) on a break: `RecordSchemeBreak(h)`, `VoidPendingRecoveryCommits(h)`,
  `voidHeldCommitmentRegistrations(h)`.
- **Voiding is scheme-agnostic.** Every voidable key, in EITHER slot, registered within [b-60479, b] is voided
  (`voidedBy`, registryHeight.go:217-224). Not only keys vouched by, or of, the broken scheme.
- `keyRegistrationVoidable` (processPubKey.go:300-309): non-voidable = deriving key, recovery or address
  reveal, committed spare (in force at height-1). Everything else, including every vouched registration, is
  voidable. Genesis keys have no PR record, so height 0 and never voidable (registryHeight.go:72-86).
- `checkEncryptionChangeShape` (encryptionVote.go:127-171): a replacement requires the current slot paused
  and the new config paused. The spare's pause is DERIVED (= !primary.paused; `GetSigNames`
  processEncryption.go:92-111, `parentSlotConfig` encryptionVote.go:98-111), so **a spare replacement can only
  happen while the primary is live**.
- `voteThresholdMet` (:86-94): a pause of the live scheme needs ≥ 1/3 of eligible stake; everything else
  needs ≥ 2/3.
- `checkPauseLeavesRegisteredKey(new, last, slot, primary)` (processBlock.go:295-341). It is called from
  `CheckBaseBlock` for each changed slot (:279-291) and by producers through `EncryptionChangeRefusal`
  (encryptionVote.go:330):
  - un-pause: the producer (OperatorAccount) must have `LoadPubKeyWithPrimaryOfLengthAsOf(op, slot,
    next.len, parent)` (:316-323). This is a plain in-force check, not a "surviving" one;
  - pause of the live primary: the producer must have `HasKeySurvivingBreakAt(op, other slot,
    becomesActive.len, parent, newHeight)` (:325-339);
  - **anything else (replacement of either slot) returns nil**: no key check at all.
- `checkUnpauseKeyQuorum` (encryptionVote.go:219-250): only for an un-pause. Operators of eligible delegated
  accounts holding ≥ 2/3 of `GetStakedInEligibleDelegatedAccounts` must have a key of the un-paused scheme
  in force as of the parent (`operatorHasKeyAsOf` :264-269). It does **not** use HasKeySurvivingBreakAt.
- `VerifyEncryptionVotes` (:279-301) = votes + unpause quorum. `EncryptionChangeAuthorised` /
  `EncryptionChangeRefusal` (:307-341) = shape + producer key check + votes + unpause quorum.
- `HasKeySurvivingBreakAt` exists (pubkeys/registryHeight.go:339-353). Its only caller is
  checkPauseLeavesRegisteredKey (processBlock.go:335).

### C12. Who stops signing; can the chain halt

Signing needs an in-force key of the live slot:
- header: baseBlock.go:229-247, keys as of the parent with voided keys excluded;
- nonces: same `verify`;
- the node's own gate: `SigningSlot` (services/signingSlot.go:31-62).

**(i) Pause of the live primary at block B.**
- The spare becomes active. Every validator whose spare (secondary) key is voidable and was registered in
  [B-60479, B] loses it from B on, i.e. a spare vouched by the primary's signature within a week.
- Those survive: genesis `operator_pub_key_2`/`pub_key_2` (no PR), committed-spare registrations, spares
  registered earlier than the window.
- Recently vouched primary keys are voided too, but they are paused anyway.
- Only the PRODUCER of B is required to keep a surviving spare (processBlock.go:335). So the chain does not
  halt at B itself: at least that producer can sign B+1, if it stays eligible. But production may collapse to
  the validators with surviving spares.
- After B, no new spare can be registered by a vouched path except with a registered live spare. The paused
  primary vouches for nothing (:880-893). The escape routes are a committed-spare registration (needs
  SpareCommit in force) or a recovery reveal (needs a recovery commitment + bind + 360 blocks).

**(ii) Replacement of the spare at block B (possible only while the primary is live).**
- Every voidable key registered in [B-60479, B] is voided, in both slots. The case that matters: validators'
  **live PRIMARY keys** registered by a spare signature within the week, which is exactly how a new primary
  key is introduced after a primary replacement (it arrives paused; the spare vouches for it). Also primary
  keys rotated by vouching.
- No check runs on a spare replacement (processBlock.go:325-327 returns nil for it).
- If every eligible producer's current primary key is such a key, no header for B+1 can verify (its operator
  key as of B is voided) and no producer's `SigningSlot` is usable. **The chain halts.** No transaction can
  then be included to repair it: re-registration, recovery and committed spare all need a block. The new spare
  scheme has no keys yet at B.
- Same for an un-pause of a replaced primary followed by a spare replacement within 60480 blocks. The
  un-pause quorum counted those voidable primary keys as present (operatorHasKeyAsOf), with no surviving
  check.

---------------------------------------------------------------------------------------------------
## D. Tests and helpers

**blocks**
- `blocks/stage_b_tx_test.go`: `stageBKey`, `registeredStageBKey` (both keys, spare at height 0),
  `primaryOnlyStageBKey`, `sign` / `signNonce`, `verifyNow`.
- `blocks/paused_scheme_registration_test.go`: `secondaryKey`, `enclosed(t, k, identity, primary)`,
  `pureRegistration`, `signIn` / `signInAs`, `registerKey` (= registerPubKeyAtHeight(pk, 0), non-voidable).
  Tests: TestPausedPrimaryCannotAttachAForeignSpare, TestPausedPrimaryStillBootstrapsAnUnpublishedKey
  (the exemption), TestSpareAuthorisesReplacementPrimary, and others.
- `blocks/key_void_test.go`: `applyRegistration(t, tx, h)` (ProcessBlockPubKey on a one-tx block),
  `pausePrimaryAt(t, h)` (applyRecoveryMaintenance with a pausing header), `secondaryAsOf`, `plantedSpare`.
  Tests: TestKeyPlantedBeforeAPauseIsVoidedByIt, TestCommittedSpareSurvivesABreak,
  TestRewindBelowTheBreakRestoresTheKey, TestVoidedKeyCanBeRegisteredAgain,
  TestVoidedKeysDoNotCountAgainstTheKeyLimit, TestPauseProducerNeedsAKeyThePauseDoesNotVoid,
  TestHeaderIsVerifiedAgainstKeysAsOfItsParent.
- `blocks/audit_2026_11_12_round2_test.go`: `registrationAt`, `unregisteredPrimary`,
  TestSquattedKeyStillRegistersForItsOwner (a takeover; it does not assert removal from the squatter's list),
  TestKeyBoundToItsOwnerCannotBeRebound, TestKeyLimitIsEnforcedBeforeApply, `parentWithPrimaryPaused`.
- `blocks/recovery_test.go`: `freshPrimaryKey`, `newRecoveryFixture` / `bindFor` / `reveal`,
  `commitmentRegistration(t, owner, spare, &c, nonce)`, `withAccountPolicy`, `freshPolicyPools`,
  `spareCommitAt`, `newAddressOpening` / `oldSignature` / `bind` / `reveal`, `bindTx`, `openingWithScheme`.
  Tests: TestOpeningCommitmentsApplyWithoutCreatingAccounts, TestFirstCommitmentsOfAPublishedKeyMature,
  TestAddressReveal*, TestMaintenanceVoidsPendingOnlyOnBreakage, TestBreakVoids*,
  TestBlockWithTwoRevealsOfOneIdentityIsRefusedByTheCheck.
- `blocks/unpause_gate_test.go`: `gateFakes` (stake/operator/hasKey fakes for checkUnpauseKeyQuorum); the
  TestUnpause* tests.
- `blocks/encryption_vote_test.go`: `encCfg`, `falcon512(t, paused)`, `mayo5`.
- `blocks/oracleProofsSigNames_test.go`: `blockWithEnc(h, enc1, enc2)`, `encConfigBytes`.
- `blocks/second_signature_test.go`: `pricedNonce`, `signSecond`, `votedNonce`, `blockWithProofs`.
- `blocks/s306_historical_registry_test.go`: `withTempRegistry`, `testIdentity`, `testKey`.
- `blocks/qwid07_annex_pubkey_rewind_test.go`: `registerTestKey`, rewind/journal tests.
- `blocks/s306_verify_all_test.go`: `signedTx`, `fund`.
- `blocks/balanceTiming_test.go`: `withBalanceTestDB`, `testAddress`.
- Also: `blocks/h1_parent_registry_test.go`, `blocks/h1b_producer_filter_test.go`,
  `blocks/audit_1205_state01_test.go`, `blocks/audit_1205_keys12_test.go`.

**transactionsDefinition**
- `transactionsDefinition/keyBootstrap_test.go`: `addr`, TestBootstrapRequiresTheKeyToDeriveTheIdentity,
  TestKeyMustNameItsSender.
- `transactionsDefinition/recovery_test.go`: `regTx`, `commitTx`, shape tests.

**Front ends and other packages**
- `cmd/website/handlers/account_open_test.go`: `newOpeningTestWallet`, TestOpeningRegistration*,
  TestAccountNeedsOpening.
- `cmd/webui/handlers/opening_derivation_test.go`, `cmd/gui/qtwidgets/opening_derivation_test.go`.
- `wallet/recovery_test.go`, `common/recovery_test.go`, `recoveryplan/main_test.go`.
- `services/transactionServices/m1_admission_test.go` (pool admission), `transactionsPool/revealProtection`
  tests.

---------------------------------------------------------------------------------------------------
## Where the verification notes are wrong or incomplete

1. **Line numbers moved** (stage 2A). Exemption: transaction.go:965-972 (not 906-913). Foreign-vouched refusal:
   :873-879 (not 815-822). checkPauseLeavesRegisteredKey: processBlock.go:295-341 (not 291-325).
   SecondFactorKeysAsOf: registryHeight.go:379-398. voidedBy/VoidedAsOf: :217-233.
2. **KEYS-03 is incomplete.** The second opening is not lost: it is stored as a PENDING change and, if
   untouched, **replaces the first after 60480 blocks** (SetCommitments, account/recovery.go:68-75).
   - Two openings in one block are not refused anywhere (pool, filter, block check). The order is the
     producer's price order.
   - The winner's immediate SpareCommit enables a committed-spare registration at once (pause-exempt,
     non-voidable). The attacker's "window" is therefore one block, not the time until a pause.
   - The "cheaper partial (neither applies at once within W)" would need state to remember past openings: today
     `opensAccount` reads only the parent's key list and SetCommitments only `HasCommitments`.
   - Note: an existing two-step opening already exists. It is the address-opening path (bind + reveal),
     costing a sponsor bind plus 360 blocks.
3. **KEYS-02 is understated.** The exemption also fires on the AUTHORISED path, where the identity already
   holds a registered key K of the paused slot and the deriving key D is unregistered (e.g. after an address
   opening, which publishes D). The signature is then checked against K with the pause cleared, contradicting
   the "No pause exemption on this path" comment at :880-893.
   - "Address opening already covers it" holds only for identities with no in-force key and no commitments,
     and needs a covered third-party bind plus 360 blocks.
   - Qt (via `wallet.SendRefusal` firstKey, dualKey.go:148) relies on the exemption today; webui and website
     refuse that case.
4. **KEYS-01: one more effect.**
   - The stale entry left in prevMain's list makes `IsRegisteredUnder(prevMain, key)` true. A later
     registration by prevMain goes down `registerPubKey`'s `held` branch and rebinds the record without a
     takeover journal (processPubKey.go:337-343). The proposed reader filter alone does not fix that writer;
     the held check must also compare the record's MainAddress.
   - Also, PR (voidability) is per key address, so the takeover makes the stale entry non-voidable
     (voidability laundering, B8).
   - Not all readers are in pubkeys: SigningSlot, ownKeyRegistered, intrinsic.go, RPC PUBA and
     StorePubKeyInPatriciaTrie's cap also iterate raw lists.
5. **KEYS-09.**
   - "Relax pureShape" is not enough. Vouched registrations can ride on ANY transaction (no shape required,
     transaction.go:846-919; ProcessBlockPubKey registers every enclosed key).
   - pureShape is also the gate of both pause exemptions and the committed-spare path.
   - A self-addressed tx with OptData is an EVM call (`runsEVM`, `isContractCallTx`). A PoP in OptData needs a
     carrier where OptData is not EVM input (commitment shape, a new reserved recipient).
6. **KEYS-13.**
   - "checkPauseLeavesRegisteredKey checks only the producer, and only on a pause": it also checks the producer
     on an UN-PAUSE, with a plain in-force key, not a surviving one.
   - "the checkUnpauseKeyQuorum pattern (2/3 ... HasKeySurvivingBreakAt)" does not exist as such:
     checkUnpauseKeyQuorum uses plain `LoadPubKeyWithPrimaryOfLengthAsOf`. HasKeySurvivingBreakAt is used only
     for the pausing producer.
   - Voiding is slot-agnostic, which is what makes a spare replacement void live PRIMARY keys.
   - A spare replacement can only happen while the primary is live, because the spare's pause is derived.
   - "KEYS-01 is today's only escape": I found no way a takeover helps a validator whose live key was voided.
     After a halt no transaction can be included at all. Before the break, the real escapes are non-voidable
     keys: genesis, committed spare, recovery reveal, deriving key, or keys older than 60480 blocks. Treat that
     sentence as unverified.
7. **CLAUDE.md drift.** Key records live under `PM`, not `PK` (PK is unused). Lists are under `BK`/`MK`/`RK`.
