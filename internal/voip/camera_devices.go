package voip

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/lugvitc/whats4linux/internal/misc"
)

// Which cameras this computer has. Looking for them starts no stream, so no
// camera light goes on.

var errNoCamera = errors.New("no camera found")

// Camera is a camera of this computer.
type Camera struct {
	ID   string // still the same after a restart, where the system allows
	Name string
	node string // what ffmpeg opens
}

// ListCameras lists the cameras to choose from, the one used by default first.
// It is empty where ffmpeg cannot name them (macOS), and while CameraFixed.
func ListCameras(ctx context.Context) ([]Camera, error) {
	if CameraFixed() {
		return nil, ctx.Err()
	}
	return listCameras(ctx, runtime.GOOS)
}

func listCameras(ctx context.Context, goos string) (list []Camera, err error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	switch goos {
	case "linux":
		list = v4l2System.cameras()
	case "windows":
		list, err = dshowCameras(ctx)
	}
	return tellApart(list), err
}

// findCamera returns the camera with id, else the first one, else false.
func findCamera(list []Camera, id string) (Camera, bool) {
	if i := slices.IndexFunc(list, func(c Camera) bool { return c.ID == id }); i >= 0 {
		return list[i], true
	}
	if len(list) == 0 {
		return Camera{}, false
	}
	return list[0], true
}

// tellApart numbers cameras of the same name.
func tellApart(list []Camera) []Camera {
	seen := map[string]int{}
	for i, c := range list {
		if seen[c.Name]++; seen[c.Name] > 1 {
			list[i].Name = fmt.Sprintf("%s (%d)", c.Name, seen[c.Name])
		}
	}
	return list
}

// v4l2Caps is what a V4L2 node can do (V4L2_CAP_…).
type v4l2Caps uint32

const (
	v4l2VideoCapture       = 0x00000001
	v4l2VideoCaptureMplane = 0x00001000
	v4l2MemToMemMplane     = 0x00004000
	v4l2MemToMem           = 0x00008000
	v4l2DeviceCaps         = 0x80000000 // the node's own are given too
)

// nodeCaps picks the abilities of the node out of those of its whole driver.
func nodeCaps(driver, node uint32) v4l2Caps {
	if driver&v4l2DeviceCaps != 0 {
		return v4l2Caps(node)
	}
	return v4l2Caps(driver)
}

// captures is false for what takes pictures instead of giving them, for video
// codecs, which do both, and for the metadata that webcams have a node for.
func (c v4l2Caps) captures() bool {
	return c&(v4l2VideoCapture|v4l2VideoCaptureMplane) != 0 && c&(v4l2MemToMem|v4l2MemToMemMplane) == 0
}

// v4l2Dirs is where Linux shows its cameras, and how a node is asked what it
// can do. The tests have their own.
type v4l2Dirs struct {
	class, dev string
	caps       func(node string) (v4l2Caps, error)
}

var v4l2System = v4l2Dirs{class: "/sys/class/video4linux", dev: "/dev", caps: queryV4L2}

// cameras lists every camera once, by the first node that gives its pictures:
// one webcam has several nodes.
func (d v4l2Dirs) cameras() []Camera {
	var numbers []int
	entries, _ := os.ReadDir(d.class) // without V4L2 there is no camera
	for _, e := range entries {
		if n, err := strconv.Atoi(strings.TrimPrefix(e.Name(), "video")); err == nil {
			numbers = append(numbers, n)
		}
	}
	slices.Sort(numbers)
	var list []Camera
	links := d.links()
	seen := map[string]bool{}
	for _, n := range numbers {
		base := "video" + strconv.Itoa(n)
		info, node := filepath.Join(d.class, base), filepath.Join(d.dev, base)
		hardware, err := filepath.EvalSymlinks(filepath.Join(info, "device"))
		if err == nil && seen[hardware] || !d.isCamera(info, node) {
			continue
		}
		seen[hardware] = err == nil
		list = append(list, Camera{ID: cmp.Or(links[node], node), Name: cmp.Or(cameraName(info), base), node: node})
	}
	return list
}

