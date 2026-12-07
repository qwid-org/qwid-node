# Stage 3B builder check (design 2026-12-07 against the code at 80d4564)

## 1. ERRORS (most important first)

E1. §3 worst case is wrong: a VALID hello still costs a KEM encapsulation and a signature and holds the slot for 10 s. The hello checks (magic, version, topic, net, KEM, key length) are all public values, so any v2 peer passes them. Only a silent or garbage connection is cut at 3 s. HandshakeResponder has one SetDeadline for the whole run (handshake.go:253) and signs before msg3 (:297). The claim "renewing every 3 s / 6 addresses" holds only for garbage, and even then connRate (20/min/IP, helper.go:455-467) makes 4 renewals per 3 s impossible: about 1 slot per IP on average. Fix: also give msg3 its own deadline (for example 3 s after msg2 is written), and restate the worst case as about 24 IPs holding 10 s, each costing encaps+sign.

E2. §3 "the self-nonce link is never refused for lack of a slot" has no bound and cannot be recognised reliably.
- MyIP and MyIPSelfNonce (127.0.0.1 when NODE_IP_SELF_NONCE is set that way) are whitelisted (recieverTcpService.go:178-180), so they already skip connRate (helper.go:458) and the inbound caps. With the slot exemption added, a local user on 127.0.0.1 gets unlimited pending handshakes.
- Behind a hairpin NAT our own link arrives from the router's address (the comment at recieverTcpService.go:657-662), so the source-IP test misses it.
- A completed TCP connection's source cannot be spoofed remotely; the exposure is local users and hosts behind the same NAT.
- Fix: SS has its own 32 once counting is per topic. Put whitelisted sources (loopback, MyIPSelfNonce) into the 8 reserved slots and drop "never refused".

E3. §1 self-presentation refused "on every topic except SS" breaks the node's own dials. cmd/mining/main.go:274,276,277 dials tcpip.MyIP on N, T and B at every start, and connKeyFor (peerHandle.go:370-373) and dispatch's IsSelfIP skip (listenerTcpService.go:208-214) exist for these links. Under v2 they fail with ErrHandshakeSelf. Nothing is penalised, and the first-dial failure does not notify ChanPeer (:340-348). Fix: say so and delete the three dials (services never unicast to MyIP: serviceTransaction.go:166/199, serviceNonce.go:508), or refuse self on the responder only.

E4. §5.3 does not do what it says. Header requests are re-sent every 1 s / 15 s (allowHeaderRequest, serviceSync.go:222-240), and CatchUpGrace is 20 s (common/variables.go:73). So the record an empty `sh` consumes (takeAnyHeaderRequest takes the OLDEST live one, serviceSync.go:491-507) is nearly always younger than 2 minutes but older than the grace. A stale answer still ends the grace. Fix: accept only a record whose `at` is not before the grace's start (export it from common next to catchUpGraceUntil, :51-57), or the newest record. The 2-minute rule is not needed.

E5. §5.5 PJ: four problems.
- (a) Start-up's undoRegistryAbove (helperLoadBlockchain.go:308-313) runs UnregisterPubKeysAboveHeight. That function also drops scheme breaks (PB) and retired schemes (PS) above h (processPubKey.go:579-595), which a "highest journalled height" key does not cover. Skip only the full PJ scan, never the PB/PS trim. Better: with meta M > h, scan per height for h+1..M, which is the existing branch at :601-607.
- (b) A database from before 3B has no meta key ("no database change"). An absent key must mean a full sweep, after which the key is written.
- (c) The PJ write is a best-effort single Put (processPubKey.go:483-489). The meta key must be raised BEFORE the entry is written. A failed meta write must skip the entry, or force a sweep at next start. Otherwise a crash leaves an entry above the key, and the stale registration survives start-up.
- (d) Keys hold LITTLE-endian heights (:471-474), so "oldest first" is not a key order. Pruning needs a "pruned up to" cursor and one prefix scan per height. Pacing by 64 entries can fall behind for good: one block can register many keys, while EU has one record per persist point. Pace by heights (all entries of up to 64 heights a call).
Checked and fine: entries ≤ F are never undone (rewind targets lie in [F, E]; undo is for heights > target). F is `Store.JournalFloor()` (core/stateDB/store.go:206). No tool reads PJ: only blocks/processPubKey.go and tests do.

E6. §5.7 cannot work as written. `dispatch` runs later, on the LoopSend goroutine (listenerTcpService.go:176-193). The sync service only learns whether its channel send worked (Send, serviceSync.go:510-521), and records the request at once (:299, :310). allowHeaderRequest arms the throttle BEFORE Send (:236). Fix: a synchronous unicast enqueue that returns enqueue's bool (dispatch for one target, called from the sync goroutine), arming the throttle only on true. Or say the throttle is disarmed when a drop is reported.

E7. §2: the outbound loop never sees an error type. receiveWithin turns every non-EOF, non-timeout error into "<-ERR->" (recieverTcpService.go:521-537); the accepted loop gets the same. A new sentinel is needed (for example "<-BAD->").
Note that the sticky error alone already re-dials: every later Read fails at once, so 11 x 10 ms leads to the re-dial at :525.
The in-loop re-dial skips AllowConnectionFromIP (recon C, :529). An on-path corrupter (or the peer itself) can then force an endless re-handshake loop. Leave through EXIT + notifyReconnect (the 10 s cooldown in main.go:321) rather than re-dialling in the loop.
"Broken for good" is safe with S1-08: it is set only on bad length or failed Open (encryptedconn.go:102-117), never on readMore errors (:125-142).
The 11 tries are for transient errors (reset, a conn closed by another goroutine: "the read error that follows re-dials (R8)", :649) and must stay.

