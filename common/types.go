package common

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/logger"
	"sync"
	"sync/atomic"
)

const (
	AddressLength   int = 20
	HashLength      int = 32
	ShortHashLength int = 8
)

type EncryptionConfig struct {
	mu               sync.RWMutex // Using RWMutex for more granular locking
	pubKeyLength     int32
	privateKeyLength int32
	signatureLength  int32
	sigName          string
	isPaused         int32 // Using int32 for atomic operations
	// Secondary config
	pubKeyLength2     int32
	privateKeyLength2 int32
	signatureLength2  int32
	sigName2          string
	isPaused2         int32
}

// Initialised at package-variable initialisation, which Go runs before any
// init() and before any caller can reach an accessor. This is what makes the
// direct dereferences throughout this file safe: SigName, PrivateKeyLength and
// the twenty-odd accessors beside them read the pointer WITHOUT going through
// GetEncryptionConfigInstance, so a nil here would be a panic rather than the
// lazy initialisation the getter suggests. Eager initialisation removes that
// whole class of bug at once, and removes the data race the getter's
// check-then-assign would otherwise have if two goroutines found it nil.
var encryptionConfigInstance = newEncryptionConfig()

func GetEncryptionConfigInstance() *EncryptionConfig {
	return encryptionConfigInstance
}

// newEncryptionConfig builds the starting configuration from the scheme
// definitions in crypto/oqs, which are the single source of truth for them.
//
// These values used to be written out again here as literals. They were dead:
// init() in const.go overwrites both instances from oqs.NewConfigEnc1/2 before
// anything reads them, so the copy here could only ever disagree silently with
// the definition that actually takes effect — and it would disagree the first
// time somebody changed the scheme in one place and not the other.
func newEncryptionConfig() *EncryptionConfig {
	enc1 := oqs.NewConfigEnc1()
	enc2 := oqs.NewConfigEnc2()
	return &EncryptionConfig{
		pubKeyLength:      int32(enc1.PubKeyLength),
		privateKeyLength:  int32(enc1.PrivateKeyLength),
		signatureLength:   int32(enc1.SignatureLength),
		sigName:           enc1.SigName,
		isPaused:          boolToInt32(enc1.IsPaused),
		pubKeyLength2:     int32(enc2.PubKeyLength),
		privateKeyLength2: int32(enc2.PrivateKeyLength),
		signatureLength2:  int32(enc2.SignatureLength),
		sigName2:          enc2.SigName,
		isPaused2:         boolToInt32(enc2.IsPaused),
	}
}

func boolToInt32(b bool) int32 {
	if b {
		return 1
	}
	return 0
}

// SetEncryption sets one slot of this process's configuration: what the node
// signs and generates keys with, and the defaults its tools show. It keeps no
// "previous" configuration: that was process history, different on every
// node, and it let a key of the scheme this process last replaced pass the
// length check. A key's length is judged against the parent block's schemes
// (IsValidPubKeyLength, GOV-04).
func SetEncryption(sigName string, pubKeyLength, privateKeyLength, signatureLength int, isPaused, primary bool) {
	GetEncryptionConfigInstance().SetEncryption(sigName, pubKeyLength, privateKeyLength, signatureLength, isPaused, primary)
}

func (ec *EncryptionConfig) SetEncryption(sigName string, pubKeyLength, privateKeyLength, signatureLength int, isPaused, primary bool) {

	ec.mu.Lock()
	defer ec.mu.Unlock()

	if primary {
		ec.sigName = sigName
		ec.pubKeyLength = int32(pubKeyLength)
		ec.privateKeyLength = int32(privateKeyLength)
		ec.signatureLength = int32(signatureLength)
		if isPaused {
			atomic.StoreInt32(&ec.isPaused, 1)
		} else {
			atomic.StoreInt32(&ec.isPaused, 0)
		}
	} else {
		ec.sigName2 = sigName
		ec.pubKeyLength2 = int32(pubKeyLength)
		ec.privateKeyLength2 = int32(privateKeyLength)
		ec.signatureLength2 = int32(signatureLength)
		if isPaused {
			atomic.StoreInt32(&ec.isPaused2, 1)
		} else {
			atomic.StoreInt32(&ec.isPaused2, 0)
		}
	}
}

