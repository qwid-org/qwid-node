package genesis

import (
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	evm "github.com/qwid-org/qwid-node/core/evm"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/params"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/transactionsPool"
	"github.com/qwid-org/qwid-node/wallet"
)

// The binary's protocol constants (stage 3E section 11, DOCS-03): the
// compiled consensus values, as canonical "<name>=<value>" lines, whose
// digest (common.ProtocolConstantsDigestOf) enters GenesisConfigDigest. Two
// builds that would judge blocks differently derive two ChainTags, so they
// refuse each other at the handshake instead of forking. Assembled here
// rather than in common: the list reads params, core/evm and blocks, which
// import common (go list -deps: common -> crypto/oqs only), while genesis
// imports them all.
//
// What genesis.json sets is in the digest's JSON part; producer and pool
// policy, node-local values and values derived from listed ones stay out
// (TestProtocolConstantsCoverCompiledConsensusValues names each and why).
//
// Not lines, covered by ProtocolVersion alone: wire and record layouts and
// rule literals written inline or as unexported constants (e.g.
// blocks.baseHeaderFixedBytes, blocks.oracleOptDataMinLen,
// transactionsDefinition.nonceHeadLen, pubkeys.schemeBreakEntryLen /
// schemeChangeEntryLen). A change to any of them is a consensus change and
// MUST bump ProtocolVersion.
//
// The P2P handshake's transcript and key-derivation tags (tcpip
// "QWID-P2P-HS-v2", "QWID-P2P-ENC-v2") are not listed: genesis does not
// import tcpip (it would pull the network stack into genesisTool and the
// offline tools). A mismatch there fails closed - the handshake signatures do
// not verify and the session keys differ, so two such builds never connect;
// the handshake's signature kind QWID-p2p-v2 is listed in SigningDomains.

// protocolConstant is one line of the list: its name, its value, and the
// package-level values it is read from ("pkg.Name", for the coverage test).
type protocolConstant struct {
	name, value string
	from        []string
}

func itoa[T ~int | ~int16 | ~int32 | ~int64 | ~uint64](v T) string {
	return strconv.FormatInt(int64(v), 10)
}

// sortedJoin is a list value: its members comma-joined in sorted order.
func sortedJoin(members []string) string {
	s := append([]string(nil), members...)
	sort.Strings(s)
	return strings.Join(s, ",")
}

// byteList is bytes as two-digit lowercase hex, comma-joined in their
// meaning's order (a tree's leaf tag, then its inner tag).
func byteList(b ...byte) string {
	parts := make([]string, len(b))
	for i, x := range b {
		parts[i] = hex.EncodeToString([]byte{x})
	}
	return strings.Join(parts, ",")
}

// mustEVMGasSchedule is the gas-schedule hash; a schedule that is not a
// canonical list is a build defect.
func mustEVMGasSchedule() []byte {
	d, err := evmGasScheduleDigest(evmGasScheduleTable())
	if err != nil {
		panic("protocol constants: EVM gas schedule: " + err.Error())
	}
	return d[:]
}

// schemeConfigHex is a default scheme as the lowercase hex of its 33-byte
// header encoding.
func schemeConfigHex(c *oqs.ConfigEnc) string {
	b, err := oqs.GenerateBytesFromParams(c.SigName, c.PubKeyLength, c.PrivateKeyLength, c.SignatureLength, c.IsPaused)
	if err != nil {
		panic(fmt.Sprintf("protocol constants: default scheme %q does not encode: %v", c.SigName, err))
	}
	return hex.EncodeToString(b)
}

// signingDomains are the domain strings of every signing message and
// consensus hash: the SigningMessage kinds, the nonce second signature, key
// possession, identity address, recovery and address opening, the RANDAO
// seed, mix, commitment and RAND, the recovery secret, the block nonce, and
// the ChainTag derivation (QWID-chain-v1, QWID-genesis-v2,
// QWID-protocol-v1).
func signingDomains() []string {
	var d []string
	d = append(d, common.HashDomains()...)
	d = append(d, blocks.HashDomains()...)
	d = append(d, transactionsDefinition.HashDomains()...)
	d = append(d, wallet.HashDomains()...)
	d = append(d, chainTagKind, genesisDigestKind)
	return d
}

