// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

const voiceTestOp = "voice:" + groupTestID

func (b *groupTestBackend) StartVoiceChat(_ context.Context, group string) error {
	return b.op("voice:" + group)
}

func voiceTestCall(state string, mod func(*model.Call)) model.Call {
	c := groupTestCall(state, mod)
	c.Group.VoiceChat = true
	for i := range c.Group.People {
		if c.Group.People[i].State == model.CallPersonRinging {
			c.Group.People[i].State = model.CallPersonLeft
		}
	}
	return c
}

// voiceTestCard is what the card says about the people, and its buttons.
func voiceTestCard(u *ui) string {
	o := callTestOverlay(u)
	return fmt.Sprint(o.status.Text(), " | ", o.people.line.Text(), " | ", callTestButtons(o))
}

// One press starts the voice chat of a group: nobody is asked whom to call.
func TestVoiceChatButton(t *testing.T) {
	b, _, _ := groupTestSetup(t, 4)
	gate := make(chan struct{})
	b.setGate(voiceTestOp, gate)
	shown := func(u *ui, id string) bool { btn := groupTestHeader(u, id); return btn != nil && btn.Visible() }
	idle := func(u *ui) bool { return !callCtlOf(u.c.host()).placing }
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(callTestAlice),
		camDo("one person has a phone button", func(u *ui) {
			if !shown(u, headerCall) || shown(u, headerVoiceChat) || !shown(u, headerVideoCall) {
				failf("call %v, voice chat %v", shown(u, headerCall), shown(u, headerVoiceChat))
			}
		}),
		stepOpen(groupTestID),
		camDo("a group has a voice chat", func(u *ui) {
			if shown(u, headerCall) || !shown(u, headerVoiceChat) || !shown(u, headerVideoCall) {
				failf("call %v, voice chat %v", shown(u, headerCall), shown(u, headerVoiceChat))
			}
			btn := groupTestHeader(u, headerVoiceChat)
			if btn.TooltipText() != "Voice chat" {
				failf("tooltip %q", btn.TooltipText())
			}
			btn.Emit("clicked")
			if groupTestDialog(u) != nil || idle(u) || callTestToast(u) != "Starting the voice chat…" {
				failf("dialog %v, toast %q", groupTestDialog(u) != nil, callTestToast(u))
			}
			btn.Emit("clicked") // a double click
			if callTestToast(u) != "A call is already in progress" {
				failf("toast %q", callTestToast(u))
			}
			close(gate)
		}),
		uiStep{"started", idle},
		camDo("once", func(u *ui) {
			if n := b.count(voiceTestOp); n != 1 {
				failf("%d times", n)
			}
			b.setErr(voiceTestOp, fmt.Errorf("x: %w", model.ErrTooFewReachable))
			groupTestHeader(u, headerVoiceChat).Emit("clicked")
		}),
		uiStep{"why not", func(u *ui) bool {
			return idle(u) && callTestToast(u) == "Fewer than 2 members can be reached right now"
		}},
		camDo("logged out meanwhile", func(u *ui) {
			ctl := callCtlOf(u.c.host())
			ctl.reset()
			u.c.toast("")
			gate = make(chan struct{})
			b.setGate(voiceTestOp, gate)
			groupTestHeader(u, headerVoiceChat).Emit("clicked")
			ctl.reset()
			u.c.toast("")
			close(gate)
		}),
		uiStep{"tried", func(u *ui) bool { return b.count(voiceTestOp) == 3 }},
		camDo("a community", func(u *ui) {
			startVoiceChat(u.c.host(), model.Chat{})
			if callTestToast(u) != "Calls aren't available" || b.count(voiceTestOp) != 3 {
				failf("toast %q", callTestToast(u))
			}
		}),
	)...)
}

func TestVoiceChatUnavailable(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	runUISteps(t, newCallTestBackend(), Options{}, steps(stepLoaded, stepOpen(groupTestID), camDo("no group calls", func(u *ui) {
		if btn := groupTestHeader(u, headerVoiceChat); btn == nil || btn.Visible() {
			failf("a voice chat button")
		}
		startVoiceChat(u.c.host(), model.Chat{ID: groupTestID, Kind: model.ChatGroup})
		if callTestToast(u) != "Calls aren't available" {
			failf("toast %q", callTestToast(u))
		}
	}))...)
}

