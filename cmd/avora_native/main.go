// Command avora_native is the kernel as a C shared library for the
// desktop app (Flutter FFI). The JSON API lives in internal/native and is
// shared with the headless CLI (`avora serve`).
package main

/*
#include <stdlib.h>
*/
import "C"

import (
	"encoding/json"
	"unsafe"

	"github.com/tyro668/avora/internal/native"
)

var kernelVersion, kernelBuild, kernelCommit string

//export AVORA_Identity
func AVORA_Identity(_ *C.char) *C.char {
	out, _ := json.Marshal(map[string]any{"ok": true, "data": map[string]string{
		"current": kernelVersion, "build": kernelBuild, "commit": kernelCommit, "product": "kernel",
	}})
	return C.CString(string(out))
}

//export AVORA_Start
func AVORA_Start(raw *C.char) *C.char {
	in := ""
	if raw != nil {
		in = C.GoString(raw)
	}
	return safeCall(native.Start, in)
}

//export AVORA_Call
func AVORA_Call(raw *C.char) *C.char {
	if raw == nil {
		return C.CString(`{"error":"request required","ok":false}`)
	}
	return safeCall(native.Call, C.GoString(raw))
}

// Never unwind a Go panic into the caller's native runtime. Keep the
// original panic value out of the reply: it may contain private data.
func safeCall(fn func(string) string, req string) (out *C.char) {
	defer func() {
		if recover() != nil {
			out = C.CString(`{"ok":false,"error":"internal kernel error; restart Avora"}`)
		}
	}()
	return C.CString(fn(req))
}

//export AVORA_Free
func AVORA_Free(ptr unsafe.Pointer) {
	if ptr != nil {
		C.free(ptr)
	}
}

func main() {}
