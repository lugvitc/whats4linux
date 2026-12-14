package gtkui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// Reactor list (React Reactions.tsx ReactionDetails): a 320 px popover
// under the pill, at most 60 % of the window high, with a sticky header
// ("Reactions" and two lines of the message) over a virtualised list:
// per emoji a header (emoji and count), then its reactors (32 px avatar,
// name, the emoji). Our own row reads "You" / "Click to remove" and
// removes our reaction through T10's react path (sendReaction).
//
// Names come from the chat's name cache (Host.Name) and, when unknown,
// from ContactName lookups off the main thread (at most
// maxNameWorkers, newest rows first), applied to the rows in place.
// Avatars load through a per-list limitedAvatarContext: only bound rows
// hold an avatar job, and closing cancels every load. The list is a
// GtkListView, so 1000+ reactors cost a screenful of rows.
//
// Escape, a click outside, a scroll of the timeline, a chat switch, the
// message's deletion and a logout close it. Main thread only.

const (
	reactDetailsKey       = "m3.reactdetails"
	detailsWidth          = 320
	detailsMinHeight      = 160 // floor of the 60 % rule on tiny windows
	detailsFallbackHeight = 400 // window height unknown
	detailsHeaderHeight   = 64  // "Reactions" + two text lines (sticky)
	detailsTextMax        = 300 // bytes of message text in the header
	detailsGroupRowHeight = 28  // estimated group header row
	detailsPersonHeight   = 44  // estimated reactor row (32 px avatar + padding)
	detailsListPadding    = 16  // list padding (top + bottom)
	detailsGap            = 8   // pill to popover (React gap)
	reactorAvatarSize     = 32
	maxNameWorkers        = 4
)

// --- pure helpers ---

// reactorItem is one row of the list: a group header or one reactor.
type reactorItem struct {
	header bool
	emoji  string
	count  int    // header: reactors in the group
	jid    string // reactor
	self   bool   // reactor is us
}

// key identifies the item in the list model (stable across updates). It
// lands in a GtkStringList, a C string: the separator is never NUL.
func (it reactorItem) key() string {
	switch {
	case it.header:
		return "h\x1f" + reactionBase(it.emoji)
	case it.self:
		return "s\x1f" + it.emoji
	}
	return "r\x1f" + it.emoji + "\x1f" + it.jid
}

// reactorItems flattens set into the list rows: groups as on the pill
// (pillGroups: by count), each a header followed by its reactors, us
// first, then in arrival order. nil without reactions.
func reactorItems(set *model.ReactionSet) []reactorItem {
	groups := pillGroups(set)
	if len(groups) == 0 {
		return nil
	}
	self := map[string]bool{}
	for _, r := range set.Items {
		if r.FromMe {
			self[r.SenderID] = true
		}
	}
	n := len(groups)
	for _, g := range groups {
		n += len(g.Senders)
	}
	out := make([]reactorItem, 0, n)
	for _, g := range groups {
		out = append(out, reactorItem{header: true, emoji: g.Emoji, count: len(g.Senders)})
		start := len(out)
		for _, jid := range g.Senders {
			it := reactorItem{emoji: g.Emoji, jid: jid, self: self[jid]}
			if it.self {
				out = slices.Insert(out, start, it)
				continue
			}
			out = append(out, it)
		}
	}
	return out
}

// spliceRange is the minimal splice turning old into new: the length of
// the common prefix (pos), and how many items in between are removed
// and added (the common suffix stays).
func spliceRange(old, new []reactorItem) (pos, removed, added int) {
	n := min(len(old), len(new))
	for pos < n && old[pos] == new[pos] {
		pos++
	}
	suf := 0
	for suf < n-pos && old[len(old)-1-suf] == new[len(new)-1-suf] {
		suf++
	}
	return pos, len(old) - pos - suf, len(new) - pos - suf
}

// reactorLabel is a reactor's name line: "You" for us, the known name
// (one line), else "+<digits>" / "~<lid digits>" / "Unknown".
func reactorLabel(jid string, self bool, name string, known bool) string {
	if self {
		return i18n.T("You")
	}
	label, _ := view.QuoteSender(model.Quote{SenderID: jid}, func(string) (string, bool) { return name, known })
	if label == "Unknown" {
		return i18n.T("Unknown")
	}
	return label
}

