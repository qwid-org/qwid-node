package qtwidgets

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/stateDB"
	"github.com/qwid-org/qwid-node/keyactions"
	"github.com/qwid-org/qwid-node/logger"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/services/transactionServices"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/therecipe/qt/core"
	"github.com/therecipe/qt/widgets"
	"golang.org/x/exp/rand"
	"math"
	"strconv"
	"strings"
)

var AmountLabelData *widgets.QPlainTextEdit
var PoolsSizeLabel *widgets.QPlainTextEdit
var TokenList = map[string]stateDB.TokenInfo{}
var poolTokensButton *widgets.QPushButton
var amountQAD *widgets.QLineEdit
var amountTokens *widgets.QLineEdit
var priceToken *widgets.QLineEdit
var poolPriceToken *widgets.QLineEdit
var humanReadable, price, priceBid, priceAsk float64
var symbol string
var poolCoin, poolToken float64
var removePoolButton *widgets.QRadioButton

var buyButton *widgets.QPushButton
var sellButton *widgets.QPushButton
var coinAddr = common.Address{}
var tradeButton *widgets.QRadioButton
var primary bool

//var PriceTokenSeries *charts.QLineSeries

//var ChartView *charts.QChartView

func ShowDexPage() *widgets.QTabWidget {

	// create a regular widget
	// give it a QVBoxLayout
	// and make it the central widget of the window
	widget := widgets.NewQTabWidget(nil)
	widget.SetLayout(widgets.NewQVBoxLayout())
	primaryChb := widgets.NewQCheckBox(nil)
	primaryChb.SetText("Use primary encryption")
	primaryChb.SetChecked(true)
	widget.Layout().AddWidget(primaryChb)
	//ChartView = charts.NewQChartView(nil)
	//
	//ChartView.SetRenderHint(gui.QPainter__Antialiasing, true)
	//widget.Layout().AddWidget(ChartView)

	//PriceTokenSeries = charts.NewQLineSeries(nil)
	//PriceTokenSeries.SetName(fmt.Sprintf("Prices of Token in time"))

	// create a line edit
	// with a custom placeholder text
	// and add it to the central widgets layout
	tokens := widgets.NewQComboBox(nil)
	tokens.ConnectEnterEvent(func(event *core.QEvent) {
		if event.IsAccepted() {
			if !MainWallet.Check() {
				return
			}
			item := tokens.CurrentText()
			if item != "" {
				coin := strings.Split(item, ":")
				if len(coin) < 1 {
					return
				}
				coinAddr.Init(common.Hex2Bytes(coin[0]))
				addr := common.Address{}
				addr.Init(MainWallet.MainAddress.GetBytes())
				GetAllTokensAccountInfo(addr, coinAddr)
				GetAllPoolsInfo()
				//PlotPrices(symbol)
				buyButton.SetText(fmt.Sprintf("BUY %s", symbol))
				sellButton.SetText(fmt.Sprintf("SELL %s", symbol))
			}

		}
	})
	widget.Layout().AddWidget(tokens)
	updateTokensButton := widgets.NewQPushButton2("Update Tokens list", nil)
	updateTokensButton.ConnectClicked(func(bool) {
		ts := GetAllTokens()
		if len(ts) > 0 {
			TokenList = ts
			ls := []string{}
			for addr, ti := range ts {
				ls = append(ls, addr+":"+ti.Name)
			}
			tokens.Clear()
			tokens.AddItems(ls)
			tokens.SetAcceptDrops(true)
		}
	})
	widget.Layout().AddWidget(updateTokensButton)

	addPoolButton := widgets.NewQRadioButton2("Add liquidity", nil)

	addPoolButton.SetToolTip(keyactions.AddLiquidityNote + ". " + keyactions.FirstDepositNote)
	widget.Layout().AddWidget(addPoolButton)
	addPoolButton.ConnectClicked(func(bool) {
		poolTokensButton.SetText("Add liquidity to Pool")
		amountTokens.SetPlaceholderText("Maximum token amount")
		amountQAD.SetPlaceholderText("Maximum QWD amount")
		amountTokens.SetEnabled(true)
		amountQAD.SetEnabled(true)
		qad := amountQAD.Text()
		if qad != "" {
			amount := amountTokens.Text()
			if amount != "" {
				g, _ := strconv.ParseFloat(qad, 64)
				t, _ := strconv.ParseFloat(amount, 64)

				price = common.RoundToken(g/t, int(common.Decimals+TokenList[coinAddr.GetHex()].Decimals))
				priceToken.SetText(fmt.Sprintf("Pool price %s/QWD = %f", symbol, price))
				if poolCoin > 0 {
					priceBid = common.CalcNewDEXPrice(0, poolToken, poolCoin)
					poolPriceToken.SetText(fmt.Sprintf("My Price %s/QWD = %f", symbol, priceBid))
				}

			}
		}
	})
	removePoolButton = widgets.NewQRadioButton2("Withdraw pool shares", nil)
	widget.Layout().AddWidget(removePoolButton)
	removePoolButton.ConnectClicked(func(bool) {
		poolTokensButton.SetText("Withdraw shares")
		amountTokens.SetEnabled(true)
		amountTokens.SetPlaceholderText("Whole shares or a percentage, e.g. 25%")
		amountQAD.SetEnabled(false)
	})
	tradeButton = widgets.NewQRadioButton2("BUY/SELL", nil)
	widget.Layout().AddWidget(tradeButton)
	tradeButton.ConnectClicked(func(bool) {
		amountTokens.SetPlaceholderText("Token amount to trade")
		amountTokens.SetEnabled(true)
		amountQAD.SetEnabled(false)
		amount := amountTokens.Text()
		if amount != "" {
			t, _ := strconv.ParseFloat(amount, 64)
			g := common.RoundCoin(poolCoin / poolToken * t)
			amountQAD.SetText(fmt.Sprintf("%f", g))

			g *= -1
			price = common.RoundCoin(math.Abs(g / t))
			priceToken.SetText(fmt.Sprintf("Pool price %s/QWD = %f", symbol, price))
			if poolCoin > 0 {
				priceBid = common.CalcNewDEXPrice(-t, poolToken, poolCoin)
				priceAsk = common.CalcNewDEXPrice(t, poolToken, poolCoin)
				poolPriceToken.SetText(fmt.Sprintf("My Price %s/QWD = %f/%f", symbol, priceAsk, priceBid))
			}

		}
	})

	addPoolButton.SetChecked(true)

	amountTokens = widgets.NewQLineEdit(nil)
	amountTokens.SetPlaceholderText("Amount of token")
	widget.Layout().AddWidget(amountTokens)
	amountTokens.ConnectTextChanged(func(amount string) {
		if amount != "" {
			QWD := amountQAD.Text()
			if QWD != "" {
				g, _ := strconv.ParseFloat(QWD, 64)
				t, _ := strconv.ParseFloat(amount, 64)
				if tradeButton.IsChecked() {
					g *= -1
				}

				price = common.RoundCoin(math.Abs(g / t))
				priceToken.SetText(fmt.Sprintf("Pool price %s/QWD = %f", symbol, price))
				if poolCoin > 0 {
					priceBid = common.CalcNewDEXPrice(0, poolToken, poolCoin)
					priceAsk = common.CalcNewDEXPrice(0, poolToken, poolCoin)
					poolPriceToken.SetText(fmt.Sprintf("My Price %s/QWD = %f/%f", symbol, priceAsk, priceBid))
				}

			}
		}
	})

	amountQAD = widgets.NewQLineEdit(nil)
	amountQAD.SetPlaceholderText("Amount of QWD")
	widget.Layout().AddWidget(amountQAD)
	amountQAD.ConnectTextChanged(func(QWD string) {
		if QWD != "" {
			amount := amountTokens.Text()
			if amount != "" {
				g, _ := strconv.ParseFloat(QWD, 64)
				t, _ := strconv.ParseFloat(amount, 64)
				if tradeButton.IsChecked() {
					g *= -1
				}

				price = common.RoundCoin(math.Abs(g / t))
				priceToken.SetText(fmt.Sprintf("Pool price %s/QWD = %f", symbol, price))
				if poolCoin > 0 {
					priceBid = common.CalcNewDEXPrice(0, poolToken, poolCoin)
					priceAsk = common.CalcNewDEXPrice(0, poolToken, poolCoin)
					poolPriceToken.SetText(fmt.Sprintf("My Price %s/QWD = %f/%f", symbol, priceAsk, priceBid))
				}

			}
		}
	})
	priceToken = widgets.NewQLineEdit(nil)
	priceToken.SetPlaceholderText("Price of token in QWD")
	priceToken.SetEnabled(false)
	widget.Layout().AddWidget(priceToken)

	poolPriceToken = widgets.NewQLineEdit(nil)
	poolPriceToken.SetPlaceholderText("Price of token you get in QWD")
	widget.Layout().AddWidget(poolPriceToken)

	poolTokensButton = widgets.NewQPushButton2("Add liquidity to Pool", nil)

	poolPriceToken.SetEnabled(false)
	poolTokensButton.SetStyleSheet("background-color : yellow")
	poolTokensButton.ConnectClicked(func(bool) {

		item := tokens.CurrentText()
		if item != "" {
			coin := strings.Split(item, ":")
			if len(coin) < 1 {
				return
			}
			coinAddr := common.Address{}
			coinAddr.Init(common.Hex2Bytes(coin[0]))
			sender := common.Address{}
			sender.Init(append([]byte{0}, MainWallet.MainAddress.GetBytes()...))
			MakeTransaction(sender, coinAddr, primaryChb.IsChecked())
		}
	})
	widget.Layout().AddWidget(poolTokensButton)

	//groupTradePrice := widgets.NewQGroupBox(nil)
	//layoutPrice := widgets.NewQHBoxLayout()
	//widget.Layout().AddWidget(groupTradePrice)
	//
	//tradePrice := widgets.NewQLineEdit(nil)
	//tradePrice.SetPlaceholderText("Set price")
	//widget.Layout().AddWidget(tradePrice)

	//tradeAmount := widgets.NewQLineEdit(nil)
	//tradeAmount.SetPlaceholderText("Amount of token")
	//widget.Layout().AddWidget(tradeAmount)

	groupTrade := widgets.NewQGroupBox(nil)
	layout := widgets.NewQHBoxLayout()
	widget.Layout().AddWidget(groupTrade)

	buyButton = widgets.NewQPushButton2(fmt.Sprintf("BUY %s", symbol), nil)
	buyButton.SetStyleSheet("background-color : green")
	buyButton.ConnectClicked(func(bool) {

		item := tokens.CurrentText()
		if item != "" {
			coin := strings.Split(item, ":")
			if len(coin) < 1 {
				return
			}
			coinAddr := common.Address{}
			coinAddr.Init(common.Hex2Bytes(coin[0]))
			sender := common.Address{}
			sender.Init(append([]byte{0}, MainWallet.MainAddress.GetBytes()...))
			MakeTrade(sender, coinAddr, true, primaryChb.IsChecked())
		}

	})

	sellButton = widgets.NewQPushButton2(fmt.Sprintf("SELL %s", symbol), nil)
	sellButton.SetStyleSheet("background-color : red")
	sellButton.ConnectClicked(func(bool) {
		item := tokens.CurrentText()
		if item != "" {
			coin := strings.Split(item, ":")
			if len(coin) < 1 {
				return
			}
			coinAddr := common.Address{}
			coinAddr.Init(common.Hex2Bytes(coin[0]))
			sender := common.Address{}
			sender.Init(append([]byte{0}, MainWallet.MainAddress.GetBytes()...))
			MakeTrade(sender, coinAddr, false, primaryChb.IsChecked())
		}
	})
	layout.AddWidget(buyButton, 1, 0)
	layout.AddWidget(sellButton, 1, 0)
	groupTrade.SetLayout(layout)

	AmountLabelData = widgets.NewQPlainTextEdit(nil)

	widget.Layout().AddWidget(AmountLabelData)

	PoolsSizeLabel = widgets.NewQPlainTextEdit(nil)
	PoolsSizeLabel.SetLineWidth(1000)
	PoolsSizeLabel.SetWordWrapMode(0)
	widget.Layout().AddWidget(PoolsSizeLabel)

	return widget
}

