package serverrpc

import (
	"encoding/hex"
	"encoding/json"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

// VALS names as operator the one consensus stores for the next block (stage
// 2C; recorded as the operational staker with the largest own stake), not
// whichever staker the map hands out last. The explorer matches block
// producers to validators by this address.
func TestVALSNamesTheOperatorConsensusSelects(t *testing.T) {
	logger.InitLogger()
	for i := 0; i < 256; i++ {
		account.StakingAccounts[i] = account.StakingAccountsType{
			AllStakingAccounts: make(map[[common.AddressLength]byte]account.StakingAccount),
		}
	}
	big, small := [common.AddressLength]byte{0xB1}, [common.AddressLength]byte{0x51}
	for k := 0; k < 30; k++ { // map order varies: try many small operational stakers
		small[1] = byte(k)
		account.StakingAccounts[7].AllStakingAccounts[small] = account.StakingAccount{
			Address: small, StakedBalance: 1_000_000_000, OperationalAccount: true, OperationalSince: 1,
		}
	}
	account.StakingAccounts[7].AllStakingAccounts[big] = account.StakingAccount{
		Address: big, StakedBalance: common.MinStakingForNode, OperationalAccount: true, OperationalSince: 1,
	}
	account.RecordOperatorCandidate(7, 0)
	resp := callVALS(t)
	if len(resp.Validators) != 1 || resp.Validators[0].OperatorAddress != hex.EncodeToString(big[:]) {
		t.Fatalf("VALS operator = %+v, want %x", resp.Validators, big)
	}
	if resp.Validators[0].PendingOperatorAddress != "" || resp.Validators[0].PendingOperatorFrom != 0 {
		t.Fatalf("VALS shows a pending change where none is recorded: %+v", resp.Validators[0])
	}

	// A larger operational stake is recorded: VALS keeps the operator and
	// appends the operator to be and the height it takes effect.
	bigger := [common.AddressLength]byte{0xB2}
	account.StakingAccounts[7].AllStakingAccounts[bigger] = account.StakingAccount{
		Address: bigger, StakedBalance: 2 * common.MinStakingForNode, OperationalAccount: true, OperationalSince: 2,
	}
	account.RecordOperatorCandidate(7, 50)
	resp = callVALS(t)
	v := resp.Validators[0]
	if v.OperatorAddress != hex.EncodeToString(big[:]) || v.PendingOperatorAddress != hex.EncodeToString(bigger[:]) ||
		v.PendingOperatorFrom != 50+common.OperatorChangeDelayBlocks {
		t.Fatalf("VALS with a recorded change = %+v", v)
	}
}

type valsReply struct {
	Validators []struct {
		ID                     int    `json:"id"`
		OperatorAddress        string `json:"operatorAddress"`
		PendingOperatorAddress string `json:"pendingOperatorAddress"`
		PendingOperatorFrom    int64  `json:"pendingOperatorFrom"`
	} `json:"validators"`
}

func callVALS(t *testing.T) valsReply {
	t.Helper()
	var reply []byte
	handleVALS(nil, &reply)
	var resp valsReply
	if err := json.Unmarshal(reply, &resp); err != nil {
		t.Fatal(err)
	}
	return resp
}
