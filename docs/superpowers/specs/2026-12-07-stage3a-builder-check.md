# Builder check: stage 3A node-safety design vs code (base e46537b)

## A. ERRORS (ranked)
1. S8 NETWORK-05 breaks honest send paths. Closing an accepted link that "has never completed a frame" after 60 s kills our send leg to every publicly-routable peer: tcpip/peerHandle.go:363-367 says so in so many words (the peer only reads that link and never writes on it). The tx keepalive (serviceTransaction.go:190-205) does not help, because the peer sends it on ITS outbound link. Drop the idle close. Keep only the partial-frame deadline and the assembler cap.
2. S5 does not stop the forgery it targets. `BaseHeader.Verify` checks the signature against `OperatorAccount`'s key (blocks/baseBlock.go:216-243). CheckLottery does not bind the operator (GOV-03), and the operator check runs later in apply (`checkBlockProducer`/`VerifyStakeDependent`, blocks/processBlock.go:99,139-153). So a forger with any registered key names itself the operator, signs validly, passes the new check, and still triggers an uncharged reset. The live precheck must also run the operator/eligibility check (`IsTop128StakingNode(id, OperatorAccount, h)` plus the matured stake) on the live state. That state equals the parent here, so a charge is still the block's own fault. The rest of S5 holds: the live `bl` path refuses a block not built on our tip (nonceService/onmessage.go:292), the registry and schemes equal what apply reads, and live blocks are sent by their producer, not relayed.
3. S2 makes the node stop where it could go on (breaks an anti-goal). `resetAccountsAndBlocksSyncLocked` returns false only BEFORE it touches anything (helperReset.go:192-212). The cases: `consistentRewindTarget`=-1 (journal or marker read failure, or no target in [F,h]), or `EncryptionConfigsOfBlock` failed. Whether the in-memory state is half applied depends on the caller:
   - RewindForFork (forkSuffix.go:247-251, sync onmessage.go:799,907): nothing applied, the state is intact. A FATAL there is wrong, and any peer holding a gate-passing branch can trigger it on a node whose disk read failed.
   - sync :876 (rewind after `LoadHashOfBlock` failed): same.
   - A failed apply that refused at its first step (header signature / `VerifyStateRoot`, processBlock.go:1201-1209): nothing was touched either.
   Rule to build: FATAL only when the application mutated state and the reset was refused.
   Also, `ResetAccountsAndBlocksSync*` returns nothing today (helperReset.go:151-161), so the signature must change.
   Start-up does recover: `logger.Fatal` exits without running defers, and the batch's deferred store is skipped after a failure (`timing.storeSnapshot`, sync onmessage.go:1226-1229).
4. S6's supplier charge hits honest relays. `bt` serves D0 bodies UNVERIFIED (`loadForBt`, transactionServices/onmessage.go:874-880). An honest node holding a provisional bad body serves it on, and its requesters then charge it. Provisional bodies must never be served (D0 lookup in `loadForBt` and `st`), or no charge at all. The "D0 body is deleted" step already happens, just badly: `RemoveBadTransactionByHash` (processBlock.go:617-618, transactionsPool/helper.go:12-45) moves the body to BT AND ban-counts the GENUINE hash in all three pools (`BanTransactionByHash`, cap `NumberWhenWillBan`=100). Each attack round pushes the honest transaction toward a pool ban. S6 must replace that path for provisional bodies (no BT copy, no ban count), and the BT fallback load (processBlock.go:545-569) must not re-pick the bad body.
5. S1's "how the error travels" is partly impossible as written. `Transaction.Verify`/`VerifyAsOf`/`VerifyNonce` return bool and are called both in and outside block application. "Explicit errors in pubkeys, converted to the panic only inside block application" has no conversion point unless Verify changes signature (dozens of callers) or transactionsDefinition panics. The panic route needs NEW recovers at: `admitToPool`/`admitSolicited`, nonce receipt (nonceService/onmessage.go:84-100), the live `bl` and sync `CheckBaseBlock` calls, the fork gate, `linkedHeader`, the producer filters, PUBA, `SigningSlot`, `intrinsicVerifyFailure` and the bx goroutine. Today only `CheckBlockAndTransferFunds` and the RPC view recover (processBlock.go:1150).
6. S7 byte bound. The sync cap is 16 MB, not 151 MB (common/const.go:195); tx is 16 MB+64 KB, nonce about 5 MB. "2 x frame cap per connection" over 64 inbound + 6 outbound connections per topic means about 2.2 GB on sync alone. Unicast answers (sh/bx/bt) are not shared between peers, and a non-reading peer pins its queue until the write deadline (4 s + 16 MB/64 KiB ≈ 260 s). Needed: one frame cap per connection AND a global per-topic budget. Also encode the frame once per message: `Send` copies it per peer (`encodeFrame`, recieverTcpService.go:431).

