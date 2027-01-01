package screencast

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/misc"
)

func TestFit(t *testing.T) {
	for _, tc := range [][4]int{
		{1920, 1080, 1280, 720},
		{2560, 1440, 1280, 720},
		{1920, 1200, 1152, 720},
		{3440, 1440, 1280, 534}, // odd sides are cut
		{1080, 1920, 720, 1280}, // a screen on its side
		{1280, 720, 1280, 720},
		{800, 600, 800, 600}, // never larger than it is
		{805, 601, 800, 600},
		{10000, 10, 1280, 16},
		{10, 10000, 16, 1280},
		{1, 1, 16, 16},
		{0, 0, 1280, 720}, // not known
		{-5, 700, 1280, 720},
	} {
		if w, h := fit(tc[0], tc[1]); w != tc[2] || h != tc[3] {
			t.Errorf("fit(%d, %d) = %d, %d, want %d, %d", tc[0], tc[1], w, h, tc[2], tc[3])
		}
	}
}

func TestSplitUnits(t *testing.T) {
	a := []byte{0, 0, 0, 1, 9, 0xf0, 0, 0, 1, 0x67, 1, 2, 0, 0, 1, 0x65, 3}
	b := []byte{0, 0, 1, 9, 0xf0, 0, 0, 1, 0x41, 9, 9}
	c := []byte{0, 0, 0, 1, 9, 0xf0, 0, 0, 1, 0x41, 7}
	stream := slices.Concat(a, b, c)
	for size := 1; size <= len(stream); size++ {
		var got [][]byte
		splitUnits(&chunks{b: stream, n: size}, func(u []byte) bool { got = append(got, u); return true })
		// c has nothing after it and may be cut short.
		if len(got) != 2 || !bytes.Equal(got[0], a) || !bytes.Equal(got[1], b) {
			t.Fatalf("%d bytes at a time: %x", size, got)
		}
	}
	n := 0
	splitUnits(bytes.NewReader(stream), func([]byte) bool { n++; return false })
	if n != 1 {
		t.Fatalf("%d units after the reader had enough", n)
	}
	for _, none := range [][]byte{nil, a, {1, 2, 3}, {0, 0}} {
		splitUnits(bytes.NewReader(none), func(u []byte) bool { t.Errorf("%x gives %x", none, u); return true })
	}
}

// chunks reads n bytes at a time.
type chunks struct {
	b []byte
	n int
}

func (c *chunks) Read(p []byte) (int, error) {
	if len(c.b) == 0 {
		return 0, io.EOF
	}
	n := copy(p, c.b[:min(c.n, len(c.b))])
	c.b = c.b[n:]
	return n, nil
}

// pictures is a writer that hands on what it gets.
type pictures chan string

func (p pictures) Write(b []byte) (int, error) { p <- string(b); return len(b), nil }

type badWriter struct{}

func (badWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestPace(t *testing.T) {
	r, w := io.Pipe()
	out := make(pictures)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- pace(ctx, out, r, 2) }()
	go func() { _, _ = w.Write([]byte("aabbccdd")) }()
	var got string
	start := time.Now()
	for !strings.HasSuffix(got, "dddddd") { // the last one again and again
		got += <-out
	}
	if !strings.HasPrefix(got, "aa") || !strings.Contains(got, "aabbccdddd") {
		t.Errorf("pictures %q", got)
	}
	if d := time.Since(start); d < 4*FrameDuration {
		t.Errorf("%d pictures in %v", len(got)/2, d)
	}
	go func() { _, _ = w.Write([]byte("ee")) }()
	for <-out != "ee" {
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("goes on after its context ended")
	}
	if _, err := w.Write([]byte("ff")); err == nil {
		t.Error("the reader is still open")
	}
}

