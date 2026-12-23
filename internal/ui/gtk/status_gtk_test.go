// GTK display tests of the Status tab (see sidebar_gtk_test.go for why
// they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// statusStub is a backend with a scripted StatusService.
type statusStub struct {
	*sidebarBackend
	updates func(ctx context.Context) ([]model.StatusGroup, error)

	mu      sync.Mutex
	viewed  []string // MarkStatusViewed calls: "poster/id"
	viewErr error
}

func (s *statusStub) StatusUpdates(ctx context.Context) ([]model.StatusGroup, error) {
	return s.updates(ctx)
}

func (s *statusStub) MarkStatusViewed(_ context.Context, poster, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.viewed = append(s.viewed, poster+"/"+id)
	return s.viewErr
}

func (s *statusStub) viewedCalls() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.viewed)
}

// loneHost is a Host without a window whose posts run on the test thread.
func loneHost(b model.Backend) (*Host, postQueue) {
	q := make(postQueue, 256)
	c := &Context{Ctx: context.Background(), Backend: b, Now: time.Now, Dark: func() bool { return false }, Post: q.post}
	return c.Host(), q
}

// drainUntil runs posted callbacks until cond holds.
func drainUntil(t *testing.T, q postQueue, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not reached")
		}
		select {
		case f := <-q:
			f()
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// rowTexts is the visible labels of each status row.
func rowTexts(tab *statusTab) [][]string {
	var out [][]string
	for _, r := range tab.rows {
		out = append(out, labels(r))
	}
	return out
}

func TestStatusSectionsAndLinkedView(t *testing.T) {
	testUI(t)
	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.Local)
	stub := &statusStub{sidebarBackend: newSidebarBackend(), updates: func(context.Context) ([]model.StatusGroup, error) { return nil, nil }}
	h, _ := loneHost(stub)
	tab := newStatusTab(h)
	tab.now = func() time.Time { return now }
	tab.groups = []model.StatusGroup{
		{SenderID: "a", Name: "Ann", LastAt: now.Add(-time.Hour), Updates: []model.Message{{ID: "a1"}}},
		{SenderID: "b", Name: "Bo", LastAt: now.Add(-2 * time.Hour), Updates: []model.Message{{ID: "b1"}, {ID: "b2"}}, Viewed: []string{"b1", "b2"}},
		{SenderID: "c", Name: "Cy", LastAt: now.Add(-25 * time.Hour), Updates: []model.Message{{ID: "c1"}}},
	}
	tab.loaded = true
	tab.render()
	if len(tab.headings) != 2 || !slices.Equal([]string{tab.display[0].SenderID, tab.display[1].SenderID, tab.display[2].SenderID}, []string{"a", "c", "b"}) {
		t.Fatalf("sections: headings %d, order %+v", len(tab.headings), tab.display)
	}
	if got := rowTexts(tab); !slices.Equal(got[0], []string{"Ann", "Today at " + view.Clock(now.Add(-time.Hour))}) || !slices.Equal(got[1], []string{"Cy", "Yesterday at " + view.Clock(now.Add(-25*time.Hour))}) || !tab.rings[2].HasCSSClass("seen") {
		t.Fatalf("rows %v, viewed ring %v", got, tab.rings[2].HasCSSClass("seen"))
	}
	statusViewedOf(h).ids["a1"] = true
	tab.refreshSeen()
	if tab.display[0].SenderID != "c" || !tab.rings[1].HasCSSClass("seen") || len(tab.headings) != 2 {
		t.Fatalf("viewed row did not move: %+v", tab.display)
	}
}

