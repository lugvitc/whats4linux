package screencast

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

func needGStreamer(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("gst-launch-1.0"); err != nil {
		t.Skip("no gst-launch-1.0")
	}
}

func TestFilm(t *testing.T) {
	enc := needEncoder(t)
	needGStreamer(t)
	before := openFiles(t)
	// A window of another shape gets black bars.
	c, err := film(context.Background(), []string{"videotestsrc", "is-live=true", "!", "video/x-raw,format=BGRx,width=1000,height=1000,framerate=60/1"}, nil, 1280, 720, enc)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	us := units(t, c, 45)
	if d := time.Since(start); d < 3*time.Second || d > 15*time.Second {
		t.Errorf("45 pictures in %v", d)
	}
	if err := c.Close(); err != nil {
		t.Error(err)
	}
	checkStream(t, us, "1280", "720")
	for i, u := range us {
		if isKey(u) && len(u) > 40_000 {
			t.Errorf("keyframe %d has %d bytes", i, len(u))
		}
	}
	if left := children(t); len(left) != 0 {
		t.Errorf("left running: %v", left)
	}
	if after := openFiles(t); after > before {
		t.Errorf("%d open files, %d before", after, before)
	}
}

func TestFilmEnds(t *testing.T) {
	enc := needEncoder(t)
	needGStreamer(t)
	for name, tc := range map[string]struct {
		source []string
		want   string
	}{
		"nothing comes any more": {[]string{"videotestsrc", "is-live=true", "num-buffers=20"}, ErrEnded.Error()},
		"no such part":           {[]string{"nosuchsource"}, "nosuchsource"},
		// Takes the file it is given, which is no connection to anything.
		"a bad file": {[]string{"fdsrc", "fd=3", "!", "video/x-raw,format=I420,width=8,height=8,framerate=1/1"}, ErrEnded.Error()},
	} {
		t.Run(name, func(t *testing.T) {
			null, err := os.Open(os.DevNull)
			if err != nil {
				t.Fatal(err)
			}
			defer null.Close()
			c, err := film(context.Background(), tc.source, null, 320, 240, enc)
			if err != nil {
				t.Fatal(err)
			}
			for range c.Frames() {
			}
			if err := c.Err(); !errors.Is(err, ErrEnded) || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("%v, want %q", err, tc.want)
			}
			if left := children(t); len(left) != 0 {
				t.Errorf("left running: %v", left)
			}
		})
	}
}

// Either program can be killed, by the user or for want of memory.
func TestFilmOutlivesNobody(t *testing.T) {
	enc := needEncoder(t)
	needGStreamer(t)
	for _, victim := range []string{"gst-launch-1.0", "ffmpeg"} {
		t.Run(victim, func(t *testing.T) {
			c, err := film(context.Background(), []string{"videotestsrc", "is-live=true"}, nil, 320, 240, enc)
			if err != nil {
				t.Fatal(err)
			}
			units(t, c, 1)
			for _, child := range children(t) {
				pid, name, _ := strings.Cut(child, " (")
				if strings.HasPrefix(name, victim) {
					if out, err := exec.Command("kill", "-9", pid).CombinedOutput(); err != nil {
						t.Fatalf("%v: %s", err, out)
					}
				}
			}
			for range c.Frames() {
			}
			if c.Err() == nil {
				t.Error("nothing to report")
			}
			if left := children(t); len(left) != 0 {
				t.Errorf("left running: %v", left)
			}
		})
	}
}

func TestFilmWithoutGStreamer(t *testing.T) {
	enc := needEncoder(t)
	ff, _ := exec.LookPath("ffmpeg")
	dir := t.TempDir()
	if err := os.Symlink(ff, dir+"/ffmpeg"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	if gstHas(context.Background(), "videotestsrc") {
		t.Error("has plugins without GStreamer")
	}
	c, err := film(context.Background(), []string{"videotestsrc"}, nil, 320, 240, enc)
	if err != nil {
		t.Fatal(err)
	}
	for range c.Frames() {
	}
	if err := c.Err(); err == nil || !strings.Contains(err.Error(), "start GStreamer") {
		t.Error(err)
	}
}

func TestHasPlugin(t *testing.T) {
	needGStreamer(t)
	if !gstHas(context.Background(), "videotestsrc") {
		t.Error("no videotestsrc")
	}
	if gstHas(context.Background(), "nosuchplugin") {
		t.Error("has everything")
	}
}

func TestPipewireSource(t *testing.T) {
	if got := strings.Join(pipewireSource(4294967295), " "); got != "pipewiresrc fd=3 path=4294967295 do-timestamp=true" {
		t.Error(got)
	}
}

func TestGStreamerOfTheAppImage(t *testing.T) {
	t.Setenv("GST_PLUGIN_SYSTEM_PATH_1_0", "/app/usr/lib/gstreamer-1.0")
	points := func(cmd *exec.Cmd) bool {
		return slices.Contains(cmd.Environ(), "GST_PLUGIN_SYSTEM_PATH_1_0=/app/usr/lib/gstreamer-1.0")
	}
	ctx := context.Background()
	if !points(gstCommand(ctx, "/usr/bin/gst-launch-1.0")) {
		t.Error("changed without an AppImage")
	}
	set(t, &getenv, func(name string) string { return map[string]string{"APPDIR": "/app/"}[name] })
	if points(gstCommand(ctx, "/usr/bin/gst-launch-1.0")) {
		t.Error("the computer's own GStreamer gets the plugins of the AppImage")
	}
	if !points(gstCommand(ctx, "/app/usr/bin/gst-launch-1.0")) {
		t.Error("that of the AppImage does not")
	}
}
