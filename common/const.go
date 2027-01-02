package common

import (
	"bytes"
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/joho/godotenv"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/logger"
)

var (
	Decimals       uint8 = 8
	MaxTotalSupply int64 = 230000000000000000
	InitSupply     int64 = 23000000000000000
	RewardRatio          = 2e-8
	// RewardRatioPerE10 is RewardRatio in units of 1e-10, the exact integer
	// form GetReward uses (S9-02); set from genesis reward_ratio.
	RewardRatioPerE10 int64 = 200
	ValidationTag           = "validationTag"
	// BlockTimeInterval is the target block time in seconds (genesis
	// block_time_interval, >= 1); the difficulty controller steers the mean
	// block time to it (stage 3E section 4).
	BlockTimeInterval        int64 = 10
	MaxBlockTimeInterval     int64 = 2000
	MinNumberOfBlocksInStake int64 = 36 // about 6 minutes; a protocol constant
	MaxBlockForwardInTime    int64 = 15
	// The difficulty controller (stage 3E section 4.1, DEVNET-05): from
	// height 3 a block's difficulty is its parent's plus DifficultyGain x
	// (BlockTimeInterval x w - span) / w, w = min(DifficultyWindow, h-2) and
	// span the time of the parent's last w intervals; the step is clamped to
	// +-DifficultyMaxStep and the difficulty to MinDifficulty..MaxDifficulty.
	// Protocol constants (compiled).
	DifficultyWindow  int64 = 4
	DifficultyGain    int64 = 4
	DifficultyMaxStep int64 = 120
	// MinDifficulty: an account wins about 24% of its seconds at 500, so
	// "every account wins every second" cannot be reached.
	MinDifficulty int32 = 500
	// MaxDifficulty: the largest difficulty whose lottery threshold
	// exponent 1280 - d/10 is not negative.
	MaxDifficulty          int32 = 12800
	MaxGasUsage            int64 = 13700000 // per-transaction / per-EVM-call gas ceiling
	MaxGasPrice            int64 = 100000
	MaxPeersConnected      int   = 6
	MaxPeersSharedInHi     int   = 3 // NP-M14: cap peer IPs shared per 'hi' message (topology-leak reduction)
	NumberOfHashesInBucket int64 = 20
	NumberOfBlocksInBucket int64 = 20
	MaxNumberOfTxBans      int   = 50 // number of bans
	NumberWhenWillBan            = 100
	MinStakingForNode      int64 = 100000000000000
	MinStakingUser         int64 = 100000000000 // should be 100000000000
	// Attestations (stage 3E design section 1). Operators of delegated
	// accounts that cannot produce (outside the top 128, below the node
	// minimum) sign nonces; a block that embeds them gets an easier lottery
	// threshold, by the matured stake of the attesting accounts, and pays
	// them a share of its reward pro rata to that stake. AttestationSlots ==
	// 0 switches the whole mechanism off - the default, so a genesis that
	// does not set it keeps the former rules and block encoding. With it on,
	// it caps the attestations one block carries.
	AttestationSlots int64 = 0
	// AttestationProducerPerMille is the producer's share of the block
	// reward; the rest is shared by the counting attestations pro rata to
	// their accounts' matured stake over all attester stake, and what they
	// do not take is not minted.
	AttestationProducerPerMille int64 = 900
	// MinStakingForAttester: what a delegated account must hold (matured for
	// MinNumberOfBlocksInStake blocks) for its operator to attest. 10 QWD.
	MinStakingForAttester int64 = 1_000_000_000
	OraclesHeightDistance int64 = 6     // one minute on average
	VotingHeightDistance  int64 = 60    // 60 => ten minute on average
	MaxTransactionDelay   int64 = 60480 // one week
	// HeldTxFeePerWeek is what holding one slot of the escrow or multisig pool
	// for MaxTransactionDelay blocks costs, on top of the ordinary fee, pro
	// rata for shorter holds (audit 2026-11-13, F-POOL-01). 1 QWD.
	HeldTxFeePerWeek int64 = 100_000_000
	// MaxTransactionAgeBlocks bounds how far below the including block a
	// transaction's Height may lie (S4-01): wallets stamp the current tip, so a
	// transaction older than this (or one claiming a height above its block) is
	// a replay or a forged exemption. 8640 blocks is one day.
	MaxTransactionAgeBlocks int64 = 8640
	// RandaoCommitExpiry bounds how long a producer's RANDAO commitment binds
	// it (S4-06). Within it, the producer's next block must reveal the
	// committed seed; after it, the commitment lapses and the block carries no
	// reveal. It only matters for a producer that lost the secret its seeds
	// derive from (a wallet without a recovery phrase meeting a key change):
	// such a node cannot produce until its commitment lapses. One day.
	RandaoCommitExpiry int64 = 8640
	// DexTokenCallGas is the EVM budget of the token call inside a DEX
	// operation; it is part of a DEX transaction's minimum gas (S6-03), so the
	// execution is paid for.
	DexTokenCallGas int64 = 210000
	// ImplicitViewGas is the gas of each contract view block execution makes
	// on its own (stage 2D, EVM-02): a token-shaped deployment's name(),
	// symbol() and decimals(), a DEX order's two balanceOf(). It is reserved
	// in the declared floor (Transaction.ImplicitViewReserve), so the views are
	// paid for; a view that needs more fails (deployed, not registered; order
	// skipped). Never raised to make a test pass.
	ImplicitViewGas int64 = 50_000
	// TokenViewsPerDeploy and DexViewsPerOrder count the implicit views of a
	// token-shaped deployment and of a DEX order.
	TokenViewsPerDeploy int64 = 3
	DexViewsPerOrder    int64 = 2
	// MaxTokenTextBytes bounds a registered token's name and symbol
	// (TokenTextFromABI): a longer one is not registered.
	MaxTokenTextBytes = 64
	// RPCViewGasLimit is the gas of a contract view run for a wallet over RPC
	// (GTBL, VIEW; audit 2026-12-05 WEB-05). Not a consensus value: views
	// inside block application run on ImplicitViewGas (stage 2D, EVM-02).
	RPCViewGasLimit int64 = 1_000_000
	// RPCViewConcurrency is how many RPC views may run or wait for the state
	// at once; a further one is refused (RPCViewBusyReply), never queued.
	RPCViewConcurrency = 2
	// EVMGasEstimateHeadroom: wallets declare this multiple of the minimum for
	// contract calls and deployments. The EVM runs on exactly the declared
	// gas, so the headroom is paid for, not given away (S6-03).
	EVMGasEstimateHeadroom       int64 = 10
	MaxTransactionInMultiSigPool int64 = 60480 //one week
	// MaxNumberTransactionInChunk sizes one bt request / bx answer during
	// missing-transaction recovery. 500 txs ≈ up to ~3MB with embedded pubkeys,
	// comfortably under the TransactionTopic message cap; the request itself is
	// 500 hashes = 16KB. Paced at 5 chunks/s this moves ~2500 tx/s. Large
	// writes are safe since the write deadline scales with message size
	// (tcpip Send) - a flat deadline used to cut them mid-record and
	// desynchronise the encrypted stream.
	MaxNumberTransactionInChunk          = 500
	ConnectionMaxTries                   = 10
	BannedTimeSeconds              int64 = 60                  // DoS hardening: was 2s; ~6 block intervals
	MaxBannedTimeSeconds           int64 = 3600                // NETWORK-06: a repeated ban doubles from BannedTimeSeconds up to this
	MessageInitialization                = [4]byte{2, 0, 2, 9} // will be overwrite in init() by MaxMessageSizeBytes
	MaxMessageSizeBytes            int32 = 151126018           // should be adjusted to maximal message sent
	DefaultWalletHomePath                = "/.qwid/wallet/"
	DefaultBlockchainHomePath            = "/.qwid/db/blockchain/"
	ConnectionsWithoutVerification       = [][]byte{[]byte("TRAN"), []byte("STAT"), []byte("ENCR"), []byte("DETS"), []byte("STAK"), []byte("ACCS"), []byte("SHIS"), []byte("STKR"), []byte("ADEX"), []byte("PUBA"), []byte("RBND"), []byte("HELO"), []byte("VALS"), []byte("CHTG"), []byte("BHAT"), []byte("VOID"), []byte("CRED"), []byte("TIPS"), []byte("CVEW"), []byte("SIMU"), []byte("INCL")}
	CurrentHeightOfNetwork         int64 = 23

	// SyncedTolerance is how many blocks behind the observed network height this
	// node may be and still count as synced. The network keeps producing while we
	// import, so requiring exact equality would keep IsSyncing latched forever and
	// the node would never produce a block. Same magnitude as the "small height
	// difference" threshold used by the sync consensus check.
	SyncedTolerance int64 = 4
	// MaxStartupRewind bounds how far the startup chain check may rewind the local
	// chain when its tip does not verify. Anything deeper is left to the sync
	// service, which resolves forks against live peers.
	MaxStartupRewind int64 = 128

	// MinPeersForLargeSync is how many live peers must confirm a large height
	// claim before the node syncs straight to it (claims within
	// HEIGHT_OF_NETWORK skip the check entirely). Overridable with
	// MIN_PEERS_FOR_LARGE_SYNC in ~/.qwid/.env. The effective quorum is
	// additionally capped at the number of actually connected sync peers, so a
	// small network is never asked for confirmations it cannot have.
	MinPeersForLargeSync int = 3

	// CompressBx enables flate compression of large bx sync answers (sent as
	// bz messages). Off by default; set COMPRESS_BX=true in ~/.qwid/.env to
	// enable on the SERVING node. Receivers always understand bz.
	CompressBx = false

	// Per-topic inbound message-size caps (bytes) — DoS hardening (sub-project A).
	// Replace the single 151MB MaxMessageSizeBytes ENFORCEMENT (the wire marker
	// MessageInitialization/MaxMessageSizeBytes are unchanged). Sized generously
	// per topic so no legit traffic breaks. TransactionTopic intentionally keeps
	// the full MaxMessageSizeBytes cap (see MaxMessageSizeForTopic in
	// tcpip/helper.go): tx-gossip (up to MaxTransactionsPerBlock txs) and sync
	// "bx" recovery (up to MaxNumberTransactionInChunk txs) are sent as
	// un-chunked batches, so a tighter per-message cap would reject legitimate
	// batches and get honest peers banned. Tightening it requires chunking
	// those send paths (documented follow-up).
	MaxMsgSizeSmall int32 = 65536 // 64KB  — default for topics carrying tiny fixed messages
	// MaxMsgSizeNonce caps the Nonce/SelfNonce topics. They are NOT "tiny fixed
	// message" topics, which is what the original 64KB cap assumed:
	// services.BroadcastBlock publishes every newly produced block to peers over
	// the Nonce topic, and a block carries one 32-byte hash per transaction
	// (blocks/Block.go GetBytes), so a full block runs to roughly
	// MaxTransactionsPerBlock*HashLength bytes — around 160KB, far past 64KB.
	//
	// Under light load blocks stayed under 64KB and the mismatch was invisible.
	// Once the pool held enough transactions to fill blocks, every block
	// broadcast was rejected by every peer as over-long and the chain stopped
	// advancing. Derived from the block limits rather than hardcoded so that
	// raising MaxTransactionsPerBlock cannot silently reintroduce the stall.
	//
	// The same held for the embedded oracle proofs (audit 2026-11-15): up to
	// one validator nonce per delegated account, ~2 KB each with the second
	// signature, so a full block ran to ~0.9 MB against a 225 KB cap. The
	// proofs now have their own budget, MaxOracleProofBudgetBytes, which
	// producers keep to (blocks.FitOracleProofs).
	MaxMsgSizeNonce int32 = int32(MaxTransactionsPerBlock)*int32(HashLength) + MaxOracleProofBudgetBytes + MaxAttestationBudgetBytes + MaxMsgSizeSmall
	// MaxAttestationBudgetBytes: the encoded attestations one block may carry
	// (docs/SPEC_attestation_difficulty.md). ~127 nonces of 1-2 KB fit easily.
	MaxAttestationBudgetBytes int32 = 512 << 10
	// MaxOracleProofBudgetBytes: the encoded oracle proofs one block may
	// broadcast - 16 KB on average for each of 255 delegated accounts, room
	// for signature schemes far larger than Falcon and MAYO.
	MaxOracleProofBudgetBytes int32 = 4 << 20
	MaxMsgSizeSync            int32 = 16777216 // 16MB  — Sync (block-header batches, ~3.2MB real max)
	// MaxTxMessageBytes is the byte budget of one transaction-topic message
	// (tx gossip, st and bx answers): senders split longer batches. One
	// transaction is at most a few MB (data bounded by gas, signature by 64KB,
	// output logs by the EVM log gas), so a batch always fits.
	MaxTxMessageBytes int = 12 << 20
	// MaxMsgSizeTx caps a transaction-topic frame: the budget plus headroom. It
	// used to be the global 151MB - memory a peer could make us hold for every
	// half-sent frame, on every connection (audit 2026-11-13, F-NET-01).
	MaxMsgSizeTx  int32 = 16<<20 + MaxMsgSizeSmall
	MaxMsgSizeRPC int32 = 1048576 // 1MB   — RPC (localhost-bound)

	// Per-IP rate limits — DoS hardening.
	MessageRateLimit            int   = 100 // max messages per window per IP
	MessageRateWindowSeconds    int64 = 10
	ConnectionRateLimit         int   = 20 // max connection attempts per window per IP; 20 tolerates a legit multi-topic (tx/nonce/self-nonce/sync) restart+retry
	ConnectionRateWindowSeconds int64 = 60

	MaxInboundConnectionsPerTopic int = 64 // NP-H2: cap concurrent inbound conns per topic (~10x the ~6 legit peers) to bound fd exhaustion / slow-loris
	MaxConcurrentRPCConnections   int = 64 // NP-H6: cap concurrent RPC conns (HTTP servers hold ~1 persistent conn each) to bound fd exhaustion
)

