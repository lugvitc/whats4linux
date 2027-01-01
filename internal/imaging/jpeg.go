package imaging

// #cgo pkg-config: libjpeg
// #include <stdlib.h>
// #include <jconfig.h>
// #ifndef LIBJPEG_TURBO_VERSION_NUMBER
// #define LIBJPEG_TURBO_VERSION_NUMBER 0
// #endif
// #include "jpeg_decode.h"
import "C"

import (
	"errors"
	"fmt"
	"image"
	"math"
	"os"
	"runtime"
	"runtime/cgo"
	"unsafe"
)

// Zero for a non-turbo libjpeg build.
const jpegTurboVersion = C.LIBJPEG_TURBO_VERSION_NUMBER

var (
	// ErrUnsupported: a JPEG this decoder does not convert (CMYK/YCCK);
	// callers fall back to image/jpeg.
	ErrUnsupported = errors.New("imaging: unsupported JPEG")
	// ErrTooLarge: the source exceeds the pixel limit.
	ErrTooLarge = errors.New("imaging: image too large")
	// ErrInvalid: not a decodable JPEG.
	ErrInvalid = errors.New("imaging: invalid JPEG")
)

// DefaultMaxPixels bounds the source size DecodeJPEGScaled accepts.
const DefaultMaxPixels = 50_000_000

// maxSide bounds either source side (libjpeg's own limit is 65500).
const maxSide = 16384

// JPEGScaledSize is the DCT scaling DecodeJPEGScaled picks for a w×h
// JPEG that must cover minW×minH: the smallest n/8 (n = 1..8) whose
// output (rounded up, as libjpeg does) is at least minW×minH, else 8/8
// (never upscaled).
func JPEGScaledSize(w, h, minW, minH int) (n, ow, oh int) {
	for n = 1; n <= 8; n++ {
		ow, oh = scaledSide(w, n), scaledSide(h, n)
		if ow >= minW && oh >= minH {
			return n, ow, oh
		}
	}
	return 8, w, h
}

func scaledSide(v, n int) int { return (v*n + 7) / 8 }

// jpegSource is the input of a decode: data, or the open file f (read
// at explicit offsets).
type jpegSource struct {
	data []byte
	f    *os.File
}

// args are the C arguments of src (data pointer, length, fd).
func (src jpegSource) args() (*C.uchar, C.size_t, C.intptr_t, error) {
	if src.f != nil {
		if src.f.Fd() == ^uintptr(0) {
			return nil, 0, -1, fmt.Errorf("%w: file closed", ErrInvalid)
		}
		if runtime.GOOS == "windows" {
			return nil, 0, C.intptr_t(cgo.NewHandle(src.f)), nil
		}
		return nil, 0, C.intptr_t(src.f.Fd()), nil
	}
	if len(src.data) == 0 {
		return nil, 0, -1, fmt.Errorf("%w: empty", ErrInvalid)
	}
	return (*C.uchar)(unsafe.Pointer(&src.data[0])), C.size_t(len(src.data)), -1, nil
}

// JPEGInfo is what a JPEG's headers say about decoding it.
type JPEGInfo struct {
	Width, Height int
	// CoefBytes is libjpeg's coefficient buffer for the whole image, which
	// a multi-scan (progressive, or non-interleaved sequential) file needs
	// whatever the output scale; 0 for a single-scan file.
	CoefBytes int64
	// FullSizeOnly: the file cannot be DCT-scaled (lossless) and decodes
	// at its full size.
	FullSizeOnly bool
}

// ScaledSize is JPEGScaledSize for this file (full size when it cannot be
// scaled).
func (i JPEGInfo) ScaledSize(minW, minH int) (n, w, h int) {
	if i.FullSizeOnly {
		return 8, i.Width, i.Height
	}
	return JPEGScaledSize(i.Width, i.Height, minW, minH)
}

// JPEGInfoOf reads data's headers (libjpeg reads up to the first scan).
// ErrUnsupported for CMYK/YCCK (with the size), ErrInvalid for anything
// unreadable.
func JPEGInfoOf(data []byte) (JPEGInfo, error) { return jpegInfo(jpegSource{data: data}) }

// JPEGFileInfo is JPEGInfoOf reading the headers from f.
func JPEGFileInfo(f *os.File) (JPEGInfo, error) { return jpegInfo(jpegSource{f: f}) }

// JPEGSize reads the dimensions of a JPEG from its header.
// ErrUnsupported for CMYK/YCCK, ErrInvalid for anything unreadable.
func JPEGSize(data []byte) (w, h int, err error) {
	i, err := JPEGInfoOf(data)
	return i.Width, i.Height, err
}

// JPEGFileSize is JPEGSize reading the header from f.
func JPEGFileSize(f *os.File) (w, h int, err error) {
	i, err := JPEGFileInfo(f)
	return i.Width, i.Height, err
}

func jpegInfo(src jpegSource) (JPEGInfo, error) {
	p, n, fd, err := src.args()
	if err != nil {
		return JPEGInfo{}, err
	}
	if runtime.GOOS == "windows" && src.f != nil {
		defer cgo.Handle(fd).Delete()
	}
	return cJPEGInfo(src, p, n, fd)
}