// detailsMaxHeight is the list popover's height cap: 60 % of the window
// (React max-h-[60vh]), never under detailsMinHeight.
func detailsMaxHeight(windowH int) int {
	if windowH <= 0 {
		return detailsFallbackHeight
	}
	return max(windowH*3/5, detailsMinHeight)
}

// detailsHeight estimates the popover's height for items, capped at
// maxH: sticky header, list padding and the rows.
func detailsHeight(items []reactorItem, maxH int) int {
	h := detailsHeaderHeight + detailsListPadding
	for _, it := range items {
		if it.header {
			h += detailsGroupRowHeight
		} else {
			h += detailsPersonHeight
		}
		if h >= maxH {
			return maxH
		}
	}
	return h
}

// detailsPosition puts the list under the pill (React: anchor.bottom +
// gap) unless it does not fit below inside the window and there is more
// room above, as React flips it; room is the height available on that
// side. y and h are the pill's top and height in window coordinates;
// unknown geometry (winH <= 0) keeps it below with room 0 (no limit).
func detailsPosition(y, h, winH, popH int) (pos gtk.PositionType, room int) {
	if winH <= 0 {
		return gtk.PosBottom, 0
	}
	below := winH - (y + h) - detailsGap
	above := y - detailsGap
	if popH > below && above > below {
		return gtk.PosTop, max(above, 0)
	}
	return gtk.PosBottom, max(below, 0)
}

// detailsListCap is the list's max content height for a popover limited
// to maxH (60 % rule) and room (the window space on its side; 0 = no
// limit): what is left under the sticky header, never under two rows.
func detailsListCap(maxH, room int) int {
	if room > 0 {
		maxH = min(maxH, room)
	}
	return max(maxH-detailsHeaderHeight-detailsListPadding, 2*detailsPersonHeight)
}

// detailsOffset shifts the list (centred on the pill by GTK) so it
// starts at the pill's left edge under received bubbles and ends at its
// right edge under ours (React: left = anchor.left / anchor.right -
// width); GTK still keeps it inside the window.
func detailsOffset(pillWidth int, fromMe bool) int {
	if pillWidth <= 0 || pillWidth >= detailsWidth {
		return 0
	}
	dx := (detailsWidth - pillWidth) / 2
	if fromMe {
		return -dx
	}
	return dx
}

// detailsText is the header's message line: the text, or the kind's
// snippet for media, on one line and capped.
func detailsText(m model.Message) string {
	s := strings.Join(strings.Fields(view.QuoteSnippet(view.QuoteOf(m))), " ")
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "�")
	}
	if len(s) <= detailsTextMax {
		return s
	}
	cut := detailsTextMax
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

// reactorRowA11y is a row's accessible label.
func reactorRowA11y(it reactorItem, label string, removable bool) string {
	switch {
	case it.header:
		return fmt.Sprintf(i18n.N("%s %d reaction", "%s %d reactions", it.count), it.emoji, it.count)
	case it.self && removable:
		return i18n.Tf("%s reacted with %s. Activate to remove", label, it.emoji)
	}
	return i18n.Tf("%s reacted with %s", label, it.emoji)
}

// --- state ---

// detailsState is the Host's open reactor list (one at a time).
type detailsState struct {
	cur        *reactionDetails
	noAutohide bool // screenshots: popovers without an input grab
}

func detailsStateOf(h *Host) *detailsState {
	return hostExt(h, reactDetailsKey, func() *detailsState { return &detailsState{} })
}

// openDetails is the open reactor list, or nil.
func openDetails(h *Host) *reactionDetails {
	s, ok := h.Ext(reactDetailsKey, nil).(*detailsState)
	if !ok || s.cur == nil || s.cur.closed {
		return nil
	}
	return s.cur
}

// closeReactionDetails closes h's reactor list if one is open.
func closeReactionDetails(h *Host) {
	if d := openDetails(h); d != nil {
		d.close()
	}
}

// --- the popover ---

