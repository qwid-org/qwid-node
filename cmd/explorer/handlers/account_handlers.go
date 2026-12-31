package handlers

import (
	"bytes"
	"net/http"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/keyactions"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
)

type StakingDetail struct {
	Settled             float64 `json:"settled"`
	Accrued             float64 `json:"accrued"`
	Withdrawable        float64 `json:"withdrawable"`
	RewardsLine         string  `json:"rewardsLine"`
	DelegatedAccount    int     `json:"delegatedAccount"` // its number, 1..255
	DelegatedAddress    string  `json:"delegatedAddress"` // text, qwd2…
	DelegatedAddressHex string  `json:"delegatedAddressHex"`
	Staked              float64 `json:"staked"`
	Rewards             float64 `json:"rewards"`
}

func GetAccount(w http.ResponseWriter, r *http.Request) {
	addrStr := r.URL.Query().Get("address")
	if addrStr == "" {
		jsonError(w, "address parameter required", http.StatusBadRequest)
		return
	}

	parsed, err := common.ParseAddressAny(addrStr)
	if err != nil {
		jsonError(w, "Invalid address: "+err.Error(), http.StatusBadRequest)
		return
	}
	addrBytes := parsed[:]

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
	stake, rewards, locks, stakingDetails, err := stakingFromACCS(
		clientrpc.Call(SignMessage(append([]byte("ACCS"), addrBytes...))))

	if err != nil {
		jsonError(w, "Invalid staking positions: "+err.Error(), http.StatusBadGateway)
		return
	}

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
					entry := map[string]interface{}{
						"type":         "sent",
						"hash":         tx.Hash.GetHex(),
						"recipient":    tx.TxData.Recipient.Text(),
						"recipientHex": tx.TxData.Recipient.GetHex(),
						"amount":       account.Int64toFloat64(tx.TxData.Amount),
						"height":       tx.Height,
						"timestamp":    tx.TxParam.SendingTime,
					}
					putInclusion(entry, tx, string(txReply[3:3+locLen]))
					transactions = append(transactions, entry)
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
					entry := map[string]interface{}{
						"type":      "received",
						"hash":      tx.Hash.GetHex(),
						"sender":    tx.TxParam.Sender.Text(),
						"senderHex": tx.TxParam.Sender.GetHex(),
						"amount":    account.Int64toFloat64(tx.TxData.Amount),
						"height":    tx.Height,
						"timestamp": tx.TxParam.SendingTime,
					}
					putInclusion(entry, tx, string(txReply[3:3+locLen]))
					transactions = append(transactions, entry)
				}
			}
		}
	}

	addr := common.Address{}
	addr.Init(acc.Address[:])

	resp := map[string]interface{}{
		"address":         addr.Text(),
		"addressHex":      addr.GetHex(),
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
	}
	if src := verifiedSource(parsed); src != nil {
		resp["verifiedSource"] = src
	}
	jsonResponse(w, resp)
}

// stakingFromACCS totals the positions on the account page.
func stakingFromACCS(re []byte) (stake, rewards, locks float64, details []StakingDetail, err error) {
	details = []StakingDetail{}
	positions, err := account.DecodePositions(re)
	if err != nil {
		return
	}
	for _, p := range positions {
		staked := account.Int64toFloat64(p.Entry.Stake)
		rew := account.Int64toFloat64(p.Entry.Rewards + p.Accrued)
		stake += staked
		rewards += rew
		locks += account.Int64toFloat64(p.Locked)
		da := common.GetDelegatedAccountAddress(int16(p.ID))
		details = append(details, StakingDetail{DelegatedAccount: int(p.ID), DelegatedAddress: da.Text(), DelegatedAddressHex: da.GetHex(), Staked: staked, Rewards: rew,
			Withdrawable: rew,
			Settled:      account.Int64toFloat64(p.Entry.Rewards),
			Accrued:      account.Int64toFloat64(p.Accrued),
			RewardsLine:  keyactions.RewardsLine(p.Entry.Rewards, p.Accrued)})
	}
	return
}
