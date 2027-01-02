// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// advTestBackend adds a stored custom.css and a model.Reconnector to
// setTestBackend.
type advTestBackend struct {
	*setTestBackend
	cmu          sync.Mutex
	css          string
	cssSets      int
	loadErr      error
	setErr       error
	reconnects   int
	reconnectErr error
	hold         chan struct{} // non-nil: SetCustomCSS waits for it
}

func newAdvTestBackend(css string) *advTestBackend {
	return &advTestBackend{setTestBackend: newSetTestBackend(), css: css}
}

func (b *advTestBackend) CustomCSS(context.Context) (string, error) {
	b.cmu.Lock()
	defer b.cmu.Unlock()
	return b.css, b.loadErr
}

func (b *advTestBackend) SetCustomCSS(_ context.Context, css string) error {
	b.cmu.Lock()
	hold := b.hold
	b.cmu.Unlock()
	if hold != nil {
		<-hold
	}
	b.cmu.Lock()
	defer b.cmu.Unlock()
	if len(css) > model.MaxCustomCSS {
		return model.ErrInvalid
	}
	if b.setErr != nil {
		return b.setErr
	}
	b.css = css
	b.cssSets++
	return nil
}

func (b *advTestBackend) Reconnect(context.Context) error {
	b.cmu.Lock()
	defer b.cmu.Unlock()
	b.reconnects++
	return b.reconnectErr
}

func (b *advTestBackend) state() (css string, sets, reconnects int) {
	b.cmu.Lock()
	defer b.cmu.Unlock()
	return b.css, b.cssSets, b.reconnects
}

func (b *advTestBackend) setDisk(css string, err error) {
	b.cmu.Lock()
	b.css, b.loadErr = css, err
	b.cmu.Unlock()
}

// advTestIsolate gives the test the settings registries plus the
// Advanced screen and its extensions, a clean environment and a layer
// recorder (name → last sheet set, delegating to GTK).
func advTestIsolate(t *testing.T, env string) map[string]string {
	t.Helper()
	setTestIsolate(t)
	advancedRegisterScreen()
	advancedRegisterExtensions()
	prevEnv := customCSSLookupEnv
	customCSSLookupEnv = func(k string) (string, bool) {
		if k == envSafeCSS && env != "" {
			return env, true
		}
		return "", false
	}
	layers := map[string]string{}
	prevSet := customCSSSetLayer
	customCSSSetLayer = func(h *Host, name, css string) error {
		err := h.SetCSSLayerAt(name, css, customCSSRank(name))
		if err == nil {
			layers[name] = css
		}
		return err
	}
	prevAsk := advancedAskReconnect
	t.Cleanup(func() {
		customCSSLookupEnv = prevEnv
		customCSSSetLayer = prevSet
		advancedAskReconnect = prevAsk
	})
	return layers
}

// advTestOpen opens Settings → Advanced and waits for the editor.
var advTestOpen = []uiStep{
	stepLoaded,
	{"open advanced", func(u *ui) bool {
		openSettings(u.c.host()).Select(advancedScreenID)
		return true
	}},
	{"editor loaded", func(u *ui) bool {
		e := customCSSStateOf(u.c.host()).editor
		return e != nil && !e.loading
	}},
}

func advTestEditor(u *ui) *customCSSEditor { return customCSSStateOf(u.c.host()).editor }

// advTestOrder is the user layer order of u.
func advTestOrder(u *ui) []string { return slices.Clone(u.css.layerOrder) }

// advTestTop reports whether names are the last user layers, in order.
func advTestTop(u *ui, names ...string) bool {
	o := advTestOrder(u)
	return len(o) >= len(names) && slices.Equal(o[len(o)-len(names):], names)
}