func SigName() string {
	encryptionConfigInstance.mu.RLock()
	defer encryptionConfigInstance.mu.RUnlock()
	return encryptionConfigInstance.sigName
}

func SigName2() string {
	encryptionConfigInstance.mu.RLock()
	defer encryptionConfigInstance.mu.RUnlock()
	return encryptionConfigInstance.sigName2
}

func SetIsPaused(isPaused, primary bool) {
	if primary {
		if isPaused {
			atomic.StoreInt32(&encryptionConfigInstance.isPaused, 1)
		} else {
			atomic.StoreInt32(&encryptionConfigInstance.isPaused, 0)
		}
	} else {
		if isPaused {
			atomic.StoreInt32(&encryptionConfigInstance.isPaused2, 1)
		} else {
			atomic.StoreInt32(&encryptionConfigInstance.isPaused2, 0)
		}
	}
}

func IsPaused() bool {
	var paused *int32
	paused = &encryptionConfigInstance.isPaused
	return atomic.LoadInt32(paused) == 1
}

// IsPaused2 reports whether the SPARE scheme is out of use. It is DERIVED from
// the primary's state rather than stored, so that exactly one scheme is usable
// at any moment and never zero.
//
// The spare exists to take over when the primary is paused: while the primary
// works, the spare must be inert (nobody signs with an algorithm held in
// reserve), and the moment the primary is paused the spare must become usable —
// otherwise nothing can sign, and since votes travel in signed nonce
// transactions and their outcome is recorded by a signed block, a pause with no
// live scheme could never be lifted or resolved.
//
// The isPaused2 FIELD is still written by SetEncryption and still serialised, so
// the wire format and the stored config are unchanged; it simply no longer
// decides whether the spare is live. The secondary slot carries WHICH algorithm
// the spare is, never WHETHER it is on.
func IsPaused2() bool {
	return !IsPaused()
}

func PubKeyLength() int {
	encryptionConfigInstance.mu.RLock()
	defer encryptionConfigInstance.mu.RUnlock()
	return int(encryptionConfigInstance.pubKeyLength)
}

func PubKeyLength2() int {
	encryptionConfigInstance.mu.RLock()
	defer encryptionConfigInstance.mu.RUnlock()
	return int(encryptionConfigInstance.pubKeyLength2)
}

// SchemeOfSlot is the scheme of the given slot of a configuration whose
// primary slot carries sigName and secondary slot sigName2.
func SchemeOfSlot(primary bool, sigName, sigName2 string) string {
	if primary {
		return sigName
	}
	return sigName2
}

func PrivateKeyLength() int {
	encryptionConfigInstance.mu.RLock()
	defer encryptionConfigInstance.mu.RUnlock()
	return int(encryptionConfigInstance.privateKeyLength)
}

func PrivateKeyLength2() int {
	encryptionConfigInstance.mu.RLock()
	defer encryptionConfigInstance.mu.RUnlock()
	return int(encryptionConfigInstance.privateKeyLength2)
}

func SignatureLength() int {
	encryptionConfigInstance.mu.RLock()
	defer encryptionConfigInstance.mu.RUnlock()
	return int(encryptionConfigInstance.signatureLength)
}

func SignatureLength2() int {
	encryptionConfigInstance.mu.RLock()
	defer encryptionConfigInstance.mu.RUnlock()
	return int(encryptionConfigInstance.signatureLength2)
}

func (a PubKey) GetLength() int {
	if PubKeyLength() == PubKeyLength2() {
		logger.GetLogger().Fatal("pubkey length in bytes cannot be equal")
	}
	return len(a.ByteValue)
}

func (p PrivKey) GetLength() int {
	return len(p.ByteValue)
}

func (s Signature) GetLength() int {
	return len(s.ByteValue)
}

func (a Address) GetLength() int {
	return AddressLength
}

func (a Hash) GetLength() int {
	return HashLength
}

func (a ShortHash) GetLength() int {
	return ShortHashLength
}

type Address struct {
	ByteValue [AddressLength]byte `json:"byte_value"`
	Primary   bool                `json:"primary"`
}

func (a *Address) Init(b []byte) error {
	if len(b) != AddressLength && len(b) != AddressLength+1 {
		return fmt.Errorf("error Address initialization with wrong length, should be %v", AddressLength)
	}
	if len(b) == AddressLength+1 {
		a.Primary = b[0] == 0
		b = b[1:]
	} else {
		a.Primary = true
	}
	copy(a.ByteValue[:], b[:])
	return nil
}

