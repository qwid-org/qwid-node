// Package attested reads which delegated accounts attested a block, for the
// programs that show it: the API's index and the explorer.
package attested

import (
	"sort"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// IDs lists the delegated accounts whose attestation a block embeds:
// each item is a validator nonce whose recipient is its delegated account
// (blocks.freshNonceAccountOf). The caller is no validator: an item that does
// not decode, or names no delegated account, is skipped, and whether the node
// counted and paid each one is not judged here.
func IDs(items [][]byte, height int64) []int {
	seen := map[int]bool{}
	var out []int
	for _, raw := range items {
		var tx transactionsDefinition.Transaction
		tx, rest, err := tx.GetFromBytes(raw)
		if err != nil || len(rest) != 0 || tx.Height != height {
			continue
		}
		id, err := common.GetIDFromDelegatedAccountAddress(tx.TxData.Recipient)
		if err != nil || id < 1 || id > 255 || seen[int(id)] {
			continue
		}
		seen[int(id)] = true
		out = append(out, int(id))
	}
	sort.Ints(out)
	return out
}
