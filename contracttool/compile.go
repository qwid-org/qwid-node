// Package contracttool is what a wallet needs to deploy, call and read a
// contract besides signing: compiling Solidity for this chain's EVM, encoding
// arguments and naming the address a deployment will get. It holds no key and
// talks to no node.
package contracttool

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/crypto"
)

// MaxSourceBytes is the longest Solidity source Compile takes.
const MaxSourceBytes = 512 * 1024

var compileTimeout = time.Minute // replaced in tests

// Contract is one compiled contract that can be deployed.
type Contract struct {
	Name     string
	Bytecode string // hex, as solc prints it
	ABI      string // JSON
	Compiler string // solc's version
}

// evmVersion is the instruction set solc compiles for: what this chain runs.
const evmVersion = "paris"

// solImportWordRE finds the import keyword once comments and string literals
// are blanked out.
var solImportWordRE = regexp.MustCompile(`\bimport\b`)

// containsSolImport reports whether Solidity source has an import statement
// anywhere (WH-C1). The old line-start pattern missed `pragma ...; import
// "/path";` on one line (S8-04). Comments and string literals are blanked
// first, so a mention of the word there is not an import. --base-path and
// --allow-paths remain the actual confinement.
func containsSolImport(code string) bool {
	return solImportWordRE.MatchString(blankSolCommentsAndStrings(code))
}

// solLineBreak reports whether s starts with what ends a // comment for solc:
// LF, VT, FF, CR, U+2028 or U+2029.
func solLineBreak(s string) bool {
	return s[0] >= '\n' && s[0] <= '\r' || strings.HasPrefix(s, "\u2028") || strings.HasPrefix(s, "\u2029")
}

func blankSolCommentsAndStrings(code string) string {
	out := []byte(code)
	for i := 0; i < len(out); i++ {
		switch {
		case out[i] == '/' && i+1 < len(out) && out[i+1] == '/':
			for i < len(out) && !solLineBreak(code[i:]) {
				out[i] = ' '
				i++
			}
		case out[i] == '/' && i+1 < len(out) && out[i+1] == '*':
			end := strings.Index(code[i+2:], "*/")
			stop := len(out)
			if end >= 0 {
				stop = i + 2 + end + 2
			}
			for ; i < stop; i++ {
				out[i] = ' '
			}
			i--
		case out[i] == '"' || out[i] == '\'':
			q := out[i]
			out[i] = ' '
			for i++; i < len(out) && out[i] != q; i++ {
				if out[i] == '\\' && i+1 < len(out) {
					out[i] = ' '
					i++
				}
				out[i] = ' '
			}
			if i < len(out) {
				out[i] = ' '
			}
		}
	}
	return string(out)
}

// sanitizeSolcError strips the temp directory path from compiler output so
// filesystem structure and any included file contents are not leaked (WH-H1).
func sanitizeSolcError(s, tmpDir string) string {
	s = strings.ReplaceAll(s, tmpDir+string(filepath.Separator), "")
	s = strings.ReplaceAll(s, tmpDir, "")
	// The compiler quotes the source, which may be somebody else's: nothing in it
	// may move the terminal's cursor or colour a false line.
	s = strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, s)
	const maxLen = 2000
	if len(s) > maxLen {
		s = s[:maxLen] + "…(truncated)"
	}
	return s
}

