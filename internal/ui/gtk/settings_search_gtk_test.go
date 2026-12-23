// GTK display tests of the settings search (settings_search.go).

//go:build !race

package gtkui

import (
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
)

// setSearchRows are the entries the left column shows, in order.
func setSearchRows(p *settingsPage) []*gtk.Widget {
	var out []*gtk.Widget
	var walk func(w *gtk.Widget)
	walk = func(w *gtk.Widget) {
		if !w.Visible() || !w.ChildVisible() {
			return
		}
		if w.HasCSSClass("settings-item-row") {
			out = append(out, w)
			return
		}
		for c := w.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			walk(gtk.BaseWidget(c))
		}
	}
	walk(gtk.BaseWidget(p.root))
	return out
}

// setSearchText is an entry's title and caption: "title | caption".
func setSearchText(row *gtk.Widget) string {
	var parts []string
	for _, class := range []string{"settings-item-label", "settings-item-desc"} {
		for _, l := range setTestFind(row, class) {
			parts = append(parts, setTestAs[*gtk.Label](l).Text())
		}
	}
	return strings.Join(parts, " | ")
}

// setSearchFor types query and returns the shown entries' texts.
func setSearchFor(p *settingsPage, query string) []string {
	p.search.SetText(query)
	var out []string
	for _, r := range setSearchRows(p) {
		out = append(out, setSearchText(r))
	}
	return out
}

// setSearchOpen activates the first shown entry whose text starts with
// prefix.
func setSearchOpen(p *settingsPage, prefix string) {
	for _, r := range setSearchRows(p) {
		if strings.HasPrefix(setSearchText(r), prefix) {
			r.Activate()
			return
		}
	}
	failf("no entry %q", prefix)
}

// setSearchHits are the outlined rows of the shown screen, by title.
func setSearchHits(p *settingsPage) []string {
	var out []string
	for _, w := range setTestFind(p.body, "settings-search-hit") {
		out = append(out, setSearchRowTitle(w))
	}
	return out
}

// setSearchRowTitle is the title of a row of a screen.
func setSearchRowTitle(w *gtk.Widget) string {
	for _, class := range []string{"settings-row-title", "settings-dropdown-title", "settings-link-title", "settings-heading", "themesel-heading"} {
		if l := setTestFind(w, class); len(l) > 0 {
			return setTestAs[*gtk.Label](l[0]).Text()
		}
	}
	return "?"
}

// setSearchInView reports whether w lies within the screen's viewport.
func setSearchInView(p *settingsPage, w gtk.Widgetter) bool {
	b, ok := gtk.BaseWidget(w).ComputeBounds(p.scroll)
	return ok && b.Height() > 0 && b.Y() >= 0 && b.Y()+b.Height() <= float32(p.scroll.Height())
}

// setSearchFocused reports whether the focus is in w.
func setSearchFocused(u *ui, w gtk.Widgetter) bool { return focusOn(&u.window.Window, w) }

// TestSettingsSearchFindsScreensAndRows: a query finds the screens by
// title, as the list always did, and the rows on them by title,
// description and choices.
func TestSettingsSearchFindsScreensAndRows(t *testing.T) {
	advTestIsolate(t, "")
	runUISteps(t, newAdvTestBackend(""), Options{}, steps(
		stepLoaded,
		uiStep{"open", stepOpenSettings},
		uiStep{"queries", func(u *ui) bool {
			p := setTestPage(u)
			all := setSearchFor(p, "")
			if len(all) != 9 || p.noResults.Visible() {
				failf("no query: %q", all)
			}
			for _, c := range []struct {
				query string
				want  []string // prefixes, in order
			}{
				{"help", []string{"Help and feedback | ", "Disable link previews | Privacy · To help", "Help centre | Help and feedback"}},
				{"SHORTCUTS", []string{"Keyboard shortcuts | "}},
				{" log out ", []string{"Log out"}},
				{"read rec", []string{"Read receipts | Privacy · If turned off"}},
				{"creating a new line", []string{"Enter is send | Chats · "}},
				{"dark", []string{"Theme | Chats"}},
				{"130%", []string{"Font size | General"}},
				{"custom css", []string{"Custom CSS | Advanced", "Reload customizations | Advanced"}},
				{"session", []string{"Session management | Advanced"}},
				{"security notif", []string{"Security notifications | Account"}},
				{"show pre", []string{"Show previews | Notifications"}},
				{"call notif", []string{"Call notifications | Notifications · "}},
				{"nothing like this", nil},
				{"   ", all},
				{"", all},
			} {
				got := setSearchFor(p, c.query)
				if !slices.EqualFunc(got, c.want, strings.HasPrefix) {
					failf("search %q: %q, want %q", c.query, got, c.want)
				}
				if p.noResults.Visible() != (len(c.want) == 0) {
					failf("search %q: no results shown %v", c.query, p.noResults.Visible())
				}
			}
			return true
		}},
		uiStep{"another keystroke keeps the entries", func(u *ui) bool {
			p := setTestPage(u)
			p.search.SetText("incom")
			before := setSearchRows(p)
			p.search.SetText("incoming")
			after := setSearchRows(p)
			if len(before) == 0 || !slices.EqualFunc(before, after, func(a, b *gtk.Widget) bool { return sameObject(a, b) }) {
				failf("%d entries before, %d after, or rebuilt", len(before), len(after))
			}
			return true
		}},
	)...)
}

