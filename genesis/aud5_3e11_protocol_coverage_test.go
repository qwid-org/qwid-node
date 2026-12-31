package genesis

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"sort"
	"strings"
	"testing"
)

// protocolScanPackages are the packages whose exported package-level consts
// and vars TestProtocolConstantsCoverCompiledConsensusValues judges (design
// section 11, Q15), as paths relative to this package.
var protocolScanPackages = map[string]string{
	"common":                 "../common",
	"params":                 "../params",
	"blocks":                 "../blocks",
	"account":                "../account",
	"evm":                    "../core/evm",
	"transactionsDefinition": "../transactionsDefinition",
	"pubkeys":                "../pubkeys",
	"oracles":                "../oracles",
}

// Reasons a compiled value stays out of the protocol list.
const (
	whyGenesisSet = "genesis-set: genesis.json decides it, so it is in the digest's JSON part"
	whyNodeLocal  = "node-local: P2P, sync, RPC, storage or operator setting; never judged in a block"
	whyActivated  = "a rule the live mainnet takes over at a height (blocks.policyFeeActivation): listed, it would give the running network another ChainTag"
	whyPolicy     = "policy: producer or pool policy, a block ordering otherwise stays valid"
	whyDerived    = "derived from listed values (or a hash/word size), covered by them or by ProtocolVersion"
	whyFormat     = "format: a wire or record layout constant, covered by ProtocolVersion"
	whyRuntime    = "runtime state (maps, mutexes, singletons, callbacks), not a parameter"
	whyEVMRules   = "EVM instruction set and precompiles in core/evm: covered by EVMRules (bumped by hand when EVM behaviour changes; TestEVMSourcesPinned fails on any change of core/evm or blocks/evaluate.go until someone decides, ruling R15; params is hashed, EVMGasSchedule)"
	whyDisplay    = "display or wallet value: amounts are integers in base units everywhere in consensus"
)