func GetAllTokens() map[string]stateDB.TokenInfo {
	reply, err := transactionsDefinition.WalkLTKN(func(p []byte) []byte {
		clientrpc.InRPC <- SignMessage(append([]byte("LTKN"), p...))
		return <-clientrpc.OutRPC
	})
	if err != nil {
		logger.GetLogger().Println("Can not read list of tokens", err)
		return map[string]stateDB.TokenInfo{}
	}
	ts := map[string]stateDB.TokenInfo{}
	if len(reply) > 0 {
		err := json.Unmarshal(reply, &ts)
		if err != nil {
			logger.GetLogger().Println("Can not unmarshal list of tokens", err)
			return map[string]stateDB.TokenInfo{}
		}
		return ts
	}
	return map[string]stateDB.TokenInfo{}
}

// GetBalance is addr's balance of token coin. An error says the balance is
// unknown - the node refused the view as busy (WEB-05), timed out or failed -
// never that it is 0.
func GetBalance(addr common.Address, coin common.Address) (int64, error) {

	m := []byte("GTBL")
	m = append(m, addr.GetBytes()...)
	m = append(m, coin.GetBytes()...)
	clientrpc.InRPC <- SignMessage(m)
	var reply []byte
	reply = <-clientrpc.OutRPC
	switch {
	case string(reply) == common.RPCViewBusyReply:
		return 0, errors.New(common.RPCViewBusyReply)
	case len(reply) == 32:
		return common.GetInt64FromSCByte(reply), nil
	case string(reply) == "Timeout":
		return 0, errors.New("the node did not answer")
	}
	return 0, errors.New("token balance unavailable")
}

