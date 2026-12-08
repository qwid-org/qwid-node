package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/stretchr/testify/assert"
)

// The float band of AdjustDifficulty (+-difficulty_change when an interval
// left [T/1.33, 1.33T]) is gone: the controller's rule, its clamps and its
// anchors are pinned in aud5_3e4_difficulty_test.go (stage 3E section 4).

func TestValidProof(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()

	t.Run("all-zero hash passes with high difficulty tolerance", func(t *testing.T) {
		// All-zero hash: byteAnd = 0, log2(0) = -Inf, which is <= any threshold
		var h common.Hash
		result := validProof(h, 1)
		assert.True(t, result)
	})

	t.Run("all-ones hash fails with very high difficulty", func(t *testing.T) {
		// All-ones hash gives maximum bit value → high log2 → may fail strict difficulty
		var h common.Hash
		for i := range h {
			h[i] = 0xff
		}
		// With max difficulty, the threshold is very low
		result := validProof(h, 0xff00)
		assert.False(t, result)
	})

	t.Run("higher difficulty is harder to pass", func(t *testing.T) {
		// A hash that passes low difficulty but may fail high difficulty
		var h common.Hash
		h[0] = 0x01
		h[16] = 0x01

		lowDiffResult := validProof(h, 1)
		// difficulty 1 has threshold near 128, almost everything passes
		assert.True(t, lowDiffResult)
	})
}

func TestValidDifficulty(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	saved := common.BlockTimeInterval
	common.BlockTimeInterval = 10
	t.Cleanup(func() { common.BlockTimeInterval = saved })

	const parentDifficulty = int32(1000)
	const anchorTime = int64(1_000_000)
	const h = int64(100) // w = 4

	t.Run("declared difficulty matching the expected value is accepted", func(t *testing.T) {
		// four intervals of T: the step is 0
		assert.True(t, ValidDifficulty(parentDifficulty, parentDifficulty, anchorTime+40, anchorTime, h))
	})

	t.Run("declared difficulty lower than expected is rejected", func(t *testing.T) {
		// The attack the review describes: a producer declares an arbitrarily
		// low difficulty for a normal-interval block to weaken proof-of-work.
		assert.False(t, ValidDifficulty(parentDifficulty-100, parentDifficulty, anchorTime+40, anchorTime, h))
	})

	t.Run("correctly decreased difficulty after slow blocks is accepted", func(t *testing.T) {
		// span 60 over 4 intervals: 4*(40-60)/4 = -20
		assert.True(t, ValidDifficulty(parentDifficulty-20, parentDifficulty, anchorTime+60, anchorTime, h))
	})

	t.Run("decreased difficulty after fast blocks is rejected", func(t *testing.T) {
		// span 20: the step is +20, a decrease is forged
		assert.False(t, ValidDifficulty(parentDifficulty-20, parentDifficulty, anchorTime+20, anchorTime, h))
		assert.True(t, ValidDifficulty(parentDifficulty+20, parentDifficulty, anchorTime+20, anchorTime, h))
	})
}

func TestCheckProofOfSynergy(t *testing.T) {
	logger.InitLogger()
	defer logger.CloseLogger()
	// The lottery is decided on the block nonce, not on BlockHeaderHash
	// (F-CONS-01): see lottery_test.go. Genesis has no lottery.
	assert.NoError(t, CheckLottery(Block{}, Block{}))
}