## B. GAPS
1. S1, read-modify-write writers lose data on a read error (worse than the readers):
   - `RecordSchemeBreak`/`RecordRetiredScheme`/`Drop*Above` (registryHeight.go:173-262) rewrite the whole PB/PS record from a nil read, erasing every earlier break.
   - `RegistrationRecord` returns nil on error (registryHeight.go:73-79), so the journal (processPubKey.go:394) restores "no record" on a rewind.
   - `registerPubKey`/`removeFromKeyList` tell "not found" from other errors by the string "key not found" (processPubKey.go:115-122, 557).
   A malformed PR record (length not 8/9) also maps to "genesis, not voidable" and must count as an error; `GetOptional` does not catch that.
2. S1, readers not listed in the design: `LoadPubKey` (pubKeyHelper.go:114, plain Get), `IsRegisteredUnder`, `BoundElsewhereAsOf`, `SecondFactorKeysAsOf`, `HasKeySurvivingBreakAt`, `HasOperatorKeysAsOf`. All are bool/default-shaped: `err==nil` means "has keys" in recovery.go:65,515, keyRegistration.go:168 and transaction.go:825.
   Callers missing from the design's list:
   - Penalty sites that need an `ErrLocalStorage` check: nonce receipt (nonceService/onmessage.go:84-100, charges), live `bl` CheckBaseBlock (:308-312, charges), sync verify pass (sync onmessage.go:1184, charges), bx `canVerify` (transactionServices/onmessage.go:308).
   - nonceService/serviceNonce.go:281,307,533 (operator key checks).
   No offline tool calls the readers (scanChain, checkSupply, checkEVMState and the explorer import no pubkeys). `cmd/registerPubKey` does: it should stop on an error. Genesis builds in a temporary database through `RegisterGenesisKey`, where a missing key list is normal: keep "not found" distinct.
   No seam exists to inject faults: `database.MainDB`/`GlobalMerkleTree.DB` are concrete `*BlockchainDB`, so S1's tests need a new seam.
3. S2: the kept-suffix re-application resets after a FAILED kept block (forkSuffix.go:462,466). That is a half-applied state, missed by the "kept suffix keeps its retry" carve-out, which only covers :370.
4. S4:
   - `attestationCount` also counts validators' fresh nonces in `OracleProofs` (attestations.go:61). Those are unauthenticated in `linkedHeader` too, so S4 must cover proofs, not only attestations.
   - `competingBlockValidOn` already authenticates signatures (CheckBaseBlock → `AuthenticateAttestations`, processBlock.go:279). What is missing there is A4 on the snapshot: `StakingSnapshot` has no `IsAttester` (account/stakingSnapshot.go:55-74), so add one. A failure there is `forkRefused`, not "count 0".
   - `CheckLottery`/`attestationCount` are consensus code and must stay as they are: add a separate counter for the evidence paths.
   - `linkedHeader` never recomputes `BodyHash`, so recompute it before counting.
   - Cost: up to 255 signature checks per header × 21 headers per solicited `sh`. Check the lottery with 0 first and authenticate lazily.
   - Can an honest node still sync? Yes, it is unchanged in kind: `header.Verify` already uses the live registry above our tip (baseBlock.go:232). A lag on an attester's key only drops that header to the h+1 fallback. But a node that cannot link the honest branch's headers cannot adopt it by `strongerBranch`: say so in the accepted consequences.
