package contracttool

import (
	"strings"
	"testing"
)

// TestSolImportDetection verifies WH-C1: import statements are detected and
// ordinary contracts are not falsely rejected.
func TestSolImportDetection(t *testing.T) {
	rejects := []string{
		`import "/etc/passwd";`,
		"pragma solidity ^0.8.0;\nimport \"./other.sol\";",
		`  import {Foo} from "bar";`,
		// S8-04: not only at the start of a line.
		`pragma solidity ^0.8.0; import "/etc/passwd";`,
		`/* header */ import "x.sol";`,
		"contract C {} import \"y.sol\";",
	}
	for _, end := range []string{"\n", "\v", "\f", "\r", "\u2028", "\u2029"} {
		rejects = append(rejects, "// a comment"+end+"import \"a.sol\";")
	}
	for _, c := range rejects {
		if !containsSolImport(c) {
			t.Fatalf("expected import to be detected in: %q", c)
		}
	}
	allows := []string{
		"pragma solidity ^0.8.0;\ncontract C { uint x; }",
		"// this mentions the word import in a comment\ncontract C {}",
		"/* import \"a\"; */ contract C {}",
		`contract C { string s = "import x"; }`,
		"contract C { uint importantValue; }",
	}
	for _, c := range allows {
		if containsSolImport(c) {
			t.Fatalf("did not expect import match in: %q", c)
		}
	}
}

// TestSanitizeSolcError verifies WH-H1: the temp directory path is stripped from
// compiler output.
func TestSanitizeSolcErrorDropsControlCharacters(t *testing.T) {
	if got := sanitizeSolcError("a.sol:1:\n\t\x1b[2J\rsent: \u202e\u009bé", "/tmp/x"); got != "a.sol:1:\n\t[2Jsent: é" {
		t.Fatalf("%q", got)
	}
}

func TestSanitizeSolcError(t *testing.T) {
	tmpDir := "/tmp/qwid-solc-12345"
	raw := tmpDir + "/contract.sol:3:1: Error: something bad\n" + tmpDir + " referenced"
	got := sanitizeSolcError(raw, tmpDir)
	if strings.Contains(got, tmpDir) {
		t.Fatalf("temp dir path leaked in sanitized output: %q", got)
	}
	if !strings.Contains(got, "contract.sol") {
		t.Fatalf("expected contract.sol to remain: %q", got)
	}
}
