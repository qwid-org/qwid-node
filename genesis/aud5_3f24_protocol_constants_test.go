package genesis

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestProtocolConstants3F(t *testing.T) {
	lines := ProtocolConstants()
	for _, line := range []string{"ProtocolVersion=3F-1", "NativeTreeTags=06,07", "NativeRecordTag=08",
		"NativeType.account=01", "NativeType.recovery-bind=02", "NativeType.delegated-account=03", "NativeType.staking-entry=04",
		"NativeType.dex-pool=05", "NativeType.dex-share=06", "NativeType.supply-totals=07", "NativeType.scheme-breaks=08",
		"StateRootNativeSection=native", "StateRootEVMSection=evm", "RewardAccumulatorScaleBits=64", "DexMinimumLiquidity=1000"} {
		require.Contains(t, lines, line)
	}
	require.NotContains(t, lines, "StakingDetailsRetentionBlocks=8640")
}
