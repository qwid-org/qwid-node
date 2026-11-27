package common

import "testing"

// Wallets do not read the genesis, so they cannot tell whether attestations
// are on: they let an operator stake down to the attester minimum and leave
// the verdict to the node (docs/SPEC_attestation_difficulty.md).
func TestWalletStakeMinimum(t *testing.T) {
	if WalletStakeMinimum(false) != MinStakingUser {
		t.Fatal("a plain stake's wallet minimum is not MinStakingUser")
	}
	if WalletStakeMinimum(true) != MinStakingForAttester {
		t.Fatal("an operator stake's wallet minimum is not MinStakingForAttester")
	}
}