// reactionDetails is one open reactor list. Main thread only, except the
// name queue.
type reactionDetails struct {
	h         *Host
	chat      model.Chat
	chatID    string
	msgID     string
	msg       model.Message
	anchor    gtk.Widgetter
	pop       *gtk.Popover
	root      *gtk.Box
	text      *gtk.Label
	scroll    *gtk.ScrolledWindow
	list      *gtk.ListView
	keys      *gtk.StringList
	items     []reactorItem
	byKey     map[string]reactorItem
	rows      map[uintptr]*reactorRow
	avatars   *Context
	ctx       context.Context
	cancel    context.CancelFunc
	names     map[string]string // resolved here (ContactName)
	asked     map[string]bool
	queue     nameQueue
	scrollCtl *gtk.EventControllerScroll
	scrollOn  *gtk.ScrolledWindow
	closed    bool
}

// openReactionDetails opens the reactor list of m (of chat) under anchor
// (the pill), replacing any open one. It returns nil (and opens nothing)
// without an anchor or reactions. Main thread only.
func openReactionDetails(h *Host, anchor gtk.Widgetter, chat model.Chat, m model.Message) *reactionDetails {
	if h == nil || anchor == nil || len(pillGroups(m.Reactions)) == 0 {
		return nil
	}
	closeReactionDetails(h)
	closeReactionPicker(h)
	d := newReactionDetails(h, chat, m)
	d.anchor = anchor
	pop := guardPopover(gtk.NewPopover())
	pop.AddCSSClass("reaction-details-popover")
	pop.SetHasArrow(false)
	pop.SetPosition(gtk.PosBottom)
	pop.SetChild(d.root)
	pop.SetParent(anchor)
	pop.ConnectClosed(func() {
		coreglib.IdleAdd(func() {
			if d.pop == pop && !pop.IsVisible() {
				d.close()
			}
		})
	})
	pop.SetOffset(detailsOffset(gtk.BaseWidget(anchor).Width(), m.FromMe), 0)
	d.pop = pop
	detailsStateOf(h).cur = d
	d.refresh(m)
	d.place()
	d.watchTimelineScroll()
	pop.SetAutohide(!detailsStateOf(h).noAutohide)
	showPopover(pop)
	return d
}

func newReactionDetails(h *Host, chat model.Chat, m model.Message) *reactionDetails {
	d := &reactionDetails{h: h, chat: chat, chatID: chat.ID, msgID: m.ID, msg: m,
		byKey: map[string]reactorItem{}, rows: map[uintptr]*reactorRow{},
		names: map[string]string{}, asked: map[string]bool{}}
	d.ctx, d.cancel = context.WithCancel(ctxOf(h.Context()))
	d.avatars = limitedAvatarContext(h.Context(), d.ctx)
	d.queue.d = d
	d.queue.cn, _ = h.Backend().(model.ContactNamer)
	if c := h.Context(); c != nil {
		d.queue.post = c.Post
	}

	title := gtk.NewLabel(i18n.T("Reactions"))
	title.AddCSSClass("reaction-details-title")
	title.SetXAlign(0)
	d.text = gtk.NewLabel("")
	d.text.AddCSSClass("reaction-details-text")
	d.text.SetXAlign(0)
	d.text.SetWrap(true)
	d.text.SetWrapMode(pango.WrapWordChar)
	d.text.SetLines(2)
	d.text.SetEllipsize(pango.EllipsizeEnd)
	d.text.SetMaxWidthChars(1) // wrap at the popover width, not the text's
	head := gtk.NewBox(gtk.OrientationVertical, 4)
	head.AddCSSClass("reaction-details-header")
	head.Append(title)
	head.Append(d.text)

	d.keys = gtk.NewStringList(nil)
	factory := gtk.NewSignalListItemFactory()
	factory.ConnectSetup(d.setupRow)
	factory.ConnectBind(d.bindRow)
	factory.ConnectUnbind(func(obj *coreglib.Object) {
		if r := d.rows[obj.Native()]; r != nil {
			r.release()
		}
	})
	factory.ConnectTeardown(func(obj *coreglib.Object) {
		if r := d.rows[obj.Native()]; r != nil {
			r.release()
		}
		delete(d.rows, obj.Native())
	})
	d.list = gtk.NewListView(gtk.NewNoSelection(d.keys), &factory.ListItemFactory)
	d.list.AddCSSClass("reaction-details-list")
	d.list.SetSingleClickActivate(true)
	d.list.SetTabBehavior(gtk.ListTabItem) // Tab leaves the list; arrows move between reactions
	d.list.ConnectActivate(d.activate)
	d.list.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel},
		[]coreglib.Value{*coreglib.NewValue(i18n.T("Reactions"))})

	d.scroll = gtk.NewScrolledWindow()
	d.scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	d.scroll.SetPropagateNaturalHeight(true)
	d.scroll.SetChild(d.list)

	d.root = gtk.NewBox(gtk.OrientationVertical, 0)
	d.root.AddCSSClass("reaction-details")
	d.root.SetSizeRequest(detailsWidth, -1)
	d.root.Append(head)
	d.root.Append(d.scroll)
	return d
}

