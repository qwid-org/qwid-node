package core

import (
	_ "embed"
	"encoding/hex"
	"encoding/json"

	"github.com/qwid-org/qwid-node/crypto/oqs"
)

//go:embed testdata/vectors.json
var vectorsJSON []byte

// Vectors are known answers of this package, made by the node's own packages
// on a desktop (vectors_test.go) and replayed on the phone by SelfTest: a
// liboqs or a build that derives other keys or other bytes there is caught
// before the wallet shows an address.
type Vectors struct {
	ChainTag  string   `json:"chainTag"`
	ChainID   int64    `json:"chainId"`
	Primary   string   `json:"primary"`
	Secondary string   `json:"secondary"`
	Wallets   []Vector `json:"wallets"`
	// AddressTexts: addresses with their text forms, from the node's codec.
	AddressTexts []AddressTextVector `json:"addressTexts"`
}

// AddressTextVector is one address as hex, as "qwd2…" and as a key id.
type AddressTextVector struct {
	Hex   string `json:"hex"`
	Text  string `json:"text"`
	KeyID string `json:"keyId"`
}

type Vector struct {
	Phrase       string   `json:"phrase"`
	Address      string   `json:"address"`
	PrimaryKey   string   `json:"primaryKeyId"`
	SecondaryKey string   `json:"secondaryKeyId"`
	Commitment   string   `json:"recoveryCommitment"`
	Transfer     VectorTx `json:"transfer"`
	Opening      VectorTx `json:"opening"`
	Stake        VectorTx `json:"stake"`
	Unstake      VectorTx `json:"unstake"`
	Withdraw     VectorTx `json:"withdraw"`
	// RegisterSpare: the secondary key's pure registration. RegisterVouched:
	// the secondary key vouched for by the primary; its proof of possession is
	// a randomized signature, so the vector pins gas and fee, not a hash.
	RegisterSpare   VectorTx `json:"registerSpare"`
	RegisterVouched VectorTx `json:"registerVouched"`
	// Deploy: token-shaped initcode, at the least gas. Call: a contract call
	// that sends coins, at the size estimate.
	Deploy VectorTx `json:"deploy"`
	Call   VectorTx `json:"call"`
}

type VectorTx struct {
	To          string `json:"to,omitempty"`
	Account     int    `json:"account,omitempty"` // the delegated account of a staking vector
	Data        string `json:"data,omitempty"`    // initcode or calldata, hex
	Amount      int64  `json:"amount,omitempty"`
	GasPrice    int64  `json:"gasPrice"`
	Height      int64  `json:"height"`
	SendingTime int64  `json:"sendingTime"`
	Nonce       int64  `json:"nonce"`
	Hash        string `json:"hash"`
	Gas         int64  `json:"gas"`
	Fee         int64  `json:"fee"`
}

// EmbeddedVectors decodes the vectors built into this package.
func EmbeddedVectors() (Vectors, error) {
	var v Vectors
	if err := json.Unmarshal(vectorsJSON, &v); err != nil || len(v.Wallets) == 0 {
		return v, errf(CodeSelfTestVectors, "the built-in vectors do not decode")
	}
	return v, nil
}

// checkLibrary: the liboqs version, without ending the process, and the known
// answers of the given schemes.
func checkLibrary(schemes ...string) error {
	if _, err := oqs.CheckLiboqsVersion(oqs.OQSVersion()); err != nil {
		return errf(CodeSelfTestLiboqs, "%v", err)
	}
	if err := oqs.EnsureSchemesInForce(schemes...); err != nil {
		return errf(CodeSelfTestLiboqs, "%v", err)
	}
	if err := oqs.KnownAnswerRefusal(); err != nil {
		return errf(CodeSelfTestLiboqs, "%v", err)
	}
	return nil
}

// CheckRoster reports a scheme of the protocol's roster this liboqs build
// lacks (enabled is oqs.IsSigEnabled). The chain can vote any roster scheme
// in; a phone whose library was built without one could not sign after such
// a vote, so the app refuses to start on it.
func CheckRoster(enabled func(name string) bool) error {
	for _, name := range oqs.ProtocolSchemes() {
		if !enabled(name) {
			return errf(CodeSelfTestLiboqs, "this build of liboqs lacks the signature scheme %s", name)
		}
	}
	return nil
}

// SelfTest checks this build on this device: liboqs (its version, the whole
// roster present, the known answers), then every vector.
func SelfTest() error {
	if err := CheckRoster(oqs.IsSigEnabled); err != nil {
		return err
	}
	v, err := EmbeddedVectors()
	if err != nil {
		return err
	}
	return v.Replay()
}

