package gtkui

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// The Status tab (React Status.tsx StatusList, ChatScreen.tsx tabs): the
// senders with updates in the last 24 h, newest first; a click opens the
// story viewer (status_viewer.go).

const (
	statusTabID = "status"

	// statusRingSize is the list avatar with its green ring (React h-12
	// w-12 border-2 border-green-500).
	statusRingSize   = 48
	statusAvatarSize = 40

	// statusPruneEvery is how often the shown list drops expired updates.
	statusPruneEvery = time.Minute
)

// Msgids of the tab.
const (
	statusLoadingText = "Loading status…"
	statusEmptyText   = "No recent status updates"
	statusNoService   = "Not available"
	statusLoadFailed  = "Couldn't load status updates"
)

func init() { registerStatus() }

// registerStatus registers the tab, its live event handlers and the
// screenshot actions (init; tests call it after isolateExtensions).
func registerStatus() {
	registerSidebarTab(SidebarTabSpec{ID: statusTabID, Label: "Status", Order: 30, SearchPlaceholder: "",
		New: func(h *Host) SidebarTab { return newStatusTab(h) }})
	// Only EventStatusUpdate: the backend filters blocked senders and
	// duplicates for it; the EventNewMessage of status@broadcast is
	// unfiltered (a blocked contact's status would show).
	registerEventHandler(model.EventStatusUpdate, "status", onStatusEvent)
	registerEventHandler(model.EventMessageDeleted, "status", onStatusRemoved)
	registerEventHandler(model.EventMessageRemoved, "status", onStatusRemoved)
	registerEventHandler(model.EventLoggedOut, "status", onStatusLoggedOut)
	registerStatusShots()
}

// statusTab is the tab's content. Main thread only.
type statusTab struct {
	h     *Host
	root  *gtk.ScrolledWindow
	state *gtk.Label
	list  *gtk.ListBox

	groups  []model.StatusGroup // shown, newest first
	rows    []*gtk.ListBoxRow
	rings   []*gtk.Box // the avatar ring of each row (grey when all viewed)
	loaded  bool       // a load finished (groups are meaningful)
	loading bool
	failed  bool // the last load failed
	shown   bool
	gen     int                // bumps per load and reset: late results are dropped
	pending []model.Message    // live updates that arrived during a load
	cancel  context.CancelFunc // the load in flight
	prune   glib.SourceHandle  // minute timer while shown; 0 = none
	now     func() time.Time   // clock (tests)
	svc     func() model.StatusService
}

func newStatusTab(h *Host) *statusTab {
	t := &statusTab{h: h, now: time.Now}
	t.svc = func() model.StatusService {
		svc, _ := h.Backend().(model.StatusService)
		return svc
	}
	t.state = gtk.NewLabel(i18n.T(statusLoadingText))
	t.state.AddCSSClass("status-state")
	t.state.SetWrap(true)
	t.state.SetJustify(gtk.JustifyCenter)

	t.list = gtk.NewListBox()
	t.list.AddCSSClass("status-list")
	atActivatableListBox(t.list) // AT-SPI selection opens a row (a11y_nav.go)
	singleTabStop(t.list)        // Tab leaves the list, arrows move between rows (a11y_tabstop.go)
	t.list.SetActivateOnSingleClick(true)
	t.list.ConnectRowActivated(func(row *gtk.ListBoxRow) { t.activate(row.Index()) })

	box := gtk.NewBox(gtk.OrientationVertical, 0)
	box.AddCSSClass("status-tab")
	box.Append(t.state)
	box.Append(t.list)

	t.root = gtk.NewScrolledWindow()
	t.root.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	t.root.SetVExpand(true)
	t.root.SetChild(box)
	t.render()
	return t
}

func (t *statusTab) Root() gtk.Widgetter { return t.root }

// Shown reloads the list (React fetches on mount) and prunes it every
// minute while shown.
func (t *statusTab) Shown() {
	t.shown = true
	t.load()
	if t.prune == 0 {
		t.prune = glib.TimeoutAdd(uint(statusPruneEvery/time.Millisecond), func() bool {
			t.pruneNow()
			return true
		})
	}
}

// Hidden stops the prune timer (no timers while the tab is not shown).
func (t *statusTab) Hidden() {
	t.shown = false
	t.stopPrune()
}

// Filter: the tab has no search bar.
func (t *statusTab) Filter(string) {}

func (t *statusTab) stopPrune() {
	if t.prune != 0 {
		glib.SourceRemove(t.prune)
		t.prune = 0
	}
}

// load fetches the updates off the main thread; the result replaces the
// list unless a newer load or a reset happened meanwhile.
func (t *statusTab) load() {
	svc := t.svc()
	if svc == nil {
		t.render()
		return
	}
	t.gen++
	gen := t.gen
	if t.cancel != nil {
		t.cancel()
	}
	parent := context.Background()
	if c := t.h.Context(); c != nil && c.Ctx != nil {
		parent = c.Ctx
	}
	ctx, cancel := context.WithCancel(parent)
	t.cancel = cancel
	t.loading = true
	t.render()
	post := hostPost(t.h)
	go func() {
		gs, err := svc.StatusUpdates(ctx)
		cancel()
		post(func() { t.loadDone(gen, gs, err) })
	}()
}

