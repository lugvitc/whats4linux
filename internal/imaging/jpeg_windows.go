package imaging

// #include <stdint.h>
import "C"

import (
	"io"
	"os"
	"runtime/cgo"
	"unsafe"
)

//export w4l_jpeg_read_at
func w4l_jpeg_read_at(handle C.intptr_t, dst unsafe.Pointer, length C.int, offset C.int64_t) C.int {
	f := cgo.Handle(handle).Value().(*os.File)
	n, err := f.ReadAt(unsafe.Slice((*byte)(dst), int(length)), int64(offset))
	if err != nil && err != io.EOF {
		return -1
	}
	return C.int(n)
}
