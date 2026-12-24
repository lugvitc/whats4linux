package voip

import (
	"bytes"
	"context"
	"errors"
	"io"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	meowcaller "github.com/purpshell/meowcaller"

	"github.com/lugvitc/whats4linux/internal/misc"
)

func annexBNAUL(nalType byte, payload ...byte) []byte {
	out := []byte{0, 0, 0, 1, nalType}
	return append(out, payload...)
}

func TestAnnexBReaderSplitsAccessUnits(t *testing.T) {
	frame1 := append(annexBNAUL(0x09, 0x10), annexBNAUL(0x67, 0x64, 0x00)...)
	frame1 = append(frame1, annexBNAUL(0x68, 0xee)...)
	frame1 = append(frame1, annexBNAUL(0x65, 1, 2, 3)...)
	frame2 := append(annexBNAUL(0x09, 0x10), annexBNAUL(0x41, 4, 5)...)
	frame3 := append(annexBNAUL(0x09, 0x10), annexBNAUL(0x41, 6)...)
	stream := append(append(append([]byte(nil), frame1...), frame2...), frame3...)

	// One-byte reads catch start codes split across Fill boundaries.
	p := &annexBReader{r: iotest.OneByteReader(bytes.NewReader(stream))}
	var got [][]byte
	for {
		au, err := p.nextAU()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, au)
	}
	if len(got) != 3 {
		t.Fatalf("access units %d, want 3", len(got))
	}
	// Every AU must carry its AUD, SPS/PPS (when present) and slice NAL.
	for i, want := range [][][]byte{
		{annexBNAUL(0x09, 0x10), annexBNAUL(0x67, 0x64, 0x00), annexBNAUL(0x68, 0xee), annexBNAUL(0x65, 1, 2, 3)},
		{annexBNAUL(0x09, 0x10), annexBNAUL(0x41, 4, 5)},
		{annexBNAUL(0x09, 0x10), annexBNAUL(0x41, 6)},
	} {
		for _, nal := range want {
			if !bytes.Contains(got[i], nal) {
				t.Fatalf("AU %d missing NAL %x: %x", i, nal, got[i])
			}
		}
	}
	if bytes.Contains(got[0], []byte{0x41}) || bytes.Contains(got[1], []byte{0x65}) {
		t.Fatalf("access units mixed frames: %x / %x", got[0], got[1])
	}
}

func TestAnnexBReaderThreeByteStartCodes(t *testing.T) {
	stream := []byte{
		0, 0, 1, 0x09, 0x10,
		0, 0, 1, 0x67, 0x42,
		0, 0, 1, 0x65, 0xaa,
		0, 0, 1, 0x09, 0x10,
		0, 0, 1, 0x41, 0xbb,
	}
	p := &annexBReader{r: bytes.NewReader(stream)}
	au1, err := p.nextAU()
	if err != nil {
		t.Fatal(err)
	}
	au2, err := p.nextAU()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(au1, []byte{0x65, 0xaa}) || bytes.Contains(au1, []byte{0x41, 0xbb}) {
		t.Fatalf("AU1 = %x", au1)
	}
	if !bytes.Contains(au2, []byte{0x41, 0xbb}) {
		t.Fatalf("AU2 = %x", au2)
	}
}

// syntheticCamera stands in for the camera: ffmpeg's test picture in real
// time, as a device would deliver it.
var syntheticCamera = []string{"-re", "-f", "lavfi", "-i", "testsrc2=size=1280x720:rate=30"}

func startSyntheticCamera(t *testing.T, ctx context.Context, input []string) *ffmpegCamera {
	t.Helper()
	encoder, err := misc.H264Encoder(ctx)
	if err != nil {
		t.Skipf("no H.264 encoder: %v", err)
	}
	cam, err := startCapture(ctx, input, encoder)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cam.Close() })
	return cam.(*ffmpegCamera)
}

func nextUnit(t *testing.T, cam cameraCapture) []byte {
	t.Helper()
	select {
	case au, ok := <-cam.Frames():
		if !ok {
			t.Fatalf("camera ended: %v", cam.Err())
		}
		return au
	case <-time.After(10 * time.Second):
		t.Fatal("no access unit from the encoder")
	}
	return nil
}

// The encoder gives what meowcaller needs: one picture per access unit, a
// keyframe with parameter sets first and then every second. That is why a
// receiver asking for a keyframe needs no answer of its own.
func TestCaptureEncodesForTheCall(t *testing.T) {
	cam := startSyntheticCamera(t, context.Background(), syntheticCamera)
	var c frameCollector
	r := newVideoReceiver(c.add, func() { t.Error("trouble") })
	defer r.Close()
	const n = 2*cameraFPS + 2
	for i := range n {
		au := nextUnit(t, cam)
		if key := classifyUnit(au) == unitKey; key != (i%cameraFPS == 0) {
			t.Fatalf("access unit %d: keyframe %v", i, key)
		}
		if i%cameraFPS == 0 && (!bytes.Contains(au, []byte{0, 0, 0, 1, 0x67}) || !bytes.Contains(au, []byte{0, 0, 0, 1, 0x68})) {
			t.Fatalf("keyframe %d without parameter sets", i)
		}
		if err := r.WriteVideo(au); err != nil {
			t.Fatal(err)
		}
	}
	voipTestWait(t, "pictures", func() bool { return len(c.all()) == n })
	// 16:9 inside our 4:3 picture.
	if f := c.all()[0]; f.Width != cameraWidth || f.Height != cameraHeight {
		t.Fatalf("encoded %dx%d", f.Width, f.Height)
	}
}

