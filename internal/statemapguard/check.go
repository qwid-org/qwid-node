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

// Check scans native state accesses in test fixtures.
func Check(t *testing.T, root, dir string) {
	t.Helper()
	checkFiles(t, root, dir, true)
}

// CheckProduction checks the same boundaries in node code.
func CheckProduction(t *testing.T, root string) {
	t.Helper()
	checkFiles(t, root, ".", false)
}

func checkFiles(t *testing.T, root, dir string, tests bool) {
	t.Helper()
	fset := token.NewFileSet()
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
		if !strings.HasSuffix(f, ".go") || strings.HasSuffix(f, "_test.go") != tests {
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
		ast.Inspect(file, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			id, ok := sel.X.(*ast.Ident)
			if !ok || id.Obj != nil || id.Name != accountName {
				return true
			}
			if forbiddenStateMapNames[sel.Sel.Name] || (!tests && (sel.Sel.Name == "DecodeAccount" || sel.Sel.Name == "GetAccountByAddressBytes" || sel.Sel.Name == "GetStakingAccountByAddressBytes")) {
				found = append(found, fset.Position(sel.Pos()).String()+": "+sel.Sel.Name)
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(found)
	for _, s := range found {
		t.Errorf("access to native state bypasses the account API: %s", s)
	}

}
