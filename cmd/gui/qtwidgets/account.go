package qtwidgets

import (
	"bytes"
	"fmt"
	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/keyactions"
	"github.com/qwid-org/qwid-node/logger"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/wallet"
	"github.com/therecipe/qt/core"
	"github.com/therecipe/qt/widgets"
	"strconv"
	"strings"
)

var StatsLabel *widgets.QLabel

// qtValsCache keeps the node's VALS reply one block interval: the account
// page refreshes more often and VALS walks every delegated account.
var qtValsCache = keyactions.NewReplyCache(keyactions.BlockInterval, keyactions.ValidVALS)
var MainWallet *wallet.Wallet

func UpdateAccountStats() {
	if (MainWallet == nil) || ((MainWallet != nil) && MainWallet.Check() == false) {
		return
	}
	clientrpc.InRPC <- SignMessage([]byte("STAT"))
	var reply []byte
	reply = <-clientrpc.OutRPC
	if bytes.Equal(reply, []byte("Timeout")) {
		return
	}
	sm := statistics.GetStatsManager()
	st := sm.Stats
	err := common.Unmarshal(reply, common.StatDBPrefix, &st)
	if err != nil {
		logger.GetLogger().Println("Can not unmarshal statistics")
		common.SetIsPaused(!common.IsPaused(), true)
		return
	}
	if st.Height == 0 {
		return
	}
	txt := fmt.Sprintln("Height:", st.Height)
	txt += fmt.Sprintln("Heights max:", st.HeightMax)
	txt += fmt.Sprintln("Time interval [sec.]:", st.TimeInterval)
	txt += fmt.Sprintln("Difficulty:", st.Difficulty)
	// No ticker: the feed carries a fixed price (oracles.FixedQWDUSDPrice),
	// because QWD is not traded anywhere yet. Labelling it QWD/USD would state a market price
	// that does not exist.
	txt += fmt.Sprintln("\nPrice Oracle:", st.PriceOracle)
	txt += fmt.Sprintln("Rand Oracle:", st.RandOracle)
	txt += fmt.Sprintln("\nNumber of transactions : ", st.Transactions, "/", st.TransactionsPending)
	txt += fmt.Sprintln("Size of transactions [kB] : ", st.TransactionsSize/1024, "/", st.TransactionsPendingSize/1024)
	txt += fmt.Sprintln("TPS:", st.Tps)
	if st.Syncing {
		txt += fmt.Sprintln("Syncing...")
	}
	if MainWallet.Check() == false {
		return
	}
	inb := append([]byte("ACCT"), MainWallet.MainAddress.GetBytes()...)
	clientrpc.InRPC <- SignMessage(inb)
	var re []byte
	var acc account.Account

	re = <-clientrpc.OutRPC
	if bytes.Equal(reply, []byte("Timeout")) {
		return
	}
	err = acc.ReadReply(re)
	if err != nil {
		logger.GetLogger().Println("cannot unmarshal account", err)
		common.SetIsPaused(!common.IsPaused(), true)
		return
	}
	conf := acc.GetBalanceConfirmedFloat()
	uncTx := 0.0

	stake := 0.0
	uncStake := 0.0

	rewards := 0.0
	uncRewards := 0.0
	locks := 0.0
	if MainWallet.Check() == false {
		return
	}
	// One ACCS call returns the stake across all delegated accounts at once;
	// VALS names each account's operator and a recorded change (stage 2C).
	inb = append([]byte("ACCS"), MainWallet.MainAddress.GetBytes()...)
	clientrpc.InRPC <- SignMessage(inb)
	re = <-clientrpc.OutRPC
	if string(re) == "Timeout" {
		return
	}
	ops, verr := keyactions.ParseVALS(qtValsCache.Get(func() []byte { return nodeCall([]byte("VALS")) }))
	if verr != nil {
		ops = nil
	}
	positions, err := keyactions.ReadStakePositions(re, MainWallet.MainAddress.ByteValue, st.Height, ops)
	if err != nil {
		AddNewHistoryItem("Invalid staking positions: " + err.Error())
		return
	}
	for _, p := range positions {
		txt += fmt.Sprintf("Delegated %d — %s\n", p.DelegatedAccount, keyactions.RewardsLine(p.Settled, p.Accrued))
		stake += account.Int64toFloat64(p.Staked)
		rewards += account.Int64toFloat64(p.Rewards)
		locks += account.Int64toFloat64(p.Locked)
	}

	txt += fmt.Sprintln("\n\nYour Address:", MainWallet.MainAddress.Text())
	txt += fmt.Sprintf("Your holdings: %18.8f QWD\n", conf+stake+rewards+uncTx+uncStake+uncRewards)
	txt += fmt.Sprintf("Confirmed balance: %18.8f QWD\n", conf)
	//txt += fmt.Sprintf("Transactions unconfirmed balance: %18.8f QWD\n", uncTx)
	txt += fmt.Sprintf("Staked amount: %18.8f QWD\n", stake)
	txt += fmt.Sprintf("Locked amount: %18.8f QWD\n", locks)
	//txt += fmt.Sprintf("Unconfirmed staked amount: %18.8f QWD\n", uncStake)
	txt += fmt.Sprintf("Rewards amount: %18.8f QWD\n", rewards)
	//txt += fmt.Sprintf("Unconfirmed rewards amount: %18.8f QWD\n", uncRewards)
	if pp := pendingPolicyText(acc); pp != "" {
		txt += "\n" + pp + "\n"
	}
	txt += fmt.Sprintf("\nStaking details:\n")
	txt += stakingDetailsText(positions)
	StatsLabel.SetText(txt)
	AddNewHistoryItem(txt)
	//lastSt = st
}

