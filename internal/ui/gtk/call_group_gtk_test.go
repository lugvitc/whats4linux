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

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

const groupTestID = "grp@g.us"

var _ model.CallGroupService = (*groupTestBackend)(nil)

// groupTestBackend is callTestBackend with group calls.
type groupTestBackend struct {
	*callTestBackend
	members  []model.Member
	loadErr  error
	loadGate chan struct{}
	who      []string // the last PlaceGroupCall's
	ctxErr   error    // of its context when it returned
	frames   map[string]model.VideoFrame
	seqs     map[string]uint64
}

func (b *groupTestBackend) GroupMembers(context.Context, string) ([]model.Member, error) {
	if b.loadGate != nil {
		<-b.loadGate
	}
	return b.members, b.loadErr
}

func (b *groupTestBackend) PlaceGroupCall(ctx context.Context, group string, who []string, video bool) error {
	b.cmu.Lock()
	b.who = who
	b.cmu.Unlock()
	err := b.op(fmt.Sprintf("group:%s:%v", group, video))
	b.cmu.Lock()
	b.ctxErr = ctx.Err()
	b.cmu.Unlock()
	return errors.Join(err, ctx.Err())
}

func (b *groupTestBackend) CallPersonVideo(id string) (model.VideoFrame, uint64) {
	b.cmu.Lock()
	defer b.cmu.Unlock()
	return b.frames[id], b.seqs[id]
}

func (b *groupTestBackend) show(id string, f model.VideoFrame) {
	b.cmu.Lock()
	defer b.cmu.Unlock()
	b.frames[id] = f
	b.seqs[id]++
}

func groupTestMembers(n int) []model.Member {
	out := []model.Member{{JID: "me@s.whatsapp.net", Name: "Me"}}
	for i := range n {
		out = append(out, model.Member{JID: fmt.Sprintf("49170%07d@s.whatsapp.net", i), Name: fmt.Sprintf("Person %02d", i), Phone: fmt.Sprintf("+49 170 %07d", i)})
	}
	return out
}

func groupTestSetup(t *testing.T, members int) (*groupTestBackend, *callTestSeams, *[]string) {
	b, s, said, _ := camSetup(t)
	return &groupTestBackend{callTestBackend: b, members: groupTestMembers(members), frames: map[string]model.VideoFrame{}, seqs: map[string]uint64{}}, s, said
}

func groupTestDialog(u *ui) *groupCallDialog { return groupCallStateOf(u.c.host()).dialog }

func groupTestHeader(u *ui, id string) *gtk.Button {
	for _, e := range u.chatView.header {
		if e.id == id {
			btn, _ := e.widget.(*gtk.Button)
			return btn
		}
	}
	return nil
}

// groupTestOpen opens the dialog with a button of the header, or (id headerCall)
// as calling back does.
func groupTestOpen(id string) []uiStep {
	return []uiStep{
		camDo("press "+id, func(u *ui) {
			btn := groupTestHeader(u, id)
			switch {
			case id == headerCall:
				placeCall(u.c.host(), model.Chat{ID: groupTestID, Name: "Group", Kind: model.ChatGroup})
			case btn == nil || !btn.Visible():
				failf("no %s button on a group", id)
			default:
				btn.Emit("clicked")
			}
			if groupTestDialog(u) == nil {
				failf("no dialog, toast %q", callTestToast(u))
			}
		}),
		{"members", func(u *ui) bool { return groupTestDialog(u).loaded }},
	}
}

// what the dialog says and offers.
func groupTestSays(u *ui) string {
	d := groupTestDialog(u)
	parts := []string{d.stack.VisibleChildName()}
	if d.stack.VisibleChildName() == "empty" {
		parts = append(parts, d.empty.Text())
	}
	parts = append(parts, d.hint.Text(), d.summary.Text(), fmt.Sprintf("%s %v", d.call.Label(), d.call.Sensitive()))
	if d.everybody.Visible() {
		parts = append(parts, d.everybody.Label())
	}
	return strings.Join(parts, "|")
}

func groupTestWant(name, want string) uiStep {
	return camDo(name, func(u *ui) {
		if got := groupTestSays(u); got != want {
			failf("%s: %q, want %q", name, got, want)
		}
	})
}

