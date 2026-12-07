# Stage 2B builder check: design vs code

Design: `docs/superpowers/specs/2026-12-06-stage2b-keys-design.md` (untracked, worktree `audit-stage2`, HEAD ef860a3).
Every file:line below is at that HEAD. "Recon" = `/tmp/claude-1000/s/643660593165/scratchpad/stage2b-recon.md`.

Most important first, within each part.

---------------------------------------------------------------------------------------------------
## A. Questions to answer before planning (ranked)

**A1. Escrow and multisig accounts: is an opening, or a vouched registration, held? When does its key register?**
- Today a commitment registration from an escrow or multisig account goes to the held pool (`blocks/recovery.go:102-112`). It settles with `opening=false` (`processTransaction.go:1098-1101`, `:1201-1204`), so its commitments come out PENDING.
- A break voids it while it is held (`voidHeldCommitmentRegistrations`, `blocks/recovery.go:172-198`).
- Meanwhile its key is registered when the block is INCLUDED. `ProcessBlockPubKey` registers every key-carrying tx of the block, held or not (`blocks/processPubKey.go:222-286`).
- Unopened escrow and multisig accounts do exist: genesis transactions can set `escrow_transactions_delay` and `multi_sign_*` on a recipient (`genesis/genesis.go:33-44`, `:400-410`).
- Policy is one-way (`account/baseAccount.go:61-68`).
- A vouched registration to `KeyRegisterAddress` from such an account is held too. `HeldPoolOf` (`transactionsDefinition/holdFee.go:28-61`) exempts only binds and reveals by name, and adding the address to `IsRecoveryAddress` does not change that. So it would pay a hold fee and still register X at inclusion.
- Why it matters: section 2's "SpareCommit = P in force at once" fails for these accounts, and a break can then clear the address-proven spare. Section 3's voidability and "one registration per key per block" also have to say whether registration happens at inclusion or at settlement.
- Decide: (a) openings and vouched registrations are never held (like binds and reveals); or (b) held, and the key registers at settlement. Either choice changes `HeldPoolOf`, `processRecoveryTransaction`, `ProcessBlockPubKey` and the hold-fee rule.

**A2. What does a genesis transaction's `pub_key` mean, and what may it register?**
- `GenesisTransaction` writes a `PM` record for `pub_key` naming the RECIPIENT. It adds no list entry and no `PR` record (`genesis/genesis.go:366-381`).
- In the shipped configs this key is often not the recipient's:
  - `genesis_2node.json` / `genesis_3nodes.json`: the tx `pub_key` is the OPERATOR's key (H160 = f9a3b2f9ef) while the account is 2f2a…/70a5…;
  - `genesis_test_fusion.json`: recipient d50050262a carries the key of cdd14f3872.
  So genesis silently rebinds a key record to the recipient. In 2node/3nodes it is only undone because the staking loop re-stores the operator key afterwards (`:224-258`).
- Section 7 ("every identity genesis registers a key for is derived from its two public keys") has no second key here: `GenesisTransactions` has one `pub_key` and no `pub_key_2`.
- Section 4's invariant and "K is bound to no identity" need a definition for these records. A record that names the recipient with no list entry makes `LoadPubKeyAsOf` succeed (no `PR` = height 0, `pubkeys/registryHeight.go:72-86`), so `verify` treats the key as resolved (`transaction.go:806-810`).
- Options: (a) drop the record entirely (the genesis tx carries no key in `TxData` anyway, `:397-407`); (b) give genesis txs `pub_key_2` and check `account == IdentityAddress`.
- New Genesis fields need `omitempty` or the pinned digest test breaks (`genesis/chainTag_test.go:55-58`).

**A3. How does a phrase wallet RESTORE find its `IdentityKeys` after a scheme replacement, without a node?**
- Keys derive from seed + scheme name (`DeriveKeySeed(seed, sigName, primary)`, `wallet/wallet.go:473`). Restore derives with the wallet's CURRENT names and sets `MainAddress = Account1.Address` (`wallet.go:719-749`, `:732`).
- If either scheme was replaced since creation, the creation key ids are not the restored keys, so `IdentityAddress` comes out different.
- Today the CLI generator guesses candidates and asks the node (`restoreIdentity`, `cmd/generateNewWallet/main.go:240-275`; `knownOnChain` via PUBA). That fails for a funded identity that never opened (no keys on chain).
- With the pair address the search grows to every (slot-1 scheme × slot-2 scheme) pair the chain ever used: the genesis defaults plus `PS` retired names, which no RPC serves today.
- This collides with the anti-goal "no state a wallet must fetch from a node to know its own address". Decide: persist the creation scheme names in some recoverable form, accept a candidate search against the node, or accept that restore needs the creation schemes.

