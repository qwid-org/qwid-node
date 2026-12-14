package qtwidgets

import (
	"encoding/hex"
	"fmt"
	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/cmd/saleBot/qwid"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/therecipe/qt/widgets"
	"strconv"
	"strings"
)

var codeData *widgets.QTextEdit
var numberLinesDetails = 2000
var textHistoryDetails string

func AddNewHistoryItemDetails(item string) string {
	if item == "" || item == "\n" {
		return ""
	}
	t := item + "\n"
	t += textHistoryDetails

	if strings.Count(t, "\n") > numberLinesDetails {
		tl := strings.Split(t, "\n")
		t = strings.Join(tl[:numberLinesDetails], "\n")
	}
	textHistoryDetails = t
	return textHistoryDetails
}

func AccountDetailsToString(acc account.Account) string {
	//clientrpc.InRPC <- []byte("STAT")
	//var reply []byte
	//reply = <-clientrpc.OutRPC
	//if string(reply) == "Timeout" {
	//	return string(reply)
	//}
	//st := statistics.MainStats{}
	//err := json.Unmarshal(reply, &st)
	//if err != nil {
	//	return fmt.Sprintln("Can not unmarshal statistics")
	//}
	conf := acc.GetBalanceConfirmedFloat()

	//stake := 0.0  // acc.GetStakeConfirmedFloat(st.Heights)

	txt := fmt.Sprintln("\n\nAccount:\n", acc.GetString())
	//txt += fmt.Sprintf("Holdings: %18.8f QWD\n", conf)
	txt += fmt.Sprintf("Balance: %18.8f QWD\n", conf)
	//txt += fmt.Sprintf("Transactions unconfirmed balance: %18.8f QWD\n", uncTx)
	//txt += fmt.Sprintf("Staked amount: %18.8f QWD\n", stake)
	//txt += fmt.Sprintf("Unconfirmed staked amount: %18.8f QWD\n", uncStake)
	//txt += fmt.Sprintf("\nStaking details:\n")
	//for k, v := range acc.StakingAddresses {
	//	if v == 0 {
	//		continue
	//	}
	//	ab, _ := hex.DecodeString(k)
	//	a := common.Address{}
	//	a.Init(ab[:])
	//	if n := common.NumericalDelegatedAccountAddress(a); n > 0 {
	//
	//		txt += fmt.Sprintf("Delegated Address: %v\n", a.GetHex())
	//		txt += fmt.Sprintf("Delegated Account Number: %v = %v\n", n, account.Int64toFloat64(v))
	//
	//	}
	//}
	//txt += "\n\n"
	textHistoryDetails = ""
	return AddNewHistoryItemDetails(txt)
}

func GetDetails(h string) string {

	var b []byte
	var err error
	if len(h) < 16 {
		height, err := strconv.Atoi(h)
		if err != nil {
			return "Cannot decode string. Is it really integer?"
		}
		b = common.GetByteInt64(int64(height))
	} else if a, aerr := common.ParseAddressAny(h); aerr == nil {
		// A lookup: the text form, 0x and bare hex all name the account.
		b = a[:]
	} else if t := strings.TrimSpace(h); strings.HasPrefix(strings.ToLower(t), "qwd") {
		return "Address: " + aerr.Error()
	} else {
		b, err = hex.DecodeString(t)
		if err != nil {
			return "Cannot decode string. Is it in hexadecimal format?"
		}
	}

	clientrpc.InRPC <- SignMessage(append([]byte("DETS"), b...))
	return detailsText(<-clientrpc.OutRPC)
}

// detailsText is what the details view shows for the node's DETS reply.
func detailsText(reply []byte) string {
	var err error
	if string(reply) == "TX" {
		return "Transaction not found"
	}
	if len(reply) <= 2 {
		return "reply from server is invalid"
	}
	switch string(reply[:2]) {
	case "TX":
		// "TX" + 1 byte length + location + the transaction.
		_, tx, err := qwid.ParseDETSTx(reply)
		if err != nil {
			return "Cannot read the node's reply: " + err.Error()
		}
		return "Location: " + string(reply[3:3+int(reply[2])]) + "\n" + tx.GetString()
	case "AC":
		acc := account.Account{
			Balance:               0,
			Address:               [20]byte{},
			TransactionDelay:      0,
			MultiSignNumber:       0,
			MultiSignAddresses:    make([][20]byte, 0),
			TransactionsSender:    make([]common.Hash, 0),
			TransactionsRecipient: make([]common.Hash, 0),
		}
		err = (&acc).ReadReply(reply[2:])
		if err != nil {
			logger.GetLogger().Println(err)
			return ""
		}
		return AccountDetailsToString(acc)
	case "BL":
		bb := blocks.Block{}
		bb, err = bb.GetFromBytes(reply[2:])
		if err != nil {
			logger.GetLogger().Println(err)
			return ""
		}
		return bb.GetString()
	default:

	}
	logger.GetLogger().Println("Can not unmarshal transaction")
	return string(reply)
}

func ShowDetailsPage() *widgets.QTabWidget {
	// create a regular widget
	// give it a QVBoxLayout
	// and make it the central widget of the window
	widget := widgets.NewQTabWidget(nil)
	widget.SetLayout(widgets.NewQVBoxLayout())

	hash := widgets.NewQLineEdit(nil)
	hash.SetPlaceholderText("Tx Hash/Address/Block Height")
	widget.Layout().AddWidget(hash)

	UpdateTextButton := widgets.NewQPushButton2("Get details", nil)
	UpdateTextButton.ConnectClicked(func(bool) {
		codeData.SetPlainText(GetDetails(hash.Text()))
	})
	widget.Layout().AddWidget(UpdateTextButton)
	codeData = widgets.NewQTextEdit(nil)
	//codeData.SetAcceptRichText(true)
	widget.Layout().AddWidget(codeData)

	return widget
}
