package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/emoji"
	"github.com/lugvitc/whats4linux/internal/i18n"
)

// The emoji tray (React EmojiPickerLazy.tsx FullPicker with the
// emoji-picker-react WhatsApp look): search row with the skin-tone
// button, category shortcuts and the virtualised grid (or "No emoji
// found"). The composer popover and the reaction picker each
// own one; both share the Host's emojiStateHolder.

// Leave room for the search, shortcuts, heading and five rows of emoji.
const emojiTrayHeight = 328

// emojiTray is the full picker. Main thread only.
type emojiTray struct {
	h        *Host
	state    *emojiStateHolder
	onPick   func(seq string)
	onEscape func() // Escape in an empty search (the owner closes its popover)

	root    *gtk.Box
	entry   *gtk.SearchEntry
	toneBtn *gtk.Button
	toneRow *gtk.Box
	tones   []*gtk.Button
	grid    *emojiGrid
	empty   *gtk.Label
	nav     *gtk.Box
	navTabs [emoji.Flags + 1]*gtk.Button

	width   int        // requested tray width
	cols    int        // columns of the current layout
	query   string     // current search
	version uint64     // state version of the current layout
	tone    emoji.Tone // skin tone of the current layout
	laidOut bool
	active  emoji.Category
}

// newEmojiTray builds a tray; onPick receives the picked sequence (tone
// applied). The pick is recorded in the recents before onPick runs.
func newEmojiTray(h *Host, onPick func(seq string)) *emojiTray {
	t := &emojiTray{h: h, state: emojiState(h), onPick: onPick, width: 420}
	t.root = gtk.NewBox(gtk.OrientationVertical, 0)
	t.root.AddCSSClass("emoji-tray")

	top := gtk.NewBox(gtk.OrientationHorizontal, 8)
	top.AddCSSClass("emoji-tray-top")
	t.entry = gtk.NewSearchEntry()
	t.entry.AddCSSClass("emoji-search")
	t.entry.SetPlaceholderText(i18n.T("Search emoji"))
	t.entry.SetHExpand(true)
	t.entry.ConnectSearchChanged(func() { t.search(t.entry.Text()) })
	t.entry.ConnectStopSearch(func() {
		if t.entry.Text() != "" {
			t.entry.SetText("")
			t.search("")
			return
		}
		if t.onEscape != nil {
			t.onEscape()
		}
	})
	t.entry.SetKeyCaptureWidget(t.root)
	// Down from the search field enters the grid.
	t.entry.AddController(newShortcuts("Down", func() bool { return t.grid.focusFirst() }))
	top.Append(t.entry)

	t.toneRow = gtk.NewBox(gtk.OrientationHorizontal, 2)
	t.toneRow.AddCSSClass("emoji-tone-row")
	t.toneRow.SetVisible(false)
	for _, tone := range emoji.Tones() {
		b := gtk.NewButton()
		b.AddCSSClass("flat")
		b.AddCSSClass("emoji-tone")
		b.SetChild(newToneSwatch(tone, 18))
		b.SetTooltipText(toneLabel(tone))
		tone := tone
		b.ConnectClicked(func() { t.setTone(tone) })
		t.tones = append(t.tones, b)
		t.toneRow.Append(b)
	}
	top.Append(t.toneRow)
	t.toneBtn = gtk.NewButton()
	t.toneBtn.AddCSSClass("flat")
	t.toneBtn.AddCSSClass("emoji-tone")
	t.toneBtn.AddCSSClass("emoji-tone-current")
	t.toneBtn.SetTooltipText(i18n.T("Skin tone"))
	setAccessibleLabel(t.toneBtn, i18n.T("Skin tone"))
	t.toneBtn.ConnectClicked(func() { t.showTones(!t.toneRow.IsVisible()) })
	top.Append(t.toneBtn)
	t.root.Append(top)

	t.grid = newEmojiGrid(t.pick)
	t.grid.onTop = t.setActive
	t.grid.onUp = func() bool { return t.entry.GrabFocus() }
	t.empty = gtk.NewLabel(i18n.T("No emoji found"))
	t.empty.AddCSSClass("emoji-empty")
	t.empty.SetVExpand(true)
	t.empty.SetVisible(false)
	t.nav = gtk.NewBox(gtk.OrientationHorizontal, 0)
	t.nav.AddCSSClass("emoji-nav")
	t.nav.SetHomogeneous(true)
	for _, ci := range emoji.Categories() {
		b := gtk.NewButton()
		b.AddCSSClass("flat")
		b.AddCSSClass("emoji-nav-tab")
		b.SetChild(newIcon(categoryIcon(ci.ID), 21, "emoji-nav-icon"))
		b.SetTooltipText(i18n.T(ci.Label))
		setAccessibleLabel(b, i18n.T(ci.Label))
		c := ci.ID
		b.ConnectClicked(func() { t.scrollToCategory(c) })
		t.navTabs[c] = b
		t.nav.Append(b)
	}
	t.root.Append(t.nav)
	t.root.Append(t.grid.scroll)
	t.root.Append(t.empty)

	t.state.onChange(t.stateChanged)
	t.updateToneButton()
	return t
}

