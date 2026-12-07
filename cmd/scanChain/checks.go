package main

import (
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// outOfRangeFields names the amount fields of tx that lie beyond the total
// supply (audit 2026-12-05 COORD-06). Such a transaction is refused by Verify
// since stage 1; one already in a block stops a node re-validating the chain.
func outOfRangeFields(tx transactionsDefinition.Transaction) []string {
	var bad []string
	if transactionsDefinition.AmountOutOfRange(tx.TxData.Amount) {
		bad = append(bad, "Amount")
	}
	if transactionsDefinition.AmountOutOfRange(tx.GetLockedAmount()) {
		bad = append(bad, "LockedAmount")
	}
	if transactionsDefinition.AmountOutOfRange(tx.GetReleasePerBlock()) {
		bad = append(bad, "ReleasePerBlock")
	}
	return bad
}

// isDexOrder reports whether tx is addressed to a DEX delegated account.
func isDexOrder(tx transactionsDefinition.Transaction) bool {
	n, err := account.IntDelegatedAccountFromAddress(tx.TxData.Recipient)
	return err == nil && n >= 512
}

// badTokenText reports whether a token name or symbol is not clean UTF-8: an
// invalid sequence (a node that never restarted holds the raw bytes) or the
// replacement character U+FFFD (what the old JSON snapshot turned them into).
func badTokenText(s string) bool {
	return !utf8.ValidString(s) || strings.ContainsRune(s, utf8.RuneError)
}

// settlement is one escrow transfer and the height at which its delay ends.
type settlement struct {
	Hash      common.Hash
	Sender    common.Address
	Recipient common.Address
	TxHeight  int64
	Due       int64
}

// settlementGroup is the escrow transfers due at one height.
type settlementGroup struct {
	Height    int64
	Entries   []settlement
	Dependent bool
}

// groupSettlements returns, ascending by height, every height up to top at
// which more than one escrow transfer falls due. Dependent marks the groups
// whose outcome can depend on the settlement order (AUD5-STATE-04): two
// transfers of one sender, or a transfer whose sender is another's recipient.
func groupSettlements(all []settlement, top int64) []settlementGroup {
	byHeight := map[int64][]settlement{}
	for _, s := range all {
		if s.Due <= top {
			byHeight[s.Due] = append(byHeight[s.Due], s)
		}
	}
	var out []settlementGroup
	for h, entries := range byHeight {
		if len(entries) < 2 {
			continue
		}
		out = append(out, settlementGroup{Height: h, Entries: entries, Dependent: orderDependent(entries)})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Height < out[j].Height })
	return out
}

func orderDependent(entries []settlement) bool {
	senders := map[[common.AddressLength]byte]int{}
	for _, e := range entries {
		senders[e.Sender.ByteValue]++
	}
	for _, e := range entries {
		if senders[e.Sender.ByteValue] > 1 {
			return true
		}
		if e.Sender.ByteValue != e.Recipient.ByteValue && senders[e.Recipient.ByteValue] > 0 {
			return true
		}
	}
	return false
}
