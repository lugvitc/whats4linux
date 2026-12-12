package gtkui

import "github.com/diamondburned/gotk4/pkg/gtk/v4"

// newMediaActivator makes a media bubble's picture reachable by assistive
// technology. A GtkPicture is an image to AT-SPI (no actions, not a button),
// so the picture itself stays a pointer-only surface (presentation role, not
// focusable) and a transparent GtkButton above it carries the keyboard
// focus, the "button" role, the accessible label and the "click" action
// (Enter, Space and the screen reader's activate all end in clicked).
// The button ignores the pointer (CanTarget false), so mouse clicks still
// reach the picture's own gesture exactly as before. The caller adds the
// button to the part's overlay and names it with setActivatorLabel.
func newMediaActivator(pic *gtk.Picture, activate func()) *gtk.Button {
	pic.SetFocusable(false)
	pic.SetObjectProperty("accessible-role", gtk.AccessibleRolePresentation)
	b := gtk.NewButton()
	b.AddCSSClass("flat")
	b.AddCSSClass("media-activator")
	b.SetCanTarget(false)
	b.SetFocusable(true)
	b.ConnectClicked(activate)
	return b
}

// setActivatorLabel sets the activator's accessible name ("Photo",
// "Video, 0:19", "GIF").
func setActivatorLabel(b *gtk.Button, label string) {
	if b != nil {
		setAccessibleLabel(b, label)
	}
}
