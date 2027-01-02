// Package qwidmobile is the surface of mobile/core that gomobile binds for
// the QWIDChain app: only strings, byte slices, int64 and bool cross it.
// Every error text starts with a code of core.Code and a colon; the app shows
// its own text for the code. Secrets cross only as byte slices, which the
// caller overwrites.
package qwidmobile

import (
	"encoding/hex"
	"errors"
	"os"
	"runtime"
	"strings"

	"github.com/qwid-org/qwid-node/mobile/core"
)

// Network is the chain a wallet signs for.
type Network struct{ n *core.Network }

// NewNetwork takes what GET /v1/network answered. maxGasPrice 0 when the API
// does not serve it.
func NewNetwork(chainTagHex string, chainId int64, primaryName, secondaryName string, primaryPaused bool, maxGasPrice int64) (*Network, error) {
	tag, err := hex.DecodeString(chainTagHex)
	if err != nil {
		return nil, &core.Error{Code: core.CodeNetworkInvalid, Detail: "the chain tag is not hex"}
	}
	n, err := core.NewNetwork(tag, chainId, primaryName, secondaryName, primaryPaused, maxGasPrice)
	if err != nil {
		return nil, err
	}
	return &Network{n}, nil
}

// MaxGasPrice is the highest gas price the wallet signs at.
func (n *Network) MaxGasPrice() int64 { return n.n.MaxGasPrice }

// NewPhrase is a fresh 24-word recovery phrase. Overwrite it after use.
func NewPhrase() ([]byte, error) { return core.NewPhrase() }

// CheckPhrase says whether a typed phrase is a valid recovery phrase.
func CheckPhrase(phrase []byte) error {
	seed, err := core.SeedFromPhrase(phrase)
	core.Zero(seed)
	return err
}

// Wallet holds the keys of one phrase in memory until Close.
type Wallet struct{ w *core.Wallet }

// OpenWallet derives the wallet's keys. Overwrite the phrase after the call.
func OpenWallet(net *Network, phrase []byte) (*Wallet, error) {
	if net == nil {
		return nil, &core.Error{Code: core.CodeNetworkInvalid, Detail: "no network"}
	}
	return OpenIdentity(net, phrase, "", "")
}

// OpenIdentity opens the wallet of the identity the phrase gives under the
// named schemes (empty: the network's), on a network that may have replaced
// either since. Overwrite the phrase after the call.
func OpenIdentity(net *Network, phrase []byte, identityPrimary, identitySecondary string) (*Wallet, error) {
	if net == nil {
		return nil, &core.Error{Code: core.CodeNetworkInvalid, Detail: "no network"}
	}
	w, err := core.OpenIdentity(net.n, phrase, identityPrimary, identitySecondary)
	if err != nil {
		return nil, err
	}
	return &Wallet{w}, nil
}

// FindIdentitySchemes is "primaryScheme,secondaryScheme": the schemes under
// which the phrase gives the two key ids (hex). wallet_mismatch when none.
func FindIdentitySchemes(phrase []byte, primaryKeyIdHex, secondaryKeyIdHex string) (string, error) {
	p, err := core.ParseHexAddress(primaryKeyIdHex)
	if err != nil {
		return "", err
	}
	s, err := core.ParseHexAddress(secondaryKeyIdHex)
	if err != nil {
		return "", err
	}
	a, b, err := core.FindIdentitySchemes(phrase, p, s)
	if err != nil {
		return "", err
	}
	return a + "," + b, nil
}

// CurrentKeyIDs is "primaryKeyId,secondaryKeyId" of the keys of the
// network's schemes: KeyIDs where no scheme was replaced.
func (w *Wallet) CurrentKeyIDs() string {
	p, s := w.w.CurrentKeyIDs()
	return hex.EncodeToString(p[:]) + "," + hex.EncodeToString(s[:])
}

// IdentitySchemes is "primaryScheme,secondaryScheme" of the identity's keys.
func (w *Wallet) IdentitySchemes() string {
	p, s := w.w.IdentitySchemes()
	return p + "," + s
}

