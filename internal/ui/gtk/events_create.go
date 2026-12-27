package gtkui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/misc"
	"github.com/lugvitc/whats4linux/internal/model"
)

func registerEventAttach() {
	registerAttachMenuItem(AttachMenuItem{
		ID:    "event",
		Label: "Event",
		Icon:  railEvents.d,
		Order: 35,
		Visible: func(h *Host, chatID string) bool {
			if h == nil || chatID == "" {
				return false
			}
			_, ok := h.Backend().(model.EventSender)
			return ok
		},
		Activate: func(h *Host, chatID string) {
			openCreateEventDialog(h, chatID)
		},
	})
}

var eventReminderOptions = []struct {
	label  string
	offset int64
}{
	{"Never", 0},
	{"15 minutes before", 15 * 60},
	{"30 minutes before", 30 * 60},
	{"1 hour before", 60 * 60},
	{"1 day before", 24 * 60 * 60},
}

func eventReminderLabel(offset int64) string {
	switch offset {
	case 15 * 60:
		return i18n.T("15 minutes before")
	case 30 * 60:
		return i18n.T("30 minutes before")
	case 60 * 60:
		return i18n.T("1 hour before")
	case 24 * 60 * 60:
		return i18n.T("1 day before")
	default:
		return i18n.T("Never")
	}
}

func openCreateEventDialog(h *Host, chatID string) {
	openEventDialog(h, chatID, nil)
}

func openEditEventDialog(h *Host, chatID string, ev model.CalendarEvent) {
	cp := ev
	openEventDialog(h, chatID, &cp)
}

