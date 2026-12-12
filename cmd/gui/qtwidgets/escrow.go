package qtwidgets

import (
	"encoding/hex"
	"fmt"
	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/keyactions"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/therecipe/qt/core"
	"github.com/therecipe/qt/widgets"
	"math/rand"
	"strconv"
	"strings"
)

func ShowEscrowPage() *widgets.QTabWidget {
	// create a regular widget
	// give it a QVBoxLayout
	// and make it the central widget of the window
	widget := widgets.NewQTabWidget(nil)
	widget.SetLayout(widgets.NewQVBoxLayout())

	primaryChb := widgets.NewQCheckBox(nil)
	primaryChb.SetText("Use primary encryption")
	primaryChb.SetChecked(true)
	widget.Layout().AddWidget(primaryChb)

	delayEscrow1 := widgets.NewQLineEdit(nil)
	delayEscrow1.SetPlaceholderText("Primary account to set Escrow: set delay transaction in blocks number > 0 (default 0)")
	widget.Layout().AddWidget(delayEscrow1)
	numMulti1 := widgets.NewQLineEdit(nil)
	numMulti1.SetPlaceholderText("Primary account to set MultiSignature: set number of Approvals > 0 (default 0)")
	widget.Layout().AddWidget(numMulti1)
	addressesMulti1 := widgets.NewQLineEdit(nil)
	addressesMulti1.SetPlaceholderText("Primary account to set MultiSignature: set addresses seperated with comma , (default empty)")
	widget.Layout().AddWidget(addressesMulti1)
	// Stage 2C: a policy is pending for a week before it takes force.
	policyNote := widgets.NewQLabel2(keyactions.PolicyMaturityNote+"\n"+keyactions.PolicyPooledTransferWarning+" "+
		keyactions.PolicyHoldFeeNote, nil, 0)
	policyNote.SetWordWrap(true)
	widget.Layout().AddWidget(policyNote)
	buttonChangePrimary := widgets.NewQPushButton2("Modify account", nil)
	buttonChangePrimary.ConnectClicked(func(bool) {
		var info *string
		v := "Transaction sent"
		info = &v
		defer func(nfo *string) {
			widgets.QMessageBox_Information(nil, "Info", *nfo, widgets.QMessageBox__Ok, widgets.QMessageBox__Ok)
		}(info)

		if !MainWallet.Check() {
			v = fmt.Sprint("Load wallet first")
			info = &v
			return
		}

		// A key travels only in a registration (KEYS-09), sent with "Register
		// key" on the Send tab: a policy change carries none.
		primary = primaryChb.IsChecked()

		escrowDelay, err := strconv.ParseInt(delayEscrow1.Text(), 10, 64)
		if err != nil {
			v = fmt.Sprintf("cannot parse int from escrow delay %v", err.Error())
			info = &v
			return
		}
		if numMulti1.Text() == "" {
			numMulti1.SetText("0")
		}
		numMulti, err := strconv.ParseInt(numMulti1.Text(), 10, 64)
		if err != nil {
			v = fmt.Sprintf("cannot parse int from num multi %v", err.Error())
			info = &v
			return
		}
		if numMulti > 255 || numMulti < 0 {
			v = fmt.Sprintf("multisig approvals must be between 0 and 255, not %v", numMulti)
			info = &v
			return
		}

		multiAddresses := strings.Split(addressesMulti1.Text(), ",")
		multiAddresses_mod := [][common.AddressLength]byte{}
		if addressesMulti1.Text() != "" {
			for _, addr := range multiAddresses {
				addr = strings.Trim(addr, " ")
				addrb, err := hex.DecodeString(addr)
				if err != nil {
					v = fmt.Sprint(err.Error())
					info = &v
					return
				}
				if len(addrb) != common.AddressLength {
					v = fmt.Sprintf("adddresses in multisignature must be of length 20, currently %v", len(addrb))
					info = &v
					return
				}
				ab := [20]byte{}
				copy(ab[:], addrb)
				multiAddresses_mod = append(multiAddresses_mod, ab)
			}
		}
		// The policy's shape, with the node's words (account.PolicyShapeRefusal).
		if err := keyactions.PolicyRefusal(escrowDelay, int(numMulti), multiAddresses_mod); err != nil {
			v = "Policy: " + err.Error()
			info = &v
			return
		}

		txd := policyTxData(MainWallet.MainAddress, escrowDelay, uint8(numMulti), multiAddresses_mod)
		par := transactionsDefinition.TxParam{
			ChainID:     ChainID,
			Sender:      MainWallet.MainAddress,
			SendingTime: common.GetCurrentTimeStampInSecond(),
			Nonce:       int64(rand.Intn(0xffff)),
		}
		tx := transactionsDefinition.Transaction{
			TxData:    txd,
			TxParam:   par,
			Hash:      common.Hash{},
			Signature: common.Signature{},
			Height:    0,
			GasPrice:  keyactions.DefaultGasPrice,
			GasUsage:  0,
		}
		clientrpc.InRPC <- SignMessage([]byte("STAT"))
		var reply []byte
		reply = <-clientrpc.OutRPC
		sm := statistics.GetStatsManager()
		st := sm.Stats
		err = common.Unmarshal(reply, common.StatDBPrefix, &st)
		if err != nil {
			v = fmt.Sprint("Can not unmarshal statistics: ", err)
			info = &v
			return
		}
		tx.GasUsage = tx.GasUsageEstimate()
		tx.Height = st.Height
		err = tx.CalcHashAndSet()
		if err != nil {
			v = fmt.Sprint("can not generate hash transaction: ", err)
			info = &v
			return
		}
		if refusal := sendRefusalGUI(&tx, primary); refusal != "" {
			v = refusal
			info = &v
			return
		}
		v = submitSignedGUI(&tx, primary, "Policy sent. "+keyactions.PolicyMaturityNote+" "+keyactions.PolicyPooledTransferWarning)
		info = &v
	})
	widget.Layout().AddWidget(buttonChangePrimary)

	// The pending policy, with its maturity height, and its cancel.
	pendingLabel := widgets.NewQLabel2("Pending policy: press \"Show pending policy\"", nil, 0)
	pendingLabel.SetTextFormat(core.Qt__PlainText) // shows the node's ACCT reply
	pendingLabel.SetWordWrap(true)
	widget.Layout().AddWidget(pendingLabel)
	buttonShowPending := widgets.NewQPushButton2("Show pending policy", nil)
	buttonShowPending.ConnectClicked(func(bool) {
		if !MainWallet.Check() {
			pendingLabel.SetText("Load wallet first")
			return
		}
		var acc account.Account
		if err := acc.ReadReply(nodeCall(append([]byte("ACCT"), MainWallet.MainAddress.GetBytes()...))); err != nil {
			pendingLabel.SetText("The node did not answer with the account - try again")
			return
		}
		if txt := pendingPolicyText(acc); txt != "" {
			pendingLabel.SetText(txt)
			return
		}
		pendingLabel.SetText("No policy is pending.")
	})
	widget.Layout().AddWidget(buttonShowPending)
	buttonCancelPending := widgets.NewQPushButton2("Cancel pending policy", nil)
	buttonCancelPending.ConnectClicked(func(bool) {
		v := "Not sent"
		defer func() {
			widgets.QMessageBox_Information(nil, "Info", v, widgets.QMessageBox__Ok, widgets.QMessageBox__Ok)
		}()
		if !MainWallet.Check() {
			v = "Load wallet first"
			return
		}
		tx, p, err := policyCancelTransaction(MainWallet, nodeCall)
		if err != nil {
			v = "Not sent: " + err.Error()
			return
		}
		primary = primaryChb.IsChecked()
		if refusal := sendRefusalGUI(&tx, primary); refusal != "" {
			v = refusal
			return
		}
		v = submitSignedGUI(&tx, primary, fmt.Sprintf("Cancel sent: once it is in a block before block %d, the pending policy is gone.", p.TakesForceAt))
	})
	widget.Layout().AddWidget(buttonCancelPending)

	//delayEscrow2 := widgets.NewQLineEdit(nil)
	//delayEscrow2.SetPlaceholderText("Secondary account to set Escrow: set delay transaction in blocks number > 0 (default 0)")
	//widget.Layout().AddWidget(delayEscrow2)
	//numMulti2 := widgets.NewQLineEdit(nil)
	//numMulti2.SetPlaceholderText("Secondary account to set MultiSignature: set number of Approvals > 0 (default 0)")
	//widget.Layout().AddWidget(numMulti2)
	//addressesMulti2 := widgets.NewQLineEdit(nil)
	//addressesMulti2.SetPlaceholderText("Secondary account to set MultiSignature: set addresses seperated with comma , (default empty)")
	//widget.Layout().AddWidget(addressesMulti2)
	//buttonChangeSecondary := widgets.NewQPushButton2("Modify secondary account", nil)
	//buttonChangeSecondary.ConnectClicked(func(bool) {
	//	var info *string
	//	v := "Transaction sent"
	//	info = &v
	//	defer func(nfo *string) {
	//		widgets.QMessageBox_Information(nil, "Info", *nfo, widgets.QMessageBox__Ok, widgets.QMessageBox__Ok)
	//	}(info)
	//
	//	if !MainWallet.Check() {
	//		v = fmt.Sprint("Load wallet first")
	//		info = &v
	//		return
	//	}
	//
	//	pk := common.PubKey{}
	//	if pubkeyInclude.IsChecked() {
	//		if primaryChb.IsChecked() {
	//			pk = MainWallet.PublicKey
	//			primary = true
	//		} else {
	//			pk = MainWallet.PublicKey2
	//			primary = false
	//		}
	//	} else {
	//		if primaryChb.IsChecked() {
	//			primary = true
	//		} else {
	//			primary = false
	//		}
	//	}
	//
	//	escrowDelay, err := strconv.ParseInt(delayEscrow2.Text(), 10, 64)
	//	if err != nil {
	//		v = fmt.Sprint("cannot parse int from escrow delay %v", err.Error())
	//		info = &v
	//		return
	//	}
	//	if numMulti2.Text() == "" {
	//		numMulti2.SetText("0")
	//	}
	//	numMulti, err := strconv.ParseInt(numMulti2.Text(), 10, 64)
	//	if err != nil {
	//		v = fmt.Sprint("cannot parse int from num multi %v", err.Error())
	//		info = &v
	//		return
	//	}
	//	if numMulti > 255 || numMulti < 0 {
	//		v = fmt.Sprint("number of multisign approvals must be less than 256 and more or equal than 0, currently %v", numMulti)
	//		info = &v
	//		return
	//	}
	//
	//	multiAddresses := strings.Split(addressesMulti2.Text(), ",")
	//	multiAddresses_mod := [][common.AddressLength]byte{}
	//	if addressesMulti2.Text() != "" {
	//		for _, addr := range multiAddresses {
	//			addr = strings.Trim(addr, " ")
	//			addrb, err := hex.DecodeString(addr)
	//			if err != nil {
	//				v = fmt.Sprint(err.Error())
	//				info = &v
	//				return
	//			}
	//			if len(addrb) != common.AddressLength {
	//				v = fmt.Sprint("adddresses in multisignature must be of length 20, currently %v", len(addrb))
	//				info = &v
	//				return
	//			}
	//			ab := [20]byte{}
	//			copy(ab[:], addrb)
	//			multiAddresses_mod = append(multiAddresses_mod, ab)
	//		}
	//	}
	//	if len(multiAddresses_mod) < int(numMulti) {
	//		v = fmt.Sprint("number of adddresses in multisignature must be more or equal to %v, currently %v", numMulti, len(multiAddresses_mod))
	//		info = &v
	//		return
	//	}
	//
	//	txd := transactionsDefinition.TxData{
	//		Recipient:               MainWallet.MainAddress,
	//		Amount:                  int64(0),
	//		OptData:                 []byte{},
	//		Pubkey:                  pk,
	//		EscrowTransactionsDelay: escrowDelay,
	//		MultiSignNumber:         uint8(numMulti),
	//		MultiSignAddresses:      multiAddresses_mod,
	//	}
	//	par := transactionsDefinition.TxParam{
	//		ChainID:     ChainID,
	//		Sender:      MainWallet.MainAddress,
	//		SendingTime: common.GetCurrentTimeStampInSecond(),
	//		Nonce:       int64(rand.Intn(0xffff)),
	//	}
	//	tx := transactionsDefinition.Transaction{
	//		TxData:    txd,
	//		TxParam:   par,
	//		Hash:      common.Hash{},
	//		Signature: common.Signature{},
	//		Height:    0,
	//		GasPrice:  int64(rand.Intn(0x0000000f)),
	//		GasUsage:  0,
	//	}
	//	clientrpc.InRPC <- SignMessage([]byte("STAT"))
	//	var reply []byte
	//	reply = <-clientrpc.OutRPC
	//	sm := statistics.GetStatsManager()
	//	st := sm.Stats
	//	err = common.Unmarshal(reply, common.StatDBPrefix, &st)
	//	if err != nil {
	//		v = fmt.Sprint("Can not unmarshal statistics: ", err)
	//		info = &v
	//		return
	//	}
	//	tx.GasUsage = tx.GasUsageEstimate()
	//	tx.Height = st.Height
	//	err = tx.CalcHashAndSet()
	//	if err != nil {
	//		v = fmt.Sprint("can not generate hash transaction: ", err)
	//		info = &v
	//		return
	//	}
	//	err = tx.SignTx(MainWallet, primary)
	//	if err != nil {
	//		v = fmt.Sprint(err)
	//		info = &v
	//		return
	//	}
	//	msg, err := transactionServices.GenerateTransactionMsg([]transactionsDefinition.Transaction{tx}, []byte("tx"), [2]byte{'T', 'T'})
	//	if err != nil {
	//		v = fmt.Sprint(err)
	//		info = &v
	//		return
	//	}
	//	tmm := msg.GetBytes()
	//	clientrpc.InRPC <- SignMessage(append([]byte("TRAN"), tmm...))
	//	<-clientrpc.OutRPC
	//	v = string(reply)
	//	info = &v
	//})
	//widget.Layout().AddWidget(buttonChangeSecondary)
	return widget
}