E8. §1 "covered by the same source scan": not true. TestNoBareHashSignOrVerify flags only a first argument that is a tx or header hash, or an identifier containing "hash" (common/sigguard_test.go:22-31). `self.Sign(transcript)` / `wallet.Verify(transcript, …)` (handshake.go:154,238,297) pass today and would pass with a bare H(T) named otherwise. Fix: add a rule for package tcpip (the first argument of Sign/Verify must come from common.SigningMessage), or drop the claim.

E9. Testing: "two-node local run (two processes, loopback)" is impossible on one host.
- Listeners bind 0.0.0.0 on the fixed Ports (listenerTcpService.go:131, recieverTcpService.go:274-283), so a second process gets EADDRINUSE.
- Both processes would share HOME (~/.qwid).
- Use two network namespaces or the Docker 3-node harness, each with its own HOME.

E10. §3 "4 per source IP per topic as today": today the limit is 4 per IP across ALL topics. pendingHandshakesPerIP is keyed by IP only (recieverTcpService.go:430-453), and inboundPerSourceCapReached adds it to a per-topic count (:848-850). Pick one rule. Per topic means 16 per IP in total.

E11. §5.1:
- "other than loopback" misses the self link when NODE_IP_SELF_NONCE is unset: it dials the public NODE_IP (recieverTcpService.go:148-150). Exempt by "self-nonce link", not by address.
- On Linux the request is capped at net.core.wmem_max and then doubled. Here (wmem_max 212992) 512 KiB gives about 416 KiB; with a larger wmem_max it gives 1 MiB, so the cut is about 74 s, not 42 s. The buffer also counts skb overhead, so in-flight payload is about half.
- Set it on the raw *net.TCPConn next to SetKeepAlive: listenerTcpService.go:323,539 and recieverTcpService.go:381. Inbound: before the handshake. stallConn has no SetWriteBuffer.
- Document the loss of autotuning as a known limit.

E12. Tests: tcpip's TestMain (testhome_main_test.go) sets no ChainTag. Every test that handshakes (handshake_test.go, accept_concurrency_test.go:62, aud5_3a9_selfnonce_test.go) needs common.SetChainTag in TestMain. TestHandshakeTranscriptDomainSeparated pins "QWID-P2P-HS-v1". Also add KindP2P to the CLAUDE.md signature table.

Checked and consistent with the code:
- msg1 v2 is about 2150 B (MAYO-5 key: about 6.8 KB), under the 16 KiB cap. To a v1 responder the body begins "QWP2" = 0x51575032 > body length, which gives "malformed initiator hello" (handshake.go:264-266, no ban). A v1 msg1 body begins 0x00000381.
- The responder does nothing costly before msg1 (handshake.go:259-276), so every hello check fits before KEM and signature.
- `common` imports no tcpip/wallet. SigningMessage takes any []byte and returns 32 B (common/chainTag.go:64-73). wallet.Sign/Verify sign any non-empty message (wallet.go:1708, 1756-1764).
- The responder knows idI from msg1 (:273), so both signatures can carry both ids.
- The key-length check via oqs.SchemesForPubKeyLength (encryptSchemes.go:200) depends on enabled liboqs schemes, not chain config, so it survives a scheme replacement.
- The 3 s hello deadline sits on the raw conn before wrapping; the 3A partial-frame rule and stallConn apply after newEncryptedConn (encryptedconn.go:55), so they are not affected. The deadline is cleared by the existing defer (:254).
- IsOperatorChosenSource takes PeersMutex.RLock (peerscope.go:103-121). Accept holds no lock there; call it before taking pendingHandshakesMutex.
- 5.8: genesis already imports blocks (GuardLocalFault, blocks/localFault.go:20).
- 5.9: the draw is held only on the fault path (processTransaction.go:323-342; withdrawals are not ownStakeOp, :701).
- Flag day: no peer list or ban is persisted, and only cmd/mining speaks P2P.

## 2. QUESTIONS

Q1. The self dials at main.go:274-277: remove them (my reading: nothing uses them), or exempt self on N/T/B from ErrHandshakeSelf on the initiator side?
Q2. KEYS-06 re-dial: in-loop "at once" (unthrottled), or end the lifecycle and let ChanPeer's 10 s cooldown re-dial (E7)?
Q3. §4 start time:
- Take it at process start in main (earliest, refuses least), or at ListenRPC, which comes after blockchain loading?
- Compare `t <= startSec` (guards are whole seconds, rpcGuard.go:24-28; with `<`, a request from the crash second replays)?
- A backwards clock step after start refuses every fresh request until `now` passes start. Accept that?
Q4. §5.4:
- RecycleTopicConnection(TT, addr) at missingtx.go:406/476 and DropTopicConnection at onmessage.go:645 have only the key. Which node id do they pass? The sync bookkeeping would have to store it when the record is made.
- Re-keying fallbackMissing by IP makes the throttle at serviceSync.go:227 and onmessage.go:1081 (handle callers, which must canonicalize) per IP: every node behind one IP is throttled by one node's fallback header. Intended?
Q5. §5.2: when the stripe-held path stores a validated copy in D0 for a hash still marked provisional, should it end the mark as StoreVerifiedBody does (poolBodies.go:709-723)? Otherwise DropProvisionalBody can later delete the validated copy.
Q6. 3 s hello on lossy mobile links: msg1 leaves right after connect, but two lost segments (RTO 1 s + 2 s) reach 3 s. Is 3 s fixed, or may the builder use 5 s?