// protocolConstantTable is the list, in the order of the design's section 11
// (ProtocolConstants sorts it). Values are read from the code, so a changed
// constant changes the digest.
func protocolConstantTable() []protocolConstant {
	selectors := []string{}
	for _, s := range [][]byte{common.SelectorName, common.SelectorSymbol, common.SelectorDecimals,
		common.SelectorBalanceOf, common.SelectorTransfer} {
		selectors = append(selectors, hex.EncodeToString(s))
	}
	table := []protocolConstant{
		{"ProtocolVersion", common.ProtocolVersion, []string{"common.ProtocolVersion"}},
		{"EVMRules", common.EVMRules, []string{"common.EVMRules"}},
		{"MaxBlockTimeInterval", itoa(common.MaxBlockTimeInterval), []string{"common.MaxBlockTimeInterval"}},
		{"MaxBlockForwardInTime", itoa(common.MaxBlockForwardInTime), []string{"common.MaxBlockForwardInTime"}},
		{"MinNumberOfBlocksInStake", itoa(common.MinNumberOfBlocksInStake), []string{"common.MinNumberOfBlocksInStake"}},
		{"MaxActiveStakingNodes", itoa(account.MaxActiveStakingNodes), []string{"account.MaxActiveStakingNodes"}},
		{"MaxTransactionsPerBlock", itoa(common.MaxTransactionsPerBlock), []string{"common.MaxTransactionsPerBlock"}},
		{"MaxTransactionInPool", itoa(common.MaxTransactionInPool), []string{"common.MaxTransactionInPool"}},
		{"DifficultyWindow", itoa(common.DifficultyWindow), []string{"common.DifficultyWindow"}},
		{"DifficultyGain", itoa(common.DifficultyGain), []string{"common.DifficultyGain"}},
		{"DifficultyMaxStep", itoa(common.DifficultyMaxStep), []string{"common.DifficultyMaxStep"}},
		{"MinDifficulty", itoa(common.MinDifficulty), []string{"common.MinDifficulty"}},
		{"MaxDifficulty", itoa(common.MaxDifficulty), []string{"common.MaxDifficulty"}},
		{"AttestationBonusResolution", itoa(common.AttestationBonusResolution), []string{"common.AttestationBonusResolution"}},
		{"MaxAttestationBudgetBytes", itoa(common.MaxAttestationBudgetBytes), []string{"common.MaxAttestationBudgetBytes"}},
		{"MaxOracleProofBudgetBytes", itoa(common.MaxOracleProofBudgetBytes), []string{"common.MaxOracleProofBudgetBytes"}},
		{"MaxOracleProofSize", itoa(blocks.MaxOracleProofSize), []string{"blocks.MaxOracleProofSize"}},
		// The block decoder's caps on embedded proofs (not in the design's
		// list; a block they refuse is invalid on every node).
		{"MaxOracleProofs", itoa(blocks.MaxOracleProofs), []string{"blocks.MaxOracleProofs"}},
		{"MaxOracleProofBytes", itoa(blocks.MaxOracleProofBytes), []string{"blocks.MaxOracleProofBytes"}},
		{"MaxGasUsagePerBlock", itoa(common.MaxGasUsagePerBlock), []string{"common.MaxGasUsagePerBlock"}},
		{"DexTokenCallGas", itoa(common.DexTokenCallGas), []string{"common.DexTokenCallGas"}},
		{"ImplicitViewGas", itoa(common.ImplicitViewGas), []string{"common.ImplicitViewGas"}},
		{"TokenViewsPerDeploy", itoa(common.TokenViewsPerDeploy), []string{"common.TokenViewsPerDeploy"}},
		{"DexViewsPerOrder", itoa(common.DexViewsPerOrder), []string{"common.DexViewsPerOrder"}},
		{"MaxTokenTextBytes", itoa(common.MaxTokenTextBytes), []string{"common.MaxTokenTextBytes"}},
		{"MaxTokenDecimals", itoa(blocks.MaxTokenDecimals), []string{"blocks.MaxTokenDecimals"}},
		{"TokenSelectors", sortedJoin(selectors), []string{"common.SelectorName", "common.SelectorSymbol",
			"common.SelectorDecimals", "common.SelectorBalanceOf", "common.SelectorTransfer"}},
		{"QwidOracleGas", itoa(evm.QwidOracleGas), []string{"evm.QwidOracleGas"}},
		{"MaxCodeSize", itoa(params.MaxCodeSize), []string{"params.MaxCodeSize"}},
		{"MaxInitCodeSize", itoa(params.MaxInitCodeSize), []string{"params.MaxInitCodeSize"}},
		{"InitCodeWordGas", itoa(params.InitCodeWordGas), []string{"params.InitCodeWordGas"}},
		// Stage 3E sections 13 and 14: MODEXP pricing and ECRECOVER.
		{"ModExpMinGas", itoa(params.ModExpMinGas), []string{"params.ModExpMinGas"}},
		{"ModExpSmallComplexity", itoa(params.ModExpSmallComplexity), []string{"params.ModExpSmallComplexity"}},
		{"ModExpLongExponentMultiplier", itoa(params.ModExpLongExponentMultiplier), []string{"params.ModExpLongExponentMultiplier"}},
		{"MaxModExpLen", itoa(evm.MaxModExpLen), []string{"evm.MaxModExpLen"}},
		{"EcrecoverGas", itoa(params.EcrecoverGas), []string{"params.EcrecoverGas"}},
		{"HeldTxFeePerWeek", itoa(common.HeldTxFeePerWeek), []string{"common.HeldTxFeePerWeek"}},
		{"MaxTransactionAgeBlocks", itoa(common.MaxTransactionAgeBlocks), []string{"common.MaxTransactionAgeBlocks"}},
		{"RandaoCommitExpiry", itoa(common.RandaoCommitExpiry), []string{"common.RandaoCommitExpiry"}},
		{"LockExpiryCleanupPerBlock", itoa(common.LockExpiryCleanupPerBlock), []string{"common.LockExpiryCleanupPerBlock"}},
		{"MaxActiveLocks", itoa(common.MaxActiveLocks), []string{"common.MaxActiveLocks"}},
		{"MaxForeignLocks", itoa(common.MaxForeignLocks), []string{"common.MaxForeignLocks"}},
		{"MaxLockBlocks", itoa(common.MaxLockBlocks), []string{"common.MaxLockBlocks"}},
		{"OperatorChangeDelayBlocks", itoa(common.OperatorChangeDelayBlocks), []string{"common.OperatorChangeDelayBlocks"}},
		{"MaxKeysPerIdentity", itoa(common.MaxKeysPerIdentity), []string{"common.MaxKeysPerIdentity"}},
		{"MaxOraclesHeightDistance", itoa(common.MaxOraclesHeightDistance), []string{"common.MaxOraclesHeightDistance"}},
		{"PolicyCancelMarker", hex.EncodeToString(common.PolicyCancelMarker), []string{"common.PolicyCancelMarker"}},
		{"RecoveryCommitMaturityBlocks", itoa(common.RecoveryCommitMaturityBlocks), []string{"common.RecoveryCommitMaturityBlocks"}},
		{"SecondFactorKeyAgeBlocks", itoa(common.SecondFactorKeyAgeBlocks), []string{"common.SecondFactorKeyAgeBlocks"}},
		{"RecoveryBindDelayBlocks", itoa(common.RecoveryBindDelayBlocks), []string{"common.RecoveryBindDelayBlocks"}},
		{"RecoveryBindExpiryBlocks", itoa(common.RecoveryBindExpiryBlocks), []string{"common.RecoveryBindExpiryBlocks"}},
		{"RecoveryBindWindowBlocks", itoa(common.RecoveryBindWindowBlocks), []string{"common.RecoveryBindWindowBlocks"}},
		{"SchemeChangeSpacingBlocks", itoa(common.SchemeChangeSpacingBlocks), []string{"common.SchemeChangeSpacingBlocks"}},
		{"MaxPrimaryPubKeyHandshakeBytes", itoa(common.MaxPrimaryPubKeyHandshakeBytes), []string{"common.MaxPrimaryPubKeyHandshakeBytes"}},
		{"MaxPrimarySchemeHandshakeBytes", itoa(common.MaxPrimarySchemeHandshakeBytes), []string{"common.MaxPrimarySchemeHandshakeBytes"}},
		{"DefaultScheme1", schemeConfigHex(oqs.NewConfigEnc1()), nil},
		{"DefaultScheme2", schemeConfigHex(oqs.NewConfigEnc2()), nil},
		{"FixedLengthSignatureSchemes", sortedJoin(oqs.ProtocolSchemes()), nil},
		// Ruling R14: the EVM gas schedule and fork set, mechanically.
		{"EVMGasSchedule", hex.EncodeToString(mustEVMGasSchedule()), evmGasScheduleSources()},
		{"EVMForks", evmForks(blocks.EVMChainConfig()), []string{"params.AllEthashProtocolChanges"}},
		// Consensus hash tags outside the scanned packages, and the header's
		// scheme-name field (a longer name can never be in force).
		{"NativeTreeTags", byteList(stateDB.NativeTreeTags.Leaf, stateDB.NativeTreeTags.Inner), nil},
		{"NativeRecordTag", byteList(stateDB.NativeRecordTag), nil},
		{"StateRootNativeSection", blocks.StateRootNativeSection, []string{"blocks.StateRootNativeSection"}},
		{"StateRootEVMSection", blocks.StateRootEVMSection, []string{"blocks.StateRootEVMSection"}},
		{"RewardAccumulatorScaleBits", itoa(common.RewardAccumulatorScaleBits), []string{"common.RewardAccumulatorScaleBits"}},
		{"DexMinimumLiquidity", itoa(common.DexMinimumLiquidity), []string{"common.DexMinimumLiquidity"}},
		{"StorageTreeTags", byteList(stateDB.StorageTreeTags.Leaf, stateDB.StorageTreeTags.Inner), nil},
		{"ContractTreeTags", byteList(stateDB.ContractTreeTags.Leaf, stateDB.ContractTreeTags.Inner), nil},
		{"RecordHashTag", byteList(stateDB.RecordHashTag), nil},
		{"TokenHashTag", byteList(stateDB.TokenHashTag), nil},
		{"TxMerkleTags", byteList(transactionsPool.MerkleTags()), nil},
		{"SchemeNameFieldBytes", itoa(oqs.SchemeNameFieldBytes()), nil},
		{"SigningDomains", sortedJoin(signingDomains()), []string{"common.KindTx", "common.KindNonce",
			"common.KindHeader", "common.KindRPC", "common.KindP2P", "common.ProtocolConstantsKind"}},
	}
	names := account.NativeTypeNames()
	for _, record := range []struct {
		typ    byte
		source string
	}{
		{account.TypeAccount, "account.TypeAccount"},
		{account.TypeRecoveryBind, "account.TypeRecoveryBind"},
		{account.TypeDelegated, "account.TypeDelegated"},
		{account.TypeStakingEntry, "account.TypeStakingEntry"},
		{account.TypeDexPool, "account.TypeDexPool"},
		{account.TypeDexShare, "account.TypeDexShare"},
		{account.TypeSupplyTotals, "account.TypeSupplyTotals"},
		{account.TypeSchemeBreaks, "account.TypeSchemeBreaks"},
	} {
		table = append(table, protocolConstant{"NativeType." + names[record.typ], byteList(record.typ), []string{record.source}})
	}
	return table
}

