package blocks_test

import (
	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"math/rand"
	"testing"
)

func TestRandomValidBlocksApply(t *testing.T) {
	c := newAccountParityChain(t)
	rng := rand.New(rand.NewSource(311))
	for i := 0; i < 300; i++ {
		var recipient common.Address
		rng.Read(recipient.ByteValue[:])
		amount := rng.Int63n(10000)
		var data []byte
		var delay int64
		var pk common.PubKey
		switch rng.Intn(7) {
		case 0:
			amount = 0
		case 1:
			amount = 0
			recipient = c.X.Addr
			delay = 20
		case 2:
			recipient = c.X.Addr
			data = []byte(common.PolicyCancelMarker)
			amount = 0
		case 3:
			var tag, payload [32]byte
			rng.Read(tag[:])
			rng.Read(payload[:])
			data = transactionsDefinition.BuildRecoveryBindOptData(c.X.Addr, tag, payload)
			recipient = common.RecoveryBindAddress
			amount = 0
		case 4:
			id := 1 + rng.Intn(4)
			entry := account.GetStakingEntry(id, c.X.Addr.ByteValue)
			change := common.MinStakingUser
			if entry.Stake > 0 {
				change = -entry.Stake
			}
			if account.StakeChangeRefusal(c.X.Addr.ByteValue, id, change, c.Tip.GetHeader().Height+1) == nil {
				recipient = common.GetDelegatedAccountAddress(int16(id))
				amount = change
			}
		case 5:
			if rewards := account.Withdrawable(1, c.X.Addr.ByteValue); rewards > 0 {
				recipient = common.GetDelegatedAccountAddress(257)
				amount = -rewards
			}
		case 6:
			recipient, data = transactionsDefinition.CommitmentRegistration(common.Address{ByteValue: [common.AddressLength]byte{0x5a, 0x5a}}, recipient.ByteValue[:])
			amount = 0
			pk = c.X.Pub
		}
		if i == 299 {
			recipient = common.Address{ByteValue: [common.AddressLength]byte{19: 39}}
			data = nil
			pk = common.PubKey{}
			delay = 0
		}
		tx := c.Tx(t, recipient, data)
		tx.TxData.Pubkey = pk
		if i == 299 {
			fee, err := tx.CalcFee()
			if err != nil {
				t.Fatal(err)
			}
			amount = account.GetBalance(c.X.Addr.ByteValue) - fee
		}
		tx.TxData.Amount = amount
		tx.TxData.EscrowTransactionsDelay = delay
		c.X.SignTx(t, &tx)
		c.Next(t, tx)
		if i == 299 && account.GetBalance(c.X.Addr.ByteValue) != 0 {
			t.Fatal("final transfer did not empty sender balance")
		}
	}
}
