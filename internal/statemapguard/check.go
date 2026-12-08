// Package statemapguard checks that test fixtures use the account API.
package statemapguard

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

var forbiddenStateMapNames = map[string]bool{
	"Accounts": true, "StakingAccounts": true, "DexAccounts": true,
	"AccountsRWMutex": true, "StakingRWMutex": true, "DexRWMutex": true,
}

// stateMapTestAllowList names the top-level functions that keep the maps, each
// with the reason no hook can replace the access (the test's intent does not
// survive the allowed conversions). Keep it short; each entry is deleted with
// the map implementation in Task 23, or by the task named in its reason.
var stateMapTestAllowList = map[string]string{
	"blocks/determinism_test.go:canonicalState": "dumps every DEX account and the raw staking records of the whole state; " +
		"no hook enumerates DEX pools/provider balances or staking details (replaced by a store walk in Task 23)",
	"blocks/stateRoot_prefixfree_test.go:TestStateRootStakingLayoutsDoNotCollide": "builds staking records with crafted lock slices and " +
		"a hand-aligned byte layout (state-root collision attempt); not expressible as StakingEntry (rewritten in Task 15)",
	"blocks/stateRoot_staking_test.go:m9Setup": "builds staking records with StakingDetails holding rewards and negative amounts, " +
		"which the staking entry fixture cannot represent (rewritten with the maturity rules in Task 15)",
	"blocks/stateRoot_staking_test.go:m9Detail":                                         "edits StakingDetails of a stored record in place (Task 15)",
	"blocks/stateRoot_staking_test.go:TestStateRootCommitsDepositsInsideMaturityWindow": "moves StakingDetails heights of a stored record (Task 15)",
	"blocks/stateRoot_staking_test.go:TestStateRootStakingIndependentOfMapOrder": "rebuilds the staking maps to vary Go's map order; " +
		"meaningless on a store (deleted in Task 23)",
}

// Check scans test files under dir. Paths in diagnostics are relative to the module root.
func Check(t *testing.T, root, dir string) {
	t.Helper()
	fset := token.NewFileSet()
	used := map[string]bool{}
	var found []string
	err := filepath.WalkDir(filepath.Join(root, dir), func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		f, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if entry.IsDir() {
			switch f {
			case "account", ".claude", ".git", "ethereum", "vendor":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(f, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return err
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
		return nil
	})
	if err != nil {
		t.Fatal(err)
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
