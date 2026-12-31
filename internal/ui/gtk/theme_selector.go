package gtkui

// The theme colour selector (React ComponentColorSelector.tsx): pick a
// component group, edit its colours for the current theme (hex entry +
// colour dialog button), watch a live preview, then "Save Settings" or
// "Reset to Defaults". The draft is applied live as the
// "theme-colors-draft" CSS layer; leaving the screen or the page drops
// it. Text colours too close to their background (WCAG AA 4.5:1) are
// flagged but may still be saved, as in React. Main thread only.

import (
	"log"
	"maps"
	"slices"
	"strings"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// themeSelNoPreview names the preview shown with no group selected.
const themeSelNoPreview = "none"

// themeSelKey is the Host.Ext key of the open selector.
const themeSelKey = "m6.theme-selector"

// themeSelGap is the space between a column and the divider next to it.
const themeSelGap = 12

// Texts of the selector (React ComponentColorSelector).
const (
	themeSelHeading     = "Customize colors"
	themeSelPlaceholder = "Select a component"
	themeSelPick        = "Pick a component to start editing"
	themeSelLive        = "Live preview"
	themeSelSave        = "Save settings"
	themeSelReset       = "Reset to defaults"
	themeSelInvalid     = "Colours that aren't #rgb, #rrggbb or #rrggbbaa were not saved"
	themeSelChooseTitle = "Choose a colour"
)

// themeSelRow is one label's editor.
type themeSelRow struct {
	label string
	entry *gtk.Entry
	btn   *gtk.ColorDialogButton
	quiet bool // the code is setting the button
}

// themeSelector is one open selector.
type themeSelector struct {
	sc   *settingsCtx
	h    *Host
	root *gtk.Box

	group string            // "" = none selected
	draft map[string]string // the group's labels (both themes) → text
	dark  bool              // labels shown for the dark theme

	groupDD *gtk.DropDown
	actions *gtk.Box
	hint    *gtk.Label
	editor  *gtk.Box
	title   *gtk.Label
	rowsBox *gtk.Box
	rows    map[string]*themeSelRow
	warn    *gtk.Label
	preview *gtk.Stack

	draftCSS string
	closed   bool
}

// newThemeSelector builds the selector card.
func newThemeSelector(sc *settingsCtx) gtk.Widgetter { return newThemeSelectorState(sc).root }

func newThemeSelectorState(sc *settingsCtx) *themeSelector {
	s := &themeSelector{sc: sc, h: sc.Host, dark: themeSelIsDark(sc.Host), rows: map[string]*themeSelRow{}}
	// Three equal columns, or one under the other where the screen is too
	// narrow for them (a small window, a large UI scale).
	s.root = newReflowColumns(themeSelGap, s.buildLeft(), s.buildMiddle(), s.buildPreview())
	s.root.AddCSSClass("themesel")

	stop := sc.Host.OnPrefsChanged(s.prefsChanged)
	stopScheme := themeSelFollowScheme(sc.Host, s.followScheme)
	sc.OnLeave(func() {
		stop()
		stopScheme()
		s.leave()
	})
	if sc.Host.ext == nil {
		sc.Host.ext = map[string]any{}
	}
	sc.Host.ext[themeSelKey] = s
	return s
}

// openThemeSelector is the selector on screen (nil = none).
func openThemeSelector(h *Host) *themeSelector {
	s, _ := h.Ext(themeSelKey, nil).(*themeSelector)
	if s == nil || s.closed {
		return nil
	}
	return s
}

// themeSelFollowScheme calls f whenever the window's classes change,
// which covers every light/dark flip — a desktop scheme change in
// "system" mode and Ctrl+Shift+D under a forced --theme included, not
// only preference changes: the theme puts the "dark" class on the window
// (theme.go). stop disconnects.
func themeSelFollowScheme(h *Host, f func()) (stop func()) {
	w := h.Window()
	if w == nil {
		return func() {}
	}
	id := w.NotifyProperty("css-classes", f)
	return func() { w.HandlerDisconnect(id) }
}

// themeSelIsDark reports the effective theme.
func themeSelIsDark(h *Host) bool {
	c := h.Context()
	return c != nil && c.Dark != nil && c.Dark()
}

// buildLeft is the group dropdown and the Save / Reset buttons.
func (s *themeSelector) buildLeft() gtk.Widgetter {
	col := gtk.NewBox(gtk.OrientationVertical, 16)
	col.AddCSSClass("themesel-left")
	head := gtk.NewLabel(strings.ToUpper(i18n.T(themeSelHeading)))
	head.AddCSSClass("themesel-heading")
	head.SetXAlign(0)
	col.Append(head)
	labels := []string{i18n.T(themeSelPlaceholder)}
	for _, g := range themeSelGroupLabels {
		labels = append(labels, i18n.T(g.Label))
	}
	s.groupDD = gtk.NewDropDownFromStrings(labels)
	s.groupDD.AddCSSClass("settings-dropdown-button")
	s.groupDD.AddCSSClass("themesel-group")
	s.groupDD.SetFactory(&settingsEllipsizeFactory().ListItemFactory)
	s.groupDD.SetListFactory(&settingsWrapFactory().ListItemFactory)
	s.groupDD.SetTooltipText(i18n.T(themeSelPlaceholder))
	settingsA11yLabelledBy(s.groupDD, head)
	s.groupDD.NotifyProperty("selected", func() {
		i := int(s.groupDD.Selected())
		g := ""
		if i > 0 && i <= len(themeSelGroupLabels) {
			g = themeSelGroupLabels[i-1].ID
		}
		if g != s.group {
			s.Select(g)
		}
	})
	col.Append(s.groupDD)

	s.actions = gtk.NewBox(gtk.OrientationVertical, 8)
	s.actions.SetVExpand(true)
	s.actions.SetVAlign(gtk.AlignEnd)
	save := gtk.NewButtonWithLabel(i18n.T(themeSelSave))
	save.AddCSSClass("themesel-save")
	save.ConnectClicked(s.Save)
	reset := gtk.NewButtonWithLabel(i18n.T(themeSelReset))
	reset.AddCSSClass("themesel-reset")
	reset.ConnectClicked(s.Reset)
	s.actions.Append(save)
	s.actions.Append(reset)
	s.actions.SetVisible(false)
	col.Append(s.actions)
	return col
}

// buildMiddle is the hint or the colour editors.
func (s *themeSelector) buildMiddle() gtk.Widgetter {
	col := gtk.NewBox(gtk.OrientationVertical, 16)
	col.AddCSSClass("themesel-middle")
	s.hint = gtk.NewLabel(i18n.T(themeSelPick))
	s.hint.AddCSSClass("themesel-hint")
	s.hint.SetWrap(true)
	s.hint.SetVExpand(true)
	s.hint.SetJustify(gtk.JustifyCenter)
	col.Append(s.hint)
	s.editor = gtk.NewBox(gtk.OrientationVertical, 16)
	s.editor.SetVisible(false)
	s.title = gtk.NewLabel("")
	s.title.AddCSSClass("themesel-title")
	s.title.SetXAlign(0)
	s.editor.Append(s.title)
	s.rowsBox = gtk.NewBox(gtk.OrientationVertical, 16)
	s.editor.Append(s.rowsBox)
	s.warn = gtk.NewLabel("")
	s.warn.AddCSSClass("themesel-warning")
	s.warn.SetXAlign(0)
	s.warn.SetWrap(true)
	s.warn.SetVisible(false)
	s.editor.Append(s.warn)
	col.Append(s.editor)
	return col
}

// buildPreview is the live preview of each group (React: SingleShortcut,
// two ToggleButtons, a DropDown, MessagePreview).
func (s *themeSelector) buildPreview() gtk.Widgetter {
	s.preview = gtk.NewStack()
	s.preview.AddCSSClass("themesel-preview")
	s.preview.SetHhomogeneous(false)
	s.preview.SetVhomogeneous(false)

	live := gtk.NewLabel(strings.ToUpper(i18n.T(themeSelLive)))
	live.AddCSSClass("themesel-live")
	s.preview.AddNamed(themeSelCentered(live), themeSelNoPreview)

	kc := gtk.NewBox(gtk.OrientationHorizontal, 16)
	name := gtk.NewLabel(i18n.T("Copy"))
	name.AddCSSClass("settings-shortcut-label")
	name.SetWrap(true)
	kc.Append(name)
	kc.Append(newSettingsKeycaps([]string{"Ctrl", "C"}))
	s.preview.AddNamed(themeSelCentered(kc), "Keyboard Shortcut")

	sw := gtk.NewBox(gtk.OrientationVertical, 12)
	for _, on := range []bool{true, false} {
		w := gtk.NewSwitch()
		w.AddCSSClass("settings-switch")
		w.SetActive(on)
		w.SetCanTarget(false) // a picture of a switch
		w.SetFocusable(false)
		w.SetHAlign(gtk.AlignCenter)
		sw.Append(w)
	}
	s.preview.AddNamed(themeSelCentered(sw), "Button")

	dd := newSettingsDropdown(i18n.T("Preview"), []string{i18n.T("Option 1"), i18n.T("Option 2")}, 0, nil)
	s.preview.AddNamed(themeSelCentered(dd.Widget()), "DropDown")

	bubbles := gtk.NewBox(gtk.OrientationVertical, 12)
	for _, b := range []struct {
		class, text string
		align       gtk.Align
	}{{"in", i18n.T("hey 👋"), gtk.AlignStart}, {"out", i18n.T("what's up 😎"), gtk.AlignEnd}} {
		box := gtk.NewBox(gtk.OrientationVertical, 0)
		box.AddCSSClass("bubble")
		box.AddCSSClass(b.class)
		box.AddCSSClass("themesel-bubble")
		box.SetHAlign(b.align)
		l := gtk.NewLabel(b.text)
		l.AddCSSClass("bubble-text")
		box.Append(l)
		bubbles.Append(box)
	}
	s.preview.AddNamed(themeSelCentered(bubbles), "Chat Bubble")
	s.preview.SetVisibleChildName(themeSelNoPreview)
	return s.preview
}

// themeSelCentered centres w in the preview pane.
func themeSelCentered(w gtk.Widgetter) gtk.Widgetter {
	b := gtk.NewBox(gtk.OrientationVertical, 0)
	b.SetVAlign(gtk.AlignCenter)
	b.SetHAlign(gtk.AlignCenter)
	b.Append(w)
	return b
}

// Group is the selected group ("" = none).
func (s *themeSelector) Group() string { return s.group }

// Draft is a copy of the draft.
func (s *themeSelector) Draft() map[string]string { return maps.Clone(s.draft) }

// Select shows group's editors with a draft of its saved colours (""
// clears the selection). An unknown group is ignored.
func (s *themeSelector) Select(group string) bool {
	if s.closed {
		return false
	}
	idx := 0
	if group != "" {
		i := slices.IndexFunc(themeSelGroupLabels, func(g struct{ ID, Label string }) bool { return g.ID == group })
		if i < 0 {
			return false
		}
		idx = i + 1
	}
	s.group = group
	if int(s.groupDD.Selected()) != idx {
		s.groupDD.SetSelected(uint(idx)) // notify → Select(group): a no-op now
	}
	if group == "" {
		s.preview.SetVisibleChildName(themeSelNoPreview)
	} else {
		s.preview.SetVisibleChildName(group)
	}
	s.actions.SetVisible(group != "")
	s.hint.SetVisible(group == "")
	s.editor.SetVisible(group != "")
	if group == "" {
		s.draft = nil
		s.buildRows()
		s.applyDraft()
		return true
	}
	s.draft = themeSelGroupValues(s.saved(), group)
	s.title.SetText(i18n.T(themeSelGroupLabels[idx-1].Label))
	s.buildRows()
	s.applyDraft()
	return true
}

// saved is the saved colours.
func (s *themeSelector) saved() model.ThemeColors { return s.sc.Prefs.Current().ThemeColors }

// buildRows (re)builds one editor per label of the current theme.
func (s *themeSelector) buildRows() {
	for c := s.rowsBox.FirstChild(); c != nil; c = s.rowsBox.FirstChild() {
		s.rowsBox.Remove(c)
	}
	s.rows = map[string]*themeSelRow{}
	if s.group == "" {
		s.updateWarnings()
		return
	}
	for _, label := range themeSelLabels(s.group, s.dark) {
		s.rowsBox.Append(s.buildRow(label))
	}
	s.updateWarnings()
}

// buildRow is one label: name, hex entry and colour button.
func (s *themeSelector) buildRow(label string) gtk.Widgetter {
	r := &themeSelRow{label: label}
	rule, _ := themeSelRuleOf(s.group, label)
	box := gtk.NewBox(gtk.OrientationVertical, 4)
	box.AddCSSClass("themesel-row")
	name := gtk.NewLabel(strings.ToUpper(i18n.T(rule.Label)))
	name.AddCSSClass("themesel-label")
	name.SetXAlign(0)
	name.SetWrap(true)
	box.Append(name)
	line := gtk.NewBox(gtk.OrientationHorizontal, 8)
	r.entry = gtk.NewEntry()
	r.entry.AddCSSClass("themesel-entry")
	r.entry.SetMaxLength(9) // "#rrggbbaa"
	r.entry.SetWidthChars(9)
	r.entry.SetHExpand(true)
	r.entry.SetText(s.draft[label])
	settingsA11yLabelledBy(r.entry, name)
	dlg := gtk.NewColorDialog()
	dlg.SetWithAlpha(true)
	dlg.SetModal(true)
	dlg.SetTitle(i18n.T(themeSelChooseTitle))
	r.btn = gtk.NewColorDialogButton(dlg)
	r.btn.AddCSSClass("themesel-color")
	r.btn.SetTooltipText(i18n.T(themeSelChooseTitle))
	settingsA11yLabelledBy(r.btn, name)
	s.syncButton(r)
	r.entry.ConnectChanged(func() { s.entryChanged(r) })
	r.btn.NotifyProperty("rgba", func() { s.buttonChanged(r) })
	line.Append(r.entry)
	line.Append(r.btn)
	box.Append(line)
	s.rows[label] = r
	return box
}

// SetDraft types value into label's entry (tests, screenshots).
func (s *themeSelector) SetDraft(label, value string) bool {
	r := s.rows[label]
	if r == nil || s.closed {
		return false
	}
	r.entry.SetText(value)
	return true
}

// entryChanged takes a typed value into the draft.
func (s *themeSelector) entryChanged(r *themeSelRow) {
	if s.closed || s.draft == nil {
		return
	}
	v := strings.TrimSpace(r.entry.Text())
	s.draft[r.label] = v
	if themeSelHex.MatchString(v) {
		r.entry.RemoveCSSClass("error")
		s.syncButton(r)
	} else {
		r.entry.AddCSSClass("error")
	}
	s.applyDraft()
	s.updateWarnings()
}

// syncButton shows the entry's colour on the button (invalid: black,
// React's fallback).
func (s *themeSelector) syncButton(r *themeSelRow) {
	rr, g, b, a, ok := themeSelParseHex(s.draft[r.label])
	if !ok {
		rr, g, b, a = 0, 0, 0, 0xff
	}
	// Compared as hex: gotk4's RGBA.Equal (v0.3.1 and v0.4.1) passes its
	// arguments wrongly (reads the floats as a pointer) and crashes.
	if cur := r.btn.RGBA(); cur != nil && themeSelFloatHex(cur.Red(), cur.Green(), cur.Blue(), cur.Alpha()) == themeSelFormatHex(rr, g, b, a) {
		return
	}
	c := gdk.NewRGBA(float32(rr)/255, float32(g)/255, float32(b)/255, float32(a)/255)
	r.quiet = true
	r.btn.SetRGBA(&c)
	r.quiet = false
}

// buttonChanged takes a colour picked in the dialog into the entry.
func (s *themeSelector) buttonChanged(r *themeSelRow) {
	if r.quiet || s.closed {
		return
	}
	c := r.btn.RGBA()
	if c == nil {
		return
	}
	hex := themeSelFloatHex(c.Red(), c.Green(), c.Blue(), c.Alpha())
	if !themeSelSame(hex, s.draft[r.label]) {
		r.entry.SetText(hex) // → entryChanged
	}
}

// applyDraft installs (or drops) the draft layer.
func (s *themeSelector) applyDraft() {
	css := ""
	if s.group != "" && !s.closed {
		css = themeSelDraftCSS(s.saved(), s.group, s.draft)
	}
	if css == s.draftCSS {
		return
	}
	if err := customCSSSetLayer(s.h, themeSelDraftLayer, css); err != nil {
		log.Printf("theme colours: draft: %v", err)
		return
	}
	s.draftCSS = css
}

// updateWarnings lists text colours below WCAG AA contrast.
func (s *themeSelector) updateWarnings() {
	var lines []string
	if s.group != "" {
		for _, w := range themeSelContrastWarnings(s.draft, s.dark) {
			fg, _ := themeSelRuleOf(s.group, w.FG)
			bg, _ := themeSelRuleOf(s.group, w.BG)
			lines = append(lines, i18n.Tf("Low contrast: %s on %s is %.1f:1 (WCAG AA needs %.1f:1)", i18n.T(fg.Label), i18n.T(bg.Label), w.Ratio, w.Need))
		}
	}
	s.warn.SetText(strings.Join(lines, "\n"))
	s.warn.SetVisible(len(lines) > 0)
}

// Warnings is the contrast warning text ("" = none).
func (s *themeSelector) Warnings() string {
	if !s.warn.Visible() {
		return ""
	}
	return s.warn.Text()
}

// Save persists the group's valid colours (React saveChanges).
func (s *themeSelector) Save() {
	if s.closed || s.group == "" {
		return
	}
	group, draft := s.group, maps.Clone(s.draft)
	invalid := false
	for _, v := range draft {
		if !themeSelHex.MatchString(v) {
			invalid = true
		}
	}
	s.sc.Prefs.Update(func(cur model.Settings) model.Settings {
		cur.ThemeColors = themeSelMerge(cur.ThemeColors, group, draft)
		return cur
	}, nil)
	if invalid {
		s.h.Toast(i18n.T(themeSelInvalid))
	}
}

// Reset puts the group's defaults in the draft (React resetToDefaults;
// Save persists them).
func (s *themeSelector) Reset() {
	if s.closed || s.group == "" {
		return
	}
	s.draft = themeSelGroupValues(nil, s.group)
	for label, r := range s.rows {
		r.entry.SetText(s.draft[label])
	}
	s.applyDraft()
	s.updateWarnings()
}

// prefsChanged follows the saved colours (the draft layer depends on
// them) and the theme (the dark labels are edited in the dark theme).
func (s *themeSelector) prefsChanged(model.Settings) {
	if s.closed {
		return
	}
	s.followScheme()
	s.applyDraft()
}

// followScheme shows the labels of the effective theme (the draft keeps
// both themes' values).
func (s *themeSelector) followScheme() {
	if s.closed {
		return
	}
	if d := themeSelIsDark(s.h); d != s.dark {
		s.dark = d
		s.buildRows()
	}
}

// leave drops the draft layer.
func (s *themeSelector) leave() {
	if s.closed {
		return
	}
	s.closed = true
	if s.draftCSS != "" {
		if err := customCSSSetLayer(s.h, themeSelDraftLayer, ""); err != nil {
			log.Printf("theme colours: drop draft: %v", err)
		}
		s.draftCSS = ""
	}
	if s.h.ext[themeSelKey] == s {
		delete(s.h.ext, themeSelKey)
	}
}

// themeSelApplySaved installs the saved colours as the theme-colors
// layer (skipped when unchanged). Main thread.
func themeSelApplySaved(h *Host, tc model.ThemeColors) {
	st := customCSSStateOf(h)
	css := themeSelCSS(tc)
	if css == st.themeCSS {
		return
	}
	if err := customCSSSetLayer(h, themeSelLayer, css); err != nil {
		log.Printf("theme colours: %v", err)
		return
	}
	st.themeCSS = css
}
