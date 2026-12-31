package contracttool

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"reflect"
	"regexp"
	"sort"
	"strings"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/abi"
	"github.com/qwid-org/qwid-node/keyactions"
)

// Function is a contract function (or constructor) to encode arguments for.
type Function struct {
	Method abi.Method
	// ABI is JSON that describes the function, for keyactions.ReadableResult.
	ABI string
	// FromABI: the contract's ABI described it, so Method says whether it
	// takes an amount and what it returns. A typed signature may not.
	FromABI bool
}

// PayableRefusal refuses an amount sent to a function the ABI says takes none:
// it would revert, for its fee.
func (f Function) PayableRefusal(amount int64) error {
	if amount > 0 && f.FromABI && !f.Method.IsPayable() {
		return fmt.Errorf("%s takes no QWD (it is not payable): leave -amount out", f.label())
	}
	return nil
}

func (f Function) label() string {
	if f.Method.Type == abi.Constructor {
		return "the constructor"
	}
	return f.Method.Sig
}

// ParseABI reads a contract's ABI. The ABI is somebody's file.
func ParseABI(text string) (parsed abi.ABI, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = errors.New("the ABI cannot be read")
		}
	}()
	if err = keyactions.ABITextRefusal(text); err != nil {
		return parsed, err
	}
	if parsed, err = abi.JSON(strings.NewReader(text)); err != nil {
		return parsed, fmt.Errorf("the ABI cannot be read: %w", err)
	}
	return parsed, nil
}

// ConstructorOf is the constructor abiJSON describes; a contract without one
// has a constructor of no arguments that takes no amount.
func ConstructorOf(abiJSON string) (Function, error) {
	parsed, err := ParseABI(abiJSON)
	if err != nil {
		return Function{}, err
	}
	m := parsed.Constructor
	m.Type = abi.Constructor
	return Function{Method: m, ABI: abiJSON, FromABI: true}, nil
}

// FunctionOf finds what the user called name. With an ABI: a function's name,
// or its full signature when the name is overloaded. Without one name must be a
// full signature, "transfer(address,uint256)", with the returned types in a
// second pair of brackets when the result is to be read:
// "balanceOf(address)(uint256)".
func FunctionOf(abiJSON, name string) (Function, error) {
	name = strings.TrimSpace(name)
	if strings.TrimSpace(abiJSON) == "" {
		return fromSignature(name)
	}
	parsed, err := ParseABI(abiJSON)
	if err != nil {
		return Function{}, err
	}
	want := name
	if strings.Contains(name, "(") {
		f, err := fromSignature(name)
		if err != nil {
			return Function{}, err
		}
		want = f.Method.Sig
	}
	var found, all []string
	var m abi.Method
	for _, x := range parsed.Methods {
		all = append(all, x.Sig)
		if x.Sig == want || x.RawName == want {
			found, m = append(found, x.Sig), x
		}
	}
	sort.Strings(found)
	sort.Strings(all)
	switch len(found) {
	case 0:
		return Function{}, fmt.Errorf("the contract has no function %q, only: %s", name, strings.Join(all, ", "))
	case 1:
		return Function{Method: m, ABI: abiJSON, FromABI: true}, nil
	}
	return Function{}, fmt.Errorf("the contract has several functions %q, write which one in full: %s", name, strings.Join(found, ", "))
}

var (
	// bareIntRE finds uint and int written without their size: Solidity reads
	// them as 256 bits, and the selector is of the full name.
	bareIntRE = regexp.MustCompile(`([(,])(u?int)([\[,)])`)
	// abiTypeRE is an elementary type and its array brackets. abi.NewType
	// matches a type anywhere in the text ("uint256amount" passes as uint256),
	// which would silently name another function.
	abiTypeRE = regexp.MustCompile(`^(address|bool|string|bytes|bytes([1-9]|[12][0-9]|3[0-2])|u?int([0-9]+))(\[[0-9]*\]){0,16}$`)
)

func fromSignature(text string) (f Function, err error) {
	bad := func(why string) (Function, error) {
		return Function{}, fmt.Errorf("%q: %s; write the function as name(types), for example \"transfer(address,uint256)\", "+
			"or \"balanceOf(address)(uint256)\" to read what it returns", text, why)
	}
	defer func() {
		if r := recover(); r != nil {
			f, err = bad("this is no function signature")
		}
	}()
	open := strings.Index(text, "(")
	if open < 1 {
		return bad("without the contract's ABI the full signature is needed")
	}
	// abi.ParseSelector drops spaces: "function f()" would name "functionf()".
	if strings.ContainsAny(text[:open], " \t\r\n") {
		return bad("the function's name holds a space")
	}
	sig, returns := text, ""
	depth := 0
	for i := open; i < len(text); i++ {
		switch text[i] {
		case '(':
			depth++
		case ')':
			depth--
		}
		if depth == 0 {
			sig, returns = text[:i+1], strings.TrimSpace(text[i+1:])
			break
		}
	}
	fn, err := parseSelector(sig)
	if err != nil {
		return bad(err.Error())
	}
	entry := map[string]any{"type": "function", "name": fn.Name, "inputs": fn.Inputs, "outputs": []any{}}
	if returns != "" {
		out, err := parseSelector("r" + returns)
		if err != nil {
			return bad(err.Error())
		}
		entry["outputs"] = unnamed(out.Inputs)
	}
	b, err := json.Marshal([]any{entry})
	if err != nil {
		return Function{}, err
	}
	parsed, err := ParseABI(string(b))
	if err != nil {
		return bad(err.Error())
	}
	return Function{Method: parsed.Methods[fn.Name], ABI: string(b)}, nil
}

