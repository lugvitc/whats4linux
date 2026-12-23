//go:build !race

package gtkui

import (
	"image/color"
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gdk/v4"
	"github.com/diamondburned/gotk4/pkg/gtk/v4"

	"github.com/lugvitc/whats4linux/internal/fake"
	"github.com/lugvitc/whats4linux/internal/model"
)

// textColorOf is the CSS color w resolved (what its text is drawn in).
func textColorOf(w gtk.Widgetter) color.NRGBA {
	c := gtk.BaseWidget(w).Color()
	return gdkNRGBA(c)
}

func gdkNRGBA(c *gdk.RGBA) color.NRGBA {
	f := func(v float32) uint8 { return uint8(v*255 + 0.5) }
	return color.NRGBA{f(c.Red()), f(c.Green()), f(c.Blue()), f(c.Alpha())}
}

// pickerNameColors are the app's primary text colours (@primary and
// @dark_text in css/base.css).
var pickerNameColors = map[string]string{"light": "#111b21", "dark": "#e9edef"}

// TestContactShareNamesUseAppTextColor: the names in the Share contact
// dialog are drawn in the app's primary text colour, not in the one the
// theme gives a dialog.
func TestContactShareNamesUseAppTextColor(t *testing.T) {
	for _, theme := range []string{"dark", "light"} {
		t.Run(theme, func(t *testing.T) {
			themeLeakProbe(t, "window, label { color: "+themeLeakColor+"; }")
			var d *contactShareDialog
			runUISteps(t, newCSTestFake(t), Options{Theme: theme}, steps(
				stepLoaded,
				uiStep{"open", func(u *ui) bool {
					d = contactShareOpen(u.c.host(), model.Chat{ID: fake.M6GroupID, Kind: model.ChatGroup}, nil)
					if d == nil {
						failf("no dialog")
					}
					return true
				}},
				uiStep{"rows", func(u *ui) bool { return d.stack.VisibleChildName() == "list" && len(d.rows) > 0 }},
				stepSettle("paint", 300*time.Millisecond),
				uiStep{"colour", func(u *ui) bool {
					want := rgbHex(pickerNameColors[theme])
					for _, r := range d.rows {
						if got := textColorOf(r.name); got != want {
							failf("name %q is drawn in %v, want %v", r.name.Text(), got, want)
							break
						}
					}
					d.modal.close()
					return true
				}},
			)...)
		})
	}
}

// TestForwardNamesUseAppTextColor: the same for the Forward dialog.
func TestForwardNamesUseAppTextColor(t *testing.T) {
	for _, theme := range []string{"dark", "light"} {
		t.Run(theme, func(t *testing.T) {
			themeLeakProbe(t, "window, label { color: "+themeLeakColor+"; }")
			var d *forwardDialog
			runUISteps(t, newM3(t), Options{Theme: theme}, steps(
				stepLoaded,
				stepOpen(fake.M3DirectID),
				uiStep{"open", func(u *ui) bool {
					h := u.c.Host()
					chat, _ := h.OpenChat()
					m, _ := h.Message(chat.ID, fake.M3MsgQuoteTarget)
					d = forwardOpen(h, chat, m, nil)
					if d == nil {
						failf("no forward dialog")
					}
					return true
				}},
				uiStep{"rows", func(u *ui) bool { return d.loaded && len(d.rows) > 0 }},
				stepSettle("paint", 300*time.Millisecond),
				uiStep{"colour", func(u *ui) bool {
					want := rgbHex(pickerNameColors[theme])
					for _, r := range d.rows {
						if got := textColorOf(r.name); got != want {
							failf("name %q is drawn in %v, want %v", r.name.Text(), got, want)
							break
						}
					}
					d.modal.close()
					return true
				}},
			)...)
		})
	}
}
