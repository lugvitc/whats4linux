// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

const (
	linkTestVoice = "https://call.whatsapp.com/voice/AAAAAAAAAAAAAAAAAAAAAA"
	linkTestVideo = "https://call.whatsapp.com/video/BBBBBBBBBBBBBBBBBBBBBB"
	linkTestID    = "link1"
)

var _ model.CallLinkService = (*linkTestBackend)(nil)

// linkTestBackend is groupTestBackend with call links: "link:new:<video>",
// "link:look", "link:join" and "link:admit:<id>:<yes>" are its operations.
type linkTestBackend struct {
	*groupTestBackend
	info model.CallLinkInfo
	made string
	urls []string // of link:look and link:join
	late error    // the context's error when link:join returned
}

func (b *linkTestBackend) CreateCallLink(ctx context.Context, video bool) (string, error) {
	err := b.op(fmt.Sprintf("link:new:%v", video))
	return b.made, errors.Join(err, ctx.Err())
}

func (b *linkTestBackend) CallLinkInfo(ctx context.Context, url string) (model.CallLinkInfo, error) {
	b.heard(url)
	err := b.op("link:look")
	b.cmu.Lock()
	defer b.cmu.Unlock()
	return b.info, errors.Join(err, ctx.Err())
}

func (b *linkTestBackend) JoinCallLink(ctx context.Context, url string) error {
	b.heard(url)
	err := b.op("link:join")
	b.cmu.Lock()
	defer b.cmu.Unlock()
	b.late = ctx.Err()
	return err
}

func (b *linkTestBackend) AdmitToCall(_ context.Context, call, id string, admit bool) error {
	return b.on(call, fmt.Sprintf("link:admit:%s:%v", id, admit))
}

func (b *linkTestBackend) heard(url string) {
	b.cmu.Lock()
	b.urls = append(b.urls, url)
	b.cmu.Unlock()
}

func (b *linkTestBackend) is(info model.CallLinkInfo) {
	b.cmu.Lock()
	b.info = info
	b.cmu.Unlock()
}

func linkTestSetup(t *testing.T) (*linkTestBackend, *callTestSeams, *[]string) {
	b, s, said := groupTestSetup(t, 4)
	s.active = true
	return &linkTestBackend{groupTestBackend: b, made: linkTestVoice}, s, said
}

// linkTestOpen clicks a link and returns the dialog in a pointer that the steps
// after it can use.
func linkTestOpen(url string, d **callLinkDialog) uiStep {
	return camDo("click "+url, func(u *ui) {
		if *d = showCallLinkDialog(u.c.host(), url); *d == nil {
			failf("no dialog, toast %q", callTestToast(u))
		}
	})
}

// linkTestSays is what the dialog shows.
func linkTestSays(d *callLinkDialog) string {
	parts := []string{d.pages.VisibleChildName()}
	switch parts[0] {
	case "failed":
		parts = append(parts, d.problem.Text())
	case "ready":
		for _, l := range []*gtk.Label{d.kind, d.creator, d.approval} {
			if l.Visible() {
				parts = append(parts, l.Text())
			}
		}
		if d.camera.root.Visible() {
			parts = append(parts, fmt.Sprint("camera ", d.camera.sw.Active()))
		}
	}
	if d.errLabel.Visible() {
		parts = append(parts, d.errLabel.Text())
	}
	if d.join.Visible() {
		parts = append(parts, fmt.Sprintf("[%s %v]", d.join.Label(), d.join.Sensitive()))
	}
	return strings.Join(parts, " | ")
}

// linkTestWait waits until the dialog shows want.
func linkTestWait(d **callLinkDialog, want string) uiStep {
	since := time.Time{}
	return uiStep{want, func(*ui) bool {
		got := linkTestSays(*d)
		if since.IsZero() {
			since = time.Now()
		}
		if got != want && time.Since(since) > 5*time.Second {
			failf("shows %q, want %q", got, want)
		}
		return got == want
	}}
}

func linkTestCall(state string, mod func(*model.Call)) model.Call {
	c := model.Call{ID: linkTestID, Direction: model.CallOutgoing, State: state, Group: &model.CallGroup{Link: true}}
	if mod != nil {
		mod(&c)
	}
	return c
}

func linkTestVideoCall(c *model.Call) { c.Video = true }

