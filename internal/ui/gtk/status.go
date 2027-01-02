package gtkui

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"slices"
	"sync/atomic"
	"time"
	"weak"

	"github.com/diamondburned/gotk4/pkg/cairo"
	"github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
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
	registerSidebarTab(SidebarTabSpec{ID: statusTabID, Label: "Status", Order: 10, SearchPlaceholder: "",
		New: func(h *Host) SidebarTab { return newStatusTab(h) }})
	// Only EventStatusUpdate: the backend filters blocked senders and
	// duplicates for it; the EventNewMessage of status@broadcast is
	// unfiltered (a blocked contact's status would show).
	registerEventHandler(model.EventStatusUpdate, "status", onStatusEvent)
	registerEventHandler(model.EventStatusViewed, "status", onStatusViewed)
	registerEventHandler(model.EventMessageDeleted, "status", onStatusRemoved)
	registerEventHandler(model.EventMessageRemoved, "status", onStatusRemoved)
	registerEventHandler(model.EventLoggedOut, "status", onStatusLoggedOut)
	registerStatusShots()
}

type statusRowEntry struct {
	row        *gtk.ListBoxRow
	ring       *gtk.Box
	draw       *gtk.DrawingArea
	layer      *gtk.Overlay
	nameLabel  *gtk.Label
	whenLabel  *gtk.Label
	avatar     *Avatar
	group      *atomic.Pointer[model.StatusGroup] // read by draw func; holds no widget refs
	previewW   gtk.Widgetter
	previewKey string
	stop       func()
}

// statusTab is the tab's content. Main thread only.
type statusTab struct {
	statusHome
	hidden     map[string]bool
	hiddenList *gtk.Expander
	h          *Host
	root       *gtk.ScrolledWindow
	state      *gtk.Label
	list       *gtk.ListBox

	groups        []model.StatusGroup // loaded, newest first
	display       []model.StatusGroup // Recent followed by Viewed
	rows          []*gtk.ListBoxRow
	rowMap        map[string]*statusRowEntry
	headings      []*gtk.ListBoxRow
	recentHeading *gtk.ListBoxRow
	viewedHeading *gtk.ListBoxRow
	rings         []*gtk.Box // the avatar ring of each row (grey when all viewed)
	ringDraws     []*gtk.DrawingArea
	loaded        bool // a load finished (groups are meaningful)
	loading       bool
	failed        bool // the last load failed
	shown         bool
	gen           int                // bumps per load and reset: late results are dropped
	pending       []model.Message    // live updates that arrived during a load
	cancel        context.CancelFunc // the load in flight
	prune         glib.SourceHandle  // minute timer while shown; 0 = none
	now           func() time.Time   // clock (tests)
	scale         int                // UI scale the rows were built for
	svc           func() model.StatusService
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
	// "Recent" and "Viewed" never keep the focus (list_headings.go).
	skipHeadings(t.list, "status-heading", false)
	t.list.SetActivateOnSingleClick(true)
	t.list.ConnectRowActivated(func(row *gtk.ListBoxRow) {
		for i, r := range t.rows {
			if r.Object.Native() == row.Object.Native() {
				t.activate(i)
				return
			}
		}
	})

	box := gtk.NewBox(gtk.OrientationVertical, 0)
	box.AddCSSClass("status-tab")
	box.Append(t.state)
	box.Append(t.list)
	t.hiddenList = gtk.NewExpander(i18n.T("Hidden updates"))
	t.hiddenList.AddCSSClass("status-section")
	box.Append(t.hiddenList)

	t.root = gtk.NewScrolledWindow()
	t.root.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	t.root.SetVExpand(true)
	t.buildHome(box)
	t.render()
	// One scaler for the tab instead of one per ring and preview: rows come
	// and go with every status event.
	t.scale = uiScalePercent
	wp := weak.Make(t)
	followUIScale(t.list, func(percent int) {
		if t := wp.Value(); t != nil {
			t.rescale(percent)
		}
	})
	return t
}

func (t *statusTab) Root() gtk.Widgetter { return t.root }

