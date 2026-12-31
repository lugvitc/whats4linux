// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/i18n"
	"github.com/lugvitc/whats4linux/internal/model"
	"github.com/lugvitc/whats4linux/internal/view"
)

// setTestBackend records SaveSettings calls (and emits
// EventSettingsChanged like the real backends); a save can be held
// (hold) or failed (fail).
type setTestBackend struct {
	*extBackend
	smu     sync.Mutex
	cur     model.Settings
	saves   []model.Settings
	fail    error
	hold    chan struct{} // non-nil: saves wait for it
	logouts int
}

func newSetTestBackend() *setTestBackend {
	return &setTestBackend{extBackend: newExtBackend(), cur: model.DefaultSettings()}
}

func (b *setTestBackend) LoadSettings(context.Context) (model.Settings, error) {
	b.smu.Lock()
	defer b.smu.Unlock()
	return b.cur, nil
}

func (b *setTestBackend) SaveSettings(ctx context.Context, s model.Settings) error {
	b.smu.Lock()
	hold, fail := b.hold, b.fail
	b.smu.Unlock()
	if hold != nil {
		<-hold
	}
	if err := s.Validate(); err != nil {
		return err
	}
	b.smu.Lock()
	b.saves = append(b.saves, s)
	if fail != nil {
		b.smu.Unlock()
		return fail
	}
	b.cur = s
	b.smu.Unlock()
	cp := s
	b.events <- model.Event{Type: model.EventSettingsChanged, Settings: &cp}
	return nil
}

func (b *setTestBackend) CustomCSS(context.Context) (string, error)  { return "", nil }
func (b *setTestBackend) SetCustomCSS(context.Context, string) error { return nil }
func (b *setTestBackend) Logout(context.Context) error {
	b.smu.Lock()
	b.logouts++
	b.smu.Unlock()
	return nil
}

func (b *setTestBackend) saveCount() int {
	b.smu.Lock()
	defer b.smu.Unlock()
	return len(b.saves)
}

func (b *setTestBackend) lastSave() model.Settings {
	b.smu.Lock()
	defer b.smu.Unlock()
	if len(b.saves) == 0 {
		return model.Settings{}
	}
	return b.saves[len(b.saves)-1]
}

// setTestIsolate gives the test its own registries with the settings
// extensions and screens registered, and a recorded openLinkFn.
func setTestIsolate(t *testing.T) *[]string {
	t.Helper()
	testUI(t)
	isolateExtensions(t)
	settingsRegisterExtensions()
	setTestIsolateScreens(t, true)
	var links []string
	prev := openLinkFn
	openLinkFn = func(l string) { links = append(links, l) }
	t.Cleanup(func() { openLinkFn = prev })
	return &links
}

// setTestFind returns the widgets under root having class, in tree order.
func setTestFind(root gtk.Widgetter, class string) []*gtk.Widget {
	var out []*gtk.Widget
	var walk func(w *gtk.Widget)
	walk = func(w *gtk.Widget) {
		if w.HasCSSClass(class) {
			out = append(out, w)
		}
		for c := w.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
			walk(gtk.BaseWidget(c))
		}
	}
	walk(gtk.BaseWidget(root))
	return out
}

// setTestAs casts a found widget to its concrete type.
func setTestAs[T any](w *gtk.Widget) T {
	v, _ := w.Cast().(T)
	return v
}

// setTestSwitches returns the switches of the shown screen.
func setTestSwitches(p *settingsPage) []*gtk.Switch {
	var out []*gtk.Switch
	for _, w := range setTestFind(p.body, "settings-switch") {
		out = append(out, setTestAs[*gtk.Switch](w))
	}
	return out
}

// setTestDropdowns returns the dropdowns of the shown screen.
func setTestDropdowns(p *settingsPage) []*gtk.DropDown {
	var out []*gtk.DropDown
	for _, w := range setTestFind(p.body, "settings-dropdown-button") {
		out = append(out, setTestAs[*gtk.DropDown](w))
	}
	return out
}

// setTestPage is the open settings page of u.
func setTestPage(u *ui) *settingsPage { return openSettingsPage(u.c.host()) }

func stepOpenSettings(u *ui) bool {
	if len(extensions.menuItems) != 1 {
		failf("menu items %+v", extensions.menuItems)
		return true
	}
	extensions.menuItems[0].Activate(u.c.host())
	return setTestPage(u) != nil && u.fullPages.top() == settingsPageID
}