// TestSettingsSearchBuildsNoScreen: searching runs no screen's
// constructor. They load custom.css, take over the open editor and theme
// selector, and listen to the settings.
func TestSettingsSearchBuildsNoScreen(t *testing.T) {
	advTestIsolate(t, "")
	built := 0
	registerSettingsScreen(settingsScreenSpec{ID: "probe", Label: "Probe", Order: 95, New: func(sc *settingsCtx) gtk.Widgetter {
		built++
		return gtk.NewLabel("probe")
	}})
	var listeners int
	var editor *customCSSEditor
	var selector *themeSelector
	runUISteps(t, newAdvTestBackend(""), Options{}, steps(
		advTestOpen,
		uiStep{"search", func(u *ui) bool {
			listeners = len(u.c.prefsState().listeners)
			editor, selector = advTestEditor(u), openThemeSelector(u.c.host())
			if editor == nil || selector == nil {
				failf("advanced not shown")
			}
			setTestPage(u).search.SetText("a")
			return true
		}},
		uiStep{"nothing built", func(u *ui) bool {
			if built != 0 {
				failf("searching built a screen %d times", built)
			}
			if n := len(u.c.prefsState().listeners); n != listeners {
				failf("%d settings listeners, %d before the search", n, listeners)
			}
			if advTestEditor(u) != editor {
				failf("the open CSS editor was forgotten: Reload CSS no longer reaches it")
			}
			if openThemeSelector(u.c.host()) != selector {
				failf("the open theme selector was forgotten")
			}
			return true
		}},
	)...)
}

// TestSettingsSearchCoversControls: every switch, dropdown and link a
// screen shows is declared as a row, so the search finds it.
func TestSettingsSearchCoversControls(t *testing.T) {
	advTestIsolate(t, "")
	runUISteps(t, newAdvTestBackend(""), Options{}, steps(
		stepLoaded,
		uiStep{"open", stepOpenSettings},
		uiStep{"every screen", func(u *ui) bool {
			p := setTestPage(u)
			n := 0
			for _, s := range p.specs {
				p.Select(s.ID)
				for _, class := range []string{"settings-toggle", "settings-dropdown", "settings-link", "advanced-section"} {
					for _, w := range setTestFind(p.body, class) {
						n++
						declared := false
						for _, r := range p.shown {
							declared = declared || sameObject(r, w) || w.IsAncestor(r)
						}
						if !declared {
							failf("%s: %s %q is not declared", s.ID, class, setSearchRowTitle(w))
						}
					}
				}
			}
			if n < 25 {
				failf("only %d controls seen", n)
			}
			return true
		}},
	)...)
}

// setSearchOpened are the steps opening the entry prefix of query and
// waiting until its row title is outlined, in view and has the focus.
func setSearchOpened(query, prefix, title string) []uiStep {
	return []uiStep{
		{"open " + prefix, func(u *ui) bool {
			p := setTestPage(u)
			p.search.SetText(query)
			setSearchOpen(p, prefix)
			return true
		}},
		{prefix + " revealed", func(u *ui) bool {
			p := setTestPage(u)
			hits := setTestFind(p.body, "settings-search-hit")
			if len(hits) != 1 || setSearchRowTitle(hits[0]) != title {
				failf("outlined %q, want %q", setSearchHits(p), title)
				return true
			}
			return setSearchInView(p, hits[0]) && setSearchFocused(u, hits[0])
		}},
	}
}