// Shown reloads the list (React fetches on mount) and prunes it every
// minute while shown.
func (t *statusTab) Shown() {
	t.shown = true
	t.load()
	t.showHome()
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
	t.hideHome()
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
		var hidden map[string]bool
		if vis, ok := svc.(model.StatusVisibility); ok && err == nil {
			hidden, err = vis.HiddenStatusSenders(ctx)
		}
		cancel()
		post(func() {
			if gen == t.gen && hidden != nil {
				t.hidden = hidden
			}
			t.loadDone(gen, gs, err)
		})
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
	if gs, changed := removeStatusUpdates([]model.StatusGroup{t.own}, ids); changed {
		t.own = model.StatusGroup{}
		if len(gs) > 0 {
			t.own = gs[0]
		}
		t.updateOwn()
	}
	t.pending = slices.DeleteFunc(t.pending, func(m model.Message) bool { return slices.Contains(ids, m.ID) })
	if gs, changed := removeStatusUpdates(t.groups, ids); changed {
		t.groups = gs
		t.render()
	}
}

// pruneNow drops expired updates.
func (t *statusTab) pruneNow() {
	if len(t.own.Updates) > 0 {
		own := view.PruneStatuses([]model.StatusGroup{t.own}, t.now())
		if len(own) > 0 {
			t.own = own[0]
		} else {
			t.own = model.StatusGroup{}
		}
		t.updateOwn()
	}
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
	t.hidden = nil
	if t.editor != nil {
		t.editor.close()
	}
	t.own = model.StatusGroup{}
	t.updateOwn()
	t.self.Update("", "")
	t.groups, t.pending, t.loaded, t.loading, t.failed = nil, nil, false, false, false
	t.render()
}

func (t *statusTab) clearRows() {
	for _, e := range t.rowMap {
		if e.stop != nil {
			e.stop()
		}
		if e.row.Parent() != nil {
			t.list.Remove(e.row)
		}
		// Dropped for good: without this the Go handlers and draw funcs in
		// the row (the avatar's initials) keep it alive (gobject_release.go).
		releaseGoHandlers(e.row)
	}
	t.rowMap = nil
	for _, h := range []*gtk.ListBoxRow{t.recentHeading, t.viewedHeading} {
		if h != nil && h.Parent() != nil {
			t.list.Remove(h)
		}
	}
	t.recentHeading, t.viewedHeading = nil, nil
	t.rows, t.headings, t.rings, t.ringDraws = nil, nil, nil, nil
}

// rescale builds the rows again for a UI scale of percent: their rings and
// previews are sized, and the previews' pictures decoded, for the scale
// they were built at.
func (t *statusTab) rescale(percent int) {
	if percent == t.scale {
		return
	}
	t.scale = percent
	t.clearRows()
	t.render()
}

func statusPreviewKey(g model.StatusGroup) string {
	if len(g.Updates) == 0 {
		return ""
	}
	m := g.Updates[len(g.Updates)-1]
	path := ""
	if m.Media != nil {
		path = m.Media.ThumbPath
		if path == "" && m.Kind == model.KindImage {
			path = m.Media.LocalPath
		}
	}
	// Include kind and resolved path: a same-ID update can switch from
	// media to text or change thumb availability, which the ID alone
	// would keep serving as the stale overlay.
	return fmt.Sprintf("%s|%d|%s", m.ID, m.Kind, path)
}

