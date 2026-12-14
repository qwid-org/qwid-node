package core_test

import (
	"encoding/hex"
	"encoding/json"
	"flag"
	"os"
	"reflect"
	"testing"

	"github.com/qwid-org/qwid-node/account"
	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/keyactions"
	"github.com/qwid-org/qwid-node/mobile/core"
	"github.com/qwid-org/qwid-node/transactionsDefinition"
	"github.com/qwid-org/qwid-node/wallet"
)

var updateVectors = flag.Bool("update-mobile-vectors", false, "rewrite mobile/core/testdata/vectors.json from the node's packages")

// nodeVectors computes the vectors with the node's packages only.
func nodeVectors(t *testing.T) core.Vectors {
	t.Helper()
	common.SetChainTagForTest(t, testTag)
	v := core.Vectors{ChainTag: hex.EncodeToString(testTag[:]), ChainID: int64(common.GetChainID()), Primary: common.SigName(), Secondary: common.SigName2()}
	for i, p := range phrases[:2] {
		nw := nodeWallet(t, p)
		s, err := nw.RecoverySecret(0)
		if err != nil {
			t.Fatal(err)
		}
		c, err := common.RecoveryCommitment(s)
		if err != nil {
			t.Fatal(err)
		}
		var to common.Address
		to.Init([]byte{0x51, 0x57, 0x49, 0x44, byte(i), 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20})
		tr := transactionsDefinition.Transaction{
			TxData:  transactionsDefinition.TxData{Recipient: to, Amount: 123456789 + int64(i)},
			TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: nw.MainAddress, SendingTime: 1797100000, Nonce: 4242 + int64(i)},
			Height:  1000 + int64(i), GasPrice: 10,
		}
		tr.GasUsage = tr.GasUsageEstimate()
		if err := tr.CalcHashAndSet(); err != nil {
			t.Fatal(err)
		}
		a, err := keyactions.AccountOpening(nw, wallet.RegisteredKeys{}, false, false, true)
		if err != nil {
			t.Fatal(err)
		}
		a.GasPrice = 10
		op, err := keyactions.Build(nw, a, wallet.RegisteredKeys{}, 999, account.Account{Address: nw.MainAddress.ByteValue}.ReplyBytes())
		if err != nil {
			t.Fatal(err)
		}
		// Build stamps the clock and a random nonce: fix both and hash again.
		op.TxParam.SendingTime, op.TxParam.Nonce = 1797099999, 7+int64(i)
		if err := op.CalcHashAndSet(); err != nil {
			t.Fatal(err)
		}
		fee := func(x transactionsDefinition.Transaction) int64 { f, _ := x.CalcFee(); return f }
		// The staking shapes as the node's front ends build them; the vector
		// carries the amount positive, as the core takes it.
		stakeVec := func(n, recipient int, signed, nonce int64) core.VectorTx {
			x := transactionsDefinition.Transaction{
				TxData: transactionsDefinition.TxData{Recipient: common.GetDelegatedAccountAddress(int16(recipient)), Amount: signed,
					DelegatedAccountForLocking: common.GetDelegatedAccountAddress(1)},
				TxParam: transactionsDefinition.TxParam{ChainID: common.GetChainID(), Sender: nw.MainAddress, SendingTime: 1797100001, Nonce: nonce},
				Height:  2000 + int64(i), GasPrice: 10,
			}
			x.GasUsage = x.GasUsageEstimate()
			if err := x.CalcHashAndSet(); err != nil {
				t.Fatal(err)
			}
			amount := signed
			if amount < 0 {
				amount = -amount
			}
			return core.VectorTx{Account: n, Amount: amount, GasPrice: x.GasPrice, Height: x.Height, SendingTime: x.TxParam.SendingTime,
				Nonce: x.TxParam.Nonce, Hash: hex.EncodeToString(x.Hash[:]), Gas: x.GasUsage, Fee: fee(x)}
		}
		regVec := func(kind keyactions.Kind, recipient common.Address, signPrimary bool, nonce int64, withHash bool) core.VectorTx {
			x, err := keyactions.Build(nw, keyactions.Action{Kind: kind, Key: nw.Account2.PublicKey, SignPrimary: signPrimary, Recipient: recipient, GasPrice: 10},
				wallet.RegisteredKeys{}, 3000+int64(i), account.Account{Address: nw.MainAddress.ByteValue}.ReplyBytes())
			if err != nil {
				t.Fatal(err)
			}
			x.TxParam.SendingTime, x.TxParam.Nonce = 1797100002, nonce
			if err := x.CalcHashAndSet(); err != nil {
				t.Fatal(err)
			}
			out := core.VectorTx{GasPrice: x.GasPrice, Height: x.Height, SendingTime: x.TxParam.SendingTime, Nonce: nonce, Gas: x.GasUsage, Fee: fee(x)}
			if withHash {
				out.Hash = hex.EncodeToString(x.Hash[:])
			}
			return out
		}
		n := 3 + 200*i
		v.Wallets = append(v.Wallets, core.Vector{
			Phrase: p, Address: nw.MainAddress.GetHex(),
			PrimaryKey: nw.Account1.Address.GetHex(), SecondaryKey: nw.Account2.Address.GetHex(),
			Commitment: c.GetHex(),
			Transfer: core.VectorTx{To: to.GetHex(), Amount: tr.TxData.Amount, GasPrice: tr.GasPrice, Height: tr.Height,
				SendingTime: tr.TxParam.SendingTime, Nonce: tr.TxParam.Nonce, Hash: hex.EncodeToString(tr.Hash[:]), Gas: tr.GasUsage, Fee: fee(tr)},
			Opening: core.VectorTx{GasPrice: op.GasPrice, Height: op.Height,
				SendingTime: op.TxParam.SendingTime, Nonce: op.TxParam.Nonce, Hash: hex.EncodeToString(op.Hash[:]), Gas: op.GasUsage, Fee: fee(op)},
			Stake:           stakeVec(n, n, 100000000000+int64(i), 11),
			Unstake:         stakeVec(n, n, -(40000000000 + int64(i)), 12),
			Withdraw:        stakeVec(n, n+256, -(4140000 + int64(i)), 13),
			RegisterSpare:   regVec(keyactions.CommittedSpare, nw.MainAddress, false, 21, true),
			RegisterVouched: regVec(keyactions.Vouched, common.KeyRegisterAddress, true, 22, false),
		})
	}
	// Address texts from the node's codec: the zero address, all ones and two more.
	for _, a := range [][20]byte{{}, {0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff},
		{0x51, 0x57, 0x49, 0x44, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}, {0xde, 0xad, 0xbe, 0xef, 0x10, 0x32, 0x54, 0x76, 0x98, 0xba, 0xdc, 0xfe, 0, 0x80, 0x7f, 0x01, 0xfe, 0x55, 0xaa, 0x33}} {
		v.AddressTexts = append(v.AddressTexts, core.AddressTextVector{Hex: hex.EncodeToString(a[:]), Text: common.AddressText(a), KeyID: common.KeyIDText(a)})
	}
	return v
}

