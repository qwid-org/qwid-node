# Stage 3B: P2P wire - design

Status: design, awaiting approval (builder check pending)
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
today).

**Transcript.** Both sides sign, with the node key as today,

`common.SigningMessage(KindP2P, H(T))`, `KindP2P = "QWID-p2p-v2"`,

`T = LB("QWID-P2P-HS-v2") ‖ role (1 byte: 'I' or 'R') ‖ topic ‖ LB(KEM name) ‖ nonceI ‖ nonceR ‖ LB(kemPubI) ‖ LB(kemCt) ‖ idI (20) ‖ idR (20)`

where `idI`/`idR` are the key ids of the two presented public keys and `role` is
the SIGNER's role. `SigningMessage` binds the ChainTag (so a signature made for
one network verifies on no other, and the handshake is covered by the same
source scan as every other QWID signature). The responder knows `idI` from msg1;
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

**Deadlines (KEYS-07):** the responder waits at most `handshakeHelloTimeout` = 3 s
for msg1 and `handshakeTimeout` = 10 s for the whole exchange; the initiator
keeps 10 s.

## 2. A failed record ends the connection (KEYS-06)

`encryptedConn.Read`: a record whose length is out of range or whose AEAD open
fails makes the connection **broken for good**: the error is stored and every
later `Read` returns it (`ErrRecordCorrupt`, wrapping the cause). A timeout is
not such a failure: the partial-record resume (S1-08) and Task 9's deadlines keep
working. `io.EOF`/`ErrUnexpectedEOF` stay what they are (the peer went away).

Outbound loop (`tcpip/listenerTcpService.go`): on `ErrRecordCorrupt` it closes the
stream (pointer-checked removal, sender stopped) and re-dials at once instead of
reading on for up to `ConnectionMaxTries`; other errors keep today's handling.
The accepted loop already closes. The wrong comment on `Receive` is corrected.
No penalty: a damaged record on an authenticated link is a transport fault or an
on-path attacker, not the peer's doing.

## 3. Handshake slots (KEYS-07)

- Pending handshakes are counted **per topic**: 32 per topic (today 32 for the
  whole node), 4 per source IP per topic as today.
- Of each topic's 32, **8 are reserved for operator-chosen sources**
  (`tcpip.IsOperatorChosenSource`: `WHITELIST_IP`, CLI peers, peers we hold an
  outbound sync connection to): other sources can occupy at most 24.
- The hello checks of section 1 run before the KEM encapsulation and the
  signature, so a connection that sends nothing or garbage costs a socket for at
  most 3 s and no public-key operation.
- The self-nonce topic's own link (loopback or our own address) is never refused
  for lack of a slot.
- The per-IP connection rate (20 a minute) stays as it is; since 3A it is a flat
  60 s ban.

Worst case after the change: an attacker needs 6 addresses per topic to fill the
24 open slots, renewing every 3 s (today: 8 addresses for the whole node, every
10 s); operator-chosen peers still connect. A per-/24 bucket is not added (my
call: on IPv4 behind CGNAT it would group honest nodes; the reserved slots are
the protection).

## 4. Signed RPC requests after a node restart (GENESIS-06 remainder)

The node records its start time; a signed RPC request whose guard time is earlier
is refused with "request was signed before this node started - send it again".
That closes the replay of a captured request across a restart (the replay cache
is memory-only). Signed operations are accepted from loopback only, so wallet and
node share a clock. One legitimate request is refused: one signed and queued
while the client was reconnecting across the restart; the user repeats it (a
`TRAN` is never resent automatically, AUD-M8, so nothing is sent twice).
Binding the request to a node id is not added (loopback RPC; the ChainTag binding
from 2A stays).

## 5. Items deferred by stage 3A

1. **Send buffer cap.** Peer sockets other than loopback get
   `SetWriteBuffer(512 KiB)` (inbound and outbound, at creation). A reader that
   stops is then cut by 3A's minimum-rate rule within about 10 s + 512 KiB /
   16 KiB/s ≈ 42 s instead of up to ~250 s. Cost: on a long path the send rate is
   bounded by about buffer / round-trip time (512 KiB / 200 ms ≈ 2.5 MiB/s),
   above anything a 12 MB answer needs inside its deadline.
2. **Phase 1's bad-transaction-DB path** (`blocks/processBlock.go` ~:700-753)
   writes TT/D0 through the transactionsPool hash stripe (`BlockMutex -> stripe
   -> tp.rwmutex`, the order 3A established), so a concurrent provisional store
   cannot overwrite a validated copy. Node-local; the block's verdict is
   unchanged.
3. **Stale header-request records.** An EMPTY `sh` (`takeAnyHeaderRequest`) is
   accepted only against a record at most 2 minutes old; non-empty answers keep
   the 7.5-minute window (3A). So a stale record cannot end the catch-up grace
   early.
4. **Stale handles.** `RecycleTopicConnection` / `DropTopicConnection` take the
   node id the caller means and act only if the handle still belongs to it,
   checked and closed under one `PeersMutex` hold; the quiet-death path
   (`listenerTcpService.go` ~:488-495) does its check and removal under one hold.
   `syncService.fallbackMissing` moves to the source-IP key its slot already
   uses.
5. **Key-registry journal (`PJ`).** No key-format change. A meta key records the
   highest journalled height; start-up's sweep is skipped when it is not above
   the height the node continues from (the normal case: one read instead of
   loading the whole journal). At a persist point, journal entries at or below
   the EVM journal floor F (nothing rewinds below F) are deleted, at most 64 per
   call, oldest first - the same pacing as the `EU` records. A rewind below F is
   already refused.
6. **Unbounded tables.** `verifiedNodeIDs` (written, never read) is removed;
   `connRate`, `msgRate` and `lastReconnect` drop entries whose window has
   passed and are capped at 4096 entries (oldest out).
7. **Dropped frames (3A final review m-4).** `dispatch` reports whether the frame
   was queued for the target; a header request that was dropped leaves no request
   record and does not arm the per-peer request throttle.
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
  role or topic fails; a bad signature charges once; the 3 s hello deadline.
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
- Full suite, `-race` on tcpip and services. A two-node local run (two processes,
  loopback) is recommended before the testnet is upgraded: no unit test covers
  two real binaries.

## Documentation

CLAUDE.md (handshake v2, flag day, new known limits), README (operator: upgrade
all nodes together; what the "another handshake version" and "another network"
log lines mean), the verification table rows KEYS-05/06/07, GENESIS-05/06.