func TestGroupCallDialog(t *testing.T) {
	b, _, _ := groupTestSetup(t, 4)
	gate := make(chan struct{})
	b.setGate("group:"+groupTestID+":false", gate)
	idle := func(u *ui) bool { return !callCtlOf(u.c.host()).placing }
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(groupTestID),
		uiStep{"self", func(u *ui) bool { return u.c.host().SelfJID() != "" }},
		groupTestOpen(headerCall),
		groupTestWant("everybody but us", "list||4 people|Voice call true|Deselect all"),
		camDo("details", func(u *ui) {
			d := groupTestDialog(u)
			if slices.ContainsFunc(d.shown, func(m model.Member) bool { return strings.HasPrefix(m.JID, "me") }) {
				failf("we are in the list")
			}
			placeCall(u.c.host(), model.Chat{ID: groupTestID, Kind: model.ChatGroup})
			if groupTestDialog(u) != d {
				failf("a second dialog")
			}
			d.toggleEverybody()
		}),
		groupTestWant("nobody", "list|Choose at least 2 people||Voice call false|Select all"),
		camDo("one", func(u *ui) { groupTestDialog(u).toggle(3); groupTestDialog(u).submit(false) }),
		groupTestWant("one is no group call", "list|Choose at least 2 people|1 person|Voice call false|Select all"),
		camDo("search", func(u *ui) { groupTestDialog(u).search.SetText("person 01") }),
		groupTestWant("found", "list|Choose at least 2 people|1 person|Voice call false|Select all"),
		camDo("pick the one found", func(u *ui) {
			d := groupTestDialog(u)
			d.toggle(5) // not in the list
			d.list.Emit("activate", uint(0))
		}),
		groupTestWant("two", "list||2 people|Voice call true|Deselect all"),
		camDo("search in vain", func(u *ui) { groupTestDialog(u).search.SetText("nobody") }),
		groupTestWant("not found", "empty|No members found||2 people|Voice call true"),
		camDo("call", func(u *ui) {
			d := groupTestDialog(u)
			d.search.SetText("")
			d.call.Emit("clicked")
			d.submit(false) // once
			d.toggle(0)
		}),
		groupTestWant("calling", "list||2 people|Calling… false|Select all"),
		camDo("not twice", func(u *ui) {
			d := groupTestDialog(u)
			if d.list.Sensitive() || d.search.Sensitive() || d.everybody.Sensitive() {
				failf("the choice can be changed")
			}
			placeCall(u.c.host(), model.Chat{ID: callTestAlice})
			if callTestToast(u) != "A call is already in progress" {
				failf("toast %q", callTestToast(u))
			}
			close(gate)
		}),
		uiStep{"closed", func(u *ui) bool { return idle(u) && groupTestDialog(u) == nil }},
		camDo("placed", func(u *ui) {
			if want := []string{b.members[2].JID, b.members[4].JID}; !slices.Equal(b.who, want) || b.count("group:"+groupTestID+":false") != 1 {
				failf("called %v, want %v; %v", b.who, want, b.opList())
			}
		}),
	)...)
}

