# Stage 3B: P2P wire - design

Status: design, awaiting approval (builder check done: `2026-12-07-stage3b-builder-check.md`)
Date: 2026-12-07
Base: dev 033ec83 (stage 3A merged)
Facts: `docs/superpowers/specs/2026-12-07-stage3b-recon.md` (file:line for every statement below)

## Intent

Close the remaining findings of the 2026-12-05 audit that live in the node-to-node
transport, and the transport items stage 3A deferred. After 3B a peer cannot be
mistaken for another node (or for this node), a damaged record ends its
connection, a handful of addresses cannot occupy every handshake slot, and the
tables and scans that grow with history are bounded.

## Rollout (owner's decisions)

- The handshake changes on the wire: **every node is upgraded in one pass** (flag
  day). A 3B node speaks only handshake v2 and refuses v1. No transition period,
  no dual acceptance, no activation height (owner, 2026-12-07; the testnet can be
  restarted as a whole at will).
- **No new genesis and no database change.** Chain data, wallets, addresses and
  website accounts are untouched. Nothing in 3B changes which blocks or
  transactions are valid.
- Only `cmd/mining` speaks P2P (recon A4); wallets, website, explorer and saleBot
  talk to their node over RPC and need no change beyond section 4.

## Goals / non-goals / anti-goals

Goals: KEYS-05, GENESIS-05, KEYS-06, KEYS-07, the open part of GENESIS-06; from
3A's deferred list the items in section 5.

Non-goals: peer pinning or a validator-IP registry (S1-10); defending against an
active attacker on the path who holds no node key (the channel stays
"authenticated to a node key, any node key"; integrity of blocks, transactions
and nonces rests on their own signatures); rekeying; a close-notify record;
changing the record size or the frame layer; NETWORK-07 (native state root, 3E).

Anti-goals: a change that can ban an honest node for being on another version or
another network; any consensus change; a second flag day soon after (so the
version is explicit from now on).

## Approaches considered

1. **Minimal: new transcript tag and fields only.** Smallest diff. But a v1 and a
   v2 node then fail each other with "signature invalid", which is a ban string
   (now escalating to 1 h), the next change is again an unversioned flag day, and
   a KEM mismatch or a wrong network still shows up as garbage. Rejected.
2. **Versioned hello + full transcript binding (chosen).** msg1 starts with a
   magic and a version; the hello carries topic, network and KEM in clear so the
   responder can refuse cheaply, without a ban, before any expensive work; the
   signatures and the key derivation cover role, topic, ChainTag, KEM name and
   both ids. ~250 lines in `tcpip/handshake.go` plus tests.
3. **Replace the handshake with a standard pattern (Noise-like, PQ KEM both
   ways).** Cleaner on paper, but a new protocol to get right and review, with no
   finding that needs it. Rejected.

## 1. Handshake v2 (KEYS-05, GENESIS-05, KEYS-07 in part)

Message flow stays three messages, same framing (4-byte BE length, cap 16 KiB).

**msg1 (initiator -> responder)** now begins with a fixed prelude, before today's
fields:

`"QWP2" (4 bytes magic) ‖ version (1 byte = 2) ‖ topic (2 bytes) ‖ net (8 bytes = first 8 of ChainTag) ‖ LB(KEM name)`

then, as today, the initiator's public key, `nonceI`, `kemPubI`.