5. S3 / DEVNET-02: on a deep fork, ForkHeight is the first adopted block (fork_verify.go:267). Once it is applied the node produces at ForkHeight+1 while the branch already has that block, and the equal-height path rewinds again. Hold until `adopt.Required`, renewing the 20 s on progress. Production has only one entry point (nonceService/onmessage.go:172), so `ProducerMayTry` plus the own-nonce hold does break the loop. No deadlock: `BetterAtEqualHeight` is a total order (the winner never holds), and every hold is time-bounded.
6. S6:
   - Fallback-slot bodies (bound 8.4 M) are outside `MaxBatchBodies()`, so the provisional record needs both bounds.
   - The failure is identifiable: `verified[i]` with the hash at processBlock.go:617 and the BT-fallback failure at :566. But both are only `fmt` text today, so a typed error carrying the hashes is needed, plus re-arming `ExpectTxBodies` (the expectation was consumed by `takeExpectedFrom`).
   - The live path never stores unverified bodies (`admitSolicited` verifies, :734), so S6 is sync-only.
7. S7:
   - Connections are rekeyed or replaced in place without being closed (listenerTcpService.go:566-587), so key the senders by `net.Conn`, not by map key.
   - BanIP, eviction (S8 X-1) and `StartNewListener`'s close loop must stop the senders.
   - `SendChannelCongested` (serviceTransaction.go:324) reads the global channel, which no longer fills; the st/bt skip then needs the per-peer queue state.
   - Per-peer FIFO is enough: nothing relies on cross-peer ordering.
8. S8:
   - X-1 eviction runs under `handleMutex`, while the PeersMutex→handleMutex order is already used (`canonicalIP` under PeersMutex in LoopSend). Checking "has a live connection" inside `HandleForPeer` would invert that order, so keep a live-connection count under `handleMutex`. The GLOBAL eviction (peerHandle.go:92-99, 65534 handles) needs the same rule.
   - NETWORK-04: binding NODE_IP_SELF_NONCE fails when it is a public IP behind NAT (hairpin), and a source-IP filter breaks hairpin setups (the source becomes the router's address). Check the handshake nodeID == ours instead.
   - X-2: honest answers arrive "unsolicited" after the 2-min TTL or the 4-request cap (serviceSync.go:330-357), so do not charge them.
   - The per-IP assembler cap of ONE frame cap starves CGNAT neighbours and a peer with both outbound and accepted links.
   - The st/bt cap of 5000 is fine: live st sends ≤ one block's list, and bt is chunked at 500 (missingtx.go:358-365).
   - 2×5000 checks per 10 s per source covers honest full load (≤5000 transactions network-wide), if it counts only real Verify calls after dedup.

## C. QUESTIONS for the owner
1. S2: FATAL only after a mutating application whose reset was refused (recommended), or on every refused reset?
2. S3: should the hold end at ForkHeight or at `adopt.Required` (renewed on progress, capped at e.g. 2 min)? Recommend Required.
3. S6: charge the supplier? Recommend: never serve provisional bodies, and charge only when `intrinsicVerifyFailure` says the body is intrinsically bad; otherwise just re-request elsewhere.
4. NETWORK-05: drop the 60 s idle close (recommended) or limit it to links that are neither a send leg nor in the middle of a handshake?
5. NETWORK-06 / X-2: exempt operator-chosen sources (`IsOperatorChosenSource`) from ban escalation, and charge nothing for an unsolicited `sh`? Recommend yes to both: on a small network, a doubled ban on the only sync peer stalls the node.

## D. Sizing
- S1: L. Split into (a) the pubkeys API, the RMW writers and the fault seam; (b) block/consensus callers plus the recover points; (c) pool, nonce, sync penalties, RPC and SigningSlot.
- S2: S. S3: S. Can be merged.
- S4: M (proofs, snapshot `IsAttester`, lazy cost).
- S5: S, with the producer check added.
- S6: M-L. Do it after S1, since both touch the verify-failure paths.
- S7: M-L.
- S8: two tasks as planned. X-1 is S-M (lock order); NETWORK-05 is M; the others are S each.
