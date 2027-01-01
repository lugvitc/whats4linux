// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/png"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

const (
	callTestAlice = "alice@s.whatsapp.net"
	callTestBob   = "bob@s.whatsapp.net"
)

var _ model.CallVideoService = (*callTestBackend)(nil)

// callTestBackend is extBackend with a scriptable model.CallService and
// model.CallVideoService.
type callTestBackend struct {
	*extBackend
	cmu     sync.Mutex
	cur     model.Call
	devs    model.AudioDevices
	errs    map[string]error // op name → error
	ops     []string
	gate    chan struct{} // ops (but CurrentCall) wait for it when set
	opGates map[string]chan struct{}
	curGate chan struct{} // CurrentCall waits for it when set
	answer  bool          // AnswerCall moves the call to active
	frame   model.VideoFrame
	seq     uint64
	named   []string // ops that are done to a call, with its ID
}

// callTestNameless are the ops that did not say which call they mean.
var callTestNameless atomic.Pointer[string]

// on is op for what is done to the call id.
func (b *callTestBackend) on(id, name string) error {
	if id == "" {
		callTestNameless.Store(&name)
	}
	b.cmu.Lock()
	b.named = append(b.named, name+" @"+id)
	b.cmu.Unlock()
	return b.op(name)
}

func newCallTestBackend() *callTestBackend {
	return &callTestBackend{
		extBackend: newExtBackend(),
		cur:        model.Call{State: model.CallStateIdle},
		errs:       map[string]error{},
		opGates:    map[string]chan struct{}{},
		devs: model.AudioDevices{
			Inputs:  []model.AudioDevice{{ID: "mic", Name: "Built-in Mic", Default: true}, {ID: "headset", Name: "Headset Mic"}},
			Outputs: []model.AudioDevice{{ID: "spk", Name: "Speakers", Default: true}, {ID: "hdmi", Name: "HDMI"}},
		},
	}
}

func (b *callTestBackend) op(name string) error {
	b.cmu.Lock()
	b.ops = append(b.ops, name)
	gate, err := b.gate, b.errs[name]
	if g := b.opGates[name]; g != nil {
		gate = g
	}
	b.cmu.Unlock()
	if gate != nil {
		<-gate
	}
	return err
}

func (b *callTestBackend) opList() []string {
	b.cmu.Lock()
	defer b.cmu.Unlock()
	return slices.Clone(b.ops)
}

func (b *callTestBackend) count(name string) int {
	n := 0
	for _, o := range b.opList() {
		if o == name {
			n++
		}
	}
	return n
}

func (b *callTestBackend) setErr(name string, err error) {
	b.cmu.Lock()
	b.errs[name] = err
	b.cmu.Unlock()
}

func (b *callTestBackend) setGate(name string, gate chan struct{}) {
	b.cmu.Lock()
	if gate == nil {
		delete(b.opGates, name)
	} else {
		b.opGates[name] = gate
	}
	b.cmu.Unlock()
}

// emit makes c the current call and sends EventCall.
func (b *callTestBackend) emit(c model.Call) {
	b.cmu.Lock()
	b.cur = c
	b.cmu.Unlock()
	b.events <- model.Event{Type: model.EventCall, Call: &c}
}

func (b *callTestBackend) PlaceCall(_ context.Context, target string) error {
	return b.op("place:" + target)
}
func (b *callTestBackend) PlaceVideoCall(_ context.Context, target string) error {
	return b.op("video:" + target)
}
func (b *callTestBackend) SetCallMuted(id string, muted bool) error {
	name := "mute:false"
	if muted {
		name = "mute:true"
	}
	err := b.on(id, name)
	if err == nil {
		b.cmu.Lock()
		b.cur.Muted = muted
		c := b.cur
		b.cmu.Unlock()
		b.events <- model.Event{Type: model.EventCall, Call: &c}
	}
	return err
}
func (b *callTestBackend) SetCallCamera(id string, on bool) error {
	name := "camera:false"
	if on {
		name = "camera:true"
	}
	err := b.on(id, name)
	if err == nil {
		b.cmu.Lock()
		b.cur.CameraOn, b.cur.CameraError, b.cur.CameraStarting = on, false, false
		c := b.cur
		b.cmu.Unlock()
		b.events <- model.Event{Type: model.EventCall, Call: &c}
	}
	return err
}
func (b *callTestBackend) CallVideo() (model.VideoFrame, uint64) {
	b.cmu.Lock()
	defer b.cmu.Unlock()
	return b.frame, b.seq
}
func (b *callTestBackend) setFrame(f model.VideoFrame) {
	b.cmu.Lock()
	b.frame = f
	b.seq++
	b.cmu.Unlock()
}
func (b *callTestBackend) AnswerCall(id string) error {
	err := b.on(id, "answer")
	b.cmu.Lock()
	auto, c := b.answer, b.cur
	b.cmu.Unlock()
	if err == nil && auto {
		c.State = model.CallStateActive
		b.emit(c)
	}
	return err
}
func (b *callTestBackend) RejectCall(id string) error { return b.on(id, "reject") }
func (b *callTestBackend) HangUp(id string) error     { return b.on(id, "hangup") }
func (b *callTestBackend) CurrentCall() model.Call {
	b.cmu.Lock()
	g := b.curGate
	b.cmu.Unlock()
	if g != nil {
		<-g
	}
	b.cmu.Lock()
	defer b.cmu.Unlock()
	return b.cur
}
func (b *callTestBackend) ListAudioDevices(context.Context) (model.AudioDevices, error) {
	err := b.op("list")
	b.cmu.Lock()
	defer b.cmu.Unlock()
	d := b.devs
	d.Inputs, d.Outputs = slices.Clone(d.Inputs), slices.Clone(d.Outputs)
	return d, err
}
func (b *callTestBackend) SetAudioInput(id string) error {
	err := b.op("in:" + id)
	if err == nil {
		b.cmu.Lock()
		b.devs.InputID = id
		b.cmu.Unlock()
	}
	return err
}
func (b *callTestBackend) SetAudioOutput(id string) error {
	err := b.op("out:" + id)
	if err == nil {
		b.cmu.Lock()
		b.devs.OutputID = id
		b.cmu.Unlock()
	}
	return err
}

var _ model.CallService = (*callTestBackend)(nil)

// callTestTimer is one callAfter timer of the fake clock.
type callTestTimer struct {
	d                time.Duration
	f                func()
	cancelled, fired bool
}

type callTestEvery struct {
	d       time.Duration
	f       func()
	stopped bool
}

// every runs the active callEvery callbacks of interval d and returns how
// many ran.
func (s *callTestSeams) every(d time.Duration) int {
	n := 0
	for _, tm := range s.everies {
		if tm.d == d && !tm.stopped {
			tm.f()
			n++
		}
	}
	return n
}

// callTestSeams replaces the clock, ringtone and notification seams.
type callTestSeams struct {
	now        time.Time
	timers     []*callTestTimer
	tickers    int // running callEvery timers
	tickFns    []func()
	everies    []*callTestEvery
	rings      int
	stops      int
	ringing    bool
	kind       soundKind // of the last ring
	ringSounds []soundKind
	path       string // of the last ring, when it is a file of the user's
	notes      []callNotice
	withdrawn  []string
	active     bool // the window counts as focused
}

func callTestInstall(t *testing.T) *callTestSeams {
	t.Helper()
	s := &callTestSeams{now: time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)}
	pNow, pRing, pAfter, pEvery := callNow, callRingLoop, callAfter, callEvery
	pSend, pWithdraw, pActive := callSendNotification, callWithdraw, callWindowActive
	callTestNameless.Store(nil)
	t.Cleanup(func() {
		if op := callTestNameless.Load(); op != nil {
			t.Errorf("%s does not say which call it means", *op)
		}
		callNow, callRingLoop, callAfter, callEvery = pNow, pRing, pAfter, pEvery
		callSendNotification, callWithdraw, callWindowActive = pSend, pWithdraw, pActive
	})
	callNow = func() time.Time { return s.now }
	callRingLoop = func(_ *Host, k soundKind, path string) func() {
		switch k {
		case soundRing, soundRingPhone, soundRingCustom, soundWaiting:
		default:
			failf("ring kind %d", k)
		}
		s.kind, s.path = k, path
		s.rings++
		s.ringSounds = append(s.ringSounds, k)
		s.ringing = true
		return func() { s.stops++; s.ringing = false }
	}
	callAfter = func(d time.Duration, f func()) func() {
		tm := &callTestTimer{d: d, f: f}
		s.timers = append(s.timers, tm)
		return func() { tm.cancelled = true }
	}
	callEvery = func(d time.Duration, f func()) func() {
		tm := &callTestEvery{d: d, f: f}
		s.tickers++
		s.tickFns = append(s.tickFns, f)
		s.everies = append(s.everies, tm)
		return func() {
			if !tm.stopped {
				tm.stopped = true
				s.tickers--
			}
		}
	}
	callSendNotification = func(_ *gtk.Application, n callNotice) { s.notes = append(s.notes, n) }
	callWithdraw = func(_ *gtk.Application, id string) { s.withdrawn = append(s.withdrawn, id) }
	callWindowActive = func(*Host) bool { return s.active }
	return s
}

// fire runs the pending (not cancelled) timers of duration d.
func (s *callTestSeams) fire(d time.Duration) int {
	n := 0
	for _, tm := range s.timers {
		if tm.d == d && !tm.cancelled && !tm.fired {
			tm.fired = true
			tm.f()
			n++
		}
	}
	return n
}

// pending counts the pending timers of duration d.
func (s *callTestSeams) pending(d time.Duration) int {
	n := 0
	for _, tm := range s.timers {
		if tm.d == d && !tm.cancelled && !tm.fired {
			n++
		}
	}
	return n
}

func callTestOverlay(u *ui) *callOverlay { return callCtlOf(u.c.host()).overlay }

// callTestButtons lists the overlay's visible buttons.
func callTestButtons(o *callOverlay) []string {
	var out []string
	for _, b := range []*gtk.Button{o.answer, o.reject, o.hangUp} {
		if b.Visible() {
			out = append(out, b.Label())
		}
	}
	return out
}

func callTestRinging(id, peer string) model.Call {
	return model.Call{ID: id, PeerJID: peer, ChatJID: peer, Direction: model.CallIncoming, State: model.CallStateRinging}
}

func callTestWith(c model.Call, state string) model.Call {
	c.State = state
	return c
}

func callTestToast(u *ui) string { return u.toastLabel.Text() }

