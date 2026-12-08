package genesis

import (
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/qwid-org/qwid-node/common"
)

// Ruling R15 (final review I2): the EVM's logic - core/evm and the jump-table
// choice in blocks/evaluate.go - reaches the protocol digest only through
// the hand-bumped common.EVMRules string. This pin forces a human decision
// whenever those sources change: bump EVMRules (a new network) if EVM
// behaviour changed, then update the pin with
//
//	go test ./genesis -run TestEVMSourcesPinned -update-evm-source-pin -v
//
// It is a speed bump, not a digest line: no ChainTag vector depends on it.
var updateEVMSourcePin = flag.Bool("update-evm-source-pin", false,
	"print the hash of core/evm and blocks/evaluate.go for pinnedEVMSourceHash")

// The EVMRules value the source pin was taken for, and the pin.
const (
	pinnedEVMRulesForSources = "merge+berlin-acl+eip3860+eip6780+modexp-3e+ecrecover-fails"
	pinnedEVMSourceHash      = "7d00542084b259099872f9018c62870b8f955123ad3ba056e7dec1ff96f30f7e"
)

// evmSourceHash is SHA-256 over every non-test .go file of core/evm and
// blocks/evaluate.go, sorted by path, each as LB(path) || LB(bytes).
func evmSourceHash(t *testing.T) string {
	t.Helper()
	root := ".."
	matches, err := filepath.Glob(filepath.Join(root, "core", "evm", "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, m := range matches {
		if !strings.HasSuffix(m, "_test.go") {
			paths = append(paths, filepath.ToSlash(m[len(root)+1:]))
		}
	}
	if len(paths) == 0 {
		t.Fatal("no source file found under core/evm")
	}
	paths = append(paths, "blocks/evaluate.go")
	sort.Strings(paths)
	h := sha256.New()
	for _, p := range paths {
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(p)))
		if err != nil {
			t.Fatal(err)
		}
		h.Write(common.BytesToLenAndBytes([]byte(p)))
		h.Write(common.BytesToLenAndBytes(b))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func TestEVMSourcesPinned(t *testing.T) {
	got := evmSourceHash(t)
	if *updateEVMSourcePin {
		fmt.Printf("pinnedEVMRulesForSources = %q\npinnedEVMSourceHash      = %q\n", common.EVMRules, got)
		return
	}
	if common.EVMRules != pinnedEVMRulesForSources {
		t.Fatalf("common.EVMRules is %q, the source pin was taken for %q: set pinnedEVMRulesForSources and update this pin with -update-evm-source-pin",
			common.EVMRules, pinnedEVMRulesForSources)
	}
	if got != pinnedEVMSourceHash {
		t.Fatalf("core/evm or blocks/evaluate.go changed: if EVM behaviour changed, bump common.EVMRules (a new network); "+
			"then update this pin with -update-evm-source-pin\n got  %s\n want %s", got, pinnedEVMSourceHash)
	}
}
