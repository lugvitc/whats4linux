package fake

import "github.com/lugvitc/whats4linux/internal/model"

// SimulateDeviceLost has the chosen microphone (input) and speaker (output) go
// away during a call, which goes on with the system's default. false brings one
// back.
func (b *Backend) SimulateDeviceLost(input, output bool) {
	b.changeSound(func(c *model.Call) { c.InputLost, c.OutputLost = input, output })
}

// SimulateSpeakerError has no speaker work during a call, or one again.
func (b *Backend) SimulateSpeakerError(on bool) {
	b.changeSound(func(c *model.Call) { c.SpeakerError = on })
}

func (b *Backend) changeSound(change func(*model.Call)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed || !b.callBusyLocked() {
		return
	}
	change(&b.call)
	b.call.InputID, b.call.OutputID = b.usedDevicesLocked()
	b.setCallLocked(b.call.State)
}

// devicePickedLocked: the picked input or output works.
func (b *Backend) devicePickedLocked(input bool) {
	if input {
		b.call.InputLost = false
	} else {
		b.call.OutputLost, b.call.SpeakerError = false, false
	}
	b.call.InputID, b.call.OutputID = b.usedDevicesLocked()
}

// usedDevicesLocked returns the chosen devices, "" for one that is lost.
func (b *Backend) usedDevicesLocked() (input, output string) {
	input, output = b.x.audio.InputID, b.x.audio.OutputID
	if b.callBusyLocked() && b.call.InputLost {
		input = ""
	}
	if b.callBusyLocked() && b.call.OutputLost {
		output = ""
	}
	return input, output
}
