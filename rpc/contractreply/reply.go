// Package contractreply is the reply of the RPC operations that run a
// contract without a transaction: CVEW (a read) and SIMU (a simulated call or
// deployment).
package contractreply

import (
	"fmt"

	"github.com/qwid-org/qwid-node/common"
)

// How the run ended.
const (
	OK       byte = 0
	Reverted byte = 1
	Failed   byte = 2 // out of gas, invalid opcode, ...
)

// MaxCallData is the most calldata a request may carry.
const MaxCallData = 65536

// MaxReturnData is the most a reply carries of what a contract returned: a run
// can return megabytes for next to nothing. A deployment returns its code, less
// than half of this.
const MaxReturnData = 65536

// TooSlow is in the node's reply to a simulation that ran out of time. No
// verdict on the contract, and another try will most likely end the same way.
const TooSlow = "the simulation ran out of time"

// The tags of the replies to a read and to a simulation.
const (
	CVEW = "CV"
	SIMU = "SM"
)

// Reply is one run. Data is what the contract returned (OK, Reverted) or the
// failure in words (Failed).
type Reply struct {
	Status byte
	Height int64 // the block whose state and context the run saw
	Gas    int64 // CVEW: gas used; SIMU: gas to declare, 0 unless OK
	Data   []byte
}

const headLen = 2 + 1 + 8 + 8

// Encode is tag ‖ status ‖ height ‖ gas ‖ data, the numbers little-endian.
func (r Reply) Encode(tag string) []byte {
	b := append([]byte(tag), r.Status)
	b = append(b, common.GetByteInt64(r.Height)...)
	b = append(b, common.GetByteInt64(r.Gas)...)
	return append(b, r.Data...)
}

// Parse reads a reply tagged tag. Anything else the node says - busy, an
// error text - is an error: no verdict on the contract.
func Parse(tag string, b []byte) (Reply, error) {
	if len(b) < headLen || string(b[:2]) != tag || b[2] > Failed {
		return Reply{}, fmt.Errorf("not a %s reply: %.80q", tag, b)
	}
	r := Reply{Status: b[2], Height: common.GetInt64FromByte(b[3:11]), Gas: common.GetInt64FromByte(b[11:19]), Data: b[headLen:]}
	if r.Height < 0 || r.Gas < 0 {
		return Reply{}, fmt.Errorf("%s reply with a negative height or gas", tag)
	}
	return r, nil
}
