package core

import (
	"encoding/hex"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/crypto/sha3"
)

// Contract input as a person writes it: a function's signature,
// "transfer(address,uint256)", and its arguments one per line; what it returns
// is read with the types in a second pair of brackets,
// "balanceOf(address)(uint256)". The notation is contracttool's, and
// parity_abi_test.go compares both.
//
// ponytail: simple types only. A list or a struct is refused; ready call data
// (0x…) covers those until somebody needs them typed.

// MaxCallData is contractreply.MaxCallData: the most call data the API runs.
const MaxCallData = 65536

var (
	signatureRE = regexp.MustCompile(`^([A-Za-z_$][A-Za-z0-9_$]*)\(([^()]*)\)(?:\(([^()]*)\))?$`)
	decimalRE   = regexp.MustCompile(`^-?[0-9]+$`)
	hexNumberRE = regexp.MustCompile(`^0x[0-9a-fA-F]+$`)
	numberedRE  = regexp.MustCompile(`^(bytes|u?int)([1-9][0-9]*)$`)
)

// abiType is one simple type: kind is its name without the size.
type abiType struct {
	kind string
	size int // bits of a number, bytes of a bytesN
}

func (t abiType) dynamic() bool { return t.kind == "string" || t.kind == "bytes" && t.size == 0 }

func (t abiType) name() string {
	if t.size == 0 {
		return t.kind
	}
	return t.kind + strconv.Itoa(t.size)
}

func parseTypes(list string) ([]abiType, error) {
	if list == "" {
		return nil, nil
	}
	var types []abiType
	for _, s := range strings.Split(list, ",") {
		t := abiType{kind: s}
		switch s {
		case "address", "bool", "string", "bytes":
		case "uint", "int":
			t.size = 256
		default:
			m := numberedRE.FindStringSubmatch(s)
			if m == nil {
				return nil, errf(CodeABIFunction, "a type is not supported")
			}
			n, err := strconv.Atoi(m[2])
			if err != nil || n > 256 || m[1] == "bytes" && n > 32 || m[1] != "bytes" && n%8 != 0 {
				return nil, errf(CodeABIFunction, "a type is not supported")
			}
			t = abiType{m[1], n}
		}
		types = append(types, t)
	}
	return types, nil
}

func parseSignature(text string) (name string, in, out []abiType, err error) {
	text = strings.TrimSpace(text)
	// Without its spaces "function f()" would name another function, "functionf()".
	if before, _, _ := strings.Cut(text, "("); strings.Contains(before, " ") {
		return "", nil, nil, errf(CodeABIFunction, "the function's name holds a space")
	}
	m := signatureRE.FindStringSubmatch(strings.ReplaceAll(text, " ", ""))
	if m == nil {
		return "", nil, nil, errf(CodeABIFunction, "not a function: name(types)")
	}
	if in, err = parseTypes(m[2]); err != nil {
		return "", nil, nil, err
	}
	out, err = parseTypes(m[3])
	return m[1], in, out, err
}

// EncodeCall is the call data of function with arguments, one per line; or
// function itself when it is ready call data in hex (0x…).
func EncodeCall(function, arguments string) ([]byte, error) {
	var data []byte
	if raw, ok := strings.CutPrefix(strings.TrimSpace(function), "0x"); ok {
		b, err := hex.DecodeString(raw)
		if err != nil || len(b) == 0 || strings.TrimSpace(arguments) != "" {
			return nil, errf(CodeContractData, "call data is hexadecimal digits, without arguments beside it")
		}
		data = b
	} else {
		name, in, _, err := parseSignature(function)
		if err != nil {
			return nil, err
		}
		names := make([]string, len(in))
		for i, t := range in {
			names[i] = t.name()
		}
		h := sha3.NewLegacyKeccak256()
		h.Write([]byte(name + "(" + strings.Join(names, ",") + ")"))
		packed, err := encodeArguments(in, arguments)
		if err != nil {
			return nil, err
		}
		data = append(h.Sum(nil)[:4], packed...)
	}
	if len(data) > MaxCallData {
		return nil, errf(CodeContractData, "%d bytes of call data, at most %d are allowed", len(data), MaxCallData)
	}
	return data, nil
}