func TestCallOverlayStates(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	s := callTestInstall(t)
	b := newCallTestBackend()
	c1 := callTestRinging("c1", callTestAlice)
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"idle hidden", func(u *ui) bool {
			o := callTestOverlay(u)
			if o == nil || o.root.Visible() {
				failf("overlay %v", o)
			}
			b.emit(c1)
			return true
		}},
		uiStep{"ringing", func(u *ui) bool {
			o := callTestOverlay(u)
			if !o.root.Visible() {
				return false
			}
			if got := callTestButtons(o); !slices.Equal(got, []string{"Answer", "Reject"}) {
				failf("ringing buttons %q", got)
			}
			if o.name.Text() != "Alice" || o.status.Text() != "Incoming call" || o.duration.Visible() {
				failf("ringing %q %q", o.name.Text(), o.status.Text())
			}
			b.emit(callTestWith(c1, model.CallStateActive))
			return true
		}},
		uiStep{"active", func(u *ui) bool {
			o := callTestOverlay(u)
			if o.status.Text() != "Active" {
				return false
			}
			if got := callTestButtons(o); !slices.Equal(got, []string{"Hang up"}) {
				failf("active buttons %q", got)
			}
			if !o.duration.Visible() || o.duration.Text() != "0:00" || s.tickers != 1 {
				failf("duration %v %q tickers %d", o.duration.Visible(), o.duration.Text(), s.tickers)
			}
			s.now = s.now.Add(65 * time.Second)
			s.tickFns[len(s.tickFns)-1]()
			if o.duration.Text() != "1:05" {
				failf("duration after tick %q", o.duration.Text())
			}
			// A repeated state (device change) keeps the start time.
			b.emit(callTestWith(c1, model.CallStateActive))
			return true
		}},
		uiStep{"active again", func(u *ui) bool {
			o := callTestOverlay(u)
			if o.duration.Text() != "1:05" || s.tickers != 1 {
				failf("restarted: %q tickers %d", o.duration.Text(), s.tickers)
			}
			b.emit(callTestWith(c1, model.CallStateEnded))
			return true
		}},
		uiStep{"ended", func(u *ui) bool {
			o := callTestOverlay(u)
			if o.status.Text() != "Ended" {
				return false
			}
			if got := callTestButtons(o); len(got) != 0 || !o.root.Visible() || s.tickers != 0 || o.duration.Visible() {
				failf("ended buttons %q visible %v tickers %d", got, o.root.Visible(), s.tickers)
			}
			if s.pending(callEndedHold) != 1 {
				failf("hold timers %d", s.pending(callEndedHold))
			}
			b.emit(model.Call{ID: "c1", State: model.CallStateIdle})
			return true
		}},
		uiStep{"idle held", func(u *ui) bool {
			o := callTestOverlay(u)
			if callCtlOf(u.c.host()).call.State != model.CallStateIdle {
				return false
			}
			if !o.root.Visible() || o.status.Text() != "Ended" {
				failf("idle during the hold hid the overlay")
			}
			// An idle without ID (CurrentCall's) is the same: still held.
			callCtlOf(u.c.host()).apply(model.Call{State: model.CallStateIdle})
			if !o.root.Visible() {
				failf("ID-less idle hid the overlay")
			}
			if s.fire(callEndedHold) != 1 || o.root.Visible() {
				failf("hold did not hide the overlay")
			}
			// Ended, then a new call before the hold ends.
			b.emit(callTestWith(c1, model.CallStateEnded))
			return true
		}},
		uiStep{"ended again", func(u *ui) bool {
			return callTestOverlay(u).status.Text() == "Ended" && callTestOverlay(u).root.Visible()
		}},
		uiStep{"new call during hold", func(u *ui) bool {
			b.emit(model.Call{ID: "c2", PeerJID: callTestBob, ChatJID: callTestBob, Direction: model.CallOutgoing, State: model.CallStateCalling})
			return true
		}},
		uiStep{"calling", func(u *ui) bool {
			o := callTestOverlay(u)
			if o.status.Text() != "Calling" {
				return false
			}
			if s.pending(callEndedHold) != 0 {
				failf("hold not cancelled")
			}
			if o.name.Text() != "Bob" || !slices.Equal(callTestButtons(o), []string{"Hang up"}) {
				failf("calling %q %q", o.name.Text(), callTestButtons(o))
			}
			// Straight to idle (no ended): hidden at once.
			b.emit(model.Call{ID: "c2", State: model.CallStateIdle})
			return true
		}},
		uiStep{"idle", func(u *ui) bool { return !callTestOverlay(u).root.Visible() }},
		uiStep{"unknown peer", func(u *ui) bool {
			b.emit(model.Call{ID: "c3", PeerJID: "4915112345678@s.whatsapp.net", Direction: model.CallOutgoing, State: model.CallStateWaitingRoom})
			return true
		}},
		uiStep{"waiting room", func(u *ui) bool {
			o := callTestOverlay(u)
			if o.status.Text() != "Waiting to be let in" {
				return false
			}
			if o.name.Text() != "+4915112345678" {
				failf("name %q", o.name.Text())
			}
			return true
		}},
	)...)
}

func TestRingStopsOnStateChange(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	s := callTestInstall(t)
	b := newCallTestBackend()
	c1 := callTestRinging("c1", callTestAlice)
	c2 := callTestRinging("c2", callTestBob)
	var ctl *callCtl
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"ring", func(u *ui) bool {
			ctl = callCtlOf(u.c.host())
			b.emit(c1)
			return true
		}},
		uiStep{"ringing", func(u *ui) bool {
			if !s.ringing {
				return false
			}
			if s.rings != 1 || s.pending(callRingMax) != 1 {
				failf("rings %d caps %d", s.rings, s.pending(callRingMax))
			}
			b.emit(c1) // the same call again: no second loop
			return true
		}},
		uiStep{"second incoming call", func(u *ui) bool {
			if s.rings != 1 {
				failf("rings %d", s.rings)
			}
			b.emit(c2)
			return true
		}},
		uiStep{"c2 rings", func(u *ui) bool {
			if ctl.call.ID != "c2" {
				return false
			}
			if s.rings != 2 || s.stops != 1 || !s.ringing || ctl.ringID != "c2" || s.pending(callRingMax) != 1 {
				failf("rings %d stops %d id %q caps %d", s.rings, s.stops, ctl.ringID, s.pending(callRingMax))
			}
			// Preferences: incoming call sounds off, then on again.
			p := u.c.host().Prefs()
			p.IncomingCallSounds = false
			u.c.host().ApplyPrefs(p)
			if s.ringing {
				failf("still ringing with sounds off")
			}
			p.IncomingCallSounds = true
			u.c.host().ApplyPrefs(p)
			if !s.ringing || s.rings != 3 {
				failf("not ringing again: %d", s.rings)
			}
			p.IncomingCallRingtone = model.SoundPresetPhone
			u.c.host().ApplyPrefs(p)
			if !s.ringing || s.rings != 4 || s.stops != 3 || s.ringSounds[3] != soundRingPhone {
				failf("ringtone change: rings %d stops %d sounds %v", s.rings, s.stops, s.ringSounds)
			}
			p.IncomingCallRingtone, p.IncomingCallSoundFile = model.SoundPresetCustom, "mine/a.ogg"
			u.c.host().ApplyPrefs(p)
			if !s.ringing || s.rings != 5 || s.stops != 4 || s.kind != soundRingCustom || s.path != customSoundPath("mine/a.ogg") {
				failf("own ringtone: rings %d stops %d sound %d %q", s.rings, s.stops, s.kind, s.path)
			}
			p.IncomingCallSoundFile = "mine/b.ogg"
			u.c.host().ApplyPrefs(p)
			if s.rings != 6 || s.stops != 5 || s.path != customSoundPath("mine/b.ogg") {
				failf("another file: rings %d stops %d %q", s.rings, s.stops, s.path)
			}
			// Answering silences at once; the answer fails: ringing resumes.
			b.setErr("answer", errors.New("boom"))
			callTestOverlay(u).answer.Emit("clicked")
			if !s.ringing || ctl.busy {
				failf("a click right after c2 took the place of c1 was not ignored")
			}
			s.now = s.now.Add(callSettle)
			callTestOverlay(u).answer.Emit("clicked")
			if s.ringing || !ctl.busy || callTestOverlay(u).answer.Sensitive() {
				failf("answer did not silence or lock: ringing %v busy %v", s.ringing, ctl.busy)
			}
			return true
		}},
		uiStep{"answer failed", func(u *ui) bool {
			if ctl.busy {
				return false
			}
			if !s.ringing || callTestToast(u) != "Couldn't answer the call" || !callTestOverlay(u).answer.Sensitive() {
				failf("after failure: ringing %v toast %q", s.ringing, callTestToast(u))
			}
			// The safety cap stops the ring; the same call never rings again.
			if s.fire(callRingMax) != 1 || s.ringing {
				failf("cap did not stop the ring")
			}
			b.emit(c2)
			return true
		}},
		uiStep{"capped", func(u *ui) bool {
			if s.ringing {
				failf("capped call rang again")
			}
			b.emit(callTestWith(c2, model.CallStateActive))
			return true
		}},
		uiStep{"active silent", func(u *ui) bool {
			if ctl.call.State != model.CallStateActive {
				return false
			}
			if s.ringing {
				failf("ringing while active")
			}
			b.emit(callTestRinging("c3", callTestAlice))
			return true
		}},
		uiStep{"c3 rings", func(u *ui) bool {
			if !s.ringing || ctl.ringID != "c3" {
				return false
			}
			b.setErr("answer", nil)
			s.now = s.now.Add(callSettle)
			callTestOverlay(u).answer.Emit("clicked")
			return true
		}},
		uiStep{"answered: silent until the state moves", func(u *ui) bool {
			if ctl.busy {
				return false
			}
			ctl.reconsider()
			b.emit(callTestRinging("c3", callTestAlice)) // the event lags
			return true
		}},
		uiStep{"still silent", func(u *ui) bool {
			if s.ringing || ctl.handled != "c3" {
				failf("answered call rang again: handled %q", ctl.handled)
			}
			b.emit(callTestRinging("c3b", callTestBob))
			return true
		}},
		uiStep{"next call rings", func(u *ui) bool { return s.ringing && ctl.ringID == "c3b" }},
		uiStep{"logout silences", func(u *ui) bool {
			b.events <- model.Event{Type: model.EventLoggedOut}
			return true
		}},
		uiStep{"logged out", func(u *ui) bool {
			if ctl.call.State != model.CallStateIdle {
				return false
			}
			if s.ringing || callTestOverlay(u).root.Visible() || s.pending(callRingMax) != 0 {
				failf("after logout: ringing %v visible %v", s.ringing, callTestOverlay(u).root.Visible())
			}
			b.emit(callTestRinging("c4", callTestAlice))
			return true
		}},
		uiStep{"c4 rings", func(u *ui) bool { return s.ringing && ctl.ringID == "c4" }},
		uiStep{"shutdown silences", func(u *ui) bool {
			ctl.shutdown()
			if s.ringing || !ctl.down {
				failf("after shutdown: ringing %v", s.ringing)
			}
			ctl.apply(callTestRinging("c5", callTestAlice)) // ignored once down
			ctl.reconsider()
			if s.ringing || ctl.call.ID == "c5" {
				failf("rang after shutdown")
			}
			return true
		}},
	)...)
}

