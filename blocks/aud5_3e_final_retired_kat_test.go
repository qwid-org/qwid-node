package blocks

import (
	"testing"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/logger"
	"github.com/qwid-org/qwid-node/pubkeys"
)

// Ruling R16: the install check at a block that replaces a scheme also
// covers the schemes the chain retired by that block - the one it replaces
// included - and nothing retired above it.
func TestInstallingSchemeChecksRetiredSchemes(t *testing.T) {
	logger.InitLogger()
	const next = "ML-DSA-44"
	if common.SigName2() == next {
		t.Skipf("the test network already runs %s", next)
	}
	withBalanceTestDB(t)
	encryptionHistory(t)
	primary, spare := liveCfg(t)
	was := common.SigName2()
	if err := pubkeys.RecordRetiredScheme(4, "Falcon-padded-1024"); err != nil {
		t.Fatal(err)
	}
	if err := pubkeys.RecordRetiredScheme(12, "ML-DSA-65"); err != nil {
		t.Fatal(err)
	}
	var checked []string
	oldCheck := schemeKnownAnswers
	t.Cleanup(func() { schemeKnownAnswers = oldCheck })
	schemeKnownAnswers = func(schemes ...string) error { checked = append(checked, schemes...); return nil }

	_ = ProcessBlockEncryption(blockWithEnc(11, primary, schemeCfg(t, next, true)), blockWithEnc(10, primary, spare))
	want := map[string]bool{next: true, "Falcon-padded-1024": true, was: true}
	got := map[string]bool{}
	for _, s := range checked {
		got[s] = true
	}
	for s := range want {
		if !got[s] {
			t.Fatalf("%s was not checked: %v", s, checked)
		}
	}
	if got["ML-DSA-65"] {
		t.Fatalf("a scheme retired above the block was checked: %v", checked)
	}
}