func TestStatusTabStates(t *testing.T) {
	testUI(t)
	now := time.Now()
	gs := []model.StatusGroup{
		{SenderID: "a@s.whatsapp.net", Name: "Ann", Updates: []model.Message{stMsgAt("a1", "a@s.whatsapp.net", now.Add(-time.Hour))}, LastAt: now.Add(-time.Hour)},
		{SenderID: "b@s.whatsapp.net", Name: "Bo", Updates: []model.Message{
			stMsgAt("b1", "b@s.whatsapp.net", now.Add(-3*time.Hour)), stMsgAt("b2", "b@s.whatsapp.net", now.Add(-2*time.Hour))}, LastAt: now.Add(-2 * time.Hour)},
		{SenderID: "c@s.whatsapp.net", Name: "Cy", Updates: []model.Message{stMsgAt("c1", "c@s.whatsapp.net", now.Add(-25*time.Hour))}},
	}
	release := make(chan struct{})
	var result []model.StatusGroup
	var resultErr error
	var calls atomic.Int32
	stub := &statusStub{sidebarBackend: newSidebarBackend(), updates: func(ctx context.Context) ([]model.StatusGroup, error) {
		calls.Add(1)
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return result, resultErr
	}}
	h, q := loneHost(stub)
	tab := newStatusTab(h)
	if !tab.state.Visible() || tab.state.Text() != statusLoadingText || tab.list.Visible() {
		t.Fatalf("initial state %q", tab.state.Text())
	}
	tab.Filter("x") // no search bar: ignored
	if tab.Root() == nil {
		t.Fatal("no root")
	}

	// Loading: live updates wait for the result.
	result = gs
	tab.Shown()
	if !tab.loading || tab.prune == 0 || tab.state.Text() != statusLoadingText {
		t.Fatal("not loading")
	}
	live := stMsgAt("d1", "d@s.whatsapp.net", now)
	live.SenderName = "Dee"
	onStatusEventTab(tab, model.Event{Type: model.EventStatusUpdate, ChatID: model.StatusBroadcastJID, Message: &live})
	if len(tab.pending) != 1 || len(tab.rows) != 0 {
		t.Fatal("live update not held during the load")
	}
	release <- struct{}{}
	drainUntil(t, q, func() bool { return tab.loaded })
	// c1 is 25 h old: pruned; d1 merged first.
	got := rowTexts(tab)
	want := [][]string{{"Dee", view.VoteTimeLabel(now, tab.now())}, {"Ann", view.VoteTimeLabel(now.Add(-time.Hour), tab.now())}, {"Bo", view.VoteTimeLabel(now.Add(-2*time.Hour), tab.now())}}
	if !slices.EqualFunc(got, want, slices.Equal[[]string]) || tab.state.Visible() || !tab.list.Visible() {
		t.Fatalf("rows %v", got)
	}

	// A duplicate of the same update changes nothing; a new update of Bo
	// moves Bo first.
	onStatusEventTab(tab, model.Event{Type: model.EventStatusUpdate, ChatID: model.StatusBroadcastJID, Message: &live})
	if len(tab.rows) != 3 {
		t.Fatal("duplicate added")
	}
	// The unfiltered EventNewMessage of status@broadcast (a blocked sender's
	// update reaches it) adds nothing.
	blocked := stMsgAt("x1", "blocked@s.whatsapp.net", now)
	onStatusEventTab(tab, model.Event{Type: model.EventNewMessage, ChatID: model.StatusBroadcastJID, Message: &blocked})
	if len(tab.rows) != 3 {
		t.Fatal("EventNewMessage added a row")
	}
	b3 := stMsgAt("b3", "b@s.whatsapp.net", now)
	onStatusEventTab(tab, model.Event{Type: model.EventStatusUpdate, ChatID: model.StatusBroadcastJID, Message: &b3})
	if got := rowTexts(tab); !slices.Equal(got[0], []string{"Bo", view.VoteTimeLabel(now, tab.now())}) {
		t.Fatalf("after b3 %v", got)
	}
	// Revoked updates disappear.
	tab.remove([]string{"a1"})
	tab.remove([]string{"nope"})
	if len(tab.rows) != 2 {
		t.Fatalf("after revoke %v", rowTexts(tab))
	}
	// Minute pruning.
	tab.now = func() time.Time { return now.Add(21*time.Hour + 30*time.Minute) }
	tab.pruneNow() // Bo's b1 (3 h old) expires
	if got := rowTexts(tab); !slices.Equal(got[0], []string{"Bo", view.VoteTimeLabel(now, tab.now())}) {
		t.Fatalf("after prune %v", got)
	}
	tab.pruneNow() // nothing more
	tab.Hidden()
	if tab.prune != 0 {
		t.Fatal("prune timer kept while hidden")
	}

	// Reload: an empty answer shows the empty line.
	result = nil
	tab.Shown()
	release <- struct{}{}
	drainUntil(t, q, func() bool { return !tab.loading })
	if !tab.state.Visible() || tab.state.Text() != statusEmptyText || len(tab.rows) != 0 {
		t.Fatalf("empty state %q", tab.state.Text())
	}
	// A failed reload keeps the list it had.
	result = gs
	tab.Shown()
	release <- struct{}{}
	drainUntil(t, q, func() bool { return !tab.loading })
	resultErr = errors.New("db gone")
	tab.Shown()
	release <- struct{}{}
	drainUntil(t, q, func() bool { return !tab.loading })
	if len(tab.rows) != 2 || !tab.failed {
		t.Fatalf("failed reload dropped the list %v", rowTexts(tab))
	}
	// Logout resets; a failed first load says so.
	tab.reset()
	if tab.loaded || len(tab.rows) != 0 || tab.state.Text() != statusLoadingText {
		t.Fatal("reset")
	}
	onStatusEventTab(tab, model.Event{Type: model.EventStatusUpdate, Message: &b3}) // not loaded: ignored
	if len(tab.groups) != 0 {
		t.Fatal("merged before a load")
	}
	tab.Shown()
	release <- struct{}{}
	drainUntil(t, q, func() bool { return !tab.loading })
	if tab.state.Text() != statusLoadFailed || !tab.state.Visible() {
		t.Fatalf("failure state %q", tab.state.Text())
	}
	// A newer load wins; the older result is dropped; reset cancels.
	resultErr = nil
	tab.Shown()
	tab.Shown() // cancels the first (it returns ctx.Err)
	tab.reset() // cancels the second
	drainUntil(t, q, func() bool { return len(q) == 0 && !tab.loading })
	if tab.loaded {
		t.Fatal("a cancelled load landed")
	}
	tab.Hidden()
	tab.activate(-1)
	tab.activate(99)
	if calls.Load() < 4 { // the two cancelled loads may not have started
		t.Fatalf("calls %d", calls.Load())
	}
}