// protocolExclusions maps "pkg.Name" to the reason it is not in the list.
// Error values (an initialiser errors.New or fmt.Errorf) are excluded by
// shape, below.
func protocolExclusions() map[string]string {
	ex := map[string]string{}
	add := func(why string, pkg string, names string) {
		for _, n := range strings.Fields(names) {
			ex[pkg+"."+n] = why
		}
	}
	// common
	add(whyGenesisSet, "common", "ConsensusRules")
	add(whyGenesisSet, "common", `MaxTotalSupply InitSupply RewardRatio RewardRatioPerE10 BlockTimeInterval
		MaxGasUsage MaxGasPrice MaxPeersConnected NumberOfHashesInBucket NumberOfBlocksInBucket MinStakingForNode
		MinStakingUser AttestationSlots AttestationProducerPerMille MinStakingForAttester OraclesHeightDistance
		VotingHeightDistance MaxTransactionDelay MaxTransactionInMultiSigPool MessageInitialization MaxMessageSizeBytes`)
	add(whyNodeLocal, "common", `ValidationTag MaxPeersSharedInHi MaxNumberOfTxBans NumberWhenWillBan RPCViewGasLimit
		RPCViewConcurrency MaxNumberTransactionInChunk ConnectionMaxTries BannedTimeSeconds MaxBannedTimeSeconds
		DefaultWalletHomePath DefaultBlockchainHomePath ConnectionsWithoutVerification CurrentHeightOfNetwork
		SyncedTolerance MaxStartupRewind MinPeersForLargeSync CompressBx MaxMsgSizeSmall MaxMsgSizeSync
		MaxTxMessageBytes MaxMsgSizeTx MaxMsgSizeRPC MessageRateLimit MessageRateWindowSeconds ConnectionRateLimit
		ConnectionRateWindowSeconds MaxInboundConnectionsPerTopic MaxConcurrentRPCConnections MaxForkRewindDepth
		SnapshotRetentionBlocks SnapshotPruneInterval SnapshotCheckpointInterval RPCGuardLength RPCGuardMaxAge
		VerifiedAheadTTL CatchUpGrace VerifiedBodyFetchLimit SolicitedBodyWindow MaxSolicitedBodyLifetime
		RPCViewBusyReply RPCViewErrorPrefix GossipVerifyWindow ExpiryMarginBlocks
		BlocksDBPrefix StatDBPrefix BlockHeaderDBPrefix WalletDBPrefix PubKeyDBPrefix PubKeyMarshalDBPrefix
		VoidedTxDBPrefix PubKeyMerkleTrieDBPrefix PubKeyRootHashMerkleTreeDBPrefix PubKeyBytesMerkleTrieDBPrefix
		BlockByHeightDBPrefix TransactionsHashesByHeightDBPrefix MerkleTreeDBPrefix MerkleNodeDBPrefix
		RootHashMerkleTreeDBPrefix TransactionDBPrefix IncludedTxDBPrefix PubKeyRegistrationJournalDBPrefix
		PubKeyRegistrationHeightDBPrefix SchemeBreaksDBPrefix RetiredSchemesDBPrefix SchemeChangesDBPrefix
		TransactionPoolHashesDBPrefix TransactionToSendHashesDBPrefix TransactionSyncingHashesDBPrefix
		OutputLogDBPrefix EVMSlotDBPrefix EVMRecordDBPrefix EVMCodeDBPrefix EVMStorageNodeDBPrefix
		EVMContractNodeDBPrefix EVMTokenIndexDBPrefix EVMUndoDBPrefix EVMMetaDBPrefix TokenDetailsDBPrefix
		StateCommitDBPrefix BadTransactionDBPrefix EscrowPoolDBPrefix MultiSignPoolDBPrefix
		PendingPoolJournalDBPrefix TxHistorySentDBPrefix TxHistoryReceivedDBPrefix KeptSuffixDBPrefix
		NativeValueDBPrefix NativeNodeDBPrefix NativeViewDBPrefix StakingHistoryDBPrefix
		VoidedCancelled VoidedExpired`)
	add(whyPolicy, "common", `MaxProtectedReveals RevealLaneGasShare RecoveryRevealGasPrice EVMGasEstimateHeadroom`)
	add(whyDerived, "common", `MaxMsgSizeNonce GossipVerifyBudget MaxHashesPerBodyRequest Big0 Big1 Big2 Big3
		Big32 Big256 Big257 RecoverySecretLength RecoveryBindOptDataLength RecoveryRevealOptDataLength
		RecoveryBindAddress RecoveryRevealAddress RecoveryCommitAddress KeyRegisterAddress`)
	add(whyFormat, "common", `AddressLength HashLength ShortHashLength`)
	add(whyRuntime, "common", `BlockMutex NonceMutex IsSyncing ShiftToPastInReset ShiftToPastMutex`)
	add(whyDisplay, "common", `Decimals`)
	// The text form of an address (crypto-agility part B): what people read and
	// type; the chain holds the 20 bytes.
	add(whyDisplay, "common", `AddressTextLen AddressTextVersion KeyIDTextLen`)

	// blocks
	add(whyPolicy, "blocks", `MaxRevealsPerBlock`)
	add(whyRuntime, "blocks", `State StateMutex VM StateFatal`)
	add(whyNodeLocal, "blocks", `StateFatalStep`)
	add(whyDerived, "blocks", `ZerosHash`)

	// account

	add(whyActivated, "account", "PolicyFeeWindow")
	add(whyActivated, "blocks", `RandaoChoose RandaoOpen RandaoWait RandaoNext`)
	add(whyNodeLocal, "account", `TypeHistoryCounters TypeEscrowCredit TypePolicyDueIndex TypeBindExpiryIndex TypeYoungLockIndex
		TypeOperatorCandidateIndex TypePacingExpiryIndex TypeLockExpiryIndex EventStake EventUnstake EventLockReceived
 EventLockPaid EventRewardWithdrawal EventLockReturned EventLockUnlocked`)
	// transactionsDefinition
	add(whyFormat, "transactionsDefinition", `HeldNone HeldEscrow HeldMultiSig`)
	// The execution output kept with a body is outside the hash and the root.
	add(whyNodeLocal, "transactionsDefinition", `MaxExecutionOutputBytes`)
	// pubkeys
	add(whyRuntime, "pubkeys", `GlobalMerkleTree`)
	add(whyFormat, "pubkeys", `NoHeightLimit NotVoidable Slot1 Slot2 BothSlots SchemeChangePausePrimary
		SchemeChangeReplacePrimary SchemeChangeUnpausePrimary SchemeChangeReplaceSpare`)
	// oracles
	add(whyRuntime, "oracles", `PriceOracles PriceOraclesRWMutex`)
	add(whyNodeLocal, "oracles", `PriceFeedRefreshInterval PriceFeedMaxAge`)
	// params: the gas schedule and the executed chain config are lines
	// (EVMGasSchedule, EVMForks); the rest is Ethereum data QWID never reads.
	for n, why := range paramsExclusions() {
		ex["params."+n] = why
	}
	// core/evm
	add(whyEVMRules, "evm", `STOP ADD MUL SUB DIV SDIV MOD SMOD ADDMOD MULMOD EXP SIGNEXTEND LT GT SLT SGT EQ
		ISZERO AND OR XOR NOT BYTE SHL SHR SAR KECCAK256 ADDRESS BALANCE ORIGIN CALLER CALLVALUE CALLDATALOAD
		CALLDATASIZE CALLDATACOPY CODESIZE CODECOPY GASPRICE EXTCODESIZE EXTCODECOPY RETURNDATASIZE
		RETURNDATACOPY EXTCODEHASH BLOCKHASH COINBASE TIMESTAMP NUMBER DIFFICULTY RANDOM GASLIMIT CHAINID
		SELFBALANCE BASEFEE POP MLOAD MSTORE MSTORE8 SLOAD SSTORE JUMP JUMPI PC MSIZE GAS JUMPDEST PUSH0 PUSH1
		PUSH2 PUSH3 PUSH4 PUSH5 PUSH6 PUSH7 PUSH8 PUSH9 PUSH10 PUSH11 PUSH12 PUSH13 PUSH14 PUSH15 PUSH16
		PUSH17 PUSH18 PUSH19 PUSH20 PUSH21 PUSH22 PUSH23 PUSH24 PUSH25 PUSH26 PUSH27 PUSH28 PUSH29 PUSH30
		PUSH31 PUSH32 DUP1 DUP2 DUP3 DUP4 DUP5 DUP6 DUP7 DUP8 DUP9 DUP10 DUP11 DUP12 DUP13 DUP14 DUP15 DUP16
		SWAP1 SWAP2 SWAP3 SWAP4 SWAP5 SWAP6 SWAP7 SWAP8 SWAP9 SWAP10 SWAP11 SWAP12 SWAP13 SWAP14 SWAP15 SWAP16
		LOG0 LOG1 LOG2 LOG3 LOG4 CREATE CALL CALLCODE RETURN DELEGATECALL CREATE2 STATICCALL REVERT INVALID
		SELFDESTRUCT PrecompiledContractsHomestead PrecompiledContractsByzantium PrecompiledContractsIstanbul
		PrecompiledContractsBerlin PrecompiledContractsBLS PrecompiledAddressesBerlin PrecompiledAddressesIstanbul
		PrecompiledAddressesByzantium PrecompiledAddressesHomestead QwidPriceOracleAddress QwidRandOracleAddress
		GasQuickStep GasFastestStep GasFastStep GasMidStep GasSlowStep GasExtStep`)
	return ex
}

