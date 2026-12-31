package gtkui

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"syscall"

	glibv2 "github.com/diamondburned/gotk4/pkg/glib/v2"
	"golang.org/x/image/draw"
	"golang.org/x/image/webp"

	"github.com/lugvitc/whats4linux/internal/imaging"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Media decoding runs in worker goroutines only (medialoader.go): files
// are read, checked against the limits from their headers before any
// pixel buffer is allocated, decoded, EXIF-oriented and scaled to the
// device-pixel box the widget shows. JPEGs (camera photos) are decoded by
// libjpeg at the smallest DCT scale (n/8) that still covers the box, so a
// 12 MP photo shown in a bubble never exists at full resolution; other
// formats decode in pure Go. Scaling streams rows (imaging.Scale). The
// main thread only wraps the finished premultiplied RGBA buffer in a
// GdkMemoryTexture.

// fitMode is how a picture fills its box (CSS object-fit).
type fitMode int

const (
	fitCover   fitMode = iota // fill the box, centre-crop the overflow
	fitContain                // fit inside the box, never upscale
)

// decodeLimits bound what a decode may allocate.
type decodeLimits struct {
	MaxFileBytes    int64 // file size
	MaxSourcePixels int64 // width × height of the source
	MaxSide         int   // longest source side
}

var defaultLimits = decodeLimits{MaxFileBytes: 64 << 20, MaxSourcePixels: 50_000_000, MaxSide: 16384}

// maxBoxSide bounds the requested output box (device pixels).
const maxBoxSide = 8192

// decodedImage is premultiplied RGBA ready for gdk.MemoryR8G8B8A8Premultiplied.
// Workers may call prepareBytes to copy Pix into C memory (bytes) off the
// main thread and release the Go slice immediately.
type decodedImage struct {
	W, H, Stride int
	Pix          []byte
	bytes        *glibv2.Bytes
	byteLen      int64
}

// Bytes is the size of the pixel buffer (whether still in Go memory or
// already copied into GBytes).
func (d decodedImage) Bytes() int64 {
	if d.bytes != nil {
		return d.byteLen
	}
	return int64(len(d.Pix))
}

// prepareBytes copies d.Pix into C memory (g_bytes_new) so the main thread
// can wrap it into a GdkMemoryTexture without copying, and drops the Go
// slice so the pixels leave the Go heap immediately. Idempotent and safe
// from worker goroutines.
func (d *decodedImage) prepareBytes() {
	if d.bytes != nil || d.W <= 0 || d.H <= 0 || d.Stride <= 0 || len(d.Pix) < d.Stride*d.H || len(d.Pix) == 0 {
		return
	}
	d.bytes = glibv2.NewBytes(d.Pix)
	d.byteLen = int64(len(d.Pix))
	d.Pix = nil
}

var (
	ErrTooLarge         = errors.New("media: image too large")
	ErrUnsupportedImage = errors.New("media: unsupported image")
)

// readMediaFile reads a regular file of at most max bytes.
func readMediaFile(path string, max int64) ([]byte, error) {
	f, fi, err := openMediaFile(path, max)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return readOpenFile(f, fi, path, max)
}

// openMediaFile opens a regular file of at most max bytes.
func openMediaFile(path string, max int64) (*os.File, os.FileInfo, error) {
	// O_NONBLOCK: opening a FIFO planted at the path must not wait for a
	// writer (the regular-file check below refuses it).
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	fi, err := f.Stat()
	switch {
	case err != nil:
	case !fi.Mode().IsRegular():
		err = fmt.Errorf("%w: %s is not a regular file", ErrUnsupportedImage, path)
	case fi.Size() > max:
		err = fmt.Errorf("%w: %s is %d bytes", ErrTooLarge, path, fi.Size())
	}
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, fi, nil
}

// readOpenFile reads f (opened by openMediaFile) from its offset into one
// buffer of its size (+1 byte to notice growth); a file that grew
// meanwhile is read on with append, up to max.
func readOpenFile(f *os.File, fi os.FileInfo, path string, max int64) ([]byte, error) {
	buf := make([]byte, 0, fi.Size()+1)
	for {
		n, err := f.Read(buf[len(buf):cap(buf)])
		buf = buf[:len(buf)+n]
		if int64(len(buf)) > max { // grew while reading
			return nil, fmt.Errorf("%w: %s grew past %d bytes", ErrTooLarge, path, max)
		}
		if err == io.EOF {
			return buf, nil
		}
		if err != nil {
			return nil, err
		}
		if len(buf) == cap(buf) {
			buf = append(buf, 0)[:len(buf)]
		}
	}
}

// mediaHeadBytes is how much of a file is read to sniff it and, for a
// streamed JPEG, find its EXIF orientation and frame type (the EXIF
// segment is at most 64 KiB and comes first in camera files).
const mediaHeadBytes = 256 << 10