// stMsgAt is a text status of sender at at.
func stMsgAt(id, sender string, at time.Time) model.Message {
	return model.Message{ID: id, ChatID: model.StatusBroadcastJID, SenderID: sender, At: at, Kind: model.KindText, Text: id}
}

// onStatusEventTab feeds ev to tab like onStatusEvent does.
func onStatusEventTab(tab *statusTab, ev model.Event) {
	if m, ok := statusEventMessage(ev); ok {
		tab.merge(m)
	}
}

func TestStatusTabNoService(t *testing.T) {
	testUI(t)
	h, _ := loneHost(newSidebarBackend())
	tab := newStatusTab(h)
	tab.Shown()
	if tab.state.Text() != statusNoService || !tab.state.Visible() || tab.loading {
		t.Fatalf("state %q", tab.state.Text())
	}
	tab.Hidden()
	// Handlers without a sidebar do nothing.
	onStatusEvent(h, model.Event{Type: model.EventStatusUpdate})
	onStatusRemoved(h, model.Event{Type: model.EventMessageDeleted, ChatID: model.StatusBroadcastJID, MessageIDs: []string{"x"}})
	onStatusRemoved(h, model.Event{Type: model.EventMessageDeleted, ChatID: "x@s.whatsapp.net", MessageIDs: []string{"x"}})
	onStatusLoggedOut(h, model.Event{})
	if statusTabOf(nil) != nil || statusTabOf(h) != nil {
		t.Fatal("tab without a sidebar")
	}
}

func setupStatus(t *testing.T) {
	t.Helper()
	isolateExtensions(t)
	registerStatus()
}

func statusTabIn(u *ui) *statusTab { return statusTabOf(u.c.Host()) }

