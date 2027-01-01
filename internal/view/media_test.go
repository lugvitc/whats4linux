package view

import (
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestMediaBox(t *testing.T) {
	cases := []struct {
		name   string
		kind   model.MessageKind
		gif    bool
		w, h   int
		bw, bh int
	}{
		{"landscape", model.KindImage, false, 1600, 1200, 330, 248},
		{"portrait cropped", model.KindImage, false, 600, 1600, 240, 400},
		{"small widened", model.KindImage, false, 100, 100, 330, 330},
		{"very wide", model.KindImage, false, 4000, 200, 330, 82},
		{"exact max", model.KindImage, false, 240, 400, 240, 400},
		{"tall thin", model.KindImage, false, 10, 5000, 240, 400},
		{"portrait", model.KindImage, false, 900, 1000, 240, 267},
		{"widescreen", model.KindImage, false, 1920, 1080, 330, 186},
		{"strip", model.KindImage, false, 10000, 1, 330, 82},
		{"unknown image", model.KindImage, false, 0, 0, ImageFallbackW, ImageFallbackH},
		{"negative image", model.KindImage, false, -5, 100, ImageFallbackW, ImageFallbackH},
		{"unknown height", model.KindImage, false, 100, 0, ImageFallbackW, ImageFallbackH},
		{"gif known", model.KindVideo, true, 320, 240, 320, 240},
		{"gif large", model.KindVideo, true, 1600, 1200, 330, 248},
		{"gif fallback", model.KindVideo, true, 0, 0, GIFFallbackSize, GIFFallbackSize},
		{"sticker", model.KindSticker, false, 512, 512, StickerSize, StickerSize},
		{"sticker unknown", model.KindSticker, false, 0, 0, StickerSize, StickerSize},
		{"wide video", model.KindVideo, false, 1920, 1080, 330, 186},
		{"portrait video", model.KindVideo, false, 576, 1024, 240, 338},
		{"square video", model.KindVideo, false, 640, 640, 330, 330},
		{"video fallback", model.KindVideo, false, 0, 0, VideoBoxSize, VideoBoxSize},
		{"audio", model.KindAudio, false, 0, 0, AudioW, AudioH},
		{"document", model.KindDocument, false, 0, 0, DocumentMinW, 0},
		{"text", model.KindText, false, 100, 100, 0, 0},
	}
	for _, c := range cases {
		if bw, bh := MediaBox(c.kind, c.gif, c.w, c.h); bw != c.bw || bh != c.bh {
			t.Errorf("%s: MediaBox = %d×%d, want %d×%d", c.name, bw, bh, c.bw, c.bh)
		}
	}
	// Huge dimensions never overflow or exceed the bounds.
	if bw, bh := MediaBox(model.KindImage, false, 1<<30, 1<<30); bw > MediaMaxW || bh > MediaMaxH || bw < 1 || bh < 1 {
		t.Fatalf("huge: %d×%d", bw, bh)
	}
}

func TestMediaOverlayOf(t *testing.T) {
	cases := []struct {
		md   *model.Media
		ov   MediaOverlay
		prog int
	}{
		{nil, OverlayDownload, 0},
		{&model.Media{State: model.MediaRemote}, OverlayDownload, 0},
		{&model.Media{State: model.MediaDownloading}, OverlaySpinner, 0},
		{&model.Media{State: model.MediaDownloading, Progress: -3}, OverlaySpinner, 0},
		{&model.Media{State: model.MediaDownloading, Progress: 1}, OverlayProgress, 1},
		{&model.Media{State: model.MediaDownloading, Progress: 40}, OverlayProgress, 40},
		{&model.Media{State: model.MediaDownloading, Progress: 100}, OverlayProgress, 99},
		{&model.Media{State: model.MediaDownloading, Progress: 250}, OverlayProgress, 99},
		{&model.Media{State: model.MediaReady, LocalPath: "/x", Progress: 40}, OverlayNone, 0},
		{&model.Media{State: model.MediaFailed, Progress: 40}, OverlayRetry, 0},
		{&model.Media{State: model.MediaExpired}, OverlayExpired, 0},
		{&model.Media{State: model.MediaState(99)}, OverlayDownload, 0},
	}
	for i, c := range cases {
		if ov, p := MediaOverlayOf(c.md); ov != c.ov || p != c.prog {
			t.Errorf("case %d: got %d/%d, want %d/%d", i, ov, p, c.ov, c.prog)
		}
	}
}

func TestFormatFileSize(t *testing.T) {
	cases := map[int64]string{
		-1:                "0 B",
		0:                 "0 B",
		1:                 "1 B",
		1023:              "1023 B",
		1024:              "1 KB",
		1280:              "1.3 KB", // 1.25: halves round up like toFixed
		1536:              "1.5 KB",
		1 << 20:           "1 MB",
		1048575:           "1024 KB", // React rounds to "1024 KB" too
		1138166333:        "1.1 GB",  // 1.06 GB
		1127428915:        "1 GB",    // 1.0499999 GB
		5 << 30:           "5 GB",
		3 << 40:           "3072 GB", // capped at GB
		1<<63 - 1:         "8589934592 GB",
		int64(2.5 * 1024): "2.5 KB",
	}
	for n, want := range cases {
		if got := FormatFileSize(n); got != want {
			t.Errorf("FormatFileSize(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestFormatClock(t *testing.T) {
	cases := map[time.Duration]string{
		-time.Second:                    "0:00",
		0:                               "0:00",
		999 * time.Millisecond:          "0:00",
		7 * time.Second:                 "0:07",
		3*time.Minute + 12*time.Second:  "3:12",
		59*time.Minute + 59*time.Second: "59:59",
		time.Hour:                       "1:00:00",
		time.Hour + 2*time.Minute + 3*time.Second:        "1:02:03",
		100*time.Hour + 5*time.Second + time.Millisecond: "100:00:05",
	}
	for d, want := range cases {
		if got := FormatClock(d); got != want {
			t.Errorf("FormatClock(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestDocBadge(t *testing.T) {
	cases := map[string]string{
		"report.final.pdf":               "PDF",
		"archive.tar.gz":                 "GZ",
		"noext":                          "FILE",
		".bashrc":                        "FILE",
		"..":                             "FILE",
		"...pdf":                         "FILE",
		"file.":                          "FILE",
		"":                               "FILE",
		"file.verylongext":               "VERY",
		"файл.пдфка":                     "ПДФК",
		"a.b-c":                          "B-C",
		"a.--":                           "FILE",
		"dir/sub.d/name":                 "FILE",
		`C:\docs\x.docx`:                 "DOCX",
		"photo.JPEG":                     "JPEG",
		"bad.\xff\xfe":                   "FILE",
		"x." + strings.Repeat("z", 1000): "ZZZZ",
	}
	for in, want := range cases {
		if got := DocBadge(in); got != want {
			t.Errorf("DocBadge(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFitInto(t *testing.T) {
	cases := []struct{ w, h, mw, mh, ow, oh int }{
		{100, 50, 200, 200, 100, 50}, // never upscales
		{400, 200, 200, 200, 200, 100},
		{200, 400, 200, 200, 100, 200},
		{512, 512, 195, 195, 195, 195},
		{10000, 1, 100, 100, 100, 1}, // at least 1
		{1, 10000, 100, 100, 1, 100},
		{0, 0, 100, 100, 1, 1},
		{-5, 20, 10, 10, 1, 10},
		{50, 50, 0, 0, 1, 1},
	}
	for _, c := range cases {
		if w, h := FitInto(c.w, c.h, c.mw, c.mh); w != c.ow || h != c.oh {
			t.Errorf("FitInto(%d,%d,%d,%d) = %d,%d want %d,%d", c.w, c.h, c.mw, c.mh, w, h, c.ow, c.oh)
		}
	}
}

// TestMediaBoxIn: pictures of an announcement fill its bubble in their own
// shape, a tall one only up to the shape it may have elsewhere.
func TestMediaBoxIn(t *testing.T) {
	for _, c := range []struct {
		what         string
		width        int
		kind         model.MessageKind
		gif          bool
		w, h         int
		wantW, wantH int
	}{
		{"ordinary bubble", 0, model.KindImage, false, 1600, 1200, 330, 248},
		{"ordinary portrait", 0, model.KindImage, false, 1200, 1600, 240, 320},
		{"landscape", 474, model.KindImage, false, 1600, 1200, 474, 356},
		{"portrait", 474, model.KindImage, false, 1000, 1100, 474, 521},
		{"very tall", 474, model.KindImage, false, 100, 9000, 474, 574},
		{"very wide", 474, model.KindImage, false, 9000, 10, 474, PhotoMinH},
		{"tiny", 474, model.KindImage, false, 10, 10, 474, 474},
		{"photo of unknown size", 474, model.KindImage, false, 0, 0, 474, 368},
		{"video", 474, model.KindVideo, false, 1920, 1080, 474, 267},
		{"video of unknown size", 474, model.KindVideo, false, 0, -1, 474, 474},
		{"GIF", 474, model.KindVideo, true, 200, 100, 474, 237},
		{"at 200%", 948, model.KindImage, false, 1600, 1200, 948, 711},
		{"sticker", 474, model.KindSticker, false, 512, 512, StickerSize, StickerSize},
		{"audio", 474, model.KindAudio, false, 0, 0, AudioW, AudioH},
		{"text", 474, model.KindText, false, 10, 10, 0, 0},
	} {
		if w, h := MediaBoxIn(c.width, c.kind, c.gif, c.w, c.h); w != c.wantW || h != c.wantH {
			t.Errorf("%s: %dx%d, want %dx%d", c.what, w, h, c.wantW, c.wantH)
		}
	}
}
