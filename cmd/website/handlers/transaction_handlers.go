package handlers

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/keyactions"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/services/transactionServices"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

type StatsResponse struct {
	Height              int64   `json:"height"`
	HeightMax           int64   `json:"heightMax"`
	TimeInterval        int64   `json:"timeInterval"`
	Transactions        int     `json:"transactions"`
	TransactionsPending int     `json:"transactionsPending"`
	Tps                 float32 `json:"tps"`
	Syncing             bool    `json:"syncing"`
	Difficulty          int32   `json:"difficulty"`
	PriceOracle         float32 `json:"priceOracle"`
	RandOracle          int64   `json:"randOracle"`
	NodeIP              string  `json:"nodeIP"`
	DelegatedAccount    int     `json:"delegatedAccount"`
}

func GetStats(w http.ResponseWriter, r *http.Request) {
	reply := clientrpc.Call(SignMessage([]byte("STAT")))
	if bytes.Equal(reply, []byte("Timeout")) {
		JsonError(w, "Timeout", http.StatusGatewayTimeout)
		return
	}

	sm := statistics.GetStatsManager()
	st := sm.Stats
	if err := common.Unmarshal(reply, common.StatDBPrefix, &st); err != nil {
		JsonError(w, "Failed to unmarshal stats", http.StatusInternalServerError)
		return
	}

	resp := StatsResponse{
		Height:              st.Height,
		HeightMax:           st.HeightMax,
		TimeInterval:        st.TimeInterval,
		Transactions:        st.Transactions,
		TransactionsPending: st.TransactionsPending,
		Tps:                 st.Tps,
		Syncing:             st.Syncing,
		Difficulty:          st.Difficulty,
		PriceOracle:         st.PriceOracle,
		RandOracle:          st.RandOracle,
		NodeIP:              NodeIP,
		DelegatedAccount:    DelegatedAccount,
	}
	JsonResponse(w, resp)
}

func GetDetails(w http.ResponseWriter, r *http.Request) {
	hash := r.URL.Query().Get("hash")
	if hash == "" {
		JsonError(w, "Hash parameter required", http.StatusBadRequest)
		return
	}

	var b []byte
	var err error
	if len(hash) < 16 {
		height, err := strconv.Atoi(hash)
		if err != nil {
			JsonError(w, "Invalid height format", http.StatusBadRequest)
			return
		}
		b = common.GetByteInt64(int64(height))
	} else if a, aerr := common.ParseAddressAny(hash); aerr == nil {
		// A search box: the text form, 0x and - for links saved before the
		// text form - bare hex all find the account.
		b = a[:]
	} else if t := strings.TrimSpace(hash); strings.HasPrefix(strings.ToLower(t), "qwd") {
		JsonError(w, "Address: "+aerr.Error(), http.StatusBadRequest)
		return
	} else {
		b, err = hex.DecodeString(t)
		if err != nil {
			JsonError(w, "Invalid hash format", http.StatusBadRequest)
			return
		}
	}

	reply := clientrpc.Call(SignMessage(append([]byte("DETS"), b...)))
	if len(reply) <= 2 {
		JsonError(w, "Not found", http.StatusNotFound)
		return
	}

	switch string(reply[:2]) {
	case "TX":
		if len(reply) < 3 {
			JsonError(w, "Transaction not found", http.StatusNotFound)
			return
		}
		locLen := int(reply[2])
		if len(reply) < 3+locLen {
			JsonError(w, "Invalid response format", http.StatusInternalServerError)
			return
		}
		location := string(reply[3 : 3+locLen])
		tx := transactionsDefinition.Transaction{}
		tx, _, err := tx.GetFromBytes(reply[3+locLen:])
		if err != nil {
			JsonError(w, "Failed to parse transaction", http.StatusInternalServerError)
			return
		}
		JsonResponse(w, map[string]interface{}{
			"type":     "transaction",
			"data":     tx.GetString(),
			"location": location,
		})
	case "AC":
		var acc account.Account
		if err := acc.ReadReply(reply[2:]); err != nil {
			JsonError(w, "Failed to parse account", http.StatusInternalServerError)
			return
		}
		transactions := []map[string]interface{}{}
		sentHashes := acc.TransactionsSender
		if len(sentHashes) > 20 {
			sentHashes = sentHashes[len(sentHashes)-20:]
		}
		for i := len(sentHashes) - 1; i >= 0; i-- {
			h := sentHashes[i]
			txReply := clientrpc.Call(SignMessage(append([]byte("DETS"), h.GetBytes()...)))
			if len(txReply) > 3 && string(txReply[:2]) == "TX" {
				locLen := int(txReply[2])
				if len(txReply) > 3+locLen {
					tx := transactionsDefinition.Transaction{}
					tx, _, err := tx.GetFromBytes(txReply[3+locLen:])
					if err == nil {
						transactions = append(transactions, map[string]interface{}{
							"type":         "sent",
							"hash":         tx.Hash.GetHex(),
							"recipient":    tx.TxData.Recipient.Text(),
							"recipientHex": tx.TxData.Recipient.GetHex(),
							"amount":       account.Int64toFloat64(tx.TxData.Amount),
							"height":       tx.Height,
						})
					}
				}
			}
		}
		recvHashes := acc.TransactionsRecipient
		if len(recvHashes) > 20 {
			recvHashes = recvHashes[len(recvHashes)-20:]
		}
		for i := len(recvHashes) - 1; i >= 0; i-- {
			h := recvHashes[i]
			txReply := clientrpc.Call(SignMessage(append([]byte("DETS"), h.GetBytes()...)))
			if len(txReply) > 3 && string(txReply[:2]) == "TX" {
				locLen := int(txReply[2])
				if len(txReply) > 3+locLen {
					tx := transactionsDefinition.Transaction{}
					tx, _, err := tx.GetFromBytes(txReply[3+locLen:])
					if err == nil {
						transactions = append(transactions, map[string]interface{}{
							"type":      "received",
							"hash":      tx.Hash.GetHex(),
							"sender":    tx.TxParam.Sender.Text(),
							"senderHex": tx.TxParam.Sender.GetHex(),
							"amount":    account.Int64toFloat64(tx.TxData.Amount),
							"height":    tx.Height,
						})
					}
				}
			}
		}
		addr := common.Address{}
		addr.Init(acc.Address[:])
		JsonResponse(w, map[string]interface{}{
			"type":             "account",
			"address":          addr.Text(),
			"addressHex":       addr.GetHex(),
			"balance":          acc.GetBalanceConfirmedFloat(),
			"transactionDelay": acc.TransactionDelay,
			"multiSignNumber":  acc.MultiSignNumber,
			"sentCount":        acc.SentCount,
			"receivedCount":    acc.ReceivedCount,
			"transactions":     transactions,
		})
	case "BL":
		bb := blocks.Block{}
		bb, err = bb.GetFromBytes(reply[2:])
		if err != nil {
			JsonError(w, "Failed to parse block", http.StatusInternalServerError)
			return
		}
		JsonResponse(w, map[string]interface{}{
			"type": "block",
			"data": bb.GetString(),
		})
	default:
		JsonResponse(w, map[string]interface{}{
			"type": "unknown",
			"data": string(reply),
		})
	}
}

