package common

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestNoLengthBasedKeyIdentification (protocol 3G-1): a key is identified by
// its scheme's NAME (KeyID, NamedKeyInSlots), never by its length. The
// helpers that told a key's slot or id from its byte length are gone, and no
// production source may bring them back or build an address by the identity
// rule of before 3G-1.
func TestNoLengthBasedKeyIdentification(t *testing.T) {
	forbidden := []string{
		"PubKeyToAddress(", // the old key id: BLAKE2b-160 of the bytes alone
		"KeySlotOf(",
		"IsValidPubKeyLength(",
		"PubKeyInSlots(",
		"LoadPubKeyWithPrimaryOfLength",
		"QWID-identity-v1",
	}
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	files := 0
	err = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if info.IsDir() {
			switch {
			case strings.HasPrefix(info.Name(), ".") && rel != ".", info.Name() == "node_modules", info.Name() == "testdata":
				return filepath.SkipDir
			// The phone core mirrors these rules without importing package
			// common; its own parity tests hold it to them.
			case rel == filepath.Join("mobile", "app"):
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files++
		for n, line := range strings.Split(string(raw), "\n") {
			code := line
			if i := strings.Index(code, "//"); i >= 0 {
				code = code[:i] // comments may name what is gone
			}
			for _, f := range forbidden {
				// AddPubKeyToAddress is another function (the registry's writer).
				if strings.Contains(strings.ReplaceAll(code, "AddPubKeyToAddress(", ""), f) {
					t.Errorf("%s:%d uses %q: identify the key by its scheme's name (common.KeyID, common.NamedKeyInSlots)", rel, n+1, f)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files < 200 {
		t.Fatalf("the scan read only %d files: it is not looking at the module", files)
	}
}
