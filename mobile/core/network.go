package core

import (
	"slices"

	"github.com/qwid-org/qwid-node/crypto/oqs"
)

// DefaultMaxGasPrice is the node's compiled bound of a gas price
// (common.MaxGasPrice), used when the API does not serve the network's.
const DefaultMaxGasPrice = 100000

// Scheme is one signature scheme of the chain.
type Scheme struct {
	Name      string
	PubKeyLen int
	SigLen    int
}

// Network is the chain a wallet signs for, as the API's /v1/network gives it.
type Network struct {
	ChainTag      [32]byte
	ChainID       int16
	Primary       Scheme
	Secondary     Scheme
	PrimaryPaused bool
	MaxGasPrice   int64
}

func schemeOf(name string) (Scheme, error) {
	if !slices.Contains(oqs.ProtocolSchemes(), name) {
		return Scheme{}, errf(CodeNetworkInvalid, "%q is not a signature scheme of the protocol", name)
	}
	sigLen, err := oqs.SignatureLengthOf(name)
	if err != nil {
		return Scheme{}, errf(CodeNetworkInvalid, "%q: %v", name, err)
	}
	var s oqs.Signature
	if err := s.Init(name, nil); err != nil {
		return Scheme{}, errf(CodeNetworkInvalid, "this liboqs does not provide %q", name)
	}
	defer s.Clean()
	return Scheme{Name: name, PubKeyLen: s.Details().LengthPublicKey, SigLen: sigLen}, nil
}

// NewNetwork checks what the API said about the chain. The secondary scheme is
// live exactly while the primary is paused. maxGasPrice <= 0 (an API started
// without the genesis file) becomes DefaultMaxGasPrice.
func NewNetwork(chainTag []byte, chainID int64, primaryName, secondaryName string, primaryPaused bool, maxGasPrice int64) (*Network, error) {
	n := &Network{PrimaryPaused: primaryPaused, MaxGasPrice: maxGasPrice}
	if len(chainTag) != 32 {
		return nil, errf(CodeNetworkInvalid, "a chain tag is 32 bytes, got %d", len(chainTag))
	}
	copy(n.ChainTag[:], chainTag)
	if n.ChainTag == [32]byte{} {
		return nil, errf(CodeNetworkInvalid, "the chain tag is zero")
	}
	if chainID < 1 || chainID > 32767 {
		return nil, errf(CodeNetworkInvalid, "chain id %d is outside 1..32767", chainID)
	}
	n.ChainID = int16(chainID)
	var err error
	if n.Primary, err = schemeOf(primaryName); err != nil {
		return nil, err
	}
	if n.Secondary, err = schemeOf(secondaryName); err != nil {
		return nil, err
	}
	// A key is identified by its scheme's name (protocol 3G-1), so two schemes
	// of one public-key length may hold the two slots; only one scheme in both
	// is refused, as genesis refuses it.
	if n.Primary.Name == n.Secondary.Name {
		return nil, errf(CodeNetworkInvalid, "%s is named in both slots", n.Primary.Name)
	}
	if n.MaxGasPrice <= 0 {
		n.MaxGasPrice = DefaultMaxGasPrice
	}
	return n, nil
}