// The block, pool and block-gas sizes are compiled protocol constants (stage
// 3E section 11, DOCS-01): genesis no longer sets them, so every size derived
// from them at package init (MaxMsgSizeNonce, GossipVerifyBudget,
// MaxHashesPerBodyRequest, RevealLaneGasShare, the escrow/multisig pool
// capacity) agrees on every binary, and a change is a protocol-digest change.
const (
	MaxTransactionsPerBlock int16 = 5000 // on average 500 TPS
	MaxTransactionInPool    int   = 50000
	// MaxGasUsagePerBlock caps the SUM of every transaction's declared GasUsage in
	// one block. It must accommodate a full block of minimum-gas transfers, each
	// of which declares GasUsageEstimate()'s 30000 floor: 150,000,000 is
	// MaxTransactionsPerBlock x 30,000, now a value of its own (stage 3E section
	// 11). Using the per-call MaxGasUsage (13.7M) as the block sum cap instead
	// limited a block to 13.7M/30000 ~= 456 transfers (QWID-2026-38 regression):
	// MaxGasUsage bounds a SINGLE transaction / EVM call, not the whole block's
	// fee-basis gas total.
	MaxGasUsagePerBlock int64 = 150_000_000
)

// db prefixes
var (
	BlocksDBPrefix        = [2]byte{'B', 'I'}
	StatDBPrefix          = [2]byte{'M', 'S'}
	BlockHeaderDBPrefix   = [2]byte{'H', 'B'}
	WalletDBPrefix        = [2]byte{'W', '0'}
	PubKeyDBPrefix        = [2]byte{'P', 'K'}
	PubKeyMarshalDBPrefix = [2]byte{'P', 'M'}
	// VoidedTxDBPrefix marks a transaction that is recorded on the chain but
	// whose value never moved. Nothing else records this: both ways it can
	// happen — an escrow cancellation, or a multisig transaction that expired
	// without collecting its signatures — end by removing the transaction from
	// its pool, after which it is indistinguishable from an ordinary settled
	// one. That is how a reversed 20M QWD transfer came to be listed as
	// "Confirmed". The stored value is the height it was voided at followed by
	// one reason byte.
	VoidedTxDBPrefix                   = [2]byte{'C', 'X'}
	PubKeyMerkleTrieDBPrefix           = [2]byte{'M', 'K'}
	PubKeyRootHashMerkleTreeDBPrefix   = [2]byte{'R', 'K'}
	PubKeyBytesMerkleTrieDBPrefix      = [2]byte{'B', 'K'}
	BlockByHeightDBPrefix              = [2]byte{'B', 'H'}
	TransactionsHashesByHeightDBPrefix = [2]byte{'R', 'H'}
	MerkleTreeDBPrefix                 = [2]byte{'M', 'M'}
	MerkleNodeDBPrefix                 = [2]byte{'N', 'N'}
	RootHashMerkleTreeDBPrefix         = [2]byte{'R', 'R'}
	TransactionDBPrefix                = [2]byte{'T', 'T'}
	// IncludedTxDBPrefix maps a transaction hash to the height of the block that
	// committed it on the current canonical chain. It is written when a block is
	// applied and cleared for any block a rewind removes, so its presence is the
	// authoritative "already in a block" signal — independent of the
	// sender-declared height that the old duplicate check searched by
	// (QWID-2026-19).
	IncludedTxDBPrefix = [2]byte{'I', 'X'}
	// MaxKeysPerIdentity bounds how many distinct public keys one identity
	// (MainAddress) may register in the pubkey patricia trie. A legitimate
	// identity accumulates at most a handful over the chain's life: its primary
	// self-registration, its secondary, and one more per voted scheme change.
	// The cap stops QWID-2026-16, an attacker signing an unbounded stream of
	// registrations under a single controlled identity to make its address list
	// — rebuilt in full on every registration — grow without bound.
	MaxKeysPerIdentity = 32
	// PubKeyRegistrationJournalDBPrefix records, per block height, which pubkey
	// addresses that block NEWLY registered, so a rewind can undo exactly those
	// registrations and no others (QWID-2026-07 annex). Without it a fork rewind
	// left orphaned-branch key registrations in place, where the newest-first
	// scan of LoadPubKeyWithPrimaryOfLength could let a stale same-length key
	// shadow the canonical one. Key: prefix + height(8) + derivedAddr(20);
	// value: mainAddress(20).
	PubKeyRegistrationJournalDBPrefix = [2]byte{'P', 'J'}
	// PubKeyRegistrationHeightDBPrefix + derivedAddr(20) holds the height of
	// the block that registered that key (8 bytes) - the historical key
	// registry (S3-06). Block application asks "which keys did this identity
	// have after the parent block" instead of "which keys does it have now",
	// so neither the order of work inside one block nor a registration left
	// over from an abandoned apply can change a verdict. No record means
	// height 0: genesis keys and keys stored before the index existed.
	// A ninth byte 1 or 2 marks a voidable registration: the key was
	// authorised by another key's signature, of slot 1 or slot 2 (P-01,
	// KEYS-13, pubkeys.StoreRegistration).
	PubKeyRegistrationHeightDBPrefix = [2]byte{'P', 'R'}
	// SchemeBreaksDBPrefix (one record) lists the blocks that marked a
	// signature scheme as broken (blocks.brokenSlots), 9-byte entries:
	// height(8) ‖ mask of the slots broken (1, 2 or 3). A key that joined an
	// identity on a signature of a broken slot less than
	// RecoveryCommitMaturityBlocks before such a block is void from it on
	// (pubkeys.VoidedAsOf, P-01, KEYS-13). Derived from the chain; trimmed on
	// rewind.
	SchemeBreaksDBPrefix = [2]byte{'P', 'B'}
	// RetiredSchemesDBPrefix (one record) lists the signature schemes the
	// chain replaced, each with the height of the block that replaced it
	// (pubkeys.SchemeRetiredAsOf, P-08): an address opening accepts a key of
	// a scheme in force or retired, and of no other. Trimmed on rewind.
	RetiredSchemesDBPrefix = [2]byte{'P', 'S'}
	// SchemeChangesDBPrefix (one record) lists every block that changed a
	// signature-scheme slot (stage 3E section 7), 9-byte entries ascending
	// by height: height(8) ‖ kind (pubkeys.SchemeChange*: 1 a pause of the
	// live primary, 2 a replacement of the primary, 3 an un-pause of the
	// primary, 4 a replacement of the spare). A spare replacement is spaced
	// SchemeChangeSpacingBlocks after the latest of them
	// (pubkeys.LastSchemeChangeAsOf). Built like PB and PS: no journal entry,
	// trimmed on rewind and by start-up's registry rollback.
	SchemeChangesDBPrefix = [2]byte{'P', 'C'}
	//StakingDBPrefix                    = [2]byte{'S', 'S'}
	TransactionPoolHashesDBPrefix    = [2]byte{'D', '0'}
	TransactionToSendHashesDBPrefix  = [2]byte{'E', '0'}
	TransactionSyncingHashesDBPrefix = [2]byte{'S', '0'}

	OutputLogDBPrefix = [2]byte{'Z', '0'}
	// Stage 2D EVM store (core/stateDB/store*.go; design sec. 3); the old
	// EV snapshots are gone (new genesis, no migration).
	//   ES address(20)+slot key(32) -> 32-byte value, never zero
	//   ER address(20) -> record (nonce, codeHash, storage-tree root, token)
	//   EC codeHash(32) -> code, non-empty; exists iff a record names it
	//   EN address(20)+depth(2)+path prefix -> storage-tree node
	//   EA depth(2)+path prefix -> contract-tree node
	//   ET address(20) -> one byte: index of registered tokens
	//   EU height(8, big-endian)+chunk(4, big-endian) -> undo journal
	//   EM (single key) -> E, evmRoot at E, journal floor F, contract-tree root
	EVMSlotDBPrefix         = [2]byte{'E', 'S'}
	EVMRecordDBPrefix       = [2]byte{'E', 'R'}
	EVMCodeDBPrefix         = [2]byte{'E', 'C'}
	EVMStorageNodeDBPrefix  = [2]byte{'E', 'N'}
	EVMContractNodeDBPrefix = [2]byte{'E', 'A'}
	EVMTokenIndexDBPrefix   = [2]byte{'E', 'T'}
	EVMUndoDBPrefix         = [2]byte{'E', 'U'}
	EVMMetaDBPrefix         = [2]byte{'E', 'M'}
	TokenDetailsDBPrefix    = [2]byte{'T', 'D'}

	// StateCommitDBPrefix + height holds the state root after that block
	// followed by the hash of the block stored at that height (HOSTSUPPLY-08),
	// written in the persist batch (S9-03): its presence commits the height,
	// its value lets startup verify the stored state and the block under it.
	StateCommitDBPrefix    = [2]byte{'S', 'C'}
	BadTransactionDBPrefix = [2]byte{'B', 'T'}
	EscrowPoolDBPrefix     = [2]byte{'E', 'P'}
	// MultiSignPoolDBPrefix mirrors EscrowPoolDBPrefix for the multisig pool.
	// That pool is consensus state rebuilt from applied blocks (main txs and
	// their confirmations enter it at block-apply time), so losing it on a
	// restart made any later block carrying a confirmation unappliable -
	// "no main transaction in multi signature pool" - forever.
	MultiSignPoolDBPrefix = [2]byte{'M', 'P'}
	// PendingPoolJournalDBPrefix + height(8, big-endian) + sequence(4)
	// journals every escrow/multisig pool change made by a block, so a rewind
	// can revert them (transactionsPool/pendingJournal.go, audit F3-07).
	PendingPoolJournalDBPrefix = [2]byte{'E', 'J'}
	// Per-account transaction-history index (account/txHistory.go):
	// prefix | address | sequence -> tx hash. Kept OUTSIDE the account state
	// snapshot so the snapshot stops growing with transaction history.
	TxHistorySentDBPrefix     = [2]byte{'H', 'S'}
	TxHistoryReceivedDBPrefix = [2]byte{'H', 'R'}
	// KeptSuffixDBPrefix holds the blocks a fork rewind removed from our chain,
	// so they can be re-applied if the adopted branch does not pass the old
	// tip in time (services/forkSuffix.go, audit 2026-12-04 H2): prefix+"META"
	// is the record, prefix+height(8) a kept block. Node-local, never in the
	// state root.
	KeptSuffixDBPrefix = [2]byte{'F', 'K'}
	// Stage 3F native state (core/stateDB/native*.go; design sec. 1.1),
	// node-local keys:
	//   NV type(1)+record key -> record value, never empty
	//   NT depth(2)+path prefix (NodeKeySuffix) -> native-tree node
	//   NW height(8, big-endian) -> view inputs of the persist point there
	//   HK staker(20)+seq(8, big-endian) -> staking-history event
	NativeValueDBPrefix    = [2]byte{'N', 'V'}
	NativeNodeDBPrefix     = [2]byte{'N', 'T'}
	NativeViewDBPrefix     = [2]byte{'N', 'W'}
	StakingHistoryDBPrefix = [2]byte{'H', 'K'}
)

