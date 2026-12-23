package gtkui

import (
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/view"
)

// The date range popover of the search panel (master DateRangeCalendar.tsx):
// "From" and "Through" toggles showing the chosen days, a calendar, "Clear
// dates" and "Done". Picking the start moves to the end (an earlier end is
// cleared); picking the end closes the popover. Future days, and an end
// before the start, are refused: the calendar goes back to the shown day.
// GtkCalendar has no range mode, so the range's days are marked.

// datePicker is the panel's date popover, built on first open.
type datePicker struct {
	p          *msgSearchPanel
	pop        *gtk.Popover
	fromBtn    *gtk.ToggleButton
	throughBtn *gtk.ToggleButton
	fromVal    *gtk.Label
	throughVal *gtk.Label
	cal        *gtk.Calendar
	mode       dateMode
	shown      view.CivilDate // the day the calendar shows selected
	syncing    bool           // the calendar is being changed by the picker
}

func newDatePicker(p *msgSearchPanel) *datePicker { return &datePicker{p: p} }

func (dp *datePicker) build() {
	dp.fromBtn, dp.fromVal = newDateEndToggle(i18n.T("From"))
	dp.throughBtn, dp.throughVal = newDateEndToggle(i18n.T("Through"))
	dp.throughBtn.SetGroup(dp.fromBtn)
	dp.fromBtn.ConnectToggled(func() { dp.toggled(dp.fromBtn, pickFrom) })
	dp.throughBtn.ConnectToggled(func() { dp.toggled(dp.throughBtn, pickThrough) })
	ends := gtk.NewBox(gtk.OrientationHorizontal, 6)
	ends.SetHomogeneous(true)
	ends.Append(dp.fromBtn)
	ends.Append(dp.throughBtn)

	dp.cal = gtk.NewCalendar()
	dp.cal.AddCSSClass("msg-search-calendar")
	dp.cal.ConnectDaySelected(dp.daySelected)
	for _, connect := range []func(func()) coreglib.SignalHandle{dp.cal.ConnectNextMonth, dp.cal.ConnectPrevMonth,
		dp.cal.ConnectNextYear, dp.cal.ConnectPrevYear} {
		connect(dp.mark)
	}

	clear := gtk.NewButtonWithLabel(i18n.T("Clear dates"))
	clear.AddCSSClass("msg-search-dates-clear")
	clear.ConnectClicked(func() { dp.p.clearDates() })
	done := gtk.NewButtonWithLabel(i18n.T("Done"))
	done.AddCSSClass("msg-search-dates-done")
	done.ConnectClicked(func() { dp.pop.Popdown() })
	// The confirm dialog's buttons: Cancel-like and the default one.
	done.AddCSSClass("info-dialog-confirm")
	buttons := gtk.NewBox(gtk.OrientationHorizontal, 6)
	buttons.AddCSSClass("info-dialog-buttons")
	buttons.SetHAlign(gtk.AlignEnd)
	buttons.Append(clear)
	buttons.Append(done)

	box := gtk.NewBox(gtk.OrientationVertical, 8)
	box.AddCSSClass("msg-search-pop")
	box.Append(ends)
	box.Append(dp.cal)
	box.Append(buttons)

	dp.pop = guardPopover(gtk.NewPopover())
	dp.pop.AddCSSClass("msg-search-popover")
	dp.pop.SetHasArrow(false)
	dp.pop.SetChild(box)
	dp.pop.SetParent(dp.p.dateBtn)
}

// newDateEndToggle is a range end's toggle: its name (translated) over the
// chosen day.
func newDateEndToggle(name string) (*gtk.ToggleButton, *gtk.Label) {
	title := gtk.NewLabel(name)
	title.AddCSSClass("msg-search-end-name")
	val := gtk.NewLabel("")
	val.AddCSSClass("msg-search-end-value")
	box := gtk.NewBox(gtk.OrientationVertical, 0)
	box.Append(title)
	box.Append(val)
	b := gtk.NewToggleButton()
	b.AddCSSClass("msg-search-end")
	b.SetChild(box)
	return b, val
}

// open shows the popover editing the start.
func (dp *datePicker) open() {
	if dp.p.closed {
		return
	}
	if dp.pop == nil {
		dp.build()
	}
	dp.mode = pickFrom
	dp.sync()
	showPopover(dp.pop)
}

// toggled switches the end being picked.
func (dp *datePicker) toggled(b *gtk.ToggleButton, mode dateMode) {
	if dp.syncing || !b.Active() {
		return
	}
	dp.mode = mode
	dp.sync()
}

// today is the newest pickable day (local).
func (dp *datePicker) today() view.CivilDate { return view.DateOf(dp.p.now()) }

// sync shows the range: toggles, their days, the calendar on the end being
// picked (else on the other end, else today) and the marked days.
func (dp *datePicker) sync() {
	if dp.pop == nil {
		return
	}
	dp.syncing = true
	defer func() { dp.syncing = false }()
	f := dp.p.filters
	dp.fromBtn.SetActive(dp.mode == pickFrom)
	dp.throughBtn.SetActive(dp.mode == pickThrough)
	dp.fromVal.SetText(dateEndLabel(f.from))
	dp.throughVal.SetText(dateEndLabel(f.through))
	day, other := f.from, f.through
	if dp.mode == pickThrough {
		day, other = f.through, f.from
	}
	if day.IsZero() {
		day = other // near the chosen end
	}
	if day.IsZero() {
		day = dp.today()
	}
	dp.selectDay(day)
	dp.mark()
}

// selectDay shows day selected without treating it as a pick.
func (dp *datePicker) selectDay(day view.CivilDate) {
	was := dp.syncing
	dp.syncing = true
	dp.cal.SelectDay(glib.NewDateTimeLocal(day.Year, int(day.Month), day.Day, 12, 0, 0))
	dp.syncing = was
	dp.shown = day
}

// calendarDay is the day the calendar has selected.
func (dp *datePicker) calendarDay() view.CivilDate {
	return view.CivilDate{Year: dp.cal.Year(), Month: time.Month(dp.cal.Month() + 1), Day: dp.cal.Day()}
}

// daySelected applies a day the user picked (dateRange.pick).
func (dp *datePicker) daySelected() {
	if dp.syncing || dp.p.closed {
		return
	}
	f := &dp.p.filters
	r, mode, ok, done := dateRange{f.from, f.through}.pick(dp.calendarDay(), dp.mode, dp.today())
	if !ok {
		dp.selectDay(dp.shown) // refused: back to the shown day
		dp.mark()
		return
	}
	f.from, f.through = r.from, r.through
	dp.mode = mode
	dp.sync()
	dp.p.filtersChanged()
	if done {
		dp.pop.Popdown()
	}
}

// mark marks the range's days of the month the calendar shows.
func (dp *datePicker) mark() {
	if dp.pop == nil {
		return
	}
	dp.cal.ClearMarks()
	f := dp.p.filters
	for _, d := range (dateRange{f.from, f.through}).markedDays(dp.cal.Year(), time.Month(dp.cal.Month()+1)) {
		dp.cal.MarkDay(uint(d))
	}
}

// release pops the popover down and detaches it (panel closed); it
// returns the popover's content for releaseGoHandlers (nil = none).
func (dp *datePicker) release() gtk.Widgetter {
	if dp.pop == nil {
		return nil
	}
	content := dp.pop.Child()
	dp.pop.Popdown()
	dp.pop.Unparent()
	dp.pop = nil
	return content
}
