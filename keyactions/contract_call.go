package keyactions

import (
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"reflect"
	"strings"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/abi"
)

// EncodeContractCall is the call data of the ABI's function signature
// ("transfer(address,uint256)") with the comma-separated arguments a person
// typed, each encoded by its declared type; readable is what that data says,
// decoded back from it, one line per argument. An argument its type does not
// hold exactly is refused, never rounded, cut or wrapped: the wallet used to
// encode every number as 64 bits, so 20 tokens of 18 decimals became 1.55
// (GHSA-f88m-8fh7-6xr7).
//
// Written: a number in digits or 0x…; an address as qwd2… or 0x…; true or
// false; bytes as 0x…; text as it is, or in quotes when it holds a comma or
// begins or ends with a space; an array as [a,b]. A tuple is not supported.
func EncodeContractCall(abiJSON, signature, arguments string) (data []byte, readable string, err error) {
	// The ABI is pasted text.
	defer func() {
		if r := recover(); r != nil {
			data, readable, err = nil, "", errors.New("the arguments cannot be encoded by this ABI")
		}
	}()
	if err := ABITextRefusal(abiJSON); err != nil {
		return nil, "", err
	}
	parsed, err := abi.JSON(strings.NewReader(abiJSON))
	if err != nil {
		return nil, "", errors.New("the ABI cannot be read")
	}
	var method *abi.Method
	for _, m := range parsed.Methods {
		if m.Sig == signature {
			method = &m
			break
		}
	}
	if method == nil {
		if strings.Contains(signature, "tuple") {
			return nil, "", errors.New("a function taking a tuple is not supported here: paste its encoded data")
		}
		return nil, "", errors.New("the function is not in the ABI")
	}
	texts, err := splitArguments(arguments)
	if err != nil {
		return nil, "", err
	}
	if len(texts) != len(method.Inputs) {
		return nil, "", fmt.Errorf("%s takes %d argument(s), %d given", signature, len(method.Inputs), len(texts))
	}
	values := make([]interface{}, len(texts))
	for i, in := range method.Inputs {
		err := ArgumentTypeRefusal(in.Type)
		var v reflect.Value
		if err == nil {
			v, err = argumentValue(in.Type, texts[i])
		}
		if err != nil {
			return nil, "", fmt.Errorf("argument %d (%s): %w", i+1, strings.TrimSpace(in.Type.String()+" "+in.Name), err)
		}
		values[i] = v.Interface()
	}
	packed, err := method.Inputs.Pack(values...)
	if err != nil {
		return nil, "", fmt.Errorf("the arguments cannot be encoded: %w", err)
	}
	if len(values) == 0 {
		return append([]byte{}, method.ID...), "No arguments.", nil
	}
	back, err := method.Inputs.UnpackValues(packed)
	if err == nil {
		readable = readableValues(method.Inputs, back)
	}
	if err != nil || readable != readableValues(method.Inputs, values) {
		return nil, "", errors.New("the encoded data does not read back as the arguments")
	}
	return append(append([]byte{}, method.ID...), packed...), readable, nil
}

// ArgumentTypeRefusal refuses a type whose values cannot be made from typed
// text: an integer size the ABI does not have (its parser takes any, also
// "uint9999999999999"), and one too large by itself.
func ArgumentTypeRefusal(t abi.Type) error {
	for e := &t; e != nil; e = e.Elem {
		if (e.T == abi.IntTy || e.T == abi.UintTy) && (e.Size < 8 || e.Size > 256 || e.Size%8 != 0) {
			return fmt.Errorf("%s is no type of the ABI", e)
		}
	}
	if fixedBytes(t) > maxFixedBytes {
		return fmt.Errorf("%s is larger than any transaction can carry", t)
	}
	return nil
}

// maxFixedBytes bounds the memory an argument takes for its type alone, before
// its text is read. The ABI is somebody's file and can name "uint8[1000000000000]".
const maxFixedBytes = 16 << 20

func fixedBytes(t abi.Type) float64 {
	switch t.T {
	case abi.FixedBytesTy:
		return float64(t.Size)
	case abi.ArrayTy:
		return float64(t.Size) * fixedBytes(*t.Elem)
	case abi.SliceTy: // each item is made as it is read
		return max(32, fixedBytes(*t.Elem))
	case abi.TupleTy:
		sum := 0.0
		for _, e := range t.TupleElems {
			sum += fixedBytes(*e)
		}
		return sum
	}
	return 32
}

