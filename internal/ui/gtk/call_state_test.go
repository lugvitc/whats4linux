package gtkui

import (
	"slices"
	"testing"
	"time"

	"github.com/lugvitc/whats4linux/internal/model"
)

func callTestCall(state, dir string) model.Call {
	return model.Call{ID: "c1", PeerJID: "15551234567@s.whatsapp.net", ChatJID: "15551234567@s.whatsapp.net", Direction: dir, State: state}
}

func TestCallVisibleRinging(t *testing.T) {
	cases := []struct {
		state, dir       string
		visible, ringing bool
	}{
		{"", "", false, false},
		{model.CallStateIdle, model.CallIncoming, false, false},
		{model.CallStateRinging, model.CallIncoming, true, true},
		{model.CallStateRinging, model.CallOutgoing, true, false},
		{model.CallStateRinging, "", true, false},
		{model.CallStateCalling, model.CallOutgoing, true, false},
		{model.CallStateConnecting, model.CallIncoming, true, false},
		{model.CallStateActive, model.CallIncoming, true, false},
		{model.CallStateEnded, model.CallIncoming, true, false},
		{model.CallStateWaitingRoom, model.CallOutgoing, true, false},
		{"mystery", model.CallIncoming, true, false},
	}
	for _, c := range cases {
		call := callTestCall(c.state, c.dir)
		if got := callVisible(call); got != c.visible {
			t.Errorf("callVisible(%q) = %v", c.state, got)
		}
		if got := callRinging(call); got != c.ringing {
			t.Errorf("callRinging(%q,%q) = %v", c.state, c.dir, got)
		}
	}
}

func TestCallStatusText(t *testing.T) {
	cases := []struct{ state, dir, want string }{
		{model.CallStateRinging, model.CallIncoming, "Incoming call"},
		{model.CallStateRinging, model.CallOutgoing, "Ringing"},
		{model.CallStateCalling, model.CallOutgoing, "Calling"},
		{model.CallStateConnecting, model.CallIncoming, "Connecting"},
		{model.CallStateActive, model.CallIncoming, "Active"},
		{model.CallStateEnded, model.CallOutgoing, "Ended"},
		{model.CallStateWaitingRoom, model.CallOutgoing, "Waiting to be let in"},
		{model.CallStateIdle, "", "Idle"},
		{"on_hold", "", "On hold"},
		{"some_odd_state", "", "Some odd state"},
		{"élan", "", "Élan"},
		{"", "", ""},
	}
	for _, c := range cases {
		if got := callStatusText(callTestCall(c.state, c.dir)); got != c.want {
			t.Errorf("callStatusText(%q,%q) = %q, want %q", c.state, c.dir, got, c.want)
		}
	}
	video := callTestCall(model.CallStateRinging, model.CallIncoming)
	video.Video = true
	if got := callStatusText(video); got != "Incoming video call" {
		t.Errorf("video ringing = %q", got)
	}
}