func TestPaceEnds(t *testing.T) {
	for name, tc := range map[string]struct {
		in   string
		out  io.Writer
		want error
	}{
		"no picture":         {"", io.Discard, io.EOF},
		"half a picture":     {"a", io.Discard, io.ErrUnexpectedEOF},
		"nobody takes them":  {"aabb", badWriter{}, io.ErrClosedPipe},
		"after some of them": {"aabb", io.Discard, io.EOF},
	} {
		t.Run(name, func(t *testing.T) {
			r, w := io.Pipe()
			go func() {
				_, _ = w.Write([]byte(tc.in))
				if tc.want != io.ErrClosedPipe {
					_ = w.Close()
				}
			}()
			if err := pace(context.Background(), tc.out, r, 2); err != tc.want {
				t.Errorf("%v, want %v", err, tc.want)
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r, _ := io.Pipe()
	if err := pace(ctx, io.Discard, r, 2); err != nil {
		t.Errorf("called off before it began: %v", err)
	}
}

func TestTail(t *testing.T) {
	var s tail
	for range 100 {
		if n, err := s.Write(bytes.Repeat([]byte("x"), 100)); n != 100 || err != nil {
			t.Fatal(n, err)
		}
	}
	_, _ = s.Write([]byte("the end\n"))
	if got := s.String(); len(got) != tailSize-1 || !strings.HasSuffix(got, "xthe end") {
		t.Errorf("%d bytes: …%q", len(got), got[len(got)-10:])
	}
}

func TestWhy(t *testing.T) {
	feed, enc := errors.New("feed"), errors.New("encode")
	if err := why(nil, nil, ""); err != ErrEnded {
		t.Error(err)
	}
	if err := why(feed, nil, ""); err != feed {
		t.Error(err)
	}
	if err := why(feed, enc, "bad size"); !errors.Is(err, feed) || !errors.Is(err, enc) || !strings.Contains(err.Error(), "bad size") {
		t.Error(err)
	}
}

func TestEncoderArgs(t *testing.T) {
	x264 := strings.Join(encoderArgs([]string{"-i", "in"}, "libx264"), " ")
	open := strings.Join(encoderArgs([]string{"-i", "in"}, "libopenh264"), " ")
	for _, want := range []string{"-i in -an", "-c:v libx264", "aud=1", "keyint=20", "baseline"} {
		if !strings.Contains(x264, want) {
			t.Errorf("no %q in %s", want, x264)
		}
	}
	for _, want := range []string{"-c:v libopenh264", "-g 20", "aud=insert", "constrained_baseline"} {
		if !strings.Contains(open, want) || strings.Contains(open, "x264-params") {
			t.Errorf("no %q in %s", want, open)
		}
	}
	grab := strings.Join(grabArgs("x11grab", ":7"), " ")
	if !strings.HasPrefix(grab, "-nostdin -f x11grab -framerate 10 -draw_mouse 1 -i :7 -vf scale=") {
		t.Error(grab)
	}
}

// needEncoder skips without an ffmpeg that encodes H.264.
func needEncoder(t *testing.T) string {
	t.Helper()
	name, err := misc.H264Encoder(context.Background())
	if err != nil {
		t.Skip(err)
	}
	return name
}

// units takes n access units.
func units(t *testing.T, c *Capture, n int) [][]byte {
	t.Helper()
	var got [][]byte
	late := time.After(20 * time.Second)
	for len(got) < n {
		select {
		case u, ok := <-c.Frames():
			if !ok {
				t.Fatalf("ended after %d units: %v", len(got), c.Err())
			}
			got = append(got, u)
		case <-late:
			t.Fatalf("only %d units", len(got))
		}
	}
	return got
}

func isKey(unit []byte) bool { return bytes.Contains(unit, []byte{0, 0, 1, 0x65}) }

// checkStream has ffprobe decode the units: size and number have to be right,
// and a keyframe with its parameter sets has to come every two seconds.
func checkStream(t *testing.T, us [][]byte, w, h string) {
	t.Helper()
	for i, u := range us {
		if !bytes.HasPrefix(u, []byte{0, 0, 0, 1, 9}) && !bytes.HasPrefix(u, delimiter) {
			t.Fatalf("unit %d starts with %x", i, u[:min(8, len(u))])
		}
		if isKey(u) != (i%20 == 0) {
			t.Errorf("unit %d: keyframe %v", i, isKey(u))
		}
		if isKey(u) && !bytes.Contains(u, []byte{0, 0, 1, 0x67}) {
			t.Errorf("unit %d has no parameters", i)
		}
	}
	cmd := exec.Command("ffprobe", "-v", "error", "-count_frames", "-show_entries", "stream=profile,width,height,level,has_b_frames,nb_read_frames", "-of", "default=noprint_wrappers=1", "-f", "h264", "-")
	cmd.Stdin = bytes.NewReader(slices.Concat(us...))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	got := strings.Fields(strings.ReplaceAll(string(out), "Constrained Baseline", "constrained-baseline"))
	want := []string{"profile=constrained-baseline", "width=" + w, "height=" + h, "has_b_frames=0", "level=31", "nb_read_frames=" + strconv.Itoa(len(us))}
	slices.Sort(got) // each version of ffprobe has an order of its own
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("stream %q, want %q", got, want)
	}
}

func TestEncodeWholeScreen(t *testing.T) {
	enc := needEncoder(t)
	for _, tc := range []struct{ size, w, h string }{
		{"1920x1200", "1152", "720"},
		{"1080x1920", "720", "1280"},
		{"640x360", "640", "360"},
	} {
		t.Run(tc.size, func(t *testing.T) {
			c, err := encode(context.Background(), []string{"-nostdin", "-re", "-f", "lavfi", "-i", "testsrc2=rate=10:size=" + tc.size, "-vf", shrink()}, enc, nil)
			if err != nil {
				t.Fatal(err)
			}
			us := units(t, c, 25)
			if err := c.Close(); err != nil {
				t.Error(err)
			}
			for range c.Frames() {
			}
			checkStream(t, us, tc.w, tc.h)
			_ = c.Close() // again
		})
	}
}

func TestEncodeSaysWhyItEnded(t *testing.T) {
	enc := needEncoder(t)
	c, err := encode(context.Background(), []string{"-f", "lavfi", "-i", "nosuchsource"}, enc, nil)
	if err != nil {
		t.Fatal(err)
	}
	for range c.Frames() {
		t.Error("a picture of nothing")
	}
	if err := c.Err(); err == nil || !strings.Contains(err.Error(), "nosuchsource") {
		t.Error(err)
	}
	c, err = encode(context.Background(), []string{"-f", "lavfi", "-i", "testsrc2=rate=10:duration=1"}, enc, nil)
	if err != nil {
		t.Fatal(err)
	}
	for range c.Frames() {
	}
	if err := c.Close(); !errors.Is(err, ErrEnded) {
		t.Error(err)
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := encode(context.Background(), nil, enc, nil); err == nil {
		t.Error("runs without ffmpeg")
	}
}

func TestEncodeEndsWithItsContext(t *testing.T) {
	enc := needEncoder(t)
	ctx, cancel := context.WithCancel(context.Background())
	c, err := encode(ctx, []string{"-nostdin", "-f", "lavfi", "-i", "testsrc2=rate=10"}, enc, nil)
	if err != nil {
		t.Fatal(err)
	}
	units(t, c, 1)
	cancel() // nobody takes the pictures any more
	if err := c.Err(); err != nil {
		t.Error(err)
	}
}

func TestWholeScreen(t *testing.T) {
	needEncoder(t)
	ctx := context.Background()
	if _, err := wholeScreen(ctx, "lavfi", "x", false); err != ErrAskUser {
		t.Errorf("not agreed: %v", err)
	}
	if _, err := wholeScreen(ctx, "nosuchdevice", "x", true); err != ErrUnsupported {
		t.Errorf("no device: %v", err)
	}
	s, err := wholeScreen(ctx, "lavfi", "nosuchscreen", true)
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for range c.Frames() {
	}
	if c.Err() == nil {
		t.Error("filmed nothing")
	}
	select {
	case <-s.Ended():
		t.Error("ended by itself")
	default:
	}
	s.Close()
	s.Close()
}
