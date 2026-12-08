package stateDB

import (
	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
)

// changeEntry is one reversible mutation recorded during execution. A
// revert writes the previous value back through the store's setters (never
// Store.Discard, which drops the whole persist window); a store error there
// is the StorageError panic.
type changeEntry interface {
	revert(sa *StateAccount)
}

// slotChange restores a storage slot to its prior value (zero: absent).
type slotChange struct {
	addr [common.AddressLength]byte
	key  common.Hash
	prev common.Hash
}

func (c slotChange) revert(sa *StateAccount) {
	mustStore(sa.runStore().SetSlot(c.addr, c.key, c.prev))
}

// logChange removes the last-added log on revert.
type logChange struct{}

func (logChange) revert(sa *StateAccount) {
	if n := len(sa.logs); n > 0 {
		sa.logs = sa.logs[:n-1]
	}
}

// suicideChange unmarks a suicide on revert.
type suicideChange struct {
	addr [common.AddressLength]byte
}

func (c suicideChange) revert(sa *StateAccount) {
	delete(sa.suicided, c.addr)
}

// accessAddrChange unmarks a warm address on revert.
type accessAddrChange struct{ addr [common.AddressLength]byte }

func (c accessAddrChange) revert(sa *StateAccount) { delete(sa.accessAddrs, c.addr) }

// accessSlotChange unmarks a warm (address, slot) pair on revert.
type accessSlotChange struct {
	addr [common.AddressLength]byte
	slot common.Hash
}

func (c accessSlotChange) revert(sa *StateAccount) {
	if m, ok := sa.accessSlots[c.addr]; ok {
		delete(m, c.slot)
	}
}

// balanceChange restores a native account balance to its prior value on revert.
type balanceChange struct {
	addr [common.AddressLength]byte
	prev int64
}

func (c balanceChange) revert(sa *StateAccount) {
	account.SetBalance(c.addr, c.prev)
}

// A view snapshot restores the local override, including its absence when
// the address previously read through to the native account.
type viewBalanceChange struct {
	addr   [common.AddressLength]byte
	prev   int64
	exists bool
}

func (c viewBalanceChange) revert(sa *StateAccount) {
	if c.exists {
		sa.viewBalances[c.addr] = c.prev
	} else {
		delete(sa.viewBalances, c.addr)
	}
}

// createAccountChange undoes CreateAccount (S6-06): the address is no longer
// created in this transaction (EIP-6780), together with everything the
// create wrote, which the entries after it undo.
type createAccountChange struct {
	addr [common.AddressLength]byte
	prev bool
}

func (c createAccountChange) revert(sa *StateAccount) {
	if c.prev {
		sa.createdInTx[c.addr] = true
		return
	}
	delete(sa.createdInTx, c.addr)
}

// nonceChange undoes SetNonce (S6-06): a failed constructor used to leave its
// address at nonce 1, so the same CREATE could never be repeated.
type nonceChange struct {
	addr [common.AddressLength]byte
	prev uint64
}

func (c nonceChange) revert(sa *StateAccount) {
	mustStore(sa.runStore().SetNonce(c.addr, c.prev))
}

// codeChange undoes SetCode (S6-06).
type codeChange struct {
	addr     [common.AddressLength]byte
	prevCode []byte
}

func (c codeChange) revert(sa *StateAccount) {
	mustStore(sa.runStore().SetCode(c.addr, c.prevCode))
}

// NativeBalanceDelta is the net change this transaction's journal made to
// native coin balances: for every account it touched, the balance now minus
// the balance before its first change. EVM execution only moves coins between
// accounts, so anything but zero means it created or destroyed supply. The
// journal is reset per transaction (ResetTransient) and truncated on revert,
// so the answer covers exactly the effects that are still applied.
func (sa *StateAccount) NativeBalanceDelta() int64 {
	before := map[[common.AddressLength]byte]int64{}
	for _, e := range sa.journal {
		if c, ok := e.(balanceChange); ok {
			if _, seen := before[c.addr]; !seen {
				before[c.addr] = c.prev
			}
		}
	}
	delta := int64(0)
	for addr, prev := range before {
		delta += account.GetBalance(addr) - prev
	}
	return delta
}