// place caps the list at 60 % of the window (minus the sticky header)
// and opens it below the pill, or above when it fits better there.
func (d *reactionDetails) place() {
	winH := 0
	w := d.h.Window()
	if w != nil {
		winH = w.Height()
		if winH <= 0 {
			_, winH = w.DefaultSize()
		}
	}
	maxH := detailsMaxHeight(winH)
	pos, room := gtk.PosBottom, 0
	if w != nil && d.anchor != nil {
		if b, ok := gtk.BaseWidget(d.anchor).ComputeBounds(w); ok {
			pos, room = detailsPosition(int(b.Y()), int(b.Height()), winH, detailsHeight(d.items, maxH))
		}
	}
	d.scroll.SetMaxContentHeight(detailsListCap(maxH, room))
	d.pop.SetPosition(pos)
}

// anchoredTo reports whether the list hangs off w.
func (d *reactionDetails) anchoredTo(w gtk.Widgetter) bool {
	if d == nil || d.closed || d.anchor == nil || w == nil {
		return false
	}
	return coreglib.InternObject(gtk.BaseWidget(d.anchor)).Native() == coreglib.InternObject(gtk.BaseWidget(w)).Native()
}

// removable reports whether our own row can remove our reaction.
func (d *reactionDetails) removable() bool { return canReactIn(d.h, d.chat, d.msg) }

// refresh shows m's reactions (the same message), splicing only the rows
// that changed; it closes the list when none is left.
func (d *reactionDetails) refresh(m model.Message) {
	if d.closed || m.ID != d.msgID {
		return
	}
	d.msg = m
	if t := detailsText(m); t != d.text.Text() {
		d.text.SetText(t)
		d.text.SetVisible(t != "")
	}
	items := reactorItems(m.Reactions)
	if len(items) == 0 {
		d.close()
		return
	}
	pos, removed, added := spliceRange(d.items, items)
	if removed == 0 && added == 0 {
		return
	}
	byKey := make(map[string]reactorItem, len(items))
	for _, it := range items {
		byKey[it.key()] = it
	}
	keys := make([]string, added)
	for i := range keys {
		keys[i] = items[pos+i].key()
	}
	d.items, d.byKey = items, byKey
	d.keys.Splice(uint(pos), uint(removed), keys)
}

// close hides the list and releases everything it holds.
func (d *reactionDetails) close() {
	if d.closed {
		return
	}
	d.closed = true
	d.cancel()
	if d.scrollOn != nil && d.scrollCtl != nil {
		d.scrollOn.RemoveController(d.scrollCtl)
	}
	d.scrollOn, d.scrollCtl = nil, nil
	d.keys.Splice(0, d.keys.NItems(), nil) // unbinds rows: avatar jobs go
	d.items, d.byKey = nil, map[string]reactorItem{}
	if d.pop != nil {
		pop := d.pop
		if pop.IsVisible() {
			pop.Popdown()
		}
		pop.SetChild(nil)
		pop.Unparent()
	}
	d.anchor = nil
	if s, ok := d.h.Ext(reactDetailsKey, nil).(*detailsState); ok && s.cur == d {
		s.cur = nil
	}
}

