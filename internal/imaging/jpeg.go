package imaging

// #cgo pkg-config: libjpeg
// #include <stdlib.h>
// #include "jpeg_decode.h"
import "C"

import (
	"errors"
	"fmt"
	"image"
	"os"
	"runtime"
	"unsafe"
)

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
// with pread, so its offset does not matter).
type jpegSource struct {
	data []byte
	f    *os.File
}

// args are the C arguments of src (data pointer, length, fd).
func (src jpegSource) args() (*C.uchar, C.size_t, C.int, error) {
	if src.f != nil {
		if src.f.Fd() == ^uintptr(0) {
			return nil, 0, -1, fmt.Errorf("%w: file closed", ErrInvalid)
		}
		return nil, 0, C.int(src.f.Fd()), nil
	}
	if len(src.data) == 0 {
		return nil, 0, -1, fmt.Errorf("%w: empty", ErrInvalid)
	}
	return (*C.uchar)(unsafe.Pointer(&src.data[0])), C.size_t(len(src.data)), -1, nil
}

// JPEGSize reads the dimensions of a JPEG from its header.
// ErrUnsupported for CMYK/YCCK, ErrInvalid for anything unreadable.
func JPEGSize(data []byte) (w, h int, err error) { return jpegSize(jpegSource{data: data}) }

// JPEGFileSize is JPEGSize reading the header from f.
func JPEGFileSize(f *os.File) (w, h int, err error) { return jpegSize(jpegSource{f: f}) }

func jpegSize(src jpegSource) (w, h int, err error) {
	p, n, fd, err := src.args()
	if err != nil {
		return 0, 0, err
	}
	return cJPEGSize(src, p, n, fd)
}

// cJPEGSize reads the header of src (its C arguments p, n, fd). libjpeg
// refuses an empty image itself (JERR_EMPTY_IMAGE).
func cJPEGSize(src jpegSource, p *C.uchar, n C.size_t, fd C.int) (w, h int, err error) {
	var errbuf [C.W4L_JPEG_ERRLEN]C.char
	var cw, ch C.int
	rc := C.w4l_jpeg_info(p, n, fd, &cw, &ch, &errbuf[0])
	runtime.KeepAlive(src.data)
	runtime.KeepAlive(src.f)
	switch rc {
	case C.W4L_JPEG_OK:
	case C.W4L_JPEG_UNSUPPORTED:
		return int(cw), int(ch), ErrUnsupported
	default:
		return 0, 0, fmt.Errorf("%w: %s", ErrInvalid, C.GoString(&errbuf[0]))
	}
	return int(cw), int(ch), nil
}

// DecodeJPEGScaled decodes data at the smallest DCT scale that covers
// minW×minH (JPEGScaledSize) into opaque RGBA; see DecodeJPEGScaledLimit.
func DecodeJPEGScaled(data []byte, minW, minH int) (*image.RGBA, error) {
	return DecodeJPEGScaledLimit(data, minW, minH, DefaultMaxPixels)
}

// DecodeJPEGScaledLimit is DecodeJPEGScaled refusing sources of more than
// maxPixels (ErrTooLarge) or a side over 16384. Only the scaled result is
// allocated in Go; libjpeg's working memory (C) is freed on return.
// Truncated scan data decodes (the missing part is grey); malformed
// headers are ErrInvalid; CMYK/YCCK files ErrUnsupported.
func DecodeJPEGScaledLimit(data []byte, minW, minH int, maxPixels int64) (*image.RGBA, error) {
	return decodeScaled(jpegSource{data: data}, minW, minH, maxPixels)
}

// DecodeJPEGFileScaledLimit is DecodeJPEGScaledLimit reading f in 64 KiB
// chunks: the file is never held in memory.
func DecodeJPEGFileScaledLimit(f *os.File, minW, minH int, maxPixels int64) (*image.RGBA, error) {
	return decodeScaled(jpegSource{f: f}, minW, minH, maxPixels)
}

func decodeScaled(src jpegSource, minW, minH int, maxPixels int64) (*image.RGBA, error) {
	p, ln, fd, err := src.args()
	if err != nil {
		return nil, err
	}
	w, h, err := cJPEGSize(src, p, ln, fd)
	if err != nil {
		return nil, err
	}
	if w > maxSide || h > maxSide || int64(w)*int64(h) > maxPixels {
		return nil, fmt.Errorf("%w: %d×%d", ErrTooLarge, w, h)
	}
	n, ow, oh := JPEGScaledSize(w, h, minW, minH)
	img := image.NewRGBA(image.Rect(0, 0, ow, oh))
	var errbuf [C.W4L_JPEG_ERRLEN]C.char
	rc := C.w4l_jpeg_decode(p, ln, fd, C.int(n),
		(*C.uchar)(unsafe.Pointer(&img.Pix[0])), C.int(ow), C.int(oh), C.int(img.Stride), &errbuf[0])
	runtime.KeepAlive(src.data)
	runtime.KeepAlive(src.f)
	switch rc {
	case C.W4L_JPEG_OK:
		return img, nil
	case C.W4L_JPEG_UNSUPPORTED:
		return nil, ErrUnsupported
	case C.W4L_JPEG_MISMATCH:
		return nil, fmt.Errorf("%w: unexpected scaled size", ErrInvalid)
	default:
		return nil, fmt.Errorf("%w: %s", ErrInvalid, C.GoString(&errbuf[0]))
	}
}