func TestCallDisplayName(t *testing.T) {
	cases := []struct {
		name     string
		c        model.Call
		chatName string
		want     string
	}{
		{"chat name wins", model.Call{Name: "Peer", PeerJID: "1@s.whatsapp.net"}, "Grandma", "Grandma"},
		{"chat name trimmed", model.Call{Name: "Peer"}, "  Grandma \n", "Grandma"},
		{"blank chat name", model.Call{Name: "Peer"}, "   ", "Peer"},
		{"call name trimmed", model.Call{Name: "  Peer  "}, "", "Peer"},
		{"phone from PN JID", model.Call{PeerJID: "15551234567@s.whatsapp.net"}, "", "+15551234567"},
		{"phone with device", model.Call{PeerJID: "15551234567:3@s.whatsapp.net"}, "", "+15551234567"},
		{"chat JID used when no peer", model.Call{ChatJID: "4915112345678@s.whatsapp.net"}, "", "+4915112345678"},
		{"LID is not a phone", model.Call{PeerJID: "123456789@lid"}, "", "Unknown"},
		{"letters not a phone", model.Call{PeerJID: "abcdef@s.whatsapp.net"}, "", "Unknown"},
		{"empty user", model.Call{PeerJID: "@s.whatsapp.net"}, "", "Unknown"},
		{"nothing", model.Call{}, "", "Unknown"},
		{"no at sign", model.Call{PeerJID: "15551234567"}, "", "Unknown"},
		{"too long", model.Call{PeerJID: "1234567890123456@s.whatsapp.net"}, "", "Unknown"},
		{"too short", model.Call{PeerJID: "1234@s.whatsapp.net"}, "", "Unknown"},
		{"shortest", model.Call{PeerJID: "12345@s.whatsapp.net"}, "", "+12345"},
	}
	for _, c := range cases {
		if got := callDisplayName(c.c, c.chatName); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestCallButtons(t *testing.T) {
	cases := []struct {
		state, dir string
		want       []callButton
	}{
		{model.CallStateRinging, model.CallIncoming, []callButton{callAnswer, callReject}},
		{model.CallStateRinging, model.CallOutgoing, []callButton{callHangUp}},
		{model.CallStateCalling, model.CallOutgoing, []callButton{callHangUp}},
		{model.CallStateConnecting, model.CallIncoming, []callButton{callHangUp}},
		{model.CallStateActive, model.CallIncoming, []callButton{callHangUp}},
		{model.CallStateWaitingRoom, model.CallOutgoing, []callButton{callHangUp}},
		{model.CallStateEnded, model.CallIncoming, nil},
		{model.CallStateIdle, "", nil},
		{"", "", nil},
		{"mystery", "", []callButton{callHangUp}},
	}
	for _, c := range cases {
		if got := callButtons(callTestCall(c.state, c.dir)); !slices.Equal(got, c.want) {
			t.Errorf("callButtons(%q,%q) = %v, want %v", c.state, c.dir, got, c.want)
		}
	}
}

func TestCallDeviceRows(t *testing.T) {
	devs := []model.AudioDevice{
		{ID: "a", Name: "Built-in", Default: true},
		{ID: "b", Name: "Headset"},
		{ID: "c", Name: "  "},
	}
	active := func(rows []callDeviceRow) []string {
		var out []string
		for _, r := range rows {
			if r.Active {
				out = append(out, r.ID)
			}
		}
		return out
	}
	rows := callDeviceRows(devs, "b")
	want := []callDeviceRow{{"", "System default", false}, {"a", "Built-in", false}, {"b", "Headset", true}, {"c", "Unknown device", false}}
	if !slices.Equal(rows, want) {
		t.Fatalf("rows = %+v", rows)
	}
	// Selected missing → the default row is active.
	if got := active(callDeviceRows(devs, "gone")); !slices.Equal(got, []string{""}) {
		t.Errorf("missing selection active = %v", got)
	}
	if got := active(callDeviceRows(devs, "")); !slices.Equal(got, []string{""}) {
		t.Errorf("default selection active = %v", got)
	}
	// Empty and nil lists: only the system default.
	for _, l := range [][]model.AudioDevice{nil, {}} {
		if got := callDeviceRows(l, "x"); !slices.Equal(got, []callDeviceRow{{"", "System default", true}}) {
			t.Errorf("empty list rows = %+v", got)
		}
	}
	// A backend "" entry merges into the default row (not listed twice);
	// duplicate IDs are listed once.
	dup := []model.AudioDevice{{ID: "", Name: "Default", Default: true}, {ID: "a", Name: "A"}, {ID: "a", Name: "A again"}}
	if got := callDeviceRows(dup, "a"); !slices.Equal(got, []callDeviceRow{{"", "System default", false}, {"a", "A", true}}) {
		t.Errorf("dedupe rows = %+v", got)
	}
	// Names are made single-line and valid UTF-8.
	odd := []model.AudioDevice{{ID: "z", Name: "Line\nbreak \xff"}}
	if got := callDeviceRows(odd, ""); got[1].Label != "Line break �" {
		t.Errorf("label = %q", got[1].Label)
	}
	// The input slice is not modified.
	if devs[2].Name != "  " {
		t.Error("input mutated")
	}
}

func TestCallShouldNotify(t *testing.T) {
	on := model.DefaultSettings()
	off := on
	off.CallNotifications = false
	ringing := callTestCall(model.CallStateRinging, model.CallIncoming)
	cases := []struct {
		name   string
		c      model.Call
		s      model.Settings
		active bool
		want   bool
	}{
		{"ringing inactive", ringing, on, false, true},
		{"ringing window active", ringing, on, true, false},
		{"pref off", ringing, off, false, false},
		{"outgoing ringing", callTestCall(model.CallStateRinging, model.CallOutgoing), on, false, false},
		{"active", callTestCall(model.CallStateActive, model.CallIncoming), on, false, false},
		{"idle", model.Call{State: model.CallStateIdle}, on, false, false},
	}
	for _, c := range cases {
		if got := callShouldNotify(c.c, c.s, c.active); got != c.want {
			t.Errorf("%s: got %v", c.name, got)
		}
	}
}

func TestCallShouldRing(t *testing.T) {
	on := model.DefaultSettings()
	off := on
	off.IncomingCallSounds = false
	ringing := callTestCall(model.CallStateRinging, model.CallIncoming)
	if !callShouldRing(ringing, on) {
		t.Error("ringing should ring")
	}
	if callShouldRing(ringing, off) {
		t.Error("sounds off should not ring")
	}
	for _, st := range []string{model.CallStateActive, model.CallStateEnded, model.CallStateIdle, model.CallStateConnecting, ""} {
		if callShouldRing(callTestCall(st, model.CallIncoming), on) {
			t.Errorf("%q should not ring", st)
		}
	}
	if callShouldRing(callTestCall(model.CallStateRinging, model.CallOutgoing), on) {
		t.Error("outgoing should not ring")
	}
}

func TestCallDurationText(t *testing.T) {
	cases := []struct {
		d    time.Duration
		want string
	}{
		{-time.Second, "0:00"},
		{0, "0:00"},
		{999 * time.Millisecond, "0:00"},
		{time.Second, "0:01"},
		{59 * time.Second, "0:59"},
		{time.Minute, "1:00"},
		{10*time.Minute + 5*time.Second, "10:05"},
		{time.Hour - time.Second, "59:59"},
		{time.Hour, "1:00:00"},
		{25*time.Hour + 2*time.Minute + 3*time.Second, "25:02:03"},
	}
	for _, c := range cases {
		if got := callDurationText(c.d); got != c.want {
			t.Errorf("callDurationText(%v) = %q, want %q", c.d, got, c.want)
		}
	}
}

func TestCallMuteAndVideoHelpers(t *testing.T) {
	ringing := callTestCall(model.CallStateRinging, model.CallIncoming)
	if callMuteVisible(ringing) {
		t.Fatal("mute shown while ringing")
	}
	for _, st := range []string{model.CallStateCalling, model.CallStateConnecting, model.CallStateActive} {
		c := callTestCall(st, model.CallOutgoing)
		if !callMuteVisible(c) {
			t.Errorf("mute hidden in %s", st)
		}
		if callMuteLabel(c) != "Mute" {
			t.Errorf("label %q", callMuteLabel(c))
		}
		c.Muted = true
		if callMuteLabel(c) != "Unmute" {
			t.Errorf("muted label %q", callMuteLabel(c))
		}
	}
	if callMuteVisible(callTestCall(model.CallStateEnded, model.CallIncoming)) {
		t.Fatal("mute shown after end")
	}
	for _, st := range []string{model.CallStateRinging, model.CallStateCalling, model.CallStateEnded} {
		c := callTestCall(st, model.CallIncoming)
		c.Video = true
		if callHasVideo(c) {
			t.Errorf("video shown in %s", st)
		}
	}
	for _, st := range []string{model.CallStateConnecting, model.CallStateActive} {
		c := callTestCall(st, model.CallIncoming)
		c.Video = true
		if !callHasVideo(c) {
			t.Errorf("video hidden in %s", st)
		}
		c.Video = false
		if callHasVideo(c) {
			t.Errorf("video shown for voice call in %s", st)
		}
	}
}

func TestCallInProgress(t *testing.T) {
	for st, want := range map[string]bool{
		"": false, model.CallStateIdle: false, model.CallStateEnded: false,
		model.CallStateRinging: true, model.CallStateActive: true, model.CallStateCalling: true,
		model.CallStateConnecting: true, model.CallStateWaitingRoom: true,
	} {
		if got := callInProgress(model.Call{State: st}); got != want {
			t.Errorf("callInProgress(%q) = %v", st, got)
		}
	}
}

func TestCallSameUser(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"1555@s.whatsapp.net", "1555@s.whatsapp.net", true},
		{"1555:12@s.whatsapp.net", "1555@s.whatsapp.net", true},
		{"1555@s.whatsapp.net", "1556@s.whatsapp.net", false},
		{"1555@s.whatsapp.net", "1555@lid", false},
		{"1555@s.whatsapp.net", "1555@g.us", false},
		{"", "", false},
		{"@s.whatsapp.net", "@s.whatsapp.net", false},
		{"1555", "1555", true},
	}
	for _, c := range cases {
		if got := callSameUser(c.a, c.b); got != c.want {
			t.Errorf("callSameUser(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

func TestFinishMuteIgnoresOlderCall(t *testing.T) {
	ctl := &callCtl{muteBusy: true, muteID: "b"}
	ctl.finishMute("a")
	if !ctl.muteBusy || ctl.muteID != "b" {
		t.Fatalf("late result cleared newer call: busy=%v id=%q", ctl.muteBusy, ctl.muteID)
	}
	ctl.finishMute("b")
	if ctl.muteBusy || ctl.muteID != "" {
		t.Fatalf("own result not cleared: busy=%v id=%q", ctl.muteBusy, ctl.muteID)
	}
}
