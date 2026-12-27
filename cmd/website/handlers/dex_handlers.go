package handlers

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/keyactions"
	"github.com/qwid-org/qwid-node/keyactions/dextrade"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/services/transactionServices"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

// tokenList: one LTKN walk per block interval for the whole site, shared by
// the token list view and every token-scale lookup (R4-STATE-02).
var tokenList = keyactions.NewTokenList(keyactions.BlockInterval)

func ltknCall(p []byte) []byte { return clientrpc.Call(SignMessage(append([]byte("LTKN"), p...))) }

func GetTokens(w http.ResponseWriter, r *http.Request) {
	if !chainTagReady(w) {
		return
	}
	if r.URL.Query().Has("after") {
		cursor, err := hex.DecodeString(r.URL.Query().Get("after"))
		if err != nil || (len(cursor) != 0 && len(cursor) != common.AddressLength) {
			JsonError(w, "Invalid token cursor", http.StatusBadRequest)
			return
		}
		// Request one extra record to tell whether another page exists.
		const pageSize = 128
		request := binary.BigEndian.AppendUint16([]byte{'P'}, pageSize+1)
		reply := ltknCall(append(request, cursor...))
		if bytes.Equal(reply, []byte("Timeout")) {
			JsonError(w, "Timeout", http.StatusGatewayTimeout)
			return
		}
		page := map[string]json.RawMessage{}
		if len(reply) > 0 && (json.Unmarshal(reply, &page) != nil || page == nil || len(page) > pageSize+1) {
			JsonError(w, "Could not read token registry page", http.StatusBadGateway)
			return
		}
		next := ""
		if len(page) > pageSize {
			keys := make([]string, 0, len(page))
			for key := range page {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			next = keys[pageSize-1]
			delete(page, keys[pageSize])
		}
		JsonResponse(w, map[string]interface{}{"tokens": page, "next": next})
		return
	}
	tokens, err := tokenList.List(ltknCall)
	if errors.Is(err, keyactions.ErrTokenListTimeout) {
		JsonError(w, "Timeout", http.StatusGatewayTimeout)
		return
	}
	if err != nil {
		tokens = []byte("{}")
	}
	JsonResponse(w, map[string]interface{}{"tokens": json.RawMessage(tokens)})
}

// tokenDisplayFunc returns a DEX token's decimals and symbol from the node's registered
// token list (LTKN). Token amounts are scaled by them, never by the coin's 8
// decimals. A variable so tests can stand in for the node.
var tokenDisplayFunc = func(token common.Address) (uint8, string, error) {
	return tokenList.Display(ltknCall, token)
}

func GetDexInfo(w http.ResponseWriter, r *http.Request) {
	if !chainTagReady(w) {
		return
	}
	tokenAddr := r.URL.Query().Get("token")
	if tokenAddr == "" {
		JsonError(w, "Token address required", http.StatusBadRequest)
		return
	}

	coinAddr, err := addressFromInput(tokenAddr)
	if err != nil {
		JsonError(w, "Token address: "+err.Error(), http.StatusBadRequest)
		return
	}

	m := []byte("ADEX")
	m = append(m, coinAddr.GetBytes()...)
	sess := GetSession(r.Context())
	if sess != nil && sess.Wallet != nil {
		m = append(m, sess.Wallet.MainAddress.GetBytes()...)
	}
	reply := clientrpc.Call(SignMessage(m))

	// Token amounts are shown in the token's own decimals; when they are
	// unknown (unregistered token, no node answer) no token amount is shown
	// rather than one at the wrong scale.
	decimals, symbol, decErr := tokenDisplayFunc(coinAddr)

	poolInfo := map[string]interface{}{}
	dexAcc, decodeErr := account.DecodeDexView(reply)
	if decodeErr != nil {
		JsonError(w, "DEX pool unavailable", http.StatusBadGateway)
		return
	}
	{
		if decErr == nil {
			poolInfo["tokenPool"] = account.Int64toFloat64ByDecimals(dexAcc.TokenPool, decimals)
		}
		poolInfo["coinPool"] = account.Int64toFloat64(dexAcc.CoinPool)
	}

	holdings := map[string]interface{}{"shares": fmt.Sprint(dexAcc.ProviderShares), "shareCoin": account.Int64toFloat64(dexAcc.ProviderCoin), "providerShares": fmt.Sprint(dexAcc.ProviderShares), "totalShares": fmt.Sprint(dexAcc.TotalShares), "providerCoin": account.Int64toFloat64(dexAcc.ProviderCoin)}
	if decErr == nil {
		holdings["providerToken"] = account.Int64toFloat64ByDecimals(dexAcc.ProviderToken, decimals)
		holdings["shareToken"] = holdings["providerToken"]
		holdings["shareLine"] = keyactions.PoolShareLine(dexAcc.ProviderShares, dexAcc.TotalShares, dexAcc.ProviderCoin, dexAcc.ProviderToken, symbol, decimals)
	}

	if decErr == nil && sess != nil && sess.Wallet != nil {
		wl := sess.Wallet
		m = []byte("GTBL")
		m = append(m, wl.MainAddress.GetBytes()...)
		m = append(m, coinAddr.GetBytes()...)
		reply = clientrpc.Call(SignMessage(m))
		switch {
		case string(reply) == common.RPCViewBusyReply:
			holdings["tokenBalanceError"] = common.RPCViewBusyReply
		case len(reply) == 32:
			holdings["tokenBalance"] = account.Int64toFloat64ByDecimals(common.GetInt64FromSCByte(reply), decimals)
		default:
			holdings["tokenBalanceError"] = "token balance unavailable"
		}
	}

	resp := map[string]interface{}{
		"symbol": symbol, "spotPriceLine": keyactions.PoolSpotPriceLine(dexAcc, symbol),
		"addLiquidityNote": keyactions.AddLiquidityNote, "firstDepositNote": keyactions.FirstDepositNote,
		"pool":     poolInfo,
		"holdings": holdings,
	}
	if decErr == nil {
		resp["tokenDecimals"] = decimals
	} else {
		resp["tokenError"] = decErr.Error()
	}
	JsonResponse(w, resp)
}

func TradeDex(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		JsonError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	sess := GetSession(r.Context())
	if sess == nil || sess.Wallet == nil {
		JsonError(w, "Wallet not loaded", http.StatusBadRequest)
		return
	}

	wl := sess.Wallet

	var req struct {
		GasPrice     string             `json:"gasPrice"`
		Quote        bool               `json:"quote"`
		TokenAddress string             `json:"tokenAddress"`
		Action       string             `json:"action"`
		Amount       common.DecimalText `json:"amount"`
		// Limit (QWD, optional, S7-07): most to pay for a buy, least to
		// receive for a sell. The order is not executed beyond it.
		Limit common.DecimalText `json:"limit"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		JsonError(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	coinAddr, err := addressFromInput(req.TokenAddress)
	if err != nil {
		JsonError(w, "Token address: "+err.Error(), http.StatusBadRequest)
		return
	}

	var operation int
	if req.Action == "buy" {
		operation = dextrade.Buy
	} else if req.Action == "sell" {
		operation = dextrade.Sell
	} else {
		JsonError(w, "Invalid action: use 'buy' or 'sell'", http.StatusBadRequest)
		return
	}

	// AUD-M6: amount and limit are converted with checks, before anything is
	// signed; a limit that rounds to 0 would silently mean "no limit". The
	// amount is in tokens, scaled by the token's own decimals.
	if err := transactionsDefinition.DexOrderPrecheck(req.Amount, req.Limit); err != nil {
		JsonError(w, err.Error(), http.StatusBadRequest)
		return
	}
	decimals, symbol, err := tokenDisplayFunc(coinAddr)
	if err != nil {
		JsonError(w, "Token: "+err.Error(), http.StatusBadRequest)
		return
	}
	_, optData, err := transactionsDefinition.DexOrderFromInput(req.Amount, req.Limit, decimals)
	if err != nil {
		JsonError(w, err.Error(), http.StatusBadRequest)
		return
	}

	price, ok := requestGasPrice(w, req.GasPrice)
	if !ok {
		return
	}
	if !openGate(w, sess, price, req.Quote) {
		return
	}

	sender := common.Address{}
	sender.Init(append([]byte{0}, wl.MainAddress.GetBytes()...))

	txd := dextrade.Data(operation, optData)

	par := transactionsDefinition.TxParam{
		ChainID:     common.GetChainID(),
		Sender:      sender,
		SendingTime: common.GetCurrentTimeStampInSecond(),
		Nonce:       common.RandomNonce(),
	}

	tx := transactionsDefinition.Transaction{
		TxData:          txd,
		TxParam:         par,
		Hash:            common.Hash{},
		Signature:       common.Signature{},
		Height:          0,
		GasPrice:        price,
		GasUsage:        0,
		ContractAddress: coinAddr,
	}

	reply := clientrpc.Call(SignMessage([]byte("STAT")))
	if bytes.Equal(reply, []byte("Timeout")) {
		JsonError(w, "Timeout", http.StatusGatewayTimeout)
		return
	}
	sm := statistics.GetStatsManager()
	st := sm.Stats
	if err := common.Unmarshal(reply, common.StatDBPrefix, &st); err != nil {
		JsonError(w, "Failed to get network stats", http.StatusInternalServerError)
		return
	}

	tx.Height = st.Height
	tx.GasUsage = tx.GasUsageEstimate()

	// An order that cannot execute is skipped by the block and still pays its
	// fee: the pool and both balances are checked before anything is signed.
	note, err := dextrade.Trade{
		Operation: operation, Token: coinAddr, Owner: wl.MainAddress, OptData: optData,
		MaxFee: tx.GasPrice * tx.GasUsage, Symbol: symbol, TokenDecimals: decimals,
	}.Preview(func(b []byte) []byte { return clientrpc.Call(SignMessage(b)) })
	if err != nil {
		JsonError(w, err.Error(), http.StatusBadRequest)
		return
	}

	if err := tx.CalcHashAndSet(); err != nil {
		JsonError(w, fmt.Sprintf("Failed to calculate hash: %v", err), http.StatusInternalServerError)
		return
	}

	// Refresh the scheme state from the node before choosing which key signs.
	// This process caches it, and a signature-scheme pause or replacement happens
	// on the chain, not here: without the refresh the UI keeps signing with a
	// scheme the node has since paused, and every such transaction is rejected.
	SetCurrentEncryptions()
	primary := !common.IsPaused()
	if req.Quote {
		quote := keyactions.Quote(tx)
		quote["note"] = note
		JsonResponse(w, quote)
		return
	}

	if err := tx.SignTx(wl, primary); err != nil {
		JsonError(w, fmt.Sprintf("Failed to sign transaction: %v", err), http.StatusInternalServerError)
		return
	}

	msg, err := transactionServices.GenerateTransactionMsg([]transactionsDefinition.Transaction{tx}, []byte("tx"), [2]byte{'T', 'T'})
	if err != nil {
		JsonError(w, fmt.Sprintf("Failed to generate message: %v", err), http.StatusInternalServerError)
		return
	}

	tmm := msg.GetBytes()
	if err := clientrpc.SubmitTransaction(SignMessage(append([]byte("TRAN"), tmm...))); err != nil {
		submitFailed(w, err)
		return
	}

	JsonResponse(w, map[string]string{
		"success": "true",
		"txHash":  tx.Hash.GetHex(),
		"message": fmt.Sprintf("%s order sent", req.Action),
	})
}

func ExecuteDex(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		JsonError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	sess := GetSession(r.Context())
	if sess == nil || sess.Wallet == nil {
		JsonError(w, "Wallet not loaded", http.StatusBadRequest)
		return
	}

	wl := sess.Wallet

	var req struct {
		GasPrice     string             `json:"gasPrice"`
		Quote        bool               `json:"quote"`
		TokenAddress string             `json:"tokenAddress"`
		Operation    string             `json:"operation"`
		Shares       json.Number        `json:"shares"`
		TokenAmount  common.DecimalText `json:"tokenAmount"`
		QwdAmount    common.DecimalText `json:"qwdAmount"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		JsonError(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	price, ok := requestGasPrice(w, req.GasPrice)
	if !ok {
		return
	}
	if !openGate(w, sess, price, req.Quote) {
		return
	}

	coinAddr, err := addressFromInput(req.TokenAddress)
	if err != nil {
		JsonError(w, "Token address: "+err.Error(), http.StatusBadRequest)
		return
	}

	var operation int
	switch req.Operation {
	case "addLiquidity":
		operation = 2
	case "withdrawShares":
		operation = 5

	default:
		JsonError(w, "Invalid operation", http.StatusBadRequest)
		return
	}

	var qwdAm, tokenAm int64
	if operation == 5 {
		tokenAm, err = req.Shares.Int64()
		if err != nil || tokenAm <= 0 || nonZeroText(req.QwdAmount) || nonZeroText(req.TokenAmount) {
			JsonError(w, "Enter a positive whole number of shares to withdraw", http.StatusBadRequest)
			return
		}
	} else {
		qwdAm, err = common.ParseUnits(string(req.QwdAmount), common.Decimals)
		if err != nil {
			JsonError(w, "QwdAmount: "+err.Error(), http.StatusBadRequest)
			return
		}
		if err := req.TokenAmount.CheckShape(); err != nil || req.TokenAmount == "" {
			JsonError(w, "TokenAmount: enter digits with an optional decimal point", http.StatusBadRequest)
			return
		}
		// The token amount is in the token's own decimals, not the coin's.
		decimals, _, err := tokenDisplayFunc(coinAddr)
		if err != nil {
			JsonError(w, "Token: "+err.Error(), http.StatusBadRequest)
			return
		}
		tokenAm, err = common.ParseUnits(string(req.TokenAmount), decimals)
		if err != nil {
			JsonError(w, "TokenAmount: "+err.Error(), http.StatusBadRequest)
			return
		}

		if tokenAm <= 0 || qwdAm <= 0 {
			JsonError(w, "Both deposit amounts must be positive", http.StatusBadRequest)
			return
		}
	}

	sender := common.Address{}
	sender.Init(append([]byte{0}, wl.MainAddress.GetBytes()...))

	ar := common.GetDelegatedAccountAddress(int16(512 + operation))
	txd := transactionsDefinition.TxData{
		Recipient:                  ar,
		Amount:                     qwdAm,
		OptData:                    common.GetByteInt64(tokenAm),
		Pubkey:                     common.PubKey{},
		LockedAmount:               0,
		ReleasePerBlock:            0,
		DelegatedAccountForLocking: common.GetDelegatedAccountAddress(1),
	}

	par := transactionsDefinition.TxParam{
		ChainID:     common.GetChainID(),
		Sender:      sender,
		SendingTime: common.GetCurrentTimeStampInSecond(),
		Nonce:       common.RandomNonce(),
	}

	tx := transactionsDefinition.Transaction{
		TxData:          txd,
		TxParam:         par,
		Hash:            common.Hash{},
		Signature:       common.Signature{},
		Height:          0,
		GasPrice:        price,
		GasUsage:        0,
		ContractAddress: coinAddr,
	}

	reply := clientrpc.Call(SignMessage([]byte("STAT")))
	if bytes.Equal(reply, []byte("Timeout")) {
		JsonError(w, "Timeout", http.StatusGatewayTimeout)
		return
	}
	sm := statistics.GetStatsManager()
	st := sm.Stats
	if err := common.Unmarshal(reply, common.StatDBPrefix, &st); err != nil {
		JsonError(w, "Failed to get network stats", http.StatusInternalServerError)
		return
	}

	tx.Height = st.Height
	tx.GasUsage = tx.GasUsageEstimate()

	if err := tx.CalcHashAndSet(); err != nil {
		JsonError(w, fmt.Sprintf("Failed to calculate hash: %v", err), http.StatusInternalServerError)
		return
	}

	// Refresh the scheme state from the node before choosing which key signs.
	// This process caches it, and a signature-scheme pause or replacement happens
	// on the chain, not here: without the refresh the UI keeps signing with a
	// scheme the node has since paused, and every such transaction is rejected.
	SetCurrentEncryptions()
	primary := !common.IsPaused()
	if req.Quote {
		JsonResponse(w, keyactions.Quote(tx))
		return
	}

	if err := tx.SignTx(wl, primary); err != nil {
		JsonError(w, fmt.Sprintf("Failed to sign transaction: %v", err), http.StatusInternalServerError)
		return
	}

	msg, err := transactionServices.GenerateTransactionMsg([]transactionsDefinition.Transaction{tx}, []byte("tx"), [2]byte{'T', 'T'})
	if err != nil {
		JsonError(w, fmt.Sprintf("Failed to generate message: %v", err), http.StatusInternalServerError)
		return
	}

	tmm := msg.GetBytes()
	if err := clientrpc.SubmitTransaction(SignMessage(append([]byte("TRAN"), tmm...))); err != nil {
		submitFailed(w, err)
		return
	}

	JsonResponse(w, map[string]string{
		"success": "true",
		"txHash":  tx.Hash.GetHex(),
		"message": "DEX operation completed",
	})
}

// nonZeroText: an amount a share withdrawal must leave out (or send as 0).
func nonZeroText(d common.DecimalText) bool {
	v, err := d.Units(common.Decimals)
	return err != nil || v != 0
}