func TestCallLinkDialogJoins(t *testing.T) {
	b, s, said := linkTestSetup(t)
	b.info = model.CallLinkInfo{Creator: "Nora Lind"}
	look, join := make(chan struct{}), make(chan struct{})
	b.setGate("link:look", look)
	b.setGate("link:join", join)
	var d *callLinkDialog
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("nothing asked before the click", func(u *ui) {
			if len(b.opList()) != 0 {
				failf("%q", b.opList())
			}
		}),
		linkTestOpen(linkTestVoice, &d),
		linkTestWait(&d, "loading | [Join false]"),
		camDo("keys join nothing", func(u *ui) {
			if !d.cancel.HasFocus() && u.window.Focus() == nil {
				failf("no focus in the dialog")
			}
			d.join.Emit("clicked")
			d.look()
			d.submit()
			if showCallLinkDialog(u.c.host(), linkTestVoice) != nil {
				failf("two dialogs")
			}
			close(look)
		}),
		linkTestWait(&d, "ready | Voice call | Link from Nora Lind | [Join true]"),
		camDo("read out", func(u *ui) {
			if !slices.Contains(*said, "Voice call, Link from Nora Lind") {
				failf("%q", *said)
			}
			if b.count("link:look") != 1 || b.count("link:join") != 0 {
				failf("%q", b.opList())
			}
			d.join.Emit("clicked")
		}),
		linkTestWait(&d, "ready | Voice call | Link from Nora Lind | [Joining… false]"),
		camDo("nothing else can be placed", func(u *ui) {
			d.submit()
			startVoiceChat(u.c.host(), model.Chat{ID: groupTestID, Kind: model.ChatGroup})
			if callTestToast(u) != "A call is already in progress" {
				failf("toast %q", callTestToast(u))
			}
			close(join)
		}),
		uiStep{"closed", func(u *ui) bool { return d.closed }},
		camDo("joined once, no camera", func(u *ui) {
			ctl := callCtlOf(u.c.host())
			if ctl.placing || ctl.camWish || callLinkStateOf(u.c.host()).modal != nil {
				failf("placing %v, camera %v", ctl.placing, ctl.camWish)
			}
			if b.count("link:join") != 1 || !slices.Equal(b.urls, []string{linkTestVoice, linkTestVoice}) {
				failf("%q %q", b.opList(), b.urls)
			}
			if b.count("camera:true") != 0 || b.count("hangup") != 0 || s.rings != 0 {
				failf("%q", b.opList())
			}
		}),
	)...)
}

func TestCallLinkDialogCamera(t *testing.T) {
	b, _, _ := linkTestSetup(t)
	b.info = model.CallLinkInfo{Video: true, Approval: true}
	var d *callLinkDialog
	const ready = "ready | Video call | Somebody in the call has to let you in. | camera "
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		linkTestOpen(linkTestVideo, &d),
		linkTestWait(&d, ready+"false | [Join true]"),
		camDo("join with the camera", func(u *ui) {
			d.camera.sw.SetActive(true)
			d.join.Emit("clicked")
		}),
		uiStep{"closed", func(u *ui) bool { return d.closed }},
		camDo("the call comes", func(u *ui) {
			if b.count("camera:true") != 0 || !callCtlOf(u.c.host()).camWish {
				failf("the camera has no call yet: %q", b.opList())
			}
			b.setGate("camera:true", make(chan struct{})) // until we are let in
			b.emit(linkTestCall(model.CallStateWaitingRoom, linkTestVideoCall))
		}),
		camWait("it waits as we do", "Your camera turns on when the call connects | Turn camera off"),
		camDo("only once", func(u *ui) { b.emit(linkTestCall(model.CallStateConnecting, linkTestVideoCall)) }),
		camWait("connecting", "Turning your camera on… | Turn camera off"),
		camDo("asked once", func(u *ui) {
			if b.count("camera:true") != 1 {
				failf("%q", b.opList())
			}
			b.emit(linkTestCall(model.CallStateEnded, linkTestVideoCall))
		}),
		uiStep{"over", func(u *ui) bool { return !callInProgress(callCtlOf(u.c.host()).call) }},

		linkTestOpen(linkTestVideo, &d),
		linkTestWait(&d, ready+"false | [Join true]"), // it does not remember
		camDo("join without", func(u *ui) {
			b.emit(linkTestCall(model.CallStateWaitingRoom, func(c *model.Call) { c.ID, c.Video = "link2", true }))
			callCtlOf(u.c.host()).call = model.Call{State: model.CallStateIdle}
			d.join.Emit("clicked")
		}),
		uiStep{"closed again", func(u *ui) bool { return d.closed }},
		camWait("the camera stays off", camOffCard),
		camDo("not asked", func(u *ui) {
			if b.count("camera:true") != 1 {
				failf("%q", b.opList())
			}
		}),
	)...)
}