// MaxForkRewindDepth bounds how far below our tip the common ancestor of a
// fork the sync service adopts may lie (audit 2026-12-04 H2): 128 blocks,
// ~21 minutes, the same bound as the startup rewind (MaxStartupRewind).
// Honest forks - two producers in one second, a short partition - are a few
// blocks deep; the cap keeps the damage one eligible producer can do per fork
// block to that, keeps our own staking snapshots (which stand in for the
// branch's state when its headers are judged) close to the branch, and stays
// far inside the dense snapshot window (SnapshotRetentionBlocks). A node left
// on a minority branch for longer needs a manual resync.
var MaxForkRewindDepth = MaxStartupRewind

// SnapshotRetentionBlocks is how far back a dense run of account/staking/DEX
// snapshots is kept. Every rewind the node performs on its own — the startup
// consistency check bounded by MaxStartupRewind, and the sync fork recovery —
// stays inside this window, so keeping it dense costs nothing in capability.
var SnapshotRetentionBlocks int64 = 4320 // ~12 hours at a 10 s block interval

// MaxBlocksBetweenPersistPoints bounds the blocks between two persist points
// (stage 2D): the live path persists every block; a sync batch persists at its
// end and spans at most NumberOfHashesInBucket+1 heights
// (syncService.headerRequestRange, the same bound as MaxBatchBodies); the
// kept-suffix re-application persists every NumberOfHashesInBucket blocks.
func MaxBlocksBetweenPersistPoints() int64 { return NumberOfHashesInBucket + 1 }

