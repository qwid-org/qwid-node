// THROWAWAY SPIKE: the wallet core as a shared library, the form a desktop
// app would load (dart:ffi). Not product code.
package main

/*
#include <stdlib.h>
*/
import "C"

import (
	"unsafe"

	"github.com/qwid-org/qwid-node/crypto/oqs"
	"github.com/qwid-org/qwid-node/mobile/core"
)

// QwidSelfTest returns "" or what failed: the self-test and the known answers of every roster scheme.
//
//export QwidSelfTest
func QwidSelfTest() *C.char {
	if err := core.SelfTest(); err != nil {
		return C.CString("selftest: " + err.Error())
	}
	if err := oqs.EnsureSchemesInForce(oqs.ProtocolSchemes()...); err != nil {
		return C.CString("known answers: " + err.Error())
	}
	if err := oqs.KnownAnswerRefusal(); err != nil {
		return C.CString("known answers: " + err.Error())
	}
	return C.CString("")
}

//export QwidFree
func QwidFree(p *C.char) { C.free(unsafe.Pointer(p)) }

func main() {}
