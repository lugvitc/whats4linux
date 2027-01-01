package gtkui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	glibv2 "github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// The create-poll dialog (React PollDialog.tsx): question, 2..12 options,
// "Allow multiple answers", Cancel / Send poll.

const (
	pollDialogMinOptions = 2
	pollDialogMaxOptions = 12 // React MAX_OPTIONS
	pollQuestionMaxChars = 255
	pollOptionMaxChars   = 100
)

var iconPollEmoji = iconDef{24, "M12 2a10 10 0 1 0 0 20a10 10 0 0 0 0-20zM12 4a8 8 0 1 1 0 16a8 8 0 0 1 0-16zM8 8a1.3 1.3 0 1 0 0 2.6A1.3 1.3 0 0 0 8 8zM16 8a1.3 1.3 0 1 0 0 2.6A1.3 1.3 0 0 0 16 8zM7 13h2a3 3 0 0 0 6 0h2a5 5 0 0 1-10 0z"}

// --- modal overlay ---

// pollModal is a card centred over the window on a dimmed scrim (React's
// "fixed inset-0 bg-black/50" dialogs), drawn inside the window so it is
// part of screenshots. While it is open nothing beneath it can take the
// focus, the pointer or a key: Escape (wherever the focus is) and a click
// on the scrim close it, and window shortcuts are blocked. One modal is
// open at a time (per account); the focus returns to its previous owner
// on close. The contact-share dialog uses it too. Main thread only.
type pollModal struct {
	h         *Host
	ov        *gtk.Overlay
	win       *gtk.Window
	scrim     *gtk.Box
	scroll    *gtk.ScrolledWindow // holds the card: one taller than the window scrolls
	card      *gtk.Widget
	winKeys   *gtk.EventControllerKey // capture phase on the window
	scrimKeys *gtk.EventControllerKey // bubble phase on the scrim
	prevFocus *gtk.Widget
	saved     []pollFocusSave
	closed    bool
	onClose   func()
}

type pollFocusSave struct {
	w        *gtk.Widget
	canFocus bool
}

// pollRootOverlay is the overlay at the root of h's window (nil outside a
// full UI).
func pollRootOverlay(h *Host) *gtk.Overlay {
	w := h.Window()
	if w == nil {
		return nil
	}
	switch c := w.Child().(type) {
	case *gtk.Overlay:
		return c
	case nil:
		return nil
	default:
		if ov, ok := gtk.BaseWidget(c).Cast().(*gtk.Overlay); ok {
			return ov
		}
	}
	return nil
}

// pollShowModal shows card on a scrim with CSS class class; onClose runs
// once when it closes (close, Escape, scrim click). nil when the window
// has no root overlay or another modal is open.
func pollShowModal(h *Host, class string, card gtk.Widgetter, onClose func()) *pollModal {
	ov := pollRootOverlay(h)
	st := pollStateOf(h)
	if ov == nil || st.modal != nil {
		return nil
	}
	m := &pollModal{h: h, ov: ov, win: h.Window(), card: gtk.BaseWidget(card), onClose: onClose}
	m.card.SetHAlign(gtk.AlignCenter)
	m.card.SetVAlign(gtk.AlignCenter)
	m.card.SetHExpand(true)
	m.card.SetVExpand(true)

	m.scrim = gtk.NewBox(gtk.OrientationVertical, 0)
	m.scrim.AddCSSClass("poll-modal-scrim")
	m.scrim.AddCSSClass(class)
	// The scrim lies over the window and cannot hold it open: a card
	// taller than the window (308 px at its smallest) scrolls instead of
	// losing its last rows, the buttons among them, under the edge.
	m.scroll = vScrollable(card)
	m.scroll.SetVExpand(true)
	m.scrim.Append(m.scroll)
	click := gtk.NewGestureClick()
	click.ConnectPressed(func(_ int, x, y float64) { m.pressed(x, y) })
	m.scrim.AddController(click)
	m.scrimKeys = gtk.NewEventControllerKey()
	m.scrimKeys.ConnectKeyPressed(func(keyval, _ uint, state gdk.ModifierType) bool { return m.scrimKey(keyval, state) })
	m.scrim.AddController(m.scrimKeys)
	m.winKeys = gtk.NewEventControllerKey()
	m.winKeys.SetPropagationPhase(gtk.PhaseCapture)
	m.winKeys.ConnectKeyPressed(func(keyval, _ uint, state gdk.ModifierType) bool { return m.windowKey(keyval, state) })
	m.win.AddController(m.winKeys)

	if f := m.win.Focus(); f != nil {
		m.prevFocus = gtk.BaseWidget(f)
	}
	// Nothing under the scrim may take the focus (Tab stays in the card).
	for c := ov.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
		w := gtk.BaseWidget(c)
		m.saved = append(m.saved, pollFocusSave{w, w.CanFocus()})
		w.SetCanFocus(false)
	}
	ov.AddOverlay(m.scrim)
	if h.u != nil && h.u.toastBox != nil && pollSameWidget(ov, h.u.surface) {
		h.u.toastBox.InsertAfter(ov, m.scrim) // what it says is news to who is in the dialog
	}
	st.modal = m
	return m
}