// render updates existing rows in place keyed by SenderID, adding only new
// senders and removing expired/hidden ones.
func (t *statusTab) render() {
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
	viewed := statusViewedOf(t.h).ids
	var visible []model.StatusGroup
	hidden := gtk.NewBox(gtk.OrientationVertical, 4)
	for _, g := range t.groups {
		if !t.hidden[g.SenderID] {
			visible = append(visible, g)
			continue
		}
		row := gtk.NewBox(gtk.OrientationHorizontal, 8)
		watch := gtk.NewButtonWithLabel(g.Name)
		watch.SetHExpand(true)
		watch.AddCSSClass("flat")
		watch.ConnectClicked(func() { openStoryViewer(t.h, g) })
		row.Append(watch)
		undo := gtk.NewButtonWithLabel(i18n.T("Unhide"))
		undo.AddCSSClass("flat")
		undo.ConnectClicked(func() { t.setHidden(g.SenderID, false) })
		row.Append(undo)
		hidden.Append(row)
	}
	t.hiddenList.SetChild(hidden)
	t.hiddenList.SetVisible(len(visible) != len(t.groups))
	t.display = statusDisplayOrder(visible, viewed)
	if s := t.h.sidebar; s != nil && s.statusDot != nil {
		s.statusDot.SetVisible(len(t.display) > 0 && !statusAllViewed(t.display[0], viewed))
	}
	if t.rowMap == nil {
		t.rowMap = make(map[string]*statusRowEntry, len(t.display))
	}
	now := t.now()
	keep := make(map[string]bool, len(t.display))
	var desired []*gtk.ListBoxRow
	t.rows, t.headings, t.rings, t.ringDraws = nil, nil, nil, nil
	for _, seen := range []bool{false, true} {
		section := false
		for _, g := range t.display {
			if statusAllViewed(g, viewed) != seen {
				continue
			}
			if !section {
				h := t.headingRow(seen)
				desired = append(desired, h)
				t.headings = append(t.headings, h)
				section = true
			}
			keep[g.SenderID] = true
			e := t.rowMap[g.SenderID]
			if e == nil {
				e = t.newRowEntry(g, seen, now)
				t.rowMap[g.SenderID] = e
			} else {
				t.updateRowEntry(e, g, seen, now)
			}
			desired = append(desired, e.row)
			t.rows = append(t.rows, e.row)
			t.rings = append(t.rings, e.ring)
			t.ringDraws = append(t.ringDraws, e.draw)
		}
	}
	for id, e := range t.rowMap {
		if !keep[id] {
			if e.stop != nil {
				e.stop()
			}
			if e.row.Parent() != nil {
				t.list.Remove(e.row)
			}
			releaseGoHandlers(e.row)
			delete(t.rowMap, id)
		}
	}
	for _, h := range []*gtk.ListBoxRow{t.recentHeading, t.viewedHeading} {
		if h != nil && h.Parent() != nil && !slices.Contains(t.headings, h) {
			t.list.Remove(h)
		}
	}
	for i, want := range desired {
		if cur := t.list.RowAtIndex(i); cur == nil || cur.Object.Native() != want.Object.Native() {
			if want.Parent() != nil {
				t.list.Remove(want)
			}
			t.list.Insert(want, i)
		}
	}
}

func (t *statusTab) headingRow(seen bool) *gtk.ListBoxRow {
	if seen {
		if t.viewedHeading == nil {
			t.viewedHeading = newStatusHeading(i18n.T("Viewed"))
		}
		return t.viewedHeading
	}
	if t.recentHeading == nil {
		t.recentHeading = newStatusHeading(i18n.T("Recent"))
	}
	return t.recentHeading
}

func newStatusHeading(label string) *gtk.ListBoxRow {
	text := gtk.NewLabel(label)
	text.AddCSSClass("status-section")
	text.SetXAlign(0)
	row := gtk.NewListBoxRow()
	row.AddCSSClass("status-heading")
	row.SetSelectable(false)
	row.SetActivatable(false)
	row.SetChild(text)
	return row
}

// refreshSeen moves a fully viewed sender to Viewed and redraws its ring.
func (t *statusTab) refreshSeen() {
	viewed := statusViewedOf(t.h).ids
	for i, ring := range t.rings {
		seen := i < len(t.display) && statusAllViewed(t.display[i], viewed)
		if ring.HasCSSClass("seen") != seen {
			t.render()
			return
		}
		t.ringDraws[i].QueueDraw()
	}
}

func (t *statusTab) updateRowEntry(e *statusRowEntry, g model.StatusGroup, seen bool, now time.Time) {
	gc := g
	e.group.Store(&gc)
	setClass(&e.ring.Widget, "seen", seen)
	e.nameLabel.SetText(g.Name)
	e.avatar.UpdateName(g.Name)
	when := view.VoteTimeLabel(g.LastAt.In(now.Location()), now)
	e.whenLabel.SetText(when)
	e.row.SetTooltipText(g.Name)
	settingsA11yLabelC(e.row, joinNonEmpty(", ", g.Name, when))
	if key := statusPreviewKey(g); key != e.previewKey {
		if e.stop != nil {
			e.stop()
			e.stop = nil
		}
		if e.previewW != nil {
			e.layer.RemoveOverlay(e.previewW)
			e.previewW = nil
		}
		e.previewW, e.stop = t.preview(e.layer, g)
		e.previewKey = key
	}
	e.draw.QueueDraw()
}

