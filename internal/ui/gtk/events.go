package gtkui

import (
	"context"
	"fmt"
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
	eventsTabID      = "events"
	eventsPrivacyURL = "https://faq.whatsapp.com/1584488466610348?lang=en"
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
			w.ConnectUnrealize(func() { delete(eventTabs, h) })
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
	empty  *gtk.Box
	chips  [3]*gtk.Button
	filter eventsFilter
	query  string

	events   []model.CalendarEvent
	visible  []model.CalendarEvent
	selected string
	shown    bool
	loaded   bool
	loading  bool
}

func newEventsTab(h *Host) SidebarTab {
	t := &eventsTab{
		h:      h,
		root:   gtk.NewBox(gtk.OrientationVertical, 0),
		filter: eventsFilterAll,
	}
	eventTabs[h] = t

	t.root.AddCSSClass("events-tab")

	// Filter chips matching WhatsApp Web: All / Scheduled calls / Not responded.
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
			t.filter = f
			for j, b := range t.chips {
				setClass(&b.Widget, "active", eventsFilter(j) == f)
			}
			t.render()
		})
		t.chips[i] = btn
		chipRow.Append(btn)
	}
	t.root.Append(chipRow)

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
		t.selected = ev.ID
		t.showDetail(ev)
	}
	t.list.ConnectRowActivated(selectRow)
	t.list.ConnectRowSelected(selectRow)

	scroll := gtk.NewScrolledWindow()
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

	desc := i18n.T("Create an event and invite guests on or off WhatsApp.")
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

func (t *eventsTab) Shown() {
	t.shown = true
	if t.selected == "" {
		t.showWelcome()
	}
	if !t.loaded && !t.loading {
		t.load()
	} else {
		t.render()
	}
}

func (t *eventsTab) Hidden() {
	t.shown = false
	if t.h != nil {
		t.h.CloseContent(eventsTabID)
	}
}

func (t *eventsTab) Filter(term string) {
	t.query = strings.ToLower(strings.TrimSpace(term))
	t.render()
}

func (t *eventsTab) reset() {
	t.events = nil
	t.visible = nil
	t.selected = ""
	t.loaded = false
	t.loading = false
	if t.shown {
		t.showWelcome()
		t.render()
	}
}

func (t *eventsTab) load() {
	if t.h == nil || t.h.Context() == nil {
		return
	}
	svc, ok := t.h.Backend().(model.EventsService)
	if !ok {
		t.loaded = true
		t.events = nil
		t.render()
		return
	}
	t.loading = true
	ctx := t.h.Context().Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	go func() {
		evs, err := svc.ListEvents(ctx)
		t.h.Context().Post(func() {
			t.loading = false
			if err != nil {
				if ctx.Err() == nil {
					log.Printf("events: %v", err)
				}
				t.loaded = true
				t.events = nil
				t.render()
				return
			}
			t.loaded = true
			t.events = evs
			t.render()
		})
	}()
}

func (t *eventsTab) render() {
	for c := t.list.FirstChild(); c != nil; c = t.list.FirstChild() {
		t.list.Remove(c)
	}
	now := time.Now()
	upcoming, past := partitionEvents(t.events, t.filter, t.query, now)
	t.visible = append(slices.Clone(upcoming), past...)

	if len(t.visible) == 0 {
		t.list.SetVisible(false)
		t.empty.SetVisible(true)
		return
	}

	t.empty.SetVisible(false)
	t.list.SetVisible(true)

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
			idx++
		}
	}
}