func TestGroupCallDialogFailures(t *testing.T) {
	b, _, _ := groupTestSetup(t, 3)
	op := "group:" + groupTestID + ":true"
	b.setErr(op, fmt.Errorf("x: %w", model.ErrTooFewReachable))
	gate := make(chan struct{})
	said := func(want string) uiStep {
		return uiStep{"error " + want, func(u *ui) bool {
			d := groupTestDialog(u)
			return d.errLabel.Visible() && d.errLabel.Text() == want && d.call.Sensitive() && !callCtlOf(u.c.host()).placing
		}}
	}
	press := camDo("call", func(u *ui) { groupTestDialog(u).call.Emit("clicked") })
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(groupTestID),
		uiStep{"self", func(u *ui) bool { return u.c.host().SelfJID() != "" }},
		groupTestOpen(headerVideoCall),
		groupTestWant("video", "list||3 people|Video call true|Deselect all"),
		press, said("Fewer than 2 of them can be called right now"),
		camDo("another call", func(u *ui) { b.emit(callTestRinging("r", callTestBob)) }),
		uiStep{"rings", func(u *ui) bool { return callInProgress(callCtlOf(u.c.host()).call) }},
		press, said("A call is already in progress"),
		camDo("over", func(u *ui) { b.emit(model.Call{ID: "r", State: model.CallStateIdle}) }),
		uiStep{"quiet", func(u *ui) bool { return !callInProgress(callCtlOf(u.c.host()).call) }},
		camDo("try again", func(u *ui) {
			b.setErr(op, nil)
			b.setGate(op, gate)
			d := groupTestDialog(u)
			d.call.Emit("clicked")
			if d.errLabel.Visible() {
				failf("the old error stays")
			}
		}),
		uiStep{"on its way", func(u *ui) bool { return b.count(op) == 2 }},
		camDo("closed meanwhile: called off", func(u *ui) {
			u.c.toast("")
			groupTestDialog(u).close()
			if groupTestDialog(u) != nil {
				failf("still open")
			}
			close(gate)
		}),
		uiStep{"called off", func(u *ui) bool { return !callCtlOf(u.c.host()).placing }},
		camDo("silently", func(u *ui) {
			if !errors.Is(b.ctxErr, context.Canceled) || callTestToast(u) != "" {
				failf("context %v, toast %q", b.ctxErr, callTestToast(u))
			}
		}),
	)...)
}

// Closing the dialog also calls off a call that was placed a moment before.
func TestGroupCallDialogClosedTooLate(t *testing.T) {
	b, _, _ := groupTestSetup(t, 3)
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(groupTestID),
		uiStep{"self", func(u *ui) bool { return u.c.host().SelfJID() != "" }},
		groupTestOpen(headerVideoCall),
		camDo("closed just after the phones rang", func(u *ui) {
			b.becomes(model.Call{ID: "group", ChatJID: groupTestID, Direction: model.CallOutgoing, State: model.CallStateCalling, Group: &model.CallGroup{JID: groupTestID}})
			d := groupTestDialog(u)
			d.close()
			d.placed(nil)
		}),
		uiStep{"hung up", func(u *ui) bool { return b.count("hangup") == 1 }},
		groupTestOpen(headerVideoCall),
		camDo("placed", func(u *ui) {
			d := groupTestDialog(u)
			d.placed(nil)
			if groupTestDialog(u) != nil {
				failf("still open")
			}
		}),
		camDo("logged out meanwhile", func(u *ui) {
			d := &groupCallDialog{h: u.c.host(), closed: true, gen: callCtlOf(u.c.host()).gen - 1}
			d.placed(nil)
		}),
		uiStep{"settled", func(u *ui) bool { return true }},
		camDo("not hung up", func(u *ui) {
			if n := b.count("hangup"); n != 1 {
				failf("hung up %d times", n)
			}
		}),
	)...)
}

// The names of one account do not stay on the screen after its logout.
func TestGroupCallDialogClosesOnLogout(t *testing.T) {
	b, _, _ := groupTestSetup(t, 3)
	var h *Host
	var d *groupCallDialog
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(groupTestID),
		uiStep{"self", func(u *ui) bool { return u.c.host().SelfJID() != "" }},
		groupTestOpen(headerVideoCall),
		camDo("log out", func(u *ui) {
			h, d = u.c.host(), groupTestDialog(u)
			b.events <- model.Event{Type: model.EventLoggedOut}
		}),
		uiStep{"closed", func(u *ui) bool { return d.closed && groupCallStateOf(h).dialog == nil }},
	)...)
}