func BytesToAddress(b []byte) (Address, error) {
	var a Address
	err := a.Init(b)
	if err != nil {
		logger.GetLogger().Println("Cannot init Address")
		return a, err
	}
	return a, nil
}


func (a *Address) GetBytes() []byte {
	return a.ByteValue[:]
}

func (a *Address) GetBytesWithPrimary() []byte {
	fb := []byte{0}
	if !a.Primary {
		fb = []byte{1}
	}
	return append(fb, a.ByteValue[:]...)
}

func (a *Address) GetHex() string {
	return hex.EncodeToString(a.ByteValue[:])
}

type PubKey struct {
	ByteValue []byte `json:"byte_value"`
	// Scheme is the name of the key's signature scheme (protocol 3G-1): a
	// key is identified by it, never by its length.
	Scheme      string  `json:"scheme,omitempty"`
	Address     Address `json:"address"`
	MainAddress Address `json:"mainAddress"`
	Primary     bool    `json:"primary"`
}

// Init makes pk the key b of the signature scheme `scheme` in the given slot,
// registered to mainAddress. Its id is KeyID(scheme, b). The slot is the
// caller's knowledge (a wallet knows which of its two keys this is); consensus
// takes an enclosed key's slot from the parent's names (NamedKeyInSlots).
func (pk *PubKey) Init(scheme string, primary bool, b []byte, mainAddress Address) error {
	// A key shorter than an address cannot be one under any scheme.
	if len(b) <= AddressLength {
		return fmt.Errorf("public key is %v bytes, too short to be a key under any scheme", len(b))
	}
	addr, err := KeyID(scheme, b)
	if err != nil {
		return err
	}
	addr.Primary = primary
	pk.ByteValue = b[:]
	pk.Scheme = scheme
	pk.Primary = primary
	pk.Address = addr
	pk.MainAddress = mainAddress
	return nil
}

func (pk PubKey) GetBytes() []byte {
	return pk.ByteValue[:]
}

// WireBytes is the key as a transaction encloses it: LB(scheme) ‖ key
// (EncodeNamedKey), nothing when there is no key.
func (pk PubKey) WireBytes() []byte {
	if len(pk.ByteValue) == 0 {
		return nil
	}
	return EncodeNamedKey(pk.Scheme, pk.ByteValue)
}

func (pk PubKey) GetHex() string {
	return hex.EncodeToString(pk.GetBytes())
}

func (pk PubKey) GetMainAddress() Address {
	return pk.MainAddress
}

func (pk PubKey) GetAddress() Address {
	return pk.Address
}

type PrivKey struct {
	ByteValue []byte  `json:"byte_value"`
	Address   Address `json:"address"`
	Primary   bool    `json:"primary"`
}

func (pk *PrivKey) Init(b []byte, address Address, primary bool) error {
	// CW-H6: reject empty key bytes, which would otherwise silently create an
	// unusable key. Strict length equality is intentionally NOT enforced here:
	// callers legitimately pass variable-length material (mnemonic-restored keys,
	// zero-padded buffers, or shorter keys while an encryption scheme is paused),
	// all of which are truncated to the exact secret-key length by the caller.
	if len(b) == 0 {
		return fmt.Errorf("private key initialization with empty bytes")
	}
	pk.Primary = primary
	pk.ByteValue = b[:]
	pk.Address = address
	return nil
}

// Cleanse zeroes the in-memory secret-key bytes and drops the reference. Call at
// logout/wipe so a decrypted post-quantum secret key does not linger in memory
// (CW-H2). Plain zero-loop, mirroring the CW-C4 password wipe.
func (pk *PrivKey) Cleanse() {
	for i := range pk.ByteValue {
		pk.ByteValue[i] = 0
	}
	pk.ByteValue = nil
}

func (pk PrivKey) GetBytes() []byte {
	return pk.ByteValue[:]
}

func (pk PrivKey) GetHex() string {
	return hex.EncodeToString(pk.GetBytes())
}

func (pk PrivKey) GetAddress() Address {
	return pk.Address
}