// Closing the capture, or ending its context, ends ffmpeg: only then is the
// device free and its light out. A reader that is not reading must not matter.
func TestCaptureStops(t *testing.T) {
	for _, how := range []string{"close", "context"} {
		ctx, cancel := context.WithCancel(context.Background())
		cam := startSyntheticCamera(t, ctx, syntheticCamera)
		nextUnit(t, cam)
		time.Sleep(200 * time.Millisecond) // nobody reads now
		began := time.Now()
		if how == "context" {
			cancel()
		}
		_ = cam.Close()
		if d := time.Since(began); d > 5*time.Second {
			t.Fatalf("%s took %v", how, d)
		}
		if cam.cmd.ProcessState == nil {
			t.Fatalf("%s: ffmpeg still runs", how)
		}
		_ = cam.Close() // twice is fine
		cancel()
	}
}

func TestCaptureReportsWhyItEnded(t *testing.T) {
	drain := func(cam cameraCapture) {
		for range cam.Frames() {
		}
	}
	cam := startSyntheticCamera(t, context.Background(), []string{"-f", "lavfi", "-i", "nosuchsource"})
	drain(cam)
	if err := cam.Err(); err == nil || strings.Contains(err.Error(), "nosuchsource") || strings.Contains(err.Error(), "\n") {
		t.Fatalf("a broken device: %v", err)
	}
	cam = startSyntheticCamera(t, context.Background(), []string{"-f", "lavfi", "-i", "testsrc2=size=320x240:rate=30:duration=0.5"})
	drain(cam)
	if err := cam.Err(); err != nil {
		t.Fatalf("a stream that just ends: %v", err)
	}
	t.Setenv("PATH", t.TempDir())
	if _, err := startCapture(context.Background(), syntheticCamera, "libx264"); err == nil {
		t.Fatal("started without ffmpeg")
	}
}

// The whole way with the real encoder: the button on, pictures to the peer,
// the button off, ffmpeg gone.
func TestCameraEncoderInCall(t *testing.T) {
	s := voipTestInstall(t)
	cams := make(chan *ffmpegCamera, 1)
	s.openCamera = func(ctx context.Context) (cameraCapture, error) {
		cam := startSyntheticCamera(t, ctx, syntheticCamera)
		cams <- cam
		return cam, nil
	}
	m, call := cameraTestCall(t, s, "incoming", false)
	if err := m.Answer(); err != nil {
		t.Fatal(err)
	}
	m.mediaFlows(call)
	m.onVideoState(call, meowcaller.VideoState{Raw: 1, Active: true}) // a video call by now
	wantResult(t, "on", setCamera(m, true), nil)
	wantCamera(t, m, true, false)
	voipTestWait(t, "pictures", func() bool { s.mu.Lock(); defer s.mu.Unlock(); return len(s.sent) > 5 })
	wantResult(t, "off", setCamera(m, false), nil)
	if cam := <-cams; cam.cmd.ProcessState == nil {
		t.Fatal("ffmpeg still runs after off")
	}
	wantCamera(t, m, false, false)
	s.mu.Lock()
	defer s.mu.Unlock()
	if classifyUnit(s.sent[0]) != unitKey {
		t.Fatal("the first picture is no keyframe")
	}
}

func TestCameraFFmpegArgs(t *testing.T) {
	input := []string{"-f", "x", "-i", "y"}
	x264 := strings.Join(cameraFFmpegArgs(input, "libx264"), " ")
	for _, want := range []string{"-f x -i y", "-c:v libx264", "-tune zerolatency", "aud=1", "repeat-headers=1", "bframes=0", "-f h264 pipe:1"} {
		if !strings.Contains(x264, want) {
			t.Errorf("libx264: %q missing in %s", want, x264)
		}
	}
	// Fedora's ffmpeg: no private x264 options, and delimiters from a filter.
	open := strings.Join(cameraFFmpegArgs(input, "libopenh264"), " ")
	if strings.Contains(open, "x264") || strings.Contains(open, "-tune") || strings.Contains(open, "-preset") ||
		!strings.Contains(open, "-c:v libopenh264") || !strings.Contains(open, "-bsf:v h264_metadata=aud=insert") || !strings.Contains(open, "-g 15") {
		t.Errorf("libopenh264: %s", open)
	}
}

