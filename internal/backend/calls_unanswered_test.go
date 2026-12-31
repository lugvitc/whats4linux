package backend

import (
	"fmt"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/voip"
)

func unansweredTestRow(t *testing.T, b *Backend, id string) string {
	t.Helper()
	m, err := b.st().Message(dm, "call-log:"+id)
	if err != nil {
		t.Fatal(err)
	}
	return m.Text
}

// A call that another device of ours dealt with is an ordinary one, worded like
// in the phone's own call log. The state may still say "missed".
func TestCallTakenElsewhereHistory(t *testing.T) {
	b := groupCallBackend(t)
	h := callHistory{b: b, s: b.st(), log: b.log}
	for id, tc := range map[string]struct {
		voiceChat, video bool
		outgoing         bool
		state, reason    string
		connected        int64
		want             string
	}{
		"answered":          {state: "ended", reason: voip.EndAcceptedElsewhere, want: "Voice call\nAnswered on another device"},
		"answered, video":   {video: true, state: "ended", reason: voip.EndAcceptedElsewhere, want: "Video call\nAnswered on another device"},
		"still missed":      {state: "missed", reason: voip.EndAcceptedElsewhere, want: "Voice call\nAnswered on another device"},
		"declined":          {state: "ended", reason: voip.EndRejectedElsewhere, want: "Voice call\nDeclined"},
		"declined here":     {state: "ended", reason: voip.EndRejected, want: "Voice call\nDeclined"},
		"we called":         {outgoing: true, state: "ended", reason: voip.EndRejected, want: "Voice call\nNo answer"},
		"voice chat":        {voiceChat: true, state: "ended", reason: voip.EndAcceptedElsewhere, want: "Voice chat\nJoined on another device"},
		"voice chat, no":    {voiceChat: true, state: "ended", reason: voip.EndRejectedElsewhere, want: "Voice chat\nDeclined"},
		"talked here too":   {state: "ended", reason: voip.EndAcceptedElsewhere, connected: t0.Unix() + 5, want: "Voice call\n15 seconds"},
		"never connected":   {state: "ended", reason: voip.EndNoConnection, want: "Voice call\nFailed"},
		"voice chat, dead":  {voiceChat: true, state: "ended", reason: voip.EndNoConnection, want: "Voice chat\nFailed"},
		"nobody":            {state: "missed", reason: "timeout", want: "Missed voice call\nClick to call back"},
		"gone as we answer": {state: "ended", reason: "remote hangup", want: "Missed voice call\nClick to call back"},
		"gone, video":       {video: true, state: "ended", want: "Missed video call\nClick to call back"},
		"hung up by us":     {state: "ended", reason: voip.EndHangup, want: "Voice call\nDeclined"},
		"called, hung up":   {outgoing: true, state: "ended", reason: voip.EndHangup, want: "Voice call\nNo answer"},
	} {
		if tc.voiceChat {
			h.MarkVoiceChat(id)
		}
		direction := model.CallIncoming
		if tc.outgoing {
			direction = model.CallOutgoing
		}
		h.CallStarted(id, dm, dm, direction, model.CallStateRinging, t0.Unix(), tc.video)
		h.CallEnded(id, tc.state, tc.reason, tc.connected, t0.Unix()+20)
		if got := unansweredTestRow(t, b, id); got != tc.want {
			t.Errorf("%s: %q, want %q", id, got, tc.want)
		}
	}
}

// The news can come after the call was written down as missed, and after others
// have ended.
func TestCorrectMissedCall(t *testing.T) {
	b := groupCallBackend(t)
	h := callHistory{b: b, s: b.st(), log: b.log}
	end := func(id, state, reason, want string) {
		t.Helper()
		drain(b)
		h.CallEnded(id, state, reason, 0, t0.Unix()+20)
		if got := unansweredTestRow(t, b, id); got != want {
			t.Errorf("%s: %q, want %q", id, got, want)
		}
		evs := ofType(drain(b), model.EventMessageUpdate)
		if len(evs) != 1 || evs[0].Message.Text != want {
			t.Errorf("%s: the UI is told %+v", id, evs)
		}
		calls, err := b.st().Calls("", 10)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range calls {
			if c.ID == id && (c.State != state || c.Reason != reason) {
				t.Errorf("the calls tab has %+v", c)
			}
		}
	}
	h.CallStarted("a", dm, dm, model.CallIncoming, model.CallStateRinging, t0.Unix(), true)
	end("a", "missed", "timeout", "Missed video call\nClick to call back")
	end("a", "ended", voip.EndRejectedElsewhere, "Video call\nDeclined")
	h.MarkVoiceChat("b")
	h.CallStarted("b", dm, dm, model.CallIncoming, model.CallStateRinging, t0.Add(time.Minute).Unix(), false)
	end("b", "missed", "timeout", "Missed voice chat\nNot joined")
	end("b", "ended", voip.EndAcceptedElsewhere, "Voice chat\nJoined on another device")

	for i, id := range []string{"c", "d", "e"} { // rang at the same time
		h.CallStarted(id, dm, dm, model.CallIncoming, model.CallStateRinging, t0.Add(time.Duration(i+2)*time.Minute).Unix(), id == "d")
	}
	end("c", "missed", "timeout", "Missed voice call\nClick to call back")
	end("d", "missed", "timeout", "Missed video call\nClick to call back")
	end("e", "missed", "timeout", "Missed voice call\nClick to call back")
	end("d", "ended", voip.EndAcceptedElsewhere, "Video call\nAnswered on another device")
	end("c", "ended", voip.EndRejectedElsewhere, "Voice call\nDeclined")
}

// Not for ever: only calls that ended lately are remembered.
func TestCallRowsAreForgotten(t *testing.T) {
	b := groupCallBackend(t)
	h := callHistory{b: b, s: b.st(), log: b.log}
	for i := range maxEnded + 1 {
		id := fmt.Sprint(i)
		h.CallStarted(id, dm, dm, model.CallIncoming, model.CallStateRinging, t0.Unix(), false)
		h.CallEnded(id, "missed", "timeout", 0, t0.Unix()+20)
	}
	if _, ok := h.takeRow("0"); ok || len(h.ended) != maxEnded {
		t.Errorf("kept %v, %d rows", ok, len(h.ended))
	}
	if m, ok := h.takeRow("1"); !ok || m.ID != "call-log:1" {
		t.Errorf("forgot the oldest that counts: %+v", m)
	}
	if _, ok := h.takeRow("never"); ok {
		t.Error("a row for a call that never was")
	}
}