**Responder, before any KEM or signature work**, checks in this order and closes
on the first failure with a typed error, one log line (rate-limited per IP), and
**no penalty**: magic and version (`ErrHandshakeVersion`: "peer speaks another
handshake version - upgrade it"), topic equals the listener's topic
(`ErrHandshakeTopic`), `net` equals ours (`ErrHandshakeNetwork`: "peer is on
another network"), KEM name is the one this binary uses (`ErrHandshakeKEM`), the
public key's length is that of a signature scheme the node knows.
A v1 hello starts with the uint32 897 (`0x00000381`), never with the magic, so a
v1 peer is refused here.

**Self-presentation:** on every topic except the self-nonce topic, a peer
presenting this node's own public key is refused (`ErrHandshakeSelf`, no
penalty). On the self-nonce topic the peer MUST present it (NETWORK-04, as
today). The node's own dials to `tcpip.MyIP` on the nonce, transaction and sync
topics (`cmd/mining/main.go:274-277`) are removed: no service unicasts to itself
on those topics, and broadcasts already skip our own listener. (False as written:
the produced block was unicast to the own dial - see "As built", ruling R18.)

**Transcript.** Both sides sign, with the node key as today,

`common.SigningMessage(KindP2P, H(T))`, `KindP2P = "QWID-p2p-v2"`,

`T = LB("QWID-P2P-HS-v2") ‖ role (1 byte: 'I' or 'R') ‖ topic ‖ LB(KEM name) ‖ nonceI ‖ nonceR ‖ LB(kemPubI) ‖ LB(kemCt) ‖ idI (20) ‖ idR (20)`

where `idI`/`idR` are the key ids of the two presented public keys and `role` is
the SIGNER's role. `SigningMessage` binds the ChainTag (so a signature made for
one network verifies on no other). The source scan `TestNoBareHashSignOrVerify`
gets a rule for package `tcpip`: the first argument of `Sign`/`Verify` there must
come from `common.SigningMessage`. The responder knows `idI` from msg1;
the initiator learns `idR` from msg2 and binds it in msg3. Reflection is closed
twice: the role byte differs, and both ids are in both signatures.

**Key derivation.** HKDF salt = `H(T with role byte 0)`, info `"QWID-P2P-ENC-v2"`;
so the session keys depend on everything both parties agreed on. Direction keys
as today. No separate key-confirmation message: each side's signature covers the
KEM ciphertext, and a mismatch still ends the connection at the first record
(section 2 makes that final).

**Errors are typed**, not matched by substring. Penalised (as today, one charge):
a signature that does not verify under the presented key (`ErrHandshakeSignature`)
and an oversized handshake frame. Everything else - version, topic, network, KEM,
self, timeouts, malformed fields - is not.

**Chain tag unset:** the node sets it before listeners and dials start (recon
A3); a handshake attempted without it fails locally (`ErrHandshakeNoChainTag`),
never signs.

**Deadlines (KEYS-07):** the responder waits at most `handshakeHelloTimeout` = 5 s
for msg1, at most `handshakeFinishTimeout` = 5 s for msg3 after it wrote msg2, and
`handshakeTimeout` = 10 s for the whole exchange; the initiator keeps 10 s. (5 s,
not 3: two lost segments on a mobile link already take 3 s.) The deadlines sit on
the raw connection, before the encrypted wrap, so 3A's partial-frame and
write-stall rules are not involved.

## 2. A failed record ends the connection (KEYS-06)

`encryptedConn.Read`: a record whose length is out of range or whose AEAD open
fails makes the connection **broken for good**: the error is stored and every
later `Read` returns it (`ErrRecordCorrupt`, wrapping the cause). A timeout is
not such a failure: the partial-record resume (S1-08) and Task 9's deadlines keep
working. `io.EOF`/`ErrUnexpectedEOF` stay what they are (the peer went away).

The read helper (`receiveWithin`) turns errors into the string sentinel
`<-ERR->`; a corrupt record gets its own sentinel (`<-BAD->`). Outbound loop
(`tcpip/listenerTcpService.go`): on `<-BAD->` it closes the stream
(pointer-checked removal, sender stopped) and ENDS that connection's lifecycle
through the existing exit-and-notify path, so the re-dial goes through
`ChanPeer` with its 10 s cooldown and the usual admission checks - never an
unthrottled re-handshake loop that a corrupter could drive. Transient errors
(reset, a connection closed by another goroutine) keep today's 11 tries. The
accepted loop already closes. The wrong comment on `Receive` is corrected.
No penalty: a damaged record on an authenticated link is a transport fault or an
on-path attacker, not the peer's doing.

## 3. Handshake slots (KEYS-07)

- Pending handshakes are counted **per topic**: 32 per topic (today 32 for the
  whole node). The per-source limit stays as today: 4 per IP across all topics.
- Of each topic's 32, **8 are reserved** for operator-chosen sources
  (`tcpip.IsOperatorChosenSource`: `WHITELIST_IP`, CLI peers, peers we hold an
  outbound sync connection to; asked before the slot lock is taken) and for the
  node's own addresses (loopback, `MyIP`, `MyIPSelfNonce`): other sources can
  occupy at most 24. The self-nonce topic has its own 32, so the node's own link
  no longer competes with the other topics; nothing is exempt from the count.
