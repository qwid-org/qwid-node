package handlers

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/keyactions"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/services/transactionServices"
	"github.com/qwid-org/qwid-node/statistics"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

func ExecuteStaking(w http.ResponseWriter, r *http.Request) {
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
		GasPrice             string             `json:"gasPrice"`
		Quote                bool               `json:"quote"`
		Action               string             `json:"action"`
		DelegatedAccount     string             `json:"delegatedAccount"`
		Amount               common.DecimalText `json:"amount"`
		IntendOperator       bool               `json:"intendOperator"`
		UsePrimaryEncryption bool               `json:"usePrimaryEncryption"`
		TargetOperator       string             `json:"targetOperator"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		JsonError(w, "Invalid request body", http.StatusBadRequest)
		return
	}
	price, ok := requestGasPrice(w, req.GasPrice)
	if !ok {
		return
	}
	if !req.Quote && !requireOpenAccount(w, wl, price) {
		return
	}

	ar := common.Address{}
	di, err := strconv.ParseInt(req.DelegatedAccount, 10, 16)
	if err != nil {
		bar, err := hex.DecodeString(req.DelegatedAccount)
		if err != nil {
			JsonError(w, "Invalid delegated account", http.StatusBadRequest)
			return
		}
		if err := ar.Init(bar); err != nil {
			JsonError(w, "Invalid delegated account address", http.StatusBadRequest)
			return
		}
	} else {
		if req.Action == "withdraw" {
			ar = common.GetDelegatedAccountAddress(int16(di + 256))
		} else {
			ar = common.GetDelegatedAccountAddress(int16(di))
		}
	}

	if _, err := account.IntDelegatedAccountFromAddress(ar); err != nil {
		JsonError(w, fmt.Sprintf("Invalid delegated account: %s", ar.GetHex()), http.StatusBadRequest)
		return
	}

	am, err := common.ParseUnits(string(req.Amount), common.Decimals) // R2-WEB-04: exact, the typed text
	if err != nil {
		JsonError(w, "Amount: "+err.Error(), http.StatusBadRequest)
		return
	}
	if am <= 0 {
		JsonError(w, "Amount must be greater than 0", http.StatusBadRequest)
		return
	}

	// An operator stake may go down to the attester minimum; the node
	// refuses it unless the chain has attestations on.
	if minStake := common.WalletStakeMinimum(req.IntendOperator); req.Action == "stake" && am < minStake {
		JsonError(w, fmt.Sprintf("Minimum staking amount is %f", float64(minStake)/1e8), http.StatusBadRequest)
		return
	}

	if req.Action == "unstake" || req.Action == "withdraw" {
		am *= -1
	}

	optData := []byte{}
	if req.IntendOperator {
		optData = []byte{1}
	}

	// A key travels only in a registration (KEYS-09): requireOpenAccount
	// opens the account, "Register key" adds a key; a stake carries none.
	pk := common.PubKey{}
	primary := req.UsePrimaryEncryption

	var recipient common.Address
	var lockedAmount int64
	var releasePerBlock int64
	var delegatedAccountForLocking common.Address

	if req.TargetOperator != "" && req.Action == "stake" {
		targetBytes, err := hex.DecodeString(req.TargetOperator)
		if err != nil || len(targetBytes) != common.AddressLength {
			JsonError(w, "Invalid target operator address", http.StatusBadRequest)
			return
		}
		recipient = common.Address{}
		if err := recipient.Init(append([]byte{1}, targetBytes...)); err != nil {
			JsonError(w, "Failed to init target operator address", http.StatusBadRequest)
			return
		}
		lockedAmount = am
		releasePerBlock = am
		delegatedAccountForLocking = ar
	} else {
		recipient = ar
		delegatedAccountForLocking = common.GetDelegatedAccountAddress(1)
	}

	txd := transactionsDefinition.TxData{
		Recipient:                  recipient,
		Amount:                     am,
		OptData:                    optData,
		Pubkey:                     pk,
		LockedAmount:               lockedAmount,
		ReleasePerBlock:            releasePerBlock,
		DelegatedAccountForLocking: delegatedAccountForLocking,
	}

	par := transactionsDefinition.TxParam{
		ChainID:     int16(23),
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

	tx.GasUsage = tx.GasUsageEstimate()
	tx.Height = st.Height

	if err := tx.CalcHashAndSet(); err != nil {
		JsonError(w, fmt.Sprintf("Failed to calculate hash: %v", err), http.StatusInternalServerError)
		return
	}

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
		"message": "Staking transaction sent successfully",
	})
}