// The wish for the camera is for one call only.
func TestCallLinkCameraWish(t *testing.T) {
	b, _, _ := linkTestSetup(t)
	video := func(id, state string, link bool) model.Call {
		return linkTestCall(state, func(c *model.Call) { c.ID, c.Video, c.Group.Link = id, true, link })
	}
	seen := func(id string) uiStep {
		return uiStep{"call " + id, func(u *ui) bool { return callCtlOf(u.c.host()).call.ID == id }}
	}
	none := camDo("no camera", func(u *ui) {
		if ctl := callCtlOf(u.c.host()); ctl.camWish || b.count("camera:true") != 0 {
			failf("wish %v, %q", ctl.camWish, b.opList())
		}
	})
	wish := func(c model.Call) uiStep {
		return camDo("wish, then "+c.ID, func(u *ui) {
			callCtlOf(u.c.host()).wishCamera()
			b.emit(c)
		})
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		wish(video("other", model.CallStateActive, false)), seen("other"), none,
		camDo("already another call", func(u *ui) { callCtlOf(u.c.host()).wishCamera() }), none,
		camDo("it ends", func(u *ui) { b.emit(video("over", model.CallStateEnded, false)) }), seen("over"),
		wish(video("ended", model.CallStateEnded, true)), seen("ended"), none,
		camDo("logged out", func(u *ui) {
			ctl := callCtlOf(u.c.host())
			ctl.wishCamera()
			ctl.reset()
		}), none,
		camDo("here already", func(u *ui) { b.emit(video("here", model.CallStateActive, true)) }), seen("here"),
		camDo("at once", func(u *ui) { callCtlOf(u.c.host()).wishCamera() }),
		uiStep{"on", func(u *ui) bool { return b.count("camera:true") == 1 }},
	)...)
}

func TestCallLinkDialogFailures(t *testing.T) {
	b, _, said := linkTestSetup(t)
	var d *callLinkDialog
	offline := fmt.Errorf("x: %w", model.ErrOffline)
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("offline", func(u *ui) { b.setErr("link:look", offline) }),
		linkTestOpen(linkTestVoice, &d),
		linkTestWait(&d, "failed | You're offline | [Try again true]"),
		camDo("try again", func(u *ui) {
			if !slices.Contains(*said, "You're offline") {
				failf("%q", *said)
			}
			b.setErr("link:look", nil)
			d.join.Emit("clicked")
		}),
		linkTestWait(&d, "ready | Voice call | [Join true]"),
		camDo("full", func(u *ui) {
			b.setErr("link:join", fmt.Errorf("x: %w", model.ErrCallFull))
			d.join.Emit("clicked")
		}),
		linkTestWait(&d, "ready | Voice call | This call is full | [Join true]"),
		camDo("a call began meanwhile", func(u *ui) {
			ctl := callCtlOf(u.c.host())
			if ctl.placing || !slices.Contains(*said, "This call is full") {
				failf("placing %v, %q", ctl.placing, *said)
			}
			ctl.call = callTestWith(callTestRinging("in", callTestAlice), model.CallStateActive)
			d.join.Emit("clicked")
			if got := linkTestSays(d); got != "ready | Voice call | A call is already in progress | [Join true]" || b.count("link:join") != 1 {
				failf("%q %q", got, b.opList())
			}
			ctl.call = model.Call{State: model.CallStateIdle}
			b.setErr("link:join", errors.New("no idea"))
			d.join.Emit("clicked")
		}),
		linkTestWait(&d, "ready | Voice call | Couldn't join the call | [Join true]"),
		camDo("then it works", func(u *ui) {
			b.setErr("link:join", nil)
			d.join.Emit("clicked")
		}),
		uiStep{"closed", func(u *ui) bool { return d.closed }},

		camDo("expired", func(u *ui) { b.setErr("link:look", fmt.Errorf("x: %w", model.ErrCallLinkInvalid)) }),
		linkTestOpen(linkTestVoice, &d),
		linkTestWait(&d, "failed | This call link doesn't work any more. Ask for a new one."),
		camDo("cancel", func(u *ui) {
			d.cancel.Emit("clicked")
			if !d.closed || b.count("link:join") != 3 {
				failf("%v %q", d.closed, b.opList())
			}
			d.look() // a click that came with it
			if d.busy {
				failf("asked by a closed dialog")
			}
		}),
		camDo("in a call", func(u *ui) {
			callCtlOf(u.c.host()).placing = true
			if showCallLinkDialog(u.c.host(), linkTestVoice) != nil || callTestToast(u) != "A call is already in progress" {
				failf("toast %q", callTestToast(u))
			}
		}),
	)...)
}