// CheckRetentionCoversRewinds reports an error when the retention window is
// shorter than a rewind the node promises: the fork recovery
// (MaxForkRewindDepth) and the start-up check (MaxStartupRewind), each plus
// the slack MaxBlocksBetweenPersistPoints - a rewind targets persist points
// only, so a rewind to depth d lands on the one at or below tip-d, which may
// lie that many blocks lower. The EVM undo journal keeps exactly this window
// (stage 2D, design sec. 5), so a shorter one would refuse rewinds the fork
// rules adopt. Shipped: 4320 >= 128 + 21.
func CheckRetentionCoversRewinds() error {
	gap := MaxBlocksBetweenPersistPoints()
	if SnapshotRetentionBlocks < MaxForkRewindDepth+gap || SnapshotRetentionBlocks < MaxStartupRewind+gap {
		return fmt.Errorf("SnapshotRetentionBlocks %d is below the deepest rewind the node performs plus the persist gap %d (fork %d, start-up %d)",
			SnapshotRetentionBlocks, gap, MaxForkRewindDepth, MaxStartupRewind)
	}
	return nil
}

// maxTotalSupplyBound is the bound the reward accumulator's arithmetic is
// proved for (account/accumulator.go: every minted amount stays below 2^58).
// Unexported: a load-time check of genesis.json, not a protocol constant.
const maxTotalSupplyBound int64 = 1 << 58

