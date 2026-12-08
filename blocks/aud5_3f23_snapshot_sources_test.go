package blocks

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
)

func TestNoSnapshotCodeLeft(t *testing.T) {
	removed := map[string]bool{}
	for _, name := range strings.Fields("StoreAccounts LoadAccounts StoreStakingAccounts LoadStakingAccounts StoreDexAccounts LoadDexAccounts AccountsDBPrefix StakingAccountsDBPrefix DexAccountsDBPrefix StakingDetails UsesStore UseStoreImplForTest") {
		removed[name] = true
	}
	files := token.NewFileSet()
	err := filepath.WalkDir("..", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			switch entry.Name() {
			case ".git", ".claude", "vendor", "ethereum":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(files, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && removed[id.Name] {
				t.Errorf("%s: obsolete identifier %s", files.Position(id.Pos()), id.Name)
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
