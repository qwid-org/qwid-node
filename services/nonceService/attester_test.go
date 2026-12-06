package nonceServices

import (
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

func attesterSetup(t *testing.T) (validator, attester common.Address) {
	t.Helper()
	logger.InitLogger()
	for i := 0; i < 256; i++ {
		account.StakingAccounts[i] = account.StakingAccountsType{
			AllStakingAccounts: make(map[[common.AddressLength]byte]account.StakingAccount),
		}
	}
	validator.ByteValue[0], attester.ByteValue[0] = 0x71, 0x72
	if err := account.Stake(validator.GetBytes(), common.MinStakingForNode, 100, 1, 1, true, 0, 0); err != nil {
		t.Fatal(err)
	}
	if err := account.Stake(attester.GetBytes(), common.MinStakingForAttester, 100, 1, 200, true, 0, 0); err != nil {
		t.Fatal(err)
	}
	account.RecordTouchedOperatorCandidates(100)
	saved := common.AttestationSlots
	common.AttestationSlots = 127
	t.Cleanup(func() { common.AttestationSlots = saved })
	return validator, attester
}

// A nonce comes from a validator (price, votes, proof), an attester (an
// attestation only) or nobody the node acts on.
func TestNonceSenderRole(t *testing.T) {
	validator, attester := attesterSetup(t)
	h := int64(100 + common.MinNumberOfBlocksInStake + 1)
	if r := nonceSenderRole(1, validator, h); r != roleValidator {
		t.Fatalf("validator's role = %v", r)
	}
	if r := nonceSenderRole(200, attester, h); r != roleAttester {
		t.Fatalf("attester's role = %v", r)
	}
	if r := nonceSenderRole(201, attester, h); r != roleNone {
		t.Fatalf("an attester naming another account got role %v", r)
	}
	common.AttestationSlots = 0
	if r := nonceSenderRole(200, attester, h); r != roleNone {
		t.Fatalf("with attestations off the attester got role %v", r)
	}
}

// An attester with a registered key may emit nonces; it may not produce.
func TestAttesterMayEmitButNotProduce(t *testing.T) {
	_, attester := attesterSetup(t)
	h := int64(100 + common.MinNumberOfBlocksInStake + 1)
	if !isEligibleEmitter(attester, 200, true, h) {
		t.Fatal("a registered attester may not emit nonces")
	}
	if isEligibleEmitter(attester, 200, false, h) {
		t.Fatal("an attester without a registered key may emit nonces")
	}
	if isEligibleProducer(attester, 200, true, h) {
		t.Fatal("an attester may produce")
	}
	common.AttestationSlots = 0
	if isEligibleEmitter(attester, 200, true, h) {
		t.Fatal("with attestations off an attester may emit nonces")
	}
}