// isErrorValue reports whether a package-level value is an error built with
// errors.New or fmt.Errorf - a refusal's identity, not a parameter.
func isErrorValue(e ast.Expr) bool {
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	if !ok {
		return false
	}
	return (pkg.Name == "errors" && sel.Sel.Name == "New") || (pkg.Name == "fmt" && sel.Sel.Name == "Errorf")
}

// exportedValues parses dir (tests excluded) and returns "pkg.Name" of every
// exported package-level const and var that is not an error value.
func exportedValues(t *testing.T, pkg, dir string) []string {
	t.Helper()
	fset := token.NewFileSet()
	pkgs, err := parser.ParseDir(fset, dir, func(fi fs.FileInfo) bool {
		return !strings.HasSuffix(fi.Name(), "_test.go")
	}, 0)
	if err != nil {
		t.Fatalf("parse %s: %v", dir, err)
	}
	var out []string
	for _, p := range pkgs {
		for _, f := range p.Files {
			for _, d := range f.Decls {
				g, ok := d.(*ast.GenDecl)
				if !ok || (g.Tok != token.CONST && g.Tok != token.VAR) {
					continue
				}
				for _, s := range g.Specs {
					vs := s.(*ast.ValueSpec)
					for i, n := range vs.Names {
						if !n.IsExported() {
							continue
						}
						if i < len(vs.Values) && isErrorValue(vs.Values[i]) {
							continue
						}
						out = append(out, pkg+"."+n.Name)
					}
				}
			}
		}
	}
	if len(out) == 0 {
		t.Fatalf("no exported values in %s: wrong path?", dir)
	}
	sort.Strings(out)
	return out
}

// TestProtocolConstantsCoverCompiledConsensusValues (design section 11, Q15):
// every exported package-level const and var of the scanned packages is
// either the source of a protocol-list line or excluded with a reason. A new
// constant fails here until it is listed (a consensus value: the digest and
// the pinned ChainTag change with it) or excluded (and why). Every listed
// source and every exclusion must name a value that exists.
func TestProtocolConstantsCoverCompiledConsensusValues(t *testing.T) {
	listed := map[string]string{}
	for _, c := range protocolConstantsV2() {
		for _, src := range c.from {
			listed[src] = c.name
		}
	}
	excluded := protocolExclusions()
	all := map[string]bool{}
	for pkg, dir := range protocolScanPackages {
		for _, v := range exportedValues(t, pkg, dir) {
			all[v] = true
			_, inList := listed[v]
			why, out := excluded[v]
			switch {
			case inList && out:
				t.Errorf("%s is listed (%s) and excluded (%s)", v, listed[v], why)
			case !inList && !out:
				t.Errorf("%s is neither in the protocol constants list nor excluded with a reason: "+
					"list it in genesis/protocolConstants.go (a consensus value) or exclude it here", v)
			}
		}
	}
	for src, name := range listed {
		pkg, _, _ := strings.Cut(src, ".")
		if _, scanned := protocolScanPackages[pkg]; scanned && !all[src] {
			t.Errorf("line %s names source %s, which does not exist", name, src)
		}
	}
	for v := range excluded {
		if !all[v] {
			t.Errorf("exclusion %s names a value that does not exist (remove it)", v)
		}
	}
}
