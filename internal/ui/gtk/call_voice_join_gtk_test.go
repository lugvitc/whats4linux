// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/glib/v2"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/notify"
)

type joinTestBackend struct{ *groupTestBackend }

func (b joinTestBackend) JoinVoiceChat(_ context.Context, group, id string) error {
	return b.op("join:" + id + ":" + group)
}

func joinTestSetup(t *testing.T) (joinTestBackend, *callTestSeams) {
	b, s, _ := groupTestSetup(t, 4)
	return joinTestBackend{b}, s
}

func joinTestNotice(id string, mod func(*model.CallNotice)) model.CallNotice {
	n := model.CallNotice{CallID: id, ChatJID: groupTestID, Name: "Group", Group: true, Caller: "Ana", VoiceChat: true, At: time.Unix(1000, 0)}
	if mod != nil {
		mod(&n)
	}
	return n
}

func joinTestBar(u *ui) *voiceChatBar {
	bars := callCtlOf(u.c.host()).voice.bars
	if len(bars) != 1 {
		failf("%d bars", len(bars))
	}
	return bars[0]
}

// joinTestSays is the bar's text and button, "" while it is hidden.
func joinTestSays(u *ui) string {
	b := joinTestBar(u)
	if !b.root.Visible() {
		return ""
	}
	return fmt.Sprintf("%s [%s %v]", b.text.Text(), b.join.Label(), b.join.Sensitive())
}

const (
	joinTestBarText = "Voice chat started by Ana [Join true]"
	joinTestOp      = "join:v1:" + groupTestID
)

func joinTestBarIs(want string) uiStep {
	return uiStep{"bar: " + want, func(u *ui) bool { return joinTestSays(u) == want }}
}

// joinTestDo runs f with the controller; the state it leaves is checked at once.
func joinTestDo(name string, f func(u *ui, ctl *callCtl)) uiStep {
	return camDo(name, func(u *ui) { f(u, callCtlOf(u.c.host())) })
}