// newRow is one sender: avatar with one ring segment per update and upload time.
func (t *statusTab) newRow(g model.StatusGroup, seen bool) (*gtk.ListBoxRow, *gtk.Box, *gtk.DrawingArea) {
	e := t.newRowEntry(g, seen, t.now())
	return e.row, e.ring, e.draw
}

func (t *statusTab) newRowEntry(g model.StatusGroup, seen bool, now time.Time) *statusRowEntry {
	av := NewAvatar(t.h.Context(), g.SenderID, g.Name, statusAvatarSize)
	ring := gtk.NewBox(gtk.OrientationHorizontal, 0)
	ring.AddCSSClass("status-ring")
	setClass(&ring.Widget, "seen", seen)
	ring.SetHAlign(gtk.AlignCenter)
	ring.SetVAlign(gtk.AlignCenter)
	canvas := gtk.NewDrawingArea()
	// The ring is sized for the UI scale like the avatar inside it (at a
	// fixed 48 px the 60 px avatar of 150% covered it): the drawing sizes
	// the ring box around it. It needs no scaler: a scale change builds the
	// rows again (rescale).
	side := statusRingSide(uiScalePercent)
	canvas.SetContentWidth(side)
	canvas.SetContentHeight(side)
	// A draw func is a root of gotk4's registry until its widget is gone: it
	// must hold neither the widget nor anything around it, or the row is
	// never freed. The ring's colour is inherited by the drawing.
	groupPtr := &atomic.Pointer[model.StatusGroup]{}
	gc := g
	groupPtr.Store(&gc)
	host := t.h
	canvas.SetDrawFunc(func(da *gtk.DrawingArea, cr *cairo.Context, w, h int) {
		if cur := groupPtr.Load(); cur != nil {
			statusRingDraw(cr, w, h, *cur, statusViewedOf(host).ids, da.Color())
		}
	})
	layer := gtk.NewOverlay()
	layer.SetChild(canvas)
	layer.AddOverlay(av.Root)
	previewW, stop := t.preview(layer, g)
	ring.Append(layer)

	name := gtk.NewLabel(g.Name)
	name.AddCSSClass("status-name")
	name.AddCSSClass("chat-name") // the Chats row's name
	name.SetXAlign(0)
	name.SetEllipsize(pango.EllipsizeEnd)
	whenText := view.VoteTimeLabel(g.LastAt.In(now.Location()), now)
	when := gtk.NewLabel(whenText)
	when.AddCSSClass("status-time")
	when.SetXAlign(0)
	when.SetEllipsize(pango.EllipsizeEnd) // "Yesterday at 11:04 pm" must not widen the window
	text := gtk.NewBox(gtk.OrientationVertical, 2)
	text.SetHExpand(true)
	text.SetVAlign(gtk.AlignCenter)
	text.Append(name)
	text.Append(when)

	box := gtk.NewBox(gtk.OrientationHorizontal, 16)
	box.AddCSSClass("status-row")
	box.Append(ring)
	box.Append(text)
	row := gtk.NewListBoxRow()
	row.SetChild(box)
	row.SetTooltipText(g.Name)
	settingsA11yLabelC(row, joinNonEmpty(", ", g.Name, whenText)) // the row is what AT sees
	return &statusRowEntry{
		row:        row,
		ring:       ring,
		draw:       canvas,
		layer:      layer,
		nameLabel:  name,
		whenLabel:  when,
		avatar:     av,
		group:      groupPtr,
		previewW:   previewW,
		previewKey: statusPreviewKey(g),
		stop:       stop,
	}
}

// statusRingSide is the side of the list avatar's ring box at a UI scale of
// percent; statusThumbSide the side of the avatar and of the status preview
// over it.
func statusRingSide(percent int) int  { return scaleSize(statusRingSize, percent) }
func statusThumbSide(percent int) int { return scaleSize(statusAvatarSize, percent) }

// statusRingStroke is the ring's line width and radius in a w×h box: 2 px
// with its outer edge half a pixel inside a statusRingSize box (React
// border-2), in proportion in a scaled one. Pure.
func statusRingStroke(w, h int) (line, radius float64) {
	side := math.Min(float64(w), float64(h))
	line = 2 * side / statusRingSize
	return line, side/2 - 0.75*line
}