// readMediaHead reads the first mediaHeadBytes of f (positioned: the offset is
// kept).
func readMediaHead(f *os.File, size int64) ([]byte, error) {
	head := make([]byte, min(size, mediaHeadBytes))
	n, err := f.ReadAt(head, 0)
	if err != nil && err != io.EOF {
		return nil, err
	}
	return head[:n], nil
}

// jpegInput is a JPEG to decode: data in memory, or the open file f
// (streamed by libjpeg) whose first bytes are head.
type jpegInput struct {
	data, head []byte
	f          *os.File
}

// meta is the bytes the EXIF and frame type are read from.
func (in jpegInput) meta() []byte {
	if in.f != nil {
		return in.head
	}
	return in.data
}

// info reads the headers (libjpeg reads up to the first scan, from the
// file when streaming: a frame header past the head is found too).
func (in jpegInput) info() (imaging.JPEGInfo, error) {
	if in.f != nil {
		return imaging.JPEGFileInfo(in.f)
	}
	return imaging.JPEGInfoOf(in.data)
}

func (in jpegInput) decode(minW, minH int, lim imaging.Limits) (*image.RGBA, error) {
	if in.f != nil {
		return imaging.DecodeJPEGFileScaledLimit(in.f, minW, minH, lim)
	}
	return imaging.DecodeJPEGScaledLimit(in.data, minW, minH, lim)
}

// decodeFile decodes the image file at path into boxW×boxH device pixels;
// see decodeBytes.
func decodeFile(path string, boxW, boxH int, fit fitMode, lim decodeLimits) (decodedImage, error) {
	data, err := readMediaFile(path, lim.MaxFileBytes)
	if err != nil {
		return decodedImage{}, err
	}
	return decodeBytes(data, boxW, boxH, fit, lim)
}

// imageFormat is a sniffed container format.
type imageFormat int

const (
	formatUnknown imageFormat = iota
	formatJPEG
	formatPNG
	formatGIF
	formatWebP
)

func sniffFormat(data []byte) imageFormat {
	switch {
	case bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF}):
		return formatJPEG
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return formatPNG
	case bytes.HasPrefix(data, []byte("GIF87a")), bytes.HasPrefix(data, []byte("GIF89a")):
		return formatGIF
	case len(data) >= 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return formatWebP
	}
	return formatUnknown
}

// decodeBytes sniffs JPEG/PNG/GIF (first frame)/WebP (still, or the first
// frame of an animation), checks the header dimensions against lim before
// decoding, applies the JPEG EXIF orientation, then scales into boxW×boxH
// device pixels: fitCover fills the box and centre-crops, fitContain fits
// inside it without upscaling. Hostile input never panics: decoder panics
// become ErrUnsupportedImage.
func decodeBytes(data []byte, boxW, boxH int, fit fitMode, lim decodeLimits) (out decodedImage, err error) {
	if boxW <= 0 || boxH <= 0 || boxW > maxBoxSide || boxH > maxBoxSide {
		return decodedImage{}, fmt.Errorf("%w: box %d×%d", ErrUnsupportedImage, boxW, boxH)
	}
	if int64(len(data)) > lim.MaxFileBytes {
		return decodedImage{}, fmt.Errorf("%w: %d bytes", ErrTooLarge, len(data))
	}
	defer func() {
		if r := recover(); r != nil {
			out, err = decodedImage{}, fmt.Errorf("%w: decoder panic: %v", ErrUnsupportedImage, r)
		}
	}()
	if sniffFormat(data) == formatJPEG {
		src, orient, err := decodeJPEGFor(jpegInput{data: data}, boxW, boxH, fit, lim)
		if err == nil {
			return scaleInto(src, boxW, boxH, fit, orient), nil
		}
		if !errors.Is(err, imaging.ErrUnsupported) {
			return decodedImage{}, err
		}
		// CMYK/YCCK: image/jpeg below.
	}
	src, orient, err := decodeSource(data, lim)
	if err != nil {
		return decodedImage{}, err
	}
	return scaleInto(src, boxW, boxH, fit, orient), nil
}

