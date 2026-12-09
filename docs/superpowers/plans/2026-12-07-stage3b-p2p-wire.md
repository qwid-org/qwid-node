# Stage 3B: P2P wire - Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Close KEYS-05, GENESIS-05, KEYS-06, KEYS-07, the open part of GENESIS-06 and the ten items stage 3A deferred, so that a peer cannot be mistaken for another node (or for this node), a damaged record ends its connection, a handful of addresses cannot occupy every handshake slot, and the tables and scans that grow with history are bounded.

**Architecture:** The handshake becomes v2 in ONE task (flag day, no v1 acceptance): msg1 opens with a clear prelude (magic, version, topic, network, KEM) that the responder checks before any KEM or signature work; both sides sign `common.SigningMessage(KindP2P, H(T))` over a transcript binding role, topic, KEM, both nonces, KEM material and both ids; the session keys are salted with the transcript. Then node-local hardening: per-topic handshake slots with a reserved share and per-message deadlines, a sticky record failure that ends the lifecycle through the throttled re-dial, a restart-bound RPC guard, and the 3A leftovers (send buffer, stale handles, header-request bookkeeping, the `PJ` journal meta keys, small pool/block items, bounded tables).

**Tech Stack:** Go (`unset GOROOT; /usr/local/go/bin/go`), RocksDB, liboqs (Falcon-512, MAYO-5, ML-KEM-768). Module `github.com/qwid-org/qwid-node`.

**Spec:** `docs/superpowers/specs/2026-12-07-stage3b-p2p-wire-design.md` (binding: byte layouts, numbers, rules). Code facts: `docs/superpowers/specs/2026-12-07-stage3b-recon.md`, `docs/superpowers/specs/2026-12-07-stage3b-builder-check.md`. Line numbers below are at base da05a39 and drift as tasks land - search by function name.

## Global Constraints

- No consensus change: no block, transaction or nonce that was valid becomes invalid or the reverse; `Check*`/`Verify*` verdicts unchanged.
- No database format change: `PJ` journal keys stay `"PJ" ‖ LE(height) ‖ keyID(20)`; only the new meta keys `"PJ"+"TOP"` and `"PJ"+"CUT"` are added. A database written before 3B must start and run (absent meta key = the pre-3B behaviour once, then the key is written). No new genesis.
- Flag day: a 3B node speaks handshake v2 only and accepts no v1 hello anywhere, in production or test code. No dual acceptance, no activation height.
- Penalties: a handshake refusal for version, topic, network, KEM, self/not-self, timeout or a malformed field charges NOBODY (no `BanIP`, no `ReduceTrustRegisterPeer`). Exactly one charge (`BanIP`, as today) for a signature that does not verify under the presented key (`ErrHandshakeSignature`) and for an oversized handshake frame (`ErrHandshakeFrameTooLarge`). A corrupt record charges nobody.
- Lock orders established by 3A: `PeersMutex -> handleMutex -> senderMutex`; `BlockMutex -> body stripe -> tp.rwmutex`. No I/O (socket read/write, RocksDB) under a tcpip lock. `IsOperatorChosenSource` takes `PeersMutex.RLock`: call it before taking any other tcpip lock.
- Every new table or map is bounded by a named constant with a test of the bound. No new unbounded map or queue.
- Go: `unset GOROOT; /usr/local/go/bin/go`; never `-mod=mod`. Tests, `go run` and binaries NEVER run with the real HOME: `export HOME=$(mktemp -d)` holding `.qwid/.env` with exactly `DELEGATED_ACCOUNT=1`, `REWARD_PERCENTAGE=200`, `NODE_IP=127.0.0.1`, `HEIGHT_OF_NETWORK=0`. Packages that touch wallets keep their `TestMain` with `internal/testhome`. Because `NODE_IP=127.0.0.1` makes loopback `MyIP` (self and whitelisted), a test that needs a FOREIGN source passes a documentation address (198.51.100.x / 203.0.113.x) explicitly, never 127.0.0.1.
- Never touch `~/.qwid`, `docs/releases/`, `genesis/config/genesis.json`, or anything outside the worktree.
- Commits: local only, never push, no bare `git stash`. Message starts `AUD5-3B-<n> ` and ends with the line `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>` (the model that writes the commit, if the controller says otherwise).
- Before each commit: `go build ./...`, `go vet` of touched packages, tests of touched packages; the full `go test ./... -count=1` at the end of each task; `-race` on `./tcpip` and `./services/...` for Tasks 1-3, 5-7.
- Tests first; each guard test is seen failing (or not compiling) before its fix.
- CLAUDE.md, README and the verification table are changed in Task 11 only.

## Review Focus

1. **A v1 peer and a wrong-network peer against a v2 node.** Neither side may ban the other, and the v2 responder must refuse before any KEM or signature work. Pinned by `TestV1AndV2NeverBanEachOther` and `TestWrongNetworkRefusedUncharged` (Task 1).
2. **Our own self-nonce link** under the self rule (SS requires our key, other topics refuse it), the 3A supervisor (`selfNonceLinkNeedsDial`) and R20 (a banned source admitted on 17023), and with the slots full. Pinned by `TestOwnSelfNonceLinkUnderV2` (Task 1) and `TestOwnSelfLinkGetsReservedSlot` (Task 2).
3. **A read timeout in the middle of a record followed by a good read** must not trip the sticky failure (S1-08 resume). Pinned by `TestTimeoutMidRecordThenGoodRead` (Task 3).
4. **A pre-3B database at first start**: no `PJ`+`TOP`, no `PJ`+`CUT`. Pinned by `TestPre3BDatabaseSweepsOnceThenWritesTop` and `TestPruneFromAbsentCut` (Task 8).
5. **A registry write failing between the `PJ`+`TOP` raise and the entry**, and a stop after the entry before the block is stored. Pinned by `TestJournalTopRaiseFailureWritesNothing` and `TestStopAfterEntryUndoneAtStartup` (Task 8).

---

### Task 1: handshake v2 - prelude, cheap refusals, self rule, transcript, keys (KEYS-05, GENESIS-05, design section 1)  [L]

Why one task: a v2 prelude with the v1 transcript (or the reverse) is a wire state no node will ever run; the wire goes v1 -> v2 here completely, with every test fixture that handshakes and the removal of the node's own dials (they would fail the self rule).

**Files:**
- Modify: `tcpip/handshake.go` (whole file: `isHandshakeProtocolViolation` :24, `handshakeDomainTag` :33, consts :35-39, `handshakeEncInfo` :60, `deriveSessionKeys` :63, `handshakeTranscript` :97, `readFrame` :118, `verifyPeer` :149, `HandshakeInitiator` :173, `HandshakeResponder` :252)
- Create: `tcpip/handshakeErrors.go` (typed errors, `handshakePenalised`, refusal log limiter)
- Modify: `tcpip/recieverTcpService.go` `Accept` :290 (goroutine no longer logs the handshake error), `completeInboundHandshake` :337-357 (pass topic; penalty via `handshakePenalised`; log via `logHandshakeRefusal`)
- Modify: `tcpip/listenerTcpService.go` `StartNewConnection`: first dial :339-348, re-dial :546 and :564-570 (pass topic; `handshakePenalised`)
- Modify: `common/chainTag.go` :13-18 (add `KindP2P`)
- Modify: `common/sigguard_test.go` (new test)
- Modify: `cmd/mining/main.go` :274-277 - delete `go nonceService.StartSubscribingNonceMsg(tcpip.MyIP)`, `go transactionServices.StartSubscribingTransactionMsg(tcpip.MyIP)`, `go syncServices.StartSubscribingSyncMsg(tcpip.MyIP)`; fix the comment of `needsBootstrap` (:549-557: there is no self-connection on the sync topic any more)
- Modify: `tcpip/testhome_main_test.go` (`common.SetChainTag([32]byte{0x7E, 0x57, 0x7A, 0x67})` before `testhome.Run`, as `cmd/webui/handlers/main_test.go:17`)
- Existing tests that change: `tcpip/handshake_test.go` (all of `TestHandshakeRejectsTamperAndReplay`, `TestHandshakeTranscriptBindsKEMMaterial`, `TestHandshakeTranscriptDomainSeparated` - the v1 tag pin is REPLACED by `TestHandshakeTranscriptV2Layout`; the others: new arity), `tcpip/accept_concurrency_test.go:62` (arity), `tcpip/aud5_3a9_selfnonce_test.go` (:61, :90-135, :215-310: arity; in `TestSelfNonceDialRefusesOtherNode` and the re-dial half of `TestSelfNonceRedialRefusalAsksReconnect` the foreign responder now refuses first - assert its `HandshakeResponder` error `errors.Is(err, ErrHandshakeNotSelf)` instead of "the other end saw EOF"; still nothing registered and, for the re-dial, a ChanPeer notification), `tcpip/connection_lifecycle_test.go:143-152` (`isHandshakeProtocolViolation` is gone: rewrite as `TestHandshakePenaltyOnlyForSignatureAndOversize`)
- Test: `tcpip/aud5_3b1_handshake_v2_test.go`, `cmd/mining/selfdial_test.go`

