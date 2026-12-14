package gtkui

import (
	"github.com/diamondburned/gotk4/pkg/gtk/v4"
	"github.com/diamondburned/gotk4/pkg/pango"

	"github.com/lugvitc/whats4linux/internal/model"
)

// Banner texts per connection state (WhatsApp Web behaviour; the React UI
// had no banner).
const (
	bannerConnecting   = "Connecting…"
	bannerDisconnected = "Waiting for network…"
	bannerLoggingOut   = "Logging out…"
)

// bannerText is the banner text for s ("" = hidden).
func bannerText(s model.LoginStatus) string {
	switch s {
	case model.LoginConnecting:
		return bannerConnecting
	case model.LoginDisconnected:
		return bannerDisconnected
	}
	return ""
}

// ConnBanner is the slim strip across the top of the main page that shows
// while a paired device is not connected.
type ConnBanner struct {
	Root  *gtk.Revealer
	label *gtk.Label
}

// NewConnBanner creates a hidden banner.
func NewConnBanner() *ConnBanner {
	b := &ConnBanner{label: gtk.NewLabel("")}
	b.label.AddCSSClass("conn-banner-text")
	b.label.SetEllipsize(pango.EllipsizeEnd)
	box := gtk.NewBox(gtk.OrientationHorizontal, 0)
	box.AddCSSClass("conn-banner")
	box.SetHExpand(true)
	b.label.SetHExpand(true)
	box.Append(b.label)
	b.Root = gtk.NewRevealer()
	b.Root.SetTransitionType(gtk.RevealerTransitionTypeSlideDown)
	b.Root.SetTransitionDuration(150)
	b.Root.SetChild(box)
	b.Root.SetRevealChild(false)
	return b
}

// SetStatus shows the banner for Connecting/Disconnected and hides it for
// any other status. Main thread.
func (b *ConnBanner) SetStatus(s model.LoginStatus) { b.Show(bannerText(s)) }

// Show shows text in the banner ("" hides it). Main thread.
func (b *ConnBanner) Show(text string) {
	if text != "" {
		b.label.SetText(text)
	}
	b.Root.SetRevealChild(text != "")
}

// Visible reports whether the banner is shown (or being revealed).
func (b *ConnBanner) Visible() bool { return b.Root.RevealChild() }

// Text is the banner's current text.
func (b *ConnBanner) Text() string { return b.label.Text() }

// logoutGuard lets one Logout run at a time (a second activation of
// app.logout while one runs is ignored).
type logoutGuard struct{ busy bool }

// begin reports whether a Logout may start now, and marks it running.
func (g *logoutGuard) begin() bool {
	if g.busy {
		return false
	}
	g.busy = true
	return true
}

// end marks the running Logout finished.
func (g *logoutGuard) end() { g.busy = false }