func ShowAccountPage() *widgets.QTabWidget {
	// create a regular widget
	// give it a QVBoxLayout
	// and make it the central widget of the window
	widget := widgets.NewQTabWidget(nil)
	widget.SetLayout(widgets.NewQVBoxLayout())

	ipLineEdit := widgets.NewQLineEdit(nil)
	ipLineEdit.SetText("")
	widget.Layout().AddWidget(ipLineEdit)

	miningCheckBox := widgets.NewQCheckBox(nil)
	miningCheckBox.SetText("Start mining")
	widget.Layout().AddWidget(miningCheckBox)
	miningCheckBox.ConnectClicked(func(bool) {
		miningCheckBox.SetEnabled(false)
		var info *string
		v := "No reply"
		info = &v
		defer func(nfo *string) {
			infoBox("Info", *nfo)
		}(info)
		ips := strings.Split(ipLineEdit.Text(), ".")
		if len(ips) != 4 {
			v = "Invalid IP address format"
			return
		}
		var ip [4]byte
		for i := 0; i < 4; i++ {
			num, err := strconv.Atoi(ips[i])
			if err != nil {
				v = fmt.Sprintf("Invalid IP address segment: %v", ips[i])
				return
			}
			ip[i] = byte(num)
		}
		v = startMining(ip)
		return
	})

	// create a line edit
	// with a custom placeholder text
	// and add it to the central widgets layout
	StatsLabel = widgets.NewQLabel2("Your holdings:", nil, widget.WindowType())
	StatsLabel.SetTextFormat(core.Qt__PlainText) // shows node replies
	widget.Layout().AddWidget(StatsLabel)

	return widget
}

func startMining(ip [4]byte) string {
	clientrpc.InRPC <- SignMessage(append([]byte("MINE"), ip[:]...))
	var reply []byte
	reply = <-clientrpc.OutRPC
	if string(reply) == "Timeout" {
		return "Timeout"
	}
	if len(reply) > 0 {
		return string(reply)
	}
	return "No reply"
}

// infoBox shows a dialog whose text may come from the node as plain text:
// QMessageBox's static helpers guess rich text from the string itself.
func infoBox(title, text string) {
	box := widgets.NewQMessageBox2(widgets.QMessageBox__Information, title, text, widgets.QMessageBox__Ok, nil, core.Qt__Dialog)
	box.SetTextFormat(core.Qt__PlainText)
	box.Exec()
	box.DeleteLater()
}