// Replay derives every wallet of v and builds its transactions; any
// difference is a selftest_vectors error naming what differed, never a secret.
func (v Vectors) Replay() error {
	if err := checkLibrary(v.Primary, v.Secondary); err != nil {
		return err
	}
	tag, err := hex.DecodeString(v.ChainTag)
	if err != nil {
		return errf(CodeSelfTestVectors, "the vectors' chain tag does not decode")
	}
	net, err := NewNetwork(tag, v.ChainID, v.Primary, v.Secondary, false, 0)
	if err != nil {
		return err
	}
	for i, x := range v.Wallets {
		if err := x.replay(net); err != nil {
			return errf(CodeSelfTestVectors, "wallet %d: %s", i, err)
		}
	}
	if len(v.AddressTexts) == 0 {
		return errf(CodeSelfTestVectors, "the vectors hold no address text")
	}
	for i, x := range v.AddressTexts {
		a, err := ParseHexAddress(x.Hex)
		if err != nil || AddressText(a) != x.Text || KeyIDText(a) != x.KeyID {
			return errf(CodeSelfTestVectors, "address text %d differs", i)
		}
		if back, err := ParseAddress(x.Text); err != nil || back != a {
			return errf(CodeSelfTestVectors, "address text %d does not read back", i)
		}
	}
	return nil
}

type mismatch string

func (m mismatch) Error() string { return string(m) + " differs from the known answer" }

func (x Vector) replay(net *Network) error {
	w, err := OpenWallet(net, []byte(x.Phrase))
	if err != nil {
		return mismatch("the wallet")
	}
	defer w.Close()
	a := w.Address()
	k1, k2 := w.KeyIDs()
	c, err := w.RecoveryCommitment()
	switch {
	case err != nil:
		return mismatch("the recovery commitment")
	case hex.EncodeToString(k1[:]) != x.PrimaryKey:
		return mismatch("the primary key")
	case hex.EncodeToString(k2[:]) != x.SecondaryKey:
		return mismatch("the secondary key")
	case hex.EncodeToString(a[:]) != x.Address:
		return mismatch("the address")
	case hex.EncodeToString(c[:]) != x.Commitment:
		return mismatch("the recovery commitment")
	}
	to, err := ParseHexAddress(x.Transfer.To)
	if err != nil {
		return mismatch("the vector's recipient")
	}
	t := x.Transfer
	tx, err := w.Transfer(to, t.Amount, t.GasPrice, t.Height, t.SendingTime, t.Nonce)
	if err != nil || hex.EncodeToString(tx.Hash[:]) != t.Hash || tx.Gas != t.Gas || tx.Fee != t.Fee {
		return mismatch("the transfer")
	}
	o := x.Opening
	tx, err = w.Opening(o.GasPrice, o.Height, o.SendingTime, o.Nonce)
	if err != nil || hex.EncodeToString(tx.Hash[:]) != o.Hash || tx.Gas != o.Gas || tx.Fee != o.Fee {
		return mismatch("the opening")
	}
	for _, s := range []struct {
		name  string
		v     VectorTx
		build func(n int, amount, gasPrice, height, sendingTime, nonce int64) (*Tx, error)
	}{{"the stake", x.Stake, w.Stake}, {"the unstake", x.Unstake, w.Unstake}, {"the reward withdrawal", x.Withdraw, w.WithdrawRewards}} {
		tx, err = s.build(s.v.Account, s.v.Amount, s.v.GasPrice, s.v.Height, s.v.SendingTime, s.v.Nonce)
		if err != nil || hex.EncodeToString(tx.Hash[:]) != s.v.Hash || tx.Gas != s.v.Gas || tx.Fee != s.v.Fee {
			return mismatch(s.name)
		}
	}
	r := x.RegisterSpare
	tx, err = w.RegisterSpare(false, r.GasPrice, r.Height, r.SendingTime, r.Nonce)
	if err != nil || hex.EncodeToString(tx.Hash[:]) != r.Hash || tx.Gas != r.Gas || tx.Fee != r.Fee {
		return mismatch("the spare key's registration")
	}
	r = x.RegisterVouched
	tx, err = w.RegisterVouched(false, r.GasPrice, r.Height, r.SendingTime, r.Nonce)
	if err != nil || tx.Gas != r.Gas || tx.Fee != r.Fee {
		return mismatch("the vouched key registration")
	}
	d := x.Deploy
	data, err := hex.DecodeString(d.Data)
	if err != nil || ContractMinGas(true, data) != d.Gas {
		return mismatch("the deployment's gas")
	}
	tx, err = w.Deploy(data, d.Amount, d.Gas, d.GasPrice, d.Height, d.SendingTime, d.Nonce)
	if err != nil || hex.EncodeToString(tx.Hash[:]) != d.Hash || tx.Gas != d.Gas || tx.Fee != d.Fee {
		return mismatch("the deployment")
	}
	c2 := x.Call
	data, err = hex.DecodeString(c2.Data)
	if err != nil || ContractGasEstimate(false, data) != c2.Gas {
		return mismatch("the contract call's gas")
	}
	if to, err = ParseHexAddress(c2.To); err != nil {
		return mismatch("the vector's contract")
	}
	tx, err = w.CallContract(to, data, c2.Amount, c2.Gas, c2.GasPrice, c2.Height, c2.SendingTime, c2.Nonce)
	if err != nil || hex.EncodeToString(tx.Hash[:]) != c2.Hash || tx.Gas != c2.Gas || tx.Fee != c2.Fee {
		return mismatch("the contract call")
	}
	return nil
}