// unnamed drops the names abi.ParseSelector invents, which a decoded result
// would show.
func unnamed(args []abi.ArgumentMarshaling) []abi.ArgumentMarshaling {
	for i := range args {
		args[i].Name = ""
	}
	return args
}

func parseSelector(sig string) (abi.SelectorMarshaling, error) {
	sig = strings.ReplaceAll(sig, " ", "")
	for bareIntRE.MatchString(sig) { // neighbours share a separator
		sig = bareIntRE.ReplaceAllString(sig, "${1}${2}256${3}")
	}
	fn, err := abi.ParseSelector(sig)
	if err != nil {
		return fn, errors.New("this is no function signature")
	}
	if err := checkTypes(fn.Inputs); err != nil {
		return fn, err
	}
	// abi.ParseSelector takes any character for a comma.
	if fn.Name+canonical(fn.Inputs) != sig {
		return fn, errors.New("this is no function signature")
	}
	return fn, nil
}

func canonical(args []abi.ArgumentMarshaling) string {
	t := make([]string, len(args))
	for i, a := range args {
		t[i] = a.Type
		if array, ok := strings.CutPrefix(a.Type, "tuple"); ok {
			t[i] = canonical(a.Components) + array
		}
	}
	return "(" + strings.Join(t, ",") + ")"
}

func checkTypes(args []abi.ArgumentMarshaling) error {
	for _, a := range args {
		if strings.HasPrefix(a.Type, "tuple") {
			if err := checkTypes(a.Components); err != nil {
				return err
			}
			continue
		}
		m := abiTypeRE.FindStringSubmatch(a.Type)
		if m == nil {
			return fmt.Errorf("%q is no type of the ABI (types only, no parameter names)", a.Type)
		}
		if m[3] != "" {
			if n, ok := new(big.Int).SetString(m[3], 10); !ok || m[3][0] == '0' || !n.IsInt64() || n.Int64() < 8 || n.Int64() > 256 || n.Int64()%8 != 0 {
				return fmt.Errorf("%q is no type of the ABI", a.Type)
			}
		}
	}
	return nil
}