// Closing the dialog calls joining off, also when WhatsApp was faster.
func TestCallLinkDialogClosed(t *testing.T) {
	b, _, _ := linkTestSetup(t)
	var d *callLinkDialog
	gate := make(chan struct{})
	ready := linkTestWait(&d, "ready | Voice call | [Join true]")
	idle := uiStep{"answered", func(u *ui) bool { return !d.busy }}
	leave := func(err error) uiStep {
		return camDo("close while joining", func(u *ui) {
			gate = make(chan struct{})
			b.setErr("link:join", err)
			b.setGate("link:join", gate)
			b.becomes(linkTestCall(model.CallStateActive, nil))
			d.join.Emit("clicked")
			d.modal.close()
			close(gate)
		})
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		linkTestOpen(linkTestVoice, &d), ready, leave(nil), idle,
		uiStep{"hung up", func(u *ui) bool { return b.count("hangup") == 1 }},
		camDo("free again", func(u *ui) {
			b.cmu.Lock()
			defer b.cmu.Unlock()
			if callCtlOf(u.c.host()).placing || !errors.Is(b.late, context.Canceled) {
				failf("placing, or the context still ran: %v", b.late)
			}
			b.errs["hangup"] = errors.New("too late")
		}),
		linkTestOpen(linkTestVoice, &d), ready, leave(nil), idle,
		uiStep{"hung up again", func(u *ui) bool { return b.count("hangup") == 2 }},
		linkTestOpen(linkTestVoice, &d), ready, leave(context.Canceled), idle,
		camDo("nothing to hang up", func(u *ui) {
			if b.count("hangup") != 2 {
				failf("%q", b.opList())
			}
		}),
		linkTestOpen(linkTestVoice, &d), ready,
		camDo("log out while joining", func(u *ui) {
			gate = make(chan struct{})
			b.setErr("link:join", nil)
			b.setGate("link:join", gate)
			d.join.Emit("clicked")
			for _, e := range extensions.events[model.EventLoggedOut] {
				if e.id == "call-links" || e.id == "call-reset" {
					e.fn(u.c.host(), model.Event{Type: model.EventLoggedOut})
				}
			}
			if !d.closed {
				failf("the dialog stayed")
			}
			callCtlOf(u.c.host()).placing = true // by the next account
			close(gate)
		}), idle,
		camDo("the next account is left alone", func(u *ui) {
			if !callCtlOf(u.c.host()).placing || b.count("hangup") != 2 {
				failf("%q", b.opList())
			}
			callCtlOf(u.c.host()).placing = false
		}),
		camDo("closed while it looks", func(u *ui) {
			gate = make(chan struct{})
			b.setGate("link:look", gate)
			d = showCallLinkDialog(u.c.host(), linkTestVoice)
			d.modal.close()
			close(gate)
		}), idle,
		camDo("nothing shown", func(u *ui) {
			if d.info != nil {
				failf("shown in a closed dialog")
			}
		}),
	)...)
}