- The hello checks of section 1 run before the KEM encapsulation and the
  signature, so a connection that sends nothing or garbage costs a socket for at
  most 5 s and no public-key operation. A well-formed hello still costs one
  encapsulation and one signature and can hold its slot up to 10 s.
- The per-IP connection rate (20 a minute) stays as it is; since 3A it is a flat
  60 s ban.

Worst case after the change: about 6 addresses (4 slots each) hold the 24 open
slots of ONE topic for 10 s at a time, each handshake costing the node one
encapsulation and one signature; the other topics and operator-chosen peers are
unaffected (today: 8 addresses stop every inbound handshake on every topic). A per-/24 bucket is not added (my
call: on IPv4 behind CGNAT it would group honest nodes; the reserved slots are
the protection).

## 4. Signed RPC requests after a node restart (GENESIS-06 remainder)

The node records the time at which its RPC listener starts; a signed RPC request
whose guard time (whole seconds) is at or before that second is refused with "request was signed before this node started - send it again".
That closes the replay of a captured request across a restart (the replay cache
is memory-only). Signed operations are accepted from loopback only, so wallet and
node share a clock. One legitimate request is refused: one signed and queued
while the client was reconnecting across the restart; the user repeats it (a
`TRAN` is never resent automatically, AUD-M8, so nothing is sent twice). A clock set
backwards after start refuses fresh requests until it passes the start time
again (accepted).
Binding the request to a node id is not added (loopback RPC; the ChainTag binding
from 2A stays).

## 5. Items deferred by stage 3A

1. **Send buffer cap.** Every peer socket except the node's own self-nonce link
   (recognised as that link, not by address) gets `SetWriteBuffer(512 KiB)` on
   the raw TCP connection, next to `SetKeepAlive`, before the handshake. Linux
   caps the request at `net.core.wmem_max` and doubles it, and about half of the
   buffer is payload: with the default `wmem_max` a reader that stops is cut by
   3A's minimum-rate rule after roughly 25-40 s, with a raised `wmem_max` after up
   to ~75 s (today up to ~250 s). Known limit, documented: the socket loses send
   autotuning, so on a long path the rate is bounded by about buffer / round-trip
   time (still above what a 12 MB answer needs inside its deadline).
2. **Phase 1's bad-transaction-DB path** (`blocks/processBlock.go` ~:700-753)
   writes TT/D0 through the transactionsPool hash stripe (`BlockMutex -> stripe
   -> tp.rwmutex`, the order 3A established) and ends the hash's provisional mark
   as `StoreVerifiedBody` does, so a concurrent provisional store cannot
   overwrite the validated copy and a later drop cannot delete it. Node-local;
   the block's verdict is unchanged.
3. **Stale header-request records.** An EMPTY `sh` ends the catch-up grace only
   when the request record it matches was made at or after the grace's start
   (the start time is exported next to the grace deadline in `common`); matched
   against an older record it is consumed without touching the grace. Non-empty
   answers keep the 7.5-minute window (3A).
4. **Stale handles.** The sync bookkeeping stores, with each record that may
   later recycle or drop a connection, the node id the handle belonged to;
   `RecycleTopicConnection` / `DropTopicConnection` take that id and act only if
   the handle still belongs to it, checked and closed under one `PeersMutex`
   hold; the quiet-death path (`listenerTcpService.go` ~:488-495) does its check
   and removal under one hold. `syncService.fallbackMissing` keeps its handle key
   and likewise stores the node id: an entry whose handle changed owner is
   ignored and removed.
5. **Key-registry journal (`PJ`).** No key-format change (keys carry
   little-endian heights, so there is no range scan). Two meta keys:
   - `PJ`+`TOP`: the highest journalled height, raised BEFORE an entry of a
     higher height is written (a failed raise skips nothing: the entry is then
     not written and the registration fails as a local fault). Start-up still
     trims the scheme-break and retired-scheme records above the height it
     continues from, as today, but replaces the full journal scan by the
     per-height scan of `h+1..TOP` (the existing branch), which is nothing when
     `TOP <= h`. A database without the key (written before 3B) gets the full
     sweep once, then the key.
   - `PJ`+`CUT`: the height up to which entries were pruned. At a persist point
     the entries of the next heights above `CUT` are deleted, at most 64 HEIGHTS
     a call, never above the EVM journal floor F (`Store.JournalFloor()`): no
     rewind target lies below F and undo only touches heights above its target,
     and no tool reads `PJ`. Nodes may differ in F and so in what they still
     hold; never in the registry.
