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

// Clients that decode blocks (explorer, webui, website, GUI) do not read the
// genesis; the node hands them its attestation parameters after the two
// encryption configs of its ENCR answer. Without them a client reads every
// block of a chain with attestations on as malformed.
func TestChainParamsRoundTrip(t *testing.T) {
	saved := [4]int64{AttestationSlots, AttestationProducerPerMille, AttestationBonusDenominator, MinStakingForAttester}
	t.Cleanup(func() {
		AttestationSlots, AttestationProducerPerMille, AttestationBonusDenominator, MinStakingForAttester = saved[0], saved[1], saved[2], saved[3]
	})
	AttestationSlots, AttestationProducerPerMille, AttestationBonusDenominator, MinStakingForAttester = 127, 900, 254, 7
	b := ChainParamsBytes()
	AttestationSlots, AttestationProducerPerMille, AttestationBonusDenominator, MinStakingForAttester = 0, 1, 2, 3
	if err := ApplyChainParams(b); err != nil {
		t.Fatal(err)
	}
	if AttestationSlots != 127 || AttestationProducerPerMille != 900 || AttestationBonusDenominator != 254 || MinStakingForAttester != 7 {
		t.Fatal("chain parameters did not survive the round trip")
	}
	// An older node sends nothing after the encryption configs: attestations off.
	AttestationSlots = 127
	if err := ApplyChainParams(nil); err != nil || AttestationsEnabled() {
		t.Fatalf("an answer without chain parameters left attestations on (err %v)", err)
	}
	if err := ApplyChainParams([]byte{0, 0, 0, 3, 1, 2, 3}); err == nil {
		t.Fatal("truncated chain parameters were accepted")
	}
}
