// Command desktop is the wallet core as the C shared library the desktop app
// loads through dart:ffi (mobile/build/bind-desktop.sh):
//
//	// NULL on success, else "<code>: <detail>" to free with QwidFree.
//	// Overwrites both secrets.
//	char* QwidCall(const char* method, const uint8_t* args, int64_t argsLen,
//	               uint8_t* secret1, int64_t len1, uint8_t* secret2, int64_t len2,
//	               uint8_t** out, int64_t* outLen);
//	void  QwidFree(void* p);
//
// The methods are mobile/desktop/bridge's. This file only moves bytes across.
//
// Who wipes what: the secrets are the caller's buffers, used in place and
// overwritten here. A result is a copy in C memory, which the caller frees with
// QwidFree; where it is words (newPhrase, vaultOpen) the caller overwrites it
// first. The Go copy of every result is zeroed here.
package main

/*
#include <stdint.h>
#include <stdlib.h>
*/
import "C"

import (
	"unsafe"

	"github.com/qwid-org/qwid-node/mobile/desktop/bridge"
)

var host bridge.Host

// view is the caller's buffer as a slice, not a copy of it.
func view(p *C.uint8_t, n C.int64_t) []byte {
	if p == nil || n <= 0 {
		return nil
	}
	return unsafe.Slice((*byte)(unsafe.Pointer(p)), int(n))
}

//export QwidCall
func QwidCall(method *C.char, args *C.uint8_t, argsLen C.int64_t,
	secret1 *C.uint8_t, len1 C.int64_t, secret2 *C.uint8_t, len2 C.int64_t,
	out **C.uint8_t, outLen *C.int64_t) (failure *C.char) {
	*out, *outLen = nil, 0
	// A panic must not end the app. Its text is left out: it could quote what
	// it was working on.
	defer func() {
		if recover() != nil {
			failure = C.CString("internal: the wallet core failed")
		}
	}()
	result, err := host.Call(C.GoString(method), view(args, argsLen), view(secret1, len1), view(secret2, len2))
	if err != nil {
		return C.CString(err.Error())
	}
	if len(result) > 0 {
		*out = (*C.uint8_t)(C.CBytes(result))
		*outLen = C.int64_t(len(result))
		clear(result)
	}
	return nil
}

//export QwidFree
func QwidFree(p unsafe.Pointer) { C.free(p) }

func main() {}