func TestStatusTab(t *testing.T) {
	setupStatus(t)
	fb := newM5(t)
	var tab *statusTab
	runUISteps(t, fb, Options{}, steps(
		patient(stepLoaded, 3),
		uiStep{"show tab", func(u *ui) bool {
			if !u.sidebar.TabStripVisible() {
				failf("strip")
			}
			u.sidebar.ShowTab(statusTabID)
			tab = statusTabIn(u)
			if tab == nil || u.sidebar.searchBar.Visible() {
				failf("no tab or a search bar")
			}
			return true
		}},
		uiStep{"loaded", func(u *ui) bool { return tab.loaded && !tab.loading }},
		uiStep{"rows", func(u *ui) bool {
			got := rowTexts(tab)
			want := [][]string{{"Maya Kapoor", view.VoteTimeLabel(tab.groups[0].LastAt, tab.now())}, {"Jonah Reed", view.VoteTimeLabel(tab.groups[1].LastAt, tab.now())}, {"Sofia Lindqvist", view.VoteTimeLabel(tab.groups[2].LastAt, tab.now())}}
			if !slices.EqualFunc(got, want, slices.Equal[[]string]) {
				failf("rows %v", got)
			}
			if tab.groups[0].SenderID != fake.M5StatusIDs[0] || tab.prune == 0 {
				failf("order or prune timer")
			}
			// Live: a new sender via EventStatusUpdate (twice: deduped).
			m := stMsgAt("live-1", "919800050399@s.whatsapp.net", time.Now())
			m.SenderName = "Live Sender"
			dispatchEvent(extensions, u.c.Host(), model.Event{Type: model.EventStatusUpdate, ChatID: model.StatusBroadcastJID, Message: &m})
			dispatchEvent(extensions, u.c.Host(), model.Event{Type: model.EventStatusUpdate, ChatID: model.StatusBroadcastJID, Message: &m})
			if got := rowTexts(tab); len(got) != 4 || !slices.Equal(got[0], []string{"Live Sender", view.VoteTimeLabel(m.At, tab.now())}) {
				failf("live %v", got)
			}
			// A sender the backend filters (blocked) only reaches the
			// built-in EventNewMessage: no row.
			blocked := stMsgAt("blocked-1", "919800050398@s.whatsapp.net", time.Now())
			blocked.SenderName = "Blocked Sender"
			dispatchEvent(extensions, u.c.Host(), model.Event{Type: model.EventNewMessage, ChatID: model.StatusBroadcastJID, Message: &blocked})
			if got := rowTexts(tab); len(got) != 4 || slices.ContainsFunc(got, func(r []string) bool { return r[0] == "Blocked Sender" }) {
				failf("blocked sender shown %v", got)
			}
			dispatchEvent(extensions, u.c.Host(), model.Event{Type: model.EventMessageDeleted, ChatID: model.StatusBroadcastJID, MessageIDs: []string{"live-1"}})
			if len(tab.rows) != 3 {
				failf("revoke %v", rowTexts(tab))
			}
			// A click opens the viewer.
			tab.activate(0)
			if u.fullPages.top() != storyViewerID || storyViewerOf(u.c.Host()) == nil {
				failf("viewer not open")
			}
			u.escape()
			u.sidebar.ShowTab(tabChats)
			if tab.prune != 0 {
				failf("prune timer while hidden")
			}
			dispatchEvent(extensions, u.c.Host(), model.Event{Type: model.EventLoggedOut})
			if tab.loaded || len(tab.rows) != 0 {
				failf("not reset on logout")
			}
			return true
		}},
	)...)
}

// With the U3 and U4 tabs registered the strip follows React's order.
func TestSidebarTabsM5All(t *testing.T) {
	isolateExtensions(t)
	registerCommunities()
	registerChannels()
	registerStatus()
	runUISteps(t, newM5(t), Options{}, steps(
		patient(stepLoaded, 3),
		uiStep{"strip", func(u *ui) bool {
			var got []string
			for c := u.sidebar.tabStrip.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
				got = append(got, c.(*gtk.Button).TooltipText())
			}
			if !slices.Equal(got, []string{"Chats", "Status", "Channels", "Communities"}) {
				failf("strip %v", got)
			}
			return true
		}},
	)...)
}

// focusIn reports whether w's window focus is w or inside it.
func focusIn(win *gtk.Window, w gtk.Widgetter) bool {
	f := win.Focus()
	if f == nil {
		return false
	}
	return pollSameWidget(f, w) || gtk.BaseWidget(f).IsAncestor(w)
}

