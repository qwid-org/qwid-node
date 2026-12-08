package common

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"testing"
)

// declaredDBPrefixes parses const.go and returns every package-level value
// initialised with a two-element [2]byte composite literal, by name. Parsing
// the file (rather than listing the prefixes here) means a prefix added
// later cannot be forgotten by this test.
func declaredDBPrefixes(t *testing.T) map[string][2]byte {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "const.go", nil, 0)
	if err != nil {
		t.Fatalf("parsing const.go: %v", err)
	}
	out := map[string][2]byte{}
	for _, decl := range f.Decls {
		gd, ok := decl.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, spec := range gd.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for i, v := range vs.Values {
				cl, ok := v.(*ast.CompositeLit)
				if !ok {
					continue
				}
				at, ok := cl.Type.(*ast.ArrayType)
				if !ok {
					continue
				}
				if l, ok := at.Len.(*ast.BasicLit); !ok || l.Value != "2" {
					continue
				}
				if id, ok := at.Elt.(*ast.Ident); !ok || id.Name != "byte" {
					continue
				}
				name := vs.Names[i].Name
				if len(cl.Elts) != 2 {
					t.Fatalf("%s: [2]byte prefix with %d elements", name, len(cl.Elts))
				}
				var p [2]byte
				for j, e := range cl.Elts {
					bl, ok := e.(*ast.BasicLit)
					if !ok {
						t.Fatalf("%s: element %d is not a literal", name, j)
					}
					switch bl.Kind {
					case token.CHAR:
						r, _, _, err := strconv.UnquoteChar(bl.Value[1:len(bl.Value)-1], '\'')
						if err != nil || r > 0xFF {
							t.Fatalf("%s: element %d: bad char literal %s", name, j, bl.Value)
						}
						p[j] = byte(r)
					case token.INT:
						n, err := strconv.ParseUint(bl.Value, 0, 8)
						if err != nil {
							t.Fatalf("%s: element %d: bad int literal %s", name, j, bl.Value)
						}
						p[j] = byte(n)
					default:
						t.Fatalf("%s: element %d: unexpected literal %s", name, j, bl.Value)
					}
				}
				out[name] = p
			}
		}
	}
	return out
}

func TestDBPrefixesAreDistinct(t *testing.T) {
	prefixes := declaredDBPrefixes(t)
	if len(prefixes) < 30 {
		t.Fatalf("found only %d [2]byte prefixes in const.go; the parser misses some", len(prefixes))
	}
	owner := map[[2]byte]string{}
	for name, p := range prefixes {
		if other, dup := owner[p]; dup {
			t.Errorf("prefix %q used by both %s and %s", string(p[:]), other, name)
		}
		owner[p] = name
	}

	// Stage 2D store prefixes (design sec. 3), with their exact values.
	want := map[string]string{
		"EVMSlotDBPrefix":         "ES",
		"EVMRecordDBPrefix":       "ER",
		"EVMCodeDBPrefix":         "EC",
		"EVMStorageNodeDBPrefix":  "EN",
		"EVMContractNodeDBPrefix": "EA",
		"EVMTokenIndexDBPrefix":   "ET",
		"EVMUndoDBPrefix":         "EU",
		"EVMMetaDBPrefix":         "EM",
		// Stage 3F native state (design sec. 1.1).
		"NativeValueDBPrefix":    "NV",
		"NativeNodeDBPrefix":     "NT",
		"NativeViewDBPrefix":     "NW",
		"StakingHistoryDBPrefix": "HK",
	}
	for name, v := range want {
		p, ok := prefixes[name]
		if !ok {
			t.Errorf("%s is not declared in const.go", name)
			continue
		}
		if string(p[:]) != v {
			t.Errorf("%s = %q, want %q", name, string(p[:]), v)
		}
	}
}
