package gtkui

import (
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// typingRig drives a typingNotifier with a manual clock and timers.
type typingRig struct {
	t     *typingNotifier
	now   time.Time
	sent  []string
	timer func() // pending idle callback
	gen   int
}

func newTypingRig() *typingRig {
	r := &typingRig{now: time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)}
	r.t = newTypingNotifier(func(chat string, composing bool) {
		state := "paused"
		if composing {
			state = "composing"
		}
		r.sent = append(r.sent, chat+":"+state)
	}, func(d time.Duration, f func()) func() {
		if d != typingIdle {
			panic("unexpected delay")
		}
		r.gen++
		gen := r.gen
		r.timer = f
		return func() {
			if r.gen == gen {
				r.timer = nil
			}
		}
	})
	r.t.now = func() time.Time { return r.now }
	return r
}

func (r *typingRig) fire() {
	f := r.timer
	r.timer = nil
	if f != nil {
		f()
	}
}

func TestTypingNotifierThrottles(t *testing.T) {
	r := newTypingRig()
	for i := 0; i < 20; i++ { // a burst of keystrokes sends one "composing"
		r.t.keystroke("a")
		r.now = r.now.Add(100 * time.Millisecond)
	}
	if !reflect.DeepEqual(r.sent, []string{"a:composing"}) {
		t.Fatalf("burst sent %v", r.sent)
	}
	r.fire() // 3 s idle
	if !reflect.DeepEqual(r.sent, []string{"a:composing", "a:paused"}) {
		t.Fatalf("idle sent %v", r.sent)
	}
	r.fire() // nothing pending
	r.t.stop()
	if len(r.sent) != 2 {
		t.Fatalf("stop after paused sent %v", r.sent)
	}
	// Typing again starts a new "composing".
	r.t.keystroke("a")
	if r.sent[len(r.sent)-1] != "a:composing" || len(r.sent) != 3 {
		t.Fatalf("resume sent %v", r.sent)
	}
}

func TestTypingNotifierRefreshesDuringLongTyping(t *testing.T) {
	r := newTypingRig()
	for i := 0; i <= 25; i++ { // 25 s of steady typing, one key per second
		r.t.keystroke("a")
		r.now = r.now.Add(time.Second)
	}
	want := []string{"a:composing", "a:composing", "a:composing"} // t=0, 10, 20
	if !reflect.DeepEqual(r.sent, want) {
		t.Fatalf("sent %v, want %v", r.sent, want)
	}
}

func TestTypingNotifierChatSwitchAndStop(t *testing.T) {
	r := newTypingRig()
	r.t.keystroke("a")
	r.t.keystroke("b") // typing moved to another chat: a paused, b composing
	if !reflect.DeepEqual(r.sent, []string{"a:composing", "a:paused", "b:composing"}) {
		t.Fatalf("switch sent %v", r.sent)
	}
	r.t.stop() // sent or emptied
	if r.sent[len(r.sent)-1] != "b:paused" || r.timer != nil {
		t.Fatalf("stop sent %v, timer pending %v", r.sent, r.timer != nil)
	}
	r.t.keystroke("") // a chat without presence (channel)
	if len(r.sent) != 4 || r.timer != nil {
		t.Fatalf("no-presence chat sent %v", r.sent)
	}
	r.t.keystroke("c")
	r.t.keystroke("")
	if !reflect.DeepEqual(r.sent[4:], []string{"c:composing", "c:paused"}) {
		t.Fatalf("leaving to a no-presence chat sent %v", r.sent)
	}
}

