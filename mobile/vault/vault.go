// Package vault keeps the recovery words of a desktop wallet in one file,
// sealed under a password: Argon2id over the password's NFC form, AES-256-GCM
// over the words, the header bound as associated data.
//
// The words are real money, so the file is replaced only by one that was
// written, synced, read back and opened, and a file that cannot be read is
// never deleted by sealing over it. The callers' slices are never modified.
//
// The temporary file has a fixed name: one process at a time writes a vault. The
// program sees to that with the lock on its data folder.
package vault

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
	"golang.org/x/text/unicode/norm"
)

// State is what StateOf finds at a vault's path.
type State string

const (
	StateEmpty      State = "empty"      // no file
	StateSealed     State = "sealed"     // a file whose header can be used
	StateUnreadable State = "unreadable" // a file whose header cannot be used
	StateNewer      State = "newer"      // written by a later version; left alone
)

var (
	// ErrPassword: the cipher cannot tell a wrong password from a changed file.
	ErrPassword = errors.New("wrong password, or the wallet file is damaged")
	ErrNewer    = errors.New("the wallet file was written by a newer version of this program")
	ErrMissing  = errors.New("there is no wallet file")
	ErrShort    = errors.New("the password needs at least 10 characters")

	ErrUnreadable = errors.New("the wallet file cannot be read: it is damaged")
)

const (
	fileVersion = 1
	kdfName     = "argon2id"
	domain      = "QWID-phrase-vault-v1"
	minPassword = 10 // characters of the NFC form

	keyLen   = 32
	saltLen  = 16
	nonceLen = 12
	tagLen   = 16
)

type kdfParams struct {
	Time      uint32 `json:"time"`
	MemoryKiB uint32 `json:"memoryKiB"`
	Threads   uint8  `json:"threads"`
}

// params seals new files; a file is opened with the parameters it names.
var params = kdfParams{Time: 3, MemoryKiB: 64 * 1024, Threads: 4}

// valid bounds the work and memory a file can ask for before it is trusted.
func (p kdfParams) valid() bool {
	return p.Time >= 1 && p.Time <= 10 &&
		p.MemoryKiB >= 8*1024 && p.MemoryKiB <= 1024*1024 &&
		p.Threads >= 1 && p.Threads <= 16
}

type vaultFile struct {
	Version uint32 `json:"version"`
	KDF     string `json:"kdf"`
	kdfParams
	Salt  []byte `json:"salt"`
	Nonce []byte `json:"nonce"`
	Data  []byte `json:"data"`
}

// parse returns ErrNewer or ErrUnreadable for a file that cannot be opened by
// any password. The version is read first: a later one may change the rest.
func parse(content []byte) (vaultFile, error) {
	var head struct {
		Version uint32 `json:"version"`
	}
	if json.Unmarshal(content, &head) != nil {
		return vaultFile{}, ErrUnreadable
	}
	if head.Version > fileVersion {
		return vaultFile{}, ErrNewer
	}
	var f vaultFile
	if json.Unmarshal(content, &f) != nil ||
		f.Version != fileVersion || f.KDF != kdfName || !f.valid() ||
		len(f.Salt) != saltLen || len(f.Nonce) != nonceLen || len(f.Data) < tagLen {
		return vaultFile{}, ErrUnreadable
	}
	return f, nil
}

func (f vaultFile) associatedData() []byte {
	ad := []byte(domain)
	for _, v := range []uint32{f.Version, f.Time, f.MemoryKiB, uint32(f.Threads)} {
		ad = binary.BigEndian.AppendUint32(ad, v)
	}
	return append(ad, f.Salt...)
}

