package keyactions

import (
	"bytes"
	"errors"
	"fmt"
	"math/big"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/abi"
)

// ABITextRefusal refuses an ABI whose names could pass for other text: wallets
// print them, also before the user confirms. Solidity writes them in plain
// ASCII, and JSON can hold a control character only as an escape. A name is one
// word and a type has nothing after it: the ABI parser itself takes both
// "locked: false   owner" and "uint256 free, no coins move".
func ABITextRefusal(text string) error {
	if strings.ContainsFunc(text, func(r rune) bool { return r == '\\' || r > '~' || r < ' ' && !strings.ContainsRune("\n\r\t", r) }) {
		return errors.New("the ABI holds characters no ABI needs (an escape, or not plain ASCII)")
	}
	// Without escapes every "name" and "type" of the JSON is found this way.
	for _, m := range abiNameOrType.FindAllStringSubmatch(text, -1) {
		if want := map[string]*regexp.Regexp{"name": abiName, "type": abiType}[strings.ToLower(m[1])]; !want.MatchString(m[2]) {
			return fmt.Errorf("the ABI holds a %s no contract can have: %q", strings.ToLower(m[1]), m[2])
		}
	}
	return nil
}

var (
	abiNameOrType = regexp.MustCompile(`(?i)"(name|type)"\s*:\s*"([^"]*)"`) // the parser ignores the case of a key
	abiName       = regexp.MustCompile(`^([A-Za-z_$][A-Za-z0-9_$]*)?$`)
	abiType       = regexp.MustCompile(`^[a-z]+[0-9x]*(\[[0-9]*\]){0,16}$`) // the parser recurses once per bracket pair
)

// ReadableResult turns what a contract call returned into text a person can
// read: one line per returned value, by the types of the ABI. The function is
// the one the call data names (its first 4 bytes), whatever the front end
// has selected. An error says why the bytes cannot be read; the front ends show
// it beside the hex. Numbers are shown exactly as returned: the ABI does not say
// which of them are amounts.
func ReadableResult(abiJSON string, input, output []byte) (text string, err error) {
	// The ABI is pasted text and the output is a contract's.
	defer func() {
		if r := recover(); r != nil {
			text, err = "", errors.New("the returned data does not match the ABI")
		}
	}()
	if strings.TrimSpace(abiJSON) == "" {
		return "", errors.New("load the contract's ABI to see the value")
	}
	if err := ABITextRefusal(abiJSON); err != nil {
		return "", err
	}
	parsed, err := abi.JSON(strings.NewReader(abiJSON))
	if err != nil {
		return "", errors.New("the ABI cannot be read")
	}
	if len(input) < 4 {
		return "", errors.New("the call data names no function")
	}
	var method *abi.Method
	for _, m := range parsed.Methods {
		if bytes.Equal(m.ID, input[:4]) {
			method = &m
			break
		}
	}
	if method == nil {
		return "", errors.New("the called function is not in the ABI")
	}
	if len(method.Outputs) == 0 {
		return "The function returns no value.", nil
	}
	if len(output) == 0 {
		return "", errors.New("nothing was returned: check the contract address")
	}
	if DecodesTooLarge(method.Outputs, len(output)) {
		return "", errors.New("the returned data is too large to show as text")
	}
	values, err := method.Outputs.UnpackValues(output)
	if err != nil || len(values) != len(method.Outputs) {
		return "", errors.New("the returned data does not match the ABI")
	}
	return readableValues(method.Outputs, values), nil
}

// readableValues is one line per value, by the types and names of args.
func readableValues(args abi.Arguments, values []interface{}) string {
	lines := make([]string, len(values))
	for i, v := range values {
		out := args[i]
		lines[i] = readableValue(out.Type, reflect.ValueOf(v))
		switch {
		case out.Name != "":
			lines[i] = out.Name + ": " + lines[i]
		case len(values) > 1:
			lines[i] = fmt.Sprintf("%d: %s", i+1, lines[i])
		}
	}
	return strings.Join(lines, "\n")
}

// maxDecoded bounds the memory a contract's result may take once decoded.
const maxDecoded = 64 << 20

// DecodesTooLarge reports whether size bytes could decode to more than that.
func DecodesTooLarge(args abi.Arguments, size int) bool {
	decoded := 0.0
	for _, a := range args {
		decoded += mostDecoded(a.Type, float64(size))
	}
	return decoded > maxDecoded
}

// mostDecoded is the most bytes a value of type t can decode to from size
// bytes. The parts of a list or a struct may all point at the same bytes, so a
// few kilobytes from a hostile contract could otherwise fill the memory.
func mostDecoded(t abi.Type, size float64) float64 {
	switch t.T {
	case abi.StringTy, abi.BytesTy:
		return size + 64
	case abi.FixedBytesTy: // the parser takes any size, also "bytes1000000000"
		return float64(t.Size) + 64
	case abi.SliceTy, abi.ArrayTy: // an element takes a word at least; a fixed list has room for all of its own
		return 64 + max(size/32, float64(t.Size))*mostDecoded(*t.Elem, size)
	case abi.TupleTy:
		sum := 64.0
		for _, e := range t.TupleElems {
			sum += mostDecoded(*e, size)
		}
		return sum
	}
	return 64
}

// readableValue is one value of ABI type t. Text is quoted by quoteText,
// so a contract's string cannot pass for another line of the result or close
// its quotes with a character that looks like one.
func readableValue(t abi.Type, v reflect.Value) string {
	switch t.T {
	case abi.AddressTy:
		a := v.Interface().(common.Address).ByteValue
		if a == ([common.AddressLength]byte{}) {
			return "none (the zero address)"
		}
		return common.AddressForCopy(a)
	case abi.StringTy:
		return quoteText(v.String())
	case abi.BytesTy, abi.FixedBytesTy, abi.FunctionTy:
		b := make([]byte, v.Len())
		reflect.Copy(reflect.ValueOf(b), v)
		return fmt.Sprintf("0x%x", b)
	case abi.SliceTy, abi.ArrayTy:
		items := make([]string, v.Len())
		for i := range items {
			items[i] = readableValue(*t.Elem, v.Index(i))
		}
		return "[" + strings.Join(items, ", ") + "]"
	case abi.TupleTy:
		items := make([]string, len(t.TupleElems))
		for i, e := range t.TupleElems {
			items[i] = t.TupleRawNames[i] + ": " + readableValue(*e, v.Field(i))
		}
		return "{" + strings.Join(items, ", ") + "}"
	}
	if n, ok := v.Interface().(*big.Int); ok {
		return n.String()
	}
	return fmt.Sprint(v.Interface())
}

// quoteText is s in double quotes, on one line, with everything but plain ASCII
// and Latin, Greek and Cyrillic letters escaped: other characters can look like
// the closing quote, be invisible or reorder the line.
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