func statusRingDraw(cr *cairo.Context, w, h int, g model.StatusGroup, viewed map[string]bool, color *gdk.RGBA) {
	n := len(g.Updates)
	if n < 1 {
		return
	}
	line, radius := statusRingStroke(w, h)
	cr.SetLineWidth(line)
	step := 2 * math.Pi / float64(n)
	gap := 0.0
	if n > 1 {
		gap = math.Min(0.13, step/4)
	}
	for i, m := range g.Updates {
		if viewed[m.ID] || slices.Contains(g.Viewed, m.ID) {
			cr.SetSourceRGBA(.51, .55, .56, .48)
		} else {
			cr.SetSourceRGBA(float64(color.Red()), float64(color.Green()), float64(color.Blue()), float64(color.Alpha()))
		}
		start := -math.Pi/2 + float64(i)*step + gap/2
		cr.Arc(float64(w)/2, float64(h)/2, radius, start, start+step-gap)
		cr.Stroke()
	}
}

// activate opens the story viewer of row i; closing it gives the focus
// back to that sender's row (rows may have been rebuilt meanwhile).
func (t *statusTab) activate(i int) {
	if i < 0 || i >= len(t.display) {
		return
	}
	sender := t.display[i].SenderID
	// Snapshot the section before showing the first update moves its row.
	seen := statusViewedOf(t.h).ids
	replay := statusAllViewed(t.display[i], seen)
	var queue []model.StatusGroup
	idx := 0
	for _, g := range t.display {
		if statusAllViewed(g, seen) != replay {
			continue
		}
		if g.SenderID == sender {
			idx = len(queue)
		}
		queue = append(queue, g)
	}
	if v := openStoryViewer(t.h, t.display[i]); v != nil {
		v.queue, v.groupIndex = queue, idx
		v.navigation()
		v.restore = func() { t.focusSender(v.g.SenderID) }
	}
}

// focusSender focuses the row of sender, if it is still listed and shown.
func (t *statusTab) focusSender(sender string) {
	for i, g := range t.display {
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
		if !t.loaded && h.sidebar.statusDot != nil && !statusViewedOf(h).ids[m.ID] && statusShown(m) {
			h.sidebar.statusDot.SetVisible(true)
		}
		t.merge(m)
	}
}

func onStatusViewed(h *Host, ev model.Event) {
	set := statusViewedOf(h)
	for _, id := range ev.MessageIDs {
		if id != "" {
			set.ids[id] = true
			set.reported[id] = true
		}
	}
	if t := statusTabOf(h); t != nil {
		t.refreshSeen()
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
	if v := storyViewerOf(h); v != nil {
		v.close()
	}
	statusViewedOf(h).reset()
	if t := statusTabOf(h); t != nil {
		t.reset()
	}
}

// statusViewedSet is what this UI session displayed (Host extension):
// ids greys the rings; reported holds the updates whose MarkStatusViewed
// succeeded or is in flight (a retryable failure takes the ID out again,
// so the next display retries). Main thread only.
type statusViewedSet struct{ ids, reported, likes map[string]bool }

func statusViewedOf(h *Host) *statusViewedSet {
	return hostExt(h, "m5.status.viewed", func() *statusViewedSet {
		return &statusViewedSet{ids: map[string]bool{}, reported: map[string]bool{}, likes: map[string]bool{}}
	})
}

// reset forgets the session (logout).
func (s *statusViewedSet) reset() {
	s.ids, s.reported, s.likes = map[string]bool{}, map[string]bool{}, map[string]bool{}
}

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

func (t *statusTab) setHidden(id string, hidden bool) {
	if t.hidden == nil {
		t.hidden = make(map[string]bool)
	}
	apply := func() {
		if hidden {
			t.hidden[id] = true
		} else {
			delete(t.hidden, id)
		}
		t.render()
	}
	vis, ok := t.svc().(model.StatusVisibility)
	if !ok {
		apply()
		return
	}
	ctx, post, gen := statusContext(t.h), hostPost(t.h), t.gen
	go func() {
		err := vis.SetStatusHidden(ctx, id, hidden)
		post(func() {
			if gen != t.gen {
				return
			}
			if err != nil {
				t.h.Toast(i18n.T("Couldn’t update hidden statuses."))
				return
			}
			apply()
		})
	}()
}