// While others are in a voice chat, its group's chat has a bar to join it.
func TestVoiceChatBar(t *testing.T) {
	b, _ := joinTestSetup(t)
	gate := make(chan struct{})
	b.setGate(joinTestOp, gate)
	send := func(mod func(*model.CallNotice)) {
		n := joinTestNotice("v1", mod)
		b.events <- model.Event{Type: model.EventCallNotice, CallNotice: &n}
	}
	in := func(state string) model.Call {
		return voiceTestCall(state, func(c *model.Call) { c.ID = "v1" })
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(groupTestID),
		camDo("none", func(u *ui) {
			if s := joinTestSays(u); s != "" {
				failf("%q", s)
			}
			send(nil)
		}),
		joinTestBarIs(joinTestBarText),
		stepOpen(callTestAlice),
		joinTestBarIs(""),
		stepOpen(groupTestID),
		joinTestBarIs(joinTestBarText),
		camDo("join", func(u *ui) {
			joinTestBar(u).join.Emit("clicked")
			if s := joinTestSays(u); s != "Voice chat started by Ana [Joining… false]" || callTestToast(u) != "Joining the voice chat…" {
				failf("%q, toast %q", s, callTestToast(u))
			}
			groupTestHeader(u, headerVoiceChat).Emit("clicked")
			if callTestToast(u) != "A call is already in progress" || b.count(voiceTestOp) != 0 {
				failf("toast %q, %v", callTestToast(u), b.opList())
			}
			b.emit(in(model.CallStateConnecting)) // before the answer
		}),
		joinTestBarIs(""),
		camDo("in", func(u *ui) { close(gate) }),
		uiStep{"joined", func(u *ui) bool { return !callCtlOf(u.c.host()).placing }},
		camDo("we leave", func(u *ui) {
			if n := b.count(joinTestOp); n != 1 {
				failf("asked %d times", n)
			}
			b.emit(in(model.CallStateActive))
			b.emit(in(model.CallStateEnded))
		}),
		joinTestBarIs(joinTestBarText), // it goes on without us
		camDo("somebody rings us", func(u *ui) {
			b.emit(voiceTestCall(model.CallStateRinging, func(c *model.Call) { c.ID, c.Direction = "v1", model.CallIncoming }))
		}),
		joinTestBarIs(""), // the card asks
		camDo("not now", func(u *ui) { b.emit(in(model.CallStateIdle)) }),
		joinTestBarIs(joinTestBarText),
		camDo("over", func(u *ui) { send(func(n *model.CallNotice) { n.Over = true }) }),
		joinTestBarIs(""),
		joinTestDo("which is news", func(u *ui, ctl *callCtl) {
			ctl.notice(joinTestNotice("v3", func(n *model.CallNotice) { n.Caller, n.At = "", time.Unix(3000, 0) }))
			ctl.notice(joinTestNotice("v2", func(n *model.CallNotice) { n.At = time.Unix(2000, 0) }))
			if s := joinTestSays(u); s != "Voice chat in progress [Join true]" || ctl.voice.open[groupTestID].CallID != "v3" {
				failf("%q %+v", s, ctl.voice.open)
			}
			ctl.notice(joinTestNotice("v2", func(n *model.CallNotice) { n.Over = true }))
			if joinTestSays(u) == "" {
				failf("the end of an older one")
			}
			for _, mod := range []func(*model.CallNotice){
				func(n *model.CallNotice) { n.VoiceChat = false },
				func(n *model.CallNotice) { n.Group = false },
				func(n *model.CallNotice) { n.CallID = "" },
			} {
				ctl.voice.open = nil
				ctl.notice(joinTestNotice("v4", mod))
				if len(ctl.voice.open) != 0 {
					failf("%+v", ctl.voice.open)
				}
			}
			ctl.notice(joinTestNotice("v5", nil))
			ctl.reset() // logout
			if joinTestSays(u) != "" || len(ctl.voice.open) != 0 {
				failf("stays after a logout")
			}
			ctl.down = true
			ctl.notice(joinTestNotice("v5", nil))
			ctl.joinVoiceChat("v5")
			ctl.down = false
			if len(ctl.voice.open) != 0 || b.count("join:v5:"+groupTestID) != 0 {
				failf("after quitting")
			}
		}),
	)...)
}

// The voice chat button of a group joins the one that runs, and starts another
// once that is over.
func TestVoiceChatButtonJoins(t *testing.T) {
	b, _ := joinTestSetup(t)
	idle := func(u *ui) bool { return !callCtlOf(u.c.host()).placing }
	b.setErr(joinTestOp, fmt.Errorf("x: %w", model.ErrVoiceChatOver))
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(groupTestID),
		joinTestDo("press", func(u *ui, ctl *callCtl) {
			ctl.notice(joinTestNotice("v1", nil))
			groupTestHeader(u, headerVoiceChat).Emit("clicked")
		}),
		uiStep{"over", func(u *ui) bool { return idle(u) && callTestToast(u) == "The voice chat is over" }},
		camDo("again", func(u *ui) {
			if s := joinTestSays(u); s != "" || b.count(joinTestOp) != 1 || b.count(voiceTestOp) != 0 {
				failf("bar %q, %v", s, b.opList())
			}
			groupTestHeader(u, headerVoiceChat).Emit("clicked")
		}),
		uiStep{"a new one", func(u *ui) bool { return idle(u) && b.count(voiceTestOp) == 1 }},
	)...)
}