// focusInside reports whether the window's focus is in the modal.
func (m *pollModal) focusInside() bool {
	f := m.win.Focus()
	if f == nil {
		return false
	}
	w := gtk.BaseWidget(f)
	return pollSameWidget(w, m.scrim) || w.IsAncestor(m.scrim)
}

// windowKey runs first for every key press in the window (capture).
// With the focus inside the modal it lets every key through, Escape
// included: the focused widget sees it first, so an input method's
// composition or a popover the card opened (an entry's emoji chooser)
// takes its own Escape, and an unhandled Escape reaches scrimKey, which
// closes the modal. With the focus outside the modal, Escape closes it
// and every other key is swallowed.
func (m *pollModal) windowKey(keyval uint, _ gdk.ModifierType) bool {
	if m.focusInside() {
		return false
	}
	if keyval == gdk.KEY_Escape {
		m.close()
	}
	return true
}

// scrimKey sees the key presses the modal's widgets did not handle:
// Escape closes the modal; only focus movement may go on to the window
// (Tab, arrows; no Ctrl/Alt); everything else, window shortcuts
// included, stops here.
func (m *pollModal) scrimKey(keyval uint, state gdk.ModifierType) bool {
	if keyval == gdk.KEY_Escape {
		m.close()
		return true
	}
	if state&(gdk.ControlMask|gdk.AltMask|gdk.SuperMask) != 0 {
		return true
	}
	switch keyval {
	case gdk.KEY_Tab, gdk.KEY_ISO_Left_Tab, gdk.KEY_KP_Tab,
		gdk.KEY_Up, gdk.KEY_Down, gdk.KEY_Left, gdk.KEY_Right,
		gdk.KEY_KP_Up, gdk.KEY_KP_Down, gdk.KEY_KP_Left, gdk.KEY_KP_Right:
		return false
	}
	return true
}

// pressed closes the modal when (x, y) is on the scrim, outside the card
// (React closes its dialogs on a backdrop click).
func (m *pollModal) pressed(x, y float64) {
	// Beside the card: the scrim, or the scroller around the card.
	picked := m.scrim.Pick(x, y, gtk.PickDefault)
	if picked == nil || pollSameWidget(picked, m.scrim) || pollSameWidget(picked, m.scroll) ||
		pollSameWidget(picked, gtk.BaseWidget(m.scroll.Child())) {
		m.close()
	}
}

// close removes the modal, restores focusability and gives the focus
// back to its previous owner; idempotent.
func (m *pollModal) close() {
	if m == nil || m.closed {
		return
	}
	m.closed = true
	m.win.RemoveController(m.winKeys)
	m.ov.RemoveOverlay(m.scrim)
	for _, s := range m.saved {
		s.w.SetCanFocus(s.canFocus)
	}
	if st := pollStateOf(m.h); st.modal == m {
		st.modal = nil
	}
	if p := m.prevFocus; p != nil && p.Root() != nil && p.IsVisible() {
		p.GrabFocus()
	}
	if m.onClose != nil {
		m.onClose()
	}
}

