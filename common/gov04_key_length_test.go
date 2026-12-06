package common

import (
	"testing"

	"github.com/qwid-org/qwid-node/crypto/oqs"
)

// GOV-04: a key's length is the length of the scheme of its slot in the
// configuration it is judged against - the parent block's, passed by name -
// and never the process-wide one, whose "previous scheme" was whatever this
// process happened to replay last.

func needSchemes(t *testing.T, names ...string) {
	t.Helper()
	for _, n := range names {
		if _, err := oqs.PubKeyLength(n); err != nil {
			t.Skipf("liboqs has no %s: %v", n, err)
		}
	}
}

// withEncryptionHistory runs SetEncryption over steps, a node's history of
// applied configurations, and restores the starting configuration afterwards.
func withEncryptionHistory(t *testing.T, steps ...[2]string) {
	t.Helper()
	cur := GetEncryptionConfigInstance()
	p, pl, ppriv, psig := cur.sigName, int(cur.pubKeyLength), int(cur.privateKeyLength), int(cur.signatureLength)
	s, sl, spriv, ssig := cur.sigName2, int(cur.pubKeyLength2), int(cur.privateKeyLength2), int(cur.signatureLength2)
	paused := IsPaused()
	t.Cleanup(func() {
		SetEncryption(p, pl, ppriv, psig, paused, true)
		SetEncryption(s, sl, spriv, ssig, false, false)
		SetEncryption(p, pl, ppriv, psig, paused, true)
		SetEncryption(s, sl, spriv, ssig, false, false)
	})
	for _, st := range steps {
		primary := st[0] == "primary"
		l, err := oqs.PubKeyLength(st[1])
		if err != nil {
			t.Skipf("liboqs has no %s: %v", st[1], err)
		}
		SetEncryption(st[1], l, 1, 1, false, primary)
	}
}

func TestGOV04LengthIgnoresTheProcessHistory(t *testing.T) {
	const prim, spare = "Falcon-padded-512", "MAYO-2"
	needSchemes(t, prim, spare, "MAYO-1", "Falcon-1024")
	mayo1, _ := oqs.PubKeyLength("MAYO-1")
	falcon1024, _ := oqs.PubKeyLength("Falcon-1024")
	judge := func() [4]bool {
		return [4]bool{
			IsValidPubKeyLength(897, true, prim, spare),
			IsValidPubKeyLength(4912, false, prim, spare),
			IsValidPubKeyLength(mayo1, false, prim, spare),
			IsValidPubKeyLength(falcon1024, true, prim, spare),
		}
	}
	want := [4]bool{true, true, false, false}
	histories := map[string][][2]string{
		"started on the current schemes": {{"primary", prim}, {"secondary", spare}},
		// Replayed a spare replacement MAYO-1 -> MAYO-2: the process keeps
		// MAYO-1 as the spare's "previous" scheme.
		"synced through a spare replacement": {{"secondary", "MAYO-1"}, {"secondary", spare}},
		// Mid-batch: the process still runs the scheme the parent replaced.
		"still on the replaced primary": {{"primary", "Falcon-1024"}},
	}
	for name, h := range histories {
		t.Run(name, func(t *testing.T) {
			withEncryptionHistory(t, h...)
			if got := judge(); got != want {
				t.Fatalf("judged %v, want %v", got, want)
			}
		})
	}
}

// Falcon-512 and Falcon-padded-512 share a key length: with both in force a
// 897-byte key is a key of either slot, and of neither when no slot runs a
// scheme of that length.
func TestGOV04LengthOfTheSlotsScheme(t *testing.T) {
	needSchemes(t, "Falcon-512", "Falcon-padded-512", "MAYO-2")
	if !IsValidPubKeyLength(897, true, "Falcon-padded-512", "Falcon-512") ||
		!IsValidPubKeyLength(897, false, "Falcon-padded-512", "Falcon-512") {
		t.Fatal("a key of the shared length was refused in a slot running a scheme of that length")
	}
	if IsValidPubKeyLength(897, false, "Falcon-padded-512", "MAYO-2") {
		t.Fatal("a primary-length key was accepted in the spare slot")
	}
	if IsValidPubKeyLength(897, true, "no-such-scheme", "MAYO-2") {
		t.Fatal("a length was accepted for a scheme liboqs does not know")
	}
}

// The slot of a key is told by its length in the given configuration, not
// by the slot PubKey.Init picked from the process's.
func TestGOV04PubKeyInSlots(t *testing.T) {
	needSchemes(t, "Falcon-padded-512", "MAYO-2", "Falcon-1024")
	l1024, _ := oqs.PubKeyLength("Falcon-1024")
	key := make([]byte, l1024)
	key[0] = 7
	var pk PubKey
	if err := pk.Init(key, Address{}); err != nil {
		t.Fatal(err)
	}
	if pk.Primary {
		t.Fatal("setup: the process runs Falcon-1024 as its primary")
	}
	got, err := PubKeyInSlots(pk, "Falcon-1024", "MAYO-2")
	want, _ := PubKeyToAddress(key, true)
	if err != nil || !got.Primary || got.Address != want {
		t.Fatalf("PubKeyInSlots = slot1 %v, id %v (%v); want slot 1 and the slot-1 id", got.Primary, got.Address.GetHex(), err)
	}
	if got, err := PubKeyInSlots(pk, "Falcon-padded-512", "MAYO-2"); err == nil {
		t.Fatalf("a key of no slot's scheme was placed in slot 1=%v", got.Primary)
	}
	l2, _ := oqs.PubKeyLength("MAYO-2")
	pk.ByteValue = make([]byte, l2)
	if got, err := PubKeyInSlots(pk, "Falcon-1024", "MAYO-2"); err != nil || got.Primary {
		t.Fatalf("a MAYO-2 key was not placed in slot 2: %v", err)
	}
}