**A4. What exactly does "bound" mean?**
"K is bound to no identity" (section 2) and "any unbound key X" (section 3) against "a voided key of the sender is registered again as today" (section 4). Today's readers disagree:
- `LoadPubKeyAsOf` hides voided keys (`registryHeight.go:291-296`);
- `IsRegisteredUnder` is raw (`:255-266`);
- `LoadPubKey` ignores `PR` (`pubKeyHelper.go:143-201`).

Spell out whether "bound" means "a `PM` record exists", "a record naming another identity", or "a non-voided record". Also say which shape re-registers a voided key of the sender (vouched? only with a PoP?). The answer decides how A2's records and voided keys behave.

**A5. Should a block that pauses the primary AND replaces the spare be valid?** It halts the chain today and under the design (B5.1).

**A6. Should `IsKeyRegistration` (the spare-rule exemption, `transaction.go:542`, `:1090-1092`) include the vouched shape?**
- Identities with a key and no spare cover can exist. Example: an address reveal with a zero `spare`. Nothing refuses it: `ParseAddressReveal` / `verifyRecoveryReveal` have no non-zero check (`transactionsDefinition/recovery.go:154-186`, `:451-471`), and `SetCommitments` treats zero as "unchanged".
- Today such an identity adds its second key with a pure registration. Under the design the pure shape is only for the committed spare, so it would be stuck unless the vouched shape passes the spare rule.

**A7. Is a bad proof of possession an intrinsic failure (penalised)?** It depends only on the transaction bytes and the tag, like a bad signature. `intrinsicVerifyFailure` (`services/transactionServices/intrinsic.go:37-91`) would not count it unless it is extended.

---------------------------------------------------------------------------------------------------
## B. Defects

### B1. "A transaction with a non-empty Pubkey is valid only as one of five shapes"

Genesis:
- Genesis transactions carry no key in `TxData` (`genesis/genesis.go:397-407`), and `VerifyGenesis` verifies against the operator's registry key. So the rule does not touch them.
- The key side effect of `GenesisTransaction` (A2) is the real conflict.
- Validator nonces carry none (`nonceShapeError`, `transaction.go:1027-1030`; `serviceNonce.go:187-192` must keep it empty).

Production flows that build key-carrying transactions of another shape, all of which the rule breaks:
- **web UI `SendTransaction`**: "Include Public Key" on ANY send, with amount, OptData or a lock. It is rewritten into a commitment registration only for an amount-0, data-0 send to self with no commitments yet (`cmd/webui/handlers/handlers.go:662-697`). Otherwise it is a vouched registration riding a transfer. `planRegistration` (`:1528-1590`) also builds pure registrations of the spare signed by the primary (vouched) and pure self-registrations under a pause.
- **Qt send**: `cmd/gui/qtwidgets/send.go:240-262`, same pattern.
- **Qt staking**: `cmd/gui/qtwidgets/staking.go:166-185`. The "Include pubkey" checkbox puts the key on a stake transaction whose OptData is the operator flag.
- **Qt escrow/multisig policy**: `cmd/gui/qtwidgets/escrow.go:56-63`, `:118-125`. Optional key on the policy transaction (Recipient = self, policy fields).
- **Website**: only the opening carries a key (`account_open.go:76-90`). Staking, token and transfer handlers send `pk := common.PubKey{}` (`staking_handlers.go:109`, `token_handlers.go:163`, `transaction_handlers.go:299`). Their handlers already route "Include public key" to `ensureAccountOpen` (`transaction_handlers.go:237-251`). So the website needs only the new opening shape.
- **`cmd/sendingTransaction`**: no key (`main.go:98`). **saleBot**: no key (`qwid.go:205`). It only needs `KeyRegisterAddress` refused as a recipient (`qwid.go:133` already uses `IsRecoveryAddress`).
- **`recoverKey` / `recoveryplan`**: reveals only (`cmd/recoverKey/main.go:219`), which the rule allows.
- The design's front-end list (section 8) does not name Qt staking or Qt escrow, nor `cmd/resetWallet` (B7).