func openEventDialog(h *Host, chatID string, editing *model.CalendarEvent) {
	if h == nil || h.Window() == nil {
		return
	}
	isEdit := editing != nil
	headerTitle := i18n.T("Create event")
	submitLabel := i18n.T("Create")
	if isEdit {
		headerTitle = i18n.T("Edit event")
		submitLabel = i18n.T("Save")
	}

	root := gtk.NewBox(gtk.OrientationVertical, 0)
	root.AddCSSClass("events-create-dialog")
	root.SetSizeRequest(460, -1)

	var modal *pollModal
	closeDialog := func() {
		if modal != nil {
			modal.close()
		}
	}

	// Header.
	head := gtk.NewBox(gtk.OrientationHorizontal, 12)
	head.AddCSSClass("events-create-header")
	titleLbl := gtk.NewLabel(headerTitle)
	titleLbl.AddCSSClass("events-detail-header-title")
	titleLbl.SetXAlign(0)
	titleLbl.SetHExpand(true)
	head.Append(titleLbl)
	closeBtn := gtk.NewButton()
	closeBtn.AddCSSClass("header-button")
	closeBtn.SetChild(newIcon(iconSidePanelClose, 20, ""))
	closeBtn.SetTooltipText(i18n.T("Close"))
	closeBtn.ConnectClicked(closeDialog)
	head.Append(closeBtn)
	root.Append(head)

	scroll := gtk.NewScrolledWindow()
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetMaxContentHeight(480)
	scroll.SetPropagateNaturalHeight(true)

	form := gtk.NewBox(gtk.OrientationVertical, 12)
	form.SetMarginTop(16)
	form.SetMarginBottom(16)
	form.SetMarginStart(20)
	form.SetMarginEnd(20)

	// Event name (required).
	nameEntry := gtk.NewEntry()
	nameEntry.AddCSSClass("events-create-entry")
	nameEntry.SetPlaceholderText(i18n.T("Event name"))
	form.Append(nameEntry)

	// Default start: next full hour (or existing event time when editing).
	now := time.Now()
	defaultStart := time.Date(now.Year(), now.Month(), now.Day(), now.Hour()+1, 0, 0, 0, now.Location())
	defaultEnd := defaultStart.Add(time.Hour)
	hasEnd := false
	if isEdit && !editing.StartAt.IsZero() {
		defaultStart = editing.StartAt.Local()
		if !editing.EndAt.IsZero() {
			defaultEnd = editing.EndAt.Local()
			hasEnd = true
		} else {
			defaultEnd = defaultStart.Add(time.Hour)
		}
	}

	startRow := gtk.NewBox(gtk.OrientationHorizontal, 10)
	startDateCol, startDate := newLabeledEntry(i18n.T("Start date"), defaultStart.Format("2006-01-02"))
	startTimeCol, startTime := newLabeledEntry(i18n.T("Start time"), defaultStart.Format("15:04"))
	startDateCol.SetHExpand(true)
	startTimeCol.SetHExpand(true)
	startRow.Append(startDateCol)
	startRow.Append(startTimeCol)
	form.Append(startRow)

	// Optional end date/time.
	endRow := gtk.NewBox(gtk.OrientationHorizontal, 10)
	endDateCol, endDate := newLabeledEntry(i18n.T("End date"), defaultEnd.Format("2006-01-02"))
	endTimeCol, endTime := newLabeledEntry(i18n.T("End time"), defaultEnd.Format("15:04"))
	endDateCol.SetHExpand(true)
	endTimeCol.SetHExpand(true)
	endRow.Append(endDateCol)
	endRow.Append(endTimeCol)
	endRow.SetVisible(hasEnd)

	addEndBtn := gtk.NewButtonWithLabel(i18n.T("+ Add end time"))
	if hasEnd {
		addEndBtn.SetLabel(i18n.T("Remove end time"))
	}
	addEndBtn.AddCSSClass("settings-learn-more")
	addEndBtn.SetHAlign(gtk.AlignStart)
	addEndBtn.ConnectClicked(func() {
		hasEnd = !hasEnd
		endRow.SetVisible(hasEnd)
		if hasEnd {
			addEndBtn.SetLabel(i18n.T("Remove end time"))
		} else {
			addEndBtn.SetLabel(i18n.T("+ Add end time"))
		}
	})
	form.Append(addEndBtn)
	form.Append(endRow)

	// Location.
	locCol, locEntry := newLabeledEntry(i18n.T("Location (optional)"), "")
	locEntry.SetPlaceholderText(i18n.T("Add location"))
	form.Append(locCol)

	// Description.
	descLbl := gtk.NewLabel(i18n.T("Description (optional)"))
	descLbl.AddCSSClass("events-create-caption")
	descLbl.SetXAlign(0)
	form.Append(descLbl)
	descView := gtk.NewTextView()
	descView.AddCSSClass("events-create-textview")
	descView.SetWrapMode(gtk.WrapWordChar)
	descView.SetTopMargin(8)
	descView.SetBottomMargin(8)
	descView.SetLeftMargin(10)
	descView.SetRightMargin(10)
	descScroll := gtk.NewScrolledWindow()
	descScroll.AddCSSClass("events-create-scroll")
	descScroll.SetSizeRequest(-1, 76)
	descScroll.SetChild(descView)
	form.Append(descScroll)

	// Toggles: WhatsApp call link & Guests can bring another person.
	callRow, callSw := newEventSwitchRow(i18n.T("WhatsApp call link"))
	form.Append(callRow)
	plusOneRow, plusOneSw := newEventSwitchRow(i18n.T("Guests can bring another person"))
	form.Append(plusOneRow)

	// Reminder dropdown.
	remRow := gtk.NewBox(gtk.OrientationHorizontal, 12)
	remLbl := gtk.NewLabel(i18n.T("Reminder"))
	remLbl.AddCSSClass("events-create-label")
	remLbl.SetXAlign(0)
	remLbl.SetHExpand(true)
	remRow.Append(remLbl)
	remLabels := make([]string, len(eventReminderOptions))
	for i, opt := range eventReminderOptions {
		remLabels[i] = eventReminderLabel(opt.offset)
	}
	remDD := gtk.NewDropDownFromStrings(remLabels)
	remDD.AddCSSClass("settings-dropdown-button")
	remRow.Append(remDD)
	form.Append(remRow)

	status := gtk.NewLabel("")
	status.AddCSSClass("events-create-status")
	status.SetXAlign(0)
	status.SetWrap(true)
	status.SetVisible(false)
	form.Append(status)

	scroll.SetChild(form)
	root.Append(scroll)

	// Footer.
	footer := gtk.NewBox(gtk.OrientationHorizontal, 12)
	footer.AddCSSClass("events-create-footer")
	privLbl := gtk.NewLabel(i18n.T("Event details will be visible to guests and WhatsApp."))
	privLbl.AddCSSClass("events-create-caption")
	privLbl.SetXAlign(0)
	privLbl.SetHExpand(true)
	privLbl.SetWrap(true)
	footer.Append(privLbl)

	submitBtn := gtk.NewButtonWithLabel(submitLabel)
	submitBtn.AddCSSClass("events-create-submit")
	submitBtn.SetSensitive(false)
	footer.Append(submitBtn)
	root.Append(footer)

	if isEdit {
		nameEntry.SetText(editing.Title)
		locEntry.SetText(editing.Location)
		descView.Buffer().SetText(editing.Description)
		callSw.SetActive(editing.IsCall)
		submitBtn.SetSensitive(strings.TrimSpace(editing.Title) != "")
	}

	nameEntry.ConnectChanged(func() {
		submitBtn.SetSensitive(strings.TrimSpace(nameEntry.Text()) != "")
	})

	submitBtn.ConnectClicked(func() {
		title := strings.TrimSpace(nameEntry.Text())
		startAt, err := parseDateTime(startDate.Text(), startTime.Text())
		if err != nil {
			status.SetText(i18n.T("Enter a valid start date (YYYY-MM-DD) and time (HH:MM)."))
			status.SetVisible(true)
			return
		}
		var endAt time.Time
		if hasEnd {
			endAt, err = parseDateTime(endDate.Text(), endTime.Text())
			if err != nil || !endAt.After(startAt) {
				status.SetText(i18n.T("End time must be valid and after the start time."))
				status.SetVisible(true)
				return
			}
		}
		buf := descView.Buffer()
		sIter, eIter := buf.Bounds()
		desc := strings.TrimSpace(buf.Text(sIter, eIter, false))
		remIdx := int(remDD.Selected())
		var remOffset int64
		if remIdx >= 0 && remIdx < len(eventReminderOptions) {
			remOffset = eventReminderOptions[remIdx].offset
		}

		ne := model.NewEvent{
			Title:              title,
			Description:        desc,
			Location:           strings.TrimSpace(locEntry.Text()),
			StartAt:            startAt,
			EndAt:              endAt,
			IsCall:             callSw.Active(),
			ExtraGuestsAllowed: plusOneSw.Active(),
			HasReminder:        remOffset > 0,
			ReminderOffsetSec:  remOffset,
		}
		ctx := h.Context().Ctx
		if ctx == nil {
			ctx = context.Background()
		}

		if isEdit {
			editor, ok := h.Backend().(model.EventEditor)
			if !ok {
				status.SetText(i18n.T("Editing events is not supported on this backend."))
				status.SetVisible(true)
				return
			}
			submitBtn.SetSensitive(false)
			status.SetText(i18n.T("Saving event…"))
			status.SetVisible(true)
			eventID := editing.ID
			go func() {
				updated, editErr := editor.EditEvent(ctx, chatID, eventID, ne)
				h.Context().Post(func() {
					if editErr != nil {
						submitBtn.SetSensitive(true)
						status.SetText(i18n.Tf("Couldn't save event: %v", editErr))
						return
					}
					if t := eventTabs[h]; t != nil {
						t.loaded = false
						if t.shown && t.selected == eventID {
							t.showDetail(updated)
						} else if t.shown {
							t.load()
						}
					}
					closeDialog()
				})
			}()
			return
		}

		sender, ok := h.Backend().(model.EventSender)
		if !ok {
			status.SetText(i18n.T("Creating events is not supported on this backend."))
			status.SetVisible(true)
			return
		}
		submitBtn.SetSensitive(false)
		status.SetText(i18n.T("Creating event…"))
		status.SetVisible(true)
		go func() {
			_, sendErr := sender.SendEvent(ctx, chatID, ne)
			h.Context().Post(func() {
				if sendErr != nil {
					submitBtn.SetSensitive(true)
					status.SetText(i18n.Tf("Couldn't create event: %v", sendErr))
					return
				}
				if t := eventTabs[h]; t != nil {
					t.loaded = false
					if t.shown {
						t.load()
					}
				}
				closeDialog()
			})
		}()
	})

	modal = pollShowModal(h, "events-create-modal", root, nil)
	if modal != nil {
		nameEntry.GrabFocus()
	}
}