func TestSettingsPageNav(t *testing.T) {
	links := setTestIsolate(t)
	b := newSetTestBackend()
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"open from menu", stepOpenSettings},
		uiStep{"profile + empty pane", func(u *ui) bool {
			p := setTestPage(u)
			if !p.profileDone {
				return false
			}
			if p.selfName.Text() != "Me" || p.content.VisibleChildName() != "empty" || p.Selected() != "" {
				failf("profile %q pane %q", p.selfName.Text(), p.content.VisibleChildName())
			}
			// Sibling categories switch with a quick crossfade, not a slide.
			if p.content.TransitionType() != gtk.StackTransitionTypeCrossfade || p.content.TransitionDuration() != motionFast {
				failf("category transition %v %d", p.content.TransitionType(), p.content.TransitionDuration())
			}
			if len(p.visibleItems()) != 8 {
				failf("items %v", p.visibleItems())
			}
			return true
		}},
		uiStep{"search filters", func(u *ui) bool {
			p := setTestPage(u)
			p.search.SetText("PRIV")
			if got := p.visibleItems(); !slices.Equal(got, []string{"privacy"}) {
				failf("search priv: %v", got)
			}
			p.search.SetText("o")
			if got := p.visibleItems(); !slices.Equal(got, []string{"account", "notifications", "shortcuts", "logout"}) {
				failf("search o: %v", got)
			}
			if !p.focusFirstItem() || p.noResults.Visible() {
				failf("down arrow into the list")
			}
			p.search.SetText("nothing here")
			if len(p.visibleItems()) != 0 || !p.noResults.Visible() || p.focusFirstItem() {
				failf("search none: %v", p.visibleItems())
			}
			p.search.SetText("")
			if p.noResults.Visible() {
				failf("no results still shown")
			}
			return true
		}},
		uiStep{"select every screen", func(u *ui) bool {
			p := setTestPage(u)
			for _, s := range settingsScreens.specs {
				ok := p.Select(s.ID)
				if !ok || p.Selected() != s.ID || p.body.FirstChild() == nil || p.title.Text() != s.Label || p.content.VisibleChildName() != "screen" {
					failf("select %s: title %q", s.ID, p.title.Text())
				}
				if r := p.list.SelectedRow(); r == nil || r.Index() != p.rows[s.ID].Index() {
					failf("%s row not selected", s.ID)
				}
			}
			if p.Select("nope") {
				failf("unknown screen selected")
			}
			// Row activation selects too.
			p.rows["help"].Emit("activate")
			if p.Selected() != "help" {
				failf("row activation: %q", p.Selected())
			}
			links := setTestFind(p.body, "settings-link")
			if len(links) != 4 {
				failf("help links %d", len(links))
				return true
			}
			setTestAs[*gtk.Button](links[1]).Emit("clicked")
			return true
		}},
		uiStep{"nested security screen", func(u *ui) bool {
			p := setTestPage(u)
			if !slices.Equal(*links, []string{settingsIssuesURL}) {
				failf("links %v", *links)
			}
			p.Select("account")
			btns := setTestFind(p.body, "settings-link")
			if len(btns) != 2 {
				failf("account links %d", len(btns))
				return true
			}
			setTestAs[*gtk.Button](btns[0]).Emit("clicked")
			setTestAs[*gtk.Button](btns[1]).Emit("clicked")
			if !p.Nested() || !p.back.Visible() || p.title.Visible() {
				failf("not nested")
			}
			if len(setTestSwitches(p)) != 1 || len(setTestFind(p.body, "settings-learn-more")) != 1 {
				failf("security screen content")
			}
			if (*links)[1] != settingsDeleteAccountURL {
				failf("delete link %v", *links)
			}
			return true
		}},
		uiStep{"escape pops, then closes", func(u *ui) bool {
			p := setTestPage(u)
			if !p.escape() || p.Nested() || p.Selected() != "account" || p.back.Visible() {
				failf("escape did not pop")
			}
			if p.Pop() {
				failf("pop without nested")
			}
			p.escape()
			if u.fullPages.top() != "" || setTestPage(u) != nil || !p.closed {
				failf("escape did not close")
			}
			// Nothing happens on a closed page.
			if p.Select("general") {
				failf("select on a closed page")
			}
			p.push("x", gtk.NewLabel("x"))
			return true
		}},
		uiStep{"back arrow closes; shortcut reopens", func(u *ui) bool {
			if !settingsOpenShortcut(u.c.host()) {
				failf("open shortcut not handled")
			}
			if settingsOpenShortcut(u.c.host()) {
				failf("open shortcut handled while open")
			}
			p := setTestPage(u)
			p.Select("general")
			p.close()
			return u.fullPages.top() == ""
		}},
	)...)
}

// setTestScreenToggles lists, per screen, the fields its switches edit.
var setTestScreenToggles = map[string][]func(model.Settings) bool{
	"general": {
		func(s model.Settings) bool { return s.StartAtLogin },
		func(s model.Settings) bool { return s.MinimizeToTray },
	},
	"chats": {
		func(s model.Settings) bool { return s.ReplaceTextWithEmojis },
		func(s model.Settings) bool { return s.EnterIsSend },
		func(s model.Settings) bool { return s.ReplyToSelection },
	},
	"notifications": {
		func(s model.Settings) bool { return s.MessageNotifications },
		func(s model.Settings) bool { return s.ShowPreviews },
		func(s model.Settings) bool { return s.ShowReactionNotifications },
		func(s model.Settings) bool { return s.StatusReactions },
		func(s model.Settings) bool { return s.CallNotifications },
		func(s model.Settings) bool { return s.IncomingCallSounds },
		func(s model.Settings) bool { return s.IncomingSounds },
		func(s model.Settings) bool { return s.OutgoingSounds },
	},
	"privacy": {
		func(s model.Settings) bool { return s.ReadReceipts },
		func(s model.Settings) bool { return s.BlockUnknown },
		func(s model.Settings) bool { return s.DisableLinkPreviews },
	},
}

