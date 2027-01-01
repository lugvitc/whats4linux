package voip

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// v4l2TestNode is one /dev/videoN of a made-up system.
type v4l2TestNode struct {
	node   string // "video0"
	name   string // "" leaves the file out
	index  string // "" leaves the file out
	device string // the piece of hardware it belongs to, "" for none
	byID   string // its links in /dev/v4l, "" for none
	byPath string
	caps   v4l2Caps
	err    error // the node cannot be asked
}

const (
	testCapture = v4l2Caps(v4l2VideoCapture)
	testMeta    = v4l2Caps(0x00800000) // V4L2_CAP_META_CAPTURE
)

// v4l2TestInstall builds nodes in a temporary folder and returns how often a
// node was asked.
func v4l2TestInstall(t *testing.T, nodes ...v4l2TestNode) (root string, asked *[]string) {
	t.Helper()
	root = t.TempDir()
	class, dev := filepath.Join(root, "class"), filepath.Join(root, "dev")
	write := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	link := func(to, path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(to, path); err != nil {
			t.Fatal(err)
		}
	}
	byNode := map[string]v4l2TestNode{}
	for _, n := range nodes {
		path := filepath.Join(dev, n.node)
		byNode[path] = n
		write(path, "")
		if err := os.MkdirAll(filepath.Join(class, n.node), 0o755); err != nil {
			t.Fatal(err)
		}
		if n.name != "" {
			write(filepath.Join(class, n.node, "name"), n.name+"\n")
		}
		if n.index != "" {
			write(filepath.Join(class, n.node, "index"), n.index+"\n")
		}
		if n.device != "" {
			hardware := filepath.Join(root, "devices", n.device)
			if err := os.MkdirAll(hardware, 0o755); err != nil {
				t.Fatal(err)
			}
			link(hardware, filepath.Join(class, n.node, "device"))
		}
		if n.byID != "" {
			link("../../"+n.node, filepath.Join(dev, "v4l/by-id", n.byID))
		}
		if n.byPath != "" {
			link("../../"+n.node, filepath.Join(dev, "v4l/by-path", n.byPath))
		}
	}
	prev := v4l2System
	t.Cleanup(func() { v4l2System = prev })
	asked = new([]string)
	v4l2System = v4l2Dirs{class: class, dev: dev, caps: func(node string) (v4l2Caps, error) {
		*asked = append(*asked, filepath.Base(node))
		return byNode[node].caps, byNode[node].err
	}}
	return root, asked
}

func onLinux(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("cameras are listed another way here")
	}
	t.Setenv(cameraDeviceEnv, "")
}

