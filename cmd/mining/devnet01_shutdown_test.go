package main

import (
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"strings"
	"testing"
)

// DEVNET-01: when main returns, its deferred calls close the merkle tree and
// the database. The deferred BlockMutex.Lock - registered after both, so it
// runs before them, and before any service can apply a block, so every exit
// of main runs it - waits for the block being applied and keeps every later
// one out. A source scan of main's top-level statements.
func TestShutdownTakesBlockMutexBeforeClosingTheDatabase(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "main.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var body []ast.Stmt
	for _, d := range f.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && fn.Name.Name == "main" {
			body = fn.Body.List
		}
	}
	at := map[string]int{}
	for i, s := range body {
		var call *ast.CallExpr
		prefix := ""
		switch s := s.(type) {
		case *ast.DeferStmt:
			call, prefix = s.Call, "defer "
		case *ast.ExprStmt:
			call, _ = s.X.(*ast.CallExpr)
		}
		if call == nil {
			continue
		}
		var b strings.Builder
		if err := printer.Fprint(&b, fset, call.Fun); err != nil {
			t.Fatal(err)
		}
		if _, seen := at[prefix+b.String()]; !seen {
			at[prefix+b.String()] = i
		}
	}
	lock, ok := at["defer common.BlockMutex.Lock"]
	if !ok {
		t.Fatal("main does not take common.BlockMutex before its deferred closes run")
	}
	for _, closer := range []string{"defer database.CloseDB", "defer transactionsPool.GlobalMerkleTree.Destroy"} {
		if i, ok := at[closer]; !ok || i > lock {
			t.Errorf("%s is not registered before the deferred BlockMutex.Lock, so it runs after it", closer)
		}
	}
	if i, ok := at["transactionServices.InitTransactionService"]; !ok || i < lock {
		t.Error("services start before the deferred BlockMutex.Lock is registered: an exit in between closes the database under a block")
	}
}