func TestSettingsToggles(t *testing.T) {
	setTestIsolate(t)
	b := newSetTestBackend()
	var all []uiStep
	all = append(all, stepLoaded, uiStep{"open", stepOpenSettings})
	for _, screen := range []string{"general", "chats", "notifications", "privacy"} {
		getters := setTestScreenToggles[screen]
		for i, get := range getters {
			var before model.Settings
			var n int
			all = append(all, uiStep{screen + " flip", func(u *ui) bool {
				p := setTestPage(u)
				if p.Selected() != screen {
					p.Select(screen)
				}
				sws := setTestSwitches(p)
				if len(sws) != len(getters) {
					failf("%s: %d switches, want %d", screen, len(sws), len(getters))
					return true
				}
				before = p.prefs.Current()
				n = b.saveCount()
				if sws[i].Active() != get(before) {
					failf("%s #%d shows %v, setting %v", screen, i, sws[i].Active(), get(before))
				}
				sws[i].SetActive(!get(before))
				if get(p.prefs.Current()) == get(before) {
					failf("%s #%d not applied at once", screen, i)
				}
				return true
			}}, uiStep{screen + " saved", func(u *ui) bool {
				if b.saveCount() <= n || setTestPage(u).prefs.Busy() {
					return false
				}
				saved := b.lastSave()
				if get(saved) == get(before) {
					failf("%s #%d: saved field unchanged", screen, i)
				}
				// Only that field changed.
				for j, g := range getters {
					if j != i && g(saved) != g(before) {
						failf("%s #%d also changed #%d", screen, i, j)
					}
				}
				return true
			}})
		}
	}
	// Security notifications (nested).
	all = append(all, uiStep{"security toggle", func(u *ui) bool {
		p := setTestPage(u)
		p.Select("account")
		p.push(settingsSecurityTitle(), newSettingsSecurity(p.ctx()))
		setTestSwitches(p)[0].SetActive(true)
		return p.prefs.Current().SecurityNotifications
	}}, uiStep{"security saved", func(u *ui) bool { return b.lastSave().SecurityNotifications }})

	// Privacy busy state: the switch is inert while the save runs.
	all = append(all, uiStep{"hold privacy save", func(u *ui) bool {
		p := setTestPage(u)
		p.Select("privacy")
		b.smu.Lock()
		b.hold = make(chan struct{})
		b.smu.Unlock()
		sw := setTestSwitches(p)[0]
		sw.SetActive(!sw.Active())
		if sw.Sensitive() || !p.prefs.Busy() {
			failf("privacy switch not busy")
		}
		// A flip while busy is refused.
		before := p.prefs.Current().ReadReceipts
		sw.SetActive(!sw.Active())
		if p.prefs.Current().ReadReceipts != before {
			failf("busy switch flipped the setting")
		}
		b.smu.Lock()
		close(b.hold)
		b.hold = nil
		b.smu.Unlock()
		return true
	}}, uiStep{"privacy save done", func(u *ui) bool {
		p := setTestPage(u)
		return !p.prefs.Busy() && setTestSwitches(p)[0].Sensitive()
	}})

	// A failing save reverts the switch and toasts; block unknown has its
	// own text.
	all = append(all, uiStep{"failing save", func(u *ui) bool {
		p := setTestPage(u)
		b.smu.Lock()
		b.fail = fmt.Errorf("backend: blocking unknown accounts is not available: %w", model.ErrUnsupported)
		b.smu.Unlock()
		sw := setTestSwitches(p)[1]
		sw.SetActive(!sw.Active())
		return true
	}}, uiStep{"reverted", func(u *ui) bool {
		p := setTestPage(u)
		if p.prefs.Busy() {
			return false
		}
		sw := setTestSwitches(p)[1]
		if sw.Active() != p.prefs.Saved().BlockUnknown || p.prefs.Current().BlockUnknown != p.prefs.Saved().BlockUnknown {
			failf("not reverted")
		}
		if u.toastLabel.Text() != settingsErrBlockUnknwn {
			failf("toast %q", u.toastLabel.Text())
		}
		b.smu.Lock()
		b.fail = nil
		b.smu.Unlock()
		return true
	}})
	runUISteps(t, b, Options{}, all...)
}

// TestSettingsDropdownPopupScales: a dropdown's popup follows the UI scale
// with its text and its spacing. The theme sets a popover's font back to the
// desktop's, so text without a size of its own stays as it is at 100%.
func TestSettingsDropdownPopupScales(t *testing.T) {
	setTestIsolate(t)
	b := newSetTestBackend()
	natural := func(l *gtk.Widget) int {
		_, n, _, _ := l.Measure(gtk.OrientationHorizontal, -1)
		return n
	}
	// label is the text of a popup row (the row's box holds it and the
	// check mark of the chosen entry).
	label := func(row *gtk.Widget) *gtk.Widget {
		return gtk.BaseWidget(gtk.BaseWidget(row.FirstChild()).FirstChild())
	}
	var pop *gtk.Popover
	var base int // width of the item's text at 100%
	at := func(percent int) []uiStep {
		name := func(s string) string { return fmt.Sprintf("%s at %d%%", s, percent) }
		px := func(n int) int { return int(float64(n*percent) / 100) } // GTK drops half pixels
		return []uiStep{
			{name("scale"), func(u *ui) bool {
				settingsPrefsOf(u.c.host()).Update(func(s model.Settings) model.Settings {
					s.FontScale = percent
					return s
				}, nil)
				return uiScalePercent == percent
			}},
			{name("restyled"), func(u *ui) bool {
				dd := setTestDropdowns(setTestPage(u))[1]
				btn := gtk.BaseWidget(dd.FirstChild())
				_, h, _, _ := btn.Measure(gtk.OrientationVertical, -1)
				return h == px(40)+2 // min-height and border
			}},
			{name("popup"), func(u *ui) bool {
				dd := setTestDropdowns(setTestPage(u))[1]
				dd.Emit("activate")
				pop = setTestAs[*gtk.Popover](gtk.BaseWidget(dd.LastChild()))
				return true
			}},
			{name("popup with text of the button's size"), func(u *ui) bool {
				if !pop.Mapped() {
					return false
				}
				rows := setTestFind(pop, "activatable")
				if len(rows) != len(model.FontScales) || rows[0].Height() == 0 {
					return false
				}
				i := slices.Index(model.FontScales, percent)
				item := label(rows[i])
				var shown *gtk.Widget // the same text on the button
				dd := setTestDropdowns(setTestPage(u))[1]
				var walk func(w *gtk.Widget)
				walk = func(w *gtk.Widget) {
					if l, ok := w.Cast().(*gtk.Label); ok && l.Mapped() && l.Text() == setTestAs[*gtk.Label](item).Text() {
						shown = w
					}
					for c := w.FirstChild(); c != nil; c = gtk.BaseWidget(c).NextSibling() {
						walk(gtk.BaseWidget(c))
					}
				}
				walk(gtk.BaseWidget(dd.FirstChild()))
				if shown == nil || natural(item) != natural(shown) {
					return false // an open popup is restyled some frames after the button
				}
				width := natural(label(rows[2])) // "100% (Default)"
				if percent == 100 {
					base = width
				}
				if want := float64(base*percent) / 100; math.Abs(float64(width)-want) > want/20 {
					failf("%d%%: text %d px wide, %d at 100%%", percent, width, base)
				}
				list := gtk.BaseWidget(rows[0].Parent())
				row, ok1 := rows[0].ComputeBounds(list)
				in, ok2 := list.ComputeBounds(list.Parent())
				text := label(rows[0]).Height()
				if !ok1 || !ok2 || int(row.Height()) != text+2*px(10) || int(in.X()) != px(8) {
					failf("%d%%: row %v high with %d px of text, list margin %v", percent, row.Height(), text, in.X())
				}
				pop.Popdown()
				return true
			}},
			{name("popup closed"), func(*ui) bool { return !pop.Mapped() }},
		}
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"open general", func(u *ui) bool {
			if !stepOpenSettings(u) {
				return false
			}
			setTestPage(u).Select("general")
			return true
		}},
		at(100), at(130), at(150), at(80),
	)...)
}

