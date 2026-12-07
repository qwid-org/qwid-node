# Stage 3B (P2P wire) - code reconnaissance

Read-only facts for the stage 3B design, worktree `feature/audit-1205-stage3b` at 033ec83. File:line refer to that tree unless a path says otherwise. Module path in this tree is `github.com/qwid-org/qwid-node`. Owner decision taken as given: the handshake change is a flag day (a new node speaks only the new handshake and refuses the old).

---

## A. Handshake transcript (KEYS-05, GENESIS-05) - `tcpip/handshake.go`

### A1. Message flow, keys, KEM, session keys, node id

Framing of every handshake message (`writeFrame`/`readFrame`, :108-132): `uint32 BE length || payload` on the RAW `*net.TCPConn`, the length capped at `maxHandshakeFrame` = 16 KiB (:38). `readFrame` over the cap returns `"handshake: frame length %d exceeds max %d"` (:125), which is a ban string (A5). Inside payloads every variable field is `common.BytesToLenAndBytes` (4-byte BE length || bytes, common/helper.go:131); `BytesWithLenToBytes` returns an error `"length value in byte slice is incorrect"` when the length exceeds the remaining bytes (common/helper.go:138-147); trailing bytes after the last field are ignored by every parser (:216, :269, :314 discard `rest`).

| # | sender | payload (exact) | code |
|---|---|---|---|
| msg1 | initiator | `LB(pubI) ‖ nonceI(32) ‖ LB(kemPubI)` | :195-200 |
| msg2 | responder | `LB(pubR) ‖ nonceR(32) ‖ LB(kemCt) ‖ LB(sigR)` | :301-307 |
| msg3 | initiator | `LB(sigI)` | :237-244 |

Sizes with Falcon-512 + ML-KEM-768: msg1 body 4+897+32+4+1184 = 2121 B, msg2 4+897+32+4+1088+4+753 = 2782 B, msg3 757 B (all < 16 KiB).

Transcript (:97-106), identical construction on both sides:
```
"QWID-P2P-HS-v1" ‖ nonceI ‖ nonceR ‖ kemPubI ‖ kemCt ‖ addr
```
where `addr` is the SIGNER's own address: the responder signs with `self.Address` (:297), the initiator with `self.Address` (:238); each side verifies with the address derived from the key the PEER presented (`addrR` :220/:224, `addrI` :273/:318). No length prefixes inside the transcript (kemPubI/kemCt are fixed-length per alg, but nothing encodes that). Not covered: role, topic, ChainTag, the other party's id, the KEM algorithm name, the scheme, any version. The signature is over the raw transcript bytes, not `common.SigningMessage(kind, …)` (no ChainTag); `common/sigguard_test.go` (`TestNoBareHashSignOrVerify`) scans for bare tx/header hashes only.

Order of operations:
- Initiator (:173-246): one `SetDeadline(now+10 s)` for the whole exchange (:174, cleared by defer :175); fails closed if `kemAlg == ""` (:176); generates ephemeral KEM keypair (:185-193); sends msg1; reads msg2; verifies sigR (:224) BEFORE decapsulating (:228); derives keys (:232); signs and sends msg3 (:237-244); returns `addrR`.
- Responder (:252-322): same single 10 s deadline (:253); reads msg1; derives `addrI` from the presented key (:273) - no check of its length/scheme here; encapsulates to kemPubI (:288), derives keys (:292) and SIGNS (:297) before any proof from the initiator; sends msg2; reads msg3; verifies sigI (:318); returns `addrI`.

Signing identity (`activeWalletIdentity`, :338-359): always `wallet.GetActiveWallet().Account1` - the PRIMARY slot key - and `w.Sign(d, true)` (primary flag byte 0, wallet/wallet.go:1708-1735). It is rebuilt on every handshake (callers :343 recieverTcpService.go, :333 listenerTcpService.go). Not `common.SigName()` directly, and pause flags are not consulted: a node signs with its primary key even while the primary is paused. After a voted primary replacement `AddNewEncryptionToActiveWallet` swaps Account1, so the node id changes on the next handshake. A phrase-less wallet that refuses the replacement keeps the old key (peers accept it through the length fallback below, as long as liboqs still enables that scheme).

Node id = `common.PubKeyToAddress(pub, true)` (:344, :220, :273) = Blake2b-160 of the key with a primary flag (common/types.go:334-345): the KEY ID of the primary key, not the chain identity (`common.IdentityAddress`, stage 2B) and not looked up in the registry - any freshly generated keypair is a valid node id (open peering, S1-10 comment :91-96).

`verifyPeer` (:149-168): first `wallet.Verify(transcript, sig, pub, SigName(), SigName2(), false, false)` (pause OFF; sig[0] picks primary/secondary, wallet/wallet.go:1770); then every enabled scheme with the presented key's length (`oqs.SchemesForPubKeyLength`) as both names. So the scheme is chosen from the presented key length + the flag byte; same-length schemes (Falcon-512 / Falcon-padded-512) are both tried.

KEM (:45-58): `kemAlg` chosen once at process start: "ML-KEM-768" if enabled in the linked liboqs, else "Kyber768", else "" (handshake refuses). Not negotiated and not in the transcript: two nodes whose builds pick different algs (same key/ct lengths) complete the handshake with different shared secrets and fail at the first record (not verified whether liboqs 0.13.0 still ships Kyber768).

Session keys (`deriveSessionKeys`, :63-75): `HKDF-SHA256(IKM = ss, salt = nonceI‖nonceR, info = "QWID-P2P-ENC-v1")`, 64 bytes; first 32 = initiator->responder key, last 32 = responder->initiator. The transcript hash, identities and topic are not in the KDF. No key confirmation message: the responder publishes the connection (recieverTcpService.go:408) without having seen any record under the keys.

