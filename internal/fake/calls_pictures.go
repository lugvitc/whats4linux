package fake

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

var (
	_ model.CameraService       = (*Backend)(nil)
	_ model.CallPicturesService = (*Backend)(nil)
	_ model.CallOwnVideoService = (*Backend)(nil)
)

// cameraChoice is which of our cameras calls use (guarded by the Backend's
// mu).
type cameraChoice struct {
	list    []model.Camera
	changed bool // list was set by SimulateCameras
	id      string
}

// ownPicture is what our camera shows (guarded by the Backend's mu).
type ownPicture struct {
	on     bool
	camera string
	frame  model.VideoFrame
	seq    uint64
}

// CallOwnVideo returns a still picture of our own camera while that is on. A
// white field in it is on the left, for the others; a mirror has it on the right.
func (b *Backend) CallOwnVideo() (model.VideoFrame, uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.call.State != model.CallStateActive || !b.call.CameraOn {
		b.own.on = false
		return model.VideoFrame{}, 0
	}
	if !b.own.on || b.own.camera != b.cameras.id {
		f := fakeVideoFrame(fakeVideoW, fakeVideoH, 0)
		for y := range f.Height {
			for x := range f.Width {
				p := f.Data[(y*f.Width+x)*4:]
				p[0], p[1], p[2] = 200-p[0]/2, 110, p[1]/2
				if x < f.Width/4 && y < f.Height/4 {
					p[0], p[1], p[2] = 255, 255, 255
				}
			}
		}
		b.own = ownPicture{on: true, camera: b.cameras.id, frame: f, seq: b.own.seq + 1}
	}
	return b.own.frame, b.own.seq
}

// camerasLocked lists our cameras. Caller holds b.mu.
func (b *Backend) camerasLocked() []model.Camera {
	if b.cameras.changed {
		return b.cameras.list
	}
	return []model.Camera{{ID: "fake-camera-1", Name: "Integrated Camera"}, {ID: "fake-camera-2", Name: "Desk Camera Full HD"}}
}

// SimulateCameras has the computer have these cameras from now on.
func (b *Backend) SimulateCameras(list ...model.Camera) {
	b.mu.Lock()
	b.cameras.list, b.cameras.changed = slices.Clone(list), true
	b.mu.Unlock()
}

func (b *Backend) ListCameras(ctx context.Context) ([]model.Camera, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, ErrClosed
	}
	return slices.Clone(b.camerasLocked()), ctx.Err()
}

func (b *Backend) CallCamera() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.cameras.id
}

// SetCallCameraDevice chooses the camera. One that is on goes over to the
// chosen one a StatusStep later, or fails (SimulateCameraFailure).
func (b *Backend) SetCallCameraDevice(id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return ErrClosed
	}
	if id != "" && !slices.ContainsFunc(b.camerasLocked(), func(c model.Camera) bool { return c.ID == id }) {
		return fmt.Errorf("fake: unknown camera %q: %w", id, model.ErrInvalid)
	}
	if b.cameras.id == id {
		return nil
	}
	b.cameras.id = id
	if !b.call.CameraOn {
		return nil
	}
	call := b.call.ID
	b.wg.Add(1)
	go func() {
		defer b.wg.Done()
		select {
		case <-b.done:
			return
		case <-time.After(b.opts.StatusStep):
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.closed || b.call.ID != call || !b.call.CameraOn || b.cameras.id != id {
			return // over, turned off or switched again
		}
		b.call.CameraOn, b.call.CameraError = !b.noCamera, b.noCamera
		b.setCallLocked(b.call.State)
	}()
	return nil
}

// SetCallPictures chooses how many people's pictures a group call shows.
func (b *Backend) SetCallPictures(callID string, n int) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return ErrClosed
	}
	if !b.namedLocked(callID) {
		return errCallOver
	}
	b.group.pictures = min(max(n, 1), model.MaxCallPictures)
	if b.call.Group == nil {
		return nil
	}
	g := *b.call.Group
	g.People = slices.Clone(g.People)
	groupCallPlaces(g.People, b.picturesLocked())
	b.call.Group = &g
	b.setCallLocked(b.call.State)
	return nil
}

// picturesLocked is how many people's pictures the call shows. Caller holds
// b.mu.
func (b *Backend) picturesLocked() int { return cmp.Or(b.group.pictures, groupCallPictures) }

// SimulateGroupVideoCall puts us in a running group video call with n people
// whose cameras are all on, 1 to model.MaxGroupCall; ours is off. Ignored during a
// call.
func (b *Backend) SimulateGroupVideoCall(n int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || b.callBusyLocked() {
		return
	}
	names := []string{"Mia Lindqvist", "Jonas", "Aylin Kaya", "Alexandra Papadopoulou-Montgomery", "Ben", "Priya Raman", "Tomás Herrera", "Lena", "Oskar Berg", "Zoë", "Daniel Okafor", "Yuki Tanaka"}
	b.newGroupCallLocked(GroupChatID, GroupChatID, model.CallOutgoing, true, nil)
	for i := range min(max(n, 1), model.MaxGroupCall) {
		id := strconv.Itoa(49160000000+i) + "@s.whatsapp.net"
		b.call.Group.People = append(b.call.Group.People, model.CallPerson{
			ID: id, JID: id, Name: names[i%len(names)], State: model.CallPersonJoined, Video: true, VideoWaits: true,
		})
		b.group.seqs[id] = 1
	}
	groupCallPlaces(b.call.Group.People, b.picturesLocked())
	b.call.VideoActive = true
	b.setCallLocked(model.CallStateActive)
}