func TestCallNotifyLifecycle(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	s := callTestInstall(t)
	b := newCallTestBackend()
	c1 := callTestRinging("c1", callTestAlice)
	var ctl *callCtl
	activate := func(u *ui, action, id string) {
		u.app.ActivateAction(action, glib.NewVariantString(id))
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"ring", func(u *ui) bool {
			ctl = callCtlOf(u.c.host())
			b.emit(c1)
			return true
		}},
		uiStep{"notified", func(u *ui) bool {
			if len(s.notes) == 0 {
				return false
			}
			n := s.notes[0]
			want := callNotice{ID: "call:c1", Title: "Incoming voice call", Body: "Alice", CallID: "c1", ChatJID: callTestAlice}
			if len(s.notes) != 1 || n != want {
				failf("notes %+v", s.notes)
			}
			b.emit(callTestWith(c1, model.CallStateActive))
			return true
		}},
		uiStep{"withdrawn on active", func(u *ui) bool {
			if !slices.Equal(s.withdrawn, []string{"call:c1"}) {
				return false
			}
			b.emit(callTestRinging("c2", callTestBob))
			return true
		}},
		uiStep{"c2 notified", func(u *ui) bool {
			if len(s.notes) != 2 {
				return false
			}
			// A stale button (another call) does nothing.
			activate(u, actionCallAnswer, "c1")
			activate(u, actionCallReject, "")
			if b.count("answer") != 0 || b.count("reject") != 0 || ctl.notified != "c2" {
				failf("stale action ran: %v", b.opList())
			}
			activate(u, actionCallReject, "c2")
			return true
		}},
		uiStep{"declined from the notification", func(u *ui) bool {
			if b.count("reject") != 1 || ctl.busy {
				return false
			}
			if ctl.notified != "" || !slices.Contains(s.withdrawn, "call:c2") {
				failf("not withdrawn: %v", s.withdrawn)
			}
			b.emit(callTestWith(callTestRinging("c2", callTestBob), model.CallStateEnded))
			return true
		}},
		uiStep{"c3", func(u *ui) bool {
			if ctl.call.State != model.CallStateEnded {
				return false
			}
			b.emit(callTestRinging("c3", callTestAlice))
			return true
		}},
		uiStep{"answer from notification", func(u *ui) bool {
			if ctl.notified != "c3" {
				return false
			}
			u.window.SetVisible(false) // closed to the tray
			activate(u, actionCallAnswer, "c3")
			return true
		}},
		uiStep{"answered", func(u *ui) bool {
			if b.count("answer") != 1 || ctl.busy {
				return false
			}
			if !u.window.Visible() {
				failf("answering did not show the window")
			}
			if ctl.notified != "" {
				failf("still notified")
			}
			// While the window is focused, a ringing call does not notify;
			// losing focus while it still rings does.
			s.active = true
			b.emit(callTestRinging("c4", callTestAlice))
			return true
		}},
		uiStep{"focused: no notification", func(u *ui) bool {
			if ctl.call.ID != "c4" {
				return false
			}
			if ctl.notified != "" {
				failf("notified while focused")
			}
			s.active = false
			ctl.reconsider()
			if ctl.notified != "c4" {
				failf("not notified after losing focus")
			}
			// The window comes to the front: withdrawn at once.
			s.active = true
			ctl.reconsider()
			if ctl.notified != "" || s.withdrawn[len(s.withdrawn)-1] != "call:c4" {
				failf("not withdrawn when focused: %v", s.withdrawn)
			}
			s.active = false
			ctl.reconsider()
			// Call notifications turned off: withdrawn at once, and no
			// new notification for c5.
			p := u.c.host().Prefs()
			p.CallNotifications = false
			u.c.host().ApplyPrefs(p)
			if ctl.notified != "" {
				failf("still notified with call notifications off")
			}
			b.emit(callTestRinging("c5", callTestBob))
			return true
		}},
		uiStep{"pref off", func(u *ui) bool {
			if ctl.call.ID != "c5" {
				return false
			}
			if ctl.notified != "" || !slices.Contains(s.withdrawn, "call:c4") {
				failf("pref off: notified %q withdrawn %v", ctl.notified, s.withdrawn)
			}
			p := u.c.host().Prefs()
			p.CallNotifications = true
			u.c.host().ApplyPrefs(p)
			if ctl.notified != "c5" {
				failf("pref on did not notify")
			}
			b.events <- model.Event{Type: model.EventLoggedOut}
			return true
		}},
		uiStep{"logout withdraws", func(u *ui) bool {
			if ctl.notified != "" {
				return false
			}
			if !slices.Contains(s.withdrawn, "call:c5") {
				failf("withdrawn %v", s.withdrawn)
			}
			b.emit(callTestRinging("c6", callTestAlice))
			return true
		}},
		uiStep{"c6 notified", func(u *ui) bool {
			if ctl.notified != "c6" {
				return false
			}
			callTestOverlay(u).answer.Emit("clicked") // answered from the overlay
			if ctl.notified != "" || s.withdrawn[len(s.withdrawn)-1] != "call:c6" {
				failf("answering from the overlay kept the notification: %v", s.withdrawn)
			}
			return true
		}},
		uiStep{"answer done", func(u *ui) bool {
			if ctl.busy {
				return false
			}
			if ctl.notified != "" {
				failf("re-notified after answering")
			}
			return true
		}},
	)...)
}

func TestCallOverlayDevices(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	callTestInstall(t)
	var checked []string
	prev := callA11yChecked
	t.Cleanup(func() { callA11yChecked = prev })
	callA11yChecked = func(w gtk.Widgetter, on bool) {
		if on {
			checked = append(checked, gtk.BaseWidget(w).TooltipText())
		}
	}
	b := newCallTestBackend()
	active := model.Call{ID: "c1", PeerJID: callTestAlice, ChatJID: callTestAlice, Direction: model.CallIncoming, State: model.CallStateActive}
	rowLabels := func(l *callDeviceList) []string {
		var out []string
		for _, r := range l.rows {
			s := r.Label
			if r.Active {
				s += "*"
			}
			out = append(out, s)
		}
		return out
	}
	var o *callOverlay
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"closed without a call", func(u *ui) bool {
			o = callTestOverlay(u)
			o.setDevicesOpen(true) // nothing to pick devices for
			if o.open {
				failf("opened without a call")
			}
			b.emit(active)
			return true
		}},
		uiStep{"open", func(u *ui) bool {
			if !o.root.Visible() {
				return false
			}
			o.chevron.Emit("clicked")
			if !o.open || !o.revealer.RevealChild() || !o.chevron.HasCSSClass("open") {
				failf("chevron did not open")
			}
			if o.devices.status.Text() != "Loading devices…" {
				failf("status %q", o.devices.status.Text())
			}
			return true
		}},
		uiStep{"listed", func(u *ui) bool {
			if !o.devices.loaded {
				return false
			}
			if got := rowLabels(o.devices.outputs); !slices.Equal(got, []string{"System default*", "Speakers", "HDMI"}) {
				failf("outputs %q", got)
			}
			if got := rowLabels(o.devices.inputs); !slices.Equal(got, []string{"System default*", "Built-in Mic", "Headset Mic"}) {
				failf("inputs %q", got)
			}
			if o.devices.status.Visible() || !slices.Contains(checked, "System default") {
				failf("status visible %v checked %q", o.devices.status.Visible(), checked)
			}
			o.devices.outputs.btns[2].Emit("clicked") // HDMI
			if o.devices.outputs.activeID() != "hdmi" || o.devices.outputs.btns[0].Sensitive() {
				failf("not optimistic/locked")
			}
			o.devices.inputs.btns[1].Emit("clicked") // ignored while a switch runs
			return true
		}},
		uiStep{"switched", func(u *ui) bool {
			if o.devices.setting {
				return false
			}
			if b.count("out:hdmi") != 1 || b.count("in:mic") != 0 || o.devices.outputs.activeID() != "hdmi" || !o.devices.outputs.btns[0].Sensitive() {
				failf("ops %v", b.opList())
			}
			// Picking the selected one does nothing.
			o.devices.outputs.btns[2].Emit("clicked")
			if o.devices.setting {
				failf("re-picking the selection switched")
			}
			b.setErr("in:headset", errors.New("device busy"))
			o.devices.inputs.btns[2].Emit("clicked") // Headset: fails
			return true
		}},
		uiStep{"reverted", func(u *ui) bool {
			if o.devices.setting {
				return false
			}
			if o.devices.inputs.activeID() != "" || callTestToast(u) != "Couldn't switch the audio device" {
				failf("not reverted: %q toast %q", o.devices.inputs.activeID(), callTestToast(u))
			}
			// The call's selection changes (another device switched it):
			// the lists are listed again.
			if n := b.count("list"); n != 1 {
				failf("lists %d", n)
			}
			c := active
			c.OutputID = "spk"
			b.emit(c)
			return true
		}},
		uiStep{"relisted", func(u *ui) bool {
			if b.count("list") != 2 || !o.devices.loaded {
				return false
			}
			// Closing and reopening lists again; a failure keeps the
			// lists shown before.
			o.chevron.Emit("clicked")
			if o.open || o.chevron.HasCSSClass("open") {
				failf("did not close")
			}
			b.setErr("list", errors.New("no pulse"))
			o.chevron.Emit("clicked")
			return true
		}},
		uiStep{"list failed keeps", func(u *ui) bool {
			if b.count("list") != 3 || o.devices.err == nil {
				return false
			}
			if !o.devices.scroll.Visible() || o.devices.status.Visible() {
				failf("lists hidden after a refresh failure")
			}
			b.events <- model.Event{Type: model.EventLoggedOut}
			return true
		}},
		uiStep{"logout resets", func(u *ui) bool {
			if o.root.Visible() || o.open || o.devices.loaded {
				return false
			}
			b.emit(active)
			return true
		}},
		uiStep{"error state", func(u *ui) bool {
			if !o.root.Visible() {
				return false
			}
			o.setDevicesOpen(true)
			return true
		}},
		uiStep{"error shown", func(u *ui) bool {
			if o.devices.err == nil || b.count("list") != 4 {
				return false
			}
			if o.devices.status.Text() != "Couldn't list audio devices" || o.devices.scroll.Visible() {
				failf("error state %q", o.devices.status.Text())
			}
			return true
		}},
	)...)
}