func TestVoiceChatCard(t *testing.T) {
	b, s, said := groupTestSetup(t, 4)
	card := func(want string) uiStep {
		return uiStep{want, func(u *ui) bool { return voiceTestCard(u) == want }}
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("invited", func(u *ui) {
			b.emit(voiceTestCall(model.CallStateRinging, func(c *model.Call) {
				c.Direction, c.PeerJID, c.Group.Caller = model.CallIncoming, "1@s.whatsapp.net", "zoe"
			}))
		}),
		card("zoe invites you to the voice chat | Eve, zoe | [Join Reject]"),
		camDo("it rings: we were asked", func(u *ui) {
			if len(s.notes) != 1 || s.notes[0].Title != "Voice chat invitation" || s.notes[0].Body != "Group · zoe" || s.notes[0].answer() != "Join" || s.rings != 1 {
				failf("%+v, %d rings", s.notes, s.rings)
			}
			if !slices.Equal(*said, []string{"Group, zoe invites you to the voice chat"}) {
				failf("said %q", *said)
			}
			b.emit(voiceTestCall(model.CallStateActive, nil))
		}),
		card("3 in the voice chat | Eve, zoe | [Leave]"),
		camDo("everybody leaves", func(u *ui) {
			b.emit(voiceTestCall(model.CallStateActive, func(c *model.Call) {
				for i := range c.Group.People {
					c.Group.People[i].State = model.CallPersonLeft
				}
			}))
		}),
		card("Waiting for others | Others can join at any time | [Leave]"),
		camDo("another one, ours", func(u *ui) {
			b.emit(voiceTestCall(model.CallStateCalling, func(c *model.Call) { c.ID, c.Group.People = "g2", nil }))
		}),
		card("Starting the voice chat | Others can join at any time | [Leave]"),
		camDo("an ordinary call again", func(u *ui) { b.emit(groupTestCall(model.CallStateRinging, func(c *model.Call) { c.ID = "g3" })) }),
		card("Ringing | Eve, zoe · Ringing: Ben, +49301234567 | [Hang up]"),
		camDo("that rings", func(u *ui) { b.emit(callTestRinging("c4", callTestBob)) }),
		uiStep{"answer", func(u *ui) bool {
			return slices.Equal(callTestButtons(callTestOverlay(u)), []string{"Answer", "Reject"})
		}},
	)...)
}

// Why a call did not come about is said once, and stays after the card is gone.
func TestCallEndReasonToast(t *testing.T) {
	b, _, _ := groupTestSetup(t, 4)
	ended := func(id, reason string) model.Call {
		return voiceTestCall(model.CallStateEnded, func(c *model.Call) { c.ID, c.EndReason = id, reason })
	}
	st := []uiStep{stepLoaded}
	for reason, want := range map[string]string{
		model.CallEndGroupTooLarge: "This group is too large to start a voice chat from here. Start it on your phone, or call some members with the camera button.",
		model.CallEndRefused:       "WhatsApp refused the call",
		model.CallEndNoSpeaker:     "Couldn't open a speaker for the call",
		model.CallEndNoConnection:  "Couldn't connect the call",
		model.CallEndNoReply:       "WhatsApp didn't answer. Check your connection and try again.",
	} {
		st = append(st,
			camDo("over", func(u *ui) {
				u.c.toast("")
				b.emit(voiceTestCall(model.CallStateCalling, func(c *model.Call) { c.ID = reason }))
				b.emit(ended(reason, "")) // the reason may come a moment later
				b.emit(ended(reason, reason))
			}),
			uiStep{want, func(u *ui) bool { return callTestToast(u) == want }},
			camDo("once", func(u *ui) {
				u.c.toast("")
				callCtlOf(u.c.host()).apply(ended(reason, reason))
				if callTestToast(u) != "" {
					failf("again: %q", callTestToast(u))
				}
			}))
	}
	st = append(st, camDo("nothing to say", func(u *ui) {
		callCtlOf(u.c.host()).apply(ended("x", ""))
		callCtlOf(u.c.host()).apply(ended("y", "something new"))
		if callTestToast(u) != "" {
			failf("%q", callTestToast(u))
		}
	}))
	runUISteps(t, b, Options{}, steps(st)...)
}