// The viewer is modal: Tab stays inside, the window's capture-phase key
// controller routes the keys to it wherever the focus is, and closing
// gives the focus back to the opening row (rebuilt meanwhile).
func TestStatusViewerModal(t *testing.T) {
	setupStatus(t)
	var tab *statusTab
	var v *storyViewer
	runUISteps(t, newM5(t), Options{}, steps(
		patient(stepLoaded, 3),
		uiStep{"show tab", func(u *ui) bool {
			u.sidebar.ShowTab(statusTabID)
			tab = statusTabIn(u)
			return true
		}},
		uiStep{"loaded", func(u *ui) bool { return tab.loaded && len(tab.rows) == 3 && tab.rows[2].Mapped() }},
		uiStep{"open", func(u *ui) bool {
			tab.rows[2].GrabFocus() // Sofia: 2 updates
			tab.rows[2].Emit("activate")
			return true
		}},
		uiStep{"mapped", func(u *ui) bool {
			v = storyViewerOf(u.c.Host())
			return v != nil && v.mapped && v.layer != nil
		}},
		uiStep{"trap", func(u *ui) bool {
			win := &u.window.Window
			if v.g.SenderID != fake.M5StatusIDs[2] || !focusIn(win, v.root) {
				failf("focus not in the viewer")
			}
			if gtk.BaseWidget(u.pages).CanFocus() {
				failf("the page beneath can take the focus")
			}
			if !pollSameWidget(v.keysOn, win) || v.keys.PropagationPhase() != gtk.PhaseCapture {
				failf("key controller not on the window in capture phase")
			}
			// Tab and Shift+Tab never leave the viewer.
			for i := 0; i < 6; i++ {
				dir := gtk.DirTabForward
				if i%2 == 1 {
					dir = gtk.DirTabBackward
				}
				win.ChildFocus(dir)
				if f := win.Focus(); f != nil && !focusIn(win, v.root) {
					failf("Tab %d escaped to %T", i, f)
				}
			}
			// With the focus outside, Tab moves it in and other keys stop
			// at the window controller.
			win.SetFocus(nil)
			if !v.windowKey(gdk.KEY_a, 0) || !v.windowKey(gdk.KEY_Return, 0) {
				failf("keys leak beneath")
			}
			if !v.windowKey(gdk.KEY_Tab, 0) || !focusIn(win, v.root) {
				failf("Tab did not move the focus in")
			}
			// Inside: Tab and Enter go on to GTK; Ctrl+key does nothing.
			if v.windowKey(gdk.KEY_Tab, 0) || v.windowKey(gdk.KEY_Return, 0) {
				failf("Tab/Enter inside swallowed")
			}
			if !v.windowKey(gdk.KEY_Right, gdk.ControlMask) || v.p.Index() != 0 {
				failf("Ctrl+→ acted")
			}
			// The keys act on the viewer.
			if !v.windowKey(gdk.KEY_Right, 0) || v.p.Index() != 1 {
				failf("→ idx %d", v.p.Index())
			}
			if !v.windowKey(gdk.KEY_space, 0) || !v.p.Paused() {
				failf("space")
			}
			if !v.windowKey(gdk.KEY_Left, 0) || v.p.Index() != 0 {
				failf("←")
			}
			// Rows rebuild under the viewer (a live update moves a new
			// sender first).
			m := stMsgAt("live-m", "919800050397@s.whatsapp.net", time.Now())
			m.SenderName = "New"
			dispatchEvent(extensions, u.c.Host(), model.Event{Type: model.EventStatusUpdate, ChatID: model.StatusBroadcastJID, Message: &m})
			if len(tab.rows) != 4 {
				failf("live row")
			}
			if !v.windowKey(gdk.KEY_Escape, 0) || !v.closed || storyViewerOf(u.c.Host()) != nil {
				failf("Esc did not close")
			}
			if v.keys != nil || v.layer != nil || !gtk.BaseWidget(u.pages).CanFocus() {
				failf("trap or controller left")
			}
			if v.windowKey(gdk.KEY_a, 0) {
				failf("closed viewer swallows keys")
			}
			return true
		}},
		uiStep{"focus back", func(u *ui) bool {
			return focusIn(&u.window.Window, tab.rows[3]) // Sofia's row, now fourth
		}},
	)...)
}

// ringSeen reports whether row i's ring is grey.
func ringSeen(tab *statusTab, i int) bool {
	if i >= len(tab.groups) {
		return false
	}
	for j, g := range tab.display {
		if g.SenderID == tab.groups[i].SenderID {
			return tab.rings[j].HasCSSClass("seen")
		}
	}
	return false
}

