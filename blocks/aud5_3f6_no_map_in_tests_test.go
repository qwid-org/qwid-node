package blocks

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// Stage 3F Task 6: the tests of this package set up and read the native state
// only through the test hooks and the read API of package account, never
// through the state maps and their mutexes, so the task that moves the
// storage touches account/ and not these files.

var forbiddenStateMapNames = map[string]bool{
	"Accounts": true, "StakingAccounts": true, "DexAccounts": true,
	"AccountsRWMutex": true, "StakingRWMutex": true, "DexRWMutex": true,
}

// stateMapTestAllowList names the top-level functions that keep the maps, each
// with the reason no hook can replace the access (the test's intent does not
// survive the allowed conversions). Keep it short; each entry is deleted with
// the map implementation in Task 23, or by the task named in its reason.
var stateMapTestAllowList = map[string]string{
	"determinism_test.go:canonicalState": "dumps every DEX account and the raw staking records of the whole state; " +
		"no hook enumerates DEX pools/provider balances or staking details (replaced by a store walk in Task 23)",
	"stateRoot_prefixfree_test.go:TestStateRootStakingLayoutsDoNotCollide": "builds staking records with crafted lock slices and " +
		"a hand-aligned byte layout (state-root collision attempt); not expressible as StakingEntry (rewritten in Task 15)",
	"stateRoot_staking_test.go:m9Setup": "builds staking records with StakingDetails holding rewards and negative amounts, " +
		"which SetStakingEntryForTest cannot (rewritten with the maturity rules in Task 15)",
	"stateRoot_staking_test.go:m9Detail":                                         "edits StakingDetails of a stored record in place (Task 15)",
	"stateRoot_staking_test.go:TestStateRootCommitsDepositsInsideMaturityWindow": "moves StakingDetails heights of a stored record (Task 15)",
	"stateRoot_staking_test.go:TestStateRootStakingIndependentOfMapOrder": "rebuilds the staking maps to vary Go's map order; " +
		"meaningless on a store (deleted in Task 23)",
}

func TestBlocksTestsDoNotTouchStateMaps(t *testing.T) {
	files, err := filepath.Glob("*_test.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no test files found: %v", err)
	}
	fset := token.NewFileSet()
	used := map[string]bool{}
	var found []string
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		file, err := parser.ParseFile(fset, f, src, 0)
		if err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		accountName := ""
		for _, imp := range file.Imports {
			if imp.Path.Value == `"github.com/qwid-org/qwid-node/account"` {
				accountName = "account"
				if imp.Name != nil {
					accountName = imp.Name.Name
				}
				if accountName == "." {
					t.Errorf("%s: use a named account import so state access can be checked", f)
				}
			}
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				// package-level var initialisers are scanned as one unit
				ast.Inspect(decl, func(n ast.Node) bool {
					if sel, ok := n.(*ast.SelectorExpr); ok && isForbiddenStateMap(sel, accountName) {
						found = append(found, f+":<package level>: "+fset.Position(sel.Pos()).String())
					}
					return true
				})
				continue
			}
			key := f + ":" + fn.Name.Name
			ast.Inspect(fn, func(n ast.Node) bool {
				sel, ok := n.(*ast.SelectorExpr)
				if !ok || !isForbiddenStateMap(sel, accountName) {
					return true
				}
				if _, allowed := stateMapTestAllowList[key]; allowed {
					used[key] = true
					return true
				}
				found = append(found, key+": "+fset.Position(sel.Pos()).String())
				return true
			})
		}
	}
	sort.Strings(found)
	for _, s := range found {
		t.Errorf("a test touches the state maps (use the account test hooks / read API): %s", s)
	}
	for key, why := range stateMapTestAllowList {
		if !used[key] {
			t.Errorf("allow-list entry %s names nothing that touches the maps (reason was: %s): delete it", key, strings.TrimSpace(why))
		}
		if strings.TrimSpace(why) == "" {
			t.Errorf("allow-list entry %s has no reason", key)
		}
	}
}

func isForbiddenStateMap(sel *ast.SelectorExpr, accountName string) bool {
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Obj == nil && id.Name == accountName && forbiddenStateMapNames[sel.Sel.Name]
}