// Without a microphone the card says that nobody hears us, until one works.
func TestCallWithoutMicrophoneCard(t *testing.T) {
	b, _, said := groupTestSetup(t, 4)
	mic := func(broken bool) uiStep {
		return camDo("mic", func(u *ui) {
			b.emit(camCall(model.CallStateActive, func(c *model.Call) { c.MicError = broken }))
		})
	}
	line := func(on bool) uiStep {
		return uiStep{fmt.Sprintf("line %v", on), func(u *ui) bool {
			o := callTestOverlay(u)
			return o.micLine.root.Visible() == on && o.mute.off.Visible() == on && o.mute.on.Visible() != on && o.mute.btn.Visible()
		}}
	}
	const text = "No microphone works: others can't hear you"
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		mic(false), line(false),
		mic(true), line(true),
		mic(true),
		camDo("said once", func(u *ui) {
			if o := callTestOverlay(u); o.micLine.text.Text() != text || !slices.Equal(*said, []string{text}) {
				failf("%q, said %q", o.micLine.text.Text(), *said)
			}
			callTestOverlay(u).setDevicesOpen(true)
		}),
		uiStep{"the lists", func(u *ui) bool { return callTestOverlay(u).devices.loaded }},
		camDo("the same one once more, now plugged in", func(u *ui) {
			p := callTestOverlay(u).devices
			p.pick(false, p.devs.OutputID) // the speaker works
			p.pick(true, p.devs.InputID)
		}),
		uiStep{"tried again", func(u *ui) bool { return b.count("in:"+callTestOverlay(u).devices.devs.InputID) == 1 }},
		camDo("not the speaker", func(u *ui) {
			if n := b.count("out:" + callTestOverlay(u).devices.devs.OutputID); n != 0 {
				failf("%d times", n)
			}
		}),
		camDo("beside the camera", func(u *ui) {
			b.emit(camCall(model.CallStateActive, func(c *model.Call) { c.MicError, c.Video, c.CameraOn = true, true, true }))
		}),
		uiStep{"in short", func(u *ui) bool {
			o := callTestOverlay(u)
			return o.cameraLine.root.Visible() && o.micLine.text.Text() == "No mic" && o.micLine.root.TooltipText() == text
		}},
		mic(false), line(false),
		camDo("the working one is not switched to itself", func(u *ui) {
			p := callTestOverlay(u).devices
			p.pick(true, p.devs.InputID)
			if n := b.count("in:" + p.devs.InputID); n != 1 {
				failf("%d times", n)
			}
			b.emit(camCall(model.CallStateActive, func(c *model.Call) { c.MicError = true }))
		}),
		line(true),
		camDo("over", func(u *ui) { b.emit(camCall(model.CallStateEnded, func(c *model.Call) { c.MicError = true })) }),
		uiStep{"nothing to say", func(u *ui) bool { return !callTestOverlay(u).micLine.root.Visible() }},
	)...)
}

// Others' voice chats do not ring, not on the phone either: a quiet word.
func TestVoiceChatNotice(t *testing.T) {
	b, s, _ := groupTestSetup(t, 4)
	send := func(id string, over bool) {
		b.events <- model.Event{Type: model.EventCallNotice, CallNotice: &model.CallNotice{CallID: id, ChatJID: groupTestID, Name: "Group", Group: true, Caller: "Ana", VoiceChat: true, Over: over}}
	}
	mute := func(on bool) uiStep {
		return camDo("mute", func(u *ui) {
			l := u.c.host().sidebar.list
			c := l.byID[groupTestID]
			c.Muted = on
			l.byID[groupTestID] = c
		})
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("started", func(u *ui) { send("v1", false) }),
		uiStep{"told", func(u *ui) bool { return len(s.notes) == 1 }},
		camDo("quietly", func(u *ui) {
			if n := s.notes[0]; n.Title != "Voice chat started" || n.Body != "Group · Ana · Join on your phone" || n.CallID != "" || !n.Quiet || s.rings != 0 || callTestOverlay(u).root.Visible() {
				failf("%+v, %d rings", n, s.rings)
			}
			if s.pending(callRingMax) != 0 || s.pending(callVoiceChatMax) != 1 {
				failf("it does not stay")
			}
			send("v1", true)
		}),
		uiStep{"over", func(u *ui) bool { return len(s.withdrawn) == 1 }},
		mute(true),
		camDo("nothing about a muted group", func(u *ui) {
			ctl := callCtlOf(u.c.host())
			n := model.CallNotice{CallID: "v2", ChatJID: groupTestID, Group: true, VoiceChat: true}
			ctl.notice(n)
			s.active = true
			ctl.notice(n)
			s.active = false
			if len(s.notes) != 1 || callTestToast(u) != "" {
				failf("%+v, toast %q", s.notes, callTestToast(u))
			}
			n.CallID, n.VoiceChat = "c2", false // but a call still rings on the phone
			ctl.notice(n)
			if len(s.notes) != 2 || s.notes[1].Quiet {
				failf("%+v", s.notes)
			}
		}),
		mute(false),
		camDo("in front of the user", func(u *ui) { s.active = true; send("v3", false) }),
		uiStep{"a toast", func(u *ui) bool {
			return callTestToast(u) == "Voice chat started · Group · Ana · Join on your phone" && len(s.notes) == 2
		}},
	)...)
}