func TestGroupCallDialogMembers(t *testing.T) {
	b, _, _ := groupTestSetup(t, model.MaxGroupCall+2)
	reopen := func(f func()) uiStep {
		return camDo("again", func(u *ui) {
			groupTestDialog(u).close()
			f()
			placeCall(u.c.host(), model.Chat{ID: groupTestID, Kind: model.ChatGroup})
		})
	}
	loaded := uiStep{"loaded", func(u *ui) bool { return groupTestDialog(u).loaded }}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(groupTestID),
		uiStep{"self", func(u *ui) bool { return u.c.host().SelfJID() != "" }},
		groupTestOpen(headerCall),
		groupTestWant("too many for one call: choose", "list|Choose at least 2 people||Voice call false"),
		camDo("everybody", func(u *ui) {
			d := groupTestDialog(u)
			for i := range d.shown {
				d.toggle(i)
			}
		}),
		groupTestWant("full", fmt.Sprintf("list|A group call can have up to 31 other people|%d people|Voice call true", model.MaxGroupCall)),
		uiStep{"dimmed", func(u *ui) bool {
			d := groupTestDialog(u)
			n := 0
			for _, r := range d.rows {
				if r.pos >= 0 && r.check.Active() {
					n++
				}
				if r.pos >= 0 && r.check.Sensitive() != d.picked[r.jid] {
					failf("%s: picked %v, sensitive %v", r.jid, d.picked[r.jid], r.check.Sensitive())
				}
			}
			return n > 0
		}},
		uiStep{"space", func(u *ui) bool {
			d := groupTestDialog(u)
			var first *groupCallRow
			for _, r := range d.rows {
				if r.pos == 0 {
					first = r
				}
			}
			if first == nil || !gtk.BaseWidget(gtk.BaseWidget(first.box).Parent()).GrabFocus() {
				return false
			}
			if d.spaceKey(gdk.KEY_a, 0, 0) || d.spaceKey(gdk.KEY_space, 0, gdk.ControlMask) {
				failf("another key counts as Space")
			}
			if !d.spaceKey(gdk.KEY_space, 0, 0) || d.picked[first.jid] || !first.check.Sensitive() {
				failf("Space did nothing")
			}
			d.search.GrabFocus()
			if d.spaceKey(gdk.KEY_space, 0, 0) {
				failf("Space in the search box picks somebody")
			}
			return true
		}},
		reopen(func() { b.members = groupTestMembers(1) }), loaded,
		groupTestWant("too small", "empty|A group call needs at least 2 other people||1 person|Voice call false"),
		reopen(func() { b.members, b.loadErr = nil, errors.New("x") }), loaded,
		groupTestWant("unknown", "empty|Couldn't load the group's members|||Voice call false"),
		reopen(func() { b.loadErr = model.ErrOffline }), loaded,
		groupTestWant("offline", "empty|You're offline|||Voice call false"),
		reopen(func() { b.loadGate = make(chan struct{}) }),
		groupTestWant("waiting", "loading|||Voice call false"),
		camDo("closed before they are there", func(u *ui) {
			d := groupTestDialog(u)
			d.close()
			d.setMembers(groupTestMembers(3), nil)
			if len(d.all) != 0 {
				failf("a closed dialog fills up")
			}
			close(b.loadGate)
			b.emit(callTestRinging("r", callTestBob))
		}),
		uiStep{"not during a call", func(u *ui) bool {
			if !callInProgress(callCtlOf(u.c.host()).call) {
				return false
			}
			placeVideoCall(u.c.host(), model.Chat{ID: groupTestID, Kind: model.ChatGroup})
			if groupTestDialog(u) != nil || callTestToast(u) != "A call is already in progress" {
				failf("toast %q", callTestToast(u))
			}
			return true
		}},
	)...)
}

func groupTestCall(state string, mod func(*model.Call)) model.Call {
	c := model.Call{ID: "g1", PeerJID: groupTestID, ChatJID: groupTestID, Direction: model.CallOutgoing, State: state,
		Group: &model.CallGroup{JID: groupTestID, People: groupTestPeople()}}
	if mod != nil {
		mod(&c)
	}
	return c
}