// Viewing marks updates seen: one backend call per displayed update, the
// ring greys when all of a sender's updates are seen (from this session
// and from the backend's record after a reload), and a new update makes
// it green again.
func TestStatusSeenRing(t *testing.T) {
	setupStatus(t)
	fb := newM5(t)
	var tab *statusTab
	var v *storyViewer
	runUISteps(t, fb, Options{}, steps(
		patient(stepLoaded, 3),
		uiStep{"show tab", func(u *ui) bool {
			u.sidebar.ShowTab(statusTabID)
			tab = statusTabIn(u)
			return true
		}},
		uiStep{"loaded", func(u *ui) bool { return tab.loaded && len(tab.rows) == 3 }},
		uiStep{"text", func(u *ui) bool {
			if ringSeen(tab, 0) || ringSeen(tab, 1) || ringSeen(tab, 2) {
				failf("seen before viewing")
			}
			v = openStoryViewer(u.c.Host(), tab.groups[0]) // Maya: one text update
			if !ringSeen(tab, 0) {
				failf("Maya's ring not grey after viewing")
			}
			v.close()
			v = openStoryViewer(u.c.Host(), tab.groups[2]) // Sofia: picture, then text
			return true
		}},
		uiStep{"picture", func(u *ui) bool { return v.fullShown }},
		uiStep{"half", func(u *ui) bool {
			if ringSeen(tab, 2) {
				failf("grey with one of two seen")
			}
			v.next()
			if !ringSeen(tab, 2) || ringSeen(tab, 1) {
				failf("Sofia's ring after both")
			}
			v.close()
			return true
		}},
		uiStep{"calls", func(u *ui) bool { return len(fb.StatusViewCalls()) == 3 }},
		uiStep{"reload", func(u *ui) bool {
			want := []fake.StatusViewCall{
				{Poster: fake.M5StatusIDs[0], ID: "m5-st-text"},
				{Poster: fake.M5StatusIDs[2], ID: "m5-st-two-a"},
				{Poster: fake.M5StatusIDs[2], ID: "m5-st-two-b"},
			}
			if got := fb.StatusViewCalls(); !slices.Equal(got, want) {
				failf("calls %+v", got)
			}
			// The backend's record alone keeps the rings grey.
			statusViewedOf(u.c.Host()).ids = map[string]bool{}
			tab.load()
			return true
		}},
		uiStep{"reloaded", func(u *ui) bool { return tab.loaded && !tab.loading }},
		uiStep{"grey from backend", func(u *ui) bool {
			if !ringSeen(tab, 0) || ringSeen(tab, 1) || !ringSeen(tab, 2) {
				failf("rings after reload %v %v %v", ringSeen(tab, 0), ringSeen(tab, 1), ringSeen(tab, 2))
			}
			// A new update from Maya: green again.
			m := stMsgAt("maya-new", fake.M5StatusIDs[0], time.Now())
			dispatchEvent(extensions, u.c.Host(), model.Event{Type: model.EventStatusUpdate, ChatID: model.StatusBroadcastJID, Message: &m})
			if tab.groups[0].SenderID != fake.M5StatusIDs[0] || ringSeen(tab, 0) || len(fb.StatusViewCalls()) != 3 {
				failf("new update kept the ring grey")
			}
			return true
		}},
	)...)
}

type statusPostStub struct{ posts chan model.StatusPost }

func (s statusPostStub) StatusPrivacy(context.Context) (model.StatusAudience, error) {
	return model.StatusAudience{Mode: "contacts"}, nil
}
func (s statusPostStub) OwnStatus(context.Context) (model.StatusGroup, error) {
	return model.StatusGroup{}, nil
}
func (s statusPostStub) PostStatus(_ context.Context, p model.StatusPost) error {
	s.posts <- p
	return nil
}