func TestCallHeaderAction(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	callTestInstall(t)
	b := newCallTestBackend()
	callBtn := func(u *ui) *gtk.Button {
		for _, e := range u.chatView.header {
			if e.id == headerCall {
				btn, _ := e.widget.(*gtk.Button)
				return btn
			}
		}
		return nil
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen("grp@g.us"),
		uiStep{"group: hidden", func(u *ui) bool {
			btn := callBtn(u)
			if btn == nil || btn.Visible() {
				failf("call button on a group")
			}
			return true
		}},
		stepOpen(callTestAlice),
		uiStep{"self", func(u *ui) bool {
			h := u.c.host()
			if h.SelfJID() == "" {
				return false
			}
			placeCall(h, model.Chat{ID: "me:3@s.whatsapp.net"})
			if callTestToast(u) != "You can't call yourself" || len(b.opList()) != 0 {
				failf("self call: %q %v", callTestToast(u), b.opList())
			}
			return true
		}},
		uiStep{"direct: shown, places", func(u *ui) bool {
			btn := callBtn(u)
			if btn == nil || !btn.Visible() || btn.TooltipText() != "Voice call" {
				failf("call button missing on a direct chat")
				return true
			}
			btn.Emit("clicked")
			btn.Emit("clicked") // while placing: refused
			if callTestToast(u) != "A call is already in progress" {
				failf("toast %q", callTestToast(u))
			}
			return true
		}},
		uiStep{"placed", func(u *ui) bool {
			if callCtlOf(u.c.host()).placing {
				return false
			}
			if b.count("place:"+callTestAlice) != 1 {
				failf("ops %v", b.opList())
			}
			b.emit(model.Call{ID: "c1", PeerJID: callTestAlice, ChatJID: callTestAlice, Direction: model.CallOutgoing, State: model.CallStateCalling})
			return true
		}},
		uiStep{"busy refusal", func(u *ui) bool {
			if callCtlOf(u.c.host()).call.ID != "c1" {
				return false
			}
			u.c.toast("")
			callBtn(u).Emit("clicked")
			if callTestToast(u) != "A call is already in progress" || b.count("place:"+callTestAlice) != 1 {
				failf("not refused: %q", callTestToast(u))
			}
			b.emit(model.Call{ID: "c1", State: model.CallStateEnded})
			return true
		}},
		uiStep{"ended: can call", func(u *ui) bool {
			if callCtlOf(u.c.host()).call.State != model.CallStateEnded {
				return false
			}
			b.setErr("place:"+callTestAlice, errors.New("offline"))
			callBtn(u).Emit("clicked")
			return true
		}},
		uiStep{"failure toast", func(u *ui) bool {
			if callCtlOf(u.c.host()).placing {
				return false
			}
			if callTestToast(u) != "Couldn't start the call" {
				failf("toast %q", callTestToast(u))
			}
			b.setErr("place:"+callTestAlice, fmt.Errorf("group: %w", model.ErrUnsupported))
			callBtn(u).Emit("clicked")
			return true
		}},
		uiStep{"unsupported toast", func(u *ui) bool {
			if callCtlOf(u.c.host()).placing {
				return false
			}
			if callTestToast(u) != "Calls aren't available" {
				failf("toast %q", callTestToast(u))
			}
			// Hang up failure toasts.
			b.emit(model.Call{ID: "c2", PeerJID: callTestAlice, Direction: model.CallOutgoing, State: model.CallStateActive})
			return true
		}},
		uiStep{"hang up fails", func(u *ui) bool {
			if callCtlOf(u.c.host()).call.ID != "c2" {
				return false
			}
			b.setErr("hangup", errors.New("x"))
			callTestOverlay(u).hangUp.Emit("clicked")
			return true
		}},
		uiStep{"hang up toast", func(u *ui) bool {
			return !callCtlOf(u.c.host()).busy && callTestToast(u) == "Couldn't end the call"
		}},
	)...)
}

func TestCallWithoutCallService(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	callTestInstall(t)
	b := newExtBackend()
	var listErr error
	listed := false
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(callTestAlice),
		uiStep{"refused", func(u *ui) bool {
			h := u.c.host()
			placeCall(h, model.Chat{ID: callTestAlice})
			if callTestToast(u) != "Calls aren't available" {
				failf("toast %q", callTestToast(u))
			}
			u.c.toast("")
			callCtlOf(h).act(callHangUp)
			if callTestToast(u) != "Calls aren't available" {
				failf("act toast %q", callTestToast(u))
			}
			loadCallDevices(h, func(_ model.AudioDevices, err error) { listErr, listed = err, true })
			return true
		}},
		uiStep{"list unavailable", func(u *ui) bool {
			if !listed {
				return false
			}
			if !errors.Is(listErr, errCallsUnavailable) {
				failf("list err %v", listErr)
			}
			return true
		}},
		uiStep{"devices unavailable", func(u *ui) bool {
			o := callTestOverlay(u)
			o.call = model.Call{ID: "x", State: model.CallStateActive}
			o.devices.pick(false, "hdmi") // no service: nothing happens
			if o.devices.setting {
				failf("picked without a service")
			}
			return true
		}},
	)...)
}

func TestCallStartupCurrentCall(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	s := callTestInstall(t)
	b := newCallTestBackend()
	b.cur = callTestRinging("c1", callTestAlice) // rang before the window existed
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"shown from CurrentCall", func(u *ui) bool {
			o := callTestOverlay(u)
			return o.root.Visible() && o.status.Text() == "Incoming call" && s.ringing && len(s.notes) == 1
		}},
	)...)

	// A CurrentCall answer older than an event is dropped.
	isolateExtensions(t)
	registerCallExtensions()
	b2 := newCallTestBackend()
	b2.cur = callTestRinging("c1", callTestAlice)
	gate := make(chan struct{})
	b2.curGate = gate
	runUISteps(t, b2, Options{}, steps(
		stepLoaded,
		uiStep{"event first", func(u *ui) bool {
			c := callTestWith(callTestRinging("c1", callTestAlice), model.CallStateActive)
			b2.cmu.Lock()
			b2.curGate = nil
			b2.cmu.Unlock()
			b2.events <- model.Event{Type: model.EventCall, Call: &c}
			return true
		}},
		uiStep{"active", func(u *ui) bool { return callCtlOf(u.c.host()).call.State == model.CallStateActive }},
		uiStep{"stale read", func(u *ui) bool {
			close(gate)
			return true
		}},
		uiStep{"settle", func(u *ui) bool {
			time.Sleep(50 * time.Millisecond)
			return true
		}},
		uiStep{"still active", func(u *ui) bool {
			if callCtlOf(u.c.host()).call.State != model.CallStateActive {
				failf("stale CurrentCall overwrote the event")
			}
			return true
		}},
	)...)
}

func TestCallLogoutDropsInFlight(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	callTestInstall(t)
	b := newCallTestBackend()
	gate := make(chan struct{})
	var ctl *callCtl
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"active", func(u *ui) bool {
			ctl = callCtlOf(u.c.host())
			b.emit(model.Call{ID: "c1", PeerJID: callTestAlice, Direction: model.CallOutgoing, State: model.CallStateActive})
			return true
		}},
		uiStep{"hang up blocks", func(u *ui) bool {
			if ctl.call.ID != "c1" {
				return false
			}
			b.cmu.Lock()
			b.gate = gate
			b.cmu.Unlock()
			b.setErr("hangup", errors.New("late failure"))
			callTestOverlay(u).hangUp.Emit("clicked")
			callTestOverlay(u).hangUp.Emit("clicked") // ignored while in flight
			b.events <- model.Event{Type: model.EventLoggedOut}
			return true
		}},
		uiStep{"logged out", func(u *ui) bool {
			if ctl.busy {
				return false
			}
			u.c.toast("")
			b.cmu.Lock()
			b.gate = nil
			b.cmu.Unlock()
			close(gate)
			return true
		}},
		uiStep{"settle", func(u *ui) bool {
			time.Sleep(50 * time.Millisecond)
			return b.count("hangup") == 1
		}},
		uiStep{"no stale toast", func(u *ui) bool {
			if callTestToast(u) != "" || ctl.busy {
				failf("stale result applied: %q", callTestToast(u))
			}
			return true
		}},
	)...)
}

func TestCallScreenshotActions(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	callTestInstall(t)
	b := newCallTestBackend()
	b.answer = true
	b.cur = callTestRinging("c1", callTestAlice)
	var devErr, actErr error
	devDone, actDone := false, false
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"devices", func(u *ui) bool {
			callShotDevices(u.c.host(), func(err error) { devErr, devDone = err, true })
			return true
		}},
		uiStep{"devices shown", func(u *ui) bool {
			if !devDone {
				return false
			}
			if devErr != nil || !callTestOverlay(u).revealer.ChildRevealed() {
				failf("call-devices: %v", devErr)
			}
			callShotActive(u.c.host(), func(err error) { actErr, actDone = err, true })
			return true
		}},
		uiStep{"active", func(u *ui) bool {
			if !actDone {
				return false
			}
			if actErr != nil || b.count("answer") != 1 || callCtlOf(u.c.host()).shown.State != model.CallStateActive {
				failf("call-active: %v", actErr)
			}
			return true
		}},
	)...)
}

func TestCallPausesPlayback(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	callTestInstall(t)
	path, err := soundFile(mediaTempDir(t), soundRing)
	if err != nil {
		t.Fatal(err)
	}
	b := newCallTestBackend()
	var s *mediaStream
	playing := false
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"play a voice note", func(u *ui) bool {
			s = newMediaStream(path, true, true)
			claimPlayback(s)
			s.Play()
			playing = s.Playing()
			t.Cleanup(s.Release)
			b.emit(callTestRinging("c1", callTestAlice))
			return true
		}},
		uiStep{"paused", func(u *ui) bool {
			ctl := callCtlOf(u.c.host())
			if ctl.pausedFor != "c1" {
				return false
			}
			if playing && s.Playing() {
				failf("the call did not pause playback")
			}
			// Played again during the call: a state change of the same
			// call does not pause it again.
			s.Play()
			playing = s.Playing()
			b.emit(callTestWith(callTestRinging("c1", callTestAlice), model.CallStateActive))
			return true
		}},
		uiStep{"once per call", func(u *ui) bool {
			if callCtlOf(u.c.host()).call.State != model.CallStateActive {
				return false
			}
			if playing && !s.Playing() {
				failf("paused again for the same call")
			}
			s.Pause()
			return true
		}},
	)...)
}

func TestCallCSSParses(t *testing.T) {
	testUI(t)
	css, err := embeddedCSS("file:///assets")
	if err != nil {
		t.Fatal(err)
	}
	errs, warns := loadCSSChecked(gtk.NewCSSProvider(), css)
	if len(errs) > 0 || len(warns) > 0 {
		t.Fatalf("css errors %v warnings %v", errs, warns)
	}
	data, err := cssFS.ReadFile("css/call.css")
	if err != nil || len(data) == 0 {
		t.Fatal("call.css not embedded")
	}
}

