package handlers

import (
	"bytes"
	"encoding/hex"
	"net/http"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

type StakingDetail struct {
	DelegatedAddress string  `json:"delegatedAddress"`
	Staked           float64 `json:"staked"`
	Rewards          float64 `json:"rewards"`
}

func GetAccount(w http.ResponseWriter, r *http.Request) {
	addrStr := r.URL.Query().Get("address")
	if addrStr == "" {
		jsonError(w, "address parameter required", http.StatusBadRequest)
		return
	}

	addrBytes, err := hex.DecodeString(addrStr)
	if err != nil || len(addrBytes) != common.AddressLength {
		jsonError(w, "Invalid address format (expected 40 hex characters)", http.StatusBadRequest)
		return
	}

	// Fetch account via DETS
	reply := clientrpc.Call(SignMessage(append([]byte("DETS"), addrBytes...)))
	if bytes.Equal(reply, []byte("Timeout")) {
		jsonError(w, "Timeout", http.StatusGatewayTimeout)
		return
	}

	if len(reply) < 3 || string(reply[:2]) != "AC" {
		jsonError(w, "Account not found", http.StatusNotFound)
		return
	}

	var acc account.Account
	if err := acc.ReadReply(reply[2:]); err != nil {
		jsonError(w, "Failed to parse account", http.StatusInternalServerError)
		return
	}

	// Fetch staking info
	// One ACCS call covers delegated accounts 1..255; the page used to ask
	// about 1-4 only, hiding every stake (an attester's above all) above them.
	stake, rewards, locks, stakingDetails := stakingFromACCS(
		clientrpc.Call(SignMessage(append([]byte("ACCS"), addrBytes...))))

	// Fetch recent transactions (last 20 sent + 20 received)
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
						"type":      "sent",
						"hash":      tx.Hash.GetHex(),
						"recipient": tx.TxData.Recipient.GetHex(),
						"amount":    account.Int64toFloat64(tx.TxData.Amount),
						"height":    tx.Height,
						"timestamp": tx.TxParam.SendingTime,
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
						"sender":    tx.TxParam.Sender.GetHex(),
						"amount":    account.Int64toFloat64(tx.TxData.Amount),
						"height":    tx.Height,
						"timestamp": tx.TxParam.SendingTime,
					})
				}
			}
		}
	}

	addr := common.Address{}
	addr.Init(acc.Address[:])

	jsonResponse(w, map[string]interface{}{
		"address":         addr.GetHex(),
		"balance":         acc.GetBalanceConfirmedFloat(),
		"stakedAmount":    stake,
		"lockedAmount":    locks,
		"rewardsAmount":   rewards,
		"totalHoldings":   acc.GetBalanceConfirmedFloat() + stake + rewards,
		"stakingDetails":  stakingDetails,
		"escrowDelay":     acc.TransactionDelay,
		"multiSignNumber": acc.MultiSignNumber,
		"sentCount":       acc.SentCount,
		"receivedCount":   acc.ReceivedCount,
		"transactions":    transactions,
	})
}

// stakingFromACCS totals the node's ACCS reply - a count, then one
// length-prefixed (StakingAccount || locked int64) per delegated account the
// address has a stake or rewards in. A malformed reply yields what parsed.
func stakingFromACCS(re []byte) (stake, rewards, locks float64, details []StakingDetail) {
	details = []StakingDetail{}
	if len(re) < 4 || bytes.Equal(re, []byte("Timeout")) {
		return
	}
	count := int(common.GetInt32FromByte(re[:4]))
	b := re[4:]
	for j := 0; j < count; j++ {
		blob, rest, err := common.BytesWithLenToBytes(b)
		if err != nil {
			break
		}
		b = rest
		if len(blob) < 8 {
			continue
		}
		var sa account.StakingAccount
		if err := sa.Unmarshal(blob[:len(blob)-8]); err != nil {
			continue
		}
		staked := account.Int64toFloat64(sa.StakedBalance)
		rew := account.Int64toFloat64(sa.StakingRewards)
		stake += staked
		rewards += rew
		locks += account.Int64toFloat64(common.GetInt64FromByte(blob[len(blob)-8:]))
		if sa.StakedBalance > 0 || sa.StakingRewards > 0 {
			a := common.Address{}
			a.Init(sa.DelegatedAccount[:])
			details = append(details, StakingDetail{DelegatedAddress: a.GetHex(), Staked: staked, Rewards: rew})
		}
	}
	return
}
