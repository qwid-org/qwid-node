package handlers

import (
	"encoding/hex"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/rpc/contractreply"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

func contractTx(recipient common.Address, data []byte) transactionsDefinition.Transaction {
	return transactionsDefinition.Transaction{TxData: transactionsDefinition.TxData{Recipient: recipient, OptData: data}, GasUsage: 777}
}

func TestSetContractGas(t *testing.T) {
	var to common.Address
	to.Init([]byte(strings.Repeat("\xab", 20)))
	tx := contractTx(to, []byte{1, 2, 3, 4})
	least := tx.MinGasUsage()
	reason, _ := hex.DecodeString("08c379a0" + strings.Repeat("0", 62) + "20" + strings.Repeat("0", 62) + "047a65726f" + strings.Repeat("0", 56))
	sim := func(status byte, gas int64, data []byte) []byte {
		return contractreply.Reply{Status: status, Height: 5, Gas: gas, Data: data}.Encode(contractreply.SIMU)
	}
	for name, c := range map[string]struct {
		reply     []byte
		gas       int64
		note, err string
	}{
		"ok":              {sim(contractreply.OK, least+9, nil), least + 9, "", ""},
		"below the floor": {sim(contractreply.OK, least-1, nil), 777, "guess", ""},
		"above the most":  {sim(contractreply.OK, common.MaxGasUsage+1, nil), 777, "guess", ""},
		"busy":            {[]byte(common.RPCViewBusyReply), 777, "guess", ""},
		"an older node":   {[]byte("Invalid signature"), 777, "guess", ""},
		"no answer":       {nil, 777, "guess", ""},
		"reverted":        {sim(contractreply.Reverted, 0, reason), 777, "", "execution reverted: \"zero\". Nothing was sent"},
		"failed":          {sim(contractreply.Failed, 0, []byte("out of gas")), 777, "", "out of gas"},
	} {
		got := tx
		note, err := setContractGas(&got, c.reply)
		if got.GasUsage != c.gas || !strings.Contains(note, c.note) || (note == "") != (c.note == "") ||
			(err == nil) != (c.err == "") || (err != nil && !strings.Contains(err.Error(), c.err)) {
			t.Errorf("%s: gas %d, note %q, error %v", name, got.GasUsage, note, err)
		}
	}
	for gas, ok := range map[int64]bool{least: true, least - 1: false, common.MaxGasUsage: true, common.MaxGasUsage + 1: false, -1: false} {
		got := tx
		if err := acceptedGas(&got, gas); (err == nil) != ok || (ok && got.GasUsage != gas) {
			t.Errorf("accepted gas %d: %d %v", gas, got.GasUsage, err)
		}
	}
}

func TestTrySimulateAsksABusyNodeAgain(t *testing.T) {
	saved := simulateRetry
	simulateRetry = 0
	t.Cleanup(func() { simulateRetry = saved })
	for busy, want := range map[int]int{0: 1, 2: 3, 99: 4} {
		asked := 0
		reply := trySimulate(func() []byte {
			if asked++; asked <= busy {
				return []byte(common.RPCViewBusyReply)
			}
			return []byte("SM")
		})
		if asked != want || (string(reply) == "SM") != (busy < 4) {
			t.Errorf("busy %d times: asked %d, reply %q", busy, asked, reply)
		}
	}
}

func TestRunsContract(t *testing.T) {
	var to common.Address
	to.Init([]byte(strings.Repeat("\xab", 20)))
	locked := contractTx(to, []byte{1})
	locked.TxData.LockedAmount = 1
	approval := contractTx(to, []byte{1})
	approval.TxParam.MultiSignTx = common.Hash{1}
	plain := account.Account{Address: [20]byte{1}}
	escrow, multisig := plain, plain
	escrow.TransactionDelay = 10
	multisig.MultiSignNumber, multisig.MultiSignAddresses = 1, [][20]byte{{2}}
	for name, acc := range map[string]account.Account{"escrow": escrow, "multisig": multisig} {
		if runsContract(contractTx(to, []byte{1}), acc.ReplyBytes()) {
			t.Errorf("the transfer of an %s account is held, it runs no contract", name)
		}
	}
	for name, c := range map[string]struct {
		tx   transactionsDefinition.Transaction
		want bool
	}{
		"call":     {contractTx(to, []byte{1}), true},
		"deploy":   {contractTx(common.EmptyAddress(), []byte{1}), true},
		"transfer": {contractTx(to, nil), false},
		"stake":    {contractTx(common.GetDelegatedAccountAddress(7), []byte{1}), false},
		"recovery": {contractTx(common.RecoveryBindAddress, []byte{1}), false},
		"lock":     {locked, false},
		"approval": {approval, false},
	} {
		if got := runsContract(c.tx, plain.ReplyBytes()); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
