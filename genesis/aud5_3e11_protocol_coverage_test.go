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
	whyPolicy     = "policy: producer or pool policy, a block ordering otherwise stays valid"
	whyDerived    = "derived from listed values (or a hash/word size), covered by them or by ProtocolVersion"
	whyFormat     = "format: a wire or record layout constant, covered by ProtocolVersion"
	whyRuntime    = "runtime state (maps, mutexes, singletons, callbacks), not a parameter"
	whyEVMRules   = "EVM instruction set, precompiles and gas schedule: covered by EVMRules (bumped with any change under params/ or core/evm)"
	whyEthereum   = "Ethereum network data (DAO, bootnodes, checkpoints, chain configs, client version) QWID does not read in consensus"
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
		AccountsDBPrefix StakingAccountsDBPrefix OutputLogsHashesDBPrefix OutputLogDBPrefix
		OutputAddressesHashesDBPrefix EVMSlotDBPrefix EVMRecordDBPrefix EVMCodeDBPrefix EVMStorageNodeDBPrefix
		EVMContractNodeDBPrefix EVMTokenIndexDBPrefix EVMUndoDBPrefix EVMMetaDBPrefix TokenDetailsDBPrefix
		DexAccountsDBPrefix StateCommitDBPrefix BadTransactionDBPrefix EscrowPoolDBPrefix MultiSignPoolDBPrefix
		PendingPoolJournalDBPrefix TxHistorySentDBPrefix TxHistoryReceivedDBPrefix KeptSuffixDBPrefix
		VoidedCancelled VoidedExpired`)
	add(whyPolicy, "common", `MaxProtectedReveals RevealLaneGasShare RecoveryRevealGasPrice EVMGasEstimateHeadroom`)
	add(whyDerived, "common", `MaxMsgSizeNonce GossipVerifyBudget MaxHashesPerBodyRequest Big0 Big1 Big2 Big3
		Big32 Big256 Big257 RecoverySecretLength RecoveryBindOptDataLength RecoveryRevealOptDataLength
		RecoveryBindAddress RecoveryRevealAddress RecoveryCommitAddress KeyRegisterAddress`)
	add(whyFormat, "common", `AddressLength HashLength ShortHashLength`)
	add(whyRuntime, "common", `BlockMutex NonceMutex IsSyncing ShiftToPastInReset ShiftToPastMutex`)
	add(whyDisplay, "common", `Decimals`)
	// blocks
	add(whyPolicy, "blocks", `MaxRevealsPerBlock`)
	add(whyRuntime, "blocks", `State StateMutex VM EVMStateFatal`)
	add(whyNodeLocal, "blocks", `EVMStateFatalStep`)
	add(whyDerived, "blocks", `ZerosHash`)
	// account
	add(whyRuntime, "account", `DexAccounts DexRWMutex StakingAccounts StakingRWMutex Accounts AccountsRWMutex`)
	// transactionsDefinition
	add(whyFormat, "transactionsDefinition", `HeldNone HeldEscrow HeldMultiSig`)
	// pubkeys
	add(whyRuntime, "pubkeys", `GlobalMerkleTree`)
	add(whyFormat, "pubkeys", `NoHeightLimit NotVoidable Slot1 Slot2 BothSlots SchemeChangePausePrimary
		SchemeChangeReplacePrimary SchemeChangeUnpausePrimary SchemeChangeReplaceSpare`)
	// oracles
	add(whyRuntime, "oracles", `PriceOracles PriceOraclesRWMutex`)
	add(whyNodeLocal, "oracles", `PriceFeedRefreshInterval PriceFeedMaxAge FixedQWDUSDPrice`)
	// params
	add(whyEVMRules, "params", `GasLimitBoundDivisor MinGasLimit MaxGasLimit GenesisGasLimit MaximumExtraDataSize
		ExpByteGas SloadGas CallValueTransferGas CallNewAccountGas TxGas TxGasContractCreation TxDataZeroGas
		QuadCoeffDiv LogDataGas CallStipend Keccak256Gas Keccak256WordGas SstoreSetGas SstoreResetGas
		SstoreClearGas SstoreRefundGas NetSstoreNoopGas NetSstoreInitGas NetSstoreCleanGas NetSstoreDirtyGas
		NetSstoreClearRefund NetSstoreResetRefund NetSstoreResetClearRefund SstoreSentryGasEIP2200
		SstoreSetGasEIP2200 SstoreResetGasEIP2200 SstoreClearsScheduleRefundEIP2200 ColdAccountAccessCostEIP2929
		ColdSloadCostEIP2929 WarmStorageReadCostEIP2929 SstoreClearsScheduleRefundEIP3529 JumpdestGas
		EpochDuration CreateDataGas CallCreateDepth ExpGas LogGas CopyGas StackLimit TierStepGas LogTopicGas
		CreateGas Create2Gas SelfdestructRefundGas MemoryGas TxDataNonZeroGasFrontier TxDataNonZeroGasEIP2028
		TxAccessListAddressGas TxAccessListStorageKeyGas CallGasFrontier CallGasEIP150 BalanceGasFrontier
		BalanceGasEIP150 BalanceGasEIP1884 ExtcodeSizeGasFrontier ExtcodeSizeGasEIP150 SloadGasFrontier
		SloadGasEIP150 SloadGasEIP1884 SloadGasEIP2200 ExtcodeHashGasConstantinople ExtcodeHashGasEIP1884
		SelfdestructGasEIP150 ExpByteFrontier ExpByteEIP158 ExtcodeCopyBaseFrontier ExtcodeCopyBaseEIP150
		CreateBySelfdestructGas BaseFeeChangeDenominator ElasticityMultiplier InitialBaseFee Sha256BaseGas
		Sha256PerWordGas Ripemd160BaseGas Ripemd160PerWordGas IdentityBaseGas IdentityPerWordGas
		Bn256AddGasByzantium Bn256AddGasIstanbul Bn256ScalarMulGasByzantium Bn256ScalarMulGasIstanbul
		Bn256PairingBaseGasByzantium Bn256PairingBaseGasIstanbul Bn256PairingPerPointGasByzantium
		Bn256PairingPerPointGasIstanbul Bls12381G1AddGas Bls12381G1MulGas Bls12381G2AddGas Bls12381G2MulGas
		Bls12381PairingBaseGas Bls12381PairingPerPairGas Bls12381MapG1Gas Bls12381MapG2Gas RefundQuotient
		RefundQuotientEIP3529 Bls12381MultiExpDiscountTable DifficultyBoundDivisor GenesisDifficulty
		MinimumDifficulty DurationLimit`)
	add(whyEthereum, "params", `Wei GWei Ether BloomBitsBlocks BloomBitsBlocksClient BloomConfirms CHTFrequency
		BloomTrieFrequency HelperTrieConfirmations HelperTrieProcessConfirmations CheckpointFrequency
		CheckpointProcessConfirmations FullImmutabilityThreshold LightImmutabilityThreshold DAOForkBlockExtra
		DAOForkExtraRange DAORefundContract VersionMajor VersionMinor VersionPatch VersionMeta Version
		VersionWithMeta MainnetBootnodes RopstenBootnodes SepoliaBootnodes RinkebyBootnodes GoerliBootnodes
		KilnBootnodes V5Bootnodes MainnetGenesisHash RopstenGenesisHash SepoliaGenesisHash RinkebyGenesisHash
		GoerliGenesisHash KilnGenesisHash TrustedCheckpoints CheckpointOracles MainnetTerminalTotalDifficulty
		MainnetChainConfig MainnetTrustedCheckpoint MainnetCheckpointOracle RopstenChainConfig
		RopstenTrustedCheckpoint RopstenCheckpointOracle SepoliaChainConfig SepoliaTrustedCheckpoint
		RinkebyChainConfig RinkebyTrustedCheckpoint RinkebyCheckpointOracle GoerliChainConfig
		GoerliTrustedCheckpoint GoerliCheckpointOracle AllEthashProtocolChanges AllCliqueProtocolChanges
		TestChainConfig TestRules NetworkNames`)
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
	for _, c := range protocolConstantTable() {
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
