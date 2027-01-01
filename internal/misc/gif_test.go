package misc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"
	"time"
)

// testGIF is a w×h GIF with one frame per delay (hundredths of a second):
// a white dot moving over a background, transparent when clear is set.
func testGIF(t *testing.T, w, h int, clear bool, delays ...int) []byte {
	t.Helper()
	pal := color.Palette{color.RGBA{R: 200, A: 255}, color.White}
	if clear {
		pal[0] = color.RGBA{}
	}
	g := &gif.GIF{Delay: delays}
	for i := range delays {
		f := image.NewPaletted(image.Rect(0, 0, w, h), pal)
		f.Pix[i%len(f.Pix)] = 1
		g.Image = append(g.Image, f)
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestAnimatedGIF(t *testing.T) {
	two := testGIF(t, 8, 8, false, 10, 10)
	comment := bytes.Clone(two)
	at := bytes.IndexByte(comment, 0x21)
	comment = append(comment[:at:at], append([]byte("\x21\xfe\x05hello\x03abc\x00"), comment[at:]...)...)
	// Its own colour table per frame, none for the screen.
	var local bytes.Buffer
	local.WriteString("GIF87a\x01\x00\x01\x00\x00\x00\x00")
	for range 2 {
		local.WriteString("\x2c\x00\x00\x00\x00\x01\x00\x01\x00\x80\x00\x00\x00\xff\xff\xff\x02\x02\x44\x01\x00")
	}
	for name, c := range map[string]struct {
		data []byte
		want bool
	}{
		"two frames":         {two, true},
		"many frames":        {testGIF(t, 300, 200, false, make([]int, 30)...), true},
		"comment":            {comment, true},
		"local colour table": {local.Bytes(), true},
		"one frame":          {testGIF(t, 8, 8, false, 10), false},
		"empty":              {nil, false},
		"no blocks":          {two[:13], false},
		"only the trailer":   {append(bytes.Clone(two[:19]), 0x3b), false},
		"garbage block":      {append(bytes.Clone(two[:19]), 0x99, 0x2c, 0x2c), false},
		"PNG":                {[]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR"), false},
	} {
		if got := AnimatedGIF(bytes.NewReader(c.data)); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
	// Cut anywhere before the second frame starts it is not animated; what
	// follows is never read.
	first := bytes.IndexByte(two, 0x2c)
	second := first + 1 + bytes.IndexByte(two[first+1:], 0x2c)
	for n := range two {
		if got := AnimatedGIF(bytes.NewReader(two[:n])); got != (n > second) {
			t.Fatalf("%d of %d bytes: %v", n, len(two), got)
		}
	}
	if !AnimatedGIF(io.MultiReader(bytes.NewReader(two[:second+1]), iotest.ErrReader(errors.New("read too far")))) {
		t.Error("read past the second frame")
	}
}

// gifTools skips without an FFmpeg that has x264, and without ffprobe.
func gifTools(t *testing.T) {
	t.Helper()
	if out, err := exec.Command("ffmpeg", "-hide_banner", "-encoders").Output(); err != nil || !bytes.Contains(out, []byte("libx264 ")) {
		t.Skip("no ffmpeg with libx264")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("no ffprobe")
	}
}

// convertGIF converts data, stored as name, and returns the MP4's path.
func convertGIF(t *testing.T, name string, data []byte) (string, error) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
		t.Fatal(err)
	}
	src, err := os.Open(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer src.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	dst := filepath.Join(dir, "out.mp4")
	return dst, GIFToMP4(ctx, src, dst)
}

type probedMP4 struct {
	Streams []struct {
		Codec     string `json:"codec_name"`
		PixFmt    string `json:"pix_fmt"`
		SAR       string `json:"sample_aspect_ratio"`
		Frames    string `json:"nb_read_frames"`
		Width     int
		Height    int
		HasBFrame int `json:"has_b_frames"`
	}
	Format struct{ Duration string }
}

func probeMP4(t *testing.T, path string) probedMP4 {
	t.Helper()
	out, err := exec.Command("ffprobe", "-v", "error", "-count_frames", "-show_streams", "-show_format", "-of", "json", path).Output()
	var p probedMP4
	if err != nil || json.Unmarshal(out, &p) != nil {
		t.Fatalf("ffprobe: %v", err)
	}
	return p
}

func TestGIFToMP4(t *testing.T) {
	gifTools(t)
	for name, c := range map[string]struct {
		w, h   int
		delays []int
		wantW  int
		wantH  int
		secs   float64
	}{
		"plain":           {64, 48, []int{10, 10, 10}, 64, 48, 0.3},
		"odd size":        {65, 47, []int{10, 10}, 64, 46, 0.2},
		"one pixel wide":  {1, 40, []int{10, 10}, 2, 40, 0.2},
		"one pixel":       {1, 1, []int{10, 10}, 2, 2, 0.2},
		"at the limit":    {1280, 720, []int{10, 10}, 1280, 720, 0.2},
		"too wide":        {4000, 1000, []int{10, 10}, 1280, 320, 0.2},
		"too high":        {1000, 3000, []int{10, 10}, 426, 1280, 0.2},
		"a line":          {4000, 2, []int{10, 10}, 1280, 2, 0.2},
		"variable delays": {64, 48, []int{2, 100, 3, 50, 200}, 64, 48, 3.55},
		// FFmpeg guesses 1 frame/s from the start and would drop the end.
		"slow, then fast": {64, 48, append(slices.Repeat([]int{100}, 60), 2, 3, 2, 2, 3, 2), 64, 48, 60.14},
		"no delays":       {64, 48, make([]int, 20), 64, 48, 2},
		"slow":            {64, 48, []int{500, 500}, 64, 48, 10},
		// Browsers slow 1/100 s down to 1/10 s (the last frame keeps it).
		"tiny delays": {64, 48, []int{1, 1, 1, 1, 1, 1, 1, 1, 1, 1, 1}, 64, 48, 1.01},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dst, err := convertGIF(t, "in.gif", testGIF(t, c.w, c.h, false, c.delays...))
			if err != nil {
				t.Fatal(err)
			}
			p := probeMP4(t, dst)
			if len(p.Streams) != 1 {
				t.Fatalf("%d streams, want the video only", len(p.Streams))
			}
			s := p.Streams[0]
			if s.Codec != "h264" || s.PixFmt != "yuv420p" || s.SAR != "1:1" || s.HasBFrame != 0 ||
				s.Width != c.wantW || s.Height != c.wantH || s.Frames != strconv.Itoa(len(c.delays)) {
				t.Errorf("stream %+v", s)
			}
			if w, h := GIFVideoSize(c.w, c.h); w != s.Width || h != s.Height {
				t.Errorf("GIFVideoSize %d×%d, the video is %d×%d", w, h, s.Width, s.Height)
			}
			if d, _ := strconv.ParseFloat(p.Format.Duration, 64); d < c.secs-0.015 || d > c.secs+0.015 {
				t.Errorf("duration %s, want %v", p.Format.Duration, c.secs)
			}
			b, err := os.ReadFile(dst)
			if err != nil {
				t.Fatal(err)
			}
			if moov, mdat := bytes.Index(b, []byte("moov")), bytes.Index(b, []byte("mdat")); moov < 0 || moov > mdat {
				t.Errorf("moov at %d, mdat at %d", moov, mdat)
			}
		})
	}
}

// Transparent pixels show white, as in a light chat.
func TestGIFToMP4Transparent(t *testing.T) {
	gifTools(t)
	dst, err := convertGIF(t, "in.gif", testGIF(t, 32, 32, true, 10, 10))
	if err != nil {
		t.Fatal(err)
	}
	px, err := exec.Command("ffmpeg", "-loglevel", "error", "-i", dst, "-frames:v", "1", "-vf", "format=rgb24,crop=1:1:20:20", "-f", "rawvideo", "-").Output()
	if err != nil || len(px) != 3 || min(px[0], px[1], px[2]) < 250 {
		t.Fatalf("pixel % x, %v", px, err)
	}
}

// FFmpeg takes these names for a pattern, an option or a protocol.
func TestGIFToMP4OddNames(t *testing.T) {
	gifTools(t)
	if runtime.GOOS == "windows" {
		t.Skip("not file names there")
	}
	for _, name := range []string{"frame%03d.gif", "-y.gif", "concat:a|b.gif", "no extension"} {
		dst, err := convertGIF(t, name, testGIF(t, 16, 16, false, 10, 10))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if p := probeMP4(t, dst); len(p.Streams) != 1 || p.Streams[0].Frames != "2" {
			t.Fatalf("%s: %+v", name, p)
		}
	}
}

func TestGIFToMP4Refuses(t *testing.T) {
	gifTools(t)
	huge := testGIF(t, 8, 8, false, 10, 10)
	copy(huge[6:], "\x40\x1f\x40\x1f") // a screen of 8000×8000
	for name, data := range map[string][]byte{
		"too many pixels": huge,
		"no frame":        testGIF(t, 8, 8, false, 10, 10)[:40], // FFmpeg succeeds with an empty MP4
		"not a GIF":       []byte(strings.Repeat("hello ", 50)),
	} {
		dst, err := convertGIF(t, "secret.gif", data)
		if err == nil {
			t.Errorf("%s: converted", name)
		} else if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), filepath.Dir(dst)) {
			t.Errorf("%s: the error names the file: %v", name, err)
		}
	}
}

