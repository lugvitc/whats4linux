package backend

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/settings"
	"github.com/lugvitc/whats4linux/internal/voip"
)

// cameraTestList has ListCameras find these cameras.
func cameraTestList(t *testing.T, err error, list ...voip.Camera) {
	t.Helper()
	t.Setenv("W4L_CAMERA_DEVICE", "")
	prev := listCameras
	t.Cleanup(func() { listCameras = prev })
	listCameras = func(ctx context.Context) ([]voip.Camera, error) {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return slices.Clone(list), err
	}
}

func TestListCameras(t *testing.T) {
	b, _ := newTestBackend(t)
	ctx := context.Background()
	cameraTestList(t, nil, voip.Camera{ID: "/dev/a", Name: "One"}, voip.Camera{ID: "/dev/b", Name: "Two"})
	got, err := b.ListCameras(ctx)
	if want := []model.Camera{{ID: "/dev/a", Name: "One"}, {ID: "/dev/b", Name: "Two"}}; err != nil || !slices.Equal(got, want) {
		t.Fatalf("%v %v", got, err)
	}
	broken := errors.New("broken")
	cameraTestList(t, broken)
	if got, err := b.ListCameras(ctx); got != nil || !errors.Is(err, broken) {
		t.Fatalf("%v %v", got, err)
	}
	gone, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := b.ListCameras(gone); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := b.ListCameras(ctx); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	if err := b.SetCallCameraDevice(""); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	if err := b.SetCallPictures("", 9); !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
}

// The choice is saved beside the other settings, reaches the calls of this
// session and of the next one, and only a camera from the list is taken.
func TestSetCallCameraDevice(t *testing.T) {
	path := m6sTestSettings(t)
	cameraTestList(t, nil, voip.Camera{ID: "/dev/a"}, voip.Camera{ID: "/dev/b"})
	b, _ := newTestBackend(t)
	want := func(saved, used string) {
		t.Helper()
		if got := b.CallCamera(); got != saved {
			t.Fatalf("chosen %q, want %q", got, saved)
		}
		if got := b.vp().CameraDevice(); got != used {
			t.Fatalf("calls use %q, want %q", got, used)
		}
	}
	want("", "")
	if err := b.SetCallCameraDevice("/dev/b"); err != nil {
		t.Fatal(err)
	}
	want("/dev/b", "/dev/b")
	if raw := string(m6sTestFile(t, path)); !strings.Contains(raw, `"callCamera"`) {
		t.Fatalf("not saved: %s", raw)
	}
	for _, id := range []string{"/dev/c", "/etc/passwd", strings.Repeat("x", 1<<16)} {
		if err := b.SetCallCameraDevice(id); !errors.Is(err, model.ErrInvalid) {
			t.Fatalf("%.10q: %v", id, err)
		}
	}
	want("/dev/b", "/dev/b")

	// Saving the settings of the app keeps it.
	s, err := b.LoadSettings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := settings.Update(func(m map[string]any) {
		for k, v := range settingsToMap(m, s) {
			m[k] = v
		}
	}); err != nil {
		t.Fatal(err)
	}
	if err := settings.LoadSettings(); err != nil { // the next start of the app
		t.Fatal(err)
	}
	b, _ = newTestBackend(t)
	want("/dev/b", "/dev/b")

	// Unplugged: the choice stays for when it is back.
	cameraTestList(t, nil)
	want("/dev/b", "/dev/b")
	if err := b.SetCallCameraDevice(""); err != nil {
		t.Fatal(err)
	}
	want("", "")
	if raw := string(m6sTestFile(t, path)); strings.Contains(raw, "callCamera") {
		t.Fatalf("still saved: %s", raw)
	}
}

// While W4L_CAMERA_DEVICE names the camera there is no choice, and the one made
// before stays saved.
func TestSetCallCameraDeviceWithTheVariable(t *testing.T) {
	path := m6sTestSettings(t)
	cameraTestList(t, nil, voip.Camera{ID: "/dev/a"}, voip.Camera{ID: "/dev/b"})
	b, _ := newTestBackend(t)
	if err := b.SetCallCameraDevice("/dev/b"); err != nil {
		t.Fatal(err)
	}
	saved := string(m6sTestFile(t, path))
	t.Setenv("W4L_CAMERA_DEVICE", "/dev/a")
	for _, id := range []string{"/dev/a", "/dev/b", "/dev/c", ""} {
		if err := b.SetCallCameraDevice(id); !errors.Is(err, model.ErrNotAllowed) {
			t.Errorf("%q: %v", id, err)
		}
	}
	if raw := string(m6sTestFile(t, path)); raw != saved || b.CallCamera() != "/dev/b" || b.vp().CameraDevice() != "/dev/b" {
		t.Fatalf("saved %s, chosen %q, used %q", raw, b.CallCamera(), b.vp().CameraDevice())
	}
	t.Setenv("W4L_CAMERA_DEVICE", " ")
	if err := b.SetCallCameraDevice("/dev/a"); err != nil || b.CallCamera() != "/dev/a" {
		t.Fatalf("%v, chosen %q", err, b.CallCamera())
	}
}

func TestSetCallCameraDeviceFails(t *testing.T) {
	path := m6sTestSettings(t)
	b, _ := newTestBackend(t)
	broken := errors.New("broken")
	cameraTestList(t, broken)
	if err := b.SetCallCameraDevice("/dev/a"); !errors.Is(err, broken) {
		t.Fatal(err)
	}
	// A choice that cannot be saved is not used either.
	cameraTestList(t, nil, voip.Camera{ID: "/dev/a"})
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := b.SetCallCameraDevice("/dev/a"); err == nil || b.CallCamera() != "" || b.vp().CameraDevice() != "" {
		t.Fatalf("%v, chosen %q, used %q", err, b.CallCamera(), b.vp().CameraDevice())
	}
	// Something else under our key in a file edited by hand.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := settings.Update(func(m map[string]any) { m[keyCallCamera] = 7 }); err != nil {
		t.Fatal(err)
	}
	if got := b.CallCamera(); got != "" {
		t.Fatalf("%q", got)
	}
	// Before login there are no calls to tell; the choice is kept for them.
	b.cur().voip = nil
	if err := b.SetCallCameraDevice("/dev/a"); err != nil || b.CallCamera() != "/dev/a" {
		t.Fatalf("%v %q", err, b.CallCamera())
	}
}

func TestSetCallCameraDeviceConcurrently(t *testing.T) {
	m6sTestSettings(t)
	cameraTestList(t, nil, voip.Camera{ID: "/dev/a"}, voip.Camera{ID: "/dev/b"})
	b, _ := newTestBackend(t)
	var wg sync.WaitGroup
	for _, id := range []string{"/dev/a", "/dev/b", ""} {
		wg.Go(func() {
			for range 10 {
				if err := b.SetCallCameraDevice(id); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	if saved, used := b.CallCamera(), b.vp().CameraDevice(); saved != used {
		t.Fatalf("saved %q, used %q", saved, used)
	}
}

func TestSetCallPictures(t *testing.T) {
	b, _ := newTestBackend(t)
	if err := b.SetCallPictures("", 9); !errors.Is(err, model.ErrNotAllowed) {
		t.Fatalf("without a call: %v", err)
	}
	b.cur().voip = nil
	if err := b.SetCallPictures("", 9); !errors.Is(err, ErrNotReady) {
		t.Fatalf("without a call manager: %v", err)
	}
	if model.MaxCallPictures != voip.MaxPictures {
		t.Fatal("the user interface expects another number")
	}
}