// watchTimelineScroll closes the list when the timeline scrolls (React
// closes on scroll; the pill would move away from the popover).
func (d *reactionDetails) watchTimelineScroll() {
	if d.h.chat == nil || d.h.chat.scroll == nil {
		return
	}
	ctl := gtk.NewEventControllerScroll(gtk.EventControllerScrollBothAxes)
	ctl.SetPropagationPhase(gtk.PhaseCapture)
	ctl.ConnectScroll(func(dx, dy float64) bool {
		// The popover is parented inside the timeline, so scrolling the
		// list itself propagates here too: only the timeline's own
		// surface closes the list.
		if eventFromPopover(ctl, d.h.chat.scroll) {
			return false
		}
		coreglib.IdleAdd(func() { d.close() })
		return false
	})
	d.h.chat.scroll.AddController(ctl)
	d.scrollOn, d.scrollCtl = d.h.chat.scroll, ctl
}

// eventFromPopover reports whether ctl's current event happened on
// another surface than w's own: a popover parented inside w (reactor
// list, reaction picker, message menu), whose events propagate up the
// widget tree to w's controllers. Without a current event (synthetic
// emission) or a native it reports false.
func eventFromPopover(ctl gtk.EventControllerer, w gtk.Widgetter) bool {
	if ctl == nil || w == nil {
		return false
	}
	var evSurface uintptr
	if ev := gtk.BaseEventController(ctl).CurrentEvent(); ev != nil {
		if s := gdk.BaseEvent(ev).Surface(); s != nil {
			evSurface = coreglib.InternObject(s).Native()
		}
	}
	var own uintptr
	if n := gtk.BaseWidget(w).Native(); n != nil {
		if s := n.Surface(); s != nil {
			own = coreglib.InternObject(s).Native()
		}
	}
	return otherSurface(evSurface, own)
}

// otherSurface reports whether an event on surface ev (0 = unknown) comes
// from another surface than own (0 = unknown).
func otherSurface(ev, own uintptr) bool { return ev != 0 && own != 0 && ev != own }

// activate runs a row's action: our own row removes our reaction.
func (d *reactionDetails) activate(pos uint) {
	if d.closed || int(pos) >= len(d.items) {
		return
	}
	it := d.items[pos]
	if it.header || !it.self || !d.removable() {
		return
	}
	d.removeOwn(it.emoji)
}

// removeOwn removes our reaction emoji through T10's path (optimistic,
// in order, rolled back on failure); the row's rebind refreshes the list.
func (d *reactionDetails) removeOwn(emoji string) {
	chatID, msgID := d.chatID, d.msgID
	sendReaction(d.h, chatID, msgID, emoji)
	if m, ok := d.h.Message(chatID, msgID); ok {
		d.refresh(m) // also when the message's row is not bound
	}
}

// labelFor is the name line of reactor it, starting a lookup when the
// name is not known yet.
func (d *reactionDetails) labelFor(it reactorItem) string {
	if it.self {
		return reactorLabel(it.jid, true, "", false)
	}
	if n, ok := d.names[it.jid]; ok {
		return reactorLabel(it.jid, false, n, true)
	}
	n, known := d.h.Name(it.jid)
	if !known {
		d.lookupName(it.jid)
	}
	return reactorLabel(it.jid, false, n, known)
}

// lookupName resolves jid off the main thread (once per list).
func (d *reactionDetails) lookupName(jid string) {
	if jid == "" || d.asked[jid] {
		return
	}
	if d.queue.cn == nil || d.queue.post == nil {
		return
	}
	d.asked[jid] = true
	d.queue.push(jid)
}

// gotName applies a resolved name to the rows showing jid (main thread).
func (d *reactionDetails) gotName(jid, name string) {
	if d.closed || !isRealName(name) {
		return
	}
	d.names[jid] = strings.TrimSpace(name)
	for _, r := range d.rows {
		if r.it.jid == jid && !r.it.header && !r.it.self && r.bound {
			r.setPerson(d, r.it)
		}
	}
}

// nameQueue runs ContactName lookups on at most maxNameWorkers
// goroutines, newest first (the rows the user looks at), until the list
// closes. cn and post are set on the main thread before any worker runs.
type nameQueue struct {
	d       *reactionDetails
	cn      model.ContactNamer
	post    func(func())
	mu      sync.Mutex
	pending []string
	running int
}

