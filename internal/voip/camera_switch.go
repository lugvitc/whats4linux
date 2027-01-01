package voip

import "errors"

// errCameraSwitched ends a cameraRun that another one follows.
var errCameraSwitched = errors.New("voip: another camera was chosen")

// CameraDevice is the ID of the chosen camera, "" for the first one.
func (m *Manager) CameraDevice() string {
	if m == nil {
		return ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cameraID
}

// SetCameraDevice chooses the camera (Camera.ID, "" for the first one) for
// this call and later ones. It turns no camera on. One that is on, or was
// about to be, is closed and the new one takes its place; if that does not
// work, Info.CameraError says so and our video is off.
func (m *Manager) SetCameraDevice(id string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cameraID == id {
		return
	}
	m.cameraID = id
	old := m.camera
	if !m.cameraWantedLocked() || !old.opened {
		return
	}
	m.camera = nil
	next := m.wantCameraLocked(old.call) // it waits for old, the last one, to close its device
	next.asked, next.agreed = old.asked, old.agreed
	if m.cameraLive == old {
		m.cameraLive = next // the user's camera stays on, as far as they see
	}
	old.next = next
	old.stop(errCameraSwitched)
}

// deviceFor returns the camera run has to open now.
func (m *Manager) deviceFor(run *cameraRun) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	run.opened = true
	return m.cameraID
}

// outcome waits until the camera is on or is not going to be, also when others
// were chosen meanwhile.
func (r *cameraRun) outcome() error {
	for {
		<-r.settled
		if !errors.Is(r.err, errCameraSwitched) {
			return r.err
		}
		r = r.next // set before the run was stopped
	}
}