// TestSettingsSearchReveals: opening a found row shows its screen, scrolls
// the row into view, outlines it for a moment and focuses its control.
func TestSettingsSearchReveals(t *testing.T) {
	t.Setenv("W4L_TEST_WINDOW", "900x360")
	advTestIsolate(t, "")
	var row *gtk.Widget
	var shown time.Time
	runUISteps(t, newAdvTestBackend(""), Options{}, steps(
		stepLoaded,
		uiStep{"open", stepOpenSettings},
		// From the empty pane: nothing was laid out yet.
		setSearchOpened("outgoing", "Outgoing sounds", "Outgoing sounds"),
		uiStep{"scrolled", func(u *ui) bool {
			p := setTestPage(u)
			if p.Selected() != "notifications" || p.scroll.VAdjustment().Value() == 0 {
				failf("on %q at %v", p.Selected(), p.scroll.VAdjustment().Value())
			}
			if sw := setTestSwitches(p); !setSearchFocused(u, sw[len(sw)-1]) {
				failf("the switch is not focused")
			}
			return true
		}},
		// Another row of the same, scrolled screen: the screen stays.
		uiStep{"remember a row", func(u *ui) bool {
			row = setTestFind(setTestPage(u).body, "settings-toggle")[0]
			return true
		}},
		setSearchOpened("message notif", "Message notifications", "Message notifications"),
		uiStep{"screen kept", func(u *ui) bool {
			p := setTestPage(u)
			if !sameObject(row, setTestFind(p.body, "settings-toggle")[0]) {
				failf("the shown screen was rebuilt")
			}
			shown = time.Now()
			return true
		}},
		// Opened again before the outline ends: it lasts its full time anew.
		uiStep{"a moment later", func(u *ui) bool { return time.Since(shown) > settingsHitTime*2/3 }},
		uiStep{"open it again", func(u *ui) bool {
			setSearchOpen(setTestPage(u), "Message notifications")
			shown = time.Now()
			return true
		}},
		uiStep{"the outline ends", func(u *ui) bool {
			if len(setSearchHits(setTestPage(u))) > 0 {
				return false
			}
			if d := time.Since(shown); d < settingsHitTime*9/10 {
				failf("outline gone %v after the row was opened again", d)
			}
			return true
		}},
		// A dropdown, a link and a section of other screens.
		setSearchOpened("renderer", "Renderer", "Renderer"),
		setSearchOpened("source", "Source code", "Source code"),
		setSearchOpened("session", "Session management", "Session management"),
		setSearchOpened("custom css", "Custom CSS", "Custom CSS"),
	)...)
}

// TestSettingsSearchRevealEnds: leaving the screen, going deeper or
// closing the page ends the outline and its timers.
func TestSettingsSearchRevealEnds(t *testing.T) {
	setTestIsolate(t)
	b := newSetTestBackend()
	var p *settingsPage
	over := func(what string) {
		if p.hit != nil || p.hitTimer != 0 || p.hitTick != 0 {
			failf("%s: the reveal goes on (timer %d, tick %d)", what, p.hitTimer, p.hitTick)
		}
	}
	open := func(u *ui) {
		p = setTestPage(u)
		p.search.SetText("security")
		setSearchOpen(p, "Security notifications")
		if p.hit == nil {
			failf("nothing revealed")
		}
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"open", stepOpenSettings},
		uiStep{"another screen", func(u *ui) bool {
			open(u)
			p.Select("general")
			over("another screen")
			return true
		}},
		uiStep{"nested", func(u *ui) bool {
			open(u)
			p.push("x", gtk.NewLabel("x"))
			over("nested")
			// The entry leads out of the nested screen again.
			setSearchOpen(p, "Security notifications")
			if p.Nested() || p.hit == nil {
				failf("nested %v, revealed %v", p.Nested(), p.hit != nil)
			}
			return true
		}},
		uiStep{"closed", func(u *ui) bool {
			p.close()
			over("closed")
			if len(p.shown) != 0 {
				failf("a closed page holds %d rows", len(p.shown))
			}
			p.reveal("security")
			over("reveal on a closed page")
			return true
		}},
	)...)
}

var setSearchCatalog sync.Once

