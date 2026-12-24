package keyactions

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
)

// rewardAccountOffset is what the chain adds to a delegated account's number
// for its reward account: a negative amount to n releases stake, one to n+256
// withdraws rewards.
const rewardAccountOffset = 256

// StakingRecipient is the recipient of a stake, an unstake or (withdraw) a
// reward withdrawal on the delegated account a person named by its number,
// 1..255, or by that account's address ("qwd…" or 0x and 40 hex digits). Both
// forms give the same recipient: the operation comes from withdraw alone,
// never from the form of the input. An address given for a withdrawal used to
// be taken as it was, so the wallet signed an unstake (audit 2026-12-18 W1).
// A reward account, by number or address, is refused for every operation.
func StakingRecipient(input string, withdraw bool) (common.Address, error) {
	input = strings.TrimSpace(input)
	n, err := strconv.ParseInt(input, 10, 64)
	if err != nil {
		raw, err := common.ParseAddressInput(input)
		if err != nil {
			return common.Address{}, fmt.Errorf("Delegated account: a number, or %w", err)
		}
		var a common.Address
		if err := a.Init(raw[:]); err != nil {
			return common.Address{}, fmt.Errorf("Delegated account: %w", err)
		}
		id, err := account.IntDelegatedAccountFromAddress(a)
		if err != nil {
			return common.Address{}, fmt.Errorf("Invalid delegated account: %s", a.Text())
		}
		n = int64(id)
	}
	if n < 1 || n >= rewardAccountOffset {
		return common.Address{}, fmt.Errorf("Invalid delegated account: %s is not one of the accounts 1 to 255", input)
	}
	if withdraw {
		n += rewardAccountOffset
	}
	return common.GetDelegatedAccountAddress(int16(n)), nil
}
