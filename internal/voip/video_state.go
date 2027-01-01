package voip

import (
	"log"
	"time"

	"github.com/purpshell/meowcaller/signaling"
)

// A call between two has one state for each camera. For WhatsApp it is a video
// call while at least one of them counts as on. With both off it is a voice
// call, also if it began as a video call: a phone then ignores an announcement
// that a camera is on, and has to be asked for video first. The other way
// round, it answers no request while it sends video itself.
// Source: whatsapp-rust, wacore/src/voip_control/registry.rs and types/call.rs.

// Video states that the library has no names for.
const (
	videoStatePaused          = 2 // the camera is on, but shows nothing for now
	videoStateRejectByTimeout = 7 // nobody answered our request
	videoStateCancelByTimeout = 9 // nobody answered theirs
	videoStateUnknownPeer     = 10
	videoStateError           = 20
)

// peerCameraAfter reports whether the camera of the other side counts as on,
// which on says so far, once they have said state. Whether a picture comes is
// another matter (Manager.videoActive).
func peerCameraAfter(on bool, state int) bool {
	switch state {
	case signaling.VideoStateEnabled, videoStatePaused, videoStateUnknownPeer:
		return true
	case signaling.VideoStateUpgradeAccept: // a yes to ours says nothing about theirs
		return on
	}
	// Who asks has it off: it goes on when we have said yes.
	return on && (refusesVideo(state) || !knownVideoState(state))
}

// knownVideoState: whatever else comes is left alone.
func knownVideoState(state int) bool {
	return state >= signaling.VideoStateDisabled && state <= signaling.VideoStateUpgradeRequestV2 || state == videoStateError
}

// endsVideo reports whether state ends the video of both sides. "Stopped" does
// not: that is one camera being turned off.
func endsVideo(state int) bool {
	switch state {
	case signaling.VideoStateDisabled, signaling.VideoStateUpgradeCancel, videoStateCancelByTimeout, videoStateError:
		return true
	}
	return false
}

// refusesVideo reports whether state is a no to our request.
func refusesVideo(state int) bool {
	return state == signaling.VideoStateUpgradeReject || state == videoStateRejectByTimeout
}

// videoCallLocked reports whether the current call, one between two, is a video
// call for the other side, or will be as soon as our yes to them is sent.
func (m *Manager) videoCallLocked() bool { return m.peerCamera || m.announced || m.videoAccepting }

// peerVideoLocked: the picture of the other side comes, or does not any more.
// The last one of before is not shown again.
func (m *Manager) peerVideoLocked(active bool) {
	if active != m.videoActive {
		m.frame = VideoFrame{}
		m.darkSince, m.darkFrames = time.Now(), 0
	}
	m.videoActive = active
	if active {
		m.videoHad = true
	} else {
		m.videoFailed = false
	}
}

const (
	lastPictures = time.Second // how long some still come after a camera went off
	newPictures  = 5           // so many after that, and it is on
)

// pictureInDarkLocked counts a picture that comes although the camera of the
// other side is off as far as we were told. Not every word reaches us, nor is
// every one said: both sides can turn their cameras on at once. It reports
// whether the camera counts as on from now on.
func (m *Manager) pictureInDarkLocked() bool {
	if m.group != nil || !m.video || m.videoActive || time.Since(m.darkSince) < lastPictures {
		return false
	}
	if m.darkFrames++; m.darkFrames < newPictures {
		return false
	}
	log.Printf("voip: call %s: pictures come although their camera is off", m.call.ID())
	m.peerVideoLocked(true)
	m.peerCamera = true
	if m.cameraWantedLocked() {
		m.camera.agreed = true // while they send video they answer no question
		m.wakeLocked()
	}
	return true
}