var setTestCatalog sync.Once

func TestSettingsDropdowns(t *testing.T) {
	setTestIsolate(t)
	setTestCatalog.Do(func() { i18n.Register("x-settest", "Settings test", map[string]string{}) })
	b := newSetTestBackend()
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"open general", func(u *ui) bool {
			if !stepOpenSettings(u) {
				return false
			}
			setTestPage(u).Select("general")
			return true
		}},
		uiStep{"language", func(u *ui) bool {
			p := setTestPage(u)
			dds := setTestDropdowns(p)
			if len(dds) != 3 {
				failf("%d dropdowns", len(dds))
				return true
			}
			langs := i18n.Languages()
			idx := slices.IndexFunc(langs, func(l i18n.Language) bool { return l.Tag == "x-settest" })
			if dds[0].Selected() != 0 {
				failf("language shows %d", dds[0].Selected())
			}
			dds[0].SetSelected(uint(idx))
			if p.prefs.Current().Language != "x-settest" {
				failf("language %q", p.prefs.Current().Language)
			}
			if u.toastLabel.Text() == settingsToastLanguage {
				failf("restart toast before the save")
			}
			if i18n.Current() != "en" {
				failf("language switched live")
			}
			return true
		}},
		uiStep{"language toast after the save", func(u *ui) bool {
			return u.toastLabel.Text() == settingsToastLanguage && !setTestPage(u).prefs.Busy()
		}},
		uiStep{"font scale", func(u *ui) bool {
			p := setTestPage(u)
			dds := setTestDropdowns(p)
			if dds[1].Selected() != 2 { // 100%
				failf("font scale shows %d", dds[1].Selected())
			}
			dds[1].SetSelected(5) // 130%
			if p.prefs.Current().FontScale != 130 || u.css.layers[fontScaleLayer] == nil {
				failf("font scale not applied: %d", p.prefs.Current().FontScale)
			}
			return true
		}},
		uiStep{"renderer", func(u *ui) bool {
			p := setTestPage(u)
			dds := setTestDropdowns(p)
			dds[2].SetSelected(2) // gl
			if p.prefs.Current().Renderer != "gl" {
				failf("renderer %q", p.prefs.Current().Renderer)
			}
			return true
		}},
		uiStep{"renderer toast after the save", func(u *ui) bool {
			return u.toastLabel.Text() == settingsToastRenderer
		}},
		uiStep{"theme", func(u *ui) bool {
			p := setTestPage(u)
			p.Select("chats")
			dds := setTestDropdowns(p)
			if len(dds) != 1 || dds[0].Selected() != 0 {
				failf("theme dropdown")
				return true
			}
			// An unknown value (-1) never fires and selects nothing new.
			d := newSettingsDropdown("x", []string{"a", "b"}, -1, func(int) { failf("fired") })
			d.Set(1)
			if d.Selected() != 1 {
				failf("set: %d", d.Selected())
			}
			dds[0].SetSelected(2)
			if u.c.host().Prefs().Theme != "dark" {
				failf("theme not applied")
			}
			return true
		}},
		uiStep{"saved", func(u *ui) bool {
			s := b.lastSave()
			return s.Theme == "dark" && s.FontScale == 130 && s.Renderer == "gl" && s.Language == "x-settest"
		}},
		uiStep{"external change moves a dropdown", func(u *ui) bool {
			p := setTestPage(u)
			s := p.prefs.Current()
			s.Theme = "light"
			p.prefs.external(s)
			return setTestDropdowns(p)[0].Selected() == 1
		}},
	)...)
}

func TestSettingsSoundPresets(t *testing.T) {
	setTestIsolate(t)
	b := newSetTestBackend()
	var previewed []soundKind
	prevPreview := settingsSoundPreview
	settingsSoundPreview = func(_ *Host, k soundKind, _ string) { previewed = append(previewed, k) }
	t.Cleanup(func() { settingsSoundPreview = prevPreview })
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"open notifications", func(u *ui) bool {
			if !stepOpenSettings(u) {
				return false
			}
			setTestPage(u).Select("notifications")
			return true
		}},
		uiStep{"choose call and message sounds", func(u *ui) bool {
			p := setTestPage(u)
			dds := setTestDropdowns(p)
			if len(dds) != 2 || dds[0].Selected() != 0 || dds[1].Selected() != 0 {
				failf("sound dropdowns: %v", dds)
				return true
			}
			dds[0].SetSelected(1)
			dds[1].SetSelected(1)
			if got := p.prefs.Current(); got.IncomingCallRingtone != model.SoundPresetSoft || got.IncomingMessageSound != model.SoundPresetSoft {
				failf("selected sounds: ringtone %q message %q", got.IncomingCallRingtone, got.IncomingMessageSound)
			}
			buttons := setTestFind(p.body, "settings-sound-preview")
			if len(buttons) != 2 {
				failf("preview buttons: %d", len(buttons))
				return true
			}
			buttons[0].Emit("clicked")
			buttons[1].Emit("clicked")
			if !slices.Equal(previewed, []soundKind{soundRingSoft, soundIncomingSoft}) {
				failf("previewed sounds: %v", previewed)
			}
			return true
		}},
		uiStep{"sound presets saved", func(u *ui) bool {
			if setTestPage(u).prefs.Busy() {
				return false
			}
			s := b.lastSave()
			if s.IncomingCallRingtone != model.SoundPresetSoft || s.IncomingMessageSound != model.SoundPresetSoft {
				return false
			}
			dds := setTestDropdowns(setTestPage(u))
			return dds[0].Selected() == 1 && dds[1].Selected() == 1
		}},
	)...)
}

