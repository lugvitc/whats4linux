package gtkui

// The building blocks of the settings screens (React components/settings:
// SettingButtonDesc + ToggleButton, DropDown, SimpleIconTitle, and
// KeyBoardShortCuts' SingleShortcut). Main thread only.

import (
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/model"
)

// settingsToggle is a titled switch with a description
// (SettingButtonDesc).
type settingsToggle struct {
	root    *gtk.Box
	title   *gtk.Label
	desc    *gtk.Label
	sw      *gtk.Switch
	toggled func(on bool)
	quiet   bool // Set in progress: do not fire toggled
	busy    bool
}

// newSettingsRowText keeps labels and secondary text aligned across controls.
func newSettingsRowText(title, desc string) (*gtk.Box, *gtk.Label, *gtk.Label) {
	text := gtk.NewBox(gtk.OrientationVertical, 4)
	text.SetHExpand(true)
	l := gtk.NewLabel(title)
	l.AddCSSClass("settings-row-title")
	l.SetXAlign(0)
	l.SetWrap(true)
	text.Append(l)
	sub := gtk.NewLabel(desc)
	sub.AddCSSClass("settings-row-desc")
	sub.SetXAlign(0)
	sub.SetWrap(true)
	sub.SetWrapMode(pango.WrapWordChar)
	sub.SetVisible(desc != "")
	text.Append(sub)
	return text, l, sub
}

// newSettingsToggle builds a toggle row; toggled runs when the user flips
// the switch (not for Set). title and desc are already translated (desc
// "" hides the description).
func newSettingsToggle(title, desc string, on bool, toggled func(on bool)) *settingsToggle {
	t := &settingsToggle{toggled: toggled}
	t.root = gtk.NewBox(gtk.OrientationHorizontal, 24)
	t.root.AddCSSClass("settings-toggle")

	text, l, sub := newSettingsRowText(title, desc)
	t.title, t.desc = l, sub
	t.root.Append(text)

	t.sw = gtk.NewSwitch()
	t.sw.AddCSSClass("settings-switch")
	t.sw.SetVAlign(gtk.AlignCenter)
	t.sw.SetActive(on)
	t.sw.SetTooltipText(title)
	settingsA11yLabelledBy(t.sw, t.title)
	t.sw.ConnectStateSet(func(state bool) bool {
		if t.quiet {
			return false
		}
		if t.busy { // refuse while a save runs: put the switch back
			t.quiet = true
			t.sw.SetActive(!state)
			t.quiet = false
			return true
		}
		if t.toggled != nil {
			safeCall("settings toggle "+title, func() { t.toggled(state) })
		}
		return false
	})
	t.root.Append(t.sw)
	return t
}

// Set shows on without firing toggled.
func (t *settingsToggle) Set(on bool) {
	if t.sw.Active() == on && t.sw.State() == on {
		return
	}
	t.quiet = true
	t.sw.SetActive(on)
	t.sw.SetState(on)
	t.quiet = false
}

// SetBusy makes the switch inert while a save runs.
func (t *settingsToggle) SetBusy(busy bool) {
	t.busy = busy
	t.sw.SetSensitive(!busy)
	if busy {
		t.root.AddCSSClass("busy")
	} else {
		t.root.RemoveCSSClass("busy")
	}
}

// Widget is the row.
func (t *settingsToggle) Widget() gtk.Widgetter { return t.root }

// settingsDropdown is a titled dropdown (DropDown).
type settingsDropdown struct {
	root    *gtk.Box
	dd      *gtk.DropDown
	changed func(i int)
	quiet   bool
}