type Signature struct {
	ByteValue []byte  `json:"byte_value"`
	Address   Address `json:"address"`
	Primary   bool    `json:"primary"`
}

func (s *Signature) Init(b []byte, address Address) error {
	MAX_VALUE := 65536
	if len(b) == 0 {
		return fmt.Errorf("error Signature initialization with wrong length, should be %v %v", SignatureLength(), len(b))
	}
	// The flag is exactly 0 or 1 (stage 3E section 5): any other is refused at
	// decode, never read as the secondary slot.
	primary, ok := SignatureFlag(b)
	if !ok {
		return fmt.Errorf("error Signature initialization: slot flag %d is neither 0 (primary) nor 1 (secondary)", b[0])
	}
	if len(b) > MAX_VALUE {
		return fmt.Errorf("error Signature initialization with wrong length, should be %v %v", MAX_VALUE, len(b))
	}
	s.ByteValue = b[:]
	s.Address = address
	s.Primary = primary
	return nil
}

func (s Signature) GetBytes() []byte {
	return s.ByteValue[:]
}

func (s Signature) GetHex() string {
	return hex.EncodeToString(s.GetBytes())
}

func (s Signature) GetAddress() Address {
	return s.Address
}

type Hash [HashLength]byte
type ShortHash [ShortHashLength]byte

func (h *Hash) Set(b []byte) {
	copy(h[:], b[:])
}

func (h Hash) GetBytes() []byte {
	return h[:]
}

func (h Hash) GetHex() string {
	return hex.EncodeToString(h.GetBytes())
}
func (h *ShortHash) Set(b []byte) {
	copy(h[:], b[:])
}
func (h ShortHash) GetBytes() []byte {
	return h[:]
}

func (h ShortHash) GetHex() string {
	return hex.EncodeToString(h.GetBytes())
}

// GetByteInt32 converts an int32 value to a byte slice.
func GetByteInt32(u int32) []byte {
	tmp := make([]byte, 4)
	binary.LittleEndian.PutUint32(tmp, uint32(u))
	return tmp
}

// GetByteInt16 converts an int16 value to a byte slice.
func GetByteInt16(u int16) []byte {
	tmp := make([]byte, 2)
	binary.LittleEndian.PutUint16(tmp, uint16(u))
	return tmp
}

// GetByteInt64 converts an int64 value to a byte slice.
func GetByteInt64(u int64) []byte {
	tmp := make([]byte, 8)
	binary.LittleEndian.PutUint64(tmp, uint64(u))
	return tmp
}

// GetByteInt64 converts an int64 value to a byte slice.
func GetByteUInt64(u uint64) []byte {
	tmp := make([]byte, 8)
	binary.LittleEndian.PutUint64(tmp, u)
	return tmp
}

// GetInt64FromByte converts a byte slice to an int64 value.
func GetInt64FromByte(bs []byte) int64 {
	return int64(binary.LittleEndian.Uint64(bs))
}

// GetInt32FromByte converts a byte slice to an int32 value.
func GetInt32FromByte(bs []byte) int32 {
	return int32(binary.LittleEndian.Uint32(bs))
}

// GetInt16FromByte converts a byte slice to an int16 value.
func GetInt16FromByte(bs []byte) int16 {
	return int16(binary.LittleEndian.Uint16(bs))
}

func EmptyHash() Hash {
	tmp := make([]byte, 32)
	h := Hash{}
	(&h).Set(tmp)
	return h
}

func EmptyAddress() Address {
	a := Address{}
	tmp := make([]byte, AddressLength+1)
	err := a.Init(tmp)
	if err != nil {
		return Address{}
	}
	return a
}

func EmptySignature() Signature {
	s := Signature{}
	tmp := make([]byte, SignatureLength()+1)
	s.Init(tmp, EmptyAddress())
	return s
}

// HexPrefix returns at most n characters of a hex string, appending an ellipsis
// when it had to cut.
//
// It exists because truncating with a bare s[:n] panics whenever the value is
// shorter than expected, and "shorter than expected" is routine here: a
// transaction without a public key carries an EMPTY byte slice, not a nil one,
// once it has been through JSON — so a nil check lets it past and the slice
// expression brings the process down. That is how displaying the details of an
// ordinary transfer crashed the Web UI.
func HexPrefix(s string, n int) string {
	if n < 0 || len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
