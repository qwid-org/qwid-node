package oqs

import (
	"fmt"
	"sort"
	"strings"
	"sync"
)

// FixedLengthSignatureSchemes are the liboqs signature schemes whose every
// signature has exactly length_signature bytes (stage 3E section 5,
// CRYPTOIMPL-02) AND whose name fits a block header's scheme-name field
// (sigNameLength, 32 bytes since protocol 3G-1; GenerateBytesFromParams
// refuses a longer name): all 54 fixed-length schemes of liboqs 0.13.0.
// liboqs exposes no such property - OQS_SIG carries only the maximum - so the
// list is compiled, sorted, and gives each scheme its exact signature length
// (SignatureLengthOf). Falcon-512 and Falcon-1024 are variable-length (a
// compressed signature of up to 752 / 1462 bytes) and are not in it; their
// padded forms are. Which of these a chain may RUN is ProtocolSchemes.
var FixedLengthSignatureSchemes = []string{
	"Dilithium2",
	"Dilithium3",
	"Dilithium5",
	"Falcon-padded-1024",
	"Falcon-padded-512",
	"MAYO-1",
	"MAYO-2",
	"MAYO-3",
	"MAYO-5",
	"ML-DSA-44",
	"ML-DSA-65",
	"ML-DSA-87",
	"OV-III",
	"OV-III-pkc",
	"OV-III-pkc-skc",
	"OV-Ip",
	"OV-Ip-pkc",
	"OV-Ip-pkc-skc",
	"OV-Is",
	"OV-Is-pkc",
	"OV-Is-pkc-skc",
	"OV-V",
	"OV-V-pkc",
	"OV-V-pkc-skc",
	"SPHINCS+-SHA2-128f-simple",
	"SPHINCS+-SHA2-128s-simple",
	"SPHINCS+-SHA2-192f-simple",
	"SPHINCS+-SHA2-192s-simple",
	"SPHINCS+-SHA2-256f-simple",
	"SPHINCS+-SHA2-256s-simple",
	"SPHINCS+-SHAKE-128f-simple",
	"SPHINCS+-SHAKE-128s-simple",
	"SPHINCS+-SHAKE-192f-simple",
	"SPHINCS+-SHAKE-192s-simple",
	"SPHINCS+-SHAKE-256f-simple",
	"SPHINCS+-SHAKE-256s-simple",
	"cross-rsdp-128-balanced",
	"cross-rsdp-128-fast",
	"cross-rsdp-128-small",
	"cross-rsdp-192-balanced",
	"cross-rsdp-192-fast",
	"cross-rsdp-192-small",
	"cross-rsdp-256-balanced",
	"cross-rsdp-256-fast",
	"cross-rsdp-256-small",
	"cross-rsdpg-128-balanced",
	"cross-rsdpg-128-fast",
	"cross-rsdpg-128-small",
	"cross-rsdpg-192-balanced",
	"cross-rsdpg-192-fast",
	"cross-rsdpg-192-small",
	"cross-rsdpg-256-balanced",
	"cross-rsdpg-256-fast",
	"cross-rsdpg-256-small",
}

// IsFixedLengthSignatureScheme reports whether name is in
// FixedLengthSignatureSchemes.
func IsFixedLengthSignatureScheme(name string) bool {
	i := sort.SearchStrings(FixedLengthSignatureSchemes, name)
	return i < len(FixedLengthSignatureSchemes) && FixedLengthSignatureSchemes[i] == name
}

// longNamedProtocolSchemes are the roster's schemes whose names need the
// 32-byte field: the two SPHINCS+ variants with the smallest signature
// (7,856 bytes). They are the only SPHINCS+ signatures a slot can hold: the
// nonce signature budget (blocks.NonceSignatureBudgetRefusal) leaves about
// 16 KB for both signatures of a validator nonce, which a 192s (16,224) or a
// larger signature exceeds alone.
var longNamedProtocolSchemes = map[string]bool{
	"SPHINCS+-SHA2-128s-simple":  true,
	"SPHINCS+-SHAKE-128s-simple": true,
}

// ProtocolSchemeAllowed is the genesis and governance roster (a protocol
// constant: adding a scheme is a consensus change): the fixed-length schemes
// with names of at most 20 bytes but the OV variants, and the two SPHINCS+
// 128s variants. The fixed-length table also describes schemes outside it.
func ProtocolSchemeAllowed(name string) bool {
	if !IsFixedLengthSignatureScheme(name) {
		return false
	}
	if len(name) > 20 {
		return longNamedProtocolSchemes[name]
	}
	return !strings.HasPrefix(name, "OV-")
}

func ProtocolSchemes() []string {
	var schemes []string
	for _, name := range FixedLengthSignatureSchemes {
		if ProtocolSchemeAllowed(name) {
			schemes = append(schemes, name)
		}
	}
	return schemes
}

var (
	signatureLengthCacheMu sync.RWMutex
	signatureLengthCache   = map[string]int{}
)

// SignatureLengthOf is the exact length, in bytes, of every signature of the
// named scheme (liboqs' length_signature, without QWID's slot flag). A scheme
// outside FixedLengthSignatureSchemes has no exact length and is an error, as
// is one this liboqs build does not enable. Cached like PubKeyLength: the
// verification paths ask on every signature.
func SignatureLengthOf(sigName string) (int, error) {
	signatureLengthCacheMu.RLock()
	l, ok := signatureLengthCache[sigName]
	signatureLengthCacheMu.RUnlock()
	if ok {
		return l, nil
	}
	if !IsFixedLengthSignatureScheme(sigName) {
		return 0, fmt.Errorf("signature scheme %q is not a fixed-length scheme", sigName)
	}
	var signer Signature
	defer signer.Clean()
	if err := signer.Init(sigName, nil); err != nil {
		return 0, err
	}
	l = signer.Details().MaxLengthSignature
	signatureLengthCacheMu.Lock()
	signatureLengthCache[sigName] = l
	signatureLengthCacheMu.Unlock()
	return l, nil
}
