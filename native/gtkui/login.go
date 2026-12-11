package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/native/model"
)

// LoginView shows the pairing QR code. Placeholder until Task 7 replaces it.
type LoginView struct {
	Root gtk.Widgetter

	c     *Context
	label *gtk.Label
}

// NewLoginView creates the login screen.
func NewLoginView(c *Context) *LoginView {
	l := gtk.NewLabel("Connecting…")
	l.AddCSSClass("placeholder")
	l.SetVExpand(true)
	box := gtk.NewBox(gtk.OrientationVertical, 0)
	box.AddCSSClass("login")
	box.Append(l)
	return &LoginView{Root: box, c: c, label: l}
}

// SetQR shows a new pairing code.
func (l *LoginView) SetQR(code string) { l.label.SetText("Scan QR: " + code) }

// SetStatus reflects the login state.
func (l *LoginView) SetStatus(s model.LoginStatus) { l.label.SetText("Status: " + string(s)) }