func TestCameraInput(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the device lists of other systems need their ffmpeg inputs")
	}
	t.Setenv(cameraDeviceEnv, " /dev/video-test ")
	in, err := cameraInput(context.Background())
	if want := "-f v4l2 -video_size 640x480 -i /dev/video-test"; err != nil || strings.Join(in, " ") != want {
		t.Fatalf("%v %v", in, err)
	}
	t.Setenv(cameraDeviceEnv, "")
	if dev := linuxCameraDevice(); !strings.HasPrefix(dev, "/dev/video") {
		t.Fatalf("device %q", dev)
	}
}

func TestParseDshowCameras(t *testing.T) {
	const usb = `@device_pnp_\\?\usb#vid_04f2&pid_b5e1&mi_00#6&2a#{65e8773d-8f56-11d0-a3b9-00a0c9223196}\global`
	for name, tc := range map[string]struct {
		list string
		all  []string
		pick string
	}{
		"ffmpeg 7": {`[in#0 @ 000001d0] "OBS Virtual Camera" (none)
[in#0 @ 000001d0]   Alternative name "@device_sw_{860BB310}\{A3FCE0F5}"
[in#0 @ 000001d0] "HD Webcam: front" (video)
[in#0 @ 000001d0]   Alternative name "` + usb + `"
[in#0 @ 000001d0] "Mikrofon (HD Webcam)" (audio)
[in#0 @ 000001d0]   Alternative name "@device_cm_{33D9A762}\wave_{1}"
[in#0 @ 000001d0] Error opening input: Immediate exit requested
Error opening input file dummy.
`, []string{usb}, usb},
		"virtual camera first": {`[dshow @ 0001] "OBS Virtual Camera" (video)
[dshow @ 0001]   Alternative name "@device_sw_{860BB310}\{A3FCE0F5}"
[dshow @ 0001] "Capture Box" (audio, video)
[dshow @ 0001]   Alternative name "` + usb + `"
dummy: Immediate exit requested
`, []string{`@device_sw_{860BB310}\{A3FCE0F5}`, usb}, usb},
		"ffmpeg 4, with headings": {"[dshow @ 0001] DirectShow video devices (some may be both video and audio devices)\r\n" +
			"[dshow @ 0001]  \"Integrated \"Best\" Camera\"\r\n" +
			"[dshow @ 0001]     Alternative name \"" + usb + "\"\r\n" +
			"[dshow @ 0001]  \"No other name\"\r\n" +
			"[dshow @ 0001] DirectShow audio devices\r\n" +
			"[dshow @ 0001]  \"Microphone\"\r\n" +
			"[dshow @ 0001]     Alternative name \"@device_cm_1\"\r\n", []string{usb, "No other name"}, usb},
		"only a virtual camera": {`[dshow @ 0001] "OBS Virtual Camera" (video)`, []string{"OBS Virtual Camera"}, "OBS Virtual Camera"},
		"no camera":             {`[dshow @ 0001] "Microphone" (audio)`, nil, ""},
		"none at all":           {"[dshow @ 0001] Could not enumerate video devices (or none found).\n", nil, ""},
		"garbage":               {"\"\n] \n[x] \"\n[x] \"\"\n[x] Alternative name \"a\"\n[x] \" (video)\n", nil, ""},
		"empty":                 {"", nil, ""},
	} {
		if got := parseDshowCameras(tc.list); !slices.Equal(got, tc.all) {
			t.Errorf("%s: %q, want %q", name, got, tc.all)
		}
		if got := pickDshowCamera(tc.list); got != tc.pick {
			t.Errorf("%s: picked %q, want %q", name, got, tc.pick)
		}
	}
}

// The log gets one line of ffmpeg's error output, without a device name that
// may be somebody's.
func TestCameraProblem(t *testing.T) {
	for _, tc := range []struct{ stderr, device, want string }{
		{"[v4l2] Cannot open video device /dev/video0: Device or resource busy\nError opening input /dev/video0: busy\n\n", "/dev/video0", "Error opening input /dev/video0: busy"},
		{"Could not find video device with name [Anna's iPhone Camera]\n", "video=Anna's iPhone Camera", "Could not find video device with name [<camera>]"},
		{"Error opening input file video=Anna's iPhone Camera.", "video=Anna's iPhone Camera", "Error opening input file <camera>."},
		{"", "x", ""},
	} {
		if got := cameraProblem(tc.stderr, []string{"-i", tc.device}); got != tc.want {
			t.Errorf("%q, want %q", got, tc.want)
		}
	}
	if got := cameraProblem("a\nb", nil); got != "b" {
		t.Errorf("%q", got)
	}
}

func TestBoundedBuffer(t *testing.T) {
	b := &boundedBuffer{max: 5}
	for _, tc := range []struct{ in, want string }{{"ab", "ab"}, {"cde", "abcde"}, {"f", "bcdef"}, {"0123456789", "56789"}, {"", "56789"}, {"xyz", "89xyz"}} {
		if n, err := b.Write([]byte(tc.in)); n != len(tc.in) || err != nil {
			t.Fatalf("write %q: %d %v", tc.in, n, err)
		}
		if b.String() != tc.want {
			t.Fatalf("after %q: %q, want %q", tc.in, b.String(), tc.want)
		}
	}
}
