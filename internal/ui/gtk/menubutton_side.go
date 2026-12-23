package gtkui

import "github.com/diamondburned/gotk4/pkg/gtk/v4"

// opensUpwards makes mb's popover open above the button. A GtkMenuButton
// places its popover by its own direction, down unless told otherwise,
// and overwrites the popover's position when the popover is set: a
// SetPosition(PosTop) on the popover before SetPopover had no effect, so
// the menus of the composer opened below the window's bottom edge
// whenever the screen had room there. Call it after SetPopover.
func opensUpwards(mb *gtk.MenuButton) {
	mb.SetDirection(gtk.ArrowUp)
}