// fakeFFmpeg puts a shell script on PATH instead of FFmpeg.
func fakeFFmpeg(t *testing.T, script string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell")
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "ffmpeg"), []byte("#!/bin/sh\n"+script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// Without x264 the other encoder gets the whole GIF; without both there is
// an error, never another codec.
func TestGIFToMP4Encoders(t *testing.T) {
	data := testGIF(t, 8, 8, false, 10, 10)
	fakeFFmpeg(t, `for out; do :; done
out=${out#file:}
case " $* " in
*" -c:v libopenh264 "*) cat > "$out" ;;
*) cat > /dev/null; exit 8 ;;
esac`)
	dst, err := convertGIF(t, "in.gif", data)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(dst); !bytes.Equal(got, data) {
		t.Fatalf("the second encoder read %d of %d bytes", len(got), len(data))
	}

	fakeFFmpeg(t, "exit 8\n")
	var exit *exec.ExitError
	if _, err := convertGIF(t, "in.gif", data); !errors.As(err, &exit) {
		t.Fatalf("no encoder: %v", err)
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := convertGIF(t, "in.gif", data); !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("no ffmpeg: %v", err)
	}
}

func TestGIFToMP4Cancelled(t *testing.T) {
	runs := filepath.Join(t.TempDir(), "runs")
	fakeFFmpeg(t, "echo run >> '"+runs+"'\nexec sleep 60\n")
	dir := t.TempDir()
	path := filepath.Join(dir, "in.gif")
	if err := os.WriteFile(path, testGIF(t, 8, 8, false, 10, 10), 0o600); err != nil {
		t.Fatal(err)
	}
	src, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := GIFToMP4(ctx, src, filepath.Join(dir, "out.mp4")); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err %v", err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("took %v", d)
	}
	if b, _ := os.ReadFile(runs); strings.Count(string(b), "run") > 1 {
		t.Fatal("tried the next encoder after the deadline")
	}
	src.Close()
	if err := GIFToMP4(context.Background(), src, filepath.Join(dir, "out.mp4")); err == nil || strings.Contains(err.Error(), dir) {
		t.Fatalf("closed file: %v", err)
	}
}

// The upload bubble has the size of the video that does not exist yet.
func TestGIFVideoSize(t *testing.T) {
	for _, c := range [][4]int{
		{40, 30, 40, 30}, {41, 31, 40, 30}, {1, 1, 2, 2}, {1, 500, 2, 500}, {1280, 720, 1280, 720}, {1281, 720, 1280, 718},
		{2000, 1000, 1280, 640}, {1000, 3000, 426, 1280}, {65535, 1, 1280, 2}, {0, 10, 0, 0}, {10, -1, 0, 0},
	} {
		if w, h := GIFVideoSize(c[0], c[1]); w != c[2] || h != c[3] {
			t.Errorf("%d×%d: %d×%d, want %d×%d", c[0], c[1], w, h, c[2], c[3])
		}
	}
}