func TestThemeSelectorDraftLive(t *testing.T) {
	layers := advTestIsolate(t, "")
	b := newAdvTestBackend(".bubble-text { font-weight: 700; }")
	var s *themeSelector
	runUISteps(t, b, Options{Theme: "system"}, steps(
		stepLoaded,
		uiStep{"light theme", func(u *ui) bool {
			if b.saveCount() == 0 {
				settingsPrefsOf(u.c.host()).Update(func(st model.Settings) model.Settings {
					st.Theme = "light"
					return st
				}, nil)
			}
			return b.saveCount() == 1 && !settingsPrefsOf(u.c.host()).Busy() && !themeSelIsDark(u.c.host())
		}},
		advTestOpen[1:],
		uiStep{"nothing selected", func(u *ui) bool {
			s = openThemeSelector(u.c.host())
			if s == nil {
				failf("no selector")
				return true
			}
			if s.Group() != "" || !s.hint.Visible() || s.actions.Visible() || s.editor.Visible() || s.preview.VisibleChildName() != themeSelNoPreview {
				failf("initial state")
			}
			if _, ok := layers[themeSelDraftLayer]; ok {
				failf("draft layer before a group was picked")
			}
			return true
		}},
		uiStep{"select Chat Bubble", func(u *ui) bool {
			if s.Select("Nope") {
				failf("unknown group selected")
			}
			// Through the dropdown, as a user would.
			s.groupDD.SetSelected(4)
			if s.Group() != "Chat Bubble" || s.preview.VisibleChildName() != "Chat Bubble" || !s.actions.Visible() {
				failf("group %q", s.Group())
			}
			if got := slices.Sorted(func(yield func(string) bool) {
				for k := range s.rows {
					if !yield(k) {
						return
					}
				}
			}); !slices.Equal(got, themeSelLabels("Chat Bubble", false)) {
				failf("rows %v", got)
			}
			if s.Warnings() != "" || layers[themeSelDraftLayer] != "" {
				failf("untouched group: warn %q draft %q", s.Warnings(), layers[themeSelDraftLayer])
			}
			return true
		}},
		uiStep{"draft applies live", func(u *ui) bool {
			s.SetDraft("sent bubble bg", "#ffd6a5")
			if !strings.Contains(layers[themeSelDraftLayer], "#ffd6a5") || !advTestTop(u, themeSelDraftLayer, customCSSLayer) {
				failf("draft layer %q order %v", layers[themeSelDraftLayer], advTestOrder(u))
			}
			// The colour button follows the entry.
			if c := s.rows["sent bubble bg"].btn.RGBA(); c == nil || themeSelFloatHex(c.Red(), c.Green(), c.Blue(), c.Alpha()) != "#ffd6a5" {
				failf("button colour")
			}
			// A colour picked in the dialog lands in the entry.
			pick := s.rows["received bubble bg"]
			cyan := gdk.NewRGBA(0, 1, 1, 1)
			pick.btn.SetRGBA(&cyan)
			if got := pick.entry.Text(); got != "#00ffff" {
				failf("picked %q", got)
			}
			s.SetDraft("sent bubble text", "zz")
			if !s.rows["sent bubble text"].entry.HasCSSClass("error") || strings.Contains(layers[themeSelDraftLayer], "zz") {
				failf("invalid entry")
			}
			s.SetDraft("received bubble text", "#ffffff") // white on cyan
			if !strings.Contains(s.Warnings(), "received bubble text") {
				failf("no contrast warning: %q", s.Warnings())
			}
			if s.SetDraft("nope", "#000") {
				failf("unknown label")
			}
			return true
		}},
		uiStep{"save persists valid colours", func(u *ui) bool {
			s.Save()
			return b.saveCount() == 2
		}},
		uiStep{"saved layer", func(u *ui) bool {
			got := b.lastSave().ThemeColors["Chat Bubble"]
			if got["sent bubble bg"] != "#ffd6a5" || got["received bubble bg"] != "#00ffff" || got["received bubble text"] != "#ffffff" {
				failf("saved %v", got)
			}
			if _, ok := got["sent bubble text"]; ok {
				failf("invalid colour saved")
			}
			if u.toastLabel.Text() != themeSelInvalid {
				failf("toast %q", u.toastLabel.Text())
			}
			if !strings.Contains(layers[themeSelLayer], "#ffd6a5") || !advTestTop(u, themeSelLayer, themeSelDraftLayer, customCSSLayer) {
				failf("theme layer %q order %v", layers[themeSelLayer], advTestOrder(u))
			}
			return true
		}},
		uiStep{"reset restores the defaults in the draft", func(u *ui) bool {
			s.Reset()
			if s.rows["sent bubble bg"].entry.Text() != "#d9fdd3" || s.Draft()["sent bubble bg"] != "#d9fdd3" || s.Warnings() != "" {
				failf("reset draft %v", s.Draft())
			}
			// The draft overrides the saved colour with the default.
			if !strings.Contains(layers[themeSelDraftLayer], "#d9fdd3") {
				failf("reset draft layer %q", layers[themeSelDraftLayer])
			}
			if b.saveCount() != 2 {
				failf("reset saved")
			}
			return true
		}},
		uiStep{"dark theme edits the dark labels", func(u *ui) bool {
			settingsPrefsOf(u.c.host()).Update(func(st model.Settings) model.Settings {
				st.Theme = "dark"
				return st
			}, nil)
			_, ok := s.rows["sent bubble dark bg"]
			return ok && len(s.rows) == 4 && themeSelIsDark(u.c.host())
		}},
		uiStep{"a scheme flip without a prefs change refreshes the rows", func(u *ui) bool {
			// A desktop flip in "system" mode or Ctrl+Shift+D under a
			// forced --theme flips the window's theme without touching
			// the preferences.
			if settingsPrefsOf(u.c.host()).Busy() {
				return false // the previous step's save is still running
			}
			saves := b.saveCount()
			if !s.SetDraft("sent bubble dark bg", "#123456") {
				failf("no dark row")
			}
			u.theme.setMode("light")
			if themeSelIsDark(u.c.host()) || !slices.Equal(slices.Sorted(maps.Keys(s.rows)), themeSelLabels("Chat Bubble", false)) {
				failf("light flip: rows %v", slices.Sorted(maps.Keys(s.rows)))
			}
			u.theme.setMode("dark")
			if !slices.Equal(slices.Sorted(maps.Keys(s.rows)), themeSelLabels("Chat Bubble", true)) {
				failf("dark flip: rows %v", slices.Sorted(maps.Keys(s.rows)))
			}
			// The draft (both themes) survives the rebuilds.
			if s.rows["sent bubble dark bg"].entry.Text() != "#123456" {
				failf("draft lost: %q", s.rows["sent bubble dark bg"].entry.Text())
			}
			// Other class changes on the window do not rebuild.
			r := s.rows["sent bubble dark bg"]
			u.window.AddCSSClass("w4l-test-class")
			u.window.RemoveCSSClass("w4l-test-class")
			if s.rows["sent bubble dark bg"] != r {
				failf("rebuilt on an unrelated class change")
			}
			if b.saveCount() != saves {
				failf("saved: %d → %d", saves, b.saveCount())
			}
			return true
		}},
		uiStep{"leaving drops the draft", func(u *ui) bool {
			setTestPage(u).Select("general")
			if _, ok := layers[themeSelDraftLayer]; ok && layers[themeSelDraftLayer] != "" {
				failf("draft layer kept")
			}
			if slices.Contains(advTestOrder(u), themeSelDraftLayer) || !slices.Contains(advTestOrder(u), themeSelLayer) {
				failf("order %v", advTestOrder(u))
			}
			if openThemeSelector(u.c.host()) != nil || s.Select("Button") {
				failf("selector still open")
			}
			s.Save()
			s.Reset()
			return b.saveCount() == 3 // the theme change only
		}},
	)...)
}

