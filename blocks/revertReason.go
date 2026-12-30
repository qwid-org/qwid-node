package blocks

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/qwid-org/qwid-node/core/abi"
	vm "github.com/qwid-org/qwid-node/core/evm"
)

// Revert data is written by the contract: data longer than maxRevertData is
// not decoded, and a message is cut at maxRevertReason bytes.
const (
	maxRevertData   = 16 << 10
	maxRevertReason = 256
)

// panicSelector is Solidity's Panic(uint256).
var panicSelector = []byte{0x4e, 0x48, 0x7b, 0x71}

// The panic codes a contract author meets most often; others show the code.
var panicTexts = map[uint64]string{
	0x01: "assertion failed", 0x11: "arithmetic overflow or underflow",
	0x12: "division by zero", 0x32: "array index out of bounds",
}

// RevertReason is the message a revert returned, Error(string) or
// Panic(uint256), as one line of printable text; "" when data holds none.
func RevertReason(data []byte) string {
	if len(data) > maxRevertData {
		return ""
	}
	if len(data) == 36 && bytes.Equal(data[:4], panicSelector) && bytes.Equal(data[4:28], make([]byte, 24)) {
		code := binary.BigEndian.Uint64(data[28:])
		if text, ok := panicTexts[code]; ok {
			return fmt.Sprintf("panic 0x%02x (%s)", code, text)
		}
		return fmt.Sprintf("panic 0x%02x", code)
	}
	text, err := abi.UnpackRevert(data)
	if err != nil {
		return ""
	}
	// No line break survives, so a message cannot forge the header line of a
	// recorded outcome (Transaction.RecordExecution).
	text = strings.Map(func(r rune) rune {
		switch {
		case r == utf8.RuneError:
			return -1
		case unicode.IsSpace(r):
			return ' '
		case !unicode.IsPrint(r):
			return -1
		}
		return r
	}, text)
	if len(text) > maxRevertReason {
		cut := maxRevertReason
		for !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut]
	}
	return strings.TrimSpace(text)
}

// withRevertReason is err with the message ret carries, for a record or a
// reply only: what decides about the block (isEVMExecutionError) reads err.
func withRevertReason(err error, ret []byte) error {
	if !errors.Is(err, vm.ErrExecutionReverted) {
		return err
	}
	if reason := RevertReason(ret); reason != "" {
		return fmt.Errorf("%w: %s", vm.ErrExecutionReverted, reason)
	}
	return err
}
