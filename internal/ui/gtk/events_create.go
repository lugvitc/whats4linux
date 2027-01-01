package gtkui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

var eventPlaceIcon = iconDef{24, "M12 2a8 8 0 0 0-8 8c0 5.8 8 12 8 12s8-6.2 8-12a8 8 0 0 0-8-8Zm0 2a6 6 0 0 1 6 6c0 3.1-3.5 7-6 9.3C9.5 17 6 13.1 6 10a6 6 0 0 1 6-6Zm0 3a3 3 0 1 0 0 6a3 3 0 1 0 0-6Z"}

func registerEventAttach() {
	registerAttachMenuItem(AttachMenuItem{
		ID: "event", Label: "Event", Icon: railEvents.d, Order: 35,
		Visible: func(h *Host, id string) bool {
			if h == nil || id == "" {
				return false
			}
			_, ok := h.Backend().(model.EventSender)
			chat := pollChatFor(h, id)
			return ok && (chat.Kind == model.ChatGroup || chat.Kind == model.ChatDirect)
		},
		Activate: openCreateEventDialog,
	})
}

func openCreateEventDialog(h *Host, id string) { openEventDialog(h, id, nil) }
func openEditEventDialog(h *Host, id string, ev model.CalendarEvent) {
	if !ev.FromMe || ev.Canceled || ev.PrimaryOnly() || ev.Ended(time.Now()) {
		return
	}
	openEventDialog(h, id, &ev)
}

func defaultEventStart(now time.Time) time.Time {
	t := now.AddDate(0, 0, 1)
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour()+1, 0, 0, 0, t.Location())
}

type eventDateTime struct {
	box   *gtk.Box
	date  *gtk.Label
	day   time.Time
	clock *gtk.Entry
	cal   *gtk.Calendar
}

func eventPicker(icon iconDef, label string, content gtk.Widgetter) *gtk.MenuButton {
	menu := gtk.NewMenuButton()
	menu.AddCSSClass("event-picker")
	menu.SetChild(newIcon(icon, 19, "event-muted"))
	menu.SetTooltipText(label)
	setAccessibleLabel(menu, label)
	pop := gtk.NewPopover()
	pop.SetChild(content)
	pop.SetHasArrow(false)
	menu.SetPopover(pop)
	guardMenuButton(menu)
	return menu
}

// eventInputDate spells out the month: in a field to fill in, day and month
// must not be mixed up.
func eventInputDate(t time.Time) string {
	return i18n.Tf("%[1]d %[2]s %[3]d", t.Day(), view.MonthName(t.Month()), t.Year())
}

func (d *eventDateTime) set(t time.Time) {
	d.day = t.Local()
	d.date.SetText(eventInputDate(d.day))
	d.clock.SetText(strings.ToUpper(view.Clock(d.day)))
	d.cal.SelectDay(glib.NewDateTimeLocal(d.day.Year(), int(d.day.Month()), d.day.Day(), 12, 0, 0))
}
func (d *eventDateTime) read() (time.Time, bool) {
	s := strings.ToUpper(strings.TrimSpace(d.clock.Text()))
	for _, layout := range []string{"3:04 PM", "3:04PM", "15:04"} {
		t, err := time.Parse(layout, s)
		if err != nil {
			continue
		}
		at := time.Date(d.day.Year(), d.day.Month(), d.day.Day(), t.Hour(), t.Minute(), 0, 0, d.day.Location())
		return at, at.Hour() == t.Hour() && at.Minute() == t.Minute()
	}
	return time.Time{}, false
}