func pollSameWidget(a, b gtk.Widgetter) bool {
	return glib.BaseObject(gtk.BaseWidget(a)).Native() == glib.BaseObject(gtk.BaseWidget(b)).Native()
}

// --- dialog ---

// pollDialog is the open create-poll dialog.
type pollDialog struct {
	h                             *Host
	chat                          model.Chat
	modal                         *pollModal
	question                      *gtk.Entry
	questionEmoji                 *gtk.Button
	optBox                        *gtk.Box
	count                         *gtk.Label
	opts                          []*pollDialogOption
	addBtn                        *gtk.Button
	multiple                      *gtk.CheckButton
	hideNames                     *gtk.CheckButton
	endEnabled                    *gtk.CheckButton
	endBox                        *gtk.Box
	endCalendar                   *gtk.Calendar
	endYear, endMonth, endDay     *gtk.Entry
	endHour, endMinute, endPeriod *gtk.Entry
	errLabel                      *gtk.Label
	cancel                        *gtk.Button
	send                          *gtk.Button

	typed   bool   // the user changed something (errors show only then)
	sending bool   // SendPoll in flight
	sendErr string // why the last send failed
	closed  bool
}

type pollDialogOption struct {
	row    *gtk.Box
	entry  *gtk.Entry
	emoji  *gtk.Button
	remove *gtk.Button
}

// openPollDialog opens the create-poll dialog for chat (one at a time).
func openPollDialog(h *Host, chat model.Chat) { pollOpenDialog(h, chat) }

func pollOpenDialog(h *Host, chat model.Chat) *pollDialog {
	if h == nil || chat.ID == "" {
		return nil
	}
	st := pollStateOf(h)
	if st.dialog != nil {
		return nil
	}
	d := &pollDialog{h: h, chat: chat}
	card := d.build()
	d.modal = pollShowModal(h, "poll-dialog-scrim", card, func() {
		d.closed = true
		if st := pollStateOf(h); st.dialog != nil && st.dialogOf == d {
			st.dialog, st.dialogOf = nil, nil
		}
	})
	if d.modal == nil {
		return nil
	}
	st.dialog, st.dialogOf = d.modal.close, d
	d.update()
	d.question.GrabFocus()
	return d
}