Where the verified id goes:
- `storeVerifiedNodeID(topic, ip, id)` (:371-379): map `verifiedNodeIDs[topic‖transportIP] = id`, logs "peer authenticated". Write-only: nothing reads the map (grep: only :367-377).
- `connKeyFor(peerID, ip)` (peerHandle.go:370-375): if `peerID == selfNodeID()` (the active wallet's handshake address, :356-362) the map key is the TRANSPORT IP; otherwise `HandleForPeer(peerID, ip)` allocates/returns a 240.254.x.y handle (peerHandle.go:96-147), recorded in `handleByNodeID`, `nodeIDByHandle`, `realIPByHandle`, `handlesByIP` (:41-56).
- NETWORK-04 self-nonce check: inbound recieverTcpService.go:367-370, outbound listenerTcpService.go:354-358 and re-dial :547-560 - `peerID == self.Address` required on topic SS, else closed without ban.

### A2. The reflection (GENESIS-05) - exact bytes and what the attacker holds

An attacker initiator sends msg1 with `pubI := pubR` (the victim responder's own primary public key, public: every peer receives it in msg2). Then `addrI = PubKeyToAddress(pubR) = self.Address` of the responder. The responder signs `T = tag‖nonceI‖nonceR‖kemPubI‖kemCt‖self.Address` (:297) and later verifies msg3 against `tag‖nonceI‖nonceR‖kemPubI‖kemCt‖addrI` (:318) - the same bytes. The attacker returns `LB(sigR)` as msg3 and passes `verifyPeer` (same key, same flag byte).

Session keys: the attacker generated kemPubI and holds its secret, so it decapsulates kemCt and derives the same `ss` and both directional keys (initiator role). It ends with a fully working encrypted channel to the responder. No KEM material of the responder is involved (the responder only encapsulates).

What the responder then does (recieverTcpService.go:337-418):
1. `storeVerifiedNodeID(topic, attackerIP, ownID)` - logs "peer authenticated ... nodeID=<our own id>".
2. Topic SS (17023): the NETWORK-04 check `peerID == self.Address` PASSES (:367). The admission gate there skips temporary bans (`admitInbound`, :664-680, ruling R20); only BLACKLIST_IP and the connection rate limit apply.
3. `connKeyFor` returns the TRANSPORT IP (peerHandle.go:371-373): no handle, so no `maxHandlesPerIP`/eviction accounting; `publishAcceptedConn(topic, attackerIP, …)` (:689-749) registers it in `tcpConnections`, `acceptedConnections`, `peersConnected`, and sets `validPeersConnected[attackerIP] = nodePeersConnected[attackerIP] = ConnectionMaxTries` (:746-747) - the trust a real peer gets.
4. `IsPeerHandle(key)` is false, so NO `acceptedReceiveLoop` is started (:415-417): nothing reads the connection. Consequences: the attacker's bytes are never parsed (no message injection), and none of the read-side guards apply to it - no partial-frame deadline, no message-rate charge, no EOF/ERR detection; the entry leaves only via a write failure (sender/stallConn), keepalive, a ban of its source, or a recycle.
5. Gains vs. an ordinary attacker with its own key (which also gets a handle-keyed, read connection and broadcasts):
   - on topics N/T/B: it receives our broadcasts (as any peer would; `dispatch` skips only `IsSelfIP` keys, listenerTcpService.go:208-224) and holds an inbound slot (counts in `inboundCapReached` 64/topic and the per-source cap 4) that is never read and never times out on the read side; it is counted as a peer (`CountPeersOnTopic`, `GetPeersCount`) and advertised in `GetIPsConnected` (:791-831);
   - on topic SS: a published connection although SS is meant to be self-only. Self-nonces are unicast to key `MyIPSelfNonce` (services/nonceService/serviceNonce.go:263, :453-464 `SendSelf`), so an attacker from another IP receives nothing. If the attacker's transport IP EQUALS `MyIPSelfNonce` (a local user via 127.0.0.1 when NODE_IP_SELF_NONCE=127.0.0.1; a host sharing our public address behind a hairpin NAT when it is unset), `publishAcceptedConn` replaces `tcpConnections[SS][MyIPSelfNonce]` (old entry not closed because `IsSelfIP`, only `stopSender`ed, :725-737): our self nonces go to the attacker, the production trigger is lost, and `selfNonceLinkNeedsDial` sees a send path and does not re-dial (selfNonceSupervisor.go:22-35).
   - It gains no handle, no node-id-based trust beyond the above (nothing else consults `verifiedNodeIDs` or the node id), and no ability to inject messages.
6. The reverse direction (malicious RESPONDER reflecting) is impossible in this flow: sigI arrives only in msg3, after the responder had to send sigR.

Related (KEYS-05, identity misbinding): a relay M between initiator A and responder B can replace `pubA` in msg1 with `pubM`, forward msg2 unchanged (A verifies B's signature - B signs only its own address), and send its own signature over the same `(nonceI, nonceR, kemPubI, kemCt, addrM)` as msg3. A and B share the session keys (M cannot decrypt), but B records the session as M's: B's `verifiedNodeIDs`, handle and every tag of A's messages are M's.

### A3. What both sides know at handshake time

- Topic: yes, both, before msg1. Responder: the listener's topic (`StartNewListener(topic)` -> `Accept(topic, …)`, listenerTcpService.go:129-155, recieverTcpService.go:290). Initiator: `StartNewConnection(ip, ch, topic)` (listenerTcpService.go:249). Topic is a 2-byte constant (`TT`,`NN`,`SS`,`BB`, recieverTcpService.go:44-48); the port mapping is `Ports` (:51-57), fixed.
- Role: each side knows its role (separate functions).
- ChainTag: set in `genesis.setInitParams` (genesis/genesis.go:978-990, fatal on failure) via `genesis.InitGenesis(false)` at cmd/mining/main.go:104, before `InitTransactionService`/`InitSyncService`/`InitNonceService` start listeners and dials (main.go ~:236-277; listeners at serviceTransaction.go:370, serviceSync.go:739, serviceNonce.go:486-489; dials serviceTransaction.go:378, serviceSync.go:748, serviceNonce.go:493/549). `common.ChainTag()` errors while unset (no default). The node is the ONLY process that runs P2P (B4); no tool would hit an unset tag.
- Peer id: the responder learns `addrI` from msg1. The initiator dials by transport IP (CLI args main.go:285-294, discovered peers via `ChanPeer`, handles translated back to IPs at listenerTcpService.go:252-263) and does NOT know the responder's id before msg2; it can bind it into msg3 only. The responder can bind the initiator's id into msg2.
- KEM alg, schemes: each side knows its own; nothing about the peer's before msg1/msg2.
- Own wallet identity: available (wallet loaded at main.go:100 before services).

### A4. Callers and fakes

Production (all in tcpip, run only by cmd/mining):
- Inbound: `StartNewListener` (listenerTcpService.go:129) -> `Accept` (recieverTcpService.go:290) -> goroutine `completeInboundHandshake` (:326-331, :337) -> `HandshakeResponder` (:349).
- Outbound first dial: `StartNewConnection` (listenerTcpService.go:249) -> `HandshakeInitiator` (:339).
- Outbound re-dial inside the receive loop after > `ConnectionMaxTries` read errors: `HandshakeInitiator` (:546).
- Self-nonce link: same `StartNewConnection(MyIPSelfNonce, …, SelfNonceTopic)` (serviceNonce.go:549), started at main.go:259, by the supervisor (main.go:265-273, selfNonceSupervisor.go:47) and by `ChanPeer` 'S' notifications (main.go:332-334). The accepting end is the node's own SS listener.
- Discovery/re-dials: `cmd/mining/main.go:316-337` (`ChanPeer`, 10 s `reconnectCooldown`), bootstrap keepalive `keepBootstrapPeersConnected`/dialer (main.go:506-560).

Other programs: none speak P2P. cmd/gui, cmd/webui, cmd/website import tcpip only for `tcpip.MyIP`; cmd/generateNewWallet for `tcpip.Ports[tcpip.RPCTopic]` (they do run tcpip's `init()`: signal handler, `GetIp`, env parsing). No Docker files in the worktree or main checkout (`deploy/` holds only `glm-security-review.py`); the Docker 3-node harness of memory runs cmd/mining binaries, so it upgrades with them. The old PoC `audit/S1_poc/zz_s1_poc_test.go.txt` (main checkout) references `HandshakeInitiator`.

Tests calling the handshake or faking it:
- `tcpip/handshake_test.go`: `newTestIdentity`/`newTestIdentityWith` (:14-46, builds a `HandshakeIdentity` from a raw oqs keypair, flag byte hardcoded 0), `TestHandshakeMutualAuth`, `…AcrossSchemeChange`, `…DerivesMatchingSessionKeys`, `TestKEMAlgAvailable`, `…RejectsTamperAndReplay`, `…TranscriptBindsKEMMaterial`, `…TranscriptDomainSeparated` (pins the tag), `TestReadFrameRejectsOversize`.
- `tcpip/aud5_3a9_selfnonce_test.go` (:61, :90-135, :215-310: initiator/responder with `activeWalletIdentity()` and foreign identities), `tcpip/accept_concurrency_test.go:62`.
- Build `encryptedConn`/`SessionKeys` directly (no handshake): `encryptedconn_test.go`, `read_resume_test.go`, `record_amplification_test.go`, `aud5_3a8_stall_test.go`, `aud5_3a8_sender_test.go`, `aud5_3a8_rate_test.go`, `aud5_3a9_eviction_test.go`, `quiet_death_test.go`, `connection_lifecycle_test.go`.
- Test hooks in production code: `ConnectForTest`, `QueueFramesForTest` (sender.go:482-511).

### A5. How a v1 peer meets a changed node today

Ban strings: `isHandshakeProtocolViolation` (:24-31) = error text contains `"signature invalid"`, or `"frame length"` AND `"exceeds"`. Every handshake failure path calls it: inbound recieverTcpService.go:355-357, outbound first dial listenerTcpService.go:345-347, re-dial :564-566 -> `BanIP(ip)`. `BanIP` (helper.go:132) escalates 60 s doubling up to 3600 s (`banDurationLocked`, :87-111, NETWORK-06), except flat 60 s for an operator-chosen source (`IsOperatorChosenSource`: WHITELIST_IP, CLI peer, or a peer we hold an outbound connection to on that topic; peerscope.go:103-121) and no ban at all for WHITELIST_IP (helper.go:150-153). A ban also closes every N/T/B connection of that transport IP (helper.go ~:190-200). Everything else ("malformed …", EOF, timeout, KEM errors, identity errors) closes without a charge.

Mixed-version paths if v2 changed the transcript only (same message layout):
- v1 initiator -> v2 responder: v2 answers msg2 signed over v2 bytes; v1 fails "responder signature invalid" (handshake.go:225) -> v1 BANS v2's IP. v1 then closes; v2's `readFrame` of msg3 gets EOF -> no charge.
- v2 initiator -> v1 responder: v1 answers with v1 sigR; v2 verifies over v2 bytes -> "responder signature invalid" -> v2 BANS v1 (unless v2 renames the error).
Paths if v2 changed msg1's layout:
- v1 responder reading v2 msg1: v1 reads the first 4 wire bytes as the frame length; > 16384 gives "frame length … exceeds" -> v1 BANS v2. With a length <= 16384 the body is parsed by `BytesWithLenToBytes`: if v2's body starts with 4 bytes that as BE uint32 exceed the body length (e.g. an ASCII magic), v1 fails "handshake: malformed initiator hello" (:266) -> no ban, connection closed, log line "inbound handshake failed: handshake: malformed initiator hello". A v2 msg1 that still begins `LB(pub) ‖ nonce(32) ‖ LB(kemPub)` and only appends fields is ACCEPTED by v1 (trailing bytes ignored, :269), which then sends a v1 msg2.
- v2 responder reading v1 msg1: v1's body starts with `uint32 BE len(pubkey)` (897 = 0x00000381 for Falcon-512) - recognisable; a v2 responder that closes before sending msg2 makes v1 see EOF on `readFrame` (no ban; first dial logs "outbound handshake failed with …: EOF" and returns without `ChanPeer` notify, :340-348; the re-dial path notifies, :567-569).
Redial pressure: an un-upgraded node keeps redialling (10 s cooldown per (topic, ip) in main.go:321; bootstrap keepalive; up to 3 topics + self); the v2 node counts every attempt in `connRate` (20/min/IP, helper.go:455-467) and at the 21st gives a FLAT 60 s ban (`banForConnectionRate`, recieverTcpService.go:650-653, R24) - not escalated.
Ban-free failure exists today only on the "malformed …" and transport-error paths. The v1 side's log text cannot be changed; only the v2 side can log a clear "peer speaks handshake v1" line.

Constraints a fix must respect:
- v2's first 4 wire bytes must be a length <= 16384 (else every v1 responder bans every v2 dialler), and the v2 msg1 body must make v1's parser fail as "malformed", not be accepted.
- v2 must detect a v1 msg1 and close BEFORE sending msg2 (else v1 bans v2 on "signature invalid"), and must never emit an error containing "signature invalid" / "frame length…exceeds" for a version mismatch on its own side.
- v2 frames read by v1 (msg1 only, if the above holds) stay <= 16 KiB.
- `verifyPeer`'s cross-scheme fallback must survive (nodes on both sides of a voted scheme change must still connect).
- The node id must stay `PubKeyToAddress(primaryPub)` unless every handle/self-check user changes with it (`connKeyFor`, NETWORK-04 checks, handles).
- Self link: both ends are the same binary - no mixed versions there.
- `TestHandshakeTranscriptDomainSeparated` pins "QWID-P2P-HS-v1"; tests build `HandshakeIdentity` by hand.

---

## B. KEYS-06 - record read path and its callers

`encryptedConn.Read` (tcpip/encryptedconn.go:90-123): under `readMu`, while `readBuf` is empty: read the 4-byte header with `readMore` into `e.hdr/e.hdrN` (:95); on success decode `n`, set `hdrN = 0` (:99), refuse `n <= Overhead` or `n > 16 KiB + Overhead` with `"encryptedConn: bad record length %d"` (:102-104) - the header bytes are CONSUMED and nothing records the failure, so the next Read parses the following bytes as a new header (desync). Then read the ciphertext into `e.ct/e.ctN` (:107); then `e.ct = nil` (:111), nonce from `readCtr`, `readCtr++` (:112-113) BEFORE `Open` (:114); on failure `"encryptedConn: decrypt failed: %w"` (:116) - record discarded, counter advanced, nothing sticky. Nonce = 4 zero bytes ‖ BE uint64 counter (:58-62); no AAD; separate keys per direction.

S1-08 record resume (:32-39, :125-142): `readMore` advances `*done` before returning any error, so a read DEADLINE inside the header or the ciphertext leaves `hdrN`/`ctN` and the partial buffer in place and the next Read resumes. `io.EOF` with partial data becomes `io.ErrUnexpectedEOF`; with none, `io.EOF`. Timeouts are routine: `receiveWithin` (recieverTcpService.go:514-540) sets a read deadline per call (30 s outbound via `Receive`; the accepted loop uses `acceptedIdleReadWait` 30 s or less, down to 50 ms near a partial frame's deadline, peerHandle.go:672-679); a timeout returns `nil` ("no data yet", :532-534), io.EOF returns `<-CLS->`, any other error `<-ERR->` (:536). A sticky error must therefore be set only on bad-length and decrypt failures (and probably ErrUnexpectedEOF), never on a `net.Error` timeout, and must not clear the resume state of a timed-out read.

Callers' behaviour on `<-ERR->`:
- Outbound loop (`StartNewConnection`, listenerTcpService.go:470-685): on ERR, while `reconnectionTries <= ConnectionMaxTries` (10, common/const.go:126) it increments, sleeps 10 ms and `continue`s reading THE SAME conn (:618-620); a complete frame resets the counter to 0 (:638). Only at `> 10` consecutive errors does it close, re-dial and re-handshake (:525-617). Hence a single bad record (decrypt failure) is skipped and the stream continues with the next record (whose nonce the advanced counter now matches if the attacker replaced, not removed, the record) - KEYS-06. A bad length desyncs and burns the 11 tries before the re-dial. `lastData` is refreshed on ERR too (:523), so the quiet-death timer does not fire on an error loop. `<-CLS->` -> `cleanupOutbound` and exit (:622-626).
- Accepted loop (`acceptedReceiveLoop`, peerHandle.go:638-759): ERR or CLS -> unregister if still the stored accepted conn, `stopSender`, return (:701-711) - it does not `conn.Close()` itself when the stored entry is another conn (CloseAndRemoveConnection closes only registered conns, listenerTcpService.go:793-844).
- The comment on `Receive` (recieverTcpService.go:501-508) says the caller "never continues past a decrypt failure" - false for the outbound loop.
- Handshake reads happen on the raw conn, not through `encryptedConn`.

Constraints: sticky error only for authentication/length failures; timeouts keep resume; the outbound loop's ERR branch is also the path for transient errors (it re-dials after 11), so closing on the first sticky error changes that loop, and `reconnectionTries`/re-dial logic must still notify (`notifyReconnect`) so the lifecycle is not lost.

---

## C. KEYS-07 - pending-handshake accounting

Order in `Accept` (recieverTcpService.go:290-333): `AcceptTCP` -> `parsePeerIP` -> `admitInbound(topic, ip)` (ban + `AllowConnectionFromIP`; SS skips temporary bans, :664-680; non-SS rate excess bans flat 60 s via `admitPeer` :645-656) -> `inboundCapReached(topic)` unless whitelisted (:306, `len(tcpConnections[topic]) >= MaxInboundConnectionsPerTopic` = 64, common/const.go:215; counts only PUBLISHED connections, not pending ones) -> `inboundPerSourceCapReached(topic, ip)` unless whitelisted (:312, :839-852: published conns on this topic whose `canonicalIP == ip` + `pendingHandshakesPerIP[ip]` (all topics) >= 4) -> `tryReserveHandshake(ip)` with NO whitelist exemption (:322) -> goroutine; `defer releaseHandshake(ip)` (:327) releases when `completeInboundHandshake` returns (success or failure).

Caps (:424-453): `maxPendingHandshakes = 32` for the whole node (one counter for all four topics), `maxPendingHandshakesPerIP = 4` keyed by transport IP across topics. Refusal: close, error "too many handshakes in progress", no charge.

Deadline: `handshakeTimeout` = 10 s, ONE `SetDeadline` for the whole responder run (handshake.go:253), not per message. An idle TCP connect that never sends msg1 holds: one of 32 global slots and one of its IP's 4 for 10 s, a goroutine, an fd; it consumes one `connRate` event. The responder does nothing expensive before msg1. After a well-formed msg1 the responder does a KEM encapsulation + a signature before any authentication of the initiator (handshake.go:288-297) - CPU cost per connection.

`connRate` (helper.go:455-467): 20 attempts per 60 s window per transport IP (`ConnectionRateLimit`/`ConnectionRateWindowSeconds`, common/const.go:212-213), fixed window; whitelisted IPs bypass it. Per IP, 20 connections/min x 10 s hold = ~3.3 slots average, 4 at peak; 32 global slots fall to ~8-10 IPs. Exceeding the rate bans the source flat 60 s (R24) on non-SS topics.

Outbound: our dials take NO pending slot (`HandshakeInitiator` in `StartNewConnection` has no reserve) but DO count in `connRate[targetIP]` (`AllowConnectionFromIP(ip)` at listenerTcpService.go:299) - the same per-IP window inbound connections from that IP use; the in-loop re-dial (:529) does not check it.

"Known validator IPs" in code: no on-chain or local registry of operator/validator IPs exists (grep for operator/validator IP in account, blocks, services, tcpip, common: none). Address sets that exist: WHITELIST_IP (`whiteListIPs`, helper.go:13-45, plus MyIP/MyIPSelfNonce/0.0.0.0 added at recieverTcpService.go:178-180), CLI peers (`operatorPeers`, peerscope.go:20-30), IPs we hold an outbound connection to (`IsOperatorChosenSource`, peerscope.go:103-121), `validPeersConnected`/`nodePeersConnected` (trust counters of current peers, keyed by transport IP), and handles' `realIPByHandle`. None is authenticated as a validator; the handshake node id is a primary-key id, not tied to a staking account.

Constraints: whitelisted peers are today exempt from the inbound and per-source caps but not from the pending cap; a reserved share must not be claimable by spoofed/unauthenticated sources (TCP source IP is the only pre-handshake datum); pending counts are per IP across topics while the per-source connection cap is per topic.

---

## D. GENESIS-06 remainder - signed RPC guard

Request shape (common/rpcGuard.go:8-21, wallet/rpcSign.go:16-43): `LB(op‖payload) ‖ guard ‖ signature`, `guard = int64 unix seconds (8 bytes, common.GetByteInt64 = little-endian) ‖ 16 random bytes`; signature over `RPCSigningMessage(LB(line)‖guard) = SigningMessage(KindRPC, H(LB(line)‖guard))` - ChainTag-bound since stage 2A. Ops in `common.ConnectionsWithoutVerification` are unsigned.

Server (rpc/server/server.go:346-418): signed ops are refused unless the TCP peer is 127.0.0.1/::1 (:380-383) - so a website/webui on ANOTHER host cannot send any signed op at all (whatever RPC_BIND_ADDRESS is); guard split (:385-390); signature checked against `candidateVerificationKeys` (:242-266: the named account's ON-CHAIN registered key, else local wallet keys holding the address; node-level ops and unnamed CNCL: active wallet only; otherwise every local wallet key); only then `acceptRPCGuard(guard, now)` (:412, :1648-1667): refuse `t < now-60 || t > now+60` ("request expired or from the future (check the clock)"), purge entries with `gt < now-60` on every call (O(map) per request), refuse a seen guard ("request already processed (replay)"), store `rpcGuardSeen[guard] = t`. Memory only: a restart forgets it, so a captured request with `t` in the last 60 s replays once after a restart. Nothing names the node: a request authenticated by an account's on-chain key is valid at any node of the network (each with its own cache), within 60 s, from loopback.

Process start time: not recorded anywhere in common/ or rpc/ (grep). A check "refuse t < start" would refuse:
- a request signed before the node started and delivered after: possible through the serialized client path - `InRPC` is unbuffered (rpc/client/client.go:29), the caller signs before `InRPC <- msg`, and `ConnectRPC`'s loop may sit in its reconnect backoff while the node restarts (:226-239), then sends the queued line. `Call`'s direct path never resends (answers "Timeout", :149-185, AUD-M8).
- nothing else legitimate: clients and node share the host (loopback rule), so no clock skew; clock steps (NTP) could move `now` across start.

---

## E. Deferred from stage 3A

### E1. SO_SNDBUF / stallConn
Sockets: outbound `net.DialTCP` (listenerTcpService.go:307 first dial, :529 re-dial), inbound `conn.AcceptTCP` (recieverTcpService.go:291). Keepalive is set on the raw `*net.TCPConn` at listenerTcpService.go:323-324, :539-540 and recieverTcpService.go:381-382 - the natural place for `SetWriteBuffer`. After wrapping, `encryptedConn.raw` is a `*stallConn` (encryptedconn.go:55) whose embedded field is `net.Conn` (sender.go:107-113); neither type exposes `SetWriteBuffer` (needs a type assertion to `*net.TCPConn`, or set it before wrapping). Handshake frames are written on the raw conn before wrapping. No `SetWriteBuffer`/`SO_SNDBUF` anywhere in the tree today.
Linux here: `net.ipv4.tcp_wmem = 4096 16384 4194304` (autotuned up to 4 MiB), `net.core.wmem_default = wmem_max = 212992`. General Linux behaviour (not measured here): `setsockopt(SO_SNDBUF)` locks the size (disables autotuning), the kernel doubles the requested value and caps the request at `wmem_max` (so 256 KiB becomes ~416 KiB effective with this wmem_max).
stallConn counting (sender.go:142-185): `c.sent += n` for bytes returned by the raw `Write`, i.e. accepted into the KERNEL send buffer, not delivered; rate rule `sent >= writeMinRate (16 KiB/s) x elapsed` after `writeRateGrace` 10 s, plus `writeStallTimeout` 10 s per slice (slice <= 64 KiB; records <= 16 KiB+16). Per-frame state reset by `SetWriteDeadline`, called once per frame by `writeEncodedFrame` (recieverTcpService.go:466-499). So with a 4 MiB autotuned buffer a trickling reader is cut only after up to ~4 MiB/16 KiB/s = ~250 s (ledger Task 8 (a)). Self link (loopback) is the one connection the ledger says to skip.

### E2. Phase-1 bad-transaction-DB path outside the stripe (blocks/processBlock.go:690-759)
`LoadBody(hash)` (stripe-held, transactionsPool/poolBodies.go:692-702) fails -> without the stripe: `RemoveTransactionFromDBbyHash(D0, hash)` (:700), `LoadFromDBPoolTx(TT)` (:701); if absent, bad-tx DB (`BadTransactionDBPrefix`, unless `IsProvisional`, :707-709) or the in-memory pools (`findTxInMemoryPools`, :718, :539-550 - takes each pool's own lock); `verifyAgainstParent` (:730); `StoreToDBPoolTx(TT)` (:740); then `StoreToDBPoolTx(D0)` (:753) for both the recovered and the TT-found cases (TT-found first checks the Merkle trie, :747). All writes outside `bodyStripe(hash)`.
Stripe API: `bodyStripes [64]sync.Mutex`, `bodyStripe(h)` = `&bodyStripes[h[0]%64]` (poolBodies.go:538-547) - UNEXPORTED. Exported operations that take it: `StoreProvisionalBody` (:618-648), `LoadBody` (:692-702), `StoreVerifiedBody` (:709-723), `DropProvisionalBody` (:734-748), sweeps (`sweepReleased` :119-150, `SweepOrphanBodies`). Order inside: stripe -> `tp.rwmutex` (never reverse, review D). Plain `sync.Mutex`, not re-entrant: blocks would need a new exported method (or an exported lock helper) and must not call a stripe-taking method while holding it.
Lock order with BlockMutex: block application holds `common.BlockMutex`; `PeriodicSweep` takes `BlockMutex` (TryLock) then stripes (:772-781); no stripe holder takes `BlockMutex` (grep transactionsPool: only comments and PeriodicSweep). So BlockMutex -> stripe -> tp.rwmutex is consistent. `findTxInMemoryPools` takes pool `rwmutex`es - fine under a stripe (stripe -> rwmutex), but the escrow/multisig pools' locks have not been checked for stripe use.
Race (ledger Task 7 (1)): a concurrent `StoreProvisionalBody` (bx handler, services/transactionServices/onmessage.go:459) can write D0 between :700 and :753, and :753 then overwrites it with the validated copy - or vice versa; `StoreProvisionalBody` refuses only when D0 or TT already holds the hash (:629-632).

### E3. Header-request records (services/syncService/serviceSync.go)
`headerRequestTTL = tcpip.FrameDeliveryBound(MaxMsgSizeSync=16 MiB) + 1 min` = 7.5 min (:329-347). Records per peer key (handle or IP) `pendingHeaderRequests map[[4]byte][]headerRequest{from,to,at,fork,evidence}` (:373-375); per-peer cap 4, the OLDEST dropped (:400-403); at most 256 peers, eviction: expired first, then the stalest unconnected, then the stalest connected (:349-357, :409-437). `takeHeaderRequestWithEvidence(addr, first, last)` (:446ff) consumes a live record whose range covers [first,last], preferring a fork record; an unmatched `sh` is dropped without charge (onmessage.go:821-830). Empty `sh` (no indices/headers, onmessage.go:831-847): `penalizePeer(addr)`, then `takeAnyHeaderRequest(addr)` (serviceSync.go:491-508: the FIRST live NON-fork record of the peer, any range) and, if one existed, `common.EndCatchUpGraceFrom(addr)`. Also the "shorter other chain" answer ends the grace (onmessage.go:883-892) after a range-matched take.
CatchUpGrace (common/variables.go:51-73, 269-303): 20 s; `StartCatchUpGrace(peer)` at onmessage.go:1477 after a verified batch reaches the record's top; ends early only by `EndCatchUpGraceFrom(peer)` with the same peer. A record created BEFORE the grace (any request to that peer within the last 7.5 min, routine requests are re-sent every 1 s / 15 s, `allowHeaderRequest`) satisfies `takeAnyHeaderRequest`, so a late or stale empty `sh` from the grace peer ends the grace although it answers an older request. Records carry `at`; the grace start time is in common (not compared).

### E4. Stale handles held by services
Callers holding a peer key (handle or IP) across time:
- `RecycleTopicConnection(TT, addr)` at services/syncService/missingtx.go:406 (batch server with no TT link) and :476 (no bx for ~1 min); `addr` is the `sh` sender's key from the sync loop's bookkeeping.
- `RecycleTopicConnection(BB, ip)` at serviceSync.go:625 (stall watchdog), `ip` from a fresh `GetPeersConnected` snapshot (:617-619), used after the loop's own checks.
- `DropTopicConnection(BB, addr)` at onmessage.go:645 (genesis mismatch), `addr` = the message's tag.
Both functions call `closeAndRemovePeerTopic(topic, key)` (listenerTcpService.go:104-127) which closes whatever is registered under that key NOW, without an owner check; `RecycleTopicConnection` then pushes `topic‖key` on `ChanPeer` (:69-86), and `StartNewConnection` translates a handle to the CURRENT owner's transport IP (:252-263). After an eviction + reuse of the handle (peerHandle.go:96-147), the call acts on another node.
`syncService.fallbackMissing map[[4]byte]fallbackRequest` keyed by the peer key (missingtx.go:58-68); pruned when `transactionServices.FallbackSlotHolds(p, header)` is false (:201-208, :213-224) - the slot is per source IP (CLAUDE.md), so a reused handle whose new owner's IP holds a slot serving the same header keeps the entry.
Ownership check split (outbound quiet-death, listenerTcpService.go:480-514): `handleNotOwnedBy(key, peerID)` (:488) takes only `handleMutex` (its doc says callers hold PeersMutex - not here), then `closeAndRemovePeerTopic(topic, key)` (:495) takes `PeersMutex` separately; an eviction + reallocation between the two makes it close another node's connections under that key. The other check sites hold PeersMutex (`publishAcceptedConn` :698, `registerDialedOutbound` :713, `registerRedialedOutbound` :750) or act only on their own conn by pointer (:628-636, peerHandle.go:686-696).

### E5. Pubkey-registry journal (`PJ`)
Key: `"PJ" ‖ GetByteInt64(height) ‖ derivedKeyID(20)` (blocks/processPubKey.go:471-474, length 30, :494); `GetByteInt64` is LITTLE-endian (common/types.go:545-549), so keys are not in height order. Value: identity(20) ‖ optional replaced record (:479-489). Written best effort on every key registration (:465). Deleted only by `undoJournalEntry` during an undo; never pruned.
`UnregisterPubKeysAboveHeight(target, top)` (:577-632): reads PB/PS (`SchemeRecordsReadable`), drops scheme breaks/retired schemes above target, then: if `0 < top-target <= 2048` per-height prefix scans (`UnregisterPubKeysAtHeight`, :502-519, `LoadAllKeys("PJ"‖LE(h))`); else `LoadAllKeys("PJ")` - the WHOLE journal into memory - filter `height > target`, sort descending, undo. Start-up calls it with `target = top = h` (services/helperLoadBlockchain.go:322-327 `undoRegistryAbove`, called at :226 (genesis-only DB, h=0), :279, :299), so the full-journal branch runs on EVERY start: O(all registrations in history) keys loaded, usually to undo nothing. Rewinds call it with `(height, top)` (services/helperReset.go:306), per-height when within 2048.
Range scan: with LE heights a `database.KeysAfter(prefix, after, limit)` (database/DbRocksDB.go:434, paged ascending iteration) cannot select "height > h"; it would need a BE key (format change: a fresh DB or a migration) or a separate index. Start-up's purpose (final review I-1) is records of blocks never stored ABOVE the persist point, i.e. at most a few heights above h, but which heights is unknown without the block (the stopped block's height is h+1 .. tip+? - the registry is written before the block is stored).
Depth bounds: `MaxStartupRewind = 128` (common/const.go:145), `MaxForkRewindDepth = MaxStartupRewind` (:359), `SnapshotRetentionBlocks = 4320` (:365, ~12 h; EVM journal floor F follows it; `common.CheckRetentionCoversRewinds`). No rewind goes below F (refused, manual resync), so entries at heights <= tip - SnapshotRetentionBlocks can never be undone by any path; whether some other reader needs old PJ entries: none found (readers are `UnregisterPubKeysAtHeight`/`…AboveHeight` only; `PR` holds registration heights for `*AsOf`).

### E6. Unbounded maps in tcpip and main
- `verifiedNodeIDs map[topic‖IPv4]Address` (handshake.go:366-379): one write per successful handshake, keyed by transport IP; never deleted, never read. Growth: per distinct source/destination IP that completes a handshake (x4 topics).
- `connRate map[IPv4]*rateWindow` (helper.go:372, :455-467): an entry per IP per inbound accept attempt (non-whitelisted) AND per outbound dial target; deleted only by `pruneRateLimits` on a ban (:471-481). Growth: per distinct IP ever connecting/dialled.
- `msgRate map[{IPv4,class}]*rateWindow` (:370, :426-452): per source IP x 2 classes per received message; deleted only on ban. Growth: per distinct IP that completed a handshake and sent a frame.
- `lastReconnect map[topic‖key]time.Time` (cmd/mining/main.go:308-325): one per `ChanPeer` notification key (topic + transport IP or handle); never deleted. Growth: per distinct (topic, IP/handle) that dropped.
- For comparison, bounded: `lastInbound` (pruned >64, recieverTcpService.go:89-106), `banHistory` 4096, handles 65534, `pendingHandshakesPerIP` (deleted at 0).

### E7. Minor list
- m-2 (provisional body livelock residue): `StoreProvisionalBody` stores a non-verifying requested `bx` body only into an empty D0 record; the first stored copy stands (poolBodies.go:610-648; handler services/transactionServices/onmessage.go:433-480). After block application fails on its signature, `DropProvisionalBody` deletes the D0 body but KEEPS the mark (poolBodies.go:724-748) so it can be re-asked (`reRequestProvisional`, syncService/missingtx.go:340-360, avoiding the recorded supplier). The next unverifiable copy to arrive is again whoever sends first, and any peer may push `bx` for an expected hash unasked (expectation is per hash, not per peer). Only for bodies whose sender's key registers earlier in the same batch.
- m-4 (dropped frames invisible): `dispatch` ignores `enqueue`'s bool (listenerTcpService.go:241-245; `enqueue` returns false when the per-connection queue (64 frames / one topic cap of bytes) or the topic budget (8 x cap) is full or the sender stopped, sender.go:258-315); `LoopSend` ignores `dispatch`'s result (:176-193); services only learn whether their channel send succeeded (`Send` in each service, e.g. serviceNonce.go:440-465, serviceSync.go:510-520). Re-ask bounds today: header request 1 s / 15 s, bt retry 30 s, st via sync.
- m-6 (unguarded genesis Verify): genesis/genesis.go:509 (`bh.Verify` creating the genesis header), :746 (`t.VerifyGenesis` creating a genesis tx), :876 (`tx.VerifyGenesis` in config signing/verification), :897 (`bh.Verify` header check) run without `GuardLocalFault`/recover; a registry `StorageError` panic there is a raw panic at start-up (genesis creation / genesisTool), not a classified local fault.
- m-7 (`filterUnbuildable` keeps a withdrawal draw): inside the per-transaction `judge` closure (blocks/processTransaction.go:247ff, run by `GuardLocalFault` at ~:376 which counts `heldBack`), the reward-withdrawal draw `withdrawn.draw(sender, n, amount)` happens at :322-325 and mutates `rewardWithdrawals` (:734-747) before later checks that can fault and hold the transaction back - `KeyRegistrationDead` (:328-333), `ownStakeOp` (:336-339), `admitKeyRegistration` (:340-342). A fault after the draw leaves the amount drawn for the rest of the candidate, so a later withdrawal of the same (staker, delegated account) can be held back too. Fault case only.

---

## F. Other wire issues a v2 bump could fix at once (listed, not designed)

1. No version field or negotiation anywhere: the only version marker is the transcript tag "QWID-P2P-HS-v1" (handshake.go:33) and the HKDF info "QWID-P2P-ENC-v1" (:60); msg1 has no magic. Any future change is another flag day unless msg1 carries a version.
2. KEM algorithm is per-binary (`selectKEMAlg`, :47-58: ML-KEM-768 or Kyber768) and neither announced nor in the transcript; a mismatch surfaces as record decrypt failures, not a handshake error.
3. Neither the transcript nor the KDF carries role, topic, ChainTag or the peer's id (A1/A2); the signature is not domain-separated through `common.SigningMessage` like every other QWID signature. The KDF uses only `ss` and the nonces (`deriveSessionKeys` :63-75), not a transcript hash.
4. No key confirmation: no message proves possession of the session keys; the responder publishes the connection after verifying sigI only (recieverTcpService.go:408), and a key mismatch is detected at the first record.
5. Responder does a KEM encapsulation and a signature for an unauthenticated msg1 (handshake.go:288-297) - pre-auth CPU per connection (C).
6. Presented public key is not checked against the length of any enabled scheme before hashing it into an id (:220, :273); `verifyPeer` then tries schemes by length. Self-presentation (`peerPub == self.PubKey`) is not refused on any topic.
7. Record layer: header length is not AEAD-authenticated (only implicitly via the tag) and a bad length is not sticky (B); no AAD; no close-notify, so a clean TCP FIN between records is indistinguishable from truncation at the record layer (the frame assembler detects only a frame cut mid-way); no rekey; the 64-bit counter has no overflow check (`readCtr++`/`writeCtr++`, encryptedconn.go:74, :113; unreachable in practice, never checked).
8. Record size 16 KiB (`maxRecordPayload`, :15) is fixed by both ends: a change needs both sides; the frame layer (`MessageInitialization` 4 bytes ‖ BE uint32 length, peerHandle.go:419-434) sits inside records and duplicates the length framing.
9. Handshake framing reuses a 4-byte length with a 16 KiB cap whose overflow is a ban string (A5); a larger future key (e.g. MAYO-5 primary, 5554 B) still fits, but a combined pub+KEM+sig over 16 KiB would be banned by old readers.
10. Error classification by substring (`isHandshakeProtocolViolation`, :24-31) - any new error text containing "signature invalid" becomes a ban.
11. Node id is the primary-key id, independent of the chain identity and of the registry (A1); it changes on a primary scheme replacement (new handle for the same peer). No pinning (S1-10).

---

## Open questions for the designer

1. Version signalling: put an explicit magic/version first in msg1 (must make v1 fail "malformed", A5) and refuse v1 silently on v2 - or rely on the transcript change alone (then v1/v2 ban each other on "signature invalid")?
2. Which fields go into the v2 transcript: role byte, topic, ChainTag, both ids (initiator can bind the responder's id only in msg3), KEM alg name, a hash of both KEM messages, a version? Also into the KDF (transcript hash as salt/info)?
3. Should the responder refuse `peerPub == self.PubKey` outright on every topic (and on SS require it), independent of the role byte?
4. Key confirmation: add a MAC'd finished message, or accept implicit confirmation by the first record?
5. Should the handshake signature move to `common.SigningMessage(KindP2P, H(transcript))` (ChainTag-bound, covered by the sig-guard scan), and is a network-mismatch handshake failure ban-free?
6. KEYS-06: close on the first decrypt/length failure in both loops, or keep the outbound loop's 11-try re-dial for other errors? Does ErrUnexpectedEOF count as sticky?
7. KEYS-07: per-message deadline (msg1 within 2-3 s?), larger global cap, reserved slots for WHITELIST_IP / CLI peers / IPs we dial (no validator-IP registry exists), per-/24 bucket - and should the pending count become per topic?
8. GENESIS-06: is refusing guards older than process start acceptable given the queued `InRPC` path (D)? Add a node id to the signed RPC bytes (which id - wallet address, ChainTag only)?
9. PJ journal: change keys to big-endian height (fresh-DB flag day is acceptable on stage 3B? 3B is not a genesis change) or keep LE and bound the start-up sweep another way (e.g. a "highest journaled height" meta key)? Prune entries below tip - SnapshotRetentionBlocks?
10. SO_SNDBUF: cap peer sockets (except loopback/self) at what value, given autotune loss on long-RTT paths, or make stallConn count delivered bytes (TCP_INFO / SIOCOUTQ) instead?
11. Stale handles: give `RecycleTopicConnection`/`DropTopicConnection` the node id (owner check under PeersMutex) or make handles never reused while any service may hold them?
12. Do the unbounded maps (`verifiedNodeIDs`, `connRate`, `msgRate`, `lastReconnect`) get TTL sweeps or caps, and should `verifiedNodeIDs` be removed (write-only)?