func TestStatusEditor(t *testing.T) {
	setupStatus(t)
	var tab *statusTab
	var closed *statusEditor
	publisher := statusPostStub{make(chan model.StatusPost, 2)}
	runUISteps(t, newM5(t), Options{}, steps(patient(stepLoaded, 3),
		uiStep{"open status", func(u *ui) bool {
			u.sidebar.ShowTab(statusTabID)
			tab = statusTabIn(u)
			return true
		}},
		uiStep{"open text status", func(u *ui) bool {
			if !tab.loaded {
				return false
			}
			tab.publisher = publisher
			tab.compose(nil)
			return true
		}},
		uiStep{"confirm audience", func(u *ui) bool {
			e := tab.editor
			if e.audience.Mode == "" || !e.input.Mapped() {
				return false
			}
			if e.send.Sensitive() {
				failf("empty text status enabled")
			}
			e.input.Buffer().SetText("hello")
			e.audience = model.StatusAudience{Mode: "whitelist"}
			e.refresh()
			if e.send.Sensitive() {
				failf("empty audience enabled")
			}
			e.audience = model.StatusAudience{Mode: "contacts"}
			e.refresh()
			e.submit()
			e.submit()
			return true
		}},
		uiStep{"check one submission", func(u *ui) bool {
			if tab.editor != nil {
				return false
			}
			if len(publisher.posts) != 1 {
				failf("posted %d times", len(publisher.posts))
				return true
			}
			if p := <-publisher.posts; p.Text != "hello" || p.Background != statusColors[0] || p.Audience.Mode != "contacts" {
				failf("unexpected status %+v", p)
			}
			tab.compose(&model.Attachment{Kind: model.KindImage, Path: testPNG()})
			return true
		}},
		uiStep{"cancel image", func(u *ui) bool {
			e := tab.editor
			if !e.ready || !e.send.Sensitive() {
				return false
			}
			closed = e
			e.close()
			// The photo stays while the page fades out.
			if tab.editor != nil || len(publisher.posts) != 0 || (animationsEnabled() && e.photo.Paintable() == nil) {
				failf("image not discarded, or blanked before the fade")
			}
			return true
		}},
		patient(uiStep{"image page gone", func(u *ui) bool {
			if inStack(u.fullPages.layer, closed.root) {
				return false
			}
			if closed.photo.Paintable() != nil {
				failf("photo kept after the page left")
			}
			return true
		}}, 3))...)
}

// The story viewer keeps its picture while its page fades out and drops
// it once the page has left; without animations at once.
func TestStoryViewerFadesWithPicture(t *testing.T) {
	setupStatus(t)
	var tab *statusTab
	var v *storyViewer
	layer := func(u *ui) *gtk.Stack { return u.fullPages.layer }
	openSofia := uiStep{"open Sofia", func(u *ui) bool {
		statusViewedOf(u.c.Host()).ids = map[string]bool{} // opens on the picture again
		v = openStoryViewer(u.c.Host(), tab.groups[2])     // a picture, then text
		return true
	}}
	shown := uiStep{"picture shown", func(u *ui) bool {
		return v.fullShown && v.pic.Paintable() != nil && !layer(u).TransitionRunning()
	}}
	runUISteps(t, newM5(t), Options{}, steps(
		patient(stepLoaded, 3),
		uiStep{"show tab", func(u *ui) bool {
			u.sidebar.ShowTab(statusTabID)
			tab = statusTabIn(u)
			return true
		}},
		uiStep{"loaded", func(u *ui) bool { return tab.loaded && len(tab.rows) == 3 }},
		openSofia, patient(shown, 3),
		uiStep{"close", func(u *ui) bool {
			v.close()
			if !v.closed || v.tick != 0 || v.pic.Paintable() == nil || !inStack(layer(u), v.root) || !layer(u).TransitionRunning() {
				failf("closing: timer %v picture %v in layer %v", v.tick != 0, v.pic.Paintable() != nil, inStack(layer(u), v.root))
			}
			return true
		}},
		patient(uiStep{"faded out", func(u *ui) bool {
			if inStack(layer(u), v.root) {
				return false
			}
			if v.pic.Paintable() != nil {
				failf("picture kept after the page left")
			}
			return true
		}}, 3),
		openSofia, patient(shown, 3),
		uiStep{"no animations", func(u *ui) bool {
			was := setAnimations(false)
			defer setAnimations(was)
			v.close()
			if inStack(layer(u), v.root) || v.pic.Paintable() != nil {
				failf("without animations: in layer %v picture %v", inStack(layer(u), v.root), v.pic.Paintable() != nil)
			}
			return true
		}},
	)...)
}