func TestCustomCSSEditor(t *testing.T) {
	layers := advTestIsolate(t, "")
	start := ".bubble-text { font-weight: 700; }"
	b := newAdvTestBackend(start)
	var e *customCSSEditor
	var p *settingsPage
	runUISteps(t, b, Options{}, steps(
		uiStep{"startup applies custom.css", func(u *ui) bool {
			st := customCSSStateOf(u.c.host())
			return st.committed == start && layers[customCSSLayer] == start && advTestTop(u, customCSSLayer)
		}},
		advTestOpen,
		uiStep{"loaded", func(u *ui) bool {
			e, p = advTestEditor(u), setTestPage(u)
			if e.Text() != start || e.status.Text() != customCSSApplied || e.placeholder.Visible() {
				failf("text %q status %q", e.Text(), e.status.Text())
			}
			e.buf.SetText(".bubble-text { font-weight: 400; }")
			if !e.debounce.Pending() {
				failf("typing did not debounce")
			}
			return true
		}},
		uiStep{"live preview", func(u *ui) bool {
			return layers[customCSSLayer] == ".bubble-text { font-weight: 400; }" && e.previewed && e.status.Text() == customCSSApplied
		}},
		uiStep{"parse error keeps the layer", func(u *ui) bool {
			e.buf.SetText(".bubble-text {\n  colr: red;\n}")
			e.preview()
			if !strings.HasPrefix(e.status.Text(), "Line 2, column 3:") || !e.status.HasCSSClass("error") {
				failf("status %q", e.status.Text())
			}
			if layers[customCSSLayer] != ".bubble-text { font-weight: 400; }" {
				failf("layer replaced")
			}
			e.Save()
			if _, sets, _ := b.state(); sets != 0 || u.toastLabel.Text() != customCSSToastFix {
				failf("bad CSS saved (%d) toast %q", sets, u.toastLabel.Text())
			}
			e.buf.SetText("@import url(file:///etc/passwd);")
			e.preview()
			if !strings.Contains(e.status.Text(), "@import") {
				failf("import status %q", e.status.Text())
			}
			return true
		}},
		uiStep{"revert while a preview is pending", func(u *ui) bool {
			e.buf.SetText(".x { color: red; }")
			e.Revert()
			if e.debounce.Pending() || e.Text() != start || e.previewed || layers[customCSSLayer] != start || e.status.Text() != customCSSApplied {
				failf("revert: %q previewed %v layer %q", e.Text(), e.previewed, layers[customCSSLayer])
			}
			return true
		}},
		uiStep{"escape with unsaved edits stays", func(u *ui) bool {
			if e.escape() {
				failf("escape guarded without edits")
			}
			// A pending preview is cancelled first, then the edits are kept.
			e.buf.SetText(".y { color: red; }")
			if !e.escape() || e.debounce.Pending() || e.status.Text() != customCSSPreviewOff {
				failf("escape pending: %q", e.status.Text())
			}
			if !e.escape() || e.status.Text() != customCSSUnsaved || u.fullPages.top() != settingsPageID {
				failf("escape: %q", e.status.Text())
			}
			// A preview that hides everything is undone by Escape.
			e.buf.SetText("* { opacity: 0; }")
			e.preview()
			if layers[customCSSLayer] != "* { opacity: 0; }" || !e.previewed {
				failf("hiding preview not applied")
			}
			if !e.escape() || e.previewed || layers[customCSSLayer] != start || e.Text() != "* { opacity: 0; }" {
				failf("escape did not undo the preview: layer %q", layers[customCSSLayer])
			}
			e.Revert()
			return true
		}},
		uiStep{"too large is refused", func(u *ui) bool {
			// Pastes that would make the text too large to edit are
			// refused before they reach the buffer: over the size limit,
			// or one line over customCSSMaxEditLine (Pango lays a
			// paragraph out in one piece).
			line := ".a { color: red; } /* padding padding padding padding */\n"
			e.buf.InsertAtCursor(strings.Repeat(line, model.MaxCustomCSS/len(line)+1))
			if e.Text() != start || !strings.Contains(e.status.Text(), "too large") {
				failf("huge paste: %d bytes, status %q", len(e.Text()), e.status.Text())
			}
			e.buf.InsertAtCursor(strings.Repeat("a", customCSSMaxEditLine+1))
			if e.Text() != start || e.status.Text() != customCSSPasteTooLarge {
				failf("long line pasted: %d bytes", len(e.Text()))
			}
			// The line is the caret's whole line: the text before and
			// after the caret counts too, in bytes (as when loading).
			at := func(line, off int) {
				it, ok := e.buf.IterAtLineOffset(line, off)
				if !ok {
					failf("no iter %d:%d", line, off)
				}
				e.buf.PlaceCursor(it)
			}
			long := strings.Repeat("b", customCSSMaxEditLine-5)
			e.buf.SetText("a {}\n" + long + "\nc {}")
			e.setStatus("", false)
			at(1, 3)
			e.buf.InsertAtCursor("123456") // 16 KiB + 1 across the caret
			if e.Text() != "a {}\n"+long+"\nc {}" || e.status.Text() != customCSSPasteTooLarge {
				failf("line around the caret ignored: %d bytes, %q", len(e.Text()), e.status.Text())
			}
			e.setStatus("", false)
			e.buf.InsertAtCursor("12345") // exactly 16 KiB
			e.buf.InsertAtCursor("\nx")   // splits the line
			if e.Text() != "a {}\nbbb12345\nx"+long[3:]+"\nc {}" || e.status.Text() != "" {
				failf("fitting inserts refused: %q", e.status.Text())
			}
			wide := strings.Repeat("é", customCSSMaxEditLine/2) // 8 Ki characters, 16 KiB
			e.buf.SetText(wide)
			at(0, customCSSMaxEditLine/2)
			e.buf.InsertAtCursor("a")
			if e.Text() != wide || e.status.Text() != customCSSPasteTooLarge {
				failf("line counted in characters: %d bytes", len(e.Text()))
			}
			// The total counts bytes too: ~512 Ki characters, 1 MiB - 1.
			wline := strings.Repeat("é", 1000) + "\n"
			full := strings.Repeat(wline, model.MaxCustomCSS/len(wline))
			full += strings.Repeat("a", model.MaxCustomCSS-1-len(full))
			e.buf.SetText(full)
			e.setStatus("", false)
			e.buf.InsertAtCursor("ab")
			if len(e.Text()) != len(full) || e.status.Text() != customCSSPasteTooLarge {
				failf("total counted in characters: %d bytes", len(e.Text()))
			}
			e.setStatus("", false)
			e.buf.InsertAtCursor("a")
			if len(e.Text()) != model.MaxCustomCSS || e.status.Text() != "" {
				failf("insert up to the limit refused: %d bytes", len(e.Text()))
			}
			e.buf.SetText(start)
			// Near the limit the size counter shows.
			e.buf.SetText(strings.Repeat(line, model.MaxCustomCSS*95/100/len(line)))
			e.preview()
			if !e.size.Visible() || e.size.HasCSSClass("error") {
				failf("size counter %q", e.size.Text())
			}
			if _, sets, _ := b.state(); sets != 0 {
				failf("saved")
			}
			return true
		}},
		uiStep{"empty shows the placeholder", func(u *ui) bool {
			if err := checkHint(e.view, e.placeholder); err != nil {
				failf("%v", err)
			}
			return true
		}},
		uiStep{"save", func(u *ui) bool {
			e.buf.SetText(".bubble-text { font-style: italic; }")
			e.Save()
			if e.save.Sensitive() {
				failf("save button active while saving")
			}
			return true
		}},
		uiStep{"saved", func(u *ui) bool {
			css, sets, _ := b.state()
			if sets != 1 || e.saving {
				return false
			}
			st := customCSSStateOf(u.c.host())
			if css != ".bubble-text { font-style: italic; }" || st.committed != css || st.saved != css || e.previewed || u.toastLabel.Text() != customCSSToastSaved {
				failf("saved %q committed %q toast %q", css, st.committed, u.toastLabel.Text())
			}
			return true
		}},
		uiStep{"failed save keeps the committed sheet", func(u *ui) bool {
			b.cmu.Lock()
			b.setErr = errors.New("disk full")
			b.cmu.Unlock()
			e.buf.SetText(".bubble-text { opacity: 0.9; }")
			e.Save()
			return true
		}},
		uiStep{"save failed", func(u *ui) bool {
			if e.saving || u.toastLabel.Text() != customCSSToastSaveErr {
				return false
			}
			if customCSSStateOf(u.c.host()).committed != ".bubble-text { font-style: italic; }" || !e.previewed {
				failf("committed changed")
			}
			return true
		}},
		uiStep{"leaving restores the committed sheet", func(u *ui) bool {
			e.buf.SetText(".bubble-text { opacity: 0.5; }") // pending preview
			p.Select("general")
			if !e.closed || e.debounce.Pending() || layers[customCSSLayer] != ".bubble-text { font-style: italic; }" {
				failf("leave: layer %q", layers[customCSSLayer])
			}
			if customCSSStateOf(u.c.host()).editor != nil {
				failf("editor still registered")
			}
			// A closed editor ignores everything.
			e.preview()
			e.Save()
			e.Revert()
			e.Reloaded("x", nil)
			e.leave()
			return true
		}},
		uiStep{"back to Advanced", func(u *ui) bool {
			b.cmu.Lock()
			b.setErr = nil
			b.cmu.Unlock()
			p.Select(advancedScreenID)
			return true
		}},
		uiStep{"reloaded editor", func(u *ui) bool {
			return advTestEditor(u) != nil && !advTestEditor(u).loading
		}},
		uiStep{"save empty", func(u *ui) bool {
			e = advTestEditor(u)
			e.buf.SetText("  ")
			e.Save()
			return true
		}},
		uiStep{"layer gone", func(u *ui) bool {
			css, _, _ := b.state()
			return css == "  " && !slices.Contains(advTestOrder(u), customCSSLayer) && e.status.Text() == ""
		}},
	)...)
}

