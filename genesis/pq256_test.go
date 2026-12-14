//go:build qwid256

package genesis

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/logger"
)

func TestPQ256Genesis(t *testing.T) {
	logger.InitLogger()
	common.ClearChainTagForTest(t)
	if common.AddressLength != 32 || common.SigName() != "ML-DSA-87" || common.SigName2() != "MAYO-5" || oqs.ProtocolSchemeAllowed("ML-DSA-44") {
		t.Fatal("unexpected network algorithms")
	}
	if err := oqs.EnsureSchemesInForce(oqs.DefaultSchemes()...); err != nil {
		t.Fatal(err)
	}
	w := genesisTestWallet(t)
	var recipient common.Address
	for i := range recipient.ByteValue {
		recipient.ByteValue[i] = byte(i + 1)
	}
	recipient.Primary = true
	data, err := os.ReadFile("config/genesis.pq256.template.json")
	if err != nil {
		t.Fatal(err)
	}
	var cfg Genesis
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	cfg.Timestamp = 1765000000
	cfg.OperatorPubKey = hex.EncodeToString(w.Account1.PublicKey.GetBytes())
	cfg.OperatorPubKey2 = hex.EncodeToString(w.Account2.PublicKey.GetBytes())
	stake := &cfg.StakedBalances[0]
	stake.Account = w.MainAddress.GetHex()
	stake.PubKey = cfg.OperatorPubKey
	stake.PubKey2 = cfg.OperatorPubKey2
	cfg.Transactions = []GenesisTransactions{{Account: recipient.GetHex(), Amount: 1_000, DelegatedAccount: 1}}
	cfg.EVMAliases = map[string]string{w.MainAddress.GetHex(): "fe00000000000000000000000000000000000001"}
	t.Cleanup(func() { common.SetGenesisEVMAliases(nil) })
	for _, rules := range []string{"", "v2"} {
		legacy := cfg
		legacy.ConsensusRules = rules
		if _, err := GenesisConfigDigest(legacy); err == nil {
			t.Fatal("accepted incompatible genesis", rules)
		}
	}
	for _, bad := range []string{recipient.GetHex()[24:], "00" + recipient.GetHex(), "000000000000000000000000fe00000000000000000000000000000000000001"} {
		cfg.Transactions[0].Account = bad
		if _, err := GenesisConfigDigest(cfg); err == nil {
			t.Fatal("accepted ambiguous recipient", bad)
		}
	}
	cfg.Transactions[0].Account = recipient.GetHex()
	if _, err := SignConfig(&cfg, w); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Signature) != 2*(1+4627) {
		t.Fatalf("unexpected header signature length %d", len(cfg.Signature))
	}
	op, _, err := deriveGenesisIdentities(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyAsNode(cfg, op); err != nil {
		t.Fatal(err)
	}
	original := cfg.Transactions[0].Account
	changed := recipient
	changed.ByteValue[0] ^= 0x80
	if !bytes.Equal(changed.ByteValue[12:], recipient.ByteValue[12:]) {
		t.Fatal("fixture must share its low 160 bits")
	}
	cfg.Transactions[0].Account = changed.GetHex()
	if err := verifyAsNode(cfg, op); err == nil {
		t.Fatalf("signature for %s accepted for %s", original, changed.GetHex())
	}
}