func TestSerialQueueOrderAndBound(t *testing.T) {
	var q serialQueue
	var mu sync.Mutex
	var got []int
	block := make(chan struct{})
	started := make(chan struct{})
	q.push(func() { close(started); <-block })
	<-started
	for i := 0; i < maxQueued+5; i++ {
		i := i
		q.push(func() { mu.Lock(); got = append(got, i); mu.Unlock() })
	}
	close(block)
	deadline := time.Now().Add(5 * time.Second)
	for {
		q.mu.Lock()
		idle := !q.running
		q.mu.Unlock()
		if idle {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("queue did not drain")
		}
		time.Sleep(time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != maxQueued || got[0] != 5 || got[len(got)-1] != maxQueued+4 {
		t.Fatalf("ran %v", got)
	}
	for i := 1; i < len(got); i++ {
		if got[i] != got[i-1]+1 {
			t.Fatalf("out of order: %v", got)
		}
	}
	// The queue restarts after going idle.
	done := make(chan struct{})
	q.push(func() { close(done) })
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("queue did not restart")
	}
}

func TestMentionAllEligibility(t *testing.T) {
	group := make([]model.Member, 33)
	group[0] = model.Member{JID: "321@lid"}
	hasAll := func(ms []model.Member) bool {
		choices := view.MentionCandidates(groupSuggestions(ms, "123@s.whatsapp.net", "321@lid"), "all", 8)
		return len(choices) == 1 && choices[0].All
	}
	if !hasAll(group[:32]) || hasAll(group) || hasAll(group[1:]) {
		t.Fatal("incorrect @all availability for a member or a missing self")
	}
	group[0].IsAdmin = true
	if !hasAll(group) {
		t.Fatal("admin cannot mention the group")
	}
}

func TestMentionMembers(t *testing.T) {
	g := []model.Member{
		{JID: "919876543210@s.whatsapp.net", Phone: "+91 98765 43210", Name: "Me"},
		{JID: "919800100101@s.whatsapp.net", Phone: "+91 98001 00101", Name: "Meera"},
		{JID: "919800100102@s.whatsapp.net", Phone: "+91 98001 00102", Name: "Rohit B", IsAdmin: true},
		{JID: "919800099999@s.whatsapp.net", Phone: "+91 98000 99999"},
		{JID: "12345@lid"},
		{JID: "अनन्या@s.whatsapp.net", Name: "अनन्या"},
	}
	got := mentionMembers(g, "919876543210:12@s.whatsapp.net")
	want := []view.Member{
		{JID: "919876543210@s.whatsapp.net", Name: "Me", Phone: "+91 98765 43210", Self: true},
		{JID: "919800100101@s.whatsapp.net", Name: "Meera", Phone: "+91 98001 00101"},
		{JID: "919800100102@s.whatsapp.net", Name: "Rohit B", Phone: "+91 98001 00102"},
		{JID: "919800099999@s.whatsapp.net", Phone: "+91 98000 99999"},
		{JID: "12345@lid"},
		{JID: "अनन्या@s.whatsapp.net", Name: "अनन्या"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
	// Unknown self: nobody is marked; a LID self never matches.
	for _, self := range []string{"", "1@lid"} {
		for _, m := range mentionMembers(g, self) {
			if m.Self {
				t.Fatalf("self %q marked %+v", self, m)
			}
		}
	}
	if got := mentionMembers(nil, ""); len(got) != 0 {
		t.Fatalf("empty group %v", got)
	}
	// End to end with the view helpers: the unnamed member is found by number
	// and self is never offered.
	c := view.MentionCandidates(mentionMembers(g, "919876543210@s.whatsapp.net"), "99999", 8)
	if len(c) != 1 || c[0].Label() != "+91 98000 99999" {
		t.Fatalf("candidates %+v", c)
	}
}

func TestMentionKeyAction(t *testing.T) {
	cases := []struct {
		key   uint
		state gdk.ModifierType
		want  mentionKey
	}{
		{gdk.KEY_Up, 0, mentionUp},
		{gdk.KEY_KP_Up, 0, mentionUp},
		{gdk.KEY_Down, 0, mentionDown},
		{gdk.KEY_KP_Down, gdk.ShiftMask, mentionDown},
		{gdk.KEY_Return, 0, mentionPick},
		{gdk.KEY_KP_Enter, 0, mentionPick},
		{gdk.KEY_ISO_Enter, gdk.LockMask, mentionPick}, // caps lock is not a modifier here
		{gdk.KEY_Tab, 0, mentionPick},
		{gdk.KEY_KP_Tab, 0, mentionPick},
		{gdk.KEY_Tab, gdk.ShiftMask, mentionNone},
		{gdk.KEY_Return, gdk.ShiftMask, mentionNone}, // newline
		{gdk.KEY_Return, gdk.ControlMask, mentionNone},
		{gdk.KEY_Escape, 0, mentionDismiss},
		{gdk.KEY_a, 0, mentionNone},
		{gdk.KEY_space, 0, mentionNone},
	}
	for _, tc := range cases {
		if got := mentionKeyAction(tc.key, tc.state); got != tc.want {
			t.Errorf("key %#x state %v = %v, want %v", tc.key, tc.state, got, tc.want)
		}
	}
}