func (t *statusTab) loadDone(gen int, gs []model.StatusGroup, err error) {
	if gen != t.gen {
		return
	}
	t.loading, t.cancel, t.failed = false, nil, err != nil
	pending := t.pending
	t.pending = nil
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			log.Printf("status: %v", err)
		}
		if !t.loaded {
			t.render()
			return
		}
	} else {
		t.groups = view.PruneStatuses(gs, t.now())
		t.loaded = true
	}
	for _, m := range pending {
		t.groups = mergeStatusEvent(t.groups, m, t.name(m.SenderID), t.now())
	}
	t.render()
}

// name is the cached contact name of jid ("" = unknown).
func (t *statusTab) name(jid string) string {
	n, _ := t.h.Name(jid)
	return n
}

// merge adds a live update (see mergeStatusEvent); during a load it waits
// for the result.
func (t *statusTab) merge(m model.Message) {
	if t.loading {
		t.pending = append(t.pending, m)
		return
	}
	if !t.loaded {
		return // the next load reads it
	}
	gs := mergeStatusEvent(t.groups, m, t.name(m.SenderID), t.now())
	if len(gs) == len(t.groups) && len(gs) > 0 && &gs[0] == &t.groups[0] {
		return // unchanged
	}
	t.groups = gs
	t.render()
}

// remove drops revoked updates.
func (t *statusTab) remove(ids []string) {
	if gs, changed := removeStatusUpdates(t.groups, ids); changed {
		t.groups = gs
		t.render()
	}
}

// pruneNow drops expired updates.
func (t *statusTab) pruneNow() {
	if !t.loaded {
		return
	}
	gs := view.PruneStatuses(t.groups, t.now())
	if statusCount(gs) != statusCount(t.groups) {
		t.groups = gs
		t.render()
	}
}

func statusCount(gs []model.StatusGroup) int {
	n := 0
	for _, g := range gs {
		n += len(g.Updates)
	}
	return n
}

// reset forgets the account's updates (logout).
func (t *statusTab) reset() {
	t.gen++
	if t.cancel != nil {
		t.cancel()
		t.cancel = nil
	}
	t.groups, t.pending, t.loaded, t.loading, t.failed = nil, nil, false, false, false
	t.render()
}

// render rebuilds the rows (a handful) and the state line.
func (t *statusTab) render() {
	for _, r := range t.rows {
		t.list.Remove(r)
	}
	t.rows, t.rings = nil, nil
	switch {
	case t.svc() == nil:
		t.state.SetText(i18n.T(statusNoService))
	case !t.loaded && t.failed:
		t.state.SetText(i18n.T(statusLoadFailed))
	case !t.loaded:
		t.state.SetText(i18n.T(statusLoadingText))
	default:
		t.state.SetText(i18n.T(statusEmptyText))
	}
	t.state.SetVisible(len(t.groups) == 0)
	t.list.SetVisible(len(t.groups) > 0)
	for _, g := range t.groups {
		row, ring := t.newRow(g)
		t.list.Append(row)
		t.rows = append(t.rows, row)
		t.rings = append(t.rings, ring)
	}
	t.refreshSeen()
}

// refreshSeen greys the rings of the senders whose updates were all
// viewed (in place: the rows stay).
func (t *statusTab) refreshSeen() {
	viewed := statusViewedOf(t.h).ids
	for i, ring := range t.rings {
		setClass(&ring.Widget, "seen", i < len(t.groups) && statusAllViewed(t.groups[i], viewed))
	}
}

// newRow is one sender: avatar in a green ring, name, "3 updates".
func (t *statusTab) newRow(g model.StatusGroup) (*gtk.ListBoxRow, *gtk.Box) {
	av := NewAvatar(t.h.Context(), g.SenderID, g.Name, statusAvatarSize)
	ring := gtk.NewBox(gtk.OrientationHorizontal, 0)
	ring.AddCSSClass("status-ring")
	ring.SetSizeRequest(statusRingSize, statusRingSize)
	ring.SetHAlign(gtk.AlignCenter)
	ring.SetVAlign(gtk.AlignCenter)
	ring.Append(av.Root)

	name := gtk.NewLabel(g.Name)
	name.AddCSSClass("status-name")
	name.SetXAlign(0)
	name.SetEllipsize(pango.EllipsizeEnd)
	count := gtk.NewLabel(view.StatusCountLabel(len(g.Updates)))
	count.AddCSSClass("status-count")
	count.SetXAlign(0)
	text := gtk.NewBox(gtk.OrientationVertical, 2)
	text.SetHExpand(true)
	text.SetVAlign(gtk.AlignCenter)
	text.Append(name)
	text.Append(count)

	box := gtk.NewBox(gtk.OrientationHorizontal, 12)
	box.AddCSSClass("status-row")
	box.Append(ring)
	box.Append(text)
	row := gtk.NewListBoxRow()
	row.SetChild(box)
	row.SetTooltipText(g.Name)
	settingsA11yLabelC(row, joinNonEmpty(", ", g.Name, count.Text())) // the row is what AT sees
	return row, ring
}

