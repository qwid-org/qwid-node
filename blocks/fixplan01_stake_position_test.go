package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// ownStakeOp and isRewardWithdrawal feed judgeBlockTransfers (the second-op
// refusal, the cumulative withdrawal draw). Fix plan 01 C2 rewrote them over
// Transaction.StakePosition; these are their 731543a bodies, frozen.
func frozenOwnStakeOp731543a(tx transactionsDefinition.Transaction) (senderAndDelegated, bool) {
	var n int
	var err error
	if tx.GetLockedAmount() > 0 {
		n, err = account.IntDelegatedAccountFromAddress(tx.TxData.DelegatedAccountForLocking)
	} else {
		n, err = account.IntDelegatedAccountFromAddress(tx.TxData.Recipient)
	}
	if err != nil || n <= 0 || n >= 256 || isThirdPartyLock(tx) {
		return senderAndDelegated{}, false
	}
	return senderAndDelegated{sender: tx.GetSenderAddress().ByteValue, n: n}, true
}

func frozenIsRewardWithdrawal731543a(tx transactionsDefinition.Transaction) (int, bool) {
	if tx.GetLockedAmount() > 0 || tx.TxData.Amount >= 0 {
		return 0, false
	}
	n, err := account.IntDelegatedAccountFromAddress(tx.TxData.Recipient)
	if err != nil || n < 256 || n >= 512 {
		return 0, false
	}
	return n, true
}

// Exhaustive over recipients and lock accounts (the sender, another address,
// the zero address, delegated and reward account addresses at and around
// every bound, malformed delegated addresses), locked amounts and amounts.
func TestStakePositionMatches731543a(t *testing.T) {
	var sender, other, malformed, highByte common.Address
	sender.ByteValue[19] = 0x11
	other.ByteValue[19] = 0x22
	malformed.ByteValue[1], malformed.ByteValue[19] = 1, 1 // delegated 1 with a stray byte
	highByte.ByteValue[0] = 0x80                           // id 32768
	addrs := []common.Address{sender, other, {}, malformed, highByte}
	for _, n := range []int{1, 2, 254, 255, 256, 257, 510, 511, 512, 513, 1000} {
		addrs = append(addrs, common.GetDelegatedAccountAddress(int16(n)))
	}
	cases := 0
	for _, recipient := range addrs {
		for _, dfl := range addrs {
			for _, locked := range []int64{-1, 0, 1, common.MinStakingUser} {
				for _, amount := range []int64{-common.MinStakingUser, -1, 0, 1, common.MinStakingUser} {
					tx := transactionsDefinition.Transaction{
						TxParam: transactionsDefinition.TxParam{Sender: sender},
						TxData: transactionsDefinition.TxData{Recipient: recipient, Amount: amount,
							LockedAmount: locked, DelegatedAccountForLocking: dfl},
					}
					cases++
					wantOp, wantOK := frozenOwnStakeOp731543a(tx)
					gotOp, gotOK := ownStakeOp(tx)
					if wantOp != gotOp || wantOK != gotOK {
						t.Fatalf("ownStakeOp(%+v) = %v %v, 731543a %v %v", tx.TxData, gotOp, gotOK, wantOp, wantOK)
					}
					wantN, wantW := frozenIsRewardWithdrawal731543a(tx)
					gotN, gotW := isRewardWithdrawal(tx)
					if wantN != gotN || wantW != gotW {
						t.Fatalf("isRewardWithdrawal(%+v) = %d %v, 731543a %d %v", tx.TxData, gotN, gotW, wantN, wantW)
					}
				}
			}
		}
	}
	t.Logf("%d cases, identical", cases)
}