Does a commitment change really always enclose an already-registered key today?
- Not by rule. `verifyCommitmentShape` only requires SOME key (`transactionsDefinition/recovery.go:35-47`). An unregistered non-deriving key passes through the vouched branch (`transaction.go:846-919`) and is registered together with the commitments.
- In practice no front end builds a commitment change: `OpeningCommitments` returns ok=false once commitments exist (`wallet/recovery.go:93-96`). The test helper uses the owner's deriving key (`blocks/recovery_test.go:389-400`).
- So the new requirement removes nothing anyone uses. But no front end can then RESTORE a recovery commitment after a break voids it (B3.3).

### B2. "Takeover is removed; a key id is bound to one identity forever"

- **No legitimate key move found.** Restore from phrase or file gives the same keys and the same identity. Website "released" accounts keep their own wallet, and a re-registration creates new keys (`auth.go:270-310`). The genesis operator spare equals the staking `pub_key_2` of the same identity. `resetWallet recreate` makes new keys (`cmd/resetWallet/main.go:318-332`). Rewind undoes registrations through the journal (`processPubKey.go:441-541`), which unbinds a key and is fine.
- **The one legitimate re-use is a voided key of the SAME identity.** `registerPubKey`'s `held` branch (`processPubKey.go:334-344`) handles it: a voided key gets a new `PR` record and a journal entry with the replaced record. Under the design `held` must also check that the record's `MainAddress` is the owner (recon B7). Otherwise the KEYS-01 stale-entry case stays reachable for genesis-tx records and for any list/record mismatch left by A2.
- **Per-identity cap.** Voided keys stay in the list forever. `StorePubKeyInPatriciaTrie` (`:180-189`) and `CheckBlockTransfers` (`processBlock.go:585-605`) count only in-force keys, so the cap still holds. But raw lists grow by up to 32 entries per break, and each registration rebuilds the whole trie. That is bounded, not a defect.
  - A forger of the live scheme can still fill a victim's 32 in-force slots with vouched keys before the pause. Until the pause the victim cannot register its committed spare: `verify` refuses at the cap for `!resolvedFromRegistry`, `transaction.go:816-824`.
- **Reveal trap.** Section 4 makes reveals refuse a new key bound elsewhere. Today `revealedKey` explicitly allows it (`transactionsDefinition/recovery.go:206-212`).
  - A reveal PUBLISHES S and the new key. If it does not apply in the block it was meant for, a forger of the new key's scheme can bind that key to its own identity with a forged PoP in an earlier block. The reveal then "can never apply" (`RevealCanNeverApply`, which prunes it), while S is public. A copier who bound S earlier (KEYS-12) then wins.
  - This needs the new key to be of the forged scheme. `recoveryplan.Make` normally picks the live slot (`recoveryplan/plan.go:62-69`), so the trap is narrow. Wallets should never reveal a key of a paused scheme.
- **`cmd/registerPubKey`** (operator repair tool) writes a record naming any identity and appends to that list without checking the previous binding (`cmd/registerPubKey/main.go:57-105`). It should refuse a key bound elsewhere, or it can break the invariant on a node's local DB.

### B3. Section 2 opening against `account.SetCommitments` / `promoteMatured` / `VoidPendingRecoveryCommits` / `hasSpareCover`

1. **Plain account: works with today's code** if application calls something like `SetCommitments(P, 0, h, opening=true)` and then sets `SparePendingCommit=P, RecoveryPendingCommit=C, RecoveryPendingHeight=h`.
   - A break promotes the matured pending pair or clears it (`account/recovery.go:115-132`); `SpareCommit` stays P.
   - `promoteMatured` writes P over P (`:44-56`).
   - `hasSpareCover` is true from `SpareCommit` (`transactionsDefinition/recovery.go:389-397`).
   - `isCommittedSpare` reads `EffectiveSpareCommit`, which is P (`account/recovery.go:28-33`).
   - Rewind restores the account snapshot. Fine.
   - Caveat: `SetCommitments(opening=true)` applies only if `!HasCommitments()` (`:68-72`). The new code must not reuse it unchanged with C in the same call, or C goes in force at once.