func TestVoiceChatJoinFails(t *testing.T) {
	b, s := joinTestSetup(t)
	st := steps(stepLoaded, stepOpen(groupTestID), joinTestDo("runs", func(_ *ui, ctl *callCtl) { ctl.notice(joinTestNotice("v1", nil)) }))
	for _, c := range []struct {
		err  error
		want string
	}{
		{fmt.Errorf("403: %w", model.ErrVoiceChatRefused), "WhatsApp didn't let you in. Somebody in the voice chat has to invite you."},
		{fmt.Errorf("busy: %w", model.ErrNotAllowed), "A call is already in progress"},
		{fmt.Errorf("net: %w", model.ErrOffline), "You're offline"},
		{errors.New("boom"), "Couldn't join the voice chat"},
	} {
		st = append(st,
			joinTestDo("try", func(_ *ui, ctl *callCtl) { b.setErr(joinTestOp, c.err); ctl.joinVoiceChat("v1") }),
			uiStep{c.want, func(u *ui) bool { return callTestToast(u) == c.want && joinTestSays(u) == joinTestBarText }})
	}
	gate := make(chan struct{})
	ringing := voiceTestCall(model.CallStateRinging, func(c *model.Call) { c.ID, c.Direction = "v1", model.CallIncoming })
	st = append(st,
		joinTestDo("let in, and then not", func(u *ui, ctl *callCtl) {
			ctl.apply(voiceTestCall(model.CallStateEnded, func(c *model.Call) { c.ID, c.EndReason = "v1", model.CallEndJoinRefused }))
			if callTestToast(u) != voiceJoinRefused() {
				failf("%q", callTestToast(u))
			}
			ctl.joinVoiceChat("gone")
			if callTestToast(u) != "The voice chat is over" {
				failf("%q", callTestToast(u))
			}
			b.setGate(joinTestOp, gate)
			ctl.joinVoiceChat("v1")
			ctl.apply(ringing) // somebody rings us from it meanwhile
			ctl.updateNotification(ringing)
			if s.rings != 0 || len(s.notes) != 1 {
				failf("%d rings, %+v", s.rings, s.notes)
			}
			close(gate)
		}),
		// We did not get in: now it rings.
		uiStep{"rings", func(u *ui) bool {
			return s.rings == 1 && len(s.notes) == 2 && s.notes[1].Title == "Voice chat invitation"
		}},
		joinTestDo("answer it", func(u *ui, ctl *callCtl) { ctl.joinVoiceChat("v1") }),
		uiStep{"answered", func(u *ui) bool { return b.count("answer") == 1 }},
		joinTestDo("logged out while asking", func(u *ui, ctl *callCtl) {
			gate = make(chan struct{})
			b.setGate(joinTestOp, gate)
			ctl.reset()
			ctl.notice(joinTestNotice("v1", nil))
			ctl.joinVoiceChat("v1")
			ctl.reset()
			u.c.toast("")
			close(gate)
		}),
		uiStep{"asked", func(u *ui) bool { return b.count(joinTestOp) == 6 }},
		joinTestDo("nothing is left", func(u *ui, ctl *callCtl) {
			if ctl.placing || ctl.voice.asking != "" || callTestToast(u) != "" {
				failf("%v %q %q", ctl.placing, ctl.voice.asking, callTestToast(u))
			}
		}),
	)
	runUISteps(t, b, Options{}, steps(st)...)
}

