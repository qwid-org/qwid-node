package genesis

import (
	"fmt"
	"math/big"
	"reflect"
	"sort"
	"strconv"
	"strings"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/params"
)

// The EVM rules in the protocol constants (ruling R14): EVMGasSchedule hashes
// every numeric parameter of package params, EVMForks spells out the chain
// config the node executes with. A change under params/ reaches the digest by
// itself, not only through the hand-bumped EVMRules string
// (TestEVMGasScheduleCoversParams keeps the table complete).

// evmGasScheduleKind is the domain of the gas-schedule hash.
const evmGasScheduleKind = "QWID-evm-gas-v1"

// evmGasParam is one numeric parameter of package params.
type evmGasParam struct{ name, value string }

// evmGasScheduleTable is every gas cost, refund, size limit and numeric EVM
// parameter of package params (protocol_params.go), read from the constants.
func evmGasScheduleTable() []evmGasParam {
	discount := make([]string, 0, len(params.Bls12381MultiExpDiscountTable))
	for _, v := range params.Bls12381MultiExpDiscountTable {
		discount = append(discount, strconv.FormatUint(v, 10))
	}
	return []evmGasParam{
		{"GasLimitBoundDivisor", itoa(params.GasLimitBoundDivisor)},
		{"MinGasLimit", itoa(params.MinGasLimit)},
		{"MaxGasLimit", itoa(params.MaxGasLimit)},
		{"GenesisGasLimit", itoa(params.GenesisGasLimit)},
		{"MaximumExtraDataSize", itoa(params.MaximumExtraDataSize)},
		{"ExpByteGas", itoa(params.ExpByteGas)},
		{"SloadGas", itoa(params.SloadGas)},
		{"CallValueTransferGas", itoa(params.CallValueTransferGas)},
		{"CallNewAccountGas", itoa(params.CallNewAccountGas)},
		{"TxGas", itoa(params.TxGas)},
		{"TxGasContractCreation", itoa(params.TxGasContractCreation)},
		{"TxDataZeroGas", itoa(params.TxDataZeroGas)},
		{"QuadCoeffDiv", itoa(params.QuadCoeffDiv)},
		{"LogDataGas", itoa(params.LogDataGas)},
		{"CallStipend", itoa(params.CallStipend)},
		{"Keccak256Gas", itoa(params.Keccak256Gas)},
		{"Keccak256WordGas", itoa(params.Keccak256WordGas)},
		{"SstoreSetGas", itoa(params.SstoreSetGas)},
		{"SstoreResetGas", itoa(params.SstoreResetGas)},
		{"SstoreClearGas", itoa(params.SstoreClearGas)},
		{"SstoreRefundGas", itoa(params.SstoreRefundGas)},
		{"NetSstoreNoopGas", itoa(params.NetSstoreNoopGas)},
		{"NetSstoreInitGas", itoa(params.NetSstoreInitGas)},
		{"NetSstoreCleanGas", itoa(params.NetSstoreCleanGas)},
		{"NetSstoreDirtyGas", itoa(params.NetSstoreDirtyGas)},
		{"NetSstoreClearRefund", itoa(params.NetSstoreClearRefund)},
		{"NetSstoreResetRefund", itoa(params.NetSstoreResetRefund)},
		{"NetSstoreResetClearRefund", itoa(params.NetSstoreResetClearRefund)},
		{"SstoreSentryGasEIP2200", itoa(params.SstoreSentryGasEIP2200)},
		{"SstoreSetGasEIP2200", itoa(params.SstoreSetGasEIP2200)},
		{"SstoreResetGasEIP2200", itoa(params.SstoreResetGasEIP2200)},
		{"SstoreClearsScheduleRefundEIP2200", itoa(params.SstoreClearsScheduleRefundEIP2200)},
		{"ColdAccountAccessCostEIP2929", itoa(params.ColdAccountAccessCostEIP2929)},
		{"ColdSloadCostEIP2929", itoa(params.ColdSloadCostEIP2929)},
		{"WarmStorageReadCostEIP2929", itoa(params.WarmStorageReadCostEIP2929)},
		{"SstoreClearsScheduleRefundEIP3529", itoa(params.SstoreClearsScheduleRefundEIP3529)},
		{"JumpdestGas", itoa(params.JumpdestGas)},
		{"EpochDuration", itoa(params.EpochDuration)},
		{"CreateDataGas", itoa(params.CreateDataGas)},
		{"CallCreateDepth", itoa(params.CallCreateDepth)},
		{"ExpGas", itoa(params.ExpGas)},
		{"LogGas", itoa(params.LogGas)},
		{"CopyGas", itoa(params.CopyGas)},
		{"StackLimit", itoa(params.StackLimit)},
		{"TierStepGas", itoa(params.TierStepGas)},
		{"LogTopicGas", itoa(params.LogTopicGas)},
		{"CreateGas", itoa(params.CreateGas)},
		{"Create2Gas", itoa(params.Create2Gas)},
		{"SelfdestructRefundGas", itoa(params.SelfdestructRefundGas)},
		{"MemoryGas", itoa(params.MemoryGas)},
		{"TxDataNonZeroGasFrontier", itoa(params.TxDataNonZeroGasFrontier)},
		{"TxDataNonZeroGasEIP2028", itoa(params.TxDataNonZeroGasEIP2028)},
		{"TxAccessListAddressGas", itoa(params.TxAccessListAddressGas)},
		{"TxAccessListStorageKeyGas", itoa(params.TxAccessListStorageKeyGas)},
		{"CallGasFrontier", itoa(params.CallGasFrontier)},
		{"CallGasEIP150", itoa(params.CallGasEIP150)},
		{"BalanceGasFrontier", itoa(params.BalanceGasFrontier)},
		{"BalanceGasEIP150", itoa(params.BalanceGasEIP150)},
		{"BalanceGasEIP1884", itoa(params.BalanceGasEIP1884)},
		{"ExtcodeSizeGasFrontier", itoa(params.ExtcodeSizeGasFrontier)},
		{"ExtcodeSizeGasEIP150", itoa(params.ExtcodeSizeGasEIP150)},
		{"SloadGasFrontier", itoa(params.SloadGasFrontier)},
		{"SloadGasEIP150", itoa(params.SloadGasEIP150)},
		{"SloadGasEIP1884", itoa(params.SloadGasEIP1884)},
		{"SloadGasEIP2200", itoa(params.SloadGasEIP2200)},
		{"ExtcodeHashGasConstantinople", itoa(params.ExtcodeHashGasConstantinople)},
		{"ExtcodeHashGasEIP1884", itoa(params.ExtcodeHashGasEIP1884)},
		{"SelfdestructGasEIP150", itoa(params.SelfdestructGasEIP150)},
		{"ExpByteFrontier", itoa(params.ExpByteFrontier)},
		{"ExpByteEIP158", itoa(params.ExpByteEIP158)},
		{"ExtcodeCopyBaseFrontier", itoa(params.ExtcodeCopyBaseFrontier)},
		{"ExtcodeCopyBaseEIP150", itoa(params.ExtcodeCopyBaseEIP150)},
		{"CreateBySelfdestructGas", itoa(params.CreateBySelfdestructGas)},
		{"BaseFeeChangeDenominator", itoa(params.BaseFeeChangeDenominator)},
		{"ElasticityMultiplier", itoa(params.ElasticityMultiplier)},
		{"InitialBaseFee", itoa(params.InitialBaseFee)},
		{"MaxCodeSize", itoa(params.MaxCodeSize)},
		{"MaxInitCodeSize", itoa(params.MaxInitCodeSize)},
		{"InitCodeWordGas", itoa(params.InitCodeWordGas)},
		{"EcrecoverGas", itoa(params.EcrecoverGas)},
		{"Sha256BaseGas", itoa(params.Sha256BaseGas)},
		{"Sha256PerWordGas", itoa(params.Sha256PerWordGas)},
		{"Ripemd160BaseGas", itoa(params.Ripemd160BaseGas)},
		{"Ripemd160PerWordGas", itoa(params.Ripemd160PerWordGas)},
		{"IdentityBaseGas", itoa(params.IdentityBaseGas)},
		{"IdentityPerWordGas", itoa(params.IdentityPerWordGas)},
		{"ModExpMinGas", itoa(params.ModExpMinGas)},
		{"ModExpSmallComplexity", itoa(params.ModExpSmallComplexity)},
		{"ModExpLongExponentMultiplier", itoa(params.ModExpLongExponentMultiplier)},
		{"Bn256AddGasByzantium", itoa(params.Bn256AddGasByzantium)},
		{"Bn256AddGasIstanbul", itoa(params.Bn256AddGasIstanbul)},
		{"Bn256ScalarMulGasByzantium", itoa(params.Bn256ScalarMulGasByzantium)},
		{"Bn256ScalarMulGasIstanbul", itoa(params.Bn256ScalarMulGasIstanbul)},
		{"Bn256PairingBaseGasByzantium", itoa(params.Bn256PairingBaseGasByzantium)},
		{"Bn256PairingBaseGasIstanbul", itoa(params.Bn256PairingBaseGasIstanbul)},
		{"Bn256PairingPerPointGasByzantium", itoa(params.Bn256PairingPerPointGasByzantium)},
		{"Bn256PairingPerPointGasIstanbul", itoa(params.Bn256PairingPerPointGasIstanbul)},
		{"Bls12381G1AddGas", itoa(params.Bls12381G1AddGas)},
		{"Bls12381G1MulGas", itoa(params.Bls12381G1MulGas)},
		{"Bls12381G2AddGas", itoa(params.Bls12381G2AddGas)},
		{"Bls12381G2MulGas", itoa(params.Bls12381G2MulGas)},
		{"Bls12381PairingBaseGas", itoa(params.Bls12381PairingBaseGas)},
		{"Bls12381PairingPerPairGas", itoa(params.Bls12381PairingPerPairGas)},
		{"Bls12381MapG1Gas", itoa(params.Bls12381MapG1Gas)},
		{"Bls12381MapG2Gas", itoa(params.Bls12381MapG2Gas)},
		{"RefundQuotient", itoa(params.RefundQuotient)},
		{"RefundQuotientEIP3529", itoa(params.RefundQuotientEIP3529)},
		// A table, in its own order (index = number of pairs - 1).
		{"Bls12381MultiExpDiscountTable", strings.Join(discount, ",")},
	}
}