2. **Escrow/multisig: broken** (A1). The opening is held, settles with opening=false, so P is only pending. A break voids the held opening outright (`blocks/recovery.go:172-198`), so the address-proven spare is lost while K is already registered. The identity then has K, no commitments, and only the pending commitment-change path.
3. **Honest owner loses C silently.**
   - A break within a week of the opening voids C, and that is exactly when recovery is needed.
   - A forger of K's scheme, once K is public, can also forge a commitment change that replaces the pending C, which the pause then voids.
   - Either way the owner ends with no recovery commitment, and no wallet path re-sends one: `OpeningCommitments` returns ok=false once `SpareCommit` is set (`wallet/recovery.go:94-96`).
   - The design accepts the week of non-cover. It needs a wallet "re-commit recovery" path, and the front ends should warn.
4. **Two openings in one block** are a block error only if they carry the same key id (section 3). Openings with K and with P cannot both verify, because exactly one scheme is live (`processEncryption.go:92-111`). Fine.

### B4. Identity derivation and genesis (sections 1, 7, 8)

- **Where an identity is derived from a key today** (recon A3, confirmed):
  - `common.PubKeyToAddress` (`common/types.go:320-331`); `bootstrapBindsKey` (`transaction.go:1102-1104`); the self-registration exemption (`:965-972`);
  - `keyRegistrationVoidable` (`processPubKey.go:300-303`); `StorePubKeyInPatriciaTrie` first-key branch (`:139-152`); `ProcessBlockPubKey` defaulting `MainAddress := Address` (`:254-256`);
  - `verifyAddressOpening` (`transactionsDefinition/recovery.go:349-355`);
  - the wallet (`wallet.go:732`, `:1204-1208`; `recovery.go:128-178`);
  - website `auth.go:284`, `:304`, `:314`; webui `handlers.go:290`, `:309`, `:319`; generator `main.go:194`, `:261`, `:268`, `:273`;
  - **`cmd/resetWallet/main.go:296`, `:332`** (not in the design);
  - `recoveryplan/plan.go:88`, `:116` (via `MainAddress`);
  - genesis `genesis.go:125`, `:165`, `:184`, `:255`.
- `tcpip/handshake.go:80` node ids are H160(key) but never compared with on-chain identities. saleBot `CanSignWith` (`qwid.go:256-273`) compares key ids. Both are fine.
- **Genesis schema:**
  - The operator identity is DERIVED from `operator_pub_key` (`genesis.go:184`). No address is stated.
  - Staking entries state `account`, but nothing checks it against `pub_key`. Keys go under H160(`pub_key`) (`:224-258`), the stake under `account`. In every shipped config they happen to agree; checked by hashing.
  - Genesis transactions state `account` and carry an unrelated `pub_key` (A2).
  - `operator_pub_key_2` is set only in `genesis.json`. `genesis_qemu.json` has a staking entry without `pub_key_2` (cdd14f3872).
  - So "the second key becomes required" is new work for every config except `genesis.json`. The operator header OperatorAccount (`:313`) and `Load`'s operator match (`:619-638`, compares Account1's key prefix; `:330`, `:437` compare `MainAddress` to `addressOp1`) need the pair address.
- **Can genesis identities supply two keys?** Operator wallets and staking wallets have Account1 and Account2. Genesis transaction recipients need a new field (A2).
- **Is there a procedure?** No genesis-building tool. The node itself prints the needed signatures when run with the operator wallet: the header (`genesis.go:330-341`) and each genesis tx (`:437-447`).
  - It `Fatal`s at the FIRST failing signature, and the genesis txs are checked before the header. A config with k genesis txs therefore takes k+1 restarts, each on a fresh DB.
  - CLAUDE.md's ChainTag section documents only the header step. The genesis tx signatures cover `Sender = addressOp1`, so all of them change. The design promises "a documented, tested procedure"; a small signing tool would be the testable form.
- **How tests get a genesis.** None builds one from a config. `CreateBlockFromGenesis` and `GenesisTransaction` call `logger.Fatal` and cannot be unit-tested as they are. Genesis tests read configs only for parameters (`genesis/internal_tests_config_test.go`) or use the inline `pinnedGenesis()` (`genesis/chainTag_test.go:19-53`). The blocks tests seed the registry directly (`registerPubKeyAtHeight`, recon D). "Tests build their own genesis fixtures" therefore means refactoring genesis loading to return errors.

### B5. Section 5 (pauses, breaks, guard)