**Interfaces:**
- Consumes: `common.SigningMessage(kind string, hash []byte) ([]byte, error)` (common/chainTag.go:64), `common.ChainTag()`, `common.CalcHashToByte`, `common.BytesToLenAndBytes`/`BytesWithLenToBytes`, `common.PubKeyToAddress(pub, true)`, `oqs.SchemesForPubKeyLength(n)`, `kemAlg` (handshake.go:45), `wallet.Verify`.
- Produces:
  - `common.KindP2P = "QWID-p2p-v2"`.
  - Sentinels in `tcpip/handshakeErrors.go` (all `errors.New`, returned wrapped with `%w` and detail): `ErrHandshakeVersion` (text: "peer speaks another handshake version - upgrade it"), `ErrHandshakeTopic`, `ErrHandshakeNetwork` ("peer is on another network"), `ErrHandshakeKEM`, `ErrHandshakeSelf` (a peer presented this node's own key on a topic other than SS), `ErrHandshakeNotSelf` (SS: a peer that is not this node), `ErrHandshakeMalformed`, `ErrHandshakeSignature`, `ErrHandshakeFrameTooLarge` (from `readFrame`), `ErrHandshakeNoChainTag`.
  - `func handshakePenalised(err error) bool` = `errors.Is(err, ErrHandshakeSignature) || errors.Is(err, ErrHandshakeFrameTooLarge)`; replaces `isHandshakeProtocolViolation` at all three call sites.
  - `func logHandshakeRefusal(ip [4]byte, err error)`: one line per source IP per `handshakeRefusalLogInterval` (10 min); version and network refusals prefixed `WARNING:`; the limiter map holds at most `maxHandshakeRefusalLogEntries = 4096` IPs (entries older than the interval go first, then the oldest). Every inbound handshake failure is logged through it (and only through it).
  - Constants: `handshakeMagic = [4]byte{'Q','W','P','2'}`, `handshakeVersion byte = 2`, `handshakeTranscriptTag = "QWID-P2P-HS-v2"`, `handshakeEncInfo = []byte("QWID-P2P-ENC-v2")`, `roleInitiator byte = 'I'`, `roleResponder byte = 'R'`.
  - `func networkTag() ([8]byte, error)`: the first 8 bytes of `common.ChainTag()`; `ErrHandshakeNoChainTag` while unset.
  - `func encodeHello(topic [2]byte, netTag [8]byte, kem string, pub, nonceI, kemPubI []byte) []byte` = `"QWP2" ‖ 0x02 ‖ topic(2) ‖ netTag(8) ‖ LB(kem) ‖ LB(pub) ‖ nonceI(32) ‖ LB(kemPubI)`; `type hello struct{ topic [2]byte; netTag [8]byte; kem string; pub, nonce, kemPub []byte }`; `func parseHello(b []byte) (hello, error)` - fewer than 5 bytes, another magic or another version -> `ErrHandshakeVersion`; a short or bad field after it -> `ErrHandshakeMalformed`.
  - `func handshakeTranscript(role byte, topic [2]byte, kem string, nonceI, nonceR, kemPubI, kemCt []byte, idI, idR common.Address) []byte` = `LB("QWID-P2P-HS-v2") ‖ role ‖ topic ‖ LB(kem) ‖ nonceI ‖ nonceR ‖ LB(kemPubI) ‖ LB(kemCt) ‖ idI(20) ‖ idR(20)`; role 0 is the KDF variant.
  - `func signTranscript(self HandshakeIdentity, t []byte) ([]byte, error)`: `h := CalcHashToByte(t)`, `msg := common.SigningMessage(common.KindP2P, h)`, `self.Sign(msg)`. `func verifyPeer(t, sig, peerPub []byte) bool`: same `msg`, then today's two-stage scheme fallback on `msg`.
  - `func deriveSessionKeys(ss, salt []byte, initiator bool) (*SessionKeys, error)` with `salt = CalcHashToByte(handshakeTranscript(0, ...))`, info `handshakeEncInfo`; direction split as today.
  - `HandshakeInitiator(c net.Conn, self HandshakeIdentity, topic [2]byte) (common.Address, *SessionKeys, error)` and `HandshakeResponder(c net.Conn, self HandshakeIdentity, topic [2]byte) (common.Address, *SessionKeys, error)`. Messages: msg1 = `encodeHello(...)`; msg2 = `LB(pubR) ‖ nonceR ‖ LB(kemCt) ‖ LB(sigR)` (unchanged layout); msg3 = `LB(sigI)`. `sigR` signs the transcript with role 'R', `sigI` with role 'I'; both carry `idI` and `idR`.
  - Responder order (closes on the first failure; NOTHING expensive before the last cheap check): ChainTag set (else `ErrHandshakeNoChainTag`, nothing read) -> read msg1 (frame cap -> `ErrHandshakeFrameTooLarge`) -> magic/version -> topic == listener topic -> netTag == ours -> kem == `kemAlg` -> rest parses -> `len(oqs.SchemesForPubKeyLength(len(pub))) > 0` (else `ErrHandshakeMalformed`) -> self rule (topic != SS and `idI == self.Address` -> `ErrHandshakeSelf`; topic == SS and `idI != self.Address` -> `ErrHandshakeNotSelf`) -> KEM encapsulation, sign, msg2 -> msg3 -> `verifyPeer` (`ErrHandshakeSignature`).
  - Initiator: ChainTag first; after msg2: parse, key length, the same self rule on `idR`, `verifyPeer` BEFORE decapsulation (as today), keys, msg3. The NETWORK-04 checks after the handshake in `completeInboundHandshake` and `StartNewConnection` stay as they are.
  - Test counter: `var kemEncapsulations atomic.Int64`, incremented by the responder right before `EncapSecret`.

- [ ] **Step 1: Write the failing tests**

`tcpip/aud5_3b1_handshake_v2_test.go` (identities from `newTestIdentity`; a counting identity wraps `Sign` and counts calls; pipes via `net.Pipe`):
- `TestHandshakeV2RoundTripEveryTopic`: for N, T, B two different identities; for SS the same identity on both ends: both sides return the other's id, session keys match (a record written with one side's `newEncryptedConn` reads on the other).
- `TestHandshakeTranscriptV2Layout` (replaces the v1 pin): with fixed inputs, `handshakeTranscript('I', NonceTopic, "ML-KEM-768", nI, nR, kp, kc, a, b)` equals the bytes built by hand from the layout above (`bytes.Equal`), and differs from the same call with role 'R', topic T, kem "Kyber768", `a`/`b` swapped.
- `TestHelloRefusedBeforeKEMWork` (table: v1 hello `LB(pub897) ‖ nonce ‖ LB(kemPub)`; magic "QWP1"; version 3; topic T on an N responder; netTag of another tag; kem "Kyber768" when `kemAlg` is "ML-KEM-768" (skip otherwise); a 100-byte key; our own key on N; a foreign key on SS; a hello cut after the netTag): responder returns `errors.Is(err, <expected sentinel>)`; `kemEncapsulations` unchanged; responder identity's sign count 0; `handshakePenalised(err) == false`.
- `TestV1AndV2NeverBanEachOther` (Review Focus 1): (a) the v1 hello above against `completeInboundHandshake(NonceTopic, conn, ip198)` over a real loopback TCP pair -> `IsIPBanned(ip198)` false and the refusal is `ErrHandshakeVersion`; (b) v2 msg1 for a 5554-byte (MAYO-5 sized) key: frame length <= `maxHandshakeFrame`, and `binary.BigEndian.Uint32(body[:4]) > uint32(len(body)-4)`, i.e. a v1 parser (`BytesWithLenToBytes(body)`) errs - v1 logs "malformed initiator hello", which its ban strings do not match (assert the error text contains neither "signature invalid" nor "exceeds").
- `TestWrongNetworkRefusedUncharged` (Review Focus 1): a hello built with `encodeHello` and the netTag of another ChainTag (the process holds one tag, so the peer is emulated at the byte level), sent to `completeInboundHandshake(NonceTopic, conn, ip198)` -> `ErrHandshakeNetwork`, no ban of the passed ip, sign count 0.
- `TestReflectionRefused`: (a) an attacker initiator presenting the responder's own public key on N -> `ErrHandshakeSelf` before KEM work; (b) on SS (self allowed) the attacker sends back the responder's `sigR` as msg3 -> `ErrHandshakeSignature`.
- `TestSignatureBindsChainTagRoleTopicIDs`: `sig := signTranscript(id, T)`; `verifyPeer(T, sig, id.PubKey)` true; false for T with role swapped, topic changed, idR changed, KEM name changed; false after `common.SetChainTagForTest(t, otherTag)`.
- `TestSessionKeysDependOnTranscript`: salts from transcripts differing only in topic give different keys.
- `TestHandshakeChargesOnlySignatureAndOversize`: through `completeInboundHandshake` with explicit foreign ips: a bad msg3 signature bans its ip once; a frame header of 16 KiB+1 bans its ip once; a v1 hello, a wrong topic and a peer that closes after msg1 ban nothing (clean up with the helpers of `aud5_3a9_ban_escalation_test.go`, `fakeBanClock`).
- `TestHandshakeWithoutChainTagSignsNothing`: `common.ClearChainTagForTest`; both sides return `ErrHandshakeNoChainTag`; sign counts 0; the responder read nothing (the initiator's write blocks/fails - use a deadline).
- `TestOwnSelfNonceLinkUnderV2` (Review Focus 2): `withListenerWallet`, listener on SS (`setPortForTest`), `StartNewConnection(127.0.0.1, recv, SelfNonceTopic)` registers the link (`tcpConnections[SS]` and `outboundConns[SS]` hold it) and `selfNonceLinkNeedsDial()` is false; repeat with the source temporarily banned (`BanIP(127.0.0.1)` is a no-op for a whitelisted address - use the R20 path: `admitInbound(SelfNonceTopic, ip198)` with ip198 banned returns true, as `TestBannedSourceAdmittedForOwnSelfNonceLink` does) - the self rule does not refuse our own key on SS.

`common/sigguard_test.go` - `TestTcpipSignsOnlySigningMessages`: parse every non-test `.go` file of `tcpip/`; for every call `wallet.Verify(x, ...)` and every `.Sign(x)` call, `x` must be an identifier assigned in the same function from a call to `common.SigningMessage(...)` (the first result). Exact allowlist: `tcpip.activeWalletIdentity` (its closure adapts the wallet signer; it signs what `signTranscript` hands it). Fails if an allowlisted function no longer has the call, and if `KindP2P` is not referenced in `tcpip/`.

`cmd/mining/selfdial_test.go` - `TestNoSelfDialsOnPeerTopics`: source scan of `cmd/mining/main.go`: no call of `StartSubscribingNonceMsg`, `StartSubscribingTransactionMsg` or `StartSubscribingSyncMsg` with the argument `tcpip.MyIP`.

- [ ] **Step 2: Run them to verify they fail**

Run: `unset GOROOT; /usr/local/go/bin/go test ./tcpip ./common ./cmd/mining -run 'V2|Hello|V1AndV2|WrongNetwork|Reflection|BindsChainTag|DependOnTranscript|ChargesOnly|WithoutChainTag|OwnSelfNonceLinkUnderV2|TcpipSignsOnly|NoSelfDials' -count=1`
Expected: build failure (undefined sentinels, wrong arity).

- [ ] **Step 3: Implement** the handshake as specified; `readFrame` returns `ErrHandshakeFrameTooLarge` wrapped; callers pass `topic`; `completeInboundHandshake` bans only when `handshakePenalised`, logs through `logHandshakeRefusal(ip, err)`; the goroutine in `Accept` (:326-331) stops printing the returned handshake error; `StartNewConnection` (first dial and re-dial) bans only when `handshakePenalised`; for `ErrHandshakeNotSelf` on SS it logs today's NODE_IP_SELF_NONCE warning. Delete the three self dials in `cmd/mining/main.go`. Update the existing tests listed under Files.

- [ ] **Step 4: Run** the Step 2 command - PASS; then `go build ./... && go vet ./tcpip ./common ./cmd/mining && go test ./tcpip ./common ./cmd/mining -count=1 -race`.

- [ ] **Step 5: Full suite and commit** - `AUD5-3B-1 handshake v2: versioned hello refused cheaply and without a charge, self rule, transcript bound to role, topic, KEM, ids and ChainTag (QWID-p2p-v2); node's own dials on N/T/B removed`.

---
### Task 2: handshake deadlines and per-topic slots with a reserved share (KEYS-07, design sections 1 "Deadlines" and 3)  [M]

**Files:**
- Modify: `tcpip/handshake.go` `HandshakeResponder` / `HandshakeInitiator` (deadlines; the constants block :35-39)
- Modify: `tcpip/recieverTcpService.go` `Accept` :290-333 (privilege decided before any lock), slot bookkeeping :424-453 (`maxPendingHandshakes`, `pendingHandshakes`, `tryReserveHandshake`, `releaseHandshake`), `inboundPerSourceCapReached` :839-852 (unchanged rule, reads `pendingHandshakesPerIP`)
- Existing tests that change: `tcpip/accept_concurrency_test.go` `TestHandshakeSlotsAreBoundedPerSource` :69 (new arity: `tryReserveHandshake(NonceTopic, ip, false)` / `releaseHandshake(NonceTopic, ip, false)`)
- Test: `tcpip/aud5_3b2_slots_deadlines_test.go`

**Interfaces:**
- Consumes: Task 1's `HandshakeResponder(c, self, topic)`, `handshakePenalised`; `IsOperatorChosenSource(topic, ip)` (peerscope.go:103, takes `PeersMutex.RLock`); `IsSelfIP(ip)` (loopback, `MyIP`, `MyIPSelfNonce`).
- Produces:
  - Deadlines as package variables holding the design's values (tests shorten them with `setHandshakeTimeoutsForTest(t, hello, finish, total time.Duration)`): `handshakeHelloTimeout = 5 * time.Second` (responder: msg1 must arrive within it), `handshakeFinishTimeout = 5 * time.Second` (responder: msg3 within it after msg2 was written), `handshakeTimeout = 10 * time.Second` (whole exchange, both roles; the initiator keeps only this). Responder deadlines: msg1 read `min(start+hello, start+total)`; processing and msg2 write `start+total`; msg3 read `min(msg2Written+finish, start+total)`. All on the RAW conn; the existing `defer c.SetDeadline(time.Time{})` clears them. A deadline expiry is an ordinary error: never penalised.
  - Slots: `maxPendingHandshakesPerTopic = 32`, `reservedHandshakeSlots = 8` (so foreign sources hold at most 24 per topic), `maxPendingHandshakesPerIP = 4` across ALL topics (unchanged). State: `pendingHandshakes map[[2]byte]int`, `pendingForeignHandshakes map[[2]byte]int`, `pendingHandshakesPerIP map[[4]byte]int` (deleted at 0), all under `pendingHandshakesMutex`. The self-nonce topic has its own 32 like every topic.
  - `func tryReserveHandshake(topic [2]byte, ip [4]byte, privileged bool) bool`: false if `pendingHandshakes[topic] >= 32`, or `!privileged && pendingForeignHandshakes[topic] >= 24`, or `pendingHandshakesPerIP[ip] >= 4`; otherwise counts all that apply. `func releaseHandshake(topic [2]byte, ip [4]byte, privileged bool)`.
  - In `Accept`: `privileged := IsOperatorChosenSource(topic, ip) || IsSelfIP(ip)`, computed before `tryReserveHandshake` and before `pendingHandshakesMutex` is taken; nothing is exempt from the count (whitelisted sources included).

- [ ] **Step 1: Write the failing tests** (`tcpip/aud5_3b2_slots_deadlines_test.go`; foreign sources are 198.51.100.x, never 127.0.0.1):
- `TestForeignSourcesCapPerTopic`: 6 foreign IPs x 4 reservations on N -> all granted; a 7th foreign IP refused on N; a privileged reservation on N granted until N holds 32 in total, the 33rd refused; a foreign reservation on T still granted. Release everything; counters back to 0 and `pendingHandshakesPerIP` empty (bound).
- `TestPerIPLimitAcrossTopics`: one IP with 2 on N, 1 on T, 1 on B -> a 5th on any topic refused, privileged or not.
- `TestOwnSelfLinkGetsReservedSlot` (Review Focus 2): 24 foreign on SS; `tryReserveHandshake(SelfNonceTopic, MyIPSelfNonce, true)` granted; 32 on N do not affect SS.
- `TestOperatorPeerHandshakesBehind24Foreign`: listener on N (`setPortForTest`, `withListenerWallet`); 24 foreign slots taken directly with `tryReserveHandshake`; a real `HandshakeInitiator` from 127.0.0.1 (self address, privileged) completes within 2 s; a dial counted as foreign is refused (`Accept` returns "too many handshakes in progress", nothing banned).
- `TestResponderHelloDeadline`: timeouts (200 ms, 200 ms, 1 s); a client that connects and sends nothing -> `HandshakeResponder` returns a timeout error after ~200 ms (< 500 ms), `handshakePenalised` false, `kemEncapsulations` unchanged.
- `TestResponderFinishDeadline`: a client sends a valid hello, reads msg2, never sends msg3 -> the responder returns within ~200 ms of writing msg2.
- `TestResponderTotalDeadline`: hello sent at 150 ms with finish 1 s and total 300 ms -> returns by ~300 ms.
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./tcpip -run 'ForeignSourcesCap|PerIPLimitAcross|OwnSelfLinkGetsReserved|OperatorPeerHandshakesBehind|ResponderHelloDeadline|ResponderFinishDeadline|ResponderTotalDeadline|HandshakeSlotsAreBounded' -count=1` - FAIL (arity, undefined helpers).
- [ ] **Step 3: Implement** as specified.
- [ ] **Step 4: Run** PASS (also `-race`); build, vet, `go test ./tcpip -count=1`.
- [ ] **Step 5: Full suite and commit** - `AUD5-3B-2 handshake hello and finish deadlines; 32 pending handshakes per topic with 8 reserved for operator-chosen and own addresses`.

---

### Task 3: a failed record ends the connection (KEYS-06, design section 2)  [M]

**Files:**
- Modify: `tcpip/encryptedconn.go` `encryptedConn` struct :23-39, `Read` :90-123
- Modify: `tcpip/recieverTcpService.go` `receiveWithin` :511-540 (new sentinel), the comment of `Receive` :501-508 (wrong today: the outbound loop does continue past a decrypt failure)
- Modify: `tcpip/listenerTcpService.go` `StartNewConnection` receive loop (the `<-ERR->` branch :524-621 and `<-CLS->` :622-626)
- Modify: `tcpip/peerHandle.go` `acceptedReceiveLoop` :701-711
- Existing tests that change: `tcpip/aud5_3a9_selfnonce_test.go` `TestSelfNonceRedialRefusalAsksReconnect` (:265) drives the in-loop re-dial with junk records; after this task a junk record ends the lifecycle instead. Drive the re-dial with transient errors: close the dialer's own stream (`outboundConns[SelfNonceTopic][ip].Close()` under `PeersMutex`) so reads fail with a non-corrupt error; the rest of the test stands.
- Test: `tcpip/aud5_3b3_sticky_record_test.go`

**Interfaces:**
- Consumes: Task 1's `HandshakeResponder(c, self, topic)` (the outbound-loop test needs a responder of another identity on N).
- Produces:
  - `tcpip.ErrRecordCorrupt = errors.New("encrypted record corrupt")`. `encryptedConn` gains `broken error`. In `Read`: if `broken != nil` return it at once; a bad record length (:102-104) or a failed `Open` (:114-117) sets `broken = fmt.Errorf("%w: <cause>", ErrRecordCorrupt)` and returns it. Errors of `readMore` (timeouts, `io.EOF`, `io.ErrUnexpectedEOF`, resets) are NEVER sticky and keep the S1-08 resume state.
  - `receiveWithin`: `errors.Is(err, ErrRecordCorrupt)` -> `[]byte("<-BAD->")` (before the generic `<-ERR->`).
  - Outbound loop on `<-BAD->`: log once ("record from <peer> on topic XX failed authentication - connection closed, re-dial through discovery"), then exactly the `<-CLS->` exit: `receiveChan <- EXIT`, `cleanupOutbound()` (pointer-checked `CloseAndRemoveConnection`, sender stopped, ChanPeer notified - the 10 s cooldown in `cmd/mining/main.go` applies), return. Never the in-loop re-dial. `<-ERR->` keeps its 11 tries and in-loop re-dial.
  - Accepted loop: `<-BAD->` handled like `<-ERR->`, and additionally `conn.Close()` itself even when `acceptedConnections` holds another conn under the key.
  - No penalty anywhere for a corrupt record.

- [ ] **Step 1: Write the failing tests** (`tcpip/aud5_3b3_sticky_record_test.go`; build `encryptedConn` pairs as `encryptedconn_test.go` does):
- `TestCorruptRecordIsSticky`: a record with one ciphertext byte flipped -> `Read` errs with `errors.Is(err, ErrRecordCorrupt)`; the writer then sends a valid record -> `Read` still returns the same error.
- `TestBadLengthIsSticky`: a header declaring `maxRecordPayload+Overhead+1` -> `ErrRecordCorrupt`; later valid bytes -> still the error.
- `TestTimeoutMidRecordThenGoodRead` (Review Focus 3): half of a valid record, read deadline expires (timeout error, NOT `ErrRecordCorrupt`), the rest arrives -> the next `Read` returns the plaintext; then a second valid record reads too.
- `TestEOFNotSticky`: a clean close -> `io.EOF`; a close mid-record -> `io.ErrUnexpectedEOF`; neither wraps `ErrRecordCorrupt`.
- `TestReceiveWithinBadSentinel`: corrupt conn -> `receiveWithin` returns `<-BAD->`; timeout -> nil.
- `TestOutboundLoopEndsOnCorruptRecord`: `withListenerWallet`; a raw listener on N (`setPortForTest`) answers with `HandshakeResponder(c, newTestIdentity(t), NonceTopic)`, then writes one junk record (`4-byte length 64 ‖ 64 bytes`); `StartNewConnection(127.0.0.1, recv, NonceTopic)` returns within 3 s, `recv` got `EXIT`, `ChanPeer` got `N‖127.0.0.1`, the listener sees no second connection within 1 s (no in-loop re-dial), nobody banned.
- `TestAcceptedLoopClosesOnCorruptRecord`: `acceptedReceiveLoop` on a corrupt conn returns and the conn is closed (a further write on the peer side fails) though another conn is stored under the key.
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./tcpip -run 'Sticky|TimeoutMidRecord|EOFNotSticky|BadSentinel|EndsOnCorruptRecord|ClosesOnCorruptRecord|SelfNonceRedialRefusal' -count=1` - FAIL.
- [ ] **Step 3: Implement** as specified; correct the `Receive` comment.
- [ ] **Step 4: Run** PASS (also `-race`); build, vet, `go test ./tcpip -count=1`.
- [ ] **Step 5: Full suite and commit** - `AUD5-3B-3 a corrupt record breaks the connection for good; the outbound lifecycle ends and re-dials through discovery's cooldown`.

---

### Task 4: signed RPC requests are refused across a node restart (GENESIS-06 remainder, design section 4)  [S]

**Files:**
- Modify: `rpc/server/server.go` `ListenRPC` :87 (record the start), `acceptRPCGuard` :1648-1667
- Test: `rpc/server/aud5_3b4_guard_restart_test.go`; existing `rpc/server/s707_replay_test.go` must pass unchanged (start unset = no restart rule)

**Interfaces:**
- Consumes: `common.RPCGuardTime(guard)` (common/rpcGuard.go), `common.RPCGuardMaxAge`.
- Produces:
  - `var rpcStartSec atomic.Int64` (0 = not recorded); `func markRPCStart(sec int64)`; `ListenRPC` calls `markRPCStart(time.Now().Unix())` once, right before `net.Listen`.
  - `acceptRPCGuard(guard []byte, now int64) error`: after the age check and before the replay cache, `if s := rpcStartSec.Load(); s > 0 && t <= s` -> `errRPCSignedBeforeStart` (`errors.New("request was signed before this node started - send it again")`); nothing is stored in the cache for it.
  - `func setRPCStartForTest(t testing.TB, sec int64)` in the test file (restores 0).

- [ ] **Step 1: Write the failing tests**
- `TestGuardSignedBeforeStartRefused`: start = now; a guard with time now-5 and one with time now -> `errors.Is(err, errRPCSignedBeforeStart)`; a guard with time now+1 (checked at now+1) -> accepted; the refused guards are not in `rpcGuardSeen`.
- `TestGuardWithoutRecordedStartUnaffected`: start 0 -> a fresh guard accepted (as today).
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./rpc/server -run 'GuardSignedBeforeStart|WithoutRecordedStart|Replay' -count=1` - FAIL.
- [ ] **Step 3: Implement** as specified.
- [ ] **Step 4: Run** PASS; build, vet, `go test ./rpc/... -count=1`.
- [ ] **Step 5: Full suite and commit** - `AUD5-3B-4 a signed RPC request signed at or before the node's RPC start is refused`.

---
### Task 5: send buffer cap on peer sockets (design section 5 item 1)  [S]

**Files:**
- Modify: `tcpip/listenerTcpService.go` `StartNewConnection` first dial :323-324 and re-dial :539-540 (today `SetKeepAlive`/`SetKeepAlivePeriod`)
- Modify: `tcpip/recieverTcpService.go` `completeInboundHandshake` :381-382 (keepalive moves BEFORE `HandshakeResponder`, with the buffer)
- Test: `tcpip/aud5_3b5_sendbuf_test.go`

**Interfaces:**
- Produces: `const peerSendBufferBytes = 512 * 1024`; `func tuneTCPConn(c *net.TCPConn, topic [2]byte)`: `SetKeepAlive(true)`, `SetKeepAlivePeriod(30 * time.Second)`, and, unless `topic == SelfNonceTopic`, `SetWriteBuffer(peerSendBufferBytes)` (an error is logged, never fatal). The self-nonce link is recognised by its topic on both ends (its dial is `StartNewConnection(MyIPSelfNonce, ..., SelfNonceTopic)`, its accepting end the SS listener, which admits only this node since Task 1) - never by address: with NODE_IP_SELF_NONCE unset it dials the public NODE_IP. Called on every raw socket before its handshake: first dial, in-loop re-dial, inbound.

- [ ] **Step 1: Write the failing test** - `TestSendBufferCappedExceptSelfNonce`: a loopback listener; for topic N and for SS dial a `*net.TCPConn`, read `SO_SNDBUF` before and after `tuneTCPConn` via `SyscallConn().Control` + `syscall.GetsockoptInt(fd, SOL_SOCKET, SO_SNDBUF)`: on N the value changes and is `<= 2*peerSendBufferBytes`; on SS it is unchanged. Keepalive set on both (`TCP_KEEPIDLE`/`SO_KEEPALIVE` read back = on).
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./tcpip -run SendBufferCapped -count=1` - FAIL (undefined).
- [ ] **Step 3: Implement**; replace the three keepalive pairs with `tuneTCPConn(tcpConn, topic)`.
- [ ] **Step 4: Run** PASS; build, vet, `go test ./tcpip -count=1 -race`.
- [ ] **Step 5: Full suite and commit** - `AUD5-3B-5 512 KiB send buffer on peer sockets (not the self-nonce link), set before the handshake`.

---

### Task 6: stale handles - owner-checked recycle and drop, quiet death under one hold, fallback entries (design section 5 item 4)  [M]

**Files:**
- Modify: `tcpip/peerHandle.go` (new `PeerRef`, `RefOf` next to `handleNotOwnedBy` :333)
- Modify: `tcpip/listenerTcpService.go` `RecycleTopicConnection` :69, `DropTopicConnection` :94, `closeAndRemovePeerTopic` :104 (split into a `...Locked` variant), quiet-death branch of `StartNewConnection` :480-514
- Modify: `services/syncService/missingtx.go` `fallbackRequest` :72, `dueFallbackRequests` :83, `pruneFallbackLocked` :201, `fallbackRequestPending` :213, `requestMissingTxs` (var) :~303, `reRequestProvisional` :~340, `requestFallbackTxs` :372, `sendBodyRequests` :378 (recycles :406, :476)
- Modify: `services/syncService/onmessage.go` `OnMessage` :596 (capture `ref := tcpip.RefOf(addr)` at entry; :645 drop, :1149/:1152/:1419 requests), `services/syncService/serviceSync.go` stall watchdog :615-626
- Existing tests that change: `tcpip/drop_topic_test.go` (:17, :48, :71 wrap keys with `RefOf`), `tcpip/connection_lifecycle_test.go:100`, `services/syncService/aud5_3a7_provisional_test.go:46` (the replaced `requestMissingTxs` takes a `tcpip.PeerRef`; compare `peer.Key`). `aud5_2c9_sync_bodies_test.go:524` uses a keyed literal on a non-handle key - unchanged.
- Test: `tcpip/aud5_3b6_stale_handle_test.go`, `services/syncService/aud5_3b6_stale_handle_test.go`

**Interfaces:**
- Consumes: `handleNotOwnedBy(key, peerID)` (true only for a handle-range key not assigned to peerID; takes `handleMutex`, so callers may hold `PeersMutex`), `HandleForPeer`, `CloseAndRemoveConnection` (pointer-checked).
- Produces:
  - `type PeerRef struct { Key [4]byte; Owner common.Address }`; `func RefOf(key [4]byte) PeerRef` - the node id the handle belongs to NOW (zero Owner for a transport-IP key or an unassigned handle). Callers capture it when the record is made: the sync handler at the entry of `OnMessage` (the message's tag), the stall watchdog when it snapshots `GetPeersConnected`.
  - `func RecycleTopicConnection(topic [2]byte, ref PeerRef)` and `func DropTopicConnection(topic [2]byte, ref PeerRef)`: under ONE `PeersMutex` hold, if `handleNotOwnedBy(ref.Key, ref.Owner)` nothing is closed and (recycle) nothing is pushed on `ChanPeer` (one log line: the handle changed owner); otherwise as today (`closeAndRemovePeerTopicLocked`). A transport-IP key behaves exactly as today.
  - `func closeAndRemovePeerTopicLocked(topic [2]byte, key [4]byte) [][]byte` (caller holds `PeersMutex`); `closeAndRemovePeerTopic` keeps its signature for its other callers.
  - Quiet death: `func closeQuietOutbound(topic [2]byte, key [4]byte, peerID common.Address, conn net.Conn) [][]byte` - check (`handleNotOwnedBy`) and removal (own stream by pointer, or `closeAndRemovePeerTopicLocked`) under one `PeersMutex` hold; replaces :488-495. ChanPeer pushes stay outside the lock.
  - syncService: `fallbackRequest` gains `owner common.Address` (set from the `PeerRef` when the entry is made); `pruneFallbackLocked` and `fallbackRequestPending` also delete an entry whose `tcpip.PeerRef{Key: p, Owner: r.owner}.Stale()` is true (exported in tcpip: `func (r PeerRef) Stale() bool` = `handleNotOwnedBy(r.Key, r.Owner)`). `requestMissingTxs func(peer tcpip.PeerRef, hashes [][]byte, height int64) int`, `requestFallbackTxs(peer tcpip.PeerRef, ...)`, `sendBodyRequests(peer tcpip.PeerRef, ...)`, `reRequestProvisional(addr tcpip.PeerRef, ...)` (the peer it picks: `RefOf` at pick time); the fallback-peer substitution inside `sendBodyRequests` takes `RefOf(fallback)`.

- [ ] **Step 1: Write the failing tests**
`tcpip/aud5_3b6_stale_handle_test.go` (`resetHandlesForEviction`, `isolateConnMaps`; node ids A, B; one transport IP 198.51.100.20):
- `TestRecycleWithEvictedHandleDoesNothing`: `h := HandleForPeer(A, ip)`, `ref := RefOf(h)`, a conn registered under h; evict A (32 more node ids from the same IP), let h be reassigned to B with a conn of B (`setHandleSpaceForTest` small so reuse happens); `RecycleTopicConnection(TT, ref)` -> B's conn open and registered, `ChanPeer` empty.
- `TestDropWithEvictedHandleDoesNothing`: same with `DropTopicConnection`.
- `TestRecycleOwnHandleStillWorks`: no eviction -> conn closed and a `ChanPeer` push (today's behaviour).
- `TestRecycleTransportKeyUnchanged`: a non-handle key -> as today.
- `TestQuietDeathLeavesReassignedHandle`: `closeQuietOutbound(TT, h, A, connA)` after h went to B -> `connA` closed, B's conn untouched.
`services/syncService/aud5_3b6_stale_handle_test.go`:
- `TestFallbackEntryOfEvictedHandleRemoved`: a fallback entry made for `RefOf(h)` with owner A; A evicted -> `fallbackRequestPending(h)` false and the entry is gone; `pendingBodyRequestCount()` does not count it.
- `TestBodyRequestRecycleUsesCapturedOwner`: `sendBodyRequests` with `recycle` set and a stale ref -> no recycle of the new owner (assert via `tcpip.ChanPeer` empty and the new owner's conn registered; use `tcpip.ConnectForTest`).
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./tcpip ./services/syncService -run 'EvictedHandle|OwnHandleStill|TransportKeyUnchanged|QuietDeathLeaves|FallbackEntryOfEvicted|CapturedOwner|DropTopic|Recycle' -count=1` - FAIL.
- [ ] **Step 3: Implement** as specified; update the existing callers and tests listed.
- [ ] **Step 4: Run** PASS (also `-race`); build, vet, `go test ./tcpip ./services/... -count=1`.
- [ ] **Step 5: Full suite and commit** - `AUD5-3B-6 recycle, drop and quiet death act only on a handle still owned by the node they were meant for; stale fallback entries removed`.

---

### Task 7: header requests - empty `sh` against the grace's start, synchronous enqueue (design section 5 items 3 and 7)  [M]

**Files:**
- Modify: `common/variables.go` (grace state :51-57, `StartCatchUpGrace` :274, the resets at :201 and `ClearVerifiedAhead` :329)
- Modify: `services/syncService/serviceSync.go` `allowHeaderRequest` :222, `allowForkHeaderRequest` :272, `sendForkHeaderRequest` :289, `sendHeaderRequest` :300, `takeAnyHeaderRequest` :491
- Modify: `services/syncService/onmessage.go` empty-`sh` branch :835-847
- Modify: `tcpip/sender.go` (new `EnqueueUnicast` next to `QueueCongested` :446)
- Modify (test helper): `services/syncService/sync_sh_gating_test.go` `withSyncSendChannel` :328 also routes `enqueueHeaderRequest` into its channel as `addr ‖ msg` (the format `Send` uses), so `audit_1205_network01_test.go`, `h2_fork_gate_test.go`, `h2_fork_adopt_test.go`, `aud5_3a10_sh_order_test.go` keep seeing header requests. `fork_request_limiter_test.go:9`, `sync_target_test.go:378-387`, `aud5_2c9_sync_bodies_test.go:504-507` call `allowHeaderRequest` - adapt to the new results.
- Test: `common/aud5_3b7_grace_test.go`, `services/syncService/aud5_3b7_header_request_test.go`, `tcpip/aud5_3b7_enqueue_test.go`

**Interfaces:**
- Consumes: `enqueue(topic, key, conn, f) bool` (sender.go:258), `unicastTargetLocked` (sender.go:464), `newSharedFrame`.
- Produces:
  - `func EnqueueUnicast(topic [2]byte, key [4]byte, msg []byte) bool` (tcpip): the target as `dispatch` picks a unicast (snapshot under `PeersMutex.RLock`, released before `enqueue`), `enqueue` of `newSharedFrame(msg)` on the caller's goroutine; returns enqueue's result (false: no trusted connection, queue or topic budget full, sender stopped).
  - common: `catchUpGraceStart time.Time`, set in `StartCatchUpGrace` with `catchUpGraceUntil` and cleared wherever it is; `func EndCatchUpGraceAnswering(peer [4]byte, requestAt time.Time) bool` - ends a live grace of `peer` only when `!requestAt.Before(catchUpGraceStart)`; `EndCatchUpGraceFrom` stays for the "shorter other chain" answer (a non-empty answer keeps 3A's rule).
  - syncService: `takeAnyHeaderRequest(addr [4]byte) (at time.Time, ok bool)` (still the oldest live non-fork record); the empty-`sh` branch calls `common.EndCatchUpGraceAnswering(addr, at)` - a record older than the grace is consumed and the grace kept.
  - `var enqueueHeaderRequest = func(addr [4]byte, msg []byte) bool { return tcpip.EnqueueUnicast(tcpip.SyncTopic, addr, msg) }`; `sendHeaderRequest(...) bool` and `sendForkHeaderRequest(...)` use it instead of `Send`; the request record (`recordHeaderRequest`/`recordForkHeaderRequest`/`addHeaderRequest`) is written only when it returned true.
  - Throttles stay atomic: `allowHeaderRequest(addr [4]byte) (release func(), ok bool)` and `allowForkHeaderRequest(addr [4]byte, from int64) (release func(), ok bool)` arm as today and return `release`, which restores the previous entry if the map still holds this call's mark; the senders call `release()` when the enqueue was refused. Net effect: the throttle is armed and the record written only for a request that entered the target's queue. Other sync sends keep `Send` (asynchronous channel).

- [ ] **Step 1: Write the failing tests**
- common `TestGraceEndsOnlyForRequestsAfterItsStart`: fake clock (`SetVerifiedAheadClockForTest`); open a grace at t0 for peer P (arrange via `SetVerifiedAhead` + height as `common/verified_ahead_test.go` does); `EndCatchUpGraceAnswering(P, t0-1s)` false and still behind; `EndCatchUpGraceAnswering(P, t0)` true; another peer false.
- syncService `TestEmptyShAgainstPreGraceRecordKeepsGrace`: records at t0-5s and t0+1s for P; empty `sh` from P -> grace still live, the older record consumed; a second empty `sh` -> grace ended.
- `TestDroppedHeaderRequestLeavesNoRecord`: `enqueueHeaderRequest` replaced by one returning false; `SendGetHeaders(P, 50)` -> no pending record for P, `lastHeaderRequest[P]` absent (or its previous value); with it returning true right after -> the request goes out at once (not throttled) and a record exists.
- `TestForkHeaderRequestNotArmedWhenDropped`: same for `sendForkHeaderRequest`.
- tcpip `TestEnqueueUnicastReportsQueueFull`: `ConnectForTest`; fill the queue with `QueueFramesForTest` until it refuses; `EnqueueUnicast` false; no connection -> false; free queue -> true.
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./common ./services/syncService ./tcpip -run 'GraceEndsOnly|PreGraceRecord|DroppedHeaderRequest|ForkHeaderRequestNotArmed|EnqueueUnicast' -count=1` - FAIL.
- [ ] **Step 3: Implement** as specified; adapt the listed tests.
- [ ] **Step 4: Run** PASS (also `-race`); build, vet, `go test ./common ./tcpip ./services/... -count=1`.
- [ ] **Step 5: Full suite and commit** - `AUD5-3B-7 an empty sh ends the catch-up grace only for a request made after it opened; header requests are recorded only when queued`.

---
### Task 8: key-registry journal meta keys - raise before write, start-up by heights, pruning (design section 5 item 5)  [M]

**Files:**
- Modify: `blocks/processPubKey.go` `registerNew` :447 (raise before the first write), `journalPubKeyRegistration` :480, `UnregisterPubKeysAboveHeight` :577 (unchanged contract; its scheme-record trim factored into `trimSchemeRecordsAbove`), new functions below
- Modify: `blocks/evmState.go` `PersistEVMStateOrDie` :68 (prune after a successful persist)
- Modify: `services/helperLoadBlockchain.go` `undoRegistryAbove` :322 (calls the start-up function; its comment)
- Existing tests to re-run (should pass unchanged): `blocks/aud5_3a1_writer_fault_test.go` (its `registerPubKey/*` cases fail on reads that precede the raise, so `PJ`+`TOP` is not written there), `services/aud5_3afinal_registry_startup_test.go`, `blocks/qwid07_annex_pubkey_rewind_test.go`, `blocks/key_void_test.go`.
- Test: `blocks/aud5_3b8_pubkey_journal_test.go`, `services/aud5_3b8_startup_journal_test.go`

**Interfaces:**
- Consumes: `database.MainDB.GetOptional/Put/Delete/LoadAllKeys`, `pubkeys.ErrRegistryRead`, `pubKeyJournalKey`, `UnregisterPubKeysAtHeight(h)`, `journalPerHeightScanLimit` (2048), `State.JournalFloor()` (core/stateDB/methods.go:259; -1 before any pruning).
- Produces:
  - Meta keys (no format change; lengths 5, never matched by the 10-byte per-height prefix; the full sweep already skips keys whose length is not 30): `pubKeyJournalTopKey = "PJ"+"TOP"`, `pubKeyJournalCutKey = "PJ"+"CUT"`, each an 8-byte `common.GetByteInt64` value.
  - `func pubKeyJournalTop() (top int64, found bool, err error)` (read error wraps `pubkeys.ErrRegistryRead`); read on every registration, no cache.
  - `var putJournalMeta = func(k, v []byte) error { return database.MainDB.Put(k, v) }` (test seam).
  - `func raisePubKeyJournalTop(height int64) error`: writes `height` when absent or lower. `registerNew` calls it after `planKeyListAdd` (all reads done) and BEFORE `StorePubKey`; a failed read or write returns `fmt.Errorf("%w: raising the key-registry journal top to %d: %v", pubkeys.ErrRegistryRead, ...)` and nothing is written - block application already turns `ErrRegistryRead` from `ProcessBlockPubKey` into `ErrLocalStorage` (processBlock.go:1509-1516). The entry write itself stays best effort (logged), as today.
  - `func trimSchemeRecordsAbove(target int64) error`: the PB/PS part of `UnregisterPubKeysAboveHeight` (:578-595), shared.
  - `func UnregisterPubKeysAboveStart(h int64) error` (start-up): trim scheme records above h; then by `pubKeyJournalTop()`: absent -> the full sweep once (today's branch; counted in `var fullJournalSweeps atomic.Int64`), then write TOP = h; `top <= h` -> nothing more; `h < top <= h+journalPerHeightScanLimit` -> `UnregisterPubKeysAtHeight` for top down to h+1, then write TOP = h; deeper -> the full sweep, then TOP = h. A failed meta write returns `ErrRegistryRead`-wrapped (start-up stops with `errRegistryRollback`, as today). `undoRegistryAbove` calls it instead of `UnregisterPubKeysAboveHeight(h, h)`.
  - `const pubKeyJournalPruneHeights = 64`; `func PrunePubKeyJournal(floor int64) (cut int64, err error)`: from `CUT+1` (absent: 0) to `min(CUT+64, floor)`, every entry of each height (`LoadAllKeys("PJ"‖LE(h))`, delete), then CUT = the last height done; nothing when `floor < CUT+1`. Never touches a height above `floor`.
  - `var pruneJournalAtPersist = PrunePubKeyJournal`; `PersistEVMStateOrDie` calls `pruneJournalAtPersist(State.JournalFloor())` after a successful persist; an error is logged, never fatal. Every persist point (live, sync batch end, kept suffix, genesis) goes through it.

- [ ] **Step 1: Write the failing tests** (registry fixtures `withTempRegistry`, `testIdentity`, `testKey`, `registerPubKeyAtHeight` from `blocks/s306_historical_registry_test.go`):
`blocks/aud5_3b8_pubkey_journal_test.go`:
- `TestJournalTopRaisedBeforeEntry`: register at 50 -> TOP 50; at 40 -> TOP stays 50; the entries at 40 and 50 exist.
- `TestJournalTopRaiseFailureWritesNothing` (Review Focus 5): `putJournalMeta` fails -> `registerPubKeyAtHeight(k, 60, ...)` returns `errors.Is(err, pubkeys.ErrRegistryRead)`; every PM, BK, PR, PJ key byte-identical to before (`registrySnapshot`/`requireSameRegistry` of `aud5_3a1_writer_fault_test.go`).
- `TestStartupSkipsSweepWhenTopAtOrBelow`: TOP = 70, start at 70 -> `fullJournalSweeps` unchanged, a scheme break recorded at 75 is gone, entries <= 70 kept.
- `TestStartupPerHeightAboveTop`: entries at 71..73, TOP 73, start at 70 -> the three registrations undone (keys not registered), TOP = 70, no full sweep.
- `TestPre3BDatabaseSweepsOnceThenWritesTop` (Review Focus 4): entries at 10 and 80 written with the raw journal key, no TOP -> start at 70: full sweep once, the 80 entry undone, TOP = 70; a second start at 70 -> no further full sweep.
- `TestPruneNeverAboveFloor` / `TestPruneFromAbsentCut` (Review Focus 4): entries at 0..200, no CUT; `PrunePubKeyJournal(100)` -> heights 0..63 gone, CUT 63; again -> 64..100 gone, CUT 100; again -> nothing; entries 101..200 and TOP intact; `PrunePubKeyJournal(-1)` with no CUT -> nothing.
- `TestPersistPointPrunesJournal`: `pruneJournalAtPersist` replaced by a recorder; `PersistEVMStateOrDie(h)` on the memory backend (blocks' `TestMain`) -> called once with `State.JournalFloor()`.
`services/aud5_3b8_startup_journal_test.go`:
- `TestStopAfterEntryUndoneAtStartup` (Review Focus 5): register a key at h+1 through block application's routine without storing the block (as `TestStartupUndoesRegistryOfUnstoredBlock` does) -> TOP = h+1; `undoRegistryAbove(h)` undoes it, TOP = h, no full sweep.
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./blocks ./services -run 'JournalTop|StartupSkipsSweep|StartupPerHeight|Pre3BDatabase|Prune|PersistPointPrunes|StopAfterEntry|WritersWriteNothing|StartupUndoesRegistry' -count=1` - FAIL.
- [ ] **Step 3: Implement** as specified.
- [ ] **Step 4: Run** PASS; build, vet, `go test ./blocks ./services/... -count=1`.
- [ ] **Step 5: Full suite and commit** - `AUD5-3B-8 key-registry journal: top raised before any registration write, start-up scans only the heights above the start, entries at or below the EVM journal floor pruned 64 heights per persist point`.

---

### Task 9: pool and block items - bad-DB path under the stripe, repeated bad supplier, held-back withdrawal, genesis under GuardLocalFault (design section 5 items 2, 8, 9, 10)  [M]

**Files:**
- Modify: `transactionsPool/poolBodies.go` (`ProvisionalOrigin` :523, the mark, `markLocked` :553, `StoreProvisionalBody` :618, `dropProvisionalBody` :734; new stripe helpers next to `bodyStripe` :542)
- Modify: `blocks/processBlock.go` phase 1 of `CheckBlockTransfers` :697-756 (the `LoadBody` failure branch)
- Modify: `blocks/processTransaction.go` `FilterUnbuildableTransactions` judge :247-381, `rewardWithdrawals.draw` :734
- Modify: `services/transactionServices/onmessage.go` bx handler :459-480 (origin's source IP, refusal handling)
- Modify: `genesis/genesis.go` :509 (`CreateBlockFromGenesis`), :746 (`GenesisTransaction`), :876 and :897 (`verifyAsNode`)
- Test: `blocks/aud5_3b9_baddb_stripe_test.go`, `transactionsPool/aud5_3b9_bad_supplier_test.go`, `blocks/aud5_3b9_withdrawal_draw_test.go`, `genesis/aud5_3b9_genesis_fault_test.go`

**Interfaces:**
- Consumes: `bodyStripe`, `unmarkLocked`, `findTxInMemoryPools` (takes each pool's own `rwmutex`: stripe -> rwmutex is the established order), `verifyAgainstParent`, `blocks.GuardLocalFault`, `database.FailReadsForTest`, `tcpip.RealIPForHandle`.
- Produces:
  - (item 2) `func (tp *TransactionPool) WithBodyStripe(hash []byte, f func() error) error` - runs f holding `bodyStripe(hash)`; f must not call `LoadBody`, `StoreProvisionalBody`, `StoreVerifiedBody`, `DropProvisionalBody` or a sweep (non-reentrant stripe); `IsProvisional` and the pools' getters are allowed. `func (tp *TransactionPool) EndProvisionalLocked(hash []byte)` - unmark, caller holds the stripe. `func BodyStripeHeldForTest(hash []byte) bool` (TryLock probe). In blocks, the branch :697-756 moves into `recoverBodyUnderStripe(hash []byte, i int, lastBlock Block, tree *transactionsPool.MerkleTree) (transactionsDefinition.Transaction, error)` run through `PoolsTx.WithBodyStripe`; after its D0 store it calls `EndProvisionalLocked(hash)`. `var recoverBodyHookForTest func(hash []byte)` is called inside it after the D0 store. Verdicts and errors unchanged; the caller (block application) already holds `BlockMutex`.
  - (item 10) `ProvisionalOrigin` gains `SourceIP [4]byte` (the bx frame's transport IP, `tcpip.RealIPForHandle(addr)`); a mark keeps `badSources [MaxBadProvisionalSources][4]byte` + count, `const MaxBadProvisionalSources = 4` (FIFO: a fifth replaces the oldest). `dropProvisionalBody` records the dropped body's `SourceIP`. `StoreProvisionalBody` refuses a copy whose `SourceIP` is in the mark's list with `ErrRepeatedBadSupplier` (nothing stored, mark unchanged); `StoreVerifiedBody` always stores. bx handler: `errors.Is(err, transactionsPool.ErrRepeatedBadSupplier)` -> `rearm()` the expectation, count it in the summary line, no charge, not a store failure.
  - (item 9) `func (w rewardWithdrawals) undraw(sender [common.AddressLength]byte, n int, amount int64)`; the judge closure records a successful draw; when `GuardLocalFault(judge)` returns an error the draw is undone. `var afterWithdrawalDrawHookForTest func(tx transactionsDefinition.Transaction)` called right after a successful draw (no production check after the draw reads the registry for a withdrawal today; the hook makes the fault path testable).
  - (item 8) `func guardedVerify(what string, verify func() bool) (bool, error)` in genesis: `blocks.GuardLocalFault`; a fault returns `fmt.Errorf("cannot read the key registry while verifying %s: %w", what, err)`. `CreateBlockFromGenesis` and `GenesisTransaction` stop with `logger.Fatalf("genesis: %v - the node stops; check the disk and start it again", err)` on that error (start-up stop, not a raw panic); `verifyAsNode` returns it.

- [ ] **Step 1: Write the failing tests**
- `TestBadDBPathHoldsBodyStripe` (blocks): a block whose transaction body is only in the bad-transaction DB and verifies against the parent (fixtures of `blocks/aud5_3a7_*` tests); `recoverBodyHookForTest` asserts `transactionsPool.BodyStripeHeldForTest(hash)`; after `CheckBlockTransfers` D0 holds that copy and `IsProvisional(hash)` is false (a mark set before is ended).
- `TestProvisionalStoreWaitsForBadDBPath`: inside the hook a goroutine calls `StoreProvisionalBody(otherCopy)`; it completes only after the path returned and reports `stored == false` (D0 holds the validated copy).
- `TestRepeatedBadSupplierRefused` (transactionsPool): store provisional from 198.51.100.7, `DropProvisionalBody`; a second unverifiable copy from .7 -> `ErrRepeatedBadSupplier`, D0 empty; from .8 -> stored; drop again -> .7 and .8 both refused; five sources -> the first is accepted again (FIFO bound 4); `StoreVerifiedBody` from .7 -> stored, mark ended.
- `TestBxRefusalOfBadSupplierRearms` (transactionServices): the handler re-arms the expectation (`RunBodyExpected(hash)` true after) and charges nobody.
- `TestHeldBackWithdrawalReturnsItsDraw` (blocks): staker S with rewards 100 in delegated account 257; two withdrawals of -100 each (different hashes); the hook panics `stateDB.StorageError` for the first -> it is held back, the second is kept (today: held back as overdrawn).
- `TestGenesisVerifyUnderRegistryFault` (genesis): `guardedVerify("x", func() bool { panic(stateDB.StorageError{Err: errors.New("disk")}) })` -> `(false, err)` with `errors.Is(err, blocks.ErrLocalStorage)` and the text "cannot read the key registry"; `verifyAsNode` of the shipped test config with `database.FailReadsForTest` on the registry prefixes returns an error, no panic.
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./blocks ./transactionsPool ./services/transactionServices ./genesis -run 'BadDBPath|WaitsForBadDBPath|RepeatedBadSupplier|BadSupplierRearms|HeldBackWithdrawal|GenesisVerifyUnderRegistryFault' -count=1` - FAIL.
- [ ] **Step 3: Implement** as specified.
- [ ] **Step 4: Run** PASS (also `-race` on transactionsPool and services); build, vet, package tests.
- [ ] **Step 5: Full suite and commit** - `AUD5-3B-9 bad-DB body recovery under the hash stripe; a source whose provisional body failed is not stored again; a held-back withdrawal returns its draw; genesis verification under GuardLocalFault`.

---

### Task 10: bounded tables (design section 5 item 6)  [S]

**Files:**
- Modify: `tcpip/handshake.go` :361-379 (`verifiedNodeIDs`, `storeVerifiedNodeID`) and its callers `tcpip/recieverTcpService.go` (`completeInboundHandshake`), `tcpip/listenerTcpService.go` (first dial)
- Modify: `tcpip/helper.go` `msgRate`/`connRate` :369-375, `CheckMessageRate` :426, `AllowConnectionFromIP` :455
- Modify: `cmd/mining/main.go` main loop :303-325 (`lastReconnect`)
- Test: `tcpip/aud5_3b10_tables_test.go`, `cmd/mining/reconnect_test.go`

**Interfaces:**
- Produces:
  - `verifiedNodeIDs` and its mutex removed; `storeVerifiedNodeID` becomes `logPeerAuthenticated(topic [2]byte, ip [4]byte, id common.Address)` (the log line only).
  - `const maxRateEntries = 4096`; `func boundRateMapLocked[K comparable](m map[K]*rateWindow, now, windowSecs int64)`: called before inserting a NEW key when `len(m) >= maxRateEntries`: first deletes windows with `now - windowStart >= windowSecs`, then, if still full, the entry with the smallest `windowStart`. Used by `CheckMessageRate` (window `MessageRateWindowSeconds`) and `AllowConnectionFromIP` (`ConnectionRateWindowSeconds`). Limits and verdicts unchanged.
  - cmd/mining: `type reconnectGate struct{ cooldown time.Duration; last map[[6]byte]time.Time }`, `newReconnectGate(cooldown time.Duration) *reconnectGate`, `func (g *reconnectGate) allow(key [6]byte, now time.Time) bool` (today's cooldown rule); entries older than the cooldown are dropped when the map reaches `maxReconnectEntries = 4096`, then the oldest. The main loop uses it (single goroutine, no lock).
- [ ] **Step 1: Write the failing tests**
- `TestRateMapsBounded`: 5000 distinct IPs through `AllowConnectionFromIP` and through `CheckMessageRate` -> each map holds at most 4096; an IP within its window keeps its count (the 21st connection in a window still refused after the eviction of others).
- `TestRateMapDropsExpiredFirst`: 4096 entries, half expired (set `windowStart` directly) -> a new key evicts an expired one, no live one.
- `TestReconnectGateBoundedAndCooldown`: `allow` false within 10 s for the same key, true after; 5000 keys -> map <= 4096.
- `TestNoVerifiedNodeIDsTable`: source scan of `tcpip/` has no `verifiedNodeIDs`.
- [ ] **Step 2: Run** `unset GOROOT; /usr/local/go/bin/go test ./tcpip ./cmd/mining -run 'RateMap|ReconnectGate|NoVerifiedNodeIDs' -count=1` - FAIL.
- [ ] **Step 3: Implement** as specified.
- [ ] **Step 4: Run** PASS (also `-race`); build, vet, package tests.
- [ ] **Step 5: Full suite and commit** - `AUD5-3B-10 rate and reconnect tables bounded at 4096 entries; write-only verifiedNodeIDs removed`.

---

### Task 11: documentation and the verification table  [S]

**Files:**
- Modify: `CLAUDE.md`, `README.md` (operator section; upgrade note near line 230), `docs/superpowers/specs/2026-12-05-audit-1205-verification.md`

- [ ] **Step 1: CLAUDE.md** - where each subject is described: the signature table gains `handshake transcript | QWID-p2p-v2 | H(T)` with T's layout; the P2P paragraph (next to "P2P frames are length-prefixed") states handshake v2 (prelude `"QWP2" ‖ 2 ‖ topic ‖ net ‖ LB(KEM)`, refusals without a charge, the self rule, the charge for a bad signature or an oversized frame, the 5 s / 5 s / 10 s deadlines, 32 pending handshakes per topic with 8 reserved, 4 per IP), the flag day (every node upgraded together; v1 refused), sticky corrupt records (`ErrRecordCorrupt`, `<-BAD->`, re-dial through discovery's cooldown), the 512 KiB send buffer and its known limit (no autotuning: rate bounded by buffer / RTT), no own dials on N/T/B; the RPC paragraph: a request signed at or before the node's RPC start is refused; the `PJ` description in the prefix list: `PJ`+`TOP` and `PJ`+`CUT`, start-up scan by heights, pruning at or below F, 64 heights per persist point; the sync paragraph: empty `sh` and the grace's start, header requests recorded only when queued, owner-checked recycle/drop; the provisional-body paragraph: a failed source is not stored again (4 per mark); bounded rate/reconnect tables. Known limits: local users on loopback share the node's own address's 4 pending handshakes; a request queued in the client across a node restart is refused once.
- [ ] **Step 2: README.md** - operator: upgrade all nodes together (flag day); what "peer speaks another handshake version - upgrade it" and "peer is on another network" mean; a wallet action refused with "signed before this node started" is simply repeated.
- [ ] **Step 3: Verification table** - KEYS-05, KEYS-06, KEYS-07, GENESIS-05 -> FIXED, GENESIS-06 -> FIXED (restart part; node binding stays a documented non-goal), each with `(<short hash> "AUD5-3B-<n> ...")` and the guard test names; in "Stage 3A additions" (or a new "Stage 3B additions" table) one row per 3A-deferred item closed here (send buffer, bad-DB path, stale `sh` records, stale handles, `PJ` journal, unbounded tables, dropped header requests, genesis fault, withdrawal draw, repeated bad supplier) and the items left open with their reason (gossip-discovered escalation exemption, R20 on 17023, exported test hooks, the web UI's raw PUBA error). Hashes from `git log --oneline feature/audit-1205-stage3b`.
- [ ] **Step 4:** `go build ./...`; `go test ./... -count=1` once more (doc-checking tests exist, e.g. `genesis.TestChainTagVectorsDocumentMatchesCode`).
- [ ] **Step 5: Commit** - `AUD5-3B-11 CLAUDE.md, README and the verification table for stage 3B`.

After Task 11: final whole-branch review; a run of two real binaries (two network namespaces or the Docker 3-node harness with `ALLOW_PRIVATE_PEERS=true`, each with its own scratch HOME) before the testnet is upgraded.

---

## Open points for the controller

1. **Grouping (1)+(2) merged into Task 1.** A v2 prelude with the v1 transcript, or the reverse, is a wire state no release runs; separating them would leave a half-v2 commit. Deadlines and slots (Task 2) are not wire changes and stay apart.
2. **`ErrHandshakeNotSelf` added.** The design names only `ErrHandshakeSelf`; the self-nonce topic's "must be this node" refusal gets its own sentinel (same treatment: no charge). Alternative: one sentinel for both directions.
3. **Initiator applies the self rule too** (on msg2), not only the responder; the post-handshake NETWORK-04 checks stay as defence in depth. In practice a foreign SS responder refuses first, so our dialer sees EOF - two existing self-nonce tests change their assertion accordingly.
4. **Refusal log.** Every inbound handshake failure goes through one per-IP limiter (10 min, 4096 IPs); the design fixes only "rate-limited per IP". A single-node devnet given its own IP as CLI peer now gets a self refusal per bootstrap retry (logged once per 10 min, no ban).
5. **Deadlines are package variables** holding the fixed values, so tests can shorten them.
6. **Header-request throttle: reserve-then-release** instead of "arm after the enqueue": the throttle stays atomic (concurrent callers cannot both send) and is released when the enqueue is refused - same observable rule. Applied to fork-resolution requests as well as routine ones (the design says "header requests").
7. **Grace start not exported as a getter**: `common.EndCatchUpGraceAnswering(peer, requestAt)` compares under `heightMutex`. Alternative: export `CatchUpGraceStart()` and compare in syncService (racy against a re-armed grace).
8. **`PJ` choices**: TOP is read on every registration (no cache, tests swap databases); the raise sits after the registration's reads and before its first write; a failed raise is reported as `pubkeys.ErrRegistryRead` so the existing path makes it `ErrLocalStorage` (no new error class); start-up LOWERS TOP to h after a successful undo so the next start is O(1); an absent CUT starts pruning at height 0 - on a chain of 10^6 blocks catching up takes ~15,600 persist points (~43 h live), harmless; pruning runs inside `PersistEVMStateOrDie` and only logs failures.
9. **Stale-handle owner** is captured when `OnMessage` starts (the message's tag), not when the frame arrived; a recycle with a stale owner pushes no `ChanPeer` notification (the handle is another node's). Alternative from the builder check: re-key by IP - not taken (design's call).
10. **Repeated bad supplier** is keyed by the bx frame's transport IP (`RealIPForHandle`), and a refusal re-arms the expectation so another source's copy is still taken.
11. **Send buffer**: the self-nonce link is recognised by topic SS on both ends (an SS peer other than this node is refused since Task 1).
12. **Withdrawal draw**: no production check after the draw reads the registry for a reward withdrawal today, so the fix is exercised through a test hook only.
13. **Genesis fault** stops start-up with `logger.Fatalf` naming "cannot read the key registry" (genesis creation runs in `cmd/mining` before `services`' start-up error classes apply); `verifyAsNode` (genesisTool) returns the error.
14. **Accepted loop on `<-BAD->`** closes its conn itself even when another conn is stored under the key (today's ERR branch closes only a stored conn).