func (d *pollDialog) build() gtk.Widgetter {
	title := composerDialogHeader(i18n.T("Create poll"), d.close)
	questionLabel := gtk.NewLabel(i18n.T("Question"))
	questionLabel.AddCSSClass("dialog-label")
	questionLabel.SetXAlign(0)
	options := gtk.NewBox(gtk.OrientationHorizontal, 8)
	options.AddCSSClass("poll-options-header")
	optionsLabel := gtk.NewLabel(i18n.T("Options"))
	optionsLabel.AddCSSClass("dialog-label")
	optionsLabel.SetXAlign(0)
	optionsLabel.SetHExpand(true)
	d.count = gtk.NewLabel("")
	d.count.AddCSSClass("poll-option-count")
	options.Append(optionsLabel)
	options.Append(d.count)

	d.question = gtk.NewEntry()
	d.question.AddCSSClass("poll-dialog-entry")
	d.question.SetPlaceholderText(i18n.T("Ask a question"))
	setAccessibleLabel(d.question, i18n.T("Question"))
	d.question.SetMaxLength(pollQuestionMaxChars)
	d.question.ConnectChanged(d.edited)
	d.question.ConnectActivate(func() {
		if len(d.opts) > 0 {
			d.opts[0].entry.GrabFocus()
		}
	})
	d.questionEmoji = d.emojiButton(d.question)
	questionRow := gtk.NewBox(gtk.OrientationHorizontal, 6)
	questionRow.AddCSSClass("poll-dialog-question")
	questionRow.Append(d.question)
	d.question.SetHExpand(true)
	questionRow.Append(d.questionEmoji)

	d.optBox = gtk.NewBox(gtk.OrientationVertical, 8)
	d.optBox.AddCSSClass("poll-dialog-options")
	scroll := gtk.NewScrolledWindow()
	scroll.SetPolicy(gtk.PolicyNever, gtk.PolicyAutomatic)
	scroll.SetPropagateNaturalHeight(true)
	scroll.SetMaxContentHeight(240)
	scroll.SetChild(d.optBox)
	for range pollDialogMinOptions {
		d.addOption(false)
	}

	d.addBtn = gtk.NewButton()
	add := gtk.NewBox(gtk.OrientationHorizontal, 6)
	add.Append(newIcon(iconEmojiMore, 20, ""))
	add.Append(gtk.NewLabel(i18n.T("Add option")))
	d.addBtn.SetChild(add)
	setAccessibleLabel(d.addBtn, i18n.T("Add option"))
	d.addBtn.AddCSSClass("poll-dialog-add")
	d.addBtn.SetHAlign(gtk.AlignStart)
	d.addBtn.ConnectClicked(func() { d.addOption(true) })

	d.multiple = gtk.NewCheckButtonWithLabel(i18n.T("Allow multiple answers"))
	d.multiple.AddCSSClass("poll-dialog-multiple")
	d.multiple.ConnectToggled(d.edited)
	d.hideNames = gtk.NewCheckButtonWithLabel(i18n.T("Hide voter names"))
	d.hideNames.AddCSSClass("poll-dialog-multiple")
	d.hideNames.ConnectToggled(d.edited)
	d.endEnabled = gtk.NewCheckButtonWithLabel(i18n.T("Set end time"))
	d.endEnabled.AddCSSClass("poll-dialog-multiple")
	d.endEnabled.ConnectToggled(d.edited)
	next := time.Now().Add(time.Hour)
	d.endYear, d.endMonth, d.endDay = gtk.NewEntry(), gtk.NewEntry(), gtk.NewEntry()
	d.endHour, d.endMinute, d.endPeriod = gtk.NewEntry(), gtk.NewEntry(), gtk.NewEntry()
	for _, entry := range []*gtk.Entry{d.endDay, d.endHour, d.endMinute, d.endPeriod} {
		entry.SetMaxLength(2)
	}
	d.endMonth.SetMaxLength(20) // longer than any month name
	d.endYear.SetMaxLength(4)
	for _, field := range []struct {
		entry *gtk.Entry
		label string
	}{
		{d.endDay, i18n.T("Day")}, {d.endMonth, i18n.T("Month")}, {d.endYear, i18n.T("Year")},
		{d.endHour, i18n.T("Hour")}, {d.endMinute, i18n.T("Minute")}, {d.endPeriod, i18n.T("AM or PM")},
	} {
		setAccessibleLabel(field.entry, field.label)
	}
	d.endYear.SetText(strconv.Itoa(next.Year()))
	d.endMonth.SetText(view.MonthName(next.Month()))
	d.endDay.SetText(strconv.Itoa(next.Day()))
	d.endHour.SetText(next.Format("03"))
	d.endMinute.SetText(next.Format("04"))
	d.endPeriod.SetText(next.Format("PM"))
	d.endCalendar = gtk.NewCalendar()
	d.endCalendar.SelectDay(glibv2.NewDateTimeLocal(next.Year(), int(next.Month()), next.Day(), 12, 0, 0))
	d.endCalendar.ConnectDaySelected(func() {
		d.endYear.SetText(strconv.Itoa(d.endCalendar.Year()))
		d.endMonth.SetText(view.MonthName(time.Month(d.endCalendar.Month() + 1)))
		d.endDay.SetText(strconv.Itoa(d.endCalendar.Day()))
		d.edited()
	})
	for _, entry := range []*gtk.Entry{d.endYear, d.endMonth, d.endDay, d.endHour, d.endMinute, d.endPeriod} {
		entry.SetHExpand(false)
		resize := func() {
			n := max(2, utf8.RuneCountInString(entry.Text())) + 1
			entry.SetWidthChars(n)
			entry.SetMaxWidthChars(n)
		}
		resize()
		entry.ConnectChanged(func() { resize(); d.edited() })
	}
	dateFields := gtk.NewBox(gtk.OrientationHorizontal, 4)
	dateFields.AddCSSClass("poll-end-fields")
	for _, w := range []gtk.Widgetter{d.endDay, d.endMonth, d.endYear} {
		dateFields.Append(w)
	}
	calendarBtn := gtk.NewButton()
	calendarBtn.SetChild(newIcon(iconSearchCalendar, 18, ""))
	setAccessibleLabel(calendarBtn, i18n.T("Choose end date"))
	calendarPop := guardPopover(gtk.NewPopover())
	calendarPop.AddCSSClass("poll-end-popover")
	calendarPop.SetHasArrow(false)
	calendarPop.SetChild(d.endCalendar)
	calendarPop.SetParent(calendarBtn)
	calendarBtn.ConnectClicked(func() {
		if d.validEndDate() {
			y, _ := strconv.Atoi(d.endYear.Text())
			m := d.endMonthNumber()
			day, _ := strconv.Atoi(d.endDay.Text())
			d.endCalendar.SelectDay(glibv2.NewDateTimeLocal(y, m, day, 12, 0, 0))
		}
		showPopover(calendarPop)
	})
	timeFields := gtk.NewBox(gtk.OrientationHorizontal, 4)
	timeFields.AddCSSClass("poll-end-fields")
	timeFields.Append(d.endHour)
	separator := gtk.NewLabel(":")
	separator.SetVAlign(gtk.AlignCenter)
	timeFields.Append(separator)
	timeFields.Append(d.endMinute)
	timeFields.Append(d.endPeriod)
	pickerHour, pickerMinute := gtk.NewListBox(), gtk.NewListBox()
	for _, cfg := range []struct {
		list *gtk.ListBox
		n    int
	}{{pickerHour, 24}, {pickerMinute, 60}} {
		cfg.list.AddCSSClass("poll-time-list")
		for i := range cfg.n {
			row := gtk.NewListBoxRow()
			row.SetChild(gtk.NewLabel(fmt.Sprintf("%02d", i)))
			cfg.list.Append(row)
		}
	}
	hourScroll, minuteScroll := gtk.NewScrolledWindow(), gtk.NewScrolledWindow()
	hourScroll.SetChild(pickerHour)
	minuteScroll.SetChild(pickerMinute)
	hourScroll.SetSizeRequest(84, 220)
	minuteScroll.SetSizeRequest(84, 220)
	pickerRow := gtk.NewBox(gtk.OrientationHorizontal, 4)
	for _, cfg := range []struct {
		title  string
		scroll *gtk.ScrolledWindow
	}{{i18n.T("Hour"), hourScroll}, {i18n.T("Minute"), minuteScroll}} {
		col := gtk.NewBox(gtk.OrientationVertical, 4)
		title := gtk.NewLabel(cfg.title)
		title.AddCSSClass("poll-time-title")
		col.Append(title)
		col.Append(cfg.scroll)
		pickerRow.Append(col)
	}
	timePop := guardPopover(gtk.NewPopover())
	timePop.AddCSSClass("poll-end-popover")
	timePop.SetHasArrow(false)
	timePop.SetChild(pickerRow)
	pickerHour.ConnectRowSelected(func(row *gtk.ListBoxRow) {
		if row == nil {
			return
		}
		hour := row.Index()
		d.endHour.SetText(fmt.Sprintf("%02d", (hour+11)%12+1))
		if hour < 12 {
			d.endPeriod.SetText("AM")
		} else {
			d.endPeriod.SetText("PM")
		}
	})
	pickerMinute.ConnectRowSelected(func(row *gtk.ListBoxRow) {
		if row != nil {
			d.endMinute.SetText(fmt.Sprintf("%02d", row.Index()))
		}
	})
	clockBtn := gtk.NewButton()
	clockBtn.SetChild(newIcon(iconComposerClock, 18, ""))
	setAccessibleLabel(clockBtn, i18n.T("Choose end time"))
	timePop.SetParent(clockBtn)
	clockBtn.ConnectClicked(func() {
		hour, minute := 12, 0
		if end := d.endTime(); !end.IsZero() {
			hour, minute = end.Hour(), end.Minute()
		}
		pickerHour.SelectRow(pickerHour.RowAtIndex(hour))
		pickerMinute.SelectRow(pickerMinute.RowAtIndex(minute))
		showPopover(timePop)
		afterMain(0, func() {
			if timePop.IsVisible() {
				hourScroll.VAdjustment().SetValue(float64(max(0, hour*36-90)))
				minuteScroll.VAdjustment().SetValue(float64(max(0, minute*36-90)))
			}
		})
	})
	d.endBox = gtk.NewBox(gtk.OrientationHorizontal, 4)
	d.endBox.AddCSSClass("poll-end-row")
	d.endBox.Append(dateFields)
	d.endBox.Append(calendarBtn)
	d.endBox.Append(timeFields)
	d.endBox.Append(clockBtn)

	d.errLabel = gtk.NewLabel("")
	d.errLabel.AddCSSClass("poll-error")
	d.errLabel.SetXAlign(0)
	d.errLabel.SetWrap(true)
	d.errLabel.SetWrapMode(pango.WrapWordChar)

	d.cancel = gtk.NewButtonWithLabel(i18n.T("Cancel"))
	d.cancel.AddCSSClass("poll-dialog-cancel")
	d.cancel.ConnectClicked(d.close)
	d.send = gtk.NewButtonWithLabel(i18n.T("Send poll"))
	d.send.AddCSSClass("poll-dialog-send")
	d.send.ConnectClicked(d.submit)
	buttons := gtk.NewBox(gtk.OrientationHorizontal, 8)
	buttons.AddCSSClass("poll-dialog-buttons")
	d.cancel.SetHExpand(true)
	d.cancel.SetHAlign(gtk.AlignEnd)
	buttons.Append(d.cancel)
	buttons.Append(d.send)

	card := pollNewDialogBox()
	card.AddCSSClass("poll-dialog")
	pollA11yLabel(card, i18n.T("Create poll"))
	card.SetSizeRequest(448, -1)
	card.Append(title)
	card.Append(questionLabel)
	card.Append(questionRow)
	card.Append(options)
	card.Append(scroll)
	card.Append(d.addBtn)
	card.Append(d.multiple)
	card.Append(d.hideNames)
	card.Append(d.endEnabled)
	card.Append(d.endBox)
	card.Append(d.errLabel)
	card.Append(buttons)
	return card
}