// newSettingsDropdown builds a dropdown of labels (translated) with
// selected chosen; changed runs when the user picks another entry.
func newSettingsDropdown(title string, labels []string, selected int, changed func(i int)) *settingsDropdown {
	d := &settingsDropdown{changed: changed}
	d.root = gtk.NewBox(gtk.OrientationVertical, 8)
	d.root.AddCSSClass("settings-dropdown")
	l := gtk.NewLabel(title)
	l.AddCSSClass("settings-dropdown-title")
	l.SetXAlign(0)
	d.root.Append(l)
	d.dd = gtk.NewDropDownFromStrings(labels)
	d.dd.AddCSSClass("settings-dropdown-button")
	d.dd.SetHAlign(gtk.AlignFill)
	d.dd.SetTooltipText(title)
	d.dd.SetFactory(&settingsEllipsizeFactory().ListItemFactory) // the button: ellipsized
	d.dd.SetListFactory(&settingsWrapFactory().ListItemFactory)  // the popup: whole labels
	settingsA11yLabelledBy(d.dd, l)
	d.Set(selected)
	d.dd.NotifyProperty("selected", func() {
		if d.quiet || d.changed == nil {
			return
		}
		i := int(d.dd.Selected())
		if i < 0 || i >= len(labels) {
			return
		}
		safeCall("settings dropdown "+title, func() { d.changed(i) })
	})
	d.root.Append(d.dd)
	return d
}

// Set selects entry i without firing changed (out of range: none).
func (d *settingsDropdown) Set(i int) {
	d.quiet = true
	if i < 0 {
		d.dd.SetSelected(gtk.INVALID_LIST_POSITION)
	} else {
		d.dd.SetSelected(uint(i))
	}
	d.quiet = false
}

// Selected is the selected index (-1 = none).
func (d *settingsDropdown) Selected() int {
	s := d.dd.Selected()
	if s == gtk.INVALID_LIST_POSITION {
		return -1
	}
	return int(s)
}

// Widget is the row.
func (d *settingsDropdown) Widget() gtk.Widgetter { return d.root }

// A nil action makes the row informational, with no navigation affordance.
func newSettingsLink(icon iconDef, title string, activate func()) gtk.Widgetter {
	row := gtk.NewBox(gtk.OrientationHorizontal, 14)
	row.Append(newIcon(icon, 22, "settings-link-icon"))
	l := gtk.NewLabel(title)
	l.AddCSSClass("settings-link-title")
	l.SetXAlign(0)
	l.SetWrap(true)
	l.SetHExpand(true)
	row.Append(l)
	if activate == nil {
		row.AddCSSClass("settings-link")
		row.AddCSSClass("static")
		return row
	}
	return settingsLinkButton(row, title, activate)
}

// newSettingsDetailLink shows a value that may arrive after the screen opens.
func newSettingsDetailLink(title, desc string, activate func()) (*gtk.Button, *gtk.Label) {
	row := gtk.NewBox(gtk.OrientationHorizontal, 14)
	text, _, sub := newSettingsRowText(title, desc)
	row.Append(text)
	b := settingsLinkButton(row, title, activate)
	b.AddCSSClass("settings-detail")
	return b, sub
}

func settingsLinkButton(row *gtk.Box, title string, activate func()) *gtk.Button {
	b := gtk.NewButton()
	row.Append(newIcon(iconLightboxNext, 18, "settings-link-icon"))
	b.AddCSSClass("settings-link")
	b.AddCSSClass("flat")
	b.SetCursorFromName("pointer")
	b.SetChild(row)
	b.ConnectClicked(func() { safeCall("settings link "+title, activate) })
	return b
}

// newSettingsHeading is a section heading.
func newSettingsHeading(text string) gtk.Widgetter {
	l := gtk.NewLabel(text)
	l.AddCSSClass("settings-heading")
	l.SetXAlign(0)
	l.SetWrap(true)
	return l
}

// newSettingsParagraph is a wrapped body text.
func newSettingsParagraph(text string) *gtk.Label {
	l := gtk.NewLabel(text)
	l.AddCSSClass("settings-paragraph")
	l.SetXAlign(0)
	l.SetWrap(true)
	return l
}