func (q *nameQueue) push(jid string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.pending = append(q.pending, jid)
	if q.running < maxNameWorkers {
		q.running++
		go q.work()
	}
}

func (q *nameQueue) next() (string, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.pending) == 0 || q.d.ctx.Err() != nil {
		q.running--
		q.pending = nil
		return "", false
	}
	jid := q.pending[len(q.pending)-1]
	q.pending = q.pending[:len(q.pending)-1]
	return jid, true
}

func (q *nameQueue) work() {
	d := q.d
	for {
		jid, ok := q.next()
		if !ok {
			return
		}
		name, err := q.cn.ContactName(d.ctx, jid)
		if err != nil || !isRealName(name) {
			continue
		}
		q.post(func() { d.gotName(jid, name) })
	}
}

// --- rows ---

// reactorRow is one recycled list row: a group header or a reactor.
type reactorRow struct {
	root   *gtk.Box
	header *gtk.Box
	hEmoji *gtk.Label
	hCount *gtk.Label
	person *gtk.Box
	avatar *Avatar
	name   *gtk.Label
	sub    *gtk.Label
	emoji  *gtk.Label
	jobs   *avatarJobs
	jid    string // avatar job held ("" = none)
	label  string
	a11y   string
	it     reactorItem
	bound  bool
}

func (d *reactionDetails) setupRow(obj *coreglib.Object) {
	item := listItem(obj)
	if item == nil {
		return
	}
	r := &reactorRow{jobs: jobsOf(d.avatars)}
	r.hEmoji = gtk.NewLabel("")
	r.hEmoji.AddCSSClass("reaction-details-group-emoji")
	r.hCount = gtk.NewLabel("")
	r.hCount.AddCSSClass("reaction-details-group-count")
	r.header = gtk.NewBox(gtk.OrientationHorizontal, 8)
	r.header.AddCSSClass("reaction-details-group")
	r.header.Append(r.hEmoji)
	r.header.Append(r.hCount)

	r.avatar = NewAvatar(d.avatars, "", "", reactorAvatarSize)
	r.name = gtk.NewLabel("")
	r.name.AddCSSClass("reaction-details-name")
	r.name.SetXAlign(0)
	r.name.SetEllipsize(pango.EllipsizeEnd)
	r.sub = gtk.NewLabel(i18n.T("Click to remove"))
	r.sub.AddCSSClass("reaction-details-sub")
	r.sub.SetXAlign(0)
	text := gtk.NewBox(gtk.OrientationVertical, 0)
	text.SetHExpand(true)
	text.SetVAlign(gtk.AlignCenter)
	text.Append(r.name)
	text.Append(r.sub)
	r.emoji = gtk.NewLabel("")
	r.emoji.AddCSSClass("reaction-details-emoji")
	r.person = gtk.NewBox(gtk.OrientationHorizontal, 12)
	r.person.AddCSSClass("reaction-details-person")
	r.person.Append(r.avatar.Root)
	r.person.Append(text)
	r.person.Append(r.emoji)

	r.root = gtk.NewBox(gtk.OrientationVertical, 0)
	r.root.AddCSSClass("reaction-details-row")
	r.root.Append(r.header)
	r.root.Append(r.person)
	item.SetChild(r.root)
	d.rows[obj.Native()] = r
}

func (d *reactionDetails) bindRow(obj *coreglib.Object) {
	item := listItem(obj)
	r := d.rows[obj.Native()]
	if item == nil || r == nil {
		return
	}
	so := stringObject(item.Item())
	if so == nil {
		return
	}
	it, ok := d.byKey[so.String()]
	if !ok {
		return
	}
	r.it, r.bound = it, true
	r.header.SetVisible(it.header)
	r.person.SetVisible(!it.header)
	setListItemActivatable(item, it.self && d.removable())
	if it.header {
		r.release()
		r.bound = true
		r.hEmoji.SetText(it.emoji)
		r.hCount.SetText(strconv.Itoa(it.count))
		r.setA11y(reactorRowA11y(it, "", false))
		return
	}
	r.setPerson(d, it)
}