// MaxTotalSupplyRefusal refuses a genesis supply outside the accumulator's
// bound (R2-SWEEP-01): max_total_supply must be in 1..2^58-1 and init_supply
// in 0..max_total_supply. The node's start, genesisTool sign and the offline
// tools (internal/chainparams) all judge genesis.json with it.
func MaxTotalSupplyRefusal(maxSupply, initSupply int64) error {
	if maxSupply <= 0 || maxSupply >= maxTotalSupplyBound {
		return fmt.Errorf("max_total_supply %d must be in 1..%d (below 2^58, the reward accumulator's bound)",
			maxSupply, maxTotalSupplyBound-1)
	}
	if initSupply < 0 || initSupply > maxSupply {
		return fmt.Errorf("init_supply %d must be in 0..max_total_supply %d", initSupply, maxSupply)
	}
	return nil
}

func init() {
	if err := CheckRetentionCoversRewinds(); err != nil {
		panic(err)
	}
}

// SnapshotPruneInterval is how often the live path applies snapshot retention.
// Pruning scans the snapshot keyspace, so running it every block to delete a
// handful of keys would cost more than it reclaims.
var SnapshotPruneInterval int64 = 720 // ~2 hours

// SnapshotCheckpointInterval is the spacing of the sparse snapshots kept below
// the retention window. It bounds how far a deep rewind has to walk down to
// find restorable state, and with it the worst-case gap between two surviving
// snapshots.
var SnapshotCheckpointInterval int64 = 8640 // ~1 day

