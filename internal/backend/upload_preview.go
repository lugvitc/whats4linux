package backend

import (
	"bytes"
	"context"
	"image"
	"image/jpeg"
	"io"
	"strconv"
	"time"

	"github.com/lugvitc/whats4linux/internal/imaging"
	"github.com/lugvitc/whats4linux/internal/misc"
)

type cancelReader struct {
	ctx context.Context
	r   io.Reader
}

func (r cancelReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

// Large JPEGs can be downsampled during decoding. For other formats keep
// the full-resolution decoder's existing pixel ceiling, even for files
// too large to keep in memory. Serialize with the normal thumbnail path.
func (p *preparedUpload) largePhotoPreview(ctx context.Context, head []byte) []byte {
	// Non-JPEG cameras and screenshots can exceed the in-process
	// decoder's pixel budget. Keep the large decode out of the Go heap.
	if int64(p.Width)*int64(p.Height) > thumbnailMaxPixels {
		switch mimeBase(p.Mime) {
		case "image/png":
			return p.framePreview(ctx, "png_pipe")
		case "image/webp":
			return p.framePreview(ctx, "webp_pipe")
		case "image/gif":
			return p.framePreview(ctx, "gif")
		}
	}
	thumbnailDecodeMu.Lock()
	defer thumbnailDecodeMu.Unlock()
	if ctx.Err() != nil {
		return nil
	}
	if bytes.HasPrefix(head, []byte{0xff, 0xd8, 0xff}) {
		w, h := thumbnailFit(p.Width, p.Height)
		img, err := imaging.DecodeJPEGFileScaledLimit(p.file, w, h, imaging.Limits{MaxPixels: maxUploadImagePixels, MaxMemory: thumbnailMaxJPEGMemory})
		if err == nil {
			return previewJPEG(img, jpegOrientation(head))
		}
	}
	if p.data == nil && int64(p.Width)*int64(p.Height) <= thumbnailMaxPixels {
		if img, _, err := image.Decode(cancelReader{ctx, p.reader()}); err == nil {
			return previewJPEG(img, jpegOrientation(head))
		}
	}
	return nil
}

// Read one frame from the already validated, seekable file. The child
// receives no filename or network protocols. Missing codecs or ffmpeg
// must not prevent sending. Bound the output, duration and concurrency.
var posterSlot = make(chan struct{}, 1)

func (p *preparedUpload) framePreview(ctx context.Context, format string) []byte {
	if int64(p.Width)*int64(p.Height) > maxUploadImagePixels {
		return nil
	}
	select {
	case posterSlot <- struct{}{}:
		defer func() { <-posterSlot }()
	case <-ctx.Done():
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := misc.FFmpegCommand(ctx, "-nostdin", "-loglevel", "error",
		"-threads", "1", "-max_pixels", strconv.Itoa(maxUploadImagePixels),
		"-protocol_whitelist", "fd", "-f", format, "-fd", "0", "-i", "fd:",
		"-map", "0:v:0", "-frames:v", "1", "-an", "-filter_threads", "1", "-vf", "scale=320:320:force_original_aspect_ratio=decrease",
		"-threads", "1", "-c:v", "mjpeg", "-q:v", "6", "-f", "image2pipe", "pipe:1")
	// Standard input is a seekable, inherited file on all platforms.
	// ExtraFiles is unsupported on Windows. Upload reads use ReadAt.
	cmd.Stdin = p.file
	out, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(out, 256<<10))
	out.Close()
	if cmd.Wait() != nil || err != nil || len(data) >= 256<<10 {
		return nil
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width > thumbnailMaxDim || cfg.Height > thumbnailMaxDim {
		return nil
	}
	return data
}

// Keep the larger preview for the desktop upload bubble. The inline photo
// on the wire is a small baseline JPEG with an explicit JFIF APP0 marker.
// Go's JPEG encoder otherwise writes the quantization tables straight
// after SOI. Decode only our own bounded, already oriented preview here.
func inlinePreview(preview []byte) []byte {
	img, err := jpeg.Decode(bytes.NewReader(preview))
	if err != nil {
		return preview
	}
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	scale := max(1.0, float64(max(w, h))/96, float64(min(w, h))/40)
	dst := image.NewRGBA(image.Rect(0, 0, max(1, int(float64(w)/scale)), max(1, int(float64(h)/scale))))
	imaging.Scale(dst, img, img.Bounds())
	var out bytes.Buffer
	if jpeg.Encode(&out, dst, &jpeg.Options{Quality: 50}) != nil {
		return preview
	}
	data := out.Bytes()
	const jfif = "\xff\xd8\xff\xe0\x00\x10JFIF\x00\x01\x01\x00\x00\x01\x00\x01\x00\x00"
	return append([]byte(jfif), data[2:]...)
}