func TestSettingsCustomSoundImport(t *testing.T) {
	setTestIsolate(t)
	b := newSetTestBackend()
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(config, "config"))
	source := filepath.Join(t.TempDir(), "ring.wav")
	content := synthTone(soundIncoming)
	if err := os.WriteFile(source, content, 0o600); err != nil {
		t.Fatal(err)
	}
	prevChoose := settingsSoundChooseFile
	settingsSoundChooseFile = func(_ *Host, done func(string)) { done(source) }
	t.Cleanup(func() { settingsSoundChooseFile = prevChoose })
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"open notifications", func(u *ui) bool {
			if !stepOpenSettings(u) {
				return false
			}
			setTestPage(u).Select("notifications")
			return true
		}},
		uiStep{"choose call sound file", func(u *ui) bool {
			buttons := setTestFind(setTestPage(u).body, "settings-sound-choose")
			if len(buttons) != 2 {
				failf("sound file buttons: %d", len(buttons))
				return true
			}
			buttons[0].Emit("clicked")
			return true
		}},
		uiStep{"custom call sound copied and saved", func(u *ui) bool {
			p := setTestPage(u)
			if p.prefs.Busy() {
				return false
			}
			s := p.prefs.Current()
			if s.IncomingCallRingtone != model.SoundPresetCustom || s.IncomingCallSoundFile == "" {
				return false
			}
			got, err := os.ReadFile(s.IncomingCallSoundFile)
			if err != nil {
				return false
			}
			if string(got) != string(content) {
				failf("custom sound content changed")
				return true
			}
			labels := setTestFind(p.body, "settings-sound-file-label")
			filenameShown := false
			for _, label := range labels {
				if setTestAs[*gtk.Label](label).Text() == "Custom sound available: ring.wav" {
					filenameShown = true
				}
			}
			if !filenameShown {
				failf("custom sound filename label not found among %d labels", len(labels))
				return true
			}
			saved := b.lastSave()
			return saved.IncomingCallRingtone == model.SoundPresetCustom && saved.IncomingCallSoundFile == s.IncomingCallSoundFile
		}},
	)...)
}

func TestSettingsShortcutsList(t *testing.T) {
	setTestIsolate(t)
	b := newSetTestBackend()
	labels := func(p *settingsPage) []string {
		var out []string
		for _, w := range setTestFind(p.body, "settings-shortcut-label") {
			out = append(out, setTestAs[*gtk.Label](w).Text())
		}
		return out
	}
	sendCaps := func(p *settingsPage) string {
		for _, row := range setTestFind(p.body, "settings-shortcut") {
			l := setTestFind(row, "settings-shortcut-label")
			if setTestAs[*gtk.Label](l[0]).Text() != "Send message" {
				continue
			}
			var caps []string
			for _, k := range setTestFind(row, "shortcut-key") {
				caps = append(caps, setTestAs[*gtk.Label](k).Text())
			}
			return strings.Join(caps, "+")
		}
		return ""
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"open", stepOpenSettings},
		uiStep{"list", func(u *ui) bool {
			p := setTestPage(u)
			p.Select("shortcuts")
			got := labels(p)
			for _, w := range []string{"Send message", "New line", "Settings", "Zoom in", "Zoom out", "Zoom reset", "Close page or panel"} {
				if !slices.Contains(got, w) {
					failf("missing %q in %v", w, got)
				}
			}
			if !slices.IsSortedFunc(got, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) }) {
				failf("not sorted: %v", got)
			}
			if sendCaps(p) != "Enter" {
				failf("send caps %q", sendCaps(p))
			}
			s := p.prefs.Current()
			s.EnterIsSend = false
			u.c.host().ApplyPrefs(s)
			if sendCaps(p) != "Ctrl+Enter" {
				failf("ctrl+enter caps %q", sendCaps(p))
			}
			return true
		}},
	)...)
}

func TestSettingsLogoutConfirm(t *testing.T) {
	setTestIsolate(t)
	b := newSetTestBackend()
	var asked int
	answer := false
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"open logout", func(u *ui) bool {
			u.askLogout = func(done func(bool)) { asked++; done(answer) }
			if !stepOpenSettings(u) {
				return false
			}
			setTestPage(u).Select("logout")
			return true
		}},
		uiStep{"cancel", func(u *ui) bool {
			p := setTestPage(u)
			btns := setTestFind(p.body, "settings-logout-button")
			if len(btns) != 1 {
				failf("logout buttons %d", len(btns))
				return true
			}
			setTestAs[*gtk.Button](btns[0]).Emit("clicked")
			if asked != 1 || setTestPage(u) == nil {
				failf("cancel: asked %d", asked)
			}
			answer = true
			setTestAs[*gtk.Button](btns[0]).Emit("clicked")
			return true
		}},
		uiStep{"confirm logs out", func(u *ui) bool {
			b.smu.Lock()
			n := b.logouts
			b.smu.Unlock()
			return n == 1 && asked == 2
		}},
	)...)
	if settingsActivateLogout(nil) {
		t.Fatal("nil host activated")
	}
}

func TestSettingsExternalChange(t *testing.T) {
	setTestIsolate(t)
	b := newSetTestBackend()
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"open privacy", func(u *ui) bool {
			if !stepOpenSettings(u) {
				return false
			}
			setTestPage(u).Select("privacy")
			return true
		}},
		uiStep{"event", func(u *ui) bool {
			s := model.DefaultSettings()
			s.ReadReceipts = false
			b.events <- model.Event{Type: model.EventSettingsChanged, Settings: &s}
			b.events <- model.Event{Type: model.EventSettingsChanged} // no payload: ignored
			return true
		}},
		uiStep{"switch follows without saving", func(u *ui) bool {
			p := setTestPage(u)
			if setTestSwitches(p)[0].Active() {
				return false
			}
			if b.saveCount() != 0 || p.prefs.Saved().ReadReceipts {
				failf("saved %d", b.saveCount())
			}
			return true
		}},
	)...)
}

