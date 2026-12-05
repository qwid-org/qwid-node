package vm

import (
	"math/big"
	"testing"

	"github.com/holiman/uint256"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/params"
)

// coldAccessState is a StateDB with an empty access list and empty storage;
// only what the SSTORE gas function reads is implemented.
type coldAccessState struct {
	StateDB
	addrs map[common.Address]bool
	slots map[common.Address]map[common.Hash]bool
}

func (s *coldAccessState) GetState(common.Address, common.Hash) common.Hash { return common.Hash{} }
func (s *coldAccessState) GetCommittedState(common.Address, common.Hash) common.Hash {
	return common.Hash{}
}
func (s *coldAccessState) SlotInAccessList(a common.Address, h common.Hash) (bool, bool) {
	return s.addrs[a], s.slots[a][h]
}
func (s *coldAccessState) AddSlotToAccessList(a common.Address, h common.Hash) {
	s.addrs[a] = true
	if s.slots[a] == nil {
		s.slots[a] = map[common.Hash]bool{}
	}
	s.slots[a][h] = true
}

// Audit 2026-12-05 EVM-05: an SSTORE by a contract missing from the access
// list costs a cold access and warms it; it used to panic.
func TestSstoreOfAddressMissingFromAccessListIsCold(t *testing.T) {
	state := &coldAccessState{addrs: map[common.Address]bool{}, slots: map[common.Address]map[common.Hash]bool{}}
	evm := &EVM{StateDB: state}
	var self common.Address
	self.ByteValue[0] = 0x55
	contract := NewContract(AccountRef(self), AccountRef(self), new(big.Int), 100_000)
	stack := newstack()
	stack.push(uint256.NewInt(1)) // value
	stack.push(uint256.NewInt(0)) // slot

	var cost uint64
	var err error
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("SSTORE of an address missing from the access list panicked: %v", r)
			}
		}()
		cost, err = gasSStoreEIP2929(evm, contract, stack, nil, 0)
	}()
	if err != nil {
		t.Fatal(err)
	}
	if want := params.ColdSloadCostEIP2929 + params.SstoreSetGasEIP2200; cost != want {
		t.Fatalf("cost %d, want a cold slot creation %d", cost, want)
	}
	if addr, slot := state.SlotInAccessList(self, common.Hash{}); !addr || !slot {
		t.Fatal("the address and slot were not warmed")
	}
}