1. **The spare-replacement guard misses the combined block; the chain halts.**
   - `checkEncryptionChangeShape` judges each slot against the PARENT (`encryptionVote.go:127-171`). In the parent the primary is live, so the spare counts as paused (`parentSlotConfig`, `:98-111`) and a spare replacement passes.
   - The same header may pause the primary, which needs only 1/3 (`voteThresholdMet`, `:86-94`). Producers vote per slot independently (`services/blockCreation.go:318-333`).
   - After that block the spare's liveness is derived as `!primary.paused` (`processEncryption.go:92-111`), so the NEW spare scheme is the only live one, and no key of it exists.
   - The pause check counts the parent's spare scheme (`becomesActive := parentSlotConfig(lastBlock, !primary)`, `processBlock.go:325-339`). The design's guard checks slot-1 keys of the current primary. Both pass, and the chain halts.
   - "A spare replacement can only happen while the primary is live" is true only of the parent. Fix: refuse a block that changes both slots when one change is a pause, or judge the guard against the post-block config.
2. **Is the voucher's slot known where `keyRegistrationVoidable` runs?** Yes. It gets the whole tx (`processPubKey.go:276`, `:300`), and `sig[0]` is the slot (`transaction.go:680`). For the vouched shape the tx signature IS the voucher.
3. **Readers of the PR/PB formats.** All are inside `pubkeys/registryHeight.go`, apart from raw byte passing in `processPubKey.go`:
   - `RegistrationRecord`, `RestoreRegistrationRecord` and journal replay (`processPubKey.go:344`, `:363`, `:407`, `:476-480`) pass bytes through opaquely;
   - **`registration()` tests `b[8] == 1` (`registryHeight.go:72-77`)**, so a value 2 would read as NOT voidable;
   - `SecondFactorKeysAsOf` goes through `registration()` (`:379-398`);
   - `schemeBreaks()` requires `len % 8 == 0` (`:91-102`), and `RecordSchemeBreak` / `DropSchemeBreaksAbove` assume 8-byte entries.
   The key registry is not in the state root (`blocks/stateRoot.go:60-85` covers accounts, commitments and binds only), nor in account snapshots. `cmd/scanChain` reads none of it. So it is a local format change, with no migration since the genesis is new.
4. **C12(ii) halt (replace A → A', A' keys vouched by the spare, un-pause, spare replacement within the week).** The guard catches it: the A' keys carry flag 2 and do not survive a slot-2 break, so the vote is refused until they are a week old or re-registered non-voidably. But see C1: that wait is what lets a spare forger's keys outlive the break.

### B6. Section 3 proof of possession

- **Pause-independent verifiers:**
  - `verifyAddressOpening` uses `oqs.Signature.Init(scheme)` + `Verify` by NAME (`transactionsDefinition/recovery.go:359-369`);
  - `wallet.Verify(msg, sig, pk, sigName, sigName2, false, false)` (`wallet/wallet.go:1634-1700`) picks the scheme from `sig[0]` and the CURRENT slot names. It is what reveals use (`recovery.go:183`).
- X's slot comes from its length (`PubKey.Init`; `IsValidPubKeyLength`, `common/types.go:218-226`). The PoP's flag byte must equal X's slot.
- `IsValidPubKeyLength` also accepts the superseded scheme's length. A key of the SUPERSEDED scheme cannot be PoP-verified with `wallet.Verify`, and Falcon-512 vs Falcon-padded-512 share the key length (897), so length cannot pick the name. Decide: refuse PoP keys of a superseded scheme.
- **Gas** (`MinGasUsage` = 100·(|OptData| + |Pubkey|) + 30000, `transaction.go:62-70`; no EVM headroom for `IsRecoveryAddress` recipients, `:90-96`):

  | X | Pubkey | PoP | Gas |
  |---|---|---|---|
  | Falcon-padded-512 | 897 B | 667 B | 186,400 |
  | MAYO-2 | 4912 B | 187 B | 539,900 |
  | MAYO-5 | 5554 B | 965 B | 681,900 |

  All are far below `MaxGasUsage` 13.7M (`common/const.go:31`) and per-block 150M. `GasUsageEstimate` equals the floor once `KeyRegisterAddress` is in `IsRecoveryAddress`; `blocks/evaluate.go:55` and `:420` then treat it as non-EVM too.
- `processRecoveryTransaction` must handle the new recipient (`blocks/recovery.go:20-121`). Otherwise the tx falls through to a 0-amount transfer to the reserved address.