// TestUIScaleNotReappliedOnMap: where the toolkit applies the display scale
// itself (Linux, macOS) the platform adds nothing to the Font size setting,
// so showing the window again (back from the tray, a workspace switch)
// leaves the installed layer alone. Reinstalling it restyles the whole
// window, takes every user layer above it (theme, custom CSS) out and back
// in, and re-applies the chat-list split, all for the same scale.
func TestUIScaleNotReappliedOnMap(t *testing.T) {
	setTestIsolate(t)
	b := newSetTestBackend()
	var layer *gtk.CSSProvider
	// splitSettled: the chat list has the width its window asks for.
	splitSettled := func(u *ui) bool {
		list := gtk.BaseWidget(u.sidebar.Root)
		paned, ok := list.Parent().(*gtk.Paned)
		if !ok {
			failf("the chat list is in a %T", list.Parent())
			return false
		}
		limit, _ := paned.ObjectProperty("max-position").(int)
		return paned.Width() > 0 && list.Width() == min(clampSidebarWidth(paned.Width()), limit)
	}
	reshow := func(percent int) []uiStep {
		name := func(s string) string { return fmt.Sprintf("%s at %d%%", s, percent) }
		return []uiStep{
			{name("split settled"), splitSettled},
			{name("hide"), func(u *ui) bool {
				layer = u.css.layers[fontScaleLayer]
				if layer == nil || uiScalePercent != percent || (layer.String() == "") != (percent == 100) {
					failf("%d%%: layer %v, UI scale %d", percent, layer != nil, uiScalePercent)
				}
				u.window.SetVisible(false)
				return true
			}},
			{name("hidden"), func(u *ui) bool { return !u.window.Mapped() }},
			{name("show"), func(u *ui) bool {
				u.window.SetVisible(true)
				return true
			}},
			{name("shown"), func(u *ui) bool { return u.window.Mapped() }},
			{name("layer kept"), func(u *ui) bool {
				if u.css.layers[fontScaleLayer] != layer || uiScalePercent != percent {
					failf("%d%%: the layer was installed again when the window was mapped (UI scale %d)", percent, uiScalePercent)
				}
				return true
			}},
			{name("split still right"), splitSettled},
		}
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		reshow(100),
		uiStep{"130%", func(u *ui) bool {
			settingsPrefsOf(u.c.host()).Update(func(s model.Settings) model.Settings {
				s.FontScale = 130
				return s
			}, nil)
			return true
		}},
		uiStep{"130% applied", func(u *ui) bool { return uiScalePercent == 130 }},
		reshow(130),
	)...)
}

// TestFontScaleEnds: the Font size dropdown lists every size and Ctrl + / -
// stop at 150% and 80%. Each size on the way installs its layer (GTK takes
// it: SetCSSLayerAt rejects a sheet with a parser error, leaving the old
// one) and is what the Go-sized widgets see; 100% leaves the layer empty.
func TestFontScaleEnds(t *testing.T) {
	setTestIsolate(t)
	b := newSetTestBackend()
	zoom := func(u *ui, id string) int {
		for _, s := range extensions.shortcuts {
			if s.ID == id {
				s.Activate(u.c.host())
			}
		}
		return u.c.host().Prefs().FontScale
	}
	// applied: the layer of percent is the installed one.
	applied := func(u *ui, percent int) bool {
		layer := u.css.layers[fontScaleLayer]
		if layer == nil || uiScalePercent != percent {
			return false
		}
		css := layer.String()
		if percent == 100 {
			return css == ""
		}
		return strings.Contains(css, fmt.Sprintf("font-size: %d%%", percent))
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"open general", func(u *ui) bool {
			if !stepOpenSettings(u) {
				return false
			}
			setTestPage(u).Select("general")
			return true
		}},
		uiStep{"dropdown lists every size", func(u *ui) bool {
			dd := setTestDropdowns(setTestPage(u))[1]
			labels, ok := dd.Model().Cast().(*gtk.StringList)
			if !ok || int(labels.NItems()) != len(model.FontScales) {
				failf("font size dropdown: %T", dd.Model().Cast())
				return true
			}
			for i, p := range model.FontScales {
				want := fmt.Sprintf("%d%%", p)
				if p == 100 {
					want = "100% (Default)"
				}
				if got := labels.String(uint(i)); got != want {
					failf("font size %d reads %q, want %q", i, got, want)
				}
			}
			if dd.Selected() != 2 || !applied(u, 100) {
				failf("starts at entry %d, UI scale %d", dd.Selected(), uiScalePercent)
			}
			return true
		}},
		uiStep{"zoom in to the top", func(u *ui) bool {
			dd := setTestDropdowns(setTestPage(u))[1]
			for _, want := range []int{110, 120, 130, 140, 150, 150, 150} {
				if got := zoom(u, "zoom-in"); got != want || !applied(u, want) {
					failf("zoom in: font scale %d (UI scale %d), want %d applied", got, uiScalePercent, want)
					return true
				}
				if int(dd.Selected()) != slices.Index(model.FontScales, want) {
					failf("at %d%% the dropdown shows entry %d", want, dd.Selected())
				}
			}
			return true
		}},
		uiStep{"saved at the top", func(u *ui) bool { return b.lastSave().FontScale == 150 && !settingsPrefsOf(u.c.host()).Busy() }},
		uiStep{"zoom out to the bottom", func(u *ui) bool {
			dd := setTestDropdowns(setTestPage(u))[1]
			for _, want := range []int{140, 130, 120, 110, 100, 90, 80, 80, 80} {
				if got := zoom(u, "zoom-out"); got != want || !applied(u, want) {
					failf("zoom out: font scale %d (UI scale %d), want %d applied", got, uiScalePercent, want)
					return true
				}
				if int(dd.Selected()) != slices.Index(model.FontScales, want) {
					failf("at %d%% the dropdown shows entry %d", want, dd.Selected())
				}
			}
			return true
		}},
		uiStep{"saved at the bottom", func(u *ui) bool { return b.lastSave().FontScale == 80 && !settingsPrefsOf(u.c.host()).Busy() }},
		uiStep{"the last entry is 150%", func(u *ui) bool {
			dd := setTestDropdowns(setTestPage(u))[1]
			dd.SetSelected(uint(len(model.FontScales) - 1))
			if got := u.c.host().Prefs().FontScale; got != 150 || !applied(u, 150) {
				failf("last entry: font scale %d, UI scale %d", got, uiScalePercent)
			}
			return true
		}},
		uiStep{"reset", func(u *ui) bool {
			if got := zoom(u, "zoom-reset"); got != 100 || !applied(u, 100) {
				failf("reset: font scale %d, UI scale %d", got, uiScalePercent)
			}
			return true
		}},
	)...)
}