// toneLabel is the translated name of a skin tone.
func toneLabel(t emoji.Tone) string {
	switch t {
	case emoji.ToneLight:
		return i18n.T("Light skin tone")
	case emoji.ToneMediumLight:
		return i18n.T("Medium-light skin tone")
	case emoji.ToneMedium:
		return i18n.T("Medium skin tone")
	case emoji.ToneMediumDark:
		return i18n.T("Medium-dark skin tone")
	case emoji.ToneDark:
		return i18n.T("Dark skin tone")
	default:
		return i18n.T("Default skin tone")
	}
}

// Root is the tray widget.
func (t *emojiTray) Root() gtk.Widgetter { return t.root }

// prepare sizes the tray for width pixels and lays it out when the width
// or the state changed since the last layout (cheap otherwise).
func (t *emojiTray) prepare(width int) {
	t.syncState()
	if width > 0 {
		t.width = width
	}
	t.root.SetSizeRequest(t.width, emojiTrayHeight)
	cols := trayColumns(t.width - 2*emojiHPad)
	// The grid uses fixed-width cells. Split the spare space equally
	// without changing the cell coordinates used for clicks and hover.
	t.grid.scroll.SetMarginStart(max(0, (t.width-2*emojiHPad-cols*emojiCellSize)/2))
	if !t.laidOut || cols != t.cols || t.version != t.state.Version() {
		t.cols = cols
		t.relayout()
	}
}

// Reset clears the search, folds the tone row and scrolls to the top.
func (t *emojiTray) Reset() {
	t.syncState()
	t.showTones(false)
	if t.entry.Text() != "" {
		t.entry.SetText("")
	}
	if t.query != "" || t.version != t.state.Version() || !t.laidOut {
		t.query = ""
		t.relayout()
	}
	t.grid.scrollToTop()
	t.setActive(emoji.CategoryAt(t.grid.rows, 0))
}

// syncState follows the Host's current holder (a logout replaces it).
func (t *emojiTray) syncState() {
	if s := emojiState(t.h); s != t.state {
		t.state = s
		s.onChange(t.stateChanged)
		t.laidOut = false
		t.updateToneButton()
	}
}

// search shows the matches of q ("" = every category).
func (t *emojiTray) search(q string) {
	if q == t.query && t.laidOut {
		return
	}
	t.query = q
	t.relayout()
	t.grid.scrollToTop()
}

// relayout rebuilds the rows from the query, the state and the columns.
func (t *emojiTray) relayout() {
	st := t.state.State()
	var groups []emoji.Group
	if t.query == "" {
		groups = emoji.Groups(st)
	} else {
		groups = emoji.SearchGroups(t.query)
	}
	if t.cols == 0 {
		t.cols = trayColumns(t.width - 2*emojiHPad)
	}
	rows := emoji.Layout(groups, t.cols, st.Tone)
	t.tone = st.Tone
	t.grid.setRows(rows)
	t.version, t.laidOut = t.state.Version(), true
	none := len(rows) == 0
	t.empty.SetVisible(none)
	t.grid.scroll.SetVisible(!none)
	t.navTabs[emoji.Recent].SetVisible(len(st.Recents) > 0)
	if !none {
		t.setActive(emoji.CategoryAt(rows, 0))
	}
}

// stateChanged follows the shared state: a visible tray relayouts at once
// for a new skin tone (picked here); new recents wait for the next
// prepare/Reset so the grid does not shift under the pointer.
func (t *emojiTray) stateChanged() {
	t.updateToneButton()
	if t.root.Mapped() && t.laidOut && t.state.State().Tone != t.tone {
		t.relayout()
	}
}

// scrollToCategory jumps to c's label (clearing a search first).
func (t *emojiTray) scrollToCategory(c emoji.Category) {
	if t.query != "" {
		t.entry.SetText("")
		t.query = ""
		t.relayout()
	}
	pos := emoji.CategoryRow(t.grid.rows, c)
	if pos < 0 {
		return
	}
	t.setActive(c)
	t.grid.topOK = false
	t.grid.scrollToRow(pos)
}

// setActive marks c's nav tab active.
func (t *emojiTray) setActive(c emoji.Category) {
	t.active = c
	for i, b := range t.navTabs {
		setClass(&b.Widget, "active", emoji.Category(i) == c)
	}
}

// pick records seq in the recents and hands it to the owner.
func (t *emojiTray) pick(seq string) {
	if seq == "" {
		return
	}
	t.state.Use(seq)
	if t.onPick != nil {
		t.onPick(seq)
	}
}

// showTones expands (or folds) the six skin-tone choices.
func (t *emojiTray) showTones(on bool) {
	t.toneRow.SetVisible(on)
	t.toneBtn.SetVisible(!on)
	if on {
		cur := t.state.State().Tone
		for i, b := range t.tones {
			setClass(&b.Widget, "selected", emoji.Tone(i) == cur)
		}
		if int(cur) < len(t.tones) {
			t.tones[cur].GrabFocus()
		}
	}
}

// setTone picks the skin tone (persisted; toneable emojis follow).
func (t *emojiTray) setTone(tone emoji.Tone) {
	t.state.SetTone(tone)
	t.showTones(false)
	if t.version != t.state.Version() {
		t.relayout()
	}
	t.toneBtn.GrabFocus()
}

// Show the chosen tone on an emoji while the palette is collapsed.
func (t *emojiTray) updateToneButton() {
	hand, _ := emoji.Lookup("👋")
	t.toneBtn.SetLabel(hand.WithTone(t.state.State().Tone))
}