// activate opens the story viewer of row i; closing it gives the focus
// back to that sender's row (rows may have been rebuilt meanwhile).
func (t *statusTab) activate(i int) {
	if i < 0 || i >= len(t.groups) {
		return
	}
	sender := t.groups[i].SenderID
	if v := openStoryViewer(t.h, t.groups[i]); v != nil {
		v.restore = func() { t.focusSender(sender) }
	}
}

// focusSender focuses the row of sender, if it is still listed and shown.
func (t *statusTab) focusSender(sender string) {
	for i, g := range t.groups {
		if g.SenderID == sender && i < len(t.rows) && t.rows[i].Mapped() {
			t.rows[i].GrabFocus()
			return
		}
	}
}

// statusTabOf finds h's status tab (nil outside a full sidebar).
func statusTabOf(h *Host) *statusTab {
	if h == nil || h.sidebar == nil {
		return nil
	}
	for _, st := range h.sidebar.tabs {
		if st.spec.ID == statusTabID {
			t, _ := st.tab.(*statusTab)
			return t
		}
	}
	return nil
}

// onStatusEvent merges a live EventStatusUpdate (duplicates are dropped
// by ID).
func onStatusEvent(h *Host, ev model.Event) {
	m, ok := statusEventMessage(ev)
	if !ok {
		return
	}
	if t := statusTabOf(h); t != nil {
		t.merge(m)
	}
}

// onStatusRemoved drops revoked or removed updates.
func onStatusRemoved(h *Host, ev model.Event) {
	if ev.ChatID != model.StatusBroadcastJID || len(ev.MessageIDs) == 0 {
		return
	}
	if t := statusTabOf(h); t != nil {
		t.remove(ev.MessageIDs)
	}
	if v := storyViewerOf(h); v != nil {
		v.removeUpdates(ev.MessageIDs)
	}
}

// onStatusLoggedOut forgets the old account's updates and what was viewed.
func onStatusLoggedOut(h *Host, _ model.Event) {
	statusViewedOf(h).reset()
	if t := statusTabOf(h); t != nil {
		t.reset()
	}
}

// statusViewedSet is what this UI session displayed (Host extension):
// ids greys the rings; reported holds the updates whose MarkStatusViewed
// succeeded or is in flight (a retryable failure takes the ID out again,
// so the next display retries). Main thread only.
type statusViewedSet struct{ ids, reported map[string]bool }

func statusViewedOf(h *Host) *statusViewedSet {
	return hostExt(h, "m5.status.viewed", func() *statusViewedSet {
		return &statusViewedSet{ids: map[string]bool{}, reported: map[string]bool{}}
	})
}

// reset forgets the session (logout).
func (s *statusViewedSet) reset() { s.ids, s.reported = map[string]bool{}, map[string]bool{} }

// statusViewRetryable reports whether a failed MarkStatusViewed may succeed
// on a later display (offline, send failures), unlike an unsupported
// service or an update the backend refuses.
func statusViewRetryable(err error) bool {
	return err != nil && !errors.Is(err, model.ErrUnsupported) && !errors.Is(err, model.ErrInvalid) &&
		!errors.Is(err, model.ErrNotFound)
}

// markStatusViewed reports a displayed update: the ring of its sender greys
// when all are viewed, and the backend sends its "seen" receipt off the
// main thread (type per the read-receipt setting; never for our own) once
// it succeeds; a retryable failure is retried by the next display.
// Failures are only logged.
func markStatusViewed(h *Host, m model.Message) {
	set := statusViewedOf(h)
	if m.ID == "" || m.FromMe {
		return
	}
	if !set.ids[m.ID] {
		set.ids[m.ID] = true
		if t := statusTabOf(h); t != nil {
			t.refreshSeen()
		}
	}
	if set.reported[m.ID] {
		return
	}
	svc, ok := h.Backend().(model.StatusService)
	if !ok {
		return
	}
	reported := set.reported
	reported[m.ID] = true
	ctx := context.Background()
	if c := h.Context(); c != nil && c.Ctx != nil {
		ctx = c.Ctx
	}
	post := hostPost(h)
	go func() {
		err := svc.MarkStatusViewed(ctx, m.SenderID, m.ID)
		if err == nil || errors.Is(err, context.Canceled) {
			return
		}
		if !errors.Is(err, model.ErrUnsupported) {
			log.Printf("status %s: seen receipt: %v", m.ID, err)
		}
		if statusViewRetryable(err) {
			post(func() { delete(reported, m.ID) })
		}
	}()
}