// newSettingsKeycaps shows keys as key caps (SingleShortcut).
func newSettingsKeycaps(keys []string) gtk.Widgetter {
	box := gtk.NewBox(gtk.OrientationHorizontal, 4)
	box.AddCSSClass("settings-keycaps")
	for _, k := range keys {
		l := gtk.NewLabel(k)
		l.AddCSSClass("shortcut-key")
		box.Append(l)
	}
	return box
}

// newSettingsColumn is the vertical box a screen puts its rows in.
func newSettingsColumn(class string) *gtk.Box {
	b := gtk.NewBox(gtk.OrientationVertical, 16)
	b.AddCSSClass("settings-screen")
	if class != "" {
		b.AddCSSClass(class)
	}
	return b
}

// settingsToggleOpts tunes a bound toggle.
type settingsToggleOpts struct {
	network bool               // inert while saving (privacy: a server round trip)
	errText func(error) string // failure toast (nil = settingsSaveError)
}

// toggle builds a toggle bound to one bool field (title and desc
// translated): get reads it, set writes it. Flipping it updates the preferences; later changes (a
// revert, the tray, an external save) update the switch without firing.
func (sc *settingsCtx) toggle(title, desc string, get func(model.Settings) bool, set func(*model.Settings, bool), opts settingsToggleOpts) *settingsToggle {
	var t *settingsToggle
	t = newSettingsToggle(title, desc, get(sc.Prefs.Current()), func(on bool) {
		var busy func(bool)
		if opts.network {
			busy = t.SetBusy
		}
		sc.Prefs.UpdateWith(func(s model.Settings) model.Settings {
			set(&s, on)
			return s
		}, busy, opts.errText)
		// A refused change (equal, or reverted at once) shows the truth.
		t.Set(get(sc.Prefs.Current()))
	})
	stop := sc.Host.OnPrefsChanged(func(s model.Settings) { t.Set(get(s)) })
	sc.OnLeave(stop)
	return t
}

// dropdown builds a dropdown bound to a setting: labels are the
// (translated) choices, index maps the settings to the selected entry
// (-1 = none) and set writes choice i.
func (sc *settingsCtx) dropdown(title string, labels []string, index func(model.Settings) int, set func(*model.Settings, int)) *settingsDropdown {
	d := newSettingsDropdown(title, labels, index(sc.Prefs.Current()), func(i int) {
		sc.Prefs.Update(func(s model.Settings) model.Settings {
			set(&s, i)
			return s
		}, nil)
	})
	stop := sc.Host.OnPrefsChanged(func(s model.Settings) {
		if i := index(s); i != d.Selected() {
			d.Set(i)
		}
	})
	sc.OnLeave(stop)
	return d
}

// settingsEllipsizeFactory renders a string item as a label that
// ellipsizes, so a dropdown can shrink in narrow windows.
func settingsEllipsizeFactory() *gtk.SignalListItemFactory {
	return settingsLabelFactory(func(l *gtk.Label) {
		l.SetEllipsize(pango.EllipsizeEnd)
		l.SetWidthChars(1)
	})
}

// settingsWrapFactory renders a string item as a wrapping label (the
// dropdown popup) with a check mark on the selected entry.
func settingsWrapFactory() *gtk.SignalListItemFactory { return settingsPickFactory() }

// settingsLabelFactory renders string items as start-aligned labels
// configured by setup.
func settingsLabelFactory(setup func(*gtk.Label)) *gtk.SignalListItemFactory {
	f := gtk.NewSignalListItemFactory()
	f.ConnectSetup(func(obj *coreglib.Object) {
		if item := listItem(obj); item != nil {
			l := gtk.NewLabel("")
			l.SetXAlign(0)
			setup(l)
			item.SetChild(l)
		}
	})
	f.ConnectBind(func(obj *coreglib.Object) {
		item := listItem(obj)
		if item == nil || item.Child() == nil {
			return
		}
		l, ok := gtk.BaseWidget(item.Child()).Cast().(*gtk.Label)
		so := stringObject(item.Item())
		if ok && so != nil {
			l.SetText(so.String())
		}
	})
	return f
}
