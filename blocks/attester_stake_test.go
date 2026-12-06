package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

// With attestations on, a stake flagged "Intend to be an Operator" needs only
// MinStakingForAttester (docs/SPEC_attestation_difficulty.md); every other
// stake still needs MinStakingUser. Check and apply agree (F-TX-03/04).
func TestOperatorStakeNeedsOnlyTheAttesterMinimum(t *testing.T) {
	logger.InitLogger()
	k := registeredStageBKey(t)
	initTestAccounts()
	initTestStaking()
	withFreshHeldPools(t)
	blk := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 100}}}
	amount := common.MinStakingForAttester
	stake := func(marker byte, operator bool) (bool, error) {
		account.Accounts.AllAccounts[k.addr.ByteValue] = account.Account{Address: k.addr.ByteValue, Balance: 100 * common.MinStakingUser}
		initTestStaking()
		tx := transferTx(t, k.addr, common.GetDelegatedAccountAddress(200), amount, common.EmptyHash(), marker)
		if operator {
			tx.TxData.OptData = []byte{1}
		}
		_ = tx.CalcHashAndSet()
		return CheckStakingTransaction(tx, 0, account.GetBalance(tx.TxParam.Sender.ByteValue), blk), ProcessTransaction(tx, 100, 1000)
	}
	common.AttestationSlots = 127
	t.Cleanup(func() { common.AttestationSlots = 0 })
	if ok, err := stake(1, true); !ok || err != nil {
		t.Fatalf("an operator stake at the attester minimum was refused: check=%v apply=%v", ok, err)
	}
	if got := account.GetStakingAccountByAddressBytes(k.addr.GetBytes(), 200).StakedBalance; got != amount {
		t.Fatalf("staked %d, want %d", got, amount)
	}
	if ok, err := stake(2, false); ok || err == nil {
		t.Fatalf("a plain stake below MinStakingUser passed: check=%v apply=%v", ok, err)
	}
	common.AttestationSlots = 0
	if ok, err := stake(3, true); ok || err == nil {
		t.Fatalf("with attestations off an operator stake below MinStakingUser passed: check=%v apply=%v", ok, err)
	}
}