// EncodeDeploy is the initcode of a deployment: the bytecode as a compiler
// writes it, in hex, and the constructor's arguments, one per line, by its
// types ("address,uint256", or "constructor(address,uint256)").
func EncodeDeploy(bytecode, types, arguments string) ([]byte, error) {
	// "__$…$__", a library not linked in yet, is no hex either.
	code, err := hex.DecodeString(strings.TrimPrefix(strings.TrimSpace(bytecode), "0x"))
	if err != nil || len(code) == 0 {
		return nil, errf(CodeContractData, "bytecode is one line of hexadecimal digits")
	}
	types = strings.TrimSpace(types)
	if !strings.Contains(types, "(") {
		types = "constructor(" + types + ")"
	}
	name, in, out, err := parseSignature(types)
	if err != nil {
		return nil, err
	}
	if name != "constructor" || out != nil {
		return nil, errf(CodeABIFunction, "not a constructor")
	}
	packed, err := encodeArguments(in, arguments)
	if err != nil {
		return nil, err
	}
	code = append(code, packed...)
	if len(code) > MaxInitCode {
		return nil, errf(CodeContractData, "the contract's code is %d bytes, at most %d are allowed", len(code), MaxInitCode)
	}
	return code, nil
}

func encodeArguments(in []abiType, text string) ([]byte, error) {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	// The line break after the last one, or a field left empty.
	if len(lines) == len(in)+1 && strings.TrimSpace(lines[len(in)]) == "" {
		lines = lines[:len(in)]
	}
	if len(lines) != len(in) {
		return nil, errf(CodeABIArguments, "%d arguments, the function takes %d", len(lines), len(in))
	}
	var head, tail []byte
	for i, t := range in {
		v, err := encodeValue(t, lines[i])
		if err != nil {
			return nil, errf(CodeABIArguments, "argument %d does not fit %s", i+1, t.name())
		}
		if t.dynamic() {
			head = append(head, word(big.NewInt(int64(32*len(in)+len(tail))))...)
			tail = append(append(tail, word(big.NewInt(int64(len(v))))...), v...)
			tail = append(tail, make([]byte, (32-len(v)%32)%32)...)
		} else {
			head = append(head, v...)
		}
	}
	return append(head, tail...), nil
}

// word is n as 32 bytes, a negative one as two's complement.
func word(n *big.Int) []byte {
	if n.Sign() < 0 {
		n = new(big.Int).Add(n, new(big.Int).Lsh(big.NewInt(1), 256))
	}
	return n.FillBytes(make([]byte, 32))
}

// bounds are the least number of type t and the first above its range.
func (t abiType) bounds() (lo, hi *big.Int) {
	lo, hi = new(big.Int), new(big.Int).Lsh(big.NewInt(1), uint(t.size))
	if t.kind == "int" {
		hi.Rsh(hi, 1)
		lo.Neg(hi)
	}
	return lo, hi
}

var errValue = errf(CodeABIArguments, "the value does not fit its type")