// setPerson shows reactor it: name, emoji, "Click to remove" for us, and
// the avatar (its job registered before it loads).
func (r *reactorRow) setPerson(d *reactionDetails, it reactorItem) {
	label := d.labelFor(it)
	removable := it.self && d.removable()
	r.name.SetText(label)
	r.sub.SetVisible(removable)
	r.emoji.SetText(it.emoji)
	setClass(&r.person.Widget, "self", it.self)
	setClass(&r.person.Widget, "removable", removable)
	avatarID := it.jid
	if it.self && avatarID == "" {
		avatarID = d.h.SelfJID()
	}
	switch {
	case avatarID != r.jid:
		r.jobs.remove(r.jid)
		r.jobs.add(avatarID)
		r.jid, r.label = avatarID, label
		r.avatar.Update(avatarID, label)
	case label != r.label && r.avatar.image == nil: // new initials, no picture yet
		r.label = label
		r.avatar.Update(avatarID, label)
	}
	r.setA11y(reactorRowA11y(it, label, removable))
}

func (r *reactorRow) setA11y(label string) {
	if label == r.a11y {
		return
	}
	r.a11y = label
	r.root.UpdateProperty([]gtk.AccessibleProperty{gtk.AccessiblePropertyLabel}, []coreglib.Value{*coreglib.NewValue(label)})
}

// release drops the row's avatar job (unbound, torn down, list closed).
func (r *reactorRow) release() {
	r.jobs.remove(r.jid)
	r.jid, r.label, r.bound = "", "", false
}

// --- screenshots ---

const (
	shotReactions     = "m3-reactions"
	shotReactionsMany = "m3-reactions-many"
	shotMsgReacted    = "m3-reacted"      // fake.M3MsgReacted
	shotMsgReactedMny = "m3-reacted-many" // fake.M3MsgReactedMany
)

var errNoReactionPill = errors.New("no reactions pill on screen")

func registerReactionShots() {
	registerScreenshotAction(shotReactions, func(h *Host, done func(error)) {
		shotReactionDetails(h, shotMsgReacted, false, done)
	})
	registerScreenshotAction(shotReactionsMany, func(h *Host, done func(error)) {
		shotReactionDetails(h, shotMsgReactedMny, true, done)
	})
}

// reactionsPartOf is the bound pill of row w (nil = none).
func reactionsPartOf(w *timelineRow) *reactionsPart {
	if w == nil || w.parts == nil || w.parts.slots[SlotOverhang] == nil {
		return nil
	}
	ps := w.parts.slots[SlotOverhang]
	p, ok := ps.parts[reactionsPartID].(*reactionsPart)
	if !ok || !ps.bound[reactionsPartID] || !p.ok {
		return nil
	}
	return p
}

// shotReactionDetails opens the reactor list of message id of the fake
// m3 group with its row on screen; scrolled moves the list to its middle.
func shotReactionDetails(h *Host, id string, scrolled bool, done func(error)) {
	var d *reactionDetails
	jumped, moved := false, !scrolled
	shotMessage(h, shotM3GroupID, id, func(chat model.Chat, _ model.Message) (func() bool, error) {
		return func() bool {
			w := boundRowOf(h, id)
			if w == nil || !rowOnScreen(h.chat, w) {
				if !jumped {
					jumped = true
					h.JumpToMessage(chat.ID, id, func(bool) { h.chat.clearHighlight() })
				}
				return false
			}
			p := reactionsPartOf(w)
			if p == nil {
				return false
			}
			if d == nil {
				m, ok := h.Message(chat.ID, id)
				if !ok {
					return false
				}
				detailsStateOf(h).noAutohide = true
				if d = openReactionDetails(h, p.btn, chat, m); d == nil {
					done(errNoReactionPill)
					return false
				}
				return false
			}
			if !moved {
				adj := d.scroll.VAdjustment()
				if adj.Upper() <= adj.PageSize() {
					return false // not laid out yet
				}
				adj.SetValue((adj.Upper() - adj.PageSize()) / 2)
				moved = true
			}
			return true
		}, nil
	}, done)
}
