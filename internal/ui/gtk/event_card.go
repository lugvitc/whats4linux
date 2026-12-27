package gtkui

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

func registerEventBubble() {
	registerBubblePart(BubblePartSpec{
		ID:          "event",
		Slot:        SlotContent,
		Kinds:       []model.MessageKind{model.KindEvent},
		Caption:     CaptionHidden,
		BubbleClass: "event",
		New:         newEventPart,
	})
	registerEventHandler(model.EventMessageUpdate, "event-refresh", func(h *Host, ev model.Event) {
		if ev.Message == nil || ev.Message.Kind != model.KindEvent {
			return
		}
		if t := eventTabs[h]; t != nil {
			t.loaded = false
			if t.shown {
				t.load()
			}
		}
	})
}

type eventPart struct {
	h        *Host
	root     *gtk.Box
	monthLbl *gtk.Label
	dayLbl   *gtk.Label
	titleLbl *gtk.Label
	timeLbl  *gtk.Label
	locLbl   *gtk.Label
	descLbl  *gtk.Label
	metaLbl  *gtk.Label
	notice   *gtk.Label
	rsvpBtns [3]*gtk.Button
	rsvpRow  *gtk.Box
	editBtn  *gtk.Button
	viewBtn  *gtk.Button
	calBtn   *gtk.Button

	bound  bool
	fromMe bool
	chatID string
	ev     model.CalendarEvent
}