func TestZoomShortcuts(t *testing.T) {
	setTestIsolate(t)
	b := newSetTestBackend()
	act := func(u *ui, id string) {
		for _, s := range extensions.shortcuts {
			if s.ID == id {
				if !s.Activate(u.c.host()) {
					failf("%s not handled", id)
				}
				return
			}
		}
		failf("no shortcut %s", id)
	}
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"triggers parse", func(u *ui) bool {
			for _, s := range extensions.shortcuts {
				if gtk.NewShortcutTriggerParseString(s.Trigger) == nil {
					failf("%s: %q does not parse", s.ID, s.Trigger)
				}
			}
			return true
		}},
		uiStep{"zoom in", func(u *ui) bool {
			act(u, "zoom-in")
			act(u, "zoom-in")
			if u.c.host().Prefs().FontScale != 120 || u.css.layers[fontScaleLayer] == nil {
				failf("zoom in: %d", u.c.host().Prefs().FontScale)
			}
			return true
		}},
		uiStep{"zoom out", func(u *ui) bool {
			act(u, "zoom-out")
			return u.c.host().Prefs().FontScale == 110
		}},
		uiStep{"zoom reset", func(u *ui) bool {
			act(u, "zoom-reset")
			// 100 %: the layer stays (empty) to keep its place below custom CSS.
			if u.c.host().Prefs().FontScale != 100 || u.css.layers[fontScaleLayer] == nil || u.css.layerOrder[0] != fontScaleLayer {
				failf("reset: %d %v", u.c.host().Prefs().FontScale, u.css.layerOrder)
			}
			return true
		}},
		uiStep{"saved", func(u *ui) bool { return b.lastSave().FontScale == 100 && !settingsPrefsOf(u.c.host()).Busy() }},
		uiStep{"screenshot zoom action", func(u *ui) bool {
			var err error = errors.New("not called")
			extensions.shots["settings-zoom-130"](u.c.host(), func(e error) { err = e })
			if err != nil || u.c.host().Prefs().FontScale != 130 {
				failf("zoom-130: %v", err)
			}
			return true
		}},
	)...)
}

func TestSettingsScreenshotActions(t *testing.T) {
	setTestIsolate(t)
	b := newSetTestBackend()
	var all []uiStep
	all = append(all, stepLoaded)
	for _, name := range []string{"settings", "settings-general", "settings-account", "settings-privacy", "settings-chats",
		"settings-notifications", "settings-shortcuts", "settings-help", "settings-logout", "settings-security", "settings-search"} {
		var done bool
		var err error
		all = append(all, uiStep{name, func(u *ui) bool {
			extensions.shots[name](u.c.host(), func(e error) { done, err = true, e })
			return true
		}}, uiStep{name + " done", func(u *ui) bool {
			if !done {
				return false
			}
			p := setTestPage(u)
			if err != nil || p == nil {
				failf("%s: %v", name, err)
				return true
			}
			want := strings.TrimPrefix(strings.TrimPrefix(name, "settings"), "-")
			if want == "security" {
				if p.Selected() != "account" || !p.Nested() {
					failf("security not nested")
				}
			} else if want == "search" {
				if p.Selected() != "notifications" || p.hit == nil || p.search.Text() == "" {
					failf("search: %q, revealed %v", p.Selected(), p.hit != nil)
				}
			} else if p.Selected() != want {
				failf("%s selected %q", name, p.Selected())
			}
			return true
		}})
	}
	runUISteps(t, b, Options{}, all...)
}

func TestSettingsWithoutService(t *testing.T) {
	setTestIsolate(t)
	b := newExtBackend() // no SettingsService
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"open", func(u *ui) bool {
			if !stepOpenSettings(u) {
				return false
			}
			setTestPage(u).Select("chats")
			return true
		}},
		uiStep{"change applies for the session", func(u *ui) bool {
			p := setTestPage(u)
			sws := setTestSwitches(p)
			sws[1].SetActive(false) // Enter is send
			if u.c.host().Prefs().EnterIsSend {
				failf("not applied")
			}
			if u.toastLabel.Text() != settingsToastNoService {
				failf("toast %q", u.toastLabel.Text())
			}
			return true
		}},
	)...)
}

func TestFontScaleLayerParses(t *testing.T) {
	testUI(t)
	app, err := embeddedCSS("file:///assets")
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []int{80, 90, 110, 120, 130} {
		errs, warns := loadCSSChecked(gtk.NewCSSProvider(), fontScaleCSS(app, p))
		if len(errs) > 0 || len(warns) > 0 {
			t.Fatalf("%d%%: errors %v warnings %v", p, errs, warns)
		}
	}
	// The whole app stylesheet (settings.css included) parses cleanly.
	errs, warns := loadCSSChecked(gtk.NewCSSProvider(), app)
	if len(errs) > 0 || len(warns) > 0 {
		t.Fatalf("app css: errors %v warnings %v", errs, warns)
	}
}