6. **Unbounded tables.** `verifiedNodeIDs` (written, never read) is removed;
   `connRate`, `msgRate` and `lastReconnect` drop entries whose window has
   passed and are capped at 4096 entries (oldest out).
7. **Dropped frames (3A final review m-4).** Header requests are queued through a
   synchronous unicast path that returns whether the frame was accepted into the
   target's queue; the per-peer request throttle is armed and the request record
   written only when it was. Other senders keep the asynchronous channel.
8. **Genesis creation under a registry fault (m-6).** The `Verify` calls of
   genesis creation run under `GuardLocalFault`; a fault stops start-up with the
   existing "cannot read the key registry" class instead of a raw panic.
9. **Withdrawal draw of a held-back transaction (m-7).** `filterUnbuildable`
   returns the draw when it holds a transaction back for a fault. Producer
   filter only.
10. **Provisional body, repeated bad supplier (m-2).** After a provisional body
    is dropped because its block failed on its signature, a further unverifiable
    copy of that hash from the same source IP is not stored (the mark keeps up to
    4 such sources); a copy that verifies is always taken.

Left for later, with the reason: escalation exemption for gossip-discovered
dials (follows the design); R20's handshake reachable by a banned source on
17023 (now bounded further by section 3); exported test hooks; the web UI's raw
PUBA error (3C).

## What is left to the builder

Exact error texts and log wording; the layout of the typed errors; how the
reserved slots are counted; test fixtures. The byte layouts in section 1 and the
numbers in sections 1, 3 and 5 are fixed.

## Testing

- Handshake: v2 round trip on every topic; a v1 hello, wrong topic, wrong
  network, wrong KEM, self-presentation - each refused before any KEM work, with
  its typed error and no charge; reflection (initiator presents the responder's
  key and returns its signature) fails; a signature made for another ChainTag,
  role or topic fails; a bad signature charges once; the hello and finish
  deadlines. `tcpip`'s `TestMain` sets a ChainTag; the test pinning the v1 tag is
  replaced.
- Records: a corrupted record and a bad length make every later read fail; a
  timeout does not; the outbound loop re-dials after one corrupt record.
- Slots: 24 foreign pending handshakes on a topic do not stop an operator-chosen
  peer; other topics unaffected.
- RPC: a guard older than the node's start is refused; a fresh one accepted.
- Section 5: one test per item (send buffer set on non-loopback sockets only;
  stripe held on the bad-DB path; empty `sh` against an old record refused;
  recycle/drop with a reassigned handle does nothing; start-up skips the sweep
  when the meta key says so and still sweeps after a simulated stop; pruning
  never removes an entry above F; tables bounded; dropped header request leaves
  no record).
- Full suite, `-race` on tcpip and services. A run of two real binaries is
  recommended before the testnet is upgraded (no unit test covers it); ports and
  HOME are fixed, so it needs two hosts, two network namespaces or the Docker
  3-node harness with `ALLOW_PRIVATE_PEERS=true`.

## Documentation

CLAUDE.md (handshake v2 and `QWID-p2p-v2` in the signature table, flag day, new known limits), README (operator: upgrade
all nodes together; what the "another handshake version" and "another network"
log lines mean), the verification table rows KEYS-05/06/07, GENESIS-05/06.

## Changes after the builder check

Corrected against the code: the slot worst case (a valid hello still costs an
encapsulation and a signature for 10 s; a finish deadline added); no exemption
from the slot count (own addresses share the reserved slots); the node's own
dials on three topics removed (they would fail the self rule); the empty-`sh`
rule tied to the grace's start instead of a 2-minute age; the `PJ` meta keys
(scheme records still trimmed, absent key = full sweep, raise-before-write,
pruning by heights with a cursor); the dropped-frame report through a
synchronous enqueue; a sentinel for corrupt records and the re-dial through the
cooldown path; the source-scan rule for `tcpip`; the per-IP handshake limit kept
across topics; the send-buffer figures for Linux; test set-up.