// TestSettingsSearchSameTitles: two rows of a screen that read the same in
// a translation are both found, and each opens its own row.
func TestSettingsSearchSameTitles(t *testing.T) {
	setTestIsolate(t)
	setSearchCatalog.Do(func() {
		i18n.Register("x-setsearch", "Settings search test", map[string]string{
			"Incoming calls": "Eingehend", "Incoming sounds": "Eingehend", "Notifications": "Benachrichtigungen",
			"Play sounds for incoming calls": "Töne für Anrufe", "Play sounds for incoming messages": "Töne für Nachrichten",
		})
	})
	prev := i18n.Current()
	if err := i18n.SetLanguage("x-setsearch"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = i18n.SetLanguage(prev) })
	b := newSetTestBackend()
	focused := func(i int) uiStep {
		return uiStep{"switch focused", func(u *ui) bool { return setSearchFocused(u, setTestSwitches(setTestPage(u))[i]) }}
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"open", stepOpenSettings},
		uiStep{"both found", func(u *ui) bool {
			got := setSearchFor(setTestPage(u), "TÖNE FÜR")
			want := []string{"Eingehend | Benachrichtigungen · Töne für Anrufe", "Eingehend | Benachrichtigungen · Töne für Nachrichten"}
			if !slices.Equal(got, want) {
				failf("found %q", got)
			}
			return true
		}},
		uiStep{"open the second", func(u *ui) bool {
			setSearchRows(setTestPage(u))[1].Activate()
			return true
		}},
		focused(6),
		uiStep{"open the first", func(u *ui) bool {
			setSearchRows(setTestPage(u))[0].Activate()
			return true
		}},
		focused(5),
	)...)
}

// TestSettingsSearchKeyboard: Down goes from the search box into the
// results, Enter opens the first one, and Escape goes back one step at a
// time.
func TestSettingsSearchKeyboard(t *testing.T) {
	setTestIsolate(t)
	b := newSetTestBackend()
	var p *settingsPage
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"open", stepOpenSettings},
		uiStep{"nothing to open", func(u *ui) bool {
			p = setTestPage(u)
			p.search.Emit("activate")
			p.search.SetText("nothing like this")
			p.search.Emit("activate")
			if p.Selected() != "" || p.focusFirstItem() {
				failf("opened %q", p.Selected())
			}
			return true
		}},
		uiStep{"down", func(u *ui) bool {
			p.search.SetText("read rec")
			if !p.focusFirstItem() || !setSearchFocused(u, setSearchRows(p)[0]) {
				failf("the first result is not focused")
			}
			return true
		}},
		uiStep{"escape in the results clears the search", func(u *ui) bool {
			p.escape()
			if p.closed || p.search.Text() != "" || len(setSearchRows(p)) != 8 || !setSearchFocused(u, p.search) {
				failf("closed %v, query %q, %d entries, search focused %v", p.closed, p.search.Text(), len(setSearchRows(p)), setSearchFocused(u, p.search))
			}
			return true
		}},
		uiStep{"enter opens the first result", func(u *ui) bool {
			p.search.SetText("security")
			p.search.Emit("activate")
			if p.Selected() != "account" {
				failf("opened %q", p.Selected())
			}
			return true
		}},
		uiStep{"its control is focused", func(u *ui) bool {
			hits := setTestFind(p.body, "settings-search-hit")
			return len(hits) == 1 && setSearchFocused(u, hits[0])
		}},
		uiStep{"escape in a nested screen leaves it", func(u *ui) bool {
			setTestAs[*gtk.Button](setTestFind(p.body, "settings-search-hit")[0]).Emit("clicked")
			setTestSwitches(p)[0].GrabFocus()
			if !p.Nested() || !setSearchFocused(u, setTestSwitches(p)[0]) {
				failf("nested %v", p.Nested())
			}
			p.escape()
			if p.Nested() || p.search.Text() != "security" {
				failf("nested %v, query %q", p.Nested(), p.search.Text())
			}
			return true
		}},
		uiStep{"then clears the search", func(u *ui) bool {
			p.escape()
			if p.closed || p.search.Text() != "" || p.Selected() != "account" {
				failf("closed %v, query %q, on %q", p.closed, p.search.Text(), p.Selected())
			}
			return true
		}},
		uiStep{"escape in the search clears it before a nested screen", func(u *ui) bool {
			p.push("x", gtk.NewLabel("x"))
			p.search.SetText("a")
			p.search.GrabFocus()
			p.escape()
			if !p.Nested() || p.search.Text() != "" {
				failf("nested %v, query %q", p.Nested(), p.search.Text())
			}
			return true
		}},
		uiStep{"then leaves it and closes", func(u *ui) bool {
			p.escape()
			if p.Nested() || p.closed {
				failf("nested %v, closed %v", p.Nested(), p.closed)
			}
			p.escape()
			if !p.closed {
				failf("still open")
			}
			return true
		}},
	)...)
}

