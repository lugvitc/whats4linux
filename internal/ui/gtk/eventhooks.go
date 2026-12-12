package gtkui

import (
	"fmt"
	"log"
	"runtime/debug"

	"github.com/diamondburned/gotk4/pkg/glib/v2"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/model"
)

// Shortcut is a window-wide keyboard shortcut (registerShortcut).
type Shortcut struct {
	ID, Trigger string // GtkShortcutTrigger syntax, e.g. "<Control>plus"
	Activate    func(h *Host) bool
}

// safeCall runs f, logging (not propagating) a panic: one broken
// extension must not take the UI down. It reports whether f returned.
func safeCall(what string, f func()) (ok bool) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("gtkui: %s panicked: %v\n%s", what, r, debug.Stack())
			ok = false
		}
	}()
	f()
	return true
}

// dispatchExtensions runs the registered handlers of ev.Type (after the
// built-in switch, for every event type); a panicking handler is logged
// and the others still run.
func (u *ui) dispatchExtensions(ev model.Event) {
	dispatchEvent(extensions, u.c.host(), ev)
}

func dispatchEvent(reg *extensionRegistry, h *Host, ev model.Event) {
	for _, eh := range reg.events[ev.Type] {
		safeCall(fmt.Sprintf("event handler %q", eh.id), func() { eh.fn(h, ev) })
	}
}

// runStartup runs the startup hooks once (ID order).
func runStartup(reg *extensionRegistry, h *Host) {
	for _, s := range reg.startup {
		safeCall(fmt.Sprintf("startup hook %q", s.id), func() { s.fn(h) })
	}
}

// addExtensionShortcuts adds the registered shortcuts to ctrl; an
// unparsable trigger is logged and skipped.
func addExtensionShortcuts(ctrl *gtk.ShortcutController, reg *extensionRegistry, h *Host) {
	for _, s := range reg.shortcuts {
		trig := gtk.NewShortcutTriggerParseString(s.Trigger)
		if trig == nil {
			log.Printf("gtkui: shortcut %q: cannot parse trigger %q", s.ID, s.Trigger)
			continue
		}
		s := s
		ctrl.AddShortcut(gtk.NewShortcut(trig, gtk.NewCallbackAction(func(gtk.Widgetter, *glib.Variant) bool {
			handled := false
			safeCall(fmt.Sprintf("shortcut %q", s.ID), func() { handled = s.Activate(h) })
			return handled
		})))
	}
}