// addOption appends an option row (focus: focus its entry).
func (d *pollDialog) addOption(focus bool) {
	if len(d.opts) >= pollDialogMaxOptions {
		return
	}
	o := &pollDialogOption{}
	o.entry = gtk.NewEntry()
	o.entry.AddCSSClass("poll-dialog-entry")
	o.entry.SetHExpand(true)
	o.entry.SetMaxLength(pollOptionMaxChars)
	o.entry.ConnectChanged(d.edited)
	o.entry.ConnectActivate(func() { d.optionActivated(o) })
	o.emoji = d.emojiButton(o.entry)
	o.remove = gtk.NewButton()
	o.remove.SetChild(newIcon(iconSidePanelClose, 18, ""))
	o.remove.SetVAlign(gtk.AlignCenter)
	o.remove.AddCSSClass("poll-dialog-remove")
	o.remove.SetTooltipText(i18n.T("Remove option"))
	pollA11yLabel(o.remove, i18n.T("Remove option"))
	o.remove.ConnectClicked(func() { d.removeOption(o) })
	o.row = gtk.NewBox(gtk.OrientationHorizontal, 8)
	o.row.Append(o.entry)
	o.row.Append(o.emoji)
	o.row.Append(o.remove)
	d.optBox.Append(o.row)
	d.opts = append(d.opts, o)
	if d.addBtn != nil {
		d.typed = true
		d.update()
	}
	if focus {
		o.entry.GrabFocus()
	}
}

