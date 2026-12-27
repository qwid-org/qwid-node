package handlers

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"github.com/qwid-org/qwid-node/keyactions"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/blocks"
	"github.com/qwid-org/qwid-node/common"
	clientrpc "github.com/qwid-org/qwid-node/rpc/client"
	"github.com/qwid-org/qwid-node/statistics"
)

type ValidatorInfo struct {
	ID int `json:"id"`
	// The node (RPC VALS) sends these addresses as hex; the reply shows them
	// as text and keeps the hex under "…Hex" (GetValidators).
	DelegatedAddress    string  `json:"delegatedAddress"`
	DelegatedAddressHex string  `json:"delegatedAddressHex"`
	OperatorAddress     string  `json:"operatorAddress"`
	OperatorAddressHex  string  `json:"operatorAddressHex"`
	TotalStaked         float64 `json:"totalStaked"`
	StakerCount         int     `json:"stakerCount"`
	IsOperational       bool    `json:"isOperational"`
	// Role: "validator" (may produce blocks), "attester" or "" (setRoles).
	Role string `json:"role"`
	// Stage 2C: a recorded operator change (RPC VALS) - the operator to be
	// (all zeros: none) and the first height it operates; absent when
	// nothing is pending.
	PendingOperatorAddress    string `json:"pendingOperatorAddress,omitempty"`
	PendingOperatorAddressHex string `json:"pendingOperatorAddressHex,omitempty"`
	PendingOperatorFrom       int64  `json:"pendingOperatorFrom,omitempty"`
}

type ValidatorsResponse struct {
	// Validators counted by role: accounts with stake that only attest are
	// listed but are no validators.
	ActiveValidators int             `json:"activeValidators"`
	TotalStaked      float64         `json:"totalStaked"`
	Validators       []ValidatorInfo `json:"validators"`
}

// setRoles names what each delegated account may do by its stake and operator,
// and counts the validators: at least the node minimum staked and a place
// among the largest account.MaxActiveStakingNodes. The addresses must still be
// the hex the node sends. Whether the stake has matured is not judged.
func setRoles(resp *ValidatorsResponse) {
	order := make([]int, 0, len(resp.Validators))
	for i := range resp.Validators {
		if op := resp.Validators[i].OperatorAddress; op != "" && strings.Trim(op, "0") != "" {
			order = append(order, i)
		}
	}
	sort.SliceStable(order, func(i, j int) bool {
		return resp.Validators[order[i]].TotalStaked > resp.Validators[order[j]].TotalStaked
	})
	resp.ActiveValidators = 0
	for _, i := range order {
		v := &resp.Validators[i]
		switch {
		case v.TotalStaked >= account.Int64toFloat64(common.MinStakingForNode) && resp.ActiveValidators < account.MaxActiveStakingNodes:
			v.Role = "validator"
			resp.ActiveValidators++
		case v.TotalStaked >= account.Int64toFloat64(common.MinStakingForAttester):
			v.Role = "attester"
		}
	}
}

func GetValidators(w http.ResponseWriter, r *http.Request) {
	reply := clientrpc.Call(SignMessage([]byte("VALS")))
	if bytes.Equal(reply, []byte("Timeout")) {
		jsonError(w, "Timeout", http.StatusGatewayTimeout)
		return
	}

	var resp ValidatorsResponse
	if err := json.Unmarshal(reply, &resp); err != nil {
		jsonError(w, "Failed to parse validators data", http.StatusInternalServerError)
		return
	}
	setRoles(&resp)
	for i := range resp.Validators {
		v := &resp.Validators[i]
		v.DelegatedAddressHex, v.DelegatedAddress = v.DelegatedAddress, textOfHex(v.DelegatedAddress)
		v.OperatorAddressHex, v.OperatorAddress = v.OperatorAddress, textOfHex(v.OperatorAddress)
		v.PendingOperatorAddressHex, v.PendingOperatorAddress = v.PendingOperatorAddress, textOfHex(v.PendingOperatorAddress)
	}

	jsonResponse(w, resp)
}

type BlockProducerStats struct {
	OperatorAddress    string `json:"operatorAddress"` // text, qwd2…
	OperatorAddressHex string `json:"operatorAddressHex"`
	BlocksProduced     int    `json:"blocksProduced"`
	LastBlockHeight    int64  `json:"lastBlockHeight"`
	LastBlockTime      int64  `json:"lastBlockTime"`
}