// Where a click on a link goes.
func TestCallLinkClicks(t *testing.T) {
	b, _, _ := linkTestSetup(t)
	var browser []string
	click := func(u *ui, url string) {
		openChatLink(u.c.host(), url, func(l string) { browser = append(browser, l) })
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("not ours", func(u *ui) {
			other := []string{"https://call.whatsapp.com/voice/short", linkTestVoice + "?x=1", "http" + strings.TrimPrefix(linkTestVoice, "https"), "https://example.org/"}
			for _, url := range other {
				click(u, url)
			}
			if !slices.Equal(browser, other) || len(b.opList()) != 0 {
				failf("%q %q", browser, b.opList())
			}
		}),
		camDo("ours", func(u *ui) {
			click(u, linkTestVideo)
			if len(browser) != 4 || callLinkStateOf(u.c.host()).modal == nil {
				failf("%q", browser)
			}
			callLinkStateOf(u.c.host()).modal.close()
		}),
		camDo("in an event", func(u *ui) {
			d := newEventDetails(u.c.host(), model.CalendarEvent{ID: "e", ChatID: callTestAlice, Title: "Weekly", StartAt: time.Now(), JoinLink: linkTestVideo})
			pressed := false
			walkTestWidgets(d.body, func(w gtk.Widgetter) {
				if btn, ok := w.(*gtk.Button); ok && btn.HasCSSClass("event-link") {
					btn.Emit("clicked")
					pressed = true
				}
			})
			if !pressed || callLinkStateOf(u.c.host()).modal == nil {
				failf("pressed %v", pressed)
			}
		}),
	)...)
}

// Without the capability links open in the browser and none can be made.
func TestCallLinksUnavailable(t *testing.T) {
	b, _, _ := groupTestSetup(t, 4)
	var browser []string
	runUISteps(t, b, Options{}, steps(stepLoaded, stepTab(callsTabID), camDo("no links", func(u *ui) {
		openChatLink(u.c.host(), linkTestVoice, func(l string) { browser = append(browser, l) })
		if !slices.Equal(browser, []string{linkTestVoice}) {
			failf("%q", browser)
		}
		tab := visibleCalls(u.c.host())
		tab.setMode(callsNew)
		if tab.link.Sensitive() || tab.link.TooltipText() != "Call links are unavailable on this device" || newCallLink(u.c.host()) != nil {
			failf("offered: %q", tab.link.TooltipText())
		}
	}))...)
}

func newLinkTestSays(d *newCallLinkDialog) string {
	parts := []string{d.pages.VisibleChildName()}
	if parts[0] == "made" {
		parts = append(parts, d.link.Text())
	}
	if d.errLabel.Visible() {
		parts = append(parts, d.errLabel.Text())
	}
	return strings.Join(parts, " | ")
}

