// GTK display tests of turning GL off under Cairo (glinit.go; see
// sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gio/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// The init-only variables are gone once the application has started up,
// before anything (the tray helper, link handlers) can be launched.
func TestScrubInitEnvOnStartup(t *testing.T) {
	testUI(t)
	const key = "W4L_TEST_INIT_ONLY"
	t.Setenv(key, "gl")
	app := gtk.NewApplication(fmt.Sprintf("%s.initenv%d", AppID, time.Now().UnixNano()), gio.ApplicationNonUnique)
	scrubInitEnvOnStartup(app, []string{key})
	scrubInitEnvOnStartup(app, nil) // nothing to scrub: no handler
	if _, set := os.LookupEnv(key); !set {
		t.Fatal("unset before startup")
	}
	if err := app.Register(context.Background()); err != nil {
		t.Fatal(err)
	}
	if v, set := os.LookupEnv(key); set {
		t.Fatalf("%s=%q still set after startup", key, v)
	}
}

// glOffChildEnv marks the child process of TestMediaPlaysWithGLOff.
const glOffChildEnv = "W4L_GLOFF_CHILD"

// glDriverLib matches the GPU driver libraries GTK loads with a GL or
// Vulkan context (Mesa's gallium, LLVM and Vulkan drivers, the vendor
// GLX/EGL libraries, NVIDIA's cores; not the small glvnd dispatchers or
// the Vulkan loader, which GTK links).
var glDriverLib = regexp.MustCompile(`libgallium|libLLVM|libnvidia-(egl|gl)core|lib(GLX|EGL)_(nvidia|mesa)|_dri\.so|libvulkan_`)

// TestMediaPlaysWithGLOff plays a generated voice note (Opus) and video
// (H.264, else the VP8 sample) through the app's media path in a child
// process started like the app under Cairo (GSK_RENDERER=cairo,
// GDK_DISABLE=gl,vulkan: GTK reads it at init only), and once more with
// both on to
// compare the resident memory.
func TestMediaPlaysWithGLOff(t *testing.T) {
	testUI(t)
	if os.Getenv(glOffChildEnv) != "" {
		t.Skip("in the child")
	}
	dir := t.TempDir()
	audio, video := glOffMedia(t, dir)
	off := runGLOffChild(t, audio, video, true)
	on := runGLOffChild(t, audio, video, false)
	t.Logf("RSS while playing: GPU APIs off %d MB, on %d MB; GPU driver libraries off %q, on %q",
		off.rssKB>>10, on.rssKB>>10, off.libs, on.libs)
	if off.libs != "" {
		t.Fatalf("GPU drivers loaded with %s=%s: %s", EnvGDKDisable, GDKDisableGPU, off.libs)
	}
}

// glOffMedia generates the test media with gst-launch-1.0 (Opus voice
// note, baseline H.264 video), falling back to a WAV and the VP8 sample.
func glOffMedia(t *testing.T, dir string) (audio, video string) {
	t.Helper()
	gen := func(out string, pipeline ...string) bool {
		args := append([]string{"-q"}, pipeline...)
		args = append(args, "!", "filesink", "location="+out)
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if err := exec.CommandContext(ctx, "gst-launch-1.0", args...).Run(); err != nil {
			t.Logf("gst-launch-1.0 %v: %v", pipeline, err)
			return false
		}
		fi, err := os.Stat(out)
		return err == nil && fi.Size() > 0
	}
	audio = filepath.Join(dir, "voice.ogg")
	if !gen(audio, "audiotestsrc", "num-buffers=150", "!", "audioconvert", "!", "opusenc", "!", "oggmux") {
		audio = writeWAV(t, dir, "voice.wav", 3*time.Second)
	}
	video = filepath.Join(dir, "video.mp4")
	if !gen(video, "videotestsrc", "num-buffers=90", "!", "video/x-raw,width=640,height=360,framerate=30/1",
		"!", "x264enc", "!", "video/x-h264,profile=constrained-baseline", "!", "h264parse", "!", "mp4mux") {
		video = sampleWebM(t)
	}
	return audio, video
}

type glOffResult struct {
	rssKB int
	libs  string
}