// isCamera asks a node what it can do. If it does not answer, the first node
// of a piece of hardware counts as its camera.
func (d v4l2Dirs) isCamera(info, node string) bool {
	caps, err := d.caps(node)
	if err != nil {
		return readLine(filepath.Join(info, "index")) == "0"
	}
	return caps.captures()
}

// links returns the names of the nodes that do not depend on the order in
// which the cameras were found: by what they are, else by where they are.
func (d v4l2Dirs) links() map[string]string {
	out := map[string]string{}
	for _, kind := range []string{"by-path", "by-id"} {
		paths, _ := filepath.Glob(filepath.Join(d.dev, "v4l", kind, "*"))
		for _, path := range paths {
			if to, err := os.Readlink(path); err == nil {
				out[filepath.Join(filepath.Dir(path), to)] = path
			}
		}
	}
	return out
}

// cameraName reads the name of a camera. Webcams say "Model: Function", cut
// off after 31 letters, where the function is often the model again.
func cameraName(info string) string {
	name := readLine(filepath.Join(info, "name"))
	if model, function, ok := strings.Cut(name, ": "); ok && strings.HasPrefix(model, function) {
		return model
	}
	return name
}

// readLine returns the text of a small file, "" when there is none.
func readLine(path string) string {
	b, _ := os.ReadFile(path)
	return strings.TrimSpace(string(b))
}

// dshowCameras asks ffmpeg for the cameras of Windows.
func dshowCameras(ctx context.Context) ([]Camera, error) {
	// ffmpeg always fails on the dummy input after listing.
	out, err := misc.FFmpegCommand(ctx, "-hide_banner", "-list_devices", "true", "-f", "dshow", "-i", "dummy").CombinedOutput()
	if len(out) == 0 && err != nil {
		return nil, fmt.Errorf("list cameras: %w", err)
	}
	return parseDshowCameras(string(out)), nil
}

// parseDshowCameras returns the video devices in ffmpeg's DirectShow device
// list. The ID is the alternative name if there is one: that is unique and has
// no colon, which would end a device name in ffmpeg's input syntax. Real
// devices come before virtual cameras, which often register themselves first.
//
//	[dshow @ 0000] "HD Webcam" (video)
//	[dshow @ 0000]   Alternative name "@device_pnp_\\?\usb#vid_..."
//	[dshow @ 0000] "Microphone (HD Webcam)" (audio)
//
// FFmpeg before 5 prints "DirectShow video devices" and "DirectShow audio
// devices" as headings instead of the kind behind each name.
func parseDshowCameras(list string) []Camera {
	var cameras []Camera
	heading, inCamera := false, false
	for line := range strings.Lines(list) {
		_, text, ok := strings.Cut(line, "] ")
		if !ok {
			continue
		}
		text = strings.TrimSpace(text)
		if alt, ok := strings.CutPrefix(text, "Alternative name "); ok {
			if alt = strings.Trim(alt, `"`); inCamera && alt != "" {
				c := &cameras[len(cameras)-1]
				c.ID, c.node = alt, alt
			}
			inCamera = false
			continue
		}
		inCamera = false
		if strings.HasPrefix(text, "DirectShow ") {
			heading = strings.HasPrefix(text, "DirectShow video devices")
			continue
		}
		end := strings.LastIndexByte(text, '"')
		if !strings.HasPrefix(text, `"`) || end < 2 {
			continue
		}
		kind := strings.TrimSpace(text[end+1:])
		if inCamera = strings.Contains(kind, "video") || kind == "" && heading; inCamera {
			name := text[1:end]
			cameras = append(cameras, Camera{ID: name, Name: name, node: name})
		}
	}
	slices.SortStableFunc(cameras, func(a, b Camera) int { return cmp.Compare(virtual(a), virtual(b)) })
	return cameras
}

// virtual is 0 for a real DirectShow device, else 1.
func virtual(c Camera) int {
	if strings.HasPrefix(c.ID, "@device_pnp_") {
		return 0
	}
	return 1
}
