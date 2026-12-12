package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
)

// R4-CONSENSUS-05: sign refuses a config under which no delegated account
// could produce block 1 (here every operator stakes less than the node
// minimum), says why, and leaves the file as it was.
func TestSignRefusesAConfigWithoutAProducerForBlock1(t *testing.T) {
	logger.InitLogger()
	home := t.TempDir()
	t.Setenv("HOME", home)
	const pw0, pw1 = "operator-one-password", "operator-two-password"
	newOperatorWallet(t, 0, pw0)
	newOperatorWallet(t, 1, pw1)
	w0, w1 := loadOperatorWallet(t, 0, pw0), loadOperatorWallet(t, 1, pw1)
	k0, err := keysOf(w0)
	if err != nil {
		t.Fatal(err)
	}
	k1, err := keysOf(w1)
	if err != nil {
		t.Fatal(err)
	}
	bare := common.IdentityAddress(common.Address{ByteValue: [common.AddressLength]byte{1}}, common.Address{ByteValue: [common.AddressLength]byte{2}})
	cfg := procedureConfig(k0, k1, bare)
	for i := range cfg.StakedBalances {
		cfg.StakedBalances[i].Amount = cfg.MinStakingUser
	}
	raw, err := json.MarshalIndent(cfg, "", "    ")
	if err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(home, "genesis.json")
	if err := os.WriteFile(cfgPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	common.ClearChainTagForTest(t)
	_, err = signFile(cfgPath, cfgPath, w0)
	if err == nil || !strings.Contains(err.Error(), "could produce block 1") || !strings.Contains(err.Error(), "min_staking_for_node") {
		t.Fatalf("a config without a producer for block 1 was signed: %v", err)
	}
	if after, rerr := os.ReadFile(cfgPath); rerr != nil || !bytes.Equal(after, raw) {
		t.Fatalf("the refused config was rewritten (%v)", rerr)
	}
}
