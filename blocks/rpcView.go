package blocks

import (
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/qwid-org/qwid-node/common"
	vm "github.com/qwid-org/qwid-node/core/evm"
	"github.com/qwid-org/qwid-node/rpc/contractreply"
	"github.com/qwid-org/qwid-node/transactionsPool"
)

// RPCViewAt reads the block context and executes the view between block writes.
// A nil height selects the current tip, including for its EVM context. It
// answers busy while a due periodic sweep waits for BlockMutex, so a stream
// of views cannot starve the sweep (R2-KEYSEVM-04).
func RPCViewAt(contract common.Address, data []byte, height *int64) (string, error) {
	ret, _, _, err := rpcViewAt(contract, data, height)
	return hex.EncodeToString(ret), err
}

func rpcViewAt(contract common.Address, data []byte, height *int64) (ret []byte, gasUsed, h int64, err error) {
	if transactionsPool.SweepWaiting() || !common.BlockMutex.TryLockForView() {
		return nil, 0, 0, ErrRPCViewBusy
	}
	defer common.BlockMutex.Unlock()
	h = common.GetHeight()
	if height != nil && *height != h {
		return nil, 0, h, fmt.Errorf("EVM view is available at current height %d (requested %d)", h, *height)
	}
	bl, err := LoadBlock(h)
	if err != nil {
		return nil, 0, h, err
	}
	_, _, ret, _, left, err := viewForRPC(contract, data, bl)
	return ret, common.RPCViewGasLimit - int64(left), h, err
}

// ReadContract runs a read-only call on the current tip (RPC CVEW), under the
// rules, limits and undoing of every RPC view. An error is no verdict on the
// contract: ErrRPCViewBusy, or a fault of this node.
func ReadContract(contract common.Address, data []byte) (contractreply.Reply, error) {
	ret, gasUsed, h, err := rpcViewAt(contract, data, nil)
	return contractRun(ret, gasUsed, h, err)
}

// contractRun is the reply for one EVM run; an error the EVM did not make
// stays an error.
func contractRun(ret []byte, gas, height int64, err error) (contractreply.Reply, error) {
	r := contractreply.Reply{Height: height, Gas: gas}
	switch {
	case len(ret) > contractreply.MaxReturnData && (err == nil || errors.Is(err, vm.ErrExecutionReverted)):
		r.Status, r.Gas = contractreply.Failed, 0
		r.Data = fmt.Appendf(nil, "the contract returned %d bytes, more than the %d that can be shown", len(ret), contractreply.MaxReturnData)
	case err == nil:
		r.Data = ret
	case errors.Is(err, vm.ErrExecutionReverted):
		r.Status, r.Data = contractreply.Reverted, ret
	case isEVMExecutionError(err):
		r.Status, r.Data = contractreply.Failed, []byte(err.Error())
	default:
		return contractreply.Reply{}, err
	}
	return r, nil
}