// The announcement has a button to join, on the desktop and in the window.
func TestVoiceChatNoticeJoins(t *testing.T) {
	b, s := joinTestSetup(t)
	shown := func(u *ui) bool {
		return u.toastBtn != nil && u.toastBtn.root.RevealChild() && u.toastBtn.root.CanTarget()
	}
	idle := func(u *ui) bool { return !callCtlOf(u.c.host()).placing }
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		joinTestDo("a notification", func(u *ui, ctl *callCtl) {
			ctl.notice(joinTestNotice("v1", nil))
			if len(s.notes) != 1 || s.notes[0] != (callNotice{ID: "call:v1", Title: "Voice chat started", Body: "Group · Ana", CallID: "v1", ChatJID: groupTestID, Join: true, Quiet: true}) || s.notes[0].answer() != "Join" {
				failf("%+v", s.notes)
			}
			u.app.ActivateAction(actionCallJoin, glib.NewVariantString("v0")) // of an earlier run
			if callTestToast(u) != "The voice chat is over" || !idle(u) {
				failf("toast %q", callTestToast(u))
			}
			u.window.SetVisible(false)
			ctl.joinFromNotification("v1")
			if !u.window.Visible() || len(s.withdrawn) != 1 || idle(u) {
				failf("visible %v, withdrawn %q", u.window.Visible(), s.withdrawn)
			}
		}),
		uiStep{"joined", func(u *ui) bool { return idle(u) && b.count(joinTestOp) == 1 }},
		joinTestDo("late", func(u *ui, ctl *callCtl) {
			ctl.notice(joinTestNotice("v2", func(n *model.CallNotice) { n.At, n.Late = time.Unix(2000, 0), true }))
			s.active = true
			ctl.notice(joinTestNotice("v2", func(n *model.CallNotice) { n.At, n.Late = time.Unix(2000, 0), true }))
			if len(s.notes) != 1 || shown(u) || ctl.voice.open[groupTestID].CallID != "v2" {
				failf("%+v %+v", s.notes, ctl.voice.open)
			}
			u.c.toast("before")
			ctl.notice(joinTestNotice("v3", func(n *model.CallNotice) { n.At = time.Unix(3000, 0) }))
			if !shown(u) || u.toastBox.RevealChild() || u.toastBtn.text.Text() != "Voice chat started · Group · Ana" || u.toastBtn.btn.Label() != "Join" || s.pending(toastActionStays) != 1 {
				failf("shown %v, plain %v", shown(u), u.toastBox.RevealChild())
			}
			u.toastBtn.btn.Emit("clicked")
			if shown(u) || idle(u) || s.pending(toastActionStays) != 0 || !u.toastBox.RevealChild() {
				failf("shown %v, idle %v", shown(u), idle(u))
			}
		}),
		uiStep{"joined from the window", func(u *ui) bool { return idle(u) && b.count("join:v3:"+groupTestID) == 1 }},
		joinTestDo("it goes away", func(u *ui, ctl *callCtl) {
			for i, gone := range []func(id string){
				func(id string) { ctl.notice(joinTestNotice(id, func(n *model.CallNotice) { n.Over = true })) },
				func(id string) { ctl.apply(voiceTestCall(model.CallStateActive, func(c *model.Call) { c.ID = id })) },
				func(string) { ctl.reset() },
				func(string) { s.fire(toastActionStays) },
				func(string) { u.c.toast("something else") },
			} {
				id := fmt.Sprint("w", i)
				ctl.apply(model.Call{State: model.CallStateIdle})
				ctl.notice(joinTestNotice(id, func(n *model.CallNotice) { n.At = time.Unix(int64(4000+i), 0) }))
				if !shown(u) {
					failf("%d is not shown", i)
				}
				if gone(id); shown(u) || s.pending(toastActionStays) != 0 {
					failf("%d stays", i)
				}
			}
			if (*Host)(nil).toastAction("x", "y", nil) {
				failf("no window, but a button")
			}
			u.loggingOut.busy = true
			if u.c.host().toastAction("x", "y", nil) || shown(u) {
				failf("while logging out")
			}
			u.loggingOut.busy = false
			if !u.c.host().toastAction("x", "y", nil) {
				failf("not shown")
			}
			u.toastBtn.btn.Emit("clicked") // which does nothing
			if shown(u) {
				failf("stays")
			}
		}),
		stepOpen(groupTestID),
		joinTestDo("in its own chat", func(u *ui, ctl *callCtl) {
			ctl.notice(joinTestNotice("x1", func(n *model.CallNotice) { n.At = time.Unix(5000, 0) }))
			if shown(u) || callTestToast(u) != "Voice chat started · Group · Ana" || joinTestSays(u) != joinTestBarText {
				failf("shown %v, toast %q, bar %q", shown(u), callTestToast(u), joinTestSays(u))
			}
		}),
	)...)
}