// cJPEGInfo reads the headers of src (its C arguments p, n, fd). libjpeg
// refuses an empty image itself (JERR_EMPTY_IMAGE).
func cJPEGInfo(src jpegSource, p *C.uchar, n C.size_t, fd C.intptr_t) (JPEGInfo, error) {
	var errbuf [C.W4L_JPEG_ERRLEN]C.char
	var ci C.struct_w4l_jpeg_info
	rc := C.w4l_jpeg_info(p, n, fd, &ci, &errbuf[0])
	runtime.KeepAlive(src.data)
	runtime.KeepAlive(src.f)
	info := JPEGInfo{Width: int(ci.w), Height: int(ci.h), CoefBytes: int64(ci.coef_bytes), FullSizeOnly: ci.full_only != 0}
	switch rc {
	case C.W4L_JPEG_OK:
		return info, nil
	case C.W4L_JPEG_UNSUPPORTED:
		return info, ErrUnsupported
	default:
		return JPEGInfo{}, fmt.Errorf("%w: %s", ErrInvalid, C.GoString(&errbuf[0]))
	}
}

// Limits bound a decode; zero fields take the defaults.
type Limits struct {
	MaxPixels int64 // source width × height (DefaultMaxPixels)
	MaxMemory int64 // libjpeg's working memory, max_memory_to_use (DefaultMaxMemory)
	MaxScans  int   // scans of a multi-scan file (DefaultMaxScans)
}

// Default limits.
const (
	DefaultMaxMemory = 256 << 20
	// DefaultMaxScans: libjpeg's own encoder writes at most 100 scans
	// (MAX_SCANS); real progressive files have about 10.
	DefaultMaxScans = 100
)

func (l Limits) withDefaults() Limits {
	if l.MaxPixels <= 0 {
		l.MaxPixels = DefaultMaxPixels
	}
	if l.MaxMemory <= 0 {
		l.MaxMemory = DefaultMaxMemory
	}
	if l.MaxScans <= 0 {
		l.MaxScans = DefaultMaxScans
	}
	return l
}

// DecodeJPEGScaled decodes data at the smallest DCT scale that covers
// minW×minH (JPEGScaledSize) into opaque RGBA; see DecodeJPEGScaledLimit.
func DecodeJPEGScaled(data []byte, minW, minH int) (*image.RGBA, error) {
	return DecodeJPEGScaledLimit(data, minW, minH, Limits{})
}

// DecodeJPEGScaledLimit is DecodeJPEGScaled within lim: a source over
// MaxPixels or a side over 16384, libjpeg needing more than MaxMemory
// (a progressive file's coefficients) or a file with more than MaxScans
// scans is refused (ErrTooLarge). Only the scaled result is allocated in
// Go; libjpeg's working memory (C) is freed on return. A lossless file
// decodes at full size. Truncated scan data decodes (the missing part is
// grey); malformed headers are ErrInvalid; CMYK/YCCK files ErrUnsupported.
func DecodeJPEGScaledLimit(data []byte, minW, minH int, lim Limits) (*image.RGBA, error) {
	return decodeScaled(jpegSource{data: data}, minW, minH, lim)
}

// DecodeJPEGFileScaledLimit is DecodeJPEGScaledLimit reading f in 64 KiB
// chunks: the file is never held in memory.
func DecodeJPEGFileScaledLimit(f *os.File, minW, minH int, lim Limits) (*image.RGBA, error) {
	return decodeScaled(jpegSource{f: f}, minW, minH, lim)
}

func decodeScaled(src jpegSource, minW, minH int, lim Limits) (*image.RGBA, error) {
	lim = lim.withDefaults()
	p, ln, fd, err := src.args()
	if err != nil {
		return nil, err
	}
	if runtime.GOOS == "windows" && src.f != nil {
		defer cgo.Handle(fd).Delete()
	}
	info, err := cJPEGInfo(src, p, ln, fd)
	if err != nil {
		return nil, err
	}
	w, h := info.Width, info.Height
	if w > maxSide || h > maxSide || int64(w)*int64(h) > lim.MaxPixels {
		return nil, fmt.Errorf("%w: %d×%d", ErrTooLarge, w, h)
	}
	n, ow, oh := info.ScaledSize(minW, minH)
	img := image.NewRGBA(image.Rect(0, 0, ow, oh))
	maxMem := lim.MaxMemory
	if maxMem > math.MaxInt32 {
		maxMem = math.MaxInt32
	}
	var errbuf [C.W4L_JPEG_ERRLEN]C.char
	rc := C.w4l_jpeg_decode(p, ln, fd, C.int(n), C.long(maxMem), C.int(lim.MaxScans),
		(*C.uchar)(unsafe.Pointer(&img.Pix[0])), C.int(ow), C.int(oh), C.int(img.Stride), &errbuf[0])
	runtime.KeepAlive(src.data)
	runtime.KeepAlive(src.f)
	switch rc {
	case C.W4L_JPEG_OK:
		return img, nil
	case C.W4L_JPEG_UNSUPPORTED:
		return nil, ErrUnsupported
	case C.W4L_JPEG_LIMIT:
		return nil, fmt.Errorf("%w: %s", ErrTooLarge, C.GoString(&errbuf[0]))
	case C.W4L_JPEG_MISMATCH:
		return nil, fmt.Errorf("%w: unexpected scaled size", ErrInvalid)
	default:
		return nil, fmt.Errorf("%w: %s", ErrInvalid, C.GoString(&errbuf[0]))
	}
}