func TestGroupCallCard(t *testing.T) {
	b, s, said := groupTestSetup(t, 4)
	people := func(mod func([]model.CallPerson)) func(*model.Call) {
		return func(c *model.Call) { mod(c.Group.People) }
	}
	at := func(name string, ok func(o *callOverlay) bool) uiStep {
		return uiStep{name, func(u *ui) bool { return ok(callTestOverlay(u)) }}
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("rings", func(u *ui) {
			b.emit(groupTestCall(model.CallStateRinging, func(c *model.Call) {
				c.Direction, c.PeerJID, c.Group.Caller = model.CallIncoming, "1@s.whatsapp.net", "zoe"
			}))
		}),
		at("ringing", func(o *callOverlay) bool { return o.name.Text() == "Group" && o.status.Text() == "Group call from zoe" }),
		camDo("notified", func(u *ui) {
			if len(s.notes) != 1 || s.notes[0].Title != "Incoming group call" || s.notes[0].Body != "Group · zoe" || s.notes[0].ChatJID != groupTestID || s.notes[0].CallID != "g1" {
				failf("%+v", s.notes)
			}
			if !slices.Equal(*said, []string{"Group, Group call from zoe"}) || s.rings != 1 {
				failf("said %q, %d rings", *said, s.rings)
			}
			o := callTestOverlay(u)
			if got := callTestButtons(o); !slices.Equal(got, []string{"Answer", "Reject"}) || o.people.line.Text() != "Eve, zoe · Ringing: Ben, +49301234567" {
				failf("%v, people %q", got, o.people.line.Text())
			}
			*said = nil
			b.emit(groupTestCall(model.CallStateActive, nil))
		}),
		at("active", func(o *callOverlay) bool { return o.status.Text() == "3 in the call" && o.duration.Visible() }),
		camDo("a voice call has no camera", func(u *ui) {
			o := callTestOverlay(u)
			if o.camera.btn.Visible() || !o.mute.btn.Visible() || o.cameraLine.root.Visible() || o.people.tileBox.Visible() || o.videoBox.Visible() || s.every(callVideoPoll) != 0 {
				failf("camera %v, mute %v, line %v, tiles %v", o.camera.btn.Visible(), o.mute.btn.Visible(), o.cameraLine.root.Visible(), o.people.tileBox.Visible())
			}
			if len(o.people.rows) != 0 || o.people.revealer.RevealChild() {
				failf("the list is open")
			}
			o.people.toggle.Emit("clicked")
			var got []string
			for _, r := range o.people.rows {
				got = append(got, r.name.Text()+": "+r.state.Text())
				if r.root.HasCSSClass("away") != (r.state.Text() != "In the call") {
					failf("%s looks wrong", got[len(got)-1])
				}
			}
			if want := []string{"Eve: In the call", "zoe: In the call", "Ben: Ringing…", "+49301234567: Ringing…", "Ana: Not in the call"}; !slices.Equal(got, want) {
				failf("%q", got)
			}
			if !o.people.revealer.RevealChild() || !o.people.toggle.HasCSSClass("open") {
				failf("the list stays shut")
			}
			b.emit(groupTestCall(model.CallStateActive, people(func(p []model.CallPerson) {
				p[2].State, p[0].State = model.CallPersonJoined, model.CallPersonLeft
			})))
		}),
		at("news", func(o *callOverlay) bool { return strings.HasPrefix(o.people.line.Text(), "Ben, Eve") }),
		camDo("said", func(u *ui) {
			o := callTestOverlay(u)
			if !slices.Equal(*said, []string{"Ben joined the call", "zoe left the call"}) || o.people.rows[0].name.Text() != "Ben" || len(o.people.rows) != 5 {
				failf("said %q, first %q", *said, o.people.rows[0].name.Text())
			}
			b.emit(groupTestCall(model.CallStateActive, func(c *model.Call) { c.Group.People = c.Group.People[:2] }))
		}),
		at("fewer", func(o *callOverlay) bool { return len(o.people.rows) == 2 }),
		camDo("one list at a time", func(u *ui) {
			o := callTestOverlay(u)
			o.chevron.Emit("clicked")
			if o.people.open || !o.open || len(o.people.rows) != 0 {
				failf("people %v, devices %v", o.people.open, o.open)
			}
			o.people.toggle.Emit("clicked")
			if !o.people.open || o.open {
				failf("people %v, devices %v", o.people.open, o.open)
			}
			o.people.toggle.GrabFocus()
			b.emit(groupTestCall(model.CallStateEnded, nil))
		}),
		at("ended", func(o *callOverlay) bool { return o.status.Text() == "Ended" }),
		camDo("nobody any more", func(u *ui) {
			o := callTestOverlay(u)
			if o.people.root.Visible() || o.people.open || o.people.group != nil {
				failf("the people stay")
			}
			if f := u.window.Focus(); f == nil || !gtk.BaseWidget(f).IsVisible() {
				failf("the focus is gone")
			}
			b.emit(camCall(model.CallStateActive, nil))
		}),
		at("an ordinary call", func(o *callOverlay) bool {
			return o.name.Text() == "Alice" && !o.people.root.Visible() && o.camera.btn.Visible()
		}),
	)...)
}