// Windows' own notifications have the button, too.
func TestVoiceChatNativeToast(t *testing.T) {
	r := installToastRecorder(t)
	b, _ := joinTestSetup(t)
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		joinTestDo("announced", func(u *ui, ctl *callCtl) {
			ctl.notice(joinTestNotice("v1", nil))
			want := notify.Options{ID: "call:v1", Session: u.toastSession, Title: "Voice chat started", Body: "Group · Ana", ChatID: groupTestID, CallID: "v1", Join: true, Quiet: true}
			if shown, _ := r.list(); len(shown) != 1 || shown[0] != want {
				failf("%+v", shown)
			}
			r.handler(notify.Action{Kind: notify.JoinCall, Session: u.toastSession, ChatID: groupTestID, CallID: "v1"})
		}),
		uiStep{"joined", func(u *ui) bool { return b.count(joinTestOp) == 1 }},
	)...)
}

// A backend that cannot join has no bar and no button.
func TestVoiceChatWithoutJoining(t *testing.T) {
	b, s, _ := groupTestSetup(t, 4)
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(groupTestID),
		joinTestDo("announced", func(u *ui, ctl *callCtl) {
			ctl.notice(joinTestNotice("v1", nil))
			if joinTestSays(u) != "" || len(s.notes) != 1 || s.notes[0].CallID != "" {
				failf("%q %+v", joinTestSays(u), s.notes)
			}
			ctl.joinVoiceChat("v1")
			if callTestToast(u) != "Calls aren't available" {
				failf("%q", callTestToast(u))
			}
		}),
	)...)
}

// For looking at (W4L_SHOTS_DIR): the bar and the announcement.
func TestVoiceChatJoinShots(t *testing.T) {
	dir := os.Getenv("W4L_SHOTS_DIR")
	if dir == "" {
		t.Skip("W4L_SHOTS_DIR not set")
	}
	for _, theme := range []string{"dark", "light"} {
		for _, sz := range []struct{ w, h, pc int }{{1280, 800, 100}, {701, 498, 100}, {1000, 800, 150}} {
			t.Setenv("W4L_TEST_WINDOW", fmt.Sprintf("%dx%d", sz.w, sz.h))
			b := newCallSheetBackend(t)
			save := func(name string) []uiStep {
				return steps(sbStepPainted(20), uiStep{"save " + name, func(u *ui) bool {
					path := filepath.Join(dir, fmt.Sprintf("voice-%s-%s-%dx%d-%d.png", name, theme, sz.w, sz.h, sz.pc))
					return saveWidgetPNG(u.window, sz.w, sz.h, path) == nil // else between two paints
				}})
			}
			long := "Maximiliane Alexandra von Hohenstein-Wittelsbach (Vermietung)"
			runUISteps(t, b, Options{Theme: theme}, steps(
				patient(stepLoaded, 3), sbStepScale(sz.pc), stepOpenSlow(fake.GroupChatID), sbStepNoPointer,
				joinTestDo("runs", func(u *ui, ctl *callCtl) {
					n := joinTestNotice("v1", func(n *model.CallNotice) { n.ChatJID, n.Name = fake.GroupChatID, "Family" })
					ctl.noteVoiceChat(n)
					ctl.joinNotice("Voice chat started · Family · Ana", "v1")
				}),
				save("1-bar"),
				joinTestDo("asking", func(u *ui, ctl *callCtl) {
					ctl.noteVoiceChat(joinTestNotice("v2", func(n *model.CallNotice) {
						n.ChatJID, n.Caller, n.At = fake.GroupChatID, long, time.Unix(2000, 0)
					}))
					ctl.voice.asking = "v2"
					ctl.joinNotice("Voice chat started · "+long+" · "+long, "v2")
					ctl.renderVoice()
				}),
				save("2-asking"), sbStepScale(100))...)
		}
	}
}