var chainID = int16(23)
var chainIDMutex = sync.Mutex{}
var nodeSignPrimary = false
var delegatedAccount Address
var rewardPercentage int16
var ShiftToPastInReset int64
var ShiftToPastMutex sync.RWMutex

func GetChainID() int16 {
	chainIDMutex.Lock()
	defer chainIDMutex.Unlock()
	return chainID
}

func SetChainID(chainid int16) {
	chainIDMutex.Lock()
	defer chainIDMutex.Unlock()
	chainID = chainid
}

func SetNodeSignPrimary(primary bool) {
	nodeSignPrimary = primary
}

func GetNodeSignPrimary(height int64) bool {
	if height == 0 {
		return true
	}
	if IsPaused() == false && IsPaused2() == false {
		if rand.Intn(2) == 0 {
			return true
		} else {
			return false
		}
	}
	//if nodeSignPrimary && (IsPaused() == false) {
	//	return true
	//}
	//if (nodeSignPrimary == false) && (IsPaused2() == false) {
	//	return false
	//}
	if IsPaused() == false {
		return true
	}
	if IsPaused2() == false {
		return false
	}
	return true
}

// operatorEnv reads the node's DELEGATED_ACCOUNT (1..255) and
// REWARD_PERCENTAGE (0..500, 500 = 50%) from .env, range-checked before the
// int16 cast (HOSTSUPPLY-11): 65,736 wrapped to 200 and -1 was accepted.
func operatorEnv(da, rp string) (int16, int16, error) {
	d, err := strconv.Atoi(da)
	if err != nil || d < 1 || d > 255 {
		return 0, 0, fmt.Errorf("DELEGATED_ACCOUNT in ~/.qwid/.env must be an integer in 1..255, got %q", da)
	}
	r, err := strconv.Atoi(rp)
	if err != nil || r < 0 || r > 500 {
		return 0, 0, fmt.Errorf("REWARD_PERCENTAGE in ~/.qwid/.env must be an integer in 0..500 (500 = 50%%), got %q", rp)
	}
	return int16(d), int16(r), nil
}

func GetDelegatedAccount() Address {
	return delegatedAccount
}

// SetDelegatedAccountForTest makes n this node's delegated account, which the
// node reads from .env once at start. Tests only: one process standing for
// several validators in turn. restore puts the former account back.
func SetDelegatedAccountForTest(n int16) (restore func()) {
	old := delegatedAccount
	delegatedAccount = GetDelegatedAccountAddress(n)
	return func() { delegatedAccount = old }
}

func GetMyRewardPercentage() int16 {
	return rewardPercentage
}