// TestSettingsSearchFitsColumn: the results fit the column at its narrowest
// and the largest UI scale (row titles are longer than screen titles).
func TestSettingsSearchFitsColumn(t *testing.T) {
	advTestIsolate(t, "")
	minWidth := func(p *settingsPage) int {
		w, _, _, _ := p.list.Measure(gtk.OrientationHorizontal, -1)
		return w
	}
	var before int
	runUISteps(t, newAdvTestBackend(""), Options{}, steps(
		stepLoaded,
		uiStep{"open", stepOpenSettings},
		uiStep{"every row", func(u *ui) bool {
			p := setTestPage(u)
			p.search.SetText("e")
			for _, r := range p.rows {
				r.SetVisible(true)
			}
			before = minWidth(p)
			settingsPrefsOf(u.c.host()).Update(func(s model.Settings) model.Settings {
				s.FontScale = 150
				return s
			}, nil)
			return true
		}},
		uiStep{"fits at 150%", func(u *ui) bool {
			w := minWidth(setTestPage(u))
			if w <= before {
				return false // not restyled yet
			}
			if w > settingsColumnMin {
				failf("the results need %d px, the column has %d", w, settingsColumnMin)
			}
			return true
		}},
	)...)
}

// TestSettingsSearchSelection: the opened result is the selected entry
// while the results show, its screen once the list is back.
func TestSettingsSearchSelection(t *testing.T) {
	setTestIsolate(t)
	b := newSetTestBackend()
	selected := func(p *settingsPage) string {
		var out []string
		for _, r := range setSearchRows(p) {
			if setTestAs[*gtk.ListBoxRow](r).IsSelected() {
				out = append(out, setSearchText(r))
			}
		}
		return strings.Join(out, ", ")
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"open", stepOpenSettings},
		uiStep{"selection", func(u *ui) bool {
			p := setTestPage(u)
			p.search.SetText("theme")
			setSearchOpen(p, "Theme")
			if got := selected(p); got != "Theme | Chats" {
				failf("opened: selected %q", got)
			}
			p.search.DeleteText(3, -1) // "the", as Backspace leaves it
			if got := selected(p); got != "Theme | Chats" {
				failf("another query: selected %q", got)
			}
			p.search.SetText("")
			if got := selected(p); !strings.HasPrefix(got, "Chats | ") {
				failf("search cleared: selected %q", got)
			}
			return true
		}},
	)...)
	// Nothing selected yet: clearing the search selects nothing.
	setTestIsolate(t)
	runUISteps(t, newSetTestBackend(), Options{}, steps(
		stepLoaded,
		uiStep{"open", stepOpenSettings},
		uiStep{"none", func(u *ui) bool {
			p := setTestPage(u)
			p.search.SetText("theme")
			p.search.SetText("")
			if got := selected(p); got != "" {
				failf("selected %q", got)
			}
			return true
		}},
	)...)
}

// TestSettingsNestedCleanup: a nested screen, built after its parent, stops
// listening to the settings when it is left.
func TestSettingsNestedCleanup(t *testing.T) {
	setTestIsolate(t)
	b := newSetTestBackend()
	var before int
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"open", stepOpenSettings},
		uiStep{"security and back", func(u *ui) bool {
			p := setTestPage(u)
			count := func() int { return len(u.c.prefsState().listeners) }
			before = count()
			p.Select("account")
			setTestAs[*gtk.Button](setTestFind(p.body, "settings-link")[1]).Emit("clicked")
			if !p.Nested() || count() != before+1 {
				failf("nested %v, %d listeners, %d before", p.Nested(), count(), before)
			}
			p.Pop()
			if count() != before {
				failf("%d listeners after leaving the nested screen, %d before", count(), before)
			}
			p.push(settingsSecurityTitle(), newSettingsSecurity(p.ctx()))
			p.close()
			if count() != before {
				failf("%d listeners after closing the page, %d before", count(), before)
			}
			return true
		}},
	)...)
}

// TestSettingsSearchA11y: a found row is a list item named by its title,
// so a screen reader reads what it opens.
func TestSettingsSearchA11y(t *testing.T) {
	probe := newATSPIProbe(t)
	setTestIsolate(t)
	b := newSetTestBackend()
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"search", func(u *ui) bool {
			if !stepOpenSettings(u) {
				return false
			}
			setTestPage(u).search.SetText("read rec")
			return true
		}},
		stepATSPI(probe, "result", func() []string { return []string{"state", "Read receipts", "list item"} }, func(_ *ui, r atspiReply) {
			if !r.Found || !strings.Contains(r.Name, "Privacy") {
				failf("result %+v", r)
			}
		}),
	)...)
}
