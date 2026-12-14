package oqs

import (
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/qwid-org/qwid-node/internal/networkprofile"
)

// FixedLengthSignatureSchemes are the liboqs signature schemes whose every
// signature has exactly length_signature bytes (stage 3E section 5,
// CRYPTOIMPL-02) AND whose name fits a block header's scheme-name field
// (sigNameLength, 20 bytes; GenerateBytesFromParams refuses a longer name, so
// such a scheme could never be in force - ruling R9: every SPHINCS+ variant,
// the cross-*-balanced variants and cross-rsdpg-*-small are left out, 33 of
// liboqs 0.13.0's 54 remain). liboqs exposes no such property - OQS_SIG
// carries only the maximum - so the list is compiled, sorted, and part of the
// protocol (it enters the genesis digest): adding a scheme is a deliberate
// consensus change. Falcon-512 and Falcon-1024 are
// variable-length (a compressed signature of up to 752 / 1462 bytes) and are
// not in it; their padded forms are. Only these schemes may be genesis
// defaults or voted in, so every scheme in force has exactly one signature
// length and every signature exactly one encoding.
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
	"cross-rsdp-128-fast",
	"cross-rsdp-128-small",
	"cross-rsdp-192-fast",
	"cross-rsdp-192-small",
	"cross-rsdp-256-fast",
	"cross-rsdp-256-small",
	"cross-rsdpg-128-fast",
	"cross-rsdpg-192-fast",
	"cross-rsdpg-256-fast",
}

// IsFixedLengthSignatureScheme reports whether name is in
// FixedLengthSignatureSchemes.
func IsFixedLengthSignatureScheme(name string) bool {
	i := sort.SearchStrings(FixedLengthSignatureSchemes, name)
	return i < len(FixedLengthSignatureSchemes) && FixedLengthSignatureSchemes[i] == name
}

// ProtocolSchemeAllowed is the new genesis and governance roster. The
// fixed-length table also describes historical keys used by recovery tools.
func ProtocolSchemeAllowed(name string) bool {
	if networkprofile.AddressBytes == 32 {
		return name == networkprofile.PrimarySignature || name == networkprofile.SpareSignature || name == "Falcon-padded-1024"
	}
	return IsFixedLengthSignatureScheme(name) && !strings.HasPrefix(name, "OV-")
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
