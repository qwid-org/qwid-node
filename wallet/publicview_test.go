package wallet

import (
	"encoding"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestPublicViewRedactsEncryptionMaterial(t *testing.T) {
	w := &Wallet{
		Iv:                    []byte("legacy-iv-bytes"),
		KdfSalt:               []byte("argon2id-salt-16"),
		HomePath:              "/home/user/.qwid",
		WalletNumber:          7,
		EncryptedRecoveryRoot: []byte("file-root"),
		SigName:               "Falcon-512",
		SigName2:              "MAYO-5",
	}
	w.Account1.EncryptedSecretKey = []byte("ENCRYPTED-SECRET-1")
	w.Account2.EncryptedSecretKey = []byte("ENCRYPTED-SECRET-2")

	b, err := json.Marshal(w.PublicView())
	if err != nil {
		t.Fatalf("marshal PublicView: %v", err)
	}
	s := string(b)

	// The encryption material and local path must be absent.
	for _, leak := range []string{"encrypted_recovery_root", "kdf_salt", "encrypted_secret_key", "\"iv\"", "home_path", "\"accounts\""} {
		if strings.Contains(s, leak) {
			t.Fatalf("PublicView JSON leaks %q:\n%s", leak, s)
		}
	}
	// The public identity fields must be present.
	for _, keep := range []string{"wallet_number", "main_address", "sig_name", "public_key", "account_1"} {
		if !strings.Contains(s, keep) {
			t.Fatalf("PublicView JSON missing %q:\n%s", keep, s)
		}
	}
}

func TestPublicViewNilSafe(t *testing.T) {
	var w *Wallet
	_ = w.PublicView() // must not panic
}

// publicViewFields is every JSON key PublicWalletView may carry, by path.
// LEDGER-17: a field added to the view - encrypted_mnemonic, a salt, an
// archive - fails TestPublicViewFieldsAreAllowListed until it is listed here.
var publicViewFields = func() map[string]bool {
	keys := map[string]bool{"wallet_number": true, "sig_name": true, "sig_name_2": true}
	addr := func(p string) { keys[p] = true } // an address is one text value
	addr("main_address")
	for _, a := range []string{"account_1", "account_2"} {
		keys[a], keys[a+".public_key"], keys[a+".public_key.byte_value"], keys[a+".public_key.primary"] = true, true, true, true
		keys[a+".public_key.scheme"] = true // the key's scheme name: public, and part of its id
		addr(a + ".public_key.address")
		addr(a + ".public_key.mainAddress")
		addr(a + ".address")
	}
	return keys
}()

// jsonFieldPaths walks a type's exported fields as encoding/json names them,
// into nested structs (through pointers, slices, arrays and maps) that do not
// marshal themselves.
func jsonFieldPaths(t reflect.Type, prefix string, out map[string]bool) {
	for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Array || t.Kind() == reflect.Map {
		t = t.Elem()
	}
	self := []reflect.Type{reflect.TypeFor[json.Marshaler](), reflect.TypeFor[encoding.TextMarshaler]()}
	for _, m := range self {
		if t.Implements(m) || reflect.PointerTo(t).Implements(m) {
			return
		}
	}
	if t.Kind() != reflect.Struct {
		return
	}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		name := strings.Split(f.Tag.Get("json"), ",")[0]
		if !f.IsExported() || name == "-" {
			continue
		}
		if name == "" {
			name = f.Name
		}
		out[prefix+name] = true
		jsonFieldPaths(f.Type, prefix+name+".", out)
	}
}

func TestPublicViewFieldsAreAllowListed(t *testing.T) {
	got := map[string]bool{}
	jsonFieldPaths(reflect.TypeOf(PublicWalletView{}), "", got)
	for p := range got {
		if !publicViewFields[p] {
			t.Errorf("PublicWalletView carries %q, which is not on the allow list", p)
		}
	}
	for p := range publicViewFields {
		if !got[p] {
			t.Errorf("allow list names %q, which PublicWalletView does not carry", p)
		}
	}
}