func TestGroupCallPictures(t *testing.T) {
	b, s, _ := groupTestSetup(t, 4)
	cams := func(on ...string) model.Call {
		return groupTestCall(model.CallStateActive, func(c *model.Call) {
			c.Video, c.VideoActive = true, len(on) > 0
			for i := range c.Group.People {
				p := &c.Group.People[i]
				p.State = model.CallPersonJoined
				p.Video = slices.Contains(on, p.ID) || slices.Contains(on, p.ID+"!")
				p.VideoError = slices.Contains(on, p.ID+"!")
			}
		})
	}
	// "id" waits for its picture, "id+" shows it.
	tiles := func(want string) uiStep {
		return uiStep{"tiles " + want, func(u *ui) bool {
			var got []string
			for _, tl := range callTestOverlay(u).people.tiles {
				id := tl.id
				if tl.pic.Visible() {
					id += "+"
				}
				got = append(got, id)
			}
			return strings.Join(got, " ") == want && callTestOverlay(u).people.tileBox.Visible() == (want != "")
		}}
	}
	poll := camDo("poll", func(u *ui) { s.every(callVideoPoll) })
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("no camera", func(u *ui) { b.emit(cams()) }),
		uiStep{"camera button", func(u *ui) bool { return callTestOverlay(u).camera.btn.Visible() }},
		tiles(""),
		camDo("two", func(u *ui) {
			if s.every(callVideoPoll) != 0 {
				failf("polling without a camera")
			}
			b.show("1", callSheetFrame(32, 18))
			b.emit(cams("1", "3"))
		}),
		tiles("3 1+"), // by name, and Ben has no picture yet
		camDo("a broken frame", func(u *ui) { b.show("3", model.VideoFrame{Data: make([]byte, 3), Width: 32, Height: 18}) }),
		poll, tiles("3 1+"),
		camDo("a good one", func(u *ui) { b.show("3", callSheetFrame(18, 32)) }),
		poll, tiles("3+ 1+"),
		camDo("nothing new", func(u *ui) {
			o := callTestOverlay(u)
			before := o.people.tiles[0].pic.Paintable()
			s.every(callVideoPoll)
			if o.people.tiles[0].pic.Paintable().Cast() == nil || before == nil {
				failf("no picture")
			}
			if o.videoBox.Visible() || o.hasFrame || b.count("video") != 0 {
				failf("the picture of a call between two shows")
			}
			b.emit(cams("4", "1", "3!"))
		}),
		tiles("3 1+ 4"),
		camDo("says why", func(u *ui) {
			o := callTestOverlay(u)
			if tip := o.people.tiles[0].root.TooltipText(); tip != "Can't show their video" || o.people.tiles[1].root.TooltipText() != "" {
				failf("%q", tip)
			}
			b.show("3", callSheetFrame(18, 32))
			s.every(callVideoPoll)
		}),
		tiles("3 1+ 4"), // a picture of before the trouble
		camDo("one leaves", func(u *ui) { b.emit(cams("4", "3")) }),
		tiles("3+ 4"),
		camDo("all off", func(u *ui) { b.emit(cams()) }),
		tiles(""),
		camDo("off means off", func(u *ui) {
			if s.every(callVideoPoll) != 0 {
				failf("still polling")
			}
			b.emit(cams("1"))
		}),
		tiles("1+"),
		camDo("over", func(u *ui) {
			b.emit(groupTestCall(model.CallStateEnded, func(c *model.Call) { c.Video = true }))
		}),
		tiles(""),
	)...)
}