// cipherFor derives the file's key. password is already normalised.
func (f vaultFile) cipherFor(password []byte) (cipher.AEAD, error) {
	key := argon2.IDKey(password, f.Salt, f.Time, f.MemoryKiB, f.Threads, keyLen)
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func (f vaultFile) open(password []byte) ([]byte, error) {
	aead, err := f.cipherFor(password)
	if err != nil {
		return nil, err
	}
	secret, err := aead.Open(nil, f.Nonce, f.Data, f.associatedData())
	if err != nil {
		return nil, ErrPassword
	}
	return secret, nil
}

// encrypt returns the content of a new file. password is already normalised.
func encrypt(secret, password []byte) ([]byte, error) {
	f := vaultFile{Version: fileVersion, KDF: kdfName, kdfParams: params,
		Salt: make([]byte, saltLen), Nonce: make([]byte, nonceLen)}
	if _, err := rand.Read(f.Salt); err != nil {
		return nil, err
	}
	if _, err := rand.Read(f.Nonce); err != nil {
		return nil, err
	}
	aead, err := f.cipherFor(password)
	if err != nil {
		return nil, err
	}
	f.Data = aead.Seal(nil, f.Nonce, secret, f.associatedData())
	return json.Marshal(f)
}

// normalise returns the NFC form of password in a slice of its own, which the
// caller zeroes. (norm.NFC.Bytes may return its argument.)
func normalise(password []byte) []byte {
	// NFC at most triples a text's length, so the slice is not reallocated.
	return norm.NFC.Append(make([]byte, 0, 3*len(password)+16), password...)
}

// newPassword is normalise for a password about to protect a file.
func newPassword(password []byte) ([]byte, error) {
	p := normalise(password)
	if utf8.RuneCount(p) < minPassword {
		clear(p)
		return nil, ErrShort
	}
	return p, nil
}

// load reads and parses the file. content is returned with ErrUnreadable too.
func load(path string) (content []byte, f vaultFile, err error) {
	content, err = os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, f, ErrMissing
	}
	if err != nil {
		return nil, f, err
	}
	f, err = parse(content)
	return content, f, err
}

// StateOf says what is at path, without a password. It returns an error only
// when the path cannot be read at all.
func StateOf(path string) (State, error) {
	_, _, err := load(path)
	switch {
	case err == nil:
		return StateSealed, nil
	case errors.Is(err, ErrMissing):
		return StateEmpty, nil
	case errors.Is(err, ErrNewer):
		return StateNewer, nil
	case errors.Is(err, ErrUnreadable):
		return StateUnreadable, nil
	}
	return "", err
}

// Seal writes secret under password, replacing what is at path. An unreadable
// file there is kept as <path>.damaged-<UTC time>; a newer one is refused, and
// so is an empty secret, which would replace the words with nothing.
func Seal(path string, secret, password []byte) error {
	if len(secret) == 0 {
		return errors.New("there is nothing to seal")
	}
	p, err := newPassword(password)
	if err != nil {
		return err
	}
	defer clear(p)
	content, _, err := load(path)
	var damaged []byte
	switch {
	case err == nil, errors.Is(err, ErrMissing):
	case errors.Is(err, ErrUnreadable):
		damaged = content
	default:
		return err
	}
	return replace(path, secret, p, damaged)
}

// Open returns the secret; the caller zeroes it.
func Open(path string, password []byte) ([]byte, error) {
	_, f, err := load(path)
	if err != nil {
		return nil, err
	}
	p := normalise(password)
	defer clear(p)
	return f.open(p)
}

// Change seals the file's secret under new, if old opens it.
func Change(path string, old, new []byte) error {
	p, err := newPassword(new)
	if err != nil {
		return err
	}
	defer clear(p)
	secret, err := Open(path, old)
	if err != nil {
		return err
	}
	defer clear(secret)
	return replace(path, secret, p, nil)
}