func partitionEvents(evs []model.CalendarEvent, filter eventsFilter, query string, now time.Time) (upcoming, past []model.CalendarEvent) {
	for _, ev := range evs {
		switch filter {
		case eventsFilterScheduledCalls:
			if !ev.IsCall {
				continue
			}
		case eventsFilterNotResponded:
			if ev.SelfRSVP != model.EventRSVPNone {
				continue
			}
		}
		if query != "" {
			hay := strings.ToLower(ev.Title + " " + ev.HostName + " " + ev.ChatName + " " + ev.Location)
			if !strings.Contains(hay, query) {
				continue
			}
		}
		ref := ev.StartAt
		if !ev.EndAt.IsZero() {
			ref = ev.EndAt
		}
		if !ref.IsZero() && ref.Before(now) {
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
		day := gtk.NewLabel(fmt.Sprintf("%d", st.Day()))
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

	if pill := eventRSVPLabel(ev.SelfRSVP); pill != "" {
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

func formatEventDateHeading(ev model.CalendarEvent) string {
	if ev.StartAt.IsZero() {
		return ""
	}
	st := ev.StartAt.Local()
	return fmt.Sprintf("%s, %s", st.Weekday(), view.Date(st))
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

func (t *eventsTab) showWelcome() {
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

func (t *eventsTab) showDetail(ev model.CalendarEvent) {
	if t.h == nil {
		return
	}
	page := gtk.NewBox(gtk.OrientationVertical, 0)
	page.SetHExpand(true)
	page.SetVExpand(true)

	// Top bar: Close + Event details.
	header := gtk.NewBox(gtk.OrientationHorizontal, 12)
	header.AddCSSClass("events-detail-header")
	closeBtn := gtk.NewButton()
	closeBtn.AddCSSClass("header-button")
	closeBtn.SetChild(newIcon(iconSidePanelClose, 22, ""))
	closeBtn.SetTooltipText(i18n.T("Close"))
	setAccessibleLabel(closeBtn, i18n.T("Close"))
	closeBtn.ConnectClicked(func() {
		t.selected = ""
		t.list.UnselectAll()
		t.showWelcome()
	})
	header.Append(closeBtn)

	hdrTitle := gtk.NewLabel(i18n.T("Event details"))
	hdrTitle.AddCSSClass("events-detail-header-title")
	hdrTitle.SetXAlign(0)
	hdrTitle.SetHExpand(true)
	header.Append(hdrTitle)

	// Event options menu button (matches WhatsApp Web header more-vert).
	optBtn := gtk.NewMenuButton()
	optBtn.AddCSSClass("header-button")
	optBtn.SetChild(newIcon(iconDef{24, "M12 20c-.55 0-1.02-.2-1.41-.59-.4-.39-.59-.86-.59-1.41 0-.55.2-1.02.59-1.41.39-.4.86-.59 1.41-.59.55 0 1.02.2 1.41.59.4.39.59.86.59 1.41 0 .55-.2 1.02-.59 1.41-.39.4-.86.59-1.41.59Zm0-6c-.55 0-1.02-.2-1.41-.59-.4-.39-.59-.86-.59-1.41 0-.55.2-1.02.59-1.41.39-.4.86-.59 1.41-.59.55 0 1.02.2 1.41.59.4.39.59.86.59 1.41 0 .55-.2 1.02-.59 1.41-.39.4-.86.59-1.41.59Zm0-6c-.55 0-1.02-.2-1.41-.59-.4-.39-.59-.86-.59-1.41 0-.55.2-1.02.59-1.41.39-.4.86-.59 1.41-.59.55 0 1.02.2 1.41.59.4.39.59.86.59 1.41 0 .55-.2 1.02-.59 1.41-.39.4-.86.59-1.41.59Z"}, 22, ""))
	optBtn.SetTooltipText(i18n.T("Event options"))
	pop := gtk.NewPopover()
	popBox := gtk.NewBox(gtk.OrientationVertical, 2)
	popBox.AddCSSClass("menu-popover-box")
	addOpt := func(label string, fn func()) {
		b := gtk.NewButtonWithLabel(label)
		b.AddCSSClass("menu-item")
		b.ConnectClicked(func() {
			pop.Popdown()
			fn()
		})
		popBox.Append(b)
	}
	if _, canEdit := t.h.Backend().(model.EventEditor); canEdit && ev.HostName == "You" && !ev.Canceled {
		addOpt(i18n.T("Edit event"), func() { openEditEventDialog(t.h, ev.ChatID, ev) })
	}
	if ev.ChatID != "" && t.h.sidebar != nil {
		addOpt(i18n.T("Open chat"), func() { t.h.sidebar.openInPlace(model.Chat{ID: ev.ChatID, Name: ev.ChatName}) })
	}
	addOpt(i18n.T("Add to calendar"), func() {
		if err := exportEventICS(ev); err != nil {
			log.Printf("export event .ics: %v", err)
		}
	})
	pop.SetChild(popBox)
	optBtn.SetPopover(pop)
	header.Append(optBtn)
	page.Append(header)

	// Single-column Event details card with Guest list below main details.
	card := gtk.NewBox(gtk.OrientationVertical, 0)
	card.AddCSSClass("events-detail-card")
	card.SetHAlign(gtk.AlignCenter)
	card.SetVAlign(gtk.AlignStart)
	card.SetSizeRequest(560, -1)

	// 1. Title & host.
	title := gtk.NewLabel(ev.Title)
	title.AddCSSClass("events-detail-title")
	title.SetXAlign(0)
	title.SetWrap(true)
	title.SetWrapMode(pango.WrapWordChar)
	card.Append(title)

	if ev.HostName != "" {
		hostRow := gtk.NewBox(gtk.OrientationHorizontal, 8)
		hostRow.AddCSSClass("events-detail-host")
		hostPrefix := gtk.NewLabel(i18n.T("Hosted by"))
		hostPrefix.AddCSSClass("events-detail-muted")
		hostRow.Append(hostPrefix)
		if ev.HostJID != "" {
			hostRow.Append(NewAvatar(t.h.Context(), ev.HostJID, ev.HostName, 22).Root)
		}
		hostName := gtk.NewLabel(ev.HostName)
		hostName.AddCSSClass("events-detail-host-name")
		hostRow.Append(hostName)
		card.Append(hostRow)
	}

	ref := ev.StartAt
	if !ev.EndAt.IsZero() {
		ref = ev.EndAt
	}
	isEnded := !ref.IsZero() && ref.Before(time.Now())
	if ev.Canceled || isEnded {
		notice := gtk.NewBox(gtk.OrientationHorizontal, 8)
		notice.AddCSSClass("events-notice")
		msg := i18n.T("This event has ended")
		if ev.Canceled {
			msg = i18n.T("This event was canceled")
		}
		nl := gtk.NewLabel(msg)
		nl.AddCSSClass("events-detail-muted")
		notice.Append(nl)
		card.Append(notice)
	}

	// 2. Main details (date/time, location, call link, description).
	meta := gtk.NewBox(gtk.OrientationVertical, 12)
	meta.AddCSSClass("events-detail-meta")

	if d := formatEventDateHeading(ev); d != "" {
		dateRow := gtk.NewBox(gtk.OrientationHorizontal, 12)
		dateIcon := newIcon(railEvents, 20, "info-icon")
		dateIcon.SetVAlign(gtk.AlignStart)
		dateIcon.SetMarginTop(2)
		dateRow.Append(dateIcon)
		dt := gtk.NewBox(gtk.OrientationVertical, 2)
		dl := gtk.NewLabel(d)
		dl.AddCSSClass("info-row-title")
		dl.SetXAlign(0)
		dt.Append(dl)
		if tr := formatEventTimeRange(ev); tr != "" {
			tl := gtk.NewLabel(tr)
			tl.AddCSSClass("events-detail-muted")
			tl.SetXAlign(0)
			dt.Append(tl)
		}
		dateRow.Append(dt)
		meta.Append(dateRow)
	}

	if ev.Location != "" {
		locRow := gtk.NewBox(gtk.OrientationHorizontal, 12)
		locIcon := newIcon(iconDef{24, "M12 2a8 8 0 0 1 8 8c0 5-8 12-8 12S4 15 4 10a8 8 0 0 1 8-8ZM12 7a3 3 0 1 0 0 6 3 3 0 1 0 0-6Z"}, 20, "info-icon")
		locIcon.SetVAlign(gtk.AlignStart)
		locIcon.SetMarginTop(1)
		locRow.Append(locIcon)
		loc := gtk.NewLabel(ev.Location)
		loc.AddCSSClass("info-text")
		loc.SetXAlign(0)
		loc.SetWrap(true)
		loc.SetWrapMode(pango.WrapWordChar)
		locRow.Append(loc)
		meta.Append(locRow)
	}

	if ev.JoinLink != "" {
		linkBtn := gtk.NewButtonWithLabel(ev.JoinLink)
		linkBtn.AddCSSClass("settings-learn-more")
		linkBtn.SetHAlign(gtk.AlignStart)
		linkBtn.ConnectClicked(func() { openLinkFn(ev.JoinLink) })
		meta.Append(linkBtn)
	}

	if ev.Description != "" {
		desc := gtk.NewLabel(ev.Description)
		desc.AddCSSClass("events-detail-desc")
		desc.SetXAlign(0)
		desc.SetWrap(true)
		desc.SetWrapMode(pango.WrapWordChar)
		desc.SetSelectable(true)
		meta.Append(desc)
	}

	card.Append(meta)

	// 3. RSVP selector (when upcoming and not canceled).
	if _, canRespond := t.h.Backend().(model.EventResponder); canRespond && !ev.Canceled && !isEnded {
		rsvpRow := gtk.NewBox(gtk.OrientationHorizontal, 8)
		rsvpRow.AddCSSClass("events-detail-rsvp-row")
		rsvpRow.SetHomogeneous(true)
		rsvpOpts := [3]struct {
			label string
			val   model.EventRSVP
		}{
			{i18n.T("Going"), model.EventRSVPGoing},
			{i18n.T("Maybe"), model.EventRSVPMaybe},
			{i18n.T("Can't go"), model.EventRSVPDeclined},
		}
		for _, opt := range rsvpOpts {
			val := opt.val
			btn := gtk.NewButtonWithLabel(opt.label)
			btn.AddCSSClass("events-detail-rsvp-btn")
			if ev.SelfRSVP == val {
				btn.AddCSSClass("active")
			}
			btn.ConnectClicked(func() {
				sendEventRSVP(t.h, ev.ChatID, ev.ID, val, func(updated model.CalendarEvent) {
					t.showDetail(updated)
				})
			})
			rsvpRow.Append(btn)
		}
		card.Append(rsvpRow)
	}

	// 4. Unified action bar (Open chat, Edit event, Add to calendar).
	actions := gtk.NewBox(gtk.OrientationHorizontal, 8)
	actions.AddCSSClass("events-detail-actions")

	if ev.ChatID != "" && t.h.sidebar != nil {
		openBtn := gtk.NewButtonWithLabel(i18n.T("Open chat"))
		openBtn.AddCSSClass("events-detail-btn-primary")
		openBtn.ConnectClicked(func() {
			t.h.sidebar.openInPlace(model.Chat{ID: ev.ChatID, Name: ev.ChatName})
		})
		actions.Append(openBtn)
	}
	if _, canEdit := t.h.Backend().(model.EventEditor); canEdit && ev.HostName == "You" && !ev.Canceled {
		editBtn := gtk.NewButtonWithLabel(i18n.T("Edit event"))
		editBtn.AddCSSClass("events-detail-btn-secondary")
		editBtn.ConnectClicked(func() {
			openEditEventDialog(t.h, ev.ChatID, ev)
		})
		actions.Append(editBtn)
	}
	calBtn := gtk.NewButtonWithLabel(i18n.T("Add to calendar"))
	calBtn.AddCSSClass("events-detail-btn-secondary")
	calBtn.ConnectClicked(func() {
		if err := exportEventICS(ev); err != nil {
			log.Printf("export event .ics: %v", err)
		}
	})
	actions.Append(calBtn)
	card.Append(actions)

	// 5. Divider + Guest list section directly below main details.
	div := gtk.NewSeparator(gtk.OrientationHorizontal)
	div.AddCSSClass("events-detail-divider")
	card.Append(div)

	guestsSection := gtk.NewBox(gtk.OrientationVertical, 8)
	guestsSection.AddCSSClass("events-detail-guests")

	guestsHead := gtk.NewBox(gtk.OrientationHorizontal, 8)
	gTitle := gtk.NewLabel(i18n.T("Guest list"))
	gTitle.AddCSSClass("events-detail-section-title")
	gTitle.SetXAlign(0)
	gTitle.SetHExpand(true)
	guestsHead.Append(gTitle)

	countText := eventCountsSummary(ev)
	if countText == "" {
		countText = i18n.T("No responses yet")
	}
	gCount := gtk.NewLabel(countText)
	gCount.AddCSSClass("events-detail-muted")
	guestsHead.Append(gCount)
	guestsSection.Append(guestsHead)

	if ev.HostName != "" {
		hostGuest := gtk.NewBox(gtk.OrientationHorizontal, 10)
		hostGuest.AddCSSClass("events-guest-row")
		if ev.HostJID != "" {
			hostGuest.Append(NewAvatar(t.h.Context(), ev.HostJID, ev.HostName, 30).Root)
		}
		hgInfo := gtk.NewBox(gtk.OrientationVertical, 1)
		hgInfo.SetHExpand(true)
		hgName := gtk.NewLabel(ev.HostName)
		hgName.AddCSSClass("info-row-title")
		hgName.SetXAlign(0)
		hgRole := gtk.NewLabel(i18n.T("Host · Going"))
		hgRole.AddCSSClass("events-detail-muted")
		hgRole.SetXAlign(0)
		hgInfo.Append(hgName)
		hgInfo.Append(hgRole)
		hostGuest.Append(hgInfo)
		guestsSection.Append(hostGuest)
	}
	card.Append(guestsSection)

	// 6. Privacy note footer.
	privacyBox := gtk.NewBox(gtk.OrientationHorizontal, 6)
	privacyBox.AddCSSClass("events-detail-privacy")
	priv := gtk.NewLabel(i18n.T("Your name and response will be visible to other guests and WhatsApp."))
	priv.AddCSSClass("events-detail-muted")
	priv.SetXAlign(0)
	priv.SetWrap(true)
	priv.SetHExpand(true)
	privacyBox.Append(priv)
	learnBtn := gtk.NewButtonWithLabel(i18n.T("Learn more"))
	learnBtn.AddCSSClass("settings-learn-more")
	learnBtn.SetVAlign(gtk.AlignCenter)
	learnBtn.ConnectClicked(func() { openLinkFn(eventsPrivacyURL) })
	privacyBox.Append(learnBtn)
	card.Append(privacyBox)

	body := gtk.NewBox(gtk.OrientationVertical, 0)
	body.AddCSSClass("welcome")
	body.SetVExpand(true)
	body.SetHExpand(true)
	body.SetMarginTop(24)
	body.SetMarginBottom(28)
	body.Append(card)
	page.Append(vScrollable(body))

	t.h.ShowContent(ContentPage{ID: eventsTabID, Body: page})
}
