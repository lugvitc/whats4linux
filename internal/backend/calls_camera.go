package backend

import (
	"context"
	"fmt"
	"slices"
	"sync"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/settings"
	"github.com/lugvitc/whats4linux/internal/voip"
)

var (
	_ model.CameraService       = (*Backend)(nil)
	_ model.CallPicturesService = (*Backend)(nil)
	_ model.CallOwnVideoService = (*Backend)(nil)
)

// keyCallCamera is the app_settings.json key of the chosen camera.
const keyCallCamera = "callCamera"

// listCameras is a variable for the tests.
var listCameras = voip.ListCameras

// cameraMu keeps the saved camera and the one calls use the same.
var cameraMu sync.Mutex

// ListCameras lists the cameras of this computer, the default one first,
// without turning any on. Works before login. Performs device I/O; never call
// it on the GTK main thread.
func (b *Backend) ListCameras(ctx context.Context) ([]model.Camera, error) {
	ctx, done, opErr := b.op(ctx)
	if opErr != nil {
		return nil, opErr
	}
	defer done()
	list, err := listCameras(ctx)
	if err != nil {
		return nil, fmt.Errorf("backend: %w", err)
	}
	out := make([]model.Camera, 0, len(list))
	for _, c := range list {
		out = append(out, model.Camera{ID: c.ID, Name: c.Name})
	}
	return out, nil
}

// CallCamera is the ID of the chosen camera, "" for the first one. It may not
// be plugged in: then calls use the first one too. Only reads memory.
func (b *Backend) CallCamera() string {
	id, _ := settings.Snapshot()[keyCallCamera].(string)
	return id
}

// CallOwnVideo returns the newest picture of our own camera and its number, 0
// while there is none. Only reads memory.
func (b *Backend) CallOwnVideo() (model.VideoFrame, uint64) {
	f, seq := b.vp().OwnFrame() // takes nil
	return model.VideoFrame{Data: f.Data, Width: f.Width, Height: f.Height}, seq
}

// SetCallCameraDevice chooses the camera (an ID from ListCameras, or "" for
// the first one; anything else matches model.ErrInvalid) for this call and all
// later ones, and saves the choice. While W4L_CAMERA_DEVICE names the camera
// nothing can be chosen (model.ErrNotAllowed). A camera that is on is switched; if the new
// one does not work, Call.CameraError says so. Works before login. Performs
// disk and device I/O; never call it on the GTK main thread.
func (b *Backend) SetCallCameraDevice(id string) error {
	ctx, done, opErr := b.op(context.Background())
	if opErr != nil {
		return opErr
	}
	defer done()
	if voip.CameraFixed() {
		return fmt.Errorf("backend: W4L_CAMERA_DEVICE names the camera: %w", model.ErrNotAllowed)
	}
	if id != "" {
		list, err := listCameras(ctx)
		if err != nil {
			return fmt.Errorf("backend: %w", err)
		}
		if !slices.ContainsFunc(list, func(c voip.Camera) bool { return c.ID == id }) {
			return fmt.Errorf("backend: no such camera: %w", model.ErrInvalid)
		}
	}
	cameraMu.Lock()
	defer cameraMu.Unlock()
	err := settings.Update(func(m map[string]any) {
		if id == "" {
			delete(m, keyCallCamera)
		} else {
			m[keyCallCamera] = id
		}
	})
	if err != nil {
		return fmt.Errorf("backend: save the camera: %w", err)
	}
	b.vp().SetCameraDevice(id)
	return nil
}

// useSavedCamera has the calls of a new session use the chosen camera.
func (b *Backend) useSavedCamera(v *voip.Manager) {
	cameraMu.Lock()
	defer cameraMu.Unlock()
	v.SetCameraDevice(b.CallCamera())
}

// SetCallPictures chooses how many people's pictures the current group call
// shows. See model.CallPicturesService.
func (b *Backend) SetCallPictures(callID string, n int) error {
	done, opErr := b.op0()
	if opErr != nil {
		return opErr
	}
	defer done()
	v := b.vp()
	if v == nil {
		return ErrNotReady
	}
	return noCallError(setPictures(v, callID, n))
}