// decodeJPEGFor decodes a JPEG with libjpeg at the smallest DCT scale
// whose result still covers what scaleInto needs for the box, and returns
// it with its EXIF orientation. imaging.ErrUnsupported (CMYK/YCCK) asks
// the caller to fall back to image/jpeg.
func decodeJPEGFor(in jpegInput, boxW, boxH int, fit fitMode, lim decodeLimits) (image.Image, int, error) {
	info, err := in.info()
	switch {
	case errors.Is(err, imaging.ErrUnsupported):
		return nil, 0, err
	case err != nil:
		return nil, 0, fmt.Errorf("%w: %v", ErrUnsupportedImage, err)
	}
	if err := checkSize(info.Width, info.Height, lim); err != nil {
		return nil, 0, err
	}
	orient := jpegOrientation(in.meta())
	minW, minH := jpegNeed(info.Width, info.Height, boxW, boxH, fit, orient)
	// libjpeg may use what the decode is costed at (and reserved in the
	// budget), no more. The cost comes from the header, so a small file
	// claiming huge dimensions can still use its full (budgeted) cost.
	img, err := in.decode(minW, minH, imaging.Limits{
		MaxPixels: lim.MaxSourcePixels,
		MaxMemory: jpegCost(info, orient, boxW, boxH, fit) + jpegMemorySlack,
	})
	switch {
	case errors.Is(err, imaging.ErrUnsupported):
		return nil, 0, err
	case errors.Is(err, imaging.ErrTooLarge):
		return nil, 0, fmt.Errorf("%w: %v", ErrTooLarge, err)
	case err != nil:
		return nil, 0, fmt.Errorf("%w: %v", ErrUnsupportedImage, err)
	}
	return img, orient, nil
}

// jpegNeed is the source-orientation size a w×h source must at least be
// decoded at for scaleInto to fill the box without upscaling: the
// contained size (fitContain, never upscaled) or the covering size
// (fitCover), at most w×h.
func jpegNeed(w, h, boxW, boxH int, fit fitMode, orient int) (int, int) {
	bw, bh := boxW, boxH
	if orient >= 5 && orient <= 8 {
		bw, bh = boxH, boxW
	}
	if fit == fitContain {
		return view.FitInto(w, h, bw, bh)
	}
	// Cover: scale by the larger of the two ratios.
	if int64(bw)*int64(h) >= int64(bh)*int64(w) { // width decides
		return min(bw, w), min(int((int64(h)*int64(bw)+int64(w)-1)/int64(w)), h)
	}
	return min(int((int64(w)*int64(bh)+int64(h)-1)/int64(h)), w), min(bh, h)
}

// decodeSource decodes data at full size (after the limit checks) and
// returns its EXIF orientation (1 = none).
func decodeSource(data []byte, lim decodeLimits) (image.Image, int, error) {
	format := sniffFormat(data)
	var decode func(io.Reader) (image.Image, error)
	var config func(io.Reader) (image.Config, error)
	switch format {
	case formatJPEG:
		decode, config = jpeg.Decode, jpeg.DecodeConfig
	case formatPNG:
		decode, config = png.Decode, png.DecodeConfig
	case formatGIF:
		decode, config = gif.Decode, gif.DecodeConfig
	case formatWebP:
		if isAnimatedWebP(data) {
			img, err := firstWebPFrame(data, lim)
			return img, 1, err
		}
		decode, config = webp.Decode, webp.DecodeConfig
	default:
		return nil, 0, ErrUnsupportedImage
	}
	cfg, err := config(bytes.NewReader(data))
	if err != nil {
		return nil, 0, fmt.Errorf("%w: %v", ErrUnsupportedImage, err)
	}
	if err := checkSize(cfg.Width, cfg.Height, lim); err != nil {
		return nil, 0, err
	}
	img, err := decode(bytes.NewReader(data))
	if err != nil {
		return nil, 0, fmt.Errorf("%w: %v", ErrUnsupportedImage, err)
	}
	if b := img.Bounds(); b.Empty() {
		return nil, 0, fmt.Errorf("%w: empty image", ErrUnsupportedImage)
	}
	if screen := image.Rect(0, 0, cfg.Width, cfg.Height); format == formatGIF && img.Bounds() != screen {
		// A GIF frame may cover part of the logical screen: compose it
		// there on a transparent background (the browser rule).
		canvas := image.NewRGBA(screen)
		draw.Draw(canvas, img.Bounds(), img, img.Bounds().Min, draw.Over)
		img = canvas
	}
	orient := 1
	if format == formatJPEG {
		orient = jpegOrientation(data)
	}
	return img, orient, nil
}

// checkSize applies lim to a source of w×h pixels.
func checkSize(w, h int, lim decodeLimits) error {
	if w <= 0 || h <= 0 {
		return fmt.Errorf("%w: %d×%d", ErrUnsupportedImage, w, h)
	}
	if w > lim.MaxSide || h > lim.MaxSide || int64(w)*int64(h) > lim.MaxSourcePixels {
		return fmt.Errorf("%w: %d×%d", ErrTooLarge, w, h)
	}
	return nil
}