func TestNewCallLink(t *testing.T) {
	b, _, _ := linkTestSetup(t)
	var d *newCallLinkDialog
	open := camDo("open", func(u *ui) {
		if d = openNewCallLink(u.c.host()); d == nil {
			failf("no dialog")
		}
	})
	wait := func(want string) uiStep {
		return uiStep{want, func(u *ui) bool { return newLinkTestSays(d) == want }}
	}
	// press activates the shortcut with this label.
	press := func(u *ui, label string) {
		found := false
		walkTestWidgets(d.pages, func(w gtk.Widgetter) {
			btn, ok := w.(*gtk.Button)
			if !ok || found {
				return
			}
			walkTestWidgets(btn, func(w gtk.Widgetter) {
				if l, ok := w.(*gtk.Label); ok && l.Text() == label {
					found = true
				}
			})
			if found {
				btn.Emit("clicked")
			}
		})
		if !found {
			failf("no %q", label)
		}
	}
	gate := make(chan struct{})
	runUISteps(t, b, Options{}, steps(
		stepLoaded, stepTab(callsTabID),
		camDo("the entry above the contacts", func(u *ui) {
			tab := visibleCalls(u.c.host())
			tab.setMode(callsNew)
			if !tab.link.Visible() || !tab.link.Sensitive() || tab.link.TooltipText() != "" {
				failf("not offered")
			}
			tab.link.Emit("clicked")
			if callLinkStateOf(u.c.host()).modal == nil {
				failf("no dialog")
			}
			tab.link.Emit("clicked")
			callLinkStateOf(u.c.host()).modal.close()
			tab.setMode(callsHome)
		}),
		open,
		camDo("refused", func(u *ui) {
			b.setErr("link:new:false", fmt.Errorf("x: %w", model.ErrCallLinkRefused))
			press(u, "Voice call")
		}),
		wait("choose | WhatsApp refused this. Try again later, or use your phone."),
		camDo("no idea why not", func(u *ui) {
			b.setErr("link:new:true", errors.New("no idea"))
			press(u, "Video call")
		}),
		wait("choose | Couldn't make a call link"),
		camDo("it works", func(u *ui) {
			b.setErr("link:new:true", nil)
			b.setGate("link:new:true", gate)
			press(u, "Video call")
			d.create(true) // a double click
		}),
		wait("making"),
		camDo("made", func(u *ui) { close(gate) }),
		wait("made | "+linkTestVoice),
		camDo("copy", func(u *ui) {
			if n := b.count("link:new:true"); n != 2 {
				failf("%d links", n)
			}
			press(u, "Copy link")
			if callTestToast(u) != "Link copied" || d.closed {
				failf("toast %q", callTestToast(u))
			}
		}),
		camDo("in another call", func(u *ui) { b.emit(callTestWith(callTestRinging("c", callTestAlice), model.CallStateActive)) }),
		uiStep{"active", func(u *ui) bool { return callInProgress(callCtlOf(u.c.host()).call) }},
		camDo("the link is not lost", func(u *ui) {
			press(u, "Join call")
			if d.closed || newLinkTestSays(d) != "made | "+linkTestVoice || callTestToast(u) != "A call is already in progress" {
				failf("closed %v, %q, toast %q", d.closed, newLinkTestSays(d), callTestToast(u))
			}
			b.emit(callTestWith(callTestRinging("c", callTestAlice), model.CallStateEnded))
		}),
		uiStep{"that is over", func(u *ui) bool { return !callInProgress(callCtlOf(u.c.host()).call) }},
		camDo("join it", func(u *ui) {
			press(u, "Join call")
			if !d.closed || callLinkStateOf(u.c.host()).modal == nil {
				failf("closed %v", d.closed)
			}
			callLinkStateOf(u.c.host()).modal.close()
			if n := b.count("link:join"); n != 0 {
				failf("joined without asking")
			}
		}),
		open,
		camDo("another", func(u *ui) { press(u, "Video call") }),
		wait("made | "+linkTestVoice),
		camDo("send", func(u *ui) {
			press(u, "Send link in a chat")
			picker := forwardStateOf(u.c.host()).dialog
			if !d.closed || picker == nil || picker.link != linkTestVoice {
				failf("no picker")
			}
			picker.modal.close()
		}),
		open,
		camDo("closed while it is made", func(u *ui) {
			gate = make(chan struct{})
			b.setGate("link:new:false", gate)
			press(u, "Voice call")
			d.modal.close()
			d.create(true)
			close(gate)
		}),
		uiStep{"answered", func(u *ui) bool { return !d.busy }},
		camDo("not shown", func(u *ui) {
			if got := newLinkTestSays(d); got != "making" {
				failf("%q", got)
			}
		}),
	)...)
}

// linkLogBackend has the call of a link in its history.
type linkLogBackend struct {
	*linkTestBackend
	video bool
}

func (b linkLogBackend) CallHistory(string, int) ([]model.CallRecord, error) {
	return []model.CallRecord{{ID: "l", PeerJID: "ABC@call", Direction: model.CallOutgoing, State: "ended", Video: b.video, StartedAt: time.Now(), EndedAt: time.Now()}}, nil
}
func (b linkLogBackend) CallFavorites() ([]string, error)   { return nil, nil }
func (b linkLogBackend) SetCallFavorite(string, bool) error { return nil }
func (b linkLogBackend) DeleteCalls([]string, bool) error   { return nil }

func TestCallLinkHistory(t *testing.T) {
	b, _, _ := linkTestSetup(t)
	runUISteps(t, linkLogBackend{b, true}, Options{}, steps(
		stepLoaded, stepTab(callsTabID),
		uiStep{"history", func(u *ui) bool { return len(visibleCalls(u.c.host()).recent) == 1 }},
		camDo("a call without anybody to call", func(u *ui) {
			tab := visibleCalls(u.c.host())
			pos := slices.IndexFunc(tab.rows, func(r callListRow) bool { return r.call != nil })
			row := tab.row(tab.rows[pos])
			if tab.name("ABC@call") != "Call link" || gtk.BaseWidget(row).TooltipText() != "" {
				failf("%q, tooltip %q", tab.name("ABC@call"), gtk.BaseWidget(row).TooltipText())
			}
			tab.activate(uint(pos))
			if len(b.opList()) != 0 || callTestToast(u) != "" {
				failf("called: %q, toast %q", b.opList(), callTestToast(u))
			}
			tab.setMode(callsSelect)
			pos = slices.IndexFunc(tab.rows, func(r callListRow) bool { return r.call != nil })
			tab.activate(uint(pos))
			if !tab.selected["l"] {
				failf("cannot be deleted")
			}
		}),
	)...)
}
