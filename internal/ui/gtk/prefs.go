package gtkui

import (
	"fmt"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// prefsState is the last applied model.Settings and its listeners
// (React useAppSettingsStore.ts). GTK-free; main-thread only.
type prefsState struct {
	cur       model.Settings
	listeners []*prefsListener
}

type prefsListener struct{ f func(model.Settings) }

func newPrefsState() *prefsState { return &prefsState{cur: model.DefaultSettings()} }

func (p *prefsState) get() model.Settings { return p.cur }

// set stores s and notifies the listeners in registration order (a
// panicking listener is logged; the others still run). Listeners added
// or stopped during the notification take effect from the next one.
func (p *prefsState) set(s model.Settings) {
	p.cur = s
	for i, l := range append([]*prefsListener(nil), p.listeners...) {
		if l.f == nil {
			continue // stopped meanwhile
		}
		safeCall(fmt.Sprintf("prefs listener %d", i), func() { l.f(s) })
	}
}

// listen adds f; the returned stop removes it (idempotent).
func (p *prefsState) listen(f func(model.Settings)) (stop func()) {
	if f == nil {
		return func() {}
	}
	l := &prefsListener{f: f}
	p.listeners = append(p.listeners, l)
	return func() {
		if l.f == nil {
			return
		}
		l.f = nil
		for i, o := range p.listeners {
			if o == l {
				p.listeners = append(p.listeners[:i:i], p.listeners[i+1:]...)
				break
			}
		}
	}
}

// enterSends decides whether an Enter key press sends: with EnterIsSend,
// Enter sends and Shift+Enter inserts a newline; without it, Ctrl+Enter
// sends and Enter inserts a newline. Enter that commits an input-method
// composition is left to the input method.
func enterSends(state gdk.ModifierType, preedit, enterIsSend bool) bool {
	if preedit {
		return false
	}
	if enterIsSend {
		return state&gdk.ShiftMask == 0
	}
	return state&gdk.ControlMask != 0
}

// effectiveTheme is the theme to show: an explicit "light"/"dark" from
// the command line wins, otherwise the saved preference.
func effectiveTheme(option, saved string) string {
	if option == "light" || option == "dark" {
		return option
	}
	if ValidTheme(saved) && saved != "" {
		return saved
	}
	return "system"
}