func TestCallNoticeLifecycle(t *testing.T) {
	b, s, _ := groupTestSetup(t, 4)
	send := func(id string, over bool) {
		b.events <- model.Event{Type: model.EventCallNotice, CallNotice: &model.CallNotice{CallID: id, ChatJID: groupTestID, Name: "Group", Group: true, Caller: "Ana", Over: over}}
	}
	notes := func(n, withdrawn int) uiStep {
		return uiStep{fmt.Sprintf("%d notes, %d withdrawn", n, withdrawn), func(u *ui) bool { return len(s.notes) == n && len(s.withdrawn) == withdrawn }}
	}
	off := func(on bool) uiStep {
		return camDo("pref", func(u *ui) {
			settingsPrefsOf(u.c.host()).Update(func(st model.Settings) model.Settings { st.CallNotifications = on; return st }, nil)
		})
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		camDo("announced", func(u *ui) { send("n1", false); send("n1", false) }),
		notes(1, 0),
		camDo("without buttons", func(u *ui) {
			if n := s.notes[0]; n.CallID != "" || n.ChatJID != groupTestID || n.Title != "Incoming group call" || n.Body != "Group · Ana · Answer on your phone" || n.ID != callNotificationID("n1") {
				failf("%+v", n)
			}
			if s.rings != 0 || callTestOverlay(u).root.Visible() {
				failf("it rings here")
			}
			send("other", true)
			send("n1", true)
		}),
		notes(1, 1),
		camDo("a phone stops ringing", func(u *ui) { send("n2", false) }), notes(2, 1),
		camDo("in the end", func(u *ui) {
			if s.fire(callRingMax) != 1 {
				failf("no end")
			}
		}), notes(2, 2),
		camDo("two calls", func(u *ui) { send("n3", false); send("n4", false) }), notes(4, 2), // both show
		camDo("each has its end", func(u *ui) { send("n3", true) }), notes(4, 3),
		camDo("it rings here after all", func(u *ui) {
			c := callTestRinging("n4", callTestBob)
			c.Group = &model.CallGroup{Caller: "Bob"}
			b.emit(c)
		}),
		notes(5, 4),
		camDo("known already", func(u *ui) { send("n4", false); b.emit(model.Call{ID: "n4", State: model.CallStateIdle}) }),
		notes(5, 5),
		off(false),
		camDo("not wanted", func(u *ui) {
			ctl := callCtlOf(u.c.host())
			ctl.notice(model.CallNotice{CallID: "n5"})
			ctl.notice(model.CallNotice{})
			if len(ctl.notices) != 0 || len(s.notes) != 5 {
				failf("%d %d", len(ctl.notices), len(s.notes))
			}
		}),
		off(true),
		camDo("then looked at", func(u *ui) {
			ctl := callCtlOf(u.c.host())
			ctl.notice(model.CallNotice{CallID: "n6"})
			s.active = true
			ctl.reconsider()
			if len(ctl.notices) != 0 || len(s.withdrawn) != 6 {
				failf("%d stay", len(ctl.notices))
			}
			send("n7", false)
		}),
		uiStep{"a toast in front of the user", func(u *ui) bool {
			return callTestToast(u) == "Incoming group call · Group · Ana · Answer on your phone" && len(s.notes) == 6
		}},
		camDo("logout", func(u *ui) {
			s.active = false
			ctl := callCtlOf(u.c.host())
			ctl.notice(model.CallNotice{CallID: "n8"})
			ctl.notice(model.CallNotice{CallID: "n9"})
			ctl.reset()
			if len(ctl.notices) != 0 || s.pending(callRingMax) != 0 || len(s.withdrawn) != 8 {
				failf("%d stay, %d withdrawn", len(ctl.notices), len(s.withdrawn))
			}
		}),
	)...)
}

type groupLogBackend struct{ *groupTestBackend }

func (b groupLogBackend) CallHistory(string, int) ([]model.CallRecord, error) {
	return []model.CallRecord{{ID: "h1", ChatJID: groupTestID, PeerJID: groupTestID, Direction: model.CallOutgoing, State: model.CallStateEnded, Video: true,
		StartedAt: time.Now(), EndedAt: time.Now()}}, nil
}
func (b groupLogBackend) CallFavorites() ([]string, error)   { return nil, nil }
func (b groupLogBackend) SetCallFavorite(string, bool) error { return nil }
func (b groupLogBackend) DeleteCalls([]string, bool) error   { return nil }