func TestSoundPlayer(t *testing.T) {
	testUI(t)
	dir := mediaTempDir(t)
	q := make(postQueue, 16)
	h := (&Context{Ctx: context.Background(), Post: q.post}).host()

	prevSounds, pPrep, pNew, pBeep := sounds, soundPrepare, soundNewStream, soundBeep
	sounds = &soundPlayer{files: map[soundKind]string{}, waiting: map[soundKind][]func(string){}, streams: map[soundKind]*mediaStream{}}
	t.Cleanup(func() {
		sounds.stopAll()
		sounds, soundPrepare, soundNewStream, soundBeep = prevSounds, pPrep, pNew, pBeep
	})
	var prepares atomic.Int32
	var prepErr atomic.Value
	soundPrepare = func(k soundKind) (string, error) {
		prepares.Add(1)
		if e, _ := prepErr.Load().(error); e != nil {
			return "", e
		}
		return soundFile(dir, k)
	}
	var created []*mediaStream
	var forced error
	soundNewStream = func(path string, _, loop bool) *mediaStream {
		s := newMediaStream(path, true, loop) // muted: tests make no noise
		s.forced = forced
		created = append(created, s)
		return s
	}
	beeps := 0
	soundBeep = func() { beeps++ }
	seams := callTestInstall(t) // callAfter: the test ends the rests

	// First use: one preparation for two plays, then one stream.
	playSound(h, soundIncoming, "")
	playSound(h, soundIncoming, "")
	q.runOne(t)
	if prepares.Load() != 1 || len(created) != 1 || sounds.streams[soundIncoming] == nil {
		t.Fatalf("prepares %d streams %d", prepares.Load(), len(created))
	}
	// The file is known now: the stream is restarted, not recreated.
	playSound(h, soundIncoming, "")
	if prepares.Load() != 1 || len(created) != 1 {
		t.Fatalf("replay prepared %d / created %d", prepares.Load(), len(created))
	}
	mc := glib.MainContextDefault()
	pump := func(what string, cond func() bool) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); !cond(); {
			if time.Now().After(deadline) {
				t.Fatal(what)
			}
			mc.Iteration(false)
			time.Sleep(2 * time.Millisecond)
		}
	}
	// Played out: the stream rests, so the next notification of a burst
	// reuses its GStreamer/PipeWire pipeline instead of creating a new one.
	rested := func() bool { return created[0].Ended() && seams.pending(soundRest) == 1 }
	pump("chime did not play out", rested)
	if !created[0].live() || sounds.streams[soundIncoming] != created[0] {
		t.Fatal("played-out notification stream was released at once")
	}
	playSound(h, soundIncoming, "")
	if len(created) != 1 {
		t.Fatalf("replay created %d streams, want reuse", len(created))
	}
	if seams.pending(soundRest) != 0 {
		t.Fatal("a chime that plays again is still about to be released")
	}
	pump("reused stream did not restart", func() bool { return created[0].Playing() && !created[0].Ended() })
	// Nothing followed: released, with its threads and its place in the
	// sound server; the next chime starts afresh.
	pump("second chime did not play out", rested)
	if seams.fire(soundRest) != 1 || created[0].live() || sounds.streams[soundIncoming] != nil {
		t.Fatal("stream kept after its rest")
	}
	playSound(h, soundIncoming, "")
	if len(created) != 2 || !created[1].live() {
		t.Fatalf("%d streams after the release", len(created))
	}
	// The sound server going away while a chime rests is no reason to beep.
	pump("third chime did not play out", func() bool { return created[1].Ended() && seams.pending(soundRest) == 1 })
	created[1].forced = errors.New("sound server gone")
	created[1].onChange()
	if beeps != 0 || created[1].live() || seams.pending(soundRest) != 0 {
		t.Fatalf("beeps %d, stream live %v, rests %d", beeps, created[1].live(), seams.pending(soundRest))
	}

	// A loop stopped before its file exists never starts.
	stop := loopSound(h, soundRing, "")
	stop()
	stop()
	q.runOne(t)
	if sounds.streams[soundRing] != nil {
		t.Fatal("stopped loop started")
	}
	// A loop with its file ready starts at once and stop releases it.
	stop = loopSound(h, soundRing, "")
	ring := sounds.streams[soundRing]
	if ring == nil || !ring.live() || !ring.mf.Loop() {
		t.Fatal("loop not started")
	}
	stop()
	if sounds.streams[soundRing] != nil || ring.live() {
		t.Fatal("loop not released")
	}

	// No media backend: one beep, nothing kept.
	forced = errors.New("no media backend")
	playSound(h, soundOutgoing, "")
	q.runOne(t)
	q.runOne(t) // tried once more: the cache may have been emptied
	if beeps != 1 || sounds.streams[soundOutgoing] != nil {
		t.Fatalf("beeps %d stream %v", beeps, sounds.streams[soundOutgoing])
	}
	forced = nil

	// The file cannot be written: a beep, the failure logged once.
	sounds.files = map[soundKind]string{}
	prepErr.Store(errors.New("read-only cache"))
	playSound(h, soundIncoming, "")
	q.runOne(t)
	playSound(h, soundIncoming, "")
	q.runOne(t)
	if beeps != 3 || !sounds.failedLog {
		t.Fatalf("beeps %d logged %v", beeps, sounds.failedLog)
	}

	// Screenshot runs stay silent.
	muted := &Host{c: h.c, u: &ui{opts: Options{Screenshot: "x.png"}}}
	before := prepares.Load()
	playSound(muted, soundIncoming, "")
	loopSound(muted, soundRing, "")()
	if prepares.Load() != before || beeps != 3 {
		t.Fatal("muted host made sound")
	}

	sounds.stopAll()
	if len(sounds.streams) != 0 {
		t.Fatal("stopAll kept streams")
	}
	for i, s := range created {
		if s.live() {
			t.Fatalf("stream %d survived stopAll", i)
		}
	}
}

func TestCallTimers(t *testing.T) {
	testUI(t)
	mc := glib.MainContextDefault()
	pump := func(cond func() bool, limit time.Duration) bool {
		for deadline := time.Now().Add(limit); !cond(); {
			if time.Now().After(deadline) {
				return false
			}
			mc.Iteration(false)
			time.Sleep(time.Millisecond)
		}
		return true
	}
	fired := 0
	cancel := callAfter(10*time.Millisecond, func() { fired++ })
	if !pump(func() bool { return fired == 1 }, 2*time.Second) {
		t.Fatal("callAfter did not fire")
	}
	cancel() // after firing: a no-op (no GLib warning)
	cancel()

	stopped := 0
	cancel = callAfter(20*time.Millisecond, func() { stopped++ })
	cancel()
	cancel()
	pump(func() bool { return false }, 80*time.Millisecond)
	if stopped != 0 {
		t.Fatal("cancelled callAfter fired")
	}

	ticks := 0
	stop := callEvery(time.Second, func() { ticks++ })
	if !pump(func() bool { return ticks >= 1 }, 3*time.Second) {
		t.Fatal("callEvery did not tick")
	}
	fast := 0
	stopFast := callEvery(15*time.Millisecond, func() { fast++ })
	if !pump(func() bool { return fast >= 2 }, 2*time.Second) {
		stopFast()
		t.Fatal("callEvery ignored sub-second intervals")
	}
	stopFast()
	stop()
	stop()
	n := ticks
	pump(func() bool { return false }, 1200*time.Millisecond)
	if ticks != n {
		t.Fatal("callEvery ticked after stop")
	}
}

func TestCallOverlayFocusAndAnnounce(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	callTestInstall(t)
	var said []string
	prev := callA11yAnnounce
	t.Cleanup(func() { callA11yAnnounce = prev })
	callA11yAnnounce = func(_ gtk.Widgetter, msg string) { said = append(said, msg) }
	b := newCallTestBackend()
	c1 := callTestRinging("c1", callTestAlice)
	focusIn := func(u *ui, w gtk.Widgetter) bool {
		f := u.window.Focus()
		return f != nil && (gtk.BaseWidget(f).IsAncestor(w) || sameWidget(f, w))
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(callTestAlice),
		uiStep{"ring", func(u *ui) bool { b.emit(c1); return true }},
		uiStep{"announced", func(u *ui) bool {
			if len(said) == 0 {
				return false
			}
			b.emit(c1) // the same call: not announced again
			return true
		}},
		uiStep{"once", func(u *ui) bool {
			if !slices.Equal(said, []string{"Incoming call from Alice"}) {
				failf("said %q", said)
			}
			o := callTestOverlay(u)
			o.setDevicesOpen(true)
			return true
		}},
		uiStep{"listed", func(u *ui) bool {
			o := callTestOverlay(u)
			if !o.devices.loaded || len(o.devices.outputs.btns) == 0 {
				return false
			}
			o.devices.outputs.btns[1].GrabFocus()
			if !focusIn(u, o.devices.outputs.btns[1]) {
				return false // focus lands once the row is mapped
			}
			o.setDevicesOpen(false)
			if !focusIn(u, o.chevron) {
				failf("closing the lists lost the focus")
			}
			o.answer.GrabFocus()
			return true
		}},
		uiStep{"hide with focus inside", func(u *ui) bool {
			if !focusIn(u, callTestOverlay(u).answer) {
				return false
			}
			b.emit(model.Call{ID: "c1", State: model.CallStateIdle})
			return true
		}},
		uiStep{"focus moved to the composer", func(u *ui) bool {
			if callTestOverlay(u).root.Visible() {
				return false
			}
			if !focusIn(u, u.chatView.input.view) {
				failf("focus not on the composer")
			}
			return true
		}},
	)...)
}