// scaleInto scales src into the box (device pixels) and applies the EXIF
// orientation. Centre crops and uniform scaling commute with the 8
// orientations, so the (small) result is oriented, not the source: the
// box is swapped into source orientation for 5..8.
func scaleInto(src image.Image, boxW, boxH int, fit fitMode, orient int) decodedImage {
	sb := src.Bounds()
	sw, sh := sb.Dx(), sb.Dy()
	bw, bh := boxW, boxH
	if orient >= 5 && orient <= 8 {
		bw, bh = boxH, boxW
	}
	srcRect := sb
	var dw, dh int
	if fit == fitCover {
		dw, dh = bw, bh
		if int64(sw)*int64(bh) > int64(sh)*int64(bw) { // wider than the box: crop the width
			cw := clampInt(int((int64(sh)*int64(bw)+int64(bh)/2)/int64(bh)), 1, sw)
			x0 := sb.Min.X + (sw-cw)/2
			srcRect = image.Rect(x0, sb.Min.Y, x0+cw, sb.Max.Y)
		} else {
			ch := clampInt(int((int64(sw)*int64(bh)+int64(bw)/2)/int64(bw)), 1, sh)
			y0 := sb.Min.Y + (sh-ch)/2
			srcRect = image.Rect(sb.Min.X, y0, sb.Max.X, y0+ch)
		}
	} else {
		dw, dh = view.FitInto(sw, sh, bw, bh)
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	imaging.Scale(dst, src, srcRect) // area average (streams rows), bilinear when upscaling
	if orient > 1 && orient <= 8 {
		dst = orientRGBA(dst, orient)
	}
	return decodedImage{W: dst.Rect.Dx(), H: dst.Rect.Dy(), Stride: dst.Stride, Pix: dst.Pix}
}

func clampInt(v, lo, hi int) int { return max(lo, min(v, hi)) }

// orientRGBA returns src transformed by EXIF orientation o (2..8).
func orientRGBA(src *image.RGBA, o int) *image.RGBA {
	w, h := src.Rect.Dx(), src.Rect.Dy()
	ow, oh := w, h
	if o >= 5 {
		ow, oh = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, ow, oh))
	for y := 0; y < oh; y++ {
		for x := 0; x < ow; x++ {
			var sx, sy int
			switch o {
			case 2: // mirror horizontal
				sx, sy = w-1-x, y
			case 3: // rotate 180
				sx, sy = w-1-x, h-1-y
			case 4: // mirror vertical
				sx, sy = x, h-1-y
			case 5: // transpose
				sx, sy = y, x
			case 6: // rotate 90 clockwise
				sx, sy = y, h-1-x
			case 7: // transverse
				sx, sy = w-1-y, h-1-x
			default: // 8: rotate 90 counter-clockwise
				sx, sy = w-1-y, x
			}
			si, di := src.PixOffset(sx, sy), dst.PixOffset(x, y)
			copy(dst.Pix[di:di+4], src.Pix[si:si+4])
		}
	}
	return dst
}

// jpegOrientation reads the EXIF orientation (1..8) of a JPEG; 1 when it
// has none or the metadata is malformed.
func jpegOrientation(data []byte) int {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return 1
	}
	for i := 2; i+4 <= len(data); {
		if data[i] != 0xFF {
			return 1
		}
		marker := data[i+1]
		switch {
		case marker == 0xFF: // fill byte
			i++
			continue
		case marker == 0x01 || marker >= 0xD0 && marker <= 0xD7: // no length
			i += 2
			continue
		case marker == 0xDA || marker == 0xD9: // start of scan / end: no EXIF past here
			return 1
		}
		n := int(binary.BigEndian.Uint16(data[i+2:]))
		if n < 2 || i+2+n > len(data) {
			return 1
		}
		seg := data[i+4 : i+2+n]
		if marker == 0xE1 && bytes.HasPrefix(seg, []byte("Exif\x00\x00")) {
			return tiffOrientation(seg[6:])
		}
		i += 2 + n
	}
	return 1
}

// tiffOrientation reads tag 0x0112 of IFD0 of a TIFF header.
func tiffOrientation(t []byte) int {
	if len(t) < 8 {
		return 1
	}
	var bo binary.ByteOrder
	switch string(t[0:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return 1
	}
	if bo.Uint16(t[2:]) != 42 {
		return 1
	}
	off := int64(bo.Uint32(t[4:]))
	if off < 8 || off+2 > int64(len(t)) {
		return 1
	}
	n := int(bo.Uint16(t[off:]))
	for k := 0; k < n; k++ {
		e := off + 2 + int64(k)*12
		if e+12 > int64(len(t)) {
			return 1
		}
		if bo.Uint16(t[e:]) != 0x0112 {
			continue
		}
		if bo.Uint16(t[e+2:]) != 3 || bo.Uint32(t[e+4:]) < 1 { // SHORT, count ≥ 1
			return 1
		}
		if v := int(bo.Uint16(t[e+8:])); v >= 1 && v <= 8 {
			return v
		}
		return 1
	}
	return 1
}
