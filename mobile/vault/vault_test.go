package vault

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"golang.org/x/crypto/argon2"
	"golang.org/x/text/unicode/norm"
)

var defaultParams = params

func TestMain(m *testing.M) {
	params = kdfParams{Time: 1, MemoryKiB: 8192, Threads: 4}
	os.Exit(m.Run())
}

const (
	secretText   = "abandon ability able about above absent absorb abstract absurd abuse access accident"
	passwordText = "correct horse battery"
)

func secret() []byte   { return []byte(secretText) }
func password() []byte { return []byte(passwordText) }

func sealed(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "phrase.vault")
	if err := Seal(path, secret(), password()); err != nil {
		t.Fatal(err)
	}
	return path
}

func read(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func write(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func fields(t *testing.T, path string) map[string]any {
	t.Helper()
	m := map[string]any{}
	if err := json.Unmarshal(read(t, path), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func writeFields(t *testing.T, path string, m map[string]any) {
	t.Helper()
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	write(t, path, b)
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func wantOpens(t *testing.T, path string, pw []byte, want []byte) {
	t.Helper()
	got, err := Open(path, pw)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("opened %q, want %q", got, want)
	}
}

func TestSealOpenRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "phrase.vault")
	s, pw := secret(), password()
	if err := Seal(path, s, pw); err != nil {
		t.Fatal(err)
	}
	if string(s) != secretText || string(pw) != passwordText {
		t.Fatal("Seal changed the caller's buffers")
	}
	wantOpens(t, path, pw, s)
	if string(pw) != passwordText {
		t.Fatal("Open changed the caller's password")
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("mode %o, want 600", info.Mode().Perm())
		}
	}
	file := read(t, path)
	for _, leak := range []string{secretText, passwordText,
		base64.StdEncoding.EncodeToString(secret()), base64.StdEncoding.EncodeToString(password())} {
		if bytes.Contains(file, []byte(leak)) {
			t.Fatalf("the file contains %q", leak)
		}
	}
	if got := names(t, filepath.Dir(path)); len(got) != 1 {
		t.Fatalf("files left: %v", got)
	}
}

func TestDefaultParameters(t *testing.T) {
	old := params
	params = defaultParams
	defer func() { params = old }()
	path := sealed(t)
	m := fields(t, path)
	if m["version"] != 1.0 || m["kdf"] != "argon2id" || m["time"] != 3.0 || m["memoryKiB"] != 65536.0 || m["threads"] != 4.0 {
		t.Fatalf("header %v", m)
	}
	wantOpens(t, path, password(), secret())
}

// The format is read on three systems and by later versions, so it is rebuilt
// here from its description rather than through the package.
func TestFileFormat(t *testing.T) {
	path := sealed(t)
	m := fields(t, path)
	decode := func(name string) []byte {
		b, err := base64.StdEncoding.DecodeString(m[name].(string))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	salt, nonce, data := decode("salt"), decode("nonce"), decode("data")
	if len(salt) != 16 || len(nonce) != 12 {
		t.Fatalf("salt %d, nonce %d bytes", len(salt), len(nonce))
	}
	ad := []byte("QWID-phrase-vault-v1")
	for _, v := range []uint32{1, 1, 8192, 4} {
		ad = binary.BigEndian.AppendUint32(ad, v)
	}
	ad = append(ad, salt...)
	block, err := aes.NewCipher(argon2.IDKey(password(), salt, 1, 8192, 4, 32))
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	got, err := gcm.Open(nil, nonce, data, ad)
	if err != nil || !bytes.Equal(got, secret()) {
		t.Fatalf("%q, %v", got, err)
	}
}

func TestWrongPassword(t *testing.T) {
	path := sealed(t)
	if _, err := Open(path, []byte("correct horse batterz")); !errors.Is(err, ErrPassword) {
		t.Fatalf("wrong password: %v", err)
	}
	original := read(t, path)
	for _, name := range []string{"data", "nonce", "salt"} {
		m := fields(t, path)
		raw, err := base64.StdEncoding.DecodeString(m[name].(string))
		if err != nil {
			t.Fatal(err)
		}
		for i := range raw {
			changed := bytes.Clone(raw)
			changed[i] ^= 1
			m[name] = base64.StdEncoding.EncodeToString(changed)
			writeFields(t, path, m)
			if got, err := Open(path, password()); !errors.Is(err, ErrPassword) || got != nil {
				t.Fatalf("%s byte %d changed: %q, %v", name, i, got, err)
			}
		}
		write(t, path, original)
	}
	for name, value := range map[string]int{"time": 2, "memoryKiB": 8193, "threads": 5} {
		m := fields(t, path)
		m[name] = value
		writeFields(t, path, m)
		if _, err := Open(path, password()); !errors.Is(err, ErrPassword) {
			t.Fatalf("%s changed: %v", name, err)
		}
		write(t, path, original)
	}
}

func TestPasswordNormalised(t *testing.T) {
	composed := []byte(norm.NFC.String("zażółć gęślą"))
	decomposed := []byte(norm.NFD.String("zażółć gęślą"))
	if bytes.Equal(composed, decomposed) {
		t.Fatal("the two forms are the same bytes")
	}
	for _, pair := range [][2][]byte{{composed, decomposed}, {decomposed, composed}} {
		path := filepath.Join(t.TempDir(), "phrase.vault")
		sealWith, openWith := bytes.Clone(pair[0]), bytes.Clone(pair[1])
		if err := Seal(path, secret(), sealWith); err != nil {
			t.Fatal(err)
		}
		wantOpens(t, path, openWith, secret())
		if !bytes.Equal(sealWith, pair[0]) || !bytes.Equal(openWith, pair[1]) {
			t.Fatal("the caller's password changed")
		}
	}
}

func TestShortPassword(t *testing.T) {
	path := filepath.Join(t.TempDir(), "phrase.vault")
	for _, short := range []string{"", "123456789", norm.NFD.String("żółćżółćż")} {
		if err := Seal(path, secret(), []byte(short)); !errors.Is(err, ErrShort) {
			t.Fatalf("Seal with %q: %v", short, err)
		}
	}
	if got := names(t, filepath.Dir(path)); len(got) != 0 {
		t.Fatalf("files written: %v", got)
	}
	for _, long := range []string{"1234567890", "żółćżółćżó"} {
		if err := Seal(path, secret(), []byte(long)); err != nil {
			t.Fatalf("Seal with %q: %v", long, err)
		}
	}
	before := read(t, path)
	if err := Change(path, []byte("żółćżółćżó"), []byte("123456789")); !errors.Is(err, ErrShort) {
		t.Fatalf("Change to a short password: %v", err)
	}
	if !bytes.Equal(before, read(t, path)) {
		t.Fatal("file changed")
	}
}

// unreadableFiles are vault files whose header cannot be used.
func unreadableFiles(t *testing.T) map[string][]byte {
	t.Helper()
	path := sealed(t)
	out := map[string][]byte{"brace": []byte("{"), "nothing": {}, "no version": []byte("{}")}
	for name, change := range map[string]struct {
		field string
		value any
	}{
		"memory too large": {"memoryKiB", 2097152},
		"memory too small": {"memoryKiB", 8191},
		"no passes":        {"time", 0},
		"too many passes":  {"time", 11},
		"no threads":       {"threads", 0},
		"too many threads": {"threads", 17},
		"other kdf":        {"kdf", "scrypt"},
		"short salt":       {"salt", base64.StdEncoding.EncodeToString(make([]byte, 15))},
		"short nonce":      {"nonce", base64.StdEncoding.EncodeToString(make([]byte, 11))},
		"short data":       {"data", base64.StdEncoding.EncodeToString(make([]byte, 15))},
		"not base64":       {"data", "!!!"},
	} {
		m := fields(t, path)
		m[change.field] = change.value
		b, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		out[name] = b
	}
	return out
}

func wantState(t *testing.T, path string, want State) {
	t.Helper()
	got, err := StateOf(path)
	if err != nil || got != want {
		t.Fatalf("StateOf: %q, %v; want %q", got, err, want)
	}
}

func TestStateOf(t *testing.T) {
	path := filepath.Join(t.TempDir(), "phrase.vault")
	wantState(t, path, StateEmpty)
	if _, err := Open(path, password()); !errors.Is(err, ErrMissing) {
		t.Fatalf("Open of no file: %v", err)
	}
	if err := Change(path, password(), password()); !errors.Is(err, ErrMissing) {
		t.Fatalf("Change of no file: %v", err)
	}

	for name, content := range unreadableFiles(t) {
		write(t, path, content)
		t.Run(name, func(t *testing.T) {
			wantState(t, path, StateUnreadable)
			if _, err := Open(path, password()); !errors.Is(err, ErrUnreadable) {
				t.Fatalf("Open: %v", err)
			}
			if err := Change(path, password(), password()); !errors.Is(err, ErrUnreadable) {
				t.Fatalf("Change: %v", err)
			}
		})
	}

	write(t, path, []byte(`{"version":2,"something":"else"}`))
	wantState(t, path, StateNewer)
	if _, err := Open(path, password()); !errors.Is(err, ErrNewer) {
		t.Fatalf("Open of a newer file: %v", err)
	}
	if err := Change(path, password(), password()); !errors.Is(err, ErrNewer) {
		t.Fatalf("Change of a newer file: %v", err)
	}

	wantState(t, sealed(t), StateSealed)

	// A path that cannot be read is none of the four states.
	if state, err := StateOf(t.TempDir()); err == nil {
		t.Fatalf("StateOf a folder: %q", state)
	}
}

func damagedCopies(t *testing.T, path string) []string {
	t.Helper()
	got, err := filepath.Glob(path + ".damaged-*")
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestSealKeepsUnreadable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "phrase.vault")
	// Two in a row, so usually within one second: neither copy may replace the other.
	for _, content := range []string{"{ first", "{ second"} {
		write(t, path, []byte(content))
		if err := Seal(path, secret(), password()); err != nil {
			t.Fatal(err)
		}
		wantOpens(t, path, password(), secret())
	}
	copies := damagedCopies(t, path)
	if len(copies) != 2 {
		t.Fatalf("copies: %v", copies)
	}
	kept := string(read(t, copies[0])) + string(read(t, copies[1]))
	if !strings.Contains(kept, "{ first") || !strings.Contains(kept, "{ second") {
		t.Fatalf("kept %q", kept)
	}

	newer := []byte(`{"version":2}`)
	path = filepath.Join(t.TempDir(), "phrase.vault")
	write(t, path, newer)
	if err := Seal(path, secret(), password()); !errors.Is(err, ErrNewer) {
		t.Fatalf("Seal over a newer file: %v", err)
	}
	if !bytes.Equal(read(t, path), newer) || len(names(t, filepath.Dir(path))) != 1 {
		t.Fatal("something changed")
	}
}

// faults make writeFile fail as a full disk does, or succeed with the wrong
// bytes on disk.
func faults() map[string]func(string, []byte) error {
	real := writeFile
	return map[string]func(string, []byte) error{
		"half written": func(path string, data []byte) error {
			if err := real(path, data[:len(data)/2]); err != nil {
				return err
			}
			return errors.New("disk full")
		},
		"wrong bytes on disk": func(path string, data []byte) error {
			changed := bytes.Clone(data)
			changed[len(changed)/2] ^= 1
			return real(path, changed)
		},
		"truncated on disk": func(path string, data []byte) error {
			return real(path, data[:len(data)-1])
		},
	}
}

func TestFailedWriteKeepsOld(t *testing.T) {
	real := writeFile
	defer func() { writeFile = real }()
	for name, fault := range faults() {
		t.Run(name, func(t *testing.T) {
			writeFile = real
			path := sealed(t)
			before := read(t, path)
			writeFile = fault
			if err := Seal(path, []byte("other words"), []byte("another password")); err == nil {
				t.Fatal("Seal succeeded")
			}
			if err := Change(path, password(), []byte("another password")); err == nil {
				t.Fatal("Change succeeded")
			}
			if !bytes.Equal(before, read(t, path)) {
				t.Fatal("file changed")
			}
			wantOpens(t, path, password(), secret())
			if got := names(t, filepath.Dir(path)); len(got) != 1 {
				t.Fatalf("files left: %v", got)
			}

			write(t, path, []byte("{"))
			if err := Seal(path, secret(), password()); err == nil {
				t.Fatal("Seal over an unreadable file succeeded")
			}
			if string(read(t, path)) != "{" {
				t.Fatal("unreadable file changed")
			}
			if got := names(t, filepath.Dir(path)); len(got) != 1 {
				t.Fatalf("files left: %v", got)
			}
		})
	}
}

func TestLeftoverTemporaryFile(t *testing.T) {
	path := sealed(t)
	write(t, path+".tmp", []byte("left by a crash"))
	if err := Change(path, password(), []byte("another password")); err != nil {
		t.Fatal(err)
	}
	wantOpens(t, path, []byte("another password"), secret())
	if got := names(t, filepath.Dir(path)); len(got) != 1 {
		t.Fatalf("files left: %v", got)
	}
}

func TestChange(t *testing.T) {
	path := sealed(t)
	before := read(t, path)
	if err := Change(path, []byte("not the password"), []byte("another password")); !errors.Is(err, ErrPassword) {
		t.Fatalf("wrong old password: %v", err)
	}
	if !bytes.Equal(before, read(t, path)) {
		t.Fatal("file changed")
	}

	old, next := password(), []byte("another password")
	if err := Change(path, old, next); err != nil {
		t.Fatal(err)
	}
	if string(old) != passwordText || string(next) != "another password" {
		t.Fatal("Change changed the caller's buffers")
	}
	if _, err := Open(path, old); !errors.Is(err, ErrPassword) {
		t.Fatalf("old password afterwards: %v", err)
	}
	wantOpens(t, path, next, secret())
}

func TestRemove(t *testing.T) {
	path := sealed(t)
	write(t, path+".tmp", []byte("left by a crash"))
	if err := Remove(path); err != nil {
		t.Fatal(err)
	}
	if got := names(t, filepath.Dir(path)); len(got) != 0 {
		t.Fatalf("files left: %v", got)
	}
	wantState(t, path, StateEmpty)
	if err := Remove(path); err != nil {
		t.Fatalf("Remove of no file: %v", err)
	}
}

func TestPathWithSpacesAndLetters(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Żółta Łódź")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "phrase.vault")
	if err := Seal(path, secret(), password()); err != nil {
		t.Fatal(err)
	}
	wantState(t, path, StateSealed)
	if err := Change(path, password(), []byte("another password")); err != nil {
		t.Fatal(err)
	}
	wantOpens(t, path, []byte("another password"), secret())
	if err := Remove(path); err != nil {
		t.Fatal(err)
	}
}

// The two steps after the temporary file is checked: copying an unreadable
// file and the rename.
func TestFailureAfterTheCheckLeavesNothingAside(t *testing.T) {
	real := writeFile
	defer func() { writeFile = real }()

	path := filepath.Join(t.TempDir(), "phrase.vault")
	write(t, path, []byte("{"))
	writeFile = func(name string, data []byte) error {
		if !strings.Contains(name, ".damaged-") {
			return real(name, data)
		}
		if err := real(name, data[:0]); err != nil {
			return err
		}
		return errors.New("disk full")
	}
	if err := Seal(path, secret(), password()); err == nil {
		t.Fatal("Seal succeeded without the copy")
	}
	if got := names(t, filepath.Dir(path)); len(got) != 1 || string(read(t, path)) != "{" {
		t.Fatalf("files left: %v", got)
	}

	// The rename fails: a folder with a file in it has taken the path.
	writeFile = func(name string, data []byte) error {
		if strings.Contains(name, ".damaged-") {
			if err := os.Remove(path); err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Join(path, "in the way"), 0o700); err != nil {
				return err
			}
		}
		return real(name, data)
	}
	if err := Seal(path, secret(), password()); err == nil {
		t.Fatal("Seal succeeded over a folder")
	}
	if got := names(t, filepath.Dir(path)); len(got) != 1 {
		t.Fatalf("files left: %v", got)
	}
}

