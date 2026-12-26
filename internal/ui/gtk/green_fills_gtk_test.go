// GTK display tests (see sidebar_gtk_test.go for why they skip -race).

//go:build !race

package gtkui

import (
	"testing"
	"time"

	"github.com/diamondburned/gotk4/pkg/gtk/v4"
)

// themeAccent is the accent green of a theme (css/base.css --accent).
func themeAccent(theme string) string {
	if theme == "dark" {
		return "#21c063"
	}
	return "#1daa61"
}

// greenState is a state of a green control.
type greenState struct {
	name  string
	flags gtk.StateFlags
}

var greenStates = []greenState{
	{"rest", 0},
	{"hover", gtk.StateFlagPrelight},
	{"pressed", gtk.StateFlagPrelight | gtk.StateFlagActive},
}

// greenControl is a control filled in the accent green: make builds it
// inside parents, the CSS classes around it (outermost first).
type greenControl struct {
	name    string
	parents []string
	make    func() (shown, filled *gtk.Widget)
}

func greenButton(classes ...string) func() (shown, filled *gtk.Widget) {
	return func() (*gtk.Widget, *gtk.Widget) {
		b := gtk.NewButtonWithLabel(".")
		for _, c := range classes {
			b.AddCSSClass(c)
		}
		return &b.Widget, &b.Widget
	}
}

func greenLabel(class string) func() (shown, filled *gtk.Widget) {
	return func() (*gtk.Widget, *gtk.Widget) {
		l := gtk.NewLabel(".")
		l.AddCSSClass(class)
		return &l.Widget, &l.Widget
	}
}

func greenCheck() (shown, filled *gtk.Widget) {
	cb := gtk.NewCheckButton()
	cb.SetActive(true)
	return &cb.Widget, gtk.BaseWidget(findCSS(cb, "check"))
}

func greenNewChat() (shown, filled *gtk.Widget) {
	mb := gtk.NewMenuButton()
	mb.AddCSSClass("new-chat")
	mb.SetLabel(".")
	mb.SetPopover(gtk.NewPopover()) // without one it is switched off
	return &mb.Widget, gtk.BaseWidget(findCSS(mb, "button"))
}

var greenControls = []greenControl{
	{"unread badge", nil, greenLabel("chat-badge")},
	{"rail badge", nil, greenLabel("rail-badge")},
	{"New chat", nil, greenNewChat},
	{"check box", nil, greenCheck},
	{"send", nil, greenButton("send-button")},
	{"Answer", nil, greenButton("call-button", "call-answer")},
	{"camera on", nil, greenButton("call-button", "call-toggle", "on")},
	{"New call", nil, greenButton("calls-green")},
	{"Start call", nil, greenButton("calls-action-button", "calls-green")},
	{"Add favourite", nil, greenLabel("calls-plus")},
	{"dialog default", []string{"info-dialog-buttons"}, greenButton("info-dialog-default")},
	{"dialog confirm", []string{"info-dialog-buttons"}, greenButton("info-dialog-confirm")},
	{"delete dialog Cancel", []string{"msg-delete-buttons"}, greenButton("msg-delete-button")},
	{"Unblock", nil, greenButton("info-banner-unblock")},
	{"Send poll", nil, greenButton("poll-dialog-send")},
	{"Forward", nil, greenButton("forward-send")},
	{"Save colours", nil, greenButton("themesel-save")},
	{"Save custom CSS", nil, greenButton("customcss-save")},
	{"Reload CSS", nil, greenButton("advanced-reload")},
	{"login Try again", nil, greenButton("login-retry")},
	{"empty tab action", nil, greenButton("tab-action")},
	{"Add group", nil, greenLabel("community-action-icon")},
	{"add sticker", []string{"sticker-tools"}, greenButton("sticker-add")},
	{"send status", []string{"story-editor"}, greenButton("story-send")},
	{"reply to status", []string{"story-actions"}, greenButton("story-send")},
	{"add status", nil, greenLabel("status-plus")},
}

// TestGreenControls paints every green control in both themes, at rest,
// under the pointer and pressed: white on a deeper green in the light
// theme, near-black on the bright green in the dark one. The light theme
// had near-black on the bright green too.
func TestGreenControls(t *testing.T) {
	testUI(t)
	dir := t.TempDir()
	for _, theme := range []struct {
		name, text, fill string
		contrast         float64
	}{
		// White on this green is 3:1: enough for icons and bold text, less
		// than the 4.5:1 of body text.
		{"light", "#ffffff", themeAccent("light"), 3},
		{"dark", "#071c13", themeAccent("dark"), 4.5},
	} {
		win := gtk.NewWindow()
		win.AddCSSClass("main-window")
		if theme.name == "dark" {
			win.AddCSSClass(darkClass)
		}
		useAppCSS(t, win)
		flow := gtk.NewBox(gtk.OrientationVertical, 4)
		win.SetChild(flow)
		shown, filled := make([]*gtk.Widget, len(greenControls)), make([]*gtk.Widget, len(greenControls))
		for i, c := range greenControls {
			shown[i], filled[i] = c.make()
			shown[i].SetHAlign(gtk.AlignStart)
			at := flow
			for _, p := range c.parents {
				box := gtk.NewBox(gtk.OrientationHorizontal, 0)
				box.AddCSSClass(p)
				at.Append(box)
				at = box
			}
			at.Append(shown[i])
		}
		win.Present()
		if !iterate(func() bool { return filled[len(filled)-1].Mapped() && filled[len(filled)-1].Width() > 0 }) {
			t.Fatalf("%s: not laid out", theme.name)
		}
		for _, state := range greenStates {
			for _, w := range filled {
				w.UnsetStateFlags(gtk.StateFlagPrelight | gtk.StateFlagActive)
				w.SetStateFlags(state.flags, false)
			}
			pumpFor(300 * time.Millisecond) // the stock theme fades buttons for 200 ms
			for i, c := range greenControls {
				where := theme.name + ": " + c.name + ", " + state.name
				img, err := paintedNRGBA(filled[i], dir)
				if err != nil {
					t.Errorf("%s: %v", where, err)
					continue
				}
				fill, text := img.at(filled[i].Width()/2, 5), gdkNRGBA(filled[i].Color()) // above the dot
				t.Logf("%s: %s on %s", where, sbHex(text), sbHex(fill))
				if !rgbNear(text, rgbHex(theme.text), 1) {
					t.Errorf("%s: text is %v, want %s", where, text, theme.text)
				}
				if state.flags == 0 && !rgbNear(fill, rgbHex(theme.fill), 3) {
					t.Errorf("%s: filled with %v, want %s", where, fill, theme.fill)
				}
				if k := sbContrast(text, fill); fill.A != 0xff || k < theme.contrast {
					t.Errorf("%s: %s on %v is %.2f:1, want an opaque fill and %.1f:1", where, sbHex(text), fill, k, theme.contrast)
				}
			}
		}
		win.Destroy()
	}
}