func init() {

	if !bytes.Equal(MessageInitialization[:], GetByteInt32(MaxMessageSizeBytes)) {
		logger.GetLogger().Fatal("set proper MessageInitialization that fit to MaxMessageSizeBytes. Must be: common.MessageInitialization == GetByteInt32(common.MaxMessageSizeBytes)", GetInt32FromByte(MessageInitialization[:]), GetByteInt32(MaxMessageSizeBytes))
	}
	enc1 := oqs.NewConfigEnc1()
	fmt.Print(enc1.ToString())
	enc2 := oqs.NewConfigEnc2()
	fmt.Print(enc2.ToString())

	SetEncryption(enc1.SigName, enc1.PubKeyLength, enc1.PrivateKeyLength, enc1.SignatureLength, enc1.IsPaused, true)
	SetEncryption(enc2.SigName, enc2.PubKeyLength, enc2.PrivateKeyLength, enc2.SignatureLength, enc2.IsPaused, false)

	//log.SetOutput(io.Discard)
	ShiftToPastInReset = 1
	homePath, err := os.UserHomeDir()
	if err != nil {
		logger.GetLogger().Fatal(err)
	}
	err = godotenv.Load(homePath + "/.qwid/.env")
	if err != nil {
		logger.GetLogger().Fatal("Error loading .env file", err)
	}
	da, rp, err := operatorEnv(os.Getenv("DELEGATED_ACCOUNT"), os.Getenv("REWARD_PERCENTAGE"))
	if err != nil {
		logger.GetLogger().Fatal(err)
	}
	delegatedAccount = GetDelegatedAccountAddress(da)
	rewardPercentage = rp
	ch, err := strconv.Atoi(os.Getenv("HEIGHT_OF_NETWORK"))
	if err != nil {
		logger.GetLogger().Panicln("Warning no declaration of HEIGHT_OF_NETWORK")
	} else {
		CurrentHeightOfNetwork = int64(ch)
	}
	// Optional: compress large bx sync answers (bz messages). Default OFF.
	if v := os.Getenv("COMPRESS_BX"); v == "true" || v == "1" {
		CompressBx = true
	}
	// Optional operator override of the large-sync confirmation quorum.
	if raw := os.Getenv("MIN_PEERS_FOR_LARGE_SYNC"); raw != "" {
		if v, err := strconv.Atoi(raw); err != nil || v < 1 {
			logger.GetLogger().Println("MIN_PEERS_FOR_LARGE_SYNC must be an integer >= 1, got",
				raw, "- keeping default", MinPeersForLargeSync)
		} else {
			MinPeersForLargeSync = v
		}
	}
}

// Reasons a transaction was voided, stored as the last byte of a
// VoidedTxDBPrefix record. The names double as the state reported to clients.
const (
	VoidedCancelled byte = 0 // an escrow transfer its owner cancelled before it matured
	VoidedExpired   byte = 1 // a multisig transaction that never collected enough signatures
)

// VoidedRecord builds the stored value for a voided transaction.
func VoidedRecord(height int64, reason byte) []byte {
	return append(GetByteInt64(height), reason)
}

// VoidedReason reads the reason back, returning the empty string when the
// record is missing or malformed — an unreadable marker must not be reported as
// some arbitrary state.
func VoidedReason(record []byte) string {
	if len(record) == 0 {
		return ""
	}
	switch record[len(record)-1] {
	case VoidedCancelled:
		return "cancelled"
	case VoidedExpired:
		return "expired"
	}
	return ""
}

// AttestationsEnabled reports whether the genesis switched attestations on
// (docs/SPEC_attestation_difficulty.md).
func AttestationsEnabled() bool {
	return AttestationSlots > 0
}

// WalletStakeMinimum is the smallest stake a wallet lets its user send. A
// wallet does not read the genesis, so for a stake flagged "Intend to be an
// Operator" it allows MinStakingForAttester - the node refuses it (pool
// admission, blocks.MinOwnStake) unless attestations are on.
func WalletStakeMinimum(intendOperator bool) int64 {
	if intendOperator && MinStakingForAttester < MinStakingUser {
		return MinStakingForAttester
	}
	return MinStakingUser
}

// AttestationBonusResolution is the unit of the attestation bonus q (stage
// 3E section 1.3): q thousandths of the lottery threshold, 0..1000 - the
// share of all eligible matured stake whose attestations count in the block.
const AttestationBonusResolution int64 = 1000

// ChainParamsBytes encodes, length-prefixed, the attestation parameters a
// client needs to decode blocks: the node appends them to its ENCR answer.
// 24 bytes: slots, producer per mille, attester minimum (stage 3E: the bonus
// denominator is gone; clients and node ship together).
func ChainParamsBytes() []byte {
	b := GetByteInt64(AttestationSlots)
	b = append(b, GetByteInt64(AttestationProducerPerMille)...)
	b = append(b, GetByteInt64(MinStakingForAttester)...)
	return BytesToLenAndBytes(b)
}

// ApplyChainParams sets the parameters ChainParamsBytes encoded (exactly 24
// bytes; any other length is refused and changes nothing). An empty
// input - a node from before attestations, which sends nothing there - means
// attestations are off.
func ApplyChainParams(b []byte) error {
	if len(b) == 0 {
		AttestationSlots = 0
		return nil
	}
	v, _, err := BytesWithLenToBytes(b)
	if err != nil {
		return fmt.Errorf("chain parameters: %w", err)
	}
	// Exactly what ChainParamsBytes writes: a pre-3E node's longer answer
	// (it carried the bonus denominator) is refused, never misread.
	if len(v) != 24 {
		return fmt.Errorf("chain parameters: %d bytes, want 24 - the node runs another version", len(v))
	}
	AttestationSlots = GetInt64FromByte(v[0:8])
	AttestationProducerPerMille = GetInt64FromByte(v[8:16])
	MinStakingForAttester = GetInt64FromByte(v[16:24])
	return nil
}

// ExpiryMarginBlocks was the margin the website added to
// MaxTransactionAgeBlocks before it sent an unincluded transaction again. It
// was too small - a fork rewind brings back up to MaxForkRewindDepth blocks -
// and no program uses it now: the website and the sale bot wait for
// NeverIncludable. Only a sale bot test still names it, as a wait that is too
// short to expire a delivery.
const ExpiryMarginBlocks int64 = 10