// buildProtocolConstants is the sorted list of lines and its digest; a list
// that is not canonical is a build defect and stops the process.
func buildProtocolConstants(table []protocolConstant) ([]string, [32]byte) {
	lines := make([]string, 0, len(table))
	for _, c := range table {
		lines = append(lines, c.name+"="+c.value)
	}
	sort.Strings(lines)
	d, err := common.ProtocolConstantsDigestOf(lines)
	if err != nil {
		panic("protocol constants: " + err.Error())
	}
	return lines, d
}

// The list as compiled, taken once at package initialisation (after every
// imported package's init): what this binary is, whatever a process later
// assigns to a variable.
var protocolLines, protocolDigest = buildProtocolConstants(protocolConstantTable())

// ProtocolConstants is the canonical list of this binary's protocol
// constants: "<name>=<value>" lines sorted bytewise (a copy).
func ProtocolConstants() []string {
	return append([]string(nil), protocolLines...)
}

// ProtocolConstantsDigest is common.ProtocolConstantsDigestOf(ProtocolConstants()).
func ProtocolConstantsDigest() [32]byte {
	return protocolDigest
}

// ProtocolDigest selects the rules signed by this genesis: the base list for a
// legacy configuration, the v2 list for consensus_rules "v2". Both build on the
// base table, so a change there - protocol 3F-3 (KEYS-12) added
// RecoveryBindWindowBlocks and the recovery commitment's domain - moves both
// digests: a configuration signed under an earlier protocol does not keep its
// digest and needs a new signed genesis.
func (g Genesis) ProtocolDigest() [32]byte {
	if g.ConsensusRules == common.ConsensusRulesV2 {
		return protocolDigestV2
	}
	return ProtocolConstantsDigest()
}

func protocolConstantsV2() []protocolConstant {
	table := protocolConstantTable()
	if common.AddressLength == 32 {
		table = append(table, protocolConstant{"NativeAddressBytes", itoa(common.AddressLength), nil}, protocolConstant{"EVMAliases", "genesis-fe-v1", nil})
	}
	return append(table,
		protocolConstant{"ConsensusRules", common.ConsensusRulesV2, []string{"common.ConsensusRulesV2"}},
		protocolConstant{"MinimumAttesterFloor", itoa(common.MinAttesterStakeV2), []string{"common.MinAttesterStakeV2"}},
	)
}

var _, protocolDigestV2 = buildProtocolConstants(protocolConstantsV2())
