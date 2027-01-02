package gtkui

import (
	coreglib "github.com/diamondburned/gotk4/pkg/core/glib"
	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// simpleInput is the input method built into GTK. It knows accents and
// Compose, and nothing else. GTK uses it by default on X11.
const simpleInput = "gtk-im-context-simple"

func init() {
	registerStartup("textfield.dead-keys", func(h *Host) { composeDeadKeys(h.Window()) })
}

// composeDeadKeys makes accents work in the text boxes of win on desktops
// without an input method.
//
// An accent is typed as a dead key and a letter (´ and a for á). On Wayland
// GTK leaves joining them to the input method of the desktop, since 4.20. If
// none runs, the text box does not take the dead key, and only the bare
// letter is typed. Other systems join them on their own, although Windows
// also sends us the dead key.
func composeDeadKeys(win *gtk.Window) {
	if win == nil || gtk.BaseWidget(win).Display().Type().Name() != waylandDisplay {
		return
	}
	gtk.NewIMContextSimple() // loads the Compose sequences, for the first key as well
	keys := gtk.NewEventControllerKey()
	keys.ConnectKeyPressed(func(keyval, _ uint, _ gdk.ModifierType) bool {
		if !startsAccent(keyval) {
			return false
		}
		box := focusedText(windowOf(keys.Widget()))
		return box != nil && composeIn(box, func() bool { return keys.Forward(box) })
	})
	// It sits right around the box with the focus: that is where a key goes
	// that the box did not take. The window gets none from an open popover.
	// The handler takes the instance: a closure over win would keep it alive.
	follow := func(w gtk.Widgetter) {
		if at := keys.Widget(); at != nil {
			gtk.BaseWidget(at).RemoveController(keys)
		}
		if box := focusedText(windowOf(w)); box != nil {
			gtk.BaseWidget(gtk.BaseWidget(box).Parent()).AddController(keys)
		}
	}
	win.Connect("notify::focus-widget", follow)
	follow(win)
}

// startsAccent reports whether keyval is a dead key or Compose.
func startsAccent(keyval uint) bool {
	return keyval == gdk.KEY_Multi_key ||
		keyval >= gdk.KEY_dead_grave && keyval <= gdk.KEY_dead_currency ||
		keyval >= gdk.KEY_dead_a && keyval <= gdk.KEY_dead_longsolidusoverlay
}

// composeIn gives box GTK's simple input method for one character, which
// starts with press (it sends box the key again and reports whether box took
// it). Then box gets its usual one back: an input method that runs but passes
// dead keys on, as some for Chinese and Japanese do, keeps working.
func composeIn(box textInput, press func() bool) bool {
	w := coreglib.InternObject(box)
	if w.ObjectProperty("im-module") == simpleInput {
		return false // the simple one had this key already
	}
	w.SetObjectProperty("im-module", simpleInput)
	composing, done := false, false
	var changed coreglib.SignalHandle
	// The character is typed just after the preedit ended, and the next
	// accent may have begun by then.
	finish := func() {
		coreglib.IdleAdd(func() {
			if composing || done {
				return
			}
			done = true
			w.HandlerDisconnect(changed)
			// NULL is the usual one ("" would be none at all).
			w.SetObjectProperty("im-module", coreglib.InitValue(coreglib.TypeString))
		})
	}
	changed = box.ConnectPreeditChanged(func(preedit string) {
		if composing = preedit != ""; !composing {
			finish()
		}
	})
	taken := press()
	if !composing {
		finish()
	}
	return taken
}
