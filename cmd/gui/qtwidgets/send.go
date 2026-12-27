package qtwidgets

import (
	"encoding/hex"
	"fmt"
	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/keyactions"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/services/transactionServices"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
	"github.com/therecipe/qt/widgets"
	"golang.org/x/exp/rand"
	"math"
	"strconv"
)

var SmartContractData *widgets.QTextEdit
var Recipient *widgets.QLineEdit
var Amount *widgets.QLineEdit
var LockedAmount *widgets.QLineEdit
var ReleasePerBlock *widgets.QLineEdit
var DelegatedAccountForLocking *widgets.QLineEdit
var hashMultiSigTx *widgets.QLineEdit
var hashTx *widgets.QLineEdit

func ShowSendPage() *widgets.QTabWidget {

	// create a regular widget
	// give it a QVBoxLayout
	// and make it the central widget of the window
	widget := widgets.NewQTabWidget(nil)
	widget.SetLayout(widgets.NewQVBoxLayout())

	// create a line edit
	// with a custom placeholder text
	// and add it to the central widgets layout
	Recipient = widgets.NewQLineEdit(nil)
	Recipient.SetPlaceholderText("Address")
	widget.Layout().AddWidget(Recipient)

	Amount = widgets.NewQLineEdit(nil)
	Amount.SetPlaceholderText("Amount")
	widget.Layout().AddWidget(Amount)

	LockedAmount = widgets.NewQLineEdit(nil)
	LockedAmount.SetPlaceholderText("Locked Amount")
	LockedAmount.SetText("0")
	widget.Layout().AddWidget(LockedAmount)

	ReleasePerBlock = widgets.NewQLineEdit(nil)
	ReleasePerBlock.SetPlaceholderText("Released amount per Block (required with a lock)")
	ReleasePerBlock.SetText("0")
	widget.Layout().AddWidget(ReleasePerBlock)
	// Stage 2C: no permanent locks; a lock into another address's stake
	// records its sender.
	lockNote := widgets.NewQLabel2(keyactions.LockBoundNote+"\n"+keyactions.ThirdPartyLockNote, nil, 0)
	lockNote.SetWordWrap(true)
	widget.Layout().AddWidget(lockNote)

	DelegatedAccountForLocking = widgets.NewQLineEdit(nil)
	DelegatedAccountForLocking.SetPlaceholderText("Delegated Account For Locking")
	DelegatedAccountForLocking.SetText("1")
	widget.Layout().AddWidget(DelegatedAccountForLocking)

	hashMultiSigTx = widgets.NewQLineEdit(nil)
	hashMultiSigTx.SetPlaceholderText("Hash transaction to multi signature confirmation")
	widget.Layout().AddWidget(hashMultiSigTx)

	SmartContractData = widgets.NewQTextEdit(nil)
	SmartContractData.SetPlaceholderText("Smart Contract Data")
	widget.Layout().AddWidget(SmartContractData)

	primaryChb := widgets.NewQCheckBox(nil)
	primaryChb.SetText("Use primary encryption")
	primaryChb.SetChecked(true)
	widget.Layout().AddWidget(primaryChb)
	// connect the clicked signal
	// and add it to the central widgets layout
	button := widgets.NewQPushButton2("Send", nil)
	button.ConnectClicked(func(bool) {
		var info *string
		v := "Transaction sent"
		info = &v
		defer func(nfo *string) {
			infoBox("Info", *nfo)
		}(info)

		if !MainWallet.Check() {
			v = fmt.Sprint("Load wallet first")
			info = &v
			return
		}
		ar := common.Address{}
		if len(Recipient.Text()) < 20 {
			i, err := strconv.Atoi(Recipient.Text())
			if err != nil || i > 255 {
				v = fmt.Sprint(err)
				info = &v
				return
			}
			ar = common.GetDelegatedAccountAddress(int16(i))
		} else {

			// An address is typed as qwd2… or as 0x and 40 hex digits; bare
			// hex has no checksum and is refused with what to write.
			bar, err := common.ParseAddressInput(Recipient.Text())
			if err != nil {
				v = "Recipient: " + err.Error()
				info = &v
				return
			}
			err = ar.Init(bar[:])
			if err != nil {
				v = fmt.Sprint(err)
				info = &v
				return
			}
		}
		af, err := strconv.ParseFloat(Amount.Text(), 64)
		if err != nil {
			v = fmt.Sprint(err)
			info = &v
			return
		}
		if af < 0 {
			v = fmt.Sprint("Send Amount cannot be negative")
			info = &v
			return
		}
		am := int64(af * math.Pow10(int(common.Decimals)))
		if float64(am) != af*math.Pow10(int(common.Decimals)) {
			v = fmt.Sprint("Precision for amount needs to be not larger than", common.Decimals, " digits")
			info = &v
			return
		}

		laf, err := strconv.ParseFloat(LockedAmount.Text(), 64)
		if err != nil {
			v = fmt.Sprint(err)
			info = &v
			return
		}
		if laf < 0 {
			v = fmt.Sprint("Locked Amount cannot be negative")
			info = &v
			return
		}
		if laf > af {
			v = fmt.Sprint("Locked Amount cannot be larger than Amount")
			info = &v
			return
		}
		lam := int64(laf * math.Pow10(int(common.Decimals)))
		if float64(lam) != laf*math.Pow10(int(common.Decimals)) {
			v = fmt.Sprint("Precision for locked amount needs to be not larger than", common.Decimals, " digits")
			info = &v
			return
		}

		rlaf, err := strconv.ParseFloat(ReleasePerBlock.Text(), 64)
		if err != nil {
			v = fmt.Sprint(err)
			info = &v
			return
		}
		if rlaf < 0 {
			v = fmt.Sprint("Release per block of locked amount cannot be negative")
			info = &v
			return
		}
		if rlaf > laf {
			v = fmt.Sprint("Released per block cannot be larger than locked Amount")
			info = &v
			return
		}
		rlam := int64(rlaf * math.Pow10(int(common.Decimals)))
		if float64(rlam) != rlaf*math.Pow10(int(common.Decimals)) {
			v = fmt.Sprint("Precision for release per block needs to be not larger than", common.Decimals, " digits")
			info = &v
			return
		}
		// Stage 2C: a lock releases in full within MaxLockBlocks.
		if err := transactionsDefinition.LockScheduleRefusal(lam, rlam); err != nil {
			v = fmt.Sprint(err)
			info = &v
			return
		}

		lar := common.Address{}
		if len(DelegatedAccountForLocking.Text()) < 20 {
			i, err := strconv.Atoi(DelegatedAccountForLocking.Text())
			if err != nil || i > 255 {
				v = fmt.Sprint(err)
				info = &v
				return
			}
			lar = common.GetDelegatedAccountAddress(int16(i))
		} else {

			bar, err := common.ParseAddressInput(DelegatedAccountForLocking.Text())
			if err != nil {
				v = "Delegated account for locking: a number, or " + err.Error()
				info = &v
				return
			}
			err = lar.Init(bar[:])
			if err != nil {
				v = fmt.Sprint(err)
				info = &v
				return
			}
		}

		hashms := common.Hash{}
		if hashMultiSigTx.Text() != "" {
			har, err := hex.DecodeString(hashMultiSigTx.Text())
			if err != nil {
				v = fmt.Sprint(err)
				info = &v
				return
			}
			if len(har) != common.HashLength {
				v = fmt.Sprint("hash should be 32 bytes, so 64 letters in Hex format")
				info = &v
				return
			}
			hashms.Set(har)
			if err := keyactions.ApprovalRefusal(ar, lam); err != nil {
				v = fmt.Sprint("Multisig: ", err)
				info = &v
				return
			}
		}
		optData := SmartContractData.ToPlainText()

		scData := []byte{}
		if len(optData) > 0 {
			scData, err = hex.DecodeString(optData)
			if err != nil {
				scData = []byte{}
			}
		}

		// A key travels only in a registration (KEYS-09), sent with the
		// "Register key" button below: a transfer carries none.
		pk := common.PubKey{}
		primary = primaryChb.IsChecked()

		txd := transactionsDefinition.TxData{
			Recipient:                  ar,
			Amount:                     am,
			OptData:                    scData,
			Pubkey:                     pk,
			LockedAmount:               lam,
			ReleasePerBlock:            rlam,
			DelegatedAccountForLocking: lar,
		}
		if err := clientrpc.EnsureChainTag(); err != nil {
			v = err.Error()
			info = &v
			return
		}
		par := transactionsDefinition.TxParam{
			ChainID:     common.GetChainID(),
			Sender:      MainWallet.MainAddress,
			SendingTime: common.GetCurrentTimeStampInSecond(),
			Nonce:       int64(rand.Intn(0xffff)),
		}
		if len(hashms.GetHex()) > 0 {
			par.MultiSignTx = hashms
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
		// An escrow or multisig sender pays for the pool slot (F-POOL-01).
		clientrpc.InRPC <- SignMessage(append([]byte("ACCT"), tx.TxParam.Sender.GetBytes()...))
		if err := transactionsDefinition.ApplyHoldFeeFromAccount(&tx, <-clientrpc.OutRPC); err != nil {
			v = fmt.Sprint(err)
			info = &v
			return
		}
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
		err = signTxForNode(&tx, primary)
		if err != nil {
			v = fmt.Sprint(err)
			info = &v
			return
		}
		msg, err := transactionServices.GenerateTransactionMsg([]transactionsDefinition.Transaction{tx}, []byte("tx"), [2]byte{'T', 'T'})
		if err != nil {
			v = fmt.Sprint(err)
			info = &v
			return
		}
		tmm := msg.GetBytes()
		clientrpc.InRPC <- SignMessage(append([]byte("TRAN"), tmm...))
		// The node's answer as is: its refusal names the rule (stage 2C).
		if err := clientrpc.TransactionAccepted(<-clientrpc.OutRPC); err != nil {
			v, _ = keyactions.SubmitFailure(err) // whether sending again is safe (COORD-04)
			info = &v
			return
		}
		v = "Tx Hash: " + tx.Hash.GetHex()
		info = &v
	})
	widget.Layout().AddWidget(button)

	// "Register key": the one way to add a key (KEYS-09) - the account's
	// opening while it has none, otherwise the committed spare's own
	// registration or a vouched registration of the wallet's key the chain
	// does not hold (keyactions, registerKeyTransaction).
	buttonRegister := widgets.NewQPushButton2("Register key", nil)
	buttonRegister.ConnectClicked(func(bool) { sendKeyActionGUI(registerKeyTransaction) })
	widget.Layout().AddWidget(buttonRegister)
	// "Set recovery commitment": an opened account of a phrase wallet whose
	// opening carried no recovery commitment (escrow/multisig account, or
	// opened by a paused scheme's key).
	buttonRecovery := widgets.NewQPushButton2("Set recovery commitment", nil)
	buttonRecovery.ConnectClicked(func(bool) { sendKeyActionGUI(recoveryCommitmentTransaction) })
	widget.Layout().AddWidget(buttonRecovery)

	hashTx = widgets.NewQLineEdit(nil)
	hashTx.SetPlaceholderText("Hash transaction to cancel")
	widget.Layout().AddWidget(hashTx)

	buttonCancel := widgets.NewQPushButton2("Cancel tx with Hash", nil)
	buttonCancel.ConnectClicked(func(bool) {
		v := "Not sent"
		defer func() {
			infoBox("Info", v)
		}()
		if !MainWallet.Check() {
			v = "Load wallet first"
			return
		}
		tx, reply, err := cancelTransaction(MainWallet, nodeCall, hashTx.Text())
		if err != nil {
			v = "Not sent: " + err.Error()
			return
		}
		if tx == nil {
			v = reply
			return
		}
		// The live scheme may have changed since the wallet was loaded.
		if _, _, err := SetCurrentEncryptions(); err != nil {
			v = fmt.Sprint("Cannot read the chain's signature schemes: ", err)
			return
		}
		primary := !common.IsPaused()
		if refusal := sendRefusalGUI(tx, primary); refusal != "" {
			v = refusal
			return
		}
		fee, err := tx.CalcFee()
		if err != nil {
			v = "Not sent: " + err.Error()
			return
		}
		v = submitSignedGUI(tx, primary, fmt.Sprintf("Cancellation sent, fee %.8f QWD. The payment is taken back once the cancellation "+
			"is in a block, if its delay has not ended before.", account.Int64toFloat64(fee)))
	})
	widget.Layout().AddWidget(buttonCancel)

	return widget
}

// sendKeyActionGUI builds a key transaction with build, signs it in the slot
// its plan names, submits it and reports the outcome in a dialog.
func sendKeyActionGUI(build func(*wallet.Wallet, func([]byte) []byte, bool, bool) (keyactions.Action, transactionsDefinition.Transaction, error)) {
	v := "Not sent"
	defer func() {
		infoBox("Info", v)
	}()
	if MainWallet == nil || (!MainWallet.Check() && !MainWallet.Check2()) {
		v = "Load wallet first"
		return
	}
	if _, _, err := SetCurrentEncryptions(); err != nil {
		v = fmt.Sprint("Cannot read the chain's signature schemes: ", err)
		return
	}
	act, tx, err := build(MainWallet, nodeCall, common.IsPaused(), common.IsPaused2())
	if err != nil {
		v = "Not sent: " + err.Error()
		return
	}
	if err := signTxForNode(&tx, act.SignPrimary); err != nil {
		v = fmt.Sprint(err)
		return
	}
	msg, err := transactionServices.GenerateTransactionMsg([]transactionsDefinition.Transaction{tx}, []byte("tx"), [2]byte{'T', 'T'})
	if err != nil {
		v = fmt.Sprint(err)
		return
	}
	if err := clientrpc.TransactionAccepted(nodeCall(append([]byte("TRAN"), msg.GetBytes()...))); err != nil {
		v, _ = keyactions.SubmitFailure(err) // whether sending again is safe (COORD-04)
		return
	}
	v = act.Note + "\nRecipient: " + act.Recipient.GetHex() + "\nTx Hash: " + tx.Hash.GetHex()
}