func SendTransaction(w http.ResponseWriter, r *http.Request) {
	if r.Method != "POST" {
		JsonError(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	sess := GetSession(r.Context())
	if sess == nil || sess.Wallet == nil {
		JsonError(w, "Wallet not loaded", http.StatusBadRequest)
		return
	}
	if !chainTagReady(w) {
		return
	}

	wl := sess.Wallet

	var req struct {
		GasPrice  string             `json:"gasPrice"`
		Quote     bool               `json:"quote"`
		Recipient string             `json:"recipient"`
		Amount    common.DecimalText `json:"amount"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		JsonError(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	// R2-WEB-04: exact, from the typed text, before anything is sent.
	am, err := common.ParseUnits(string(req.Amount), common.Decimals)
	if err != nil {
		JsonError(w, "Amount: "+err.Error(), http.StatusBadRequest)
		return
	}

	price, ok := requestGasPrice(w, req.GasPrice)
	if !ok {
		return
	}
	if !openGate(w, sess, price, req.Quote) {
		return
	}

	ar := common.Address{}
	if len(req.Recipient) < 20 {
		i, err := strconv.Atoi(req.Recipient)
		if err != nil || i < 1 || i > 255 {
			JsonError(w, "Invalid delegated account number", http.StatusBadRequest)
			return
		}
		ar = common.GetDelegatedAccountAddress(int16(i))
	} else {
		var err error
		if ar, err = addressFromInput(req.Recipient); err != nil {
			JsonError(w, "Recipient: "+err.Error(), http.StatusBadRequest)
			return
		}
	}

	// Reject regular transfers to delegated accounts — use staking API instead
	if n, err := account.IntDelegatedAccountFromAddress(ar); err == nil && n > 0 {
		JsonError(w, "Cannot send regular transfer to delegated account. Use staking operations instead.", http.StatusBadRequest)
		return
	}

	pk := common.PubKey{}
	// The live scheme signs: the node's, read now, as the chain may have
	// paused the primary since the last read.
	SetCurrentEncryptions()
	primary := !common.IsPaused()

	txd := transactionsDefinition.TxData{
		Recipient:                  ar,
		Amount:                     am,
		OptData:                    []byte{},
		Pubkey:                     pk,
		LockedAmount:               0,
		ReleasePerBlock:            0,
		DelegatedAccountForLocking: common.GetDelegatedAccountAddress(1),
	}

	par := transactionsDefinition.TxParam{
		ChainID:     common.GetChainID(),
		Sender:      wl.MainAddress,
		SendingTime: common.GetCurrentTimeStampInSecond(),
		Nonce:       common.RandomNonce(),
	}

	tx := transactionsDefinition.Transaction{
		TxData:    txd,
		TxParam:   par,
		Hash:      common.Hash{},
		Signature: common.Signature{},
		Height:    0,
		GasPrice:  price,
		GasUsage:  0,
	}

	reply := clientrpc.Call(SignMessage([]byte("STAT")))
	sm := statistics.GetStatsManager()
	st := sm.Stats
	if err := common.Unmarshal(reply, common.StatDBPrefix, &st); err != nil {
		JsonError(w, "Failed to get network stats", http.StatusInternalServerError)
		return
	}

	tx.GasUsage = tx.GasUsageEstimate()
	tx.Height = st.Height
	// An escrow or multisig sender pays for the pool slot (F-POOL-01).
	// The sender's account, read publicly (fetchAccount): with the refused
	// ACCT the hold fee was silently skipped and the pool refused the
	// transaction of every escrow or multisig sender.
	_, senderRaw, err := fetchAccount(tx.TxParam.Sender)
	if err != nil {
		JsonError(w, "Failed to read account: "+err.Error(), http.StatusBadGateway)
		return
	}
	if err := transactionsDefinition.ApplyHoldFeeFromAccount(&tx, senderRaw); err != nil {
		JsonError(w, err.Error(), http.StatusBadRequest)
		return
	}

	if err := tx.CalcHashAndSet(); err != nil {
		JsonError(w, "Failed to calculate hash", http.StatusInternalServerError)
		return
	}

	if refusal := sendRefusalFor(wl.MainAddress, &tx, primary); refusal != "" {
		JsonError(w, refusal, http.StatusBadRequest)
		return
	}

	if req.Quote {
		JsonResponse(w, keyactions.Quote(tx))
		return
	}

	if err := tx.SignTx(wl, primary); err != nil {
		JsonError(w, "Failed to sign transaction", http.StatusInternalServerError)
		return
	}

	msg, err := transactionServices.GenerateTransactionMsg([]transactionsDefinition.Transaction{tx}, []byte("tx"), [2]byte{'T', 'T'})
	if err != nil {
		JsonError(w, "Failed to generate message", http.StatusInternalServerError)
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
		"message": "Transaction sent successfully",
	})
}

func GetHistory(w http.ResponseWriter, r *http.Request) {
	me, ok := sessionAddress(GetSession(r.Context()))
	if !ok {
		JsonError(w, "Wallet not loaded", http.StatusBadRequest)
		return
	}

	acc, _, err := fetchAccount(me)
	if err != nil {
		JsonError(w, "Failed to read account: "+err.Error(), http.StatusBadGateway)
		return
	}

	transactions := []map[string]interface{}{}

	sentHashes := acc.TransactionsSender
	if len(sentHashes) > 50 {
		sentHashes = sentHashes[len(sentHashes)-50:]
	}
	for i := len(sentHashes) - 1; i >= 0; i-- {
		h := sentHashes[i]
		reply := clientrpc.Call(SignMessage(append([]byte("DETS"), h.GetBytes()...)))
		if len(reply) > 3 && string(reply[:2]) == "TX" {
			locLen := int(reply[2])
			if len(reply) > 3+locLen {
				tx := transactionsDefinition.Transaction{}
				tx, _, err := tx.GetFromBytes(reply[3+locLen:])
				if err == nil {
					transactions = append(transactions, map[string]interface{}{
						"type":         "sent",
						"hash":         tx.Hash.GetHex(),
						"recipient":    tx.TxData.Recipient.Text(),
						"recipientHex": tx.TxData.Recipient.GetHex(),
						"amount":       account.Int64toFloat64(tx.TxData.Amount),
						"height":       tx.Height,
						"time":         tx.TxParam.SendingTime,
					})
				}
			}
		}
	}

	recvHashes := acc.TransactionsRecipient
	if len(recvHashes) > 50 {
		recvHashes = recvHashes[len(recvHashes)-50:]
	}
	for i := len(recvHashes) - 1; i >= 0; i-- {
		h := recvHashes[i]
		reply := clientrpc.Call(SignMessage(append([]byte("DETS"), h.GetBytes()...)))
		if len(reply) > 3 && string(reply[:2]) == "TX" {
			locLen := int(reply[2])
			if len(reply) > 3+locLen {
				tx := transactionsDefinition.Transaction{}
				tx, _, err := tx.GetFromBytes(reply[3+locLen:])
				if err == nil {
					transactions = append(transactions, map[string]interface{}{
						"type":      "received",
						"hash":      tx.Hash.GetHex(),
						"sender":    tx.TxParam.Sender.Text(),
						"senderHex": tx.TxParam.Sender.GetHex(),
						"amount":    account.Int64toFloat64(tx.TxData.Amount),
						"height":    tx.Height,
						"time":      tx.TxParam.SendingTime,
					})
				}
			}
		}
	}

	var before int64
	if raw := r.URL.Query().Get("before"); raw != "" {
		n, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || n < 0 {
			JsonError(w, "Invalid history cursor", http.StatusBadRequest)
			return
		}
		before = n
	}
	history, next, err := keyactions.StakingHistoryPage(me.ByteValue, before, func(req []byte) []byte { return clientrpc.Call(SignMessage(req)) })
	if err != nil {
		JsonError(w, "Invalid staking history: "+err.Error(), http.StatusBadGateway)
		return
	}
	JsonResponse(w, map[string]interface{}{
		"transactions": transactions,
		"history":      history, "next": strconv.FormatInt(next, 10),
		"address":    me.Text(),
		"addressHex": me.GetHex(),
	})
}

// WEB-06: one bare PEND per block interval for the whole site. The decoded
// list is kept beside the cached reply; each request filters it by address.
var (
	pendingView    = keyactions.NewReplyCache(keyactions.BlockInterval, validPEND)
	pendingMu      sync.Mutex
	pendingDecoded []byte // the reply pendingTxs was decoded from
	pendingTxs     []map[string]interface{}
)

func validPEND(r []byte) bool { return len(r) > 0 && r[0] == '[' && json.Valid(r) }

// pendingList decodes reply, once per cached reply.
func pendingList(reply []byte) ([]map[string]interface{}, error) {
	pendingMu.Lock()
	defer pendingMu.Unlock()
	if len(pendingDecoded) == len(reply) && len(reply) > 0 && &pendingDecoded[0] == &reply[0] {
		return pendingTxs, nil
	}
	var l []map[string]interface{}
	if err := json.Unmarshal(reply, &l); err != nil {
		return nil, err
	}
	pendingDecoded, pendingTxs = reply, l
	return l, nil
}

func GetPending(w http.ResponseWriter, r *http.Request) {
	sess := GetSession(r.Context())
	if sess == nil || sess.Wallet == nil {
		JsonError(w, "Wallet not loaded", http.StatusBadRequest)
		return
	}
	if !chainTagReady(w) {
		return
	}
	reply := pendingView.Get(func() []byte { return clientrpc.Call(SignMessage([]byte("PEND"))) })
	if bytes.Equal(reply, []byte("Timeout")) {
		JsonError(w, "Timeout", http.StatusGatewayTimeout)
		return
	}

	transactions := []map[string]interface{}{}
	if len(reply) > 0 {
		if txList, err := pendingList(reply); err == nil {
			// The session's own traffic only (S7-07): the node returns the
			// whole pool, escrow and multisig included. Filtered here because
			// an address-scoped PEND must be signed by that account's key,
			// and this server signs with its own.
			me := sess.Wallet.MainAddress.GetHex()
			for _, tx := range txList {
				sender, _ := tx["sender"].(string)
				recipient, _ := tx["recipient"].(string)
				if strings.EqualFold(sender, me) || strings.EqualFold(recipient, me) {
					transactions = append(transactions, pendingWithAddressText(tx))
				}
			}
		} else {
			JsonResponse(w, map[string]interface{}{
				"raw":   hex.EncodeToString(reply),
				"count": 0,
			})
			return
		}
	}

	JsonResponse(w, map[string]interface{}{
		"transactions": transactions,
		"count":        len(transactions),
	})
}

// pendingWithAddressText is a copy of a pending-list entry whose sender and
// recipient (hex, as the node lists them) are shown as text, the hex kept
// under senderHex / recipientHex. The cached list is not changed.
func pendingWithAddressText(tx map[string]interface{}) map[string]interface{} {
	out := make(map[string]interface{}, len(tx)+2)
	for k, v := range tx {
		out[k] = v
	}
	for _, name := range []string{"sender", "recipient"} {
		h, _ := tx[name].(string)
		if b, err := common.ParseAddressAny(h); err == nil {
			out[name], out[name+"Hex"] = common.AddressText(b), h
		}
	}
	return out
}