func TestAdvancedReload(t *testing.T) {
	layers := advTestIsolate(t, "")
	b := newAdvTestBackend("")
	var e *customCSSEditor
	var reload *gtk.Button
	runUISteps(t, b, Options{}, steps(
		advTestOpen,
		uiStep{"edit, then reload from disk", func(u *ui) bool {
			e = advTestEditor(u)
			btns := setTestFind(setTestPage(u).body, "advanced-reload")
			if len(btns) != 1 {
				failf("reload buttons %d", len(btns))
				return true
			}
			reload = setTestAs[*gtk.Button](btns[0])
			e.buf.SetText(".preview { color: red; }")
			e.preview()
			b.setDisk(".bubble-text { font-weight: 300; }", nil)
			reload.Emit("clicked")
			if reload.Sensitive() {
				failf("reload active while loading")
			}
			return true
		}},
		uiStep{"reloaded", func(u *ui) bool {
			if u.toastLabel.Text() != advancedReloaded {
				return false
			}
			st := customCSSStateOf(u.c.host())
			if e.Text() != ".bubble-text { font-weight: 300; }" || st.committed != e.Text() || layers[customCSSLayer] != e.Text() || e.previewed || !reload.Sensitive() {
				failf("reload: text %q committed %q", e.Text(), st.committed)
			}
			// A sheet GTK refuses: the previous one stays.
			e.buf.SetText(".preview { color: blue; }")
			e.preview()
			b.setDisk(".bubble-text { colr: red; }", nil)
			reload.Emit("clicked")
			return true
		}},
		uiStep{"refused", func(u *ui) bool {
			if !strings.HasPrefix(u.toastLabel.Text(), "Custom CSS has errors and wasn't applied: Line 1") {
				return false
			}
			st := customCSSStateOf(u.c.host())
			if st.committed != ".bubble-text { font-weight: 300; }" || layers[customCSSLayer] != st.committed || st.err == nil {
				failf("refused reload: committed %q layer %q", st.committed, layers[customCSSLayer])
			}
			if e.Text() != ".bubble-text { colr: red; }" || !e.status.HasCSSClass("error") || e.previewed {
				failf("editor after a refused reload: %q", e.Text())
			}
			b.setDisk("", errors.New("permission denied"))
			reload.Emit("clicked")
			return true
		}},
		uiStep{"load error", func(u *ui) bool {
			return u.toastLabel.Text() == customCSSToastLoadErr && reload.Sensitive() && customCSSStateOf(u.c.host()).committed == ".bubble-text { font-weight: 300; }"
		}},
	)...)
}