// Remove deletes the vault, the copies of damaged files that Seal made of it
// and a temporary file a crash may have left: each may hold the encrypted
// words. A vault that is not there is no error.
//
// A vault of a newer version may hold the only copy of the words, so it is left
// alone: Remove returns ErrNewer and deletes nothing. The same holds for one
// that cannot be read at all, whose version is unknown.
func Remove(path string) error {
	_, _, err := load(path)
	if err != nil && !errors.Is(err, ErrMissing) && !errors.Is(err, ErrUnreadable) {
		return err
	}
	doomed, err := damagedCopiesOf(path)
	if err != nil {
		return err
	}
	// The vault goes last: after a failure it is still there to remove again.
	for _, name := range append(doomed, temporary(path), path) {
		if err := os.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	syncDir(path)
	return nil
}

// damagedName is what follows damagedPrefix(path) in the name of a copy: the
// time, and freeName's number if that second was taken.
var damagedName = regexp.MustCompile(`^[0-9]{8}T[0-9]{6}Z(-[0-9]+)?$`)

func damagedPrefix(path string) string { return path + ".damaged-" }

// damagedCopiesOf lists the folder rather than using a glob, which would read
// characters such as [ ] in the path as a pattern.
func damagedCopiesOf(path string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Dir(path))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	prefix := damagedPrefix(filepath.Base(path))
	var copies []string
	for _, e := range entries {
		rest, ok := strings.CutPrefix(e.Name(), prefix)
		if ok && !e.IsDir() && damagedName.MatchString(rest) {
			copies = append(copies, filepath.Join(filepath.Dir(path), e.Name()))
		}
	}
	return copies, nil
}

func temporary(path string) string { return path + ".tmp" }

// replace puts a new file at path. Whatever fails, path keeps what it had.
// damaged, if not nil, is the content at path, to be kept in a copy.
func replace(path string, secret, password, damaged []byte) error {
	content, err := encrypt(secret, password)
	if err != nil {
		return err
	}
	tmp := temporary(path)
	if err := os.Remove(tmp); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	defer os.Remove(tmp) // gone already after the rename
	if err := writeFile(tmp, content); err != nil {
		return err
	}
	if err := check(tmp, content, secret, password); err != nil {
		return err
	}
	var kept string // the copy of damaged, removed again if path keeps it
	if damaged != nil {
		// A copy, not a rename: path is never without a file.
		kept, err = freeName(damagedPrefix(path) + time.Now().UTC().Format("20060102T150405Z"))
		if err != nil {
			return err
		}
		if err = writeFile(kept, damaged); err != nil {
			os.Remove(kept)
			return err
		}
		syncDir(path)
	}
	if err = os.Rename(tmp, path); err != nil {
		if kept != "" {
			os.Remove(kept)
		}
		return err
	}
	syncDir(path)
	return nil
}

// check reads the written file back and opens it. Its errors wrap nothing: they
// are no wrong password and no damaged wallet.
func check(path string, content, secret, password []byte) error {
	back, f, err := load(path)
	if err != nil {
		return fmt.Errorf("the wallet file did not read back as written: %v", err)
	}
	if !bytes.Equal(back, content) {
		return errors.New("the wallet file did not read back as written")
	}
	got, err := f.open(password)
	defer clear(got)
	if err != nil {
		return fmt.Errorf("the written wallet file does not open: %v", err)
	}
	if !bytes.Equal(got, secret) {
		return errors.New("the written wallet file does not open")
	}
	return nil
}

// freeName returns name, or name-1, name-2 and so on, whichever is not taken.
func freeName(name string) (string, error) {
	candidate := name
	for i := 1; ; i++ {
		_, err := os.Lstat(candidate)
		if errors.Is(err, fs.ErrNotExist) {
			return candidate, nil
		}
		if err != nil {
			return "", err
		}
		candidate = fmt.Sprintf("%s-%d", name, i)
	}
}

// writeFile creates path, readable by its owner only, and syncs it. It is a
// variable so that tests can make it fail.
var writeFile = func(path string, data []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	return errors.Join(err, file.Close())
}

// syncDir makes a rename or removal in path's folder durable, where the system
// allows it (not on Windows). Its failure is not reported: the change has
// happened by then, and saying otherwise would name the wrong password as the
// one in force.
func syncDir(path string) {
	if runtime.GOOS == "windows" {
		return
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return
	}
	defer dir.Close()
	_ = dir.Sync()
}