func TestRemoveDeletesDamagedCopies(t *testing.T) {
	for _, withVault := range []bool{true, false} {
		// A folder name that a glob pattern would misread.
		dir := filepath.Join(t.TempDir(), "users [old] {1}")
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "phrase.vault")
		// Two copies made by Seal itself.
		for range 2 {
			write(t, path, []byte("{"))
			if err := Seal(path, secret(), password()); err != nil {
				t.Fatal(err)
			}
		}
		if got := names(t, dir); len(got) != 3 {
			t.Fatalf("before: %v", got)
		}
		// The suffix for a second copy within one second, whatever the clock did above.
		write(t, path+".damaged-20261225T101112Z-12", []byte("{"))
		others := []string{
			"other.vault",
			"other.vault.damaged-20261225T101112Z",
			"phrase.vault.damaged-",
			"phrase.vault.damaged-notes.txt",
			"phrase.vault.damaged-20261225T101112Z.bak",
			"phrase.vault.damaged-20261225T101112Z-",
			"phrase.vault.backup",
		}
		for _, name := range others {
			write(t, filepath.Join(dir, name), []byte("mine"))
		}
		if !withVault {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		}
		if err := Remove(path); err != nil {
			t.Fatal(err)
		}
		slices.Sort(others)
		if got := names(t, dir); !slices.Equal(got, others) {
			t.Fatalf("vault present %v: left %v, want %v", withVault, got, others)
		}
	}
}

