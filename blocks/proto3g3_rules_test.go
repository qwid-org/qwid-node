package blocks

import (
	"errors"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
)

// Protocol 3G-3: a lock paid into another address's stake carries no OptData
// - a validity rule now (Verify), not only pool and producer policy. With
// OptData the EVM stage moved the amount to the recipient and the native
// stage staked it and debited the sender again (audit 2026-12-19 round 4, E1).
func TestVerifyRefusesAThirdPartyLockWithOptData(t *testing.T) {
	defer account.TakeWriterForTest()()
	y, last := stakingFixture(t)
	x := anotherRegisteredKey(t)
	setBalance(x.addr, 5*common.MinStakingUser)

	plain := thirdPartyLock(t, x, y.addr, common.MinStakingUser, 1)
	if !plain.VerifyAsOf(common.SigName(), common.SigName2(), false, false, last.GetHeader().Height) {
		t.Fatal("control: a third-party lock without OptData does not verify")
	}
	bad := thirdPartyLock(t, x, y.addr, common.MinStakingUser, 2)
	bad.TxData.OptData = []byte{1}
	bad.GasUsage = bad.MinGasUsage()
	x.sign(t, &bad)
	if bad.VerifyAsOf(common.SigName(), common.SigName2(), false, false, last.GetHeader().Height) {
		t.Fatal("a third-party lock carrying OptData verifies: its amount moves twice")
	}
}

// Protocol 3G-3 (review 2026-12-19, M3): the DEX judged a token's transfer by
// "did not revert" alone. A token whose transfer returns false (paused,
// blacklisted) moved nothing, and the seller was still paid from the pool.
// A return that is not empty must be a 32-byte word that is not zero.
func TestDexTokenCallRefusesAFalseReturn(t *testing.T) {
	sender := evmTestSender(t)
	bl := Block{BaseBlock: BaseBlock{BaseHeader: BaseHeader{Height: 10}}}
	ret32 := func(v byte) []byte { // PUSH1 v PUSH1 0 MSTORE PUSH1 32 PUSH1 0 RETURN
		return []byte{0x60, v, 0x60, 0x00, 0x52, 0x60, 0x20, 0x60, 0x00, 0xf3}
	}
	for name, c := range map[string]struct {
		code []byte
		ok   bool
	}{
		"returns false":   {ret32(0), false},
		"returns true":    {ret32(1), true},
		"returns nothing": {[]byte{0x00}, true}, // STOP: the template token's transfer
		"returns 1 byte":  {[]byte{0x60, 0x01, 0x60, 0x00, 0x53, 0x60, 0x01, 0x60, 0x00, 0xf3}, false},
	} {
		addr := evm05Deploy(t, sender, c.code, 1)
		_, _, _, _, err := EvaluateSCDex(addr, sender, []byte{1, 2, 3, 4}, evmDeployTx(sender, nil, 100000, 2), bl)
		if c.ok && err != nil {
			t.Errorf("%s: the token call failed: %v", name, err)
		}
		if !c.ok {
			if !errors.Is(err, ErrDexTokenCallRefused) {
				t.Errorf("%s: the token call answered %v, want ErrDexTokenCallRefused", name, err)
			}
			if err != nil && !isEVMExecutionError(err) {
				t.Errorf("%s: the refusal is block-fatal; it must skip the order", name)
			}
		}
	}
}
