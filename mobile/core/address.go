package core

import "encoding/hex"

const identityDomain = "QWID-identity-v1"

// KeyID is a public key's 20-byte id (the bytes of common.PubKeyToAddress).
func KeyID(pub []byte) [20]byte { return hash160(pub) }

// IdentityAddress is the address of the identity whose slot-1 and slot-2 key
// ids are first and second (common.IdentityAddress).
func IdentityAddress(first, second [20]byte) [20]byte {
	return hash160(LB([]byte(identityDomain)), first[:], second[:])
}

// recoveryAddress is common's reserved address of one kind: 18 bytes 0xFF,
// 'R', the kind.
func recoveryAddress(kind byte) (a [20]byte) {
	for i := 0; i < 18; i++ {
		a[i] = 0xFF
	}
	a[18], a[19] = 'R', kind
	return a
}

var (
	recoveryBindAddress   = recoveryAddress('B')
	recoveryRevealAddress = recoveryAddress('R')
	recoveryCommitAddress = recoveryAddress('C')
	keyRegisterAddress    = recoveryAddress('K')
)

// isDelegated: a delegated-account address is a 16-bit id followed by zeros
// (staking 1..255, rewards 256..511, DEX pools above).
func isDelegated(a [20]byte) bool {
	if a[0] == 0 && a[1] == 0 {
		return false
	}
	for _, b := range a[2:] {
		if b != 0 {
			return false
		}
	}
	return true
}

// RecipientRefusal says why a plain transfer must not go to an address, as a
// code; "" when it may. The wallet sends coins to people only: the zero
// address, the recovery and key-registration addresses, every delegated
// account (a transfer there is a stake, a withdrawal or a DEX order) and the
// sender itself are refused.
func RecipientRefusal(to, sender [20]byte) Code {
	switch {
	case to == [20]byte{}, isDelegated(to),
		to == recoveryBindAddress, to == recoveryRevealAddress, to == recoveryCommitAddress, to == keyRegisterAddress:
		return CodeRecipientReserved
	case to == sender:
		return CodeRecipientSelf
	}
	return ""
}

// ParseAddress reads an address as exactly 40 hex digits.
func ParseAddress(text string) (a [20]byte, err error) {
	b, herr := hex.DecodeString(text)
	if herr != nil || len(text) != 40 {
		return a, errf(CodeRecipientFormat, "an address is 40 hex digits")
	}
	copy(a[:], b)
	return a, nil
}