func TestFontScaleLayerOrder(t *testing.T) {
	setTestIsolate(t)
	b := newSetTestBackend()
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"installed at startup", func(u *ui) bool {
			if u.css.layers[fontScaleLayer] == nil {
				failf("no font-scale layer at 100%%")
			}
			return true
		}},
		uiStep{"custom css stays above", func(u *ui) bool {
			h := u.c.host()
			// A layer added before the font scale (T7's startup hook runs
			// first): the font scale moves below it.
			u.css.setLayer(fontScaleLayer, "")
			if err := h.SetCSSLayer("custom", ".x { font-size: 30px; }"); err != nil {
				failf("custom: %v", err)
			}
			applyFontScale(h, 130)
			if !slices.Equal(u.css.layerOrder, []string{fontScaleLayer, "custom"}) {
				failf("order %v", u.css.layerOrder)
			}
			applyFontScale(h, 100)
			if err := h.SetCSSLayer("custom", ".x { font-size: 31px; }"); err != nil {
				failf("custom: %v", err)
			}
			if !slices.Equal(u.css.layerOrder, []string{fontScaleLayer, "custom"}) {
				failf("order after updates %v", u.css.layerOrder)
			}
			return true
		}},
	)...)
}

func TestSettingsA11y(t *testing.T) {
	setTestIsolate(t)
	var labels []string
	labelled := 0
	prevL, prevB := settingsA11yLabel, settingsA11yLabelledBy
	settingsA11yLabel = func(w gtk.Widgetter, l string) { labels = append(labels, l); prevL(w, l) }
	settingsA11yLabelledBy = func(w, l gtk.Widgetter) { labelled++; prevB(w, l) }
	t.Cleanup(func() { settingsA11yLabel, settingsA11yLabelledBy = prevL, prevB })
	b := newSetTestBackend()
	runUISteps(t, b, Options{}, steps(
		stepLoaded,
		uiStep{"general", func(u *ui) bool {
			if !stepOpenSettings(u) {
				return false
			}
			if !slices.Contains(labels, "Back") || !slices.Contains(labels, "Search settings") {
				failf("labels %v", labels)
			}
			labelled = 0
			setTestPage(u).Select("general")
			if labelled != 5 { // 2 switches + 3 dropdowns
				failf("labelled-by %d", labelled)
			}
			return true
		}},
	)...)
}

func TestNativeTitleBarFollowsTheme(t *testing.T) {
	setTestIsolate(t)
	previous := setNativeTitleBarTheme
	t.Cleanup(func() { setNativeTitleBarTheme = previous })
	var applied []bool
	setNativeTitleBarTheme = func(window *gtk.ApplicationWindow, dark bool) {
		if !window.Realized() {
			failf("title bar updated before the native window existed")
		}
		applied = append(applied, dark)
	}
	runUISteps(t, newSetTestBackend(), Options{Theme: "dark"}, steps(
		stepLoaded,
		uiStep{"switch the realized window to light and back", func(u *ui) bool {
			u.theme.setMode("light")
			u.theme.toggle()
			if !slices.Equal(applied, []bool{true, false, true}) {
				failf("title bar themes %v, want dark, light, dark", applied)
			}
			return true
		}},
	)...)
}

func TestThemeToggleSaves(t *testing.T) {
	setTestIsolate(t)
	b := newSetTestBackend()
	runUISteps(t, b, Options{Theme: "system"}, steps(
		stepLoaded,
		uiStep{"open chats screen", func(u *ui) bool {
			if !stepOpenSettings(u) {
				return false
			}
			setTestPage(u).Select("chats")
			return true
		}},
		uiStep{"ctrl+shift+d", func(u *ui) bool {
			u.theme.toggle()
			want := u.theme.mode
			if u.c.host().Prefs().Theme != want {
				failf("prefs theme %q, theme %q", u.c.host().Prefs().Theme, want)
			}
			if got := setTestDropdowns(setTestPage(u))[0].Selected(); view.ThemeModes[got] != want {
				failf("dropdown shows %q", view.ThemeModes[got])
			}
			return true
		}},
		uiStep{"saved", func(u *ui) bool { return b.lastSave().Theme == u.theme.mode }},
	)...)
	// A forced --theme keeps the toggle local.
	setTestIsolate(t)
	b2 := newSetTestBackend()
	runUISteps(t, b2, Options{Theme: "light"}, steps(
		stepLoaded,
		uiStep{"forced", func(u *ui) bool {
			if u.theme.onToggled != nil {
				failf("hooked with a forced theme")
			}
			return true
		}},
	)...)
}

func TestSettingsNarrowWindow(t *testing.T) {
	setTestIsolate(t)
	b := newSetTestBackend()
	runUISteps(t, b, Options{Width: 800, Height: 600}, steps(
		stepLoaded,
		uiStep{"open general", func(u *ui) bool {
			if !stepOpenSettings(u) {
				return false
			}
			setTestPage(u).Select("general")
			return true
		}},
		uiStep{"column shrinks", func(u *ui) bool {
			p := setTestPage(u)
			if p.list.Width() == 0 || p.root.Width() == 0 {
				return false // not allocated yet
			}
			// The window's size is the window manager's (Hyprland tiles
			// it), so the page itself is allocated narrow and wide here:
			// the column gives way first, down to its minimum, and never
			// grows past React's 480 px.
			h := p.root.Height()
			minW, natW, _, _ := p.root.Measure(gtk.OrientationHorizontal, h)
			if minW <= 0 || natW < minW {
				failf("page min %d nat %d", minW, natW)
			}
			alloc := func(w int) int {
				r := gdk.NewRectangle(0, 0, w, h)
				p.root.SizeAllocate(&r, -1)
				return p.list.Width()
			}
			col := gtk.BaseWidget(p.root.FirstChild())
			cm, cn, _, _ := col.Measure(gtk.OrientationHorizontal, h)
			t.Logf("page min %d nat %d; column min %d nat %d; window %d", minW, natW, cm, cn, u.window.Width())
			narrow := alloc(minW)
			wide := alloc(minW + 2000)
			p.root.QueueResize() // hand the page back to the window
			if narrow > settingsColumnMin || narrow < settingsColumnMin-40 {
				failf("narrow page %d: column %d, want %d-%d", minW, narrow, settingsColumnMin-40, settingsColumnMin)
			}
			if wide > settingsColumnWidth || wide <= settingsColumnMin {
				failf("wide page: column %d, want (%d, %d]", wide, settingsColumnMin, settingsColumnWidth)
			}
			return true
		}},
	)...)
}