// removeOption drops o (never below two options).
func (d *pollDialog) removeOption(o *pollDialogOption) {
	i := slices.Index(d.opts, o)
	if i < 0 || len(d.opts) <= pollDialogMinOptions {
		return
	}
	d.optBox.Remove(o.row)
	d.opts = slices.Delete(slices.Clone(d.opts), i, i+1)
	d.typed = true
	d.update()
}

// optionActivated: Enter in the last option adds one, else moves on.
func (d *pollDialog) optionActivated(o *pollDialogOption) {
	i := slices.Index(d.opts, o)
	switch {
	case i < 0:
	case i == len(d.opts)-1:
		d.addOption(true)
	default:
		d.opts[i+1].entry.GrabFocus()
	}
}

func (d *pollDialog) edited() {
	d.typed = true
	d.sendErr = ""
	d.update()
}

// fields returns the question, option texts and multiple flag.
func (d *pollDialog) fields() (string, []string, bool) {
	opts := make([]string, len(d.opts))
	for i, o := range d.opts {
		opts[i] = o.entry.Text()
	}
	return d.question.Text(), opts, d.multiple.Active()
}

// update syncs placeholders, buttons and the error line with the fields.
func (d *pollDialog) update() {
	_, opts, _ := d.fields()
	editable := !d.sending
	d.count.SetText(fmt.Sprintf("%d / %d", len(d.opts), pollDialogMaxOptions))
	for i, o := range d.opts {
		o.entry.SetPlaceholderText(i18n.Tf("Option %d", i+1))
		o.entry.SetSensitive(editable)
		o.emoji.SetSensitive(editable)
		o.remove.SetVisible(len(d.opts) > pollDialogMinOptions)
		o.remove.SetSensitive(editable)
	}
	d.question.SetSensitive(editable)
	d.questionEmoji.SetSensitive(editable)
	d.multiple.SetSensitive(editable)
	d.hideNames.SetSensitive(editable)
	d.endEnabled.SetSensitive(editable)
	d.endBox.SetVisible(d.endEnabled.Active())
	d.endBox.SetSensitive(editable)
	d.endCalendar.SetSensitive(editable)
	d.endHour.SetSensitive(editable)
	d.endMinute.SetSensitive(editable)
	d.addBtn.SetSensitive(editable)
	d.addBtn.SetVisible(len(d.opts) < pollDialogMaxOptions)
	_, err := d.draft()
	d.send.SetSensitive(err == nil && !d.sending)
	if d.sending {
		d.send.SetLabel(i18n.T("Sending…"))
	} else {
		d.send.SetLabel(i18n.T("Send poll"))
	}
	msg := d.sendErr
	if msg == "" && d.typed && d.endEnabled.Active() && err != nil {
		msg = i18n.T("Choose a valid future end time")
	}
	if msg == "" && d.typed && view.PollDuplicateOptions(opts) {
		msg = i18n.T("Options must be different")
	}
	d.errLabel.SetText(msg)
	d.errLabel.SetVisible(msg != "")
}