func newEventPart(h *Host) BubblePart {
	p := &eventPart{h: h}
	p.root = gtk.NewBox(gtk.OrientationVertical, 8)
	p.root.AddCSSClass("event-bubble-card")
	p.root.SetSizeRequest(272, -1)

	// Top row: calendar date badge + event summary (matches WhatsApp Web card).
	top := gtk.NewBox(gtk.OrientationHorizontal, 12)
	top.AddCSSClass("event-bubble-header")

	dateBox := gtk.NewBox(gtk.OrientationVertical, 0)
	dateBox.AddCSSClass("event-bubble-date")
	dateBox.SetVAlign(gtk.AlignCenter)
	dateBox.SetHAlign(gtk.AlignCenter)

	p.monthLbl = gtk.NewLabel("")
	p.monthLbl.AddCSSClass("event-bubble-month")
	p.dayLbl = gtk.NewLabel("")
	p.dayLbl.AddCSSClass("event-bubble-day")
	dateBox.Append(p.monthLbl)
	dateBox.Append(p.dayLbl)
	top.Append(dateBox)

	info := gtk.NewBox(gtk.OrientationVertical, 2)
	info.SetHExpand(true)
	info.SetVAlign(gtk.AlignCenter)

	p.titleLbl = gtk.NewLabel("")
	p.titleLbl.AddCSSClass("event-bubble-title")
	p.titleLbl.SetXAlign(0)
	p.titleLbl.SetWrap(true)
	p.titleLbl.SetWrapMode(pango.WrapWordChar)
	info.Append(p.titleLbl)

	p.timeLbl = gtk.NewLabel("")
	p.timeLbl.AddCSSClass("event-bubble-meta")
	p.timeLbl.SetXAlign(0)
	info.Append(p.timeLbl)

	p.locLbl = gtk.NewLabel("")
	p.locLbl.AddCSSClass("event-bubble-meta")
	p.locLbl.SetXAlign(0)
	p.locLbl.SetEllipsize(pango.EllipsizeEnd)
	p.locLbl.SetSingleLineMode(true)
	info.Append(p.locLbl)

	p.metaLbl = gtk.NewLabel("")
	p.metaLbl.AddCSSClass("event-bubble-meta")
	p.metaLbl.SetXAlign(0)
	info.Append(p.metaLbl)

	top.Append(info)
	p.root.Append(top)

	p.notice = gtk.NewLabel("")
	p.notice.AddCSSClass("event-bubble-notice")
	p.notice.SetXAlign(0)
	p.root.Append(p.notice)

	p.descLbl = gtk.NewLabel("")
	p.descLbl.AddCSSClass("event-bubble-desc")
	p.descLbl.SetXAlign(0)
	p.descLbl.SetWrap(true)
	p.descLbl.SetWrapMode(pango.WrapWordChar)
	p.descLbl.SetLines(2)
	p.descLbl.SetEllipsize(pango.EllipsizeEnd)
	p.root.Append(p.descLbl)

	// Interactive RSVP buttons (for events sent by others).
	p.rsvpRow = gtk.NewBox(gtk.OrientationHorizontal, 6)
	p.rsvpRow.AddCSSClass("event-bubble-rsvp-row")
	rsvpOpts := [3]struct {
		label string
		val   model.EventRSVP
	}{
		{i18n.T("Going"), model.EventRSVPGoing},
		{i18n.T("Maybe"), model.EventRSVPMaybe},
		{i18n.T("Can't go"), model.EventRSVPDeclined},
	}
	for i, opt := range rsvpOpts {
		val := opt.val
		btn := gtk.NewButtonWithLabel(opt.label)
		btn.AddCSSClass("event-bubble-rsvp")
		btn.SetHExpand(true)
		btn.ConnectClicked(func() {
			if !p.bound {
				return
			}
			sendEventRSVP(p.h, p.chatID, p.ev.ID, val, func(updated model.CalendarEvent) {
				p.ev = updated
				p.refresh()
			})
		})
		p.rsvpBtns[i] = btn
		p.rsvpRow.Append(btn)
	}
	p.root.Append(p.rsvpRow)

	// Bottom divider + action buttons (matches WhatsApp Web "Edit event").
	sep := gtk.NewSeparator(gtk.OrientationHorizontal)
	sep.AddCSSClass("event-bubble-sep")
	p.root.Append(sep)

	actions := gtk.NewBox(gtk.OrientationHorizontal, 6)
	actions.AddCSSClass("event-bubble-actions")

	p.editBtn = gtk.NewButtonWithLabel(i18n.T("Edit event"))
	p.editBtn.AddCSSClass("event-bubble-action-primary")
	p.editBtn.SetHExpand(true)
	p.editBtn.ConnectClicked(func() {
		if !p.bound || p.h == nil {
			return
		}
		openEditEventDialog(p.h, p.chatID, p.ev)
	})
	actions.Append(p.editBtn)

	p.viewBtn = gtk.NewButtonWithLabel(i18n.T("Details"))
	p.viewBtn.AddCSSClass("event-bubble-action")
	p.viewBtn.SetHExpand(true)
	p.viewBtn.ConnectClicked(func() {
		if !p.bound || p.h == nil {
			return
		}
		openEventDetailFromChat(p.h, p.ev)
	})
	actions.Append(p.viewBtn)

	p.calBtn = gtk.NewButtonWithLabel(i18n.T("Calendar"))
	p.calBtn.AddCSSClass("event-bubble-action")
	p.calBtn.SetHExpand(true)
	p.calBtn.ConnectClicked(func() {
		if !p.bound {
			return
		}
		if err := exportEventICS(p.ev); err != nil {
			log.Printf("export event .ics: %v", err)
		}
	})
	actions.Append(p.calBtn)
	p.root.Append(actions)

	return p
}

func (p *eventPart) Root() gtk.Widgetter { return p.root }

func (p *eventPart) Bind(b BubbleBinding) bool {
	if b.Msg.Event == nil {
		return false
	}
	p.bound = true
	p.fromMe = b.Msg.FromMe
	p.chatID = b.Chat.ID
	p.ev = *b.Msg.Event
	if p.ev.ChatID == "" {
		p.ev.ChatID = b.Chat.ID
	}
	if p.ev.ChatName == "" {
		p.ev.ChatName = b.Chat.Name
	}
	if p.ev.ID == "" {
		p.ev.ID = b.Msg.ID
	}
	p.refresh()
	return true
}

func (p *eventPart) Unbind() {
	p.bound = false
}