func TestCallDevicesWhileRinging(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	s := callTestInstall(t)
	callNow = func() time.Time { s.now = s.now.Add(callSettle); return s.now } // nobody clicks at once
	b := newCallTestBackend()
	b.answer = true
	c1 := callTestRinging("c1", callTestAlice)
	var o *callOverlay
	var ctl *callCtl
	sets := func() []string {
		var out []string
		for _, op := range b.opList() {
			if strings.HasPrefix(op, "in:") || strings.HasPrefix(op, "out:") {
				out = append(out, op)
			}
		}
		return out
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"ring", func(u *ui) bool {
			o, ctl = callTestOverlay(u), callCtlOf(u.c.host())
			b.emit(c1)
			return true
		}},
		uiStep{"open lists", func(u *ui) bool {
			if !o.root.Visible() {
				return false
			}
			o.setDevicesOpen(true)
			return true
		}},
		uiStep{"pick while ringing", func(u *ui) bool {
			if !o.devices.loaded {
				return false
			}
			o.devices.inputs.btns[2].Emit("clicked")  // Headset Mic
			o.devices.outputs.btns[2].Emit("clicked") // HDMI
			o.devices.outputs.btns[1].Emit("clicked") // changed mind: Speakers
			if got := sets(); len(got) != 0 {
				failf("switched devices while ringing: %v", got)
			}
			if o.devices.inputs.activeID() != "headset" || o.devices.outputs.activeID() != "spk" || o.devices.setting {
				failf("pick not shown: %q %q", o.devices.inputs.activeID(), o.devices.outputs.activeID())
			}
			// A re-list while ringing keeps showing the picks.
			c := c1
			c.InputID = "x"
			b.emit(c)
			return true
		}},
		uiStep{"relisted", func(u *ui) bool {
			if b.count("list") != 2 || !o.devices.loaded {
				return false
			}
			if o.devices.inputs.activeID() != "headset" || len(sets()) != 0 {
				failf("re-list lost the pick or switched: %v", sets())
			}
			o.answer.Emit("clicked")
			return true
		}},
		uiStep{"applied on answer", func(u *ui) bool {
			if ctl.busy || b.count("answer") != 1 || ctl.call.State != model.CallStateActive {
				return false
			}
			// Sent before Answer (so the first open uses them), once.
			var seq []string
			for _, op := range b.opList() {
				if op != "list" {
					seq = append(seq, op)
				}
			}
			if !slices.Equal(seq, []string{"in:headset", "out:spk", "answer"}) {
				failf("ops %v", b.opList())
			}
			if got := sets(); !slices.Equal(got, []string{"in:headset", "out:spk"}) {
				failf("applied %v", got)
			}
			if ctl.pendID != "" {
				failf("pending %q", ctl.pendID)
			}
			return true
		}},
		uiStep{"active: live switch", func(u *ui) bool {
			if ctl.call.State != model.CallStateActive || !o.devices.loaded || o.devices.setting {
				return false
			}
			o.devices.outputs.btns[2].Emit("clicked") // HDMI, now applied at once
			return true
		}},
		uiStep{"switched", func(u *ui) bool { return b.count("out:hdmi") == 1 && !o.devices.setting }},
		// Picks for a call rejected (or replaced) are dropped.
		uiStep{"second call", func(u *ui) bool {
			b.emit(callTestRinging("c2", callTestBob))
			return true
		}},
		uiStep{"pick for c2", func(u *ui) bool {
			if ctl.call.ID != "c2" || !o.devices.loaded {
				return false
			}
			o.devices.inputs.btns[1].Emit("clicked") // Built-in Mic
			if ctl.pendID != "c2" {
				failf("pending %q", ctl.pendID)
			}
			o.reject.Emit("clicked")
			return true
		}},
		uiStep{"rejected: dropped", func(u *ui) bool {
			if ctl.busy || b.count("reject") != 1 {
				return false
			}
			if ctl.pendID != "" || b.count("in:mic") != 0 {
				failf("pick survived the reject: %q %v", ctl.pendID, sets())
			}
			b.emit(callTestRinging("c3", callTestAlice))
			return true
		}},
		uiStep{"c3", func(u *ui) bool {
			if ctl.call.ID != "c3" {
				return false
			}
			ctl.pend(true, "headset", "c3")
			b.emit(callTestRinging("c4", callTestBob)) // replaced before answering
			return true
		}},
		uiStep{"replaced: dropped", func(u *ui) bool {
			if ctl.call.ID != "c4" {
				return false
			}
			if ctl.pendID != "" {
				failf("pick for c3 kept for c4")
			}
			return true
		}},
	)...)
}

func TestCallOverlayFocusFollowsButtons(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	callTestInstall(t)
	b := newCallTestBackend()
	c1 := callTestRinging("c1", callTestAlice)
	gate := make(chan struct{})
	focusIs := func(u *ui, w gtk.Widgetter) bool {
		f := u.window.Focus()
		return f != nil && sameWidget(f, w)
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"ring", func(u *ui) bool { b.emit(c1); return true }},
		uiStep{"focus answer", func(u *ui) bool {
			o := callTestOverlay(u)
			if !o.root.Visible() {
				return false
			}
			o.answer.GrabFocus()
			return focusIs(u, o.answer)
		}},
		uiStep{"answered elsewhere", func(u *ui) bool {
			b.emit(callTestWith(c1, model.CallStateActive)) // Answer disappears
			return true
		}},
		uiStep{"focus on hang up", func(u *ui) bool {
			o := callTestOverlay(u)
			if !o.hangUp.Visible() {
				return false
			}
			if !focusIs(u, o.hangUp) {
				failf("focus not moved to Hang up")
			}
			b.cmu.Lock()
			b.gate = gate
			b.cmu.Unlock()
			o.hangUp.Emit("clicked") // locked while in flight
			return true
		}},
		uiStep{"locked: focus on chevron", func(u *ui) bool {
			o := callTestOverlay(u)
			if o.hangUp.Sensitive() {
				return false
			}
			if !focusIs(u, o.chevron) {
				failf("focus not moved to the chevron")
			}
			// The call ends meanwhile; the late failure is not toasted.
			b.setErr("hangup", errors.New("late"))
			b.emit(callTestWith(c1, model.CallStateEnded))
			return true
		}},
		uiStep{"ended", func(u *ui) bool {
			if callCtlOf(u.c.host()).call.State != model.CallStateEnded {
				return false
			}
			u.c.toast("")
			b.cmu.Lock()
			b.gate = nil
			b.cmu.Unlock()
			close(gate)
			return true
		}},
		uiStep{"settled", func(u *ui) bool { return !callCtlOf(u.c.host()).busy }},
		uiStep{"no stale toast", func(u *ui) bool {
			if callTestToast(u) != "" {
				failf("toast for an ended call: %q", callTestToast(u))
			}
			return true
		}},
	)...)
}

func TestCallOwnChatAndPrune(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	callTestInstall(t)
	b := newCallTestBackend()
	b.chats = append(b.chats, model.Chat{ID: "me@s.whatsapp.net", Name: "Me (You)", LastAt: extT0.Add(-3 * time.Hour)})
	var h *Host
	var win *gtk.ApplicationWindow
	callBtn := func(u *ui) *gtk.Button {
		for _, e := range u.chatView.header {
			if e.id == headerCall {
				btn, _ := e.widget.(*gtk.Button)
				return btn
			}
		}
		return nil
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"self known", func(u *ui) bool { h, win = u.c.host(), u.window; return h.SelfJID() != "" }},
		stepOpen("me@s.whatsapp.net"),
		uiStep{"own chat: hidden", func(u *ui) bool {
			if btn := callBtn(u); btn == nil || btn.Visible() {
				failf("call button on our own chat")
			}
			return true
		}},
		stepOpen(callTestAlice),
		uiStep{"other chat: shown", func(u *ui) bool {
			if btn := callBtn(u); btn == nil || !btn.Visible() {
				failf("call button missing")
			}
			if _, ok := callCtls[h]; !ok {
				failf("controller missing")
			}
			return true
		}},
	)...)
	win.Destroy() // the window closes (unrealized)
	if _, ok := callCtls[h]; ok {
		t.Fatal("controller kept after the window closed")
	}
}

// TestCallPendingAppliedOnce: picks made while a call rings reach the
// backend exactly once, whichever route answers it: the overlay (before
// Answer), the notification, an Active state from elsewhere, an Active
// state racing an in-flight Answer; they are dropped when it ends first.
func TestCallPendingAppliedOnce(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	s := callTestInstall(t)
	callNow = func() time.Time { s.now = s.now.Add(callSettle); return s.now } // nobody clicks at once
	b := newCallTestBackend()
	var o *callOverlay
	var ctl *callCtl
	gate := make(chan struct{})
	count := func(op string) int { return b.count(op) }
	ring := func(id string) uiStep {
		return uiStep{"ring " + id, func(u *ui) bool {
			b.emit(callTestRinging(id, callTestAlice))
			return true
		}}
	}
	ringing := func(id string) func(*ui) bool {
		return func(*ui) bool { return ctl.call.ID == id && o.devices.loaded && !o.devices.setting }
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"setup", func(u *ui) bool {
			o, ctl = callTestOverlay(u), callCtlOf(u.c.host())
			return true
		}},
		ring("c1"),
		uiStep{"open", func(u *ui) bool {
			if !o.root.Visible() {
				return false
			}
			o.setDevicesOpen(true)
			return true
		}},
		// 1. Answered elsewhere: the Active state applies the pick, once.
		uiStep{"pick c1", func(u *ui) bool {
			if !ringing("c1")(u) {
				return false
			}
			o.devices.inputs.btns[2].Emit("clicked") // Headset Mic
			b.emit(callTestWith(callTestRinging("c1", callTestAlice), model.CallStateConnecting))
			return true
		}},
		uiStep{"c1 applied", func(u *ui) bool {
			if count("in:headset") != 1 || ctl.pendID != "" {
				return false
			}
			b.emit(callTestWith(callTestRinging("c1", callTestAlice), model.CallStateActive))
			return true
		}},
		uiStep{"c1 once", func(u *ui) bool {
			if ctl.call.State != model.CallStateActive || o.devices.setting {
				return false
			}
			if count("in:headset") != 1 || count("answer") != 0 {
				failf("ops %v", b.opList())
			}
			b.emit(callTestWith(callTestRinging("c1", callTestAlice), model.CallStateEnded))
			return true
		}},
		// 2. Answered from the notification: sent before Answer, once.
		ring("c2"),
		uiStep{"pick c2", func(u *ui) bool {
			if !ringing("c2")(u) {
				return false
			}
			o.devices.outputs.btns[2].Emit("clicked") // HDMI
			b.cmu.Lock()
			b.answer = true
			b.cmu.Unlock()
			ctl.fromNotification(callAnswer, "c2")
			return true
		}},
		uiStep{"c2 answered", func(u *ui) bool {
			return !ctl.busy && ctl.call.State == model.CallStateActive && !o.devices.setting
		}},
		uiStep{"c2 once", func(u *ui) bool {
			ops := b.opList()
			i := slices.Index(ops, "out:hdmi")
			if count("out:hdmi") != 1 || i < 0 || i+1 >= len(ops) || ops[i+1] != "answer" || ctl.pendID != "" {
				failf("ops %v pending %q", ops, ctl.pendID)
			}
			b.emit(callTestWith(callTestRinging("c2", callTestAlice), model.CallStateEnded))
			return true
		}},
		// 3. Active arrives while our Answer is in flight: still once.
		ring("c3"),
		uiStep{"pick c3", func(u *ui) bool {
			if !ringing("c3")(u) {
				return false
			}
			b.cmu.Lock()
			b.answer = false
			b.gate = gate
			b.cmu.Unlock()
			o.devices.inputs.btns[1].Emit("clicked") // Built-in Mic
			o.answer.Emit("clicked")
			b.emit(callTestWith(callTestRinging("c3", callTestAlice), model.CallStateActive))
			return true
		}},
		uiStep{"c3 active during answer", func(u *ui) bool {
			if ctl.call.State != model.CallStateActive {
				return false
			}
			if !ctl.busy || ctl.pendID != "c3" {
				failf("busy %v pending %q", ctl.busy, ctl.pendID)
			}
			b.cmu.Lock()
			b.gate = nil
			b.cmu.Unlock()
			close(gate)
			return true
		}},
		uiStep{"c3 settled", func(u *ui) bool { return !ctl.busy && count("answer") == 2 && !o.devices.setting }},
		uiStep{"c3 once", func(u *ui) bool {
			if count("in:mic") != 1 || ctl.pendID != "" {
				failf("ops %v pending %q", b.opList(), ctl.pendID)
			}
			b.emit(callTestWith(callTestRinging("c3", callTestAlice), model.CallStateEnded))
			return true
		}},
		// 4. A failing switch before Answer still answers, with a toast.
		ring("c4"),
		uiStep{"pick c4", func(u *ui) bool {
			if !ringing("c4")(u) {
				return false
			}
			b.setErr("in:headset", errors.New("gone"))
			o.devices.inputs.btns[2].Emit("clicked")
			u.c.toast("")
			o.answer.Emit("clicked")
			return true
		}},
		uiStep{"c4 answered", func(u *ui) bool { return !ctl.busy && count("answer") == 3 }},
		uiStep{"c4 toast", func(u *ui) bool {
			if callTestToast(u) != "Couldn't switch the audio device" || count("in:headset") != 2 || ctl.pendID != "" {
				failf("toast %q ops %v pending %q", callTestToast(u), b.opList(), ctl.pendID)
			}
			b.setErr("in:headset", nil)
			b.emit(callTestWith(callTestRinging("c4", callTestAlice), model.CallStateEnded))
			return true
		}},
		// 5. Ended before it was answered: the pick is dropped, unsent.
		ring("c5"),
		uiStep{"pick c5", func(u *ui) bool {
			if !ringing("c5")(u) {
				return false
			}
			o.devices.outputs.btns[1].Emit("clicked") // Speakers
			if ctl.pendID != "c5" {
				failf("pending %q", ctl.pendID)
			}
			b.emit(callTestWith(callTestRinging("c5", callTestAlice), model.CallStateEnded))
			return true
		}},
		uiStep{"c5 dropped", func(u *ui) bool {
			if ctl.call.State != model.CallStateEnded {
				return false
			}
			if ctl.pendID != "" || count("out:spk") != 0 {
				failf("pending %q ops %v", ctl.pendID, b.opList())
			}
			return true
		}},
	)...)
}