func TestAdvancedReconnect(t *testing.T) {
	advTestIsolate(t, "")
	b := newAdvTestBackend("")
	var asked int
	answer := false
	advancedAskReconnect = func(_ *Host, done func(bool)) {
		asked++
		done(answer)
	}
	var btn *gtk.Button
	runUISteps(t, b, Options{}, steps(
		advTestOpen,
		uiStep{"cancel does nothing", func(u *ui) bool {
			btns := setTestFind(setTestPage(u).body, "advanced-reconnect")
			if len(btns) != 1 {
				failf("reconnect buttons %d", len(btns))
				return true
			}
			btn = setTestAs[*gtk.Button](btns[0])
			btn.Emit("clicked")
			if _, _, n := b.state(); asked != 1 || n != 0 {
				failf("asked %d reconnects %d", asked, n)
			}
			answer = true
			btn.Emit("clicked")
			if btn.Sensitive() || u.toastLabel.Text() != advancedReconnecting {
				failf("not busy / toast %q", u.toastLabel.Text())
			}
			return true
		}},
		uiStep{"reconnected", func(u *ui) bool {
			_, _, n := b.state()
			return n == 1 && btn.Sensitive()
		}},
		uiStep{"failure toasts", func(u *ui) bool {
			b.cmu.Lock()
			b.reconnectErr = errors.New("not logged in")
			b.cmu.Unlock()
			btn.Emit("clicked")
			return true
		}},
		uiStep{"failed", func(u *ui) bool {
			return u.toastLabel.Text() == advancedReconnectErr && btn.Sensitive()
		}},
	)...)

	// Without a Reconnector the section is hidden; without a window the
	// real confirmation answers no.
	b2 := newSetTestBackend()
	runUISteps(t, b2, Options{}, steps(
		advTestOpen,
		uiStep{"no reconnect section", func(u *ui) bool {
			if n := len(setTestFind(setTestPage(u).body, "advanced-reconnect")); n != 0 {
				failf("reconnect buttons %d", n)
			}
			var got *bool
			advancedAskReconnect = func(h *Host, done func(bool)) { done(false) }
			advancedAskReconnect(&Host{}, func(yes bool) { got = &yes })
			if got == nil || *got {
				failf("ask")
			}
			return true
		}},
	)...)
}

