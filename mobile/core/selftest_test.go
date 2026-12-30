package core_test

import (
	"testing"

	"github.com/qwid-org/qwid-node/mobile/core"
)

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
		"deployment": func(v *core.Vectors) { v.Wallets[0].Deploy.Nonce++ },
		"call":       func(v *core.Vectors) { v.Wallets[1].Call.Amount++ },
		"call gas":   func(v *core.Vectors) { v.Wallets[1].Call.Gas++ },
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
