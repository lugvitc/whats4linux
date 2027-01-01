package fake

import (
	"testing"

	"github.com/lugvitc/whats4linux/internal/model"
)

func TestSimulateDeviceLost(t *testing.T) {
	b := newMB(t, "m6")
	d, err := b.ListAudioDevices(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	headset := d.Inputs[1].ID
	if err := b.SetAudioInput(headset); err != nil {
		t.Fatal(err)
	}
	b.SimulateDeviceLost(true, true) // no call: nothing to lose
	b.SimulateSpeakerError(true)
	if c := b.CurrentCall(); c.InputLost || c.OutputLost || c.SpeakerError {
		t.Fatalf("without a call: %+v", c)
	}
	b.SimulateIncomingCall(M6CallPeerID)
	want := func(what, in, out string, inLost, outLost, broken bool) {
		t.Helper()
		c := callUntil(t, b, func(c model.Call) bool {
			return c.InputLost == inLost && c.OutputLost == outLost && c.SpeakerError == broken && c.InputID == in && c.OutputID == out
		})
		if c.State != model.CallStateRinging {
			t.Errorf("%s: %+v", what, c)
		}
		if d, err := b.ListAudioDevices(t.Context()); err != nil || d.InputID != in || d.OutputID != out {
			t.Errorf("%s: %q and %q are used, %v", what, d.InputID, d.OutputID, err)
		}
	}
	want("before", headset, M6OutputID, false, false, false)
	b.SimulateDeviceLost(true, true)
	want("a headset", "", "", true, true, false)
	if err := b.SetAudioInput(headset); err != nil {
		t.Fatal(err)
	}
	want("a microphone is picked", headset, "", false, true, false)
	b.SimulateDeviceLost(true, false)
	want("only the microphone", "", M6OutputID, true, false, false)
	b.SimulateSpeakerError(true)
	want("no speaker", "", M6OutputID, true, false, true)
	if err := b.SetAudioOutput(""); err != nil {
		t.Fatal(err)
	}
	want("a speaker is picked", "", "", true, false, false)
	b.SimulateSpeakerError(true)
	b.SimulateSpeakerError(false)
	want("it works again", "", "", true, false, false)

	// The next call begins with what was chosen.
	if err := b.RejectCall(""); err != nil {
		t.Fatal(err)
	}
	callUntil(t, b, func(c model.Call) bool { return c.State == model.CallStateIdle })
	b.SimulateIncomingCall(M6CallPeerID)
	want("the next call", headset, "", false, false, false)
	b.Close()
	b.SimulateDeviceLost(true, true)
	b.SimulateSpeakerError(true)
	if c := b.CurrentCall(); c.InputLost || c.SpeakerError {
		t.Errorf("after Close: %+v", c)
	}
}
