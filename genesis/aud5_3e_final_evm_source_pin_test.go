package genesis

import (
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"io/fs"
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
// whenever those sources change - or the libraries core/evm calls, package
// crypto (Keccak256, CreateAddress) and the precompiles' crypto/bn256,
// crypto/blake2b and crypto/bls12381 with their assembly (gap G15, a second
// pin): bump EVMRules (a new network) if EVM behaviour changed,
// then update the pins with
//
//	go test ./genesis -run TestEVMSourcesPinned -update-evm-source-pin -v
//
// It is a speed bump, not a digest line: no ChainTag vector depends on it.
var updateEVMSourcePin = flag.Bool("update-evm-source-pin", false,
	"print the hashes of core/evm and blocks/evaluate.go and of the precompile libraries for the pins")

// The EVMRules value the source pins were taken for, and the pins.
const (
	pinnedEVMRulesForSources   = "merge+berlin-acl+eip3860+eip6780+modexp-3e+ecrecover-fails+bn256-geth-1.17.11+dex-transfer-result"
	pinnedEVMSourceHash        = "d7778668c3fda0593685df7f7a4bd5f9b96c17279693c7f27a4c1016edc74fb8"
	pinnedEVMLibrarySourceHash = "a6e71aaf22c8ee33bc7418264a57dab3ac0945520fb88d5a440bb2fc59e9a24b"
)

// evmLibraryRoots are the libraries core/evm imports (gap G15), as package
// patterns: "/..." includes the subdirectories.
var evmLibraryRoots = []string{"crypto", "crypto/blake2b/...", "crypto/bls12381/...", "crypto/bn256/..."}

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
	return sourceHash(t, paths)
}

// evmLibrarySourceHash hashes, like evmSourceHash, every non-test .go file
// and every .s and .h file of evmLibraryRoots, every build tag and
// architecture included.
func evmLibrarySourceHash(t *testing.T) string {
	t.Helper()
	root := ".."
	var paths []string
	for _, r := range evmLibraryRoots {
		dir, recursive := strings.CutSuffix(r, "/...")
		base := filepath.Join(root, dir)
		n := len(paths)
		err := filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				if p != base && !recursive {
					return fs.SkipDir
				}
				return nil
			}
			ext := filepath.Ext(p)
			if (ext == ".go" && !strings.HasSuffix(p, "_test.go")) || ext == ".s" || ext == ".h" {
				paths = append(paths, filepath.ToSlash(p[len(root)+1:]))
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(paths) == n {
			t.Fatalf("no source file found in %s", r)
		}
	}
	return sourceHash(t, paths)
}

// sourceHash is SHA-256 over the files, sorted by path, each as
// LB(path) || LB(bytes).
func sourceHash(t *testing.T, paths []string) string {
	t.Helper()
	root := ".."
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
	lib := evmLibrarySourceHash(t)
	if *updateEVMSourcePin {
		fmt.Printf("pinnedEVMRulesForSources   = %q\npinnedEVMSourceHash        = %q\npinnedEVMLibrarySourceHash = %q\n",
			common.EVMRules, got, lib)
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
	if lib != pinnedEVMLibrarySourceHash {
		t.Fatalf("a library core/evm calls (crypto, crypto/bn256, crypto/blake2b, crypto/bls12381) changed: if EVM behaviour changed, bump common.EVMRules (a new network); "+
			"then update the pins with -update-evm-source-pin\n got  %s\n want %s", lib, pinnedEVMLibrarySourceHash)
	}
}
