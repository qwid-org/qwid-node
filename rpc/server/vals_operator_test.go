package serverrpc

import (
	"encoding/hex"
	"encoding/json"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

// VALS names as operator the staker consensus selects - the operational
// staker with the largest stake - not whichever one the map hands out last.
// The explorer matches block producers to validators by this address.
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
	var reply []byte
	handleVALS(nil, &reply)
	var resp struct {
		Validators []struct {
			ID              int    `json:"id"`
			OperatorAddress string `json:"operatorAddress"`
		} `json:"validators"`
	}
	if err := json.Unmarshal(reply, &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Validators) != 1 || resp.Validators[0].OperatorAddress != hex.EncodeToString(big[:]) {
		t.Fatalf("VALS operator = %+v, want %x", resp.Validators, big)
	}
}