func GetAccountDex(coin common.Address) (account.DexView, error) {
	m := append([]byte("ADEX"), coin.GetBytes()...)
	if MainWallet.Check() {
		m = append(m, MainWallet.MainAddress.GetBytes()...)
	}
	clientrpc.InRPC <- SignMessage(m)
	v, err := account.DecodeDexView(<-clientrpc.OutRPC)
	if err != nil {
		widgets.QMessageBox_Information(nil, "DEX pool", err.Error(), widgets.QMessageBox__Ok, widgets.QMessageBox__Ok)
	}
	return v, err
}

func GetAccount(a common.Address) (account.Account, error) {
	inb := append([]byte("ACCT"), a.GetBytes()...)
	clientrpc.InRPC <- SignMessage(inb)
	var re, reply []byte
	var acc account.Account

	re = <-clientrpc.OutRPC
	if string(reply) == "Timeout" {
		return account.Account{}, fmt.Errorf("timeout")
	}
	err = acc.ReadReply(re)
	if err != nil {
		logger.GetLogger().Println("cannot unmarshal account", err)
		return account.Account{}, err
	}
	return acc, nil
}

func GetAllPoolsInfo() string {
	txt := "Pools sizes:\n"
	ti := GetAllTokens()
	for addr, info := range ti {
		a := common.Address{}
		a.Init(common.Hex2Bytes(addr))
		accDex, err := GetAccountDex(a)
		if err != nil {
			txt += fmt.Sprintf("%s: %v\n", addr, err)
			continue
		}

		tokenPoolFloat := account.Int64toFloat64ByDecimals(accDex.TokenPool, info.Decimals)
		coinPoolFloat := account.Int64toFloat64ByDecimals(accDex.CoinPool, common.Decimals)
		symb := strings.Trim(info.Symbols, string(byte(0)))

		txt += fmt.Sprintln(addr, " = ", tokenPoolFloat, " ", symb)
		txt += fmt.Sprintln("Users provided liquidity into pool: ", coinPoolFloat, " QWD")
		if tokenPoolFloat > 0 {
			price = common.RoundCoin(coinPoolFloat / tokenPoolFloat)
		}
		txt += fmt.Sprintf("Pool price %s/QWD = %f", symb, price)
		if bytes.Equal(a.GetBytes(), coinAddr.GetBytes()) {
			poolCoin = coinPoolFloat
			poolToken = tokenPoolFloat
		}

		//price for chart
		//PriceTokenSeries.Append(float64(time.Now().UTC().Unix()), price)
	}

	//logger.GetLogger().Println(PriceTokenSeries)
	PoolsSizeLabel.SetPlainText(txt)
	return txt
}