// splitArguments cuts s at the commas outside quotes and brackets.
func splitArguments(s string) ([]string, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	var parts []string
	depth, start := 0, 0
	quote := byte(0)
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		// An apostrophe inside a word is text; a quote opens an argument.
		case (c == '"' || c == '\'') && strings.TrimSpace(s[start:i]) == "" ||
			(c == '"' || c == '\'') && depth > 0 && strings.ContainsRune("[,", lastNonSpace(s[:i])):
			quote = c
		case c == '[':
			depth++
		case c == ']':
			if depth--; depth < 0 {
				return nil, errors.New("a ] without its [")
			}
		case c == ',' && depth == 0:
			parts, start = append(parts, strings.TrimSpace(s[start:i])), i+1
		}
	}
	if quote != 0 {
		return nil, errors.New("a quoted text is not closed")
	}
	if depth != 0 {
		return nil, errors.New("a [ without its ]")
	}
	return append(parts, strings.TrimSpace(s[start:])), nil
}

func lastNonSpace(s string) rune {
	if s = strings.TrimSpace(s); s == "" {
		return 0
	}
	return rune(s[len(s)-1])
}

// argumentValue is text as the Go value abi packs for type t.
func argumentValue(t abi.Type, text string) (reflect.Value, error) {
	none := reflect.Value{}
	switch t.T {
	case abi.IntTy, abi.UintTy:
		n, err := wholeNumber(text)
		if err != nil {
			return none, err
		}
		low, high := new(big.Int), new(big.Int).Lsh(common.Big1, uint(t.Size))
		if t.T == abi.IntTy {
			high.Rsh(high, 1)
			low.Neg(high)
		}
		if n.Cmp(low) < 0 || n.Cmp(high) >= 0 {
			return none, fmt.Errorf("%s is outside the range of %s", text, t.String())
		}
		v := reflect.New(t.GetType()).Elem()
		switch v.Kind() {
		case reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			v.SetInt(n.Int64())
		case reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			v.SetUint(n.Uint64())
		default:
			v.Set(reflect.ValueOf(n))
		}
		return v, nil
	case abi.BoolTy:
		if text != "true" && text != "false" {
			return none, errors.New("write true or false")
		}
		return reflect.ValueOf(text == "true"), nil
	case abi.AddressTy:
		b, err := common.ParseAddressInput(text)
		if err != nil {
			return none, err
		}
		a, err := common.BytesToAddress(b[:])
		return reflect.ValueOf(a), err
	case abi.StringTy:
		if n := len(text); n > 0 && (text[0] == '"' || text[0] == '\'') {
			if n < 2 || text[n-1] != text[0] {
				return none, errors.New("write the whole text inside one pair of quotes")
			}
			text = text[1 : n-1]
		}
		return reflect.ValueOf(text), nil
	case abi.BytesTy, abi.FixedBytesTy:
		digits, ok := strings.CutPrefix(text, "0x")
		b, err := hex.DecodeString(digits)
		if !ok || err != nil {
			return none, errors.New("write bytes as 0x and pairs of hex digits")
		}
		if t.T == abi.BytesTy {
			return reflect.ValueOf(b), nil
		}
		if len(b) != t.Size {
			return none, fmt.Errorf("%d byte(s) given, %s takes exactly %d", len(b), t.String(), t.Size)
		}
		v := reflect.New(t.GetType()).Elem()
		reflect.Copy(v, reflect.ValueOf(b))
		return v, nil
	case abi.SliceTy, abi.ArrayTy:
		if len(text) < 2 || text[0] != '[' || text[len(text)-1] != ']' {
			return none, errors.New("write an array as [a,b]")
		}
		texts, err := splitArguments(text[1 : len(text)-1])
		if err != nil {
			return none, err
		}
		if t.T == abi.ArrayTy && len(texts) != t.Size {
			return none, fmt.Errorf("%d element(s) given, %s takes exactly %d", len(texts), t.String(), t.Size)
		}
		v := reflect.New(t.GetType()).Elem()
		if t.T == abi.SliceTy {
			v.Set(reflect.MakeSlice(t.GetType(), len(texts), len(texts)))
		}
		for i, s := range texts {
			e, err := argumentValue(*t.Elem, s)
			if err != nil {
				return none, fmt.Errorf("element %d: %w", i+1, err)
			}
			v.Index(i).Set(e)
		}
		return v, nil
	}
	return none, errors.New("this type is not supported here: paste the encoded data")
}

// wholeNumber reads digits with an optional minus, or 0x and hex digits. No
// exponent, fraction or separator: "1e18" used to be read as 1.
func wholeNumber(text string) (*big.Int, error) {
	digits, base, set := strings.TrimPrefix(text, "-"), 10, "0123456789"
	if h, ok := strings.CutPrefix(text, "0x"); ok {
		digits, base, set = h, 16, "0123456789abcdefABCDEF"
	}
	if digits == "" || strings.Trim(digits, set) != "" {
		return nil, fmt.Errorf("%q is not a whole number: write it in full, in digits only", text)
	}
	n, _ := new(big.Int).SetString(digits, base)
	if strings.HasPrefix(text, "-") {
		n.Neg(n)
	}
	return n, nil
}
