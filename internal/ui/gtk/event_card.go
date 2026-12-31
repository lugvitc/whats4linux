package gtkui

import (
	"slices"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"
	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

func registerEventBubble() {
	registerBubblePart(BubblePartSpec{ID: "event", Slot: SlotContent, Kinds: []model.MessageKind{model.KindEvent}, Caption: CaptionHidden, BubbleClass: "event", New: newEventPart})
	for _, kind := range []model.EventType{model.EventNewMessage, model.EventMessageUpdate, model.EventMessageRemoved, model.EventMessageDeleted, model.EventChatListRefresh, model.EventMessageStatus} {
		registerEventHandler(kind, "event-refresh", refreshEvents)
	}
}

func refreshEvents(h *Host, e model.Event) {
	t := eventTabs[h]
	if t == nil {
		return
	}
	removed := e.Type == model.EventMessageRemoved || e.Type == model.EventMessageDeleted
	if d := t.panel; d != nil && d.ev.ChatID == e.ChatID {
		if removed && slices.Contains(e.MessageIDs, d.ev.ID) {
			h.CloseSidePanel(d.id)
		} else if m := e.Message; m != nil && m.ID == d.ev.ID && m.Event != nil {
			ev := *m.Event
			ev.ChatName = d.ev.ChatName
			if d.ev != ev {
				openEventDetailFromChat(h, ev)
			}
		}
	}
	if !t.shown {
		return
	}
	if e.Type == model.EventChatListRefresh || removed || e.Message != nil && e.Message.Kind == model.KindEvent {
		t.load()
		return
	}
	if e.Type == model.EventMessageStatus {
		for _, id := range e.MessageIDs {
			if m, ok := h.Message(e.ChatID, id); ok && m.Kind == model.KindEvent {
				t.load()
				return
			}
		}
	}
}

type eventPart struct {
	h                         *Host
	root, meta, counts, frame *gtk.Box
	title, when, going        *gtk.Label
	action, summary           *gtk.Button
	cover                     *gtk.Overlay
	pic                       *gtk.Picture
	stop                      func()
	ev                        model.CalendarEvent
}

func eventLabel(s, class string) *gtk.Label {
	l := gtk.NewLabel(s)
	l.SetXAlign(0)
	l.AddCSSClass(class)
	l.SetWrap(true)
	l.SetWrapMode(pango.WrapWordChar)
	l.SetMaxWidthChars(1)
	l.SetHExpand(true)
	return l
}
func eventAction(label, class string, fn func()) *gtk.Button {
	b := gtk.NewButtonWithLabel(label)
	b.AddCSSClass(class)
	b.SetCursorFromName("pointer")
	b.ConnectClicked(fn)
	return b
}

func newEventPart(h *Host) BubblePart {
	p := &eventPart{h: h, root: gtk.NewBox(gtk.OrientationVertical, 0)}
	p.root.AddCSSClass("event-bubble")
	frame := gtk.NewBox(gtk.OrientationVertical, 0)
	p.frame = frame
	box := gtk.NewBox(gtk.OrientationVertical, 0)
	box.AddCSSClass("event-content")
	frame.Append(box)
	top := gtk.NewBox(gtk.OrientationHorizontal, 8)
	calendar := iconSearchCalendar
	calendar.d += "M6 12h2v2H6zM11 12h2v2h-2zM16 12h2v2h-2zM6 16h2v2H6zM11 16h2v2h-2zM16 16h2v2h-2z"
	icon := newIcon(calendar, 22, "event-icon")
	badge := gtk.NewBox(gtk.OrientationHorizontal, 0)
	badge.SetVAlign(gtk.AlignStart)
	badge.AddCSSClass("event-badge")
	badge.Append(icon)
	top.Append(badge)
	col := gtk.NewBox(gtk.OrientationVertical, 4)
	p.title = eventLabel("", "event-title")
	p.title.SetLines(3)
	p.title.SetEllipsize(pango.EllipsizeEnd)
	p.when = eventLabel("", "event-when")
	col.Append(p.title)
	col.Append(p.when)
	p.counts = gtk.NewBox(gtk.OrientationHorizontal, 5)
	guest := newIcon(iconSearchPerson, 12, "event-icon")
	guest.AddCSSClass("event-going-icon")
	p.counts.Append(guest)
	p.going = eventLabel("", "event-when")
	p.counts.Append(p.going)
	col.Append(p.counts)
	top.Append(col)
	box.Append(top)
	p.meta = gtk.NewBox(gtk.OrientationHorizontal, 0)
	p.meta.SetHAlign(gtk.AlignEnd)
	box.Append(p.meta)
	show := func() {
		if p.ev.ID != "" {
			openEventDetailFromChat(h, p.ev)
		}
	}
	body := gtk.NewButton()
	body.AddCSSClass("event-summary")
	p.summary = body
	body.SetOverflow(gtk.OverflowHidden)
	body.SetChild(frame)
	body.SetCursorFromName("pointer")
	setAccessibleLabel(body, i18n.T("Event details"))
	body.ConnectClicked(show)
	p.root.Append(body)
	p.action = eventAction("", "event-action", func() {
		if p.ev.ID == "" {
			return
		}
		if p.editable() {
			openEditEventDialog(p.h, p.ev.ChatID, p.ev)
		} else {
			show()
		}
	})
	p.root.Append(p.action)
	return p
}
func (p *eventPart) Root() gtk.Widgetter { return p.root }
func (p *eventPart) Unbind() {
	p.ev = model.CalendarEvent{}
	if p.stop != nil {
		p.stop()
		p.stop = nil
		p.pic.SetPaintable(nil)
		p.cover.SetVisible(false)
	}
}

func (p *eventPart) loadCover() {
	if p.cover == nil {
		area := gtk.NewBox(gtk.OrientationVertical, 0)
		area.SetSizeRequest(-1, 186)
		p.pic = gtk.NewPicture()
		p.pic.AddCSSClass("event-cover")
		p.pic.SetCanShrink(true)
		p.pic.SetContentFit(gtk.ContentFitCover)
		p.pic.SetAlternativeText("")
		p.cover = gtk.NewOverlay()
		p.cover.SetChild(area)
		p.cover.AddOverlay(p.pic)
		p.cover.SetMeasureOverlay(p.pic, false)
		p.cover.SetOverflow(gtk.OverflowHidden)
		p.frame.Prepend(p.cover)
	}
	p.cover.SetVisible(true)
	path := p.ev.CoverPath
	req := imageRequest{ChatID: p.ev.ChatID, Path: path, W: view.MediaMaxW, H: 186, Scale: max(1, p.pic.ScaleFactor()), Fit: fitCover}
	p.stop = mediaLoaderFor(p.h).Load(req, func(t cachedTexture, err error) {
		if p.ev.CoverPath != path {
			return
		}
		if err != nil || t.Tex == nil {
			p.cover.SetVisible(false)
			return
		}
		p.pic.SetPaintable(texPaintable(t.Tex))
	})
}
func (p *eventPart) editable() bool {
	_, ok := p.h.Backend().(model.EventEditor)
	return ok && p.ev.FromMe && !p.ev.Canceled && !p.ev.PrimaryOnly() && !p.ev.Ended(time.Now())
}
func (p *eventPart) sameBinding(prev, next BubbleBinding) bool {
	// Status IS compared: Bind derives the action's sensitivity from it
	// (sent vs pending), so a status-only update must rebind even when
	// the event pointer is unchanged. The cover reload on Unbind is
	// acceptable versus leaving the action stale.
	return prev.Host == next.Host &&
		prev.Chat.ID == next.Chat.ID &&
		prev.Chat.Name == next.Chat.Name &&
		prev.Msg.ID == next.Msg.ID &&
		prev.Msg.ChatID == next.Msg.ChatID &&
		prev.Msg.FromMe == next.Msg.FromMe &&
		prev.Msg.Status == next.Msg.Status &&
		prev.Msg.Kind == next.Msg.Kind &&
		prev.Msg.Deleted == next.Msg.Deleted &&
		prev.Msg.Event != nil && prev.Msg.Event == next.Msg.Event
}

func (p *eventPart) Bind(b BubbleBinding) bool {
	m := b.Msg
	if m.Event == nil || m.Deleted {
		p.Unbind()
		return false
	}
	p.Unbind()
	p.ev = *m.Event
	setClass(&p.root.Widget, "event-invite", p.ev.PrimaryOnly())
	if p.ev.CoverPath != "" && !p.ev.Unavailable {
		p.loadCover()
	}
	p.ev.ID, p.ev.ChatID, p.ev.FromMe = m.ID, m.ChatID, m.FromMe
	p.ev.ChatName = firstNonEmpty(b.Chat.Name, p.ev.ChatName)
	p.title.SetText(p.ev.Title)
	p.when.SetText(formatEventShortWhen(p.ev))
	p.going.SetText(i18n.Tf("%d going", p.ev.Going))
	p.counts.SetVisible(!p.ev.PrimaryOnly() && p.ev.Going > 0 && (p.ev.FromMe || p.ev.Going > 1 || p.ev.SelfRSVP == model.EventRSVPGoing))
	label := i18n.T("View event")
	if p.ev.Canceled {
		label = i18n.T("Event cancelled")
	} else if p.ev.Unavailable {
		label = i18n.T("Event unavailable")
	} else if p.editable() {
		label = i18n.T("Edit event")
	}
	p.action.SetLabel(label)
	sent := !m.FromMe || m.Status >= model.StatusSent && m.Status <= model.StatusPlayed
	p.action.SetSensitive(!p.ev.Canceled && !p.ev.Unavailable && sent)
	p.summary.SetSensitive(sent && !p.ev.Unavailable)
	setClass(&p.root.Widget, "cancelled", p.ev.Canceled || p.ev.Unavailable)
	return true
}

func formatEventShortWhen(ev model.CalendarEvent) string {
	if ev.StartAt.IsZero() {
		return i18n.T("Date unavailable")
	}
	start := ev.StartAt.Local()
	today := time.Now()
	day := view.Date(start)
	switch view.DateOf(start) {
	case view.DateOf(today):
		day = i18n.T("Today")
	case view.DateOf(today.AddDate(0, 0, 1)):
		day = i18n.T("Tomorrow")
	}
	when := day + ", " + strings.ToUpper(view.Clock(start))
	if !ev.EndAt.After(start) {
		return when
	}
	end := ev.EndAt.Local()
	when += " - "
	if !view.SameDay(start, end) {
		if view.SameDay(end, today.AddDate(0, 0, 1)) {
			when += i18n.T("tomorrow")
		} else {
			when += view.Date(end)
		}
		when += ", "
	}
	return when + strings.ToUpper(view.Clock(end))
}
