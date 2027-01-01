package gtkui

import (
	"context"
	"log"
	"maps"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// In-chat message search (master #134 ChatSearch.tsx): a header button and
// Ctrl+F open a side panel searching the open chat's stored messages by text,
// sender and date. A result opens a window of history around its message
// (ChatView.showWindow). Search terms and message texts are never logged.

const (
	msgSearchPanelID  = "message-search"
	msgSearchActionID = "search"
	msgSearchWidth    = 360
	msgSearchTimeout  = 30 * time.Second
	msgSearchExtKey   = "search.panel"
)

// msgSearchDebounce is the pause after typing before a search runs (tests
// shorten it).
var msgSearchDebounce = 300 * time.Millisecond

var (
	// Material "calendar_today" and "person".
	iconSearchCalendar = iconDef{24, "M20 3h-1V1h-2v2H7V1H5v2H4c-1.1 0-2 .9-2 2v16c0 1.1.9 2 2 2h16c1.1 0 2-.9 2-2V5c0-1.1-.9-2-2-2zm0 18H4V10h16v11zm0-13H4V5h16v3z"}
	iconSearchPerson   = iconDef{24, "M12 12c2.21 0 4-1.79 4-4s-1.79-4-4-4-4 1.79-4 4 1.79 4 4 4zm0 2c-2.67 0-8 1.34-8 4v2h16v-2c0-2.66-5.33-4-8-4z"}
)

func init() { registerMessageSearch() }

// registerMessageSearch registers the header button and Ctrl+F (init;
// tests call it after isolateExtensions).
func registerMessageSearch() {
	registerHeaderAction(HeaderAction{ID: msgSearchActionID, Order: 15, Icon: iconSearch, Tooltip: "Search messages",
		Visible: func(_ *Host, chat model.Chat) bool { return messageSearchVisible(chat) }, Activate: toggleMessageSearch})
	registerShortcut(Shortcut{ID: "message-search", Trigger: "<Control>f", Activate: messageSearchShortcut})
}

// messageSearchVisible: every chat but the status list.
func messageSearchVisible(chat model.Chat) bool { return chat.ID != model.StatusBroadcastJID }

// msgSearchHub is the per-Host search state (main thread).
type msgSearchHub struct{ panel *msgSearchPanel }

func msgSearchOf(h *Host) *msgSearchHub {
	return hostExt(h, msgSearchExtKey, func() *msgSearchHub { return &msgSearchHub{} })
}

// openSearchPanel is the open search panel of h, or nil.
func openSearchPanel(h *Host) *msgSearchPanel {
	if h == nil || h.SidePanelID() != msgSearchPanelID {
		return nil
	}
	if p := msgSearchOf(h).panel; p != nil && !p.closed {
		return p
	}
	return nil
}

// toggleMessageSearch opens the search panel of chat, or closes it when it
// is open (the header button).
func toggleMessageSearch(h *Host, chat model.Chat) {
	if p := openSearchPanel(h); p != nil && p.chat.ID == chat.ID {
		h.CloseSidePanel(msgSearchPanelID)
		return
	}
	openMessageSearch(h, chat)
}

// messageSearchShortcut is Ctrl+F: open the open chat's search panel, or
// focus its field.
func messageSearchShortcut(h *Host) bool {
	chat, ok := h.OpenChat()
	if !ok || h.chatCovered() || !messageSearchVisible(chat) {
		return false
	}
	if p := openSearchPanel(h); p != nil && p.chat.ID == chat.ID {
		p.field.GrabFocus()
		return true
	}
	return openMessageSearch(h, chat) != nil
}

// msgSearchPanel is one open search panel. Main thread only.
type msgSearchPanel struct {
	h      *Host
	chat   model.Chat
	ms     model.MessageSearcher
	ctx    context.Context // cancelled on close
	cancel context.CancelFunc
	closed bool

	filters   msgSearchFilters
	gen       int                // bumps per search; late results are dropped
	running   context.CancelFunc // the search in flight
	debounce  func()             // stops the pending debounced search
	state     msgSearchState
	hits      []msgSearchHit
	searches  int // searches started (tests)
	announced string

	root       *gtk.Box
	field      *gtk.Text
	clear      *gtk.Button
	dateBtn    *gtk.Button
	senderBtn  *gtk.Button
	chips      *gtk.Box
	senderChip *gtk.Box
	senderText *gtk.Label
	dateChip   *gtk.Box
	dateText   *gtk.Label
	status     *gtk.Label
	results    *gtk.ListBox
	rows       []*gtk.ListBoxRow
	footer     *gtk.Label

	senders *senderPicker
	dates   *datePicker
}

// openMessageSearch opens the search panel of chat (replacing an open side
// panel) and focuses its field. It returns nil without a backend that
// searches and reads history windows.
func openMessageSearch(h *Host, chat model.Chat) *msgSearchPanel {
	if h == nil || chat.ID == "" || h.chat == nil {
		return nil
	}
	ms, ok := h.Backend().(model.MessageSearcher)
	if _, win := h.Backend().(model.MessageWindower); !ok || !win {
		return nil
	}
	ctx, cancel := context.WithCancel(ctxOf(h.Context()))
	p := &msgSearchPanel{h: h, chat: chat, ms: ms, ctx: ctx, cancel: cancel}
	p.build()
	msgSearchOf(h).panel = p
	h.OpenSidePanel(SidePanel{ID: msgSearchPanelID, Title: "Search messages", Width: msgSearchWidth,
		Body: p.root, OnClose: p.close})
	p.field.GrabFocus()
	return p
}

func (p *msgSearchPanel) build() {
	p.root = gtk.NewBox(gtk.OrientationVertical, 0)
	p.root.AddCSSClass("msg-search")
	p.root.Append(p.buildTop())
	p.root.Append(p.buildChips())

	p.status = gtk.NewLabel("")
	p.status.SetObjectProperty("accessible-role", gtk.AccessibleRoleStatus)
	p.status.AddCSSClass("msg-search-status")
	p.status.SetWrap(true)
	p.status.SetVisible(false)
	p.root.Append(p.status)

	p.results = gtk.NewListBox()
	p.results.AddCSSClass("msg-search-results")
	atActivatableListBox(p.results)
	singleTabStop(p.results) // Tab leaves the results, arrows move between them (a11y_tabstop.go)
	p.results.ConnectRowActivated(p.rowActivated)
	p.root.Append(p.results)

	p.footer = gtk.NewLabel("")
	p.footer.AddCSSClass("msg-search-footer")
	p.footer.SetWrap(true)
	p.footer.SetVisible(false)
	p.root.Append(p.footer)

	p.senders = newSenderPicker(p)
	p.dates = newDatePicker(p)
}

// buildTop is the field pill (icon, field, clear) and the filter buttons.
func (p *msgSearchPanel) buildTop() gtk.Widgetter {
	p.field = newSearchText()
	p.field.AddCSSClass("msg-search-text")
	setSearchHint(p.field, i18n.T("Search in chat"))
	p.field.SetHExpand(true)
	p.field.SetVAlign(gtk.AlignCenter)
	p.field.SetMaxLength(model.MaxSearchTermRunes)
	p.field.ConnectChanged(p.termChanged)
	keys := gtk.NewEventControllerKey()
	keys.ConnectKeyPressed(p.fieldKey)
	p.field.AddController(keys)

	p.clear = newMsgSearchIconButton(iconSidePanelClose, 16, i18n.T("Clear search"), "msg-search-clear")
	p.clear.SetVisible(false)
	p.clear.ConnectClicked(func() {
		p.field.SetText("")
		p.field.GrabFocus()
	})

	pill := gtk.NewBox(gtk.OrientationHorizontal, 8)
	pill.AddCSSClass("msg-search-pill")
	pill.SetHExpand(true)
	pill.Append(newIcon(iconSearch, 18, "msg-search-icon"))
	pill.Append(p.field)
	pill.Append(p.clear)

	p.dateBtn = newMsgSearchIconButton(iconSearchCalendar, 20, i18n.T("Choose date range"), "msg-search-filter")
	p.dateBtn.ConnectClicked(func() { p.dates.open() })
	p.senderBtn = newMsgSearchIconButton(iconSearchPerson, 20, i18n.T("Filter by sender"), "msg-search-filter")
	p.senderBtn.ConnectClicked(func() { p.senders.open() })

	top := gtk.NewBox(gtk.OrientationHorizontal, 4)
	top.AddCSSClass("msg-search-top")
	top.Append(pill)
	top.Append(p.dateBtn)
	top.Append(p.senderBtn)
	return top
}

// newMsgSearchIconButton is an icon-only button named label (translated)
// for screen readers.
func newMsgSearchIconButton(icon iconDef, size int, label, class string) *gtk.Button {
	b := gtk.NewButton()
	b.AddCSSClass(class)
	b.SetVAlign(gtk.AlignCenter)
	b.SetTooltipText(label)
	setAccessibleLabel(b, label)
	b.SetChild(newIcon(icon, size, ""))
	return b
}

// buildChips is the row of active filters: "From <name>" and the dates,
// each reopening its picker, with a clear button.
func (p *msgSearchPanel) buildChips() gtk.Widgetter {
	p.chips = gtk.NewBox(gtk.OrientationVertical, 4)
	p.chips.AddCSSClass("msg-search-chips")
	p.chips.SetVisible(false)
	p.senderChip, p.senderText = newSearchChip(i18n.T("Clear sender filter"), func() { p.senders.open() }, p.clearSender)
	p.dateChip, p.dateText = newSearchChip(i18n.T("Clear date filter"), func() { p.dates.open() }, p.clearDates)
	p.chips.Append(p.senderChip)
	p.chips.Append(p.dateChip)
	return p.chips
}

// newSearchChip is a filter chip: its text opens the filter, × clears it.
func newSearchChip(clearLabel string, open, clear func()) (*gtk.Box, *gtk.Label) {
	text := gtk.NewLabel("")
	text.SetEllipsize(pango.EllipsizeEnd)
	text.SetXAlign(0)
	body := gtk.NewButton()
	body.AddCSSClass("msg-search-chip-body")
	body.SetChild(text)
	body.ConnectClicked(open)
	x := newMsgSearchIconButton(iconSidePanelClose, 14, clearLabel, "msg-search-chip-clear")
	x.ConnectClicked(clear)
	chip := gtk.NewBox(gtk.OrientationHorizontal, 0)
	chip.AddCSSClass("msg-search-chip")
	chip.SetHAlign(gtk.AlignStart)
	chip.Append(body)
	chip.Append(x)
	chip.SetVisible(false)
	return chip, text
}

// fieldKey: Down moves from the field to the first result.
func (p *msgSearchPanel) fieldKey(keyval, _ uint, _ gdk.ModifierType) bool {
	if keyval != gdk.KEY_Down || len(p.rows) == 0 {
		return false
	}
	p.rows[0].GrabFocus()
	return true
}

// termChanged runs the search msgSearchDebounce after the last keystroke.
func (p *msgSearchPanel) termChanged() {
	if p.closed {
		return
	}
	p.filters.term = p.field.Text()
	p.clear.SetVisible(p.filters.term != "")
	p.stopDebounce()
	p.debounce = schedulePost(p.h, msgSearchDebounce, func() {
		p.debounce = nil
		p.search()
	})
}

func (p *msgSearchPanel) stopDebounce() {
	if p.debounce != nil {
		p.debounce()
		p.debounce = nil
	}
}

// filtersChanged shows the chips of the current filters and searches at
// once (a picked filter needs no debounce).
func (p *msgSearchPanel) filtersChanged() {
	f := p.filters
	p.senderChip.SetVisible(f.hasSender)
	if f.hasSender {
		p.senderText.SetText(i18n.Tf("From %s", view.SearchSenderLabel(f.sender)))
	}
	dates := view.DateRangeLabel(f.from, f.through)
	p.dateChip.SetVisible(dates != "")
	p.dateText.SetText(dates)
	p.chips.SetVisible(f.hasSender || dates != "")
	setClass(&p.senderBtn.Widget, "active", f.hasSender)
	setClass(&p.dateBtn.Widget, "active", dates != "")
	p.stopDebounce()
	p.search()
}

func (p *msgSearchPanel) clearSender() {
	p.filters.sender, p.filters.hasSender = model.SearchSender{}, false
	p.filtersChanged()
}

func (p *msgSearchPanel) clearDates() {
	p.filters.from, p.filters.through = view.CivilDate{}, view.CivilDate{}
	p.dates.sync()
	p.filtersChanged()
}

// search runs the current query off the main thread; a newer search
// cancels it and its late result is dropped.
func (p *msgSearchPanel) search() {
	if p.closed {
		return
	}
	p.stopSearch()
	p.gen++
	q := p.filters.query(p.chat.ID, time.Local)
	if q.Empty() {
		p.show(searchIdle, nil)
		return
	}
	p.searches++
	p.show(searchBusy, p.hits)
	ctx, cancel := context.WithTimeout(p.ctx, msgSearchTimeout)
	p.running = cancel
	gen, ms, post := p.gen, p.ms, hostPost(p.h)
	known := p.knownNames()
	backend := p.h.Backend()
	cn, _ := backend.(model.ContactNamer)
	gn, _ := backend.(model.GroupNamer)
	gs, _ := backend.(model.GroupService)
	now := p.now()
	go func() {
		msgs, err := ms.SearchMessages(ctx, q)
		var hits []msgSearchHit
		if err == nil {
			hits = buildSearchHits(msgs, q.Term, now, searchNames(ctx, known, gn, gs, cn))
		}
		post(func() { p.searched(gen, hits, err) })
	}()
}

func (p *msgSearchPanel) stopSearch() {
	if p.running != nil {
		p.running()
		p.running = nil
	}
}

// knownNames snapshots the names the chat view and sidebar already know
// (for mentions): sender and contact names, group chat names, and the open
// chat's name. Off-thread lookups cover JIDs missing here.
func (p *msgSearchPanel) knownNames() map[string]string {
	k := p.h.chat.ctl
	out := maps.Clone(k.senderNames)
	if out == nil {
		out = map[string]string{}
	}
	if h := p.h; h != nil && h.sidebar != nil && h.sidebar.list != nil {
		for _, c := range h.sidebar.list.chats {
			if isGroupJID(c.ID) && validMentionName(c.ID, c.Name) {
				out[c.ID] = strings.TrimSpace(c.Name)
			}
		}
	}
	if isGroupJID(p.chat.ID) && validMentionName(p.chat.ID, p.chat.Name) {
		if _, ok := out[p.chat.ID]; !ok {
			out[p.chat.ID] = strings.TrimSpace(p.chat.Name)
		}
	}
	maps.Copy(out, k.contactNames)
	return out
}

func (p *msgSearchPanel) now() time.Time {
	if c := p.h.Context(); c != nil && c.Now != nil {
		return c.Now().Local()
	}
	return time.Now()
}

func (p *msgSearchPanel) searched(gen int, hits []msgSearchHit, err error) {
	if p.closed || gen != p.gen {
		return // superseded by a newer search, or closed
	}
	p.running = nil
	if err != nil {
		if p.ctx.Err() == nil {
			log.Printf("chat %s: search messages: %v", p.chat.ID, err) // no term: errors carry none
		}
		p.show(searchFailed, nil)
		return
	}
	p.show(searchDone, hits)
}

// show puts the search state and hits on screen.
func (p *msgSearchPanel) show(st msgSearchState, hits []msgSearchHit) {
	p.state = st
	if st != searchBusy {
		p.setHits(hits)
	}
	status, footer := msgSearchTexts(st, len(p.hits))
	p.status.SetText(status)
	p.status.SetVisible(status != "")
	p.footer.SetText(footer)
	p.footer.SetVisible(footer != "")
	if st == searchDone || st == searchFailed {
		if a := msgSearchAnnouncement(st, len(p.hits)); a != "" {
			p.announced = a
			msgSearchAnnounce(p.status, a)
		}
	}
}

// setHits replaces the result rows.
func (p *msgSearchPanel) setHits(hits []msgSearchHit) {
	for _, r := range p.rows {
		p.results.Remove(r)
	}
	p.rows = p.rows[:0]
	p.hits = hits
	for _, hit := range hits {
		row := newSearchResultRow(hit)
		p.results.Append(row)
		p.rows = append(p.rows, row)
	}
	p.results.SetVisible(len(hits) > 0)
}

// newSearchResultRow shows when a hit was sent over its snippet (three
// lines at most); screen readers read both.
func newSearchResultRow(hit msgSearchHit) *gtk.ListBoxRow {
	when := gtk.NewLabel(hit.when)
	when.AddCSSClass("msg-search-when")
	when.SetXAlign(0)
	text := gtk.NewLabel(hit.snippet)
	text.AddCSSClass("msg-search-snippet")
	text.SetXAlign(0)
	text.SetWrap(true)
	text.SetWrapMode(pango.WrapWordChar)
	text.SetLines(3)
	text.SetEllipsize(pango.EllipsizeEnd)
	box := gtk.NewBox(gtk.OrientationVertical, 2)
	box.Append(when)
	media := newMediaIcon(16, "msg-search-snippet")
	if media.show(hit.kind) {
		box.Append(mediaLine(media, text))
	} else {
		box.Append(text)
	}
	row := gtk.NewListBoxRow()
	row.AddCSSClass("msg-search-row")
	row.SetChild(box)
	setAccessibleLabel(row, joinNonEmpty(", ", hit.when, hit.snippet))
	return row
}

// rowActivated opens the hit's message in the chat (a window of history
// around it); a side panel covering the chat (narrow window) closes
// first.
func (p *msgSearchPanel) rowActivated(row *gtk.ListBoxRow) {
	i := row.Index()
	if p.closed || i < 0 || i >= len(p.hits) {
		return
	}
	h, chatID, id := p.h, p.chat.ID, p.hits[i].id
	if h.u != nil && h.u.panel.overlaid() {
		h.CloseSidePanel(msgSearchPanelID)
	}
	showWindowOrToast(h, chatID, id)
}

// showWindowOrToast reveals message id of the open chat chatID, in a
// window of history when needed, and toasts "Could not open that message"
// when that fails, unless a newer jump superseded it (as jumpOrToast).
func showWindowOrToast(h *Host, chatID, id string) {
	if h == nil || h.chat == nil || h.chat.ChatID() != chatID {
		return
	}
	h.jumps++
	seq := h.jumps
	h.chat.showWindow(id, func(found bool) {
		if found {
			return
		}
		hostPost(h)(func() {
			if h.jumps == seq && h.chat.ChatID() == chatID {
				h.Toast(i18n.T("Could not open that message"))
			}
		})
	})
}

// close runs once when the side panel closes: work stops, popovers go and
// the hub forgets the panel.
func (p *msgSearchPanel) close() {
	if p.closed {
		return
	}
	p.closed = true
	p.stopDebounce()
	p.stopSearch()
	p.cancel()
	// The Go handlers of the body and the popovers capture the panel, which
	// holds them: break the cycles (gobject_release.go; it skips popovers,
	// hence their contents) once the signal that closed the panel (a
	// result's activation) has returned.
	trees := []gtk.Widgetter{p.root, p.senders.release(), p.dates.release()}
	if hub := msgSearchOf(p.h); hub.panel == p {
		hub.panel = nil
	}
	glib.IdleAdd(func() {
		for _, w := range trees {
			releaseGoHandlers(w)
		}
	})
}

// schedulePost runs f on the main thread after d unless the returned stop
// is called first.
func schedulePost(h *Host, d time.Duration, f func()) (stop func()) {
	post := hostPost(h)
	stopped := false
	t := time.AfterFunc(d, func() {
		post(func() {
			if !stopped {
				f()
			}
		})
	})
	return func() {
		stopped = true
		t.Stop()
	}
}