// runGLOffChild runs TestGLOffMediaChild in a child process, GL off or
// on, and returns what it reported.
func runGLOffChild(t *testing.T, audio, video string, glOff bool) glOffResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestGLOffMediaChild$", "-test.count=1", "-test.v")
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); k != EnvGDKDisable && k != envGSKRenderer {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Env = append(cmd.Env, envGSKRenderer+"="+rendererCairo, glOffChildEnv+"="+audio+"|"+video)
	if glOff {
		cmd.Env = append(cmd.Env, EnvGDKDisable+"="+GDKDisableGPU)
	}
	out, err := cmd.CombinedOutput()
	text := string(out)
	if strings.Contains(text, "--- SKIP: TestGLOffMediaChild") {
		t.Skipf("child skipped (GL off %v):\n%s", glOff, text)
	}
	if err != nil {
		t.Fatalf("child (GL off %v): %v\n%s", glOff, err, text)
	}
	var r glOffResult
	found := false
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		_, rest, ok := strings.Cut(sc.Text(), "W4L_GLOFF ")
		if !ok {
			continue
		}
		for _, f := range strings.Fields(rest) {
			k, v, _ := strings.Cut(f, "=")
			switch k {
			case "rss_kb":
				r.rssKB, _ = strconv.Atoi(v)
				found = true
			case "libs":
				r.libs = strings.Trim(v, ",")
			}
		}
	}
	if !found || r.rssKB <= 0 {
		t.Fatalf("child (GL off %v) reported nothing:\n%s", glOff, text)
	}
	return r
}

// TestGLOffMediaChild is the child of TestMediaPlaysWithGLOff: it plays
// the voice note (audio part) and the video (autoplaying GIF part, a
// GtkPicture over the GtkMediaFile), checks frames arrive, then reports
// the resident memory, the GL driver libraries mapped and whether GL is
// off as asked.
func TestGLOffMediaChild(t *testing.T) {
	spec := os.Getenv(glOffChildEnv)
	if spec == "" {
		t.Skip("run by TestMediaPlaysWithGLOff")
	}
	audio, video, _ := strings.Cut(spec, "|")
	testUI(t)
	// Like the app (scrubInitEnv at startup): GDK read GDK_DISABLE at init;
	// media must stay GPU-free once it is gone from the environment.
	os.Unsetenv(EnvGDKDisable)
	registerPlayerForTest(t)
	resetActive(t)
	requireMediaBackend(t, video)
	h := mediaContext(&stubBackend{}).host()

	note := newAudioPart(h).(*audioPart)
	showInWindow(t, note.Root())
	note.Bind(BubbleBinding{Host: h, Msg: audioMsg("a", audio, true, 3*time.Second, model.MediaReady)})
	note.toggle()
	pumpWithin(t, "voice note playing", 10*time.Second, func() bool { return note.stream != nil && note.stream.Playing() })

	v := newVideoPart(h).(*videoPart)
	showInWindow(t, v.Root())
	v.Bind(BubbleBinding{Host: h, Msg: videoMsg("g", video, true, model.MediaReady)})
	pumpWithin(t, "video playing", 10*time.Second, func() bool { return v.pb.stream != nil && v.pb.stream.Playing() })
	pumpWithin(t, "video frames", 10*time.Second, func() bool {
		pos, _ := v.pb.stream.Position()
		return pos > 300*time.Millisecond && v.pb.stream.CurrentFrame() != nil
	})
	pumpWithin(t, "voice note advancing", 10*time.Second, func() bool {
		pos, _ := note.stream.Position()
		return pos > 300*time.Millisecond
	})
	if err := v.pb.stream.Error(); err != nil {
		t.Fatalf("video error: %v", err)
	}
	if err := note.stream.Error(); err != nil {
		t.Fatalf("voice note error: %v", err)
	}

	rss := procStatusKB(t, "VmRSS:")
	maps, err := os.ReadFile("/proc/self/maps")
	if err != nil {
		t.Fatal(err)
	}
	libs := map[string]bool{}
	for _, line := range strings.Split(string(maps), "\n") {
		if f := strings.Fields(line); len(f) >= 6 && glDriverLib.MatchString(f[5]) {
			libs[filepath.Base(f[5])] = true
		}
	}
	var names []string
	for n := range libs {
		names = append(names, n)
	}
	t.Logf("W4L_GLOFF rss_kb=%d libs=%s", rss, strings.Join(names, ","))

	// Checked last: with GL on, preparing it loads the drivers.
	glErr := gdk.DisplayGetDefault().PrepareGL()
	if os.Getenv(EnvGDKDisable) == GDKDisableGPU && glErr == nil {
		t.Fatalf("GL available with %s=%s", EnvGDKDisable, GDKDisableGPU)
	}
	note.Unbind()
	v.Unbind()
	pumpFor(30 * time.Millisecond)
}

// procStatusKB reads a "Name:  123 kB" line of /proc/self/status.
func procStatusKB(t *testing.T, name string) int {
	t.Helper()
	data, err := os.ReadFile("/proc/self/status")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(string(data), "\n") {
		if rest, ok := strings.CutPrefix(line, name); ok {
			kb, err := strconv.Atoi(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(rest), "kB")))
			if err != nil {
				t.Fatalf("%s %q: %v", name, rest, err)
			}
			return kb
		}
	}
	t.Fatalf("no %s in /proc/self/status", name)
	return 0
}
