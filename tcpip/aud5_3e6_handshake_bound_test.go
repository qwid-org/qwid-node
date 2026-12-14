package tcpip

import (
	"bytes"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
)

// Stage 3E section 8a ties the consensus bounds on a primary replacement
// (common.MaxPrimaryPubKeyHandshakeBytes, common.MaxPrimarySchemeHandshakeBytes)
// to this package's handshake frame: a primary key at the bound fits msg1, a
// key and signature at the bound fit msg2, and one byte more does not. A
// handshake change that shrinks the room fails here, never a scheme vote.

// handshakeKEMLengths: the public key and ciphertext of the KEM the bounds
// are computed for (ML-KEM-768: 1,184 and 1,088 bytes).
func handshakeKEMLengths(t *testing.T) (pub, ct int) {
	t.Helper()
	var kem oqs.KeyEncapsulation
	if err := kem.Init("ML-KEM-768", nil); err != nil {
		t.Skipf("liboqs has no ML-KEM-768: %v", err)
	}
	defer kem.Clean()
	d := kem.Details()
	if d.LengthPublicKey != 1184 || d.LengthCiphertext != 1088 {
		t.Fatalf("ML-KEM-768 lengths %d/%d, the bounds assume 1184/1088", d.LengthPublicKey, d.LengthCiphertext)
	}
	return d.LengthPublicKey, d.LengthCiphertext
}

// longestSchemeName: the bounds are computed for a name filling the 32-byte
// scheme-name field (protocol 3G-1), so they hold for every roster scheme.
var longestSchemeName = strings.Repeat("S", 32)

func TestHandshakeFitsPrimaryPubKeyBound(t *testing.T) {
	kemPub, _ := handshakeKEMLengths(t)
	msg1 := func(pubLen int) []byte {
		return encodeHello(NonceTopic, [8]byte{1, 2, 3, 4, 5, 6, 7, 8}, "ML-KEM-768", longestSchemeName,
			bytes.Repeat([]byte{7}, pubLen), make([]byte, 32), make([]byte, kemPub))
	}
	if n := len(msg1(common.MaxPrimaryPubKeyHandshakeBytes)); !helloWithinFrame(n, len("ML-KEM-768"), kemPub) {
		t.Fatalf("msg1 with a %d-byte key is %d bytes, over the %d-byte frame", common.MaxPrimaryPubKeyHandshakeBytes, n, maxHandshakeFrame)
	}
	if n := len(msg1(common.MaxPrimaryPubKeyHandshakeBytes + 1)); helloWithinFrame(n, len("ML-KEM-768"), kemPub) {
		t.Fatalf("msg1 with a key one byte over the bound is %d bytes and still fits: the bound is not tight", n)
	}
}

func TestHandshakeFitsPrimarySchemeBound(t *testing.T) {
	_, kemCt := handshakeKEMLengths(t)
	// The signature travels with its slot byte first (wallet.Sign output).
	msg2 := func(pubLen, sigLen int) []byte {
		return encodeResponse(longestSchemeName, bytes.Repeat([]byte{7}, pubLen), make([]byte, 32), make([]byte, kemCt), "",
			append([]byte{0}, bytes.Repeat([]byte{9}, sigLen)...))
	}
	for _, pub := range []int{32, 897, 5554, common.MaxPrimaryPubKeyHandshakeBytes} {
		sig := common.MaxPrimarySchemeHandshakeBytes - pub
		if n := len(msg2(pub, sig)); !responseWithinFrame(n, kemCt, 0) {
			t.Fatalf("msg2 with pub %d + sig %d is %d bytes, over the %d-byte frame", pub, sig, n, maxHandshakeFrame)
		}
		if n := len(msg2(pub, sig+1)); responseWithinFrame(n, kemCt, 0) {
			t.Fatalf("msg2 with pub %d + sig %d is %d bytes and still fits: the bound is not tight", pub, sig+1, n)
		}
	}
}
