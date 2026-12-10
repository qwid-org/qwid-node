package keyactions

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// walletGasPriceDirs are the wallets' sources (repository-relative): every
// gas price they sign at comes from GasPrice/DefaultGasPrice (COORD-04).
var walletGasPriceDirs = []string{"cmd/website", "cmd/webui", "cmd/gui", "keyactions", "cmd/sendingTransaction"}

// fixedGasPrice reports why e is not a price from the helper: a math/rand
// draw, or a literal.
func fixedGasPrice(e ast.Expr, randNames map[string]bool) string {
	why := ""
	ast.Inspect(e, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok && randNames[id.Name] {
				why = "a math/rand draw"
			}
		}
		return why == ""
	})
	if why != "" {
		return why
	}
	for {
		switch x := e.(type) {
		case *ast.ParenExpr:
			e = x.X
			continue
		case *ast.CallExpr: // a conversion such as int64(0)
			if len(x.Args) == 1 {
				e = x.Args[0]
				continue
			}
		case *ast.BasicLit:
			return "the literal " + x.Value
		}
		return ""
	}
}

// TestWalletGasPricesFromHelper (fix plan 07, COORD-04): no wallet signs at a
// random or literal gas price. Files are parsed, not built, so the Qt wallet
// (cmd/gui, cgo) is scanned too.
func TestWalletGasPricesFromHelper(t *testing.T) {
	var bad []string
	for _, dir := range walletGasPriceDirs {
		err := filepath.WalkDir(filepath.Join("..", dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			randNames := map[string]bool{}
			for _, imp := range f.Imports {
				p, _ := strconv.Unquote(imp.Path.Value)
				if p == "math/rand" || p == "math/rand/v2" || p == "golang.org/x/exp/rand" {
					name := "rand"
					if imp.Name != nil {
						name = imp.Name.Name
					}
					randNames[name] = true
				}
			}
			check := func(e ast.Expr) {
				if why := fixedGasPrice(e, randNames); why != "" {
					bad = append(bad, fset.Position(e.Pos()).String()+": gas price from "+why)
				}
			}
			ast.Inspect(f, func(n ast.Node) bool {
				switch x := n.(type) {
				case *ast.KeyValueExpr:
					if k, ok := x.Key.(*ast.Ident); ok && k.Name == "GasPrice" {
						check(x.Value)
					}
				case *ast.AssignStmt:
					for i, l := range x.Lhs {
						if sel, ok := l.(*ast.SelectorExpr); ok && sel.Sel.Name == "GasPrice" && i < len(x.Rhs) {
							check(x.Rhs[i])
						}
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(bad) > 0 {
		t.Fatalf("COORD-04: %d wallet gas price(s) not from keyactions.GasPrice:\n%s", len(bad), strings.Join(bad, "\n"))
	}
}
