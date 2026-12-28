package gtkui

import (
	"context"
	"html"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

type eventDetails struct {
	h          *Host
	id         string
	ev         model.CalendarEvent
	body, list *gtk.Box
	summary    *gtk.Label
	ctx        context.Context
	close      context.CancelFunc
}

func openEventDetailFromChat(h *Host, ev model.CalendarEvent) {
	t := eventTabs[h]
	if t == nil || ev.ID == "" {
		return
	}
	d := newEventDetails(h, ev)
	width := 400
	if w := h.Window(); w != nil {
		width = min(570, max(320, w.Width()*3/10))
	}
	h.OpenSidePanel(SidePanel{ID: d.id, Title: "Event details", Width: width, Body: d.body, OnClose: func() {
		d.close()
		if t.panel == d {
			t.panel = nil
		}
	}})
	t.panel = d
}

func (t *eventsTab) showDetail(ev model.CalendarEvent) {
	if t.page != nil {
		t.page.close()
	}
	d := newEventDetails(t.h, ev)
	t.page = d
	box := gtk.NewBox(gtk.OrientationVertical, 0)
	header := gtk.NewBox(gtk.OrientationHorizontal, 12)
	header.AddCSSClass("event-header")
	header.Append(callsButton(iconSidePanelClose, i18n.T("Close"), "header-button", func() { t.list.UnselectAll(); t.showWelcome() }))
	header.Append(eventLabel(i18n.T("Event details"), "event-header-text"))
	options := headerMenuButton(iconMenu, i18n.T("Event options"), "header-button")
	pop := gtk.NewPopover()
	menu := gtk.NewBox(gtk.OrientationVertical, 2)
	menu.AddCSSClass("menu-popover-box")
	item := func(label string, fn func()) {
		menu.Append(eventAction(label, "menu-item", func() { pop.Popdown(); fn() }))
	}
	item(i18n.T("Open chat"), d.openChat)
	if _, can := t.h.Backend().(model.EventEditor); can && ev.FromMe && !ev.Canceled && !ev.Legacy && !ev.Ended(time.Now()) {
		item(i18n.T("Edit event"), func() { openEditEventDialog(t.h, ev.ChatID, ev) })
	}
	if !ev.Canceled && !ev.StartAt.IsZero() {
		item(i18n.T("Add to calendar"), func() { exportEventICS(t.h, ev) })
	}
	pop.SetChild(menu)
	options.SetPopover(pop)
	header.Append(options)
	box.Append(header)
	box.Append(vScrollable(d.body))
	t.h.ShowContent(ContentPage{ID: eventsTabID, Body: box})
}

func (d *eventDetails) openChat() {
	d.h.CloseSidePanel(d.id)
	d.h.SelectChatWith(model.Chat{ID: d.ev.ChatID, Name: d.ev.ChatName})
}

func newEventDetails(h *Host, ev model.CalendarEvent) *eventDetails {
	ctx, cancel := context.WithCancel(ctxOf(h.Context()))
	d := &eventDetails{h: h, ev: ev, id: "event:" + ev.ChatID + ":" + ev.ID, ctx: ctx, close: cancel}
	body := gtk.NewBox(gtk.OrientationVertical, 0)
	body.AddCSSClass("event-details")
	d.body = body
	main := gtk.NewBox(gtk.OrientationVertical, 7)
	main.AddCSSClass("event-detail-info")
	body.Append(main)
	title := eventLabel(ev.Title, "event-detail-title")
	if ev.Canceled {
		badge := gtk.NewLabel(i18n.T("Event cancelled"))
		badge.SetHAlign(gtk.AlignStart)
		badge.AddCSSClass("event-cancelled")
		main.Append(badge)
		title.SetMarkup("<s>" + html.EscapeString(ev.Title) + "</s>")
	}
	main.Append(title)
	main.Append(eventLabel(i18n.T("Created for:"), "event-muted"))
	chat := ev.ChatName
	if chat == "" {
		chat = ev.ChatID
	}
	if strings.HasSuffix(ev.ChatID, "@g.us") {
		avatar := newRoundGroupAvatar(h, ev.ChatID, chat, 20)
		avatar.root.SetHAlign(gtk.AlignStart)
		avatar.hydrate(newAvatarPool(h.Context(), ctx))
		main.Append(avatar.root)
	}
	goChat := eventAction(chat+"  ›", "event-chat", d.openChat)
	goChat.SetHAlign(gtk.AlignStart)
	if l, ok := goChat.Child().(*gtk.Label); ok {
		l.SetMaxWidthChars(32)
		l.SetWrap(true)
	}
	main.Append(goChat)
	row := gtk.NewBox(gtk.OrientationHorizontal, 14)
	row.AddCSSClass("event-date-info")
	icon := newIcon(railEvents, 21, "event-muted")
	icon.SetVAlign(gtk.AlignStart)
	row.Append(icon)
	dates := gtk.NewBox(gtk.OrientationVertical, 2)
	when := formatEventShortWhen(ev)
	if !ev.EndAt.IsZero() {
		end := ev.EndAt.Local()
		if view.SameDay(ev.StartAt.Local(), end) {
			when += " – " + strings.ToUpper(view.Clock(end))
		} else {
			when += " – " + view.Date(end) + ", " + strings.ToUpper(view.Clock(end))
		}
	}
	dates.Append(eventLabel(when, "event-header-text"))
	add := eventAction(i18n.T("Add to calendar"), "event-link", func() { exportEventICS(h, ev) })
	add.SetHAlign(gtk.AlignStart)
	add.SetSensitive(!ev.Canceled && !ev.StartAt.IsZero())
	dates.Append(add)
	row.Append(dates)
	main.Append(row)
	for _, s := range []string{ev.Location, ev.Description} {
		if s != "" {
			l := eventLabel(s, "event-description")
			l.SetSelectable(true)
			main.Append(l)
		}
	}
	if model.ValidCallLink(ev.JoinLink) && !ev.Canceled {
		main.Append(eventAction(i18n.T("Join call"), "event-link", func() { openLinkFn(ev.JoinLink) }))
	}
	d.summary = eventLabel("", "event-muted")
	d.summary.SetMarginTop(14)
	main.Append(d.summary)
	if !ev.Canceled && !ev.Legacy && !ev.Ended(time.Now()) {
		if _, ok := h.Backend().(model.EventEditor); ev.FromMe && ok {
			edit := eventAction(i18n.T("Edit event"), "event-action", func() { openEditEventDialog(h, ev.ChatID, ev) })
			edit.SetMarginTop(23)
			main.Append(edit)
		} else if _, ok := h.Backend().(model.EventResponder); !ev.FromMe && ok {
			group := gtk.NewBox(gtk.OrientationHorizontal, 6)
			group.SetMarginTop(20)
			for _, choice := range []model.EventRSVP{model.EventRSVPGoing, model.EventRSVPMaybe, model.EventRSVPDeclined} {
				b := eventAction(eventRSVPLabel(choice), "event-response", func() {
					if group.Sensitive() && d.ev.SelfRSVP != choice {
						d.respond(group, choice)
					}
				})
				b.SetHExpand(true)
				setClass(&b.Widget, "active", choice == ev.SelfRSVP)
				group.Append(b)
			}
			main.Append(group)
		}
	}
	d.list = gtk.NewBox(gtk.OrientationVertical, 0)
	body.Append(d.list)
	d.loadGuests()
	return d
}

func (d *eventDetails) respond(group *gtk.Box, r model.EventRSVP) {
	svc, ok := d.h.Backend().(model.EventResponder)
	if !ok {
		return
	}
	group.SetSensitive(false)
	post, ev := d.h.Context().Post, d.ev
	ctx, cancel := context.WithTimeout(ctxOf(d.h.Context()), 30*time.Second)
	go func() {
		defer cancel()
		updated, err := svc.RespondToEvent(ctx, ev.ChatID, ev.ID, r)
		post(func() {
			if d.ctx.Err() != nil {
				return
			}
			group.SetSensitive(true)
			if err != nil {
				d.h.Toast(i18n.T("Couldn’t send response. Please try again."))
				return
			}
			if t := eventTabs[d.h]; t != nil {
				if t.panel == d {
					openEventDetailFromChat(d.h, updated)
				} else if t.page == d {
					t.showDetail(updated)
				}
			}
		})
	}()
}

func (d *eventDetails) loadGuests() {
	svc, ok := d.h.Backend().(model.EventGuests)
	ev := d.ev
	if !ok || ev.Legacy {
		d.renderGuests(nil)
		return
	}
	post := d.h.Context().Post
	ctx, cancel := context.WithTimeout(d.ctx, 15*time.Second)
	go func() {
		defer cancel()
		guests, err := svc.EventGuests(ctx, ev.ChatID, ev.ID)
		post(func() {
			if d.ctx.Err() != nil {
				return
			}
			if err != nil {
				d.summary.SetText(i18n.T("Couldn’t load guests"))
				return
			}
			d.renderGuests(guests)
		})
	}()
}

func (d *eventDetails) renderGuests(guests []model.EventGuest) {
	buckets := map[model.EventRSVP][]model.EventGuest{}
	for _, g := range guests {
		buckets[g.Response] = append(buckets[g.Response], g)
	}
	n := len(guests) - len(buckets[model.EventRSVPNone])
	if len(guests) == 0 {
		n = d.ev.Going + d.ev.Maybe
	}
	d.summary.SetText(i18n.Tf("%d people responded", n))
	if n == 1 {
		d.summary.SetText(i18n.T("1 person responded"))
	}
	for _, k := range []model.EventRSVP{model.EventRSVPGoing, model.EventRSVPMaybe, model.EventRSVPDeclined, model.EventRSVPNone} {
		rows := buckets[k]
		if len(rows) == 0 {
			continue
		}
		header := gtk.NewBox(gtk.OrientationHorizontal, 8)
		header.AddCSSClass("event-guest-heading")
		header.Append(eventLabel(eventRSVPLabel(k), "event-header-text"))
		count := i18n.Tf("%d people", len(rows))
		if len(rows) == 1 {
			count = i18n.T("1 person")
		}
		l := gtk.NewLabel(count)
		l.AddCSSClass("event-muted")
		header.Append(l)
		d.list.Append(header)
		section := gtk.NewBox(gtk.OrientationVertical, 0)
		d.list.Append(section)
		d.addGuestBatch(section, rows)
	}
}

func (d *eventDetails) addGuestBatch(section *gtk.Box, guests []model.EventGuest) {
	// Only create avatars for the visible batch, even in very large groups.
	n := min(32, len(guests))
	for _, g := range guests[:n] {
		row := gtk.NewBox(gtk.OrientationHorizontal, 14)
		row.AddCSSClass("event-guest")
		name := g.Name
		if g.Self {
			name = i18n.T("You")
		} else if name == "" {
			name, _ = d.h.Name(g.JID)
		}
		if name == "" {
			if strings.HasSuffix(g.JID, "@lid") {
				name = i18n.T("Participant")
			} else {
				name, _, _ = strings.Cut(g.JID, "@")
			}
		}
		row.Append(NewAvatar(d.h.Context(), g.JID, name, 40).Root)
		col := gtk.NewBox(gtk.OrientationVertical, 3)
		col.SetVAlign(gtk.AlignCenter)
		col.Append(eventLabel(name, "event-guest-name"))
		if !g.At.IsZero() {
			col.Append(eventLabel(formatEventShortWhen(model.CalendarEvent{StartAt: g.At}), "event-muted"))
		}
		row.Append(col)
		if g.JID == d.ev.HostJID || g.Self && d.ev.FromMe {
			badge := gtk.NewLabel(i18n.T("Event creator"))
			badge.SetVAlign(gtk.AlignStart)
			badge.AddCSSClass("event-host")
			row.Append(badge)
		}
		section.Append(row)
	}
	if n < len(guests) {
		more := gtk.NewButtonWithLabel(i18n.T("Show more"))
		more.AddCSSClass("event-action")
		more.ConnectClicked(func() { section.Remove(more); d.addGuestBatch(section, guests[n:]) })
		section.Append(more)
	}
}