// TestCallWindowDestroyedTwice: the window closing while a call rings (the
// application's own shutdown destroys it again later, and the controller's
// shutdown hook runs after that) silences everything once, prunes the
// controller for good (late events, logout and notification actions do
// not bring it back) and survives repeated destroys and shutdowns. Hiding
// the window (close to tray) keeps the controller.
func TestCallWindowDestroyedTwice(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	s := callTestInstall(t)
	b := newCallTestBackend()
	b.answer = true
	var (
		h      *Host
		win    *gtk.ApplicationWindow
		app    *gtk.Application
		ctl    *callCtl
		events atomic.Int32
	)
	registerEventHandler(model.EventCall, "zz-call-test-probe", func(*Host, model.Event) { events.Add(1) })
	c1 := callTestRinging("c1", callTestAlice)
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"ring", func(u *ui) bool {
			h, win, app, ctl = u.c.host(), u.window, u.app, callCtlOf(u.c.host())
			b.emit(c1)
			return true
		}},
		uiStep{"ringing, lists open", func(u *ui) bool {
			if !s.ringing || len(s.notes) != 1 {
				return false
			}
			o := ctl.overlay
			o.setDevicesOpen(true)
			o.answer.GrabFocus()
			return o.devices.loaded
		}},
		uiStep{"hide keeps the controller", func(u *ui) bool {
			win.SetVisible(false)
			if callCtls[h] != ctl || ctl.down {
				failf("hiding the window dropped the call controller")
			}
			win.SetVisible(true)
			return true
		}},
		uiStep{"window destroyed", func(u *ui) bool {
			if callCtls[h] != ctl {
				failf("controller lost before the window closed")
			}
			app.Hold() // keep the application while the window is gone
			ctl.pend(true, "headset", "c1")
			ctl.overlay.devices.load() // in flight while the window goes
			win.Destroy()
			if _, ok := callCtls[h]; ok {
				failf("controller kept after the window closed")
			}
			if s.ringing || len(s.withdrawn) != 1 || !ctl.down || ctl.overlay != nil || ctl.pendID != "" {
				failf("not silenced: ringing %v withdrawn %v down %v", s.ringing, s.withdrawn, ctl.down)
			}
			win.Destroy() // twice
			ctl.shutdown()
			ctl.shutdown()
			return true
		}},
		uiStep{"late event", func(u *ui) bool {
			events.Store(0)
			b.emit(callTestRinging("c2", callTestBob))
			b.events <- model.Event{Type: model.EventLoggedOut}
			ctl.fromNotification(callAnswer, "c1")
			ctl.act(callHangUp)
			return true
		}},
		uiStep{"still pruned", func(u *ui) bool {
			if events.Load() == 0 {
				return false
			}
			if _, ok := callCtls[h]; ok {
				failf("an event after the window closed recreated the controller")
			}
			if s.ringing || s.rings != 1 || len(s.notes) != 1 || b.count("answer") != 0 || b.count("hangup") != 0 {
				failf("rang %d notes %d ops %v after close", s.rings, len(s.notes), b.opList())
			}
			app.Release()
			return true
		}},
	)...)
	// The runner's shutdown ran the controller's shutdown hook and
	// destroyed the window again.
	win.Destroy()
	ctl.shutdown()
	if _, ok := callCtls[h]; ok {
		t.Fatal("controller back after shutdown")
	}
}

// callTestTexture is the picture the card shows (nil: none).
func callTestTexture(o *callOverlay) *gdk.Texture {
	p := o.videoPic.Paintable()
	if p == nil {
		return nil
	}
	return gdk.BaseTexture(p.Cast().(gdk.Texturer))
}

func TestCallVideoOverlayAndMute(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	s := callTestInstall(t)
	var said []string
	prevAnnounce := callA11yAnnounce
	t.Cleanup(func() { callA11yAnnounce = prevAnnounce })
	callA11yAnnounce = func(_ gtk.Widgetter, msg string) { said = append(said, msg) }
	b := newCallTestBackend()
	ring := callTestRinging("v1", callTestAlice)
	ring.Video = true
	ring.VideoActive = true
	frame := make([]byte, 16*16*4)
	for y := range 16 {
		for x := range 16 {
			i := (y*16 + x) * 4
			frame[i], frame[i+1], frame[i+2], frame[i+3] = byte(x*16), byte(y*16), 64, 255
		}
	}
	var o *callOverlay
	var ctl *callCtl
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"ring", func(u *ui) bool {
			o, ctl = callTestOverlay(u), callCtlOf(u.c.host())
			b.setFrame(model.VideoFrame{Data: frame, Width: 16, Height: 16})
			b.emit(ring)
			return true
		}},
		uiStep{"ringing video", func(u *ui) bool {
			if !o.root.Visible() || len(s.notes) == 0 || len(said) == 0 {
				return false
			}
			if o.status.Text() != "Incoming video call" || !o.cameraLine.root.Visible() {
				failf("status %q camera line %v", o.status.Text(), o.cameraLine.root.Visible())
			}
			if got := callTestButtons(o); !slices.Equal(got, []string{"Answer", "Reject"}) {
				failf("buttons %q", got)
			}
			if o.videoBox.Visible() || o.mute.btn.Visible() {
				failf("video box %v mute %v while ringing", o.videoBox.Visible(), o.mute.btn.Visible())
			}
			if s.notes[0].Title != "Incoming video call" || s.notes[0].Body != "Alice · Answering turns your camera on" || !slices.Equal(said, []string{"Incoming video call from Alice", "Answering turns your camera on"}) {
				failf("note %+v said %q", s.notes[0], said)
			}
			b.emit(model.Call{ID: "v1", PeerJID: callTestAlice, ChatJID: callTestAlice,
				Direction: model.CallIncoming, State: model.CallStateActive, Video: true, VideoActive: true})
			return true
		}},
		uiStep{"active video frame", func(u *ui) bool {
			if ctl.shown.State != model.CallStateActive || !o.videoBox.Visible() || !o.videoPic.Visible() || o.frameSeq != 1 {
				return false
			}
			if o.status.Text() != "Active" || !o.mute.btn.Visible() || o.mute.btn.TooltipText() != "Mute" || o.videoHint.Visible() {
				failf("active: status %q mute %v %q hint %v", o.status.Text(), o.mute.btn.Visible(), o.mute.btn.TooltipText(), o.videoHint.Visible())
			}
			if s.tickers != 2 { // duration + video polling
				failf("tickers %d", s.tickers)
			}
			if s.every(callVideoPoll) != 1 {
				failf("video polling timer missing")
			}
			tex := callTestTexture(o)
			if tex == nil || tex.Width() != 16 || tex.Height() != 16 {
				failf("picture %v, want a 16x16 texture", tex)
				return true
			}
			// Decode the saved PNG to verify stride and pixel order.
			img, err := png.Decode(bytes.NewReader(tex.SaveToPNGBytes().Data()))
			if err != nil {
				failf("decode rendered texture: %v", err)
			} else if r, g, bl, _ := img.At(5, 2).RGBA(); uint8(r>>8) != 80 || uint8(g>>8) != 32 || uint8(bl>>8) != 64 {
				failf("pixel (5,2) = %d,%d,%d, want 80,32,64", r>>8, g>>8, bl>>8)
			}
			// A newer frame is picked up by the polling timer.
			b.setFrame(model.VideoFrame{Data: make([]byte, 8*8*4), Width: 8, Height: 8})
			if n := s.every(callVideoPoll); n != 1 {
				failf("polling timer fired %d times", n)
			}
			if o.frameSeq != 2 || !o.videoPic.Visible() {
				failf("new frame: seq %d visible %v", o.frameSeq, o.videoPic.Visible())
			}
			if tex = callTestTexture(o); tex == nil || tex.Width() != 8 || tex.Height() != 8 {
				failf("updated picture %v, want 8x8", tex)
			}
			o.mute.btn.Emit("clicked")
			return true
		}},
		uiStep{"muted", func(u *ui) bool {
			if ctl.muteBusy || !ctl.call.Muted {
				return false
			}
			if b.count("mute:true") != 1 || o.mute.btn.TooltipText() != "Unmute" {
				failf("mute ops %v label %q", b.opList(), o.mute.btn.TooltipText())
			}
			b.setErr("mute:false", errors.New("boom"))
			o.mute.btn.Emit("clicked")
			return true
		}},
		uiStep{"mute failed", func(u *ui) bool {
			if ctl.muteBusy {
				return false
			}
			if callTestToast(u) != "Couldn't mute the call" || b.count("mute:false") != 1 || o.mute.btn.TooltipText() != "Unmute" {
				failf("toast %q ops %v label %q", callTestToast(u), b.opList(), o.mute.btn.TooltipText())
			}
			b.setErr("mute:false", nil)
			b.emit(model.Call{ID: "v1", PeerJID: callTestAlice, ChatJID: callTestAlice,
				Direction: model.CallIncoming, State: model.CallStateActive, Video: true, VideoActive: false, Muted: true})
			return true
		}},
		uiStep{"camera off", func(u *ui) bool {
			if o.call.VideoActive {
				return false
			}
			if !o.videoBox.Visible() || o.videoPic.Visible() || callTestTexture(o) != nil || !o.videoHint.Visible() || o.videoHint.Text() != "Their camera is off" {
				failf("camera off: box %v pic %v hint %v %q", o.videoBox.Visible(), o.videoPic.Visible(), o.videoHint.Visible(), o.videoHint.Text())
			}
			if s.tickers != 1 { // video polling stopped, duration timer stays
				failf("tickers %d", s.tickers)
			}
			b.emit(model.Call{ID: "v1", PeerJID: callTestAlice, ChatJID: callTestAlice,
				Direction: model.CallIncoming, State: model.CallStateEnded, Video: true, Muted: true})
			return true
		}},
		uiStep{"ended", func(u *ui) bool {
			if ctl.call.State != model.CallStateEnded {
				return false
			}
			if o.videoBox.Visible() || s.tickers != 0 {
				failf("ended: video box %v tickers %d", o.videoBox.Visible(), s.tickers)
			}
			return true
		}},
	)...)
}

