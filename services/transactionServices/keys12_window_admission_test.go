package transactionServices

import (
	"bytes"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/tcpip"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// KEYS-12 point 5, the node's side: a reveal whose bind lies outside its
// commitment's bind window is neither pooled nor written to D0 - so never
// relayed or stored - whether it comes by RPC TRAN or by gossip. The same
// reveal with its bind inside the window is admitted.
func TestRevealOutsideItsBindWindowIsNeverPooled(t *testing.T) {
	common.SetConsensusRulesForTest(t, common.ConsensusRulesV2) // KEYS-12 is a v2 rule
	for _, inside := range []bool{false, true} {
		k := m1NewKey(t)
		id := admitAddr(0x51)
		m1Fund(t, nil, id)
		saved := common.GetHeight()
		common.SetHeight(5000)
		t.Cleanup(func() { common.SetHeight(saved) })

		secret := bytes.Repeat([]byte{0x5E}, 32)
		c, _ := common.RecoveryCommitment(secret)
		tag, _ := common.RecoveryTag(secret)
		next := admitAddr(0x52)
		payload, _ := common.RecoveryPayload(id, k.addr, next, secret)
		start := common.GetHeight() - common.RecoveryBindDelayBlocks - common.RecoveryBindWindowBlocks - 10
		bindAt := start + common.RecoveryBindWindowBlocks
		if inside {
			bindAt--
		}
		func() {
			defer account.TakeWriterForTest()()
			acc := account.GetAccount(id.ByteValue, 0)
			acc.RecoveryCommit, acc.RecoveryEpochCommit, acc.RecoveryEpochHeight = c.ByteValue, c.ByteValue, start
			account.SetAccountForTest(acc)
			if !account.AddRecoveryBind(common.RecoveryBindKey(id, tag, payload), account.RecoveryBind{Identity: id.ByteValue, Payload: payload, Height: bindAt}) {
				t.Fatal("setup: bind not stored")
			}
		}()
		tx := transactionsDefinition.Transaction{
			TxParam:  transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: id, SendingTime: 1, Nonce: 3},
			TxData:   transactionsDefinition.TxData{Recipient: common.RecoveryRevealAddress, OptData: transactionsDefinition.BuildRecoveryRevealOptData(secret, next), Pubkey: k.enclosed(t, id)},
			Height:   common.GetHeight(),
			GasPrice: common.RecoveryRevealGasPrice,
		}
		tx.GasUsage = tx.GasUsageEstimate()
		k.sign(t, &tx)

		if !inside {
			if err := AdmitLocalTransactions([]transactionsDefinition.Transaction{tx}); err == nil {
				t.Error("RPC admission took a reveal whose bind lies outside its window")
			}
			assertNotAdmitted(t, "TRAN, bind outside the window", tx)
			OnMessage([4]byte{10, 77, 12, 1}, m1Gossip(t, tcpip.TransactionTopic, tx))
			assertNotAdmitted(t, "gossip, bind outside the window", tx)
			continue
		}
		if err := AdmitLocalTransactions([]transactionsDefinition.Transaction{tx}); err != nil || !m1Pooled(tx) {
			t.Fatalf("the same reveal with its bind inside the window was not admitted: %v", err)
		}
	}
}