func TestRemoveWithoutFolder(t *testing.T) {
	if err := Remove(filepath.Join(t.TempDir(), "never made", "phrase.vault")); err != nil {
		t.Fatal(err)
	}
}

func TestRemoveLeavesNewerVault(t *testing.T) {
	path := filepath.Join(t.TempDir(), "phrase.vault")
	files := map[string]string{
		path:                               `{"version":2}`,
		path + ".tmp":                      "left by a crash",
		path + ".damaged-20261225T101112Z": "{",
	}
	for name, content := range files {
		write(t, name, []byte(content))
	}
	if err := Remove(path); !errors.Is(err, ErrNewer) {
		t.Fatalf("Remove of a newer file: %v", err)
	}
	if got := names(t, filepath.Dir(path)); len(got) != len(files) {
		t.Fatalf("files left: %v", got)
	}
	for name, content := range files {
		if string(read(t, name)) != content {
			t.Fatalf("%s changed", name)
		}
	}
}

func TestRemoveUnreadableVault(t *testing.T) {
	path := filepath.Join(t.TempDir(), "phrase.vault")
	write(t, path, []byte("{"))
	if err := Remove(path); err != nil {
		t.Fatal(err)
	}
	if got := names(t, filepath.Dir(path)); len(got) != 0 {
		t.Fatalf("files left: %v", got)
	}
}

func TestSealRefusesEmptySecret(t *testing.T) {
	path := sealed(t)
	before := read(t, path)
	for _, empty := range [][]byte{nil, {}} {
		if err := Seal(path, empty, password()); err == nil {
			t.Fatal("Seal of nothing succeeded")
		}
	}
	if !bytes.Equal(before, read(t, path)) {
		t.Fatal("file changed")
	}
	wantOpens(t, path, password(), secret())
}