// evmGasScheduleDigest is H( LB("QWID-evm-gas-v1") || u32BE(n) ||
// LB("name=value")... ), the parameters sorted by name.
func evmGasScheduleDigest(table []evmGasParam) ([32]byte, error) {
	sorted := append([]evmGasParam(nil), table...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].name < sorted[j].name })
	lines := make([]string, 0, len(sorted))
	for _, p := range sorted {
		lines = append(lines, p.name+"="+p.value)
	}
	return common.CanonicalListDigest(evmGasScheduleKind, lines)
}

// evmGasScheduleSources are the params values the schedule is read from
// ("params.Name", for the coverage test).
func evmGasScheduleSources() []string {
	var s []string
	for _, p := range evmGasScheduleTable() {
		s = append(s, "params."+p.name)
	}
	return s
}

// evmForks is the canonical string of the chain config c the node executes
// with: every field of params.ChainConfig as Name=<block|nil|bool|hex|set>,
// and the params.Rules booleans that config yields at height 1 as
// Rules.Name=<bool>, sorted by name and comma-joined. The chain id is the
// genesis chain_id (in the digest's JSON part): ChainID=chain_id.
func evmForks(c *params.ChainConfig) string {
	var parts []string
	cv := reflect.ValueOf(c).Elem()
	for i := 0; i < cv.NumField(); i++ {
		name := cv.Type().Field(i).Name
		if name == "ChainID" {
			parts = append(parts, "ChainID=chain_id")
			continue
		}
		parts = append(parts, name+"="+forkValue(cv.Field(i)))
	}
	rv := reflect.ValueOf(c.Rules(big.NewInt(1), true))
	for i := 0; i < rv.NumField(); i++ {
		name := rv.Type().Field(i).Name
		if name == "ChainID" {
			continue
		}
		parts = append(parts, "Rules."+name+"="+forkValue(rv.Field(i)))
	}
	sort.Strings(parts)
	return strings.Join(parts, ",")
}

// forkValue renders one chain-config or rules field (unexported fields
// included: only their value is read).
func forkValue(v reflect.Value) string {
	switch v.Kind() {
	case reflect.Bool:
		return strconv.FormatBool(v.Bool())
	case reflect.Ptr:
		if v.IsNil() {
			return "nil"
		}
		if v.Type() == reflect.TypeOf((*big.Int)(nil)) && v.CanInterface() {
			return v.Interface().(*big.Int).String()
		}
		return "set"
	case reflect.Array:
		b := make([]byte, v.Len())
		for i := range b {
			b[i] = byte(v.Index(i).Uint())
		}
		return fmt.Sprintf("%x", b)
	}
	panic(fmt.Sprintf("protocol constants: EVM fork field of kind %s has no rendering", v.Kind()))
}