func (d *pollDialog) draft() (model.NewPoll, error) {
	p, err := view.PollDraft(d.fields())
	if err != nil {
		return p, err
	}
	p.HideVoterNames = d.hideNames.Active()
	if d.endEnabled.Active() {
		p.EndTime = d.endTime()
		if p.EndTime.IsZero() {
			return p, fmt.Errorf("%w: invalid end time", model.ErrInvalid)
		}
	}
	return p, p.Validate()
}

func (d *pollDialog) validEndDate() bool {
	y, ey := strconv.Atoi(d.endYear.Text())
	m := d.endMonthNumber()
	day, ed := strconv.Atoi(d.endDay.Text())
	if ey != nil || ed != nil || y < 1 || y > 9999 || m < 1 || day < 1 || day > 31 {
		return false
	}
	t := time.Date(y, time.Month(m), day, 12, 0, 0, 0, time.Local)
	return t.Year() == y && int(t.Month()) == m && t.Day() == day
}

func (d *pollDialog) endMonthNumber() int {
	for m := time.January; m <= time.December; m++ {
		if strings.EqualFold(strings.TrimSpace(d.endMonth.Text()), view.MonthName(m)) {
			return int(m)
		}
	}
	return 0
}

func (d *pollDialog) endTime() time.Time {
	if !d.validEndDate() {
		return time.Time{}
	}
	h, eh := strconv.Atoi(d.endHour.Text())
	minute, em := strconv.Atoi(d.endMinute.Text())
	period := strings.ToUpper(strings.TrimSpace(d.endPeriod.Text()))
	if eh != nil || em != nil || h < 1 || h > 12 || minute < 0 || minute > 59 || (period != "AM" && period != "PM") {
		return time.Time{}
	}
	h %= 12
	if period == "PM" {
		h += 12
	}
	y, _ := strconv.Atoi(d.endYear.Text())
	m := d.endMonthNumber()
	day, _ := strconv.Atoi(d.endDay.Text())
	return time.Date(y, time.Month(m), day, h, minute, 0, 0, time.Local)
}