func GetAllTokensAccountInfo(a common.Address, symbolAddr common.Address) string {
	txt := "My Address:\n" + a.GetHex() + "\n\nMy Holding:\n"
	myacc, _ := GetAccount(a)
	myBal := myacc.GetBalanceConfirmedFloat()
	txt += fmt.Sprintln(myBal, " QWD\n\nTokens:")
	ti := GetAllTokens()
	for addr, info := range ti {

		coinAddr := common.Address{}
		coinAddr.Init(common.Hex2Bytes(addr[:]))
		if bytes.Equal(coinAddr.GetBytes(), symbolAddr.GetBytes()) {
			symbol = strings.Trim(info.Symbols, string(byte(0)))
		}
		symb := strings.Trim(info.Symbols, string(byte(0)))
		balCoin, err := GetBalance(a, coinAddr)
		if err != nil {
			txt += fmt.Sprintln(addr, " = ", err, " ", symb)
			continue
		}
		humanReadable := account.Int64toFloat64ByDecimals(balCoin, info.Decimals)
		tmptxt := fmt.Sprintln(addr, " = ", humanReadable, " ", symb)
		txt += tmptxt
	}
	txt += "\nMy Tokens in Pools:\n"

	for addr, info := range ti {
		a := common.Address{}
		a.Init(common.Hex2Bytes(addr))
		accDex, err := GetAccountDex(a)
		if err != nil {
			txt += fmt.Sprintf("%s: %v\n", addr, err)
			continue
		}
		symb := strings.Trim(info.Symbols, string(byte(0)))

		if accDex.ProviderShares > 0 {
			txt += keyactions.PoolShareLine(accDex.ProviderShares, accDex.TotalShares, accDex.ProviderCoin, accDex.ProviderToken, symb, info.Decimals) + "\n"
		}
	}
	AmountLabelData.SetPlainText(txt)
	return txt
}

