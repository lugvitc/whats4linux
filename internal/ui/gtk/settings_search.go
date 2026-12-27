package gtkui

// The search of the settings page. Typing in "Search settings" lists the
// screens whose title matches and the single rows (switches, dropdowns,
// links, sections) whose title, description or choices match. Opening a
// row shows its screen, scrolls to the row, outlines it for a moment and
// focuses its control.
//
// A screen declares its rows (settingsScreenSpec.Rows) and builds its
// widgets from the same declarations (settingsCtx.build). The search only
// reads them and never builds a screen: a constructor loads files, listens
// to the settings and takes over as the open editor. Main thread only.

import (
	"slices"
	"strings"
	"time"

	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// settingsHitTime is how long the row a result opened stays outlined.
const settingsHitTime = 1600 * time.Millisecond

// settingsHitClass outlines that row.
const settingsHitClass = "settings-search-hit"

// settingsRow is one row of a screen. Texts are translated.
type settingsRow struct {
	ID          string   // unique on its screen; "" = the search skips the row
	Title, Desc string   // as shown (Desc "" = none)
	Keywords    []string // further texts the search matches: choices, what a link leads to
	New         func(sc *settingsCtx) gtk.Widgetter
}

// settingsToggleRow is a switch (settingsCtx.toggle).
func settingsToggleRow(id, title, desc string, get func(model.Settings) bool, set func(*model.Settings, bool), opts settingsToggleOpts) settingsRow {
	return settingsRow{ID: id, Title: title, Desc: desc, New: func(sc *settingsCtx) gtk.Widgetter {
		return sc.toggle(title, desc, get, set, opts).Widget()
	}}
}

// settingsDropdownRow is a dropdown (settingsCtx.dropdown), also found by
// its choices.
func settingsDropdownRow(id, title string, labels []string, index func(model.Settings) int, set func(*model.Settings, int)) settingsRow {
	return settingsRow{ID: id, Title: title, Keywords: labels, New: func(sc *settingsCtx) gtk.Widgetter {
		return sc.dropdown(title, labels, index, set).Widget()
	}}
}

// settingsLinkRow is a link (newSettingsLink).
func settingsLinkRow(id string, icon iconDef, title string, activate func(sc *settingsCtx)) settingsRow {
	return settingsRow{ID: id, Title: title, New: func(sc *settingsCtx) gtk.Widgetter {
		return newSettingsLink(icon, title, func() { activate(sc) })
	}}
}

// settingsTextRow is body text, which the search skips.
func settingsTextRow(text string, classes ...string) settingsRow {
	return settingsRow{New: func(*settingsCtx) gtk.Widgetter {
		l := newSettingsParagraph(text)
		for _, c := range classes {
			l.AddCSSClass(c)
		}
		return l
	}}
}

// build appends the rows' widgets to col.
func (sc *settingsCtx) build(col *gtk.Box, rows []settingsRow) {
	for _, r := range rows {
		w := r.New(sc)
		col.Append(w)
		if r.ID != "" && sc.shown != nil {
			sc.shown[r.ID] = w
		}
	}
}

// filter shows the entries matching query: screens by title (React: label
// includes term), then rows. A blank query shows every screen and no row.
func (p *settingsPage) filter(query string) {
	blank := strings.TrimSpace(query) == ""
	if !blank && p.entries == nil {
		p.addEntries()
	}
	keep := map[string]bool{}
	for _, it := range view.FilterSettingsItems(p.items, query) {
		keep[it.ID] = true
	}
	for _, e := range view.FilterSettingsEntries(p.entries, query) {
		keep[e.Key()] = true
	}
	for key, row := range p.rows {
		row.SetVisible(keep[key])
	}
	p.noResults.SetVisible(len(keep) == 0)
	if blank {
		p.list.SelectRow(p.rows[p.selected]) // not the result opened last
	}
}

// addEntries lists every screen's searchable rows below the screens.
func (p *settingsPage) addEntries() {
	p.entries = []view.SettingsEntry{}
	for _, s := range p.specs {
		if s.Rows == nil {
			continue
		}
		screen := i18n.T(s.Label)
		for _, r := range s.Rows(p.h) {
			if r.ID == "" {
				continue
			}
			e := view.SettingsEntry{Screen: s.ID, ID: r.ID, Label: r.Title, Desc: r.Desc, Keywords: r.Keywords}
			caption := screen
			if r.Desc != "" {
				caption += " · " + r.Desc
			}
			row := newSettingsItem(e.Key(), s.Icon, r.Title, caption)
			p.entries = append(p.entries, e)
			p.rows[e.Key()] = row
			p.list.Append(row)
		}
	}
}

// open shows what the entry key of the list stands for: a screen, or a row
// on one.
func (p *settingsPage) open(key string) {
	i := slices.IndexFunc(p.entries, func(e view.SettingsEntry) bool { return e.Key() == key })
	if i < 0 {
		p.Select(key)
		return
	}
	e := p.entries[i]
	if p.selected != e.Screen || p.Nested() {
		p.Select(e.Screen)
	}
	p.list.SelectRow(p.rows[key])
	p.reveal(e.ID)
}

// reveal points out row id of the shown screen: outlined for
// settingsHitTime, scrolled into view and with the focus on its control.
func (p *settingsPage) reveal(id string) {
	p.endReveal()
	w := p.shown[id]
	if w == nil {
		return
	}
	p.hit = gtk.BaseWidget(w)
	p.hit.AddCSSClass(settingsHitClass)
	p.hitTimer = coreglib.TimeoutAdd(uint(settingsHitTime/time.Millisecond), func() bool {
		p.hitTimer = 0 // removed by returning false
		p.endReveal()
		return false
	})
	// A screen built just now has no layout yet, and ticks run before the
	// layout of their frame.
	p.hitTick = p.body.AddTickCallback(func(gtk.Widgetter, gdk.FrameClocker) bool {
		if p.hit.Height() == 0 {
			return true
		}
		p.hitTick = 0 // removed by returning false
		p.scrollToHit()
		p.hit.ChildFocus(gtk.DirTabForward)
		return false
	})
}

// scrollToHit brings the outlined row to the middle of the view, unless it
// is in view already; of a row higher than the view it shows the top.
func (p *settingsPage) scrollToHit() {
	b, ok := p.hit.ComputeBounds(p.scroll)
	if !ok {
		return
	}
	adj := p.scroll.VAdjustment()
	y, height, page := float64(b.Y()), float64(b.Height()), adj.PageSize()
	if y < 0 || y+height > page {
		adj.SetValue(adj.Value() + y - max(0, (page-height)/2)) // y counts from the top of the view
	}
}

// endReveal removes the outline and stops the reveal's timer and tick.
func (p *settingsPage) endReveal() {
	if p.hit == nil {
		return
	}
	p.hit.RemoveCSSClass(settingsHitClass)
	p.hit = nil
	if p.hitTimer != 0 {
		coreglib.SourceRemove(p.hitTimer)
		p.hitTimer = 0
	}
	if p.hitTick != 0 {
		p.body.RemoveTickCallback(p.hitTick)
		p.hitTick = 0
	}
}

// firstItem is the first shown entry of the list (nil = none).
func (p *settingsPage) firstItem() *gtk.ListBoxRow {
	for i := 0; ; i++ {
		row := p.list.RowAtIndex(i)
		if row == nil || row.Visible() {
			return row
		}
	}
}

// focusFirstItem moves the keyboard focus from the search box to the first
// shown entry (Down arrow); it reports whether there was one.
func (p *settingsPage) focusFirstItem() bool {
	row := p.firstItem()
	return row != nil && row.GrabFocus()
}

// openFirstItem opens the first result (Enter in the search box); a blank
// query has no results.
func (p *settingsPage) openFirstItem() {
	if strings.TrimSpace(p.search.Text()) == "" {
		return
	}
	if row := p.firstItem(); row != nil {
		row.Activate()
	}
}

// escape goes one step back: it leaves the nested screen the focus is in,
// else clears the search, else leaves a nested screen, else closes the page.
func (p *settingsPage) escape() bool {
	if p.drawer != nil && p.drawer.active {
		p.accountBack()
		return true
	}
	inScreen := focusWithin(p.root, p.content)
	if p.search.Text() != "" && !(p.Nested() && inScreen) {
		p.search.SetText("")
		if !inScreen {
			p.search.GrabFocus() // a focused result is hidden now
		}
		return true
	}
	if !p.Pop() {
		p.close()
	}
	return true
}