func newLabeledEntry(label, value string) (*gtk.Box, *gtk.Entry) {
	col := gtk.NewBox(gtk.OrientationVertical, 4)
	lbl := gtk.NewLabel(label)
	lbl.AddCSSClass("events-create-caption")
	lbl.SetXAlign(0)
	entry := gtk.NewEntry()
	entry.AddCSSClass("events-create-entry")
	entry.SetText(value)
	col.Append(lbl)
	col.Append(entry)
	return col, entry
}

func newEventSwitchRow(label string) (*gtk.Box, *gtk.Switch) {
	row := gtk.NewBox(gtk.OrientationHorizontal, 12)
	row.AddCSSClass("events-create-switch-row")
	lbl := gtk.NewLabel(label)
	lbl.AddCSSClass("events-create-label")
	lbl.SetXAlign(0)
	lbl.SetHExpand(true)
	sw := gtk.NewSwitch()
	sw.AddCSSClass("settings-switch")
	sw.SetVAlign(gtk.AlignCenter)
	row.Append(lbl)
	row.Append(sw)
	return row, sw
}

func parseDateTime(dateStr, timeStr string) (time.Time, error) {
	return time.ParseInLocation("2006-01-02 15:04", strings.TrimSpace(dateStr)+" "+strings.TrimSpace(timeStr), time.Local)
}