// BuildRegisterSpare signs the pure registration of the identity key of
// that slot, by itself: the committed spare's way in, whatever is paused.
func (w *Wallet) BuildRegisterSpare(slotPrimary bool, gasPrice, height, sendingTime, nonce int64) (*SignedTx, error) {
	return signed(w.w.RegisterSpare(slotPrimary, gasPrice, height, sendingTime, nonce))
}

// BuildRegisterVouched signs the registration of that slot's key of the
// network's scheme, vouched for by the key of the other slot.
func (w *Wallet) BuildRegisterVouched(slotPrimary bool, gasPrice, height, sendingTime, nonce int64) (*SignedTx, error) {
	return signed(w.w.RegisterVouched(slotPrimary, gasPrice, height, sendingTime, nonce))
}

// RegistrationFee is what such a registration costs at a gas price.
func (w *Wallet) RegistrationFee(vouched, slotPrimary bool, gasPrice int64) int64 {
	return w.w.RegistrationGas(vouched, slotPrimary) * gasPrice
}

// RegistrationFee is the same without a wallet, for a quote: of an identity
// created under the named schemes (empty: the network's).
func (n *Network) RegistrationFee(identityPrimary, identitySecondary string, vouched, slotPrimary bool, gasPrice int64) (int64, error) {
	gas, err := core.RegistrationGasFor(n.n, identityPrimary, identitySecondary, vouched, slotPrimary)
	if err != nil {
		return 0, err
	}
	return gas * gasPrice, nil
}

// Address is the wallet's address, 40 hex digits.
func (w *Wallet) Address() string { a := w.w.Address(); return hex.EncodeToString(a[:]) }

// AddressText is the wallet's address as a person reads it: "qwd2…".
func (w *Wallet) AddressText() string { return core.AddressText(w.w.Address()) }

// KeyIDs is "primaryKeyId,secondaryKeyId" in hex, for the API's /keys query.
func (w *Wallet) KeyIDs() string {
	p, s := w.w.KeyIDs()
	return hex.EncodeToString(p[:]) + "," + hex.EncodeToString(s[:])
}

// SignedTx is a signed transaction.
type SignedTx struct{ t *core.Tx }

func (t *SignedTx) Bytes() []byte { return append([]byte(nil), t.t.Bytes...) }

// TxHash, not Hash: an Objective-C class already has a method named hash.
func (t *SignedTx) TxHash() string { return hex.EncodeToString(t.t.Hash[:]) }
func (t *SignedTx) Fee() int64     { return t.t.Fee }
func (t *SignedTx) Gas() int64     { return t.t.Gas }
func (t *SignedTx) Height() int64  { return t.t.Height }

// Contract is the address (qwd2…) a deployment will create, computed here; ""
// for any other transaction.
func (t *SignedTx) Contract() string {
	if t.t.Contract == [20]byte{} {
		return ""
	}
	return core.AddressText(t.t.Contract)
}

// BuildTransfer signs a transfer of amount base units.
func (w *Wallet) BuildTransfer(recipientHex string, amount, gasPrice, height, sendingTime, nonce int64) (*SignedTx, error) {
	to, err := core.ParseHexAddress(recipientHex)
	if err != nil {
		return nil, err
	}
	t, err := w.w.Transfer(to, amount, gasPrice, height, sendingTime, nonce)
	if err != nil {
		return nil, err
	}
	return &SignedTx{t}, nil
}

// BuildOpening signs the registration that opens the wallet's account.
func (w *Wallet) BuildOpening(gasPrice, height, sendingTime, nonce int64) (*SignedTx, error) {
	t, err := w.w.Opening(gasPrice, height, sendingTime, nonce)
	if err != nil {
		return nil, err
	}
	return &SignedTx{t}, nil
}

// BuildOpeningWithoutRecovery is BuildOpening without the recovery commitment;
// its fee is OpeningFee less 2,000 gas.
func (w *Wallet) BuildOpeningWithoutRecovery(gasPrice, height, sendingTime, nonce int64) (*SignedTx, error) {
	return signed(w.w.OpeningWithoutRecovery(gasPrice, height, sendingTime, nonce))
}