### B7. Wallet

- **Does the wallet keep keys of a replaced scheme?**
  - Phrase wallets do not store them: restore rebuilds the archive with the two current keys only (`wallet.go:735-744`). They are re-derived from seed + name on demand (`SignWithAddressKey`, `wallet/recovery.go:143-178`).
  - Phrase-less wallets never replace (`AddNewEncryptionToActiveWallet` refuses, `wallet.go:478-496`), and the archive keeps the creation keys (`:825-835`).
  - `SignWithAddressKey` matches `acc.Address == MainAddress` and must change to "key id ∈ IdentityKeys".
- **Where `MainAddress` is a key:**
  - Not a directory anywhere: the node wallet is `wallet<n>.json` (`cmd/generateNewWallet/main.go:276-280`), the website user directory is the normalised email (`email_verify.go:57-63`).
  - The website registry stores `Address` (`cmd/website/handlers/users.go:28`) and **pays the welcome QWD to that stored string** (`email_verify.go:347-352`). That happens on the e-mail link, which needs no login, so "refreshed at login" is too late: a legacy wallet whose user confirms before logging in is paid at the old H160 address, which no key can now open (lost coins plus faucet budget).
  - Public keys are stored unencrypted in the wallet JSON (`Account.PublicKey`), so the site can recompute every user's address at startup without passwords. Do that instead.
  - Other uses are runtime (sessions read `sess.Wallet.MainAddress`; `openingInFlight` is keyed by it, `account_open.go:119`, `:159`).
  - Web UI and Qt use `MainAddress` at runtime only.
- **Outside the wallet package, `MainAddress` is set from a key address in:** website `auth.go:284`, `:304`, `:314`; webui `handlers.go:290`, `:309`, `:319`; `cmd/resetWallet/main.go:296`, `:332`, `:337` (missing from section 8); `cmd/generateNewWallet/main.go:194`, `:261`, `:268`, `:273`.
  - Website and webui creation can leave Account1 EMPTY when the primary is paused (`auth.go:276-288`, `handlers.go:282-293`). `IdentityKeys` needs both keys, so the paused-primary branch must generate the key anyway, or creation must fail.

### B8. KEYS-04

- `proofCounts(tx, lastBlock)` (`blocks/oracleProofs.go:231-265`) is unexported. It needs a `Block` and reads `SecondFactorKeysAsOf(sender, …, lastBlock.Height)`. `nonceService` has the tip hash at admission (`replay.go:132-139`, `onmessage.go:138`), and the nonce must be built on the tip. So export it and load the tip block.
- The stores to make replaceable:
  - `seenSenders` (`replay.go:54-88`, `acceptNonceFrom`). `seenNonces` is keyed by hash, so it is fine.
  - `oracles.SaveOracleProof` (`onmessage.go:435`).
  - `oracles.SaveAttestation` (`onmessage.go:157`).
- Own nonces stay exempt (`replay.go:69-71`).
- B5.3's flag change goes through `registration()`, so `SecondFactorKeysAsOf` must treat 1 and 2 alike.

### B9. Stage 1/2A code that assumes address == H160(key) or takeover

- `revealedKey` lets a reveal through when its key is bound elsewhere (`transactionsDefinition/recovery.go:206-212`). `RevealBindHeight` / `RevealCanNeverApply` / `PruneDeadReveals` / pool protection (`transactionsPool/revealProtection.go:37`) inherit that. Under section 4 such a reveal can never apply and is pruned, which is consistent once `revealedKey` changes.
- `verifyAddressOpening`'s `H160(OldPub) == sender` (`:349-355`) must take the partner. `AddressOpenMessage` and `AddressOpenPayload` need no partner: the partner is fixed by the address.
- `AddressOpeningRefusal`, `addressRevealStale`, `withoutRevealsOfRegistrants` and `checkOneRevealPerIdentity` (`processTransaction.go:311-349`, `processBlock.go:349-362`) do not depend on derivation.
- `intrinsicVerifyFailure` (`intrinsic.go:37-91`): an opening verifies against the enclosed key and a vouched registration against the registered key, so both are fine. The PoP is not covered (A7).
- `docs/chain-tag-vectors.md` and `genesis.TestChainTagVectorsDocumentMatchesCode`: the address-opening vector changes with section 6.
- `common/sigguard_test.go` must accept the new PoP Sign/Verify.
- `cmd/scanChain` reads no key state.
- Takeover is referenced only in `blocks/processPubKey.go`, plus a comment at `transaction.go:928`.