// The picker behind the camera button places a voice call, too: one that rings.
func TestGroupCallDialogOtherKind(t *testing.T) {
	b, _, _ := groupTestSetup(t, 3)
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(groupTestID),
		uiStep{"self", func(u *ui) bool { return u.c.host().SelfJID() != "" }},
		groupTestOpen(headerVideoCall),
		camDo("both", func(u *ui) {
			d := groupTestDialog(u)
			if d.call.Label() != "Video call" || d.voice.Label() != "Voice call" || !d.voice.Visible() || !d.voice.Sensitive() {
				failf("%q %q", d.call.Label(), d.voice.Label())
			}
			d.toggleEverybody()
			if d.voice.Sensitive() {
				failf("calls nobody")
			}
			d.toggleEverybody()
			d.voice.Emit("clicked")
			if d.voice.Sensitive() || d.call.Sensitive() || d.voice.Label() != "Calling…" || d.call.Label() != "Video call" {
				failf("%q %q", d.voice.Label(), d.call.Label())
			}
		}),
		uiStep{"placed", func(u *ui) bool { return groupTestDialog(u) == nil }},
		camDo("with voice", func(u *ui) {
			if b.count("group:"+groupTestID+":false") != 1 || b.count("group:"+groupTestID+":true") != 0 {
				failf("%v", b.opList())
			}
			placeCall(u.c.host(), model.Chat{ID: groupTestID, Kind: model.ChatGroup})
			if d := groupTestDialog(u); d == nil || d.voice.Visible() || d.call.Label() != "Voice call" {
				failf("a second button for the same")
			}
		}),
	)...)
}

type voiceLogBackend struct{ groupLogBackend }

func (b voiceLogBackend) CallHistory(string, int) ([]model.CallRecord, error) {
	r := model.CallRecord{ID: "h1", ChatJID: groupTestID, PeerJID: groupTestID, Direction: model.CallOutgoing, State: model.CallStateEnded, StartedAt: time.Now(), EndedAt: time.Now()}
	return []model.CallRecord{r}, nil
}

// In the Calls tab a group without video is its voice chat, as in the header.
func TestVoiceChatFromTheCallsTab(t *testing.T) {
	b, _, _ := groupTestSetup(t, 3)
	runUISteps(t, voiceLogBackend{groupLogBackend{b}}, Options{}, steps(
		stepLoaded,
		stepTab(callsTabID),
		uiStep{"the call", func(u *ui) bool {
			tab := visibleCalls(u.c.host())
			if tab == nil {
				return false
			}
			i := slices.IndexFunc(tab.rows, func(r callListRow) bool { return r.call != nil && r.jid == groupTestID })
			if i < 0 {
				return false
			}
			if tip := gtk.BaseWidget(tab.row(tab.rows[i])).TooltipText(); tip != "Start voice chat" {
				failf("tooltip %q", tip)
			}
			tab.activate(uint(i))
			return true
		}},
		uiStep{"started", func(u *ui) bool { return b.count(voiceTestOp) == 1 && groupTestDialog(u) == nil }},
	)...)
}

// The whole way on the demo backend, in the group and with its refusal.
func TestVoiceChatWithFakeBackend(t *testing.T) {
	fb, err := fake.New(fake.Options{Scenario: "m6", Seed: 1, AvatarDir: t.TempDir(), MediaDir: t.TempDir(), StatusStep: 20 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fb.Close() })
	press := camDo("press", func(u *ui) { groupTestHeader(u, headerVoiceChat).Emit("clicked") })
	id := ""
	in := steps(
		press,
		uiStep{"they join", func(u *ui) bool {
			o := callTestOverlay(u)
			return o.call.State == model.CallStateActive && o.call.Group.Joined() > 1 && slices.Equal(callTestButtons(o), []string{"Leave"})
		}},
		camDo("leave", func(u *ui) {
			if c := callCtlOf(u.c.host()).call; id != "" && c.ID != id {
				failf("another voice chat: %s, not %s", c.ID, id)
			} else {
				id = c.ID
			}
			callTestOverlay(u).hangUp.Emit("clicked")
		}),
		uiStep{"out of it", func(u *ui) bool {
			return fb.CurrentCall().State == model.CallStateIdle && !callInProgress(callCtlOf(u.c.host()).call)
		}},
	)
	runUISteps(t, fb, Options{}, steps(
		patient(stepLoaded, 3),
		stepOpenSlow(fake.GroupChatID),
		in, joinTestBarIs(leftTestBar), in, joinTestBarIs(leftTestBar), // it goes on without us
		camDo("all leave", func(*ui) { fb.SimulateVoiceChat(fake.GroupChatID, "", true) }),
		joinTestBarIs(""),
		camDo("refused", func(u *ui) { fb.SimulateVoiceChatRefusal(model.CallEndGroupTooLarge) }),
		press,
		uiStep{"why", func(u *ui) bool {
			return callTestToast(u) == "This group is too large to start a voice chat from here. Start it on your phone, or call some members with the camera button."
		}},
	)...)
}