func signed(t *core.Tx, err error) (*SignedTx, error) {
	if err != nil {
		return nil, err
	}
	return &SignedTx{t}, nil
}

// BuildStake signs a stake of amount base units into delegated account n
// (1..255). Its fee is TransferFee.
func (w *Wallet) BuildStake(account int, amount, gasPrice, height, sendingTime, nonce int64) (*SignedTx, error) {
	return signed(w.w.Stake(account, amount, gasPrice, height, sendingTime, nonce))
}

// BuildUnstake signs the release of amount base units of the wallet's stake
// in delegated account n.
func (w *Wallet) BuildUnstake(account int, amount, gasPrice, height, sendingTime, nonce int64) (*SignedTx, error) {
	return signed(w.w.Unstake(account, amount, gasPrice, height, sendingTime, nonce))
}

// BuildWithdraw signs the withdrawal of amount base units of the wallet's
// rewards in delegated account n.
func (w *Wallet) BuildWithdraw(account int, amount, gasPrice, height, sendingTime, nonce int64) (*SignedTx, error) {
	return signed(w.w.WithdrawRewards(account, amount, gasPrice, height, sendingTime, nonce))
}

// hexData reads contract data, which crosses as hex digits like an address.
func hexData(s string) ([]byte, error) {
	b, err := hex.DecodeString(s)
	if err != nil {
		return nil, &core.Error{Code: core.CodeContractData, Detail: "contract data is hex digits"}
	}
	return b, nil
}

// BuildDeploy signs the deployment of initcode (hex, EncodeDeploy), declaring
// gas and sending the new contract amount base units. Its fee is gas x gasPrice.
func (w *Wallet) BuildDeploy(dataHex string, amount, gas, gasPrice, height, sendingTime, nonce int64) (*SignedTx, error) {
	data, err := hexData(dataHex)
	if err != nil {
		return nil, err
	}
	return signed(w.w.Deploy(data, amount, gas, gasPrice, height, sendingTime, nonce))
}

// BuildContractCall signs a call of a contract (40 hex digits) with call data
// (hex, EncodeCall), declaring gas and sending it amount base units. Its fee is
// gas x gasPrice.
func (w *Wallet) BuildContractCall(contractHex, dataHex string, amount, gas, gasPrice, height, sendingTime, nonce int64) (*SignedTx, error) {
	to, err := core.ParseHexAddress(contractHex)
	if err != nil {
		return nil, err
	}
	data, err := hexData(dataHex)
	if err != nil {
		return nil, err
	}
	return signed(w.w.CallContract(to, data, amount, gas, gasPrice, height, sendingTime, nonce))
}

// EncodeCall is the call data, in hex, of a function a person wrote
// ("transfer(address,uint256)", or ready call data as 0x…) with its arguments,
// one per line.
func EncodeCall(function, arguments string) (string, error) {
	b, err := core.EncodeCall(function, arguments)
	return hex.EncodeToString(b), err
}

// EncodeDeploy is the initcode, in hex: a contract's bytecode and the arguments
// of its constructor, one per line, by the constructor's types.
func EncodeDeploy(bytecode, types, arguments string) (string, error) {
	b, err := core.EncodeDeploy(bytecode, types, arguments)
	return hex.EncodeToString(b), err
}

// DecodeResult reads what a function returned (hex), one value per line, by the
// types in the second pair of brackets of its signature; "" when it has none.
func DecodeResult(function, outputHex string) (string, error) {
	b, err := hexData(outputHex)
	if err != nil {
		return "", err
	}
	return core.DecodeResult(function, b)
}

// ContractMinGas is the least gas a deployment of data (deploy), or a call
// with it, may declare.
func ContractMinGas(deploy bool, dataHex string) (int64, error) {
	b, err := hexData(dataHex)
	return core.ContractMinGas(deploy, b), err
}