---------------------------------------------------------------------------------------------------
## C. Residual attacks with the design as written

**C1. A forger of the SPARE scheme keeps a lasting foothold. The design's own guard causes it.**
1. The primary A is paused at B0, for a planned migration or because it is broken; the attacker does not need to forge A. The spare S is the only live scheme.
2. A is replaced by A' (it arrives paused). Validators register their A' keys vouched by S signatures (flag 2), the only way (`transaction.go:846-871`).
3. The forger of S signs as victim V: a vouched registration of ITS OWN A' key X into V, with a valid PoP (it holds X), flag 2.
4. A' is un-paused at B2 (2/3 hold A' keys, plain in-force check, `encryptionVote.go:219-269`). S is now derived-paused, and its signatures stop. An un-pause is not a break (`blocks/recovery.go:224-247`), so nothing is voided.
5. S is found broken and its replacement is voted at B3. Section 5's guard refuses it until the validators' S-vouched A' keys survive a slot-2 break, i.e. B3 ≥ (their registration) + 60480. Re-registering A' keys non-voidably takes a matured commitment (a week) or a recovery reveal (phrase holders only, about 1 h).
6. X was registered in the same period as the validators' keys, so it is older than 60480 at B3, survives the break, and is in force in V's live primary slot. The forger signs as V for good.

The design cannot tell X from the validators' A' keys: both are S-vouched in the same window. Voiding by "the period the scheme was live" instead of "60480 before the break" would void the validators' keys and halt the chain (hence the guard). This needs a design decision, for example:
- validators commit to their A' key id beforehand, so it registers as a committed spare (non-voidable) and needs no S voucher;
- or the A' un-pause is treated as the moment S stops being trusted, recording a slot-2 "pending break" that voids S-vouched keys registered since B0 except those of operators re-confirmed by a non-S path.

**C2. A permanently locked victim through account policy (outside the key rules, but against the Intent "leave nothing behind").** Before the pause, a forger of the live scheme signs as V:
- a self-policy transaction making V multisig with the forger's addresses. Allowed: policy is a self-modification (`transaction.go:579-586`) and is one-way (`account/baseAccount.go:61-68`). After the pause every transaction of V (commitment changes included, `blocks/recovery.go:108-112`) waits for the forger's approval, forever;
- alternatively, a stake with `LockedAmount` = balance and `ReleasePerBlock` = 1 base unit (`transaction.go:551-575`): the funds are frozen for good.

Breaks void neither. The non-goals cover "until the pause", but these outlive it. Out of 2B's scope; worth a line in the design.

**C3. Squatting a just-published key with a non-voidable opening.** Under section 2, a forger of the live scheme that sees V's opening key K in the mempool can open its OWN identity F = IdentityAddress(kid(K), P_F) with a forged K signature. That binds K to F non-voidably and forever.
- It needs F funded beforehand: the sender's account must exist in parent state (`processBlock.go:724-732`). So it works only when V's opening does not land in the next block (rejected, delayed, congested, re-sent).
- V can then open only with P once K's scheme is paused. V's `SpareCommit` = kid(K) is a dead pointer that still counts as spare cover. V must re-commit (pending a week).
- Not permanent, but a lock until the pause, and it leaves V without a usable committed spare.
- Cheaper variant: a vouched registration of K into F with a forged PoP wins the "one registration per key id per block" race by gas price, since openings get no lane. That one is voided at the pause, but K stays bound to F.

**C4. A spare forger squats a validator's committed spare.** While the primary is live, a forger of S can bind any published S key with a forged PoP. PoP is verified with pauses off; the voucher is F's live slot-1 key, so flag 1, and a slot-2 break does not void it. A validator that registers its committed spare P (an S key) right after opening, as validators must for `HasOperatorKeysAsOf`, can be front-run by gas price. Then P is bound to F forever, and V needs a new commitment (a week) before it can hold both keys. It locks no one: the primary still works. But it denies operator status for a week per attempt, and the forger pays only fees.

**No halt path found** other than B5.1, which is pre-existing and not caught by the design's guard. The pause-producer rule (`processBlock.go:325-339`) still guarantees one producer at a primary pause.