// maxValidatorBlocks bounds the full-block reads one request can order
// (S8-02); the explorer page asks for 10.
const maxValidatorBlocks = 50

func validatorBlocksCount(r *http.Request) int {
	if c, err := strconv.Atoi(r.URL.Query().Get("count")); err == nil && c > 0 && c <= maxValidatorBlocks {
		return c
	}
	return 10
}

func GetValidatorBlocks(w http.ResponseWriter, r *http.Request) {
	count := validatorBlocksCount(r)

	// Get current height
	reply := clientrpc.Call(SignMessage([]byte("STAT")))
	if bytes.Equal(reply, []byte("Timeout")) {
		jsonError(w, "Timeout", http.StatusGatewayTimeout)
		return
	}
	sm := statistics.GetStatsManager()
	st := sm.Stats
	if err := common.Unmarshal(reply, common.StatDBPrefix, &st); err != nil {
		jsonError(w, "Failed to get stats", http.StatusInternalServerError)
		return
	}
	currentHeight := st.Height

	producerMap := map[string]*BlockProducerStats{}
	var latestSupply float64

	for i := 0; i < count && currentHeight-int64(i) >= 0; i++ {
		h := currentHeight - int64(i)
		b := common.GetByteInt64(h)
		reply := clientrpc.Call(SignMessage(append([]byte("DETS"), b...)))
		if bytes.Equal(reply, []byte("Timeout")) {
			continue
		}
		if len(reply) < 3 || string(reply[:2]) != "BL" {
			continue
		}

		bb := blocks.Block{}
		bb, err := bb.GetFromBytes(reply[2:])
		if err != nil {
			continue
		}

		if i == 0 {
			latestSupply = account.Int64toFloat64(bb.BaseBlock.Supply)
		}

		operator := common.Address{}
		operator.Init(bb.BaseBlock.BaseHeader.OperatorAccount.GetBytes())
		opHex := operator.GetHex()

		if _, ok := producerMap[opHex]; !ok {
			producerMap[opHex] = &BlockProducerStats{
				OperatorAddress:    operator.Text(),
				OperatorAddressHex: opHex,
			}
		}
		ps := producerMap[opHex]
		ps.BlocksProduced++
		if ps.LastBlockHeight == 0 || h > ps.LastBlockHeight {
			ps.LastBlockHeight = h
			ps.LastBlockTime = bb.BaseBlock.BlockTimeStamp
		}
	}

	producers := []BlockProducerStats{}
	for _, ps := range producerMap {
		producers = append(producers, *ps)
	}

	jsonResponse(w, map[string]interface{}{
		"producers":     producers,
		"blocksScanned": count,
		"currentHeight": currentHeight,
		"supply":        latestSupply,
	})
}

func GetValidatorStakers(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseUint(r.URL.Query().Get("id"), 10, 8)
	if err != nil || id == 0 {
		jsonError(w, "Invalid delegated account", http.StatusBadRequest)
		return
	}
	var cursor [20]byte
	if after := r.URL.Query().Get("after"); after != "" {
		var err error
		if cursor, err = common.ParseAddressAny(after); err != nil {
			jsonError(w, "Invalid staker cursor", http.StatusBadRequest)
			return
		}
	}
	req := append([]byte("STKR"), byte(id))
	req = append(req, cursor[:]...)
	req = binary.LittleEndian.AppendUint16(req, 200)
	rows, more, err := account.DecodeStakers(clientrpc.Call(SignMessage(req)))
	if err != nil {
		jsonError(w, "Invalid staker page: "+err.Error(), http.StatusBadGateway)
		return
	}
	type row struct {
		Address    string  `json:"address"` // text, qwd2…
		AddressHex string  `json:"addressHex"`
		Stake      float64 `json:"stake"`
		Rewards    string  `json:"rewardsLine"`
	}
	stakers := make([]row, 0, len(rows))
	for _, entry := range rows {
		stakers = append(stakers, row{common.AddressText(entry.Staker), hex.EncodeToString(entry.Staker[:]), account.Int64toFloat64(entry.Stake), keyactions.RewardsLine(entry.Rewards, entry.Accrued)})
	}
	var next string
	if more {
		next = stakers[len(stakers)-1].Address
	}
	jsonResponse(w, map[string]interface{}{"stakers": stakers, "next": next})
}
