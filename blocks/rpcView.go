package blocks

import (
	"fmt"
	"github.com/qwid-org/qwid-node/common"
)

// RPCViewAt reads the block context and executes the view between block writes.
// A nil height selects the current tip, including for its EVM context.
func RPCViewAt(contract common.Address, data []byte, height *int64) (string, error) {
	if !common.BlockMutex.TryLock() {
		return "", ErrRPCViewBusy
	}
	defer common.BlockMutex.Unlock()
	h := common.GetHeight()
	if height != nil && *height != h {
		return "", fmt.Errorf("EVM view is available at current height %d (requested %d)", h, *height)
	}
	bl, err := LoadBlock(h)
	if err != nil {
		return "", err
	}
	out, _, _, _, _, err := GetViewFunctionReturnsRPC(contract, data, bl)
	return out, err
}