// Encode is the call data of f with args as typed: its selector and the
// arguments. For a constructor it is the arguments alone, which follow the
// bytecode.
func (f Function) Encode(args []string) ([]byte, error) {
	in := f.Method.Inputs
	if len(args) != len(in) {
		return nil, fmt.Errorf("%s takes %d argument(s) (%s), %d given", f.label(), len(in), typeList(in), len(args))
	}
	values := make([]any, len(args))
	for i, a := range args {
		if fixedBytes(in[i].Type) > maxFixedBytes {
			return nil, fmt.Errorf("argument %d: %s is larger than any transaction can carry", i+1, in[i].Type)
		}
		v, err := parseValue(in[i].Type, a)
		if err != nil {
			name := fmt.Sprintf("argument %d", i+1)
			if f.FromABI && in[i].Name != "" {
				name += " (" + in[i].Name + ")"
			}
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		values[i] = v.Interface()
	}
	packed, err := in.Pack(values...)
	if err != nil {
		return nil, err
	}
	return append(append([]byte{}, f.Method.ID...), packed...), nil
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

func typeList(in abi.Arguments) string {
	t := make([]string, len(in))
	for i := range in {
		t[i] = in[i].Type.String()
	}
	if len(t) == 0 {
		return "none"
	}
	return strings.Join(t, ", ")
}

var (
	decimalRE = regexp.MustCompile(`^-?[0-9]+$`)
	hexIntRE  = regexp.MustCompile(`^0x[0-9a-fA-F]+$`)
)

// parseValue reads one argument as the Go value abi packs for type t. Nothing
// is rounded, cut or guessed: a number beyond its type is refused here, since
// abi would wrap it.
func parseValue(t abi.Type, s string) (reflect.Value, error) {
	v := reflect.New(t.GetType()).Elem()
	switch t.T {
	case abi.AddressTy:
		b, err := common.ParseAddressInput(s)
		if err != nil {
			return v, err
		}
		a, err := common.BytesToAddress(b[:])
		if err != nil {
			return v, err
		}
		v.Set(reflect.ValueOf(a))
	case abi.BoolTy:
		if s != "true" && s != "false" {
			return v, fmt.Errorf("%q is not true or false", s)
		}
		v.SetBool(s == "true")
	case abi.StringTy:
		v.SetString(s)
	case abi.BytesTy, abi.FixedBytesTy:
		b, err := hex.DecodeString(strings.TrimPrefix(s, "0x"))
		if err != nil || !strings.HasPrefix(s, "0x") {
			return v, fmt.Errorf("%q is not 0x and hexadecimal digits (%s)", s, t)
		}
		if t.T == abi.BytesTy {
			v.SetBytes(b)
			break
		}
		if len(b) != t.Size {
			return v, fmt.Errorf("%s takes exactly %d bytes, %d given", t, t.Size, len(b))
		}
		reflect.Copy(v, reflect.ValueOf(b))
	case abi.IntTy, abi.UintTy:
		n, err := parseInteger(t, s)
		if err != nil {
			return v, err
		}
		switch v.Kind() {
		case reflect.Ptr:
			v.Set(reflect.ValueOf(n))
		case reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			v.SetInt(n.Int64())
		default:
			v.SetUint(n.Uint64())
		}
	case abi.SliceTy, abi.ArrayTy:
		items, err := splitList(s)
		if err != nil {
			return v, err
		}
		if t.T == abi.SliceTy {
			v.Set(reflect.MakeSlice(v.Type(), len(items), len(items)))
		} else if len(items) != t.Size {
			return v, fmt.Errorf("%s takes exactly %d items, %d given", t, t.Size, len(items))
		}
		for i, item := range items {
			e, err := parseValue(*t.Elem, item)
			if err != nil {
				return v, fmt.Errorf("item %d: %w", i+1, err)
			}
			v.Index(i).Set(e)
		}
	default:
		return v, fmt.Errorf("arguments of type %s are not supported here", t)
	}
	return v, nil
}

func parseInteger(t abi.Type, s string) (*big.Int, error) {
	if t.Size < 8 || t.Size > 256 || t.Size%8 != 0 { // the ABI parser takes any size, also "uint9999999999999"
		return nil, fmt.Errorf("%s is no type of the ABI", t)
	}
	n, ok := new(big.Int), false
	switch {
	case decimalRE.MatchString(s):
		n, ok = n.SetString(s, 10)
	case hexIntRE.MatchString(s):
		n, ok = n.SetString(s[2:], 16)
	}
	if !ok {
		return nil, fmt.Errorf("%q is not a whole number (%s): digits only, no decimal point and no exponent", s, t)
	}
	lo, hi := new(big.Int), new(big.Int).Lsh(big.NewInt(1), uint(t.Size))
	if t.T == abi.IntTy {
		hi.Rsh(hi, 1)
		lo.Neg(hi)
	}
	if n.Cmp(lo) < 0 || n.Cmp(hi) >= 0 {
		return nil, fmt.Errorf("%s does not fit %s", s, t)
	}
	return n, nil
}

// SplitArguments reads one line of arguments, "a, b, [c,d]": separated by
// commas, and written as the items of a list are.
func SplitArguments(line string) ([]string, error) {
	items, err := splitList("[" + line + "]")
	if q := singleQuoted(""); errors.As(err, &q) {
		return nil, err
	}
	if err != nil {
		return nil, errors.New("the arguments cannot be told apart: separate them with commas, write a list as [a,b], " +
			"and put text that holds a comma, a bracket or a quote in double quotes; an empty text is \"\"")
	}
	return items, nil
}

// singleQuoted is an item with a single quote at an end, which would become part
// of the text.
type singleQuoted string

func (q singleQuoted) Error() string {
	return string(q) + ": put text in double quotes, not single ones"
}

// splitList reads "[a,b,c]": items separated by commas, lists nested, and an
// item with a comma, a bracket or outer spaces in double quotes as in JSON.
func splitList(s string) ([]string, error) {
	s = strings.TrimSpace(s)
	bad := fmt.Errorf("%q is not a list: write [a,b,c], with text that holds a comma, bracket or quote in double quotes", s)
	if len(s) < 2 || s[0] != '[' || s[len(s)-1] != ']' {
		return nil, bad
	}
	s = s[1 : len(s)-1]
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	var items []string
	depth, start, quoted := 0, 0, false
	for i := 0; i <= len(s); i++ {
		switch {
		case i == len(s) || (s[i] == ',' && depth == 0 && !quoted):
			item := strings.TrimSpace(s[start:i])
			if depth != 0 || quoted || item == "" {
				return nil, bad
			}
			if item[0] == '"' {
				var text string
				// JSON puts U+FFFD, without an error, where it cannot read a character.
				if json.Unmarshal([]byte(item), &text) != nil ||
					strings.Count(text, "\uFFFD") > strings.Count(item, "\uFFFD")+strings.Count(strings.ToLower(item), `\ufffd`) {
					return nil, bad
				}
				item = text
			} else if item[0] == '\'' || item[len(item)-1] == '\'' {
				// One quote is enough: 'a,b' was already cut at its comma.
				return nil, singleQuoted(item)
			}
			items, start = append(items, item), i+1
		case quoted && s[i] == '\\':
			i++
		case s[i] == '"':
			quoted = !quoted
		case quoted:
		case s[i] == '[':
			depth++
		case s[i] == ']':
			if depth--; depth < 0 {
				return nil, bad
			}
		}
	}
	if start <= len(s) { // a backslash at the end took the last item's end with it
		return nil, bad
	}
	return items, nil
}