func newEventDateTime(label string, value time.Time, changed func()) *eventDateTime {
	d := &eventDateTime{box: gtk.NewBox(gtk.OrientationVertical, 0), date: gtk.NewLabel(""), clock: gtk.NewEntry(), cal: gtk.NewCalendar()}
	d.box.Append(eventLabel(label, "event-muted"))
	pair := gtk.NewBox(gtk.OrientationHorizontal, 16)
	pair.SetHomogeneous(true)
	d.box.Append(pair)
	date := gtk.NewBox(gtk.OrientationHorizontal, 0)
	date.AddCSSClass("event-line")
	d.date.SetHExpand(true)
	d.date.SetXAlign(0)
	calendar := gtk.NewBox(gtk.OrientationVertical, 4)
	calendar.Append(d.cal)
	cal := eventPicker(iconSearchCalendar, label, calendar)
	today := eventAction(i18n.T("Today"), "event-link", func() {
		now := time.Now()
		d.cal.SelectDay(glib.NewDateTimeLocal(now.Year(), int(now.Month()), now.Day(), 12, 0, 0))
		cal.Popdown()
	})
	today.SetHAlign(gtk.AlignEnd)
	calendar.Append(today)
	day := gtk.NewButton()
	day.SetChild(d.date)
	day.AddCSSClass("event-date-button")
	day.SetHExpand(true)
	day.ConnectClicked(cal.Popup)
	date.Append(day)
	date.Append(cal)
	pair.Append(date)
	clock := gtk.NewBox(gtk.OrientationHorizontal, 0)
	clock.AddCSSClass("event-line")
	d.clock.AddCSSClass("event-input")
	d.clock.SetHExpand(true)
	d.clock.SetWidthChars(5)
	d.clock.SetMaxLength(10)
	setAccessibleLabel(d.clock, label)
	clock.Append(d.clock)
	d.set(value)
	clock.Append(d.timePicker(label))
	pair.Append(clock)
	d.cal.ConnectDaySelected(func() {
		d.day = time.Date(d.cal.Year(), time.Month(d.cal.Month()+1), d.cal.Day(), 12, 0, 0, 0, time.Local)
		d.date.SetText(eventInputDate(d.day))
		cal.Popdown()
		changed()
	})
	d.clock.ConnectChanged(changed)
	return d
}

// The time field accepts typed values as well as the three scrollable
// columns on Web. Build the lists only when the picker is actually opened.
func (d *eventDateTime) timePicker(label string) *gtk.MenuButton {
	columns := gtk.NewBox(gtk.OrientationHorizontal, 2)
	columns.AddCSSClass("event-time-columns")
	picker := eventPicker(iconComposerClock, label, columns)
	picker.AddCSSClass("event-clock-picker")
	var hour, minute, period int
	var syncColumns []func()
	update := func() {
		h := hour
		if !view.TwentyFourHourClock {
			h = hour%12 + period*12
		}
		t := time.Date(2000, 1, 1, h, minute, 0, 0, time.Local)
		d.clock.SetText(strings.ToUpper(view.Clock(t)))
	}
	column := func(value *int, count int, render func(int) string) {
		list := gtk.NewListBox()
		list.SetSelectionMode(gtk.SelectionSingle)
		list.AddCSSClass("event-time-list")
		for i := range count {
			row := gtk.NewListBoxRow()
			row.SetChild(gtk.NewLabel(render(i)))
			list.Append(row)
		}
		list.ConnectRowActivated(func(row *gtk.ListBoxRow) {
			*value = row.Index()
			update()
		})
		scroll := gtk.NewScrolledWindow()
		scroll.SetSizeRequest(54, 245)
		scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
		scroll.SetChild(list)
		columns.Append(scroll)
		syncColumns = append(syncColumns, func() {
			row := list.RowAtIndex(*value)
			list.SelectRow(row)
			// The adjustment is ready after layout on the first opening.
			glib.IdleAdd(func() {
				if columns.Mapped() {
					scroll.VAdjustment().SetValue(float64(*value * row.Height()))
				}
			})
		})
	}
	columns.ConnectMap(func() {
		t, ok := d.read()
		if !ok {
			t = d.day
		}
		hour, minute, period = t.Hour(), t.Minute(), t.Hour()/12
		if !view.TwentyFourHourClock {
			hour %= 12
		}
		if len(syncColumns) == 0 {
			digits := func(i int) string { return fmt.Sprintf("%02d", i) }
			if view.TwentyFourHourClock {
				column(&hour, 24, digits)
			} else {
				column(&hour, 12, func(i int) string {
					if i == 0 {
						return "12"
					}
					return digits(i)
				})
			}
			column(&minute, 60, digits)
			if !view.TwentyFourHourClock {
				column(&period, 2, func(i int) string { return []string{"AM", "PM"}[i] })
			}
		}
		for _, sync := range syncColumns {
			sync()
		}
	})
	return picker
}

