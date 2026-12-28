package gtkui

import (
	"context"
	"log"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

const (
	eventsTabID = "events"
)

type eventsFilter int

const (
	eventsFilterAll eventsFilter = iota
	eventsFilterScheduledCalls
	eventsFilterNotResponded
)

func init() { registerEvents() }

func registerEvents() {
	registerSidebarTab(SidebarTabSpec{
		ID:                eventsTabID,
		Label:             "Events",
		Order:             40,
		SearchPlaceholder: "Search events",
		New:               newEventsTab,
	})
	registerEventHandler(model.EventLoggedOut, "events", func(h *Host, _ model.Event) {
		if t := eventTabs[h]; t != nil {
			t.reset()
		}
	})
	registerStartup("events", func(h *Host) {
		if w := h.Window(); w != nil {
			w.ConnectUnrealize(func() {
				if t := eventTabs[h]; t != nil {
					t.stop()
					if t.panel != nil {
						t.panel.close()
					}
				}
				delete(eventTabs, h)
			})
		}
	})
	registerEventAttach()
	registerEventBubble()
}

var eventTabs = map[*Host]*eventsTab{}

type eventsTab struct {
	h      *Host
	root   *gtk.Box
	list   *gtk.ListBox
	scroll *gtk.ScrolledWindow
	empty  *gtk.Box
	chips  [3]*gtk.Button
	filter eventsFilter
	query  string

	events         []model.CalendarEvent
	visible        []model.CalendarEvent
	selected       string
	shown          bool
	loading, dirty bool
	cancel         context.CancelFunc
	page, panel    *eventDetails
	limit          int
	epoch          int
}

func newEventsTab(h *Host) SidebarTab {
	t := &eventsTab{
		h:      h,
		root:   gtk.NewBox(gtk.OrientationVertical, 0),
		filter: eventsFilterAll,
	}
	eventTabs[h] = t

	t.root.AddCSSClass("events-tab")

	// Keep all filters accessible at narrow widths.
	chipRow := gtk.NewBox(gtk.OrientationHorizontal, 6)
	chipRow.AddCSSClass("events-filters")
	labels := [3]string{i18n.T("All"), i18n.T("Scheduled calls"), i18n.T("Not responded")}
	for i, lbl := range labels {
		f := eventsFilter(i)
		btn := gtk.NewButtonWithLabel(lbl)
		btn.AddCSSClass("folder-chip")
		if f == t.filter {
			btn.AddCSSClass("active")
		}
		btn.ConnectClicked(func() {
			if t.filter == f {
				return
			}
			t.limit = 60
			t.filter = f
			for j, b := range t.chips {
				setClass(&b.Widget, "active", eventsFilter(j) == f)
			}
			t.render()
		})
		t.chips[i] = btn
		chipRow.Append(btn)
	}
	chips := gtk.NewScrolledWindow()
	chips.SetPolicy(gtk.PolicyAutomatic, gtk.PolicyNever)
	chips.SetChild(chipRow)
	chips.SetPropagateNaturalHeight(true)
	t.root.Append(chips)

	t.list = gtk.NewListBox()
	t.list.AddCSSClass("events-list")
	t.list.SetSelectionMode(gtk.SelectionSingle)
	t.list.SetActivateOnSingleClick(true)
	selectRow := func(row *gtk.ListBoxRow) {
		if row == nil {
			return
		}
		idx, err := strconv.Atoi(row.Name())
		if err != nil || idx < 0 || idx >= len(t.visible) {
			return
		}
		ev := t.visible[idx]
		t.selected = eventKey(ev)
		t.showDetail(ev)
	}
	t.list.ConnectRowActivated(selectRow)

	scroll := gtk.NewScrolledWindow()
	t.scroll = scroll
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetVExpand(true)
	scroll.SetChild(t.list)
	t.root.Append(scroll)

	t.empty = newEventsEmptyCard(h)
	t.empty.SetVisible(false)
	t.root.Append(t.empty)

	return t
}

func newEventsEmptyCard(h *Host) *gtk.Box {
	wrap := gtk.NewBox(gtk.OrientationVertical, 8)
	wrap.AddCSSClass("events-empty-card")
	wrap.SetHAlign(gtk.AlignFill)
	wrap.SetVAlign(gtk.AlignStart)

	title := gtk.NewLabel(i18n.T("No upcoming events"))
	title.AddCSSClass("events-card-title")
	title.SetXAlign(0)
	wrap.Append(title)

	desc := i18n.T("Use the attachment menu in a chat to create an event.")
	if h != nil {
		if _, ok := h.Backend().(model.EventsService); !ok {
			desc = i18n.T("WhatsApp events aren't synced on this backend yet. Events shared in your chats will appear here once supported.")
		}
	}
	sub := gtk.NewLabel(desc)
	sub.AddCSSClass("chat-preview")
	sub.SetXAlign(0)
	sub.SetWrap(true)
	wrap.Append(sub)

	return wrap
}

func (t *eventsTab) Root() gtk.Widgetter { return t.root }

func eventKey(ev model.CalendarEvent) string { return ev.ChatID + "\x00" + ev.ID }

func (t *eventsTab) Shown() {
	t.shown = true
	t.showWelcome()
	t.limit = 60
	t.load()
}
func (t *eventsTab) stop() {
	t.epoch++
	if t.cancel != nil {
		t.cancel()
		t.cancel = nil
	}
	if t.page != nil {
		t.page.close()
		t.page = nil
	}
	t.loading, t.dirty = false, false
	t.selected = ""
}
func (t *eventsTab) Hidden() {
	t.shown = false
	t.stop()
	t.h.CloseContent(eventsTabID)
	t.events, t.visible = nil, nil
	t.list.RemoveAll()
}
func (t *eventsTab) Filter(term string) {
	term = strings.ToLower(strings.TrimSpace(term))
	if t.query == term {
		return
	}
	t.query = term
	t.limit = 60
	if t.shown {
		t.render()
	}
}
func (t *eventsTab) reset() {
	t.stop()
	if t.panel != nil {
		t.panel.close()
		t.panel = nil
	}
	t.events, t.visible = nil, nil
	t.list.RemoveAll()
	t.filter, t.query = eventsFilterAll, ""
	for i, b := range t.chips {
		setClass(&b.Widget, "active", i == 0)
	}
	if t.shown {
		t.showWelcome()
		t.render()
	}
}

func (t *eventsTab) load() {
	if !t.shown {
		return
	}
	if t.loading {
		t.dirty = true
		return
	}
	svc, ok := t.h.Backend().(model.EventsService)
	if !ok {
		t.render()
		return
	}
	t.loading = true
	c := t.h.Context()
	ctx, cancel := context.WithTimeout(ctxOf(c), 30*time.Second)
	t.cancel = cancel
	epoch, post := t.epoch, c.Post
	go func() {
		defer cancel()
		evs, err := svc.ListEvents(ctx)
		post(func() {
			if epoch != t.epoch || !t.shown {
				return
			}
			t.loading = false
			if t.dirty {
				t.dirty = false
				defer t.load()
			}
			if err != nil {
				log.Printf("events: %v", err)
				t.h.Toast(i18n.T("Couldn’t load events"))
				return
			}
			if !slices.Equal(t.events, evs) || len(evs) == 0 {
				t.events = evs
				t.render()
			}
			if t.selected != "" {
				for _, ev := range evs {
					if eventKey(ev) == t.selected {
						if t.page == nil || t.page.ev != ev {
							t.showDetail(ev)
						}
						return
					}
				}
				t.showWelcome()
			}
		})
	}()
}

func (t *eventsTab) render() {
	t.list.RemoveAll()
	now := time.Now()
	upcoming, past := partitionEvents(t.events, t.filter, t.query, now)
	t.visible = append(upcoming, past...)
	limit := max(t.limit, 60)
	upcoming = upcoming[:min(limit, len(upcoming))]
	past = past[:min(len(past), limit-len(upcoming))]

	if len(t.visible) == 0 {
		t.scroll.SetVisible(false)
		t.empty.SetVisible(true)
		return
	}

	t.empty.SetVisible(false)
	t.scroll.SetVisible(true)

	idx := 0
	var lastDay string
	if len(upcoming) == 0 && t.filter == eventsFilterAll && t.query == "" {
		hdr := gtk.NewListBoxRow()
		hdr.SetSelectable(false)
		hdr.SetActivatable(false)
		hdr.SetChild(newEventsEmptyCard(t.h))
		t.list.Append(hdr)
	}
	for _, ev := range upcoming {
		dayKey := view.Date(ev.StartAt.Local())
		showDate := dayKey != lastDay
		lastDay = dayKey
		row := newEventCardRow(ev, showDate, false)
		row.SetName(strconv.Itoa(idx))
		row.SetSelectable(true)
		row.SetActivatable(true)
		t.list.Append(row)
		if eventKey(ev) == t.selected {
			t.list.SelectRow(row)
		}
		idx++
	}
	if len(past) > 0 {
		secRow := gtk.NewListBoxRow()
		secRow.SetSelectable(false)
		secRow.SetActivatable(false)
		secLbl := gtk.NewLabel(i18n.T("Past events"))
		secLbl.AddCSSClass("events-section-heading")
		secLbl.SetXAlign(0)
		secRow.SetChild(secLbl)
		t.list.Append(secRow)

		lastDay = ""
		for _, ev := range past {
			dayKey := view.Date(ev.StartAt.Local())
			showDate := dayKey != lastDay
			lastDay = dayKey
			row := newEventCardRow(ev, showDate, true)
			row.SetName(strconv.Itoa(idx))
			row.SetSelectable(true)
			row.SetActivatable(true)
			t.list.Append(row)
			if eventKey(ev) == t.selected {
				t.list.SelectRow(row)
			}
			idx++
		}
	}
	if len(t.visible) > limit {
		row := gtk.NewListBoxRow()
		row.SetSelectable(false)
		row.SetActivatable(false)
		more := gtk.NewButtonWithLabel(i18n.T("Show more"))
		more.AddCSSClass("event-action")
		more.ConnectClicked(func() { t.limit = limit + 60; t.render() })
		row.SetChild(more)
		t.list.Append(row)
	}
}

func partitionEvents(evs []model.CalendarEvent, filter eventsFilter, query string, now time.Time) (upcoming, past []model.CalendarEvent) {
	for _, ev := range evs {
		switch filter {
		case eventsFilterScheduledCalls:
			if !ev.IsCall && !model.ValidCallLink(ev.JoinLink) {
				continue
			}
		case eventsFilterNotResponded:
			if ev.SelfRSVP != model.EventRSVPNone || ev.FromMe || ev.Canceled || ev.Ended(now) || ev.Unavailable || ev.Legacy {
				continue
			}
		}
		if query != "" {
			hay := strings.ToLower(ev.Title + " " + ev.HostName + " " + ev.ChatName + " " + ev.Location)
			if !strings.Contains(hay, query) {
				continue
			}
		}
		if ev.Canceled || ev.Ended(now) {
			past = append(past, ev)
		} else {
			upcoming = append(upcoming, ev)
		}
	}
	slices.SortStableFunc(upcoming, func(a, b model.CalendarEvent) int {
		return a.StartAt.Compare(b.StartAt)
	})
	slices.SortStableFunc(past, func(a, b model.CalendarEvent) int {
		return b.StartAt.Compare(a.StartAt)
	})
	return upcoming, past
}

func newEventCardRow(ev model.CalendarEvent, showDate, isPast bool) *gtk.ListBoxRow {
	row := gtk.NewListBoxRow()
	row.AddCSSClass("events-row")

	outer := gtk.NewBox(gtk.OrientationHorizontal, 10)
	outer.AddCSSClass("events-row-body")

	// Left date gutter (Month + Day on the first row of each day).
	dateCol := gtk.NewBox(gtk.OrientationVertical, 0)
	dateCol.AddCSSClass("events-date-gutter")
	dateCol.SetSizeRequest(38, -1)
	dateCol.SetVAlign(gtk.AlignStart)
	if showDate && !ev.StartAt.IsZero() {
		st := ev.StartAt.Local()
		month := gtk.NewLabel(st.Month().String()[:3])
		month.AddCSSClass("events-date-month")
		if isPast {
			month.AddCSSClass("past")
		}
		day := gtk.NewLabel(strconv.Itoa(st.Day()))
		day.AddCSSClass("events-date-day")
		if isPast {
			day.AddCSSClass("past")
		}
		dateCol.Append(month)
		dateCol.Append(day)
	}
	outer.Append(dateCol)

	// Event card.
	card := gtk.NewBox(gtk.OrientationVertical, 3)
	card.AddCSSClass("events-card")
	if isPast {
		card.AddCSSClass("past")
	}
	card.SetHExpand(true)

	topRow := gtk.NewBox(gtk.OrientationHorizontal, 8)
	title := gtk.NewLabel(ev.Title)
	title.AddCSSClass("events-card-title")
	title.SetXAlign(0)
	title.SetHExpand(true)
	title.SetSingleLineMode(true)
	title.SetEllipsize(pango.EllipsizeEnd)
	topRow.Append(title)

	pill := eventRSVPLabel(ev.SelfRSVP)
	if ev.PrimaryOnly() && ev.SelfRSVP == model.EventRSVPNone {
		pill = ""
	}
	if ev.Unavailable {
		pill = i18n.T("Event unavailable")
	}
	if ev.Canceled {
		pill = i18n.T("Event cancelled")
	}
	if pill != "" {
		badge := gtk.NewLabel(pill)
		badge.AddCSSClass("events-rsvp-pill")
		badge.SetVAlign(gtk.AlignCenter)
		topRow.Append(badge)
	}
	card.Append(topRow)

	host := ev.HostName
	if host == "" {
		host = ev.ChatName
	}
	if host != "" {
		hLbl := gtk.NewLabel(host)
		hLbl.AddCSSClass("chat-preview")
		hLbl.SetXAlign(0)
		hLbl.SetSingleLineMode(true)
		hLbl.SetEllipsize(pango.EllipsizeEnd)
		card.Append(hLbl)
	}

	if when := formatEventTimeRange(ev); when != "" {
		tLbl := gtk.NewLabel(when)
		tLbl.AddCSSClass("chat-preview")
		tLbl.SetXAlign(0)
		tLbl.SetSingleLineMode(true)
		card.Append(tLbl)
	}

	if loc := firstNonEmpty(ev.Location, ev.JoinLink); loc != "" {
		lLbl := gtk.NewLabel(loc)
		lLbl.AddCSSClass("chat-preview")
		lLbl.SetXAlign(0)
		lLbl.SetSingleLineMode(true)
		lLbl.SetEllipsize(pango.EllipsizeEnd)
		card.Append(lLbl)
	}

	outer.Append(card)
	row.SetChild(outer)
	return row
}

func eventRSVPLabel(r model.EventRSVP) string {
	switch r {
	case model.EventRSVPGoing:
		return i18n.T("Going")
	case model.EventRSVPMaybe:
		return i18n.T("Maybe")
	case model.EventRSVPDeclined:
		return i18n.T("Can't go")
	default:
		return i18n.T("Not responded")
	}
}

func formatEventTimeRange(ev model.CalendarEvent) string {
	if ev.StartAt.IsZero() {
		return ""
	}
	start := view.Clock(ev.StartAt.Local())
	if ev.EndAt.IsZero() {
		return start
	}
	return start + " – " + view.Clock(ev.EndAt.Local())
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

func (t *eventsTab) showWelcome() {
	if t.page != nil {
		t.page.close()
		t.page = nil
	}
	t.selected = ""
	if t.h == nil {
		return
	}
	icon := newIcon(railEvents, 88, "communities-welcome-icon")
	icon.SetMarginBottom(24)

	title := gtk.NewLabel(i18n.T("Events"))
	title.AddCSSClass("welcome-title")

	desc := i18n.T("Select an event from the list to view details, guests, and links.")
	if _, ok := t.h.Backend().(model.EventsService); !ok {
		desc = i18n.T("WhatsApp events aren't synced on this backend yet. Events shared in your chats will appear here once supported.")
	}
	text := gtk.NewLabel(desc)
	text.AddCSSClass("welcome-text")
	text.SetJustify(gtk.JustifyCenter)
	text.SetWrap(true)
	text.SetMaxWidthChars(56)

	inner := gtk.NewBox(gtk.OrientationVertical, 0)
	inner.SetVAlign(gtk.AlignCenter)
	inner.SetHAlign(gtk.AlignCenter)
	inner.SetVExpand(true)
	inner.Append(icon)
	inner.Append(title)
	inner.Append(text)

	outer := gtk.NewBox(gtk.OrientationVertical, 0)
	outer.AddCSSClass("welcome")
	outer.AddCSSClass("events-welcome")
	outer.SetHExpand(true)
	outer.SetVExpand(true)
	outer.Append(inner)

	t.h.ShowContent(ContentPage{ID: eventsTabID, Body: vScrollable(outer)})
}