// Every camera is listed once, under a name people know and an ID that stays
// the same when the numbers of the nodes change.
func TestListCameras(t *testing.T) {
	onLinux(t)
	root, _ := v4l2TestInstall(t,
		v4l2TestNode{node: "video10", name: "Desk Camera", index: "0", device: "usb2", byID: "usb-desk-index0", byPath: "pci-2-index0", caps: testCapture},
		v4l2TestNode{node: "video0", name: "USB2.0 HD UVC WebCam: USB2.0 HD", index: "0", device: "usb1", byPath: "pci-1-index0", caps: testCapture},
		v4l2TestNode{node: "video1", name: "USB2.0 HD UVC WebCam: USB2.0 HD", index: "1", device: "usb1", byPath: "pci-1-index1", caps: testMeta},
		v4l2TestNode{node: "video2", name: "USB2.0 HD UVC WebCam: IR Camera", index: "0", device: "usb1ir", caps: testCapture},
		v4l2TestNode{node: "video11", name: "Desk Camera", index: "1", device: "usb2", byID: "usb-desk-index1", caps: testCapture}, // its second stream
		v4l2TestNode{node: "video12", name: "Codec", index: "0", caps: testCapture | v4l2MemToMem},
		v4l2TestNode{node: "video13", name: "Screen out", index: "0", caps: 2},
		v4l2TestNode{node: "video14", index: "0", caps: v4l2Caps(v4l2VideoCaptureMplane)},
	)
	list, err := ListCameras(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, c := range list {
		got = append(got, strings.TrimPrefix(c.ID, root)+" "+c.Name+" "+filepath.Base(c.node))
	}
	want := []string{
		"/dev/v4l/by-path/pci-1-index0 USB2.0 HD UVC WebCam video0",
		"/dev/video2 USB2.0 HD UVC WebCam: IR Camera video2",
		"/dev/v4l/by-id/usb-desk-index0 Desk Camera video10",
		"/dev/video14 video14 video14",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestListCamerasEdges(t *testing.T) {
	onLinux(t)
	v4l2TestInstall(t)
	if list, err := ListCameras(context.Background()); len(list) != 0 || err != nil {
		t.Fatalf("without a camera: %v %v", list, err)
	}
	v4l2System.class = "/nonexistent"
	if list, err := ListCameras(context.Background()); len(list) != 0 || err != nil {
		t.Fatalf("without V4L2: %v %v", list, err)
	}

	// Cameras of the same kind can be told apart. A node that cannot be asked
	// is taken for a camera if it is the first of its device.
	v4l2TestInstall(t,
		v4l2TestNode{node: "video0", name: "Cam", index: "0", device: "a", err: os.ErrPermission},
		v4l2TestNode{node: "video1", name: "Cam", index: "1", device: "a", err: os.ErrPermission},
		v4l2TestNode{node: "video2", name: "Cam", index: "0", device: "b", caps: testCapture},
		v4l2TestNode{node: "video3", name: "Cam", device: "c", err: os.ErrPermission},
		v4l2TestNode{node: "video4", name: "Cam", caps: testCapture}, // no known device: each its own
		v4l2TestNode{node: "video5", name: "Loop", caps: testCapture},
		v4l2TestNode{node: "videos", name: "no number", index: "0", caps: testCapture},
	)
	list, err := ListCameras(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, c := range list {
		names = append(names, c.Name)
	}
	if want := []string{"Cam", "Cam (2)", "Cam (3)", "Loop"}; !slices.Equal(names, want) {
		t.Fatalf("%q, want %q", names, want)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ListCameras(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
}

// The chosen camera is used; the variable wins, and without the chosen one
// the first is used.
func TestCameraInput(t *testing.T) {
	onLinux(t)
	root, asked := v4l2TestInstall(t,
		v4l2TestNode{node: "video0", name: "One", index: "0", device: "a", byID: "one", caps: testCapture},
		v4l2TestNode{node: "video2", name: "Two", index: "0", device: "b", byID: "two", caps: testCapture},
	)
	use := func(what, id, want string) {
		t.Helper()
		in, err := cameraInput(context.Background(), id)
		if want = "-f v4l2 -video_size 640x480 -i " + want; err != nil || strings.Join(in, " ") != want {
			t.Fatalf("%s: %v %v, want %s", what, in, err, want)
		}
	}
	use("nothing chosen", "", root+"/dev/video0")
	use("the second", root+"/dev/v4l/by-id/two", root+"/dev/video2")
	use("unplugged", root+"/dev/v4l/by-id/three", root+"/dev/video0")
	*asked = nil
	t.Setenv(cameraDeviceEnv, " /dev/video-test ")
	use("the variable", root+"/dev/v4l/by-id/two", "/dev/video-test")
	if len(*asked) != 0 {
		t.Fatalf("asked %v for nothing", *asked)
	}
	t.Setenv(cameraDeviceEnv, "")
	v4l2TestInstall(t)
	use("no camera", "", "/dev/video0") // ffmpeg says what is wrong
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := cameraInput(ctx, ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
}

// While the variable names the camera there is none to choose from.
func TestListCamerasWithTheVariable(t *testing.T) {
	onLinux(t)
	_, asked := v4l2TestInstall(t,
		v4l2TestNode{node: "video0", name: "One", index: "0", device: "usb1", caps: testCapture},
		v4l2TestNode{node: "video2", name: "Two", index: "0", device: "usb2", caps: testCapture})
	for value, fixed := range map[string]bool{"": false, " \t": false, "/dev/video2": true, " /nonexistent ": true} {
		t.Setenv(cameraDeviceEnv, value)
		*asked = nil
		list, err := ListCameras(context.Background())
		if err != nil || CameraFixed() != fixed || (len(list) == 0) != fixed || (len(*asked) == 0) != fixed {
			t.Errorf("%q: %v, %v, fixed %v, asked %v", value, list, err, CameraFixed(), *asked)
		}
	}
}

// What a node can do is asked of the node itself. Something else than a video
// node answers with an error and is not touched any further.
func TestQueryV4L2(t *testing.T) {
	file := filepath.Join(t.TempDir(), "video0")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{file, filepath.Join(t.TempDir(), "gone")} {
		if caps, err := queryV4L2(path); err == nil || caps != 0 {
			t.Errorf("%s: %x %v", filepath.Base(path), caps, err)
		}
	}
}

func TestV4L2Caps(t *testing.T) {
	const perNode = v4l2DeviceCaps
	for _, tc := range []struct {
		name         string
		driver, node uint32
		captures     bool
	}{
		{"old driver", v4l2VideoCapture, 0, true},
		{"old driver, output", 2, 0, false},
		{"camera", perNode | v4l2VideoCapture | 0x00800000, v4l2VideoCapture, true},
		{"its metadata", perNode | v4l2VideoCapture | 0x00800000, 0x00800000, false},
		{"several planes", perNode | v4l2VideoCaptureMplane, v4l2VideoCaptureMplane, true},
		{"codec", perNode | v4l2VideoCapture | v4l2MemToMem, v4l2VideoCapture | v4l2MemToMem, false},
		{"codec, several planes", perNode, v4l2VideoCaptureMplane | v4l2MemToMemMplane, false},
		{"nothing", 0, 0, false},
	} {
		if got := nodeCaps(tc.driver, tc.node).captures(); got != tc.captures {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
}

func TestParseDshowCameras(t *testing.T) {
	const usb = `@device_pnp_\\?\usb#vid_04f2&pid_b5e1&mi_00#6&2a#{65e8773d-8f56-11d0-a3b9-00a0c9223196}\global`
	const obs = `@device_sw_{860BB310}\{A3FCE0F5}`
	cam := func(id, name string) Camera { return Camera{ID: id, Name: name, node: id} }
	for name, tc := range map[string]struct {
		list string
		want []Camera
	}{
		"ffmpeg 7": {`[in#0 @ 000001d0] "OBS Virtual Camera" (none)
[in#0 @ 000001d0]   Alternative name "@device_sw_{860BB310}\{A3FCE0F5}"
[in#0 @ 000001d0] "HD Webcam: front" (video)
[in#0 @ 000001d0]   Alternative name "` + usb + `"
[in#0 @ 000001d0] "Mikrofon (HD Webcam)" (audio)
[in#0 @ 000001d0]   Alternative name "@device_cm_{33D9A762}\wave_{1}"
[in#0 @ 000001d0] Error opening input: Immediate exit requested
Error opening input file dummy.
`, []Camera{cam(usb, "HD Webcam: front")}},
		"virtual camera first": {`[dshow @ 0001] "OBS Virtual Camera" (video)
[dshow @ 0001]   Alternative name "@device_sw_{860BB310}\{A3FCE0F5}"
[dshow @ 0001] "Capture Box" (audio, video)
[dshow @ 0001]   Alternative name "` + usb + `"
dummy: Immediate exit requested
`, []Camera{cam(usb, "Capture Box"), cam(obs, "OBS Virtual Camera")}},
		"ffmpeg 4, with headings": {"[dshow @ 0001] DirectShow video devices (some may be both video and audio devices)\r\n" +
			"[dshow @ 0001]  \"Integrated \"Best\" Camera\"\r\n" +
			"[dshow @ 0001]     Alternative name \"" + usb + "\"\r\n" +
			"[dshow @ 0001]  \"No other name\"\r\n" +
			"[dshow @ 0001] DirectShow audio devices\r\n" +
			"[dshow @ 0001]  \"Microphone\"\r\n" +
			"[dshow @ 0001]     Alternative name \"@device_cm_1\"\r\n", []Camera{cam(usb, `Integrated "Best" Camera`), cam("No other name", "No other name")}},
		"only a virtual camera": {`[dshow @ 0001] "OBS Virtual Camera" (video)`, []Camera{cam("OBS Virtual Camera", "OBS Virtual Camera")}},
		"no camera":             {`[dshow @ 0001] "Microphone" (audio)`, nil},
		"none at all":           {"[dshow @ 0001] Could not enumerate video devices (or none found).\n", nil},
		"garbage":               {"\"\n] \n[x] \"\n[x] \"\"\n[x] Alternative name \"a\"\n[x] \" (video)\n", nil},
		"empty":                 {"", nil},
	} {
		if got := parseDshowCameras(tc.list); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}

// fakeFFmpeg puts a script in the place of ffmpeg.
func fakeFFmpeg(t *testing.T, script string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ffmpeg"), []byte("#!/bin/sh\n"+script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
}

// The other systems, as far as they can be tried here: Windows asks ffmpeg
// for the list, macOS has none.
func TestCamerasOfOtherSystems(t *testing.T) {
	ctx := context.Background()
	t.Setenv(cameraDeviceEnv, "")
	args := func(goos, id string) string {
		t.Helper()
		in, err := cameraInputOn(ctx, goos, id)
		if err != nil {
			t.Fatal(err)
		}
		return in[1] + " " + in[len(in)-1]
	}
	fakeFFmpeg(t, `[ "$*" = "-hide_banner -list_devices true -f dshow -i dummy" ] || exit 2
echo '[dshow @ 1] "Cam" (video)
[dshow @ 1]   Alternative name "@device_pnp_1"
[dshow @ 1] "Cam" (video)
[dshow @ 1]   Alternative name "@device_pnp_2"' >&2
exit 1
`)
	list, err := listCameras(ctx, "windows")
	want := []Camera{{"@device_pnp_1", "Cam", "@device_pnp_1"}, {"@device_pnp_2", "Cam (2)", "@device_pnp_2"}}
	if err != nil || !slices.Equal(list, want) {
		t.Fatalf("%v %v", list, err)
	}
	for id, want := range map[string]string{"": "1", "@device_pnp_2": "2", "gone": "1"} {
		if got := args("windows", id); got != "dshow video=@device_pnp_"+want {
			t.Errorf("%q: %s", id, got)
		}
	}
	fakeFFmpeg(t, "echo nothing; exit 1\n")
	if _, err := cameraInputOn(ctx, "windows", ""); !errors.Is(err, errNoCamera) {
		t.Fatalf("no camera: %v", err)
	}
	fakeFFmpeg(t, "exit 1\n")
	if list, err := listCameras(ctx, "windows"); list != nil || err == nil {
		t.Fatalf("no list: %v %v", list, err)
	}
	if _, err := cameraInputOn(ctx, "windows", ""); err == nil || errors.Is(err, errNoCamera) {
		t.Fatalf("no list: %v", err)
	}
	if list, err := listCameras(ctx, "darwin"); len(list) != 0 || err != nil {
		t.Fatalf("%v %v", list, err)
	}
	if got := args("darwin", "x"); got != "avfoundation default:none" {
		t.Error(got)
	}
	if _, err := cameraInputOn(ctx, "plan9", ""); err == nil {
		t.Error("a camera on plan9")
	}
}