Calls made by the author (the builder's open questions): hello and finish
deadlines 5 s; the RPC start time is taken when the RPC listener starts and
compared with `<=`; stale-handle records carry the node id rather than re-keying
by IP; the stripe-held path ends the provisional mark; the corrupt-record re-dial
goes through the cooldown path.

## As built

Where the code at 8cdfe69 differs from the text above (CLAUDE.md describes the code):

- Section 1: the self-nonce topic's "must be this node" refusal has its own sentinel
  `ErrHandshakeNotSelf`, and the initiator applies the self rule to the responder's key too (before it
  verifies the responder's signature). The responder also refuses a KEM public key of the wrong length
  before encapsulating (`ErrHandshakeMalformed`). The refusal log is one limiter keyed on (source IP,
  refusal class), 10 min, 4096 entries; a charged refusal of a source banned for it is always logged.
  The RPC `MINE` handler's own dial on the nonce topic is removed with the three in `cmd/mining`. A
  failed in-loop re-dial (dial, handshake, keys, wrap) unregisters the old, closed stream.
- Section 1, the premise "no service unicasts to itself on those topics" was FALSE (final review C1):
  `services.BroadcastBlock` unicast the produced block to every key of the nonce topic, the node's own
  dial included, and only the `bl` handler applies a live block - with the dial removed a producer
  never applied its own block (a lone validator stayed at height 0). Ruling R18: `BroadcastBlock` also
  sends the block to this node over the self-nonce link (`services.SendSelfNonce(MyIPSelfNonce, ...)`,
  topic SS, the link of the node's own nonces, same frame cap `MaxMsgSizeNonce`, same handler
  `nonceService.OnMessage`); the self dial on the nonce topic stays removed. The `bl` handler sends no
  block on, so with peers the node gets its block once; a second copy at a height it holds is ignored.
  A node whose self-nonce link is down neither receives its own nonces nor applies its own blocks (it
  learns them through sync).
- Section 3 (ruling R15): the 8 reserved slots are for `WHITELIST_IP`, CLI peers and the node's own
  addresses only (`isConfiguredSource` / `IsSelfIP`), not for every peer we hold an outbound sync
  connection to - peer discovery can make us dial a remote party's address. `IsOperatorChosenSource`
  is unchanged for the ban escalation and the fallback slots.
- Section 5 item 3 (ruling R16): EVERY answer that ends the catch-up grace must match a request made
  since the grace opened - empty `sh`, the non-empty "shorter other chain" answer
  (`EndCatchUpGraceFrom` is removed; `EndCatchUpGraceAnswering(peer, requestAt)`) and a verified batch
  re-arming the record (`SetVerifiedAhead(requestAt, ...)`). Acceptance of the headers keeps the
  7.5-minute window. The start is not exported as a plain getter: `CatchUpGraceStartFor(peer)` is used
  only to prefer a record made inside the grace when matching; the verdict is taken under the grace's
  own lock.
- Section 5 item 6 (ruling R17): the bound evicts expired windows first, then the oldest window, live
  or not; with more than 4096 live sources an under-limit count can be reset (a source over a limit is
  banned or charged outside these tables). Known limit, not closed.
- Section 5 item 7: the per-peer throttle is reserved before the enqueue and released when the frame is
  refused (fork requests included); the record carries the handle's owner.
- Section 5 item 8: the genesis fault stops the node with `logger.Fatalf` naming "cannot read the key
  registry" (genesis creation runs before the start-up error classes of `services`); `genesisTool`'s
  check returns the error.
- Section 5 item 10: the source is the bx frame's transport IP from `tcpip.RealIPForHandle` (the zero
  address for a released handle, which that function answers with itself - final review T9-1); a
  refusal re-arms the expectation, so another source's copy is still taken.
- Section 2: the accepted loop closes its connection itself on `<-BAD->`, also when another connection
  is stored under the key.
- Section 5 item 2: the whole of phase 1's recovery (confirmed DB, bad-transaction DB, memory pools)
  runs under the stripe, and every successful recovery's D0 write ends the provisional mark.