func TestAdvancedConfirmDialog(t *testing.T) {
	advTestIsolate(t, "")
	b := newAdvTestBackend("")
	ask := advancedAskReconnect
	var answered []bool
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"no window: no", func(u *ui) bool {
			ask(&Host{}, func(yes bool) { answered = append(answered, yes) })
			if !slices.Equal(answered, []bool{false}) {
				failf("answered %v", answered)
			}
			ask(u.c.host(), func(yes bool) { answered = append(answered, yes) })
			return true
		}},
		uiStep{"dialog shown", func(u *ui) bool {
			for _, w := range gtk.WindowListToplevels() {
				win, ok := w.(interface {
					Modal() bool
					IsVisible() bool
					Close()
				})
				if !ok || !win.Modal() || !win.IsVisible() {
					continue
				}
				win.Close() // Escape / close = Cancel
				return true
			}
			return false
		}},
		uiStep{"cancelled", func(u *ui) bool { return slices.Equal(answered, []bool{false, false}) }},
	)...)
}

func TestCustomCSSStartupSafe(t *testing.T) {
	layers := advTestIsolate(t, "1")
	b := newAdvTestBackend(".bubble-text { font-weight: 700; }")
	b.cur.ThemeColors = model.ThemeColors{"Button": {"toggle bg": "#123456"}}
	b.unlinked = true // opens on the login page: the toast waits for the chats
	runUISteps(t, b, Options{}, steps(
		advTestOpen,
		uiStep{"safe mode toast", func(u *ui) bool { return u.toastLabel.Text() == customCSSToastSafe }},
		uiStep{"not applied", func(u *ui) bool {
			st := customCSSStateOf(u.c.host())
			if !st.safe || st.committed != "" || slices.Contains(advTestOrder(u), customCSSLayer) {
				failf("safe mode applied the CSS: %+v %v", st, advTestOrder(u))
			}
			e := advTestEditor(u)
			if e.Text() != ".bubble-text { font-weight: 700; }" || e.status.Text() != customCSSSafeStatus {
				failf("editor %q status %q", e.Text(), e.status.Text())
			}
			// The saved theme colours still apply (they are settings).
			return strings.Contains(layers[themeSelLayer], "#123456")
		}},
		uiStep{"an explicit preview applies", func(u *ui) bool {
			advTestEditor(u).preview()
			return layers[customCSSLayer] == ".bubble-text { font-weight: 700; }"
		}},
	)...)
}

func TestCustomCSSStartupErrors(t *testing.T) {
	layers := advTestIsolate(t, "")
	b := newAdvTestBackend(".bubble-text { colr: red; }")
	runUISteps(t, b, Options{}, steps(
		uiStep{"refused at startup", func(u *ui) bool {
			st := customCSSStateOf(u.c.host())
			if st.err == nil || u.toastLabel.Text() != customCSSToastStartErr {
				return false // not read yet
			}
			if _, ok := layers[customCSSLayer]; ok {
				failf("layer %v", layers)
			}
			return true
		}},
		advTestOpen[1], advTestOpen[2],
		uiStep{"editor shows the error", func(u *ui) bool {
			e := advTestEditor(u)
			return strings.HasPrefix(e.status.Text(), "Line 1, column") && e.status.HasCSSClass("error")
		}},
	)...)

	b2 := newAdvTestBackend("")
	b2.loadErr = errors.New("permission denied")
	runUISteps(t, b2, Options{}, steps(
		uiStep{"load error toasts", func(u *ui) bool { return u.toastLabel.Text() == customCSSToastLoadErr }},
		advTestOpen[1], advTestOpen[2],
		uiStep{"editor load error", func(u *ui) bool {
			e := advTestEditor(u)
			return e.status.Text() == customCSSToastLoadErr && e.view.Editable()
		}},
	)...)

	// No settings service: nothing to load, the editor says so, Save toasts.
	runUISteps(t, newExtBackend(), Options{}, steps(
		advTestOpen,
		uiStep{"no service", func(u *ui) bool {
			e := advTestEditor(u)
			if e.status.Text() != customCSSToastLoadErr {
				failf("status %q", e.status.Text())
			}
			e.buf.SetText(".a { color: red; }")
			e.Save()
			return u.toastLabel.Text() == customCSSToastNoSvc
		}},
	)...)
}

