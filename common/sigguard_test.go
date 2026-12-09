package common

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// TestNoBareHashSignOrVerify is a source scan guarding stage 2A (network
// binding): every chain signature signs SigningMessage(kind, hash), never the
// bare transaction or header hash. A path that still signs or checks the bare
// hash would accept a signature made on another network (or, for the
// intrinsic-failure check, ban honest peers).
//
// What it does: it parses every non-test .go file of the module (outside
// .claude/, .git/ and vendor/) and, in each function, looks at every call of
// wallet.Verify(...) and of any method .Sign(...) or .Verify(...) taking
// arguments. It reports the call when its FIRST argument is a hash:
//   - x.GetHash(), x.GetHash().GetBytes(), x.Hash, x.Hash.GetBytes(), x.CalcHash(),
//   - the header bytes x.GetBytesWithoutSignature() and CalcHashToByte(...) of
//     any of these (the header hash),
//   - a local variable assigned from one of those in the same function,
//   - any identifier whose name contains "hash" (any case) - a heuristic that
//     also catches function parameters,
//   - a slice of any of these.
//
// What it does not catch: a hash that reaches the signer through another
// function's return value, a struct field, a map or a channel; a renamed
// variable assigned from such a source. It is a tripwire for the known
// pattern, not a proof; code review covers the rest.
//
// The allowlist is exact: the scan fails if an allowlisted function no longer
// contains the call (so the list cannot go stale) and if any other function
// does.
//
// It also checks that the legacy genesis functions SignGenesisLegacy and
// VerifyGenesis are called from the genesis-block path (genesis/genesis.go)
// only.
func TestNoBareHashSignOrVerify(t *testing.T) {
	allow := map[string]bool{
		// Genesis preparation: the genesis transactions' signatures are
		// inside the config digest the tag comes from, so they sign the bare
		// hash.
		"transactionsDefinition.Transaction.SignGenesisLegacy": true,
		// The legacy branch of VerifyGenesis.
		"transactionsDefinition.verifyGenesisLegacySignature": true,
	}
	legacyCallersAllowed := map[string]bool{"genesis/genesis.go": true}

	root := moduleRoot(t)
	hits := map[string][]string{}
	var legacyCalls []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if path != root && (strings.HasPrefix(name, ".") || name == "vendor" || name == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		fset := token.NewFileSet()
		f, perr := parser.ParseFile(fset, path, nil, 0)
		if perr != nil {
			return nil // not our concern: the build reports it
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			key := f.Name.Name + "." + funcName(fn)
			for _, pos := range bareHashSinks(fn) {
				hits[key] = append(hits[key], rel+":"+strconv.Itoa(fset.Position(pos).Line))
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				c, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				if s, ok := c.Fun.(*ast.SelectorExpr); ok &&
					(s.Sel.Name == "SignGenesisLegacy" || s.Sel.Name == "VerifyGenesis") && !legacyCallersAllowed[rel] {
					legacyCalls = append(legacyCalls, rel+":"+strconv.Itoa(fset.Position(c.Pos()).Line)+" calls "+s.Sel.Name)
				}
				return true
			})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	var bad []string
	for key, at := range hits {
		if !allow[key] {
			bad = append(bad, key+" at "+strings.Join(at, ", "))
		}
	}
	sort.Strings(bad)
	for _, b := range bad {
		t.Errorf("a bare transaction or header hash is signed or verified in %s; sign or verify common.SigningMessage(kind, hash)", b)
	}
	for key := range allow {
		if len(hits[key]) == 0 {
			t.Errorf("allowlisted %s no longer signs or verifies a bare hash: remove it from the allowlist", key)
		}
	}
	sort.Strings(legacyCalls)
	for _, c := range legacyCalls {
		t.Errorf("legacy genesis signing/verification outside the genesis-block path: %s", c)
	}
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "go.mod")); err != nil {
		t.Fatalf("module root not found at %s: %v", dir, err)
	}
	return dir
}

// funcName is Recv.Method for a method (pointer or not), Name otherwise.
func funcName(fn *ast.FuncDecl) string {
	if fn.Recv == nil || len(fn.Recv.List) == 0 {
		return fn.Name.Name
	}
	typ := fn.Recv.List[0].Type
	if st, ok := typ.(*ast.StarExpr); ok {
		typ = st.X
	}
	if id, ok := typ.(*ast.Ident); ok {
		return id.Name + "." + fn.Name.Name
	}
	return fn.Name.Name
}

// bareHashSinks returns the positions of the sign/verify calls in fn whose
// first argument is a hash.
func bareHashSinks(fn *ast.FuncDecl) []token.Pos {
	tainted := map[string]bool{}
	// Two passes reach variables assigned from variables assigned earlier.
	for pass := 0; pass < 2; pass++ {
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			switch s := n.(type) {
			case *ast.AssignStmt:
				if len(s.Rhs) == 1 && len(s.Lhs) >= 1 {
					if id, ok := s.Lhs[0].(*ast.Ident); ok && isHashExpr(s.Rhs[0], tainted) {
						tainted[id.Name] = true
					}
				} else if len(s.Lhs) == len(s.Rhs) {
					for i := range s.Lhs {
						if id, ok := s.Lhs[i].(*ast.Ident); ok && isHashExpr(s.Rhs[i], tainted) {
							tainted[id.Name] = true
						}
					}
				}
			case *ast.ValueSpec:
				for i, v := range s.Values {
					if i < len(s.Names) && isHashExpr(v, tainted) {
						tainted[s.Names[i].Name] = true
					}
				}
			}
			return true
		})
	}
	var out []token.Pos
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		c, ok := n.(*ast.CallExpr)
		if !ok || len(c.Args) == 0 {
			return true
		}
		s, ok := c.Fun.(*ast.SelectorExpr)
		if !ok || (s.Sel.Name != "Sign" && s.Sel.Name != "Verify") {
			return true
		}
		if isHashExpr(c.Args[0], tainted) {
			out = append(out, c.Pos())
		}
		return true
	})
	return out
}

