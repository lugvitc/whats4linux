package voip

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"runtime"
	"strings"

	"github.com/lugvitc/whats4linux/internal/misc"
)

// cameraDeviceEnv names the camera to use instead of the default one: a
// device path on Linux, a device name of FFmpeg's avfoundation or dshow
// input elsewhere.
const cameraDeviceEnv = "W4L_CAMERA_DEVICE"

func cameraFromEnv() string { return strings.TrimSpace(os.Getenv(cameraDeviceEnv)) }

// CameraFixed reports whether that variable names the camera, so that there is
// none to choose.
func CameraFixed() bool { return cameraFromEnv() != "" }

// cameraInput builds the ffmpeg input arguments that read the camera with id,
// the first one if that is not there. It does not open the camera.
func cameraInput(ctx context.Context, id string) ([]string, error) {
	return cameraInputOn(ctx, runtime.GOOS, id)
}

func cameraInputOn(ctx context.Context, goos, id string) ([]string, error) {
	device := cameraFromEnv()
	if device == "" {
		list, err := listCameras(ctx, goos)
		if err != nil {
			return nil, err
		}
		cam, _ := findCamera(list, id)
		device = cam.node
	}
	size := fmt.Sprintf("%dx%d", cameraWidth, cameraHeight)
	switch goos {
	case "linux":
		// Without any, ffmpeg says what is wrong.
		return []string{"-f", "v4l2", "-video_size", size, "-i", cmp.Or(device, "/dev/video0")}, nil
	case "darwin":
		// Cameras commonly offer exactly 30 fps and refuse to open with a
		// rate they do not list; the encoder drops to cameraFPS.
		return []string{"-f", "avfoundation", "-framerate", "30", "-video_size", size, "-i", cmp.Or(device, "default") + ":none"}, nil
	case "windows":
		if device == "" { // DirectShow has no name for "the default camera"
			return nil, errNoCamera
		}
		return []string{"-f", "dshow", "-video_size", size, "-i", "video=" + device}, nil
	default:
		return nil, fmt.Errorf("camera capture is not supported on %s", goos)
	}
}

// cameraProblem reduces ffmpeg's error output to its last line for the log.
// Apart from a device path, the name of a device is left out: it can hold
// the name of its owner ("Anna's iPhone Camera").
func cameraProblem(stderr string, input []string) string {
	last := ""
	for line := range strings.Lines(stderr) {
		if line = strings.TrimSpace(line); line != "" {
			last = line
		}
	}
	if len(input) > 0 {
		device := input[len(input)-1]
		if !strings.HasPrefix(device, "/dev/") {
			last = strings.ReplaceAll(last, device, "<camera>")
			if _, name, ok := strings.Cut(device, "="); ok && name != "" {
				last = strings.ReplaceAll(last, name, "<camera>")
			}
		}
	}
	return last
}

// CapturePhoto opens the default camera for one frame only. Nothing is
// written to disk. The profile editor previews the picture before saving.
func CapturePhoto(ctx context.Context) ([]byte, error) {
	args, err := cameraInput(ctx, "")
	if err != nil {
		return nil, err
	}
	args = append(args, "-frames:v", "1", "-an", "-f", "image2pipe", "-c:v", "mjpeg", "-q:v", "2", "pipe:1")
	return misc.FFmpegCommand(ctx, args...).Output()
}