func TestCallHeaderVideoAction(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	callTestInstall(t)
	b := newCallTestBackend()
	videoBtn := func(u *ui) *gtk.Button {
		for _, e := range u.chatView.header {
			if e.id == headerVideoCall {
				btn, _ := e.widget.(*gtk.Button)
				return btn
			}
		}
		return nil
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen("grp@g.us"),
		uiStep{"group: hidden", func(u *ui) bool {
			if btn := videoBtn(u); btn == nil || btn.Visible() {
				failf("video call button on a group")
			}
			return true
		}},
		stepOpen(callTestAlice),
		uiStep{"direct: shown, places video", func(u *ui) bool {
			btn := videoBtn(u)
			if btn == nil || !btn.Visible() || btn.TooltipText() != "Video call" {
				failf("video call button missing: %v", btn)
				return true
			}
			btn.Emit("clicked")
			return true
		}},
		uiStep{"placed", func(u *ui) bool {
			if callCtlOf(u.c.host()).placing {
				return false
			}
			if b.count("video:"+callTestAlice) != 1 || b.count("place:"+callTestAlice) != 0 {
				failf("ops %v", b.opList())
			}
			return true
		}},
	)...)
}

type callServiceOnly struct {
	*extBackend
	model.CallService
}

func TestCallCardVideoCallbackNeedsVideoService(t *testing.T) {
	testUI(t)
	for _, tc := range []struct {
		name    string
		backend model.Backend
		want    bool
	}{
		{"service-only backend", &callServiceOnly{extBackend: newExtBackend(), CallService: newCallTestBackend()}, true},
		{"video backend", newCallTestBackend(), true},
	} {
		h := &Host{c: &Context{Backend: tc.backend}}
		p := &callCard{
			root: gtk.NewBox(gtk.OrientationHorizontal, 0), h: h,
			voice: newIcon(callVoiceIcon, 22, ""), video: newIcon(callVideoIcon, 22, ""),
			title: gtk.NewLabel(""), detail: gtk.NewLabel(""),
		}
		if !p.Bind(BubbleBinding{Host: h, Chat: model.Chat{ID: callTestAlice, Kind: model.ChatDirect},
			Msg: model.Message{ChatID: callTestAlice, Text: "Missed video call\nClick to call back"}}) {
			t.Fatalf("%s: Bind returned false", tc.name)
		}
		if p.callback != tc.want || p.callbackVideo != (tc.name == "video backend") {
			t.Fatalf("%s: callback %v video %v, want %v (detail %q)", tc.name, p.callback, p.callbackVideo, tc.want, p.detail.Text())
		}
		wantDetail := "Call back with video" // it turns the camera on: said before the click
		if tc.name == "service-only backend" {
			wantDetail = "Call back by voice"
		}
		if p.detail.Text() != wantDetail || p.root.TooltipText() != wantDetail {
			t.Fatalf("%s: detail %q, tooltip %q, want %q", tc.name, p.detail.Text(), p.root.TooltipText(), wantDetail)
		}
		// A voice call: as ever.
		p.Bind(BubbleBinding{Host: h, Chat: model.Chat{ID: callTestAlice, Kind: model.ChatDirect},
			Msg: model.Message{ChatID: callTestAlice, Text: "Missed voice call\nClick to call back"}})
		if !p.callback || p.callbackVideo || p.detail.Text() != "Click to call back" || p.root.TooltipText() != "Call back" {
			t.Fatalf("%s, voice: callback %v video %v detail %q tooltip %q", tc.name, p.callback, p.callbackVideo, p.detail.Text(), p.root.TooltipText())
		}
	}
}

func TestCallMuteKeepsFocusWhileBusy(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	callTestInstall(t)
	b := newCallTestBackend()
	gate := make(chan struct{})
	focusOn := func(u *ui, w gtk.Widgetter) bool {
		f := u.window.Focus()
		return f != nil && (gtk.BaseWidget(f).IsAncestor(w) || sameWidget(f, w))
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"active call", func(u *ui) bool {
			b.emit(model.Call{ID: "m1", PeerJID: callTestAlice, ChatJID: callTestAlice,
				Direction: model.CallOutgoing, State: model.CallStateActive})
			return true
		}},
		uiStep{"focus mute", func(u *ui) bool {
			o := callTestOverlay(u)
			if !o.root.Visible() || !o.mute.btn.Visible() {
				return false
			}
			o.mute.btn.GrabFocus()
			return focusOn(u, &o.mute.btn.Widget)
		}},
		uiStep{"click mute", func(u *ui) bool {
			o := callTestOverlay(u)
			ctl := callCtlOf(u.c.host())
			if !focusOn(u, &o.mute.btn.Widget) {
				return false
			}
			b.setGate("mute:true", gate)
			o.mute.btn.Emit("clicked")
			if !ctl.muteBusy {
				failf("mute not marked busy")
			}
			if !focusOn(u, &o.mute.btn.Widget) {
				failf("focus moved off Mute while busy")
			}
			close(gate)
			b.setGate("mute:true", nil)
			return true
		}},
		uiStep{"mute settled", func(u *ui) bool {
			ctl := callCtlOf(u.c.host())
			if ctl.muteBusy {
				return false
			}
			if !callTestOverlay(u).mute.btn.Sensitive() {
				failf("mute disabled after settling")
			}
			return true
		}},
	)...)
}

func TestCallVideoPaneNeedsVideoService(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	s := callTestInstall(t)
	b := &callServiceOnly{extBackend: newExtBackend(), CallService: newCallTestBackend()}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"video call on voice-only backend", func(u *ui) bool {
			b.events <- model.Event{Type: model.EventCall, Call: &model.Call{ID: "v1", PeerJID: callTestAlice,
				ChatJID: callTestAlice, Direction: model.CallIncoming, State: model.CallStateActive,
				Video: true, VideoActive: true}}
			return true
		}},
		uiStep{"pane hidden", func(u *ui) bool {
			o := callTestOverlay(u)
			if !o.root.Visible() || o.call.ID != "v1" {
				return false
			}
			if o.videoBox.Visible() || o.cameraLine.root.Visible() || o.mute.btn.Visible() || o.camera.btn.Visible() {
				failf("video, camera or mute shown without CallVideoService")
			}
			if got := callTestButtons(o); !slices.Equal(got, []string{"Hang up"}) || o.left.Visible() {
				failf("buttons %q, left half shown %v", got, o.left.Visible())
			}
			if s.tickers != 1 { // only the duration timer
				failf("tickers %d", s.tickers)
			}
			return true
		}},
	)...)
}

func TestCallHeaderVideoActionVoiceOnly(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	callTestInstall(t)
	b := &callServiceOnly{extBackend: newExtBackend(), CallService: newCallTestBackend()}
	btnFor := func(u *ui, id string) *gtk.Button {
		for _, e := range u.chatView.header {
			if e.id == id {
				btn, _ := e.widget.(*gtk.Button)
				return btn
			}
		}
		return nil
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		stepOpen(callTestAlice),
		uiStep{"voice shown, video hidden", func(u *ui) bool {
			voice, video := btnFor(u, headerCall), btnFor(u, headerVideoCall)
			if voice == nil || !voice.Visible() {
				failf("voice call action missing on voice-only backend")
			}
			if video == nil || video.Visible() {
				failf("video call action shown without CallVideoService")
			}
			return true
		}},
	)...)
}

func TestCallOverlayHiddenSameIDClearsVideo(t *testing.T) {
	isolateExtensions(t)
	registerCallExtensions()
	s := callTestInstall(t)
	b := newCallTestBackend()
	frame := make([]byte, 4*4*4)
	var o *callOverlay
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"ring", func(u *ui) bool {
			o = callTestOverlay(u)
			b.setFrame(model.VideoFrame{Data: frame, Width: 4, Height: 4})
			ring := callTestRinging("same", callTestAlice)
			ring.Video, ring.VideoActive = true, true
			b.emit(ring)
			return true
		}},
		uiStep{"active video", func(u *ui) bool {
			b.emit(model.Call{ID: "same", PeerJID: callTestAlice, ChatJID: callTestAlice,
				Direction: model.CallIncoming, State: model.CallStateActive, Video: true, VideoActive: true})
			return true
		}},
		uiStep{"frame shown", func(u *ui) bool {
			return o.frameSeq == 1 && o.videoPic.Visible() && o.mute.btn.Visible() && o.cameraLine.root.Visible()
		}},
		uiStep{"hide same ID", func(u *ui) bool {
			b.emit(model.Call{ID: "same", PeerJID: callTestAlice, ChatJID: callTestAlice,
				Direction: model.CallIncoming, State: model.CallStateIdle})
			return true
		}},
		uiStep{"cleared while hidden", func(u *ui) bool {
			if o.root.Visible() || o.call.State != model.CallStateIdle {
				return false
			}
			if o.hasFrame || o.frameSeq != 0 || o.videoPic.Paintable() != nil {
				failf("retained video frame after hide: frame %v seq %d", o.hasFrame, o.frameSeq)
			}
			if o.videoBox.Visible() || o.videoPic.Visible() || o.videoHint.Visible() ||
				o.cameraLine.root.Visible() || o.mute.btn.Visible() || o.camera.btn.Visible() {
				failf("stale video UI after hide: box %v pic %v hint %v camera line %v mute %v camera %v",
					o.videoBox.Visible(), o.videoPic.Visible(), o.videoHint.Visible(),
					o.cameraLine.root.Visible(), o.mute.btn.Visible(), o.camera.btn.Visible())
			}
			if s.tickers != 0 {
				failf("timers left running: %d", s.tickers)
			}
			return true
		}},
	)...)
}
