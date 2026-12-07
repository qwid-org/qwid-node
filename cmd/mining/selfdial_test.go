package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

// Stage 3B task 1: the handshake refuses this node's own key on every topic
// but the self-nonce one, so the node no longer dials itself on the nonce,
// transaction and sync topics (nothing unicasts to tcpip.MyIP there, and
// broadcasts skip our own address). A source scan of main.go.
func TestNoSelfDialsOnPeerTopics(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "main.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	dials := map[string]bool{
		"StartSubscribingNonceMsg":       true,
		"StartSubscribingTransactionMsg": true,
		"StartSubscribingSyncMsg":        true,
	}
	ast.Inspect(f, func(n ast.Node) bool {
		c, ok := n.(*ast.CallExpr)
		if !ok || len(c.Args) != 1 {
			return true
		}
		s, ok := c.Fun.(*ast.SelectorExpr)
		if !ok || !dials[s.Sel.Name] {
			return true
		}
		a, ok := c.Args[0].(*ast.SelectorExpr)
		if !ok || a.Sel.Name != "MyIP" {
			return true
		}
		if pkg, ok := a.X.(*ast.Ident); ok && pkg.Name == "tcpip" {
			t.Errorf("main.go:%d dials this node itself: %s(tcpip.MyIP)", fset.Position(c.Pos()).Line, s.Sel.Name)
		}
		return true
	})
}