// encodeValue is one argument: a whole word, or a dynamic one's bytes. Nothing
// is rounded, cut or guessed.
func encodeValue(t abiType, s string) ([]byte, error) {
	if t.kind == "string" { // as typed, spaces included
		if !utf8.ValidString(s) {
			return nil, errValue
		}
		return []byte(s), nil
	}
	s = strings.TrimSpace(s)
	switch t.kind {
	case "address":
		a, err := ParseAddress(s)
		return append(make([]byte, 12), a[:]...), err
	case "bool":
		if s != "true" && s != "false" {
			return nil, errValue
		}
		n := new(big.Int)
		if s == "true" {
			n.SetInt64(1)
		}
		return word(n), nil
	case "bytes":
		digits, ok := strings.CutPrefix(s, "0x")
		b, err := hex.DecodeString(digits)
		if !ok || err != nil || t.size > 0 && len(b) != t.size {
			return nil, errValue
		}
		if t.size > 0 {
			b = append(b, make([]byte, 32-len(b))...)
		}
		return b, nil
	}
	n, ok := new(big.Int), false
	switch {
	case decimalRE.MatchString(s) && len(s) <= 80:
		n, ok = n.SetString(s, 10)
	case hexNumberRE.MatchString(s):
		n, ok = n.SetString(s[2:], 16)
	}
	lo, hi := t.bounds()
	if !ok || n.Cmp(lo) < 0 || n.Cmp(hi) >= 0 {
		return nil, errValue
	}
	return word(n), nil
}

// DecodeResult is what a call of function returned, one value per line, by the
// types in the signature's second pair of brackets; "" when it names none. Text
// is quoted by quoteText, so a contract's string cannot pass for another line,
// hide what it holds or close its quotes with a character that looks like one.
func DecodeResult(function string, output []byte) (string, error) {
	if strings.HasPrefix(strings.TrimSpace(function), "0x") {
		return "", nil
	}
	_, _, out, err := parseSignature(function)
	if err != nil || len(out) == 0 {
		return "", err
	}
	bad := errf(CodeContractResult, "the returned data does not match the types")
	if len(output) < 32*len(out) {
		return "", bad
	}
	lines := make([]string, len(out))
	for i, t := range out {
		w := output[32*i : 32*i+32]
		n := new(big.Int).SetBytes(w)
		switch {
		case t.dynamic():
			size := int64(len(output))
			if !n.IsInt64() || n.Int64() > size-32 {
				return "", bad
			}
			at := n.Int64() + 32
			length := new(big.Int).SetBytes(output[at-32 : at])
			if !length.IsInt64() || length.Int64() > size-at {
				return "", bad
			}
			v := output[at : at+length.Int64()]
			if lines[i] = "0x" + hex.EncodeToString(v); t.kind == "string" {
				lines[i] = quoteText(string(v))
			}
		case t.kind == "address":
			if slices.ContainsFunc(w[:12], func(b byte) bool { return b != 0 }) {
				return "", bad
			}
			lines[i] = AddressText([20]byte(w[12:]))
		case t.kind == "bool":
			if !n.IsInt64() || n.Int64() > 1 {
				return "", bad
			}
			lines[i] = strconv.FormatBool(n.Sign() > 0)
		case t.kind == "bytes":
			lines[i] = "0x" + hex.EncodeToString(w[:t.size])
		default:
			if t.kind == "int" && w[0] >= 0x80 {
				n.Sub(n, new(big.Int).Lsh(big.NewInt(1), 256))
			}
			if lo, hi := t.bounds(); n.Cmp(lo) < 0 || n.Cmp(hi) >= 0 {
				return "", bad
			}
			lines[i] = n.String()
		}
	}
	return strings.Join(lines, "\n"), nil
}

// quoteText is s in double quotes, on one line, with everything but plain ASCII
// and Latin, Greek and Cyrillic letters escaped: other characters can look like
// the closing quote, be invisible or reorder the line. It is
// keyactions.quoteText (TestResultMatchesTerminalWallet).
func quoteText(s string) string {
	var b strings.Builder
	for _, r := range strconv.Quote(s) {
		if r <= '~' || (r < 0x590 || r >= 0x1E00 && r < 0x2000) && (unicode.IsUpper(r) || unicode.IsLower(r)) {
			b.WriteRune(r)
		} else {
			b.WriteString(strings.Trim(strconv.QuoteRuneToASCII(r), "'"))
		}
	}
	return b.String()
}
