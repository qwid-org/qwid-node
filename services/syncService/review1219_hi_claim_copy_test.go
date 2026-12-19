package syncServices

import (
	"testing"
)

// Review 2026-12-19 (M2): the block hash of a `hi` was kept as a slice of the
// received message - up to a 16 MiB frame padded with an unknown field - in
// the height-claim table for 90 s. The claim keeps a copy of the 32 bytes.
func TestHeightClaimKeepsACopyOfTheHash(t *testing.T) {
	frame := make([]byte, 1<<20)
	for i := range frame[:32] {
		frame[i] = byte(i + 1)
	}
	addr := [4]byte{203, 0, 113, 77}
	recordPeerHeightClaim(addr, 42, frame[:32])
	t.Cleanup(func() {
		peerHeightClaimsMutex.Lock()
		delete(peerHeightClaims, addr)
		peerHeightClaimsMutex.Unlock()
	})
	peerHeightClaimsMutex.Lock()
	c := peerHeightClaims[addr]
	peerHeightClaimsMutex.Unlock()
	if cap(c.blockHash) != 32 {
		t.Fatalf("the claim holds a slice of capacity %d: it keeps the whole frame alive", cap(c.blockHash))
	}
	frame[0] = 0xff
	if c.blockHash[0] != 1 {
		t.Fatal("the claim's hash changed with the frame: it is not a copy")
	}
}
