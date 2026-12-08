package account

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

func attesterTestOperator(id byte) common.Address {
	var a common.Address
	a.ByteValue[0] = id
	a.ByteValue[1] = 0xA7
	return a
}

// An attester is the operator of a delegated account that cannot produce,
// holding at least MinStakingForAttester, matured
// (docs/SPEC_attestation_difficulty.md).
func TestIsAttester(t *testing.T) {
	defer TakeWriterForTest()()

	logger.InitLogger()
	defer logger.CloseLogger()
	initTestStakingAccounts()
	op, delegator := attesterTestOperator(1), attesterTestOperator(2)
	if err := Stake(op.ByteValue, 200, common.MinStakingForAttester, 100, 1, true); err != nil {
		t.Fatal(err)
	}
	RecordTouchedOperatorCandidates(100)
	matured := 100 + common.MinNumberOfBlocksInStake + 1
	if !IsAttester(200, op, matured) {
		t.Fatal("the operator of a matured account at the attester minimum is not an attester")
	}
	if IsAttester(200, op, 101) {
		t.Fatal("an account funded in the parent block may attest")
	}
	if IsAttester(200, delegator, matured) {
		t.Fatal("an address that does not operate the account is an attester")
	}
	if IsAttester(201, op, matured) {
		t.Fatal("the operator of another account is an attester of this one")
	}
}

func TestBelowTheAttesterMinimumCannotAttest(t *testing.T) {
	defer TakeWriterForTest()()

	logger.InitLogger()
	defer logger.CloseLogger()
	initTestStakingAccounts()
	op := attesterTestOperator(3)
	if err := Stake(op.ByteValue, 200, common.MinStakingForAttester-1, 100, 1, true); err != nil {
		t.Fatal(err)
	}
	RecordTouchedOperatorCandidates(100)
	if IsAttester(200, op, 100+common.MinNumberOfBlocksInStake+1) {
		t.Fatal("an account below the attester minimum may attest")
	}
}

// A producer-eligible account is a validator, not an attester.
func TestAValidatorIsNotAnAttester(t *testing.T) {
	defer TakeWriterForTest()()

	logger.InitLogger()
	defer logger.CloseLogger()
	initTestStakingAccounts()
	op := attesterTestOperator(4)
	if err := Stake(op.ByteValue, 7, common.MinStakingForNode, 100, 1, true); err != nil {
		t.Fatal(err)
	}
	RecordTouchedOperatorCandidates(100)
	if !IsTop128StakingNode(7, op, 101) {
		t.Fatal("setup: the account is not a validator")
	}
	if IsAttester(7, op, 100+common.MinNumberOfBlocksInStake+1) {
		t.Fatal("a validator counts as an attester")
	}
}