func TestThemeSelCSSParses(t *testing.T) {
	testUI(t)
	// Every label changed, light and dark, through the full app CSS so
	// @define-color names resolve.
	tc := model.ThemeColors{}
	for _, r := range themeSelRules {
		if tc[r.Group] == nil {
			tc[r.Group] = map[string]string{}
		}
		tc[r.Group][r.Label] = "#12345680"
	}
	app, err := embeddedCSS("file:///assets")
	if err != nil {
		t.Fatal(err)
	}
	for name, css := range map[string]string{
		"saved": themeSelCSS(tc),
		"draft": themeSelDraftCSS(nil, "DropDown", tc["DropDown"]),
	} {
		if strings.Count(css, "{") == 0 {
			t.Fatalf("%s: no rules", name)
		}
		errs, warns := loadCSSChecked(gtk.NewCSSProvider(), app+css)
		if len(errs) != 0 || len(warns) != 0 {
			t.Fatalf("%s: errors %v warnings %v\n%s", name, errs, warns, css)
		}
	}
	// The Advanced CSS block of settings.css parses cleanly too.
	errs, warns := loadCSSChecked(gtk.NewCSSProvider(), app)
	if len(errs) != 0 || len(warns) != 0 {
		t.Fatalf("app css: %v %v", errs, warns)
	}
}

func TestAdvancedScreenshotActions(t *testing.T) {
	advTestIsolate(t, "")
	b := newAdvTestBackend(".bubble-text { font-weight: 700; }")
	results := map[string]error{}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"settings-advanced", func(u *ui) bool {
			extensions.shots[advancedShotScreen](u.c.host(), func(err error) { results[advancedShotScreen] = errOrNil(err) })
			return true
		}},
		uiStep{"done", func(u *ui) bool { _, ok := results[advancedShotScreen]; return ok }},
		uiStep{"settings-colors", func(u *ui) bool {
			extensions.shots[advancedShotColors](u.c.host(), func(err error) { results[advancedShotColors] = errOrNil(err) })
			return true
		}},
		uiStep{"colors done", func(u *ui) bool {
			if _, ok := results[advancedShotColors]; !ok {
				return false
			}
			s := openThemeSelector(u.c.host())
			if s == nil || s.Group() != "Chat Bubble" || s.Draft()["sent bubble bg"] != "#ffd6a5" {
				failf("colors state")
			}
			return true
		}},
	)...)
	for k, err := range results {
		if err != errNone {
			t.Errorf("%s: %v", k, err)
		}
	}

	// Without the Advanced screen the actions fail cleanly.
	setTestIsolateScreens(t, true)
	var got []error
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"unregistered", func(u *ui) bool {
			extensions.shots[advancedShotScreen](u.c.host(), func(err error) { got = append(got, err) })
			u.c.host().ClosePage(settingsPageID)
			extensions.shots[advancedShotColors](u.c.host(), func(err error) { got = append(got, err) })
			return len(got) == 2 && got[0] != nil && got[1] != nil
		}},
	)...)
}

// errNone marks a nil error in results (a nil map value is ambiguous).
var errNone = errors.New("none")

func errOrNil(err error) error {
	if err == nil {
		return errNone
	}
	return err
}

func TestCustomCSSLogout(t *testing.T) {
	layers := advTestIsolate(t, "")
	start := ".bubble-text { font-weight: 700; }"
	b := newAdvTestBackend(start)
	b.cur.ThemeColors = model.ThemeColors{"Button": {"toggle bg": "#123456"}}
	var e *customCSSEditor
	runUISteps(t, b, Options{}, steps(
		advTestOpen,
		uiStep{"preview, then log out", func(u *ui) bool {
			e = advTestEditor(u)
			e.buf.SetText(".bubble-text { font-weight: 100; }")
			e.preview()
			if s := openThemeSelector(u.c.host()); s == nil || !s.Select("Button") || !s.SetDraft("toggle bg", "#00ff00") {
				failf("selector")
			}
			b.events <- model.Event{Type: model.EventLoggedOut}
			return true
		}},
		uiStep{"page closed, committed sheet back", func(u *ui) bool {
			if setTestPage(u) != nil || !e.closed {
				return false
			}
			st := customCSSStateOf(u.c.host())
			if st.committed != start || layers[customCSSLayer] != start || slices.Contains(advTestOrder(u), themeSelDraftLayer) {
				failf("after logout: committed %q layer %q order %v", st.committed, layers[customCSSLayer], advTestOrder(u))
			}
			if !strings.Contains(layers[themeSelLayer], "#123456") {
				failf("saved theme colours dropped")
			}
			// The state survived Host.Ext's reset: a new editor sees it.
			if u.c.host().ext != nil {
				if _, ok := u.c.host().ext[themeSelKey]; ok {
					failf("selector kept in Ext")
				}
			}
			return true
		}},
	)...)
}