func MakeTransaction(sender, coinAddr common.Address, primary bool) {
	//balance := GetBalance(sender, coinAddr)
	//myAcc, _ := GetAccount(sender)
	ti, ok := TokenList[coinAddr.GetHex()]
	if ok {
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
		var am, QADam int64
		var err error
		operation := 2
		if removePoolButton.IsChecked() {
			operation = 5
			input := strings.TrimSpace(amountTokens.Text())
			if strings.HasSuffix(input, "%") {
				var pct int64
				pct, err = strconv.ParseInt(strings.TrimSuffix(input, "%"), 10, 64)
				if err != nil || pct <= 0 || pct > 100 {
					*info = "Enter a percentage from 1 to 100"
					return
				}
				view, readErr := GetAccountDex(coinAddr)
				if readErr != nil {
					*info = readErr.Error()
					return
				}
				am = (view.ProviderShares/100)*pct + (view.ProviderShares%100)*pct/100
			} else {
				am, err = strconv.ParseInt(input, 10, 64)
			}
		} else {
			var af, qwd float64
			af, err = strconv.ParseFloat(amountTokens.Text(), 64)
			if err == nil {
				am, err = common.ToBaseUnitsChecked(af, ti.Decimals)
			}
			if err == nil {
				qwd, err = strconv.ParseFloat(amountQAD.Text(), 64)
			}
			if err == nil {
				QADam, err = common.CoinToBaseUnitsChecked(qwd)
			}
		}
		if err != nil || am <= 0 || (operation == 2 && QADam <= 0) {
			*info = "Enter positive amounts in the indicated units"
			return
		}
		//if -QADam > myAcc.GetBalance() {
		//	v = fmt.Sprint("Not enough QWD balance at account")
		//	info = &v
		//	return
		//}
		//if float64(balance)+af < 0 {
		//	v = fmt.Sprint("Not enough balance at account")
		//	info = &v
		//	return
		//}
		ar := common.GetDelegatedAccountAddress(int16(512 + operation))
		txd := transactionsDefinition.TxData{
			Recipient:                  ar,
			Amount:                     QADam,
			OptData:                    common.GetByteInt64(am),
			Pubkey:                     common.PubKey{},
			LockedAmount:               int64(0),
			ReleasePerBlock:            int64(0),
			DelegatedAccountForLocking: common.GetDelegatedAccountAddress(1),
		}

		par := transactionsDefinition.TxParam{
			ChainID:     ChainID,
			Sender:      sender,
			SendingTime: common.GetCurrentTimeStampInSecond(),
			Nonce:       int64(rand.Intn(0xffff)),
		}
		tx := transactionsDefinition.Transaction{
			TxData:          txd,
			TxParam:         par,
			Hash:            common.Hash{},
			Signature:       common.Signature{},
			Height:          0,
			GasPrice:        keyactions.DefaultGasPrice,
			GasUsage:        0,
			ContractAddress: coinAddr,
			OutputLogs:      nil,
		}
		clientrpc.InRPC <- SignMessage([]byte("STAT"))
		var reply []byte
		reply = <-clientrpc.OutRPC
		sm := statistics.GetStatsManager()
		st := sm.Stats
		err = common.Unmarshal(reply, common.StatDBPrefix, &st)
		if err != nil {
			v = fmt.Sprint("Can not unmarshal statistics", err)
			info = &v
			return
		}
		tx.Height = st.Height
		tx.GasUsage = tx.GasUsageEstimate()
		err = tx.CalcHashAndSet()
		if err != nil {
			v = fmt.Sprint("Can not calculate hash", err)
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
		<-clientrpc.OutRPC
		v = string(reply)
		info = &v

	}
}

func MakeTrade(sender, coinAddr common.Address, isBuy bool, primary bool) {
	balance, balanceErr := GetBalance(sender, coinAddr)
	ti, ok := TokenList[coinAddr.GetHex()]
	if ok {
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
		af, err := strconv.ParseFloat(amountTokens.Text(), 64)
		if err != nil {
			v = fmt.Sprint(err)
			info = &v
			return
		}
		am := int64(af * math.Pow10(int(ti.Decimals)))
		if float64(am) != af*math.Pow10(int(ti.Decimals)) {
			v = fmt.Sprint("Precision needs to be not larger than", ti.Decimals, " digits")
			info = &v
			return
		}
		var operation int
		operation = 3
		if !isBuy {
			operation = 4
		}
		if af < 0 && balanceErr != nil {
			v = fmt.Sprint("Cannot read the token balance: ", balanceErr)
			info = &v
			return
		}
		if -af > float64(balance) {
			v = fmt.Sprint("Not enough balance at account")
			info = &v
			return
		}
		ar := common.GetDelegatedAccountAddress(int16(512 + operation))
		txd := transactionsDefinition.TxData{
			Recipient:                  ar,
			Amount:                     am,
			OptData:                    common.GetByteInt64(am),
			Pubkey:                     common.PubKey{},
			LockedAmount:               0,
			ReleasePerBlock:            0,
			DelegatedAccountForLocking: common.GetDelegatedAccountAddress(1),
		}

		par := transactionsDefinition.TxParam{
			ChainID:     ChainID,
			Sender:      sender,
			SendingTime: common.GetCurrentTimeStampInSecond(),
			Nonce:       int64(rand.Intn(0xffff)),
		}
		tx := transactionsDefinition.Transaction{
			TxData:          txd,
			TxParam:         par,
			Hash:            common.Hash{},
			Signature:       common.Signature{},
			Height:          0,
			GasPrice:        keyactions.DefaultGasPrice,
			GasUsage:        0,
			ContractAddress: coinAddr,
			OutputLogs:      nil,
		}
		clientrpc.InRPC <- SignMessage([]byte("STAT"))
		var reply []byte
		reply = <-clientrpc.OutRPC
		sm := statistics.GetStatsManager()
		st := sm.Stats
		err = common.Unmarshal(reply, common.StatDBPrefix, &st)
		if err != nil {
			v = fmt.Sprint("Can not unmarshal statistics", err)
			info = &v
			return
		}
		tx.Height = st.Height
		tx.GasUsage = tx.GasUsageEstimate()
		err = tx.CalcHashAndSet()
		if err != nil {
			v = fmt.Sprint("Can not calculate hash", err)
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
		<-clientrpc.OutRPC
		v = string(reply)
		info = &v

	}
}

//
//func PlotPrices(symbol string) *charts.QChart {
//
//	chart := charts.NewQChart(nil, 0)
//	chart.AddSeries(PriceTokenSeries)
//	chart.SetTitle(fmt.Sprintf("Prices of QWD/%s from DEX", symbol))
//	chart.SetAnimationOptions(charts.QChart__SeriesAnimations)
//
//	chart.CreateDefaultAxes()
//	//
//	//axisX := chart.Axes(core.Qt__Horizontal, PriceTokenSeries)[0]
//	//
//	//
//	//axisY := chart.Axes(core.Qt__Vertical, PriceTokenSeries)[0]
//	//axisY.SetMax(axisY.Max() * 1.01)
//	//axisY.SetMin(axisY.Min() * 0.99);
//
//	chart.Legend().SetVisible(true)
//	chart.Legend().SetAlignment(core.Qt__AlignBottom)
//	ChartView.SetChart(chart)
//	return chart
//
//}
