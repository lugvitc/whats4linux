package view

import (
	"math"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/lugvitc/whats4linux/internal/model"
)

// Media bubble geometry in logical pixels.
const (
	MediaMinW, MediaMaxW, MediaMaxH = 300, 330, 400 // GIF bounds
	PhotoPortraitW, PhotoMinH       = 240, 82
	ImageFallbackW, ImageFallbackH  = MediaMaxW, 256
	GIFFallbackSize                 = 256     // GIF_FALLBACK_BOX
	VideoBoxSize                    = 256     // fallback for a video without dimensions
	VideoMaxH                       = 338     // portrait video preview at 240 px wide
	StickerSize                     = 195     // w-48.75 h-48.75
	AudioW, AudioH                  = 300, 56 // w-75 h-14
	DocumentMinW                    = MediaMaxW
)

// MediaBox reserves the preview before pixels arrive. Photos use a narrower
// column in portrait orientation. Limit extreme aspect ratios here so that
// the thumbnail decoder center-crops while the viewer keeps the full frame.
func MediaBox(kind model.MessageKind, gif bool, w, h int) (bw, bh int) {
	switch {
	case kind == model.KindSticker:
		return StickerSize, StickerSize
	case kind == model.KindImage || kind == model.KindVideo && !gif:
		if w <= 0 || h <= 0 {
			if kind == model.KindVideo {
				return VideoBoxSize, VideoBoxSize
			}
			return ImageFallbackW, ImageFallbackH
		}
		width := MediaMaxW
		maxHeight := MediaMaxH
		if kind == model.KindVideo {
			maxHeight = VideoMaxH
		}
		if h > w {
			width = PhotoPortraitW
		}
		height := float64(h) * float64(width) / float64(w)
		return width, jsRound(min(float64(maxHeight), max(PhotoMinH, height)))
	case kind == model.KindVideo && gif:
		if bw, bh, ok := mediaBox(w, h); ok {
			return bw, bh
		}
		return GIFFallbackSize, GIFFallbackSize
	case kind == model.KindAudio:
		return AudioW, AudioH
	case kind == model.KindDocument:
		return DocumentMinW, 0
	}
	return 0, 0
}

// MediaBoxIn is MediaBox in a bubble whose pictures all are width px wide
// (an announcement; 0: an ordinary bubble). What grows with the width is the
// height they may have; a sticker keeps its size.
func MediaBoxIn(width int, kind model.MessageKind, gif bool, w, h int) (bw, bh int) {
	bw, bh = MediaBox(kind, gif, w, h)
	if width <= 0 || kind != model.KindImage && kind != model.KindVideo {
		return bw, bh
	}
	if w <= 0 || h <= 0 {
		w, h = bw, bh
	}
	height := float64(h) * float64(width) / float64(w)
	return width, jsRound(min(float64(MediaMaxH*width/MediaMaxW), max(PhotoMinH, height)))
}

// mediaBox is React's mediaBox: false for unknown dimensions.
func mediaBox(w, h int) (int, int, bool) {
	if w <= 0 || h <= 0 {
		return 0, 0, false
	}
	fw, fh := float64(w), float64(h)
	scale := math.Min(math.Min(MediaMaxW/fw, MediaMaxH/fh), 1)
	width, height := fw*scale, fh*scale
	if width < MediaMinW {
		height = math.Min(MediaMaxH, height*MediaMinW/width)
		width = MediaMinW
	}
	return jsRound(width), jsRound(height), true
}

// jsRound is JavaScript's Math.round (halves round up), at least 1.
func jsRound(v float64) int { return max(1, int(math.Floor(v+0.5))) }

// MediaOverlay is what a media bubble draws over its picture.
type MediaOverlay int

const (
	OverlayNone     MediaOverlay = iota // ready
	OverlayDownload                     // remote: download button
	OverlaySpinner                      // downloading, progress unknown (0)
	OverlayProgress                     // downloading, 1..99 known
	OverlayRetry                        // failed
	OverlayExpired                      // expired: "Media expired"
)

// MediaOverlayOf maps a download state to its overlay. progress is 1..99
// for OverlayProgress (a reported 100 while still downloading shows 99:
// the file is not ready yet) and 0 otherwise. nil (no state known yet)
// shows the download button.
func MediaOverlayOf(md *model.Media) (ov MediaOverlay, progress int) {
	if md == nil {
		return OverlayDownload, 0
	}
	switch md.State {
	case model.MediaReady:
		return OverlayNone, 0
	case model.MediaDownloading:
		if md.Progress <= 0 {
			return OverlaySpinner, 0
		}
		return OverlayProgress, min(md.Progress, 99)
	case model.MediaFailed:
		return OverlayRetry, 0
	case model.MediaExpired:
		return OverlayExpired, 0
	}
	return OverlayDownload, 0
}

var sizeUnits = [...]string{"B", "KB", "MB", "GB"}

// FormatFileSize is React's formatSize: 1024-based units up to GB with one
// decimal, a trailing ".0" dropped ("0 B", "1023 B", "1 KB", "1.5 MB").
// Zero and negative sizes are "0 B".
func FormatFileSize(n int64) string {
	if n <= 0 {
		return "0 B"
	}
	i := 0
	v := float64(n)
	for i < len(sizeUnits)-1 && v >= 1024 {
		v /= 1024
		i++
	}
	v = math.Floor(v*10+0.5) / 10 // toFixed(1); halves round up like JS
	return strconv.FormatFloat(v, 'f', -1, 64) + " " + sizeUnits[i]
}

// FormatClock formats a media duration or position: "0:07", "3:12",
// "1:02:03" (whole seconds, truncated). Negative durations are "0:00".
func FormatClock(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	s := int64(d / time.Second)
	h, m, sec := s/3600, s/60%60, s%60
	if h > 0 {
		return strconv.FormatInt(h, 10) + ":" + pad2(m) + ":" + pad2(sec)
	}
	return strconv.FormatInt(m, 10) + ":" + pad2(sec)
}

func pad2(v int64) string {
	if v < 10 {
		return "0" + strconv.FormatInt(v, 10)
	}
	return strconv.FormatInt(v, 10)
}

// DocBadge is the label on a document icon: the file's extension in upper
// case, at most 4 runes ("report.final.pdf" → "PDF"). Names without an
// extension (no dot, a dot-file such as ".bashrc", a trailing dot) and
// extensions without a letter or digit are "FILE" (React showed the
// whole name's first runes there).
func DocBadge(fileName string) string {
	base := filepath.Base(strings.ReplaceAll(fileName, `\`, "/"))
	i := strings.LastIndexByte(base, '.')
	if i <= 0 || i == len(base)-1 || strings.Trim(base[:i], ".") == "" {
		return "FILE"
	}
	ext := strings.ToUpper(base[i+1:])
	if !utf8.ValidString(ext) || !strings.ContainsFunc(ext, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }) {
		return "FILE"
	}
	if r := []rune(ext); len(r) > 4 {
		ext = string(r[:4])
	}
	return ext
}

// FitInto scales w×h to fit inside maxW×maxH keeping the aspect ratio,
// never upscaling; every result side is at least 1. Non-positive inputs
// count as 1.
func FitInto(w, h, maxW, maxH int) (int, int) {
	w, h, maxW, maxH = max(w, 1), max(h, 1), max(maxW, 1), max(maxH, 1)
	if w <= maxW && h <= maxH {
		return w, h
	}
	scale := math.Min(float64(maxW)/float64(w), float64(maxH)/float64(h))
	return min(maxW, max(1, int(math.Round(float64(w)*scale)))), min(maxH, max(1, int(math.Round(float64(h)*scale))))
}