// NeverIncludable reports whether a transaction stamped at stamp
// (Transaction.Height) that is not on our chain at height can never be: no
// block above stamp + MaxTransactionAgeBlocks includes it, and no block more
// than MaxForkRewindDepth below the highest tip of a live kept record comes
// back. Callers read the height and the rewind sequence before the status
// and the sequence again after it. A changed or odd sequence is indeterminate:
// the height and the status are not one view. Only then may a sender build a
// second transaction in its place.
// Written as a difference, so a stamp near MaxInt64 cannot wrap it.
func NeverIncludable(stamp, height int64) bool {
	return height-stamp > MaxTransactionAgeBlocks+MaxForkRewindDepth
}

// MaxLockBlocks is the longest a stake lock may take to release in full
// (stage 2C, owner's decision): 15 768 000 blocks, ~5 years at 10 s. A lock
// of L must release at least ceil(L / MaxLockBlocks) per block; there are no
// permanent locks (account.LockScheduleRefusal). A validity rule from
// genesis, genesis allocations included.
const MaxLockBlocks int64 = 15768000

// MaxActiveLocks and MaxForeignLocks bound the unreleased locks of one
// staking position (account.LockCounts.CanAdd), the second those paid by other
// addresses (R4-STATE-01, protocol 3F-3: 64/63 before). A position is one
// native record holding all its locks, and every write journals the whole old
// value: at 8 a touch journals about 457 B (TestJournalPerTouchAtLockCap), so
// a block of 5,000 touches stays within the undo window stage 2D documents.
const MaxActiveLocks = 8
const MaxForeignLocks = 7
const LockExpiryCleanupPerBlock = 64

// OperatorChangeDelayBlocks is how long a recorded change of a delegated
// account's operator waits before it takes effect (stage 2C, GOV-02, owner's
// decision): 8640 blocks, ~1 day at 10 s - longer than any unlocked
// delegator needs to leave (MinNumberOfBlocksInStake). A change recorded at
// height P is in force for the blocks from P + OperatorChangeDelayBlocks on
// (account.OperatorAt). A validity rule from genesis.
const OperatorChangeDelayBlocks int64 = 8640

// DexMinimumLiquidity is the number of DEX share units the first deposit
// into a pool locks for good (stage 3F, design 8.2, D3): the first provider
// gets isqrt(c * k) - DexMinimumLiquidity shares, the pool counts all of
// them, so a pool can never be emptied and the first-depositor inflation
// attack fails.
const DexMinimumLiquidity int64 = 1000

// RewardAccumulatorScaleBits is the scale of a delegated account's reward
// accumulator (stage 3F, design 5.1, D7): acc is the reward per base unit of
// stake times 2^RewardAccumulatorScaleBits.
const RewardAccumulatorScaleBits = 64

// MaxOraclesHeightDistance bounds genesis oracles_height_distance (stage 2A
// network binding): genesis refuses a distance outside 1..64, so an oracle
// proof's ancestor is a few parents back by rule, not by the habit of configs.
const MaxOraclesHeightDistance int64 = 64

// RPCViewBusyReply is the whole RPC reply to a GTBL or VIEW the node refused
// because RPCViewConcurrency views are already running or waiting. Clients
// compare a reply with it before reading the reply as a view's output.
const RPCViewBusyReply = "node busy: too many contract views running, try again shortly"

// RPCViewErrorPrefix starts the RPC reply to a VIEW whose run failed -
// reverted, out of gas, any EVM error - followed by the error and the
// returned data. Clients test for it before reading a reply as the view's
// output; without it a failed view read as success with empty output.
const RPCViewErrorPrefix = "view failed: "

// Cheap-work limits on the transaction topic (AUD5-3A-10, design section 8).
// Variables only because MaxTransactionsPerBlock, which they derive from, is
// one; nothing assigns them.
var (
	// GossipVerifyBudget is how many signature verifications of GOSSIPED
	// transactions one source (transport IP: every node id behind it shares
	// it) may cost this node per GossipVerifyWindow (LEDGER-08). Twice one
	// block's worth: honest load is at most MaxTransactionsPerBlock new
	// transactions network-wide per block interval. Counted only for
	// transactions this node does not already hold (pooled or confirmed),
	// so re-gossip of known ones costs nothing. Past it the rest of the
	// frame is dropped unverified, uncharged; relays send each hash once, so
	// such a transaction stays out of our pool until another source sends it
	// or a block includes it (its body then comes through st/bt). Fixed
	// window: up to twice the budget across a window edge. Solicited bodies
	// (bx/bz answers, expected st answers) and RPC TRAN are outside it.
	GossipVerifyBudget = 2 * int(MaxTransactionsPerBlock)
	// MaxHashesPerBodyRequest caps the hashes one st or bt request may name,
	// over all its fields (NETWORK-02 residual): an honest request names one
	// live block's missing list (st) or a chunk of MaxNumberTransactionInChunk
	// (bt). A longer one never reaches a handler: the transaction-topic
	// decoder drops a message of more than MaxTransactionsPerBlock items
	// whole and its sender is charged once (ruling R21); the handlers'
	// capBodyRequest, which answers the first MaxHashesPerBodyRequest
	// hashes, is only a backstop.
	MaxHashesPerBodyRequest = int(MaxTransactionsPerBlock)
)

// GossipVerifyWindow is the period of GossipVerifyBudget (LEDGER-08).
const GossipVerifyWindow = 10 * time.Second

func NativeViewRetentionBlocks() int64 {
	return MaxForkRewindDepth + MinNumberOfBlocksInStake + MaxBlocksBetweenPersistPoints()
}