func formatEventShortWhen(ev model.CalendarEvent) string {
	if ev.StartAt.IsZero() {
		return ""
	}
	st := ev.StartAt.Local()
	now := time.Now()
	timeStr := view.Clock(st)
	switch {
	case st.Year() == now.Year() && st.YearDay() == now.YearDay():
		return i18n.T("Today") + ", " + timeStr
	case st.Year() == now.Year() && st.YearDay() == now.AddDate(0, 0, 1).YearDay():
		return i18n.T("Tomorrow") + ", " + timeStr
	default:
		return view.Date(st) + ", " + timeStr
	}
}

func (p *eventPart) refresh() {
	ev := p.ev
	if !ev.StartAt.IsZero() {
		st := ev.StartAt.Local()
		p.monthLbl.SetText(st.Month().String()[:3])
		p.dayLbl.SetText(fmt.Sprintf("%d", st.Day()))
		p.timeLbl.SetText(formatEventShortWhen(ev))
		p.timeLbl.SetVisible(true)
	} else {
		p.monthLbl.SetText("—")
		p.dayLbl.SetText("—")
		p.timeLbl.SetVisible(false)
	}
	p.titleLbl.SetText(ev.Title)

	loc := firstNonEmpty(ev.Location, ev.JoinLink)
	p.locLbl.SetText(loc)
	p.locLbl.SetVisible(loc != "")

	p.descLbl.SetText(ev.Description)
	p.descLbl.SetVisible(ev.Description != "")

	ref := ev.StartAt
	if !ev.EndAt.IsZero() {
		ref = ev.EndAt
	}
	ended := !ref.IsZero() && ref.Before(time.Now())
	switch {
	case ev.Canceled:
		p.notice.SetText(i18n.T("This event was canceled"))
		p.notice.SetVisible(true)
	case ended:
		p.notice.SetText(i18n.T("This event has ended"))
		p.notice.SetVisible(true)
	default:
		p.notice.SetVisible(false)
	}

	p.metaLbl.SetText(eventCountsSummary(ev))
	p.metaLbl.SetVisible(p.metaLbl.Text() != "")

	_, canEdit := p.h.Backend().(model.EventEditor)
	p.editBtn.SetVisible(p.fromMe && canEdit && !ev.Canceled)

	_, canRespond := p.h.Backend().(model.EventResponder)
	p.rsvpRow.SetVisible(!p.fromMe && canRespond && !ev.Canceled && !ended)
	rsvpVals := [3]model.EventRSVP{model.EventRSVPGoing, model.EventRSVPMaybe, model.EventRSVPDeclined}
	for i, v := range rsvpVals {
		setClass(&p.rsvpBtns[i].Widget, "active", ev.SelfRSVP == v)
	}
}

func eventCountsSummary(ev model.CalendarEvent) string {
	switch {
	case ev.Going > 0 && ev.Maybe > 0:
		return fmt.Sprintf(i18n.T("%d going · %d maybe"), ev.Going, ev.Maybe)
	case ev.Going > 0:
		return fmt.Sprintf(i18n.T("%d going"), ev.Going)
	case ev.Maybe > 0:
		return fmt.Sprintf(i18n.T("%d maybe"), ev.Maybe)
	case ev.Invited > 0:
		return fmt.Sprintf(i18n.T("%d invited"), ev.Invited)
	default:
		return ""
	}
}

func sendEventRSVP(h *Host, chatID, eventID string, rsvp model.EventRSVP, onDone func(model.CalendarEvent)) {
	if h == nil {
		return
	}
	resp, ok := h.Backend().(model.EventResponder)
	if !ok {
		return
	}
	ctx := h.Context().Ctx
	if ctx == nil {
		ctx = context.Background()
	}
	go func() {
		updated, err := resp.RespondToEvent(ctx, chatID, eventID, rsvp)
		h.Context().Post(func() {
			if err != nil {
				log.Printf("respond to event %s: %v", eventID, err)
				return
			}
			if onDone != nil {
				onDone(updated)
			}
			if t := eventTabs[h]; t != nil {
				t.loaded = false
				if t.shown {
					t.load()
				}
			}
		})
	}()
}

func openEventDetailFromChat(h *Host, ev model.CalendarEvent) {
	if h == nil {
		return
	}
	t := eventTabs[h]
	if t == nil {
		return
	}
	t.selected = ev.ID
	t.showDetail(ev)
}