// ContractGasEstimate is a guess from the size of data alone, for when the API
// cannot simulate. It can be too low.
func ContractGasEstimate(deploy bool, dataHex string) (int64, error) {
	b, err := hexData(dataHex)
	return core.ContractGasEstimate(deploy, b), err
}

// ContractMaxGas is the most gas one transaction may declare.
func ContractMaxGas() int64 { return core.MaxContractGas }

// TransferFee is what a transfer costs at a gas price, without signing one.
func TransferFee(gasPrice int64) int64 { return core.TransferGas * gasPrice }

// OpeningFee is what this wallet's opening costs at a gas price.
func (w *Wallet) OpeningFee(gasPrice int64) int64 { return w.w.OpeningGas() * gasPrice }

// Close wipes the keys.
func (w *Wallet) Close() { w.w.Close() }

// SetHome makes dir the home directory the core's logger writes under
// (dir/.qwid/logs, should liboqs ever log). Android sets HOME before the
// library loads; on iOS the core is linked into the app and its runtime has
// copied the environment before the app runs, and the container's root is
// not writable, so the host calls this first with a directory of its own, as
// does a desktop. Windows names the home directory USERPROFILE.
// It changes them for the WHOLE process, not only for the core: the host
// resolves every folder it needs (support folder, settings, vault, lock)
// before this call, since a lookup afterwards would follow the new HOME.
// An error text starts with internal.
func SetHome(dir string) error {
	if dir == "" {
		return &core.Error{Code: core.CodeInternal, Detail: "no home directory"}
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return &core.Error{Code: core.CodeInternal, Detail: "home directory: " + err.Error()}
	}
	names := []string{"HOME"}
	if runtime.GOOS == "windows" {
		names = append(names, "USERPROFILE")
	}
	for _, name := range names {
		if err := os.Setenv(name, dir); err != nil {
			return &core.Error{Code: core.CodeInternal, Detail: "home directory: " + err.Error()}
		}
	}
	return nil
}

// SelfTest checks liboqs and the built-in known answers on this device.
func SelfTest() error { return core.SelfTest() }

// WordsWithPrefix lists, comma-separated, at most max words of the phrase
// word list starting with prefix; "" when there are none.
func WordsWithPrefix(prefix string, max int) string {
	return strings.Join(core.WordsWithPrefix(prefix, max), ",")
}

// ParseAmount turns "1.5" into base units.
func ParseAmount(text string) (int64, error) { return core.ParseAmount(text) }

// FormatAmount turns base units into "1.5".
func FormatAmount(units int64) string { return core.FormatAmount(units) }

// ValidRecipient is "" when coins may be sent from senderHex to the address a
// person gave as recipientText ("qwd2…" or 0x…; ParseAddress),
// else the code of the reason.
func ValidRecipient(recipientText, senderHex string) string {
	to, err := core.ParseAddress(recipientText)
	if err != nil {
		var e *core.Error
		if errors.As(err, &e) {
			return string(e.Code)
		}
		return string(core.CodeRecipientFormat)
	}
	from, err := core.ParseHexAddress(senderHex)
	if err != nil {
		return string(core.CodeRecipientFormat)
	}
	return string(core.RecipientRefusal(to, from))
}

// AddressText is the text form ("qwd2…") of an address given as 40 hex digits.
func AddressText(addressHex string) (string, error) {
	a, err := core.ParseHexAddress(addressHex)
	if err != nil {
		return "", err
	}
	return core.AddressText(a), nil
}

// KeyIdText is the text form ("qwdkey2…") of a key id given as 40 hex digits.
func KeyIdText(keyIdHex string) (string, error) {
	a, err := core.ParseHexAddress(keyIdHex)
	if err != nil {
		return "", err
	}
	return core.KeyIDText(a), nil
}

// ParseAddress reads an address a person typed, pasted or scanned ("qwd2…"
// or 0x and 40 hex digits) and returns its 40 hex digits; the error carries
// the code of the reason (address_bare_hex, address_checksum, address_key_id,
// address_version, recipient_format).
func ParseAddress(text string) (string, error) {
	a, err := core.ParseAddress(text)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(a[:]), nil
}