func (d *pollDialog) emojiButton(entry *gtk.Entry) *gtk.Button {
	return entryEmojiButton(d.h, entry, func() bool { return d.closed || d.sending }, "poll-dialog-emoji")
}

func entryEmojiButton(h *Host, entry *gtk.Entry, blocked func() bool, class string) *gtk.Button {
	return emojiPopoverButton(h, class, func(seq string) {
		if blocked() {
			return
		}
		pos := entry.Position()
		if start, end, ok := entry.SelectionBounds(); ok {
			entry.Buffer().DeleteText(uint(start), end-start)
			pos = start
		}
		inserted := entry.Buffer().InsertText(uint(pos), seq, utf8.RuneCountInString(seq))
		entry.SetPosition(pos + int(inserted))
		entry.GrabFocus()
	})
}

func emojiPopoverButton(h *Host, class string, pick func(string)) *gtk.Button {
	btn := gtk.NewButton()
	btn.AddCSSClass(class)
	btn.SetChild(newIcon(iconPollEmoji, 20, ""))
	btn.SetTooltipText(i18n.T("Insert emoji"))
	setAccessibleLabel(btn, i18n.T("Insert emoji"))
	var pop *gtk.Popover
	var tray *emojiTray
	btn.ConnectClicked(func() {
		if pop == nil {
			tray = newEmojiTray(h, func(seq string) {
				pop.Popdown()
				pick(seq)
			})
			pop = guardPopover(gtk.NewPopover())
			pop.AddCSSClass("emoji-popover") // the tray is the frame
			pop.SetHasArrow(false)
			pop.SetChild(tray.Root())
			btn.ConnectUnmap(func() {
				if pop.Parent() != nil {
					pop.Popdown()
					pop.Unparent()
				}
			})
			tray.onEscape = pop.Popdown
			pop.ConnectClosed(tray.Reset)
		}
		if pop.IsVisible() {
			pop.Popdown()
			return
		}
		if pop.Parent() == nil {
			pop.SetParent(btn)
		}
		tray.prepare(360)
		showPopover(pop)
	})
	return btn
}

// submit sends the poll off the main thread; the dialog closes on success.
func (d *pollDialog) submit() {
	if d.sending || d.closed {
		return
	}
	p, err := d.draft()
	if err != nil {
		return
	}
	ps, ok := d.h.Backend().(model.PollService)
	if !ok {
		d.sendErr = pollSendError(model.ErrUnsupported)
		d.update()
		return
	}
	d.sending, d.sendErr = true, ""
	d.update()
	c, chatID := d.h.Context(), d.chat.ID
	go func() {
		ctx, cancel := context.WithTimeout(c.Ctx, pollVoteTimeout)
		defer cancel()
		_, err := ps.SendPoll(ctx, chatID, p)
		c.Post(func() { d.sent(err) })
	}()
}

func (d *pollDialog) sent(err error) {
	if d.closed {
		// Closed (Escape, scrim, Cancel) while sending: a failure must
		// not vanish with the dialog.
		if err != nil {
			d.h.Toast(pollSendError(err))
		}
		return
	}
	d.sending = false
	if err != nil {
		d.sendErr = pollSendError(err)
		d.update()
		return
	}
	d.close()
}

func (d *pollDialog) close() { d.modal.close() }

// pollSendError is the dialog's error line for a failed SendPoll.
func pollSendError(err error) string {
	switch {
	case errors.Is(err, model.ErrInvalid):
		return i18n.T("Check the question and the options")
	case isOffline(err):
		return i18n.T("You're offline")
	}
	return i18n.T("Couldn't send the poll")
}
