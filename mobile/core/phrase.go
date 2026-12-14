package core

import (
	"crypto/rand"
	"crypto/sha512"
	"io"
	"strings"

	"github.com/wonabru/bip39"
	"golang.org/x/crypto/hkdf"
)

// Pinned by wallet/mnemonic_seed.go: changing any of them restores another
// wallet from the same phrase.
const (
	PhraseWords   = 24
	keySeedLength = 64
	hkdfSalt      = "qwid-wallet-v1"
)

// Zero overwrites b.
func Zero(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

// NewPhrase makes a fresh 24-word recovery phrase from the system's random
// source (wallet.NewMnemonic24). The caller zeroes it.
func NewPhrase() ([]byte, error) {
	entropy := make([]byte, 32)
	if _, err := rand.Read(entropy); err != nil {
		return nil, errf(CodeInternal, "the system gave no random bytes")
	}
	defer Zero(entropy)
	m, err := bip39.NewMnemonic(entropy)
	if err != nil {
		return nil, errf(CodeInternal, "cannot build a recovery phrase")
	}
	return []byte(m), nil
}

// SeedFromPhrase checks a phrase as a person types it - any letter case, any
// white space between the words - and gives its 64-byte BIP39 seed
// (wallet.SeedFromMnemonic, which takes lower-case words). No error names a
// word of the phrase.
func SeedFromPhrase(phrase []byte) ([]byte, error) {
	words := strings.Fields(strings.ToLower(string(phrase)))
	if len(words) != PhraseWords {
		return nil, errf(CodePhraseWordCount, "a recovery phrase has %d words, got %d", PhraseWords, len(words))
	}
	text := strings.Join(words, " ")
	if !bip39.IsMnemonicValid(text) {
		return nil, errf(CodePhraseUnknownWord, "a word of the phrase is not in the word list")
	}
	// IsMnemonicValid checks the words only; this checks the checksum bits.
	if _, err := bip39.MnemonicToByteArray(text); err != nil {
		return nil, errf(CodePhraseChecksum, "the phrase's checksum is wrong: a word is mistyped or out of place")
	}
	return bip39.NewSeed(text, ""), nil
}

// KeySeed derives the seed of one key from the phrase's seed, by scheme name
// and role (wallet.DeriveKeySeed).
func KeySeed(seed []byte, scheme string, primary bool) []byte {
	role := "secondary"
	if primary {
		role = "primary"
	}
	info := append(append([]byte(scheme), 0x00), role...)
	out := make([]byte, keySeedLength)
	if _, err := io.ReadFull(hkdf.New(sha512.New, seed, []byte(hkdfSalt), info), out); err != nil {
		panic("hkdf: " + err.Error()) // 64 of 16320 available bytes cannot fail
	}
	return out
}