func eventEntry(placeholder, value string, limit int) (*gtk.Box, *gtk.Entry) {
	line := gtk.NewBox(gtk.OrientationHorizontal, 0)
	line.AddCSSClass("event-line")
	e := gtk.NewEntry()
	e.SetPlaceholderText(placeholder)
	e.SetText(value)
	e.SetMaxLength(limit)
	e.SetWidthChars(1)
	e.SetHExpand(true)
	e.AddCSSClass("event-input")
	setAccessibleLabel(e, placeholder)
	line.Append(e)
	return line, e
}

func openEventDialog(h *Host, chatID string, editing *model.CalendarEvent) {
	if h == nil || chatID == "" {
		return
	}
	title := i18n.T("Create event")
	init := model.NewEvent{StartAt: defaultEventStart(time.Now())}
	if editing != nil {
		title = i18n.T("Edit event")
		init = editing.Draft()
	}
	stack := gtk.NewStack()
	stack.SetHhomogeneous(false)
	stack.SetVhomogeneous(false)
	closed, busy := false, false
	var modal *pollModal
	card := gtk.NewBox(gtk.OrientationVertical, 0)
	card.AddCSSClass("event-form")
	card.SetSizeRequest(min(460, max(250, h.Window().Width()-12)), -1)
	stack.AddNamed(card, "edit")
	header := gtk.NewBox(gtk.OrientationHorizontal, 6)
	header.AddCSSClass("event-form-header")
	header.Append(callsButton(iconQuoteClose, i18n.T("Close"), "header-button", func() { modal.close() }))
	header.Append(eventLabel(title, "event-header-text"))
	card.Append(header)

	caption := eventLabel(i18n.T("Event name"), "event-muted")
	caption.SetSizeRequest(-1, 18)
	card.Append(caption)
	field, name := eventEntry(i18n.T("Event name"), init.Title, 100)
	name.AddCSSClass("event-name")
	updateName := func() {
		if name.Text() == "" {
			caption.SetOpacity(0)
		} else {
			caption.SetOpacity(1)
		}
	}
	name.ConnectChanged(updateName)
	updateName()
	field.Append(entryEmojiButton(h, name, func() bool { return closed || busy }, "event-emoji"))
	card.Append(field)
	descBox := gtk.NewBox(gtk.OrientationHorizontal, 0)
	descBox.AddCSSClass("event-description-input")
	desc := gtk.NewTextView()
	desc.SetWrapMode(gtk.WrapWordChar)
	desc.SetAcceptsTab(false)
	setTextViewText(desc, init.Description)
	setAccessibleLabel(desc, i18n.T("Description (optional)"))
	scroll := gtk.NewScrolledWindow()
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetChild(desc)
	scroll.SetSizeRequest(-1, 66)
	overlay := gtk.NewOverlay()
	overlay.SetChild(scroll)
	overlay.SetHExpand(true)
	hint := gtk.NewLabel(i18n.T("Description (optional)"))
	hint.SetCanTarget(false)
	hint.SetHAlign(gtk.AlignStart)
	hint.SetVAlign(gtk.AlignStart)
	hint.AddCSSClass("event-hint")
	overlay.AddOverlay(hint)
	hint.SetVisible(init.Description == "")
	descBox.Append(overlay)
	emoji := emojiPopoverButton(h, "event-emoji", func(s string) {
		if !closed && !busy {
			desc.Buffer().InsertAtCursor(s)
			desc.GrabFocus()
		}
	})
	emoji.SetVAlign(gtk.AlignStart)
	descBox.Append(emoji)
	card.Append(descBox)
	var refresh func()
	change := func() {
		if refresh != nil {
			refresh()
		}
	}
	start := newEventDateTime(i18n.T("Start date and time"), init.StartAt, change)
	card.Append(start.box)
	endValue := init.EndAt
	if endValue.IsZero() {
		endValue = init.StartAt.Add(2 * time.Hour)
	}
	end := newEventDateTime(i18n.T("End date and time"), endValue, change)
	end.box.SetVisible(!init.EndAt.IsZero())
	end.box.SetMarginTop(12)
	card.Append(end.box)
	endToggle := gtk.NewButton()
	endToggle.AddCSSClass("event-end")
	endToggle.SetHAlign(gtk.AlignStart)
	endLabel := func() {
		if end.box.Visible() {
			endToggle.SetLabel("×  " + i18n.T("Remove end time"))
		} else {
			endToggle.SetLabel("+  " + i18n.T("Add end time"))
		}
	}
	endLabel()
	endToggle.ConnectClicked(func() {
		if !end.box.Visible() {
			if at, ok := start.read(); ok {
				end.set(at.Add(2 * time.Hour))
			}
		}
		end.box.SetVisible(!end.box.Visible())
		endLabel()
		change()
	})
	card.Append(endToggle)
	place, location := eventEntry(i18n.T("Location (optional)"), init.Location, 512)
	place.Append(newIcon(eventPlaceIcon, 20, "event-muted"))
	card.Append(place)
	callRow := gtk.NewBox(gtk.OrientationHorizontal, 12)
	callRow.AddCSSClass("event-call")
	callRow.Append(eventLabel(i18n.T("Call link"), "event-header-text"))
	call := gtk.NewSwitch()
	call.SetVAlign(gtk.AlignCenter)
	call.SetActive(init.JoinLink != "")
	setAccessibleLabel(call, i18n.T("Call link"))
	callRow.Append(call)
	card.Append(callRow)
	linkBox, link := eventEntry(i18n.T("Paste a WhatsApp call link"), init.JoinLink, 512)
	linkBox.SetVisible(call.Active())
	card.Append(linkBox)
	call.NotifyProperty("active", func() {
		linkBox.SetVisible(call.Active())
		if call.Active() {
			link.GrabFocus()
		}
		change()
	})
	cancel := gtk.NewButtonWithLabel(i18n.T("Cancel event"))
	if editing != nil {
		cancel.AddCSSClass("event-cancel")
		cancel.SetHAlign(gtk.AlignStart)
		card.Append(cancel)
		card.Append(eventLabel(i18n.T("Attendees will be notified of your event update."), "event-muted"))
	}
	status := eventLabel("", "event-error")
	status.SetVisible(false)
	card.Append(status)
	submit := callsButton(iconChatSend, title, "event-submit", nil)
	submit.SetHAlign(gtk.AlignEnd)
	submit.SetCursorFromName("pointer")
	card.Append(submit)
	read := func() (model.NewEvent, string) {
		ev := init
		ev.Title = strings.TrimSpace(name.Text())
		ev.Description = strings.TrimSpace(textViewText(desc))
		ev.Location = strings.TrimSpace(location.Text())
		var ok bool
		ev.StartAt, ok = start.read()
		if !ok {
			return ev, i18n.T("Enter a time such as 10:00 PM.")
		}
		if !ev.StartAt.After(time.Now()) && (!init.StartAt.Equal(ev.StartAt) || editing == nil) {
			return ev, i18n.T("Select a future start time.")
		}
		ev.EndAt = time.Time{}
		if end.box.Visible() {
			ev.EndAt, ok = end.read()
			if !ok || !ev.EndAt.After(ev.StartAt) {
				return ev, i18n.T("End time must be after the start time.")
			}
		}
		ev.JoinLink = ""
		if call.Active() {
			ev.JoinLink = strings.TrimSpace(link.Text())
			if !model.ValidCallLink(ev.JoinLink) {
				return ev, i18n.T("Paste a valid WhatsApp voice or video call link.")
			}
			if ev.StartAt.After(time.Now().AddDate(1, 0, 0)) {
				return ev, i18n.T("Events with call links can't be more than 1 year in the future")
			}
		}
		if ev.Title == "" {
			return ev, ""
		}
		if ev.Validate() != nil {
			return ev, i18n.T("Shorten the event description.")
		}
		return ev, ""
	}
	refresh = func() {
		ev, problem := read()
		status.SetText(problem)
		status.SetVisible(problem != "")
		submit.SetSensitive(!busy && problem == "" && ev.Title != "" && (editing == nil || ev != init))
	}
	for _, e := range []*gtk.Entry{name, location, link} {
		e.ConnectChanged(refresh)
	}
	desc.Buffer().ConnectChanged(func() { hint.SetVisible(desc.Buffer().CharCount() == 0); refresh() })
	refresh()
	send := func(ev model.NewEvent) {
		if closed || busy {
			return
		}
		busy = true
		stack.SetSensitive(false)
		sender, _ := h.Backend().(model.EventSender)
		editor, _ := h.Backend().(model.EventEditor)
		ctx, stop := context.WithTimeout(ctxOf(h.Context()), 45*time.Second)
		post := h.Context().Post
		go func() {
			defer stop()
			var err error
			var sent model.CalendarEvent
			switch {
			case editing != nil && editor != nil:
				_, err = editor.EditEvent(ctx, chatID, editing.ID, ev)
			case editing == nil && sender != nil:
				sent, err = sender.SendEvent(ctx, chatID, ev)
			default:
				err = model.ErrNotAllowed
			}
			post(func() {
				if closed {
					return
				}
				busy = false
				if err != nil && sent.ID != "" {
					modal.close()
					h.Toast(i18n.T("Event delivery failed or is unconfirmed. Check the message before retrying."))
					return
				}
				if err != nil {
					stack.SetSensitive(true)
					stack.SetVisibleChildName("edit")
					name.GrabFocus()
					status.SetText(i18n.T("Couldn’t save the event. Please try again."))
					status.SetVisible(true)
					return
				}
				modal.close()
				if t := eventTabs[h]; t != nil && t.shown {
					t.load()
				}
			})
		}()
	}
	submit.ConnectClicked(func() {
		ev, problem := read()
		if problem == "" && ev.Title != "" && submit.Sensitive() {
			send(ev)
		} else {
			refresh()
		}
	})
	if editing != nil {
		confirm := gtk.NewBox(gtk.OrientationVertical, 16)
		confirm.AddCSSClass("event-confirm")
		confirm.SetSizeRequest(min(452, max(250, h.Window().Width()-70)), -1)
		confirm.Append(eventLabel(i18n.Tf("Cancel \"%s\" event?", init.Title), "event-detail-title"))
		confirm.Append(eventLabel(i18n.T("Cancelled events can’t be restored"), "event-muted"))
		actions := gtk.NewBox(gtk.OrientationHorizontal, 10)
		actions.SetHAlign(gtk.AlignEnd)
		actions.SetMarginTop(34)
		dismiss := eventAction(i18n.T("Close"), "event-link", func() { stack.SetVisibleChildName("edit"); cancel.GrabFocus() })
		actions.Append(dismiss)
		actions.Append(eventAction(i18n.T("Cancel event"), "event-delete", func() { ev := init; ev.Canceled = true; send(ev) }))
		confirm.Append(actions)
		stack.AddNamed(confirm, "confirm")
		cancel.ConnectClicked(func() { stack.SetVisibleChildName("confirm"); dismiss.GrabFocus() })
	}
	// The modal scroller checks for focusable children when it is
	// created. An empty stack would exclude the entire form from focus.
	modal = pollShowModal(h, "event-modal", stack, func() { closed = true })
	if modal == nil {
		return
	}
	name.GrabFocus()
	glib.IdleAdd(func() {
		if !closed && !busy && name.Mapped() && !modal.focusInside() {
			name.GrabFocus()
		}
	})
}
