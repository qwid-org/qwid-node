// Package salerecipient authenticates the native delivery address of a sale order.
package salerecipient

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/qwid-org/qwid-node/wallet"
)

type Challenge struct {
	Buyer     string `json:"buyer"`
	Recipient string `json:"recipient"`
	Contract  string `json:"contract"`
	ChainID   uint64 `json:"chainId"`
	ChainTag  string `json:"qwidNetwork"`
	Nonce     string `json:"nonce"`
	Expires   int64  `json:"expires"`
}

type Proof struct {
	PublicKeys [2][]byte
	Schemes    [2]string
	Signatures [2][]byte
}

func (c Challenge) Message() ([]byte, error) {
	for i, s := range []string{c.Buyer, c.Recipient, c.Contract, c.ChainTag, c.Nonce} {
		size := 20
		if i >= 3 {
			size = 32
		}
		b, err := hex.DecodeString(s)
		if err != nil || len(b) != size || hex.EncodeToString(b) != s || s == hex.EncodeToString(make([]byte, size)) {
			return nil, errors.New("invalid sale challenge address, network or nonce")
		}
	}
	if c.ChainID == 0 || c.Expires <= time.Now().Unix() {
		return nil, errors.New("invalid or expired sale challenge")
	}
	b, err := json.Marshal(c)
	return append([]byte("QWID-sale-recipient-v1\n"), b...), err
}

func (c Challenge) VerifySignatures(p Proof) bool {
	msg, err := c.Message()
	if err != nil {
		return false
	}
	for i, key := range p.PublicKeys {
		if len(p.Signatures[i]) == 0 || p.Signatures[i][0] != byte(i) || !wallet.Verify(msg, p.Signatures[i], key, p.Schemes[0], p.Schemes[1], false, false) {
			return false
		}
	}
	return true
}

func (c Challenge) Sign(w *wallet.Wallet) (Proof, error) {
	var p Proof
	msg, err := c.Message()
	if err != nil {
		return p, err
	}
	if w.MainAddress.GetHex() != c.Recipient {
		return p, errors.New("recipient differs from this wallet")
	}
	p.PublicKeys = [2][]byte{w.Account1.PublicKey.GetBytes(), w.Account2.PublicKey.GetBytes()}
	p.Schemes = [2]string{w.SigName, w.SigName2}
	for i := range p.Signatures {
		sig, err := w.Sign(msg, i == 0)
		if err != nil {
			return Proof{}, err
		}
		p.Signatures[i] = sig.GetBytes()
	}
	if !c.VerifySignatures(p) {
		return Proof{}, errors.New("wallet signature verification failed")
	}
	return p, nil
}