func isHashExpr(e ast.Expr, tainted map[string]bool) bool {
	switch x := e.(type) {
	case *ast.ParenExpr:
		return isHashExpr(x.X, tainted)
	case *ast.SliceExpr:
		return isHashExpr(x.X, tainted)
	case *ast.Ident:
		return tainted[x.Name] || strings.Contains(strings.ToLower(x.Name), "hash")
	case *ast.SelectorExpr:
		return x.Sel.Name == "Hash"
	case *ast.CallExpr:
		s, ok := x.Fun.(*ast.SelectorExpr)
		var name string
		if ok {
			name = s.Sel.Name
		} else if id, ok := x.Fun.(*ast.Ident); ok {
			name = id.Name
		}
		switch name {
		case "GetHash", "CalcHash", "GetBytesWithoutSignature":
			return true
		case "GetBytes":
			return ok && isHashExpr(s.X, tainted)
		case "CalcHashToByte":
			for _, a := range x.Args {
				if isHashExpr(a, tainted) {
					return true
				}
			}
		}
	}
	return false
}

// TestTcpipSignsOnlySigningMessages is the stage 3B rule for the P2P
// handshake (design section 1): in package tcpip every signature signs, and
// every verification checks, common.SigningMessage(KindP2P, H(transcript)) -
// never the bare transcript, which carries no ChainTag. It parses every
// non-test .go file of tcpip/ and, for each call wallet.Verify(x, ...) and
// each method call .Sign(x, ...), requires x to be an identifier assigned
// in the same function from a call of common.SigningMessage(...) (its first
// result). The allowlist is exact: activeWalletIdentity adapts the wallet's
// signer in a closure and signs what signTranscript hands it; the scan fails
// if an allowlisted function no longer has such a call. It also fails when
// KindP2P is not referenced in tcpip/.
func TestTcpipSignsOnlySigningMessages(t *testing.T) {
	allow := map[string]bool{"tcpip.activeWalletIdentity": true}
	dir := filepath.Join(moduleRoot(t), "tcpip")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	kindUsed := false
	calls := 0
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		fset := token.NewFileSet()
		f, perr := parser.ParseFile(fset, filepath.Join(dir, name), nil, 0)
		if perr != nil {
			t.Fatalf("parse %s: %v", name, perr)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if s, ok := n.(*ast.SelectorExpr); ok && s.Sel.Name == "KindP2P" {
				if id, ok := s.X.(*ast.Ident); ok && id.Name == "common" {
					kindUsed = true
				}
			}
			return true
		})
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			key := f.Name.Name + "." + funcName(fn)
			signed := map[string]bool{}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				a, ok := n.(*ast.AssignStmt)
				if !ok || len(a.Rhs) != 1 || len(a.Lhs) == 0 {
					return true
				}
				c, ok := a.Rhs[0].(*ast.CallExpr)
				if !ok {
					return true
				}
				s, ok := c.Fun.(*ast.SelectorExpr)
				if !ok || s.Sel.Name != "SigningMessage" {
					return true
				}
				if pkg, ok := s.X.(*ast.Ident); !ok || pkg.Name != "common" {
					return true
				}
				if id, ok := a.Lhs[0].(*ast.Ident); ok {
					signed[id.Name] = true
				}
				return true
			})
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				c, ok := n.(*ast.CallExpr)
				if !ok || len(c.Args) == 0 {
					return true
				}
				s, ok := c.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				isVerify := s.Sel.Name == "Verify"
				if isVerify {
					pkg, ok := s.X.(*ast.Ident)
					isVerify = ok && pkg.Name == "wallet"
				}
				if !isVerify && s.Sel.Name != "Sign" {
					return true
				}
				calls++
				if allow[key] {
					seen[key] = true
					return true
				}
				if id, ok := c.Args[0].(*ast.Ident); ok && signed[id.Name] {
					return true
				}
				t.Errorf("%s (%s:%d) signs or verifies something that is not common.SigningMessage(...)",
					key, name, fset.Position(c.Pos()).Line)
				return true
			})
		}
	}
	for key := range allow {
		if !seen[key] {
			t.Errorf("allowlisted %s no longer signs or verifies: remove it from the allowlist", key)
		}
	}
	if calls == 0 {
		t.Error("no Sign/Verify call found in tcpip: the scan looks at the wrong place")
	}
	if !kindUsed {
		t.Error("common.KindP2P is not referenced in tcpip: the handshake does not sign SigningMessage(KindP2P, ...)")
	}
}