// Calling back from the Calls tab and from the row in the chat asks whom to
// call, too.
func TestGroupCallBack(t *testing.T) {
	b, _, _ := groupTestSetup(t, 3)
	runUISteps(t, groupLogBackend{b}, Options{}, steps(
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
			if tab.name(groupTestID) != "Group" {
				failf("named %q", tab.name(groupTestID))
			}
			tab.activate(uint(i))
			d := groupTestDialog(u)
			if d == nil || !d.video {
				failf("%+v", d)
			}
			d.close()
			return true
		}},
		camDo("a row in the chat", func(u *ui) {
			h := u.c.host()
			for _, tc := range []struct {
				h    *Host
				want bool
			}{{h, true}, {&Host{c: &Context{Backend: newCallTestBackend()}}, false}} {
				p := &callCard{root: gtk.NewBox(gtk.OrientationHorizontal, 0), h: tc.h, voice: newIcon(callVoiceIcon, 22, ""), video: newIcon(callVideoIcon, 22, ""),
					title: gtk.NewLabel(""), detail: gtk.NewLabel("")}
				p.Bind(BubbleBinding{Host: tc.h, Chat: model.Chat{ID: groupTestID, Kind: model.ChatGroup}, Msg: model.Message{ChatID: groupTestID, Text: "Missed voice call\nClick to call back"}})
				if p.callback != tc.want {
					failf("call back %v, want %v", p.callback, tc.want)
				}
			}
			for name, c := range map[string]model.Chat{"announcements": {ID: groupTestID, Kind: model.ChatGroup, IsDefaultSub: true},
				"community": {ID: groupTestID, Kind: model.ChatGroup, IsParent: true}, "no group": {ID: "x@broadcast", Kind: model.ChatGroup}} {
				if callHeaderVisible(h, c) {
					failf("call button: %s", name)
				}
			}
		}),
	)...)
}

func TestGroupCallsUnavailable(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	runUISteps(t, newCallTestBackend(), Options{}, steps(stepLoaded, camDo("no group calls", func(u *ui) {
		if openGroupCallDialog(u.c.host(), model.Chat{ID: groupTestID, Kind: model.ChatGroup}, false) != nil || callTestToast(u) != "Calls aren't available" {
			failf("toast %q", callTestToast(u))
		}
	}))...)
}

// The whole way on the demo backend: pick, ring, people join, pictures, leave.
func TestGroupCallWithFakeBackend(t *testing.T) {
	fb, err := fake.New(fake.Options{Scenario: "m6", Seed: 1, AvatarDir: t.TempDir(), MediaDir: t.TempDir(), StatusStep: 20 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { fb.Close() })
	pictures := func(o *callOverlay) int {
		n := 0
		for _, tl := range o.people.tiles {
			if tl.pic.Visible() {
				n++
			}
		}
		return n
	}
	runUISteps(t, fb, Options{}, steps(
		patient(stepLoaded, 3),
		stepOpenSlow(fake.GroupChatID),
		groupTestOpen(headerVideoCall),
		camDo("call", func(u *ui) { groupTestDialog(u).call.Emit("clicked") }),
		uiStep{"they join", func(u *ui) bool {
			o := callTestOverlay(u)
			return groupTestDialog(u) == nil && o.call.State == model.CallStateActive && !strings.Contains(o.people.line.Text(), "Ringing") && pictures(o) == 4 // ours among them; the others have no camera or declined
		}},
		camDo("leave", func(u *ui) {
			o := callTestOverlay(u)
			if o.name.Text() != "Family" && !strings.HasPrefix(o.name.Text(), "Family") {
				failf("named %q", o.name.Text())
			}
			o.hangUp.Emit("clicked")
		}),
		uiStep{"over", func(u *ui) bool { return callTestOverlay(u).status.Text() == "Ended" }},
	)...)
}