func TestCustomCSSTypingDuringSave(t *testing.T) {
	layers := advTestIsolate(t, "")
	start := ".bubble-text { font-weight: 700; }"
	b := newAdvTestBackend(start)
	hold := make(chan struct{})
	var announced []string
	prev := customCSSAnnounce
	customCSSAnnounce = func(_ *gtk.Label, msg string) { announced = append(announced, msg) }
	t.Cleanup(func() { customCSSAnnounce = prev })
	var e *customCSSEditor
	var h *Host
	runUISteps(t, b, Options{}, steps(
		advTestOpen,
		uiStep{"save, then keep typing", func(u *ui) bool {
			h = u.c.host()
			e = advTestEditor(u)
			b.cmu.Lock()
			b.hold = hold
			b.cmu.Unlock()
			e.buf.SetText(".bubble-text { font-weight: 100; }")
			e.Save()
			e.buf.SetText(".bubble-text { font-weight: 900; }")
			e.preview()
			close(hold)
			return true
		}},
		uiStep{"saved; the newer text is still a preview", func(u *ui) bool {
			if _, sets, _ := b.state(); sets != 1 || e.saving {
				return false
			}
			st := customCSSStateOf(u.c.host())
			if st.committed != ".bubble-text { font-weight: 100; }" || !e.previewed || layers[customCSSLayer] != ".bubble-text { font-weight: 900; }" {
				failf("committed %q previewed %v layer %q", st.committed, e.previewed, layers[customCSSLayer])
			}
			setTestPage(u).Select("general")
			if layers[customCSSLayer] != ".bubble-text { font-weight: 100; }" {
				failf("leaving kept the unsaved sheet: %q", layers[customCSSLayer])
			}
			return true
		}},
		uiStep{"back to Advanced", func(u *ui) bool {
			setTestPage(u).Select(advancedScreenID)
			return true
		}},
		uiStep{"editor loaded", func(u *ui) bool {
			return advTestEditor(u) != nil && !advTestEditor(u).loading
		}},
		uiStep{"announce", func(u *ui) bool {
			e = advTestEditor(u)
			e.buf.SetText("@import 'x';")
			e.preview()
			e.preview()
			if len(announced) != 1 || !strings.Contains(announced[0], "@import") {
				failf("announced %q", announced)
			}
			e.buf.SetText(".a { color: red; }")
			e.preview()
			e.buf.SetText("@import 'x';")
			e.preview()
			if len(announced) != 2 {
				failf("announced after recovery %q", announced)
			}
			return true
		}},
	)...)
	if _, ok := customCSSStates[h]; ok || h == nil {
		t.Fatal("state kept after the window went away")
	}
	// The real announcement runs without a screen reader too.
	testUI(t)
	prev(gtk.NewLabel(""), "x")
}

func TestCustomCSSTooLargeToEdit(t *testing.T) {
	layers := advTestIsolate(t, "")
	long := ".a { color: red; }" + strings.Repeat(" ", customCSSMaxEditLine) + "\n"
	b := newAdvTestBackend(long)
	var e *customCSSEditor
	runUISteps(t, b, Options{}, steps(
		uiStep{"startup still applies it", func(u *ui) bool { return layers[customCSSLayer] == long }},
		advTestOpen[1], advTestOpen[2],
		uiStep{"not shown in the editor", func(u *ui) bool {
			e = advTestEditor(u)
			if !e.tooLarge || e.Text() != "" || e.placeholder.Visible() || e.view.Editable() || e.save.Sensitive() || !e.reset.Visible() || !strings.Contains(e.status.Text(), "too large to edit") {
				failf("too large: text %d editable %v status %q", len(e.Text()), e.view.Editable(), e.status.Text())
			}
			e.Save()
			e.Revert()
			if !e.tooLarge || e.Text() != "" {
				failf("revert left the too-large state")
			}
			if _, sets, _ := b.state(); sets != 0 {
				failf("saved")
			}
			e.Reset()
			if e.tooLarge || !e.view.Editable() || !e.save.Sensitive() || e.reset.Visible() || e.status.Text() != "" {
				failf("reset: status %q", e.status.Text())
			}
			e.Reset() // no-op now
			// Reload from disk shows the too-large state again.
			b.setDisk(long+"/* x */", nil)
			advancedReload(u.c.host(), gtk.NewButton())
			return true
		}},
		uiStep{"reloaded", func(u *ui) bool { return e.tooLarge && layers[customCSSLayer] == long+"/* x */" }},
	)...)
}

func TestCustomCSSEscapeWhileSaving(t *testing.T) {
	layers := advTestIsolate(t, "")
	start := ".bubble-text { font-weight: 700; }"
	b := newAdvTestBackend(start)
	hold := make(chan struct{})
	var e *customCSSEditor
	runUISteps(t, b, Options{}, steps(
		advTestOpen,
		uiStep{"escape and revert during a save change nothing", func(u *ui) bool {
			e = advTestEditor(u)
			b.cmu.Lock()
			b.hold = hold
			b.cmu.Unlock()
			e.buf.SetText(".bubble-text { font-weight: 100; }")
			e.Save()
			if !e.escape() || layers[customCSSLayer] != ".bubble-text { font-weight: 100; }" {
				failf("escape while saving: layer %q", layers[customCSSLayer])
			}
			e.Revert()
			if e.Text() != ".bubble-text { font-weight: 100; }" || layers[customCSSLayer] != ".bubble-text { font-weight: 100; }" {
				failf("revert while saving")
			}
			close(hold)
			return true
		}},
		uiStep{"saved and in effect", func(u *ui) bool {
			if _, sets, _ := b.state(); sets != 1 || e.saving {
				return false
			}
			if e.previewed || e.live != customCSSStateOf(u.c.host()).committed {
				failf("previewed %v live %q", e.previewed, e.live)
			}
			// A revert after a preview records what is live.
			e.buf.SetText(".x { color: red; }")
			e.preview()
			e.Revert()
			if e.live != ".bubble-text { font-weight: 100; }" || layers[customCSSLayer] != e.live {
				failf("live after revert %q", e.live)
			}
			return true
		}},
	)...)
}