// A stale vectors file fails here: after a protocol change regenerate it with
// -update-mobile-vectors, and SelfTest then tells whether the core followed.
func TestVectorsMatchNode(t *testing.T) {
	want := nodeVectors(t)
	if *updateVectors {
		b, err := json.MarshalIndent(want, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile("testdata/vectors.json", append(b, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Log("vectors rewritten - run the tests again")
		return
	}
	got, err := core.EmbeddedVectors()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatal("testdata/vectors.json is not what the node's packages compute: regenerate with -update-mobile-vectors")
	}
}

func TestSelfTestPasses(t *testing.T) {
	if err := core.SelfTest(); err != nil {
		t.Fatal(err)
	}
}

func TestSelfTestFailsOnAlteredVector(t *testing.T) {
	alter := map[string]func(v *core.Vectors){
		"address":    func(v *core.Vectors) { v.Wallets[0].Address = v.Wallets[1].Address },
		"commitment": func(v *core.Vectors) { v.Wallets[1].Commitment = v.Wallets[0].Commitment },
		"transfer":   func(v *core.Vectors) { v.Wallets[0].Transfer.Amount++ },
		"opening":    func(v *core.Vectors) { v.Wallets[0].Opening.Nonce++ },
		"gas":        func(v *core.Vectors) { v.Wallets[1].Opening.Gas++ },
		"chain tag":  func(v *core.Vectors) { v.ChainTag = "ff" + v.ChainTag[2:] },
		"key":        func(v *core.Vectors) { v.Wallets[1].SecondaryKey = v.Wallets[1].PrimaryKey },
	}
	for name, f := range alter {
		v, err := core.EmbeddedVectors()
		if err != nil {
			t.Fatal(err)
		}
		f(&v)
		err = v.Replay()
		if codeOf(err) != core.CodeSelfTestVectors {
			t.Errorf("%s altered: %v", name, err)
			continue
		}
		for _, w := range v.Wallets {
			if len(w.Phrase) > 0 && containsWord(err.Error(), w.Phrase) {
				t.Errorf("%s: the error quotes the phrase", name)
			}
		}
	}
}

func containsWord(text, phrase string) bool {
	for _, w := range []string{"legal", "winner", "abandon", "sausage"} {
		if len(phrase) > 0 && len(text) > 0 && (len(w) > 0) && (stringsContains(text, w)) {
			return true
		}
	}
	return false
}