// Compile compiles source with the solc on the PATH, for the EVM version this
// chain runs, and returns its deployable contracts by name: an interface or an
// abstract contract has no code and is left out. Imports are refused, and solc
// may read nothing but the source, copied into a directory of its own.
func Compile(source string) ([]Contract, error) {
	if source == "" {
		return nil, errors.New("No Solidity code provided")
	}
	if len(source) > MaxSourceBytes {
		return nil, errors.New("Contract code too large (max 512 KB)")
	}
	// WH-C1: Solidity `import` is the only way user code can pull in external
	// files (e.g. import "/etc/passwd"), so disallow it entirely. The
	// --base-path/--allow-paths confinement below is the backstop.
	if containsSolImport(source) {
		return nil, errors.New("import statements are not allowed")
	}
	solc, err := exec.LookPath("solc")
	if err != nil {
		return nil, errors.New("Solidity compiler error: solc is not installed (it must be on the PATH)")
	}
	tmpDir, err := os.MkdirTemp("", "qwid-solc-")
	if err != nil {
		return nil, errors.New("Failed to create temp dir")
	}
	defer os.RemoveAll(tmpDir)
	tmpPath := filepath.Join(tmpDir, "contract.sol")
	if err = os.WriteFile(tmpPath, []byte(source), 0600); err != nil {
		return nil, errors.New("Failed to write contract file")
	}
	// --base-path is the import root and --allow-paths the only extra
	// readable location.
	ctx, cancel := context.WithTimeout(context.Background(), compileTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, solc, "--evm-version", evmVersion, "--base-path", tmpDir, "--allow-paths", tmpDir,
		"--combined-json", "bin,abi", tmpPath)
	cmd.WaitDelay = time.Second
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("the Solidity compiler was stopped: it took more than %s", compileTimeout)
		}
		// WH-H1: absolute paths and file contents do not leave this function.
		return nil, errors.New("Solidity compiler error: " + sanitizeSolcError(stderr.String(), tmpDir))
	}
	return parseCombined(out.Bytes())
}

// parseCombined reads solc's --combined-json bin,abi. The ABI is an object
// since solc 0.8 and a string holding JSON before.
func parseCombined(out []byte) ([]Contract, error) {
	var parsed struct {
		Contracts map[string]struct {
			Bin string          `json:"bin"`
			ABI json.RawMessage `json:"abi"`
		} `json:"contracts"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal(out, &parsed); err != nil {
		return nil, errors.New("Solidity compiler error: its output cannot be read")
	}
	var cs []Contract
	for name, c := range parsed.Contracts {
		if c.Bin == "" {
			continue
		}
		abiText := string(c.ABI)
		var inner string
		if json.Unmarshal(c.ABI, &inner) == nil {
			abiText = inner
		}
		cs = append(cs, Contract{Name: name[strings.LastIndex(name, ":")+1:], Bytecode: c.Bin, ABI: abiText, Compiler: parsed.Version})
	}
	if len(cs) == 0 {
		return nil, errors.New("the source holds no contract that can be deployed")
	}
	sort.Slice(cs, func(i, j int) bool { return cs[i].Name < cs[j].Name }) // solc's own order
	return cs, nil
}

// Select picks the contract called name; with no name, the only one.
func Select(cs []Contract, name string) (Contract, error) {
	names := make([]string, len(cs))
	for i, c := range cs {
		if c.Name == name || (name == "" && len(cs) == 1) {
			return c, nil
		}
		names[i] = c.Name
	}
	if name == "" {
		return Contract{}, fmt.Errorf("the source holds several contracts, name one with -contract: %s", strings.Join(names, ", "))
	}
	return Contract{}, fmt.Errorf("the source holds no contract %q that can be deployed, only: %s", name, strings.Join(names, ", "))
}

// DecodeBytecode reads bytecode as solc writes it: hex, with or without 0x.
func DecodeBytecode(text string) ([]byte, error) {
	text = strings.TrimPrefix(strings.TrimSpace(text), "0x")
	if strings.Contains(text, "__") {
		return nil, errors.New("the bytecode needs a library linked into it first (it holds a __$…$__ placeholder)")
	}
	code, err := hex.DecodeString(text)
	if err != nil || len(code) == 0 {
		return nil, errors.New("the bytecode must be one line of hexadecimal digits")
	}
	return code, nil
}

// DeployedAddress is the address a deployment creates its contract at: the
// rule of core/evm EVM.Create for a transaction's sender, initcode, amount and
// nonce. A wallet computes it itself, so nobody it asks can name another one.
func DeployedAddress(sender common.Address, initcode []byte, amount, nonce int64) common.Address {
	var salt [32]byte
	copy(salt[:], common.GetByteInt64(amount))
	return crypto.CreateAddress(crypto.CreateAddress2(sender, salt, crypto.Keccak256(initcode)), uint64(nonce))
}