// exportEventICS writes an RFC 5545 .ics file for ev and opens it with the
// platform calendar handler via openLinkFn.
func exportEventICS(ev model.CalendarEvent) error {
	cache, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	dir := filepath.Join(cache, misc.APP_NAME, "events")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if ev.StartAt.IsZero() {
		return fmt.Errorf("event has no start time")
	}
	end := ev.EndAt
	if end.IsZero() {
		end = ev.StartAt.Add(time.Hour)
	}
	esc := func(s string) string {
		r := strings.NewReplacer("\\", "\\\\", "\r", "", "\n", "\\n", ";", "\\;", ",", "\\,")
		return r.Replace(s)
	}
	ics := fmt.Sprintf("BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//lugvitc//Whats4Linux//EN\r\nBEGIN:VEVENT\r\nUID:%s@whats4linux\r\nDTSTAMP:%s\r\nDTSTART:%s\r\nDTEND:%s\r\nSUMMARY:%s\r\nDESCRIPTION:%s\r\nLOCATION:%s\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n",
		esc(ev.ID),
		time.Now().UTC().Format("20060102T150405Z"),
		ev.StartAt.UTC().Format("20060102T150405Z"),
		end.UTC().Format("20060102T150405Z"),
		esc(ev.Title),
		esc(ev.Description),
		esc(firstNonEmpty(ev.Location, ev.JoinLink)),
	)
	path := filepath.Join(dir, sanitizeICSName(ev.Title)+".ics")
	if err := os.WriteFile(path, []byte(ics), 0o600); err != nil {
		return err
	}
	openLinkFn(path)
	return nil
}

func sanitizeICSName(name string) string {
	name = strings.TrimSpace(name)
	if name == "" {
		return "event"
	}
	var b strings.Builder
	for _, r := range name {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else if r == ' ' {
			b.WriteRune('-')
		}
	}
	if b.Len() == 0 {
		return "event"
	}
	return b.String()
}
