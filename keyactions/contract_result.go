package keyactions

import (
	"bytes"
	"errors"
	"fmt"
	"math/big"
	"reflect"
	"strconv"
	"strings"

	"github.com/qwid-org/qwid-node/common"
	"github.com/qwid-org/qwid-node/core/abi"
	"github.com/qwid-org/qwid-node/rpc/contractreply"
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
	if len(output) > contractreply.MaxReturnData { // an API or an older node may send more
		return "", errors.New("the returned data is too long to show as text")
	}
	for _, out := range method.Outputs {
		if nesting(out.Type) > 2 {
			return "", errors.New("lists nested this deep are not shown as text")
		}
	}
	values, err := method.Outputs.UnpackValues(output)
	if err != nil || len(values) != len(method.Outputs) {
		return "", errors.New("the returned data does not match the ABI")
	}
	lines := make([]string, len(values))
	for i, v := range values {
		out := method.Outputs[i]
		lines[i] = readableValue(out.Type, reflect.ValueOf(v))
		switch {
		case out.Name != "":
			lines[i] = out.Name + ": " + lines[i]
		case len(values) > 1:
			lines[i] = fmt.Sprintf("%d: %s", i+1, lines[i])
		}
	}
	return strings.Join(lines, "\n"), nil
}

// nesting counts the lists, strings and byte strings inside one another. Each
// level may point many times at the same bytes, so a few kilobytes from a
// hostile contract could fill the memory: two levels stay within bounds.
func nesting(t abi.Type) int {
	switch t.T {
	case abi.StringTy, abi.BytesTy:
		return 1
	case abi.SliceTy, abi.ArrayTy:
		return 1 + nesting(*t.Elem)
	case abi.TupleTy:
		deepest := 0
		for _, e := range t.TupleElems {
			deepest = max(deepest, nesting(*e))
		}
		return deepest
	}
	return 0
}

// readableValue is one value of ABI type t. Text is quoted, so a contract's
// string cannot pass for another line of the result.
func readableValue(t abi.Type, v reflect.Value) string {
	switch t.T {
	case abi.AddressTy:
		a := v.Interface().(common.Address).ByteValue
		if a == ([common.AddressLength]byte{}) {
			return "none (the zero address)"
		}
		return common.AddressForCopy(a)
	case abi.StringTy:
		return strconv.Quote(v.String())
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
