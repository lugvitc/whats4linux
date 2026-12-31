package voip

import (
	"context"
	"errors"
	"os"
	"testing"

	meowcaller "github.com/purpshell/meowcaller"
)

// errRealDevice is what a test gets that forgot to replace a device.
var errRealDevice = errors.New("tests must not open a real camera, microphone or speaker")

// TestMain takes the real devices away before any test runs: a test run must
// never switch on the camera or listen through the microphone of the machine
// it runs on.
func TestMain(m *testing.M) {
	openCameraFn = func(context.Context, string) (cameraCapture, error) { return nil, errRealDevice }
	openMicFn = func(string) (meowcaller.AudioSource, error) { return nil, errRealDevice }
	openSpeakerFn = func(string) (meowcaller.AudioSink, error) { return nil, errRealDevice }
	v4l2System = v4l2Dirs{class: "/nonexistent", dev: "/nonexistent", caps: func(string) (v4l2Caps, error) { return 0, errRealDevice }}
	chooseScreenFn = func(context.Context, bool) (screenSource, error) { return nil, errRealDevice }
	_ = os.Setenv("W4L_CAMERA_DEVICE", "/nonexistent")
	os.Exit(m.Run())
}
