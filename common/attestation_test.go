package common

import (
	"os"
	"os/exec"
	"testing"
)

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
	saved := [3]int64{AttestationSlots, AttestationProducerPerMille, MinStakingForAttester}
	t.Cleanup(func() {
		AttestationSlots, AttestationProducerPerMille, MinStakingForAttester = saved[0], saved[1], saved[2]
	})
	AttestationSlots, AttestationProducerPerMille, MinStakingForAttester = 127, 900, 7
	b := ChainParamsBytes()
	AttestationSlots, AttestationProducerPerMille, MinStakingForAttester = 0, 1, 3
	if err := ApplyChainParams(b); err != nil {
		t.Fatal(err)
	}
	if AttestationSlots != 127 || AttestationProducerPerMille != 900 || MinStakingForAttester != 7 {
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

// Stage 3E: the chain parameters are 24 bytes - slots, producer per mille,
// attester minimum (the bonus denominator is gone) - and any other length is
// refused: fewer, and the 32-byte answer of a pre-3E node, whose fields would
// be misread (final wave D1).
func TestChainParams24Bytes(t *testing.T) {
	saved := [3]int64{AttestationSlots, AttestationProducerPerMille, MinStakingForAttester}
	t.Cleanup(func() {
		AttestationSlots, AttestationProducerPerMille, MinStakingForAttester = saved[0], saved[1], saved[2]
	})
	AttestationSlots, AttestationProducerPerMille, MinStakingForAttester = 254, 900, 100_000_000_000
	v, rest, err := BytesWithLenToBytes(ChainParamsBytes())
	if err != nil || len(rest) != 0 {
		t.Fatalf("decode: %v, %d trailing bytes", err, len(rest))
	}
	if len(v) != 24 {
		t.Fatalf("chain parameters are %d bytes, want 24", len(v))
	}
	if GetInt64FromByte(v[0:8]) != 254 || GetInt64FromByte(v[8:16]) != 900 || GetInt64FromByte(v[16:24]) != 100_000_000_000 {
		t.Fatal("chain parameters are not slots, per mille, attester minimum")
	}
	if err := ApplyChainParams(BytesToLenAndBytes(v[:23])); err == nil {
		t.Fatal("23 bytes of chain parameters were accepted")
	}
	old := append(append([]byte{}, v...), GetByteInt64(1_000_000)...) // a pre-3E node's 32 bytes
	AttestationSlots, AttestationProducerPerMille, MinStakingForAttester = 1, 2, 3
	if err := ApplyChainParams(BytesToLenAndBytes(old)); err == nil {
		t.Fatal("32 bytes of chain parameters were accepted")
	}
	if AttestationSlots != 1 || AttestationProducerPerMille != 2 || MinStakingForAttester != 3 {
		t.Fatal("a refused answer changed the chain parameters")
	}
}

func TestDefaultLargeSyncRequiresPeerQuorum(t *testing.T) {
	if os.Getenv("MIN_PEERS_FOR_LARGE_SYNC") != "" {
		// An explicitly empty environment value takes precedence over .env.
		// Re-run package initialization so even configured CI runs exercise the default.
		t.Setenv("MIN_PEERS_FOR_LARGE_SYNC", "")
		out, err := exec.Command(os.Args[0], "-test.run=^TestDefaultLargeSyncRequiresPeerQuorum$").CombinedOutput()
		if err != nil {
			t.Fatalf("default configuration: %s (%v)", out, err)
		}
		return
	}
	if MinPeersForLargeSync != 3 {
		t.Fatalf("default large-sync quorum is %d", MinPeersForLargeSync)
	}
}
